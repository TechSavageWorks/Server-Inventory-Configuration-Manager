package main

import (
	"testing"
	"time"
)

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
