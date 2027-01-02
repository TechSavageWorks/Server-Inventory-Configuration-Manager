package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Rule 728: the last round of a stopped cutover is made once more.
func TestTheLastRoundOfAStoppedCutoverIsRepeated(t *testing.T) {
	a, base, clock, recv, _ := replTestSetup(t)
	a.platform = replPickerExample(base)
	spec := replTestSpec(recv)
	spec.StopServices = []string{"Writer"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	if err := a.Action(id, replActLastRound); err == nil || !strings.Contains(err.Error(), "not been cut over") {
		t.Fatalf("repeated before any cutover: %v", err)
	}
	if err := a.actionForAttempt(id, "cutover", replNewID(), time.Time{}); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	a.wg.Wait()
	first := a.Jobs()[0].Status
	if first.State != replStateCutDone {
		t.Fatal(first.State, first.LastError, first.Message)
	}
	a.mu.Lock()
	names := strings.Join(a.jobs[id].restoreNames(), ",")
	a.mu.Unlock()
	clock.Add(15 * time.Minute)
	if err := a.Action(id, replActLastRound); err != nil {
		t.Fatal(err)
	}
	if v := a.Jobs()[0]; v.Status.State != replStateCutover && v.Status.State != replStateCutDone {
		t.Fatal(v.Status.State)
	}
	a.wg.Wait()
	again := a.Jobs()[0].Status
	if again.State != replStateCutDone || !again.CutoverAt.Equal(first.CutoverAt) || !again.RecoveryPoint.After(first.RecoveryPoint) || again.Rounds != first.Rounds+1 {
		t.Fatalf("first %v %v %d, again %s %v %v %d %s", first.CutoverAt, first.RecoveryPoint, first.Rounds, again.State, again.CutoverAt, again.RecoveryPoint, again.Rounds, again.LastError)
	}
	a.mu.Lock()
	kept, pre := strings.Join(a.jobs[id].restoreNames(), ","), len(a.jobs[id].recovery.Prestopped)
	a.mu.Unlock()
	if names == "" || kept != names || pre != 0 || len(base.started) != 0 {
		t.Fatalf("services to start again %q, were %q, %d taken for stopped before, started %v", kept, names, pre, base.started)
	}
	if err := a.Action(id, "shutdown"); err != nil {
		t.Fatal(err)
	}
	if err := a.Action(id, replActLastRound); err == nil {
		t.Fatal("repeated after the shutdown was asked for")
	}
}

type lcAgainFake struct {
	lcFake
	old bool
	err error
}

func (f *lcAgainFake) SendsAgain() bool { return f.old }
func (f *lcAgainFake) SendAgain() error { f.calls = append(f.calls, "again"); return f.err }

func TestAContinuedCutoverSendsTheDisksAgain(t *testing.T) {
	for _, c := range []struct {
		old, done bool
		err       error
		want      string
	}{
		{true, true, nil, "again,drives,shutdown,prepare,restart"},
		{false, true, nil, "drives,shutdown,prepare,restart"},
		{true, false, nil, "cutover,drives,shutdown,prepare,restart"},
		{true, true, errors.New("no answer"), "again"},
	} {
		var r lcRunner
		if err := r.Begin("a1", "j1", lcTestPlan(), time.Now()); err != nil {
			t.Fatal(err)
		}
		f := &lcAgainFake{lcFake: lcFake{cutDone: c.done}, old: c.old, err: c.err}
		r.Run(f, func(string) {}, time.Now)
		if got := strings.Join(f.calls, ","); got != c.want {
			t.Errorf("%+v ran %s", c, got)
		}
	}
	now := time.Now()
	for at, want := range map[time.Time]bool{{}: false, now.Add(-time.Minute): false, now.Add(-15 * time.Minute): true, now.Add(time.Hour): true} {
		if lcLastRoundOld(at, now) != want {
			t.Errorf("%v", at)
		}
	}
}

// Rule 731: right before the shutdown the old server sends its disks once more,
// unless that round is new or would take long.
func TestTheDisksAreSentAgainBeforeTheShutdown(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name        string
		age         time.Duration
		took        float64
		state       string
		filesOnly   bool
		again, left bool
	}{
		{"after the data drives", 50 * time.Second, 20, replStateCutDone, false, true, false},
		{"just sent", 5 * time.Second, 20, replStateCutDone, false, false, false},
		{"clock behind", -time.Minute, 20, replStateCutDone, false, true, false},
		{"a long round", 20 * time.Minute, 900, replStateCutDone, false, false, true},
		{"not cut over", time.Hour, 20, replStateIdle, false, false, false},
		{"files only", time.Hour, 20, replStateCutDone, true, false, false},
	} {
		var j replJobView
		j.Spec.Disks, j.Spec.FilesOnly = make([]replDiskMap, 1), c.filesOnly
		j.Status.State, j.Status.RecoveryPoint, j.Status.LastDuration = c.state, now.Add(-c.age), c.took
		if again, left := lcDisksAgain(j, now); again != c.again || (left != "") != c.left {
			t.Errorf("%s: %v %q", c.name, again, left)
		}
	}
}
