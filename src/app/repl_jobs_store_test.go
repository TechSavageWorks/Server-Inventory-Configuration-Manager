package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rule 332: a power cut while the job records are saved must not stop the
// agent from starting. Lab run 3 found jobs.json as all zero bytes.
func TestReplicationAgentStartsAfterAPowerCutDamagedItsJobRecords(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	dir := agent.dir
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	err = agent.saveLocked()
	agent.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, replJobsFile)
	if !replJobsReadable(name) || !replJobsReadable(name+".prev") {
		t.Fatal("the save did not keep the previous records")
	}
	if _, err := os.Stat(name + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("a finished save left its temporary file")
	}
	zero := func() {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, bytes.Repeat([]byte{0}, int(info.Size())), 0600); err != nil {
			t.Fatal(err)
		}
	}
	aside := func() int {
		m, _ := filepath.Glob(name + ".damaged-*")
		return len(m)
	}

	// The current file is zeros: start from the previous copy and say so.
	zero()
	again, err := newReplAgent(dir, platform)
	if err != nil {
		t.Fatalf("the agent refused to start: %v", err)
	}
	if again.jobs[view.Spec.ID] == nil || again.jobsNote != replJobsFromPrevious || aside() != 1 {
		t.Fatalf("not started from the previous copy: jobs=%d note=%q aside=%d", len(again.jobs), again.jobsNote, aside())
	}

	// Zeros and no earlier copy: start with no jobs, keep the damaged file.
	if err := os.Remove(name + ".prev"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, bytes.Repeat([]byte{0}, 64), 0600); err != nil {
		t.Fatal(err)
	}
	empty, err := newReplAgent(dir, platform)
	if err != nil {
		t.Fatalf("the agent refused to start with no readable records: %v", err)
	}
	if len(empty.jobs) != 0 || empty.jobsNote != replJobsLost || aside() < 1 {
		t.Fatalf("lost records not reported: jobs=%d note=%q", len(empty.jobs), empty.jobsNote)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("the damaged file was left in place")
	}

	// A save that stopped between its renames: the flushed new file is used.
	agent.mu.Lock()
	err = agent.saveLocked()
	agent.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, name+".tmp"); err != nil {
		t.Fatal(err)
	}
	resumed, err := newReplAgent(dir, platform)
	if err != nil || resumed.jobs[view.Spec.ID] == nil || resumed.jobsNote != "" {
		t.Fatalf("the finished new file was not used: %v note=%q", err, resumed.jobsNote)
	}
	for _, text := range []string{replJobsFromPrevious, replJobsLost} {
		if strings.Contains(text, "SIMM") || !strings.Contains(text, "power cut") {
			t.Fatalf("message: %q", text)
		}
	}
}
