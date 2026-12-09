package main

import (
	"bytes"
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
