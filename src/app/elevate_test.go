package main

import (
	"errors"
	"strings"
	"testing"
)

func TestElevateWaitPIDReadsOnlyAValidProcessID(t *testing.T) {
	cases := map[string]uint32{
		"":                                   0,
		"--wait-for-pid 1234":                1234,
		"--wait-for-pid":                     0,
		"--wait-for-pid x":                   0,
		"--wait-for-pid 0":                   0,
		"--health-token t --wait-for-pid 77": 77,
	}
	for in, want := range cases {
		if got := elevateWaitPID(strings.Fields(in)); got != want {
			t.Fatalf("%q: got %d, want %d", in, got, want)
		}
	}
}

func TestElevateTextsSayWhatToDo(t *testing.T) {
	if s := elevateRefusedText(5, nil); !strings.Contains(s, "pick Yes") {
		t.Fatalf("refused text: %s", s)
	}
	if s := elevateRefusedText(0, errors.New("The operation was canceled by the user.")); !strings.Contains(s, "pick Yes") {
		t.Fatalf("cancel text: %s", s)
	}
	if s := elevateStartupText("boom"); !strings.Contains(s, "Retry") || !strings.Contains(s, "Windows said: boom") {
		t.Fatalf("startup text: %s", s)
	}
	if f := adminFix(); f.Action != "elevate" || f.Label != "Restart as administrator" {
		t.Fatalf("fix: %+v", f)
	}
}

// A copy that Windows started without rights asks a person instead of starting
// the next copy (rule 514).
func TestElevationIsAskedOnlyOnceWithoutAPerson(t *testing.T) {
	first := []string{"--extend-drive"}
	if elevateTried(first) || elevateTried(nil) {
		t.Fatal("a first start counts as tried")
	}
	next := elevateTryArgs(first)
	if !elevateTried(next) || next[0] != "--extend-drive" || len(first) != 1 {
		t.Fatalf("%v", next)
	}
	if again := elevateTryArgs(next); len(again) != len(next) {
		t.Fatalf("the mark is added twice: %v", again)
	}
	withWait := elevateTryArgs([]string{elevateWaitArg, "42"})
	if elevateWaitPID(withWait) != 42 {
		t.Fatalf("%v", withWait)
	}
}
