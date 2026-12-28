//go:build drivetoolkit

package main

// Asks Windows about its drives without starting PowerShell (rule 464). Only
// questions; nothing is written to a drive.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	lkStorage = `ROOT\Microsoft\Windows\Storage`
	lkGeneral = `ROOT\CIMV2`
	lkLocker  = `ROOT\CIMV2\Security\MicrosoftVolumeEncryption`
)

var (
	lkArrayBound = modOleAut32Vss.NewProc("SafeArrayGetUBound")
	lkArrayItem  = modOleAut32Vss.NewProc("SafeArrayGetElement")
)

// lkService opens one part of Windows' own book-keeping (WbemCli.h) and lets
// do ask it, on a thread of its own.
func lkService(space string, do func(unsafe.Pointer) error) error {
	return vssRunOnCOMThread(func() error {
		clsid, _ := windows.GUIDFromString("{4590F811-1D3A-11D0-891F-00AA004B2E24}")
		iid, _ := windows.GUIDFromString("{DC12A687-737F-11CF-884D-00AA004B2E24}")
		locator, err := vssCreateLocalCOM(&clsid, &iid)
		if err != nil {
			return err
		}
		defer vssReleaseObject(locator)
		name, err := vssAllocBSTR(space)
		if err != nil {
			return err
		}
		defer vssFreeBSTR(name)
		var service unsafe.Pointer
		if _, err = vssComCall(locator, 3, name, 0, 0, 0, 0x80, 0, 0, uintptr(unsafe.Pointer(&service))); err != nil {
			return fmt.Errorf("Windows did not open %s: %w", space, err)
		}
		defer vssReleaseObject(service)
		// WinNT, packet privacy and impersonation on the local proxy.
		if hr, _, _ := pfCoSetProxyBlanket.Call(uintptr(service), 10, 0, 0, 6, 3, 0, 0); int32(hr) < 0 {
			return errors.New("Windows did not accept the question")
		}
		return do(service)
	})
}

// lkAsk lists all objects of a class with the named properties.
func lkAsk(ctx context.Context, space, class string, keys ...string) ([]lkRow, error) {
	rows := []lkRow{}
	err := lkService(space, func(service unsafe.Pointer) error {
		language, err := vssAllocBSTR("WQL")
		if err != nil {
			return err
		}
		defer vssFreeBSTR(language)
		query, err := vssAllocBSTR("SELECT * FROM " + class)
		if err != nil {
			return err
		}
		defer vssFreeBSTR(query)
		var items unsafe.Pointer
		if _, err = vssComCall(service, 20, language, query, 0x30, 0, uintptr(unsafe.Pointer(&items))); err != nil {
			return fmt.Errorf("%s: %w", class, err)
		}
		defer vssReleaseObject(items)
		for len(rows) < 4096 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var item unsafe.Pointer
			var got uint32
			hr, err := vssComCall(items, 4, 1000, 1, uintptr(unsafe.Pointer(&item)), uintptr(unsafe.Pointer(&got)))
			if err != nil {
				return fmt.Errorf("%s: %w", class, err)
			}
			if got == 1 && item != nil {
				row := lkRow{}
				for _, key := range keys {
					row[key] = lkValue(item, key)
				}
				vssReleaseObject(item)
				rows = append(rows, row)
				continue
			}
			if hr == 1 { // WBEM_S_FALSE: that was all; otherwise it is still busy
				return nil
			}
		}
		return errors.New(class + ": the list is too long")
	})
	return rows, err
}

