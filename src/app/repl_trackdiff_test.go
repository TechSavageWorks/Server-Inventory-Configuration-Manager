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
