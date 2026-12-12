package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"serverinventory/internal/continuousrepl"
)

func TestContinuousFileRunsMapBytesToClusters(t *testing.T) {
	// A file in two pieces: clusters 100-103, then 500-509 (4 KiB clusters).
	runs := []replRun{{100, 4}, {500, 10}}
	got := crFileRuns(runs, 4096, []crByteRange{{0, 1}, {4096*3 + 10, 4096 * 2}, {4096 * 13, 4096}, {4096 * 99, 1}})
	want := []replRun{{100, 1}, {103, 1}, {500, 2}, {509, 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestContinuousChangedBytesAndRecords(t *testing.T) {
	prev := make([]byte, 40)
	cur := make([]byte, 44)
	cur[5], cur[25] = 1, 1
	got := crChangedBytes(prev, cur, 8)
	want := []crByteRange{{0, 8}, {24, 8}, {40, 4}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bytes: got %v want %v", got, want)
	}
	records := crChangedRecords([]uint64{1, 2, 3, 4}, []uint64{1, 9, 9, 4, 5, 6}, 1024)
	if want := []crByteRange{{1024, 2048}, {4096, 2048}}; !reflect.DeepEqual(records, want) {
		t.Fatalf("records: got %v want %v", records, want)
	}
}

func TestContinuousSubtractAndExtents(t *testing.T) {
	got := crSubtractRuns([]replRun{{0, 10}, {5, 10}, {40, 5}}, []replRun{{3, 2}, {12, 1}, {40, 5}})
	if want := []replRun{{0, 3}, {5, 7}, {13, 2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("subtract: got %v want %v", got, want)
	}
	ext := crExtents([]replRun{{2, 2}, {9, 3}}, 512, 5000)
	if want := []continuousrepl.Extent{{Offset: 1024, Length: 1024}, {Offset: 4608, Length: 392}}; !reflect.DeepEqual(ext, want) {
		t.Fatalf("extents: got %v want %v", ext, want)
	}
}

func TestContinuousRoundBaseIsCheckedAndPruned(t *testing.T) {
	dir := t.TempDir()
	b1 := continuousrepl.Boundary{Volume: `\\?\Volume{x}\`, Journal: 7, Next: 100}
	b2, b3 := b1, b1
	b2.Next, b3.Next = 200, 300
	base := &crRoundBase{ClusterSize: 4096, Clusters: 20, RecordSize: 1024, Raw: []byte{1, 2, 3}, Clean: []byte{1, 0, 3}, Locations: []uint64{5, 6}, Hashes: []uint64{7}}
	for _, b := range []continuousrepl.Boundary{b1, b2, b3} {
		if err := crSaveBase(dir, b, base); err != nil {
			t.Fatal(err)
		}
	}
	got, err := crLoadBase(dir, b2)
	if err != nil || !reflect.DeepEqual(got, base) {
		t.Fatalf("%v %+v", err, got)
	}
	crPruneBases(dir, b2, b3)
	if _, err = crLoadBase(dir, b1); !errors.Is(err, errCRBase) {
		t.Fatalf("pruned base still read: %v", err)
	}
	path := crBasePath(dir, b3)
	data, _ := os.ReadFile(path)
	data[len(data)/2] ^= 1
	os.WriteFile(path, data, 0600)
	if _, err = crLoadBase(dir, b3); !errors.Is(err, errCRBase) {
		t.Fatalf("damaged base read: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 || filepath.Base(crBasePath(dir, b2)) != entries[0].Name() && filepath.Base(crBasePath(dir, b2)) != entries[1].Name() {
		t.Fatalf("unexpected files %v", entries)
	}
}
