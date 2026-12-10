//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func winLongPath(path string) string {
	if path == "" || strings.HasPrefix(path, `\\`) {
		return path
	}
	if len(path) >= 2 && path[1] == ':' {
		return `\\?\` + path
	}
	return path
}

const (
	winFindExInfoBasic       = 1
	winFindExSearchNameMatch = 0
	winFindFirstExLargeFetch = 2
	replSnapLinksMaxDepth    = 128
)

var (
	snapLinksKernel32    = windows.NewLazySystemDLL("kernel32.dll")
	procFindFirstFileExW = snapLinksKernel32.NewProc("FindFirstFileExW")
)

func winFindFirstFast(pattern *uint16, data *windows.Win32finddata) (windows.Handle, error) {
	if procFindFirstFileExW.Find() == nil {
		r1, _, e1 := procFindFirstFileExW.Call(
			uintptr(unsafe.Pointer(pattern)),
			uintptr(winFindExInfoBasic),
			uintptr(unsafe.Pointer(data)),
			uintptr(winFindExSearchNameMatch),
			0,
			uintptr(winFindFirstExLargeFetch),
		)
		h := windows.Handle(r1)
		if h != windows.InvalidHandle {
			return h, nil
		}
		if e1 != windows.ERROR_INVALID_PARAMETER {
			return windows.InvalidHandle, e1
		}
	}
	return windows.FindFirstFile(pattern, data)
}

func replScanSnapLinks(ctx context.Context, root string) ([]replSnapLink, error) {
	vsEnableBackupRestorePrivileges()
	type scanFrame struct {
		abs   string
		rel   string
		depth int
	}
	stack := []scanFrame{{abs: root, rel: "", depth: 0}}
	var links []replSnapLink
	for len(stack) > 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		frame := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		pattern, err := windows.UTF16PtrFromString(winLongPath(strings.TrimRight(frame.abs, `\`)) + `\*`)
		if err != nil {
			return nil, err
		}
		var data windows.Win32finddata
		handle, err := winFindFirstFast(pattern, &data)
		if err != nil {
			if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_NO_MORE_FILES || err == windows.ERROR_ACCESS_DENIED || err == windows.ERROR_PATH_NOT_FOUND {
				continue
			}
			return nil, err
		}
		var subdirs []scanFrame
		var scanErr error
		for {
			if ctx.Err() != nil {
				scanErr = ctx.Err()
				break
			}
			name := windows.UTF16ToString(data.FileName[:])
			if name != "." && name != ".." {
				rel := name
				if frame.rel != "" {
					rel = frame.rel + `\` + name
				}
				if !replSkipLinkScanDir(rel) {
					full := strings.TrimRight(frame.abs, `\`) + `\` + name
					isDir := (data.FileAttributes & windows.FILE_ATTRIBUTE_DIRECTORY) != 0
					isReparse := (data.FileAttributes & windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0
					if isReparse {
						// Never recurse into a reparse directory; read only the
						// link record itself from the shadow copy.
						tag := data.Reserved0
						if tag == ntfsReparseTagMountPoint || tag == ntfsReparseTagSymlink || tag == 0 {
							link, keep, err := readWinReparseLink(full, rel, isDir, data.FileAttributes)
							if err == nil && keep {
								links = append(links, link)
							}
						}
					} else if isDir && frame.depth < replSnapLinksMaxDepth {
						subdirs = append(subdirs, scanFrame{abs: full, rel: rel, depth: frame.depth + 1})
					}
				}
			}
			if err := windows.FindNextFile(handle, &data); err != nil {
				if err != windows.ERROR_NO_MORE_FILES && err != windows.ERROR_ACCESS_DENIED {
					scanErr = err
				}
				break
			}
		}
		_ = windows.FindClose(handle)
		if scanErr != nil {
			return nil, scanErr
		}
		for i := len(subdirs) - 1; i >= 0; i-- {
			stack = append(stack, subdirs[i])
		}
	}
	return links, nil
}

func readWinReparseLink(fullPath, rel string, isDir bool, attrs uint32) (replSnapLink, bool, error) {
	p, err := windows.UTF16PtrFromString(winLongPath(fullPath))
	if err != nil {
		return replSnapLink{}, false, err
	}
	handle, err := windows.CreateFile(
		p,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return replSnapLink{}, false, err
	}
	defer windows.CloseHandle(handle)
	buf := make([]byte, ntfsMaxReparseBufferBytes)
	var returned uint32
	if err := windows.DeviceIoControl(handle, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &buf[0], uint32(len(buf)), &returned, nil); err != nil {
		return replSnapLink{}, false, err
	}
	link, keep, err := parseNTFSReparseBuffer(buf[:returned], isDir)
	if err != nil || !keep {
		return replSnapLink{}, false, err
	}
	link.Path = rel
	link.Hidden = (attrs & windows.FILE_ATTRIBUTE_HIDDEN) != 0
	link.System = (attrs & windows.FILE_ATTRIBUTE_SYSTEM) != 0
	return link, true, nil
}

func vsStageEntryInfo(path string) (reparse, isDir, exists bool, err error) {
	p, err := windows.UTF16PtrFromString(winLongPath(path))
	if err != nil {
		return false, false, false, fmt.Errorf("inspect %s: %w", path, err)
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND {
			return false, false, false, nil
		}
		return false, false, false, fmt.Errorf("inspect %s: %w", path, err)
	}
	return (attrs & windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0, (attrs & windows.FILE_ATTRIBUTE_DIRECTORY) != 0, true, nil
}

func vsStageLinkMatches(dst string, want replSnapLink) bool {
	p, err := windows.UTF16PtrFromString(winLongPath(dst))
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return false
	}
	isDir := (attrs & windows.FILE_ATTRIBUTE_DIRECTORY) != 0
	got, keep, err := readWinReparseLink(dst, want.Path, isDir, attrs)
	if err != nil || !keep {
		return false
	}
	return got.Kind == want.Kind && got.Dir == want.Dir && got.Relative == want.Relative && strings.EqualFold(got.Target, want.Target)
}

func vsDeleteWithBackupSemantics(p *uint16) error {
	vsEnableBackupRestorePrivileges()
	h, err := windows.CreateFile(
		p,
		windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	type fileDispositionInfo struct {
		DeleteFile byte
	}
	info := fileDispositionInfo{DeleteFile: 1}
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
}

func vsRemoveStageLinkTarget(dst string) error {
	longDst := winLongPath(dst)
	p, err := windows.UTF16PtrFromString(longDst)
	if err != nil {
		return fmt.Errorf("remove %s: %w", dst, err)
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND {
			return nil
		}
		return fmt.Errorf("remove %s: %w", dst, err)
	}
	if attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
		_ = windows.SetFileAttributes(p, attrs&^windows.FILE_ATTRIBUTE_READONLY)
	}
	isDir := (attrs & windows.FILE_ATTRIBUTE_DIRECTORY) != 0
	isReparse := (attrs & windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0
	var remErr error
	if isDir && isReparse {
		remErr = windows.RemoveDirectory(p)
	} else {
		remErr = os.Remove(longDst)
	}
	if remErr != nil && (errors.Is(remErr, windows.ERROR_ACCESS_DENIED) || os.IsPermission(remErr)) {
		if berr := vsDeleteWithBackupSemantics(p); berr == nil {
			return nil
		}
	}
	if remErr != nil {
		return fmt.Errorf("remove %s: %w", dst, remErr)
	}
	return nil
}

func vsCreateStageLink(dst string, link replSnapLink) error {
	vsEnableBackupRestorePrivileges()
	longDst := winLongPath(dst)
	switch link.Kind {
	case "junction":
		if err := os.Mkdir(longDst, 0700); err != nil {
			return fmt.Errorf("create junction directory %s: %w", dst, err)
		}
		buf, err := buildNTFSJunctionBuffer(link.Target, link.Print)
		if err != nil {
			_ = os.Remove(longDst)
			return err
		}
		p, err := windows.UTF16PtrFromString(longDst)
		if err != nil {
			_ = os.Remove(longDst)
			return err
		}
		handle, err := windows.CreateFile(
			p,
			windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
			0,
		)
		if err != nil {
			_ = os.Remove(longDst)
			return fmt.Errorf("open junction %s: %w", dst, err)
		}
		var returned uint32
		devErr := windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &returned, nil)
		windows.CloseHandle(handle)
		if devErr != nil {
			_ = os.Remove(longDst)
			return fmt.Errorf("set junction target on %s: %w", dst, devErr)
		}
	case "symlink":
		dstPtr, err := windows.UTF16PtrFromString(longDst)
		if err != nil {
			return err
		}
		target := link.Target
		if !link.Relative && link.Print != "" && target == "" {
			target = link.Print
		}
		targetPtr, err := windows.UTF16PtrFromString(target)
		if err != nil {
			return err
		}
		var flags uint32
		if link.Dir {
			flags |= windows.SYMBOLIC_LINK_FLAG_DIRECTORY
		}
		if err := windows.CreateSymbolicLink(dstPtr, targetPtr, flags); err != nil {
			if serr, ok := err.(syscall.Errno); ok {
				return fmt.Errorf("create symlink %s -> %s: %w (code %d)", dst, target, err, serr)
			}
			return fmt.Errorf("create symlink %s -> %s: %w", dst, target, err)
		}
	default:
		return fmt.Errorf("unsupported link kind %q", link.Kind)
	}
	if link.Hidden || link.System {
		if p, err := windows.UTF16PtrFromString(longDst); err == nil {
			if attrs, err := windows.GetFileAttributes(p); err == nil {
				if link.Hidden {
					attrs |= windows.FILE_ATTRIBUTE_HIDDEN
				}
				if link.System {
					attrs |= windows.FILE_ATTRIBUTE_SYSTEM
				}
				_ = windows.SetFileAttributes(p, attrs)
			}
		}
	}
	return nil
}
