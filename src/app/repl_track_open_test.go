package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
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

// Rule 646: records cut off while they are read are no reason to give up.
func TestAJournalCutWhileItIsReadIsReadAgain(t *testing.T) {
	begins, tries := int64(500), []int64{}
	read := func(first int64) error {
		tries = append(tries, first)
		if len(tries) < 3 {
			begins += 100
		}
		if first < begins {
			return errReplJournalCut
		}
		return nil
	}
	first, err := replReadCutJournal(400, read, func() (int64, error) { return begins, nil })
	if err != nil || first != 700 || fmt.Sprint(tries) != "[400 600 700]" {
		t.Errorf("began at %d, %v, tries %v", first, err, tries)
	}
	n := 0
	if _, err := replReadCutJournal(400, func(int64) error { n++; return errReplJournalCut }, func() (int64, error) { return 400, nil }); err == nil || n != 10 {
		t.Errorf("a journal cut off again and again: %v after %d", err, n)
	}
	n = 0
	if _, err := replReadCutJournal(400, func(int64) error { n++; return errors.New("other") }, nil); err == nil || n != 1 {
		t.Errorf("another error: %v after %d", err, n)
	}
}

// Rule 434: when the journal does not go back far enough, Windows is asked
// about every file whose last record is gone.
func TestFilesWithoutARecordAreAskedAbout(t *testing.T) {
	standard := func(usn int64) []byte {
		a := make([]byte, 24+72)
		binary.LittleEndian.PutUint32(a, 0x10)
		binary.LittleEndian.PutUint32(a[4:], uint32(len(a)))
		binary.LittleEndian.PutUint16(a[20:], 24)
		binary.LittleEndian.PutUint64(a[24+64:], uint64(usn))
		return a
	}
	pairs := []byte{0x11, 0x01, 0x40, 0}
	number := func(record []byte, sequence uint16, flags uint16) []byte {
		binary.LittleEndian.PutUint16(record[16:], sequence)
		binary.LittleEndian.PutUint16(record[22:], flags)
		return record
	}
	records := map[int64][]byte{
		11: number(replTestMFTRecord(pairs, standard(1), replTestFileName(5, "$Extend")), 11, 1),
		40: number(replTestMFTRecord(pairs, standard(100), replTestFileName(5, "old.mdf")), 3, 1),
		41: number(replTestMFTRecord(pairs, standard(9000), replTestFileName(5, "new.mdf")), 4, 1),
		42: number(replTestMFTRecord(pairs, replTestFileName(5, "never.mdf")), 5, 1),
		43: number(replTestMFTRecord(pairs, standard(100), replTestFileName(5, "pagefile.sys")), 6, 1),
		44: number(replTestMFTRecord(pairs, standard(100), replTestFileName(11, "$UsnJrnl")), 7, 1),
		45: number(replTestMFTRecord(pairs, standard(100), replTestFileName(5, "folder with a stream")), 8, 3),
		46: number(replTestMFTRecord(pairs), 9, 1),
		48: number(replTestMFTRecord(pairs, standard(10000), replTestFileName(5, "written since")), 11, 1),
		47: number(replTestMFTRecord(pairs, standard(100), replTestFileName(5, "deleted")), 10, 0),
	}
	binary.LittleEndian.PutUint64(records[46][32:], 40|3<<48) // more of old.mdf
	_, scan, err := replMovedRuns(nil, func(each func(int64, []byte) error) error {
		for i := int64(0); i < 50; i++ {
			if record := records[i]; record != nil {
				if err := each(i, record); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := []uint64{}
	for _, f := range replAskFiles(scan.Files, 4096, 10000) {
		got = append(got, f.File)
		if f.Parent&0xFFFFFFFFFFFF != 5 {
			t.Errorf("the folder of %x is %x", f.File, f.Parent)
		}
	}
	if want := []uint64{40 | 3<<48, 42 | 5<<48, 45 | 8<<48, 48 | 11<<48}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%x, want %x", got, want)
	}
}
