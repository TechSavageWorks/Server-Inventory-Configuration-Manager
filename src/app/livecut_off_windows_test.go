//go:build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// offSource is an agent whose server is off: nothing refuses, nothing answers.
type offSource struct{ asFakeAgent }

func (s *offSource) Jobs(ctx context.Context) (replAgentJobs, error) {
	<-ctx.Done()
	return replAgentJobs{}, errors.New("the agent did not answer")
}

// Lab, 2026-12-22: Continue the cutover said nothing for a minute, because
// everything waited for the old server that the cutover itself had shut down.
func TestContinueAsksAtOnceWhenTheOldServerIsOff(t *testing.T) {
	a, _ := pauseTestApp(t)
	a.token = "test-token"
	source := &offSource{}
	job := replJobView{Spec: replJobSpec{ID: "j", Name: "OAK"}, Status: replJobStatus{State: replStateCutover}}
	a.repl.console = &replConsole{agents: []*replAgentRecord{{ID: "a", key: "test"}}, newClient: func(*replAgentRecord) (replAgentAPI, error) { return source, nil },
		live: map[string]*replAgentLive{"a": {Jobs: []replJobView{job}}}}
	a.repl.targets = &replTargetConsole{}
	a.livecut.view = &lcView{Agent: "a", Job: "j", Error: "stopped", Steps: []lcStep{{ID: "cutover", State: "done"}, {ID: "drives", State: "done"}, {ID: "shutdown", State: "done"}, {ID: "prepare", State: "failed"}}}
	request := httptest.NewRequest("POST", "/api/repl/job", strings.NewReader(`{"agent":"a","id":"j","action":"cutover","typed":"OAK"}`))
	request.Header.Set("X-App-Token", a.token)
	answer := httptest.NewRecorder()
	started := time.Now()
	a.handleReplJob(answer, request)
	if answer.Code != http.StatusConflict || !strings.Contains(answer.Body.String(), lcOffUnsure) {
		t.Fatal(answer.Code, answer.Body.String())
	}
	if took := time.Since(started); took > 12*time.Second {
		t.Fatalf("the question came after %s", took)
	}
	if len(source.calls) != 0 || a.livecut.View().Running {
		t.Fatal("something was started", source.calls)
	}
}

// Rule 382: a bulk Cut over reaches only the agent, so a job whose drives a
// target copies, or whose target does not say, is refused before readiness.
func TestABulkCutoverNeverLeavesTheTargetOut(t *testing.T) {
	a, source := pauseTestApp(t)
	a.volsync.plan.User, a.volsync.password = `SOURCE\admin`, "test"
	pin := vmNormalizeThumbprint(strings.Repeat("F", 64))
	source.jobs[0].Spec.Receiver.Thumbprint = pin
	a.repl.targets = &replTargetConsole{targets: []*replTargetRecord{{ID: "t1", Name: "BIRCH", Thumbprint: pin}}}
	row := asRow{Kind: asKindJob, Agent: "a", Job: "j"}
	if _, err := a.asTakeover(context.Background(), source, row, time.Now().Add(time.Hour)); err == nil || !strings.Contains(err.Error(), "Shut down source server") {
		t.Fatal(err)
	}
	a.volsync.plan = nil
	for _, now := range []time.Time{{}, time.Now().Add(time.Hour)} {
		if started, err := a.asTakeover(context.Background(), source, row, now); started || err == nil || !strings.Contains(err.Error(), "BIRCH did not say") {
			t.Fatal(now, err)
		}
	}
}

// Rule 386: this computer keeps the time, starts nothing on a copy that is
// not current, and never starts one that is long past.
func TestATimedLiveCutoverOnItsTarget(t *testing.T) {
	if !isAdministrator() {
		t.Skip("needs administrator rights")
	}
	a, source := pauseTestApp(t)
	a.volsync.plan.User, a.volsync.password = `SOURCE\admin`, "test"
	a.volsync.plan.Shutdown = true
	row := asRow{Kind: asKindJob, Agent: "a", Job: "j"}
	at := time.Now().Add(time.Hour)
	set := func() {
		t.Helper()
		if started, err := a.asTakeover(context.Background(), source, row, at); !started || err != nil {
			t.Fatal(started, err)
		}
		if got := a.lcTimeNow(); !got.For("a", "j") || !got.Waiting() || !got.At.Equal(at) {
			t.Fatal(got)
		}
	}
	set()
	a.lcTimeTick(at.Add(-time.Minute))
	if !a.lcTimeNow().Waiting() {
		t.Fatal("it did not wait for its time")
	}
	source.jobs[0].Status.State = replStateCutover
	a.lcTimeTick(at.Add(time.Second))
	if got := a.lcTimeNow(); got.Waiting() || !strings.Contains(got.Problem, "runs already") {
		t.Fatal(got)
	}
	set()
	source.jobs[0].Status.State = replStateIdle
	a.lcTimeTick(at.Add(lcTimeGrace + time.Minute))
	if got := a.lcTimeNow(); got.Waiting() || !strings.Contains(got.Problem, "not running at that time") {
		t.Fatal(got)
	}
	set()
	if held, err := a.lcTimeDrop(context.Background(), "a", "j"); !held || err != nil || a.lcTimeNow() != nil {
		t.Fatal(held, err)
	}
	if held, _ := a.lcTimeDrop(context.Background(), "a", "j"); held {
		t.Fatal("no time is kept any more")
	}
	if a.livecut.View() != nil {
		t.Fatal("a cutover was started")
	}
}
