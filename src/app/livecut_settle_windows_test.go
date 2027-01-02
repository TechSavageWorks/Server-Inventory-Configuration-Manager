//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// settleAgent is the old server's agent as it answers after a rollback.
type settleAgent struct {
	asFakeAgent
	computer string
	status   replJobStatus
}

func (s *settleAgent) Hello(context.Context) (replAgentHello, error) {
	return replAgentHello{Computer: s.computer, Version: "3.6.47"}, nil
}
func (s *settleAgent) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: []replJobView{{Spec: replJobSpec{ID: "j1"}, Status: s.status}}}, nil
}

func TestAnOldPreparationIsRemovedOnlyWithTheOldServersProof(t *testing.T) {
	_, _, st := settleFacts()
	a := nativeTestTarget(t.TempDir(), &vsPlan{Agent: "a1", Job: "j1"})
	a.computerName = "NEWSRV"
	if err := a.bhSaveRecord(bhRecord{Job: "j1", PreparedAt: st.CutoverAt}); err != nil {
		t.Fatal(err)
	}
	agent := &settleAgent{computer: "NEWSRV", status: st}
	err := a.lcDropOldPreparation(agent, "j1")
	if err == nil || !strings.Contains(err.Error(), "nothing was started") || !a.lcPreparedFor("j1") {
		t.Fatalf("without proof: %v", err)
	}
	if err := a.lcDropOldPreparation(agent, "j2"); err != nil {
		t.Fatalf("another job's preparation: %v", err)
	}
}

func TestARollbackMarkSurvivesARestart(t *testing.T) {
	v, _, st := settleFacts()
	file := lcFileName(t.TempDir())
	r := &lcRunner{}
	r.Attach(file, time.Now())
	r.mu.Lock()
	r.view, r.shutdownAccepted = v, true
	r.saveLocked()
	r.mu.Unlock()
	if why := lcAskRollback(context.Background(), &settleAgent{computer: "OLDSRV", status: st}, r.View(), "j1", "NEWSRV"); why != "" {
		t.Fatal(why)
	}
	if !r.rolledBack("", "j1", time.Now()) {
		t.Fatal("not marked")
	}
	again := &lcRunner{}
	again.Attach(file, time.Now())
	if got := again.View(); got == nil || got.RolledBack.IsZero() || got.tookOver() || again.shutdownAccepted {
		t.Fatalf("after a restart: %+v", got)
	}
}

// A target whose service lives on after a finished cutover (the files method
// before its restart, or a swap that did not happen) must never copy the old
// server over its drives, even when that server's job answers again, and
// also after the service restarts.
func TestNoOrdinaryCopyRunsAfterAFinishedCutover(t *testing.T) {
	a, _ := pauseTestApp(t)
	a.serviceMode = false // the service also needs an account, which is another refusal
	at := time.Now().UTC().Add(-time.Hour)
	p := &a.volsync.plan.Pairs[0]
	p.Dest, p.LastPass, p.LastOK, p.FinalAt, p.FinalOK, p.LastFinal = t.TempDir(), at, at, at, true, true
	a.volsync.mu.Lock()
	a.vsSaveLocked()
	a.volsync.mu.Unlock()
	a.livecut.Attach(lcFileName(a.update.appDataRoot), time.Now())
	a.livecut.mu.Lock()
	a.livecut.view = &lcView{Agent: "a", Job: "j", Done: true, Started: at, Finished: at}
	a.livecut.saveLocked()
	a.livecut.mu.Unlock()
	restarted := &application{}
	restarted.update.appDataRoot = a.update.appDataRoot
	restarted.repl.console = a.repl.console
	restarted.livecut.Attach(lcFileName(a.update.appDataRoot), time.Now())
	try := func(app *application, trigger string) vsPair {
		t.Helper()
		check, err := app.vsCheckCopyJob(context.Background())
		if err != nil {
			t.Fatal("the old server's job must answer here, or the test proves nothing:", err)
		}
		app.vsRunCheckedPasses([]string{"D"}, false, trigger, &check)
		return app.vsPlanCopy().Pairs[0]
	}
	for _, app := range []*application{a, restarted} {
		for _, trigger := range []string{"scheduled", "manual"} {
			if q := try(app, trigger); q.State != "done" || !q.LastPass.Equal(at) {
				t.Fatalf("a %s copy started on a target that took over: %+v", trigger, q)
			}
		}
	}
	// The same request does start once the cutover is known to be rolled back.
	if !restarted.livecut.rolledBack("", "j", time.Now()) {
		t.Fatal("not marked")
	}
	if q := try(restarted, "manual"); q.State == "done" && q.LastPass.Equal(at) {
		t.Fatal("no copy was tried after the rollback, so the refusals prove nothing")
	}
}

