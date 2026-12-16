package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func replWaitHold(t *testing.T, agent *replAgent, id string) replJobView {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		for _, v := range agent.Jobs() {
			if v.Spec.ID == id && v.Status.Hold != nil {
				return v
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the cutover did not wait for a person")
	return replJobView{}
}

// Rule 299: a console-driven cutover whose final round fails waits for a
// person with the services stopped; Retry this part runs the round again,
// Roll back starts the services.
func TestAgentCutoverHoldsForRetryAndRollBack(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.ShutdownAfterCutover = false
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	console := "cccccccccccccccc"
	agent.noteConsole(console, "CONSOLE-C")

	platform.mu.Lock()
	platform.openFail = errors.New("volume shadow copy service is not running")
	platform.mu.Unlock()
	if err := agent.actionAs(console, id, "cutover", "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	held := replWaitHold(t, agent, id)
	if held.Status.State != replStateCutover || held.Status.Hold.CanContinue || held.Status.Hold.Findings[0].Severity != cfBlocking || !strings.Contains(held.Status.Message, "waiting for you") {
		t.Fatalf("held: %+v", held.Status)
	}
	platform.mu.Lock()
	started := len(platform.started)
	platform.mu.Unlock()
	if started != 0 {
		t.Fatal("services were started while the cutover waits for a person")
	}
	// Another console cannot answer it.
	if err := agent.actionAs("dddddddddddddddd", id, cfActRetry, "", time.Time{}, nil); err == nil {
		t.Fatal("another console answered the held cutover")
	}
	// Retry this part after the cause is fixed: the round runs again.
	platform.mu.Lock()
	platform.openFail = nil
	platform.mu.Unlock()
	if err := agent.actionAs(console, id, cfActRetry, "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	done := replWaitIdle(t, agent, id)
	if done.Status.State != replStateCutDone || done.Status.Hold != nil {
		t.Fatalf("after retry: %+v", done.Status)
	}
	if agent.actionAs(console, id, cfActRetry, "", time.Time{}, nil) == nil {
		t.Fatal("a retry was accepted with nothing waiting")
	}
}

func TestAgentHeldCutoverRollsBack(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.ShutdownAfterCutover = false
	view, _ := agent.SaveJob(spec)
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	console := "cccccccccccccccc"
	agent.noteConsole(console, "CONSOLE-C")
	platform.mu.Lock()
	platform.openFail = errors.New("broken")
	platform.mu.Unlock()
	_ = agent.actionAs(console, id, "cutover", "", time.Time{}, nil)
	agent.Tick()
	replWaitHold(t, agent, id)
	if err := agent.actionAs(console, id, cfActRollBack, "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	v := replWaitIdle(t, agent, id)
	platform.mu.Lock()
	started := strings.Join(platform.started, ",")
	platform.mu.Unlock()
	if v.Status.Hold != nil || !strings.Contains(v.Status.Message, "rolled back") || started != "MSSQLSERVER,W3SVC" {
		t.Fatalf("rollback: %+v started %s", v.Status, started)
	}
}
