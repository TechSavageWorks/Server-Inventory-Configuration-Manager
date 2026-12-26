package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// aheadStart gives a job whose first copy is finished.
func aheadStart(t *testing.T) (*replAgent, *replFakePlatform, *replTestClock, string) {
	t.Helper()
	agent, platform, clock, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	replWaitIdle(t, agent, view.Spec.ID)
	return agent, platform, clock, view.Spec.ID
}

func aheadLog(agent *replAgent, id string) string {
	lines, _ := agent.Log(id)
	return strings.Join(lines, "\n")
}

// Rule 424: a plain job's cutover compares everything while the services
// run, and only then stops them.
func TestAPlainCutoverComparesEverythingBeforeTheServicesStop(t *testing.T) {
	agent, _, _, id := aheadStart(t)
	if err := agent.Action(id, replActCutoverAhead); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	v := replWaitIdle(t, agent, id)
	if log := aheadLog(agent, id); strings.Contains(log, "Stopping MSSQLSERVER") || !strings.Contains(log, "Everything is compared first") {
		t.Fatalf("the services stopped before the comparison:\n%s", log)
	}
	if v.Status.CutoverAsked.IsZero() || v.Status.State != replStateIdle || !v.Status.Disks[0].Verified {
		t.Fatalf("%+v", v.Status)
	}
	if err := agent.Action(id, replActCutoverAhead); err == nil {
		t.Fatal("a second cutover was taken")
	}
	agent.Tick()
	if v = replWaitIdle(t, agent, id); v.Status.State != replStateCutDone || !v.Status.CutoverAsked.IsZero() {
		t.Fatalf("%+v\n%s", v.Status, aheadLog(agent, id))
	}
}

func TestACutoverSoonAfterAComparisonStartsAtOnce(t *testing.T) {
	agent, _, clock, id := aheadStart(t)
	if err := agent.Action(id, "verify-ahead"); err != nil {
		t.Fatal(err)
	}
	replWaitIdle(t, agent, id)
	clock.Add(time.Hour)
	if err := agent.Action(id, replActCutoverAhead); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStateCutDone {
		t.Fatalf("%+v", v.Status)
	}
}

func TestACutoverWhoseComparisonFailsStopsNothing(t *testing.T) {
	agent, _, clock, id := aheadStart(t)
	if err := agent.Action(id, replActCutoverAhead); err != nil {
		t.Fatal(err)
	}
	fail := func(err error) {
		agent.mu.Lock()
		job := agent.jobs[id]
		job.ahead.started, job.lastErr, job.status.NextRun = true, err, clock.Now()
		agent.tickAheadLocked(job, clock.Now())
		agent.mu.Unlock()
		replWaitIdle(t, agent, id)
	}
	fail(context.Canceled) // a changed setting stopped it: that is no failure
	fail(errors.New("the disk could not be read"))
	agent.mu.Lock()
	asked := agent.jobs[id].cutover
	agent.mu.Unlock()
	if !asked {
		t.Fatal("one failure dropped the cutover")
	}
	fail(errors.New("the disk could not be read"))
	agent.Tick()
	v := replWaitIdle(t, agent, id)
	if v.Status.State == replStateCutDone || !v.Status.CutoverAsked.IsZero() || strings.Contains(aheadLog(agent, id), "Stopping MSSQLSERVER") {
		t.Fatalf("%+v", v.Status)
	}
	found := false
	for _, alert := range agent.Alerts() {
		found = found || !alert.Cleared && alert.Kind == "cutover" && strings.Contains(alert.Text, "No service was stopped") && strings.Contains(alert.Text, "the disk could not be read")
	}
	if !found {
		t.Fatalf("no alert: %+v", agent.Alerts())
	}
}

func TestALongComparisonIsFollowedByAShortRound(t *testing.T) {
	agent, _, clock, id := aheadStart(t)
	if err := agent.Action(id, replActCutoverAhead); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	replWaitIdle(t, agent, id)
	agent.mu.Lock()
	job := agent.jobs[id]
	job.status.LastDuration = (40 * time.Minute).Seconds()
	waits := agent.tickAheadLocked(job, clock.Now())
	catchUp := job.ahead.catchUp && !job.ahead.running
	agent.mu.Unlock()
	if !waits || !catchUp {
		t.Fatal("the changes of 40 minutes are left for the downtime")
	}
	replWaitIdle(t, agent, id)
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStateCutDone {
		t.Fatalf("%+v", v.Status)
	}
}

func TestACutoverThatIsTakenBackStopsNothing(t *testing.T) {
	for _, action := range []string{"cancel-cutover", "pause-anyway"} {
		agent, _, _, id := aheadStart(t)
		if err := agent.Action(id, replActCutoverAhead); err != nil {
			t.Fatal(err)
		}
		agent.Tick()
		if err := agent.Action(id, action); err != nil {
			t.Fatal(err)
		}
		replWaitIdle(t, agent, id)
		agent.Tick()
		v := replWaitIdle(t, agent, id)
		if !v.Status.CutoverAsked.IsZero() || v.Status.State == replStateCutDone || strings.Contains(aheadLog(agent, id), "Stopping MSSQLSERVER") {
			t.Fatalf("%s: %+v", action, v.Status)
		}
	}
}

func TestACutoverAskedForBeforeAnAgentRestartIsSaid(t *testing.T) {
	agent, platform, _, id := aheadStart(t)
	if err := agent.Action(id, replActCutoverAhead); err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	err := agent.saveLocked()
	dir := agent.dir
	agent.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	again, err := newReplAgent(dir, platform)
	if err != nil {
		t.Fatal(err)
	}
	if v := again.Jobs()[0]; !v.Status.CutoverAsked.IsZero() {
		t.Fatalf("%+v", v.Status)
	}
	said := false
	for _, alert := range again.Alerts() {
		said = said || strings.Contains(alert.Text, "restarted while everything was compared")
	}
	if !said {
		t.Fatal("the cutover was dropped without a word")
	}
}

type aheadOldAgent struct{ asked []string }

func (o *aheadOldAgent) Action(_ context.Context, _, action string) error {
	o.asked = append(o.asked, action)
	if action == replActCutoverAhead {
		return errors.New("unknown action")
	}
	return nil
}

func TestAnOlderAgentStillCutsOver(t *testing.T) {
	old := &aheadOldAgent{}
	if err := replCutoverNow(context.Background(), old, "j", nil); err != nil || strings.Join(old.asked, ",") != "cutover-ahead,cutover" {
		t.Fatal(err, old.asked)
	}
}

// Lab, 2026-12-23: the comparison before a cutover raised an alert that the
// recovery point is old, although the app takes that time on purpose.
func TestTheComparisonBeforeACutoverRaisesNoAgeAlert(t *testing.T) {
	agent, _, clock, id := aheadStart(t)
	aged := func() bool {
		agent.mu.Lock()
		defer agent.mu.Unlock()
		for _, alert := range agent.alerts {
			if alert.Kind == "rpo" && !alert.Cleared {
				return true
			}
		}
		return false
	}
	agent.mu.Lock()
	job := agent.jobs[id]
	job.cutover, job.status.CutoverAsked = true, clock.Now()
	job.running = true // the comparison runs
	agent.mu.Unlock()
	clock.Add(3 * time.Hour)
	agent.Tick()
	if aged() {
		t.Fatal("an alert for the comparison")
	}
	agent.mu.Lock()
	job.cutover = false // canceled
	agent.mu.Unlock()
	agent.Tick()
	if !aged() {
		t.Fatal("no alert after the cutover was canceled")
	}
	agent.mu.Lock()
	job.running = false
	agent.mu.Unlock()
}
