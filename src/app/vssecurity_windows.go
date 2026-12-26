package main

import (
	"context"
	"encoding/hex"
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
var vsGetObjectSecurity = windows.NewLazySystemDLL("advapi32.dll").NewProc("GetKernelObjectSecurity")
var vsSetObjectSecurity = windows.NewLazySystemDLL("advapi32.dll").NewProc("SetKernelObjectSecurity")

const vsSecurityMask = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | windows.SACL_SECURITY_INFORMATION

const vsShareRW = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE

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

// vsSDFromWindows reads a descriptor into the comparison model (rule 301):
// owner, group, control bits and both lists, each entry's type, flags and
// raw body, independent of self-relative offsets, padding and spare space.
func vsSDFromWindows(sd *windows.SECURITY_DESCRIPTOR) (vsSD, error) {
	var out vsSD
	if sd == nil || !sd.IsValid() {
		return out, errors.New("invalid security information")
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return out, errors.New("missing owner")
	}
	group, _, err := sd.Group()
	if err != nil || group == nil {
		return out, errors.New("missing group")
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		return out, err
	}
	out.Owner, out.Group, out.Control = owner.String(), group.String(), uint16(ctrl)
	for part, get := range []func() (*windows.ACL, bool, error){sd.DACL, sd.SACL} {
		acl, _, err := get()
		if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
			return out, err
		}
		if acl == nil {
			continue
		}
		list := &vsACL{}
		for i := uint32(0); i < uint32(acl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(acl, i, &ace); err != nil {
				return out, err
			}
			raw := unsafe.Slice((*byte)(unsafe.Pointer(ace)), ace.Header.AceSize)
			list.Entries = append(list.Entries, vsACE{Type: ace.Header.AceType, Flags: ace.Header.AceFlags, Body: hex.EncodeToString(raw[4:])})
		}
		if part == 0 {
			out.DACL = list
		} else {
			out.SACL = list
		}
	}
	runtime.KeepAlive(sd)
	return out, nil
}

// vsHandleFixer is vsFixSecurity's backend on two open handles: the old
// server's item (read) and the copy (read and written).
type vsHandleFixer struct {
	src, dst windows.Handle
	raw      *windows.SECURITY_DESCRIPTOR
}

func vsReadHandleSD(h windows.Handle) (*windows.SECURITY_DESCRIPTOR, vsSD, error) {
	sd, err := vsStoredSecurity(h)
	if err != nil {
		return nil, vsSD{}, err
	}
	m, err := vsSDFromWindows(sd)
	return sd, m, err
}

// vsStoredSecurity reads the descriptor as the volume stores it.
// GetSecurityInfo returns another view of it: for a list without the
// automatically-inherited bit it works out again which entries are
// inherited, and differently once the auditing changes. A repair written
// from that view never ended equal (rule 438).
func vsStoredSecurity(h windows.Handle) (*windows.SECURITY_DESCRIPTOR, error) {
	size := uint32(1024)
	for try := 0; ; try++ {
		buffer := make([]uint64, (size+7)/8) // a descriptor must be aligned
		ok, _, err := vsGetObjectSecurity.Call(uintptr(h), uintptr(vsSecurityMask), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)*8), uintptr(unsafe.Pointer(&size)))
		if ok != 0 {
			return (*windows.SECURITY_DESCRIPTOR)(unsafe.Pointer(&buffer[0])), nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || size > 1<<20 || try == 4 {
			return nil, err
		}
	}
}

func (f *vsHandleFixer) ReadSource() (vsSD, error) {
	raw, m, err := vsReadHandleSD(f.src)
	f.raw = raw
	return m, err
}

func (f *vsHandleFixer) ReadCopy() (vsSD, error) {
	_, m, err := vsReadHandleSD(f.dst)
	return m, err
}