// Live quick copies too, even with the marks of the last copy lost.
func TestNoQuickCopyRunsAfterAFinishedCutover(t *testing.T) {
	a, _ := pauseTestApp(t)
	a.serviceMode = false // the service also needs a saved account, which is another refusal
	a.volsync.plan.Pairs[0].Dest = t.TempDir()
	a.volsync.mu.Lock()
	a.vsSaveLocked()
	a.volsync.mu.Unlock()
	a.livecut.Attach(lcFileName(a.update.appDataRoot), time.Now())
	a.livecut.mu.Lock()
	a.livecut.view = &lcView{Agent: "a", Job: "j", Done: true, Finished: time.Now()}
	a.livecut.saveLocked()
	a.livecut.mu.Unlock()
	restarted := &application{}
	restarted.update.appDataRoot = a.update.appDataRoot
	restarted.repl.console = a.repl.console
	restarted.livecut.Attach(lcFileName(a.update.appDataRoot), time.Now())
	copies := func(app *application) int {
		n := 0
		plan := app.vsPlanCopy()
		app.vsWatchApply(context.Background(), plan, plan.Pairs[0], vsSelection{quick: true, files: []vsChange{{"test", 1, false}}}, 200, vsWatchStatus{Mode: "pending", Pending: 1},
			func(context.Context, *vsPlan, vsPair, vsSelection, string, string) (vsDeltaCounts, error) {
				n++
				return vsDeltaCounts{files: 1}, nil
			})
		return n
	}
	if copies(a) != 0 || copies(restarted) != 0 {
		t.Fatal("a quick copy ran on a target that took over")
	}
	if !restarted.livecut.rolledBack("", "j", time.Now()) {
		t.Fatal("not marked")
	}
	if copies(restarted) != 1 {
		t.Fatal("no quick copy ran after the rollback, so the refusals prove nothing")
	}
}

