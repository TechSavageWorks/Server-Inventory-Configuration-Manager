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
	rbOldOffNow   = "the old one was started, but it is off now. Start it on its host, and look at its console."
)

const (
	rbAnswerStarting = "starting"
	rbAnswerYes      = "yes"
	rbAnswerNo       = "no"
	rbAnswerOff      = "off"
	rbAnswerUnknown  = ""
)

const (
	// rbAnswerSay: this long without an answer is said. rbAnswerStop: an old
	// VM with a slow start still gets its good word until then.
	rbAnswerEvery = 15 * time.Second
	rbAnswerSay   = 10 * time.Minute
	rbAnswerStop  = time.Hour
)

var rbAnswerWords = map[string]string{
	rbAnswerStarting: rbOldStarting, rbAnswerYes: rbOldBack, rbAnswerNo: rbOldSilent, rbAnswerOff: rbOldOffNow, rbAnswerUnknown: rbOldStarted,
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

// rbAnswerOf judges one reading. A host that can't tell (no VMware Tools, or
// the heartbeat turned off) gives rbAnswerUnknown.
func rbAnswerOf(power, heartbeat string) string {
	switch {
	case power == "poweredOff":
		return rbAnswerOff
	case heartbeat == "ok" || heartbeat == "degraded":
		return rbAnswerYes
	case heartbeat == "noContact" || heartbeat == "lostCommunication":
		return rbAnswerNo
	}
	return rbAnswerUnknown
}

// rbSetAnswer writes an answer into the saved record of this roll back; a
// newer roll back of the same cutover keeps its own words.
func rbSetAnswer(saved, watched *rbRecord, answer string) error {
	if saved.State != rbStateDone || !saved.Finished.Equal(watched.Finished) {
		return errors.New("this roll back is not the latest any more")
	}
	saved.Message = rbAnswerMessage(saved.Message, answer)
	for i := range saved.Steps {
		if saved.Steps[i].Key == "start" && saved.Steps[i].State == rbStepOK && answer == rbAnswerYes {
			saved.Steps[i].Message = "The old VM " + saved.Source.Name + " runs, and its system answers."
		}
	}
	return nil
}

// rbWatch reads until the system answers, and tells what changed. say returns
// false to stop.
func rbWatch(read func() (string, error), sleep func(time.Duration), now func() time.Time, say func(string) bool) {
	began, said, last := now(), rbAnswerStarting, rbAnswerUnknown
	for {
		if answer, err := read(); err == nil {
			last = answer
		}
		if last == rbAnswerYes {
			say(last)
			return
		}
		waited := now().Sub(began)
		if waited >= rbAnswerSay && last != said {
			if !say(last) {
				return
			}
			said = last
		}
		if waited >= rbAnswerStop {
			return
		}
		sleep(rbAnswerEvery)
	}
}
