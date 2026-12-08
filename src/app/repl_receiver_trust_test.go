package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReceiverTrustsItsOwnRecordOnlyWhenNothingElseWroteTheCopy(t *testing.T) {
	// 2026-12-08: after a pause, every round of a 2.2 TB copy asked the
	// receiver to compare the whole copy first. The receiver now trusts its
	// own record when the same job wrote it last and the file is unchanged.
	target := filepath.Join(t.TempDir(), "disk.vhdx")
	if err := os.WriteFile(target, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	os.Chtimes(target, now, now)
	record := func(writer string, complete bool, updated time.Time) *vmCopyState {
		return &vmCopyState{Writer: writer, Complete: complete, Passes: 1, Updated: updated}
	}
	cases := []struct {
		name  string
		state *vmCopyState
		owner string
		want  bool
	}{
		{"same job, unchanged", record("job-1", false, now), "job-1", true},
		{"same job, finished copy", record("job-1", true, now), "job-1", true},
		{"another job", record("job-2", false, now), "job-1", false},
		{"compare not finished", record(vmReceiverComparing, false, now), "job-1", false},
		{"older record, pass unfinished", record("", false, now), "job-1", true},
		{"older record, finished copy", record("", true, now), "job-1", false},
		{"file written after the record", record("job-1", false, now.Add(-10*time.Minute)), "job-1", false},
		{"no owner", record("job-1", false, now), "", false},
	}
	for _, c := range cases {
		if got := vmReceiverTrustsRecord(target, c.state, c.owner); got != c.want {
			t.Errorf("%s: trusted %v, want %v", c.name, got, c.want)
		}
	}
	if vmReceiverTrustsRecord(filepath.Join(t.TempDir(), "missing.vhdx"), record("job-1", false, now), "job-1") {
		t.Error("a missing file was trusted")
	}
}
