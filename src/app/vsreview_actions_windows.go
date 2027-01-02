package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RegLoadKey may replay logs. Inspect a private, disposable snapshot only,
// never mount the file that the active copy is writing.
func vsReviewHive(ctx context.Context, stage string) (out vsShares, err error) {
	path := filepath.Join(stage, `Windows\System32\config\SYSTEM`)
	if err = vsCheckPlainPath(path); err != nil {
		return
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return
	}
	root := filepath.Join(os.TempDir(), fmt.Sprintf("SIMM-check-%x", id))
	w, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return out, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return out, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err = windows.CreateDirectory(w, &sa); err != nil {
		return
	}
	defer func() {
		if e := os.RemoveAll(root); e != nil {
			err = errors.New("could not remove the private settings snapshot")
		}
	}()
	temp := filepath.Join(root, `Windows\System32\config\SYSTEM`)
	if err = os.MkdirAll(filepath.Dir(temp), 0700); err != nil {
		return
	}
	ptr, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return out, e
	}
	h, e := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if e != nil {
		return out, e
	}
	src := os.NewFile(uintptr(h), path)
	defer src.Close()
	before, e := src.Stat()
	if e != nil {
		return out, e
	}
	if !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > 512<<20 {
		return out, errors.New("invalid settings snapshot")
	}
	dst, e := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return out, e
	}
	_, e = io.CopyN(dst, src, before.Size())
	closeErr := dst.Close()
	if e != nil {
		return out, e
	}
	if closeErr != nil {
		return out, closeErr
	}
	after, e := os.Stat(path)
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return out, errors.New("settings changed during the check")
	}
	if err = ctx.Err(); err != nil {
		return
	}
	return vsStagedShares(root)
}

func (v *vsReview) shares(ctx context.Context) error {
	p := vsSystemPair(v.plan)
	if p == nil || vsGuardPair(*p, os.Getenv("SystemDrive")) != nil {
		return errors.New("Cannot verify the staged Windows folder.")
	}
	src, e := vsSourceShares(v.plan.Source)
	if e != nil {
		return errors.New("Cannot read the original share settings. Check Remote Registry access.")
	}
	staged, e := vsReviewHive(ctx, p.Dest)
	if e != nil {
		return errors.New("Cannot check the copied share settings. Retry after the current pass.")
	}
	return v.compareShares(src, staged)
}

func (v *vsReview) compareShares(src, staged vsShares) error {
	state := "Different"
	if p := vsSystemPair(v.plan); p != nil && vsReviewPending(*p) {
		state = "Pending"
	}
	for name, def := range src.Definitions {
		key := strings.ToUpper(name)
		path := ""
		for _, s := range def {
			if len(s) > 5 && strings.EqualFold(s[:5], "Path=") {
				path = s[5:]
			}
		}
		label := name + "  " + path
		switch {
		case staged.Definitions[name] == nil:
			v.record("Shares", label, state, "Missing from the staged Windows settings.", nil)
		case !reflect.DeepEqual(def, staged.Definitions[name]):
			v.record("Shares", label, state, "Share settings or path differ.", nil)
		case src.Permissions[key] == "":
			v.record("Shares", label, "Not checked", "Missing source share permissions.", nil)
		case staged.Permissions[key] != src.Permissions[key]:
			v.record("Shares", label, state, "Share permissions differ.", nil)
		default:
			one := vsShares{map[string][]string{name: def}, map[string]string{key: src.Permissions[key]}}
			paths, e := vsSharePaths(v.plan, one, one)
			if e == nil && len(paths) == 0 {
				v.record("Shares", label, "Not copied", "Its drive stays on the old server.", nil)
				continue
			}
			if e != nil || len(paths) != 1 {
				v.record("Shares", label, "Not checked", "Share is outside the mapped volumes.", nil)
				continue
			}
			if vsCheckCopiedPath(v.plan, paths[0]) != nil {
				v.record("Shares", label, "Not checked", "Missing or redirected shared folder.", nil)
				continue
			}
			fi, e := os.Stat(paths[0])
			if e != nil || !fi.IsDir() {
				v.record("Shares", label, "Not checked", "Cannot confirm the destination folder.", nil)
				continue
			}
			v.record("Shares", label, "Match", "", nil)
		}
	}
	for name := range staged.Definitions {
		if src.Definitions[name] == nil {
			v.record("Shares", name, state, "Only in staged settings.", nil)
		}
	}
	for _, s := range []vsShares{src, staged} {
		for k := range s.Permissions {
			if src.Permissions[k] == staged.Permissions[k] {
				continue
			}
			found := false
			for n := range src.Definitions {
				if strings.EqualFold(k, n) {
					found = true
					break
				}
			}
			if !found {
				v.record("Shares", k, state, "Unmatched share permission entry.", nil)
			}
		}
	}
	return nil
}

