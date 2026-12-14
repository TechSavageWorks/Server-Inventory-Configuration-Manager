//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

// Join the actual coordinator, paired source transport, source restart,
// target request handler, persisted target and interrupted provider. The
// provider and hardware inventory are fixtures throughout.
func TestNativePairedMigrationLostReplyRestartAndReturn(t *testing.T) {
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
		server, err = startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, thumb, "test")
		if err != nil {
			t.Fatal(err)
		}
		client, err = newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), thumb, key)
		if err != nil {
			t.Fatal(err)
		}
	}
	connect()
	defer func() { server.Stop() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	x := newNativeLab()
	x.c.now = func() time.Time { return time.Now().UTC() }
	x.r.Job = job.Spec.ID
	x.s.Target.Plan.Job = job.Spec.ID
	x.s.Target.Pin = vmNormalizeThumbprint(recv.Thumbprint())
	root := t.TempDir()
	target := nativeTestTarget(root, x.s.Target.Plan)
	x.c.read = func(ctx context.Context) (nativeSnapshot, error) {
		jobs, err := client.Jobs(ctx)
		if err != nil {
			return nativeSnapshot{}, err
		}
		if len(jobs.Jobs) != 1 {
			return nativeSnapshot{}, errors.New("lost the paired file job")
		}
		x.s.Job = jobs.Jobs[0]
		x.s.Target.Plan = target.vsPlanCopy()
		return x.s, nil
	}
	x.c.source = func(ctx context.Context, change nativeTransition) error { return client.nativePause(ctx, change) }
	x.c.target = func(ctx context.Context, change nativeTransition) error {
		w := nativeTestPost(target, change, true)
		if w.Code != http.StatusOK {
			return errors.New(w.Body.String())
		}
		return nil
	}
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
	target = nativeTestTarget(root, nil)
	x.c.reviews = &nativeReviews{}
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
	x.must(t, "review-return")
	if v = x.must(t, "return"); v.Held || v.State != "files" || x.starts != 1 || x.detaches != 1 {
		t.Fatal("handoff", v)
	}
	target = nativeTestTarget(root, nil)
	after, err := x.c.read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := after.Target.Plan
	if after.Job.Status.Native != nil || after.Job.Status.State != replStatePaused || saved == nil || saved.Native != nil || !saved.Paused || !saved.Pairs[1].LastOK.IsZero() || saved.Pairs[1].WatchStatus != nil {
		t.Fatal("did not leave a paused job needing a full comparison")
	}
	if err = client.Action(ctx, x.r.Job, "resume"); err != nil {
		t.Fatal(err)
	}
	if err = target.vsNotifyPause(x.r.Agent, x.r.Job, false); err != nil || target.vsPlanCopy().Paused {
		t.Fatal("explicit Resume failed", err)
	}
}
