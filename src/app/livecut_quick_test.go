package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// lcQuickClock is a clock that only Sleep moves.
type lcQuickClock struct{ at time.Time }

func (c *lcQuickClock) Now() time.Time        { return c.at }
func (c *lcQuickClock) Sleep(d time.Duration) { c.at = c.at.Add(d) }

// Rule 441: while the old server still answers it is asked every 3 seconds,
// its first quiet check starts the others, and the 20 minutes stay.
func TestTheFirstQuietCheckLetsThePreparationStart(t *testing.T) {
	c := &lcQuickClock{at: time.Date(2026, 12, 23, 21, 53, 26, 0, time.UTC)}
	begun := c.at
	var r lcRunner
	if err := r.Begin("a1", "j1", lcTestPlan(), begun); err != nil {
		t.Fatal(err)
	}
	off := begun.Add(5 * time.Second)
	probe := func() string {
		if c.at.Before(off) {
			return "the agent on 192.0.2.10"
		}
		return ""
	}
	early, firstAt := 0, time.Time{}
	watch := func() lcOffWatch {
		return lcOffWatch{Probe: probe, Sleep: c.Sleep, Now: c.Now, Early: func(first time.Time) { early++; firstAt = first }}
	}
	note, err := r.offWait(watch(), nil)
	if err != nil || early != 1 || c.at.Sub(begun) != 5*time.Second || strings.Contains(strings.ToLower(note), "confirmed off") {
		t.Fatalf("%q %v after %s, early %d", note, err, c.at.Sub(begun), early)
	}
	if !firstAt.Equal(begun.Add(5 * time.Second)) {
		t.Fatal("the first quiet check began", firstAt)
	}
	// Somebody says it is off: every check comes first.
	for _, mode := range []string{"turned-off", "forced"} {
		r.SetOffNext(lcOffNext{Mode: mode})
		begun = c.at
		if note, err = r.offWait(watch(), nil); err != nil || early != 1 || c.at.Sub(begun) != 2*lcOffEvery || !strings.Contains(note, "Confirmed off") {
			t.Fatalf("%s: %q %v after %s", mode, note, err, c.at.Sub(begun))
		}
	}
	// A server that needs long gets the whole window, as before.
	off, begun = c.at.Add(24*time.Hour), c.at
	if _, err = r.offWait(watch(), nil); err == nil || early != 1 || c.at.Sub(begun) < lcOffWait {
		t.Fatalf("%v after %s", err, c.at.Sub(begun))
	}
	if _, ok := cfAsNeedsYou(err); !ok {
		t.Fatal("it no longer waits for a person:", err)
	}
}

// Rule 441: what the checks beside the preparation find decides before this
// server takes the old one's place.
func TestAnAnswerDuringThePreparationStopsTheTakeover(t *testing.T) {
	const up = "file sharing on 192.0.2.10"
	for _, tc := range []struct {
		name     string
		answers  map[int]bool // the check that finds an answer; the first quiet one is 1
		again    error        // what waiting again ends with
		waits    int
		stops    bool
		probes   int
		finished bool // the checks ended before the preparation did
	}{
		{name: "quiet", probes: 2},
		{name: "quiet, long preparation", finished: true, probes: 3},
		{name: "still shutting down", answers: map[int]bool{2: true}, waits: 1, probes: 1},
		{name: "never turns off", answers: map[int]bool{2: true}, again: errors.New("still answers"), waits: 1, stops: true, probes: 1},
		{name: "turned on again", answers: map[int]bool{3: true}, stops: true, probes: 2},
		{name: "turned on later", answers: map[int]bool{4: true}, finished: true, stops: true, probes: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check, waits, confirmed := 1, 0, ""
			probe := func() string {
				if check++; tc.answers[check] {
					return up
				}
				return ""
			}
			release := make(chan struct{})
			m := lcOffRest(probe, time.Now(), lcOffEvery, func(time.Duration) { <-release }, time.Now)
			if tc.finished {
				close(release)
				m.Wait()
			} else {
				time.AfterFunc(20*time.Millisecond, func() { close(release) })
			}
			err := lcOffSettle(m, probe, func(time.Time) (string, error) { waits++; return "Confirmed off: waited", tc.again }, func(n string) { confirmed = n })
			if (err != nil) != tc.stops || waits != tc.waits || check-1 != tc.probes {
				t.Fatalf("%v, %d waits, %d checks", err, waits, check-1)
			}
			if !tc.stops && !strings.Contains(confirmed, "Confirmed off") {
				t.Fatalf("not confirmed: %q", confirmed)
			}
			if tc.name == "turned on again" && (confirmed != "" || !strings.Contains(err.Error(), "answers again ("+up+")")) {
				t.Fatal(confirmed, err)
			}
		})
	}
	// Without checks beside the preparation there is one more, as before.
	if err := lcOffSettle(nil, func() string { return up }, nil, nil); err == nil {
		t.Fatal("an answer right before the restart must stop it")
	}
}

