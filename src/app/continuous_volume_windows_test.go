//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"serverinventory/internal/continuousrepl"
)

// A real round on the runner's own volume: a file written after the seed
// snapshot lies inside the round's changed ranges and reads back from the
// round's shadow copy, while the MFT is not read whole.
func TestContinuousVolumeRoundOnTheTestVolume(t *testing.T) {
	dir := t.TempDir()
	mount, err := windows.UTF16PtrFromString(filepath.VolumeName(dir) + `\`)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, 64)
	if err = windows.GetVolumeNameForVolumeMountPoint(mount, &buffer[0], uint32(len(buffer))); err != nil {
		t.Fatal(err)
	}
	volume := windows.UTF16ToString(buffer)
	src, err := newCRVolumeSource(volume, filepath.Join(dir, "state"), func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seed, err := src.Seed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b0 := seed.Boundary()
	if list, _ := seed.Changed(); list != nil {
		t.Fatal("a seed snapshot lists changes")
	}
	seed.Close()
	data := make([]byte, 768<<10)
	rand.Read(data)
	path := filepath.Join(dir, "changed.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(data)
	f.Sync()
	f.Close()
	snap, err := src.Snapshot(ctx, b0)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if b := snap.Boundary(); b.Journal != b0.Journal || b.Next <= b0.Next {
		t.Fatalf("boundary did not move: %+v then %+v", b0, b)
	}
	changed, _ := snap.Changed()
	runs, err := replPathRuns(path)
	if err != nil || len(runs) == 0 {
		t.Fatalf("file runs: %v %v", runs, err)
	}
	clusterSize, _, err := replNTFSGeometry(windows.Handle(snap.(*crSnapshot).file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for _, run := range runs {
		start, length := run.Start*clusterSize, run.Count*clusterSize
		covered := false
		for _, e := range changed {
			covered = covered || e.Offset <= start && start+length <= e.Offset+e.Length
		}
		if !covered {
			t.Fatalf("file clusters %d+%d are not in the round's changes", run.Start, run.Count)
		}
		part := make([]byte, length)
		if _, err = snap.ReadAt(part, start); err != nil {
			t.Fatal(err)
		}
		got = append(got, part...)
	}
	if !bytes.Equal(got[:len(data)], data) {
		t.Fatal("the file read from the round's shadow copy differs")
	}
	reader, err := newReplMFTReader(snap.(*crSnapshot).file.Name())
	if err != nil {
		t.Fatal(err)
	}
	var mft, inRound, total int64
	for _, r := range reader.mftRuns {
		mft += r.Count * clusterSize
		for _, e := range changed {
			lo, hi := r.Start*clusterSize, (r.Start+r.Count)*clusterSize
			if e.Offset+e.Length > lo && e.Offset < hi {
				a, b := e.Offset, e.Offset+e.Length
				if a < lo {
					a = lo
				}
				if b > hi {
					b = hi
				}
				inRound += b - a
			}
		}
	}
	reader.Close()
	for _, e := range changed {
		total += e.Length
	}
	t.Logf("round reads %d bytes; %d of the MFT's %d", total, inRound, mft)
	if mft > 16<<20 && inRound*2 > mft {
		t.Fatalf("the round reads %d of the MFT's %d bytes", inRound, mft)
	}
	var _ continuousrepl.VolumeSnapshot = snap
}
