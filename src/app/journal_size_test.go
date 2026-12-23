package main

import (
	"strings"
	"testing"
	"time"
)

func TestAJournalGrowsWithinItsLimits(t *testing.T) {
	for size, want := range map[int64]int64{0: 0, 8 << 20: 128 << 20, 32 << 20: 128 << 20, 64 << 20: 256 << 20, 512 << 20: 1 << 30, 1 << 30: 0, 4 << 30: 0} {
		if got := journalWant(size); got != want {
			t.Fatalf("%d: %d, want %d", size, got, want)
		}
	}
}

// Rule 425: the text says whether a larger journal helps at once, only after
// the next restart, or was made already.
func TestAShortJournalSaysWhatHelps(t *testing.T) {
	const mb = 1 << 20
	now := replShortJournalOf([]string{`C:\Mount\`, `C:\`}, "disk", 32*mb, 32*mb, false)
	if now.Drive != "C" || now.Want != 128*mb || !strings.Contains(now.Text, "for C: on the old server (its change journal, 32 MB)") || strings.Contains(now.Text, "restart") {
		t.Fatalf("%+v", now)
	}
	later := replShortJournalOf([]string{`C:\`}, "disk", 32*mb, 30*mb, true)
	if later.Want != 128*mb || !strings.Contains(later.Text, "next restart on") {
		t.Fatalf("%+v", later)
	}
	grown := replShortJournalOf([]string{`C:\`}, "disk", 128*mb, 34*mb, true)
	if grown.Want != 0 || !strings.Contains(grown.Text, "no restart is needed for the cutover") {
		t.Fatalf("%+v", grown)
	}
	if mounted := replShortJournalOf([]string{`C:\Data\`}, `C:\Data\`, 32*mb, 32*mb, false); mounted.Drive != "" {
		t.Fatalf("no letter, no button: %+v", mounted)
	}
}

func TestAPressAsksForTheSizeTheJobSaw(t *testing.T) {
	status := replJobStatus{ShortJournals: []replShortJournal{{Drive: "C", Size: 32 << 20, Want: 128 << 20}}}
	plan := &vsPlan{Pairs: []vsPair{{Letter: "D", JournalShort: 64 << 20}, {Letter: "E"}}}
	if c, d, e := journalShortWant(status, plan, "C"), journalShortWant(status, plan, "D"), journalShortWant(status, nil, "E"); c != 128<<20 || d != 256<<20 || e != 0 {
		t.Fatal(c, d, e)
	}
}

// The log says why a cutover compares a drive whole first.
func TestTheLogSaysWhyADriveIsComparedFirst(t *testing.T) {
	mark := vsCursor{ID: "00000001-0000000000000002", Next: 9, Scope: "s"}
	p := vsPair{Letter: "D", Dest: `D:\`, FileSystem: "NTFS", State: "done", LastOK: time.Now(), Failed: 2}
	if why := vsCompareFirstWhy(p, mark, true); !vsCompareFirst(p, mark, true) || !strings.Contains(why, "2 files could not be copied") {
		t.Fatal(why)
	}
	p.FinalFrom = vsCursor{ID: "00000001-0000000000000001", Next: 5, Scope: "s"}
	if why := vsCompareFirstWhy(p, mark, true); !vsCompareFirst(p, mark, true) || !strings.Contains(why, "not the one of the last") {
		t.Fatal(why)
	}
	p.FinalFrom = mark
	if vsCompareFirst(p, mark, true) {
		t.Fatal("nothing to compare first")
	}
}
