package main

import (
	"strings"
	"testing"
	"time"
)

// Lab, 2026-12-23: the final copy checked only the top folder and its own
// changes on D:, because the last whole comparison had no journal position
// (rule 438).
func TestPermissionsAreComparedBeforeTheStopWhenTheLastComparisonCannotCount(t *testing.T) {
	now := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)
	p := vsPair{Letter: "d", Dest: `D:\`, FileSystem: "NTFS", LastOK: now, Journal: vsCursor{ID: "vol-1", Next: 9}}
	p.SecSweep = &vsSecSweep{At: now.Add(-2 * time.Hour), Complete: true}
	if !vsSecSweepDue(p, now) {
		t.Fatal("a comparison without a journal position is not made again")
	}
	p.SecSweep.Through = vsCursor{ID: "vol-0", Next: 5}
	if !vsSecSweepDue(p, now) {
		t.Fatal("the journal was made anew and nothing is compared again")
	}
	p.SecSweep.Through.ID = "vol-1"
	if vsSecSweepDue(p, now) {
		t.Fatal("a comparison that counts is made again")
	}
	p.SecSweep.Through.Next = 0
	if ok, why := vsSecSweepUsable(p, ""); !ok {
		t.Fatal("a comparison made right after the journal was made anew does not count: " + why)
	}
	p.SecSweep.Through, p.SecSweep.At = vsCursor{}, now.Add(-time.Minute)
	if vsSecSweepDue(p, now) {
		t.Fatal("compares again after every pass")
	}
	for _, c := range []struct {
		name                          string
		usable, journal, files, first bool
		mode                          string
	}{
		{"it counts", true, false, false, false, ""},
		{"disk, journal readable", false, true, false, true, ""},
		{"disk, no journal, just compared", false, false, false, false, ""},
		{"files, journal readable", false, true, true, true, ""},
		{"files, no journal: compared after the stop", false, false, true, false, ""},
		{"files, everything after the stop", false, true, true, false, vsVerifyDowntime},
	} {
		if got := lcPermsFirst(p, c.usable, c.journal, c.files, c.mode, now); got != c.first {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if !lcPermsFirst(p, false, false, false, "", now.Add(time.Hour)) {
		t.Error("disk, no journal, compared an hour ago: not compared again")
	}
	for _, q := range []vsPair{{Letter: "D", FileSystem: "NTFS", LastOK: now}, {Letter: "D", Dest: `D:\`, FileSystem: "ReFS", LastOK: now}, {Letter: "D", Dest: `D:\`, FileSystem: "NTFS"}} {
		if lcPermsFirst(q, false, true, false, "", now) {
			t.Errorf("compares a drive that has no copy to compare: %+v", q)
		}
	}
	if text := lcPermsUnsure(p, "the journal is off"); !strings.Contains(text, "changed after "+uiWhen(p.SecSweep.At)+" may be missing on the moved server") {
		t.Error(text)
	}
	p.SecSweep = nil
	if text := lcPermsUnsure(p, "the journal is off"); !strings.Contains(text, "were not compared whole") {
		t.Error(text)
	}
}
