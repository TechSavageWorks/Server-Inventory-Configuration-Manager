package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func halfPair(now time.Time) vsPair {
	return vsPair{Letter: "D", Dest: `D:\`, State: "done", LastPass: now, LastOK: now, UsedBytes: 100, SourceBytes: 100}
}

func TestHalfLifeOfACopy(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	first := vsPair{Letter: "D", Dest: `D:\`}
	vsHalfBegin(&first, now)
	vsHalfStopped(&first, nil, true)
	if first.Half != nil {
		t.Fatal("a first copy has no whole copy to lose")
	}

	q := halfPair(now)
	vsHalfBegin(&q, now)
	q.State = "running"
	if vsHalfNow(q) != "" || vsHalfText(q) == "" {
		t.Fatal("a running copy shows nothing in its row, but a failover must know")
	}
	q.SnapNow = &vsSnapNow{Name: `Data\big.vhdx`, Sent: 5, FileDone: 5, FileSize: 10}
	vsHalfOwn(&q)
	q.State = "waiting"
	vsHalfStopped(&q, nil, true)
	if q.Half == nil || !q.Half.Checking || len(q.Half.Own) != 1 || !strings.Contains(vsHalfNow(q), `1 file on the new server may be half written: Data\big.vhdx. The application is looking for more.`) {
		t.Fatalf("%+v %s", q.Half, vsHalfNow(q))
	}
	// The next copy keeps the start of the first one that stopped.
	vsHalfBegin(&q, now.Add(time.Hour))
	if !q.Half.At.Equal(now) || q.Half.Checking || !q.Half.Unsure || len(q.Half.Own) != 1 {
		t.Fatalf("%+v", q.Half)
	}
	vsHalfAfterPass(&q, true)
	if q.Half != nil {
		t.Fatal("a finished copy clears the note")
	}

	// Files that failed in a copy that did finish: only those are read.
	vsHalfBegin(&q, now)
	q.State, q.Failed, q.FailedDetails = "done", 1, []vsFailedFile{{Path: `\\OLD01\D$\Data\a.db`}}
	vsHalfAfterPass(&q, false)
	if q.Half == nil || len(q.Half.Only) != 1 || q.Half.Only[0] != `Data\a.db` {
		t.Fatalf("%+v", q.Half)
	}
	q.Half, q.Failed, q.FailedDetails = nil, 0, nil
	vsHalfBegin(&q, now)
	q.SnapMissed = true
	vsHalfAfterPass(&q, false)
	if q.Half != nil {
		t.Fatal("open files that were left out are not half written")
	}
}

func TestHalfInterruptedByRestart(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	p := halfPair(now)
	p.State, p.StartedAt = "running", now.Add(time.Minute) // saved by an older version
	w := halfPair(now)
	w.Letter, w.WatchStatus = "E", &vsWatchStatus{Mode: "copying", CheckedAt: now}
	plan := &vsPlan{Paused: true, Pairs: []vsPair{p, w}}
	vsNormalizeLoadedPlan(plan)
	for _, q := range plan.Pairs {
		if q.Half == nil || !q.Half.Checking || q.Half.Only != nil {
			t.Fatalf("%s: %+v", q.Letter, q.Half)
		}
	}
	vsResetPairProgress(&plan.Pairs[0], `F:\`)
	if plan.Pairs[0].Half != nil {
		t.Fatal("a new destination starts without the note")
	}
}

func TestHalfQuickCopy(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	q := halfPair(now)
	vsHalfQuick(&q, []string{"a"}, nil, true, now)
	if q.Half != nil {
		t.Fatal("a good quick copy leaves no note")
	}
	vsHalfQuick(&q, []string{"a"}, nil, false, now)
	if q.Half == nil || len(q.Half.Only) != 1 {
		t.Fatalf("%+v", q.Half)
	}
	q.Half = &vsHalf{At: now, Files: []string{"a"}}
	vsHalfQuick(&q, []string{"a", "b"}, nil, true, now)
	if !q.Half.Checking || len(q.Half.Only) != 1 || q.Half.Only[0] != "a" {
		t.Fatalf("%+v", q.Half)
	}
	q.Half = &vsHalf{At: now, Unsure: true}
	vsHalfQuick(&q, []string{"a"}, nil, false, now)
	if q.Half.Checking {
		t.Fatal("a quick copy never asks for a look through the whole drive")
	}
	q.Half = &vsHalf{At: now, Checking: true}
	vsHalfQuick(&q, []string{"a"}, nil, false, now)
	if !q.Half.Checking || q.Half.Only != nil {
		t.Fatal("a look through the whole drive that is due stays due")
	}
}

func TestHalfFindsFilesByDate(t *testing.T) {
	root := t.TempDir()
	put := func(rel string, at time.Time) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	half := time.Date(1980, 1, 2, 0, 0, 0, 0, time.UTC)
	put("Data/big1.bin", half)
	put("Data/ok.bin", time.Now())
	put("Data/unzipped.txt", time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC).Add(12*time.Hour))
	put("System Volume Information/x", half)
	never := func() bool { return false }
	got, ok := vsHalfFind(root, vsHalf{Checking: true}, never)
	if !ok || got == nil || len(got.Files) != 1 || got.Files[0] != `Data\big1.bin` || got.Checking || got.Unsure {
		t.Fatalf("%+v %v", got, ok)
	}
	got, ok = vsHalfFind(root, vsHalf{Checking: true, Only: []string{`Data\ok.bin`, `Data\gone.bin`}}, never)
	if !ok || got != nil {
		t.Fatalf("%+v %v", got, ok)
	}
	if got, ok = vsHalfFind(root, vsHalf{Checking: true, Only: []string{`Data\ok.bin`}, Own: []string{`Data\ok.bin`}}, never); !ok || got == nil {
		t.Fatal("our own block copy has no date to go by, so its file stays named")
	}
	if _, ok = vsHalfFind(root, vsHalf{Checking: true}, func() bool { return true }); ok {
		t.Fatal("a look that was stopped proves nothing")
	}
	if got, ok = vsHalfFind(filepath.Join(root, "missing"), vsHalf{Checking: true}, never); !ok || got == nil || !got.Unsure {
		t.Fatalf("a drive that can't be read is not clean: %+v", got)
	}
}

func TestHalfTextNamesFiveFiles(t *testing.T) {
	p := vsPair{Letter: "d", Half: &vsHalf{Files: []string{"1", "2", "3", "4", "5", "6"}, More: 4}}
	if got := vsHalfText(p); got != "The copy of D: is not finished, so 10 files on the new server may be half written: 1, 2, 3, 4, 5 and 5 more. A finished copy puts that right." {
		t.Fatal(got)
	}
}

// The row and the recovery summary never call such a drive a usable copy.
func TestHalfInRowAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, state := range []string{replStatePaused, replStateIdle} {
		p := halfPair(now.Add(-time.Minute))
		if state == replStatePaused {
			p.State, p.Resume = "waiting", true
		}
		plan := &vsPlan{Agent: "ag1", Job: "j1", Source: "OLD01", Paused: state == replStatePaused, Pairs: []vsPair{p}}
		agent := replAgentRow{ID: "ag1", Name: "OLD01", Live: replAgentLive{Reachable: true, Checked: now, Observed: now}}
		job := replJobView{Spec: replJobSpec{ID: "j1", Name: "Files", FilesOnly: true}, Status: replJobStatus{State: state}}
		in := asInput{Now: now, VolSync: plan}
		if row := asJobRow(agent, job, in); state == replStateIdle && (row.State != asInSync || row.UsableAt.IsZero()) {
			t.Fatalf("whole copy: %+v", row)
		}
		plan.Pairs[0].Half = &vsHalf{At: now, Files: []string{`Data\big1.bin`}}
		row := asJobRow(agent, job, in)
		if row.State == asInSync || !row.UsableAt.IsZero() || !strings.Contains(row.Reason, `Data\big1.bin`) || !strings.Contains(row.Recovery.Summary, `Data\big1.bin`) {
			t.Fatalf("%s: %+v %s", state, row, row.Recovery.Summary)
		}
	}
}

// Rule 689, lab finding 392: robocopy removes the file it was writing when the
// network goes away, so a whole file of the last copy is gone.
func TestFilesAStoppedCopyTookAwayAreNamed(t *testing.T) {
	now, root := time.Now(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "back.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := halfPair(now)
	vsHalfBegin(&q, now)
	vsHalfLost(&q, []vsFailedFile{{Path: `\\OLD01\D$\big.bin`, Code: "59"}, {Path: `\\OLD01\D$\back.bin`, Code: "64"}, {Path: `\\OLD01\D$\open.mdf`, Code: "32"}, {Path: `\\OLD01\D$\Data\`, Code: "53"}}, nil)
	q.State, q.Failed = "failed", 3
	vsHalfAfterPass(&q, false)
	never := func() bool { return false }
	got, ok := vsHalfFind(root, *q.Half, never)
	if !ok || got == nil || len(got.Gone) != 1 || got.Gone[0] != "big.bin" || len(got.Files) != 0 || got.Try != nil {
		t.Fatalf("%+v", got)
	}
	q.Half = got
	if s := vsHalfNow(q); !strings.Contains(s, "is not finished. It took 1 file off the new server: big.bin. A finished copy") {
		t.Fatal(s)
	}
	// It stays named through a next copy that fails, and until it is back.
	vsHalfBegin(&q, now)
	vsHalfAfterPass(&q, false)
	if got, _ = vsHalfFind(root, *q.Half, never); got == nil || len(got.Gone) != 1 {
		t.Fatalf("%+v", got)
	}
	if far, _ := vsHalfFind(filepath.Join(root, "away"), *got, never); far == nil || len(far.Gone) != 1 || !far.Unsure {
		t.Fatalf("a drive that can't be read: %+v", far)
	}
	if err := os.WriteFile(filepath.Join(root, "big.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ = vsHalfFind(root, *got, never); got != nil {
		t.Fatalf("it is back: %+v", got)
	}

	// A quick copy counts only what was there before it.
	q = halfPair(now)
	vsHalfQuick(&q, []string{"new.txt", "was.txt"}, []string{"was.txt"}, false, now)
	if got, _ = vsHalfFind(root, *q.Half, never); got == nil || len(got.Gone) != 1 || got.Gone[0] != "was.txt" {
		t.Fatalf("%+v", got)
	}
	if there := vsHalfThere(root, []string{"big.bin", "no.bin"}); len(there) != 1 || there[0] != "big.bin" {
		t.Fatal(there)
	}

	// More failures than are read by name.
	q = halfPair(now)
	vsHalfBegin(&q, now)
	many := make([]vsFailedFile, vsHalfLostKeep)
	for i := range many {
		many[i] = vsFailedFile{Path: `D:\big.bin`, Code: "59"}
	}
	vsHalfLost(&q, many, nil)
	vsHalfAfterPass(&q, false)
	if got, _ = vsHalfFind(root, *q.Half, never); got == nil || !strings.Contains(vsHalfText(vsPair{Letter: "D", Half: got}), "is not finished. More files may be missing there.") {
		t.Fatalf("%+v", got)
	}
}

// Fault 396: Windows replaced its own log while a quick copy read it. The
// file is on neither server, so nothing is missing and nothing is said.
func TestAFileTheOldServerDeletedIsNotMissing(t *testing.T) {
	now := time.Date(2027, 1, 1, 17, 12, 0, 0, time.UTC)
	never := func() bool { return false }
	old, root := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "kept.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	left := vsHalfLeft(old, root, []string{"SRU00003.log", "kept.bin", "SRU00003.log", ""})
	if len(left) != 1 || left[0] != "SRU00003.log" {
		t.Fatal(left)
	}
	if got := vsHalfLeft(filepath.Join(old, "away"), root, []string{"SRU00003.log"}); got != nil {
		t.Fatalf("an old server that can't be asked: %v", got)
	}
	names := []string{"SRU00003.log"}
	q := halfPair(now)
	vsHalfForget(&q, left)
	vsHalfQuick(&q, names, vsWithout(names, left), false, now)
	if q.Half != nil {
		if got, ok := vsHalfFind(root, *q.Half, never); got != nil || !ok {
			t.Fatalf("%+v", got)
		}
	}
	// Named earlier, deleted on the old server since.
	q = halfPair(now)
	vsHalfQuick(&q, names, names, false, now)
	got, _ := vsHalfFind(root, *q.Half, never)
	if got == nil || len(got.Gone) != 1 {
		t.Fatalf("%+v", got)
	}
	q.Half = got
	vsHalfForget(&q, left)
	if len(got.Gone) != 1 || len(q.Half.Gone) != 0 {
		t.Fatalf("shared note %v, own note %v", got.Gone, q.Half.Gone)
	}
	// In a full pass, with one that really is missing.
	q = halfPair(now)
	vsHalfBegin(&q, now)
	vsHalfLost(&q, []vsFailedFile{{Path: `\\OLD01\D$\SRU00003.log`, Code: "59"}, {Path: `\\OLD01\D$\kept.bin`, Code: "59"}}, left)
	vsHalfAfterPass(&q, false)
	if got, _ = vsHalfFind(root, *q.Half, never); got == nil || len(got.Gone) != 1 || got.Gone[0] != "kept.bin" {
		t.Fatalf("%+v", got)
	}
}

// cutReader loses the network after some changed blocks.
type cutReader struct {
	*snapFake
	after int
}

func (c *cutReader) SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(int64, []byte) error) (int64, time.Time, error) {
	left := c.after
	return c.snapFake.SnapFile(ctx, id, rel, hashes, func(at int64, data []byte) error {
		if data != nil {
			if left == 0 {
				return errors.New("the network name is no longer available")
			}
			left--
		}
		return apply(at, data)
	})
}

// Rule 704, lab finding 402: the block copy left a file half new and half old
// when the network went. It has no date to go by, and the way by name did not
// say which file it wrote, so the look at the drive cleared the warning.
func TestHalfWrittenByOurOwnBlockCopy(t *testing.T) {
	source, dest := t.TempDir(), t.TempDir()
	old, now := bytes.Repeat([]byte("old "), replSnapChunk), bytes.Repeat([]byte("new "), replSnapChunk)
	for _, n := range []string{"big1.bin", "big2.bin"} {
		for dir, data := range map[string][]byte{source: now, dest: old} {
			if err := os.WriteFile(filepath.Join(dir, n), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	q := halfPair(time.Now())
	q.Dest = dest
	vsHalfBegin(&q, time.Now())
	ctx := vsWithWriting(context.Background(), func(rel string, on bool) { vsHalfWriting(&q, rel, on) })
	reader := &cutReader{&snapFake{root: source}, 0}
	// Cut before the first changed block: nothing was written.
	if _, err := vsSnapCopyFile(ctx, reader, "s1", "big1.bin", filepath.Join(dest, "big1.bin"), ""); err == nil || len(q.Half.Own) != 0 {
		t.Fatalf("%v %+v", err, q.Half)
	}
	reader.after = 1
	// No progress is asked for, as in the copy by name; another file follows.
	res := vsSnapCopyWithID(ctx, reader, "s1", dest, "", []string{"big1.bin"}, func(string) {}, nil)
	reader.after = -1
	more := vsSnapCopyWithID(ctx, reader, "s1", dest, "", []string{"big2.bin"}, func(string) {}, nil)
	if len(res.Failed) != 1 || len(more.Copied) != 1 || len(q.Half.Own) != 1 || q.Half.Own[0] != "big1.bin" {
		t.Fatalf("%+v %+v %+v", res, more, q.Half)
	}
	q.State, q.FailedDetails = "failed", []vsFailedFile{{Path: `\\OLD01\D$\`, Code: "53"}}
	for i := 0; i < 2; i++ { // also after a pass that could not reach the old server
		vsHalfAfterPass(&q, false)
		found, ok := vsHalfFind(dest, *q.Half, func() bool { return false })
		if !ok || found == nil || !strings.Contains(vsHalfText(vsPair{Letter: "D", Half: found}), "big1.bin") {
			t.Fatalf("the warning is gone: %+v", found)
		}
		q.Half = found
		vsHalfBegin(&q, time.Now())
	}
	if d := vsWithoutRoot([]vsFailedFile{{Path: `Accessing Source Directory \\OLD01\D$\`}, {Path: `\\OLD01\D$\a.txt`}}); len(d) != 1 || !strings.HasSuffix(d[0].Path, "a.txt") {
		t.Fatal(d)
	}
	if _, err := vsSnapCopyFile(ctx, reader, "s1", "big1.bin", filepath.Join(dest, "big1.bin"), ""); err != nil || len(q.Half.Own) != 0 {
		t.Fatalf("%v %+v", err, q.Half)
	}
}

func TestCopiedNow(t *testing.T) {
	for _, c := range [][4]int64{{100, 50, 900, 150}, {100, 0, 900, 900}, {100, 5000, 900, 900}, {0, 10, 10, 10}} {
		if got := vsCopiedNow(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%v: %d", c, got)
		}
	}
}
