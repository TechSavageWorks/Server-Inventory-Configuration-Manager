package main

import (
	"testing"
	"time"
)

func TestVSCatchUpReconnectedWindowsDrive(t *testing.T) {
	now := time.Now().UTC()
	stage := vsPair{System: true, Letter: "C", Dest: vsStagePath("C:", "C"), StageID: "original",
		State: "waiting", StagePending: true, LastPass: now.Add(-time.Minute), LastOK: now.Add(-time.Minute)}
	plan := vsPlan{Agent: "a", Job: "j", SystemMethod: "files", Pairs: []vsPair{stage}}
	for _, every := range []int{0, 15, 1440} {
		plan.Every = every
		if vsDue(stage, every, now) {
			t.Fatal("fixture must not already be due")
		}
		if ok, why := vsCatchUpDue(&plan, stage, now); !ok || why == "" {
			t.Fatalf("waiting for full check every %d minutes", every)
		}
	}
	for i, change := range []func(*vsPlan, *vsPair){
		func(p *vsPlan, q *vsPair) { p.Paused = true },
		func(p *vsPlan, q *vsPair) { p.WatchOff, p.Every = true, 0 },
		func(p *vsPlan, q *vsPair) { p.WatchOff = true },
		func(p *vsPlan, q *vsPair) { p.JobUnavailable = true },
		func(p *vsPlan, q *vsPair) { p.SystemMethod = "vhdx" },
		func(p *vsPlan, q *vsPair) { q.StagePending = false },
		func(p *vsPlan, q *vsPair) { q.StageID = "" },
		func(p *vsPlan, q *vsPair) { q.Full = true },
		func(p *vsPlan, q *vsPair) { q.Dest = "" },
		func(p *vsPlan, q *vsPair) { q.System = false },
		func(p *vsPlan, q *vsPair) { q.LastFinal = true },
		func(p *vsPlan, q *vsPair) { q.State = "failed" },
		func(p *vsPlan, q *vsPair) { q.State = "running" },
		func(p *vsPlan, q *vsPair) { q.Rate, q.SampledAt = 4<<20, now },
	} {
		pl, q := plan, stage
		change(&pl, &q)
		if ok, _ := vsCatchUpDue(&pl, q, now); ok {
			t.Fatalf("unexpected automatic comparison %d", i)
		}
	}
}

