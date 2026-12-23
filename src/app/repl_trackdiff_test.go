package main

import (
	"reflect"
	"testing"
)

func TestTrackDiffFileRunsMapBytesToClusters(t *testing.T) {
	// A file in two pieces: clusters 100-103, then 500-509 (4 KiB clusters).
	runs := []replRun{{100, 4}, {500, 10}}
	got := replFileRuns(runs, 4096, []replByteRange{{0, 1}, {4096*3 + 10, 4096 * 2}, {4096 * 13, 4096}, {4096 * 99, 1}})
	want := []replRun{{100, 1}, {103, 1}, {500, 2}, {509, 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// The runs after a system file's data belong to its other streams, such as
// $MFT's own bitmap: nothing compares those, so a round has to read them.
func TestTheStreamsAfterASystemFilesDataAreStillRead(t *testing.T) {
	runs := []replRun{{100, 4}, {300, 4}, {900, 2}}
	if got, want := replFileStart(runs, 4096, 5*4096+1), []replRun{{100, 4}, {300, 2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if got := replFileStart(runs, 4096, 8*4096); !reflect.DeepEqual(got, runs[:2]) {
		t.Fatalf("%v", got)
	}
}

func TestTrackDiffChangedBytesAndRecords(t *testing.T) {
	prev := make([]byte, 40)
	cur := make([]byte, 44)
	cur[5], cur[25] = 1, 1
	if got, want := replChangedBytes(prev, cur, 8), []replByteRange{{0, 8}, {24, 8}, {40, 4}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bytes: got %v want %v", got, want)
	}
	if got, want := replChangedRecords([]uint64{1, 2, 3, 4}, []uint64{1, 9, 9, 4, 5, 6}, 1024), []replByteRange{{1024, 2048}, {4096, 2048}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("records: got %v want %v", got, want)
	}
	if replRecordHash([]byte("FILE0")) == replRecordHash([]byte("FILE1")) {
		t.Fatal("record hash ignores content")
	}
}

func TestTrackDiffSubtractRuns(t *testing.T) {
	got := replSubtractRuns([]replRun{{0, 10}, {5, 10}, {40, 5}}, []replRun{{3, 2}, {12, 1}, {40, 5}})
	if want := []replRun{{0, 3}, {5, 7}, {13, 2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("subtract: got %v want %v", got, want)
	}
}

func TestTrackDiffRecordsAreSavedTogether(t *testing.T) {
	store, err := newReplTrackStore(t.TempDir(), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.LoadRecords("vol", 3); err == nil {
		t.Fatal("missing records loaded")
	}
	if err = store.SaveRecords("vol", []uint64{7, 8}, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	hashes, raw, err := store.LoadRecords("vol", 3)
	if err != nil || !reflect.DeepEqual(hashes, []uint64{7, 8}) || !reflect.DeepEqual(raw, []byte{1, 2, 3}) {
		t.Fatalf("%v %v %v", hashes, raw, err)
	}
	if _, _, err = store.LoadRecords("vol", 4); err == nil {
		t.Fatal("a bitmap of another size loaded")
	}
	if err = store.SaveRecords("vol", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.LoadRecords("vol", 3); err == nil {
		t.Fatal("removed records loaded")
	}
}

// Rule 435: clusters that NTFS reserved behind the journal's last record, or
// gave to one of its own files since the last round, are read too.
func TestReservedClustersOfTheJournalAreRead(t *testing.T) {
	layout := []replRun{{replHole, 16}, {500, 16}, {900, 16}}
	if got, want := replFileFrom(layout, 4096, 30*4096+88), []replRun{{514, 2}, {900, 16}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if got := replFileFrom(layout, 4096, 48*4096); len(got) != 0 {
		t.Fatalf("a journal without reserved clusters: %v", got)
	}
	if got, want := replCommonRuns([]replRun{{10, 10}, {40, 2}}, []replRun{{15, 100}}), []replRun{{15, 5}, {40, 2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if got := replCommonRuns([]replRun{{10, 10}}, []replRun{{20, 5}}); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}
