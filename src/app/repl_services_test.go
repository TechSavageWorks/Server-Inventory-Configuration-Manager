package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// No test talks to the machine's actual service manager.
type replPickerFake struct {
	*replFakePlatform
	rows     []replServiceInfo
	startErr error
}

func (p *replPickerFake) CutoverServices() ([]replServiceInfo, error) {
	return append([]replServiceInfo(nil), p.rows...), nil
}

func (p *replPickerFake) StartServices(names []string, log func(string)) error {
	if p.startErr != nil {
		return p.startErr
	}
	var reverse []string
	for i := len(names) - 1; i >= 0; i-- {
		reverse = append(reverse, names[i])
	}
	return p.replFakePlatform.StartServices(reverse, log)
}

func replPickerExample(p *replFakePlatform) *replPickerFake {
	return &replPickerFake{replFakePlatform: p, rows: []replServiceInfo{
		{Name: "MSSQL$REPORTS", Display: "SQL Server (REPORTS)", State: "Running", Dependents: []string{"SQLAgent$REPORTS", "Writer"}},
		{Name: "SQLAgent$REPORTS", State: "Running", Dependents: []string{"Writer"}},
		{Name: "Writer", State: "Running"},
		{Name: "Spooler", State: "Stopped"},
		{Name: "SIMMReplicationAgent", State: "Running"},
	}}
}

func TestCutoverServicesPairedReadOnly(t *testing.T) {
	a, base, _, _, _ := replTestSetup(t)
	a.platform = replPickerExample(base)
	dir := t.TempDir()
	key := replNewAgentKey()
	cert, thumb, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	server, err := startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, thumb, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	client, err := newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), thumb, key)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := client.CutoverServices(context.Background())
	if err != nil || len(rows) != 5 || rows[0].Name != "MSSQL$REPORTS" || len(rows[0].Dependents) != 2 {
		t.Fatalf("service list %+v: %v", rows, err)
	}
	for _, r := range rows {
		if r.Name == "SIMMReplicationAgent" && r.Blocked == "" {
			t.Fatal("agent selectable")
		}
	}
	if len(base.stopped)+len(base.started) != 0 || len(a.Jobs()) != 0 {
		t.Fatal("read changed source")
	}
}

func TestCutoverServicesPlan(t *testing.T) {
	p := replPickerExample(nil)
	want := []string{"Writer", "SQLAgent$REPORTS", "MSSQL$REPORTS"}
	got, err := replServicePlan(p.rows, []string{"mssql$Reports", "Spooler", "SQLAgent$REPORTS"}, false)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, %v", got, err)
	}
	for _, child := range []string{"SIMMReplicationAgent", "unknown", "MSSQL$REPORTS"} {
		p.rows[2].Dependents = []string{child}
		if plan, err := replServicePlan(p.rows, []string{"MSSQL$REPORTS"}, false); err == nil || len(plan) != 0 {
			t.Fatalf("accepted dependency %s", child)
		}
	}
	for _, name := range []string{"SIMMReceiver", "simmreplicationagent", "Winmgmt", "VSS", "RPCSS", "NTDS", "simm-replication-agent.service"} {
		if replServiceBlock(name) == "" {
			t.Errorf("unprotected: %s", name)
		}
	}
}

func TestCutoverServicesRecoverOnlyRunningOnFailure(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := replPickerExample(base)
	a.platform = p
	spec := replTestSpec(recv)
	for _, name := range []string{"SIMMReplicationAgent", "rpcss", "a/b", "VSS", "line\nbreak"} {
		spec.StopServices = []string{name}
		if _, err := a.SaveJob(spec); err == nil {
			t.Fatalf("bad manual name: %q", name)
		}
	}
	spec.StopServices = []string{"Spooler", "MSSQL$REPORTS", "SQLAgent$REPORTS"}
	v, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	base.openFail = errors.New("simulated snapshot failure")
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v = replWaitIdle(t, a, id)
	if v.Status.State != replStateError || !strings.Contains(v.Status.Message, "rolled back") {
		t.Fatal(v.Status.Message)
	}
	// Spooler was already stopped by someone: it is not stopped again but
	// is started last by the rollback (rule 291).
	if strings.Join(base.stopped, ",") != "Writer,SQLAgent$REPORTS,MSSQL$REPORTS" || strings.Join(base.started, ",") != "MSSQL$REPORTS,SQLAgent$REPORTS,Writer,Spooler" {
		t.Fatalf("stop %v, restore %v", base.stopped, base.started)
	}
	// Revisit the saved record as if the agent lost power before the final pass.
	a.mu.Lock()
	a.jobs[id].status.State = replStateCutover
	err = a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reboot, err := newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	base.started = nil
	reboot.restartInterruptedServices()
	reboot.restartInterruptedServices()
	if strings.Join(base.started, ",") != "MSSQL$REPORTS,SQLAgent$REPORTS,Writer,Spooler" {
		t.Fatalf("restart after interruption: %v", base.started)
	}
}

