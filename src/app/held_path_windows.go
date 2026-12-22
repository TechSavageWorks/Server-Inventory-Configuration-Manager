//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Hold each ancestor without delete sharing to prevent directory renames.
// Windows needs write sharing on directories for handle-based file renames.
// Check each component and the final handle before using the file.
type heldLocalPath struct {
	file    *os.File
	parents []windows.Handle
}

func (p *heldLocalPath) Close() {
	if p.file != nil {
		p.file.Close()
		p.file = nil
	}
	for i := len(p.parents) - 1; i >= 0; i-- {
		windows.CloseHandle(p.parents[i])
	}
	p.parents = nil
}

func localFileAt(h windows.Handle, want string, directory bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory ||
		(!directory && info.NumberOfLinks != 1) {
		return errors.New("a local file or folder is redirected, linked, or has the wrong type")
	}
	// Check what Windows actually opened. Every parent has already been
	// opened without following reparse points and is still held.
	buf := make([]uint16, 512)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err == nil && n >= uint32(len(buf)) && n <= 32768 {
		buf = make([]uint16, n+1)
		n, err = windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	}
	if err != nil {
		return err
	}
	if n < uint32(len(buf)) {
		actual := windows.UTF16ToString(buf[:n])
		if strings.EqualFold(actual, winLongPath(want)) || matchesShortDirectory(actual, want, directory) {
			return nil
		}
	}
	return errors.New("the opened file or folder does not match its expected local path")
}

// Windows can supply an 8.3 user folder in TEMP. Expand only the directory
// portion, while it is held, and require the very same normalized path.
// Never expand an alternative file name or accept an unverified suffix.
func matchesShortDirectory(actual, want string, directory bool) bool {
	folder, name := want, ""
	if !directory {
		folder, name = filepath.Dir(want), filepath.Base(want)
	}
	if !strings.Contains(folder, "~") {
		return false
	}
	p, err := windows.UTF16PtrFromString(winLongPath(folder))
	if err != nil {
		return false
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return false
	}
	expanded := windows.UTF16ToString(buf[:n])
	if name != "" {
		expanded += string(os.PathSeparator) + name
	}
	return strings.EqualFold(actual, expanded)
}

func holdLocalPath(name string, directory bool, access, share uint32) (*heldLocalPath, error) {
	path, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || !filepath.IsAbs(path) || strings.Contains(path[2:], ":") {
		return nil, errors.New("choose a local folder without links or alternate streams")
	}
	root := volume + string(os.PathSeparator)
	drive, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	if windows.GetDriveType(drive) == windows.DRIVE_REMOTE {
		return nil, errors.New("choose a local drive")
	}
	held := &heldLocalPath{}
	defer func() {
		if held.file == nil {
			held.Close()
		}
	}()
	parts := strings.Split(strings.TrimPrefix(path, root), string(os.PathSeparator))
	current := root
	for i, part := range parts {
		last := i == len(parts)-1
		current = filepath.Join(current, part)
		flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
		wantAccess, wantShare := access, share
		if !last || directory {
			flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
			if !last {
				wantAccess = windows.FILE_READ_ATTRIBUTES
				wantShare = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
			}
			wantAccess |= windows.FILE_TRAVERSE
		}
		ptr, err := windows.UTF16PtrFromString(winLongPath(current))
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(ptr, wantAccess, wantShare, nil, windows.OPEN_EXISTING, flags, 0)
		if err != nil {
			return nil, &os.PathError{Op: "open", Path: current, Err: err}
		}
		if err = localFileAt(h, current, !last || directory); err != nil {
			windows.CloseHandle(h)
			return nil, fmt.Errorf("check %s: %w", current, err)
		}
		if last {
			held.file = os.NewFile(uintptr(h), current)
		} else {
			held.parents = append(held.parents, h)
		}
	}
	return held, nil
}

func holdLocalFolder(path string) (*heldLocalPath, error) {
	return holdLocalPath(path, true, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
}

// The application may still be writing a log while the bundle is prepared.
func supportOpen(path string, directory bool) (*os.File, func(), error) {
	share := uint32(windows.FILE_SHARE_READ)
	if !directory {
		share |= windows.FILE_SHARE_WRITE
	}
	held, err := holdLocalPath(path, directory, windows.GENERIC_READ, share)
	if err != nil {
		return nil, nil, err
	}
	return held.file, held.Close, nil
}
