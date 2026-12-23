//go:build windows

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Rule 420: a file that stays open changes without a new journal record, so
// the answer for the final copy names it by itself.
func TestTheFinalCopyNamesFilesThatStayOpen(t *testing.T) {
	_, letter, detach := replTestNTFSDisk(t, 256<<20)
	defer detach()
	drive := letter[:1]
	if err := vsTurnOnJournal(drive); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(letter, "logs")
	os.MkdirAll(folder, 0700)
	for _, name := range []string{"open.log", "closed.log"} {
		if err := os.WriteFile(filepath.Join(folder, name), make([]byte, 64<<10), 0600); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.OpenFile(filepath.Join(folder, "open.log"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	write := func(text string) {
		t.Helper()
		if _, err := held.WriteAt([]byte(text), 4096); err != nil {
			t.Fatal(err)
		}
		if err := held.Sync(); err != nil {
			t.Fatal(err)
		}
	}
	write("before the pass")
	pass := vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive})
	if pass.Error != "" || pass.Cursor.ID == "" {
		t.Fatalf("%+v", pass)
	}
	write("after the pass")
	has := func(list []string) bool {
		for _, rel := range list {
			if strings.EqualFold(rel, `logs\open.log`) {
				return true
			}
		}
		return false
	}
	final := vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive, Since: pass.Cursor})
	if !final.Incremental || !final.OpenKnown {
		t.Fatalf("%+v", final)
	}
	for _, c := range final.Changes {
		if strings.EqualFold(c.Path, `logs\open.log`) {
			t.Fatal("the journal has a new record after all, so this test proves nothing")
		}
	}
	if !has(final.Open) || strings.Contains(strings.ToLower(strings.Join(final.Open, " ")), "closed.log") {
		t.Fatalf("open files: %q", final.Open)
	}
	// Once closed, its record is a change like any other.
	held.Close()
	final = vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive, Since: pass.Cursor})
	changed := []string{}
	for _, c := range final.Changes {
		changed = append(changed, c.Path)
	}
	if has(final.Open) || !has(changed) {
		t.Fatalf("after its close: open %q, changed %q", final.Open, changed)
	}

	// A program can close a file and still change it through memory.
	if err := os.WriteFile(filepath.Join(folder, "mapped.bin"), make([]byte, 8<<20), 0600); err != nil {
		t.Fatal(err)
	}
	mapped := replTestMap(t, filepath.Join(folder, "mapped.bin"))
	named := func(since vsCursor) (open, changed bool) {
		t.Helper()
		reply := vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive, Since: since})
		if !reply.Incremental || !reply.OpenKnown {
			t.Fatalf("%+v", reply)
		}
		for _, rel := range reply.Open {
			open = open || strings.EqualFold(rel, `logs\mapped.bin`)
		}
		for _, c := range reply.Changes {
			changed = changed || strings.EqualFold(c.Path, `logs\mapped.bin`)
		}
		return open, changed
	}
	mapped.change(1)
	for i := 0; i < 2; i++ {
		pass = vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive})
		mapped.change(byte(i + 2))
		open, changed := named(pass.Cursor)
		t.Logf("mapped file, change %d after a pass: open %v, new record %v", i, open, changed)
		if !open && !changed {
			t.Fatalf("mapped file, change %d after a pass: the final copy would not hear of it", i)
		}
	}
	pass = vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive})
	mapped.close()
	open, changedNow := named(pass.Cursor)
	t.Logf("mapped file after its program let go of it: open %v, new record %v", open, changedNow)
	if !open && !changedNow {
		t.Fatal("the mapped file is not named after its program let go of it")
	}
}

// Rule 421: a program writes to a file through memory, which changes neither
// its size nor its time. When robocopy refuses another file, the pass compares
// every file and passes over it, and moves the journal position on.
func TestAWholeCompareDoesNotPassOverAMappedFile(t *testing.T) {
	_, letter, detach := replTestNTFSDisk(t, 256<<20)
	defer detach()
	drive := letter[:1]
	if err := vsTurnOnJournal(drive); err != nil {
		t.Fatal(err)
	}
	source, dest := filepath.Join(letter, "data"), t.TempDir()
	os.MkdirAll(source, 0700)
	for _, name := range []string{"mapped.bin", "held.log", "kept.bin"} {
		if err := os.WriteFile(filepath.Join(source, name), make([]byte, 8<<20), 0600); err != nil {
			t.Fatal(err)
		}
	}
	compare := func() (refused []string) {
		t.Helper()
		out, err := exec.Command(robocopyPath(), source, dest, "/MIR", "/B", "/COPY:DAT", "/R:0", "/W:0", "/NP", "/BYTES").CombinedOutput()
		if e, ok := err.(*exec.ExitError); err != nil && (!ok || e.ExitCode() >= 16) {
			t.Fatalf("%v\n%s", err, out)
		}
		return vsInUsePaths(string(out), source)
	}
	same := func(name string) bool {
		t.Helper()
		a, err := vsOpenFinalRead(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		old := make([]byte, 64<<10)
		if _, err := a.ReadAt(old, 4<<20); err != nil {
			t.Fatal(err)
		}
		all, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Equal(all[4<<20:4<<20+64<<10], old)
	}
	if refused := compare(); len(refused) != 0 {
		t.Fatalf("first copy: %q", refused)
	}
	pass := vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive})

	held, err := os.OpenFile(filepath.Join(source, "held.log"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if _, err := held.WriteAt([]byte("held"), 0); err != nil {
		t.Fatal(err)
	}
	if err := held.Sync(); err != nil {
		t.Fatal(err)
	}
	mapped := replTestMap(t, filepath.Join(source, "mapped.bin"))
	mapped.change(7)
	if _, err := vsScopedCopy(context.Background(), vsSelectedArgs(source, t.TempDir(), []string{"held.log"}, false)); err == nil {
		t.Fatal("robocopy copies a file that a program holds open, so nothing makes this pass compare every file")
	}
	refused := compare()
	if same("mapped.bin") || containsFold(refused, "mapped.bin") {
		t.Fatalf("the compare notices the mapped file by itself, so the test proves nothing (refused: %q)", refused)
	}

	reply := vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive, Since: pass.Cursor})
	if !reply.Incremental {
		t.Fatalf("%+v", reply)
	}
	files := []string{}
	for _, rel := range vsNamedFiles(reply, false) {
		files = append(files, strings.TrimPrefix(rel, `data\`))
	}
	if !containsFold(files, "mapped.bin") || !containsFold(files, "held.log") || containsFold(files, "kept.bin") {
		t.Fatalf("the journal names %q", files)
	}
	if marked, failed := vsMarkNamed(context.Background(), dest, append(files, "not-there.bin")); marked != len(files) || failed != 0 {
		t.Fatalf("%d marked, %d failed of %q", marked, failed, files)
	}
	refused = compare()
	t.Logf("refused after marking: %q", refused)
	// Refused files come from a shadow copy.
	if !same("mapped.bin") && !containsFold(refused, "mapped.bin") {
		t.Error("mapped.bin is neither copied nor listed for the shadow copy")
	}
	if text, _ := os.ReadFile(filepath.Join(dest, "held.log")); !strings.HasPrefix(string(text), "held") && !containsFold(refused, "held.log") {
		t.Error("held.log is neither copied nor listed for the shadow copy")
	}
}
