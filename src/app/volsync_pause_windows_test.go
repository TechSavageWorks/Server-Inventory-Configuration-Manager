//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"
)

type pauseTestSource struct {
	asFakeAgent
	jobs   []replJobView
	err    error
	onRead func()
}

func (s *pauseTestSource) Jobs(context.Context) (replAgentJobs, error) {
	if s.onRead != nil {
		s.onRead()
	}
	return replAgentJobs{Jobs: s.jobs}, s.err
}

func pauseTestApp(t *testing.T) (*application, *pauseTestSource) {
	t.Helper()
	a := &application{serviceMode: true}
	a.update.appDataRoot = t.TempDir()
	a.volsync.loaded = true
	a.volsync.plan = vsTestWatchPlan(time.Now().UTC())
	source := &pauseTestSource{jobs: []replJobView{{Spec: replJobSpec{ID: "j", FilesOnly: true}, Status: replJobStatus{State: replStateIdle}}}}
	a.repl.console = &replConsole{agents: []*replAgentRecord{{ID: "a", key: "test"}}, newClient: func(*replAgentRecord) (replAgentAPI, error) { return source, nil }}
	return a, source
}

func TestVSPauseCancelsCopiesButNotFinalAndInvalidatesQueuedWork(t *testing.T) {
	a, source := pauseTestApp(t)
	ctx := context.Background()
	queued, err := a.vsCheckCopyJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	regular, stop := a.vsRegisterCopyLocked(ctx, "C", false)
	defer stop()
	shadow, stop2 := a.vsRegisterCopyLocked(ctx, "D", false)
	defer stop2()
	final, stop3 := a.vsRegisterCopyLocked(ctx, "E", true)
	defer stop3()
	for _, id := range [][2]string{{"other", "j"}, {"a", "other"}, {"", "j"}, {"a", ""}} {
		if a.vsNotifyPause(id[0], id[1], true) == nil || regular.Err() != nil {
			t.Fatal("mismatched controller stopped a copy")
		}
	}
	if err := a.vsNotifyPause("a", "j", true); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(context.Cause(regular), errVSJobPaused) || !errors.Is(context.Cause(shadow), errVSJobPaused) || final.Err() != nil || queued.allowedLocked(&a.volsync) {
		t.Fatal("incorrect job cancellation or queued admission")
	}
	if a.volsync.plan.Every != 15 || !a.volsync.plan.Watch || !a.volsync.running {
		t.Fatal("pause changed schedule or released a drive early")
	}
	a.vsUnregisterCopyLocked("C")
	a.vsUnregisterCopyLocked("D")
	if !a.volsync.running {
		t.Fatal("lost the final pass")
	}
	a.vsUnregisterCopyLocked("E")
	// An old selection must be harmless even after a fast Resume.
	if err := a.vsNotifyPause("a", "j", false); err != nil {
		t.Fatal(err)
	}
	if queued.allowedLocked(&a.volsync) {
		t.Fatal("an earlier dispatch survived pause and resume")
	}
	if c, err := a.vsCheckCopyJob(ctx); err != nil || !c.allowedLocked(&a.volsync) {
		t.Fatal("resume did not allow new work", err)
	}
	source.onRead = func() {
		if err := a.vsNotifyPause("a", "j", true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.vsCheckCopyJob(ctx); !errors.Is(err, errVSJobChanged) || !a.volsync.plan.Paused {
		t.Fatal("a stale source reply lifted a newer pause", err)
	}
}

func TestVSPauseSurvivesRestartAndBlocksAllOrdinaryTriggers(t *testing.T) {
	a, source := pauseTestApp(t)
	plan := a.volsync.plan
	now := time.Now().UTC()
	plan.Pairs = append(plan.Pairs, vsPair{Letter: "C", System: true, Dest: t.TempDir(), LastPass: now.Add(-17 * time.Minute)}, vsPair{Letter: "E", Dest: t.TempDir(), LastPass: now.Add(-11 * time.Minute), SnapMissed: true}, vsPair{Letter: "F", Dest: t.TempDir(), Resume: true})
	if !vsDue(plan.Pairs[1], 15, now) || !vsSnapRetryDue(plan.Pairs[2], true, now) || !vsDue(plan.Pairs[3], 0, now) || !vsWatchCandidate(plan, plan.Pairs[0], now) {
		t.Fatal("fixture lacks a due schedule, retry, restart or quick copy")
	}
	// Simulate a pause on a different console with no direct notification.
	source.jobs[0].Status.State = replStatePaused
	for _, filesOnly := range []bool{true, false} {
		source.jobs[0].Spec.FilesOnly = filesOnly
		check, err := a.vsCheckCopyJob(context.Background())
		if !errors.Is(err, errVSJobPaused) || check.allowedLocked(&a.volsync) || vsWatchCandidate(plan, plan.Pairs[0], now) {
			t.Fatal("a paused source authorized a new pass", err)
		}
	}
	restarted := &application{serviceMode: true}
	restarted.update.appDataRoot = a.update.appDataRoot
	restarted.repl.console = a.repl.console
	saved := restarted.vsPlanCopy()
	if saved == nil || !saved.Paused || saved.Every != 15 || !saved.Watch || saved.Pairs[0].Journal != plan.Pairs[0].Journal {
		t.Fatal("lost pause, interval, watch or journal")
	}
	source.err = errors.New("offline")
	if _, err := restarted.vsCheckCopyJob(context.Background()); err == nil || !restarted.volsync.plan.Paused {
		t.Fatal("lost pause on failed recheck")
	}
	source.err = nil
	source.jobs[0].Spec.ID = "other"
	if _, err := restarted.vsCheckCopyJob(context.Background()); err == nil {
		t.Fatal("missing job authorized a new copy")
	}
	source.jobs[0].Spec.ID = "j"
	source.jobs[0].Status.State = replStateIdle
	c, err := restarted.vsCheckCopyJob(context.Background())
	if err != nil || !c.allowedLocked(&restarted.volsync) || !vsWatchCandidate(restarted.volsync.plan, plan.Pairs[0], now) {
		t.Fatal("did not recover after Resume", err)
	}
	restarted.volsync.plan.Job = ""
	source.err = errors.New("offline")
	if c, err := restarted.vsCheckCopyJob(context.Background()); err != nil || !c.allowedLocked(&restarted.volsync) {
		t.Fatal("standalone drive copies were blocked", err)
	}
}

func TestVSPauseKeepsLastGoodPassAndQuickCursor(t *testing.T) {
	a, _ := pauseTestApp(t)
	a.serviceMode = false
	plan := a.vsPlanCopy()
	p := plan.Pairs[0]
	calls := 0
	fn := func(ctx context.Context, _ *vsPlan, _ vsPair, _ vsSelection, _, _ string) (vsDeltaCounts, error) {
		calls++
		if err := a.vsNotifyPause("a", "j", true); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(context.Cause(ctx), errVSJobPaused) {
			t.Fatal("quick copy still running")
		}
		return vsDeltaCounts{files: 1, wire: 42}, nil
	}
	for i := 0; i < 2; i++ {
		a.vsWatchApply(context.Background(), plan, p, vsSelection{quick: true, files: []vsChange{{"test", 1, false}}}, 200, vsWatchStatus{Mode: "pending", Pending: 1}, fn)
	}
	q := a.volsync.plan.Pairs[0]
	if calls != 1 || q.Journal != p.Journal || a.volsync.running || q.WatchStatus == nil || q.WatchStatus.Mode != "waiting" {
		t.Fatal("paused quick batch advanced or retried", calls, q)
	}
	q.State, q.SnapNow, q.Rate = "running", &vsSnapNow{Files: 3}, 10000000
	vsRestorePausedPair(&q, p)
	if !q.Resume || q.State != "waiting" || q.Error != "" || q.SnapNow != nil || q.Rate != 0 || q.LastOK != p.LastOK || q.LastPass != p.LastPass || q.ErrorCount != 0 {
		t.Fatal("pause recorded as success/failure or discarded progress", q)
	}
	refreshed := vsMergeReadPlan(a.volsync.plan, plan.Source, "", plan.Agent, plan.Job, []vsPair{p}, time.Now())
	if !refreshed.Paused || !vsFinalizeReadPlan(a.volsync.plan, refreshed, nil).Paused {
		t.Fatal("refresh lifted pause")
	}
	if vsSetWatch(refreshed, "bind", "a", "other", nil) != "" || refreshed.Paused {
		t.Fatal("unrelated job inherited pause")
	}
}

type pauseTestTarget struct {
	replTargetAPI
	app   *application
	old   bool
	calls int
}

func (t *pauseTestTarget) Info(context.Context) (replTargetInfo, error) {
	return replTargetInfo{OK: true, VolSyncPlan: t.app.vsPlanCopy()}, nil
}
func (t *pauseTestTarget) Proxy(_ context.Context, method, path, query string, body []byte) (int, string, []byte, error) {
	t.calls++
	var r struct{ Action, Agent, Job string }
	if method != http.MethodPost || path != "volsync" || query != "" || json.Unmarshal(body, &r) != nil || (r.Action != "pause-job" && r.Action != "resume-job") {
		return 400, "", nil, errors.New("unscoped request")
	}
	if t.old {
		return 200, "", []byte("{\"ok\":true}"), nil
	}
	err := t.app.vsNotifyPause(r.Agent, r.Job, r.Action == "pause-job")
	data, _ := json.Marshal(map[string]any{"ok": err == nil, "job": r.Job})
	return 200, "", data, err
}

func TestVSPausePairedReceiverRequiresMatchingAcknowledgement(t *testing.T) {
	a, _ := pauseTestApp(t)
	target := &pauseTestTarget{app: a}
	ctx := context.Background()
	if ok, err := notifyBoundTarget(ctx, target, "wrong", "j", true); ok || err != nil || target.calls != 0 {
		t.Fatal("another plan was contacted")
	}
	for _, pause := range []bool{true, false} {
		if ok, err := notifyBoundTarget(ctx, target, "a", "j", pause); !ok || err != nil || a.volsync.plan.Paused != pause {
			t.Fatal("target did not follow job", err)
		}
	}
	target.old = true
	if ok, err := notifyBoundTarget(ctx, target, "a", "j", true); !ok || err == nil {
		t.Fatal("older target falsely confirmed pause")
	}
}

func TestVSPauseThroughBulkAndSingleJobActions(t *testing.T) {
	a, source := pauseTestApp(t)
	ctx := context.Background()
	a.repl.console.live = map[string]*replAgentLive{"a": {Reachable: true, Jobs: source.jobs}}
	a.repl.targets = &replTargetConsole{}
	source.failing = true
	if err := a.replCopyAction(ctx, source, "a", "j", asActPause); err == nil || a.volsync.plan.Paused {
		t.Fatal("agent refusal changed the file plan")
	}
	source.failing = false
	copyCtx, stop := a.vsRegisterCopyLocked(ctx, "D", false)
	defer stop()
	runner := &asRunner{jobs: asFakeJobs{"a": &source.asFakeAgent}, copyAction: a.replCopyAction}
	rows := []asRow{{Key: "key", Kind: asKindJob, Agent: "a", Job: "j", Actions: []string{asActPause}}}
	results := runner.Run(ctx, asBulkRequest{Action: asActPause, Keys: []string{"key"}}, rows, nil)
	if len(results) != 1 || !a.volsync.plan.Paused || !errors.Is(context.Cause(copyCtx), errVSJobPaused) {
		t.Fatal("bulk pause missed the target", results)
	}
	if err := a.replCopyAction(ctx, source, "a", "j", asActResume); err != nil || a.volsync.plan.Paused {
		t.Fatal("job resume did not reach the same plan", err)
	}
}

// Rule 395: without a password an ordinary copy does not start, and the drive
// is not marked failed, which would block the cutover.
func TestNoCopyStartsWithoutThePassword(t *testing.T) {
	a, _ := pauseTestApp(t)
	a.volsync.plan.User = `SOURCE\admin`
	before := a.volsync.plan.Pairs[0]
	check, err := a.vsCheckCopyJob(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a.vsRunCheckedPasses([]string{"D"}, false, "scheduled", &check)
	if p := a.volsync.plan.Pairs[0]; p.State != before.State || p.Error != "" || !p.RetryAt.IsZero() || a.volsync.running || a.volsync.lastErr != "" {
		t.Fatalf("%+v %s", p, a.volsync.lastErr)
	}
	if a.vsCanSignInLocked(a.volsync.plan) {
		t.Fatal("no password counts as one")
	}
	a.volsync.password = "test"
	if !a.vsCanSignInLocked(a.volsync.plan) {
		t.Fatal("a held password does not count")
	}
}

type syncTestTarget struct {
	replTargetAPI
	plan   *vsPlan
	status int
	reply  string
	sent   []string
}

func (t *syncTestTarget) Info(context.Context) (replTargetInfo, error) {
	return replTargetInfo{OK: true, VolSyncPlan: t.plan}, nil
}
func (t *syncTestTarget) Proxy(_ context.Context, method, path, _ string, body []byte) (int, string, []byte, error) {
	t.sent = append(t.sent, method+" "+path+" "+string(body))
	return t.status, "", []byte(t.reply), nil
}

// Rule 482: the bulk Sync now asks the target for the job's own drives, only
// when one is there to copy, and passes a refusal on.
func TestDriveSyncAsksTheTargetForThisJobOnly(t *testing.T) {
	a, _ := pauseTestApp(t)
	ctx := context.Background()
	target := &syncTestTarget{plan: a.volsync.plan, status: http.StatusOK, reply: `{"ok":true}`}
	target.plan.Pairs[0].Dest, target.plan.Pairs[0].State, target.plan.Pairs[0].FinalOK = `E:\\`, "failed", false
	if started, err := syncBoundTarget(ctx, target, "a", "other"); started || err != nil || len(target.sent) != 0 {
		t.Fatal("another job's drives were asked for", err)
	}
	if started, err := syncBoundTarget(ctx, target, "a", "j"); !started || err != nil || len(target.sent) != 1 || target.sent[0] != `POST volsync {"action":"sync","agent":"a","job":"j"}` {
		t.Fatal("the target was not asked", err, target.sent)
	}
	target.status, target.reply = http.StatusBadRequest, `{"ok":false,"error":"Type the password again."}`
	if started, err := syncBoundTarget(ctx, target, "a", "j"); started || err == nil || err.Error() != "Type the password again." {
		t.Fatal("a refusal was lost", err)
	}
	target.plan.Pairs[0].State = "running"
	if started, err := syncBoundTarget(ctx, target, "a", "j"); started || err != nil || len(target.sent) != 2 {
		t.Fatal("a drive that is copying was asked for again", err)
	}
}
