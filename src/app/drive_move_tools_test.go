//go:build drivetoolkit

package main

import "testing"

// Dynamic disks have no partitions in Windows' list and are anything but free.
func TestMoveDynamicDisksShowWhatTheyHold(t *testing.T) {
	d := mvDisk{Style: "Dynamic", Bytes: 4000 * growGiB, Volumes: []string{"H: Games (1.0 TB of 8.0 TB used)"}}
	for _, volumes := range [][]string{d.Volumes, nil} {
		d.Volumes = volumes
		blocks := mvLayoutOf(d, "C").(*mvLayout).blocks
		if len(blocks) != 1 || blocks[0].kind == "free" || mvHolds(d) == "Empty" {
			t.Fatalf("%+v %s", blocks, mvHolds(d))
		}
	}
}

func TestMoveExtendNeedsRoomBehind(t *testing.T) {
	p := mvPart{Number: 1, Offset: growMiB, Bytes: 100 * growGiB, Kind: "data", Letter: "D", FS: "NTFS"}
	re := mvPart{Number: 2, Offset: growMiB + 100*growGiB, Bytes: growGiB, Kind: "recovery", FS: "NTFS"}
	for _, x := range []struct {
		size  int64
		parts []mvPart
		ok    bool
	}{
		{100*growGiB + 2*growMiB, []mvPart{p}, false},
		{200 * growGiB, []mvPart{p}, true},
		{101*growGiB + 2*growMiB, []mvPart{p, re}, false},
		{200 * growGiB, []mvPart{p, re}, true},
	} {
		if why := shNoExtend(mvDisk{Style: "GPT", Bytes: x.size, Parts: x.parts}, p); x.ok != (why == "") {
			t.Errorf("%d: %q", x.size, why)
		}
	}
}
