package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
func vsDescriptorKey(sd *windows.SECURITY_DESCRIPTOR) (string, error) {
	if sd == nil || !sd.IsValid() {
		return "", errors.New("invalid security information")
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return "", errors.New("missing owner")
	}
	group, _, err := sd.Group()
	if err != nil || group == nil {
		return "", errors.New("missing group")
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		return "", err
	}
	key := owner.String() + "/" + group.String() + fmt.Sprintf("/%x/", ctrl&0x3c14)
	for _, get := range []func() (*windows.ACL, bool, error){sd.DACL, sd.SACL} {
		acl, _, err := get()
		if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
			return "", err
		}
		if acl == nil {
			key += "nil/"
			continue
		}
		key += fmt.Sprintf("%d:", acl.AceCount)
		for i := uint32(0); i < uint32(acl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(acl, i, &ace); err != nil {
				return "", err
			}
			key += string(unsafe.Slice((*byte)(unsafe.Pointer(ace)), ace.Header.AceSize))
		}
	}
	runtime.KeepAlive(sd)
	return key, nil
}

func vsOpenSecurity(path string, write bool) (windows.Handle, windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	w, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, info, err
	}
	access := uint32(windows.READ_CONTROL | windows.ACCESS_SYSTEM_SECURITY | windows.FILE_READ_ATTRIBUTES)
	if write {
		access |= windows.WRITE_OWNER | windows.WRITE_DAC
	}
	h, err := windows.CreateFile(w, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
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
	equal := func() (bool, error) {
		got, err := windows.GetSecurityInfo(dst, windows.SE_FILE_OBJECT, vsSecurityMask)
		if err != nil {
			return false, err
		}
		k, err := vsDescriptorKey(got)
		return k == key, err
	}
	if ok, err := equal(); err != nil || ok {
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
	mask := uint32(vsSecurityMask)
	if ctrl&windows.SE_DACL_PROTECTED != 0 {
		mask |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	} else {
		mask |= windows.UNPROTECTED_DACL_SECURITY_INFORMATION
	}
	if ctrl&windows.SE_SACL_PROTECTED != 0 {
		mask |= windows.PROTECTED_SACL_SECURITY_INFORMATION
	} else {
		mask |= windows.UNPROTECTED_SACL_SECURITY_INFORMATION
	}
	ok, _, err := vsSetObjectSecurity.Call(uintptr(dst), uintptr(mask), uintptr(unsafe.Pointer(want)))
	runtime.KeepAlive(want)
	if ok == 0 {
		return err
	}
	if same, err := equal(); err != nil {
		return err
	} else if !same {
		return errors.New("owner, group, access or auditing rules still differ")
	}
	return nil
}

func vsCheckTree(ctx context.Context, p vsPair, source, rel string, count *int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	from, to := filepath.Join(source, rel), filepath.Join(p.Dest, rel)
	s, si, err := vsOpenSecurity(from, false)
	if err != nil {
		return fmt.Errorf("read original %s: %w", from, err)
	}
	defer windows.CloseHandle(s)
	d, di, err := vsOpenSecurity(to, true)
	if err != nil {
		return fmt.Errorf("open copy %s: %w", to, err)
	}
	defer windows.CloseHandle(d)
	const kind = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT
	if si.FileAttributes&kind != di.FileAttributes&kind {
		return fmt.Errorf("different file or link type at %s", to)
	}
	if err = vsCheckObject(s, d, di.NumberOfLinks <= 1 || di.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0); err != nil {
		return fmt.Errorf("%s: %w", to, err)
	}
	*count++
	if si.FileAttributes&kind != windows.FILE_ATTRIBUTE_DIRECTORY {
		return nil
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		child := filepath.Join(rel, e.Name())
		switch strings.ToLower(e.Name()) {
		case "system volume information", "$recycle.bin", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
			continue
		}
		if p.System && vsIsSystemExcludedPath(child) {
			continue
		}
		if err := vsCheckTree(ctx, p, source, child, count); err != nil {
			return err
		}
	}
	return nil
}
