package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type lcFake struct {
	cutDone, drivesDone, prepared bool
	fail                          string
	calls                         []string
}

func (f *lcFake) step(name string) error {
	f.calls = append(f.calls, name)
	if f.fail == name {
		return errors.New(name + " broke")
	}
	return nil
}
func (f *lcFake) JobCutDone() (bool, error) { return f.cutDone, nil }
func (f *lcFake) Cutover() error            { return f.step("cutover") }
func (f *lcFake) DrivesDone(time.Time) bool { return f.drivesDone }
func (f *lcFake) FinalPass() error          { return f.step("drives") }
func (f *lcFake) Shutdown() error           { return f.step("shutdown") }
func (f *lcFake) Prepared() bool            { return f.prepared }
func (f *lcFake) Prepare() error            { return f.step("prepare") }
func (f *lcFake) Restart() error            { return f.step("restart") }

func lcTestPlan() *vsPlan {
	return &vsPlan{Source: "OLD01", Agent: "a1", Job: "j1", Shutdown: true, Restart: true,
		Pairs: []vsPair{{Letter: "D", Dest: `D:\`}, {Letter: "E", Dest: `F:\`}, {Letter: "G"}}}
}

func TestLiveCutoverRunsEveryStepInOrder(t *testing.T) {
	plan := lcTestPlan()
	var r lcRunner
	if err := r.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	if r.Begin("a1", "j1", plan, time.Now()) == nil {
		t.Fatal("a second cutover started while one runs")
	}
	f := &lcFake{}
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "cutover,drives,shutdown,prepare,restart" {
		t.Fatalf("steps ran as %s", got)
	}
	v := r.View()
	if !v.Done || v.Running || v.Error != "" {
		t.Fatalf("view %+v", v)
	}
	if !strings.Contains(v.Steps[1].Title, "D:, E:") {
		t.Fatalf("drives step %q", v.Steps[1].Title)
	}
}

func TestLiveCutoverResumesAndStopsAtAFailure(t *testing.T) {
	plan := lcTestPlan()
	plan.Restart = false
	var r lcRunner
	_ = r.Begin("a1", "j1", plan, time.Now())
	f := &lcFake{cutDone: true, drivesDone: true, fail: "shutdown"}
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "shutdown" {
		t.Fatalf("steps ran as %s", got)
	}
	v := r.View()
	if v.Done || v.Running || !strings.Contains(v.Error, "shutdown broke") {
		t.Fatalf("view %+v", v)
	}
	states := []string{}
	for _, s := range v.Steps {
		states = append(states, s.ID+"="+s.State)
	}
	if got := strings.Join(states, " "); got != "cutover=done drives=done shutdown=failed prepare=" {
		t.Fatalf("states %s", got)
	}
	// Pressing Cut over again resumes: done steps are skipped.
	_ = r.Begin("a1", "j1", plan, time.Now())
	f = &lcFake{cutDone: true, drivesDone: true}
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "shutdown,prepare" || !r.View().Done {
		t.Fatalf("resume ran %s", got)
	}
}

func TestLiveCutoverWithoutDataDrives(t *testing.T) {
	steps := lcSteps(&vsPlan{Pairs: []vsPair{{Letter: "D"}}})
	ids := []string{}
	for _, s := range steps {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "cutover,prepare" {
		t.Fatalf("steps %v", ids)
	}
}

// A Cut over again after the old server was asked to shut down skips the
// steps it finished, even though an old server that is off can no longer
// answer for its own final round (gap 3 of the cutover rehearsal).
func TestLiveCutoverCarriesFinishedStepsOnceShutdownWasAsked(t *testing.T) {
	plan := lcTestPlan()
	var r lcRunner
	_ = r.Begin("a1", "j1", plan, time.Now())
	r.Run(&lcFake{fail: "shutdown"}, func(string) {}, time.Now)
	_ = r.Begin("a1", "j1", plan, time.Now())
	// cutDone false: the agent no longer reports its round.
	f := &lcFake{}
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "shutdown,prepare,restart" || !r.View().Done {
		t.Fatalf("resume ran %s", got)
	}
}

// Before the shutdown was asked, a failed drive copy restarts the old
// server's services, so the next Cut over runs its final round again.
func TestLiveCutoverRunsFinalRoundAgainAfterADriveFailure(t *testing.T) {
	plan := lcTestPlan()
	var r lcRunner
	_ = r.Begin("a1", "j1", plan, time.Now())
	r.Run(&lcFake{fail: "drives"}, func(string) {}, time.Now)
	_ = r.Begin("a1", "j1", plan, time.Now())
	f := &lcFake{}
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "cutover,drives,shutdown,prepare,restart" {
		t.Fatalf("resume ran %s", got)
	}
	// Another job never inherits this one's steps.
	if lcCarried(&lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "shutdown", State: "failed"}}}, "a1", "j2") != nil {
		t.Fatal("carried into another job")
	}
}

type lcNoteFake struct {
	lcFake
	progress func(string)
}

func (f *lcNoteFake) SetProgress(fn func(string)) { f.progress = fn }
func (f *lcNoteFake) Note(step string) string {
	if step == "shutdown" {
		return "Confirmed off"
	}
	return ""
}
func (f *lcNoteFake) Shutdown() error {
	f.progress("Waiting for it to turn off")
	return f.step("shutdown")
}

func TestLiveCutoverShowsWhatAStepFound(t *testing.T) {
	var r lcRunner
	_ = r.Begin("a1", "j1", lcTestPlan(), time.Now())
	r.Run(&lcNoteFake{}, func(string) {}, time.Now)
	for _, s := range r.View().Steps {
		if s.ID == "shutdown" && (s.State != "done" || s.Detail != "Confirmed off") {
			t.Fatalf("shutdown step %+v", s)
		}
	}
}

// The old server counts as off only after several checks in a row find
// nothing answering; an answer in between starts the count again.
func TestLiveCutoverWaitsUntilTheOldServerIsOff(t *testing.T) {
	clock := time.Date(2026, 12, 12, 21, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	sleep := func(d time.Duration) { clock = clock.Add(d) }
	answers := []string{"the agent on 10.0.0.5", "", "", "file sharing on 10.0.0.5", "", "", ""}
	calls := 0
	probe := func() string {
		a := answers[calls]
		calls++
		return a
	}
	var lines []string
	note, err := lcWaitOff(probe, func(s string) { lines = append(lines, s) }, lcOffWait, lcOffEvery, sleep, now)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 7 || !strings.Contains(note, "Confirmed off") || !strings.Contains(note, "60 seconds") {
		t.Fatalf("calls %d note %q", calls, note)
	}
	if !strings.Contains(lines[0], "Still answering: the agent on 10.0.0.5") {
		t.Fatalf("progress %q", lines[0])
	}
}

func TestLiveCutoverStopsWhenTheOldServerStaysOn(t *testing.T) {
	clock := time.Date(2026, 12, 12, 21, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	sleep := func(d time.Duration) { clock = clock.Add(d) }
	_, err := lcWaitOff(func() string { return "remote desktop on 10.0.0.5" }, nil, lcOffWait, lcOffEvery, sleep, now)
	if err == nil || !strings.Contains(err.Error(), "has not taken the old server's name or address yet") || !strings.Contains(err.Error(), "20 minutes") {
		t.Fatalf("err %v", err)
	}
}

// lcSinceFake records the time DrivesDone was asked about.
type lcSinceFake struct {
	lcFake
	since time.Time
}

func (f *lcSinceFake) DrivesDone(since time.Time) bool { f.since = since; return f.drivesDone }

// Rule 293: a cutover the application's exit, a crash or a power cut
// interrupted is shown, once it opens again, stopped at the step that ran,
// with what happened; Continue the cutover carries on from that step.
func TestLiveCutoverRecordSurvivesARestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "Replication", "livecut.json")
	plan := lcTestPlan()
	var r lcRunner
	r.Attach(file, time.Now())
	if r.View() != nil {
		t.Fatal("a record appeared from nowhere")
	}
	if err := r.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.startStep("cutover", time.Now())
	r.endStep("cutover", "done", "", time.Now())
	r.startStep("drives", time.Now())
	// While it runs, the target's service is not started again (rule 372).
	root := filepath.Dir(filepath.Dir(file))
	if !lcRecordRunning(root) || lcRecordRunning(t.TempDir()) {
		t.Fatal("a running cutover's record was not told apart")
	}
	// The application stops here: a new one reads the record.
	var again lcRunner
	again.Attach(file, time.Now())
	v := again.View()
	if v == nil || v.Running || v.Done || lcRecordRunning(root) {
		t.Fatalf("view after a restart %+v", v)
	}
	if !strings.Contains(v.Error, "Continue the cutover") || !strings.Contains(v.Error, `"Make the final copy of D:, E: to the target server`) {
		t.Fatalf("error %q", v.Error)
	}
	states := []string{}
	for _, s := range v.Steps {
		states = append(states, s.ID+"="+s.State)
	}
	if got := strings.Join(states, " "); got != "cutover=done drives=failed shutdown= prepare= restart=" {
		t.Fatalf("states %s", got)
	}
	if !strings.Contains(v.Steps[1].Detail, "does not count") {
		t.Fatalf("drives detail %q", v.Steps[1].Detail)
	}
	// The stopped record is saved as stopped: a third start reads the same.
	var third lcRunner
	third.Attach(file, time.Now())
	if third.View().Error != v.Error {
		t.Fatal("the recovered record was not saved")
	}
	// Continue: the job is cut over, so its round is not asked again, and
	// the final copy runs again, after the services were seen stopped.
	if err := again.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := &lcSinceFake{lcFake: lcFake{cutDone: true, drivesDone: false}}
	before := time.Now()
	again.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "drives,shutdown,prepare,restart" || !again.View().Done {
		t.Fatalf("continue ran %s", got)
	}
	if f.since.IsZero() || f.since.Before(before) {
		t.Fatalf("the final copy was judged against %v", f.since)
	}
	var fourth lcRunner
	fourth.Attach(file, time.Now())
	if fv := fourth.View(); fv == nil || !fv.Done || fv.Error != "" {
		t.Fatalf("finished record %+v", fv)
	}
}

// After the old server accepted the shutdown and the application stopped
// while it waited, Continue never asks the old server for its round or its
// final copy again, and knows the shutdown was accepted.
func TestLiveCutoverRestartDuringShutdownCarriesOn(t *testing.T) {
	file := filepath.Join(t.TempDir(), "livecut.json")
	plan := lcTestPlan()
	var r lcRunner
	r.Attach(file, time.Now())
	_ = r.Begin("a1", "j1", plan, time.Now())
	for _, id := range []string{"cutover", "drives"} {
		r.startStep(id, time.Now())
		r.endStep(id, "done", "", time.Now())
	}
	r.startStep("shutdown", time.Now())
	r.AcceptShutdown()
	var again lcRunner
	again.Attach(file, time.Now())
	if !again.ShutdownAccepted() {
		t.Fatal("the accepted shutdown was lost")
	}
	if d := again.View().Steps[2].Detail; !strings.Contains(d, "does not ask again") {
		t.Fatalf("shutdown detail %q", d)
	}
	if err := again.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !again.ShutdownAccepted() {
		t.Fatal("Continue forgot the accepted shutdown")
	}
	f := &lcFake{} // the old server is off: it no longer reports its job
	again.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "shutdown,prepare,restart" || !again.View().Done {
		t.Fatalf("continue ran %s", got)
	}
	// A changed plan is refused after the shutdown step, also after a restart.
	var third lcRunner
	third.Attach(file, time.Now())
	third.view.Done = false
	third.view.Error = "x"
	changed := lcTestPlan()
	changed.Pairs[0].Letter = "Q"
	changed.Pairs[0].System = true
	if third.Begin("a1", "j1", changed, time.Now()) == nil {
		t.Fatal("a changed plan was accepted after the shutdown step")
	}
}

func TestLiveCutoverFinalCopyCountsOnlyAfterServicesStopped(t *testing.T) {
	stopped := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	plan := &vsPlan{Pairs: []vsPair{{Letter: "D", Dest: `D:\`, FinalOK: true, FinalAt: stopped.Add(-time.Minute)}, {Letter: "G"}}}
	if lcDrivesFinalAfter(plan, stopped) {
		t.Fatal("a final copy made before the services stopped counted")
	}
	plan.Pairs[0].FinalBegan, plan.Pairs[0].FinalAt = stopped.Add(-time.Second), stopped.Add(time.Minute)
	if lcDrivesFinalAfter(plan, stopped) {
		t.Fatal("a final copy that started before the services stopped counted")
	}
	plan.Pairs[0].FinalBegan = stopped.Add(time.Second)
	if !lcDrivesFinalAfter(plan, stopped) {
		t.Fatal("a final copy made after the services stopped did not count")
	}
	if lcDrivesFinalAfter(plan, time.Time{}) {
		t.Fatal("a final copy counted without knowing when the services stopped")
	}
	plan.Pairs[0].FinalOK = false
	if lcDrivesFinalAfter(plan, stopped) {
		t.Fatal("a failed final copy counted")
	}
}

func TestLiveCutoverFinalFailureSaysWhatWasLeftOut(t *testing.T) {
	plan := &vsPlan{Pairs: []vsPair{
		{Letter: "D", Dest: `F:\`, State: "waiting", Full: true, Note: "The drive F:\\ copies into has 3 GB free."},
		{Letter: "E", Dest: `G:\`, State: "failed", Error: "2 file(s) not copied, for example a.mdf (in use). Stop whatever still uses them on the old server and run the final copy again.", FailedFiles: []string{"a.mdf", "b.ldf", "c.ndf", "d.log"}},
		{Letter: "H", Dest: `H:\`, FinalOK: true},
	}}
	text := lcFinalFailText(plan, "")
	for _, want := range []string{"D: was not copied: The drive F:\\ copies into has 3 GB free", "Free space on F:\\", "E: 2 file(s) not copied", "Not copied: a.mdf; b.ldf; c.ndf and 1 more", "not completely copied"} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "H:") {
		t.Fatalf("a finished drive was named: %q", text)
	}
}

func TestLiveCutoverAsksForTheDrivePasswordFirst(t *testing.T) {
	plan := lcTestPlan()
	plan.User = `OLD01\Administrator`
	if why := lcPasswordNeeded(plan, false, false, false); !strings.Contains(why, `Type the password of OLD01\Administrator`) {
		t.Fatalf("no password asked: %q", why)
	}
	if lcPasswordNeeded(plan, false, true, false) != "" {
		t.Fatal("asked although the password is held")
	}
	if lcPasswordNeeded(plan, false, false, true) != "" {
		t.Fatal("asked although the final copy is already done")
	}
	plan.User = ""
	if lcPasswordNeeded(plan, false, false, false) != "" {
		t.Fatal("asked although the copies use this sign-in")
	}
	if why := lcPasswordNeeded(plan, true, false, false); !strings.Contains(why, "saved Windows account") {
		t.Fatalf("service without an account: %q", why)
	}
	if lcPasswordNeeded(&vsPlan{User: "x", Pairs: []vsPair{{Letter: "D"}}}, false, false, false) != "" {
		t.Fatal("asked although no drive is copied")
	}
}

func TestLiveCutoverBackoff(t *testing.T) {
	got := []time.Duration{lcBackoff(0), lcBackoff(1), lcBackoff(2), lcBackoff(3), lcBackoff(9)}
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second, 30 * time.Second}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("backoff %v", got)
		}
	}
}

// 3.6.7 (PR 1064): a console updated in the middle of a cutover carries on
// at Prepare from a record rebuilt when the old server is off.
func TestLiveCutoverCarriesOnAtPrepareFromALegacyRecord(t *testing.T) {
	plan := lcTestPlan()
	now := time.Now()
	var r lcRunner
	if !r.RestoreLegacy(lcOffAlready("a1", "j1", plan, lcBinding(plan), now), now) {
		t.Fatal("not restored")
	}
	if err := r.Begin("a1", "j1", plan, now); err != nil {
		t.Fatal(err)
	}
	f := &lcFake{}
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.calls, ","); got != "prepare,restart" || !r.View().Done {
		t.Fatalf("ran %s", got)
	}
	var stale lcRunner
	if stale.RestoreLegacy(lcOffAlready("a1", "j1", plan, lcBinding(plan), now), now.Add(13*time.Hour)) {
		t.Fatal("an old record was restored")
	}
}

// Lab, 2026-12-22: "Took" counted only the run after Continue.
func TestAContinuedCutoverCountsEveryRun(t *testing.T) {
	at := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	v := &lcView{Agent: "a", Job: "j", Started: at, Finished: at.Add(4 * time.Minute), Error: "stopped", EarlierSeconds: 60, EarlierRuns: 1}
	if s, n := lcEarlier(v, "a", "j"); s != 300 || n != 2 {
		t.Fatal(s, n)
	}
	for _, change := range []func(*lcView){func(v *lcView) { v.Done = true }, func(v *lcView) { v.RolledBack = at }, func(v *lcView) { v.Job = "other" }, func(v *lcView) { v.Finished = time.Time{} }} {
		w := *v
		change(&w)
		if s, n := lcEarlier(&w, "a", "j"); s != 0 || n != 0 {
			t.Fatal("counts a run that is not part of this cutover", w)
		}
	}
	if s, n := lcEarlier(nil, "a", "j"); s != 0 || n != 0 {
		t.Fatal(s, n)
	}
}

// Rule 671: a stopped cutover holds the checks ahead of it until its job copied again.
func TestCutoverHoldsUntilItsJobCopiedAgain(t *testing.T) {
	end := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	v := &lcView{Agent: "a", Job: "j", Error: "stopped", Finished: end}
	plan := func(started time.Time) *vsPlan {
		return &vsPlan{Agent: "a", Job: "j", Pairs: []vsPair{{Letter: "C", StartedAt: started}}}
	}
	if lcCopiedSince(v, end.Add(-time.Hour), plan(end.Add(-time.Minute))) {
		t.Fatal("copies from before the stop let it go")
	}
	if !lcCopiedSince(v, end.Add(time.Minute), nil) || !lcCopiedSince(v, time.Time{}, plan(end.Add(time.Minute))) {
		t.Fatal("a later round or pass still leaves it held")
	}
	other := plan(end.Add(time.Minute))
	other.Job = "other"
	if lcCopiedSince(v, time.Time{}, other) {
		t.Fatal("another job's copy counted")
	}
	for _, w := range []lcView{{Agent: "a", Job: "j", Running: true}, {Agent: "a", Job: "j", Done: true, Finished: end}} {
		if lcCopiedSince(&w, end.Add(time.Hour), plan(end.Add(time.Hour))) {
			t.Fatalf("let go: %+v", w)
		}
	}
}
