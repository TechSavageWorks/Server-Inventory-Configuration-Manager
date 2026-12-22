package main

import (
	"strings"
	"testing"
	"time"
)

// Rule 383: once the moved server ran on this computer's drives, a journal
// position from before that is no proof of what is on them.
func TestMarksFromBeforeTheMovedServerRanAreForgotten(t *testing.T) {
	ran := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	pair := func(at time.Time) vsPair {
		c := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: at}
		return vsPair{Letter: "D", FileSystem: "NTFS", State: "done", LastPass: at, LastOK: at, WholeAt: at, Journal: c, FinalFrom: c, SecSweep: &vsSecSweep{At: at, Complete: true, Through: c}}
	}
	before := pair(ran.Add(-time.Minute))
	if ok, why := vsFinalEligible(before, "s", true, ""); !ok || !before.canUseJournal("s", ran) {
		t.Fatal("the marks must count before, or the test proves nothing:", why)
	}
	if files, perms := vsDropMarksBefore(&before, ran); !files || !perms {
		t.Fatal("old marks were kept")
	}
	if ok, _ := vsFinalEligible(before, "s", true, ""); ok || before.canUseJournal("s", ran) || before.SecSweep != nil {
		t.Fatalf("the next copy would not compare every file: %+v", before)
	}
	after := pair(ran.Add(time.Minute))
	if files, perms := vsDropMarksBefore(&after, ran); files || perms || after.Journal.ID == "" || after.FinalFrom.ID == "" || after.SecSweep == nil {
		t.Fatal("a full comparison made after it counts")
	}
	never := pair(ran)
	if files, perms := vsDropMarksBefore(&never, time.Time{}); files || perms || never.Journal.ID == "" {
		t.Fatal("this computer never ran as the moved server")
	}
}

// A drive that was compared whole after the rollback keeps its position; only
// the older comparison of its permissions goes, and the log must not say that
// every file is compared (lab, 2026-12-22).
func TestAWholeCompareAfterARollbackIsNotForgotten(t *testing.T) {
	ran := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	c := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: ran.Add(time.Minute)}
	p := vsPair{Letter: "D", FileSystem: "NTFS", State: "done", LastPass: c.Checked, LastOK: c.Checked, WholeAt: c.Checked, Journal: c, FinalFrom: c, SecSweep: &vsSecSweep{At: ran.Add(-time.Hour), Complete: true}}
	files, perms := vsDropMarksBefore(&p, ran)
	if files || !perms || p.SecSweep != nil {
		t.Fatalf("files %v, permissions %v: %+v", files, perms, p)
	}
	if ok, why := vsFinalEligible(p, "s", true, ""); !ok {
		t.Fatal("the final copy may use the whole compare's position:", why)
	}
	if say := vsDroppedMarksSay("D", files, perms); say == "" || strings.Contains(say, "next copy compares every file") {
		t.Fatal(say)
	}
	if say := vsDroppedMarksSay("D", true, true); !strings.Contains(say, "next copy compares every file") {
		t.Fatal(say)
	}
	if say := vsDroppedMarksSay("D", false, false); say != "" {
		t.Fatal(say)
	}
}

// A job rolled back on an older version may have copied from the old position
// since, which left a newer one behind: only a recorded whole compare counts.
func TestANewerPositionAloneIsNoProofAfterARollback(t *testing.T) {
	ran := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	c := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: ran.Add(time.Hour)}
	p := vsPair{Letter: "D", FileSystem: "NTFS", State: "done", LastPass: c.Checked, LastOK: c.Checked, Journal: c, FinalFrom: c}
	for name, whole := range map[string]time.Time{"older version": {}, "compared before it": ran.Add(-time.Hour)} {
		q := p
		q.WholeAt = whole
		if files, _ := vsDropMarksBefore(&q, ran); !files || q.Journal.ID != "" || q.FinalFrom.ID != "" {
			t.Fatalf("%s: the newer position was trusted: %+v", name, q)
		}
	}
	if files, _ := vsDropMarksBefore(&p, time.Time{}); files {
		t.Fatal("a job that was never rolled back keeps its position")
	}
}
