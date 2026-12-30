package main

// A roll back whose new host goes away does not know whether the new VM went
// off (Hyper-V lab, 2026-12-30: both VMs were off, and the roll back said that
// the new one was not off). So it says that it isn't known, the new host is
// read again until it answers, and what it shows is what the plan says
// (rule 648). It only reads.

import (
	"errors"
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

// rbUnsure reports whether a roll back ended without knowing its new VM.
func rbUnsure(rec rbRecord) bool {
	return rec.State == rbStateFailed && strings.Contains(rec.Message, rbUnsureWords)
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
	saved.Message = "Nothing was rolled back: the new VM " + word + ", and the old VM was not started. Roll back again when you want to go back."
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
