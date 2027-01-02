package main

import (
	"strings"
	"testing"
	"time"
)

// Rule 726, fault 416 of the lab: a cutover stopped during the last copy and
// continued later said "already done" and turned the old server off without
// what was saved on it in between.
type lcStopFake struct {
	lcFake
	during string
	stop   func()
}

func (f *lcStopFake) FinalPass() error {
	err := f.lcFake.FinalPass()
	if f.during == "drives" {
		f.stop()
	}
	return err
}
func (f *lcStopFake) Shutdown() error {
	if f.during == "shutdown" {
		f.stop()
	}
	return f.lcFake.Shutdown()
}

func TestAContinuedCutoverCopiesAgainUntilTheOldServerWasAsked(t *testing.T) {
	plan, now := lcTestPlan(), time.Now()
	var r lcRunner
	if err := r.Begin("a1", "j1", plan, now); err != nil {
		t.Fatal(err)
	}
	r.Run(&lcStopFake{during: "drives", stop: func() { r.Hold("j1", now) }}, func(string) {}, time.Now)
	if v := r.View(); v.Running || v.Done || lcCarried(v, "a1", "j1") != nil {
		t.Fatalf("%+v", v)
	}
	if err := r.Begin("a1", "j1", plan, now); err != nil {
		t.Fatal(err)
	}
	// Stopped again, now while the old server is asked: its last copy counts
	// from there on, also after a third stop before anything else ran.
	f := &lcStopFake{during: "shutdown", stop: func() { r.AskShutdown(now); r.Hold("j1", now) }}
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "cutover,drives,shutdown" {
		t.Fatalf("continued with %s", got)
	}
	for i := 0; i < 2; i++ {
		v := r.View()
		if v.AskedOff.IsZero() || !lcCarried(v, "a1", "j1")["drives"] {
			t.Fatalf("run %d: %+v", i, v)
		}
		if err := r.Begin("a1", "j1", plan, now); err != nil {
			t.Fatal(err)
		}
		r.Hold("j1", now)
		r.Run(&lcFake{}, func(string) {}, time.Now)
	}
}

// Rule 727, fault 417: the server was taken off the list and added again on
// the computer that drives its cutover.
func TestTheSameComputerGoesOnWithItsCutoverUnderANewKey(t *testing.T) {
	agent, _, clock, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	was, now, other := "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb", "cccccccccccccccc"
	agent.noteConsole(was, "CONSOLE-A")
	if err := agent.actionAs(was, id, "cutover", "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	agent.noteConsole(now, "console-a")
	if err := agent.actionAs(now, id, "cancel-cutover", "", time.Time{}, nil); err == nil {
		t.Fatal("the first key still asks, and the second one acted")
	}
	clock.Add(replReturnedAfter)
	agent.noteConsole(now, "console-a")
	agent.noteConsole(other, "CONSOLE-C")
	if err := agent.actionAs(other, id, "cancel-cutover", "", time.Time{}, nil); err == nil {
		t.Fatal("another computer acted")
	}
	if v := agent.JobsFor(now)[0].CutoverOwner; v == nil || !v.You {
		t.Fatalf("owner %+v", v)
	}
	if v := agent.JobsFor(other)[0].CutoverOwner; v == nil || v.You {
		t.Fatalf("owner for another computer %+v", v)
	}
	if err := agent.actionAs(now, id, "cancel-cutover", "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
}

// Rules 746 and 747, faults 429 and 430: a job whose cutover is being prepared
// is not deleted, and a cancel after the last copy says what to do.
func TestACancelThatComesTooLateNamesTheRollBack(t *testing.T) {
	agent, _, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	if err := agent.Action(id, "cancel-cutover"); err == nil || !strings.Contains(err.Error(), "no cutover is scheduled") {
		t.Fatalf("nothing to cancel: %v", err)
	}
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	if err := agent.Action(id, "delete"); err == nil || !strings.Contains(err.Error(), "cancel it first") {
		t.Fatalf("delete while it is prepared: %v", err)
	}
	agent.Tick()
	replWaitIdle(t, agent, id)
	if s := agent.JobsFor("")[0].Status.State; s != replStateCutDone {
		t.Fatalf("state %s", s)
	}
	if err := agent.Action(id, "cancel-cutover"); err == nil || !strings.Contains(err.Error(), "Roll back the move") {
		t.Fatalf("too late: %v", err)
	}
}
