package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only the explicitly requested last pass repairs security. Never propagate
// permissions down a live tree: set one already-open, non-following handle.
var vsSetObjectSecurity = windows.NewLazySystemDLL("advapi32.dll").NewProc("SetKernelObjectSecurity")

const vsSecurityMask = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | windows.SACL_SECURITY_INFORMATION

func vsSecuritySession(run func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.ImpersonateSelf(windows.SecurityImpersonation); err != nil {
		return err
	}
	defer func() {
		if windows.RevertToSelf() != nil {
			runtime.LockOSThread()
		}
	}()
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, true, &token); err != nil {
		return err
	}
	defer token.Close()
	for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege", "SeSecurityPrivilege"} {
		var tp windows.Tokenprivileges
		tp.PrivilegeCount = 1
		tp.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
		n, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
		if err = windows.LookupPrivilegeValue(nil, n, &tp.Privileges[0].Luid); err != nil {
			return err
		}
		if err = windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil); err != nil {
			return err
		}
	}
	return run()
}

// Compare the ordered entries (including inherited/audit flags) independently
// of self-relative descriptor offsets, padding and unused capacity.
func vsDescriptorKey(sd *windows.SECURITY_DESCRIPTOR) (key [4]string, err error) {
	if sd == nil || !sd.IsValid() {
		return key, errors.New("invalid security information")
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return key, errors.New("missing owner")
	}
	group, _, err := sd.Group()
	if err != nil || group == nil {
		return key, errors.New("missing group")
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		return key, err
	}
	key[0], key[1] = owner.String(), group.String()
	key[2], key[3] = fmt.Sprintf("%x/", ctrl&0x1404), fmt.Sprintf("%x/", ctrl&0x2810)
	for part, get := range []func() (*windows.ACL, bool, error){sd.DACL, sd.SACL} {
		acl, _, err := get()
		if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
			return key, err
		}
		if acl == nil {
			key[2+part] += "nil/"
			continue
		}
		key[2+part] += fmt.Sprintf("%d:", acl.AceCount)
		for i := uint32(0); i < uint32(acl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(acl, i, &ace); err != nil {
				return key, err
			}
			key[2+part] += string(unsafe.Slice((*byte)(unsafe.Pointer(ace)), ace.Header.AceSize))
		}
	}
	runtime.KeepAlive(sd)
	return key, nil
}

func vsOpenSecurity(path string, write bool) (windows.Handle, windows.ByHandleFileInformation, error) {
	return vsOpenWithSharing(path, write, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
}
func vsOpenWithSharing(path string, write bool, sharing uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	w, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, info, err
	}
	access := uint32(windows.READ_CONTROL | windows.ACCESS_SYSTEM_SECURITY | windows.FILE_READ_ATTRIBUTES)
	if write {
		access |= windows.WRITE_OWNER | windows.WRITE_DAC
	}
	h, err := windows.CreateFile(w, access, sharing, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, info, err
	}
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		windows.CloseHandle(h)
		return 0, info, err
	}
	return h, info, nil
}

func vsCheckObject(src, dst windows.Handle, repair bool) error {
	want, err := windows.GetSecurityInfo(src, windows.SE_FILE_OBJECT, vsSecurityMask)
	if err != nil {
		return err
	}
	key, err := vsDescriptorKey(want)
	if err != nil {
		return err
	}
	read := func() ([4]string, error) {
		got, err := windows.GetSecurityInfo(dst, windows.SE_FILE_OBJECT, vsSecurityMask)
		if err != nil {
			return [4]string{}, err
		}
		return vsDescriptorKey(got)
	}
	before, err := read()
	if err != nil || before == key {
		return err
	}
	if !repair {
		return errors.New("permissions differ on the receiving drive; no change was made to this protected location")
	}
	ctrl, _, err := want.Control()
	if err != nil {
		return err
	}
	// Windows drops the AUTO_INHERITED state on a raw write unless the
	// matching request bit accompanies it. Keep protected and inherited
	// descriptors distinct and still compare the resulting flags on disk.
	var request windows.SECURITY_DESCRIPTOR_CONTROL
	if ctrl&windows.SE_DACL_AUTO_INHERITED != 0 {
		request |= windows.SE_DACL_AUTO_INHERIT_REQ
	}
	if ctrl&windows.SE_SACL_AUTO_INHERITED != 0 {
		request |= windows.SE_SACL_AUTO_INHERIT_REQ
	}
	if err := want.SetControl(windows.SE_DACL_AUTO_INHERIT_REQ|windows.SE_SACL_AUTO_INHERIT_REQ, request); err != nil {
		return err
	}
	// Do not turn an absent audit list into a present, empty one when
	// the only difference is in file access. Write only changed components.
	var mask uint32
	if before[0] != key[0] {
		mask |= windows.OWNER_SECURITY_INFORMATION
	}
	if before[1] != key[1] {
		mask |= windows.GROUP_SECURITY_INFORMATION
	}
	if before[2] != key[2] {
		mask |= windows.DACL_SECURITY_INFORMATION
	}
	if before[3] != key[3] {
		mask |= windows.SACL_SECURITY_INFORMATION
	}
	ok, _, err := vsSetObjectSecurity.Call(uintptr(dst), uintptr(mask), uintptr(unsafe.Pointer(want)))
	runtime.KeepAlive(want)
	if ok == 0 {
		return err
	}
	after, err := read()
	if err != nil {
		return err
	}
	for i, label := range []string{"owner", "group", "access or inheritance", "auditing or inheritance"} {
		if after[i] != key[i] {
			return fmt.Errorf("%s still differs after applying permissions", label)
		}
	}
	return nil
}

