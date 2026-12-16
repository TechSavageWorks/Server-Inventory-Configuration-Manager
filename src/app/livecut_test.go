package main

import (
	"errors"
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
func (f *lcFake) DrivesDone() bool          { return f.drivesDone }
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
	if err == nil || !strings.Contains(err.Error(), "Nothing on this computer was changed") || !strings.Contains(err.Error(), "20 minutes") {
		t.Fatalf("err %v", err)
	}
}

// An update or restart after the shutdown step (PCRODBROCNEW, 2026-12-16):
// the saved record, or one rebuilt when the old server is off, carries the
// cutover on at Prepare without asking the old server anything.
func TestLiveCutoverCarriesOnAtPrepareAfterARestart(t *testing.T) {
	plan := lcTestPlan()
	now := time.Now()
	var first lcRunner
	_ = first.Begin("a1", "j1", plan, now)
	first.Run(&lcFake{cutDone: true, fail: "prepare"}, func(string) {}, time.Now)
	saved := first.Saved(now)
	if saved == nil {
		t.Fatal("a stopped cutover was not kept")
	}
	for name, record := range map[string]*lcSaved{"saved": saved, "rebuilt": lcOffAlready("a1", "j1", plan, lcBinding(plan), now)} {
		var r lcRunner
		if !r.Restore(record, now) {
			t.Fatalf("%s: not restored", name)
		}
		if err := r.Begin("a1", "j1", plan, now); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		f := &lcFake{}
		r.Run(f, func(string) {}, time.Now)
		if got := strings.Join(f.calls, ","); got != "prepare,restart" || !r.View().Done {
			t.Fatalf("%s: ran %s", name, got)
		}
		if r.Saved(now) != nil {
			t.Fatalf("%s: a finished cutover is still kept", name)
		}
	}
	var stale lcRunner
	if stale.Restore(saved, now.Add(13*time.Hour)) {
		t.Fatal("an old record was restored")
	}
	other := lcTestPlan()
	other.Pairs[0].Dest = `H:\`
	var changed lcRunner
	changed.Restore(saved, now)
	if err := changed.Begin("a1", "j1", other, now); err == nil {
		t.Fatal("a changed plan carried the old steps")
	}
}
