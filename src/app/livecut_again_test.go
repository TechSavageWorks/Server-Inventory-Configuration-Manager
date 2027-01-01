package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 441, lab cutover 2 (2026-12-24): the old server was started again in
// the seconds after it went off. The cutover took it for one that was still
// shutting down and would have carried on once it was off again.
func TestAnOldServerThatStartsAgainStopsTheCutover(t *testing.T) {
	const agentUp, filesUp = "the agent on 192.0.2.10", "file sharing on 192.0.2.10"
	const old = 9 * time.Hour // how long a Windows that was not restarted runs
	start := time.Date(2026, 12, 24, 0, 57, 26, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		answers func(since time.Duration) string
		awake   func(since time.Duration) time.Duration // 0: not known
		gone    bool
		off     bool // ends as confirmed off
		started bool
		within  time.Duration
	}{
		{name: "started again, its agent answers", gone: true, answers: func(time.Duration) string { return agentUp },
			awake: func(s time.Duration) time.Duration { return s + 5*time.Second }, started: true, within: 5 * time.Second},
		{name: "started so fast that it was never seen off", answers: func(time.Duration) string { return agentUp },
			awake: func(s time.Duration) time.Duration { return s + 5*time.Second }, started: true, within: 5 * time.Second},
		{name: "started again, nothing from its agent", gone: true, answers: func(time.Duration) string { return filesUp }, within: lcOffBackFor + 5*time.Second},
		{name: "one answer while it shuts down", gone: true, off: true, answers: func(s time.Duration) string {
			if s < 8*time.Second {
				return filesUp
			}
			return ""
		}, within: time.Minute},
		{name: "slow to shut down, its agent still answers", gone: true, off: true, answers: func(s time.Duration) string {
			if s < 15*time.Minute {
				return agentUp
			}
			return ""
		}, awake: func(s time.Duration) time.Duration { return old + s }, within: 16 * time.Minute},
		{name: "slow to shut down, never seen off", off: true, answers: func(s time.Duration) string {
			if s < 15*time.Minute {
				return filesUp
			}
			return ""
		}, within: 16 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := start.Add(20 * time.Second) // 20 seconds after the request
			begun := at
			now := func() time.Time { return at }
			w := lcOffWatch{Window: lcOffWait, Every: lcOffEvery, Busy: lcOffBusy, Gone: tc.gone, Now: now, Sleep: func(d time.Duration) { at = at.Add(d) },
				Probe: func() string { return tc.answers(at.Sub(begun)) }}
			w.Restarted = func(what string) (bool, bool) {
				if tc.awake == nil || !strings.Contains(what, "the agent") {
					return false, false
				}
				return lcStartedAgain(tc.awake(at.Sub(begun)), start, at), true
			}
			note, still := lcWaitOffWatch(w)
			if (still == nil) != tc.off || at.Sub(begun) > tc.within {
				t.Fatalf("%q %+v after %s", note, still, at.Sub(begun))
			}
			if still != nil && (!still.Back || still.Started != tc.started || !strings.Contains(still.Error(), "again")) {
				t.Fatalf("%+v: %v", still, still)
			}
		})
	}
	if lcStartedAgain(0, start, start.Add(time.Hour)) || lcStartedAgain(time.Minute, time.Time{}, start) {
		t.Fatal("an agent that does not say it, or a server that was never asked, proves nothing")
	}
}

