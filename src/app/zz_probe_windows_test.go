//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestProbeSecurityWrites(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	show := func(h windows.Handle) string {
		sd, m, err := vsReadHandleSD(h)
		if err != nil {
			return err.Error()
		}
		return fmt.Sprintf("%04x sacl=%v %s", m.Control, m.SACL != nil, sd.String())
	}
	raw := func(h windows.Handle, mask uint32, set func(*windows.SECURITY_DESCRIPTOR)) func(windows.Handle) error {
		return func(d windows.Handle) error {
			sd, _, err := vsReadHandleSD(h)
			if err != nil {
				return err
			}
			set(sd)
			ok, _, err := vsSetObjectSecurity.Call(uintptr(d), uintptr(mask), uintptr(unsafe.Pointer(sd)))
			runtime.KeepAlive(sd)
			if ok == 0 {
				return err
			}
			return nil
		}
	}
	const req = windows.SE_DACL_AUTO_INHERIT_REQ | windows.SE_SACL_AUTO_INHERIT_REQ
	sddl := func(text string, mask windows.SECURITY_INFORMATION, bits windows.SECURITY_DESCRIPTOR_CONTROL) func(windows.Handle) error {
		return func(d windows.Handle) error {
			sd, err := windows.SecurityDescriptorFromString(text)
			if err != nil {
				return err
			}
			abs, err := sd.ToAbsolute()
			if err != nil {
				return err
			}
			if err := abs.SetControl(req, bits); err != nil {
				return err
			}
			return windows.SetKernelObjectSecurity(d, mask, abs)
		}
	}
	err := vsSecuritySession(func() error {
		for _, folder := range []bool{true, false} {
			n := 0
			mk := func(root string) windows.Handle {
				path := filepath.Join(root, fmt.Sprintf("i%d", n))
				if folder {
					os.Mkdir(path, 0o700)
				} else {
					os.WriteFile(path, []byte("x"), 0o600)
				}
				h, _, err := vsOpenSecurity(path, true)
				if err != nil {
					t.Fatal(err)
				}
				return h
			}
			base := t.Name() + fmt.Sprint(folder)
			_ = base
			sub := fmt.Sprint(folder)
			os.Mkdir(filepath.Join(src, sub), 0o700)
			os.Mkdir(filepath.Join(dst, sub), 0o700)
			run := func(name string, source func(windows.Handle) error, steps func(s windows.Handle) []func(windows.Handle) error) {
				n++
				s, d := mk(filepath.Join(src, sub)), mk(filepath.Join(dst, sub))
				defer windows.CloseHandle(s)
				defer windows.CloseHandle(d)
				if source != nil {
					if err := source(s); err != nil {
						t.Logf("source: %v", err)
					}
				}
				t.Logf("folder=%v %s\n   source %s\n   copy   %s", folder, name, show(s), show(d))
				for i, f := range steps(s) {
					err := f(d)
					_, w, _ := vsReadHandleSD(s)
					_, g, _ := vsReadHandleSD(d)
					t.Logf("   step %d err=%v differs=[%s]\n   %s", i, err, strings.Join(vsSDDiff(w, g), ", "), show(d))
				}
			}
			au := sddl("S:(AU;SA;FA;;;WD)", windows.SACL_SECURITY_INFORMATION, 0)
			sacl, dacl := uint32(windows.SACL_SECURITY_INFORMATION), uint32(windows.DACL_SECURITY_INFORMATION)
			plain := func(sd *windows.SECURITY_DESCRIPTOR) { sd.SetControl(req, 0) }
			merge := func(sd *windows.SECURITY_DESCRIPTOR) { sd.SetControl(req, req) }
			type fn = func(windows.Handle) error
			fix := func(s windows.Handle) fn {
				return func(d windows.Handle) error { _, err := vsCheckObject(s, d, true); return err }
			}
			run("plain sacl, merge dacl", nil, func(s windows.Handle) []fn { return []fn{au, raw(s, sacl, plain), raw(s, dacl, merge)} })
			run("merge sacl", nil, func(s windows.Handle) []fn { return []fn{au, raw(s, sacl, merge)} })
			run("plain, merge sacl", nil, func(s windows.Handle) []fn { return []fn{au, raw(s, sacl, plain), raw(s, sacl, merge)} })
			run("empty plain", nil, func(s windows.Handle) []fn { return []fn{au, sddl("S:", windows.SACL_SECURITY_INFORMATION, 0)} })
			run("empty merge", nil, func(s windows.Handle) []fn {
				return []fn{au, sddl("S:", windows.SACL_SECURITY_INFORMATION, windows.SE_SACL_AUTO_INHERIT_REQ)}
			})
			run("plain, empty plain", nil, func(s windows.Handle) []fn {
				return []fn{au, raw(s, sacl, plain), sddl("S:", windows.SACL_SECURITY_INFORMATION, 0)}
			})
			run("plain, empty merge", nil, func(s windows.Handle) []fn {
				return []fn{au, raw(s, sacl, plain), sddl("S:", windows.SACL_SECURITY_INFORMATION, windows.SE_SACL_AUTO_INHERIT_REQ)}
			})
			run("unprotected flag", nil, func(s windows.Handle) []fn {
				return []fn{au, raw(s, sacl|uint32(windows.UNPROTECTED_SACL_SECURITY_INFORMATION), plain)}
			})
			run("merge dacl only", nil, func(s windows.Handle) []fn { return []fn{raw(s, dacl, merge)} })
			run("plain dacl, merge dacl", nil, func(s windows.Handle) []fn { return []fn{raw(s, dacl, plain), raw(s, dacl, merge)} })
			run("source audited", au, func(s windows.Handle) []fn { return []fn{fix(s)} })
			run("source audited, protected", sddl("S:P(AU;SA;FA;;;WD)", windows.SACL_SECURITY_INFORMATION, 0), func(s windows.Handle) []fn { return []fn{fix(s)} })
			run("source audited, auto", sddl("S:AI(AU;SA;FA;;;WD)", windows.SACL_SECURITY_INFORMATION, windows.SE_SACL_AUTO_INHERIT_REQ), func(s windows.Handle) []fn { return []fn{fix(s)} })
			run("source audited, copy other", au, func(s windows.Handle) []fn {
				return []fn{sddl("S:(AU;FA;FR;;;BA)", windows.SACL_SECURITY_INFORMATION, 0), fix(s)}
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
