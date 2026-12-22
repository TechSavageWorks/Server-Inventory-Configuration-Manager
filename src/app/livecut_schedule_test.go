package main

import (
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
		"paused":  func(s *replJobStatus) { s.State = replStatePaused },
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