// Apply writes the chosen parts of the old server's descriptor onto the
// copy's handle with SetKernelObjectSecurity, which never walks the tree.
// The protected bits travel in the descriptor's control (honoured by this
// write, as by SetFileSecurity); merge sets SE_*_AUTO_INHERIT_REQ for the
// lists in parts, a plain write clears them so the entries are stored as
// given.
func (f *vsHandleFixer) Apply(want vsSD, parts vsSDParts, merge bool) error {
	if f.raw == nil {
		return errors.New("the old server's permissions were not read")
	}
	var request windows.SECURITY_DESCRIPTOR_CONTROL
	if merge {
		if parts&vsPartDACL != 0 {
			request |= windows.SE_DACL_AUTO_INHERIT_REQ
		}
		if parts&vsPartSACL != 0 {
			request |= windows.SE_SACL_AUTO_INHERIT_REQ
		}
	}
	if merge && parts&vsPartSACL != 0 && vsNoAuditing(want) {
		if err := f.applyNoAuditing(want); err != nil {
			return err
		}
		if parts &^= vsPartSACL; parts == 0 {
			return nil
		}
		request &^= windows.SE_SACL_AUTO_INHERIT_REQ
	}
	if err := f.raw.SetControl(windows.SE_DACL_AUTO_INHERIT_REQ|windows.SE_SACL_AUTO_INHERIT_REQ, request); err != nil {
		return err
	}
	var mask uint32
	if parts&vsPartOwner != 0 {
		mask |= windows.OWNER_SECURITY_INFORMATION
	}
	if parts&vsPartGroup != 0 {
		mask |= windows.GROUP_SECURITY_INFORMATION
	}
	if parts&vsPartDACL != 0 {
		mask |= windows.DACL_SECURITY_INFORMATION
	}
	if parts&vsPartSACL != 0 {
		mask |= windows.SACL_SECURITY_INFORMATION
	}
	if mask == 0 {
		return nil
	}
	ok, _, err := vsSetObjectSecurity.Call(uintptr(f.dst), uintptr(mask), uintptr(unsafe.Pointer(f.raw)))
	runtime.KeepAlive(f.raw)
	if ok == 0 {
		return fmt.Errorf("permissions could not be written: %w", err)
	}
	return nil
}

// applyNoAuditing removes the copy's auditing without blocking the parent
// folder's. Windows does that only for an inheriting write of a descriptor
// that holds no auditing list at all: with a list that is there but empty,
// as an item has whose auditing was removed, the copy ends up blocked.
func (f *vsHandleFixer) applyNoAuditing(want vsSD) error {
	none, err := windows.NewSecurityDescriptor()
	if err != nil {
		return err
	}
	request := windows.SECURITY_DESCRIPTOR_CONTROL(windows.SE_SACL_AUTO_INHERIT_REQ)
	if vsSDAutoParts(want)&vsPartDACL != 0 {
		request |= windows.SE_DACL_AUTO_INHERIT_REQ
	}
	if err := none.SetControl(windows.SE_DACL_AUTO_INHERIT_REQ|windows.SE_SACL_AUTO_INHERIT_REQ, request); err != nil {
		return err
	}
	if err := windows.SetKernelObjectSecurity(f.dst, windows.SACL_SECURITY_INFORMATION, none); err != nil {
		return fmt.Errorf("auditing could not be removed: %w", err)
	}
	return nil
}

// vsSDHashOfHandle is an open item's comparison hash (rule 301), or a
// marker that never matches when its security cannot be read.
func vsSDHashOfHandle(h windows.Handle) string {
	_, m, err := vsReadHandleSD(h)
	if err != nil {
		return "!" + err.Error()
	}
	return vsSDHash(m)
}

func vsOpenSecurity(path string, write bool) (windows.Handle, windows.ByHandleFileInformation, error) {
	return vsOpenWithSharing(path, write, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
}
func vsOpenWithSharing(path string, write bool, sharing uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	return vsOpenFlags(path, write, sharing, windows.FILE_FLAG_OPEN_REPARSE_POINT)
}

// vsOpenItem opens one item of a drive (rel is empty for its top folder)
// without following a link. The top folder is the exception: a copy is
// often a volume mounted in a folder, and without following, Windows opens
// that folder on this computer's own drive instead of the volume's top
// folder, so the moved drive kept the owner and permissions it got when it
// was formatted (lab, 2026-12-22, rule 377).
func vsOpenItem(root, rel string, write bool, sharing uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	if rel == "" || rel == "." {
		return vsOpenFlags(root, write, sharing, 0)
	}
	return vsOpenWithSharing(filepath.Join(root, rel), write, sharing)
}

func vsOpenFlags(path string, write bool, sharing, link uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	w, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, info, err
	}
	access := uint32(windows.READ_CONTROL | windows.ACCESS_SYSTEM_SECURITY | windows.FILE_READ_ATTRIBUTES)
	if write {
		access |= windows.WRITE_OWNER | windows.WRITE_DAC
	}
	h, err := windows.CreateFile(w, access, sharing, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|link, 0)
	if err != nil {
		return 0, info, err
	}
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		windows.CloseHandle(h)
		return 0, info, err
	}
	return h, info, nil
}

