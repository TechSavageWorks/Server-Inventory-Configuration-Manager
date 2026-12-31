package main

// A roll back starts the old VM, and "started" is not "works": in the lab one
// stood at Automatic Repair while its roll back said that it was back
// (2026-12-29). So the host is asked whether the system inside answers, and
// the roll back says what was found (rule 643). It only reads.

import (
	"errors"
	"strings"
	"time"
)

// The closing words of a roll back about the old VM. rbOldVMNow reads them,
// and so does rbOldNow in index.html.
const (
	rbOldStarted  = "the old one was started."
	rbOldStarting = "the old one is starting. Whether its system answers is being checked."
	rbOldBack     = "the old one is back: its system answers."
	rbOldSilent   = "the old one was started, but its system has not answered yet. Open its console on its host and see what it shows: it may still start, or stand at a repair screen."
	rbOldMute     = "the old one was started; its heartbeat service is off, so the application can't tell whether its system answers."
	rbOldOffNow   = "the old one was started, but it is off now. Start it on its host, and look at its console."
)

const (
	rbAnswerStarting = "starting"
	rbAnswerYes      = "yes"
	rbAnswerNo       = "no"
	rbAnswerOff      = "off"
	rbAnswerMute     = "mute"
	rbAnswerUnknown  = ""
)

const (
	// rbAnswerSay: this long without an answer is said. rbAnswerStop: an old
	// VM with a slow start still gets its good word until then.
	rbAnswerEvery = 15 * time.Second
	rbAnswerSay   = 10 * time.Minute
	rbAnswerStop  = time.Hour
	// rbAnswerOffFor: an old VM read as off for this long was turned off again.
	rbAnswerOffFor = time.Minute
	// rbAnswerTry: a check taken up after the application was closed tries
	// this long to reach the host before it says that it can't tell.
	rbAnswerTry = 2 * time.Minute
)

var rbAnswerWords = map[string]string{
	rbAnswerStarting: rbOldStarting, rbAnswerYes: rbOldBack, rbAnswerNo: rbOldSilent, rbAnswerOff: rbOldOffNow, rbAnswerMute: rbOldMute, rbAnswerUnknown: rbOldStarted,
}

// rbAnswerMessage puts what is known now about the old VM into a roll back's
// closing words. Other messages stay as they are.
func rbAnswerMessage(message, answer string) string {
	for _, words := range rbAnswerWords {
		if strings.Contains(message, words) {
			return strings.Replace(message, words, rbAnswerWords[answer], 1)
		}
	}
	return message
}

// rbAnswerWatched reports whether a finished roll back started an old VM
// whose host tells if the system inside answers.
func rbAnswerWatched(rec rbRecord) bool {
	return rec.State == rbStateDone && strings.Contains(rec.Message, rbOldStarted) && (rec.Source.Kind == "hyperv" || rec.Source.Kind == "vmware")
}

// rbAnswerSince is when the old VM was started: the clean-up of the new VM
// that follows can take long, and is no start time of the old one.
func rbAnswerSince(rec rbRecord) time.Time {
	for _, step := range rec.Steps {
		if step.Key == "start" && step.State == rbStepOK && !step.At.IsZero() {
			return step.At
		}
	}
	return rec.Finished
}

// rbAnswerOf judges one reading. A host that can't tell (no VMware Tools)
// gives rbAnswerUnknown.
func rbAnswerOf(power, heartbeat string) string {
	switch {
	case power == "poweredOff":
		return rbAnswerOff
	case heartbeat == "ok" || heartbeat == "degraded":
		return rbAnswerYes
	case heartbeat == "noContact" || heartbeat == "lostCommunication":
		return rbAnswerNo
	case heartbeat == "disabled":
		return rbAnswerMute
	}
	return rbAnswerUnknown
}

// rbSetAnswer writes an answer into the saved record of this roll back; a
// newer roll back of the same cutover keeps its own words.
func rbSetAnswer(saved, watched *rbRecord, answer string) error {
	if saved.State != rbStateDone || !saved.Finished.Equal(watched.Finished) {
		return errors.New("this roll back is not the latest any more")
	}
	if answer == rbAnswerUnknown && rbAnswerBad(*saved) {
		return nil // What was found before stands until something else is known (rule 661).
	}
	saved.Message = rbAnswerMessage(saved.Message, answer)
	for i := range saved.Steps {
		if saved.Steps[i].Key == "start" && saved.Steps[i].State == rbStepOK && answer == rbAnswerYes {
			saved.Steps[i].Message = "The old VM " + saved.Source.Name + " runs, and its system answers."
		}
	}
	return nil
}

// rbAnswerOpen reports whether the check of a finished roll back never came
// to an end, because the application was closed.
func rbAnswerOpen(rec rbRecord) bool {
	return rec.State == rbStateDone && strings.Contains(rec.Message, rbOldStarting)
}

// rbAnswerBad reports whether the roll back's closing words say that the old
// VM does not work. That can change later, so it is read again after a start
// and with Check now (lab fault 309).
func rbAnswerBad(rec rbRecord) bool {
	return rec.State == rbStateDone && (strings.Contains(rec.Message, rbOldSilent) || strings.Contains(rec.Message, rbOldOffNow)) && (rec.Source.Kind == "hyperv" || rec.Source.Kind == "vmware")
}

// rbAnswerAgain: an answer older than this is not read again by itself.
const rbAnswerAgain = 14 * 24 * time.Hour

// rbWatch reads until the system answers, and tells what changed. started is
// when the roll back started the old VM. say returns false to stop.
func rbWatch(started time.Time, read func() (string, error), sleep func(time.Duration), now func() time.Time, say func(string) bool) {
	began, said, last, got := now(), rbAnswerStarting, rbAnswerUnknown, false
	if started.IsZero() || started.After(began) {
		started = began
	}
	since := now()
	for {
		if answer, err := read(); err == nil {
			if answer != rbAnswerOff || last != rbAnswerOff {
				since = now()
			}
			last, got = answer, true
		}
		if last == rbAnswerYes {
			say(last)
			return
		}
		waited, tried := now().Sub(started), got || now().Sub(began) >= rbAnswerTry
		// Waiting doesn't change a heartbeat service that is off, or a VM that
		// stays off.
		if tried && (waited >= rbAnswerSay || last == rbAnswerMute || last == rbAnswerOff && now().Sub(since) >= rbAnswerOffFor) && last != said {
			if !say(last) {
				return
			}
			said = last
		}
		if tried && waited >= rbAnswerStop {
			return
		}
		sleep(rbAnswerEvery)
	}
}
