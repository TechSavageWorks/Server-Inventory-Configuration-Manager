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
	marked, failed, bytes, err := vsMarkTouched(context.Background(), dest, ran, false, nil)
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

// Rule 401: the drive's own change journal names a file of any kind that was
// written, also while a program still has it open.
func TestTheChangeJournalNamesAFileThatIsStillOpen(t *testing.T) {
	dest := t.TempDir()
	path := filepath.Join(dest, "ledger.qbw")
	if err := os.WriteFile(path, []byte("old server"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "kept.txt"), []byte("old server"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	ran := time.Now().Add(vsTouchedSlack) // the slack is taken off again
	time.Sleep(200 * time.Millisecond)
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte("the target"), 0); err != nil {
		t.Fatal(err)
	}
	written, err := vsJournalTouched(context.Background(), dest, ran)
	if len(written) == 0 && err != nil {
		t.Skip("no change journal on the test drive: ", err)
	}
	found := map[string]bool{}
	err = vsReadChangeTimes(context.Background(), dest, make([]byte, 64<<10), func(_ uint32, id uint64, _ time.Time, _ int64, name string) {
		found[name] = written[id]
	})
	if err != nil || !found["ledger.qbw"] || found["kept.txt"] {
		t.Fatalf("%v %v", found, err)
	}
	// Even where the file's times say nothing, it is marked.
	marked, failed, _, err := vsMarkTouched(context.Background(), dest, time.Now().Add(24*time.Hour), false, written)
	if err != nil || failed != 0 || marked != 1 {
		t.Fatalf("%d marked, %d failed: %v", marked, failed, err)
	}
}
