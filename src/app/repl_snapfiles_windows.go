//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

var vsBackupPrivOnce sync.Once

// vsEnableBackupRestorePrivileges enables SeBackupPrivilege and
// SeRestorePrivilege on the current process token (best effort, pure Win32)
// so shadow-copy reads and staged system-drive writes/links honor the same
// backup/restore rights that robocopy /B uses across restricted NTFS ACLs.
func vsEnableBackupRestorePrivileges() {
	vsBackupPrivOnce.Do(func() {
		var token windows.Token
		if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
			return
		}
		defer token.Close()
		for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege"} {
			p, err := windows.UTF16PtrFromString(name)
			if err != nil {
				continue
			}
			var luid windows.LUID
			if err := windows.LookupPrivilegeValue(nil, p, &luid); err != nil {
				continue
			}
			tp := windows.Tokenprivileges{
				PrivilegeCount: 1,
				Privileges: [1]windows.LUIDAndAttributes{{
					Luid:       luid,
					Attributes: windows.SE_PRIVILEGE_ENABLED,
				}},
			}
			_ = windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil)
		}
	})
}

func vsOpenSnapDestFile(dest string) (*os.File, error) {
	file, err := os.OpenFile(dest, os.O_RDWR|os.O_CREATE, 0666)
	if err == nil {
		return file, nil
	}
	if !os.IsPermission(err) {
		return nil, err
	}
	vsEnableBackupRestorePrivileges()
	longDest := winLongPath(dest)
	if p, perr := windows.UTF16PtrFromString(longDest); perr == nil {
		if attrs, aerr := windows.GetFileAttributes(p); aerr == nil && attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
			_ = windows.SetFileAttributes(p, attrs&^windows.FILE_ATTRIBUTE_READONLY)
		}
		h, cerr := windows.CreateFile(
			p,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ,
			nil,
			windows.OPEN_ALWAYS,
			windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_BACKUP_SEMANTICS,
			0,
		)
		if cerr == nil {
			return os.NewFile(uintptr(h), dest), nil
		}
	}
	_ = os.Chmod(dest, 0666)
	return os.OpenFile(dest, os.O_RDWR|os.O_CREATE, 0666)
}

func replOpenSnapSourceWindows(path string) (replSnapSourceFile, os.FileInfo, error) {
	vsEnableBackupRestorePrivileges()
	p, err := windows.UTF16PtrFromString(winLongPath(path))
	if err != nil {
		return nil, nil, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_SEQUENTIAL_SCAN,
		0,
	)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return nil, nil, os.ErrNotExist
		}
		return nil, nil, err
	}
	file := os.NewFile(uintptr(h), path)
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		file.Close()
		if err == nil {
			err = errors.New("not a file")
		}
		return nil, nil, err
	}
	return file, info, nil
}

// The agent's shadow copy of one drive for reading files in use (rule
// 208): one volume, non-persistent, auto-release, copy type, released by
// Close; never deleted by hand (rule 35).
func init() {
	replSnapOpenFile = replOpenSnapSourceWindows
	replSnapOpener = func(drive string) (string, func(), error) {
		mount, err := windows.UTF16PtrFromString(drive + `:\`)
		if err != nil {
			return "", nil, err
		}
		buffer := make([]uint16, 64)
		if err := windows.GetVolumeNameForVolumeMountPoint(mount, &buffer[0], uint32(len(buffer))); err != nil {
			return "", nil, fmt.Errorf("drive %s: is not a volume of this server: %w", drive, err)
		}
		volume := windows.UTF16ToString(buffer)
		if strings.EqualFold(drive+":", os.Getenv("SystemDrive")) {
			// Rule 483: the settings changed last, such as shares made
			// read-only for the final copy, belong in this shadow copy.
			if err := snapSettingsWritten(mvFlushRegistry); err != nil {
				return "", nil, fmt.Errorf("could not take a shadow copy of %s: %w", drive+":", err)
			}
		}
		set, err := vssCreateSnapshotSet([]string{volume})
		if err != nil {
			return "", nil, fmt.Errorf("could not take a shadow copy of %s: %w", drive+":", err)
		}
		device := set.Devices[volume]
		if device == "" {
			set.Close()
			if reason := set.Failed[volume]; reason != nil {
				return "", nil, fmt.Errorf("could not take a shadow copy of %s: %w", drive+":", reason)
			}
			return "", nil, fmt.Errorf("could not take a shadow copy of %s", drive+":")
		}
		if !strings.HasPrefix(device, `\\?\`) {
			device = `\\?\GLOBALROOT` + device
		}
		return device, func() { set.Close() }, nil
	}
}
