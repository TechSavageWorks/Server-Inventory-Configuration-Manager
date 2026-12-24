package main

import (
	"errors"
	"fmt"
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

// lcBackText is why a cutover stops when the old server came back.
func lcBackText(started bool, answering string) string {
	if started {
		return fmt.Sprintf("the old server started again after it was asked to shut down (still answering: %s), so its services may run again and what is saved there now is not on this computer. This computer did not take its place. Choose Roll back the move, then cut over again", answering)
	}
	return fmt.Sprintf("the old server's address answers again (%s). Turn the old server off or disconnect it from the network so only one of the two servers is on it, then continue", answering)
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
}

// OffFirstAt is when the old server was first asked to shut down.
func (r *lcRunner) OffFirstAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.offFirstAt
}

// cameBack records that the old server came back during this cutover, so
// carrying on asks first whether it was used.
func (r *lcRunner) cameBack(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil {
		r.view.CameBack = at.UTC()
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
	r.stopAsked = true
	return true
}

// Stopped says whether StopFor ended this run.
func (r *lcRunner) Stopped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopAsked
}
