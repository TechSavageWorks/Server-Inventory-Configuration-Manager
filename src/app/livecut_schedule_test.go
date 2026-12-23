package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 386: the time is kept by the computer with the drive plan, survives a
// restart and is dropped whole.
func TestATimedLiveCutoverIsKept(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	plan := &vsPlan{Shutdown: true}
	path := lcTimeFile(t.TempDir())
	if got, err := lcTimeLoad(path); got != nil || err != nil {
		t.Fatal(got, err)
	}
	if _, err := lcTimeNew(plan, "a", "j", now.Add(-time.Hour), now, ""); err == nil {
		t.Fatal("a time in the past was taken")
	}
	if _, err := lcTimeNew(&vsPlan{}, "a", "j", now.Add(time.Hour), now, ""); err == nil || !strings.Contains(err.Error(), "Shut down source server") {
		t.Fatal("nobody would shut the old server down", err)
	}
	set, err := lcTimeNew(plan, "a", "j", now.Add(time.Hour), now, "all")
	if err != nil {
		t.Fatal(err)
	}
	if err := lcTimeSave(path, set); err != nil {
		t.Fatal(err)
	}
	got, err := lcTimeLoad(path)
	if err != nil || !got.Waiting() || !got.For("a", "j") || got.For("a", "other") || !got.At.Equal(set.At) || got.Verify != "all" {
		t.Fatal(got, err)
	}
	got.Missed = now
	if got.Waiting() {
		t.Fatal("a missed time still waits")
	}
	for i := 0; i < 2; i++ {
		if err := lcTimeSave(path, nil); err != nil {
			t.Fatal(err)
		}
	}
	var none *lcTimed
	if got, _ := lcTimeLoad(path); got != nil || none.Waiting() || none.For("a", "j") {
		t.Fatal(got)
	}
}

