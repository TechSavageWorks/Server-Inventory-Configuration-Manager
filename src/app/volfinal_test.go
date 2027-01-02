package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// Rule 294: the live cutover's final drive copy from the change journal.

func vsTestCheckpointPair() vsPair {
	return vsPair{Letter: "E", Dest: `F:\`, FileSystem: "NTFS", State: "done",
		LastOK:    time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
		LastPass:  time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
		FinalFrom: vsCursor{ID: "0a0b0c0d-0000000000000042", Next: 1000, Scope: "scope"}}
}

func TestVSFinalCheckpointDecidesJournalOrWalk(t *testing.T) {
	good := vsTestCheckpointPair()
	if ok, why := vsFinalEligible(good, "scope", true, ""); !ok {
		t.Fatalf("a recorded checkpoint was refused: %s", why)
	}
	cases := []struct {
		name string
		edit func(p *vsPair) (string, bool, string)
		want string
	}{
		{"missing", func(p *vsPair) (string, bool, string) { p.FinalFrom = vsCursor{}; return "scope", true, "" }, "no journal checkpoint"},
		{"scope", func(p *vsPair) (string, bool, string) { return "other", true, "" }, "changed since the checkpoint"},
		{"fat", func(p *vsPair) (string, bool, string) { p.FileSystem = "ReFS"; return "scope", true, "" }, "not NTFS"},
		{"downtime", func(p *vsPair) (string, bool, string) { return "scope", true, vsVerifyDowntime }, "you chose"},
		{"system links", func(p *vsPair) (string, bool, string) { p.System = true; return "scope", false, "" }, "Windows links"},
		{"never ok", func(p *vsPair) (string, bool, string) { p.LastOK = time.Time{}; return "scope", true, "" }, "never finished"},
	}
	for _, c := range cases {
		p := vsTestCheckpointPair()
		scope, links, mode := c.edit(&p)
		ok, why := vsFinalEligible(p, scope, links, mode)
		if ok || !strings.Contains(why, c.want) {
			t.Fatalf("%s: ok=%v why=%q", c.name, ok, why)
		}
	}
	cp := good.FinalFrom
	reply := vsJournalReply{Final: true, Incremental: true, Cursor: vsCursor{ID: cp.ID, Next: 5000}}
	if ok, why := vsFinalReplyCheck(cp, reply); !ok {
		t.Fatalf("a good answer was refused: %s", why)
	}
	replies := []struct {
		name string
		r    vsJournalReply
		want string
	}{
		{"reformatted", vsJournalReply{Final: true, Cursor: vsCursor{ID: "99999999-0000000000000042", Next: 5000}}, "formatted or replaced"},
		{"recreated", vsJournalReply{Final: true, Cursor: vsCursor{ID: "0a0b0c0d-0000000000000043", Next: 5000}}, "created again"},
		{"backwards", vsJournalReply{Final: true, Incremental: true, Cursor: vsCursor{ID: cp.ID, Next: 10}}, "backwards"},
		{"wrapped", vsJournalReply{Final: true, Why: "wrapped", Cursor: vsCursor{ID: cp.ID, Next: 5000}}, "wrapped"},
		{"limit", vsJournalReply{Final: true, Why: "limit", Cursor: vsCursor{ID: cp.ID, Next: 5000}}, "more than"},
		{"read", vsJournalReply{Final: true, Why: "read", Cursor: vsCursor{ID: cp.ID, Next: 5000}}, "could not be read"},
		{"old agent", vsJournalReply{Cursor: vsCursor{ID: cp.ID, Next: 5000}}, "older version"},
		{"error", vsJournalReply{Error: "access denied"}, "access denied"},
		{"none", vsJournalReply{Final: true}, "did not report"},
	}
	for _, c := range replies {
		ok, why := vsFinalReplyCheck(cp, c.r)
		if ok || !strings.Contains(why, c.want) {
			t.Fatalf("%s: ok=%v why=%q", c.name, ok, why)
		}
	}
}

// vsTestUsn builds one USN_RECORD_V2.
func vsTestUsn(file, parent uint64, usn int64, reason uint32, dir bool, name string) []byte {
	raw := utf16.Encode([]rune(name))
	n := 60 + len(raw)*2
	n = (n + 7) &^ 7
	b := make([]byte, n)
	le := binary.LittleEndian
	le.PutUint32(b, uint32(n))
	le.PutUint16(b[4:], 2)
	le.PutUint64(b[8:], file)
	le.PutUint64(b[16:], parent)
	le.PutUint64(b[24:], uint64(usn))
	le.PutUint32(b[40:], reason)
	if dir {
		le.PutUint32(b[52:], 0x10)
	} else {
		le.PutUint32(b[52:], 0x20)
	}
	le.PutUint16(b[56:], uint16(len(raw)*2))
	le.PutUint16(b[58:], 60)
	for i, r := range raw {
		le.PutUint16(b[60+i*2:], r)
	}
	return b
}

func TestVSUsnRecordsBuildTheChangeSet(t *testing.T) {
	const root, docs, oldDir, gone = 5, 100, 200, 300
	var buf []byte
	usn := int64(1000)
	add := func(file, parent uint64, reason uint32, dir bool, name string) {
		buf = append(buf, vsTestUsn(file, parent, usn, reason, dir, name)...)
		usn += 100
	}
	// A rename chain a.txt -> b.txt -> c.txt.
	add(10, docs, vsUsnRenameOld, false, "a.txt")
	add(10, docs, vsUsnRenameNew, false, "b.txt")
	add(10, docs, vsUsnRenameOld, false, "b.txt")
	add(10, docs, vsUsnRenameNew|vsUsnClose, false, "c.txt")
	// Delete then recreate x.db.
	add(11, docs, vsUsnFileDelete|vsUsnClose, false, "x.db")
	add(12, docs, vsUsnFileCreate|vsUsnDataExtend|vsUsnClose, false, "x.db")
	// A folder renamed Old -> New, with a file changed inside it first.
	add(13, oldDir, vsUsnDataOverwrite, false, "inside.txt")
	add(oldDir, root, vsUsnRenameOld, true, "Old")
	add(oldDir, root, vsUsnRenameNew, true, "New")
	// A temporary folder made and deleted, with a file in it.
	add(gone, docs, vsUsnFileCreate, true, "Tmp")
	add(14, gone, vsUsnFileCreate|vsUsnFileDelete, false, "t.tmp")
	add(gone, docs, vsUsnFileDelete, true, "Tmp")
	// A hard-linked file written through one of its names.
	add(15, docs, vsUsnDataOverwrite|vsUsnHardLink, false, "link1.dat")
	// A record after the read began is left for the next read.
	end := usn
	add(16, docs, vsUsnDataOverwrite, false, "later.txt")

	records, err := vsParseUsnRecords(buf, end, nil)
	if err != nil || len(records) != 13 {
		t.Fatalf("records %d, %v", len(records), err)
	}
	open := func(ref uint64) (string, error) {
		switch ref {
		case root:
			return "", nil
		case docs:
			return "Docs", nil
		case oldDir:
			return "New", nil // its current name
		}
		return "", errors.New("not found")
	}
	links := func(ref uint64) ([]string, error) {
		if ref == 15 {
			return []string{`\Docs\link1.dat`, `\Other\link2.dat`}, nil
		}
		return nil, nil
	}
	changes, err := vsResolveUsnRecords(records, open, links, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Docs\a.txt`, `Docs\b.txt`, `Docs\c.txt`, `Docs\x.db`, `New\inside.txt`, `Old`, `New`, `Docs\Tmp`, `Docs\Tmp\t.tmp`, `Docs\link1.dat`, `Other\link2.dat`} {
		if _, ok := changes[want]; !ok {
			t.Fatalf("%s missing from %v", want, changes)
		}
	}
	if _, ok := changes[`Docs\later.txt`]; ok {
		t.Fatal("a record after the read's end was taken")
	}
	if c := changes[`Docs\x.db`]; c.Reason&vsUsnFileDelete == 0 || c.Reason&vsUsnFileCreate == 0 {
		t.Fatalf("delete and recreate merged as %x", c.Reason)
	}
	if !changes["New"].Directory || !changes["Old"].Directory {
		t.Fatal("folder renames are not folders")
	}
	if _, err := vsResolveUsnRecords(records, open, links, 5); !errors.Is(err, errVSJournalLimit) {
		t.Fatalf("limit gave %v", err)
	}
	// A change in a folder that is gone and that the journal never named
	// cannot be placed: the drive is compared whole.
	orphan, _ := vsParseUsnRecords(vsTestUsn(20, 999, 1, vsUsnDataOverwrite, false, "f.txt"), 10, nil)
	if _, err := vsResolveUsnRecords(orphan, open, nil, 0); err == nil {
		t.Fatal("an unplaceable change was accepted")
	}
	// A damaged record is refused, never guessed.
	bad := vsTestUsn(1, root, 1, 1, false, "x")
	binary.LittleEndian.PutUint16(bad[4:], 3)
	if _, err := vsParseUsnRecords(bad, 10, nil); err == nil {
		t.Fatal("a version 3 record was read as version 2")
	}
}

