//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// vsbackup.h, IVssBackupComponents immediately after AbortBackup.
const (
	pfGatherWriterStatus = 16
	pfWriterCount        = 17
	pfClearWriterStatus  = 18
	pfWriterStatus       = 19
)

func (replWindowsPlatform) migrationEvidence(ctx context.Context) pfSource {
	facts := pfSource{Checked: time.Now().UTC(), Firmware: replFirmware()}
	if err := vssRunOnCOMThread(func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rows, err := pfReadWriters(ctx)
		facts.Writers = rows
		return err
	}); err != nil {
		facts.WriterProblem = "Writer status could not be confirmed. " + err.Error()
	}
	if err := vssRunOnCOMThread(func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rows, err := pfReadProtection(ctx)
		facts.Protection = rows
		return err
	}); err != nil {
		facts.ProtectionProblem = "BitLocker data unavailable. Check the Windows encryption provider and agent permissions."
	} else if len(facts.Protection) == 0 {
		facts.ProtectionProblem = "Windows returned no BitLocker information for volumes with drive letters."
	}
	return facts
}

// pfWriterLimit is the time both writer reads get together. A slow or busy
// server needs far more than a few seconds for the first one. It stays well
// under replLayoutTimeout, which also covers the BitLocker read.
const pfWriterLimit = time.Minute

// Read metadata and current status only. No snapshot set, writer freeze,
// backup preparation or unsolicited changes to a Windows service.
func pfReadWriters(ctx context.Context) ([]pfWriter, error) {
	if !vssCreateMu.TryLock() {
		return nil, errors.New("A shadow copy request is in progress. Retry when it finishes.")
	}
	defer vssCreateMu.Unlock()
	if agentWriterProblem != nil {
		return nil, agentWriterProblem
	}
	if err := vssCreateProc.Find(); err != nil {
		return nil, errors.New("Windows VSS is unavailable.")
	}
	var c unsafe.Pointer
	if hr, _, _ := vssCreateProc.Call(uintptr(unsafe.Pointer(&c))); int32(hr) < 0 || c == nil {
		return nil, fmt.Errorf("VSS initialization returned 0x%08X.", uint32(hr))
	}
	defer vssReleaseObject(c)
	if err := vssCall(c, "initializing writer inventory", vssInitializeForBackup, 0); err != nil {
		return nil, err
	}
	if err := vssCall(c, "setting backup context", vssSetContext, vssCtxBackup); err != nil {
		return nil, err
	}
	if err := vssCall(c, "setting copy context", vssSetBackupState, 0, 0, vssBackupTypeCopy, 0); err != nil {
		return nil, err
	}
	until := time.Now().Add(pfWriterLimit)
	gather := func(slot int, what string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var async unsafe.Pointer
		err := vssCall(c, what, slot, uintptr(unsafe.Pointer(&async)))
		left := time.Until(until).Round(time.Second)
		if left < 5*time.Second {
			left = 5 * time.Second
		}
		return vssWaitLimit(what, async, err, left)
	}
	if err := gather(vssGatherWriterMetadata, "gathering writer metadata"); err != nil {
		return nil, err
	}
	defer vssCall(c, "freeing writer metadata", 12)
	if err := gather(pfGatherWriterStatus, "gathering writer status"); err != nil {
		return nil, err
	}
	defer vssCall(c, "freeing writer status", pfClearWriterStatus)
	var count uint32
	if err := vssCall(c, "counting writers", pfWriterCount, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	if count == 0 || count > 512 {
		return nil, errors.New("The writer list is empty or too large to verify.")
	}
	var out []pfWriter
	for i := uint32(0); i < count; i++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var instance, id windows.GUID
		var name *uint16
		var state, code uint32
		err := vssCall(c, "reading writer status", pfWriterStatus, uintptr(i), uintptr(unsafe.Pointer(&instance)), uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&name)), uintptr(unsafe.Pointer(&state)), uintptr(unsafe.Pointer(&code)))
		label := ""
		if name != nil {
			label = windows.UTF16PtrToString(name)
			vssFreeBSTRPtr(name)
		}
		if err != nil {
			out = append(out, pfWriter{Name: fmt.Sprintf("Writer %d", i+1), Status: rdyUnknown, Detail: "Status unavailable"})
			continue
		}
		out = append(out, pfWriterEvidence(label, state, code))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

