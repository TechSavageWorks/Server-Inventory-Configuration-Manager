package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"unsafe"
)

// Persistent shares travel in the SYSTEM hive. Never publish a share on
// the receiving server while its original Windows is still running.
type vsShares struct {
	Definitions map[string][]string
	Permissions map[string]string
}

func vsReadShares(root registry.Key, control string) (vsShares, error) {
	out := vsShares{map[string][]string{}, map[string]string{}}
	k, err := registry.OpenKey(root, control+`\Services\LanmanServer\Shares`, registry.READ)
	if err != nil {
		return out, err
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return out, err
	}
	for _, name := range names {
		v, _, err := k.GetStringsValue(name)
		if err != nil {
			return out, err
		}
		out.Definitions[name] = v
	}
	sk, err := registry.OpenKey(k, "Security", registry.READ)
	if errors.Is(err, registry.ErrNotExist) && len(names) == 0 {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer sk.Close()
	names, err = sk.ReadValueNames(-1)
	if err != nil {
		return out, err
	}
	for _, name := range names {
		v, _, err := sk.GetBinaryValue(name)
		if err != nil {
			return out, err
		}
		if len(v) == 0 {
			return out, errors.New("empty share permissions")
		}
		out.Permissions[strings.ToUpper(name)] = string(v)
	}
	return out, nil
}

func vsSourceShares(host string) (vsShares, error) {
	if host == "" || strings.ContainsAny(host, "\\/") {
		return vsShares{}, errors.New("missing or invalid old server name")
	}
	k, err := registry.OpenRemoteKey(host, registry.LOCAL_MACHINE)
	if err != nil {
		return vsShares{}, fmt.Errorf("cannot read share settings on the old server through Remote Registry: %w", err)
	}
	defer k.Close()
	return vsReadShares(k, `SYSTEM\CurrentControlSet`)
}

func vsCheckPlainPath(path string) error { return vsCheckPlainBelow(path, "") }

// vsCheckPlainBelow checks path and the folders above it, up to but without
// top ("" for all of them).
func vsCheckPlainBelow(path, top string) error {
	for {
		if top != "" && strings.EqualFold(path, top) {
			return nil
		}
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		a, err := windows.GetFileAttributes(p)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("cannot verify a redirected folder at %s", path)
		}
		up := filepath.Dir(path)
		if up == path {
			return nil
		}
		path = up
	}
}

func vsStagedShares(stage string) (out vsShares, err error) {
	path := filepath.Join(stage, `Windows\System32\config\SYSTEM`)
	if err = vsCheckPlainPath(path); err != nil {
		return
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return
	}
	name := fmt.Sprintf("SIMMVerify%x", id)
	n, _ := windows.UTF16PtrFromString(name)
	file, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return out, e
	}
	dll := windows.NewLazySystemDLL("advapi32.dll")
	rc, _, _ := dll.NewProc("RegLoadKeyW").Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(file)))
	if rc != 0 {
		return out, fmt.Errorf("open copied Windows settings: %w", syscall.Errno(rc))
	}
	defer func() {
		rc, _, _ := dll.NewProc("RegUnLoadKeyW").Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(n)))
		if rc != 0 {
			err = fmt.Errorf("close copied Windows settings: %w", syscall.Errno(rc))
		}
	}()
	sel, e := registry.OpenKey(registry.LOCAL_MACHINE, name+`\Select`, registry.READ)
	if e != nil {
		return out, e
	}
	active, _, e := sel.GetIntegerValue("Default")
	sel.Close()
	if e != nil {
		return out, e
	}
	return vsReadShares(registry.LOCAL_MACHINE, fmt.Sprintf(`%s\ControlSet%03d`, name, active))
}

// vsShareSettings leaves out the Permissions value of each share. Windows
// changes that number by itself whenever a share's permissions are set, as the
// final copy does (rule 338), and doesn't use it. The permissions themselves
// are in the Security key and are compared on their own (rule 483).
func vsShareSettings(in map[string][]string) map[string][]string {
	out := make(map[string][]string, len(in))
	for name, values := range in {
		kept := []string{}
		for _, v := range values {
			if len(v) < 12 || !strings.EqualFold(v[:12], "Permissions=") {
				kept = append(kept, v)
			}
		}
		out[name] = kept
	}
	return out
}

// vsShareLeftOut says a share's folder is on a data drive that stays behind by
// choice (rule 750): the move goes on without it. SYSVOL and the other shares
// a role makes are never left behind quietly.
func vsShareLeftOut(plan *vsPlan, name, path string) bool {
	if vmRoleShareSkip[strings.ToLower(name)] {
		return false
	}
	for _, p := range plan.Pairs {
		if strings.EqualFold(p.Letter, path[:1]) {
			return p.Dest == "" && !p.System
		}
	}
	return false
}

