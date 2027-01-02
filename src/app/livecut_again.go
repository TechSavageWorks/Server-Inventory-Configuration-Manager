package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Rule 441: an old server that starts again during its cutover. Its services
// run again then, and people can write to it, while the target already has
// its last copy. A cutover that only waited for it to go off again would
// lose those writes without a word, so it stops instead. The agent's own
// reading of how long its Windows runs settles it. Without that, a server
// that had stopped answering and then answers for lcOffBackFor counts as
// started again too. A stopped cutover asks before it carries on
// (lcCarriedState).

// lcOffBackFor is how long a server that had stopped answering may answer
// again before the cutover stops. One answer can come from a server that is
// still shutting down.
const lcOffBackFor = 20 * time.Second

// errLcRolledBack ends a cutover on this computer that was rolled back while
// it ran.
var errLcRolledBack = errors.New("the move was rolled back, so this cutover ended. This computer stays as it is")

// lcStartedAgain says whether a server whose Windows runs for awake, read at
// at, started after it was first asked to shut down. Both spans are measured
// by one clock each, so the two computers' clocks don't have to agree.
func lcStartedAgain(awake time.Duration, asked, at time.Time) bool {
	return awake > 0 && !asked.IsZero() && awake < at.Sub(asked)
}

// lcBeside keeps the last answer to a question that is asked beside other
// work, at most every five seconds and one at a time.
type lcBeside struct {
	Ask func() (replJobView, error)

	mu    sync.Mutex
	busy  bool
	asked time.Time
	at    time.Time
	view  replJobView
	ok    bool
}

// lcBesideAge is how long an answer counts.
const lcBesideAge = 10 * time.Second

// Last returns the last answer and when it was asked for, and asks again.
// It never waits for longer than a moment, which is enough for a computer
// that answers.
func (b *lcBeside) Last(now time.Time) (replJobView, time.Time, bool) {
	b.mu.Lock()
	if !b.busy && (b.asked.IsZero() || now.Sub(b.asked) >= 5*time.Second) {
		b.busy, b.asked = true, now
		done := make(chan struct{})
		go func() {
			defer close(done)
			view, err := b.Ask()
			b.mu.Lock()
			defer b.mu.Unlock()
			b.busy, b.at, b.view, b.ok = false, now, view, err == nil
		}()
		b.mu.Unlock()
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
		}
		b.mu.Lock()
	}
	defer b.mu.Unlock()
	return b.view, b.at, b.ok && now.Sub(b.at) < lcBesideAge
}

// lcBackText is why a cutover stops when the old server came back.
func lcBackText(started bool, answering string) string {
	if started {
		return fmt.Sprintf("the old server "+lcStartedWords+" (still answering: %s), so its services may run again and what is saved there now is not on this computer. This computer did not take its place. "+lcGoBackWords, answering)
	}
	return fmt.Sprintf("the old server's address answers again (%s). Turn the old server off or disconnect it from the network so only one of the two servers "+lcOffFirstWords, answering)
}

// lcStartedWords are in the reason of every version whose agent said that the
// old server started again.
const lcStartedWords = "started again after it was asked to shut down"

// lcKnowStartedAgain reads StartedAgain from a cutover that a version before
// 3.6.168 stopped: it recorded only CameBack and the reason (rule 672).
func lcKnowStartedAgain(v *lcView) {
	if !v.Failover && len(v.Steps) > 0 && v.Steps[0].ID == "prepare" && len(v.Steps) <= 2 {
		v.Failover = true // versions before 3.6.184 didn't say it
		v.Error = lcFailoverWords(v, v.Error)
	}
	if v.StartedAgain.IsZero() && !v.CameBack.IsZero() && !v.Done && strings.Contains(v.Error, lcStartedWords) {
		v.StartedAgain = v.CameBack
	}
}

// lcGoBackWords end the reason of a cutover that stopped because its old
// server is on again.
const lcGoBackWords = "Choose Roll back the move, then cut over again"

// lcOffFirstWords end it when the old server may have been on all the time.
const lcOffFirstWords = "is on it, then continue"

// lcFailoverWords names the way on after a failover, whose old server was
// never cut over and so has nothing to roll back (rule 710).
func lcFailoverWords(v *lcView, text string) string {
	if v == nil || !v.Failover {
		return text
	}
	text = strings.Replace(text, lcGoBackWords, "Choose Start drive copies to go on copying from it", 1)
	if strings.HasSuffix(text, lcOffFirstWords) {
		text += ". To keep the old server instead, choose Start drive copies"
	}
	return text
}

// calledOff says whether the record is a failover that ended because the old
// server came back before this computer started in its place.
func (v *lcView) calledOff(job string) bool {
	return v != nil && v.Job == job && v.Failover && !v.Running && !v.Done && v.RolledBack.IsZero() && !(v.StartedAgain.IsZero() && v.CameBack.IsZero())
}

// lcSameStart says whether a Windows that has run for up at now already ran
// when something was prepared, with room for a clock that was set meanwhile.
func lcSameStart(prepared, now time.Time, up time.Duration) bool {
	return !prepared.IsZero() && up > 0 && !prepared.After(now) && now.Add(-up).Add(2*time.Minute).Before(prepared)
}

// lcArmedStill says whether a next start that was set again at armed has not
// been used: no restart was asked for, and this process set it (here) or
// Windows runs since before it.
func lcArmedStill(armed, restart time.Time, here bool, now time.Time, up time.Duration) bool {
	return restart.IsZero() && !armed.IsZero() && (here || lcSameStart(armed, now, up))
}

