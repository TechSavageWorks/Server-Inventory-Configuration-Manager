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
