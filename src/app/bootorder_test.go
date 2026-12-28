package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type boFakeOps struct {
	plan     *mbPlanView
	cutovers [][]string
	tests    []string
	testErr  error
	fixups   map[string]*guestFixStatus
	roles    map[string]*rcStatus
}

func (f *boFakeOps) Plan(id string) *mbPlanView {
	if f.plan == nil || f.plan.ID != id {
		return nil
	}
	copied := *f.plan
	copied.VMs = append([]mbVMView(nil), f.plan.VMs...)
	return &copied
}

func (f *boFakeOps) vm(id string) *mbVMView {
	for i := range f.plan.VMs {
		if f.plan.VMs[i].ID == id {
			return &f.plan.VMs[i]
		}
	}
	return nil
}

func (f *boFakeOps) StartCutover(planID string, ids []string) error {
	f.cutovers = append(f.cutovers, ids)
	for _, id := range ids {
		f.vm(id).CutoverAt = time.Now()
	}
	return nil
}

func (f *boFakeOps) StartTest(planID, vmID string) error {
	f.tests = append(f.tests, vmID)
	if f.testErr != nil {
		return f.testErr
	}
	v := f.vm(vmID)
	v.State, v.Test = mbTesting, &mbTest{Name: v.Name + "-TEST"}
	return nil
}

func (f *boFakeOps) Fixup(name string) *guestFixStatus { return f.fixups[name] }
func (f *boFakeOps) RoleCheck(name string) *rcStatus   { return f.roles[name] }

func (f *boFakeOps) cutOver(id string) {
	v := f.vm(id)
	v.State, v.HyperVID, v.CutoverAt = mbDone, "hv-"+id, time.Time{}
}

func boTestPlan() *mbPlanView {
	vm := func(id, name string, wave int, roles ...string) mbVMView {
		return mbVMView{mbVM: mbVM{ID: id, Name: name, Wave: wave, State: mbReady, Seeded: true}, Roles: roles}
	}
	return &mbPlanView{ID: "p1", Name: "Acme move", Settings: mbSettings{StartVMs: true, FixUp: true}, VMs: []mbVMView{
		vm("web", "WEB01", 2),
		vm("app", "APP01", 1),
		vm("sql", "SQL01", 1, "sql"),
		vm("dc", "DC01", 3, "dc"),
		vm("misc", "FILE01", 0),
	}}
}

func TestBootOrderSuggestsDomainControllersThenSQLThenWaves(t *testing.T) {
	order := boSuggestFromView(boTestPlan())
	names := []string{}
	for _, g := range order.Groups {
		names = append(names, g.Name+"="+strings.Join(g.VMs, ","))
	}
	got := strings.Join(names, " ")
	want := "Domain controllers=dc SQL Server=sql Wave 1=app Wave 2=web Everything else=misc"
	if got != want {
		t.Fatalf("suggested %q, want %q", got, want)
	}
	if order.Groups[0].DelayMinutes != 1 || boWaitOf(order.Groups[0]) != boWaitChecks || boWaitOf(order.Groups[2]) != boWaitFixedUp {
		t.Fatalf("suggested waits %+v", order.Groups)
	}
}

func TestBootOrderCheckRefusesAVMInTwoGroupsAndDropsUnknownVMs(t *testing.T) {
	view := boTestPlan()
	plan := &mbPlan{ID: view.ID}
	for i := range view.VMs {
		vm := view.VMs[i].mbVM
		plan.VMs = append(plan.VMs, &vm)
	}
	order := &boOrder{Groups: []boGroup{{Name: "A", VMs: []string{"dc", "gone"}}, {Name: "B", VMs: []string{"dc"}}}}
	if err := boCheck(order, plan); err == nil || !strings.Contains(err.Error(), "DC01 is in A and B") {
		t.Fatalf("a VM in two groups: %v", err)
	}
	order = &boOrder{Groups: []boGroup{{Name: " ", VMs: []string{"dc", "gone"}}, {Name: "Empty", VMs: []string{"gone"}}}}
	if err := boCheck(order, plan); err != nil {
		t.Fatal(err)
	}
	if len(order.Groups) != 1 || order.Groups[0].Name != "Group 1" || len(order.Groups[0].VMs) != 1 {
		t.Fatalf("kept %+v", order.Groups)
	}
	if err := boCheck(&boOrder{Groups: []boGroup{{Name: "A", VMs: []string{"dc"}, DelayMinutes: 500}}}, plan); err == nil {
		t.Fatal("a delay of 500 minutes was accepted")
	}
	if err := boCheck(&boOrder{Groups: []boGroup{{Name: "A", VMs: []string{"dc"}, Wait: "whenever"}}}, plan); err == nil {
		t.Fatal("an unknown wait was accepted")
	}
}

