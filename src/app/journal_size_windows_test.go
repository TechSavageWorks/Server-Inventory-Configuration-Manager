//go:build windows

package main

import (
	"context"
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