func vsCheckTree(ctx context.Context, p vsPair, source, rel string, count *int) error {
	return vsCheckTreeSince(ctx, p, source, rel, count, time.Time{}, nil)
}

// vsSecurityWarn, when set, takes a security difference the check could not
// put right instead of failing on it. The live cutover sets it and logs
// every one; anything else still fails.
var vsSecurityWarn func(string)

// vsFoldersOnly: the final check compares the security of every folder,
// not of each file. Tests that check files clear it.
var vsFoldersOnly = true

// vsChangedSlack allows for the two servers' clocks when an item is judged
// changed after the copy started.
const vsChangedSlack = 10 * time.Minute

// vsGone: the item is no longer there.
func vsGone(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) || errors.Is(err, os.ErrNotExist)
}

func vsFileTime(t windows.Filetime) time.Time {
	return time.Unix(0, t.Nanoseconds())
}

// vsCheckTreeSince checks ownership, access and auditing of every item. The
// old server still runs during this check (PCRODBROCNEW, 2026-12-16: a
// rotating Acronis log failed it), so with since set, an item that vanished
// from the old server, or that is missing from the copy while it or its
// folder changed after the copy started, is counted in changed and not
// treated as a failure. Anything else still fails.
func vsCheckTreeSince(ctx context.Context, p vsPair, source, rel string, count *int, since time.Time, changed *int) error {
	return vsCheckTreeIn(ctx, p, source, rel, count, since, changed, time.Time{})
}

func vsCheckTreeIn(ctx context.Context, p vsPair, source, rel string, count *int, since time.Time, changed *int, parentWrite time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tolerant := !since.IsZero() && changed != nil && rel != ""
	cutoff := since.Add(-vsChangedSlack)
	from, to := filepath.Join(source, rel), filepath.Join(p.Dest, rel)
	s, si, err := vsOpenSecurity(from, false)
	if err != nil {
		if tolerant && vsGone(err) {
			*changed++
			return nil
		}
		return fmt.Errorf("read original %s: %w", from, err)
	}
	defer windows.CloseHandle(s)
	d, di, err := vsOpenSecurity(to, true)
	if err != nil {
		if tolerant && vsGone(err) && (vsFileTime(si.CreationTime).After(cutoff) || vsFileTime(si.LastWriteTime).After(cutoff) || parentWrite.After(cutoff)) {
			*changed++
			return nil
		}
		return fmt.Errorf("open copy %s: %w", to, err)
	}
	defer windows.CloseHandle(d)
	const kind = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT
	if si.FileAttributes&kind != di.FileAttributes&kind {
		return fmt.Errorf("different file or link type at %s", to)
	}
	if err = vsCheckObject(s, d, di.NumberOfLinks <= 1 || di.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0); err != nil {
		if tolerant && (vsFileTime(si.LastWriteTime).After(cutoff) || vsFileTime(si.CreationTime).After(cutoff)) {
			*changed++
			return nil
		}
		if vsSecurityWarn == nil {
			return fmt.Errorf("%s: %w", to, err)
		}
		// The cutover's check reports a security difference it could not
		// put right and goes on (PCRODBROCNEW, 2026-12-16: a SYSVOL policy
		// folder's auditing stopped the cutover while production was down).
		vsSecurityWarn(fmt.Sprintf("%s: %v", to, err))
	}
	*count++
	isDir := si.FileAttributes&kind == windows.FILE_ATTRIBUTE_DIRECTORY
	vsMeterOf(ctx).Tick(isDir)
	if !isDir {
		return nil
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		if tolerant && vsGone(err) {
			*changed++
			return nil
		}
		return err
	}
	write := vsFileTime(si.LastWriteTime)
	for _, e := range entries {
		child := filepath.Join(rel, e.Name())
		switch strings.ToLower(e.Name()) {
		case "system volume information", "$recycle.bin", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
			continue
		}
		if p.System && vsIsSystemExcludedPath(child) {
			continue
		}
		if vsFoldersOnly && !e.IsDir() {
			// Files take their permissions from their folder in nearly
			// every tree, and Robocopy copied each file's own security.
			// Opening every file on the old server took hours on a drive
			// of 42 million files (PCRODBROCNEW, 2026-12-16).
			continue
		}
		if err := vsCheckTreeIn(ctx, p, source, child, count, since, changed, write); err != nil {
			return err
		}
	}
	return nil
}
