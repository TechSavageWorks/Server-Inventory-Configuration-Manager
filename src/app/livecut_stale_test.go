package main

import (
	"strings"
	"testing"
	"time"
)

// A last copy that is over must never keep a drive out of its regular copies
// (lab, 2026-12-22: D: stayed at the final copy of a cutover two days ago).
func TestADriveCopiesAgainAfterAnAbandonedLastCopy(t *testing.T) {
	now := time.Now()
	old := now.Add(-2 * time.Hour)
	for name, c := range map[string]struct {
		p    vsPair
		want bool
	}{
		"old last copy":          {vsPair{Dest: `X:\`, State: "done", FinalOK: true, LastFinal: true, FinalAt: old, LastPass: old}, true},
		"failed last copy":       {vsPair{Dest: `X:\`, State: "failed", LastFinal: true, LastPass: old}, true},
		"last copy of just now":  {vsPair{Dest: `X:\`, State: "done", FinalOK: true, LastFinal: true, FinalAt: now, LastPass: now}, false},
		"regular copy":           {vsPair{Dest: `X:\`, State: "done", LastPass: old}, false},
		"copying now":            {vsPair{Dest: `X:\`, State: "running", FinalOK: true, FinalAt: old}, false},
		"not copied to a volume": {vsPair{FinalOK: true, FinalAt: old}, false},
	} {
		if got := vsFinalOver(c.p, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Carrying on a stopped cutover skips the last copy of the drives, so it is
// refused or started over once the old server ran again.
func TestAStoppedCutoverIsNotCarriedOnAfterTheOldServerRanAgain(t *testing.T) {
	view := func(shutdown string) *lcView {
		return &lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "cutover", State: "done"}, {ID: "drives", State: "done"}, {ID: "shutdown", State: shutdown}, {ID: "prepare", State: "failed"}}}
	}
	for _, state := range []string{replStateIdle, replStateSyncing, replStatePaused, replStateError} {
		if again, why := lcCarriedState(view("done"), "a1", "j1", state); !again || why != "" {
			t.Errorf("%s: %v %q", state, again, why)
		}
	}
	if again, why := lcCarriedState(view("done"), "a1", "j1", replStateCutDone); again || !strings.Contains(why, "started again") {
		t.Errorf("on again after it was seen off: %v %q", again, why)
	}
	// It never went off: the same stop goes on.
	if again, why := lcCarriedState(view("failed"), "a1", "j1", replStateCutDone); again || why != "" {
		t.Errorf("still on: %v %q", again, why)
	}
	// Nothing answers, or nothing is carried on.
	if again, why := lcCarriedState(view("done"), "a1", "j1", ""); again || why != "" {
		t.Errorf("off: %v %q", again, why)
	}
	if again, why := lcCarriedState(view("pending"), "a1", "j1", replStateIdle); again || why != "" {
		t.Errorf("stopped before the shutdown: %v %q", again, why)
	}
}
