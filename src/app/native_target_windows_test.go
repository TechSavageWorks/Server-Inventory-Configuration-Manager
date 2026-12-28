//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This target never enumerates disks or runs a native command. Only the
// paired write endpoint and the normal on-disk drive plan are exercised.
func nativeTestTarget(root string, plan *vsPlan) *application {
	a := &application{serviceMode: true}
	a.update.appDataRoot = root
	a.update.settingsDir = root
	a.volsync.plan = plan
	a.volsync.loaded = plan != nil
	return a
}

func nativeTestPost(a *application, c nativeTransition, paired bool) *httptest.ResponseRecorder {
	b, _ := json.Marshal(c)
	req := httptest.NewRequest(http.MethodPost, "/native-reservation", bytes.NewReader(b))
	if paired {
		req = req.WithContext(context.WithValue(req.Context(), targetServiceAuthKey{}, true))
	}
	w := httptest.NewRecorder()
	a.nativeTargetHandler(w, req)
	return w
}

func TestNativeTargetRequiresIdleDrivePlan(t *testing.T) {
	x := newNativeLab()
	p := *x.must(t, "review").Plan
	change := nativeTransition{Plan: p, To: "setting-up"}
	a := nativeTestTarget(t.TempDir(), x.s.Target.Plan)
	s := &a.volsync
	refuse := func(name string) {
		t.Helper()
		if err := a.nativeTargetChange(change); err == nil || s.plan.Native != nil || s.jobEpoch != 0 {
			t.Fatalf("reserved during %s: %v", name, err)
		}
	}
	s.nativeGate.RLock()
	refuse("plan edit")
	s.nativeGate.RUnlock()
	s.expanding = true
	refuse("expansion")
	s.expanding = false
	s.verifying = true
	refuse("verification")
	s.verifying = false
	s.review = &vsReview{report: vsReviewReport{Running: true}}
	refuse("permission repair")
	s.review.report.Running = false
	s.active = map[string]context.CancelFunc{"D": func() {}}
	refuse("file write")
	s.active = nil
	s.running = true
	refuse("drive copy")
	s.running = false
	a.livecut.view = &lcView{Running: true}
	refuse("cutover")
	a.livecut.view = nil
	a.boothere.running = "starting"
	refuse("startup")
	a.boothere.running = ""
	s.plan.JobUnavailable = true
	refuse("unavailable job")
	s.plan.JobUnavailable = false
	s.plan.Paused = false
	refuse("unpaused job")
	s.plan.Paused = true
	stale := vsCopyCheck{s.plan, p.Agent, p.Job, s.jobEpoch}
	if w := nativeTestPost(a, change, false); w.Code != http.StatusForbidden || s.plan.Native != nil {
		t.Fatal("unpaired change", w.Code)
	}
	if w := nativeTestPost(a, change, true); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), p.ID) || stale.currentLocked(s) {
		t.Fatal("could not save or invalidate old dispatch", w.Body.String())
	}
	if w := nativeTestPost(a, change, true); w.Code != http.StatusConflict {
		t.Fatal("second console changed a held plan", w.Code)
	}
	// A service restart must also reject delayed Resume and the cutover
	// runner's final pass, which bypasses the normal scheduling check.
	again := nativeTestTarget(a.update.appDataRoot, nil)
	saved := again.vsPlanCopy()
	if saved == nil || saved.Native == nil || saved.Native.Plan != p || !saved.Paused {
		t.Fatal("reservation lost on restart")
	}
	if err := again.vsNotifyPause(p.Agent, p.Job, false); err == nil || err.Error() != nativeHeld {
		t.Fatal("resume", err)
	}
	if _, err := again.vsCheckCopyJob(context.Background()); err == nil || err.Error() != nativeHeld {
		t.Fatal("copy", err)
	}
	again.vsRunPasses([]string{"D"}, true)
	if again.volsync.running || len(again.volsync.active) != 0 || !again.nativeTargetHeld() {
		t.Fatal("started final copy")
	}
}

// The service pair uses two real loopback connections and persisted plans.
// Only the host inventories and provider are fixtures. No host role is used.
func TestNativePairedMigrationLostReplyRestartAndReturn(t *testing.T) {
	for _, method := range []string{nativeStorage, nativeSQL, nativeExchange} {
		t.Run(method, func(t *testing.T) { testNativePairedMigration(t, method) })
	}
}

