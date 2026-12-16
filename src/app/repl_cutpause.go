package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Agent side of rule 299: Stop the service and retry. A live cutover that
// paused because files of a running service changed during its checks asks
// the agent to stop that one service too. It is added to the job's stop
// list, so every recovery and Roll back starts it again and the
// after-cutover checks list it, and stopped the way the cutover stops
// services (recorded before the stop).

// replStopServicePrefix is the action "stop-service:<name>".
const replStopServicePrefix = "stop-service:"

// stopOneServiceLocked validates and starts the stop. Caller holds a.mu.
func (a *replAgent) stopOneServiceLocked(job *replJob, service string) error {
	if service == "" {
		return errors.New("name the service to stop")
	}
	if why := replServiceBlock(service); why != "" {
		return errors.New(why)
	}
	if job.status.State != replStateCutDone || job.recovering {
		return errors.New("a service is stopped this way only while the cutover waits for the target's final copy")
	}
	if a.moved[job.spec.ID] {
		return errors.New("the moved server does not stop the old server's services")
	}
	if !cfInList(service, job.spec.StopServices) {
		previous := job.spec.StopServices
		job.spec.StopServices = append(append([]string(nil), previous...), service)
		if err := a.saveLocked(); err != nil {
			job.spec.StopServices = previous
			return err
		}
	}
	a.logLocked(job, "The console asked to stop %s too: its files changed during the cutover's checks. It is now in the stop list and starts again with the others on a rollback.", service)
	log := a.jobLog(job)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		if err := a.stopForCutover(context.Background(), job, []string{service}, log); err != nil {
			log(service + " could not be stopped: " + err.Error())
		}
	}()
	return nil
}

// replStopServiceAction is the agent action that stops one service.
func replStopServiceAction(service string) string {
	return replStopServicePrefix + strings.TrimSpace(service)
}

// replHoldMax is how long a held cutover waits for a person before it
// rolls back by itself (the old server's services cannot stay stopped
// forever with nobody answering).
var replHoldMax = 12 * time.Hour

// holdCutover pauses a cutover whose final round failed instead of rolling
// it back at once (rule 299): the services stay stopped, the job shows the
// finding, and Retry this part runs the final round again while Roll back
// (or Pause anyway, Cancel, an agent restart, or replHoldMax) starts the
// services again. A disk that did not verify is never overridable, so there
// is no Continue anyway here. Only a cutover a console drives and still
// answers for holds; a scheduled one rolls back at once. It reports whether
// to retry.
func (a *replAgent) holdCutover(ctx context.Context, job *replJob, spec replJobSpec, text string) bool {
	a.mu.Lock()
	owner, held, quiet := a.cutoverLeaseLocked(job)
	a.mu.Unlock()
	if !held || owner == "" || quiet >= replCutoverLease {
		// No console is driving this cutover (a schedule, or one that
		// stopped answering): roll back at once as before.
		return false
	}
	f := cfBlockingFinding("round", "disk", "The final round did not finish", strings.TrimSuffix(text, ".")+".")
	answer := make(chan bool, 1)
	a.mu.Lock()
	job.holdAnswer = answer
	job.status.Hold = cfNewPause("cutover", "round", "The old server's final round", []cutFinding{f}, a.now())
	job.status.Message = job.status.Hold.Summary
	a.logLocked(job, "The final round did not finish: %s. The cutover waits for a person; the services stay stopped. Retry this part runs the final round again; Roll back starts the services again.", text)
	a.alertLocked(job, "warning", "cutover", "Cutover of "+spec.Name+" is waiting for you: "+text)
	a.saveLocked()
	a.mu.Unlock()
	release := func() {
		a.mu.Lock()
		job.holdAnswer, job.status.Hold = nil, nil
		a.mu.Unlock()
	}
	timer := time.NewTimer(replHoldMax)
	defer timer.Stop()
	select {
	case retry := <-answer:
		release()
		if retry {
			a.mu.Lock()
			a.logLocked(job, "Retry this part: the final round runs again with the services still stopped.")
			a.mu.Unlock()
		}
		return retry
	case <-ctx.Done():
		release()
		return false
	case <-timer.C:
		release()
		a.mu.Lock()
		a.logLocked(job, "Nobody answered the held cutover for %s; rolling back.", replAge(replHoldMax))
		a.mu.Unlock()
		return false
	}
}

// answerHoldLocked answers a held cutover. Caller holds a.mu.
func (a *replAgent) answerHoldLocked(job *replJob, retry bool) error {
	if job.status.Hold == nil || job.holdAnswer == nil {
		return errors.New("the cutover of this job is not waiting for you")
	}
	select {
	case job.holdAnswer <- retry:
	default:
	}
	if !retry {
		a.logLocked(job, "Roll back: the held cutover stops and the services start again.")
	}
	return nil
}
