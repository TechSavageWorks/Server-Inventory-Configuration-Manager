//go:build windows

package main

import (
	"context"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// A position before the oldest record left is gone, also position 0, which a
// read would take as "from the start" without an error (rule 425).
func TestAPositionThatWasCutOffIsNotReached(t *testing.T) {
	m := replMark{ID: 1, First: 4096, Next: 9000}
	for from, want := range map[int64]bool{0: false, 4095: false, 4096: true, 9000: true} {
		if m.reaches(from) != want {
			t.Fatal(from)
		}
	}
	if (replMark{Lowest: 500, Next: 900}).reaches(400) {
		t.Fatal("a position from an earlier journal")
	}
}

func TestMakingAJournalLargerKeepsItsRecords(t *testing.T) {
	_, letter, detach := replTestNTFSDisk(t, 3<<30)
	defer detach()
	drive := letter[:1]
	if err := vsTurnOnJournal(drive); err != nil {
		t.Fatal(err)
	}
	read := func() replMark {
		t.Helper()
		volume, err := replOpenVolume(`\\.\` + letter[:2])
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(volume)
		mark, err := replQueryJournal(volume)
		if err != nil {
			t.Fatal(err)
		}
		return mark
	}
	before := read()
	for i := 0; i < 2; i++ { // a second press changes nothing
		was, is, err := vsGrowJournal(drive, 256<<20)
		if err != nil || is < 256<<20 || (i == 0) != (was == before.Size) || (i == 1 && was != is) {
			t.Fatal(i, was, is, err)
		}
	}
	after := read()
	if before.Size >= 256<<20 || after.Size < 256<<20 || after.ID != before.ID || after.First != before.First || after.Next < before.Next {
		t.Fatalf("%+v %+v", before, after)
	}
	reply, err := vsReadChanges(context.Background(), vsJournalRequest{Drive: drive})
	if err != nil || reply.Size != after.Size || reply.Short {
		t.Fatalf("%+v %v", reply, err)
	}
	if _, _, err := vsGrowJournal(drive, 1<<30); err != nil {
		t.Log("1 GB:", err)
	}
}

// Rule 436: before the first copy, with all records kept.
func TestTheAgentMakesASmallJournalLarger(t *testing.T) {
	number, letter, detach := replTestNTFSDisk(t, 40<<30)
	defer detach()
	replTestSmallJournal(t, letter)
	before := replTestJournal(t, letter)
	lines := []string{}
	log := func(line string) { lines = append(lines, line); t.Log(line) }
	marks := replJournalMarks([]int{number})
	replGrowJournals("job", marks, log)
	after := replTestJournal(t, letter)
	if after.ID != before.ID || after.First != before.First || after.Size < 256<<20 || len(lines) != 1 || !strings.Contains(lines[0], letter[:2]) {
		t.Fatalf("%+v %+v %v", before, after, lines)
	}
	for name, mark := range marks {
		if strings.Contains(lines[0], replVolumeLabel(name)) && mark.Size != after.Size {
			t.Fatalf("the round goes on with %+v", mark)
		}
	}
	if replGrowJournals("job", replJournalMarks([]int{number}), log); len(lines) != 1 {
		t.Fatal("made larger twice")
	}
	opened := &replOpenedDisks{Short: []replShortJournal{replShortJournalOf([]string{letter}, "", after.Size, after.Size, false)}}
	replGrowShortJournals(opened, log)
	if got := replTestJournal(t, letter); got.Size <= after.Size || got.ID != before.ID || opened.Short[0].Want != 0 {
		t.Fatalf("%+v %+v", got, opened.Short[0])
	}
}
