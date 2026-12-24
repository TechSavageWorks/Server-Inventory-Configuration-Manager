//go:build drivetoolkit

package main

// Asks a drive for its own health report (rule 442). Only questions, nothing
// is written to the drive.

import (
	"encoding/binary"
	"fmt"
	"time"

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
		i, number := i, disks[i].Number
		go func() { answers <- answer{i, hpReadDrive(number)} }()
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

func hpReadDrive(number int) hpCheck {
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
	return hpEmpty()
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