func TestBootOrderCutsOverGroupByGroupWaitingForChecks(t *testing.T) {
	ops := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	ops.plan.Settings.BootOrder = boSuggestFromView(ops.plan)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	run, err := boNewRun(*ops.plan, boModeCutover, "ACME\\tech", now)
	if err != nil {
		t.Fatal(err)
	}
	boStep(run, ops, now)
	if len(ops.cutovers) != 1 || strings.Join(ops.cutovers[0], ",") != "dc" {
		t.Fatalf("first group asked %v", ops.cutovers)
	}
	// Cutting over, then cut over but still fixing up: the next group waits.
	ops.vm("dc").State = mbCutting
	boStep(run, ops, now.Add(time.Minute))
	ops.cutOver("dc")
	ops.fixups["DC01"] = &guestFixStatus{State: guestFixRunning}
	boStep(run, ops, now.Add(2*time.Minute))
	if run.Group != 0 || run.Groups[0].VMs[0].Why != "fixing up" {
		t.Fatalf("group %d, %q", run.Group, run.Groups[0].VMs[0].Why)
	}
	// Fixed up, but a domain controller waits for its role checks too.
	ops.fixups["DC01"].State = guestFixDone
	boStep(run, ops, now.Add(3*time.Minute))
	if run.Groups[0].State != boWaiting || !strings.Contains(run.Message, "role checks") {
		t.Fatalf("after the fix-up: %s %q", run.Groups[0].State, run.Message)
	}
	ops.roles["DC01"] = &rcStatus{State: rcPassed}
	boStep(run, ops, now.Add(4*time.Minute))
	if run.Groups[0].State != boDelay || len(ops.cutovers) != 1 {
		t.Fatalf("the delay was skipped: %s %v", run.Groups[0].State, ops.cutovers)
	}
	boStep(run, ops, now.Add(4*time.Minute+30*time.Second))
	if len(ops.cutovers) != 1 {
		t.Fatal("the next group started during the delay")
	}
	boStep(run, ops, now.Add(5*time.Minute+time.Second))
	if run.Group != 1 || len(ops.cutovers) != 2 || ops.cutovers[1][0] != "sql" {
		t.Fatalf("SQL Server did not start after the delay: group %d %v", run.Group, ops.cutovers)
	}
	// SQL Server's checks fail: the run holds and says why.
	ops.cutOver("sql")
	ops.fixups["SQL01"] = &guestFixStatus{State: guestFixDone}
	ops.roles["SQL01"] = &rcStatus{State: rcFailed, Message: "SQL Server did not start. It said error 3456."}
	boStep(run, ops, now.Add(10*time.Minute))
	if run.State != boHold || !strings.Contains(run.Message, "SQL01 role checks failed: SQL Server did not start.") {
		t.Fatalf("hold: %s %q", run.State, run.Message)
	}
	// Retry keeps a VM already cut over and does not ask for it again.
	if err := boRetry(run); err != nil {
		t.Fatal(err)
	}
	ops.roles["SQL01"].State = rcPassed
	boStep(run, ops, now.Add(11*time.Minute))
	// SQL01 is not asked again; with no delay the next group starts at once.
	if len(ops.cutovers) != 3 || ops.cutovers[2][0] != "app" || run.Groups[1].State != boDone {
		t.Fatalf("after retry: %v %s %q", ops.cutovers, run.Groups[1].State, run.Message)
	}
	// The app group (wait fixed up) is ready once fixed up, without role checks.
	boStep(run, ops, now.Add(12*time.Minute))
	ops.cutOver("app")
	ops.fixups["APP01"] = &guestFixStatus{State: guestFixWarning}
	boStep(run, ops, now.Add(13*time.Minute))
	if run.Group != 3 {
		t.Fatalf("Wave 1 did not finish: group %d %q", run.Group, run.Message)
	}
	// Wave 2 times out; Continue moves on and the run finishes.
	boStep(run, ops, now.Add(13*time.Minute+time.Hour+time.Second))
	if run.State != boHold || !strings.Contains(run.Message, "longer than its time limit (1 hour)") {
		t.Fatalf("timeout: %s %q", run.State, run.Message)
	}
	if err := boContinue(run, now.Add(75*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if run.Groups[3].VMs[0].State != boSkipped {
		t.Fatalf("Continue left %s", run.Groups[3].VMs[0].State)
	}
	boStep(run, ops, now.Add(76*time.Minute))
	ops.cutOver("misc")
	ops.fixups["FILE01"] = &guestFixStatus{State: guestFixDone}
	boStep(run, ops, now.Add(77*time.Minute))
	if run.State != boDone || run.Message != "Every group cut over in order." {
		t.Fatalf("end: %s %q", run.State, run.Message)
	}
}

func TestBootOrderRefusesAVMThatCannotCutOverAndARolledBackVM(t *testing.T) {
	ops := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	ops.vm("dc").Seeded, ops.vm("dc").State = false, mbWaiting
	ops.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "DCs", VMs: []string{"dc"}}}}
	now := time.Now()
	run, err := boNewRun(*ops.plan, boModeCutover, "", now)
	if err != nil {
		t.Fatal(err)
	}
	boStep(run, ops, now)
	if run.State != boHold || len(ops.cutovers) != 0 || !strings.Contains(run.Message, "cannot cut over") {
		t.Fatalf("a VM with no copy: %s %q %v", run.State, run.Message, ops.cutovers)
	}
	v := &mbVMView{mbVM: mbVM{Name: "X", State: mbDone, RolledBack: &mbRollback{}}}
	if state, why := boJudge(boModeCutover, boWaitStarted, v, mbSettings{}, nil, nil); state != boFailed || why != "was rolled back" {
		t.Fatalf("rolled back: %s %q", state, why)
	}
	// Migrated again, the earlier roll back is history (rule 583).
	v.RolledBack.Again = now
	if _, why := boJudge(boModeCutover, boWaitStarted, v, mbSettings{}, nil, nil); why == "was rolled back" {
		t.Fatalf("migrated again: %q", why)
	}
	// Without a fix-up the fixed-up wait is met once the VM is made.
	v = &mbVMView{mbVM: mbVM{Name: "X", State: mbDone}}
	if state, _ := boJudge(boModeCutover, boWaitFixedUp, v, mbSettings{StartVMs: true}, nil, nil); state != boReady {
		t.Fatalf("no fix-up: %s", state)
	}
}