// lcOnAgainText is why a cutover stops when a server that had been confirmed
// off answers again and its agent does not say since when it runs.
func lcOnAgainText(answering string) string {
	return fmt.Sprintf("the old server answers again (%s) after it had been off, so it was most likely turned on again and what is saved there now is not on this computer. This computer did not take its place. "+lcGoBackWords, answering)
}

// lcSureOff says whether the last cutover of this job confirmed the old
// server off and did not see it on since. One that was seen on may be
// shutting down again when a person carries on.
func lcSureOff(v *lcView, agent, job string) bool {
	return lcOldOffNote(v, agent, job) != "" && v.CameBack.IsZero() && v.StartedAgain.IsZero()
}

// AskShutdown records when the old server is first asked to shut down,
// before the request is sent: a Windows that started later was started again.
func (r *lcRunner) AskShutdown(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.offFirstAt.IsZero() {
		r.offFirstAt = at.UTC()
		r.saveLocked()
	}
	if r.view != nil && r.view.AskedOff.IsZero() {
		r.view.AskedOff = at.UTC()
		r.saveLocked()
	}
}

// OffFirstAt is when the old server was first asked to shut down.
func (r *lcRunner) OffFirstAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.offFirstAt
}

// lcRearmer sets this computer's next start again when what a stopped cutover
// prepared is used as it is and no restart step does it (rule 672).
type lcRearmer interface{ Rearm() error }

// cameBack records that the old server came back during this cutover, so
// carrying on asks first whether it was used.
func (r *lcRunner) cameBack(at time.Time, started bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil {
		r.view.CameBack = at.UTC()
		if started {
			r.view.StartedAgain = at.UTC()
		}
		r.saveLocked()
	}
}

// StopFor ends this job's running cutover after what it does right now: it
// was rolled back, so it must not prepare or restart anything any more.
func (r *lcRunner) StopFor(job string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || !r.view.Running || r.view.Job != job || r.mode == "failover" {
		return false
	}
	r.stopAsked, r.stopWhy = true, errLcRolledBack
	return true
}

// lcActStop is a person's Stop the cutover (rule 447).
const lcActStop = "stop"

// errLcHeld ends a cutover that a person stopped before the restart.
var errLcHeld = errors.New("it was stopped as asked, before this computer restarted as the moved server. This computer stays as it is. Choose Continue the cutover to carry on, or Roll back the move")

// Hold is Stop the cutover: this job's running cutover ends after the part it
// works on. A yes means that it cannot restart this computer any more; a no,
// that nothing runs or that the restart was already given out.
func (r *lcRunner) Hold(job string, at time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || !r.view.Running || r.view.Job != job || r.mode == "failover" || r.restarting {
		return false
	}
	if !r.stopAsked {
		r.stopAsked, r.stopWhy, r.view.StopAsked = true, errLcHeld, at.UTC()
		r.saveLocked()
	}
	return true
}

// takeRestart is the last moment at which the cutover can still be stopped.
func (r *lcRunner) takeRestart() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.restarting = !r.stopAsked
	return r.restarting
}

// StopWhy is why this run was stopped.
func (r *lcRunner) StopWhy() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopWhy == nil {
		return errLcRolledBack
	}
	if r.stopWhy == errLcHeld && r.view != nil && !r.view.DownSince.IsZero() {
		return errors.New(errLcHeld.Error() + ". " + lcDownText(r.view.DownSince) + " They stay stopped, and its shared folders stay read-only, until you choose one of the two")
	}
	return r.stopWhy
}

// lcStepsRolledBack takes the choice and the stopped services out of the steps
// of a cutover that was rolled back afterwards: both are over.
func lcStepsRolledBack(steps []lcStep) {
	said, _, _ := strings.Cut(errLcHeld.Error(), ". ")
	for i := range steps {
		if strings.HasPrefix(steps[i].Detail, said+". ") {
			steps[i].Detail = said + ". The move was rolled back afterwards, so the old server runs again"
		}
	}
}

// lcBusyMax is how long a cutover waits for a copy that already runs.
const lcBusyMax = 12 * time.Hour

// lcTakeWhenFree takes the drives for a check as soon as no copy uses them
// (rule 485). wait says so and pauses; stopped ends the wait.
func lcTakeWhenFree(take func() bool, stopped func() error, wait func(time.Duration), now func() time.Time) error {
	start := now()
	for !take() {
		if err := stopped(); err != nil {
			return err
		}
		waited := now().Sub(start)
		if waited >= lcBusyMax {
			return errors.New("a copy of the drives kept running for " + vsSpanText(lcBusyMax) + ". Wait until it ends, then choose the cutover again")
		}
		wait(waited)
	}
	return nil
}

// RolledBackNow says whether a roll back stopped this run.
func (r *lcRunner) RolledBackNow() bool {
	return r.Stopped() && r.StopWhy() == errLcRolledBack
}

// Stopped says whether StopFor or Hold ended this run.
func (r *lcRunner) Stopped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopAsked
}

// lcStopHeard is what the target answered to Stop the cutover, for the log of
// the computer where it was chosen.
func lcStopHeard(status int, body []byte, err error) string {
	if err != nil {
		return "The target did not answer (" + err.Error() + "), so it is not confirmed as stopped."
	}
	if status/100 == 2 {
		return "The target confirmed: it does not restart as the moved server."
	}
	var said struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &said)
	if said.Error == "" {
		said.Error = fmt.Sprintf("HTTP %d", status)
	}
	return "Not stopped: " + said.Error
}
