package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type vrFakeStart struct {
	*replPickerFake
	calls, starts []string
	fail          string
	timeout       time.Duration
}

func (f *vrFakeStart) checkDestinationService(name string, start bool, timeout time.Duration) (string, string) {
	f.calls = append(f.calls, name)
	if start {
		f.starts = append(f.starts, name)
	}
	f.timeout = timeout
	if f.fail == name {
		return rdyFail, "Timed out"
	}
	return rdyPass, "Running"
}

func TestVerificationPerSourceNoStopDecision(t *testing.T) {
	jobs := asFakeJobs{"one": {disks: []replDiskInfo{{ID: "0", System: true}}}, "two": {disks: []replDiskInfo{{ID: "0", System: true}}}}
	runner := asRunner{jobs: jobs, now: time.Now, checkReceiver: func(context.Context, replReceiverLink) (bool, error) { return true, nil }}
	var rows []asRow
	for _, id := range []string{"one", "two"} {
		rows = append(rows, asRow{Key: "agent:" + id, Agent: id, Name: id, Kind: "agent", Actions: []string{asActCreateJob}})
	}
	q := asBulkRequest{Action: asActCreateJob, Keys: []string{"agent:one", "agent:two"}, Template: asJobTemplate{
		ServicesByAgent: map[string][]string{"one": {}, "two": {}}, NoStopsByAgent: map[string]bool{"one": true, "two": true},
	}}
	got := runner.Run(context.Background(), q, rows, nil)
	if len(got) != 2 || !got[0].OK || !got[1].OK {
		t.Fatal(got)
	}
	first, second := jobs["one"].saved[0], jobs["two"].saved[0]
	if first.NoStopFor != "one" || second.NoStopFor != "two" {
		t.Fatal("crossed decision")
	}
	check := func(agent string, spec replJobSpec, want string) {
		in := rdyTestInput(time.Now())
		in.Agent = agent
		in.View.Spec = spec
		if c := rdyFind(t, rdyEvaluate(in), "services"); c.Status != want {
			t.Fatalf("%s want %s got %+v", agent, want, c)
		}
	}
	check("one", first, rdyPass)
	check("different", first, rdyUnknown)
	check("two", second, rdyPass)
	legacy := first
	legacy.NoStopFor = ""
	check("one", legacy, rdyUnknown)
	if dropped := replSettingsNotKept(first, legacy); len(dropped) != 1 {
		t.Fatal(dropped)
	}
	a, _, _, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.StopServices = nil
	spec.NoStopFor = "one"
	saved, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	check("one", saved.Spec, rdyPass)
	changed := saved.Spec
	changed.StopServices = []string{"WebSvc"}
	saved, err = a.SaveJob(changed)
	if err != nil || saved.Spec.NoStopFor != "" {
		t.Fatal("decision not cleared", err)
	}
	changed = saved.Spec
	changed.StopServices = nil
	saved, err = a.SaveJob(changed)
	if err != nil {
		t.Fatal(err)
	}
	check("one", saved.Spec, rdyUnknown)
	check("two", second, rdyPass)
}

func vrStartupFixture(t *testing.T, mode string) (*replAgent, *vrFakeStart, vrStartRequest) {
	t.Helper()
	a, base, _, receiver, _ := replTestSetup(t)
	fake := &vrFakeStart{replPickerFake: replPickerExample(base)}
	spec := replTestSpec(receiver)
	spec.FilesOnly = true
	spec.Disks = nil
	spec.StopServices = []string{"MSSQL$REPORTS", "Spooler"}
	v, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Spec.ID
	now := time.Now().UTC().Truncate(time.Second)
	p, err := vrBuildStartup(v.Spec, fake.rows, mode, 45, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Names, []string{"MSSQL$REPORTS", "SQLAgent$REPORTS", "Writer"}) || !reflect.DeepEqual(p.Skipped, []string{"Spooler"}) {
		t.Fatal(p)
	}
	j := a.jobs[id]
	j.status.State = replStateCutDone
	j.status.CutoverAt = now
	j.recovery = &replServiceRecovery{Names: []string{"Writer", "SQLAgent$REPORTS", "MSSQL$REPORTS"}}
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.dir, "moved-server.json"), []byte(`{"jobs":["`+id+`"],"at":"`+now.Format(time.RFC3339)+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dest, err := newReplAgent(a.dir, fake)
	if err != nil {
		t.Fatal(err)
	}
	current := dest.Jobs()[0]
	if current.Status.StopReceipt == nil || dest.jobs[id].recovery != nil {
		t.Fatal("missing actual stop list or inherited source rollback")
	}
	return dest, fake, vrStartRequest{ID: id, Plan: *p, Review: vrStartupReview(current, *p)}
}

func TestVerificationStartupUsesOnlyActualStopsAndNeverReplays(t *testing.T) {
	a, f, q := vrStartupFixture(t, "start")
	if _, err := a.runDestination(q); err != nil {
		t.Fatal(err)
	}
	a.wg.Wait()
	run := a.Jobs()[0].Status.Startup
	if run.State != rdyPass || !reflect.DeepEqual(f.starts, q.Plan.Names) || f.timeout != 45*time.Second || len(run.Outcomes) != 4 || run.Outcomes[3].Status != rdyNA {
		t.Fatal(f.starts, run)
	}
	if _, err := a.runDestination(q); err == nil {
		t.Fatal("duplicate review replayed")
	}
	rebooted, err := newReplAgent(a.dir, f)
	if err != nil {
		t.Fatal(err)
	}
	after := rebooted.Jobs()[0].Status.Startup
	if after == nil || after.ID != run.ID || after.State != rdyPass || len(f.starts) != 3 {
		t.Fatal("reboot lost or replayed results")
	}
}

