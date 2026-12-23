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

// Rule 384: a live server move in a bulk Cut over runs where its drive plan
// is, its agent never gets a cutover of its own, and one with a time is
// refused before anything is asked of it.
func TestABulkCutoverRunsALiveMoveOnItsTarget(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	rows, _ := asBuild(asTestInput(now))
	key := asByName(rows)["APP01"].Key
	agents := asFakeJobs{"a1": {}, "a2": {}, "a3": {}, "a4": {}}
	started, gated, refuse, when := 0, 0, false, now
	runner := &asRunner{jobs: agents, plans: &asFakePlans{}, now: func() time.Time { return now }}
	runner.cutoverGate = func(context.Context, replAgentAPI, asRow) error { gated++; return nil }
	runner.takeover = func(_ context.Context, _ replAgentAPI, row asRow, at time.Time) (bool, error) {
		if refuse {
			return false, errors.New(lcHoldsDrives("BIRCH"))
		}
		when = at
		started++
		return true, nil
	}
	results := runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: []string{key}}, rows, nil)
	if len(results) != 1 || !results[0].OK || !strings.Contains(results[0].Text, "last copy of its drives") || started != 1 || gated != 1 || !when.IsZero() {
		t.Fatal(results, started, gated, when)
	}
	results = runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: []string{key}, At: now.Add(time.Hour)}, rows, nil)
	if len(results) != 1 || !results[0].OK || !strings.Contains(results[0].Text, "Cuts over at") || started != 2 || !when.Equal(now.Add(time.Hour)) {
		t.Fatal(results, started, when)
	}
	refuse = true
	results = runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: []string{key}, At: now.Add(time.Hour)}, rows, nil)
	if len(results) != 1 || results[0].OK || !strings.Contains(results[0].Text, "BIRCH") || started != 2 {
		t.Fatal(results, started)
	}
	if len(agents["a1"].calls) != 0 {
		t.Fatal("the agent was asked to cut over by itself", agents["a1"].calls)
	}
	// A job nobody holds drives for still cuts over on its agent.
	runner.takeover = func(context.Context, replAgentAPI, asRow, time.Time) (bool, error) { return false, nil }
	runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: []string{key}}, rows, nil)
	if len(agents["a1"].calls) != 1 {
		t.Fatal(agents["a1"].calls)
	}
	// Rule 399: a paused job is resumed, or its cutover would never start.
	for i := range rows {
		if rows[i].Key == key {
			rows[i].JobStatus = &replJobStatus{State: replStatePaused}
		}
	}
	runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: []string{key}}, rows, nil)
	if got := agents["a1"].calls; len(got) != 3 || got[1] != "cutover-ahead j1" || got[2] != "resume j1" {
		t.Fatal(got)
	}
}
