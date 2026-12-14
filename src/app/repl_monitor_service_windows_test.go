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
		client, err := newReplTargetClient("127.0.0.1:"+strconv.Itoa(r.Port()), r.Thumbprint(), r.Code())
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
	if err = target.UpsertSourceLink(ctx, link); err != nil {
		t.Fatal(err)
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
	h2, _, client := start()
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
	if len(platform.stopped) != 0 || platform.shutdown != 0 || a.Jobs()[0].Status.Rounds != 0 {
		t.Fatal("monitor changed the workload")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "Replication", "service-monitors.json"))
	if err != nil || bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte(id.Code)) || bytes.Contains(raw, []byte("APP01-disk")) {
		t.Fatal("monitor file included private data", err)
	}
}

func TestBackgroundMonitorNoConsoleAutoAndStaleOwner(t *testing.T) {
	now := time.Now()
	v, c, r := rmFixture(now)
	v.Status.Monitor = &r.Owner
	row := replAgentRow{ID: "other", Thumbprint: c.Source}
	trow := replTargetRow{Thumbprint: c.Target, Live: replTargetLive{Checked: now, Reachable: false, Info: &replTargetInfo{MonitorVersion: rmProtocol, Monitors: []rmServiceRecord{r}}}}
	b := rmBackgroundFor(row, v, trow, true, now)
	if !b.Owned || b.Available || !b.blocksLocal(rmDefaults(row.ID, c.Job)) {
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
