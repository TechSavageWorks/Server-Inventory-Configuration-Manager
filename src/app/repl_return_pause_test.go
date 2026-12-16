package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGuidedReturnPause(t *testing.T) {
	_, normal, _, _ := returnFixture(t)
	normal.Receiver.Code = strings.Repeat("A", 20)
	returnOK(t, validateReplSpec(&normal, nil))
	normal.ReviewOnInterrupt = true
	returnRefuse(t, validateReplSpec(&normal, nil))
	for _, state := range []string{replStateSyncing, replStateCutover, replStateError, replStateIdle, replStatePaused, replStateCutDone} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			saved := replSavedJob{
				Spec:   replJobSpec{ID: "reverse", ReturnID: "rv-order", ReviewOnInterrupt: true},
				Status: replJobStatus{State: state, Consistent: true, Rounds: 2, BootReceipt: "old", RecoveryPoint: time.Now(), ReturnPause: nativeHash("old")},
			}
			returnOK(t, os.WriteFile(filepath.Join(dir, "jobs.json"), []byte(returnJSON(replSaved{Jobs: []replSavedJob{saved}})), 0600))
			a, err := newReplAgent(dir, &replFakePlatform{})
			returnOK(t, err)
			defer a.Stop()
			a.noteUncleanStop("test")
			a.Tick()
			v := a.Jobs()[0]
			if state == replStateCutDone {
				returnRefuse(t, a.Action(v.Spec.ID, "shutdown"))
				returnRefuse(t, a.Action(v.Spec.ID, "rollback"))
				if v.Status.State != state || v.Status.BootReceipt != "old" {
					t.Fatal("changed a completed handoff")
				}
				return
			}
			if v.Status.State != replStatePaused || !strings.Contains(v.Status.Message, "reconcile") || v.Status.Consistent || !v.Status.NextRun.IsZero() || v.Status.BootReceipt != "" || !recoveryDigest(v.Status.ReturnPause) || v.Status.ReturnPause == saved.Status.ReturnPause {
				t.Fatal("agent restart left a usable copy or old approval", v.Status.Message)
			}
			id := v.Spec.ID
			for _, action := range []string{"pause-consistent", "sync", "resume", "verify-copy", "rescan", "shutdown", "rollback", "finish-by-hand", "delete"} {
				returnRefuse(t, a.Action(id, action))
			}
			returnRefuse(t, a.reviewedAction(id, "cutover", "", time.Time{}, &rvCutoverApproval{Operation: v.Spec.ReturnID, Revision: rvRevision(v.Spec), Frozen: time.Now()}))
			q := rvResumeApproval{Job: id, Operation: v.Spec.ReturnID, Revision: rvRevision(v.Spec), Pause: v.Status.ReturnPause, Review: nativeHash("review"), Approved: time.Now().UTC()}
			for _, change := range []func(*rvResumeApproval){
				func(p *rvResumeApproval) { p.Operation = "rv-other" },
				func(p *rvResumeApproval) { p.Job = "other" },
				func(p *rvResumeApproval) { p.Revision = nativeHash("other") },
				func(p *rvResumeApproval) { p.Pause = saved.Status.ReturnPause },
				func(p *rvResumeApproval) { p.Pause = "" },
				func(p *rvResumeApproval) { p.Review = "" },
				func(p *rvResumeApproval) { p.Approved = p.Approved.Add(-2 * time.Minute) },
				func(p *rvResumeApproval) { p.Approved = p.Approved.Add(time.Minute) },
			} {
				bad := q
				change(&bad)
				returnRefuse(t, a.resumeReturn(bad))
			}
			// A failed durable transition must not arm the scheduler.
			a.dir = filepath.Join(dir, "unavailable")
			returnRefuse(t, a.resumeReturn(q))
			a.dir = dir
			if a.Jobs()[0].Status.State != replStatePaused {
				t.Fatal("resumed without saving")
			}
			returnOK(t, a.resumeReturn(q))
			returnRefuse(t, a.resumeReturn(q))
			v = a.Jobs()[0]
			if v.Status.State != replStateIdle || v.Status.Consistent || v.Status.ReturnPause != "" || !v.Status.RescanNext {
				t.Fatal("resume skipped disk comparison")
			}
		})
	}
}

func TestGuidedReturnResumeOnce(t *testing.T) {
	a, err := newReplAgent(t.TempDir(), &replFakePlatform{})
	returnOK(t, err)
	defer a.Stop()
	j := &replJob{spec: replJobSpec{ID: "reverse", ReturnID: "rv-order", ReviewOnInterrupt: true}}
	a.jobs[j.spec.ID] = j
	j.pauseReturn("Disconnected.")
	key := replNewAgentKey()
	cert, pin, err := replAgentCertificate(t.TempDir())
	returnOK(t, err)
	server, err := startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, pin, "test")
	returnOK(t, err)
	defer server.Stop()
	c, err := newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), pin, key)
	returnOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jobs, err := c.Jobs(ctx)
	returnOK(t, err)
	v := jobs.Jobs[0]
	q := rvResumeApproval{Job: v.Spec.ID, Operation: v.Spec.ReturnID, Revision: rvRevision(v.Spec), Pause: v.Status.ReturnPause, Review: nativeHash("review"), Approved: time.Now().UTC()}
	var wg sync.WaitGroup
	replies := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); replies <- c.resumeReturn(ctx, q) }()
	}
	wg.Wait()
	if first, second := <-replies, <-replies; (first == nil) == (second == nil) {
		t.Fatalf("resume replies %v, %v", first, second)
	}
	returnOK(t, c.Action(ctx, v.Spec.ID, "pause"))
	returnRefuse(t, c.resumeReturn(ctx, q))
	if a.Jobs()[0].Status.ReturnPause == q.Pause {
		t.Fatal("previous approval survived a later interruption")
	}
}