// Rule 677: a file that was deleted while a program had it open is moved to
// NTFS's own folder, which nobody can read. No pass and no check takes it.
func TestWhatNTFSKeepsForItselfIsNeverCopiedOrChecked(t *testing.T) {
	for path, want := range map[string]bool{
		`$Extend`: true, `$Extend\$Deleted\0003000000001234ABCD`: true, `\$EXTEND\$RmMetadata`: true,
		`$Extended\a.txt`: false, `docs\$Extend\a.txt`: false, `docs`: false, ``: false,
	} {
		if vsNTFSOwn(path) != want || vsFinalSkip(path, false) != want {
			t.Fatalf("%q: own %v, skipped %v, want %v", path, vsNTFSOwn(path), vsFinalSkip(path, false), want)
		}
	}
	changes := []vsChange{{Path: `$Extend\$Deleted\0003000000001234ABCD`, Reason: 0x2000}, {Path: `docs\a.txt`, Reason: 1}}
	if got, err := vsSecJournalPaths(changes, true, 10); err != nil || len(got) != 1 || got[0] != `docs\a.txt` {
		t.Fatal(got, err)
	}
	ops, err := vsFinalPlanOps(changes, nil, true, func(rel string) (vsEntryKind, vsEntryKind, error) {
		if vsNTFSOwn(rel) {
			t.Fatal("it was read")
		}
		return vsEntryFile, vsEntryFile, nil
	})
	if err != nil || ops.Skipped != 1 || len(ops.Files) != 1 {
		t.Fatalf("%+v, %v", ops, err)
	}
	gone, there := &cutFileFacts{}, &cutFileFacts{Exists: true}
	if !cfGone(`a`, gone, gone) || cfGone(`a`, there, gone) || cfGone(`a`, gone, there) || cfGone(`a`, nil, gone) || cfGone(`a`, gone, nil) || cfGone(``, gone, gone) {
		t.Fatal("only an item that is certainly on neither server needs nobody")
	}
}

