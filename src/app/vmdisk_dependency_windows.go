package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Walk from the selected volume with each new component relative to an
// already open directory. Never follow junctions or symlinks. The final
// handle is the one the disk reader consumes, without reopening by name.
func openDiskDependency(path string) (*os.File, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(abs)
	root := volume + "\\"
	if volume == "" || !strings.HasPrefix(abs, root) || !vmLocalBackingName(abs[len(root):]) {
		return nil, errors.New("invalid disk dependency path")
	}
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	dir, err := windows.CreateFile(p, windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	defer func() { windows.CloseHandle(dir) }()
	parts := strings.Split(abs[len(root):], "\\")
	for index, part := range parts {
		last := index == len(parts)-1
		name, err := windows.NewNTUnicodeString(part)
		if err != nil {
			return nil, err
		}
		oa := windows.OBJECT_ATTRIBUTES{RootDirectory: dir, ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
		oa.Length = uint32(unsafe.Sizeof(oa))
		var result windows.IO_STATUS_BLOCK
		var handle windows.Handle
		access := uint32(windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
		mode := uint32(windows.FILE_DIRECTORY_FILE)
		if last {
			access = windows.FILE_GENERIC_READ
			mode = windows.FILE_NON_DIRECTORY_FILE
		}
		err = windows.NtCreateFile(&handle, access, &oa, &result, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_OPEN, mode|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
		if err != nil {
			return nil, &os.PathError{Op: "open disk dependency", Path: path, Err: err}
		}
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(handle, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (last && info.NumberOfLinks != 1) {
			windows.CloseHandle(handle)
			if err != nil {
				return nil, err
			}
			return nil, errors.New("disk dependencies cannot use links or reparse points")
		}
		if last {
			return os.NewFile(uintptr(handle), abs), nil
		}
		windows.CloseHandle(dir)
		dir = handle
	}
	return nil, errors.New("missing disk dependency")
}