// Rule 441 (lab, 2026-12-24): Roll back came while the cutover here still
// waited for the old server. The wait went on, and would have restarted this
// computer once that server was off again.
func TestARollbackEndsTheCutoverThatRunsHere(t *testing.T) {
	a, _ := pauseTestApp(t)
	a.livecut.Attach(lcFileName(a.update.appDataRoot), time.Now())
	if err := a.livecut.Begin("a", "j", a.vsPlanCopy(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if note := a.lmCleanTarget("other"); note != "" || a.livecut.Stopped() {
		t.Fatal("another job's roll back ended it:", note)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for !a.livecut.Stopped() {
			time.Sleep(10 * time.Millisecond)
		}
		a.livecut.mu.Lock()
		a.livecut.view.Running = false
		a.livecut.mu.Unlock()
	}()
	note := a.lmCleanTarget("j")
	<-ended
	if v := a.livecut.View(); v.Running || v.RolledBack.IsZero() || !strings.Contains(note, "runs every step again") {
		t.Fatalf("%q %+v", note, v)
	}
}

// Rule 445: a target that was prepared but never restarted is taken off its
// next start at once, and its next copies do not compare every file.
func TestARollbackBeforeTheRestartKeepsTheDriveMarks(t *testing.T) {
	a, _ := pauseTestApp(t)
	was := swapArmBoot
	defer func() { swapArmBoot = was; lcPreparedHere.Delete("j") }()
	var disarmed []string
	swapArmBoot = func(entry string, arm bool) error {
		if arm {
			t.Error("a roll back armed " + entry)
		}
		disarmed = append(disarmed, entry)
		return nil
	}
	const entry = "{11111111-2222-3333-4444-555555555555}"
	at := time.Now().UTC().Add(-time.Minute)
	set := func() {
		if err := a.bhSaveRecord(bhRecord{Job: "j", Entry: entry, PreparedAt: at}); err != nil {
			t.Fatal(err)
		}
		a.livecut.mu.Lock()
		a.livecut.view = &lcView{Agent: "a", Job: "j", Steps: []lcStep{{ID: "prepare", State: "done"}, {ID: "restart", State: "failed"}}}
		a.livecut.mu.Unlock()
	}
	set()
	uptime := lcUptime
	defer func() { lcUptime = uptime }()
	lcUptime = func() time.Duration { return time.Hour }
	if v := a.lcViewNow(); !v.NeverStarted || !v.Armed {
		t.Fatal("prepared by an earlier run of the application, and Windows has not restarted since:", v)
	}
	lcUptime = func() time.Duration { return 30 * time.Second }
	if a.lcNeverStarted("j") {
		t.Fatal("Windows started since it was prepared")
	}
	if a.vsRanAsMoved("j").IsZero() {
		t.Fatal("what is not known counts as started")
	}
	lcPreparedHere.Store("j", true)
	if v := a.lcViewNow(); !v.NeverStarted || !v.Armed {
		t.Fatalf("%+v", v)
	}
	// The page reads the cutover here, and shows Restart only when it is armed.
	request := httptest.NewRequest(http.MethodGet, "/api/repl/volsync", nil)
	request = request.WithContext(context.WithValue(request.Context(), targetServiceAuthKey{}, true))
	response := httptest.NewRecorder()
	a.handleVolSync(response, request)
	var page struct{ Cutover lcView }
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || !page.Cutover.Armed || !page.Cutover.NeverStarted {
		t.Fatalf("the page is not told that this computer is prepared: %v %s", err, response.Body.String())
	}
	a.lcDisarm("j")
	a.lcKeepNeverRan("j")
	if len(disarmed) != 1 || disarmed[0] != entry || !a.vsRanAsMoved("j").IsZero() {
		t.Fatal(disarmed, a.vsRanAsMoved("j"))
	}
	a.lcDisarm("other")
	if len(disarmed) != 1 {
		t.Fatal("another job's entry")
	}
	set()
	rec := a.bhLoadRecord()
	rec.RestartAt = time.Now().UTC()
	_ = a.bhSaveRecord(*rec)
	if a.lcNeverStarted("j") {
		t.Fatal("it was asked to restart")
	}
}

// Rule 447: a stopped cutover leaves the next start of this computer alone,
// says so, and Continue arms it again right before the restart.
func TestAStoppedCutoverSetsTheNextStartBack(t *testing.T) {
	a, _ := pauseTestApp(t)
	was := swapArmBoot
	defer func() { swapArmBoot = was; lcPreparedHere.Delete("j") }()
	var calls []bool
	var fails error
	swapArmBoot = func(_ string, arm bool) error {
		calls = append(calls, arm)
		return fails
	}
	if err := a.bhSaveRecord(bhRecord{Job: "j", Entry: "{11111111-2222-3333-4444-555555555555}", PreparedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	a.livecut.mu.Lock()
	a.livecut.view = &lcView{Agent: "a", Job: "j", Running: true, Steps: []lcStep{{ID: "prepare", State: "running"}, {ID: "restart", State: "pending"}}}
	a.livecut.mu.Unlock()
	lcPreparedHere.Store("j", true)
	if out, m := a.lcAction(lcActionRequest{Action: lcActStop, Agent: "a", Job: "j", By: "LAB\\admin", Console: "ADMINPC"}); m != nil || out["ok"] != true || !a.livecut.Stopped() || a.livecut.RolledBackNow() {
		t.Fatal(m, out)
	}
	a.livecut.mu.Lock()
	a.livecut.view.Running = false
	a.livecut.mu.Unlock()
	if v := a.lcViewNow(); !v.Armed {
		t.Fatal("not set back yet")
	}
	fails = errors.New("refused")
	if a.lcDisarmKept("j"); !a.lcViewNow().Armed {
		t.Fatal("Windows refused, so it is still armed")
	}
	fails = nil
	a.lcDisarmKept("j")
	if v := a.lcViewNow(); v.Armed || !v.NeverStarted || !a.lcPreparedFor("j") {
		t.Fatalf("the preparation stays, the next start does not: %+v", v)
	}
	a.lcDisarmKept("j")
	// Rule 672: a continued cutover without a restart step sets it again
	// when it uses the preparation, and never says so when Windows refused.
	fails = errors.New("refused")
	ops := &lcWindowsOps{a: a, job: "j", plan: &vsPlan{Job: "j"}}
	if err := ops.Rearm(); err == nil || a.lcViewNow().Armed || !a.lcViewNow().Disarmed {
		t.Fatal("refused, but it counts as set:", err)
	}
	fails = nil
	ops.plan.Restart = true
	if err := ops.Rearm(); err != nil || a.lcViewNow().Armed {
		t.Fatal("the restart step does it itself:", err)
	}
	ops.plan.Restart = false
	if err := ops.Rearm(); err != nil || !a.lcViewNow().Armed || a.lcViewNow().Disarmed {
		t.Fatal("not set again:", err)
	}
	// Rule 688, lab finding 391: this Windows started after the preparation,
	// so nobody knows what ran before, but it waits armed and is watched.
	uptime := lcUptime
	defer func() { lcUptime = uptime; lcArmedHere.Delete("j") }()
	lcUptime = func() time.Duration { return 30 * time.Second }
	lcPreparedHere.Delete("j")
	if a.lcNeverStarted("j") || !a.lcWaitsArmed("j") {
		t.Fatal("the old server is not looked for after Continue")
	}
	lcArmedHere.Delete("j")
	if a.lcWaitsArmed("j") {
		t.Fatal("it may have started as the moved server")
	}
	lcPreparedHere.Store("j", true)
	a.lcDisarmKept("j")
	calls = []bool{false}
	rec := a.bhLoadRecord()
	if m := lcArmAgain(rec.Entry, &rec.Disarmed); m != nil || rec.Disarmed || len(calls) != 2 || !calls[1] {
		t.Fatal(m, calls)
	}
	if m := lcArmAgain(rec.Entry, &rec.Disarmed); m != nil || len(calls) != 2 {
		t.Fatal("armed once")
	}
	if _, m := a.lcAction(lcActionRequest{Action: lcActStop, Agent: "a", Job: "j"}); m == nil {
		t.Fatal("nothing runs, so nothing was stopped")
	}
	a.livecut.mu.Lock()
	a.livecut.view.Done = true
	a.livecut.mu.Unlock()
	if _, m := a.lcAction(lcActionRequest{Action: lcActStop, Agent: "a", Job: "j"}); m == nil || !strings.Contains(m.Say, "too late") {
		t.Fatal(m)
	}
}

// Rule 752 (lab, 2027-01-02): a cutover ended, the old server replicates
// again, and the drives still counted as copied for the last time, so nothing
// copied them any more.
func TestDrivesAreCopiedAgainOnceTheOldServerReplicates(t *testing.T) {
	v, _, st := settleFacts()
	for name, c := range map[string]struct {
		change func(v *lcView, st *replJobStatus)
		again  bool
	}{
		"finished, then rolled back unseen": {func(*lcView, *replJobStatus) {}, true},
		"stopped":                           {func(v *lcView, _ *replJobStatus) { v.Done, v.Error = false, "stopped" }, true},
		"marked as rolled back":             {func(v *lcView, _ *replJobStatus) { v.RolledBack = v.Finished }, true},
		"the old server is still cut over":  {func(_ *lcView, st *replJobStatus) { st.State = replStateCutDone }, false},
	} {
		t.Run(name, func(t *testing.T) {
			view, status := *v, st
			view.Finished = st.CutoverAt.Add(time.Minute)
			c.change(&view, &status)
			p := vsPair{Letter: "C", Dest: t.TempDir(), FileSystem: "NTFS", State: "done", FinalOK: true, LastFinal: true, LastPass: st.CutoverAt, LastOK: st.CutoverAt}
			a := nativeTestTarget(t.TempDir(), &vsPlan{Agent: "a1", Job: "j1", Pairs: []vsPair{p}})
			a.computerName = "NEWSRV"
			a.repl.console = &replConsole{agents: []*replAgentRecord{{ID: "a1", key: "test"}}, newClient: func(*replAgentRecord) (replAgentAPI, error) {
				return &settleAgent{computer: "OLDSRV", status: status}, nil
			}}
			a.livecut.Attach(lcFileName(a.update.appDataRoot), time.Now())
			a.livecut.mu.Lock()
			a.livecut.view = &view
			a.livecut.mu.Unlock()
			a.lcSettleRecord(context.Background(), a.vsPlanCopy())
			q := a.vsPlanCopy().Pairs[0]
			if got := !q.FinalOK && !q.LastFinal; got != c.again {
				t.Fatalf("copied again: %v, %+v", got, q)
			}
		})
	}
}