func TestATimedLiveCutoverChecksTheCopyFirst(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	set := &lcTimed{Agent: "a", Job: "j", At: now, Set: now.Add(-time.Hour)}
	plan := &vsPlan{Shutdown: true, Pairs: []vsPair{{Letter: "D", Dest: `D:\`, LastOK: now}, {Letter: "E"}}}
	good := replJobStatus{State: replStateIdle, InitialCopyAt: now.Add(-2 * time.Hour), RecoveryPoint: now.Add(-time.Minute)}
	if why, _ := lcTimeWhyNot(set, plan, replJobView{Status: good}, now); why != "" {
		t.Fatal(why)
	}
	for name, change := range map[string]func(*replJobStatus){
		"already": func(s *replJobStatus) { s.State = replStateCutDone },
		"runs":    func(s *replJobStatus) { s.State = replStateCutover },
		"first":   func(s *replJobStatus) { s.InitialCopyAt, s.RecoveryPoint = time.Time{}, time.Time{} },
		"clocks":  func(s *replJobStatus) { s.RecoveryPoint = now.Add(time.Hour) },
		"failed":  func(s *replJobStatus) { s.Failures, s.LastEnd, s.LastError = 1, now.Add(-time.Minute), "disk full." },
	} {
		st := good
		change(&st)
		if why, later := lcTimeWhyNot(set, plan, replJobView{Status: st}, now); !strings.Contains(why, name) || later {
			t.Fatal(name, why, later)
		}
	}
	// Rule 399: the cutover itself resumes a paused job.
	paused := good
	paused.State = replStatePaused
	if why, _ := lcTimeWhyNot(set, plan, replJobView{Status: paused}, now); why != "" {
		t.Fatal(why)
	}
	files := replJobView{Spec: replJobSpec{FilesOnly: true}, Status: replJobStatus{State: replStateIdle}}
	if why, _ := lcTimeWhyNot(set, plan, files, now); why != "" {
		t.Fatal("a job that copies only files has no disk copy to wait for", why)
	}
	// A failure from before the time was set was known then.
	old := good
	old.Failures, old.LastEnd = 1, set.Set.Add(-time.Minute)
	if why, _ := lcTimeWhyNot(set, plan, replJobView{Status: old}, now); why != "" {
		t.Fatal(why)
	}
	if why, _ := lcTimeWhyNot(set, nil, replJobView{Status: good}, now); !strings.Contains(why, "no longer copied") {
		t.Fatal(why)
	}
	plan.Pairs[0].LastOK = time.Time{}
	if why, later := lcTimeWhyNot(set, plan, replJobView{Status: good}, now); !strings.Contains(why, "drive D:") || !later {
		t.Fatal(why, later)
	}
}

// Rule 399: what became of a cutover nobody watched is kept, and its alert is
// sent once, also after a restart.
func TestATimedCutoverThatStoppedIsKeptAndToldOnce(t *testing.T) {
	at := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)
	set := &lcTimed{Agent: "a", Job: "j", At: at, Set: at.Add(-time.Hour)}
	view := lcView{Agent: "a", Job: "j", Error: "The copy round failed."}
	got := lcTimeEnded(set, &view, at.Add(time.Second), at.Add(time.Minute))
	if got == nil || !got.Started || got.Waiting() || !strings.Contains(got.MissedText(), "started and then stopped: The copy round failed.") || !set.Waiting() {
		t.Fatal(got)
	}
	waits := lcView{Agent: "a", Job: "j", Paused: &cutPause{}}
	if got := lcTimeEnded(set, &waits, at, at); got == nil || got.Problem == "" {
		t.Fatal("a cutover that waits for an answer says nothing", got)
	}
	done, other := view, view
	done.Done, other.Job = true, "k"
	if lcTimeEnded(set, &done, at, at) != nil || lcTimeEnded(set, &other, at, at) != nil || lcTimeEnded(set, &view, at.Add(-time.Minute), at) != nil || lcTimeEnded(nil, &view, at, at) != nil {
		t.Fatal("only an unfinished cutover that its time started leaves a note")
	}
	if missed := (&lcTimed{At: at, Missed: at, Problem: "the agent did not answer"}).MissedText(); !strings.Contains(missed, "was not started: the agent did not answer.") || set.MissedText() != "" {
		t.Fatal(missed)
	}
	path := filepath.Join(t.TempDir(), "sub", "told.json")
	for i, want := range []bool{true, false, false} {
		if first, err := lcTimeTellOnce(path, "one", at); first != want || err != nil {
			t.Fatal(i, first, err)
		}
	}
	if first, err := lcTimeTellOnce(path, "two", at.Add(lcTimeToldFor+time.Hour)); !first || err != nil {
		t.Fatal(first, err)
	}
	if first, _ := lcTimeTellOnce(path, "one", at.Add(lcTimeToldFor+time.Hour)); !first {
		t.Fatal("old entries are kept for ever")
	}
}

// Rule 399: an agent whose job is paused at its cutover time resumes it, sends
// a round while the services still run and then cuts over.
func TestAScheduledCutoverResumesAPausedJob(t *testing.T) {
	setup := func() (*replAgent, *replTestClock, string) {
		agent, _, clock, receiver, _ := replTestSetup(t)
		view, err := agent.SaveJob(replTestSpec(receiver))
		if err != nil {
			t.Fatal(err)
		}
		agent.Tick()
		replWaitIdle(t, agent, view.Spec.ID)
		at := clock.Now().Add(time.Hour)
		if err := agent.Action(view.Spec.ID, "pause"); err != nil {
			t.Fatal(err)
		}
		if err := agent.Schedule(view.Spec.ID, &at); err != nil {
			t.Fatal(err)
		}
		agent.Tick()
		if v := replWaitIdle(t, agent, view.Spec.ID); v.Status.State != replStatePaused || v.Status.Rounds != 1 {
			t.Fatal("it was resumed before its time", v.Status)
		}
		return agent, clock, view.Spec.ID
	}
	agent, clock, id := setup()
	clock.Add(time.Hour + time.Second)
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStateIdle || v.Status.Rounds != 2 || v.Spec.CutoverAt == nil {
		t.Fatalf("a round runs first: %+v", v.Status)
	}
	clock.Add(time.Second)
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStateCutDone {
		t.Fatalf("it did not cut over: %+v", v.Status)
	}

	// Long past its time it is dropped, so a later Resume does not cut over.
	agent, clock, id = setup()
	clock.Add(time.Hour + lcTimeGrace + time.Minute)
	agent.Tick()
	v := replWaitIdle(t, agent, id)
	if v.Status.State != replStatePaused || v.Spec.CutoverAt != nil || !strings.Contains(v.Status.Message, "was not started") {
		t.Fatalf("%+v", v.Status)
	}

	// A Pause pressed once the time has come wins.
	agent, clock, id = setup()
	clock.Add(time.Hour + time.Second)
	if err := agent.Action(id, "pause"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStatePaused || v.Spec.CutoverAt != nil {
		t.Fatalf("%+v", v.Status)
	}
}

// Lab, 2026-12-23: after a scheduled cutover the row still offered Cancel
// scheduled cutover, because the target was off and could not say otherwise.
func TestATimeThatHasRunIsNeitherShownNorStartedAgain(t *testing.T) {
	at := time.Date(2026, 12, 23, 5, 42, 0, 0, time.UTC)
	timed := &lcTimed{Agent: "ag", Job: "j", At: at, Set: at.Add(-time.Hour)}
	if timed.Shown(replStateIdle, at.Add(-time.Minute)) == nil || timed.Shown(replStatePaused, at.Add(10*time.Minute)) == nil {
		t.Fatal("a time to come, or one that may still start, is shown")
	}
	for _, state := range []string{replStateCutDone, replStateCutover} {
		if timed.Shown(state, at.Add(time.Minute)) != nil {
			t.Fatal("shown while the job is", state)
		}
	}
	if timed.Shown(replStatePaused, at.Add(time.Hour)) != nil {
		t.Fatal("shown long after it could start")
	}
	missed := *timed
	missed.Missed = at.Add(time.Hour)
	if missed.Shown(replStatePaused, at.Add(9*time.Hour)) == nil || (*lcTimed)(nil).Shown(replStateIdle, at) != nil {
		t.Fatal("a missed time is told until it is cleared")
	}
	began := &lcView{Agent: "ag", Job: "j", Started: at.Add(time.Second), RolledBack: at.Add(5 * time.Minute)}
	if !timed.Ran(began) || missed.Ran(began) || timed.Ran(nil) {
		t.Fatal("a cutover that began uses up its time, also after a rollback")
	}
	if timed.Ran(&lcView{Agent: "ag", Job: "j", Started: at.Add(-2 * time.Hour)}) || timed.Ran(&lcView{Agent: "ag", Job: "other", Started: at}) {
		t.Fatal("an earlier cutover, or another job's, does not")
	}
}
