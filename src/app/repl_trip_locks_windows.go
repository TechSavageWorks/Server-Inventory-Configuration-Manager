//go:build windows

package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

var errCopiedLocks = errors.New("verify all saved share descriptors, the destination boot and the grant before admitting any client")

// Never infer trustees from account names or from the read-only mask.
// Reject ambiguous names, paths and descriptors before any permission write.
func tripShareSet(locks []replShareLock) (map[string]replShareLock, bool) {
	if len(locks) == 0 {
		return nil, false
	}
	byName := make(map[string]replShareLock, len(locks))
	for _, l := range locks {
		key := strings.ToUpper(l.Name)
		vol := filepath.VolumeName(l.Path)
		if _, exists := byName[key]; exists || !ffShareNameOK(l.Name) || !replShareLockable(l.Name, 0) ||
			windowsAliasPart(l.Name) != "" || !filepath.IsAbs(l.Path) || len(vol) != 2 || len(l.Path) <= 3 ||
			filepath.Clean(l.Path) != l.Path || strings.ContainsRune(l.Path, 0) ||
			l.SDDL == "" || !strings.Contains(l.SDDL, "D:") {
			return nil, false
		}
		for _, part := range strings.Split(l.Path[3:], "\\") {
			if windowsAliasPart(part) != "" {
				return nil, false
			}
		}
		if _, err := windows.SecurityDescriptorFromString(l.SDDL); err != nil {
			return nil, false
		}
		byName[key] = l
	}
	return byName, true
}

// Order in NetShareEnum is not stable. Every path and complete descriptor
// must match, including owner, group, trustee, mask and ACE order.
func tripSameShares(got, want []replShareLock) bool {
	if len(got) != len(want) {
		return false
	}
	m, ok := tripShareSet(want)
	if !ok {
		return false
	}
	for _, l := range got {
		k := strings.ToUpper(l.Name)
		if expected, found := m[k]; !found || l != expected {
			return false
		}
		delete(m, k)
	}
	return len(m) == 0
}

func tripRestoreOnce(ctx context.Context, saved, expected []replShareLock, read func() ([]replShareLock, error), reserve func() error, change func(replShareLock) error, flush func() error) error {
	if ctx.Err() != nil || !tripSameShares(saved, expected) {
		return errCopiedLocks
	}
	frozen := append([]replShareLock(nil), expected...)
	for i := range frozen {
		frozen[i].SDDL = replShareReadOnlySDDL(frozen[i].SDDL)
	}
	same := func(want []replShareLock) bool {
		if ctx.Err() != nil {
			return false
		}
		got, e := read()
		return e == nil && tripSameShares(got, want) && ctx.Err() == nil
	}
	if !same(frozen) || reserve() != nil {
		return errCopiedLocks
	}
	for i, l := range expected {
		if !same(frozen) || change(l) != nil {
			return errCopiedLocks
		}
		frozen[i] = l
	}
	if !same(expected) || flush() != nil || !same(expected) {
		return errCopiedLocks
	}
	return nil
}

func (p replWindowsPlatform) restoreCopiedShares(ctx context.Context, dir string, parcel bootParcel, saved []replShareLock) error {
	g := parcel.Grant
	if !parcel.valid() || !parcel.matchesShares(saved) || !g.fresh(time.Now()) || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return errCopiedLocks
	}
	expected := append([]replShareLock(nil), saved...)
	file := filepath.Join(dir, "startup-shares-"+nativeHash(g)+".intent")
	return tripRestoreOnce(ctx, saved, expected, p.ShareLocks,
		func() error {
			if !g.fresh(time.Now()) {
				return errCopiedLocks
			}
			return tripSave(file, map[string]string{"grant": nativeHash(g), "original": nativeHash(expected)})
		},
		func(l replShareLock) error {
			if !g.fresh(time.Now()) {
				return errCopiedLocks
			}
			return rsSetShareSDDL(l.Name, l.SDDL, func(string) {})
		},
		func() error { return p.commitShareSettings(ctx, expected) })
}
