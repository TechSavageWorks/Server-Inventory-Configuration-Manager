package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Rule 289 (2026-12-16, PCRODBROCNEW): a files-method job's cutover sends no
// disk data, so it must never say every disk was verified, never shut the
// source down before the target's final copy, and its empty rounds must not
// fill the round history every minute.
func TestFilesOnlyCutoverSaysServicesStoppedNotVerified(t *testing.T) {
	agent, platform, clock, receiver, _ := replTestSetup(t)
	agent.shutdownDelay, agent.askedShutdownDelay = 0, 0
	spec := replTestSpec(receiver)
	spec.Disks, spec.FilesOnly, spec.ShutdownAfterCutover = nil, true, true
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	for i := 0; i < 5; i++ {
		agent.Tick()
		replWaitIdle(t, agent, id)
		clock.Add(6 * time.Minute)
	}
	view = replWaitIdle(t, agent, id)
	if view.Status.Rounds != 1 || len(view.Status.RecentRounds) != 0 {
		t.Fatalf("empty rounds were counted or listed: rounds %d, history %d", view.Status.Rounds, len(view.Status.RecentRounds))
	}
	if !strings.Contains(view.Status.Message, "nothing to send") || strings.Contains(view.Status.Message, "Up to date") {
		t.Fatalf("idle message: %q", view.Status.Message)
	}
	logs, _ := agent.Log(id)
	if n := strings.Count(strings.Join(logs, "\n"), "finished in"); n != 0 {
		t.Fatalf("empty rounds were logged %d times", n)
	}
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.State != replStateCutDone || !view.Status.FinalCopyByTarget {
		t.Fatalf("cutover: %+v", view.Status)
	}
	if strings.Contains(view.Status.Message, "Every disk") || !strings.Contains(view.Status.Message, "sent no disk data") {
		t.Fatalf("cutover message: %q", view.Status.Message)
	}
	if n := len(view.Status.RecentRounds); n != 1 || !view.Status.RecentRounds[0].Final || !view.Status.RecentRounds[0].FinalCopyByTarget {
		t.Fatalf("cutover round: %+v", view.Status.RecentRounds)
	}
	logs, _ = agent.Log(id)
	if all := strings.Join(logs, "\n"); strings.Contains(all, "every disk was verified") || !strings.Contains(all, "sent no disk data") {
		t.Fatal(all)
	}
	time.Sleep(50 * time.Millisecond)
	agent.mu.Lock()
	queued := agent.jobs[id].shutdownRequested
	agent.mu.Unlock()
	platform.mu.Lock()
	down := platform.shutdown
	platform.mu.Unlock()
	if queued || down != 0 {
		t.Fatal("the source was shut down before the target's final copy")
	}
}

func TestDiskCutoverStillSaysEveryDiskVerified(t *testing.T) {
	if got := replCutoverDoneMessage(false, false, time.Date(2026, 12, 16, 1, 2, 3, 0, time.UTC)); !strings.HasPrefix(got, "Every disk matches the source as of 2026-12-16 01:02:03 UTC.") {
		t.Fatal(got)
	}
	if got := replCutoverDoneMessage(false, true, time.Time{}); !strings.Contains(got, "final copy of any drive it copies as files") {
		t.Fatal(got)
	}
}

// Incident 2: a cutover asked for while paused never starts on a later
// Resume with nobody driving it; the asking console's own Resume still works.
func TestParkedCutoverOnPausedJobIsDroppedOnLateResume(t *testing.T) {
	agent, _, clock, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.ShutdownAfterCutover = false
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	if err := agent.Action(id, "pause"); err != nil {
		t.Fatal(err)
	}
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStatePaused {
		t.Fatalf("a paused job started its cutover: %s", v.Status.State)
	}
	clock.Add(replParkedCutover + time.Minute)
	if err := agent.Action(id, "resume"); err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	parked := agent.jobs[id].cutover
	agent.mu.Unlock()
	if parked {
		t.Fatal("a late Resume kept the parked cutover")
	}
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	lines, _ := agent.Log(id)
	if view.Status.State == replStateCutDone || !strings.Contains(strings.Join(lines, " "), "was not started") {
		t.Fatalf("after a late resume: %+v", view.Status)
	}
	// The asking console's own Resume, at once, runs it (PR 1045).
	if err := agent.Action(id, "pause"); err != nil {
		t.Fatal(err)
	}
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	clock.Add(5 * time.Second)
	if err := agent.Action(id, "resume"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.State != replStateCutDone {
		t.Fatalf("the asking console's resume did not cut over: %+v", view.Status)
	}
}

func TestPlainPauseNeverStopsACutover(t *testing.T) {
	agent, _, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"pause", "pause-consistent"} {
		if err := agent.Action(id, action); err == nil || !strings.Contains(err.Error(), "Pause anyway") {
			t.Fatalf("%s of a queued cutover: %v", action, err)
		}
	}
	if err := agent.Action(id, "pause-anyway"); err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	job := agent.jobs[id]
	if job.cutover || job.status.State != replStatePaused {
		t.Fatalf("Pause anyway: cutover %v state %s", job.cutover, job.status.State)
	}
	// A running cutover: plain Pause is refused; Pause anyway rolls it back
	// and leaves the job paused.
	stopped := false
	job.status.State, job.stopCutover = replStateCutover, func() { stopped = true }
	agent.mu.Unlock()
	if err := agent.Action(id, "pause"); err == nil || !strings.Contains(err.Error(), "services are stopped") {
		t.Fatalf("plain pause of a running cutover: %v", err)
	}
	if err := agent.Action(id, "pause-anyway"); err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	defer agent.mu.Unlock()
	if !stopped || !job.cancelCutover || !job.pauseAfterRollback {
		t.Fatalf("Pause anyway did not stop the cutover: %v %v %v", stopped, job.cancelCutover, job.pauseAfterRollback)
	}
	job.status.State, job.stopCutover, job.cancelCutover, job.pauseAfterRollback = replStatePaused, nil, false, false
}