func TestCutoverServicesRecheckAndReportRecoveryFailure(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := replPickerExample(base)
	a.platform = p
	spec := replTestSpec(recv)
	spec.StopServices = []string{"MSSQL$REPORTS"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	p.rows[2].Dependents = []string{"SIMMReplicationAgent"}
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	view = replWaitIdle(t, a, id)
	if len(base.stopped) > 0 || len(base.started) > 0 || !strings.Contains(view.Status.Message, "SIMMReplicationAgent") {
		t.Fatalf("unexpected actions: %+v", view.Status)
	}
	p.rows[2].Dependents = nil
	base.openFail = errors.New("snapshot failed")
	p.startErr = errors.New("test start failure")
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	view = replWaitIdle(t, a, id)
	if !strings.Contains(view.Status.Message, "recovery is incomplete") || !strings.Contains(view.Status.Message, "test start failure") {
		t.Fatal(view.Status.Message)
	}
}

func TestCutoverServicesBulkIsolation(t *testing.T) {
	jobs := asFakeJobs{"one": {disks: []replDiskInfo{{ID: "0", System: true}}}, "two": {disks: []replDiskInfo{{ID: "0", System: true}}}}
	runner := asRunner{jobs: jobs, now: time.Now, checkReceiver: func(context.Context, replReceiverLink) (bool, error) { return true, nil }}
	var rows []asRow
	for _, id := range []string{"one", "two"} {
		rows = append(rows, asRow{Key: "agent:" + id, Agent: id, Name: id, Kind: "agent", Actions: []string{asActCreateJob}})
	}
	req := asBulkRequest{Action: asActCreateJob, Keys: []string{"agent:one", "agent:two"}, Template: asJobTemplate{
		StopServices: []string{"Wrong"}, ServicesByAgent: map[string][]string{"one": {"MSSQL$EXPRESS"}, "two": {"Spooler"}},
	}}
	result := runner.Run(context.Background(), req, rows, nil)
	if len(result) != 2 || !result[0].OK || !result[1].OK {
		t.Fatalf("%+v", result)
	}
	for _, id := range []string{"one", "two"} {
		if !reflect.DeepEqual(jobs[id].saved[0].StopServices, req.Template.ServicesByAgent[id]) {
			t.Fatalf("wrong services for %s", id)
		}
	}
	delete(req.Template.ServicesByAgent, "two")
	req.Keys = []string{"agent:two"}
	if res := runner.Run(context.Background(), req, rows, nil); len(res) != 1 || res[0].OK || len(jobs["two"].saved) != 1 {
		t.Fatalf("stale mapping was accepted: %+v", res)
	}
}

func TestCutoverServicesSystemd(t *testing.T) {
	rows := replSystemdServices("Id=app.service\nDescription=App\nNames=app.service alias.service\nActiveState=active\nRequiredBy=worker.service inactive.service\n\nId=worker.service\nActiveState=active\n\nId=inactive.service\nActiveState=inactive\n\nId=sshd.service\nActiveState=active")
	plan, err := replServicePlan(rows, []string{"alias", "inactive.service"}, true)
	if err != nil || strings.Join(plan, ",") != "worker.service,app.service" {
		t.Fatalf("plan %v, %v", plan, err)
	}
	if _, err := replServicePlan(rows, []string{"sshd"}, true); err == nil {
		t.Fatal("accepted a protected service")
	}
}

// A listed service someone stopped before the cutover is never stopped by
// the agent, but every rollback starts it again (rule 291, 2026-12-16
// incident 5: the old rule left it stopped and unchecked).
func TestCutoverServicesAlreadyStoppedStartAgainOnRollback(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := replPickerExample(base)
	a.platform = p
	spec := replTestSpec(recv)
	spec.StopServices = []string{"Spooler"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	base.openFail = errors.New("failed at snapshot")
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	replWaitIdle(t, a, id)
	if len(base.stopped) != 0 || strings.Join(base.started, ",") != "Spooler" {
		t.Fatalf("stopped %v, started %v", base.stopped, base.started)
	}
	base.started = nil
	a.mu.Lock()
	a.jobs[id].status.State = replStateCutover
	err = a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.restartInterruptedServices()
	if strings.Join(base.started, ",") != "Spooler" {
		t.Fatalf("agent restart did not start the service someone stopped: %v", base.started)
	}
}

// A service may stop between enumeration and the actual control request.
// Rejecting the stop and timing out after acceptance have opposite outcomes.
type trackedPickerFake struct {
	*replPickerFake
	failAt   string
	accepted bool
	onStop   func()
}

func (p *trackedPickerFake) stopTrackedService(name string, record func() error, log func(string)) (bool, error) {
	if err := record(); err != nil {
		return false, err
	}
	if p.onStop != nil {
		p.onStop()
	}
	if name == p.failAt {
		return p.accepted, errors.New("stop did not complete")
	}
	return true, p.StopServices([]string{name}, log)
}

func TestCutoverServicesStopOwnership(t *testing.T) {
	for _, tc := range []struct {
		label            string
		accepted, cancel bool
		want             string
	}{
		{"rejected", false, false, "Writer"},
		{"timed out after acceptance", true, false, "SQLAgent$REPORTS,Writer"},
		{"cancel while preparing", false, true, "Writer"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			a, base, _, recv, _ := replTestSetup(t)
			p := &trackedPickerFake{replPickerFake: replPickerExample(base), failAt: "SQLAgent$REPORTS", accepted: tc.accepted}
			a.platform = p
			spec := replTestSpec(recv)
			spec.StopServices = []string{"MSSQL$REPORTS"}
			spec.ShutdownAfterCutover = true
			view, err := a.SaveJob(spec)
			if err != nil {
				t.Fatal(err)
			}
			id := view.Spec.ID
			a.Tick()
			replWaitIdle(t, a, id)
			if tc.cancel {
				p.onStop = func() {
					if err := a.Action(id, "cancel-cutover"); err != nil {
						t.Error(err)
					}
				}
			}
			if err := a.Action(id, "cutover"); err != nil {
				t.Fatal(err)
			}
			a.Tick()
			v := replWaitIdle(t, a, id)
			if base.shutdown != 0 || strings.Join(base.started, ",") != tc.want || v.Status.State == replStateCutDone {
				t.Fatal(base.started, base.shutdown, v.Status.State)
			}
			if tc.cancel && v.Status.State != replStateIdle {
				t.Fatal(v.Status.Message)
			}
			if v.Status.Rounds != 1 {
				t.Fatal("unexpected final pass")
			}
		})
	}
}

func TestCutoverServicesScopedRequest(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := replPickerExample(base)
	a.platform = p
	spec := replTestSpec(recv)
	spec.StopServices = []string{"MSSQL$REPORTS", "Spooler"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)

	key := replNewAgentKey()
	cert, thumb, err := replAgentCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server, err := startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, thumb, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	client, err := newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), thumb, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	attempt, err := client.beginLiveCutover(ctx, id)
	if err != nil || attempt == "" {
		t.Fatal(err)
	}
	if _, err := client.beginLiveCutover(ctx, id); err == nil {
		t.Fatal("second target replaced the queued request")
	}
	a.Tick()
	v := replWaitIdle(t, a, id)
	at := v.Status.CutoverAt
	if v.Status.State != replStateCutDone || at.IsZero() {
		t.Fatal(v.Status.Message)
	}
	if err := client.recoverLiveCutover(ctx, id, attempt, at.Add(-time.Second)); err == nil {
		t.Fatal("wrong timestamp")
	}
	if err := client.recoverLiveCutover(ctx, id, "another-attempt", at); err == nil {
		t.Fatal("wrong attempt")
	}
	if err := a.Action(id, "recover-final-pass"); err == nil {
		t.Fatal("unscoped request")
	}
	reloaded, err := newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := reloaded.actionForAttempt(id, "recover-final-pass", attempt, at); err == nil {
		t.Fatal("stale request after restart")
	}
	if len(base.started) != 0 {
		t.Fatal(base.started)
	}
	if err := client.recoverLiveCutover(ctx, id, attempt, at); err != nil {
		t.Fatal(err)
	}
	a.wg.Wait()
	if err := client.recoverLiveCutover(ctx, id, attempt, at); err == nil {
		t.Fatal("duplicate recovery")
	}
	if strings.Join(base.started, ",") != "MSSQL$REPORTS,SQLAgent$REPORTS,Writer,Spooler" || base.shutdown != 0 {
		t.Fatal(base.started, base.shutdown)
	}
	v = a.Jobs()[0]
	if v.Status.State != replStatePaused || !v.Status.RescanNext {
		t.Fatal(v.Status)
	}
	reloaded, err = newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.restartInterruptedServices()
	if len(base.started) != 4 {
		t.Fatal("replayed a completed recovery")
	}
}