func TestBootOrderTestsInOrderAndWaitsForTheChecksOnTheTestVM(t *testing.T) {
	ops := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	ops.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "SQL", VMs: []string{"sql"}}, {Name: "Apps", VMs: []string{"app", "web"}, Wait: boWaitStarted}}}
	now := time.Now()
	run, err := boNewRun(*ops.plan, boModeTest, "", now)
	if err != nil {
		t.Fatal(err)
	}
	boStep(run, ops, now)
	if strings.Join(ops.tests, ",") != "sql" || run.Groups[0].VMs[0].Why != "waiting for the checks on its test VM" {
		t.Fatalf("tests %v, %q", ops.tests, run.Groups[0].VMs[0].Why)
	}
	ops.vm("sql").TestCheck = &rcTestCheck{State: rcPassed}
	boStep(run, ops, now.Add(time.Minute))
	boStep(run, ops, now.Add(time.Minute))
	if strings.Join(ops.tests, ",") != "sql,app,web" || run.State != boDone {
		t.Fatalf("tests %v, state %s %q", ops.tests, run.State, run.Message)
	}
	if got := strings.Join(boEndOrder(run), ","); got != "app,web,sql" {
		t.Fatalf("end order %s", got)
	}
	// A test VM that does not start holds the run.
	ops2 := &boFakeOps{plan: boTestPlan(), testErr: errors.New("No room on the node. Make room first.")}
	ops2.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "Apps", VMs: []string{"app"}}}}
	run2, _ := boNewRun(*ops2.plan, boModeTest, "", now)
	boStep(run2, ops2, now)
	if run2.State != boHold || !strings.Contains(run2.Message, "No room on the node.") {
		t.Fatalf("test error: %s %q", run2.State, run2.Message)
	}
}