func vsSharePaths(plan *vsPlan, src, copy vsShares) ([]string, error) {
	if !reflect.DeepEqual(vsShareSettings(src.Definitions), vsShareSettings(copy.Definitions)) {
		return nil, errors.New("share names, paths or settings differ from the old server")
	}
	if !reflect.DeepEqual(src.Permissions, copy.Permissions) {
		return nil, errors.New("share permissions differ from the old server")
	}
	var paths []string
	for name, values := range src.Definitions {
		var path string
		for _, v := range values {
			if len(v) >= 5 && strings.EqualFold(v[:5], "Path=") {
				path = v[5:]
			}
		}
		if src.Permissions[strings.ToUpper(name)] == "" {
			return nil, fmt.Errorf("missing permissions for share %s", name)
		}
		if len(path) < 3 || path[1:3] != `:\` || !filepath.IsAbs(path) || strings.Contains(path, "..") {
			return nil, fmt.Errorf("cannot verify the folder for share %s", name)
		}
		var dest string
		for _, p := range plan.Pairs {
			if strings.EqualFold(p.Letter, path[:1]) && p.Dest != "" {
				if p.System && vsIsSystemExcludedPath(path[3:]) {
					break
				}
				dest = filepath.Join(p.Dest, path[3:])
			}
		}
		if dest == "" && vsShareLeftOut(plan, name, path) {
			continue
		}
		if dest == "" {
			return nil, fmt.Errorf("share %s is outside the drives being copied", name)
		}
		paths = append(paths, dest)
	}
	return paths, nil
}

func vsVerifyShares(plan *vsPlan) (int, error) {
	src, err := vsSourceShares(plan.Source)
	if err != nil {
		return 0, err
	}
	copy, err := vsStagedShares(vsSystemPair(plan).Dest)
	if err != nil {
		return 0, err
	}
	paths, err := vsSharePaths(plan, src, copy)
	if err != nil {
		return 0, err
	}
	for _, path := range paths {
		real, err := vsStagedReal(plan, path)
		if err != nil {
			return 0, err
		}
		if err := vsCheckCopiedPath(plan, real); err != nil {
			return 0, err
		}
		if fi, e := os.Stat(real); e != nil || !fi.IsDir() {
			return 0, fmt.Errorf("missing shared folder %s", path)
		}
	}
	return len(paths), nil
}

// vsStagedReal follows the links in a copied path the way they will
// resolve after the switch. A domain controller's SCRIPTS share sits under
// SYSVOL\sysvol\<domain>, a junction to C:\Windows\SYSVOL\domain: in the
// copy that junction still names C:\, so it is read and mapped into the
// copy instead of followed on this computer (DEPOTMAINNEW, 2026-12-16).
// A link that leaves the copied drives, or any other kind of reparse
// point, is refused as before.
func vsStagedReal(plan *vsPlan, path string) (string, error) {
	for hops := 0; hops < 16; hops++ {
		var pair *vsPair
		rel := ""
		for i := range plan.Pairs {
			if r, ok := vsInside(path, plan.Pairs[i].Dest); ok {
				pair, rel = &plan.Pairs[i], r
				break
			}
		}
		if pair == nil {
			return "", fmt.Errorf("cannot verify %s: it is outside the drives being copied", path)
		}
		parts := strings.Split(rel, `\`)
		cur, next := pair.Dest, ""
		for i, part := range parts {
			if part == "" {
				continue
			}
			cur = filepath.Join(cur, part)
			ptr, err := windows.UTF16PtrFromString(cur)
			if err != nil {
				return "", err
			}
			attrs, err := windows.GetFileAttributes(ptr)
			if err != nil {
				return "", fmt.Errorf("%s: %w", cur, err)
			}
			if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
				continue
			}
			target, err := os.Readlink(cur)
			if err != nil || target == "" {
				return "", fmt.Errorf("cannot verify a redirected folder at %s", cur)
			}
			target = strings.TrimPrefix(target, `\??\`)
			var mapped string
			switch {
			case !filepath.IsAbs(target) && filepath.VolumeName(target) == "":
				mapped = filepath.Join(filepath.Dir(cur), target)
			case len(target) >= 3 && target[1:3] == `:\`:
				for _, p := range plan.Pairs {
					if p.Dest != "" && strings.EqualFold(p.Letter, target[:1]) {
						mapped = filepath.Join(p.Dest, target[3:])
					}
				}
			}
			if mapped == "" {
				return "", fmt.Errorf("cannot verify a redirected folder at %s: it points outside the drives being copied (%s)", cur, target)
			}
			next = filepath.Join(append([]string{mapped}, parts[i+1:]...)...)
			break
		}
		if next == "" {
			return cur, nil
		}
		path = next
	}
	return "", fmt.Errorf("too many links under %s", path)
}