var (
	pfCoSetProxyBlanket = modOle32Vss.NewProc("CoSetProxyBlanket")
	pfVariantClear      = modOleAut32Vss.NewProc("VariantClear")
)

// WbemCli.h. This is a fixed local WMI query on the agent. Read only the
// drive letter, encryption state and protection state. Never ask for keys.
func pfReadProtection(ctx context.Context) ([]pfProtection, error) {
	clsid, _ := windows.GUIDFromString("{4590F811-1D3A-11D0-891F-00AA004B2E24}")
	iid, _ := windows.GUIDFromString("{DC12A687-737F-11CF-884D-00AA004B2E24}")
	locator, err := vssCreateLocalCOM(&clsid, &iid)
	if err != nil {
		return nil, err
	}
	defer vssReleaseObject(locator)
	namespace, err := vssAllocBSTR(`ROOT\CIMV2\Security\MicrosoftVolumeEncryption`)
	if err != nil {
		return nil, err
	}
	defer vssFreeBSTR(namespace)
	var service unsafe.Pointer
	if _, err = vssComCall(locator, 3, namespace, 0, 0, 0, 0x80, 0, 0, uintptr(unsafe.Pointer(&service))); err != nil || service == nil {
		return nil, errors.New("local encryption namespace unavailable")
	}
	defer vssReleaseObject(service)
	// WinNT, packet privacy and impersonation on the local proxy.
	if hr, _, _ := pfCoSetProxyBlanket.Call(uintptr(service), 10, 0, 0, 6, 3, 0, 0); int32(hr) < 0 {
		return nil, errors.New("WMI proxy unavailable")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	language, err := vssAllocBSTR("WQL")
	if err != nil {
		return nil, err
	}
	defer vssFreeBSTR(language)
	query, err := vssAllocBSTR("SELECT DriveLetter,ProtectionStatus,ConversionStatus FROM Win32_EncryptableVolume")
	if err != nil {
		return nil, err
	}
	defer vssFreeBSTR(query)
	var items unsafe.Pointer
	if _, err = vssComCall(service, 20, language, query, 0x30, 0, uintptr(unsafe.Pointer(&items))); err != nil || items == nil {
		return nil, errors.New("encryption provider unavailable")
	}
	defer vssReleaseObject(items)
	var out []pfProtection
	for n := 0; n < 128; n++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var row unsafe.Pointer
		var read uint32
		hr, err := vssComCall(items, 4, 3000, 1, uintptr(unsafe.Pointer(&row)), uintptr(unsafe.Pointer(&read)))
		if err != nil {
			return nil, err
		}
		if read != 1 || row == nil {
			if hr == 1 {
				return out, nil
			}
			return nil, errors.New("incomplete volume list")
		}
		letter, _ := pfProperty(row, "DriveLetter")
		_, protection := pfProperty(row, "ProtectionStatus")
		_, conversion := pfProperty(row, "ConversionStatus")
		vssReleaseObject(row)
		if len(letter) == 2 && letter[1] == ':' {
			out = append(out, pfProtectionEvidence(strings.ToUpper(letter), protection, conversion))
		}
		if hr == 1 {
			return out, nil
		}
	}
	return nil, errors.New("volume list exceeded limit")
}

func pfProperty(row unsafe.Pointer, key string) (string, int) {
	p, _ := windows.UTF16PtrFromString(key)
	var value vssComVariant
	_, err := vssComCall(row, 4, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&value)), 0, 0)
	runtime.KeepAlive(p)
	if err != nil {
		return "", -1
	}
	defer pfVariantClear.Call(uintptr(unsafe.Pointer(&value)))
	switch value.vt {
	case vssVariantBSTR:
		b := *(**uint16)(unsafe.Pointer(&value.val))
		if b != nil {
			return windows.UTF16PtrToString(b), -1
		}
	case vssVariantI4, 19: // VT_I4 or VT_UI4
		return "", int(uint32(value.val))
	}
	return "", -1
}