// Carrying on after that asks first whether the old server was used, also
// when the shutdown step itself never finished, and across a restart here.
func TestACutoverWhoseOldServerCameBackAsksBeforeItCarriesOn(t *testing.T) {
	file, now := filepath.Join(t.TempDir(), "livecut.json"), time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	var r lcRunner
	r.Attach(file, now)
	if err := r.Begin("a1", "j1", lcTestPlan(), now); err != nil {
		t.Fatal(err)
	}
	r.AskShutdown(now)
	r.AskShutdown(now.Add(time.Hour)) // the first request counts
	r.AcceptShutdownAt(now)
	f := &lcOffFake{r: &r, clock: &now, probe: lcAlways("file sharing on 192.0.2.10"), restarted: true}
	r.Run(f, func(string) {}, func() time.Time { return now })
	v := r.View()
	if v.Running || v.Paused != nil || v.Done || !strings.Contains(v.Error, "started again") || lcShutdownSeen(v, "a1", "j1") {
		t.Fatalf("%+v", v)
	}
	r.cameBack(now, false)
	var again lcRunner
	again.Attach(file, now)
	v = again.View()
	if !again.OffFirstAt().Equal(time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)) || !lcShutdownSeen(v, "a1", "j1") {
		t.Fatalf("lost across a restart: %v %+v", again.OffFirstAt(), v)
	}
	if _, why := lcCarriedState(v, "a1", "j1", replStateCutDone, time.Time{}, true); !strings.Contains(why, "started again after its last copy") {
		t.Fatal("it runs, so nothing may carry on:", why)
	}
	if _, why := lcCarriedState(v, "a1", "j1", "", time.Time{}, false); !strings.HasPrefix(why, lcOffStarted) {
		t.Fatal("off again, but it may have been used:", why)
	}
	if _, why := lcCarriedState(v, "a1", "j1", "", time.Time{}, true); why != "" {
		t.Fatal("a person said that it was not used:", why)
	}
}

// A roll back ends the cutover that still runs on the target: nothing is
// prepared or restarted afterwards, whatever becomes of the old server.
func TestARollbackEndsTheRunningCutover(t *testing.T) {
	now := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	var r lcRunner
	if r.StopFor("j1") {
		t.Fatal("nothing runs")
	}
	_ = r.Begin("a1", "j1", lcTestPlan(), now)
	if r.StopFor("other") || r.Stopped() {
		t.Fatal("another job's cutover ended")
	}
	n := 0
	f := &lcOffFake{r: &r, clock: &now}
	f.probe = func() string {
		if n++; n == 3 && !r.StopFor("j1") {
			t.Error("the running cutover was not ended")
		}
		if n > 3 {
			return "" // off again after the roll back
		}
		return "file sharing on 192.0.2.10"
	}
	r.Run(f, func(string) {}, func() time.Time { return now })
	v := r.View()
	if got := strings.Join(f.calls, ","); got != "cutover,drives,shutdown,send" || v.Running || v.Done || v.Paused != nil || n != 3 {
		t.Fatalf("ran %s, %d checks, %+v", got, n, v)
	}
	if !r.rolledBack("", "j1", now) || r.View().RolledBack.IsZero() {
		t.Fatal("not marked as rolled back")
	}
	_ = r.Begin("a1", "j1", lcTestPlan(), now)
	if r.Stopped() {
		t.Fatal("the next cutover must run")
	}
}

