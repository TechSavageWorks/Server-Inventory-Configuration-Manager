package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type rbCutOps struct {
	rbFakeOps
	stops  []error
	states []string // "" can't be read
}

func (f *rbCutOps) StopNew(ctx context.Context, rec *rbRecord, turnOff bool, log func(string)) ([]rbAdapter, error) {
	f.calls = append(f.calls, "stop")
	err := f.stops[0]
	if len(f.stops) > 1 {
		f.stops = f.stops[1:]
	}
	if err != nil {
		return nil, err
	}
	return []rbAdapter{{Name: "Network Adapter", Switch: "LAN"}}, nil
}

func (f *rbCutOps) NewState(ctx context.Context, rec *rbRecord) (string, error) {
	f.calls = append(f.calls, "state")
	state := f.states[0]
	if len(f.states) > 1 {
		f.states = f.states[1:]
	}
	if state == "" {
		return "", &userMsg{Say: "This computer could not reach HV02", Do: "Check it."}
	}
	return state, nil
}

// The new host's network was cut just after the new VM took the order to shut
// down: the roll back said that it was not off (Hyper-V lab, 2026-12-30).
func TestARollBackThatLostTheNewHostSaysSo(t *testing.T) {
	cut := errors.New("the connection was lost.")
	options := rbOptions{TurnOff: true, Reconnect: true, Start: true}
	run := func(stops []error, states ...string) (rbRecord, string) {
		ops := &rbCutOps{stops: stops, states: states}
		rec := rbSample()
		rec.New.Host = "HV02"
		ended := rbRun(context.Background(), rec, options, ops, nil)
		for _, step := range ended.Steps {
			if strings.Contains(step.Message, "..") {
				t.Errorf("two full stops: %q", step.Message)
			}
		}
		return ended, strings.Join(ops.calls, ",")
	}
	// Read as off after all: the roll back goes on.
	if ended, calls := run([]error{cut, nil}, "off"); ended.State != rbStateDone || calls != "stop,state,stop,state,reconnect,start" || len(ended.New.Adapters) != 1 {
		t.Fatalf("%s %s %+v", ended.State, calls, ended.New)
	}
	if ended, calls := run([]error{cut}, "running"); rbUnsure(ended) || !strings.Contains(ended.Message, "not off") || strings.Contains(calls, "start") {
		t.Fatalf("%s %s", ended.Message, calls)
	}
	if ended, calls := run([]error{cut}, "off"); !mbHalf(ended) || strings.Contains(calls, "start") {
		t.Fatalf("off but not disconnected: %+v %s", ended, calls)
	}
	for name, stops := range map[string][]error{"during the shutdown": {cut}, "after it": {nil}} {
		ended, calls := run(stops, "")
		if !rbUnsure(ended) || !strings.Contains(ended.Message, "may be down") || !strings.Contains(ended.Message, "HV02") || strings.Contains(ended.Message, "not touched") || strings.Contains(calls, "start") || mbRollbackMarks(ended) {
			t.Fatalf("%s: %+v %s", name, ended, calls)
		}
	}
}

func mbHalf(rec rbRecord) bool {
	rec.Plan = "Wave 1"
	return rec.State == rbStatePartial && rbHalfDone(true, rec.Message) && mbRollbackMarks(rec)
}

