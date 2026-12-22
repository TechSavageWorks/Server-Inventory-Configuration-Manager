package main

import (
	"testing"
	"time"
)

// Rule 383: once the moved server ran on this computer's drives, a journal
// position from before that is no proof of what is on them.
func TestMarksFromBeforeTheMovedServerRanAreForgotten(t *testing.T) {
	ran := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	pair := func(at time.Time) vsPair {
		c := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: at}
		return vsPair{Letter: "D", FileSystem: "NTFS", State: "done", LastPass: at, LastOK: at, Journal: c, FinalFrom: c, SecSweep: &vsSecSweep{At: at, Complete: true, Through: c}}
	}
	before := pair(ran.Add(-time.Minute))
	if ok, why := vsFinalEligible(before, "s", true, ""); !ok || !before.canUseJournal("s", ran) {
		t.Fatal("the marks must count before, or the test proves nothing:", why)
	}
	if !vsDropMarksBefore(&before, ran) {
		t.Fatal("old marks were kept")
	}
	if ok, _ := vsFinalEligible(before, "s", true, ""); ok || before.canUseJournal("s", ran) || before.SecSweep != nil {
		t.Fatalf("the next copy would not compare every file: %+v", before)
	}
	after := pair(ran.Add(time.Minute))
	if vsDropMarksBefore(&after, ran) || after.Journal.ID == "" || after.FinalFrom.ID == "" || after.SecSweep == nil {
		t.Fatal("a full comparison made after it counts")
	}
	never := pair(ran)
	if vsDropMarksBefore(&never, time.Time{}) || never.Journal.ID == "" {
		t.Fatal("this computer never ran as the moved server")
	}
}
