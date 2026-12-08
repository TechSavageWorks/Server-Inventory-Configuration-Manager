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
