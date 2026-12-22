//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Rule 397: same size, same modified time, other contents. A plain compare
// leaves such a file; after a rollback it must not stay.
func TestFilesTheMovedServerChangedAreCopiedAgain(t *testing.T) {
	source, dest := t.TempDir(), t.TempDir()
	at := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	write := func(root, rel, text string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(path, 0600)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	files := []string{"kept.txt", `a\b\changed.txt`, `a\readonly.txt`, `db\late.ndf`, `db\2619`}
	for _, rel := range files {
		write(source, rel, "old server")
		write(dest, rel, "old server")
	}
	write(dest, `db\late.ndf`, "the target") // its change time stays before the run below
	time.Sleep(200 * time.Millisecond)
	ran := time.Now().Add(vsTouchedSlack)
	time.Sleep(200 * time.Millisecond)
	write(dest, `a\b\changed.txt`, "the target")
	write(dest, `a\readonly.txt`, "the target")
	if err := os.Chmod(filepath.Join(dest, `a\readonly.txt`), 0400); err != nil {
		t.Fatal(err)
	}
	mirror := func() {
		t.Helper()
		if out, err := exec.Command(robocopyPath(), source, dest, "/MIR", "/COPY:DAT", "/R:0", "/W:0").CombinedOutput(); err != nil {
			if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() >= 8 {
				t.Fatalf("%v\n%s", err, out)
			}
		}
	}
	mirror()
	if got, _ := os.ReadFile(filepath.Join(dest, `a\b\changed.txt`)); string(got) != "the target" {
		t.Fatal("robocopy sees the change by itself, so the test proves nothing")
	}
	write(dest, "pagefile.sys", "its own")
	marked, failed, bytes, err := vsMarkTouched(context.Background(), dest, ran, false)
	if err != nil || failed != 0 || marked != 4 || bytes != 40 {
		t.Fatalf("%d marked, %d failed, %d bytes: %v", marked, failed, bytes, err)
	}
	if info, err := os.Stat(filepath.Join(dest, "pagefile.sys")); err != nil || !info.ModTime().Equal(at) {
		t.Fatal("the target's own page file was touched", err)
	}
	mirror()
	for _, rel := range files {
		got, err := os.ReadFile(filepath.Join(dest, rel))
		if err != nil || string(got) != "old server" {
			t.Errorf("%s: %q %v", rel, got, err)
		}
	}
}