func TestVSCatchUpDue(t *testing.T) {
	now := time.Now().UTC()
	last := now.Add(-3 * time.Minute)
	plan := &vsPlan{Agent: "a", Job: "j", Every: 1440}
	good := vsPair{Letter: "D", Dest: `D:\`, FileSystem: "NTFS", State: "done", LastPass: last, LastOK: last,
		Journal: vsCursor{ID: "abcdef01-0000000000000001", Next: 10, Checked: now.Add(-time.Hour), Scope: "s"}}
	if ok, _ := vsCatchUpDue(plan, good, now); ok {
		t.Fatal("a caught-up drive copied again")
	}
	deferred := good
	deferred.WatchStatus = &vsWatchStatus{Mode: "deferred"}
	if ok, why := vsCatchUpDue(plan, deferred, now); !ok || why == "" {
		t.Fatal("deferred changes not caught up")
	}
	if ok, _ := vsCatchUpDue(plan, deferred, last.Add(time.Minute)); ok {
		t.Fatal("caught up inside the gap")
	}
	open := deferred
	open.SnapFiles = []string{`db\data.mdf`}
	if ok, _ := vsCatchUpDue(plan, open, now); ok {
		t.Fatal("shadow copies for open files every few minutes")
	}
	// Rule 756: not while no quick copies run beside the passes at all.
	open.LastPass, open.LastOK = now.Add(-6*time.Minute), now.Add(-6*time.Minute)
	if ok, _ := vsCatchUpDue(plan, open, now); !ok {
		t.Fatal("a drive without quick copies waited for 15 minutes")
	}
	open.WatchStatus = &vsWatchStatus{Mode: "deferred", Observed: 20}
	if ok, _ := vsCatchUpDue(plan, open, now); ok {
		t.Fatal("quick copies go on, so the shadow copy can wait")
	}
	open.LastPass, open.LastOK = now.Add(-16*time.Minute), now.Add(-16*time.Minute)
	if ok, _ := vsCatchUpDue(plan, open, now); !ok {
		t.Fatal("open files never caught up")
	}
	stale := good
	stale.Journal.Checked = now.Add(-25 * time.Hour)
	if ok, _ := vsCatchUpDue(plan, stale, now); !ok {
		t.Fatal("expired journal position not re-established")
	}
	failed := good
	failed.Failed = 2
	if ok, _ := vsCatchUpDue(plan, failed, now); ok {
		t.Fatal("failed drive retried before the retry interval")
	}
	failed.LastPass, failed.LastOK = now.Add(-16*time.Minute), now.Add(-16*time.Minute)
	if ok, _ := vsCatchUpDue(plan, failed, now); !ok {
		t.Fatal("failed drive never retried")
	}
	refs := good
	refs.FileSystem = "ReFS"
	refs.LastPass, refs.LastOK = now.Add(-16*time.Minute), now.Add(-16*time.Minute)
	if ok, _ := vsCatchUpDue(&vsPlan{Agent: "a", Job: "j"}, refs, now); !ok {
		t.Fatal("drive without a journal left without copies when full checks are off")
	}
	if ok, _ := vsCatchUpDue(&vsPlan{Agent: "a", Job: "j", Every: 15}, refs, now); ok {
		t.Fatal("drive without a journal copied ahead of its own schedule")
	}
	for _, change := range []func(*vsPlan, *vsPair){
		func(p *vsPlan, q *vsPair) { p.WatchOff = true },
		func(p *vsPlan, q *vsPair) { p.Paused = true },
		func(p *vsPlan, q *vsPair) { q.FinalOK = true },
		func(p *vsPlan, q *vsPair) { q.State = "running" },
		func(p *vsPlan, q *vsPair) { q.Full = true },
	} {
		pl, q := *plan, deferred
		change(&pl, &q)
		if ok, _ := vsCatchUpDue(&pl, q, now); ok {
			t.Fatal("catch-up despite", pl, q)
		}
	}
}

// A drive without a usable change journal compared every file every few
// minutes, without end (rule 683; fault 358).
func TestVSCatchUpWithoutAJournalKeepsItsPace(t *testing.T) {
	now := time.Now().UTC()
	for _, c := range []struct {
		ago   time.Duration
		every int
		want  bool
	}{{3 * time.Minute, 0, false}, {16 * time.Minute, 0, true}, {16 * time.Minute, 60, true}, {16 * time.Minute, 15, false}} {
		last := now.Add(-c.ago)
		p := vsPair{Letter: "D", Dest: `E:\Shares`, FileSystem: "NTFS", State: "done", LastPass: last, LastOK: last, NoJournal: vsJournalOff}
		if ok, _ := vsCatchUpDue(&vsPlan{Agent: "a", Job: "j", Every: c.every}, p, now); ok != c.want {
			t.Errorf("%+v: %v", c, ok)
		}
		p.NoJournal = ""
		if ok, _ := vsCatchUpDue(&vsPlan{Agent: "a", Job: "j", Every: c.every}, p, now); !ok {
			t.Errorf("%+v: the position is not set again after a restart", c)
		}
	}
}

// Rule 713: what a pass left behind because the old server was silent for a
// while is copied again after a minute, not after 15.
func TestAPassThroughASilenceIsRepeatedSoon(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	plan := &vsPlan{Agent: "a", Job: "j", Watch: true}
	p := vsPair{Letter: "C", Dest: `X:\`, State: "done", FileSystem: "NTFS", Failed: 1, LastPass: now.Add(-90 * time.Second), LastOK: now.Add(-time.Hour)}
	if ok, _ := vsCatchUpDue(plan, p, now); ok {
		t.Fatal("an ordinary failure was repeated after 90 seconds")
	}
	p.Silenced = true
	if ok, why := vsCatchUpDue(plan, p, now); !ok || why == "" {
		t.Fatal("a pass through a silence was not repeated")
	}
	p.LastPass = now.Add(-30 * time.Second)
	if ok, _ := vsCatchUpDue(plan, p, now); ok {
		t.Fatal("repeated after 30 seconds")
	}
}
