package main

import (
	"strings"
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

// Rule 710: a failover leaves no cutover time on the old server, so its job
// that runs proves enough, but only while this computer never took over.
func TestACalledOffFailoverGoesOnCopying(t *testing.T) {
	at := time.Date(2027, 1, 2, 0, 37, 0, 0, time.UTC)
	fresh := func() (*lcView, lmState, replJobStatus) {
		_, src, _ := settleFacts()
		v := &lcView{Agent: "a1", Job: "j1", Failover: true, Started: at.Add(-time.Minute), CameBack: at, StartedAgain: at, Steps: []lcStep{{ID: "prepare", State: "done"}, {ID: "restart", State: "failed"}}}
		return v, src, replJobStatus{State: replStateIdle, Rounds: 1, RecoveryPoint: at}
	}
	for name, change := range map[string]func(v *lcView, src *lmState, st *replJobStatus){
		"copying":                   func(*lcView, *lmState, *replJobStatus) {},
		"paused by the monitor":     func(_ *lcView, _ *lmState, st *replJobStatus) { st.State = replStatePaused },
		"held by what was prepared": func(_ *lcView, _ *lmState, st *replJobStatus) { st.State = replStateHeld },
		"only the network was out":  func(v *lcView, _ *lmState, _ *replJobStatus) { v.StartedAgain = time.Time{} },
	} {
		v, src, st := fresh()
		change(v, &src, &st)
		if why := lcUnrecordedRollback(v, src, st, "NEWSRV"); why != "" {
			t.Errorf("%s: %s", name, why)
		}
	}
	for name, change := range map[string]func(v *lcView, src *lmState, st *replJobStatus){
		"took over":          func(v *lcView, _ *lmState, _ *replJobStatus) { v.Done = true },
		"still runs":         func(v *lcView, _ *lmState, _ *replJobStatus) { v.Running = true },
		"never came back":    func(v *lcView, _ *lmState, _ *replJobStatus) { v.CameBack, v.StartedAgain = time.Time{}, time.Time{} },
		"a planned cutover":  func(v *lcView, _ *lmState, _ *replJobStatus) { v.Failover = false },
		"job cut over":       func(_ *lcView, _ *lmState, st *replJobStatus) { st.State = replStateCutDone },
		"no answer":          func(_ *lcView, src *lmState, _ *replJobStatus) { src.Answering = false },
		"the moved server":   func(_ *lcView, src *lmState, _ *replJobStatus) { src.Moved = true },
		"runs from the copy": func(_ *lcView, src *lmState, _ *replJobStatus) { src.RunsFromCopy = true },
	} {
		v, src, st := fresh()
		change(v, &src, &st)
		if lcUnrecordedRollback(v, src, st, "NEWSRV") == "" {
			t.Errorf("%s: copying would go on", name)
		}
	}
}

func TestACalledOffFailoverNamesTheWayOn(t *testing.T) {
	v := &lcView{Failover: true}
	for _, text := range []string{lcBackText(true, "x"), lcBackText(false, "x"), lcOnAgainText("x")} {
		if got := lcFailoverWords(v, text); !strings.Contains(got, "Start drive copies") || strings.Contains(got, "Roll back the move") || lcFailoverWords(v, got) != got {
			t.Errorf("%q", got)
		}
		if lcFailoverWords(&lcView{}, text) != text {
			t.Error("a planned cutover keeps its words")
		}
	}
	old := &lcView{Error: lcOnAgainText("x"), Steps: []lcStep{{ID: "prepare"}, {ID: "restart"}}}
	if lcKnowStartedAgain(old); !old.Failover || !strings.Contains(old.Error, "Start drive copies") {
		t.Fatalf("%+v", old)
	}
}

// Rule 752: marks of a last copy whose cutover is over are found, those of a
// running one, of another job or of a later last copy are not.
func TestLastCopiesOfAnEndedCutoverAreOver(t *testing.T) {
	at := time.Date(2026, 1, 10, 4, 45, 0, 0, time.UTC)
	plan := func(p vsPair) *vsPlan { return &vsPlan{Job: "j1", Pairs: []vsPair{p}} }
	final := vsPair{Letter: "C", Dest: `D:\C\`, State: "done", FinalOK: true, LastFinal: true, LastPass: at}
	half := final
	half.FinalOK = false
	later := final
	later.LastPass = at.Add(time.Hour)
	running := final
	running.State = "running"
	stopped := lcView{Job: "j1", Started: at.Add(-time.Minute), Finished: at.Add(time.Minute)}
	back := stopped
	back.Finished, back.RolledBack = time.Time{}, at.Add(time.Minute)
	busy := stopped
	busy.Running = true
	asks := stopped
	asks.Paused = &cutPause{}
	other := stopped
	other.Job = "j2"
	for name, c := range map[string]struct {
		p    vsPair
		v    *lcView
		want bool
	}{
		"stopped": {final, &stopped, true}, "last copy not whole": {half, &stopped, true}, "rolled back": {final, &back, true},
		"runs": {final, &busy, false}, "asks": {final, &asks, false}, "another job": {final, &other, false}, "no cutover": {final, nil, false},
		"a later last copy": {later, &stopped, false}, "copies now": {running, &stopped, false}, "no last copy": {vsPair{Letter: "C", Dest: "x", LastPass: at}, &stopped, false},
	} {
		if got := lcLastCopiesOver(plan(c.p), c.v); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
