package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// After Roll back returned the old server to service, a Cut over again of a
// cutover that had passed its shutdown runs every step again: carrying on
// after the shutdown would start the target from a copy older than the
// changes made while the old server ran again (rule 291).
func TestLiveCutoverRunsEveryStepAgainAfterARollback(t *testing.T) {
	plan := lcTestPlan()
	for _, failAt := range []string{"shutdown", "prepare", "restart"} {
		var r lcRunner
		_ = r.Begin("a1", "j1", plan, time.Now())
		r.Run(&lcFake{fail: failAt}, func(string) {}, time.Now)
		if r.rolledBack("", "other-job", time.Now()) {
			t.Fatal("another job's rollback marked this cutover")
		}
		if !r.rolledBack("", "j1", time.Now()) {
			t.Fatal("not marked")
		}
		if v := r.View(); v.RolledBack.IsZero() || !strings.Contains(v.Error, "Rolled back") {
			t.Fatalf("view after rollback: %+v", v)
		}
		_ = r.Begin("a1", "j1", plan, time.Now())
		f := &lcFake{}
		r.Run(f, func(string) {}, time.Now)
		if got := strings.Join(f.calls, ","); got != "cutover,drives,shutdown,prepare,restart" {
			t.Fatalf("after a rollback at %s the next Cut over ran %s", failAt, got)
		}
	}
	var running lcRunner
	_ = running.Begin("a1", "j1", plan, time.Now())
	if running.rolledBack("", "j1", time.Now()) {
		t.Fatal("a running cutover was marked rolled back")
	}
}

func TestLiveCutoverRecoveryStartsServicesSomeoneStopped(t *testing.T) {
	states := map[string]string{"mssqlserver": "Running", "w3svc": "Stopped"}
	old := lcRecoveredServices(states, []string{"MSSQLSERVER", "W3SVC"}, false)
	if !old["mssqlserver"] || old["w3svc"] {
		t.Fatalf("older agent: %v", old)
	}
	now := lcRecoveredServices(states, []string{"MSSQLSERVER", "W3SVC"}, true)
	if !now["mssqlserver"] || !now["w3svc"] {
		t.Fatalf("agent that restores them: %v", now)
	}
	tries := 0
	err := lcResumeAfterRecovery(func() error {
		tries++
		if tries < 3 {
			return errors.New("wait for source service recovery to finish")
		}
		return nil
	}, func(time.Duration) {}, 6)
	if err != nil || tries != 3 {
		t.Fatal(err, tries)
	}
}

// A rollback clears a shutdown the rolled-back cutover had asked for, so the
// next cutover's shutdown request is not ignored.
func TestRollbackClearsAnEarlierShutdownRequest(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := cutSvcExample(base)
	a.platform = p
	a.shutdownDelay, a.askedShutdownDelay = time.Hour, time.Hour
	spec := replTestSpec(recv)
	spec.StopServices = []string{"W3SVC"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	if v := replWaitIdle(t, a, id); v.Status.State != replStateCutDone {
		t.Fatal(v.Status.Message)
	}
	if err := a.Action(id, "shutdown"); err != nil {
		t.Fatal(err)
	}
	if err := a.Action(id, "rollback"); err != nil {
		t.Fatal(err)
	}
	a.wg.Wait()
	a.mu.Lock()
	still := a.jobs[id].shutdownRequested
	a.mu.Unlock()
	if still {
		t.Fatal("the rolled-back cutover's shutdown request was kept")
	}
	if base.shutdown != 0 {
		t.Fatal("shut down after the rollback")
	}
}
