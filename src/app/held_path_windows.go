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
	// followed: Windows followed a link or a network path to get here, so
	// the opened path cannot be compared with the asked one.
	followed bool
}

// errNotPlainLocalPath: the path is on a network share, behind a link, or
// otherwise not one plain local file or folder.
var errNotPlainLocalPath = errors.New("choose a local folder without links or alternate streams")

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
		return fmt.Errorf("a local file or folder is redirected, linked, or has the wrong type: %w", errNotPlainLocalPath)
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
	return fmt.Errorf("the opened file or folder does not match its expected local path: %w", errNotPlainLocalPath)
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

// holdLocalPath opens a plain local path as holdPlainPath does. An application
// kept on a network share, behind a folder link or on a deduplicated volume
// updates too, unless Stricter security is on (rule 372).
func holdLocalPath(name string, directory bool, access, share uint32) (*heldLocalPath, error) {
	held, err := holdPlainPath(name, directory, access, share)
	if err == nil || strictSecurity.Load() || !errors.Is(err, errNotPlainLocalPath) {
		return held, err
	}
	path, absErr := filepath.Abs(name)
	if absErr != nil {
		return nil, absErr
	}
	ptr, ptrErr := windows.UTF16PtrFromString(path)
	if ptrErr != nil {
		return nil, ptrErr
	}
	flags := uint32(0)
	if directory {
		flags = windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	h, openErr := windows.CreateFile(ptr, access, share, nil, windows.OPEN_EXISTING, flags, 0)
	if openErr != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: openErr}
	}
	file := os.NewFile(uintptr(h), path)
	if info, statErr := file.Stat(); statErr != nil || info.IsDir() != directory {
		file.Close()
		return nil, err
	}
	return &heldLocalPath{file: file, followed: true}, nil
}

func holdPlainPath(name string, directory bool, access, share uint32) (*heldLocalPath, error) {
	path, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || !filepath.IsAbs(path) || strings.Contains(path[2:], ":") {
		return nil, errNotPlainLocalPath
	}
	root := volume + string(os.PathSeparator)
	drive, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	if windows.GetDriveType(drive) == windows.DRIVE_REMOTE {
		return nil, fmt.Errorf("choose a local drive: %w", errNotPlainLocalPath)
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

// supportRoot is the application's data folder itself. A profile kept behind a
// folder link still makes a bundle; links inside the folder are never followed.
func supportRoot(root string) string {
	if !strictSecurity.Load() {
		if real, err := filepath.EvalSymlinks(root); err == nil {
			return real
		}
	}
	return root
}

// The application may still be writing a log while the bundle is prepared.
func supportOpen(path string, directory bool) (*os.File, func(), error) {
	share := uint32(windows.FILE_SHARE_READ)
	if !directory {
		share |= windows.FILE_SHARE_WRITE
	}
	held, err := holdPlainPath(path, directory, windows.GENERIC_READ, share)
	if err != nil {
		return nil, nil, err
	}
	return held.file, held.Close, nil
}