func TestVerificationStartupCannotActWithoutCurrentMovedServer(t *testing.T) {
	a, f, q := vrStartupFixture(t, "start")
	j := a.jobs[q.ID]
	denied := func() {
		t.Helper()
		if _, err := a.runDestination(q); err == nil {
			a.wg.Wait()
			t.Fatal("unsafe start")
		}
	}
	a.moved[q.ID] = false
	denied()
	a.moved[q.ID] = true
	j.status.Rehearsing = true
	denied()
	j.status.Rehearsing = false
	j.status.LeavingMoved = true
	denied()
	j.status.LeavingMoved = false
	j.status.StopReceipt.Names[0] = "Other"
	denied()
	j.status.StopReceipt.Names[0] = "Writer"
	q.Plan.Timeout = 999
	denied()
	q.Plan.Timeout = 45
	q.Plan.Names[0] = "Unreviewed"
	denied()
	q.Plan.Names[0] = "MSSQL$REPORTS"
	if err := os.Remove(filepath.Join(a.dir, "moved-server.json")); err != nil {
		t.Fatal(err)
	}
	denied()
	if len(f.calls) > 0 {
		t.Fatal(f.calls)
	}
}

func TestVerificationStartupFailureAndCheckOnly(t *testing.T) {
	for _, mode := range []string{"start", "verify"} {
		a, f, q := vrStartupFixture(t, mode)
		f.fail = "MSSQL$REPORTS"
		if _, err := a.runDestination(q); err != nil {
			t.Fatal(err)
		}
		a.wg.Wait()
		run := a.Jobs()[0].Status.Startup
		if run.State != rdyFail || len(run.Outcomes) != 4 || run.Outcomes[0].Status != rdyFail {
			t.Fatal(run)
		}
		if mode == "start" && (len(f.starts) != 1 || run.Outcomes[1].Status != rdyUnknown) {
			t.Fatal("started a dependent after failure")
		}
		if mode == "verify" && (len(f.starts) != 0 || len(f.calls) != 3) {
			t.Fatal("verify mode changed services")
		}
	}
}

func TestVerificationHybridRequiresCompletedStopOrderAndMarker(t *testing.T) {
	a, base, _, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.StopServices = []string{"Writer"}
	saved, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := saved.Spec.ID
	j := a.jobs[id]
	j.status.State = replStateCutover
	j.recovery = &replServiceRecovery{Names: []string{"Writer"}}
	if err := os.WriteFile(filepath.Join(a.dir, "moved-server.json"), []byte(`{"jobs":["`+id+`"],"at":"2026-12-12T22:00:00Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 1} {
		j.status.CutoverAttempt = n
		if err := a.saveLocked(); err != nil {
			t.Fatal(err)
		}
		other, err := newReplAgent(a.dir, base)
		if err != nil {
			t.Fatal(err)
		}
		v := other.Jobs()[0]
		if vrLiveJob(rdyInput{View: v}) != (n == 1) {
			t.Fatal("premature or lost stop receipt")
		}
	}
}

func TestVerificationAlreadyStoppedServicesRemainExcluded(t *testing.T) {
	agent, fake, req := vrStartupFixture(t, "start")
	j := agent.jobs[req.ID]
	j.spec.StopServices = []string{"Spooler"}
	j.status.StopReceipt.Names = nil
	p, err := vrBuildStartup(j.spec, fake.rows, "start", 20, j.status.CutoverAt.Add(-time.Minute))
	if err != nil || p.Mode != "verify" || len(p.Names) != 0 || !reflect.DeepEqual(p.Skipped, []string{"Spooler"}) {
		t.Fatal(p, err)
	}
	view := agent.Jobs()[0]
	req.Plan = *p
	req.Review = vrStartupReview(view, *p)
	if _, err = agent.runDestination(req); err != nil {
		t.Fatal(err)
	}
	agent.wg.Wait()
	run := agent.Jobs()[0].Status.Startup
	if len(fake.calls) != 0 || run.State != rdyPass || len(run.Outcomes) != 1 || run.Outcomes[0].Status != rdyNA {
		t.Fatal(run, fake.calls)
	}
	_, v, s, now := vrCloseFixture(t)
	v.Job = req.ID
	v.ServicePlan = p
	s.Services = p.Scope
	history := *run
	history.Cutover = s.Cutover
	history.Started, history.Ended = s.Cutover.Add(time.Minute), s.Cutover.Add(2*time.Minute)
	history.Outcomes = []vrServiceOutcome{{Name: "Spooler", Status: rdyNA, At: history.Ended}}
	v.ServiceRuns = []vrStartupRun{history}
	if r := vrAssess(v, s, now); r.Pending != "" {
		t.Fatal(r)
	}
	v.ServiceRuns[0].Outcomes = nil
	if vrAssess(v, s, now).Pending == "" {
		t.Fatal("missing receipt was treated as an exclusion")
	}
	view.Status.StopReceipt.Names = []string{"Spooler"}
	if p.matches(view) == nil {
		t.Fatal("changed actual service set permitted")
	}
}
