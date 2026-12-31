package main

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestVSJournalNoChanges(t *testing.T) {
	counts, err := vsApplySelection(context.Background(), nil, "", vsPair{}, vsSelection{}, false, nil)
	if err != nil || counts.files != 0 {
		t.Fatal(counts, err)
	}
}

func TestVSJournalWindow(t *testing.T) {
	now := time.Now()
	c := vsCursor{"abc", 100, "pair", now}
	if !c.usable("pair", now) || c.usable("other", now) || c.usable("pair", now.Add(24*time.Hour)) || c.usable("pair", now.Add(-time.Second)) {
		t.Fatal("invalid journal lifetime")
	}
	p := vsPair{Journal: c}
	p.State = "done"
	p.LastOK = now
	p.LastPass = now
	if !p.canUseJournal("pair", now) {
		t.Fatal("clean checkpoint refused")
	}
	p.Failed = 1
	if p.canUseJournal("pair", now) {
		t.Fatal("failed pass accepted")
	}
	p.Failed = 0
	p.State = "running"
	if p.canUseJournal("pair", now) {
		t.Fatal("interrupted pass accepted")
	}
	vsResetPairProgress(&p, "new")
	if p.Journal.ID != "" {
		t.Fatal("checkpoint survived remapping")
	}
}

func TestVSJournalRecords(t *testing.T) {
	record := func(name string, usn uint64, reason uint32) []byte {
		u := utf16.Encode([]rune(name))
		b := make([]byte, 60+2*len(u))
		le := binary.LittleEndian
		le.PutUint32(b, uint32(len(b)))
		le.PutUint16(b[4:], 2)
		le.PutUint64(b[16:], 42)
		le.PutUint64(b[24:], usn)
		le.PutUint32(b[40:], reason)
		le.PutUint16(b[56:], uint16(len(u)*2))
		le.PutUint16(b[58:], 60)
		for i, v := range u {
			le.PutUint16(b[60+i*2:], v)
		}
		return b
	}
	parent := func(id uint64) (string, error) {
		if id != 42 {
			t.Fatal(id)
		}
		return "dept", nil
	}
	changes := map[string]vsChange{}
	buf := append(record("old", 10, 0x1000), record("new", 11, 0x2000)...)
	buf = append(buf, record("new", 12, 1)...)
	buf = append(buf, record("later", 13, 1)...)
	if err := vsParseChanges(buf, 13, parent, changes); err != nil || len(changes) != 2 || changes["dept\\new"].Reason != 0x2001 {
		t.Fatal(changes, err)
	}
	for _, bad := range [][]byte{buf[:59], buf[:64], record("..", 10, 1), record("x", 10, 0x10000)} {
		if vsParseChanges(bad, 13, parent, changes) == nil {
			t.Fatal("accepted invalid record")
		}
	}
	own := func(uint64) (string, error) { return `$Extend\$Deleted`, nil } // rule 677
	if left := map[string]vsChange{}; vsParseChanges(record("0003", 10, 0x2000), 13, own, left) != nil || len(left) != 0 {
		t.Fatal(left)
	}
	if s, err := vsSelectChanges([]vsChange{{`$Extend\$Deleted\0003`, 0x2200, false}}, true); err != nil || len(s.files)+len(s.folders) != 0 {
		t.Fatal(s, err)
	}
	buf[4] = 3
	if vsParseChanges(buf, 13, parent, changes) == nil {
		t.Fatal("accepted unsupported record")
	}
}

func TestVSJournalSelection(t *testing.T) {
	for _, bad := range []string{"..\\x", "C:\\x", "a\\..\\b", "a/b", "x:*", "x.", "NUL", "x\\CON", "\\\\host\\share"} {
		if vsJournalPath(bad) {
			t.Fatal(bad)
		}
	}
	s, err := vsSelectChanges([]vsChange{{"one\\old", 4096, false}, {"two\\new", 8192, false}, {"one\\gone", 512, false}, {"file", 1, false}, {"pagefile.sys", 1, false}}, false)
	if err != nil || !s.folders["one"] || !s.folders["two"] || len(s.files) != 1 {
		t.Fatal(s, err)
	}
	if _, err = vsSelectChanges([]vsChange{{"root", 512, false}}, false); err == nil {
		t.Fatal("root purge")
	}
	if _, err = vsSelectChanges([]vsChange{{"one\\gone", 512, false}}, true); err == nil {
		t.Fatal("system subtree mirror")
	}
	for _, arg := range vsSelectedArgs("src", "dest", []string{"a"}, true) {
		if strings.EqualFold(arg, "/MIR") || strings.EqualFold(arg, "/PURGE") {
			t.Fatal(arg)
		}
	}
}