func testNativePairedMigration(t *testing.T, method string) {
	x := newNativeLab()
	switch method {
	case nativeSQL:
		x.r.Choice = nativeChoice{Method: method, Instance: "MSSQLSERVER", TargetInstance: "MSSQLSERVER", Database: "Accounts", Group: "Current"}
	case nativeExchange:
		x.r.Choice = nativeChoice{Method: method, Database: "Accounts"}
	}
	if method != nativeStorage {
		x.identity = nativeIdentity{SourceID: "srv1", TargetID: "srv2", ObjectID: "db1"}
	}
	old := rtFactsHandler
	defer func() { rtFactsHandler = old }()
	srcFacts, dstFacts := x.s.Source, x.s.Target.Facts
	rtFactsHandler = func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, srcFacts) }
	console := nativeTestTarget(t.TempDir(), nil)
	console.serviceMode = false
	var err error
	console.repl.console, err = newReplConsole(filepath.Join(console.update.appDataRoot, "sources.json"), replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	console.repl.targets, err = newReplTargetConsole(filepath.Join(console.update.appDataRoot, "receivers.json"), replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	a, platform, _, recv, _ := replTestSetup(t)
	spec := replTestSpec(recv)
	spec.Disks = nil
	spec.FilesOnly = true
	job, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	key := replNewAgentKey()
	cert, thumb, err := replAgentCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var server *replAgentServer
	var client *replAgentClient
	connect := func() {
		t.Helper()
		var err error
		server, err = startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, thumb, appVersion)
		if err != nil {
			t.Fatal(err)
		}
		address := "127.0.0.1:" + strconv.Itoa(server.Port())
		if err = console.repl.console.UpsertLink(x.r.Agent, "Oak", address, thumb, key); err != nil {
			t.Fatal(err)
		}
		client, err = newReplAgentClient(address, thumb, key)
		if err != nil {
			t.Fatal(err)
		}
	}

	connect()
	defer func() {
		if server != nil {
			server.Stop()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	x.r.Job = job.Spec.ID
	x.s.Target.Plan.Job = job.Spec.ID
	root := t.TempDir()
	row, err := console.repl.targets.Upsert("127.0.0.1:"+strconv.Itoa(recv.Port()), recv.Thumbprint(), recv.Code(), recv.targetKey, "Birch", root, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	x.r.Target = row.ID
	openTarget := func(plan *vsPlan) *application {
		app := nativeTestTarget(root, plan)
		app.vmReceive.receiver = recv
		handler := newTargetServiceHandler(app, nil)
		recv.SetTargetHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == vmReceiverAPI+"target/info" && r.Method == http.MethodGet {
				writeJSON(w, http.StatusOK, replTargetInfo{OK: true, Computer: dstFacts.Computer, Version: appVersion})
				return
			}
			if r.URL.Path != vmReceiverAPI+"target/native-reservation" {
				http.Error(w, "unexpected route", 404)
				return
			}
			if r.Method == http.MethodGet {
				writeJSON(w, http.StatusOK, nativeTargetState{Facts: dstFacts, Pin: vmNormalizeThumbprint(recv.Thumbprint()), Plan: app.vsPlanCopy()})
				return
			}
			handler.ServeHTTP(w, r)
		}))
		return app
	}
	openConsole := func() {
		t.Helper()
		c, err := console.nativeConsoleControl(x.r)
		if err != nil {
			t.Fatal(err)
		}
		read := c.read
		// Give the synthetic provider the latest confirmed reservations.
		c.read = func(ctx context.Context) (nativeSnapshot, error) {
			v, err := read(ctx)
			if err == nil {
				x.s = v
			}
			return v, err
		}
		c.provider = x.provider
		c.reviews = &nativeReviews{}
		x.c = c
	}
	target := openTarget(x.s.Target.Plan)
	openConsole()
	if _, err = x.act("review"); err == nil {
		t.Fatal("reviewed a running job")
	}
	if err = client.Action(ctx, x.r.Job, "pause"); err != nil {
		t.Fatal(err)
	}
	if err = target.vsNotifyPause(x.r.Agent, x.r.Job, true); err != nil {
		t.Fatal(err)
	}
	x.must(t, "review")
	x.fail = "after"
	v := x.must(t, "apply")
	if !v.Held || v.State != "copying" || x.starts != 1 {
		t.Fatal("lost the provider reply", v)
	}
	server.Stop()
	a, err = newReplAgent(a.dir, platform)
	if err != nil {
		t.Fatal(err)
	}
	a.Tick()
	connect()
	target = openTarget(nil)
	openConsole()
	if err = client.Action(ctx, x.r.Job, "resume"); err == nil {
		t.Fatal("resumed with native hold")
	}
	if err = target.vsNotifyPause(x.r.Agent, x.r.Job, false); err == nil {
		t.Fatal("released the target")
	}
	if v = x.must(t, "options"); !v.Held || v.CanReturn || v.State != "copying" || x.s.Job.Status.Native == nil || x.starts != 1 {
		t.Fatal("restart changed the copy", v)
	}
	x.providerState = "healthy"
	x.fail = ""
	testTrialAfterReconnection(t, console, x, method)
	x.must(t, "review-return")
	wantDetach := 0
	if method == nativeStorage {
		wantDetach = 1
	}
	if v = x.must(t, "return"); v.Held || v.State != "files" || x.starts != 1 || x.detaches != wantDetach {
		t.Fatal("handoff", v)
	}
	target = openTarget(nil)
	after, err := x.c.read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := after.Target.Plan
	if after.Job.Status.Native != nil || after.Job.Status.State != replStatePaused || saved == nil || saved.Native != nil || !saved.Paused || method == nativeStorage && (!saved.Pairs[1].LastOK.IsZero() || saved.Pairs[1].WatchStatus != nil) {
		t.Fatal("incorrect handoff or missing pause")
	}
	if err = client.Action(ctx, x.r.Job, "resume"); err != nil {
		t.Fatal(err)
	}
	if err = target.vsNotifyPause(x.r.Agent, x.r.Job, false); err != nil || target.vsPlanCopy().Paused {
		t.Fatal("explicit Resume failed", err)
	}
}
