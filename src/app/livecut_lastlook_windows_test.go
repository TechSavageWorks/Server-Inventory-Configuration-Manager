//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Rule 725, fault 415 of the lab: what changed after the last copy, until the
// old server went off, was lost without a word.
func TestTheLastLookCopiesWhatChangedSinceTheLastCopy(t *testing.T) {
	_, letter, detach := replTestNTFSDisk(t, 256<<20)
	defer detach()
	drive, root := letter[:1], letter[:2]+`\`
	if err := vsTurnOnJournal(drive); err != nil {
		t.Fatal(err)
	}
	dest, shadow := t.TempDir(), t.TempDir()
	put := func(dir, rel, text string) {
		t.Helper()
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{`Data\keep.txt`, `Data\access.txt`, `Data\gone.txt`, `Data\name.txt`, `Data\held.db`, `Big\inner.txt`} {
		put(root, rel, "first")
		put(dest, rel, "first")
	}
	// A folder whose permissions alone change is not copied whole.
	put(dest, `Big\only here.txt`, "copying the folder whole would remove this")
	id, err := vsFileIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	since := vsReadFinalChanges(ctx, vsJournalRequest{Drive: drive}).Cursor
	a := &application{}
	k := lcLook{Pair: vsPair{Letter: drive, Dest: dest, NoAudit: true}, Source: root, ID: id, Mark: since}
	reader := namedReader{&snapFake{root: shadow}}

	put(root, `Data\new.txt`, "new")
	put(root, `Data\held.db`, "second")
	put(shadow, `Data\held.db`, "second")
	if err := os.Remove(filepath.Join(root, `Data\gone.txt`)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, `Data\name.txt`), filepath.Join(root, `Data\renamed.txt`)); err != nil {
		t.Fatal(err)
	}
	vmPowerShell(t, `icacls '`+filepath.Join(root, `Data\access.txt`)+`' /grant '*S-1-5-32-545:(RX)' /Q | Out-Null; icacls '`+filepath.Join(root, `Big`)+`' /grant '*S-1-5-32-546:(RX)' /Q | Out-Null`)
	name, _ := windows.UTF16PtrFromString(filepath.Join(root, `Data\held.db`))
	held, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing was copied yet: the reading on during the shutdown names it all.
	late := lcLookLateOnce(ctx, reader, k)
	if s := strings.Join(late, "|"); !strings.Contains(s, `Data\new.txt`) || !strings.Contains(s, `Data\access.txt`) || strings.Contains(s, "keep") {
		t.Errorf("late %q", late)
	}
	again := a.lcLookOnce(ctx, reader, &k, false, true)
	windows.CloseHandle(held)
	if !again || k.Why != "" || len(k.Left) > 0 || k.Broken {
		t.Fatalf("again %v %+v", again, k)
	}
	for rel, want := range map[string]string{`Data\keep.txt`: "first", `Data\new.txt`: "new", `Data\renamed.txt`: "first", `Data\held.db`: "second", `Big\only here.txt`: "copying the folder whole would remove this"} {
		if raw, err := os.ReadFile(filepath.Join(dest, rel)); err != nil || string(raw) != want {
			t.Errorf("%s: %q %v", rel, raw, err)
		}
	}
	for _, rel := range []string{`Data\gone.txt`, `Data\name.txt`} {
		if vsExists(filepath.Join(dest, rel)) {
			t.Errorf("%s is still here", rel)
		}
	}
	if k.Fixed == 0 || k.Mark.Next <= since.Next {
		t.Errorf("fixed %d, mark %+v", k.Fixed, k.Mark)
	}
	if err := vsSecuritySession(func() error {
		for _, rel := range []string{`Data\access.txt`, `Big`, `Data\new.txt`, `Data\renamed.txt`} {
			if _, fixed, kind, err := vsCheckItem(k.Pair, root, rel); err != nil || fixed {
				t.Errorf("%s still differed: fixed %v %s %v", rel, fixed, kind, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Another look finds nothing new, and another drive at that place stops it.
	if a.lcLookOnce(ctx, reader, &k, false, false) || len(k.Left) > 0 || k.Why != "" {
		t.Errorf("a second look: %+v", k)
	}
	put(root, `Data\more.txt`, "more")
	k.ID = id[:9] + "0-0"
	if !a.lcLookOnce(ctx, reader, &k, false, false) || len(k.Left) != 1 || vsExists(filepath.Join(dest, `Data\more.txt`)) {
		t.Errorf("copied from a drive that is not the old one: %+v", k)
	}
}