func TestVSJournalScopedCopy(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, dir := range []string{src, dst} {
		if err := os.Mkdir(filepath.Join(dir, "dept"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(dir, name, value string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(src, "change.txt", "updated")
	put(dst, "change.txt", "before")
	put(dst, "unrelated", "keep")
	put(src, "unrelated", "ignore")
	put(dst, "dept/old", "old")
	put(src, "dept/new", "new")
	s, err := vsSelectChanges([]vsChange{{"change.txt", 1, false}, {"dept\\old", 0x1000, false}, {"dept\\new", 0x2000, false}}, false)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := vsApplySelection(context.Background(), nil, src, vsPair{Dest: dst}, s, false, func(ctx context.Context, args []string) (vsRobocopySummary, error) {
		// Temporary fixtures are owned by the test user. No backup privileges needed.
		var ordinary []string
		for _, arg := range args {
			if arg != "/B" {
				ordinary = append(ordinary, arg)
			}
		}
		return vsScopedCopy(ctx, ordinary)
	})
	if err != nil || counts.files != 2 {
		t.Fatal(counts, err)
	}
	for name, want := range map[string]string{"change.txt": "updated", "unrelated": "keep", "dept/new": "new"} {
		data, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil || string(data) != want {
			t.Fatal(name, err, string(data))
		}
	}
	if _, err = os.Stat(filepath.Join(dst, "dept/old")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestVSJournalLargeFile(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, dir := range []string{src, dst} {
		f, err := os.Create(filepath.Join(dir, "large.dat"))
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(64 << 20); err != nil {
			t.Fatal(err)
		}
		if dir == src {
			if _, err = f.WriteAt([]byte("change"), 5<<20); err != nil {
				t.Fatal(err)
			}
		}
		f.Close()
	}
	fake := &snapFake{root: src}
	counts, err := vsApplySelection(context.Background(), fake, src, vsPair{Dest: dst}, vsSelection{files: []vsChange{{"large.dat", 1, false}}}, false, vsScopedCopy)
	if err != nil || counts.wire != replSnapChunk || fake.sent != replSnapChunk {
		t.Fatal(counts, err, fake.sent)
	}
}

// Exercise actual NTFS records on a dedicated disposable disk, never the
// runner's OS volume. Only this synthetic volume gets a journal created.
func TestVSJournalOnNTFS(t *testing.T) {
	_, root, detach := replTestNTFSDisk(t, 1<<30)
	defer detach()
	vmPowerShell(t, "fsutil usn createjournal m=33554432 a=4194304 "+root[:2]+" | Out-Null")
	ctx := context.Background()
	req := vsJournalRequest{Drive: root[:1]}
	dir := filepath.Join(root, "fixture")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(old, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	seed, err := vsReadChanges(ctx, req)
	if err != nil || seed.Incremental || seed.Cursor.Next <= 0 {
		t.Fatal("baseline", err, seed.Cursor)
	}
	req.Since = seed.Cursor
	if err = os.Rename(old, filepath.Join(dir, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "other.txt"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := vsReadChanges(ctx, req)
	if err != nil || !out.Incremental {
		t.Fatal("expected journal selection", err, out.Cursor)
	}
	found := map[string]bool{}
	for _, v := range out.Changes {
		found[strings.ToLower(v.Path)] = true
	}
	for _, name := range []string{"old.txt", "new.txt", "other.txt"} {
		if !found[filepath.Join("fixture", name)] {
			t.Fatalf("missing %s in %v", name, out.Changes)
		}
	}
	// A signal contains no work and cannot advance the copy cursor.
	req.Notify = true
	wake, err := vsReadChanges(ctx, req)
	if err != nil || !wake.Wake || wake.Incremental || wake.Cursor.Next != 0 || len(wake.Changes) != 0 {
		t.Fatal("expected a wake only", wake, err)
	}
	req.Notify = false
	req.Since.ID = "replaced"
	if reset, e := vsReadChanges(ctx, req); e != nil || reset.Incremental {
		t.Fatal("journal reset not detected", e)
	}
}

// Rule 402: a journal that is on stays the same one. The test never turns one
// on, because that would change the computer it runs on.
func TestTurningOnAJournalKeepsOneThatIsOn(t *testing.T) {
	drive := filepath.VolumeName(t.TempDir())[:1]
	before, err := vsReadChanges(context.Background(), vsJournalRequest{Drive: drive})
	if err != nil {
		t.Skip("no readable change journal on ", drive, ": ", err)
	}
	if err := vsTurnOnJournal(drive); err != nil {
		t.Fatal(err)
	}
	after, err := vsReadChanges(context.Background(), vsJournalRequest{Drive: drive})
	if err != nil || after.Cursor.ID != before.Cursor.ID || after.Cursor.Next < before.Cursor.Next {
		t.Fatalf("%+v %+v %v", before.Cursor, after.Cursor, err)
	}
}
