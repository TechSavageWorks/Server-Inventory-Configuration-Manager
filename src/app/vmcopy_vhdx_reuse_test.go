package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// A block whose data is written back to zeros gives its place in the file to
// the next block that gets data, also after the file is opened again, so a
// copy of a disk whose data moves around stays about the size of its data.
func TestVHDXReusesBlocksThatWentBackToZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.vhdx")
	v, err := createVHDX(path, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte{7}, 4<<20)
	zero := make([]byte, 4<<20)
	for i := int64(0); i < 4; i++ {
		if _, err := v.WriteAt(data, i*vhdxBlockSize); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	size := func() int64 {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	before := size()
	v, err = openVHDX(path, false)
	if err != nil {
		t.Fatal(err)
	}
	// Blocks 1 and 2 go back to zero: half a block is not enough.
	if _, err := v.WriteAt(zero[:2<<20], 1*vhdxBlockSize); err != nil {
		t.Fatal(err)
	}
	if v.blockOffset(1) == 0 {
		t.Fatal("a block that still holds data was released")
	}
	for _, b := range []int64{1, 2} {
		if _, err := v.WriteAt(zero, b*vhdxBlockSize); err != nil {
			t.Fatal(err)
		}
		if v.blockOffset(b) != 0 {
			t.Fatalf("block %d reads as zeros but stays in the table", b)
		}
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	// Opened again, the two places are used for new data without growing.
	v, err = openVHDX(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.free) != 2 {
		t.Fatalf("free places after reopening = %d, want 2", len(v.free))
	}
	other := bytes.Repeat([]byte{9}, 1<<20)
	for _, b := range []int64{10, 20} {
		if _, err := v.WriteAt(other, b*vhdxBlockSize+(3<<20)); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	if after := size(); after != before {
		t.Fatalf("file grew from %d to %d though two places were free", before, after)
	}
	v, err = openVHDX(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	check := func(off int64, want []byte) {
		got := make([]byte, len(want))
		if _, err := v.ReadAt(got, off); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("data at %d differs", off)
		}
	}
	check(0, data)
	check(3*vhdxBlockSize, data)
	check(1*vhdxBlockSize, zero)
	check(2*vhdxBlockSize, zero)
	for _, b := range []int64{10, 20} {
		check(b*vhdxBlockSize, make([]byte, 3<<20))
		check(b*vhdxBlockSize+(3<<20), other)
		check(b*vhdxBlockSize+(4<<20), zero)
	}
}

func TestVHDXScattered4MBWritesStayNear1xUsedOn22TBDisk(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "PCRODBROCNEW-disk0.vhdx")
	const diskSize = int64(2200) << 30 // 2.2 TiB, matches PCRODBROCNEW C:
	sink := &vmLocalSink{target: target}
	state, resumed, err := sink.Open("disk-0", diskSize, vmCopyChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	if resumed || sink.disk == nil {
		t.Fatalf("unexpected open state: resumed=%v disk=%v", resumed, sink.disk != nil)
	}
	if sink.disk.blockSize != 4<<20 {
		sink.Close()
		t.Fatalf("new VHDX blockSize = %d, want %d (4 MiB)", sink.disk.blockSize, 4<<20)
	}
	headerAndBAT := sink.disk.end
	// At 396 GiB used across a 2.2 TiB virtual disk with 4 MiB blocks, the
	// fixed header + log + metadata + BAT overhead plus payload stays at ~1.00002x.
	used396 := int64(396) << 30
	projected396 := headerAndBAT + used396
	if projected396 > used396+used396/20 {
		sink.Close()
		t.Fatalf("396 GiB on 2.2 TiB would take %d bytes, over used+5%% (%d)", projected396, used396+used396/20)
	}

	// Write 48 scattered 4 MiB non-zero chunks spaced every 32 MiB (plus high
	// virtual offsets up to 2000 GiB): with 32 MiB blocks those 48 writes
	// allocated 48 * 32 MiB = 1.5 GiB (800%% of data); with 4 MiB blocks the
	// file stays within used + 5%%.
	const count = 48
	chunk := make([]byte, vmCopyChunkSize)
	for i := range chunk {
		chunk[i] = byte(i*17 + 3)
	}
	indices := make([]int, 0, count)
	for i := 0; i < count-2; i++ {
		indices = append(indices, i*8) // every 32 MiB (8 * 4 MiB chunks)
	}
	indices = append(indices, int((1000<<30)/vmCopyChunkSize), int((2000<<30)/vmCopyChunkSize))
	for _, idx := range indices {
		buf := append([]byte(nil), chunk...)
		buf[0] = byte(idx + 1)
		buf[len(buf)-1] = byte(idx>>8 + 1)
		sum := sha256.Sum256(buf)
		hash := hex.EncodeToString(sum[:])
		if _, err := sink.Write(idx, buf, hash); err != nil {
			sink.Close()
			t.Fatalf("write chunk %d: %v", idx, err)
		}
		state.Hashes[idx] = hash
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	usedBytes := int64(len(indices)) * vmCopyChunkSize
	if info.Size() > usedBytes+usedBytes/20 {
		t.Fatalf("2.2 TiB VHDX size = %d bytes for %d bytes written (over used+5%% = %d)", info.Size(), usedBytes, usedBytes+usedBytes/20)
	}

	// Reopen via converter/reader, verify written and unallocated areas, then
	// zero two chunks and reuse their freed blocks for later writes.
	v, err := openVHDX(target, false)
	if err != nil {
		t.Fatal(err)
	}
	if v.blockSize != 4<<20 {
		v.Close()
		t.Fatalf("reopened blockSize = %d, want 4 MiB", v.blockSize)
	}
	readBack := make([]byte, vmCopyChunkSize)
	for _, idx := range indices {
		off := int64(idx) * vmCopyChunkSize
		if _, err := v.ReadAt(readBack, off); err != nil {
			v.Close()
			t.Fatal(err)
		}
		if readBack[0] != byte(idx+1) || readBack[len(readBack)-1] != byte(idx>>8+1) || !bytes.Equal(readBack[1:len(readBack)-1], chunk[1:len(chunk)-1]) {
			v.Close()
			t.Fatalf("chunk %d read back differs", idx)
		}
	}
	gap := make([]byte, 4096)
	if _, err := v.ReadAt(gap, vmCopyChunkSize); err != nil || !vmIsZero(gap) {
		v.Close()
		t.Fatalf("unallocated gap after chunk 0 should be zeros, err=%v", err)
	}
	zeros := make([]byte, vmCopyChunkSize)
	for _, idx := range indices[:2] {
		if _, err := v.WriteAt(zeros, int64(idx)*vmCopyChunkSize); err != nil {
			v.Close()
			t.Fatal(err)
		}
	}
	if len(v.free) != 2 {
		v.Close()
		t.Fatalf("freed 4 MiB blocks = %d, want 2", len(v.free))
	}
	if _, err := v.WriteAt(chunk, 1500<<30); err != nil {
		v.Close()
		t.Fatal(err)
	}
	if _, err := v.WriteAt(chunk, 1600<<30); err != nil {
		v.Close()
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != info.Size() {
		t.Fatalf("file grew from %d to %d after reusing two freed 4 MiB blocks", info.Size(), after.Size())
	}
}

func TestVHDXReadsAndExtendsLegacy32MBBlockFiles(t *testing.T) {
	dir := t.TempDir()
	parentPath := filepath.Join(dir, "legacy32.vhdx")
	const block32 = int64(32 << 20)
	v, err := createVHDXWithBlockSize(parentPath, 1<<30, block32, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte{0x5a}, 4<<20)
	if _, err := v.WriteAt(payload, block32+(1<<20)); err != nil {
		v.Close()
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := openVHDX(parentPath, false)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.blockSize != block32 {
		reopened.Close()
		t.Fatalf("legacy VHDX blockSize = %d, want %d", reopened.blockSize, block32)
	}
	got := make([]byte, len(payload))
	if _, err := reopened.ReadAt(got, block32+(1<<20)); err != nil || !bytes.Equal(got, payload) {
		reopened.Close()
		t.Fatalf("legacy 32 MiB readback failed: err=%v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	childPath := filepath.Join(dir, "legacy-diff.avhdx")
	child, err := createDifferencingVHDX(childPath, parentPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if child.blockSize != block32 {
		child.Close()
		t.Fatalf("differencing child blockSize = %d, want %d", child.blockSize, block32)
	}
	overlay := bytes.Repeat([]byte{0xa5}, 4096)
	if err := child.writeDifferencing(block32+(1<<20), overlay); err != nil {
		child.Close()
		t.Fatal(err)
	}
	if err := child.Close(); err != nil {
		t.Fatal(err)
	}

	img, err := openVHDXImage(childPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	buf := make([]byte, 8192)
	if _, err := img.ReadAt(buf, block32+(1<<20)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf[:4096], overlay) || !bytes.Equal(buf[4096:], payload[4096:8192]) {
		t.Fatal("differencing child + 32 MiB parent readback mismatch")
	}
}
