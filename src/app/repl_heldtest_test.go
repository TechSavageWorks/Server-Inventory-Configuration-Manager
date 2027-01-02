package main

import (
	"strings"
	"testing"
	"time"
)

// A cutover asked for while a test VM runs from the copies stops no service
// (rule 707); after the test the same request goes through.
func TestCutoverStopsNothingWhileATestRunsFromTheCopies(t *testing.T) {
	agent, platform, clock, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.StopServices = []string{"APPSVC"}
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	names := []string{"APP01-disk0.vhdx", "APP01-disk1.vhdx"}
	if err := receiver.Hold(names, "test failover APP01-TEST"); err != nil {
		t.Fatal(err)
	}
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if len(platform.stopped) != 0 {
		t.Fatalf("services were stopped: %v", platform.stopped)
	}
	if view.Status.State == replStateCutDone || !strings.Contains(view.Status.Message, "no service was stopped") || !strings.Contains(view.Status.Message, "APP01-TEST") {
		t.Fatalf("held cutover: %+v", view.Status)
	}
	// The next round waits for the test like any other.
	clock.Add(2 * time.Minute)
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.State != replStateHeld {
		t.Fatalf("after the refused cutover: %+v", view.Status)
	}
	receiver.Release(names)
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.State != replStateCutDone {
		t.Fatalf("after the test: %+v", view.Status)
	}
}

func TestATestVMConcernsTheJobsOfItsCopies(t *testing.T) {
	job := func(id, state, target string) replJobView {
		return replJobView{Spec: replJobSpec{ID: id, Disks: []replDiskMap{{Source: "0", Target: target}}}, Status: replJobStatus{State: state}}
	}
	rows := []replAgentRow{{ID: "a1"}, {ID: "a2"}}
	rows[0].Live.Reachable = true
	rows[0].Live.Jobs = []replJobView{job("idle", replStateIdle, "APP01-disk0.vhdx"), job("paused", replStatePaused, "APP01-disk0.vhdx"), job("other", replStateIdle, "SQL01-disk0.vhdx"), job("held", replStateHeld, "WEB01-disk0.vhdx")}
	rows[1].Live.Jobs = []replJobView{job("away", replStateIdle, "APP01-disk0.vhdx")}
	if got := replJobsOnCopies(rows, []string{"app01-DISK0.vhdx"}); len(got) != 1 || strings.Join(got["a1"], ",") != "idle" {
		t.Fatalf("started: %v", got)
	}
	if got := replJobsOnCopies(rows, nil); len(got) != 1 || strings.Join(got["a1"], ",") != "held" {
		t.Fatalf("ended: %v", got)
	}
}
