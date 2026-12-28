//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The empty files a copy left in place of app shortcuts go; a program with
// contents, a file elsewhere and one below a missing folder stay out of it.
func TestVSAliasLeftoversAreRemoved(t *testing.T) {
	dest, apps := t.TempDir(), `Users\demo\AppData\Local\Microsoft\WindowsApps\`
	put := func(rel, text string) string {
		path := filepath.Join(dest, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	left, real, other := put(apps+"winget.exe", ""), put(apps+"tool.exe", "MZ"), put(`Data\empty.exe`, "")
	rels := []string{apps + "winget.exe", apps + "tool.exe", `Data\empty.exe`, apps + `gone\none.exe`}
	if gone := vsClearAliasLeftovers(dest, rels, vsPlainPath); gone != 1 {
		t.Fatalf("%d files were removed", gone)
	}
	if _, err := os.Lstat(left); !os.IsNotExist(err) {
		t.Fatal("the empty file is still there")
	}
	for _, path := range []string{real, other} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal(err)
		}
	}
	put(apps+"winget.exe", "")
	if gone := vsClearAliasLeftovers(dest, rels[:1], func(string, string) bool { return false }); gone != 0 {
		t.Fatal("a file below a link was removed")
	}
}
