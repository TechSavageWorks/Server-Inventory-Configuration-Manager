package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// vmLiveBatch applies one live batch the way a receiver session does:
// open with live set, WriteRanges, Finish with the merged hashes.
func vmLiveBatch(t *testing.T, target string, points *vmPointOptions, ranges []vmLiveRange, at time.Time) *vmCopyState {
	t.Helper()
	sink := &vmLocalSink{target: target, points: points, live: true}
	state, resumed, err := sink.Open("source.raw", sink2Size(t, target), 1<<20)
	if err != nil || !resumed {
		t.Fatalf("open: %v %v", resumed, err)
	}
	hashes, _, err := sink.WriteRanges(ranges)
	if err != nil {
		t.Fatal(err)
	}
	for index, hash := range hashes {
		state.Hashes[index] = hash
	}
	state.PointAt, state.Round = at, "job@live"
	finished, err := sink.Finish(context.Background(), state, false)
	if err != nil {
		t.Fatal(err)
	}
	return finished
}

func sink2Size(t *testing.T, target string) int64 {
	state, err := loadVMCopyState(target)
	if err != nil {
		t.Fatal(err)
	}
	return state.Size
}

func vmApplyRanges(data []byte, ranges []vmLiveRange) []byte {
	out := append([]byte(nil), data...)
	for _, r := range ranges {
		copy(out[r.Offset:], r.Data)
	}
	return out
}

func vmRandomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func TestLiveBatchesOverlayTheCopyAndKeepOnePointUntilARound(t *testing.T) {
	folder := t.TempDir()
	target := filepath.Join(folder, "APP01-disk0.vhdx")
	v1 := vmTestDiskBytes(8 << 20)
	t1 := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	options := vmPointsTestOptions(8)
	vmPointsRound(t, v1, target, t1, options)

	// Two batches: one range crosses a chunk boundary, a later range
	// overwrites part of an earlier one, and one zeroes a whole chunk.
	b1 := []vmLiveRange{{Offset: (1 << 20) - 512, Data: vmRandomBytes(4096)}, {Offset: 5 << 20, Data: vmRandomBytes(512)}}
	b2 := []vmLiveRange{{Offset: 5<<20 + 256, Data: vmRandomBytes(1024)}, {Offset: 7 << 20, Data: make([]byte, 1<<20)}}
	want := vmApplyRanges(vmApplyRanges(v1, b1), b2)
	s1 := vmLiveBatch(t, target, options, b1, t1.Add(5*time.Second))
	s2 := vmLiveBatch(t, target, options, b2, t1.Add(10*time.Second))
	if got := vmReadVHDX(t, target); !bytes.Equal(got, want) {
		t.Fatal("the copy is not the source with both batches applied")
	}
	if !s1.Complete || !s2.Complete || s2.LiveSince.IsZero() || !s2.PointAt.Equal(t1.Add(10*time.Second)) {
		t.Fatalf("state after live batches = complete %v live since %v point %v", s2.Complete, s2.LiveSince, s2.PointAt)
	}
	// The record's hashes are the copy's real content, so the next round
	// compares correctly.
	for index := range s2.Hashes {
		chunk := want[index<<20 : (index+1)<<20]
		if s2.Hashes[index] != vmLiveHash(chunk) {
			t.Fatalf("chunk %d hash is not its content", index)
		}
	}
	// Live batches keep one open journal, not a point each.
	points, _ := vmCopyPoints(target)
	if len(points) != 1 {
		t.Fatalf("after live batches there are %d points, want only the copy itself", len(points))
	}
	if _, err := os.Stat(filepath.Join(vmPointsDir(target), vmPointsOpenName)); err != nil {
		t.Fatalf("the live journal is not open: %v", err)
	}

	// The next round seals the live period as one point that restores v1.
	v3 := vmChange(want, 2<<20)
	t3 := t1.Add(time.Minute)
	vmPointsRound(t, v3, target, t3, options)
	points, err := vmCopyPoints(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 3 {
		t.Fatalf("points = %+v, want the copy, the live period and the first round", points)
	}
	if state, _ := loadVMCopyState(target); !state.LiveSince.IsZero() {
		t.Fatal("the round did not end the live period")
	}
	oldest := points[len(points)-1]
	child := filepath.Join(folder, "t", "oldest.vhdx")
	os.MkdirAll(filepath.Dir(child), 0700)
	if _, err := vmBuildPointDisk(target, oldest.Seq, child, target); err != nil {
		t.Fatal(err)
	}
	if got := vmReadPointDisk(t, child, target); !bytes.Equal(got, v1) {
		t.Fatal("the oldest point does not restore the copy before the live batches")
	}
}

func TestLiveBatchSealsAPointAfterTheInterval(t *testing.T) {
	target := filepath.Join(t.TempDir(), "d.vhdx")
	options := vmPointsTestOptions(8)
	v1 := vmTestDiskBytes(8 << 20)
	vmPointsRound(t, v1, target, time.Now().UTC(), options)
	vmLiveBatch(t, target, options, []vmLiveRange{{Offset: 0, Data: vmRandomBytes(512)}}, time.Now().UTC())
	// Pretend the live period began long ago.
	state, _ := loadVMCopyState(target)
	state.LiveSince = time.Now().UTC().Add(-vmLivePointEvery - time.Minute)
	saveVMCopyState(state)
	after := vmLiveBatch(t, target, options, []vmLiveRange{{Offset: 4096, Data: vmRandomBytes(512)}}, time.Now().UTC())
	if !after.LiveSince.IsZero() {
		t.Fatal("the interval passed but the live period did not end")
	}
	if points, _ := vmCopyPoints(target); len(points) != 2 {
		t.Fatalf("points = %d, want the copy and the sealed live period", len(points))
	}
}

func TestLiveBatchDecodeRefusesRangesOutsideTheDisk(t *testing.T) {
	good := vmEncodeLiveRanges([]vmLiveRange{{Offset: 512, Data: []byte("abc")}})
	if r, err := vmDecodeLiveRanges(good, 4096); err != nil || len(r) != 1 || string(r[0].Data) != "abc" {
		t.Fatalf("decode = %v %v", r, err)
	}
	for _, bad := range [][]byte{
		vmEncodeLiveRanges([]vmLiveRange{{Offset: 4095, Data: []byte("ab")}}),
		vmEncodeLiveRanges([]vmLiveRange{{Offset: -1, Data: []byte("a")}}),
		good[:len(good)-1],
		append(append([]byte(nil), good...), 0),
		[]byte("nonsense"),
	} {
		if _, err := vmDecodeLiveRanges(bad, 4096); err == nil {
			t.Fatalf("decoded a bad batch %q", bad)
		}
	}
}