func TestBootOrderRunsSurviveARestartOnHold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boot-order-runs.json")
	store := newBoStore(path)
	run := &boRun{PlanID: "p1", PlanName: "Acme", Mode: boModeCutover, State: boRunning, Groups: []boRunGroup{{Name: "A", State: boWaiting, VMs: []boRunVM{{ID: "dc", Name: "DC01"}}}}}
	if err := store.Start(run); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(&boRun{PlanID: "p1", State: boRunning}); err == nil {
		t.Fatal("a second run of one plan started")
	}
	again := newBoStore(path)
	runs := again.List()
	if len(runs) != 1 || runs[0].State != boHold || !strings.Contains(runs[0].Message, "application stopped") {
		t.Fatalf("after a restart: %+v", runs)
	}
	if err := again.Change("p1", func(r *boRun) error { return boStop(r, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	if again.Running("p1") {
		t.Fatal("a stopped run still counts as running")
	}
}

func TestBootOrderNeedsGroupsAndSomethingLeftToCutOver(t *testing.T) {
	plan := boTestPlan()
	if _, err := boNewRun(*plan, boModeCutover, "", time.Now()); err == nil {
		t.Fatal("a plan without a boot order ran")
	}
	plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "A", VMs: []string{"dc"}}}}
	plan.VMs[3].State = mbDone
	if _, err := boNewRun(*plan, boModeCutover, "", time.Now()); err == nil || !strings.Contains(err.Error(), "already cut over") {
		t.Fatalf("all done: %v", err)
	}
	if _, err := boNewRun(*plan, "whenever", "", time.Now()); err == nil {
		t.Fatal("an unknown mode ran")
	}
}

type boHookOps struct {
	*boFakeOps
	onTest func(vmID string)
}

func (f *boHookOps) StartTest(planID, vmID string) error {
	if f.onTest != nil {
		f.onTest(vmID)
	}
	return f.boFakeOps.StartTest(planID, vmID)
}

func TestBootOrderRetryJudgesTheTestVMAlreadyThere(t *testing.T) {
	ops := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	ops.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "SQL", VMs: []string{"sql"}}, {Name: "Apps", VMs: []string{"app"}, Wait: boWaitStarted}}}
	now := time.Now()
	run, _ := boNewRun(*ops.plan, boModeTest, "", now)
	boStep(run, ops, now)
	ops.vm("sql").TestCheck = &rcTestCheck{State: rcFailed}
	boStep(run, ops, now.Add(time.Minute))
	if run.State != boHold {
		t.Fatalf("failed checks: %s %q", run.State, run.Message)
	}
	if err := boRetry(run); err != nil {
		t.Fatal(err)
	}
	ops.vm("sql").TestCheck = &rcTestCheck{State: rcPassed}
	boStep(run, ops, now.Add(2*time.Minute))
	boStep(run, ops, now.Add(2*time.Minute))
	if strings.Join(ops.tests, ",") != "sql,app" || run.State != boDone {
		t.Fatalf("tests %v, state %s %q", ops.tests, run.State, run.Message)
	}
}

func TestBootOrderStopDuringATestStartsNothingMore(t *testing.T) {
	store := newBoStore(filepath.Join(t.TempDir(), "runs.json"))
	base := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	base.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "One", VMs: []string{"app", "web"}, Wait: boWaitStarted}, {Name: "Two", VMs: []string{"misc"}, Wait: boWaitStarted}}}
	ops := &boHookOps{boFakeOps: base}
	ops.onTest = func(id string) {
		if id == "app" {
			if err := store.Change("p1", func(r *boRun) error { return boStop(r, time.Now()) }); err != nil {
				t.Fatal(err)
			}
		}
	}
	run, _ := boNewRun(*base.plan, boModeTest, "", time.Now())
	if err := store.Start(run); err != nil {
		t.Fatal(err)
	}
	store.Tick(ops, time.Now)
	store.Tick(ops, time.Now)
	if strings.Join(base.tests, ",") != "app" {
		t.Fatalf("tests after Stop: %v", base.tests)
	}
	if runs := store.List(); len(runs) == 1 && strings.Join(boEndOrder(&runs[0]), ",") != "app" {
		t.Fatalf("end order after Stop: %v", boEndOrder(&runs[0]))
	}
	if runs := store.List(); len(runs) != 1 || runs[0].State != boStopped {
		t.Fatalf("runs %+v", runs)
	}
}