func TestTheShutdownStepSaysWhenItIsConfirmed(t *testing.T) {
	r := lcRunner{view: &lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "shutdown", State: "done", Detail: "Nothing of it answers any more (9 seconds after the request). The other checks run beside the preparation"}}}}
	if lcOldOffNote(r.view, "a1", "j1") != "" {
		t.Fatal("one quiet check is not a confirmation")
	}
	r.ConfirmOff("Confirmed off: nothing answered on 3 checks in a row")
	r.ConfirmOff("something else")
	if got := lcOldOffNote(r.view, "a1", "j1"); got != "Confirmed off: nothing answered on 3 checks in a row" {
		t.Fatal(got)
	}
}

// Rule 441: the restart waits for the last report. On a slow connection it
// goes as soon as the report is out; a lost one gets the time it always had.
func TestTheRestartWaitsForTheLastReport(t *testing.T) {
	start := time.Date(2026, 12, 23, 22, 0, 0, 0, time.UTC)
	running := &lcView{Started: start, Running: true}
	done := &lcView{Started: start, Done: true}
	const console, other = "192.0.2.50:50001", "192.0.2.51:50002"
	type fetch struct {
		after time.Duration
		from  string
	}
	for _, tc := range []struct {
		name    string
		before  []string // who followed the cutover
		fetches []fetch  // who gets the last report, and when
		told    bool
		waited  time.Duration
	}{
		{"fast", []string{console}, []fetch{{0, console}}, true, 0},
		{"slow", []string{console}, []fetch{{12 * time.Second, "192.0.2.50:50009"}}, true, 12 * time.Second},
		{"lost for 15 seconds", []string{console}, []fetch{{15 * time.Second, console}}, true, 15 * time.Second},
		{"lost for longer", []string{console}, nil, false, lcReportWait},
		{"one of two is lost", []string{console, other}, []fetch{{time.Second, other}}, false, lcReportWait},
		{"nobody was seen", nil, nil, false, lcReportWait},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reports lcReports
			reports.Fetched("192.0.2.99:1", &lcView{Started: start.Add(-time.Hour), Running: true}) // an earlier cutover
			for _, b := range tc.before {
				reports.Fetched(b, running)
			}
			c := &lcQuickClock{at: start}
			got := lcWaitTold(func() bool {
				for _, f := range tc.fetches {
					if !c.at.Before(start.Add(f.after)) {
						reports.Fetched(f.from, done)
					}
				}
				return reports.Told(start)
			}, lcReportWait, c.Sleep, c.Now)
			if waited := c.at.Sub(start); got != tc.told || waited != tc.waited {
				t.Fatalf("told %v after %s", got, waited)
			}
			if tc.name == "one of two is lost" && reports.Missing() != " (missing: 192.0.2.50)" {
				t.Fatal(reports.Missing())
			}
		})
	}
	// The log says who followed the cutover and who has the last report, once.
	var reports lcReports
	lines := []string{reports.Fetched(console, running), reports.Fetched(console, running), reports.Fetched(console, done), reports.Fetched(console, done), reports.Fetched(other, &lcView{Started: start})}
	if got := strings.Join(lines, "|"); got != "The application on 192.0.2.50 follows this cutover.||The application on 192.0.2.50 has the last report of this cutover.||" {
		t.Fatal(got)
	}
	if lcReportWait+lcRestartDelay*time.Second < 30*time.Second {
		t.Fatal("a lost connection gets less time than before")
	}
}

