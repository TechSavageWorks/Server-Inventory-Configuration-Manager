//go:build windows

package main

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Use the same device inquiry as the receiver. The Windows installation,
// its agent certificate and the partition table all travel with the copy.
func (replWindowsPlatform) bootDeviceID() string {
	info, ok := replBootDiskInfo()
	if !ok {
		return ""
	}
	return info.deviceID()
}

// bootDiskID is the same device without its size (rule 692), so a disk that
// was only made larger stays the same one.
func (replWindowsPlatform) bootDiskID() string {
	info, ok := replBootDiskInfo()
	if !ok {
		return ""
	}
	return info.diskID()
}

func (d vmWindowsDiskInfo) diskID() string {
	if d.Size <= 0 {
		return ""
	}
	d.Size, d.SectorSize = 1, 1
	return d.deviceID()
}

func replBootDiskInfo() (vmWindowsDiskInfo, bool) {
	numbers, err := vmVolumeDiskNumbers(os.Getenv("SystemRoot"))
	if err != nil || len(numbers) != 1 {
		return vmWindowsDiskInfo{}, false
	}
	handle, err := vmOpenDiskHandle(numbers[0], false)
	if err != nil {
		return vmWindowsDiskInfo{}, false
	}
	defer windows.CloseHandle(handle)
	info, err := vmQueryDiskInfo(handle, numbers[0])
	return info, err == nil
}

var procGetSystemFirmwareTable = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemFirmwareTable")

// machineID identifies this computer, not its disk (rule 687). It reads the
// SMBIOS table Windows keeps in memory; nothing is started for it.
func (replWindowsPlatform) machineID() string {
	const rsmb = 0x52534D42 // 'RSMB'
	size, _, _ := procGetSystemFirmwareTable.Call(rsmb, 0, 0, 0)
	if size < 8 || size > 1<<20 {
		return ""
	}
	buf := make([]byte, size)
	got, _, _ := procGetSystemFirmwareTable.Call(rsmb, 0, uintptr(unsafe.Pointer(&buf[0])), size)
	if got == 0 || got > size {
		return ""
	}
	return replSMBIOSMachine(buf[:got])
}

// Hyper-V can supply a unique SCSI device name even when the serial is
// empty. Keep existing serial pins unchanged. A GPT or MBR identity would
// identify the data we are copying, not the device receiving it.
func (d vmWindowsDiskInfo) deviceID() string {
	if d.Serial != "" || d.naa == "" || d.Size <= 0 {
		return pfDeviceID(d.Serial, d.Vendor, d.Product, d.Size, d.SectorSize)
	}
	return vrHash([]any{"naa", d.naa, strings.TrimSpace(d.Vendor), strings.TrimSpace(d.Product), d.Size, d.SectorSize})
}

func vmQueryDeviceNAA(handle windows.Handle) string {
	const storageDeviceIdProperty = 2
	query := [12]byte{storageDeviceIdProperty} // PropertyStandardQuery
	var buf [4096]byte
	n, err := vmDeviceIoControl(handle, ioctlStorageQueryProperty, query[:], buf[:])
	if err != nil || n > uint32(len(buf)) {
		return ""
	}
	return vmDeviceNAA(buf[:n])
}

// vmDeviceNAA parses STORAGE_DEVICE_ID_DESCRIPTOR and its variable-length
// STORAGE_IDENTIFIER entries (ntddstor.h). Accept only one device-associated
// binary 128-bit NAA-6. Vendor strings and port names can be shared.
func vmDeviceNAA(buf []byte) string {
	const (
		codeBinary  = 1
		typeNAA     = 3
		assocDevice = 0
		header      = 16 // offset of STORAGE_IDENTIFIER.Identifier
	)
	le := binary.LittleEndian
	if len(buf) < 16 || le.Uint32(buf) != 16 || le.Uint32(buf[4:]) != uint32(len(buf)) {
		return ""
	}
	count := le.Uint32(buf[8:])
	entry := buf[12:]
	var found string
	for ; count > 0; count-- {
		if len(entry) < header {
			return ""
		}
		length, next := int(le.Uint16(entry[8:])), int(le.Uint16(entry[10:]))
		// Windows may end the list with zero or a stride to the end of
		// the descriptor. Never follow a stride into the current value.
		if count == 1 && next == 0 {
			next = len(entry)
		}
		if length == 0 || next < header+length || next > len(entry) || (count == 1 && next != len(entry)) {
			return ""
		}
		if le.Uint32(entry[4:]) == typeNAA && le.Uint32(entry[12:]) == assocDevice {
			if found != "" || le.Uint32(entry) != codeBinary || length != 16 || entry[header]>>4 != 6 {
				return ""
			}
			found = hex.EncodeToString(entry[header : header+length])
		}
		entry = entry[next:]
	}
	return found
}
