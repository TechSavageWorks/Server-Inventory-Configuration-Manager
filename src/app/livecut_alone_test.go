package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Rule 382: the old server's agent cuts over by itself only when the job's
// targets say that they hold no drives of it. A target that does not answer
// has not said that.
func TestTheAgentNeverCutsOverAloneWhenTheTargetDoesNotAnswer(t *testing.T) {
	pin := strings.Repeat("F", 64)
	plan := &vsPlan{Agent: "ag1", Job: "job1"}
	info := func(p *vsPlan) *replTargetInfo { return &replTargetInfo{Computer: "BIRCH", VolSyncPlan: p} }
	for _, c := range []struct {
		name, target, pin string
		cached, answer    *replTargetInfo
		err               error
		want              string
		asks              int
	}{
		{"never read and silent", "t1", pin, nil, nil, errors.New("no route to host"), "BIRCH did not say", 1},
		{"read before without a plan, silent now", "t1", pin, info(nil), nil, errors.New("timeout"), "BIRCH did not say", 1},
		{"the page named no target", "", pin, nil, nil, errors.New("timeout"), "BIRCH did not say", 1},
		{"it holds the drives", "", pin, info(nil), info(plan), nil, "copied to BIRCH", 1},
		{"its plan was seen before", "", "", info(plan), nil, errors.New("timeout"), "copied to BIRCH", 0},
		{"it holds none", "t1", pin, nil, info(nil), nil, "", 1},
		{"it holds another job's", "t1", pin, nil, info(&vsPlan{Agent: "ag1", Job: "job2"}), nil, "", 1},
		{"the job copies elsewhere", "", strings.Repeat("E", 64), nil, nil, errors.New("timeout"), "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			targets := &replTargetConsole{targets: []*replTargetRecord{{ID: "t1", Name: "BIRCH", Thumbprint: vmNormalizeThumbprint(pin)}}, live: map[string]*replTargetLive{"t1": {Info: c.cached}}}
			asks := 0
			why := targets.agentAloneWhyNot(context.Background(), c.target, "ag1", "job1", "", c.pin, func(ctx context.Context, id string) (replTargetInfo, error) {
				asks++
				if _, bounded := ctx.Deadline(); !bounded || id != "t1" {
					t.Fatal("an unbounded or wrong question", id)
				}
				if c.answer == nil {
					return replTargetInfo{}, c.err
				}
				return *c.answer, c.err
			})
			if c.want == "" && why != "" || c.want != "" && (!strings.Contains(why, c.want) || !strings.HasPrefix(why, "Nothing was stopped.")) {
				t.Fatalf("got %q, want %q", why, c.want)
			}
			if asks != c.asks {
				t.Fatalf("asked %d times, want %d", asks, c.asks)
			}
		})
	}
}

// Rule 379: once a cutover saw the old server off, its record says how the
// job stands. The agent's last reading can be older than the cutover.
func TestAStoppedCutoverKnowsThatTheOldServerIsOff(t *testing.T) {
	view := func(change func(*lcView)) *lcView {
		v := &lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "drives", State: "done"}, {ID: "shutdown", State: "done"}, {ID: "prepare", State: "failed"}}}
		if change != nil {
			change(v)
		}
		return v
	}
	for name, c := range map[string]struct {
		v    *lcView
		want bool
	}{
		"stopped after the shutdown":  {view(nil), true},
		"no record":                   {nil, false},
		"another job":                 {view(func(v *lcView) { v.Job = "j2" }), false},
		"runs":                        {view(func(v *lcView) { v.Running = true }), false},
		"finished":                    {view(func(v *lcView) { v.Done = true }), false},
		"rolled back":                 {view(func(v *lcView) { v.RolledBack = time.Now() }), false},
		"stopped before the shutdown": {view(func(v *lcView) { v.Steps[1].State = "failed" }), false},
	} {
		if got := lcShutdownSeen(c.v, "a1", "j1"); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	cached := []replJobView{{Spec: replJobSpec{ID: "j1"}, Status: replJobStatus{State: replStateCutover}}}
	if jobs, ok := lcOffJobs(cached, "j1", false, true); !ok || jobs[0].Status.State != replStateCutDone || cached[0].Status.State != replStateCutover {
		t.Fatal("the cutover's record did not count", ok, jobs)
	}
	if _, ok := lcOffJobs(cached, "j1", true, false); ok {
		t.Fatal("a job that was not seen cut over is not carried on")
	}
	if _, ok := lcOffJobs(cached, "j2", true, true); ok {
		t.Fatal("an unknown job")
	}
	if _, why := lcCarriedState(view(nil), "a1", "j1", "", time.Time{}, false); !strings.HasPrefix(why, lcOffUnsure+". Nothing") {
		t.Fatalf("a time that is not known is shown: %s", why)
	}
}
