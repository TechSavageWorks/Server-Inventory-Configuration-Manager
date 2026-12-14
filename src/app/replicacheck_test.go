package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type rckFake struct {
	mu        sync.Mutex
	plans     []rckPlanInfo
	test      *mbTest
	tc        *rcTestCheck
	startErr  error
	heartbeat []string // returned in turn; last one repeats
	beats     int
	guest     rckGuestFacts
	guestErr  error
	guestReqs []rckGuestReq
	endErrs   []error
	ends      int
	reports   int
	alerts    []rckRun
	logs      []string
	script    string
}

func (f *rckFake) Targets() []rckPlanInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]rckPlanInfo{}, f.plans...)
}
func (f *rckFake) StartTest(ctx context.Context, planID, vmID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	f.test = &mbTest{Name: "APP01-TEST", VMID: "11111111-2222-3333-4444-555555555555", Started: time.Now()}
	return nil
}
func (f *rckFake) TestOf(planID, vmID string) (*mbTest, *rcTestCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.test, f.tc, nil
}
func (f *rckFake) Heartbeat(ctx context.Context, planID, vmID string, test mbTest) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.beats
	if i >= len(f.heartbeat) {
		i = len(f.heartbeat) - 1
	}
	f.beats++
	return "Running", f.heartbeat[i], nil
}
func (f *rckFake) Guest(ctx context.Context, planID, vmID string, test mbTest, req rckGuestReq) (rckGuestFacts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.guestReqs = append(f.guestReqs, req)
	return f.guest, f.guestErr
}
func (f *rckFake) EndTest(ctx context.Context, planID, vmID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var err error
	if f.ends < len(f.endErrs) {
		err = f.endErrs[f.ends]
	}
	f.ends++
	if err == nil {
		f.test = nil
	}
	return err
}
func (f *rckFake) ReadScript(path string) (string, error) { return f.script, nil }
func (f *rckFake) WriteReport(run rckRun) (string, error) {
	f.mu.Lock()
	f.reports++
	f.mu.Unlock()
	return `C:\out\report.html`, nil
}
func (f *rckFake) Alert(run rckRun) { f.mu.Lock(); f.alerts = append(f.alerts, run); f.mu.Unlock() }
func (f *rckFake) Log(vm, text string) {
	f.mu.Lock()
	f.logs = append(f.logs, vm+": "+text)
	f.mu.Unlock()
}

func rckTestRunner(t *testing.T, f *rckFake) *rckRunner {
	t.Helper()
	r := newRCKRunner(filepath.Join(t.TempDir(), "replica-checks.json"), f)
	r.sleep = func(ctx context.Context, d time.Duration) bool { return ctx.Err() == nil }
	return r
}

func rckOnePlan(vm rckVMInfo) []rckPlanInfo {
	return []rckPlanInfo{{ID: "p1", Name: "Wave 1", VMs: []rckVMInfo{vm}}}
}

func rckFind(run rckRun, name string) *rckCheck {
	for i := range run.Checks {
		if run.Checks[i].Name == name {
			return &run.Checks[i]
		}
	}
	return nil
}

func TestReplicaCheckBootsChecksAndRemovesTheTestVM(t *testing.T) {
	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "APP01", State: mbReady, Seeded: true, Network: "Isolated", Roles: []string{rcRoleDC}}),
		heartbeat: []string{"No Contact", "OK"},
		guest: rckGuestFacts{Computer: "APP01", Stopped: []rckService{{Name: "gupdate"}, {Name: "clr_optimization_v4.0.30319_64"}},
			Requested: []rckService{{Name: "W3SVC", Asked: "W3SVC", Found: true, State: "Running"}},
			DC:        &rckDCFacts{Services: []rckService{{Name: "NTDS", State: "Running", Found: true}, {Name: "DFSR", State: "Running", Found: true}}, Sysvol: true, Netlogon: true},
			Pings:     []rckPing{{Target: "10.0.0.1", OK: true, MS: 1}},
			Script:    &rckScriptResult{Ran: true, Output: "ok"}},
		script: "Get-Service W3SVC"}
	r := rckTestRunner(t, f)
	if _, err := r.SaveSchedule(rckSchedule{PlanID: "p1", Services: []string{"W3SVC"}, Ping: []string{"10.0.0.1"}, Script: `C:\checks\app.ps1`}); err != nil {
		t.Fatal(err)
	}
	queued, _, err := r.RunNow("p1", nil)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queued %v %v", queued, err)
	}
	r.Wait()
	v := r.View()
	if len(v.Runs) != 1 {
		t.Fatalf("runs %+v", v.Runs)
	}
	run := v.Runs[0]
	if run.State != rckPassed || !run.Cleaned || run.TestVM != "APP01-TEST" || run.Report == "" {
		t.Fatalf("run %+v", run)
	}
	if f.ends != 1 || f.test != nil {
		t.Fatalf("test VM not removed: ends %d", f.ends)
	}
	if len(f.guestReqs) != 1 || !f.guestReqs[0].DC || f.guestReqs[0].Script == "" || len(f.guestReqs[0].Ping) != 1 {
		t.Fatalf("guest request %+v", f.guestReqs)
	}
	for _, name := range []string{"Start the test VM", "Windows started", "Automatic services", "Service W3SVC", "Domain controller services", "SYSVOL and NETLOGON shares", "Ping 10.0.0.1", "Check script", "Remove the test VM"} {
		if c := rckFind(run, name); c == nil || c.State != rckPass {
			t.Fatalf("check %s: %+v", name, c)
		}
	}
	if len(f.alerts) != 0 {
		t.Fatal("a passed check sent an alert")
	}
}