// Rule 445: the question how long the old server's Windows runs never holds
// up the checks, also when the network goes away during it.
func TestAskingTheOldAgentNeverHoldsUpTheChecks(t *testing.T) {
	release, asked := make(chan struct{}), 0
	b := &lcBeside{Ask: func() (replJobView, error) {
		if asked++; asked == 2 {
			<-release
		}
		return replJobView{AwakeMs: int64(asked)}, nil
	}}
	at := time.Now()
	if v, when, ok := b.Last(at); !ok || v.AwakeMs != 1 || !when.Equal(at) {
		t.Fatalf("a quick answer counts at once: %+v %v", v, ok)
	}
	begun := time.Now()
	if v, when, ok := b.Last(at.Add(6 * time.Second)); !ok || v.AwakeMs != 1 || !when.Equal(at) {
		t.Fatalf("the earlier answer counts meanwhile, with its own time: %+v %v", v, ok)
	}
	if _, _, ok := b.Last(at.Add(12 * time.Second)); ok {
		t.Fatal("an answer that old no longer counts")
	}
	if took := time.Since(begun); took > 2*time.Second {
		t.Fatalf("waited %s", took)
	}
	close(release)
	for i := 0; i < 200; i++ {
		if v, _, ok := b.Last(at.Add(7 * time.Second)); ok && v.AwakeMs == 2 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the late answer never counted")
}

// The 20 seconds count from when the check beside the preparation found it.
func TestTheTimeItAnswersCountsFromTheFirstAnswer(t *testing.T) {
	at := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	begun := at
	_, still := lcWaitOffWatch(lcOffWatch{Window: lcOffWait, Every: lcOffEvery, Busy: lcOffBusy, Gone: true, BackAt: at.Add(-15 * time.Second),
		Probe: lcAlways("file sharing on 192.0.2.10"), Now: func() time.Time { return at }, Sleep: func(d time.Duration) { at = at.Add(d) }})
	if still == nil || !still.Back || at.Sub(begun) > 8*time.Second {
		t.Fatalf("%+v after %s", still, at.Sub(begun))
	}
}

// What the target knows of itself needs no answer from a person.
func TestARollbackAsksOnlyWhatNobodyKnows(t *testing.T) {
	for _, tc := range []struct {
		name           string
		answering      bool
		v              *lcView
		restore, power bool
		moved          bool
	}{
		{name: "never started, set back", answering: true, v: &lcView{Job: "j", NeverStarted: true}, restore: true},
		{name: "would start as the moved server next", answering: true, v: &lcView{Job: "j", NeverStarted: true, Armed: true}},
		{name: "its cutover still runs", answering: true, v: &lcView{Job: "j", NeverStarted: true, Running: true}},
		{name: "old server off, target still prepared", v: &lcView{Job: "j", NeverStarted: true, Armed: true}},
		{name: "old server off, cutover still runs", v: &lcView{Job: "j", NeverStarted: true, Running: true}},
		{name: "old server off, nothing prepared", v: &lcView{Job: "j", NeverStarted: true}, power: true},
		{name: "may have started", answering: true, v: &lcView{Job: "j", Armed: true}},
		{name: "the target does not answer", answering: true},
		{name: "the moved server answers", answering: true, moved: true, v: &lcView{Job: "j", NeverStarted: true}},
		{name: "another job's record", answering: true, v: &lcView{Job: "k", NeverStarted: true}},
	} {
		st := lmState{Answering: tc.answering, Computer: "OLDSRV", Moved: tc.moved, JobState: replStateCutDone, PowerReady: !tc.answering}
		st.lmSettle(tc.v, "j")
		if got := lmReview("rollback", "", false, st) == ""; tc.answering && got != tc.restore {
			t.Errorf("%s: restoring without an answer allowed: %v", tc.name, got)
		}
		if got := lmReview("power", "", false, st) == ""; !tc.answering && got != tc.power {
			t.Errorf("%s: turning it on without an answer allowed: %v", tc.name, got)
		}
	}
}

// Lab, 2026-12-24: the server was off after 7 seconds and the step took 17. A
// check that ran while it went down heard one port and then waited 4 seconds
// for the silent ones, and the next check came 3 seconds later.
func TestACheckThatHearsAnAnswerDoesNotWaitForSilentPorts(t *testing.T) {
	silent := make(chan struct{})
	defer close(silent)
	ask := func(up bool) bool {
		if !up {
			<-silent
		}
		return up
	}
	began := time.Now()
	if got := lcWhoAnswers([]bool{false, true, false, true}, ask, 200*time.Millisecond); len(got) != 2 {
		t.Fatalf("%d answers", len(got))
	}
	if took := time.Since(began); took < 150*time.Millisecond || took > 3*time.Second {
		t.Fatalf("took %v", took)
	}
	if got := lcWhoAnswers([]int{1, 2, 3}, func(int) bool { return false }, 0); len(got) != 0 {
		t.Fatal("nothing answered, and all three were asked to the end")
	}
}

func TestTheLogSaysWhenTheOldServerLastAnswered(t *testing.T) {
	at := time.Date(2026, 12, 24, 3, 1, 30, 0, time.UTC)
	start, off := at, 7*time.Second
	var line string
	probe := func() string {
		if at.Sub(start) < off {
			at = at.Add(lcAnswerGrace)
			return "RPC on 192.0.2.10"
		}
		at = at.Add(4 * time.Second)
		return ""
	}
	_, still := lcWaitOffWatch(lcOffWatch{Probe: probe, Window: lcOffWait, Every: lcOffEvery, Busy: lcOffBusy, Early: func(time.Time) {},
		Log: func(s string) { line = s }, Sleep: func(d time.Duration) { at = at.Add(d) }, Now: func() time.Time { return at }})
	if took := at.Sub(start); still != nil || took > 13*time.Second {
		t.Fatalf("a server that was off after 7 s took %v: %+v", took, still)
	}
	if !strings.Contains(line, "at 6.0 s for 0.5 s: RPC on 192.0.2.10") || !strings.HasSuffix(line, "for 4.0 s: nothing.") {
		t.Fatal(line)
	}
	var many lcCheckTimes
	for i := 0; i < 40; i++ {
		many.add(time.Duration(i)*time.Second, time.Second, "RPC")
	}
	if s := many.text(); strings.Count(s, "RPC") != 8 || !strings.Contains(s, "(32 more)") || !strings.Contains(s, "at 39.0 s") {
		t.Fatal(s)
	}
}

// Rule 447: Stop the cutover works in every step up to the restart, and says
// no once the restart was given out.
func TestAPersonStopsTheCutoverBeforeTheRestart(t *testing.T) {
	now := time.Date(2026, 12, 24, 3, 27, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	for _, at := range []string{"cutover", "drives", "shutdown", "prepare"} {
		var r lcRunner
		_ = r.Begin("a1", "j1", lcTestPlan(), now)
		if r.Hold("other", now) {
			t.Fatal("another job's cutover was stopped")
		}
		f := &lcHoldFake{r: &r, at: at}
		r.Run(f, func(string) {}, clock)
		v := r.View()
		if !f.held || v.Running || v.Done || v.StopAsked.IsZero() || r.RolledBackNow() || !strings.Contains(v.Error, "Continue the cutover") {
			t.Fatalf("%s: held %v, %+v", at, f.held, v)
		}
		if last := f.calls[len(f.calls)-1]; last != at {
			t.Fatalf("stopped in %s, and then ran %s", at, last)
		}
		if err := r.Begin("a1", "j1", lcTestPlan(), now); err != nil || r.Stopped() || !r.View().StopAsked.IsZero() {
			t.Fatal("it cannot be continued:", err)
		}
	}
	// Rule 676: with the restart left to a person, Prepare is the last part.
	// A stop confirmed during it never ends as finished.
	for _, back := range []bool{false, true} {
		plan := lcTestPlan()
		plan.Restart = false
		var r lcRunner
		_ = r.Begin("a1", "j1", plan, now)
		f := &lcHoldFake{r: &r, at: "prepare", back: back}
		var said []string
		r.Run(f, func(s string) { said = append(said, s) }, clock)
		v := r.View()
		last := v.Steps[len(v.Steps)-1]
		if !f.held || v.Running || v.Done || r.RolledBackNow() != back || last.State != "failed" || last.Detail != r.StopWhy().Error() || lcWaitsForRestart(v) {
			t.Fatalf("stopped in the last part (roll back %v): %+v", back, v)
		}
		if strings.Contains(strings.Join(said, "\n"), lcFinishedText(v.Steps)) {
			t.Fatalf("the log says it finished: %q", said)
		}
		if r.Hold("j1", now) {
			t.Fatal("a stop after the end was confirmed")
		}
	}
	var r lcRunner
	_ = r.Begin("a1", "j1", lcTestPlan(), now)
	f := &lcHoldFake{r: &r, at: "restart"}
	r.Run(f, func(string) {}, clock)
	if v := r.View(); f.held || !v.Done || !v.StopAsked.IsZero() {
		t.Fatalf("the restart was given out, so nothing may claim to have stopped it: %v %+v", f.held, v)
	}
	// A roll back wins over a stop: its reason is the one that is kept.
	_ = r.Begin("a1", "j2", lcTestPlan(), now)
	if !r.Hold("j2", now) || !r.StopFor("j2") || !r.RolledBackNow() {
		t.Fatal("a roll back after a stop")
	}
}

// lcHoldFake presses Stop the cutover while the step at runs.
type lcHoldFake struct {
	lcFake
	r    *lcRunner
	at   string
	held bool
	back bool // the move is rolled back instead
}

func (f *lcHoldFake) step(name string) error {
	f.calls = append(f.calls, name)
	if name == f.at {
		if f.held = f.r.Hold("j1", time.Now()); f.back {
			f.held = f.r.StopFor("j1")
		}
	}
	return nil
}
func (f *lcHoldFake) JobCutDone() (bool, error) { return false, nil }
func (f *lcHoldFake) DrivesDone(time.Time) bool { return false }
func (f *lcHoldFake) Prepared() bool            { return false }
func (f *lcHoldFake) Cutover() error            { return f.step("cutover") }
func (f *lcHoldFake) FinalPass() error          { return f.step("drives") }
func (f *lcHoldFake) Shutdown() error           { return f.step("shutdown") }
func (f *lcHoldFake) Prepare() error            { return f.step("prepare") }
func (f *lcHoldFake) Restart() error            { return f.step("restart") }

func TestTheLogSaysWhatTheTargetAnsweredToAStop(t *testing.T) {
	for want, got := range map[string]string{
		"confirmed":     lcStopHeard(200, []byte(`{"ok":true}`), nil),
		"too late":      lcStopHeard(409, []byte(`{"error":"It is too late to stop"}`), nil),
		"HTTP 502":      lcStopHeard(502, nil, nil),
		"not confirmed": lcStopHeard(0, nil, errors.New("timed out")),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q: %s", want, got)
		}
	}
}

// Rule 485: Stop the cutover says that the old server is still down.
func TestAStoppedCutoverSaysTheOldServerIsStillDown(t *testing.T) {
	now := time.Now()
	var r lcRunner
	_ = r.Begin("a1", "j1", lcTestPlan(), now)
	r.Hold("j1", now)
	if why := r.StopWhy().Error(); strings.Contains(why, "services") {
		t.Fatal("nothing was stopped yet: " + why)
	}
	r.view.DownSince = now
	if why := r.StopWhy().Error(); !strings.Contains(why, "services have been stopped since") || !strings.Contains(why, "read-only") || r.RolledBackNow() {
		t.Fatal(why)
	}
}

// Rule 485: a cutover waits for a copy that runs instead of ending.
func TestACutoverWaitsForARunningCopy(t *testing.T) {
	at := time.Now()
	clock := func() time.Time { return at }
	busy, waits := 3, 0
	take := func() bool { busy--; return busy < 0 }
	wait := func(time.Duration) { waits++; at = at.Add(time.Hour) }
	never := func() error { return nil }
	if err := lcTakeWhenFree(take, never, wait, clock); err != nil || waits != 3 {
		t.Fatal(err, waits)
	}
	if err := lcTakeWhenFree(func() bool { return false }, func() error { return errLcHeld }, wait, clock); err != errLcHeld {
		t.Fatal("Stop the cutover ends the wait:", err)
	}
	if err := lcTakeWhenFree(func() bool { return false }, never, wait, clock); err == nil {
		t.Fatal("the wait has an end")
	}
}

// lcArmFake is a target whose preparation a stopped cutover had set back.
type lcArmFake struct {
	lcFake
	refuse bool
	armed  int
}

func (f *lcArmFake) Rearm() error {
	if f.refuse {
		return errors.New("Windows did not take the moved server as its next start")
	}
	f.armed++
	return nil
}

// Rule 672, fault 333: a cutover that is continued without a restart step
// must set the target's next start again, or it did not finish. And an old
// server that was seen started again never carries on without a clear word.
func TestAContinuedCutoverArmsWhatWasPrepared(t *testing.T) {
	now := time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC)
	plan := lcTestPlan()
	plan.Restart = false
	stopped := func() *lcRunner {
		r := &lcRunner{}
		if err := r.Begin("a1", "j1", plan, now); err != nil {
			t.Fatal(err)
		}
		r.Run(&lcFake{fail: "prepare"}, func(string) {}, func() time.Time { return now })
		return r
	}
	for _, refuse := range []bool{false, true} {
		r := stopped()
		if err := r.Begin("a1", "j1", plan, now); err != nil {
			t.Fatal(err)
		}
		f := &lcArmFake{lcFake: lcFake{cutDone: true, drivesDone: true, prepared: true}, refuse: refuse}
		r.Run(f, func(string) {}, func() time.Time { return now })
		if v := r.View(); v.Done == refuse || (v.Error != "") != refuse || !refuse && f.armed != 1 {
			t.Fatalf("refused %v: %+v, armed %d", refuse, v, f.armed)
		}
	}

	r := stopped()
	r.cameBack(now, true)
	_, why := lcCarriedState(r.View(), "a1", "j1", "", time.Time{}, false)
	if !strings.HasPrefix(why, lcOffStarted) || !strings.Contains(why, "Roll back the move") {
		t.Fatal(why)
	}
	if err := r.Begin("a1", "j1", plan, now); err != nil {
		t.Fatal(err)
	}
	if r.View().StartedAgain.IsZero() {
		t.Fatal("a second Continue forgot that it had started again")
	}
	r.view.Running = false
	if !r.rolledBack("", "j1", now) || r.Begin("a1", "j1", plan, now) != nil || !r.View().StartedAgain.IsZero() {
		t.Fatal("a new cutover after the roll back starts clean")
	}
}

