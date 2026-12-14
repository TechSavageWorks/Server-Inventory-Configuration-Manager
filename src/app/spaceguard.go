package main

import (
	"errors"
	"fmt"
	"strings"
)

// Space guard (rule 226): copies into a volume of the receiving computer
// stop before that volume runs out of space, so its Windows, the copies and
// the application keep working. A copy that stops for space is waiting, not
// failed, and goes on once room is made.

const (
	spaceReserveMin = 4 << 30
	spaceReserveMax = 20 << 30
)

// spaceReserve is what stays free on a volume: 2% of it, at least 4 GB and
// at most 20 GB, but never more than half a small volume.
func spaceReserve(total uint64) uint64 {
	r := total / 50
	if r < spaceReserveMin {
		r = spaceReserveMin
	}
	if r > spaceReserveMax {
		r = spaceReserveMax
	}
	if total > 0 && r > total/2 {
		r = total / 2
	}
	return r
}

// spaceLow says a volume has less free than its reserve.
func spaceLow(free, total uint64) bool {
	return total > 0 && free < spaceReserve(total)
}

// spaceLowText says, in plain words, why copies into a volume wait.
func spaceLowText(what string, free, total uint64) string {
	return fmt.Sprintf("%s is almost full (%s free of %s). Copies into it wait until %s is free; free some space there and they go on by themselves.",
		what, vmFormatBytes(int64(free)), vmFormatBytes(int64(total)), vmFormatBytes(int64(spaceReserve(total))))
}

// replReceiverFull says a round stopped because the receiver refused to write
// into an almost full drive. Rounds pass receiver errors on as text, so the
// words are matched as well as the error itself.
func replReceiverFull(err error) bool {
	return err != nil && (errors.Is(err, errVMReceiverFull) || strings.Contains(err.Error(), errVMReceiverFull.Error()))
}
