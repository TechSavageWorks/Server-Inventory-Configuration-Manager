package main

import (
	"strings"
	"testing"
	"time"
)

func TestASilentServerIsNamedAfterTwoMisses(t *testing.T) {
	var s vsAnswers
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for i, c := range []struct {
		answered, silent bool
	}{{true, false}, {false, false}, {true, false}, {false, false}, {false, true}, {false, true}, {true, false}, {false, false}} {
		since := s.Note(c.answered, at.Add(time.Duration(i)*vsAnswerEvery))
		if since.IsZero() == c.silent {
			t.Fatalf("answer %d: silent since %v", i, since)
		}
		if c.silent && !since.Equal(at.Add(3*vsAnswerEvery)) {
			t.Fatalf("silent since %v, not since the first miss", since)
		}
	}
}

func TestAWaitEndsWithTheAnswer(t *testing.T) {
	for _, c := range []struct {
		after int // silent that many times
		wait  time.Duration
		ok    bool
		asked int
	}{{0, 0, true, 1}, {9, 0, false, 1}, {3, time.Minute, true, 4}, {99, time.Minute, false, 12}} {
		at, asked := time.Unix(0, 0), 0
		ok := vsAwait(c.wait, 5*time.Second, func() time.Time { return at }, func(d time.Duration) bool { at = at.Add(d); return true }, func() bool { asked++; return asked > c.after })
		if ok != c.ok || asked != c.asked {
			t.Fatalf("%+v: %v after %d", c, ok, asked)
		}
	}
	if vsShareHost(`\\srv-a\D$`) != "srv-a" || vsShareHost(`D:\Data`) != "" {
		t.Fatal("host of a share")
	}
}

func TestASilentServerIsNoRobocopyFault(t *testing.T) {
	r := vsJudgePass(vsPassInput{Letter: "D", Final: true, Code: -1, RunErr: errVSSilent})
	if r.State != "failed" || !strings.HasPrefix(r.Error, "The old server stopped answering") || len(r.FailedDetails) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestTheWaitCountsFromTheFirstMissedAnswer(t *testing.T) {
	var s vsSilences
	at := time.Unix(1000, 0)
	left := func(after time.Duration) time.Duration { return s.Left("SRV-A", 2*time.Minute, at.Add(after)) }
	if left(0) != 2*time.Minute {
		t.Fatal("a server that answers has the whole wait")
	}
	for _, d := range []time.Duration{0, 20 * time.Second, 105 * time.Second} {
		s.Note("srv-a", false, at.Add(d))
	}
	if got := left(105 * time.Second); got != 15*time.Second {
		t.Fatalf("left %v after 105 seconds of silence", got)
	}
	if got := left(3 * time.Minute); got != 0 {
		t.Fatalf("left %v for the next drive", got)
	}
	if got := left(10 * time.Minute); got != 2*time.Minute {
		t.Fatalf("left %v for a Retry much later", got)
	}
	s.Note("Srv-A", true, at.Add(106*time.Second))
	if left(107*time.Second) != 2*time.Minute {
		t.Fatal("an answer ends the silence")
	}
}

func TestACopyThatEndedOnSilenceIsNotRepeated(t *testing.T) {
	r := vsJudgePass(vsPassInput{Letter: "D", Final: true, Code: -1, RunErr: errVSSilent})
	plan := &vsPlan{Pairs: []vsPair{{Letter: "C", Dest: `E:\C`, State: "done", FinalOK: true}, {Letter: "D", Dest: `E:\D`, State: r.State, Error: r.Error}, {Letter: "F", Dest: `E:\F`, State: "failed", Error: "3 files could not be copied."}}}
	if !vsEndedSilent(plan, []string{"D"}) || vsEndedSilent(plan, []string{"C", "F"}) {
		t.Fatal("only a drive that ended on the silence counts")
	}
}

// Windows tries a dead share for a minute and a half; a last copy that
// already waited doesn't wait for that too (rule 721).
func TestWithinTakesALateAnswerAsNone(t *testing.T) {
	hold := make(chan struct{})
	defer close(hold)
	if _, ok := vsWithin(10*time.Millisecond, func() error { <-hold; return nil }); ok {
		t.Fatal("a read that never ends counted as answered")
	}
	if err, ok := vsWithin(5*time.Second, func() error { return errVSSilent }); !ok || err != errVSSilent {
		t.Fatal("an answer in time was lost", err, ok)
	}
}
