package main

import (
	"errors"
	"strings"
	"time"
)

// robocopy waits minutes for a server that is gone before it gives up, and
// all that time the drive said "Checking changes" (rule 708). While a pass
// runs, the old server's file sharing port is asked now and then.

const (
	vsAnswerEvery = 15 * time.Second
	vsAnswerLimit = 5 * time.Second
	// One missed answer is a busy server or a lost packet, not an outage.
	vsAnswerMisses = 2
)

// vsAnswers counts the answers in a row that did not come.
type vsAnswers struct {
	missed int
	since  time.Time
}

// Note takes one answer and returns since when the server has been silent,
// or the zero time while it counts as answering.
func (s *vsAnswers) Note(answered bool, now time.Time) time.Time {
	if answered {
		*s = vsAnswers{}
		return time.Time{}
	}
	if s.missed++; s.missed == 1 {
		s.since = now
	}
	if s.missed < vsAnswerMisses {
		return time.Time{}
	}
	return s.since
}

// A last copy that fails because the network went waits this long for the old
// server to come back before the cutover stops and asks (rule 709).
const (
	vsFinalAnswerWait  = 2 * time.Minute
	vsFinalAnswerEvery = 5 * time.Second
)

// errVSSilent ends a pass instead of comparing a whole drive against a server
// that is gone.
var errVSSilent = errors.New("The old server stopped answering during the copy. What was already copied is kept. Check that it is on and its network works, then copy again")

// vsShareHost is the server of a share path, "" for a local folder.
func vsShareHost(source string) string {
	if !strings.HasPrefix(source, `\\`) {
		return ""
	}
	return strings.SplitN(source[2:], `\`, 2)[0]
}

// vsAwait asks until the server answers or the wait is over.
func vsAwait(wait, every time.Duration, now func() time.Time, pause func(time.Duration) bool, answers func() bool) bool {
	end := now().Add(wait)
	for {
		if answers() {
			return true
		}
		if !now().Add(every).Before(end) || !pause(every) {
			return false
		}
	}
}
