package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyRecordReplaceLeavesNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "disk0.vhdx.copy.json")
	for _, text := range []string{"one", "two"} {
		if err := vmReplaceRecord(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := vmReadRecordFile(path)
	if err != nil || string(got) != "two" {
		t.Fatalf("read %q, %v", got, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("left %d files behind", len(entries))
	}
}