// Rule 673, fault 338: once a cutover confirmed the old server off, any
// answer before the restart stops it at once, also without a word from its
// agent. Waiting for it to go off again lost what was saved in between.
func TestAnAnswerAfterConfirmedOffStopsAtOnce(t *testing.T) {
	at := time.Date(2026, 12, 30, 23, 16, 58, 0, time.UTC)
	watch := func(off bool, known bool) (time.Duration, *lcStillOn) {
		begun := at
		_, still := lcWaitOffWatch(lcOffWatch{Window: lcOffWait, Every: lcOffEvery, Off: off, Now: func() time.Time { return at }, Sleep: func(d time.Duration) { at = at.Add(d) },
			Restarted: func(string) (bool, bool) { return false, known },
			Probe: func() string {
				if at.Sub(begun) < 78*time.Second {
					return "file sharing on 192.0.2.10"
				}
				return ""
			}})
		return at.Sub(begun), still
	}
	took, still := watch(true, false)
	if still == nil || !still.Back || !still.WasOff || took != 0 || !strings.Contains(still.Error(), "answers again (file sharing on 192.0.2.10) after it had been off") || !strings.Contains(still.Error(), "Roll back the move") {
		t.Fatalf("%s %+v", took, still)
	}
	// Its agent says it is still the Windows that shuts down.
	if _, still = watch(true, true); still != nil {
		t.Fatal(still)
	}
	if _, still = watch(false, false); still != nil {
		t.Fatal("one that was never off is waited for:", still)
	}
	v := &lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "shutdown", State: "done", Detail: "Confirmed off: nothing answered"}}}
	if !lcSureOff(v, "a1", "j1") || lcSureOff(v, "a1", "j2") {
		t.Fatal("it was confirmed off")
	}
	if v.CameBack = at; lcSureOff(v, "a1", "j1") {
		t.Fatal("one that came back may be shutting down again")
	}
}

