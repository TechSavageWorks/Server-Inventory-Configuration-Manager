package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// catchUpAgent is an old server's agent with one disk job and a clock of its
// own: every Sleep is a minute.
type catchUpAgent struct {
	job   replJobView
	now   time.Time
	acts  []string
	said  []string
	round int    // minutes a round takes; 0: rounds do not start
	left  int    // of the running round
	fail  string // how the round ends
	err   error  // of Status
}

func (a *catchUpAgent) hooks() lcCatchUp {
	return lcCatchUp{
		Status: func() (replJobView, error) { return a.job, a.err },
		Act: func(action string) error {
			a.acts = append(a.acts, action)
			if action == "resume" {
				a.job.Status.State = replStateIdle
			} else if a.job.Status.State == replStatePaused {
				return errors.New("the job is paused")
			}
			if a.round > 0 && a.left == 0 {
				a.job.Status.State, a.left = replStateSyncing, a.round
			}
			return nil
		},
		Say: func(s string) { a.said = append(a.said, s) },
		Now: func() time.Time { return a.now },
		Sleep: func() {
			a.now = a.now.Add(time.Minute)
			if a.left > 0 {
				if a.left--; a.left == 0 {
					a.job.Status.State, a.job.Status.LastEnd, a.job.Status.LastError = replStateIdle, a.now, a.fail
					if a.fail == "" {
						a.job.Status.RecoveryPoint = a.now
					}
				}
			}
		},
	}
}

func newCatchUpAgent(state string, old time.Duration) *catchUpAgent {
	a := &catchUpAgent{now: time.Date(2026, 12, 22, 21, 43, 0, 0, time.UTC), round: 30}
	a.job.Spec.Disks = []replDiskMap{{}}
	a.job.Status.State = state
	a.job.Status.LastEnd, a.job.Status.RecoveryPoint = a.now.Add(-old), a.now.Add(-old)
	return a
}

// Lab, 2026-12-22: Cut over from a job that was paused after a rollback sent
// 27 minutes of changes with the old server's services stopped (rule 396).
func TestACutoverFromAPausedJobSendsWhatIsMissingFirst(t *testing.T) {
	a := newCatchUpAgent(replStatePaused, 27*time.Minute)
	c := a.hooks()
	if resumed, err := c.Resume(); !resumed || err != nil {
		t.Fatal(resumed, err)
	}
	if err := c.Round(); err != nil {
		t.Fatal(err)
	}
	if a.job.Status.State != replStateIdle || a.now.Sub(a.job.Status.RecoveryPoint) > lcCatchUpAge || a.left != 0 {
		t.Fatalf("the round did not finish first: %+v", a.job.Status)
	}
	if a.acts[0] != "resume" || len(a.said) == 0 || !strings.Contains(a.said[0], "Nothing is stopped yet") {
		t.Fatal(a.acts, a.said)
	}
}

func TestACutoverSendsARoundFirstOnlyWhenTheLastIsOld(t *testing.T) {
	for _, c := range []struct {
		name  string
		agent func() *catchUpAgent
		acts  []string
		fails string
	}{
		{"recent", func() *catchUpAgent { return newCatchUpAgent(replStateIdle, 5*time.Minute) }, nil, ""},
		{"old", func() *catchUpAgent { return newCatchUpAgent(replStateIdle, time.Hour) }, []string{"sync"}, ""},
		{"files only", func() *catchUpAgent {
			a := newCatchUpAgent(replStateIdle, time.Hour)
			a.job.Spec.Disks = nil
			return a
		}, nil, ""},
		{"round fails", func() *catchUpAgent {
			a := newCatchUpAgent(replStateIdle, time.Hour)
			a.fail = "the receiver is full"
			return a
		}, []string{"sync"}, "the receiver is full"},
		{"round does not start", func() *catchUpAgent {
			a := newCatchUpAgent(replStateIdle, time.Hour)
			a.round = 0
			return a
		}, []string{"sync"}, ""},
		{"round stands still", func() *catchUpAgent {
			a := newCatchUpAgent(replStateSyncing, time.Hour)
			a.job.IdleSeconds = int64(lcCatchUpIdle / time.Second)
			return a
		}, nil, ""},
		{"agent gone", func() *catchUpAgent {
			a := newCatchUpAgent(replStateIdle, time.Hour)
			a.err = errors.New("no answer")
			return a
		}, nil, "no answer"},
	} {
		a := c.agent()
		err := a.hooks().Round()
		if (err == nil) != (c.fails == "") || err != nil && !strings.Contains(err.Error(), c.fails) || !reflect.DeepEqual(a.acts, c.acts) {
			t.Errorf("%s: %v, asked %v", c.name, err, a.acts)
		}
	}
}

