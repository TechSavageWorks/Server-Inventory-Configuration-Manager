package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"testing"
)

// Rule 347, rehearsal run 3: Make it permanent recorded the host volume as
// "DMIO:ID:" and E:'s GPT partition GUID, and Windows Recovery must read the
// same ID back from the partition layout.
func TestPermanentVolumeIDReadsTheGptPartitionId(t *testing.T) {
	recorded := "RE1JTzpJRDohRREvHBWKTbhuDF3+RRb8" // E: of REH-TGT, 2f114521-151c-4d8a-b86e-0c5dfe4516fc
	want, _ := base64.StdEncoding.DecodeString(recorded)
	layout := make([]byte, 48+4*144)
	binary.LittleEndian.PutUint32(layout[0:4], 1) // GPT
	binary.LittleEndian.PutUint32(layout[4:8], 4)
	starts := []int64{1048576, 273678336, 290455552, 128022740992}
	for i, s := range starts {
		off := 48 + i*144
		binary.LittleEndian.PutUint64(layout[off+8:off+16], uint64(s))
		for j := 0; j < 16; j++ {
			layout[off+32+j] = 0xAA // PartitionType: must not be read
			layout[off+48+j] = byte(i*16 + j)
		}
		copy(layout[off+72:off+144], "B\x00a\x00s\x00i\x00c\x00 \x00d\x00a\x00t\x00a\x00 \x00p\x00a\x00r\x00t\x00")
	}
	copy(layout[48+2*144+48:48+2*144+64], want[8:24])
	got, err := permVolumeIDFromLayout(layout, 290455552)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
	if _, err := permVolumeIDFromLayout(layout, 42); err == nil {
		t.Fatal("a partition that is not in the layout must be an error")
	}
}

func TestPermanentVolumeIDForMbrDisk(t *testing.T) {
	layout := make([]byte, 48)
	binary.LittleEndian.PutUint32(layout[8:12], 0x1234abcd)
	got, err := permVolumeIDFromLayout(layout, 1048576)
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(got[0:4]) != 0x1234abcd || binary.LittleEndian.Uint64(got[4:12]) != 1048576 {
		t.Fatalf("got %x", got)
	}
}

// Rule 347: the copy opens on a spare drive letter, never a folder mount
// point that Robocopy's /SJ would copy as a link.
func TestPermanentCopyOpensOnASpareDriveLetter(t *testing.T) {
	if got := permPickFreeLetter(0); got != "Z:" {
		t.Fatalf("empty mask: got %q", got)
	}
	used := uint32(1<<25 | 1<<24 | 1<<2) // Z:, Y:, C:
	if got := permPickFreeLetter(used); got != "X:" {
		t.Fatalf("got %q, want X:", got)
	}
	if got := permPickFreeLetter(^uint32(0) &^ (1 << 1)); got != "" {
		t.Fatalf("only B: free: got %q, want none", got)
	}
}