func lkValue(item unsafe.Pointer, key string) any {
	name, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return nil
	}
	var v vssComVariant
	_, err = vssComCall(item, 4, uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&v)), 0, 0)
	runtime.KeepAlive(name)
	if err != nil {
		return nil
	}
	defer pfVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	switch v.vt {
	case vssVariantBSTR:
		if b := *(**uint16)(unsafe.Pointer(&v.val)); b != nil {
			return windows.UTF16PtrToString(b)
		}
	case 2: // VT_I2, also a single character
		return int64(uint16(v.val))
	case vssVariantI4:
		return int64(int32(v.val))
	case 17: // VT_UI1
		return int64(uint8(v.val))
	case 11: // VT_BOOL
		return uint16(v.val) != 0
	case 0x2000 | vssVariantBSTR:
		var last int32
		if hr, _, _ := lkArrayBound.Call(v.val, 1, uintptr(unsafe.Pointer(&last))); int32(hr) < 0 {
			return nil
		}
		list := []string{}
		for i := int32(0); i <= last; i++ {
			var b *uint16
			if hr, _, _ := lkArrayItem.Call(v.val, uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&b))); int32(hr) >= 0 && b != nil {
				list = append(list, windows.UTF16PtrToString(b))
				vssFreeBSTRPtr(b)
			}
		}
		return list
	}
	return nil
}

// lkRescan makes Windows look at the drives anew, as Refresh in Disk
// Management does.
func lkRescan() error {
	return lkService(lkStorage, func(service unsafe.Pointer) error {
		class, err := vssAllocBSTR("MSFT_StorageSetting")
		if err != nil {
			return err
		}
		defer vssFreeBSTR(class)
		method, err := vssAllocBSTR("UpdateHostStorageCache")
		if err != nil {
			return err
		}
		defer vssFreeBSTR(method)
		var out unsafe.Pointer
		if _, err := vssComCall(service, 24, class, method, 0, 0, 0, uintptr(unsafe.Pointer(&out)), 0); err != nil {
			return fmt.Errorf("Windows did not look at the drives anew: %w", err)
		}
		if out != nil {
			defer vssReleaseObject(out)
			if code, _ := lkValue(out, "ReturnValue").(int64); code != 0 {
				return fmt.Errorf("Windows did not look at the drives anew (%d)", code)
			}
		}
		return nil
	})
}

