package main

import (
	"errors"
	"strings"
	"sync"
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

// vsSilences knows since when each old server has been silent, across the
// drives of one cutover: a lost connection takes a while to be noticed, and
// the wait for the server counts from its first missed answer, not from there
// and not once per drive (rule 715).
type vsSilences struct {
	mu    sync.Mutex
	hosts map[string]vsSilence
}

type vsSilence struct{ since, last time.Time }

// vsSilenceGap ends a silence that nobody asked about for so long.
const vsSilenceGap = 2 * time.Minute

// vsSilenceAgain is how soon a missed answer is asked for once more.
const vsSilenceAgain = 3 * time.Second

var vsSilent vsSilences

func (s *vsSilences) Note(host string, answered bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	host = strings.ToLower(host)
	if answered {
		delete(s.hosts, host)
		return
	}
	if s.hosts == nil {
		s.hosts = map[string]vsSilence{}
	}
	h, ok := s.hosts[host]
	if !ok || now.Sub(h.last) > vsSilenceGap {
		h.since = now
	}
	h.last = now
	s.hosts[host] = h
}

// Left is how much of the wait is left for a server, all of it for one that
// is not known to be silent.
func (s *vsSilences) Left(host string, wait time.Duration, now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[strings.ToLower(host)]
	if !ok || now.Sub(h.last) > vsSilenceGap {
		return wait
	}
	if wait -= now.Sub(h.since); wait < 0 {
		return 0
	}
	return wait
}

// vsEndedSilent says whether the last copy of any of the drives ended because
// the old server was gone.
func vsEndedSilent(plan *vsPlan, letters []string) bool {
	for _, l := range letters {
		if p, ok := vsPairOf(plan, l); ok && !p.FinalOK && p.State == "failed" && strings.HasPrefix(p.Error, errVSSilent.Error()) {
			return true
		}
	}
	return false
}

// vsSilentReason stands on a drive whose last copy can't go on: neither its
// journal nor a comparison of every file is the matter.
const vsSilentReason = "the old server does not answer"

// silence notes since when the old server is silent, or that it answers again.
func (q *vsPair) silence(since, now time.Time) {
	if !q.NoAnswer.IsZero() && since.IsZero() && now.After(q.NoAnswer) {
		q.SilentSeconds, q.SilentUntil = q.SilentSeconds+now.Sub(q.NoAnswer).Seconds(), now
	}
	q.NoAnswer, q.Silenced = since, q.Silenced || !since.IsZero()
}

// vsShareHost is the server of a share path, "" for a local folder.
func vsShareHost(source string) string {
	if !strings.HasPrefix(source, `\\`) {
		return ""
	}
	return strings.SplitN(source[2:], `\`, 2)[0]
}

// vsGoneLimit is how long a share whose server is silent gets to answer.
// Windows itself tries for a minute and a half (fault 411).
const vsGoneLimit = 10 * time.Second

// vsWithin runs read and takes an answer that comes too late as none.
func vsWithin(limit time.Duration, read func() error) (err error, answered bool) {
	done := make(chan error, 1)
	go func() { done <- read() }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err = <-done:
		return err, true
	case <-timer.C:
		return nil, false
	}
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
