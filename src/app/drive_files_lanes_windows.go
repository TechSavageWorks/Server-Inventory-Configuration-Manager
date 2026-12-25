//go:build drivetoolkit

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Lanes asks the drives below the places whether they have a moving head
// (rule 465). It needs no rights and does not wake a drive.
func (flWindows) Lanes(places ...string) int {
	lanes := runtime.NumCPU()
	if lanes > 8 {
		lanes = 8
	}
	for _, place := range places {
		root, _ := flVolume(place)
		if strings.HasPrefix(root, `\\`) && !strings.HasPrefix(root, `\\?\`) {
			if lanes > 4 { // a share: most of the time goes to waiting for it
				lanes = 4
			}
		} else if !flNoHead(root) {
			return 1
		}
	}
	return lanes
}

// flNoHead says whether a volume lies on nothing but solid-state drives.
func flNoHead(root string) bool {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil || root == "" {
		return false
	}
	name := make([]uint16, 64)
	if windows.GetVolumeNameForVolumeMountPoint(p, &name[0], uint32(len(name))) != nil {
		return false
	}
	h, err := flAskOnly(strings.TrimSuffix(windows.UTF16ToString(name), `\`))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	extents := make([]byte, 8+24*64)
	if _, err := vmDeviceIoControl(h, ioctlVolumeGetVolumeDiskExtents, nil, extents); err != nil {
		return false
	}
	n := int(binary.LittleEndian.Uint32(extents))
	for i := 0; i < n && i < 64; i++ {
		if !flSolid(int(binary.LittleEndian.Uint32(extents[8+24*i:]))) {
			return false
		}
	}
	return n > 0
}

func flAskOnly(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

func flSolid(disk int) bool {
	h, err := flAskOnly(fmt.Sprintf(`\\.\PhysicalDrive%d`, disk))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	const queryProperty = 0x002D1400
	ask := func(property uint32) (yes, known bool) {
		in, out := make([]byte, 12), make([]byte, 12) // DEVICE_SEEK_PENALTY_DESCRIPTOR, DEVICE_TRIM_DESCRIPTOR
		binary.LittleEndian.PutUint32(in, property)
		var got uint32
		err := windows.DeviceIoControl(h, queryProperty, &in[0], uint32(len(in)), &out[0], uint32(len(out)), &got, nil)
		return out[8] != 0, err == nil && got >= 9
	}
	if penalty, known := ask(7); known {
		return !penalty
	}
	trim, known := ask(8)
	return known && trim
}

var flFlushEx = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtFlushBuffersFileEx")

// flCanSettle says whether a place is on a drive of this computer that keeps
// a journal. There one flush at the end makes everything before it last.
func flCanSettle(place string) bool {
	root, _ := flVolume(place)
	p, err := windows.UTF16PtrFromString(root)
	if err != nil || root == "" || windows.GetDriveType(p) == windows.DRIVE_REMOTE || flFlushEx.Find() != nil {
		return false
	}
	kind := make([]uint16, windows.MAX_PATH)
	if windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &kind[0], uint32(len(kind))) != nil {
		return false
	}
	return windows.UTF16ToString(kind) == "NTFS"
}

// flPass hands everything of a file to its drive, without the wait until the
// drive has emptied its own cache. Settle asks for that once.
func flPass(h windows.Handle) error {
	const noSync = 2 // FLUSH_FLAGS_NO_SYNC, since Windows 8
	var status windows.IO_STATUS_BLOCK
	if code, _, _ := flFlushEx.Call(uintptr(h), noSync, 0, 0, uintptr(unsafe.Pointer(&status))); code != 0 {
		return windows.FlushFileBuffers(h)
	}
	return nil
}

// Settle writes one more file and waits for the drive to have it for good.
// The journal keeps its order, so all that Carry did before lasts as well.
func (flWindows) Settle(place string) error {
	if !flCanSettle(place) {
		return nil // Carry waited for each file
	}
	p, err := flLong(place + ".settle")
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.CREATE_NEW, windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		return err
	}
	var n uint32
	err = windows.WriteFile(h, []byte("done"), &n, nil)
	if err == nil {
		err = windows.FlushFileBuffers(h)
	}
	if e := windows.CloseHandle(h); err == nil {
		err = e
	}
	if err != nil {
		return errors.New("The new drive did not confirm that it has written everything: " + flWords(err))
	}
	return nil
}