// Rule 673: an old server that is seen on while the target waits for a
// person's restart ends that wait, and a Continue asks what is lost.
func TestAnOldServerSeenWhileTheTargetWaitsEndsTheWait(t *testing.T) {
	now := time.Date(2026, 12, 30, 23, 16, 30, 0, time.UTC)
	file := filepath.Join(t.TempDir(), "livecut.json")
	plan := lcTestPlan()
	plan.Restart = false
	r := &lcRunner{}
	r.Attach(file, now)
	if err := r.Begin("a1", "j1", plan, now); err != nil {
		t.Fatal(err)
	}
	if r.OldOnAgain("a1", "j1", "RPC on 192.0.2.10", now) {
		t.Fatal("it still runs")
	}
	r.Run(&lcFake{}, func(string) {}, func() time.Time { return now })
	if !lcWaitsForRestart(r.View()) || r.OldOnAgain("a1", "other", "RPC", now) || !r.OldOnAgain("a1", "j1", "RPC on 192.0.2.10", now) {
		t.Fatalf("%+v", r.View())
	}
	again := &lcRunner{}
	again.Attach(file, now)
	for _, r := range []*lcRunner{r, again} {
		v := r.View()
		if v.Done || v.Running || v.StartedAgain.IsZero() || lcWaitsForRestart(v) || r.AddRestart("a1", "j1") == nil || !strings.Contains(v.Error, "Roll back the move") {
			t.Fatalf("%+v", v)
		}
		if _, why := lcCarriedState(v, "a1", "j1", "", time.Time{}, false); !strings.HasPrefix(why, lcOffStarted) {
			t.Fatal(why)
		}
	}
}