// Lab, 2026-12-23: a job paused in the middle of a round could not be cut
// over, also not at a set time, until someone resumed it and let the round
// finish (rule 414).
func TestACutoverFinishesARoundThatWasPaused(t *testing.T) {
	now := time.Date(2026, 12, 23, 2, 45, 0, 0, time.UTC)
	in := rdyTestInput(now)
	in.View.RecoveryTracking, in.View.Status.Consistent = true, false
	in.View.Status.State, in.View.Status.LastError = replStatePaused, ""
	in.Plan = nil
	if rdyFind(t, rdyEvaluate(in), "latest-sync").Status != rdyUnknown {
		t.Fatal("a cutover without that round must still wait for a person")
	}
	in.Plan = &vsPlan{Source: "OLD01", Agent: in.Agent, Job: in.View.Spec.ID}
	if c := rdyFind(t, rdyEvaluate(in), "latest-sync"); c.Status != rdyPass || !strings.Contains(c.Detail, "finishes that round first") {
		t.Fatalf("%+v", c)
	}
	in.View.Status.LastError = "the receiver is full"
	if rdyFind(t, rdyEvaluate(in), "latest-sync").Status == rdyPass {
		t.Fatal("a failure is not a pause")
	}

	a := newCatchUpAgent(replStatePaused, 5*time.Minute)
	a.job.RecoveryTracking = true
	c := a.hooks()
	if _, err := c.Resume(); err != nil {
		t.Fatal(err)
	}
	a.job.Status.State, a.left = replStateIdle, 0
	if err := c.Round(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.acts, []string{"resume", "sync"}) || !strings.Contains(strings.Join(a.said, " "), "stopped in the middle") {
		t.Fatal(a.acts, a.said)
	}
}

func TestOnlyDrivesThatNeedItAreComparedFirst(t *testing.T) {
	all := []string{"D", "E"}
	for _, c := range []struct {
		mode    string
		auto    bool
		need    []string
		compare []string
		final   string
	}{
		{"after", true, nil, nil, vsVerifyAfter},
		{"after", true, []string{"D"}, []string{"D"}, vsVerifyAfter},
		// Rule 429: the window showed the read after the restart, so it stays.
		{"after", true, all, all, vsVerifyAfter},
		{"before", true, all, all, vsVerifyBefore},
		{"before", false, nil, all, vsVerifyBefore},
		{"downtime", false, all, nil, vsVerifyDowntime},
	} {
		if compare, final := lcCompareChoice(c.mode, c.auto, all, c.need); !reflect.DeepEqual(compare, c.compare) || final != c.final {
			t.Errorf("%+v: %v %s", c, compare, final)
		}
	}
}

