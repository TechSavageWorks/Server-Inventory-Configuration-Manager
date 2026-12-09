//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"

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

func replScanSnapLinks(ctx context.Context, root string) ([]replSnapLink, error) {
	var links []replSnapLink
	var walk func(absDir, relPrefix string, depth int) error
	walk = func(absDir, relPrefix string, depth int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pattern, err := windows.UTF16PtrFromString(winLongPath(strings.TrimRight(absDir, `\`)) + `\*`)
		if err != nil {
			return err
		}
		var data windows.Win32finddata
		handle, err := windows.FindFirstFile(pattern, &data)
		if err != nil {
			if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_NO_MORE_FILES || err == windows.ERROR_ACCESS_DENIED {
				return nil
			}
			return err
		}
		defer windows.FindClose(handle)
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := windows.UTF16ToString(data.FileName[:])
			if name != "." && name != ".." && !replSkipLinkScanDir(depth, name) {
				full := strings.TrimRight(absDir, `\`) + `\` + name
				rel := name
				if relPrefix != "" {
					rel = relPrefix + `\` + name
				}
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
				} else if isDir {
					if err := walk(full, rel, depth+1); err != nil {
						return err
					}
				}
			}
			if err := windows.FindNextFile(handle, &data); err != nil {
				if err == windows.ERROR_NO_MORE_FILES {
					return nil
				}
				return err
			}
		}
	}
	if err := walk(root, "", 0); err != nil {
		return nil, err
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
		return false, false, false, err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND {
			return false, false, false, nil
		}
		return false, false, false, err
	}
	return (attrs & windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0, (attrs & windows.FILE_ATTRIBUTE_DIRECTORY) != 0, true, nil
}

func vsRemoveStageLinkTarget(dst string) error {
	p, err := windows.UTF16PtrFromString(winLongPath(dst))
	if err != nil {
		return err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND {
			return nil
		}
		return err
	}
	if attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
		_ = windows.SetFileAttributes(p, attrs&^windows.FILE_ATTRIBUTE_READONLY)
	}
	isDir := (attrs & windows.FILE_ATTRIBUTE_DIRECTORY) != 0
	isReparse := (attrs & windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0
	if isDir {
		if isReparse {
			return windows.RemoveDirectory(p)
		}
		return os.Remove(winLongPath(dst))
	}
	return os.Remove(winLongPath(dst))
}

func vsCreateStageLink(dst string, link replSnapLink) error {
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