// vsCheckObject compares one item's security with the old server's and,
// when repair is allowed, gives the copy exactly the old server's security
// and reads it back (vsFixSecurity, rule 301). fixed says it was put right.
func vsCheckObject(src, dst windows.Handle, repair bool) (fixed bool, err error) {
	return vsFixSecurity(&vsHandleFixer{src: src, dst: dst}, repair)
}

// vsApplySourceSecurity gives one copied item the old server's security
// (files written from a shadow copy; a drive's top folder when rel is empty).
func vsApplySourceSecurity(source, dest, rel string) (bool, error) {
	var fixed bool
	err := vsSecuritySession(func() error {
		s, _, err := vsOpenItem(source, rel, false, vsShareRW)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(s)
		d, di, err := vsOpenItem(dest, rel, true, vsShareRW)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(d)
		fixed, err = vsCheckObject(s, d, di.NumberOfLinks <= 1 || di.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0)
		return err
	})
	return fixed, err
}

func vsCheckTree(ctx context.Context, p vsPair, source, rel string, count *int) error {
	return vsCheckTreeSince(ctx, p, source, rel, count, time.Time{}, nil)
}

// vsSecurityWarn, when set, takes a security difference the check could not
// put right instead of failing on it. Only callers outside the live
// cutover may set it (the live cutover pauses on what is left, rule 301).
var vsSecurityWarn func(string)

type vsFoldersKey struct{}

// vsWithFoldersOnly makes a walk compare folders only: the live cutover
// with a usable comparison of every item from before (rule 301) checks
// every folder and, separately, the files the journal names after it.
func vsWithFoldersOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, vsFoldersKey{}, true)
}

func vsFoldersOnlyOf(ctx context.Context) bool {
	v, _ := ctx.Value(vsFoldersKey{}).(bool)
	return v
}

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
	if p.System && vsIsAlias(source, rel) {
		return nil // no pass copies it (rule 474)
	}
	tolerant := !since.IsZero() && changed != nil && rel != ""
	cutoff := since.Add(-vsChangedSlack)
	from, to := filepath.Join(source, rel), filepath.Join(p.Dest, rel)
	s, si, err := vsOpenItem(source, rel, false, vsShareRW)
	if err != nil {
		if tolerant && vsGone(err) {
			*changed++
			return nil
		}
		return fmt.Errorf("read original %s: %w", from, err)
	}
	defer windows.CloseHandle(s)
	d, di, err := vsOpenItem(p.Dest, rel, true, vsShareRW)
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
	fixed, err := vsCheckObject(s, d, di.NumberOfLinks <= 1 || di.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0)
	if fixed {
		vsMeterOf(ctx).Fixed()
	}
	if err != nil {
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
		if vsFoldersOnlyOf(ctx) && !e.IsDir() {
			continue // rule 301: files are covered by the sweep and the journal
		}
		if err := vsCheckTreeIn(ctx, p, source, child, count, since, changed, write); err != nil {
			return err
		}
	}
	return nil
}

// vsDescriptorKey is the comparison key in four parts (owner, group,
// access, auditing) for the review list; the same exact comparison as
// vsSDKey (rule 301).
func vsDescriptorKey(sd *windows.SECURITY_DESCRIPTOR) ([4]string, error) {
	m, err := vsSDFromWindows(sd)
	if err != nil {
		return [4]string{}, err
	}
	c := vsSDCanonOf(m)
	return [4]string{c.Owner, c.Group, c.DACL.key(), c.SACL.key()}, nil
}

// vsSnapSecurity gives files written from a shadow copy (which carries
// their contents only) the old server's security exactly (rule 301). The
// security is read from the live item: opening only to read its security
// is allowed even while a program holds the file open. A failure is
// returned for the first item; the permission check finds any left.
func vsSnapSecurity(source string, p vsPair, rels []string) (fixed int, err error) {
	for _, rel := range rels {
		ok, e := vsApplySourceSecurity(source, p.Dest, rel)
		if e != nil {
			if vsGone(e) {
				continue
			}
			if err == nil {
				err = fmt.Errorf("%s: %w", rel, e)
			}
			continue
		}
		if ok {
			fixed++
		}
	}
	return fixed, err
}
