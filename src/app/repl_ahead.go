package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Everything is compared before a plain job's cutover stops the services,
// not during the downtime (rule 424). A live cutover does this from the
// target (lcCatchUp.Prove, rules 400 and 417).

// replActCutoverAhead asks for a cutover that compares everything first. The
// plain "cutover" stops the services at once: a live cutover on the target
// uses it after its own comparison.
const replActCutoverAhead = "cutover-ahead"

// replAheadTries is how often the comparison is tried before the cutover is
// dropped.
const replAheadTries = 2

// replAhead is where the comparison before a job's cutover stands. It is not
// saved: a cutover asked for before an agent restart is dropped with an alert.
type replAhead struct {
	whole   time.Time // when a round last compared everything and missed nothing
	running bool      // the round that runs compares everything
	started bool      // a round before the cutover was started and not looked at yet
	catchUp bool      // that round only sends what changed during the comparison
	tries   int
}

// wantsAhead says whether a cutover of the job compares everything first.
func (job *replJob) wantsAhead(now time.Time) bool {
	if job.spec.FilesOnly || len(job.spec.Disks) == 0 || job.spec.ReturnID != "" {
		return false
	}
	age := now.Sub(job.ahead.whole)
	return job.running && job.ahead.running || job.ahead.whole.IsZero() || age < 0 || age >= replWholeForFinal
}

// askAheadLocked notes that the cutover asked for compares everything first.
// Caller holds a.mu.
func (a *replAgent) askAheadLocked(job *replJob) {
	// A comparison that runs already, such as one before a set time, counts.
	job.ahead.started, job.ahead.catchUp, job.ahead.tries = job.ahead.running && job.running, false, 0
	job.status.CutoverAsked = a.now().UTC()
	a.logLocked(job, "Everything is compared first, while the services run. They are stopped after that.")
}

// tickAheadLocked runs the rounds before a cutover. It says whether the
// cutover still waits, or was dropped. Caller holds a.mu; no round runs.
func (a *replAgent) tickAheadLocked(job *replJob, now time.Time) bool {
	if job.status.CutoverAsked.IsZero() {
		return false
	}
	w := &job.ahead
	if w.started {
		w.started = false
		if job.lastErr == nil && job.status.Consistent {
			took := time.Duration(job.status.LastDuration * float64(time.Second))
			if w.catchUp || took < lcCatchUpAge {
				a.logLocked(job, "The comparison before the cutover is finished. The cutover starts now.")
				return false
			}
			w.catchUp, w.tries = true, 0
			a.logLocked(job, "The comparison took %s, so one more round sends what changed meanwhile, before the services stop.", replAge(took))
		} else if errors.Is(job.lastErr, context.Canceled) {
			// Stopped, for example by changed settings: it goes on where it was.
		} else if w.tries++; w.tries >= replAheadTries {
			why := "a disk was left out"
			if job.lastErr != nil {
				why = strings.TrimSuffix(job.lastErr.Error(), ".")
			}
			a.dropAheadLocked(job, "the copy round before it failed ("+why+")")
			return true
		}
	}
	if w.tries > 0 && now.Before(job.status.NextRun) {
		return true
	}
	job.verifyAhead = !w.catchUp
	if err := a.startLocked(job, false, false); err != nil {
		a.dropAheadLocked(job, "the copy round before it could not start ("+err.Error()+")")
		return true
	}
	w.started = true
	return true
}

// dropAheadLocked gives a cutover up before anything was stopped. Caller
// holds a.mu.
func (a *replAgent) dropAheadLocked(job *replJob, why string) {
	job.cutover, job.liveAttempt, job.verifyAhead = false, "", false
	job.status.CutoverAsked = time.Time{}
	a.clearAlertsLocked(job, "cutover")
	a.alertLocked(job, "error", "cutover", fmt.Sprintf("The cutover of %s was not started: %s. No service was stopped and replication carries on. Fix it, then cut over again.", job.spec.Name, why))
}

// dropAskedLocked drops the cutovers that were waiting for their comparison
// when the agent stopped. Caller holds a.mu, or the agent is not shared yet.
func (a *replAgent) dropAskedLocked() {
	for _, job := range a.jobs {
		if job.status.CutoverAsked.IsZero() {
			continue
		}
		job.status.CutoverAsked = time.Time{}
		if job.status.State != replStateCutDone && !a.moved[job.spec.ID] {
			a.dropAheadLocked(job, "the agent on the source server restarted while everything was compared")
		}
	}
}