func TestReplicaCheckFailsWhenWindowsNeverStartsAndStillCleansUp(t *testing.T) {
	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "APP01", State: mbReady, Seeded: true}), heartbeat: []string{"No Contact"},
		endErrs: []error{errors.New("busy")}}
	r := rckTestRunner(t, f)
	clock := time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC)
	var cm sync.Mutex
	r.now = func() time.Time { cm.Lock(); defer cm.Unlock(); clock = clock.Add(time.Minute); return clock }
	if _, _, err := r.RunNow("p1", []string{"vm1"}); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	run := r.View().Runs[0]
	if run.State != rckFailed {
		t.Fatalf("state %s", run.State)
	}
	if c := rckFind(run, "Windows started"); c == nil || c.State != rckFail || !strings.Contains(c.Found, "No Contact") {
		t.Fatalf("boot check %+v", c)
	}
	if c := rckFind(run, "Remove the test VM"); c == nil || c.State != rckPass || f.ends != 2 {
		t.Fatalf("cleanup %+v ends %d", c, f.ends)
	}
	if len(f.guestReqs) != 0 {
		t.Fatal("read the guest though Windows never started")
	}
	if len(f.alerts) != 1 || f.alerts[0].State != rckFailed {
		t.Fatalf("alerts %+v", f.alerts)
	}
}

func TestReplicaCheckWithoutAGuestAccountAsksForReviewAndSkipsPingsWithoutANetwork(t *testing.T) {
	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "APP01", State: mbReady, Seeded: true}), heartbeat: []string{"OK"}, guestErr: errRckNoAccount}
	r := rckTestRunner(t, f)
	r.SaveSchedule(rckSchedule{PlanID: "p1", Ping: []string{"10.0.0.1"}})
	r.RunNow("p1", nil)
	r.Wait()
	run := r.View().Runs[0]
	if run.State != rckWarning {
		t.Fatalf("state %s", run.State)
	}
	if c := rckFind(run, "Inside Windows"); c == nil || c.State != rckSkip {
		t.Fatalf("guest %+v", c)
	}
	if c := rckFind(run, "Ping"); c == nil || c.State != rckSkip {
		t.Fatalf("ping %+v", c)
	}
	if f.guestReqs[0].Ping != nil {
		t.Fatal("pings sent to a VM with no network")
	}
	if len(f.alerts) != 1 {
		t.Fatal("no alert for a review")
	}
}

func TestReplicaCheckUsesTheTestVMsSQLServerCheck(t *testing.T) {
	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "SQL01", State: mbReady, Seeded: true, Roles: []string{rcRoleSQL}}), heartbeat: []string{"OK"}}
	r := rckTestRunner(t, f)
	start := f.StartTest
	_ = start
	go func() {
		for {
			f.mu.Lock()
			if f.test != nil {
				f.tc = &rcTestCheck{TestVM: f.test.Name, State: rcFailed, Message: "master is RECOVERY_PENDING", Started: time.Now()}
				f.mu.Unlock()
				return
			}
			f.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	r.RunNow("p1", nil)
	r.Wait()
	run := r.View().Runs[0]
	if c := rckFind(run, "SQL Server"); c == nil || c.State != rckFail || !strings.Contains(c.Found, "RECOVERY_PENDING") {
		t.Fatalf("sql %+v", c)
	}
	if run.State != rckFailed || !run.Cleaned {
		t.Fatalf("run %+v", run)
	}
}

func TestReplicaCheckLeavesOutVMsThatCannotBeTested(t *testing.T) {
	cases := map[string]rckVMInfo{
		"already has a test VM":      {Name: "A", State: mbTesting, Seeded: true},
		"is cut over":                {Name: "B", State: mbDone, Seeded: true},
		"is scheduled to cut over":   {Name: "C", State: mbReady, Seeded: true, Scheduled: true},
		"has no whole copy yet":      {Name: "D", State: mbWaiting},
		"its last round must finish": {Name: "E", State: mbCopying, Seeded: true},
	}
	for want, vm := range cases {
		if why := rckEligibleWhy(vm); !strings.Contains(why, want) {
			t.Fatalf("%s: %q", want, why)
		}
	}
	if rckEligibleWhy(rckVMInfo{Name: "F", State: mbReady, Seeded: true}) != "" {
		t.Fatal("a VM in sync was refused")
	}
	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "A", State: mbTesting, Seeded: true}), heartbeat: []string{"OK"}}
	r := rckTestRunner(t, f)
	if _, _, err := r.RunNow("p1", []string{"vm1"}); err == nil || !strings.Contains(err.Error(), "already has a test VM") {
		t.Fatalf("err %v", err)
	}
}