func TestBootOrderOneSlowPlanDoesNotHoldAnother(t *testing.T) {
	store := newBoStore(filepath.Join(t.TempDir(), "runs.json"))
	release := make(chan struct{})
	slow := &boFakeOps{plan: boTestPlan()}
	slow.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "One", VMs: []string{"app"}, Wait: boWaitStarted}}}
	fast := &boFakeOps{plan: boTestPlan()}
	fast.plan.ID = "p2"
	fast.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "One", VMs: []string{"web"}, Wait: boWaitStarted}}}
	ops := &boTwoPlans{slow: slow, fast: fast, release: release}
	r1, _ := boNewRun(*slow.plan, boModeTest, "", time.Now())
	r2, _ := boNewRun(*fast.plan, boModeTest, "", time.Now())
	_ = store.Start(r1)
	_ = store.Start(r2)
	wg := store.dispatch(ops, time.Now)
	deadline := time.Now().Add(5 * time.Second)
	for {
		done := false
		for _, r := range store.List() {
			if r.PlanID == "p2" && r.State == boDone {
				done = true
			}
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			wg.Wait()
			t.Fatal("the fast plan waited for the slow one")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	wg.Wait()
}

type boTwoPlans struct {
	slow, fast *boFakeOps
	release    chan struct{}
}

func (o *boTwoPlans) of(id string) *boFakeOps {
	if id == "p2" {
		return o.fast
	}
	return o.slow
}
func (o *boTwoPlans) Plan(id string) *mbPlanView { return o.of(id).Plan(id) }
func (o *boTwoPlans) StartCutover(p string, ids []string) error {
	return o.of(p).StartCutover(p, ids)
}
func (o *boTwoPlans) StartTest(p, id string) error {
	if p == "p1" {
		<-o.release
	}
	return o.of(p).StartTest(p, id)
}
func (o *boTwoPlans) Fixup(string) *guestFixStatus { return nil }
func (o *boTwoPlans) RoleCheck(string) *rcStatus   { return nil }

func TestBootOrderWaitsForChecksOfTheCurrentTestVMAndRefusesAVMLeftOff(t *testing.T) {
	now := time.Now()
	v := &mbVMView{mbVM: mbVM{ID: "sql", Name: "SQL01", State: mbTesting, Test: &mbTest{Started: now}, TestCheck: &rcTestCheck{State: rcPassed, Started: now.Add(-time.Hour)}}, Roles: []string{"sql"}}
	if state, _ := boJudge(boModeTest, boWaitChecks, v, mbSettings{}, nil, nil); state != boWaiting {
		t.Fatalf("an old test's result counted: %s", state)
	}
	v.TestCheck.Started = now.Add(time.Minute)
	if state, _ := boJudge(boModeTest, boWaitChecks, v, mbSettings{}, nil, nil); state != boReady {
		t.Fatalf("this test's result: %s", state)
	}
	off := &mbVMView{mbVM: mbVM{ID: "app", Name: "APP01", State: mbDone}}
	if state, why := boJudge(boModeCutover, boWaitStarted, off, mbSettings{StartVMs: false}, nil, nil); state != boFailed || !strings.Contains(why, "not to start") {
		t.Fatalf("a VM left off: %s %q", state, why)
	}
}

func TestBootOrderIgnoresChecksOfAnEarlierNewVM(t *testing.T) {
	now := time.Now()
	v := &mbVMView{mbVM: mbVM{ID: "sql", Name: "SQL01", State: mbDone, HyperVID: "new-id", CutOver: now}, Roles: []string{"sql"}}
	s := mbSettings{StartVMs: true, FixUp: true}
	fix := &guestFixStatus{HyperVID: "new-id", State: guestFixDone}
	old := &rcStatus{HyperVID: "old-id", State: rcPassed, Started: now.Add(time.Minute)}
	if state, _ := boJudge(boModeCutover, boWaitChecks, v, s, fix, old); state != boWaiting {
		t.Fatalf("checks of an earlier VM counted: %s", state)
	}
	early := &rcStatus{State: rcPassed, Started: now.Add(-time.Hour)}
	if state, _ := boJudge(boModeCutover, boWaitChecks, v, s, fix, early); state != boWaiting {
		t.Fatalf("checks from before the cutover counted: %s", state)
	}
	if state, _ := boJudge(boModeCutover, boWaitChecks, v, s, &guestFixStatus{HyperVID: "old-id", State: guestFixDone}, nil); state != boWaiting {
		t.Fatalf("a fix-up of an earlier VM counted: %s", state)
	}
	cur := &rcStatus{HyperVID: "NEW-ID", State: rcPassed, Started: now.Add(time.Minute)}
	if state, _ := boJudge(boModeCutover, boWaitChecks, v, s, fix, cur); state != boReady {
		t.Fatalf("this VM's checks: %s", state)
	}
}

func TestBootOrderTimesTheDelayFromWhenTheAsksReturned(t *testing.T) {
	ops := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	ops.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "Apps", VMs: []string{"app"}, Wait: boWaitStarted, DelayMinutes: 5}, {Name: "Web", VMs: []string{"web"}, Wait: boWaitStarted}}}
	now := time.Now()
	run, err := boNewRun(*ops.plan, boModeTest, "", now)
	if err != nil {
		t.Fatal(err)
	}
	// Making the test VM took 20 minutes, longer than the delay.
	later := now.Add(20 * time.Minute)
	run.clock = func() time.Time { return later }
	boStep(run, ops, now)
	if g := run.Groups[0]; g.State != boDelay || !g.ReadyAt.Equal(later.UTC()) {
		t.Fatalf("group 1: %s ready %v, want %v", g.State, g.ReadyAt, later.UTC())
	}
	boStep(run, ops, later.Add(time.Minute))
	if strings.Join(ops.tests, ",") != "app" {
		t.Fatalf("the next group started before its delay: %v", ops.tests)
	}
	boStep(run, ops, later.Add(5*time.Minute+time.Second))
	if strings.Join(ops.tests, ",") != "app,web" {
		t.Fatalf("after the delay: %v", ops.tests)
	}
}

