//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTripPERequiresMatchingLanguageResources(t *testing.T) {
	for _, scenario := range []string{"valid", "no-resource", "wrong-language", "wrong-helper", "incomplete-copy", "existing"} {
		t.Run(scenario, func(t *testing.T) {
			system, winpe := t.TempDir(), t.TempDir()
			for _, root := range []string{system, winpe} {
				if e := os.Mkdir(filepath.Join(root, "en-US"), 0700); e != nil {
					t.Fatal(e)
				}
			}
			emit := func(root, name, s string) {
				t.Helper()
				if e := os.WriteFile(filepath.Join(root, name), []byte(s), 0600); e != nil {
					t.Fatal(e)
				}
			}
			helper := "authfwcfg.dll"
			mui := filepath.Join("en-US", "authfwcfg.dll.mui")
			if scenario != "wrong-language" {
				emit(winpe, filepath.Join("en-US", "netsh.exe.mui"), "strings")
			}
			for _, name := range []string{helper, "adhapi.dll", mui} {
				if scenario == "no-resource" && name == mui {
					continue
				}
				emit(system, name, name)
				if scenario == "existing" {
					emit(winpe, name, name)
				}
			}
			if scenario == "wrong-helper" {
				emit(winpe, helper, "foreign")
			}
			calls := 0
			err := tripPEFirewall(system, winpe, func(src, dst string) error {
				calls++
				if _, e := os.Stat(dst); !os.IsNotExist(e) {
					t.Fatal("tried to replace a component")
				}
				b, e := os.ReadFile(src)
				if e != nil {
					return e
				}
				if scenario == "incomplete-copy" && strings.HasSuffix(dst, ".mui") {
					b = b[:1]
				}
				return os.WriteFile(dst, b, 0600)
			})
			switch scenario {
			case "valid", "existing":
				if err != nil || (scenario == "valid" && calls != 3) || (scenario == "existing" && calls != 0) {
					t.Fatal(calls, err)
				}
				b, e := os.ReadFile(filepath.Join(winpe, mui))
				if e != nil || string(b) != mui {
					t.Fatal("wrong PE satellite")
				}
			case "incomplete-copy":
				if err == nil {
					t.Fatal("truncated resource accepted")
				}
			default:
				if err == nil || calls != 0 {
					t.Fatal("unsafe preparation", calls, err)
				}
			}
		})
	}
}