func TestVSFinalPlanOpsHandlesRenamesDeletesAndFolders(t *testing.T) {
	type sides struct{ src, dst vsEntryKind }
	world := map[string]sides{
		`docs\a.txt`:       {vsEntryNone, vsEntryFile}, // renamed away
		`docs\b.txt`:       {vsEntryNone, vsEntryNone}, // middle of the chain
		`docs\c.txt`:       {vsEntryFile, vsEntryNone}, // the new name
		`docs\x.db`:        {vsEntryFile, vsEntryFile}, // deleted and made again
		`old`:              {vsEntryNone, vsEntryDir},  // folder renamed away
		`new`:              {vsEntryDir, vsEntryNone},  // its new name
		`new\inside.txt`:   {vsEntryFile, vsEntryNone},
		`docs\tmp`:         {vsEntryNone, vsEntryNone},
		`docs\tmp\t.tmp`:   {vsEntryNone, vsEntryNone},
		`acl`:              {vsEntryDir, vsEntryDir}, // permissions changed
		`docs\was-a-file`:  {vsEntryDir, vsEntryFile},
		`$recycle.bin\s-1`: {vsEntryFile, vsEntryFile},
		`sql\open.mdf`:     {vsEntryFile, vsEntryFile}, // held open at the last pass
	}
	stat := func(rel string) (vsEntryKind, vsEntryKind, error) {
		s, ok := world[strings.ToLower(rel)]
		if !ok {
			return vsEntryNone, vsEntryNone, errors.New("unexpected " + rel)
		}
		return s.src, s.dst, nil
	}
	changes := []vsChange{
		{Path: `Docs\a.txt`, Reason: vsUsnRenameOld}, {Path: `Docs\b.txt`, Reason: vsUsnRenameOld | vsUsnRenameNew},
		{Path: `Docs\c.txt`, Reason: vsUsnRenameNew}, {Path: `Docs\x.db`, Reason: vsUsnFileDelete | vsUsnFileCreate | vsUsnDataExtend},
		{Path: `Old`, Reason: vsUsnRenameOld, Directory: true}, {Path: `New`, Reason: vsUsnRenameNew, Directory: true},
		{Path: `New\inside.txt`, Reason: vsUsnDataOverwrite},
		{Path: `Docs\Tmp`, Reason: vsUsnFileCreate | vsUsnFileDelete, Directory: true}, {Path: `Docs\Tmp\t.tmp`, Reason: vsUsnFileCreate},
		{Path: `ACL`, Reason: vsUsnSecurity, Directory: true},
		{Path: `Docs\was-a-file`, Reason: vsUsnFileDelete | vsUsnFileCreate, Directory: true},
		{Path: `$RECYCLE.BIN\S-1`, Reason: vsUsnFileCreate},
	}
	ops, err := vsFinalPlanOps(changes, []string{`SQL\open.mdf`}, false, stat)
	if err != nil {
		t.Fatal(err)
	}
	join := func(l []string) string { return strings.Join(l, ",") }
	if got := join(ops.Remove); got != `Old,Docs\a.txt,Docs\was-a-file` {
		t.Fatalf("remove %s", got)
	}
	if got := join(ops.Mirror); got != `ACL,New,Docs\was-a-file` {
		t.Fatalf("mirror %s", got)
	}
	var files []string
	for _, f := range ops.Files {
		files = append(files, f.Path)
	}
	if got := join(files); got != `Docs\c.txt,Docs\x.db,SQL\open.mdf` {
		t.Fatalf("files %s", got)
	}
	if ops.Skipped != 1 {
		t.Fatalf("skipped %d", ops.Skipped)
	}
	// A link or junction is never guessed at.
	world[`docs\c.txt`] = sides{vsEntryOther, vsEntryNone}
	if _, err := vsFinalPlanOps(changes, nil, false, stat); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatalf("link gave %v", err)
	}
	// The system drive's excluded folders stay out.
	ops, _ = vsFinalPlanOps([]vsChange{{Path: `Windows\Temp\x`, Reason: 1}}, nil, true, stat)
	if !ops.empty() || ops.Skipped != 1 {
		t.Fatalf("system exclusion %+v", ops)
	}
}