func TestReplicaCheckScheduleNextTimeAndMissedRuns(t *testing.T) {
	loc := time.Local
	after := time.Date(2026, 12, 9, 3, 0, 0, 0, loc) // a Wednesday
	s := rckSchedule{Enabled: true, At: "02:00", Days: []int{6}}
	next := rckNextDue(s, after).In(loc)
	if next.Weekday() != time.Saturday || next.Hour() != 2 || next.Day() != 12 {
		t.Fatalf("next %v", next)
	}
	s.Days = nil
	if got := rckNextDue(s, after).In(loc); got.Day() != 10 || got.Hour() != 2 {
		t.Fatalf("daily %v", got)
	}
	if !rckNextDue(rckSchedule{At: "02:00"}, after).IsZero() {
		t.Fatal("a turned-off schedule has a next time")
	}
	bad := []rckSchedule{{At: "25:00"}, {At: "02:00", BootMinutes: 2}, {At: "02:00", Script: "check.ps1"}, {At: "02:00", Script: `C:\x\check.bat`}, {At: "02:00", Ping: []string{"a b"}}}
	for _, b := range bad {
		if err := rckCheckSchedule(&b); err == nil {
			t.Fatalf("accepted %+v", b)
		}
	}

	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "APP01", State: mbReady, Seeded: true}), heartbeat: []string{"OK"}}
	r := rckTestRunner(t, f)
	clock := after
	r.now = func() time.Time { return clock }
	r.SaveSchedule(rckSchedule{PlanID: "p1", Enabled: true, At: "02:00"})
	clock = clock.Add(30 * time.Hour) // the application was closed: missed by 7 hours
	r.Tick()
	r.Wait()
	if len(r.View().Runs) != 0 || !strings.Contains(strings.Join(f.logs, "\n"), "while the application was closed") {
		t.Fatalf("missed run %+v %v", r.View().Runs, f.logs)
	}
	clock = time.Date(2026, 12, 11, 2, 1, 0, 0, loc)
	r.Tick()
	r.Wait()
	if runs := r.View().Runs; len(runs) != 1 || runs[0].Trigger != "schedule" || runs[0].State != rckPassed {
		t.Fatalf("scheduled run %+v", runs)
	}
}

func TestReplicaChecksInterruptedByARestartRemoveTheirTestVM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "replica-checks.json")
	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "APP01", State: mbTesting, Seeded: true}), test: &mbTest{Name: "APP01-TEST"}}
	r := newRCKRunner(path, f)
	r.data.Runs = []rckRun{{ID: "x", PlanID: "p1", VMID: "vm1", VM: "APP01", TestVM: "APP01-TEST", State: rckRunning, Started: time.Now()}}
	r.mu.Lock()
	r.saveLocked()
	r.mu.Unlock()
	r2 := newRCKRunner(path, f)
	if err := r2.Open(); err != nil {
		t.Fatal(err)
	}
	r2.CleanUpInterrupted(context.Background())
	run, _ := r2.Run("x")
	if run.State != rckStopped || !run.Cleaned || f.ends != 1 {
		t.Fatalf("run %+v ends %d", run, f.ends)
	}
	// A test VM of another name (the operator's own test) is left alone.
	f.test = &mbTest{Name: "APP01-TEST"}
	r3 := newRCKRunner(path, f)
	r3.data.Runs = []rckRun{{ID: "y", PlanID: "p1", VMID: "vm1", VM: "APP01", TestVM: "OTHER-TEST", State: rckRunning}}
	r3.mu.Lock()
	r3.saveLocked()
	r3.mu.Unlock()
	r4 := newRCKRunner(path, f)
	r4.Open()
	r4.CleanUpInterrupted(context.Background())
	if f.ends != 1 {
		t.Fatal("removed a test VM the check did not make")
	}
}