func TestWhatTheNewHostShowsLaterEndsTheRollBack(t *testing.T) {
	ops := &rbCutOps{stops: []error{errors.New("lost")}, states: []string{""}}
	ended := rbRun(context.Background(), rbSample(), rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	off := ended
	off.Steps = append([]rbStep{}, ended.Steps...)
	if err := rbSettleNew(&off, &ended, "off"); err != nil || !mbHalf(off) || rbUnsure(off) {
		t.Fatalf("%v %+v", err, off)
	}
	on := ended
	on.Steps = append([]rbStep{}, ended.Steps...)
	if err := rbSettleNew(&on, &ended, "running"); err != nil || on.State != rbStateFailed || rbUnsure(on) || !strings.Contains(on.Message, "the new VM runs") {
		t.Fatalf("%v %+v", err, on)
	}
	newer := ended
	newer.Finished = newer.Finished.Add(time.Minute)
	if rbSettleNew(&newer, &ended, "off") == nil || rbSettleNew(&off, &ended, "off") == nil {
		t.Error("a newer end was changed")
	}
	// The check goes on after the application was closed.
	store := &rbStore{path: filepath.Join(t.TempDir(), "rollbacks.json")}
	if err := store.Add(ended); err != nil {
		t.Fatal(err)
	}
	if open := store.RecoverInterrupted(); len(open) != 1 || !rbUnsure(open[0]) {
		t.Fatalf("%+v", open)
	}
	at, reads := time.Now(), 0
	began := at
	rbWatchNew(at, func() bool { reads++; return reads == 62 }, func(d time.Duration) { at = at.Add(d) }, func() time.Time { return at })
	if took := at.Sub(began); took != time.Hour+10*time.Minute {
		t.Errorf("read after %s", took)
	}
}

// After Use this VM and finish the cutover the new VM had run for longer than
// the cutover's own time says.
func TestDataWarningCountsFromTheNewVMsFirstStart(t *testing.T) {
	now := time.Now()
	rec := rbSample()
	rec.CutoverAt, rec.NewSince = now.Add(-10*time.Minute), now.Add(-35*time.Minute)
	if text := rbDataWarning(rec, now); !strings.Contains(text, "since it first ran") || !strings.Contains(text, "35 min") {
		t.Error(text)
	}
	rec.NewSince = time.Time{}
	if text := rbDataWarning(rec, now); !strings.Contains(text, "since the cutover") {
		t.Error(text)
	}
}

// The application was closed in the middle of a roll back: Jobs said "Cut over"
// with no word of it, whatever the hosts showed.
func TestARollBackCutShortEndsWithWhatTheHostsShow(t *testing.T) {
	store := &rbStore{path: filepath.Join(t.TempDir(), "rollbacks.json")}
	rec := rbSample()
	rec.Plan, rec.CutoverAt = "Wave 1", time.Now()
	if err := store.Add(rbStarting(rec, rbOptions{TurnOff: true, Reconnect: true, Start: true}, "", time.Now())); err != nil {
		t.Fatal(err)
	}
	open := store.RecoverInterrupted()
	if len(open) != 1 || !rbUnsure(open[0]) || !rbCutShort(open[0]) || !strings.Contains(open[0].Message, "may be down") || mbRollbackMarks(open[0]) {
		t.Fatalf("%+v", open)
	}
	if again := store.RecoverInterrupted(); len(again) != 1 {
		t.Fatalf("the check goes on after another restart: %+v", again)
	}
	settle := func(state, old string, asked bool) rbRecord {
		saved := open[0]
		saved.Steps = append([]rbStep{}, open[0].Steps...)
		if err := rbSettleCutShort(&saved, &open[0], state, old, asked); err != nil || rbUnsure(saved) {
			t.Fatalf("%v %+v", err, saved)
		}
		return saved
	}
	if done := settle("off", rbAnswerNo, true); done.State != rbStateDone || !rbAnswerWatched(done) || !mbRollbackMarks(done) {
		t.Errorf("the old VM runs: %+v", done)
	}
	if half := settle("off", rbAnswerOff, true); !mbHalf(half) {
		t.Errorf("both are off: %+v", half)
	}
	if half := settle("off", "", false); !mbHalf(half) {
		t.Errorf("an old machine that can't be asked: %+v", half)
	}
	if on := settle("running", "", false); on.State != rbStateFailed || !strings.Contains(on.Message, "The new VM runs") {
		t.Errorf("the new VM still runs: %+v", on)
	}
	// What the old host doesn't tell is not taken for "off".
	newer := open[0]
	newer.Finished = newer.Finished.Add(time.Minute)
	if rbSettleCutShort(&newer, &open[0], "off", rbAnswerOff, true) == nil {
		t.Error("a newer end was changed")
	}
}

// "Not off" can turn into "off" minutes later: the system in the new VM takes
// its time to shut down, also when the connection that gave the order is gone.
func TestANewVMThatGoesOffLaterIsNotLeftUnsaid(t *testing.T) {
	ops := &rbCutOps{stops: []error{errors.New("lost")}, states: []string{"running"}}
	ended := rbRun(context.Background(), rbSample(), rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	if !rbMayGoOff(ended, time.Now()) || rbUnsure(ended) || rbMayGoOff(ended, time.Now().Add(rbShutdownWait+3*time.Minute)) {
		t.Fatalf("%+v", ended)
	}
	off := ended
	off.Steps = append([]rbStep{}, ended.Steps...)
	if err := rbSettleWentOff(&off, &ended); err != nil || !mbHalf(off) || rbMayGoOff(off, time.Now()) {
		t.Fatalf("%v %+v", err, off)
	}
	if rbSettleWentOff(&off, &ended) == nil {
		t.Error("a newer end was changed")
	}
}

// What is found after a roll back ended stands in its own log too, and an old
// VM that was turned off again is said after a minute, not after ten.
func TestWhatIsFoundLaterIsInTheLogAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r1.log")
	rbAppendLog(path, "later", time.Now())
	if _, err := os.Stat(path); err == nil {
		t.Error("a removed log was started again")
	}
	if err := os.WriteFile(path, []byte("first\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rbAppendLog(path, "later", time.Now())
	if data, _ := os.ReadFile(path); !strings.HasPrefix(string(data), "first\r\n") || !strings.HasSuffix(string(data), " later\r\n") {
		t.Errorf("%q", data)
	}
	now := time.Now()
	var said []string
	answers := []string{rbAnswerNo, rbAnswerOff, rbAnswerOff, rbAnswerOff, rbAnswerOff, rbAnswerOff, rbAnswerYes}
	rbWatch(now, func() (string, error) {
		answer := answers[0]
		if len(answers) > 1 {
			answers = answers[1:]
		}
		return answer, nil
	}, func(d time.Duration) { now = now.Add(d) }, func() time.Time { return now }, func(answer string) bool { said = append(said, answer); return true })
	if strings.Join(said, " ") != "off yes" {
		t.Error(said)
	}
}
