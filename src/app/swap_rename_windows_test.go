//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The backup-semantics rename the swap falls back to moves folders and
// files on one volume, keeping their contents.
func TestSwapRenameBackupMovesFolderAndFile(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a")
	if err := os.MkdirAll(filepath.Join(from, "inner"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "inner", "f.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "Before move 1"), 0700); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(dir, "Before move 1", "a")
	swapEnablePrivileges()
	if err := swapRenameBackup(from, to); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(to, "inner", "f.txt")); err != nil || string(b) != "x" {
		t.Fatalf("moved folder lost its file: %v", err)
	}
	if err := swapRenameHard(filepath.Join(to, "inner", "f.txt"), filepath.Join(dir, "f.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "f.txt")); err != nil {
		t.Fatal(err)
	}
}
