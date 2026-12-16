//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The swap's renames in Windows Recovery (rule 215) must not stop on a root
// folder whose permissions refuse them, or on a file something still holds.
// A plain rename is tried first; when Windows refuses it, the swap uses the
// backup and restore privileges Windows Recovery's SYSTEM account holds (a
// rename through a handle opened for backup ignores the folder's
// permissions), then as a last step gives Administrators and SYSTEM full
// control of the entry and the folder it moves into. In-use errors are
// waited out for up to swapInUseFor. Nothing is ever deleted or copied.

const swapInUseFor = 30 * time.Second

var swapPrivilegesOnce sync.Once

func init() {
	swapRename = swapRenameHard
}

func swapEnablePrivileges() {
	swapPrivilegesOnce.Do(func() {
		var token windows.Token
		if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token) != nil {
			return
		}
		defer token.Close()
		for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege", "SeTakeOwnershipPrivilege"} {
			var luid windows.LUID
			if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid) != nil {
				continue
			}
			tp := windows.Tokenprivileges{PrivilegeCount: 1}
			tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
			_ = windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil)
		}
	})
}

func swapIsInUse(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

func swapIsDenied(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD)
}

// swapRenameHard renames from to to, taking over refusals and waiting out
// in-use errors.
func swapRenameHard(from, to string) error {
	deadline := time.Now().Add(swapInUseFor)
	tookOver := false
	for {
		err := os.Rename(from, to)
		if err == nil {
			return nil
		}
		if swapIsDenied(err) {
			swapEnablePrivileges()
			if bErr := swapRenameBackup(from, to); bErr == nil {
				return nil
			}
			if !tookOver {
				tookOver = true
				swapGrantFull(from)
				swapGrantFull(filepath.Dir(from))
				swapGrantFull(filepath.Dir(to))
				continue
			}
			return err
		}
		if swapIsInUse(err) && time.Now().Before(deadline) {
			time.Sleep(2 * time.Second)
			continue
		}
		return err
	}
}

// swapRenameBackup renames through a handle opened with backup semantics,
// which the restore privilege lets past the entry's own permissions.
func swapRenameBackup(from, to string) error {
	p, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.SYNCHRONIZE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	name, err := windows.UTF16FromString(to)
	if err != nil {
		return err
	}
	// FILE_RENAME_INFO: Flags (4 bytes, padded to 8), RootDirectory,
	// FileNameLength in bytes, then the name.
	const head = int(unsafe.Sizeof(uintptr(0))) * 2
	nameBytes := (len(name) - 1) * 2
	buf := make([]byte, head+4+len(name)*2+8)
	*(*uint32)(unsafe.Pointer(&buf[head])) = uint32(nameBytes)
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[head+4])), len(name)), name)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, &buf[0], uint32(len(buf)))
}

// swapGrantFull makes Administrators the owner of path and adds full
// control for SYSTEM and Administrators to its permissions (inherited
// entries and the rest of the list are kept).
func swapGrantFull(path string) {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return
	}
	_ = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, admins, nil, nil, nil)
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return
	}
	old, _, _ := sd.DACL()
	entries := []windows.EXPLICIT_ACCESS{}
	for _, sid := range []*windows.SID{system, admins} {
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee:           windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_WELL_KNOWN_GROUP, TrusteeValue: windows.TrusteeValueFromSID(sid)},
		})
	}
	acl, err := windows.ACLFromEntries(entries, old)
	if err != nil {
		return
	}
	_ = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}
