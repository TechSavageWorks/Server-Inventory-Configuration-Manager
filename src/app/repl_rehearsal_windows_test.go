//go:build windows

package main

import (
	"testing"
	"time"
)

func TestRehearsalRequiresIdleBoundDrivePlan(t *testing.T) {
	p := lcTestPlan()
	if err := replRehearsalPlan(p, p.Agent, p.Job, false); err != nil {
		t.Fatal(err)
	}
	if replRehearsalPlan(p, p.Agent, p.Job, true) == nil || replRehearsalPlan(p, "other", p.Job, false) == nil || replRehearsalPlan(p, p.Agent, "other", false) == nil || replRehearsalPlan(nil, p.Agent, p.Job, false) == nil {
		t.Fatal("unrelated plan")
	}
	p.Pairs = []vsPair{{Letter: "C", System: true, Dest: "C:\\stage"}}
	if replRehearsalPlan(p, p.Agent, p.Job, false) == nil {
		t.Fatal("no data drive")
	}
}

func TestInterruptedRehearsalRestartsOnlyRecordedServices(t *testing.T) {
	a, p, _, recv, _ := replTestSetup(t)
	a.platform = replPickerExample(p)
	spec := replTestSpec(recv)
	spec.StopServices = []string{"Writer", "Spooler"}
	v, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	job := a.jobs[v.Spec.ID]
	job.status.State = replStatePaused
	job.status.Rehearsing = true
	job.status.RehearsedAt = time.Now()
	job.recovery = &replServiceRecovery{Names: []string{"Writer"}, RestartPending: true}
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	b, err := newReplAgent(a.dir, a.platform)
	if err != nil {
		t.Fatal(err)
	}
	if b.Action(job.spec.ID, "resume") == nil {
		t.Fatal("resume before recovery")
	}
	b.restartInterruptedServices()
	if len(p.started) != 1 || p.started[0] != "Writer" || b.Jobs()[0].Status.Rehearsing || b.Jobs()[0].Status.State != replStatePaused {
		t.Fatal(p.started, b.Jobs()[0].Status.Message)
	}
}