func TestReplicaCheckJudgesServicesAndScripts(t *testing.T) {
	req := rckGuestReq{Services: []string{"Spooler", "Nope"}, DC: true, Script: "x"}
	facts := rckGuestFacts{Stopped: []rckService{{Name: "BadSvc", Display: "Line of business"}, {Name: "edgeupdate"}},
		Requested: []rckService{{Name: "Spooler", Asked: "Spooler", Found: true, State: "Stopped", StartMode: "Auto"}, {Asked: "Nope"}},
		DC:        &rckDCFacts{Services: []rckService{{Name: "Netlogon", State: "Stopped", Found: true}, {Name: "DFSR", State: "Stopped", Found: true}}, Sysvol: false, Netlogon: true},
		Script:    &rckScriptResult{Ran: true, Warn: "WARN disk 91% full"}}
	checks := rckJudgeGuest(req, facts)
	want := map[string]string{"Automatic services": rckWarn, "Service Spooler": rckFail, "Service Nope": rckFail, "Domain controller services": rckFail, "SYSVOL and NETLOGON shares": rckWarn, "Check script": rckWarn}
	run := rckRun{Checks: checks}
	for name, state := range want {
		if c := rckFind(run, name); c == nil || c.State != state {
			t.Fatalf("%s: %+v", name, c)
		}
	}
	if c := rckFind(run, "Automatic services"); strings.Contains(c.Found, "edgeupdate") || !strings.Contains(c.Found, "Line of business") {
		t.Fatalf("services %+v", c)
	}
}

func TestReplicaCheckReportIsAWebPageWordAndPDF(t *testing.T) {
	dir := t.TempDir()
	run := rckRun{ID: "r", VM: "APP01 <b>", Plan: "Wave 1", TestVM: "APP01-TEST", State: rckWarning, Trigger: "manual", Started: time.Now().Add(-10 * time.Minute), Finished: time.Now(), Cleaned: true, BootSecs: 95,
		Message: "check these", Checks: []rckCheck{{Name: "Windows started", State: rckPass, Expected: "x", Found: "y"}, {Name: "Ping", State: rckSkip}}}
	page, err := rckWriteReport(dir, run, "3.5.41")
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".html", ".docx", ".pdf"} {
		if _, err := os.Stat(strings.TrimSuffix(page, ".html") + ext); err != nil {
			t.Fatalf("%s: %v", ext, err)
		}
	}
	raw, _ := os.ReadFile(page)
	if strings.Contains(string(raw), "APP01 <b>") {
		t.Fatal("name not escaped")
	}
	again, err := rckWriteReport(dir, run, "3.5.41")
	if err != nil || again == page {
		t.Fatalf("second report %s %v", again, err)
	}
}

// A test VM the operator started is never taken over, and the running
// check is saved with its test VM so a restart can remove it.
func TestReplicaCheckLeavesAnotherTestAloneAndSavesItsOwnWhileRunning(t *testing.T) {
	f := &rckFake{plans: rckOnePlan(rckVMInfo{ID: "vm1", Name: "APP01", State: mbReady, Seeded: true}), test: &mbTest{Name: "APP01-TEST"}}
	r := rckTestRunner(t, f)
	if _, _, err := r.RunNow("p1", nil); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	run := r.View().Runs[0]
	if f.ends != 0 || f.test == nil || run.TestVM != "" {
		t.Fatalf("an operator's test was ended: ends %d run %+v", f.ends, run)
	}
	if c := rckFind(run, "Start the test VM"); c == nil || c.State != rckSkip {
		t.Fatalf("start check %+v", c)
	}

	path := filepath.Join(t.TempDir(), "replica-checks.json")
	f2 := &rckFake{}
	r2 := newRCKRunner(path, f2)
	r2.mu.Lock()
	r2.active = &rckRun{ID: "z", PlanID: "p1", VMID: "vm1", VM: "APP01", TestVM: "APP01-TEST", State: rckRunning, Started: time.Now()}
	r2.saveLocked()
	r2.mu.Unlock()
	f2.test = &mbTest{Name: "APP01-TEST"}
	r3 := newRCKRunner(path, f2)
	if err := r3.Open(); err != nil {
		t.Fatal(err)
	}
	r3.CleanUpInterrupted(context.Background())
	if got, _ := r3.Run("z"); got.State != rckStopped || !got.Cleaned || f2.ends != 1 {
		t.Fatalf("running check not found after a restart: %+v ends %d", got, f2.ends)
	}
}