// D: had no position at all, so the mark of rule 389 was never set and its
// final copy compared every file during the downtime.
func TestADriveWithoutAPositionIsComparedFirst(t *testing.T) {
	c := vsCursor{ID: "journal", Next: 10, Scope: "s"}
	good := vsPair{Letter: "D", Dest: `X:\`, FileSystem: "NTFS", State: "done", LastOK: time.Now(), Journal: c, FinalFrom: c}
	for name, x := range map[string]struct {
		change func(*vsPair, *vsCursor)
		want   bool
	}{
		"has a position":          {func(*vsPair, *vsCursor) {}, false},
		"no position":             {func(p *vsPair, _ *vsCursor) { p.FinalFrom = vsCursor{} }, true},
		"another journal":         {func(_ *vsPair, m *vsCursor) { m.ID = "new" }, true},
		"another scope":           {func(_ *vsPair, m *vsCursor) { m.Scope = "other" }, true},
		"the moved server's":      {func(p *vsPair, m *vsCursor) { p.Recompare, *m = true, vsCursor{} }, true},
		"journal cannot be read":  {func(p *vsPair, m *vsCursor) { p.FinalFrom, *m = vsCursor{}, vsCursor{} }, false},
		"no destination":          {func(p *vsPair, _ *vsCursor) { p.Dest, p.FinalFrom = "", vsCursor{} }, false},
		"not NTFS, never journal": {func(p *vsPair, _ *vsCursor) { p.FileSystem, p.FinalFrom = "ReFS", vsCursor{} }, false},
	} {
		p, mark := good, c
		x.change(&p, &mark)
		if got := vsCompareFirst(p, mark, true); got != x.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Rolled back without any position: the mark is set all the same.
func TestARollbackMarksADriveWithoutAPosition(t *testing.T) {
	ran := time.Now()
	p := vsPair{Letter: "D", Dest: `X:\`, FileSystem: "NTFS", LastOK: ran.Add(-time.Hour), WholeAt: ran.Add(-time.Hour)}
	if files, _ := vsDropMarksBefore(&p, ran); !files || !p.Recompare {
		t.Fatalf("%v %+v", files, p)
	}
	if files, _ := vsDropMarksBefore(&p, ran); files {
		t.Fatal("said again at every look")
	}
	p.WholeAt, p.Recompare = ran.Add(time.Minute), false
	if files, _ := vsDropMarksBefore(&p, ran); files || p.Recompare {
		t.Fatal("compared since")
	}
}

// Rule 400: the copy is read back before anything stops, and an agent that
// cannot do that does not hold the cutover up.
func TestACutoverChecksTheCopyBeforeItStopsAnything(t *testing.T) {
	a := newCatchUpAgent(replStateIdle, 5*time.Minute)
	if err := a.hooks().Prove(); err != nil || !reflect.DeepEqual(a.acts, []string{"verify-ahead"}) || a.left != 0 || !strings.Contains(a.said[0], "Nothing is stopped yet") {
		t.Fatal(err, a.acts, a.said)
	}
	a = newCatchUpAgent(replStateIdle, 5*time.Minute)
	a.fail = "chunk 7 differs"
	if err := a.hooks().Prove(); err == nil || !strings.Contains(err.Error(), "Nothing was stopped") || len(a.acts) != 2 {
		t.Fatal("it is tried once more, then the cutover ends before the stop", err, a.acts)
	}
	old := newCatchUpAgent(replStateIdle, 5*time.Minute)
	c := old.hooks()
	c.Act = func(string) error { return errors.New("unknown action") }
	if err := c.Prove(); err != nil {
		t.Fatal(err)
	}
	files := newCatchUpAgent(replStateIdle, 5*time.Minute)
	files.job.Spec.Disks = nil
	if err := files.hooks().Prove(); err != nil || len(files.acts) != 0 {
		t.Fatal(err, files.acts)
	}
	carried := newCatchUpAgent(replStateCutDone, 5*time.Minute)
	if err := carried.hooks().Prove(); err != nil || len(carried.acts) != 0 {
		t.Fatal(err, carried.acts)
	}
	// Reading a large copy back takes long and sends nothing.
	busy := newCatchUpAgent(replStateSyncing, time.Hour)
	busy.left, busy.job.IdleSeconds, busy.job.Status.Phase = 40, int64(lcCatchUpIdle/time.Second), "finishing"
	if err := busy.hooks().Prove(); err != nil || len(busy.acts) != 1 {
		t.Fatal(err, busy.acts)
	}
}

// Rule 406.
func TestOnlyDrivesWithAnOldCopyAreCopiedAgainFirst(t *testing.T) {
	now := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	old, fresh := now.Add(-3*time.Hour), now.Add(-2*time.Minute)
	plan := &vsPlan{Pairs: []vsPair{
		{Letter: "D", Dest: `D:\`, LastPass: old}, {Letter: "E", Dest: `E:\`, LastPass: fresh},
		{Letter: "F", LastPass: old}, {Letter: "G", Dest: `G:\`}, {Letter: "H", Dest: `H:\`, LastPass: old}}}
	if got := lcOldDrives(plan, []string{"h"}, now); len(got) != 1 || got[0] != "D" {
		t.Fatal(got)
	}
	if got := lcOldDrives(nil, nil, now); got != nil {
		t.Fatal(got)
	}
}