func TestVSFinalGroupsSplitLongLists(t *testing.T) {
	var files []vsChange
	for i := 0; i < 5; i++ {
		files = append(files, vsChange{Path: `A\f` + string(rune('0'+i))})
	}
	files = append(files, vsChange{Path: "root.txt"})
	groups := vsFinalGroups(files, 2, 1000)
	if len(groups) != 4 || groups[0][0] != "." || groups[1][0] != "A" || len(groups[1]) != 3 {
		t.Fatalf("groups %v", groups)
	}
}

func TestVSFinalCompareChecksSizeTimeAndContents(t *testing.T) {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	src := vsFileFacts{Exists: true, Size: 10, Modified: at, Hash: "aa"}
	if why := vsFinalCompare("f", src, vsFileFacts{Exists: true, Size: 10, Modified: at.Add(time.Second), Hash: "AA"}); why != "" {
		t.Fatalf("equal files differ: %s", why)
	}
	for _, c := range []struct {
		dst  vsFileFacts
		want string
	}{
		{vsFileFacts{}, "missing"},
		{vsFileFacts{Exists: true, Size: 9, Modified: at}, "bytes"},
		{vsFileFacts{Exists: true, Size: 10, Modified: at.Add(time.Hour)}, "modified time"},
		{vsFileFacts{Exists: true, Size: 10, Modified: at, Hash: "bb"}, "contents"},
	} {
		if why := vsFinalCompare("f", src, c.dst); !strings.Contains(why, c.want) {
			t.Fatalf("want %q got %q", c.want, why)
		}
	}
	if why := vsFinalCompare("f", vsFileFacts{}, vsFileFacts{Exists: true}); !strings.Contains(why, "removed") {
		t.Fatalf("removed file: %q", why)
	}
}

