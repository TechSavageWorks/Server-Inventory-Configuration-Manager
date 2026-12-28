package main

import (
	"strings"
	"testing"
	"time"
)

// Rule 432: a copied file that a program holds open is named, but it is
// neither unreadable nor something to copy again.
func TestAnOpenCopiedFileIsNotUnreadable(t *testing.T) {
	st := vsSweepStatus{State: "done", Drives: []string{"d"}, Files: 10, Bytes: 100, InUse: 4, Open: []string{`D:\1.mdf`, `D:\2.mdf`, `D:\3.mdf`, `D:\4.mdf`}}
	state, text := vsSweepCheck(st)
	if state != "pass" || !strings.Contains(text, "10 files") || !strings.Contains(text, `4 copied files are in use by a program on this server (D:\1.mdf; D:\2.mdf; D:\3.mdf; ...)`) || !strings.Contains(text, "nothing has to be copied again") {
		t.Fatal(state, text)
	}
	st.Files = 0
	if state, text := vsSweepCheck(st); state != "warn" || !strings.Contains(text, "No file on D: was read") {
		t.Fatal(state, text)
	}
	st.Files, st.Unreadable, st.Samples = 10, 1, []string{`D:\b.txt: bad sector`}
	if state, _ := vsSweepCheck(st); state != "fail" {
		t.Fatal("a file that cannot be read passed")
	}
}

func TestOnlyFilesMadeAfterTheMoveAreNew(t *testing.T) {
	now := time.Now()
	moved := now.Add(-time.Hour)
	for _, c := range []struct {
		name           string
		created, moved time.Time
		want           bool
	}{
		{"made here", now.Add(-time.Minute), moved, true},
		{"copied", now.Add(-48 * time.Hour), moved, false},
		{"a time in the future", now.Add(time.Hour), moved, false},
		{"no moved server", now.Add(-time.Minute), time.Time{}, false},
		{"unknown", time.Time{}, moved, false},
	} {
		if got := vsSweepNew(c.created, c.moved, now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// sweepMovedAt sets when this computer became the moved server for one test.
// Other tests open agents that are moved servers, which leave their time.
func sweepMovedAt(t *testing.T, at time.Time) {
	t.Helper()
	before, _ := vsSweepMovedAt.Load().(time.Time)
	vsSweepMovedAt.Store(at)
	t.Cleanup(func() { vsSweepMovedAt.Store(before) })
}
