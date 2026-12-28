package continuousrepl

import (
	"os"
	"syscall"
)

func openExclusive(path string, create bool) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	disposition := uint32(syscall.OPEN_EXISTING)
	if create {
		disposition = syscall.CREATE_NEW
	}
	// No sharing. Closing the handle (including process exit) releases it.
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		disposition, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// Windows flushes the opened file handle via File.Sync. Directory entry
// durability across power loss still needs independent NTFS qualification.
func syncDirectory(string) error { return nil }
