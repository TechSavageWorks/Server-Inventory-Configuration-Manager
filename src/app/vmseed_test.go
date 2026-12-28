package main

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const seedTestSize = 6 * vmCopyChunkSize

// seedTestSource writes a raw source disk with data in some chunks.
func seedTestSource(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	data := make([]byte, seedTestSize)
	r := rand.New(rand.NewSource(7))
	for _, chunk := range []int{0, 2, 3, 5} {
		r.Read(data[int64(chunk)*vmCopyChunkSize : int64(chunk)*vmCopyChunkSize+vmCopyChunkSize/2])
	}
	path := filepath.Join(dir, "source.img")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path, data
}

// seedTestCopy runs one copy pass of source into target, as a round does.
func seedTestCopy(t *testing.T, source, target string) *vmCopyResult {
	t.Helper()
	src, err := openVMFileSource(source)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	sink := &vmLocalSink{target: target}
	result, err := vmCopyTo(context.Background(), src, sink, vmCopyOptions{})
	sink.Close()
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func seedTestRead(t *testing.T, path string) []byte {
	t.Helper()
	disk, err := openVHDX(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	out := make([]byte, disk.Size())
	if _, err := disk.ReadAt(out, 0); err != nil {
		t.Fatal(err)
	}
	return out
}

// A restored VHDX on the copies' volume is used as it is: renamed into
// place and hashed, and the first copy writes only the chunk that changed
// since the restore.
func TestSeedFromARestoredVHDXSendsOnlyChanges(t *testing.T) {
	dir := t.TempDir()
	sourcePath, data := seedTestSource(t, dir)

	// The "backup": a full copy of the source, then the source changes.
	backup := filepath.Join(dir, "restore", "APP01.vhdx")
	seedTestCopy(t, sourcePath, backup)
	os.Remove(vmCopyStatePath(backup)) // a restore has no copy record
	copy(data[2*vmCopyChunkSize:], bytes.Repeat([]byte{9}, 100))
	if err := os.WriteFile(sourcePath, data, 0600); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "copies", "APP01-disk1.vhdx")
	check := vmSeedInspect(backup, target, seedTestSize)
	if !check.OK || !check.CanInPlace {
		t.Fatalf("check = %+v", check)
	}
	state, err := vmSeedAdopt(context.Background(), backup, target, seedTestSize, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("the restored file should have moved into place: %v", err)
	}
	if !vmIsSeedRecord(state) || state.Passes != 0 || state.Seed.From != backup || !state.Seed.InPlace {
		t.Fatalf("seed record = %+v", state)
	}

	result := seedTestCopy(t, sourcePath, target)
	if result.Progress.Changed != 1 {
		t.Fatalf("changed chunks = %d, want 1 (only the chunk changed since the restore)", result.Progress.Changed)
	}
	if !bytes.Equal(seedTestRead(t, target), data) {
		t.Fatal("the copy does not hold the source")
	}
	saved, err := loadVMCopyState(target)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Source != sourcePath || saved.Seed == nil || vmIsSeedRecord(saved) || saved.Passes != 1 {
		t.Fatalf("after the first round the record = %+v", saved)
	}
}

// A restored image of another format is copied into a new VHDX and the
// restored file is left as it was.
func TestSeedFromARawImageCopiesIntoANewVHDX(t *testing.T) {
	dir := t.TempDir()
	sourcePath, data := seedTestSource(t, dir)
	restored := filepath.Join(dir, "restored.img")
	if err := os.WriteFile(restored, data, 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "copies", "APP01-disk1.vhdx")
	check := vmSeedInspect(restored, target, seedTestSize)
	if !check.OK || check.CanInPlace || check.InPlaceWhy == "" {
		t.Fatalf("check = %+v", check)
	}
	if _, err := vmSeedAdopt(context.Background(), restored, target, seedTestSize, true, nil); err == nil {
		t.Fatal("a raw image must not be used in place")
	}
	if _, err := vmSeedAdopt(context.Background(), restored, target, seedTestSize, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(restored); err != nil {
		t.Fatalf("the restored file must stay: %v", err)
	}
	result := seedTestCopy(t, sourcePath, target)
	if result.Progress.Changed != 0 || result.Progress.BytesWritten != 0 {
		t.Fatalf("nothing changed, yet the round wrote %d chunks", result.Progress.Changed)
	}
	if !bytes.Equal(seedTestRead(t, target), data) {
		t.Fatal("the copy does not hold the source")
	}
}

func TestSeedRefusesAWrongSizeAndAnExistingCopy(t *testing.T) {
	dir := t.TempDir()
	sourcePath, data := seedTestSource(t, dir)
	restored := filepath.Join(dir, "restored.img")
	if err := os.WriteFile(restored, data[:seedTestSize-vmCopyChunkSize], 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "copies", "APP01-disk1.vhdx")
	if check := vmSeedInspect(restored, target, seedTestSize); check.OK || !strings.Contains(strings.Join(check.Problems, " "), "same size") {
		t.Fatalf("a smaller disk must be refused: %+v", check)
	}
	seedTestCopy(t, sourcePath, target)
	if err := os.WriteFile(restored, data, 0600); err != nil {
		t.Fatal(err)
	}
	if check := vmSeedInspect(restored, target, seedTestSize); check.OK {
		t.Fatal("a disk that already has a copy must be refused")
	}
	for _, bad := range []string{"", "relative.vhdx", filepath.Join(dir, "notes.txt"), dir + "/x/../a.vhdx"} {
		if vmSeedPathProblem(bad) == "" {
			t.Errorf("%q should be refused", bad)
		}
	}
}

// A seed record is opened by a round of another disk size only to refuse
// it, and a round with another chunk size rebuilds its hashes first.
func TestSeedRecordAdoptsTheFirstSource(t *testing.T) {
	dir := t.TempDir()
	_, data := seedTestSource(t, dir)
	restored := filepath.Join(dir, "restored.img")
	os.WriteFile(restored, data, 0600)
	target := filepath.Join(dir, "copy.vhdx")
	if _, err := vmSeedAdopt(context.Background(), restored, target, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	sink := &vmLocalSink{target: target}
	if _, _, err := sink.Open("other", seedTestSize*2, vmCopyChunkSize); err == nil || !strings.Contains(err.Error(), "restored copy") {
		t.Fatalf("a disk of another size must be refused: %v", err)
	}
	sink = &vmLocalSink{target: target}
	state, resumed, err := sink.Open("disk", seedTestSize, vmCopyChunkSize/2)
	if err != nil {
		t.Fatal(err)
	}
	sink.Close()
	if !resumed || state.Source != "disk" || state.ChunkSize != vmCopyChunkSize/2 || len(state.Hashes) != 12 {
		t.Fatalf("state = %+v", state)
	}
	for i, hash := range state.Hashes {
		if hash == "" {
			t.Fatalf("chunk %d has no hash after the rebuild", i)
		}
	}
}

func TestReplicaPlanReadsUsedDataOnceForASeed(t *testing.T) {
	previous := &vmCopyState{Size: seedTestSize, ChunkSize: vmCopyChunkSize, Hashes: []string{"a", vmCopyZeroHash, "b", "", "", ""}, Seed: &vmSeedOrigin{From: `D:\Restore\APP01.vhdx`}}
	disk := vmReplicaDisk{label: "Hard disk 1", file: "[ds] APP01/APP01.vmdk", changeID: "52 1/2"}
	mode, ranges, zero, why := vmReplicaPlanDisk(disk, true, previous, nil, func(string) ([]vmCopyRange, error) {
		return []vmCopyRange{{Start: 0, Length: 10}}, nil
	}, func(string) {})
	if mode != "seed" || !zero || len(ranges) == 0 || !strings.Contains(why, "APP01.vhdx") {
		t.Fatalf("mode=%s zero=%v ranges=%v why=%s", mode, zero, ranges, why)
	}
}