func TestBootOrderEndingTestVMsHoldsThePlanForThatRun(t *testing.T) {
	store := newBoStore(filepath.Join(t.TempDir(), "runs.json"))
	ops := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	ops.plan.Settings.BootOrder = &boOrder{Groups: []boGroup{{Name: "Apps", VMs: []string{"app"}, Wait: boWaitStarted}}}
	now := time.Now()
	run, _ := boNewRun(*ops.plan, boModeTest, "", now)
	boStep(run, ops, now)
	if err := store.Start(run); err != nil {
		t.Fatal(err)
	}
	if run.State != boDone {
		t.Fatalf("run %s", run.State)
	}
	store.busy[ops.plan.ID] = true
	if _, _, err := store.BeginEnding(ops.plan.ID); err == nil || !strings.Contains(err.Error(), "still finishing") {
		t.Fatalf("ending started while a step was still running: %v", err)
	}
	delete(store.busy, ops.plan.ID)
	got, ids, err := store.BeginEnding(ops.plan.ID)
	if err != nil || got != run || strings.Join(ids, ",") != "app" {
		t.Fatalf("begin: %v %v", ids, err)
	}
	if _, _, err := store.BeginEnding(ops.plan.ID); err == nil {
		t.Fatal("a second End was accepted")
	}
	next, _ := boNewRun(*ops.plan, boModeTest, "", now)
	if err := store.Start(next); err == nil || !strings.Contains(err.Error(), "still being ended") {
		t.Fatalf("a new run started while the test VMs were ended: %v", err)
	}
	store.EndEnding(ops.plan.ID, run, "Every test VM of this run was ended.")
	if err := store.Start(next); err != nil {
		t.Fatal(err)
	}
	// A late result never lands on the newer run.
	store.EndEnding(ops.plan.ID, run, "late")
	if next.Message == "late" {
		t.Fatal("the result of ending landed on a newer run")
	}
}

func TestBootOrderRefusesAVMWithAScheduledCutover(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	ops := &boFakeOps{plan: boTestPlan(), fixups: map[string]*guestFixStatus{}, roles: map[string]*rcStatus{}}
	ops.plan.Settings.BootOrder = boSuggestFromView(ops.plan)
	ops.plan.VMs[1].CutoverAt = now.Add(time.Hour)
	if _, err := boNewRun(*ops.plan, boModeCutover, "", now); err == nil || !strings.Contains(err.Error(), ops.plan.VMs[1].Name) || !strings.Contains(err.Error(), "Clear the schedule") {
		t.Fatalf("a scheduled cutover must stop the run: %v", err)
	}
	if _, err := boNewRun(*ops.plan, boModeTest, "", now); err != nil {
		t.Fatalf("a test run is not affected by a cutover schedule: %v", err)
	}
	ops.plan.VMs[1].CutoverAt = time.Time{}
	if _, err := boNewRun(*ops.plan, boModeCutover, "", now); err != nil {
		t.Fatalf("with the schedule cleared the run starts: %v", err)
	}
}
