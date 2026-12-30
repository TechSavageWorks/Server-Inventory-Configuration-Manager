package main

// A roll back whose new host goes away does not know whether the new VM went
// off (Hyper-V lab, 2026-12-30: both VMs were off, and the roll back said that
// the new one was not off). So it says that it isn't known, the new host is
// read again until it answers, and what it shows is what the plan says
// (rule 648). It only reads.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// rbUnsureWords are in the message of a roll back that could not read the new
// VM. rbUnsure in index.html reads them too.
const rbUnsureWords = "It isn't known whether the new VM is off"

func rbUnsureText(rec rbRecord) string {
	where := "its host"
	if rec.New.Kind == "platform" {
		where = vmTargetLabel(rec.New.Platform)
	} else if rec.New.Host != "" {
		where = rec.New.Host
	}
	return rbUnsureWords + ", because " + where + " could not be read. The old VM was not started, so this server may be down. It is read again by itself; choose Roll back again once it answers."
}

// rbCutShortWords are in the message of a roll back that the application left
// in the middle; rbUnsure in index.html reads them too.
const rbCutShortWords = "The application closed while this roll back ran"

const rbCutShortText = rbCutShortWords + ", so this server may be down. What the hosts show now is being read; choose Roll back again to finish it."

// rbUnsure reports whether a roll back ended without knowing what it left.
func rbUnsure(rec rbRecord) bool {
	return rec.State == rbStateFailed && (strings.Contains(rec.Message, rbUnsureWords) || rbCutShort(rec))
}

// rbNothingDone begins the words of a roll back whose new VM was not off.
const rbNothingDone = "Nothing was rolled back"

// rbMayGoOff reports whether the new VM of a roll back that ended with "not
// off" can still be shutting down as ordered: a system takes its time, also
// when the connection or the application that gave the order is gone.
func rbMayGoOff(rec rbRecord, now time.Time) bool {
	return rec.State == rbStateFailed && strings.HasPrefix(rec.Message, rbNothingDone) && now.Sub(rec.Started) < rbShutdownWait+2*time.Minute
}

// rbSettleWentOff is for a new VM that went off after all.
func rbSettleWentOff(saved, watched *rbRecord) error {
	if saved.State != rbStateFailed || !strings.HasPrefix(saved.Message, rbNothingDone) || !saved.Finished.Equal(watched.Finished) {
		return errors.New("this roll back is not the latest any more")
	}
	for i := range saved.Steps {
		if step := &saved.Steps[i]; step.Key == "stop" || step.Key == "check" {
			step.State, step.Message, step.At = rbStepOK, "The new VM is off.", time.Now().UTC()
		}
	}
	saved.State, saved.Message = rbStatePartial, "The new VM went off after the roll back had stopped, and the old VM was not started. Choose Roll back again to finish."
	return nil
}

// rbAppendLog adds a line to a roll back's own log. A log that was removed is
// not started again.
func rbAppendLog(path, text string, now time.Time) {
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s %s\r\n", uiLogStamp(now), text)
}

func rbCutShort(rec rbRecord) bool {
	return rec.State == rbStateFailed && strings.HasPrefix(rec.Message, rbCutShortWords)
}

// rbSettleCutShort ends a roll back that the application left in the middle.
// The old VM is started last, so one that runs means that every step before
// was done. old is rbAnswerOff, or anything else for a VM that is on; asked is
// false for an old machine whose host can't be read.
func rbSettleCutShort(saved, watched *rbRecord, state, old string, asked bool) error {
	if !rbCutShort(*saved) || !saved.Finished.Equal(watched.Finished) {
		return errors.New("this roll back is not the latest any more")
	}
	if state != "off" {
		word := map[string]string{"running": "runs"}[state]
		if word == "" {
			word = "is not off (" + state + ")"
		}
		saved.Message = rbNothingDone + ": the application closed while it ran. The new VM " + word + ", and the old VM was not started. Roll back again when you want to go back."
		return nil
	}
	now := time.Now().UTC()
	ran := asked && old != rbAnswerOff
	for i := range saved.Steps {
		step := &saved.Steps[i]
		switch {
		case step.Key == "stop" || step.Key == "check":
			step.State, step.Message, step.At = rbStepOK, "The new VM is off.", now
		case ran && step.Key == "start":
			step.State, step.Message, step.At = rbStepOK, "The old VM "+saved.Source.Name+" runs.", now
		case ran:
			step.State = rbStepOK
		}
	}
	if ran {
		saved.State = rbStateDone
		saved.Message = saved.Name + " is rolled back: the new VM is off and disconnected, and " + rbOldStarted + " " + rbAfterHelp(*saved)
		return nil
	}
	saved.State, saved.Message = rbStatePartial, "The new VM is off, but the old VM was not started, because the application closed during the roll back. Choose Roll back again to finish."
	return nil
}

// rbReason is an error's text without its closing full stop: the sentence
// around it has its own.
func rbReason(err error) string {
	var said *userMsg
	if errors.As(err, &said) {
		return strings.TrimRight(said.Say, ". ")
	}
	return strings.TrimRight(err.Error(), ". ")
}

// rbSettleNew writes what the new host shows into the saved record of this
// roll back; a newer roll back of the same cutover keeps its own words.
func rbSettleNew(saved, watched *rbRecord, state string) error {
	if !rbUnsure(*saved) || !saved.Finished.Equal(watched.Finished) {
		return errors.New("this roll back is not the latest any more")
	}
	step := func(key, state, message string) {
		for i := range saved.Steps {
			if saved.Steps[i].Key == key {
				saved.Steps[i].State, saved.Steps[i].Message, saved.Steps[i].At = state, message, time.Now().UTC()
			}
		}
	}
	if state == "off" {
		step("stop", rbStepOK, "The new VM is off. The connection to its host was lost while it shut down.")
		step("check", rbStepOK, "The new VM is off.")
		saved.State, saved.Message = rbStatePartial, "The new VM is off, but the old VM was not started, because the connection to the new VM's host was lost. Choose Roll back again to finish."
		return nil
	}
	word := map[string]string{"running": "runs"}[state]
	if word == "" {
		word = "is not off (" + state + ")"
	}
	step("stop", rbStepFailed, "The new VM "+word+".")
	step("check", rbStepSkipped, "")
	saved.Message = rbNothingDone + ": the new VM " + word + ", and the old VM was not started. Roll back again when you want to go back."
	return nil
}

// rbWatchNew reads the new VM until its host answers: every minute, and every
// five minutes after the first hour. settle returns false to go on.
func rbWatchNew(began time.Time, settle func() bool, sleep func(time.Duration), now func() time.Time) {
	for {
		if now().Sub(began) < time.Hour {
			sleep(time.Minute)
		} else {
			sleep(5 * time.Minute)
		}
		if settle() {
			return
		}
	}
}
