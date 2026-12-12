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

func vsCheckPlainPath(path string) error {
	for {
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

func vsSharePaths(plan *vsPlan, src, copy vsShares) ([]string, error) {
	if !reflect.DeepEqual(src.Definitions, copy.Definitions) {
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
		if err := vsCheckPlainPath(path); err != nil {
			return 0, err
		}
		if fi, e := os.Stat(path); e != nil || !fi.IsDir() {
			return 0, fmt.Errorf("missing shared folder %s", path)
		}
	}
	return len(paths), nil
}
