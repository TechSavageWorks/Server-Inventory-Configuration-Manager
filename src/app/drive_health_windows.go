//go:build drivetoolkit

package main

// Asks a drive for its own health report (rule 442). Only questions, nothing
// is written to the drive.

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ioctlStoragePredictFailure = 0x002D1100
	hpAdapterProtocol          = 49 // StorageAdapterProtocolSpecificProperty
	hpDeviceProtocol           = 50 // StorageDeviceProtocolSpecificProperty
	hpPatience                 = 10 * time.Second
)

// hpReadAll asks all drives at the same time. One that does not answer, as a
// broken one may, only stays unknown.
func hpReadAll(disks []mvDisk) {
	type answer struct {
		at    int
		check hpCheck
	}
	answers := make(chan answer, len(disks))
	for i := range disks {
		i, d := i, disks[i]
		go func() { answers <- answer{i, hpReadDrive(d.Number, d.Bus, d.Device)} }()
		empty := hpEmpty()
		disks[i].Check = &empty
	}
	limit := time.After(hpPatience)
wait:
	for range disks {
		select {
		case a := <-answers:
			disks[a.at].Check = &a.check
		case <-limit:
			break wait
		}
	}
	for i := range disks {
		hpWindows(disks[i].Check, disks[i].Health)
	}
}

// hpNote writes what the drives report about themselves into the log, so that a
// drive that gets worse during the work can be told from a bad connection.
func hpNote(log mvLog, when string, disks ...mvDisk) {
	disks = append([]mvDisk(nil), disks...)
	hpReadAll(disks)
	for _, d := range disks {
		log("Health of %s (disk %d) %s: %s.", mvDriveName(d), d.Number, when, hpLine(*d.Check))
	}
}

func hpReadDrive(number int, bus, device string) hpCheck {
	path, err := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\PhysicalDrive%d`, number))
	if err != nil {
		return hpEmpty()
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return hpEmpty()
	}
	defer windows.CloseHandle(h)
	for _, property := range []uint32{hpDeviceProtocol, hpAdapterProtocol} {
		for _, space := range []uint32{0, 0xFFFFFFFF} {
			if check, ok := hpNVMe(hpNVMeLog(h, property, space)); ok {
				return check
			}
		}
	}
	// STORAGE_PREDICT_FAILURE: a 4-byte yes or no, then the SMART data.
	out := make([]byte, 4+512)
	var n uint32
	if windows.DeviceIoControl(h, ioctlStoragePredictFailure, nil, 0, &out[0], uint32(len(out)), &n, nil) == nil && n >= 4 {
		if check, ok := hpSATA(out[4:n], binary.LittleEndian.Uint32(out) != 0); ok {
			return check
		}
	}
	if bus == "USB" {
		adapter := hpUSBParent(device)
		if check, ok := hpThrough(hpBridgeOf(adapter), func(a hpAsk) []byte { return hpSCSI(h, a) }); ok {
			return check
		}
		silent := hpEmpty()
		silent.Adapter = "unknown"
		if parts := strings.Split(adapter, `\\`); len(parts) > 1 {
			silent.Adapter = parts[1]
		}
		return silent
	}
	return hpEmpty()
}

var (
	hpConfig = windows.NewLazySystemDLL("cfgmgr32.dll")
	hpLocate = hpConfig.NewProc("CM_Locate_DevNodeW")
	hpParent = hpConfig.NewProc("CM_Get_Parent")
	hpName   = hpConfig.NewProc("CM_Get_Device_IDW")
)

// hpUSBParent finds the USB adapter a drive hangs on.
func hpUSBParent(device string) string {
	name, err := windows.UTF16PtrFromString(device)
	if err != nil || device == "" {
		return ""
	}
	var node uint32
	if r, _, _ := hpLocate.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(name)), 0); r != 0 {
		return ""
	}
	for up := 0; up < 3; up++ {
		if r, _, _ := hpParent.Call(uintptr(unsafe.Pointer(&node)), uintptr(node), 0); r != 0 {
			return ""
		}
		var id [201]uint16
		if r, _, _ := hpName.Call(uintptr(node), uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), 0); r != 0 {
			return ""
		}
		if text := windows.UTF16ToString(id[:]); strings.HasPrefix(strings.ToUpper(text), `USB\VID_`) {
			return text
		}
	}
	return ""
}

// hpSCSI sends one of hpThrough's commands to a USB adapter.
func hpSCSI(h windows.Handle, a hpAsk) []byte {
	const (
		ioctlSCSIPassThrough     = 0x0004D004
		head, sense, data, total = 56, 32, 56 + 32, 56 + 32 + 512
	)
	b := make([]byte, total) // SCSI_PASS_THROUGH, the sense data, the data
	binary.LittleEndian.PutUint16(b, head)
	b[6], b[7] = byte(len(a.CDB)), sense
	if a.Send == nil {
		b[8] = 1 // data comes in
	}
	binary.LittleEndian.PutUint32(b[12:], 512)
	binary.LittleEndian.PutUint32(b[16:], 5) // seconds
	binary.LittleEndian.PutUint64(b[24:], data)
	binary.LittleEndian.PutUint32(b[32:], head)
	copy(b[36:52], a.CDB)
	copy(b[data:], a.Send)
	var n uint32
	if windows.DeviceIoControl(h, ioctlSCSIPassThrough, &b[0], total, &b[0], total, &n, nil) != nil || b[2] != 0 {
		return nil // b[2] is the drive's status
	}
	return b[data:]
}

// hpNVMeLog asks for the health log with Windows' own NVMe pass-through.
func hpNVMeLog(h windows.Handle, property, space uint32) []byte {
	const head, protocol, length = 8, 40, 512
	b := make([]byte, head+protocol+length)
	for i, v := range []uint32{property, 0, // STORAGE_PROPERTY_QUERY, PropertyStandardQuery
		3, 2, 2, space, protocol, length} { // NVMe, a log page, page 2, where the data goes
		binary.LittleEndian.PutUint32(b[4*i:], v)
	}
	var n uint32
	if windows.DeviceIoControl(h, ioctlStorageQueryProperty, &b[0], uint32(len(b)), &b[0], uint32(len(b)), &n, nil) != nil || n < head+protocol {
		return nil
	}
	at, size := binary.LittleEndian.Uint32(b[head+16:]), binary.LittleEndian.Uint32(b[head+20:])
	if at < protocol || size < length || int(head+at+length) > len(b) {
		return nil
	}
	return b[head+at : head+at+length]
}
