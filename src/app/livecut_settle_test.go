package main

import (
	"testing"
	"time"
)

func settleFacts() (*lcView, lmState, replJobStatus) {
	at := time.Date(2026, 1, 10, 4, 45, 0, 0, time.UTC)
	v := &lcView{Agent: "a1", Job: "j1", Done: true, Started: at.Add(-time.Minute), Steps: []lcStep{
		{ID: "cutover", State: "done", Marks: []lcDriveMark{{Letter: "D", CutoverAt: at}}}, {ID: "drives", State: "done"}, {ID: "shutdown", State: "done"}}}
	src := lmState{Answering: true, Computer: "OLDSRV", Version: "3.6.47", JobState: replStateIdle, CutoverAt: at}
	return v, src, replJobStatus{State: replStateIdle, CutoverAt: at, RecoveryPoint: at.Add(time.Hour)}
}

// Only the old server's own job proves a rollback this computer was not told
// of. Every doubt keeps the record of the cutover as it is.
func TestAnUnrecordedRollbackNeedsTheOldServersProof(t *testing.T) {
	v, src, st := settleFacts()
	if why := lcUnrecordedRollback(v, src, st, "NEWSRV"); why != "" {
		t.Fatalf("a proven rollback was refused: %s", why)
	}
	for name, change := range map[string]func(v *lcView, src *lmState, st *replJobStatus, here *string){
		"no answer":             func(_ *lcView, src *lmState, _ *replJobStatus, _ *string) { src.Answering = false },
		"job not read":          func(_ *lcView, src *lmState, _ *replJobStatus, _ *string) { src.Error = "x" },
		"the moved server":      func(_ *lcView, src *lmState, _ *replJobStatus, _ *string) { src.Moved = true },
		"another moved server":  func(_ *lcView, src *lmState, _ *replJobStatus, _ *string) { src.OtherMove = true },
		"runs from a copy":      func(_ *lcView, src *lmState, _ *replJobStatus, _ *string) { src.RunsFromCopy = true },
		"agent too old to tell": func(_ *lcView, src *lmState, _ *replJobStatus, _ *string) { src.Version = "3.5.0" },
		"no name":               func(_ *lcView, src *lmState, _ *replJobStatus, _ *string) { src.Computer = "" },
		"this computer's name":  func(_ *lcView, _ *lmState, _ *replJobStatus, here *string) { *here = "oldsrv" },
		"still cut over":        func(_ *lcView, _ *lmState, st *replJobStatus, _ *string) { st.State = replStateCutDone },
		"paused":                func(_ *lcView, _ *lmState, st *replJobStatus, _ *string) { st.State = replStatePaused },
		"no round since":        func(_ *lcView, _ *lmState, st *replJobStatus, _ *string) { st.RecoveryPoint = st.CutoverAt },
		"never cut over":        func(_ *lcView, _ *lmState, st *replJobStatus, _ *string) { st.CutoverAt = time.Time{} },
		"an older cutover": func(_ *lcView, _ *lmState, st *replJobStatus, _ *string) {
			st.CutoverAt = st.CutoverAt.Add(-time.Minute)
		},
		"older, no mark to tell": func(v *lcView, _ *lmState, st *replJobStatus, _ *string) {
			v.Steps, st.CutoverAt = nil, st.CutoverAt.Add(-time.Hour)
		},
	} {
		v, src, st := settleFacts()
		here := "NEWSRV"
		change(v, &src, &st, &here)
		if lcUnrecordedRollback(v, src, st, here) == "" {
			t.Errorf("%s: taken as rolled back", name)
		}
	}
}

func TestARolledBackCutoverDidNotTakeOver(t *testing.T) {
	v, _, _ := settleFacts()
	if !v.tookOver() {
		t.Fatal("a finished cutover took over")
	}
	v.RolledBack = time.Now()
	if v.tookOver() || (*lcView)(nil).tookOver() {
		t.Fatal("a rolled back cutover counts as finished")
	}
}

// What an earlier cutover finished never lets another one skip a step.
func TestAnEarlierCutoverNeverSkipsStepsOfANewOne(t *testing.T) {
	v, _, st := settleFacts()
	if len(lcCarried(v, "a1", "j1")) > 0 {
		t.Fatal("a finished cutover carries steps on")
	}
	v.Done, v.Steps[2].State = false, "done"
	if again, _ := lcCarriedState(v, "a1", "j1", replStateCutDone, st.CutoverAt.Add(time.Hour), true); !again {
		t.Fatal("steps of another cutover were carried on")
	}
	at := st.CutoverAt
	plan := &vsPlan{Pairs: []vsPair{{Letter: "C", FinalAt: at.Add(9 * time.Hour)}, {Letter: "D", Dest: `X:\`, FinalAt: at}}}
	if lcPrepStale(plan, at.Add(time.Minute)) {
		t.Fatal("a preparation after the last copy is this cutover's")
	}
	if !lcPrepStale(plan, at.Add(-time.Minute)) {
		t.Fatal("a preparation older than the last copy is an earlier cutover's")
	}
}