func (v *vsReview) repair(ctx context.Context, a *application, fixes []vsFix) error {
	for _, f := range fixes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if a.vsCuttingOver(v.plan) || !vsReviewCurrent(v.plan, a.vsPlanCopy()) {
			return errors.New("Job changed. Run a new check.")
		}
		if err := v.repairOne(ctx, a, f); err != nil {
			v.record(f.pair.Letter, f.rel, "Not checked", err.Error(), nil)
			continue
		}
		v.record(f.pair.Letter, f.rel, "Repaired", "Permissions reapplied and verified.", nil)
	}
	return nil
}

// Pin each directory without following links or allowing renames. Re-read
// both permissions and destination file identity before a single write.
func (v *vsReview) repairOne(ctx context.Context, a *application, f vsFix) error {
	changed := errors.New("Item changed or unavailable. Run a new check.")
	a.volsync.mu.Lock()
	busy := a.volsync.running || a.volsync.verifying
	a.volsync.mu.Unlock()
	if busy || vsGuardPair(f.pair, os.Getenv("SystemDrive")) != nil {
		return changed
	}
	pin := func(root, rel string, write bool) (windows.Handle, windows.ByHandleFileInformation, func(), error) {
		var handles []windows.Handle
		closeAll := func() {
			for _, h := range handles {
				windows.CloseHandle(h)
			}
		}
		rels := []string{""}
		if rel != "" {
			for _, part := range strings.Split(rel, `\`) {
				if part == "" || part == "." || part == ".." {
					return 0, windows.ByHandleFileInformation{}, closeAll, changed
				}
				rels = append(rels, filepath.Join(rels[len(rels)-1], part))
			}
		}
		for i, item := range rels {
			last := i == len(rels)-1
			h, info, err := vsOpenItem(root, item, last && write, vsShareRW)
			if err != nil {
				return 0, info, closeAll, changed
			}
			handles = append(handles, h)
			if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
				return 0, info, closeAll, changed
			}
			if last {
				return h, info, closeAll, nil
			}
		}
		return 0, windows.ByHandleFileInformation{}, closeAll, changed
	}
	s, _, closeS, e := pin(vsReviewSource(v.plan, f.pair, ""), f.rel, false)
	defer closeS()
	if e != nil {
		return e
	}
	d, di, closeD, e := pin(f.pair.Dest, f.rel, true)
	defer closeD()
	if e != nil || vsReviewIdentity(di) != f.identity || di.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 && di.NumberOfLinks != 1 {
		return changed
	}
	x, e1 := vsReviewKey(s)
	y, e2 := vsReviewKey(d)
	if e1 != nil || e2 != nil || vsReviewHash(x) != f.from || vsReviewHash(y) != f.to {
		return changed
	}
	if a.vsCuttingOver(v.plan) {
		return changed
	}
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	if ctx.Err() != nil || a.volsync.review != v || a.volsync.running || a.volsync.verifying || !vsReviewCurrent(v.plan, a.volsync.plan) {
		return changed
	}
	if _, err := vsCheckObject(s, d, true); err != nil {
		return errors.New("Could not apply and verify permissions. Recheck this item.")
	}
	return nil
}
