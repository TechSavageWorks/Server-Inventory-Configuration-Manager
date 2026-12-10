package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReceiverTrustsItsOwnRecordOnlyWhenNothingElseWroteTheCopy(t *testing.T) {
	// 2026-12-08: after a pause, every round of a 2.2 TB copy asked the
	// receiver to compare the whole copy first. The receiver now trusts its
	// own record when the same job wrote it last and the file is unchanged.
	now := time.Now()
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
		{"older record, finished copy", record("", true, now), "job-1", true},
		{"file written after the record", record("job-1", false, now.Add(-10*time.Minute)), "job-1", false},
		{"file written a minute after the record", record("job-1", false, now.Add(-time.Minute)), "job-1", false},
		{"no owner", record("job-1", false, now), "", false},
	}
	for _, c := range cases {
		if got := vmReceiverTrustsRecord(now, c.state, c.owner); got != c.want {
			t.Errorf("%s: trusted %v, want %v", c.name, got, c.want)
		}
	}
	if vmReceiverTrustsRecord(time.Time{}, record("job-1", false, now), "job-1") {
		t.Error("a file whose time could not be read was trusted")
	}
}

func TestReceiverTrustReadsTheFileTimeBeforeOpeningTheCopy(t *testing.T) {
	// Opening a VHDX for writing rewrites its headers, so the file's time
	// must be read before the receiver opens it (3.5.34 read it after and
	// so compared every resumed copy again).
	target := filepath.Join(t.TempDir(), "disk.vhdx")
	sink := &vmLocalSink{target: target}
	if _, _, err := sink.Open("src", 64<<20, vmCopyChunkSize); err != nil {
		t.Fatal(err)
	}
	sink.state.Writer, sink.state.Passes = "job-1", 1
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	state, err := loadVMCopyState(target)
	if err != nil {
		t.Fatal(err)
	}
	// The round ended an hour ago: the record and the file were last
	// written then.
	state.Updated = time.Now().Add(-time.Hour).UTC()
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vmCopyStatePath(target), raw, 0600); err != nil {
		t.Fatal(err)
	}
	old := state.Updated.Add(-time.Second)
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	before := info.ModTime()
	again := &vmLocalSink{target: target}
	resumed, _, err := again.Open("src", 64<<20, vmCopyChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if !vmReceiverTrustsRecord(before, resumed, "job-1") {
		t.Fatal("an unchanged copy was not trusted with the time read before opening it")
	}
	if info, err := os.Stat(target); err == nil && vmReceiverTrustsRecord(info.ModTime(), resumed, "job-1") {
		t.Log("this file system did not move the time when the headers were rewritten")
	}
}
