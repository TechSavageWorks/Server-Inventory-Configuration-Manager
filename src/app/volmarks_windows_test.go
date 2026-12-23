//go:build windows

package main

import (
	"testing"
	"time"
)

// Rule 383: a rollback forgets the drives' journal positions, and a rollback
// that stopped before this computer was prepared keeps them.
func TestARollbackMakesTheNextCopyCompareEveryFile(t *testing.T) {
	for name, prepared := range map[string]bool{"prepared": true, "stopped before": false} {
		t.Run(name, func(t *testing.T) {
			a, _ := pauseTestApp(t)
			at := time.Now().UTC().Add(-time.Hour)
			mark := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: at}
			p := &a.volsync.plan.Pairs[0]
			p.Journal, p.FinalFrom, p.FinalOK, p.LastFinal = mark, mark, true, true
			if prepared {
				if err := a.sfSaveRecord(sfRecord{Job: "j", PreparedAt: at.Add(time.Minute), Removed: true}); err != nil {
					t.Fatal(err)
				}
			}
			if !a.vsEndFinal("j") {
				t.Fatal("the drive's copies had ended")
			}
			q := a.vsPlanCopy().Pairs[0]
			if kept := q.Journal.ID != "" && q.FinalFrom.ID != ""; kept == prepared {
				t.Fatalf("prepared %v, marks kept %v", prepared, kept)
			}
		})
	}
}

// Rule 383: a cutover may start before any regular copy since the rollback,
// with a pair read earlier. Its final copy must not go by the old position,
// also when quick copies moved that position on in between.
func TestAFinalCopyFirstAfterARollbackComparesEveryFile(t *testing.T) {
	a, _ := pauseTestApp(t)
	at := time.Now().UTC().Add(-time.Hour)
	mark := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: at}
	p := &a.volsync.plan.Pairs[0]
	p.FileSystem, p.State, p.LastPass, p.LastOK, p.Journal, p.FinalFrom = "NTFS", "done", at, at, mark, mark
	// The rollback ran in an older version: only its record says that this
	// computer was the moved server, and the marks are still there. One of
	// them is newer: a final copy there went by the old position.
	p.FinalFrom.Checked = time.Now().UTC()
	if err := a.sfSaveRecord(sfRecord{Job: "j", PreparedAt: at.Add(time.Minute), Removed: true}); err != nil {
		t.Fatal(err)
	}
	vsWatchRecord(p, vsWatchStatus{Pending: 1}, 20, vsDeltaCounts{files: 1}, true, time.Now().UTC())
	queued := *p
	if ok, why := vsFinalEligible(queued, "s", true, ""); !ok || queued.Journal.Next != 20 {
		t.Fatal("the marks must count before, or the test proves nothing:", why)
	}
	for name, q := range map[string]vsPair{"the pass": a.vsPassPair(queued), "the saved plan": a.vsPlanCopy().Pairs[0]} {
		if ok, _ := vsFinalEligible(q, "s", true, ""); ok || q.canUseJournal("s", time.Now()) {
			t.Fatalf("%s still goes by the old position: %+v", name, q)
		}
	}
}

// Rule 389: the page and the cutover know it before the next copy, but never
// while this computer is prepared to start as the old server.
func TestARollbackIsMarkedAheadOfTheNextCopy(t *testing.T) {
	a, _ := pauseTestApp(t)
	at := time.Now().UTC().Add(-time.Hour)
	mark := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: at}
	a.volsync.plan.Pairs[0].Journal, a.volsync.plan.Pairs[0].FinalFrom = mark, mark
	for _, removed := range []bool{false, true} {
		if err := a.sfSaveRecord(sfRecord{Job: "j", Entry: "{x}", Marker: "a1b2c3d4e5f60718a1b2c3d4e5f60718", PreparedAt: at.Add(time.Minute), Removed: removed}); err != nil {
			t.Fatal(err)
		}
		if a.lcPreparedFor("j") == removed {
			t.Fatal("the record does not say what the test needs")
		}
		a.vsMarkRecompare()
		if got := a.vsPlanCopy().Pairs[0].Recompare; got != removed {
			t.Fatalf("removed %v, marked %v", removed, got)
		}
	}
}
