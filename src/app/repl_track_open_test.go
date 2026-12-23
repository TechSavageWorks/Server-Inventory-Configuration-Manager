package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Rule 416: Windows writes no new record for a file that stays open, so every
// round reads the files whose close it has not seen.
func TestAFileIsReadUntilItsCloseIsSeen(t *testing.T) {
	open := replOpenFrom([][2]uint64{{7, 70}})
	open.note(1, 10, 0x1)              // written, still open
	open.note(2, 10, 0x1)              // written
	open.note(2, 10, 0x1|replUsnClose) // and closed
	open.note(7, 70, 0x1|replUsnClose) // open since an earlier round, closed now
	open.note(3, 30, 0x1|replUsnClose) // closed
	open.note(3, 30, 0x2)              // and written again
	if want := (replOpenFiles{1: 10, 3: 30}); !reflect.DeepEqual(open, want) || !reflect.DeepEqual(replOpenFrom(open.list()), want) {
		t.Fatalf("%v", open)
	}

	boot := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		first  int64
		oldest time.Time
		want   bool
	}{
		{0, boot.Add(time.Hour), true},             // never cut off
		{4096, boot.Add(-24 * time.Hour), true},    // from before the start
		{4096, boot.Add(-10 * time.Minute), false}, // the clock may have been set
		{4096, boot.Add(time.Hour), false},
		{4096, time.Time{}, false},
	} {
		if got := replJournalReachesStart(c.first, c.oldest, boot); got != c.want {
			t.Fatalf("%+v: %v", c, got)
		}
	}
	if replJournalReachesStart(4096, boot, time.Time{}) {
		t.Fatal("an unknown start proves nothing")
	}
}

// Rule 417: the last round of a cutover reads only what changed when
// everything was compared shortly before.
func TestTheLastRoundNeedsAWholeComparisonShortlyBefore(t *testing.T) {
	now := time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC)
	track := func(ago time.Duration) replVolumeTrack {
		return replVolumeTrack{LastCheck: now.Add(-ago), Whole: now.Add(-ago).Unix()}
	}
	plain := context.Background()
	final, ahead := replWithRead(plain, true, true), replWithRead(plain, false, true)
	if replWholeNow(plain, track(time.Hour), now) != "" || replWholeNow(plain, track(7*time.Hour), now) == "" {
		t.Fatal("an ordinary round")
	}
	if replWholeNow(ahead, track(time.Minute), now) == "" {
		t.Fatal("the round before a cutover compares everything")
	}
	if replWholeNow(final, track(time.Hour), now) != "" {
		t.Fatal("compared an hour ago")
	}
	missed := track(time.Hour)
	missed.Whole = 0
	for _, old := range []replVolumeTrack{track(3 * time.Hour), missed, track(-time.Hour)} {
		if replWholeNow(final, old, now) == "" {
			t.Fatalf("%+v", old)
		}
	}
}

func TestAMissedChunkIsNamed(t *testing.T) {
	lines := replMissLines("C:", []int{4}, 4<<20, 1<<20, 4096, func(from, to int64) []string {
		if from != 3840 || to != 4864 {
			t.Fatal(from, to)
		}
		return []string{"master.mdf (record 99)", "b", "c", "d", "e", "f", "g", "h", "i"}
	}, nil)
	if len(lines) != 1 || !strings.Contains(lines[0], "disk offset 16777216, clusters 3840 to 4863 of the volume: which of them changed is not known. They belong to master.mdf (record 99), b") || !strings.HasSuffix(lines[0], "and 1 more") {
		t.Fatal(lines)
	}
	// Known clusters are named one by one, with their own files only.
	lines = replMissLines("C:", []int{4}, 4<<20, 1<<20, 4096, func(from, to int64) []string {
		if from == 3900 && to == 3902 {
			return []string{`the folder list of Windows\msadc (record 7)`}
		}
		return nil
	}, func(from, to int64) []replRun { return []replRun{{3900, 2}, {4000, 1}} })
	if len(lines) != 1 || !strings.HasSuffix(lines[0], `changed clusters 3900 to 3901: the folder list of Windows\msadc (record 7); 4000 to 4000: no file (free space or the volume's own areas)`) {
		t.Fatal(lines)
	}
}

func TestTheLogNamesTheLargestFilesReadWhole(t *testing.T) {
	var none replLargeReads
	none.add(`pagefile.sys`, 8<<30, true) // these read as free space
	none.add(`System Volume Information\241{3808876B-c176-4e48-b7ae-04046e6cc752}`, 3<<30, true)
	if none.text() != "" {
		t.Fatal(none.text())
	}
	var l replLargeReads
	for i, name := range []string{"a", "b", "c", "d", "e", "f"} {
		l.add(`Data\`+name, int64(i+1)<<30, i == 5)
	}
	if got := l.text(); !strings.HasPrefix(got, `the largest of the changed files, each read whole, with its size: Data\f 6.0 GB (open), Data\e 5.0 GB,`) || !strings.HasSuffix(got, ", 1 more.") {
		t.Fatal(got)
	}
}
