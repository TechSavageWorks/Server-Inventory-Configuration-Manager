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
