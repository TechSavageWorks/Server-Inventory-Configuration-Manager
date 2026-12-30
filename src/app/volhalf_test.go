package main

import (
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
	vsHalfQuick(&q, []string{"a"}, true, now)
	if q.Half != nil {
		t.Fatal("a good quick copy leaves no note")
	}
	vsHalfQuick(&q, []string{"a"}, false, now)
	if q.Half == nil || len(q.Half.Only) != 1 {
		t.Fatalf("%+v", q.Half)
	}
	q.Half = &vsHalf{At: now, Files: []string{"a"}}
	vsHalfQuick(&q, []string{"a", "b"}, true, now)
	if !q.Half.Checking || len(q.Half.Only) != 1 || q.Half.Only[0] != "a" {
		t.Fatalf("%+v", q.Half)
	}
	q.Half = &vsHalf{At: now, Unsure: true}
	vsHalfQuick(&q, []string{"a"}, false, now)
	if q.Half.Checking {
		t.Fatal("a quick copy never asks for a look through the whole drive")
	}
	q.Half = &vsHalf{At: now, Checking: true}
	vsHalfQuick(&q, []string{"a"}, false, now)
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