// lkPageFiles names the page files. Windows is asked in two ways, as the
// script does; one of them is enough to protect a drive.
func lkPageFiles(ctx context.Context) ([]string, error) {
	names := []string{}
	rows, err := lkAsk(ctx, lkGeneral, "Win32_PageFileUsage", "Name")
	for _, r := range rows {
		names = append(names, r.text("Name"))
	}
	key, err2 := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management`, registry.QUERY_VALUE)
	if err2 == nil {
		defer key.Close()
		kept, _, err := key.GetStringsValue("ExistingPageFiles")
		if err2 = err; err == registry.ErrNotExist {
			err2 = nil
		}
		names = append(names, kept...)
	}
	if err != nil && err2 != nil {
		return nil, errors.New("Windows did not say where its page file is")
	}
	return names, nil
}

// Look reads the drives for the window. show gets what is known so far, first
// the drives and their partitions; what is asked of the drives themselves
// follows. With again Windows looks for changes first.
func (m *mvWindows) Look(again bool, show func(mvFacts)) (mvFacts, error) {
	f, err := m.look(again, true, show)
	if err != nil {
		return m.Read() // the careful way, which can do without some answers
	}
	return f, nil
}

func (m *mvWindows) look(again, health bool, show func(mvFacts)) (mvFacts, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if again {
		if err := lkRescan(); err != nil {
			return mvFacts{}, err
		}
	}
	type answer struct {
		rows []lkRow
		err  error
	}
	ask := func(space, class string, keys ...string) chan answer {
		c := make(chan answer, 1)
		go func() {
			rows, err := lkAsk(ctx, space, class, keys...)
			c <- answer{rows, err}
		}()
		return c
	}
	asked := []chan answer{
		ask(lkStorage, "MSFT_Disk", "Number", "FriendlyName", "SerialNumber", "UniqueId", "BusType", "Size", "LogicalSectorSize", "PartitionStyle", "HealthStatus", "IsBoot", "IsSystem", "IsOffline", "IsReadOnly", "IsClustered"),
		ask(lkStorage, "MSFT_Partition", "DiskNumber", "PartitionNumber", "Offset", "Size", "GptType", "MbrType", "Guid", "DriveLetter", "AccessPaths", "IsBoot", "IsSystem"),
		ask(lkStorage, "MSFT_Volume", "Path", "FileSystem", "FileSystemLabel", "Size", "SizeRemaining", "AllocationUnitSize"),
		ask(lkGeneral, "Win32_DiskDrive", "Index", "PNPDeviceID", "Model", "SerialNumber", "Size", "BytesPerSector"),
		ask(lkStorage, "MSFT_PhysicalDisk", "DeviceId", "BusType"),
	}
	// A Windows without BitLocker does not know the question.
	locked := ask(lkLocker, "Win32_EncryptableVolume", "DeviceID", "DriveLetter", "ProtectionStatus", "ConversionStatus")
	recovery := make(chan string, 1)
	go func() {
		said, _ := mvRun(ctx, "reagentc.exe", "/info")
		recovery <- said
	}()
	type names struct {
		list []string
		err  error
	}
	paged := make(chan names, 1)
	go func() {
		list, err := lkPageFiles(ctx)
		paged <- names{list, err}
	}()

	got := make([][]lkRow, len(asked))
	for i, c := range asked {
		select {
		case a := <-c:
			if a.err != nil {
				return mvFacts{}, a.err
			}
			got[i] = a.rows
		case <-ctx.Done():
			return mvFacts{}, ctx.Err()
		}
	}
	disks, err := lkJoin(got[0], got[1], got[2], got[3], got[4])
	if err != nil {
		return mvFacts{}, err
	}
	f := mvFacts{Computer: os.Getenv("COMPUTERNAME"), Letter: strings.ToUpper(vmNonEmpty(os.Getenv("SystemDrive"), "C:")[:1]), UEFI: replFirmware() == "uefi", RecDisk: -1, Disks: disks, Physical: lkPhysical(bhThisHardware())}
	if permIsNativeVHDBoot() {
		f.Block = "This Windows runs from a virtual disk file, which this version cannot move."
	}
	if moved := m.Moved(); moved != nil {
		f.OldID = moved.OldID
	}
	if j, err := m.Shifting(); err == nil && j != nil {
		f.Hold = j.Hold
	}
	emit := func() {
		if show != nil {
			show(mvCheckDisks(lkCopy(f)))
		}
	}
	emit()

	type report struct {
		at    int
		check hpCheck
	}
	reports, waiting := make(chan report, len(disks)), 0
	patience := time.After(hpPatience)
	if health {
		for i := range f.Disks {
			i, d := i, f.Disks[i]
			waiting++
			go func() { reports <- report{i, hpReadDrive(d.Number, d.Bus, d.Device)} }()
		}
	}
	select {
	case a := <-locked:
		if a.err == nil {
			lkProtect(&f, a.rows)
		}
	case <-ctx.Done():
		return mvFacts{}, ctx.Err()
	}
	select {
	case p := <-paged:
		if p.err != nil {
			return mvFacts{}, p.err
		}
		lkPaged(&f, p.list)
	case <-ctx.Done():
		return mvFacts{}, ctx.Err()
	}
	select {
	case said := <-recovery:
		lkRecover(&f, said)
	case <-ctx.Done():
		return mvFacts{}, ctx.Err()
	}
	m.dynamicVolumes(f.Disks)
	mvFindCopies(&f)
	emit()
	for late := false; waiting > 0 && !late; {
		select {
		case r := <-reports:
			waiting--
			check := r.check
			f.Disks[r.at].Check = &check
			hpWindows(&check, f.Disks[r.at].Health)
			if waiting > 0 && len(reports) == 0 {
				emit()
			}
		case <-patience:
			late = true
		}
	}
	for i := range f.Disks {
		if f.Disks[i].Check == nil { // no answer, as from a broken drive
			none := hpEmpty()
			hpWindows(&none, f.Disks[i].Health)
			f.Disks[i].Check = &none
		}
	}
	return mvCheckDisks(f), nil
}

// fresh is what must be true right before a change to one partition: asked
// anew, after Windows looked at the drives again.
func (m *mvWindows) fresh() (mvFacts, error) {
	f, err := m.look(true, false, nil)
	if err != nil {
		return m.Read()
	}
	return f, nil
}
