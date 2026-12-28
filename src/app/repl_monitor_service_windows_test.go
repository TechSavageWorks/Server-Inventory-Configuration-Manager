//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Real HTTPS on loopback with temporary service data and a synthetic source.
// No SCM registration, external alert delivery, VSS, live disks or failover.
func TestBackgroundMonitorPairedServiceRestart(t *testing.T) {
	dir := t.TempDir()
	id, err := vmNewReceiverIdentity("localhost")
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*targetServiceHost, *vmReceiver, *replTargetClient) {
		t.Helper()
		host := newTargetServiceHost(dir, nil, func(string) {})
		r, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: dir, Identity: id, TargetHandler: host.Handler()}, nil)
		if err != nil {
			host.Stop()
			t.Fatal(err)
		}
		host.AttachReceiver(r)
		client, err := newReplTargetClient("127.0.0.1:"+strconv.Itoa(r.Port()), r.Thumbprint(), r.targetKey)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { host.Stop(); r.Stop() })
		return host, r, client
	}
	h, receiver, target := start()
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	platform := &replFakePlatform{disks: map[string][]byte{"0": make([]byte, 1<<20), "1": make([]byte, 1<<20)}, snapshot: time.Now}
	sourceDir := t.TempDir()
	a, err := newReplAgent(sourceDir, platform)
	if err != nil {
		t.Fatal(err)
	}
	key := replNewAgentKey()
	conf := replAgentConfig{KeyHash: replKeyHash(key)}
	cert, pin, err := replAgentCertificate(sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	a.sourcePin = vmNormalizeThumbprint(pin)
	server, err := startReplAgentServer("127.0.0.1:0", a, conf, cert, pin, appVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	link := targetSourceLink{ID: "first-console", Name: "Synthetic", Address: "127.0.0.1:" + strconv.Itoa(server.Port()), Thumbprint: pin, Key: key}
	v, err := a.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	req := rmServiceChange{Action: "enable", Agent: link.ID, Source: a.sourcePin, Target: vmNormalizeThumbprint(receiver.Thumbprint()), Job: v.Spec.ID, Revision: rmSourceRevision(v.Spec), PlanRevision: rmPlanRevision(v, nil), Settings: rmSettings{Mode: rmModeAlert, Beat: 10, Missed: 2}}
	post := func(c *replTargetClient, req rmServiceChange) (int, []byte) {
		body, _ := json.Marshal(req)
		code, _, raw, err := c.Proxy(ctx, http.MethodPost, "monitor", "", body)
		if err != nil {
			t.Errorf("monitor: %v", err)
		}
		if bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte(receiver.Code())) {
			t.Error("private pairing data returned")
		}
		return code, raw
	}
	if code, raw := post(target, req); code != http.StatusConflict || !bytes.Contains(raw, []byte("needsSource")) {
		t.Fatalf("missing link %d %s", code, raw)
	}
	link.AddOnly = true
	if err = target.UpsertSourceLink(ctx, link); err != nil {
		t.Fatal(err)
	}
	conflict := link
	conflict.ID, conflict.Thumbprint = "another-console", strings.Repeat("F", 64)
	if err = target.UpsertSourceLink(ctx, conflict); err == nil {
		t.Fatal("monitor replaced another pairing at the same address")
	}
	conflict.Thumbprint = link.Thumbprint
	if err = target.UpsertSourceLink(ctx, conflict); err != nil {
		t.Fatal(err)
	}
	if _, rec, found := h.app.repl.service.paired(req.Source); !found || rec.ID != link.ID {
		t.Fatal("another console replaced the original pairing")
	}
	unsafe := req
	unsafe.Settings.Mode = rmModeAuto
	if code, _ := post(target, unsafe); code == http.StatusOK {
		t.Fatal("service accepted automatic mode")
	}
	if a.Jobs()[0].Status.Monitor != nil {
		t.Fatal("unsafe policy changed job")
	}
	// Two consoles, one certificate and the same expected generation.
	results := make(chan int, 2)
	var wg sync.WaitGroup
	for _, name := range []string{"first-console", "second-console"} {
		other := req
		other.Agent = name
		wg.Add(1)
		go func() { defer wg.Done(); code, _ := post(target, other); results <- code }()
	}
	wg.Wait()
	one, two := <-results, <-results
	if !(one == 200 && two == 409 || one == 409 && two == 200) {
		t.Fatalf("competing claims %d %d", one, two)
	}
	owned := a.Jobs()[0]
	marker := owned.Status.Monitor
	if marker == nil || !marker.Active || marker.Generation != 1 {
		t.Fatalf("source owner %#v", marker)
	}
	journal := h.app.repl.service.journal
	first := journal.get(req.Source, req.Job)
	if first.Owner != *marker || first.Pending || first.Status.State != rmWatching || len(first.History) != 1 {
		t.Fatalf("service claim %#v", first)
	}
	if err = a.setMonitorOwner(rmOwnerChange{Owner: *marker}); err != nil {
		t.Fatal("idempotent source replay", err)
	}
	info, err := target.Info(ctx)
	if err != nil || info.MonitorVersion != rmProtocol || len(info.Monitors) != 1 {
		t.Fatal("service info", err, info.MonitorProblem)
	}
	row := replAgentRow{ID: "second-console", Thumbprint: pin, Live: replAgentLive{Reachable: true, Checked: time.Now()}}
	paired := replTargetRow{Thumbprint: receiver.Thumbprint(), Live: replTargetLive{Reachable: true, Checked: time.Now(), Info: &info}}
	b := rmBackgroundFor(row, owned, paired, true, time.Now())
	local := rmView{Settings: rmDefaults(row.ID, req.Job), CanFailNow: true}
	b.present(&local, time.Now())
	if !b.Owned || !b.Available || local.CanFailNow || !strings.Contains(local.Summary, "Target Service") {
		t.Fatal("second console did not defer", b, local)
	}
	// Simulate the interruption after the agent saved a new generation but
	// before the receiver acknowledged it. Restart with no console present.
	h.Stop()
	receiver.Stop()
	req.Expected = marker.ID
	req.Enable = true
	next, err := rmPrepareChange(first, req, owned, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = journal.commit(next); err != nil {
		t.Fatal(err)
	}
	if err = a.setMonitorOwner(rmOwnerChange{Expected: req.Expected, Owner: next.Owner}); err != nil {
		t.Fatal(err)
	}
	h2, receiver2, client := start()
	j2 := h2.app.repl.service.journal
	var restored rmServiceRecord
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		restored = j2.get(req.Source, req.Job)
		if !restored.Pending && restored.Owner == next.Owner && restored.Status.State == rmWatching {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if restored.Pending || restored.Owner != next.Owner || len(restored.History) != 2 {
		t.Fatalf("lost-response recovery %#v", restored)
	}
	if code, _ := post(client, req); code != http.StatusConflict {
		t.Fatal("old control replay allowed", code)
	}
	req.Action, req.Expected = "stop", next.Owner.ID
	if code, raw := post(client, req); code != http.StatusOK {
		t.Fatalf("stop %d %s", code, raw)
	}
	stopped := j2.get(req.Source, req.Job)
	if stopped.watching() || stopped.Owner.Generation != 3 || *a.Jobs()[0].Status.Monitor != stopped.Owner {
		t.Fatal("stop incomplete", stopped)
	}
	if err = a.setMonitorOwner(rmOwnerChange{Expected: marker.ID, Owner: next.Owner}); err == nil {
		t.Fatal("old generation reactivated")
	}
	// Losing the receiver must not leave a permanent lock on the source.
	// Revoke its assignment through the paired agent, then bring it back.
	req.Action, req.Expected = "enable", stopped.Owner.ID
	if code, raw := post(client, req); code != http.StatusOK {
		t.Fatalf("re-enroll %d %s", code, raw)
	}
	active := j2.get(req.Source, req.Job)
	sourceView := a.Jobs()[0]
	if active.Pending || !active.Owner.Active || active.Owner.Generation != 4 {
		t.Fatal("missing second assignment", active)
	}
	offline := rmObservation{row: replAgentRow{ID: active.Settings.Agent}, plan: &vsPlan{Job: req.Job, Agent: active.Settings.Agent, Pairs: []vsPair{{Letter: "C", Dest: "D:"}}}}
	if h2.app.repl.service.validate(active, offline) == "" {
		t.Fatal("a changed target plan was ignored while the source was unavailable")
	}
	h2.Stop()
	receiver2.Stop()
	unavailable := rmBackgroundFor(row, sourceView, replTargetRow{}, false, time.Now())
	if !unavailable.SourceStop || unavailable.Available {
		t.Fatal("lost service cannot be stopped at source", unavailable)
	}
	agentClient, err := newReplAgentClient(link.Address, pin, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rmStopAtSource(ctx, agentClient, sourceView, marker.ID); err == nil {
		t.Fatal("accepted stale release")
	}
	release, err := rmStopAtSource(ctx, agentClient, sourceView, active.Owner.ID)
	if err != nil || release.Generation != 5 || release.Active || *a.Jobs()[0].Status.Monitor != release {
		t.Fatal("source release", release, err)
	}
	if _, err = rmStopAtSource(ctx, agentClient, sourceView, active.Owner.ID); err == nil {
		t.Fatal("replayed assignment release")
	}
	h3, _, _ := start()
	service := h3.app.repl.service
	service.check(service.journal.get(req.Source, req.Job))
	retired := service.journal.get(req.Source, req.Job)
	if retired.watching() || retired.Owner != release || retired.Status.State != rmNotWatched ||
		retired.History[len(retired.History)-1].Kind != "stopped" {
		t.Fatal("old service resumed after offline release", retired)
	}
	req.Expected, req.Enable = release.ID, true
	if rebuilt, err := rmPrepareChange(rmServiceRecord{}, req, a.Jobs()[0], nil, time.Now()); err != nil || rebuilt.Owner.Generation != 6 {
		t.Fatal("unable to enroll a replacement service after release", err, rebuilt)
	}
	if len(platform.stopped) != 0 || platform.shutdown != 0 || a.Jobs()[0].Status.Rounds != 0 {
		t.Fatal("monitor changed the workload")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "Replication", "service-monitors.json"))
	if err != nil || bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte(id.Code)) || bytes.Contains(raw, []byte("APP01-disk")) {
		t.Fatal("monitor file included private data", err)
	}
}

func TestRecoveryMixedJobAcrossConsoleAndService(t *testing.T) {
	now := time.Now().UTC()
	job, req, _ := rmFixture(now)
	job.Status.RecoveryPoint = now.Add(-time.Minute)
	job.Status.RoundSeq, job.Status.Consistent = 1, true
	job.Status.Checkpoint = &replDiskCheckpoint{Job: req.Job, Source: req.Source, Identity: replCopyIdentity(job.Spec),
		Received: 1, Durable: 1, Applied: 1, Sequence: 1, Members: 1, Point: job.Status.RecoveryPoint, Finished: now, Verified: job.Status.RecoveryPoint, VerifiedSequence: 1}
	local := &vsPlan{Agent: req.Agent, Job: req.Job, Pairs: []vsPair{{Letter: "D", Dest: "E:", State: "done", LastOK: now.Add(-5 * time.Minute), LastPass: now.Add(-5 * time.Minute)}}}
	app := &application{}
	app.volsync.loaded, app.volsync.plan = true, local
	info := &replTargetInfo{MonitorVersion: rmProtocol}
	app.repl.localTarget = replTargetRow{Thumbprint: req.Target, Live: replTargetLive{Reachable: true, Checked: now, Info: info}}
	rows := []replAgentRow{{ID: req.Agent, Thumbprint: req.Source, Live: replAgentLive{Reachable: true, Observed: now, Checked: now, Jobs: []replJobView{job}}}}
	check := func(wantAge int64, available bool) {
		t.Helper()
		summary := replSummary{}
		app.decorateRecovery(rows, &summary, now)
		v := rows[0].Live.Jobs[0]
		input := app.recoveryInput(req.Agent, v, true, now, now)
		bg := app.rmBackground(rows[0], v, now)
		if v.Recovery == nil || v.Recovery.AgeSeconds != wantAge || v.Recovery.VerifiedCurrent ||
			(input.TargetProblem == "") != available || bg.Available != available || (summary.Healthy == 1) != available {
			t.Fatalf("recovery %#v readiness %q alerts %#v summary %#v", v.Recovery, input.TargetProblem, bg, summary)
		}
	}
	check(-1, false)
	info.VolSyncPlan = local
	check(300, true)
	other := *local
	other.Agent = "other"
	info.VolSyncPlan = &other
	check(-1, false)
}

func TestFailoverStopsWhenSourceReturnsBeforeNextBeat(t *testing.T) {
	now := time.Now().UTC()
	job, req, _ := rmFixture(now)
	s := rmDefaults(req.Agent, req.Job)
	row := replAgentRow{ID: req.Agent, Thumbprint: req.Source, Live: replAgentLive{Observed: now.Add(-time.Hour)}}
	st := rmStatus{State: rmDown, LastCheck: now.Add(-2 * time.Second)}
	app := &application{}
	if hold := app.rmConfirmHold(row, job, st, s, now); hold != "" {
		t.Fatal(hold)
	}
	if ok, _ := rmCanFailNow(st, s, job, rmKindHyperV, ""); !ok {
		t.Fatal("a confirmed manual recovery should still be possible")
	}
	row.Live.Reachable = true
	if hold := app.rmConfirmHold(row, job, st, s, now); hold == "" {
		t.Fatal("kept the button active on a reachable source")
	}
	row.Live.Observed, row.Live.Reachable = now.Add(-time.Second), false
	if hold := app.rmConfirmHold(row, job, st, s, now); hold == "" {
		t.Fatal("lost a short reconnection between checks")
	}
	row.Live.Observed = now.Add(-time.Hour)
	if hold := app.rmConfirmHold(row, job, st, s, now.Add(10*time.Minute)); hold == "" {
		t.Fatal("accepted a stale check")
	}
	job.FailedOverAt = now
	if ok, _ := rmCanFailNow(st, s, job, rmKindHyperV, ""); ok {
		t.Fatal("accepted another activation after the console recorded a takeover")
	}
}

func TestBackgroundMonitorNoConsoleAutoAndStaleOwner(t *testing.T) {
	now := time.Now()
	v, c, r := rmFixture(now)
	v.Status.Monitor = &r.Owner
	row := replAgentRow{ID: "other", Thumbprint: c.Source}
	trow := replTargetRow{Thumbprint: c.Target, Live: replTargetLive{Checked: now, Reachable: false, Info: &replTargetInfo{MonitorVersion: rmProtocol, Monitors: []rmServiceRecord{r}}}}
	b := rmBackgroundFor(row, v, trow, true, now)
	if !b.Owned || b.Available || b.SourceStop || !b.blocksLocal(rmDefaults(row.ID, c.Job)) {
		t.Fatal("lost service re-enabled local monitoring", b)
	}
	app := &application{}
	if app.rmFailover("a", "j", false, "") == nil {
		t.Fatal("missing operator confirmation accepted")
	}
	app.serviceMode = true
	if app.rmFailover("a", "j", true, "") == nil {
		t.Fatal("service allowed to start a copy")
	}
}