// A cutover that 3.6.166 stopped for an old server that started again has
// only CameBack and the reason; after an update it still leads to the roll
// back.
func TestAnOlderRecordKnowsThatTheOldServerStartedAgain(t *testing.T) {
	now := time.Date(2026, 12, 31, 0, 12, 0, 0, time.UTC)
	for _, tc := range []struct {
		why  string
		want bool
	}{{lcBackText(true, "RPC on 192.0.2.10"), true}, {lcBackText(false, "RPC on 192.0.2.10"), false}} {
		file := filepath.Join(t.TempDir(), "livecut.json")
		old := &lcRunner{file: file, view: &lcView{Agent: "a1", Job: "j1", Error: tc.why, CameBack: now, Steps: []lcStep{{ID: "shutdown", State: "done"}, {ID: "prepare", State: "done"}, {ID: "restart", State: "failed"}}}}
		old.saveLocked()
		r := &lcRunner{}
		r.Attach(file, now)
		if got := !r.View().StartedAgain.IsZero(); got != tc.want {
			t.Fatalf("%q: %v", tc.why, got)
		}
	}
}

func TestAWindowsThatRanBeforeThePreparationNeverStartedAsTheMovedServer(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	prepared := now.Add(-8 * time.Hour)
	for up, want := range map[time.Duration]bool{0: false, 7 * time.Hour: false, 8*time.Hour + time.Minute: false, 9 * time.Hour: true} {
		if got := lcSameStart(prepared, now, up); got != want {
			t.Fatal(up, got)
		}
	}
	if lcSameStart(time.Time{}, now, time.Hour) || lcSameStart(now.Add(time.Hour), now, time.Hour) {
		t.Fatal("without a time it is not known")
	}
}

// Rule 688, lab finding 391: a target that restarted as itself between a
// stopped cutover and its Continue is watched like any other.
func TestANextStartThatWasSetAgainCountsFromThen(t *testing.T) {
	now := time.Date(2027, 1, 1, 15, 0, 0, 0, time.UTC)
	armed, up := now.Add(-10*time.Minute), 2*time.Hour // prepared the day before
	if !lcArmedStill(armed, time.Time{}, false, now, up) {
		t.Fatal("Windows runs since before the next start was set")
	}
	if lcArmedStill(armed, time.Time{}, false, now, 5*time.Minute) {
		t.Fatal("it restarted since, so it may be the moved server")
	}
	if !lcArmedStill(armed, time.Time{}, true, now, 5*time.Minute) {
		t.Fatal("set by this process, whatever the clock says")
	}
	if lcArmedStill(armed, now, true, now, up) || lcArmedStill(time.Time{}, time.Time{}, true, now, up) {
		t.Fatal("a restart was asked for, or it was never set again")
	}
}
