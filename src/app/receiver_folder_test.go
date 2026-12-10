package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReceiverFolderMovesOutOfVMwareOnce(t *testing.T) {
	root := t.TempDir()
	oldDir := filepath.Join(root, "VMware", "Receiver")
	newDir := filepath.Join(root, "Receiver")
	if got := receiverFolderMove(oldDir, newDir); got != newDir {
		t.Fatalf("fresh install: got %s", got)
	}
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "identity.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := receiverFolderMove(oldDir, newDir); got != newDir {
		t.Fatalf("move: got %s", got)
	}
	if _, err := os.Stat(filepath.Join(newDir, "identity.json")); err != nil {
		t.Fatalf("identity not moved: %v", err)
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("old folder still there: %v", err)
	}
	// Both present: the new folder wins and the old one is left alone.
	_ = os.MkdirAll(oldDir, 0o700)
	if got := receiverFolderMove(oldDir, newDir); got != newDir {
		t.Fatalf("both: got %s", got)
	}
}