func TestCutoverServicesShutdownBoundary(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	a.platform = replPickerExample(base)
	spec := replTestSpec(recv)
	spec.StopServices = []string{"Writer"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id, attempt, at := view.Spec.ID, replNewID(), a.now().UTC()
	a.mu.Lock()
	job := a.jobs[id]
	job.liveAttempt, job.status.State, job.status.CutoverAt = attempt, replStateCutDone, at
	job.recovery = &replServiceRecovery{Names: []string{"Writer"}}
	a.mu.Unlock()
	// Only the in-memory platform can receive this synthetic shutdown.
	if err := a.Action(id, "shutdown"); err != nil {
		t.Fatal(err)
	}
	if err := a.actionForAttempt(id, "recover-final-pass", attempt, at); err == nil {
		t.Fatal("recovery after shutdown")
	}
	if len(base.started) != 0 || a.Jobs()[0].Status.State != replStateCutDone {
		t.Fatal("changed the handed-off source")
	}
}

func TestCutoverServicesInterruptedRollback(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := replPickerExample(base)
	a.platform = p
	spec := replTestSpec(recv)
	spec.StopServices = []string{"MSSQL$REPORTS"}
	v, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Spec.ID
	a.mu.Lock()
	job := a.jobs[id]
	job.status.State = replStatePaused
	job.recovery = &replServiceRecovery{Names: []string{"Writer", "MSSQL$REPORTS"}, RestartPending: true}
	err = a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.Action(id, "resume"); err == nil {
		t.Fatal("resumed before recovery")
	}
	restarted.restartInterruptedServices()
	if strings.Join(base.started, ",") != "MSSQL$REPORTS,Writer" {
		t.Fatal(base.started)
	}
	if err := restarted.Action(id, "resume"); err != nil {
		t.Fatal(err)
	}
}

func TestCutoverServicesCannotSaveHandoff(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := &trackedPickerFake{replPickerFake: replPickerExample(base)}
	a.platform = p
	spec := replTestSpec(recv)
	spec.StopServices = []string{"Writer"}
	spec.ShutdownAfterCutover = true
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	// The stop record succeeded. Make the next atomic job save fail.
	p.onStop = func() {
		if err := os.Mkdir(filepath.Join(a.dir, "jobs.json.tmp"), 0700); err != nil {
			t.Error(err)
		}
	}
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v := replWaitIdle(t, a, id)
	if v.Status.State != replStateError || !v.Status.CutoverAt.IsZero() || !strings.Contains(v.Status.Message, "could not save the completed cutover") {
		t.Fatal(v.Status.State, v.Status.Message)
	}
	if base.shutdown != 0 || strings.Join(base.started, ",") != "Writer" {
		t.Fatal(base.started, base.shutdown)
	}
}

func TestCutoverServicesCancelBeforeFirstStop(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	a.platform = replPickerExample(base)
	spec := replTestSpec(recv)
	spec.StopServices = []string{"Writer"}
	v, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	if err := a.actionForAttempt(id, "cutover", replNewID(), time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := a.Action(id, "cancel-cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v = replWaitIdle(t, a, id)
	if len(base.stopped)+len(base.started) != 0 || v.Status.State != replStateIdle {
		t.Fatal(v.Status)
	}
}

func TestCutoverServicesShowStartupType(t *testing.T) {
	rows := replSystemdServices("Id=app.service\nDescription=App\nActiveState=active\nUnitFileState=enabled\n\nId=job.service\nActiveState=inactive\nUnitFileState=static\n\nId=off.service\nActiveState=inactive\nUnitFileState=masked\n\nId=run-1.service\nActiveState=active")
	want := map[string]string{"app.service": "Automatic", "job.service": "Manual", "off.service": "Disabled", "run-1.service": ""}
	for _, row := range rows {
		if row.StartType != want[row.Name] {
			t.Fatalf("%s starts %q, want %q", row.Name, row.StartType, want[row.Name])
		}
	}
	long := strings.Repeat("Keeps the app\n running. ", 30)
	if about := replServiceAbout(long); len([]rune(about)) != 240 || strings.Contains(about, "\n") || !strings.HasSuffix(about, "…") {
		t.Fatalf("about %q", about)
	}
	if about := replServiceAbout("  Short   text "); about != "Short text" {
		t.Fatalf("about %q", about)
	}
}