func TestARefusedRestartIsAFailedCutover(t *testing.T) {
	r := lcRunner{view: &lcView{Done: true, Steps: []lcStep{{ID: "prepare", State: "done"}, {ID: "restart", State: "done"}}}}
	r.RestartFailed("Windows did not accept the restart.")
	if v := r.View(); v.Done || v.Error == "" || v.Steps[1].State != "failed" || v.Steps[0].State != "done" {
		t.Fatalf("%+v", v)
	}
}

// Rule 441: the services stopped when the old server says, on this clock.
func TestTheDowntimeStartsWithTheStop(t *testing.T) {
	seen := time.Date(2026, 12, 23, 21, 50, 5, 0, time.UTC)
	j := replJobView{StopAgeMs: 2400}
	j.Spec.StopServices = []string{"MSSQLSERVER"}
	// The old server's own clock is an hour off.
	j.Status.ServiceStop = &replSvcProgress{Total: 2, Current: "MSSQLSERVER", StartedAt: seen.Add(-time.Hour)}
	for _, state := range []string{replStateCutover, replStateCutDone} {
		j.Status.State = state
		if got := lcDownFrom(time.Time{}, j, seen); !got.Equal(seen.Add(-2400 * time.Millisecond)) {
			t.Fatal(state, got)
		}
	}
	j.StopAgeMs = 0 // an older agent
	j.Status.State = replStateCutover
	if got := lcDownFrom(time.Time{}, j, seen); !got.Equal(seen) {
		t.Fatal(got)
	}
}

// Rule 441: only a live cutover waits for the server to be off, so only its
// shutdown goes at once.
func TestTheShutdownNoticeSaysTheRealDelay(t *testing.T) {
	a, err := newReplAgent(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.shutdownDelay != 30*time.Second || a.askedShutdownDelay != 2*time.Second {
		t.Fatal(a.shutdownDelay, a.askedShutdownDelay)
	}
	if got := replShutdownNotice(false, a.askedShutdownDelay); strings.Contains(got, "delay") || !strings.HasPrefix(got, "Shutdown requested") {
		t.Fatal(got)
	}
	if got := replShutdownNotice(false, a.shutdownDelay); !strings.HasPrefix(got, fmt.Sprintf("Shutdown requested with a %d-second delay. ", 30)) {
		t.Fatal(got)
	}
}

// Lab, 2026-12-24: a console reads all agents before it reads its targets, and
// the old server that is off held that up for longer than the restart waited.
// A target that cuts over is read by itself.
func TestTheConsoleFollowsARunningCutover(t *testing.T) {
	start := time.Date(2026, 12, 24, 0, 0, 42, 0, time.UTC)
	c := &lcQuickClock{at: start}
	var reports lcReports
	doneAt, lostFrom, lostTo := start.Add(38*time.Second), start.Add(35*time.Second), start.Add(45*time.Second)
	live := replTargetLive{}
	told := time.Time{}
	lcFollow(func() replTargetLive {
		if c.at.After(lostFrom) && c.at.Before(lostTo) {
			live.Reachable = false // the network is away for ten seconds
			return live
		}
		v := &lcView{Started: start, Running: c.at.Before(doneAt), Done: !c.at.Before(doneAt)}
		reports.Fetched("192.0.2.50:50001", v)
		if told.IsZero() && reports.Told(start) {
			told = c.at
		}
		live = replTargetLive{Reachable: true, LastContact: c.at, Info: &replTargetInfo{LiveCut: v}}
		return live
	}, c.Sleep, c.Now)
	if told.IsZero() || told.Sub(lostTo) > lcFollowEvery || !c.at.Equal(told) {
		t.Fatalf("told at %s, followed until %s", told, c.at)
	}
	// A target that stays away is left to the ordinary rounds.
	live = replTargetLive{LastContact: c.at, Info: &replTargetInfo{LiveCut: &lcView{Running: true}}}
	gone := c.at
	lcFollow(func() replTargetLive { return live }, c.Sleep, c.Now)
	if got := c.at.Sub(gone); got != lcFollowAway {
		t.Fatal("followed for", got)
	}
}
