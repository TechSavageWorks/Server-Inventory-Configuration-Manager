package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"testing"
)

// Rule 418: a change journal that lost its oldest records begins with a hole.
func TestAJournalThatWasCutOffIsReadAtItsEnd(t *testing.T) {
	layout := []replRun{{replHole, 100}, {5000, 16}, {7000, 16}}
	got := replFileRuns(layout, 4096, []replByteRange{{50 * 4096, 4096}, {115*4096 + 8, 2 * 4096}})
	if want := []replRun{{5015, 1}, {7000, 2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, not %v", got, want)
	}
	if got := replWithoutHoles(layout); !reflect.DeepEqual(got, layout[1:]) {
		t.Fatalf("%v", got)
	}
}

// Rule 419: folder lists are compared, since no record tells of their changes.
func TestChangedFolderListsAreFound(t *testing.T) {
	index := make([]byte, 72)
	binary.LittleEndian.PutUint32(index, replAttrIndex)
	binary.LittleEndian.PutUint32(index[4:], 72)
	index[8] = 1
	binary.LittleEndian.PutUint16(index[32:], 64)
	copy(index[64:], []byte{0x11, 0x14, 0x40, 0}) // 20 clusters at 64
	records := [][]byte{replTestMFTRecord([]byte{0x11, 0x10, 0x20, 0}, index)}
	_, scan, err := replMovedRuns(nil, func(each func(int64, []byte) error) error { return each(20, records[0]) })
	if err != nil || !reflect.DeepEqual(scan.Folders, []replRun{{64, 20}}) {
		t.Fatalf("%v %v", scan.Folders, err)
	}

	sums := func(content byte) []replFolderSum {
		out := []replFolderSum{}
		for i, piece := range replFolderPieces([]replRun{{300, 2}, {64, 20}}) {
			data := bytes.Repeat([]byte{byte(i)}, int(piece.Count))
			if piece.Start == 80 {
				data[1] = content
			}
			out = append(out, replFolderSum{Start: piece.Start, Sum: replFolderHash(piece.Count, data), count: piece.Count})
		}
		return out
	}
	store, err := newReplTrackStore(t.TempDir(), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveFolders("vol", sums(1)); err != nil {
		t.Fatal(err)
	}
	saved, err := store.LoadFolders("vol")
	if err != nil {
		t.Fatal(err)
	}
	if got := replChangedFolders(saved, sums(1)); len(got) != 0 {
		t.Fatalf("unchanged lists: %v", got)
	}
	if got := replChangedFolders(saved, sums(2)); !reflect.DeepEqual(got, []replRun{{80, 4}}) {
		t.Fatalf("one changed list: %v", got)
	}
	if got := replChangedFolders(nil, sums(1)); !reflect.DeepEqual(got, []replRun{{64, 16}, {80, 4}, {300, 2}}) {
		t.Fatalf("no earlier round: %v", got)
	}
	raw, _ := os.ReadFile(store.foldersPath("vol"))
	raw[3] ^= 1
	os.WriteFile(store.foldersPath("vol"), raw, 0600)
	if _, err := store.LoadFolders("vol"); err == nil {
		t.Fatal("a damaged record was believed")
	}
}

// The log of a miss names the clusters that differ from the last reading.
func TestTheChangedClustersOfAChunkAreKnown(t *testing.T) {
	disk := make([]byte, 64*512)
	path := t.TempDir() + "/tracking/vol.sums"
	read := func() *replClusterSums {
		c := &replClusterSums{Reader: bytes.NewReader(disk), Path: path, ClusterSize: 512, Clusters: 60}
		buffer := make([]byte, 16*512)
		for at := 0; at < len(disk); at += len(buffer) {
			if n, err := c.ReadAt(buffer, int64(at)); n != len(buffer) || err != nil || !bytes.Equal(buffer, disk[at:at+n]) {
				t.Fatal(n, err)
			}
		}
		return c
	}
	if got := read().changedIn(0, 64); len(got) != 0 {
		t.Fatalf("the first reading proves nothing: %v", got)
	}
	disk[15*512], disk[16*512+511], disk[40*512], disk[62*512] = 1, 1, 1, 1
	c := read()
	if got := c.changedIn(0, 64); !reflect.DeepEqual(got, []replRun{{15, 2}, {40, 1}}) {
		t.Fatalf("%v", got)
	}
	if got := c.changedIn(16, 32); !reflect.DeepEqual(got, []replRun{{16, 1}}) {
		t.Fatalf("%v", got)
	}
	if got := read().changedIn(0, 64); len(got) != 0 {
		t.Fatalf("read again: %v", got)
	}
	if got := (*replClusterSums)(nil).changedIn(0, 64); got != nil {
		t.Fatalf("%v", got)
	}
}