func TestLiveCutoverDriveProgressIsTruthful(t *testing.T) {
	since := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	now := since.Add(100 * time.Second)
	// A drive compared whole says so and why, and its time left comes
	// from its last whole pass.
	walk := vsPair{Letter: "e", Dest: `F:\`, State: "running", Rate: 50 << 20, LastDurationSeconds: 400,
		FinalRun: &vsFinalRun{Method: "walk", Reason: "the change journal wrapped", Phase: "copying", StartedAt: since}}
	d := lcDriveOf(walk, since, now)
	if d.Letter != "E" || d.Method != "walk" || d.Reason == "" || d.EtaSec != 300 || d.RateBps != 50<<20 || d.State != "copying" {
		t.Fatalf("walk %+v", d)
	}
	// A journal copy has its own rate and time left.
	j := vsPair{Letter: "D", Dest: `D:\`, State: "running", FinalRun: &vsFinalRun{Method: "journal", Phase: "copying", StartedAt: since,
		FilesChanged: 400, FilesCopied: 100, BytesDone: 100 << 20, BytesTotal: 400 << 20}}
	d = lcDriveOf(j, since, now)
	if d.RateBps != (100<<20)/100 || d.EtaSec != 300 || d.FilesChanged != 400 {
		t.Fatalf("journal %+v", d)
	}
	// Finished: done only with a final copy after it started.
	j.FinalRun.FinishedAt, j.FinalRun.Seconds = now, 100
	j.State, j.FinalOK, j.FinalAt = "done", true, now
	if d = lcDriveOf(j, since, now); d.State != "done" || d.EtaSec != 0 {
		t.Fatalf("done %+v", d)
	}
	j.FinalOK, j.State, j.Error = false, "failed", "disk full"
	if d = lcDriveOf(j, since, now); d.State != "failed" || d.Error != "disk full" {
		t.Fatalf("failed %+v", d)
	}
	// A run from before this step (a rehearsal) shows as waiting.
	old := vsPair{Letter: "G", Dest: `G:\`, FinalRun: &vsFinalRun{Method: "journal", StartedAt: since.Add(-time.Hour), FinishedAt: since.Add(-time.Minute)}}
	if d = lcDriveOf(old, since, now); d.State != "waiting" || d.Method != "" {
		t.Fatalf("stale %+v", d)
	}
	if eta := vsFinalETA(1<<20, 400<<20, 1, 900, 12); eta != -1 {
		t.Fatalf("a time from the first moments: %d", eta)
	}
	if eta := vsFinalETA(1<<20, 400<<20, 1, 900, 90); eta < 3600 {
		t.Fatalf("a slow copy has its time after a minute: %d", eta)
	}
	if eta := vsFinalETA(0, 0, 0, 0, 10); eta != -1 {
		t.Fatalf("unknown eta %d", eta)
	}
}

// lcDrivesFake runs the drives step in parallel goroutines like
// vsRunCheckedPasses, one drive failing, and reports each drive.
type lcDrivesFake struct {
	lcFake
	report func([]lcDrive)
	plan   *vsPlan
}

func (f *lcDrivesFake) SetDrives(fn func([]lcDrive)) { f.report = fn }
func (f *lcDrivesFake) DrivesDone(since time.Time) bool {
	return lcDrivesFinalAfter(f.plan, since)
}
func (f *lcDrivesFake) FinalPass() error {
	f.calls = append(f.calls, "drives")
	start := time.Now().UTC()
	done := make(chan int, len(f.plan.Pairs))
	for i := range f.plan.Pairs {
		go func(i int) {
			p := &f.plan.Pairs[i]
			p.FinalRun = &vsFinalRun{Method: "journal", StartedAt: start, FinishedAt: time.Now().UTC(), Seconds: 1}
			if p.Letter == "E" {
				p.State, p.Error, p.FinalOK = "failed", "the volume F:\\ it copies into is almost full", false
			} else {
				p.State, p.FinalOK, p.FinalAt = "done", true, time.Now().UTC()
			}
			done <- i
		}(i)
	}
	for range f.plan.Pairs {
		<-done
	}
	f.report(lcDrivesFor(f.plan, start, time.Now().UTC()))
	if why := vsReadyForPrepare(f.plan); why != "" {
		return errors.New(lcFinalFailText(f.plan, ""))
	}
	return nil
}

func TestLiveCutoverDrivesRunTogetherAndOneFailureStopsTheStep(t *testing.T) {
	plan := &vsPlan{Source: "OLD01", Agent: "a1", Job: "j1", Shutdown: true,
		Pairs: []vsPair{{Letter: "D", Dest: `D:\`}, {Letter: "E", Dest: `F:\`}}}
	var r lcRunner
	if err := r.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := &lcDrivesFake{plan: plan}
	r.Run(f, func(string) {}, time.Now)
	v := r.View()
	if v.Done || !strings.Contains(v.Error, "E: the volume") {
		t.Fatalf("view %+v", v)
	}
	if strings.Contains(strings.Join(f.calls, ","), "shutdown") {
		t.Fatal("the old server was shut down after a failed final copy")
	}
	var drives []lcDrive
	for _, s := range v.Steps {
		if s.ID == "drives" {
			drives = s.Drives
		}
	}
	if len(drives) != 2 || drives[0].State != "done" || drives[1].State != "failed" || drives[1].Method != "journal" {
		t.Fatalf("drives %+v", drives)
	}
	// A final copy made before the services were seen stopped never
	// counts, and neither does a set with a failed drive.
	if lcDrivesFinalAfter(plan, time.Now().Add(time.Hour)) {
		t.Fatal("a final copy from before the stop counted")
	}
	plan.Pairs[1].State, plan.Pairs[1].FinalOK, plan.Pairs[1].FinalAt = "done", true, time.Now()
	if lcDrivesFinalAfter(plan, time.Time{}) {
		t.Fatal("an unknown stop time counted")
	}
}

func TestVSVerifyModeDefaultsToChangedSetAndSweepAfter(t *testing.T) {
	for in, want := range map[string]string{"": vsVerifyAfter, "nonsense": vsVerifyAfter, "BEFORE": vsVerifyBefore, "downtime": vsVerifyDowntime, "changed": vsVerifyChanged} {
		if got := vsVerifyMode(in); got != want {
			t.Fatalf("%q -> %q", in, got)
		}
	}
	if !strings.Contains(vsVerifyText(""), "after the restart") {
		t.Fatal(vsVerifyText(""))
	}
}

func TestReadSweepReadsEveryCopiedFile(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Data", "Sub"), 0700)
	os.MkdirAll(filepath.Join(dir, "System Volume Information"), 0700)
	os.WriteFile(filepath.Join(dir, "Data", "a.txt"), []byte("hello"), 0600)
	os.WriteFile(filepath.Join(dir, "Data", "Sub", "b.txt"), []byte("world!"), 0600)
	os.WriteFile(filepath.Join(dir, "System Volume Information", "skip"), []byte("xx"), 0600)
	prev := vsSweepRoot
	vsSweepRoot = func(string) string { return dir }
	t.Cleanup(func() { vsSweepRoot = prev })
	sweepMovedAt(t, time.Time{}) // not a moved server: every file counts
	st := vsSweepStart(vsSweepRequest{Start: true, Drives: []string{"E"}})
	if st.State != "running" {
		t.Fatalf("start %+v", st)
	}
	deadline := time.Now().Add(5 * time.Second)
	for st.State == "running" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		st = vsSweepStart(vsSweepRequest{})
	}
	if st.State != "done" || st.Files != 2 || st.Bytes != 11 || st.Unreadable != 0 {
		t.Fatalf("sweep %+v", st)
	}
	if state, text := vsSweepCheck(st); state != "pass" || !strings.Contains(text, "E:") {
		t.Fatalf("%s %s", state, text)
	}
	if state, _ := vsSweepCheck(vsSweepStatus{State: "done", Unreadable: 2, Samples: []string{"x: bad"}}); state != "fail" {
		t.Fatal("unreadable files passed")
	}
}

func TestCutoverEstimateUsesJournalChangesNotTheWalk(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	pass := int64(2 << 30)
	p := vsPair{Letter: "E", Dest: `F:\`, FileSystem: "NTFS", State: "done", LastOK: now.Add(-time.Hour), LastPass: now.Add(-time.Hour),
		LastDurationSeconds: 6 * 3600, PassBytes: &pass, UsedBytes: 3 << 40}
	d := mhDriveSummary{}
	walk := ceFileDriveFinalPass(d, p, true, mhDriveSync{}, false, 60, 3<<40, 0, 42000000, 0, now)
	p.FinalFrom = vsCursor{ID: "0a0b0c0d-0000000000000042", Next: 99, Scope: "s"}
	journal := ceFileDriveFinalPass(d, p, true, mhDriveSync{}, false, 60, 3<<40, 0, 42000000, 0, now)
	if walk.TotalSec < 6*3600 {
		t.Fatalf("walk estimate %d", walk.TotalSec)
	}
	if journal.TotalSec >= walk.TotalSec/4 || !strings.Contains(journal.Basis, "change journal") || journal.Insufficient {
		t.Fatalf("journal estimate %d (%s) vs walk %d", journal.TotalSec, journal.Basis, walk.TotalSec)
	}
}

// Rule 420: open files that nothing else names are copied, each once.
func TestOpenFilesAreCopiedOnce(t *testing.T) {
	got := vsFinalOpenOnly([]string{`Logs\app.log`, `logs\APP.log`, `Data\changed.db`, `Data\last.mdf`, `pagefile.sys`, `System Volume Information\x`, `bad. \x`},
		[]vsChange{{Path: `data\Changed.db`}}, []string{`Data\LAST.mdf`}, false)
	if len(got) != 1 || got[0] != `Logs\app.log` {
		t.Fatalf("%q", got)
	}
}

// Rule 421: what the journal names is copied again by a pass that compares
// every file, from the newest position whose changes are on the target.
func TestAWholeCompareTakesWhatTheJournalNames(t *testing.T) {
	got := vsNamedFiles(vsJournalReply{Changes: []vsChange{
		{Path: `data\b.bin`, Reason: vsUsnDataOverwrite | vsUsnClose},
		{Path: `data\new.txt`, Reason: vsUsnRenameNew},
		{Path: `data\acl.txt`, Reason: vsUsnSecurity | vsUsnClose},
		{Path: `data\gone.txt`, Reason: vsUsnFileDelete},
		{Path: `data\folder`, Reason: vsUsnRenameNew, Directory: true},
		{Path: `System Volume Information\x`, Reason: vsUsnDataOverwrite},
		{Path: "pagefile.sys", Reason: vsUsnDataOverwrite},
	}, Open: []string{`Data\B.bin`, `data\a.log`}}, false)
	if strings.Join(got, "|") != `data\a.log|data\b.bin|data\new.txt` {
		t.Fatalf("%q", got)
	}
	full, quick := vsCursor{ID: "j", Next: 100}, vsCursor{ID: "j", Next: 150}
	for i, c := range []struct {
		p    vsPair
		want vsCursor
	}{
		{vsPair{}, vsCursor{}},
		{vsPair{FinalFrom: full}, full}, // the last pass failed
		{vsPair{FinalFrom: full, Journal: quick}, quick},
		{vsPair{FinalFrom: quick, Journal: full}, quick},
		{vsPair{FinalFrom: full, Journal: vsCursor{ID: "k", Next: 900}}, full},
		{vsPair{Journal: full}, full},
	} {
		if got := vsNamedSince(c.p); got != c.want {
			t.Errorf("%d: %+v", i, got)
		}
	}
}

// With a shadow copy open, a file held open is tried once; anything else that
// fails still gets robocopy's retries (rule 477).
func TestVSFinalTriesHeldFilesOnce(t *testing.T) {
	args := []string{`\\OLD\C$\Logs`, `C:\New\Logs`, "System.evtx", "/B", "/R:3", "/W:5"}
	quick := vsFinalNoRetries(args)
	if strings.Join(quick, " ") != strings.Replace(strings.Join(args, " "), "/R:3", "/R:0", 1) || args[4] != "/R:3" {
		t.Fatalf("quick %v, own call %v", quick, args)
	}
	s := vsRobocopySummary{Found: true}
	s.Files[4] = 12
	if vsFinalNeedsRetries(s, 8, 12) {
		t.Fatal("twelve held files do not need retries")
	}
	if !vsFinalNeedsRetries(s, 8, 11) || !vsFinalNeedsRetries(s, 16, 12) || !vsFinalNeedsRetries(vsRobocopySummary{}, 0, 0) || !vsFinalNeedsRetries(s, -1, 12) {
		t.Fatal("another failure must be tried again")
	}
	s.Dirs[4] = 1
	if !vsFinalNeedsRetries(s, 8, 12) {
		t.Fatal("a folder that failed must be tried again")
	}
}
