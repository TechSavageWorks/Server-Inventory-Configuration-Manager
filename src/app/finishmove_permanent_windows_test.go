//go:build windows

package main

import (
	"strings"
	"testing"
)

// Rule 346: a moved server that runs from a virtual disk copy is finished
// with Make it permanent, and Finish the move says so instead of failing.
func TestFinishMoveOfACopySendsToMakeItPermanent(t *testing.T) {
	st := lmState{Answering: true, Moved: true, JobState: replStateCutDone, RunsFromCopy: true}
	if why := fmConsoleRefusal("finish", true, 0, st); why != fmRunsFromCopyText {
		t.Fatalf("finish on a copy: %q", why)
	}
	if why := fmConsoleRefusal("after", false, 7, st); why != fmRunsFromCopyText {
		t.Fatalf("timed finish on a copy: %q", why)
	}
	if why := fmPermanentRefusal(st); why != "" {
		t.Fatalf("Make it permanent refused on a copy: %q", why)
	}
	files := st
	files.RunsFromCopy = false
	if why := fmConsoleRefusal("finish", true, 0, files); why != "" {
		t.Fatalf("a files swap must still finish: %q", why)
	}
	if why := fmPermanentRefusal(files); !strings.Contains(why, "does not run from a virtual disk copy") {
		t.Fatalf("Make it permanent offered for a files swap: %q", why)
	}
	other := st
	other.Moved = false
	if why := fmPermanentRefusal(other); !strings.Contains(why, "not the moved server") {
		t.Fatalf("Make it permanent offered on another computer: %q", why)
	}
}

func TestFinishMoveFindsTheMovedServersOwnTarget(t *testing.T) {
	rows := []replTargetRow{
		{ID: "old", Address: "10.47.0.40:44380", Live: replTargetLive{Info: &replTargetInfo{Computer: "REH-TGT"}}},
		{ID: "moved", Address: "10.47.0.30:44380", Live: replTargetLive{Info: &replTargetInfo{Computer: "REH-SRC"}}},
	}
	if id := fmPermanentTargetFor(rows, "REH-SRC", "REH-SRC"); id != "moved" {
		t.Fatalf("by computer name: %q", id)
	}
	if id := fmPermanentTargetFor(rows, "10.47.0.30", ""); id != "moved" {
		t.Fatalf("by address: %q", id)
	}
	if id := fmPermanentTargetFor(rows[:1], "REH-SRC", "REH-SRC"); id != "" {
		t.Fatalf("the old target must not be used: %q", id)
	}
}
