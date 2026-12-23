//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProbeStoredAgainstView(t *testing.T) {
	root := t.TempDir()
	view := func(h windows.Handle) (*windows.SECURITY_DESCRIPTOR, vsSD) {
		sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, vsSecurityMask)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := vsSDFromWindows(sd)
		return sd, m
	}
	show := func(name, path string) {
		h, _, err := vsOpenSecurity(path, false)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		r, rm, err := vsReadHandleSD(h)
		if err != nil {
			t.Fatal(err)
		}
		v, vm := view(h)
		t.Logf("%s\n  stored %04x %s\n  view   %04x %s", name, rm.Control, r, vm.Control, v)
	}
	kernel := func(path, sddl string, part windows.SECURITY_INFORMATION) error {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			return err
		}
		h, _, err := vsOpenSecurity(path, true)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		return windows.SetKernelObjectSecurity(h, part, sd)
	}
	named := func(path, sddl string, part windows.SECURITY_INFORMATION) error {
		sd, _ := windows.SecurityDescriptorFromString(sddl)
		d, _, _ := sd.DACL()
		s, _, _ := sd.SACL()
		return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, part, nil, nil, d, s)
	}
	const sacl, dacl = windows.SACL_SECURITY_INFORMATION, windows.DACL_SECURITY_INFORMATION
	err := vsSecuritySession(func() error {
		src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
		os.Mkdir(src, 0o700)
		show("source folder", src)
		os.Mkdir(filepath.Join(src, "aud"), 0o700)
		if err := named(filepath.Join(src, "aud"), "S:(AU;OICIFA;FA;;;WD)", sacl); err != nil {
			return err
		}
		if err := named(src, "D:(A;OICI;FR;;;WD)", dacl); err != nil {
			return err
		}
		show("source folder after a normal change", src)
		n := 0
		for _, parent := range []string{src, filepath.Join(src, "aud")} {
			for _, folder := range []bool{true, false} {
				for i, f := range []func(string) error{
					func(string) error { return nil },
					func(p string) error { return kernel(p, "S:(AU;SA;FA;;;WD)", sacl) },
					func(p string) error { return kernel(p, "S:P(AU;SA;FA;;;WD)", sacl) },
					func(p string) error { return named(p, "S:(AU;SA;FA;;;WD)", sacl) },
					func(p string) error { return named(p, "D:(A;;FR;;;BU)", dacl) },
					func(p string) error { return kernel(p, "D:P(A;;FA;;;BA)(A;;FA;;;SY)", dacl) },
					func(p string) error { return kernel(p, "D:(A;;FA;;;BA)(A;;FA;;;SY)", dacl) },
				} {
					n++
					p := filepath.Join(parent, fmt.Sprintf("i%02d", n))
					if folder {
						os.Mkdir(p, 0o700)
					} else {
						os.WriteFile(p, []byte("x"), 0o600)
					}
					if err := f(p); err != nil {
						return err
					}
					show(fmt.Sprintf("folder=%v case %d in %s", folder, i, filepath.Base(parent)), p)
				}
			}
		}
		out, err := exec.Command("robocopy.exe", src, dst, "/S", "/E", "/COPYALL", "/B", "/R:1", "/W:1", "/NP").CombinedOutput()
		t.Logf("robocopy %v\n%s", err, out)
		stored, viewed, items := 0, 0, 0
		return filepath.Walk(src, func(p string, _ os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(src, p)
			q := filepath.Join(dst, rel)
			a, _, err := vsOpenSecurity(p, false)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(a)
			b, _, err := vsOpenSecurity(q, false)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(b)
			items++
			ar, am, _ := vsReadHandleSD(a)
			br, bm, _ := vsReadHandleSD(b)
			_, av := view(a)
			_, bv := view(b)
			if d := vsSDDiff(am, bm); len(d) > 0 {
				stored++
				t.Logf("stored differs after robocopy %s: %v\n  %04x %s\n  %04x %s", rel, d, am.Control, ar, bm.Control, br)
			}
			if d := vsSDDiff(av, bv); len(d) > 0 {
				viewed++
				t.Logf("view differs after robocopy %s: %v", rel, d)
			}
			t.Logf("so far: %d items, stored %d, view %d", items, stored, viewed)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}
