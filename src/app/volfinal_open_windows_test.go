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
}
