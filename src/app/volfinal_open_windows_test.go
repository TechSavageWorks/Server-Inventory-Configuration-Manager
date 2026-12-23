//go:build windows

package main

import (
	"context"
	"os"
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