// Two consoles: only the one that asked drives the cutover; the other may
// take over once it has gone quiet, measured on the agent's own clock.
func TestOnlyOneConsoleDrivesACutover(t *testing.T) {
	agent, _, clock, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	a, b := "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"
	agent.noteConsole(a, "CONSOLE-A")
	agent.noteConsole(b, "CONSOLE-B")
	if err := agent.actionAs(a, id, "cutover", "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"pause", "resume", "cancel-cutover", "cutover", "take-over-cutover"} {
		err := agent.actionAs(b, id, action, "", time.Time{}, nil)
		if err == nil || !strings.Contains(err.Error(), "CONSOLE-A is running the cutover") {
			t.Fatalf("%s from the other console: %v", action, err)
		}
	}
	if v := agent.JobsFor(b)[0].CutoverOwner; v == nil || v.You || v.Stale || v.Console != "CONSOLE-A" {
		t.Fatalf("owner seen by B: %+v", v)
	}
	if v := agent.JobsFor(a)[0].CutoverOwner; v == nil || !v.You {
		t.Fatalf("owner seen by A: %+v", v)
	}
	clock.Add(replCutoverLease + time.Minute)
	agent.noteConsole(b, "CONSOLE-B")
	if err := agent.actionAs(b, id, "pause", "", time.Time{}, nil); err == nil || !strings.Contains(err.Error(), "Take over") {
		t.Fatalf("stale lease: %v", err)
	}
	if err := agent.actionAs(b, id, "take-over-cutover", "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := agent.actionAs(a, id, "cancel-cutover", "", time.Time{}, nil); err == nil || !strings.Contains(err.Error(), "CONSOLE-B") {
		t.Fatalf("the old owner still acted: %v", err)
	}
	if err := agent.actionAs(b, id, "cancel-cutover", "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	// With no cutover, no console holds the job.
	if v := agent.JobsFor(a)[0].CutoverOwner; v != nil {
		t.Fatalf("owner after cancel: %+v", v)
	}
	if err := agent.actionAs(a, id, "sync", "", time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
}

// The same over HTTPS: two consoles with their own keys.
func TestSecondConsoleIsRefusedOverTheAgentAPI(t *testing.T) {
	agent, _, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	k1, k2 := replNewAgentKey(), replNewAgentKey()
	cert, thumb, err := replAgentCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server, err := startReplAgentServer("127.0.0.1:0", agent, replAgentConfig{KeyHash: replKeyHash(k1), KeyHashes: []string{replKeyHash(k2)}}, cert, thumb, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	address := "127.0.0.1:" + strconv.Itoa(server.Port())
	one, err := newReplAgentClient(address, thumb, k1)
	if err != nil {
		t.Fatal(err)
	}
	two, err := newReplAgentClient(address, thumb, k2)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := one.Action(ctx, id, "cutover"); err != nil {
		t.Fatal(err)
	}
	if err := two.Action(ctx, id, "pause-anyway"); err == nil || !strings.Contains(err.Error(), "is running the cutover") {
		t.Fatalf("second console: %v", err)
	}
	jobs, err := two.Jobs(ctx)
	if err != nil || len(jobs.Jobs) != 1 || jobs.Jobs[0].CutoverOwner == nil || jobs.Jobs[0].CutoverOwner.You {
		t.Fatalf("jobs for the second console: %+v %v", jobs.Jobs, err)
	}
	if err := one.Action(ctx, id, "cancel-cutover"); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleDelayIsCountedOnTheAgentClock(t *testing.T) {
	got := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if at := replScheduleFromDelay(got, 3600); !at.Equal(got.Add(time.Hour)) {
		t.Fatal(at)
	}
	if at := replScheduleFromDelay(got, 1<<40); at.Sub(got) > 401*24*time.Hour {
		t.Fatal(at)
	}
}

func TestPauseGuardOnTheConsole(t *testing.T) {
	if m := replPauseGuard(asActPause, replStateCutover, false); m == nil || m.Fix == nil || m.Fix.Action != "pause-anyway" {
		t.Fatalf("%+v", m)
	}
	if m := replPauseGuard(asActResume, replStatePaused, true); m == nil {
		t.Fatal("resume during a live cutover here was allowed")
	}
	if m := replPauseGuard(asActPause, replStateCutDone, false); m == nil {
		t.Fatal("pause of a cut-over job was allowed")
	}
	if m := replPauseGuard("pause-anyway", replStateCutover, false); m != nil {
		t.Fatal(m)
	}
	if m := replPauseGuard(asActPause, replStateIdle, false); m != nil {
		t.Fatal(m)
	}
	if m := replPauseGuard("sync", replStateCutover, true); m != nil {
		t.Fatal(m)
	}
}
