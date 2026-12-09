//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A reader that opened the record without FILE_SHARE_DELETE made the
// receiver's save fail with "Access is denied" (PCRODBROCNEW, 2026-12-09).
// Our own reads must never block a save, and a save must wait out anyone
// else's short hold.
func TestCopyRecordSaveSurvivesReadersAndShortHolds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "disk0.vhdx.copy.json")
	if err := vmReplaceRecord(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	shared, err := os.Open(path) // stand-in: plain Go open, no share-delete
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(400 * time.Millisecond); shared.Close() }()
	if err := vmReplaceRecord(path, []byte("second")); err != nil {
		t.Fatalf("save while another reader held the file: %v", err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				vmReadRecordFile(path)
			}
		}
	}()
	for i := 0; i < 50; i++ {
		if err := vmReplaceRecord(path, []byte("loop")); err != nil {
			t.Fatalf("save %d beside our own reads: %v", i, err)
		}
	}
	close(stop)
	<-done
	_ = os.Chmod(path, 0400)
	if err := vmReplaceRecord(path, []byte("readonly")); err != nil {
		t.Fatalf("save over a read-only record: %v", err)
	}
}

func TestRecordReadOpensALongPath(t *testing.T) {
	dir := t.TempDir()
	deep := dir
	for len(deep) < 300 {
		deep = filepath.Join(deep, "a-folder-name-that-is-long")
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(deep, "disk.vhdx.copy.json")
	if err := os.WriteFile(path, []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := vmReadRecordFile(path)
	if err != nil || string(b) != `{"ok":true}` {
		t.Fatalf("read %q %v", b, err)
	}
	if got := vmRecordLongPath(`\\server\share\` + strings.Repeat("x", 260)); !strings.HasPrefix(got, `\\?\UNC\server\share\`) {
		t.Fatalf("UNC long path %q", got)
	}
}
