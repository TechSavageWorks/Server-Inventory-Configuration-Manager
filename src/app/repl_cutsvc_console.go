package main

import (
	"strings"
	"time"
)

// Console side of rule 291: which services a recovery starts again, and
// what a rollback of a partial live cutover leaves behind.

// lcRecoveredServices is the set of services (lower-case names) that a
// recovery of this cutover starts again: those running when it started and,
// when the agent restores them, every service the job stops, including the
// ones someone had already stopped.
func lcRecoveredServices(states map[string]string, names []string, restores bool) map[string]bool {
	out := map[string]bool{}
	for name, state := range states {
		out[name] = strings.EqualFold(state, "running")
	}
	if restores {
		for _, n := range names {
			out[strings.ToLower(strings.TrimSpace(n))] = true
		}
	}
	return out
}

// lcResumeAfterRecovery asks the source job to carry on replicating once its
// services run again after a failed final copy. The agent refuses while it
// is still starting services, so it tries for a short while.
func lcResumeAfterRecovery(resume func() error, sleep func(time.Duration), tries int) error {
	var err error
	for i := 0; i < tries; i++ {
		if err = resume(); err == nil {
			return nil
		}
		sleep(5 * time.Second)
	}
	return err
}

// rolledBack marks a stopped cutover of this job as rolled back: the old
// server runs again, so the next Cut over must run every step again rather
// than carry on after the shutdown (lcCarried). It reports whether the view
// was this job's.
func (r *lcRunner) rolledBack(agent, job string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || r.view.Running || r.view.Job != job || (agent != "" && r.view.Agent != agent) {
		return false
	}
	r.view.RolledBack = now.UTC()
	r.view.Paused = nil
	lcStepsRolledBack(r.view.Steps)
	r.view.Error = "Rolled back: the old server runs again. Cut over again runs every step from the start."
	r.carried = nil
	r.shutdownAccepted, r.shutdownTried = false, false
	r.saveLocked()
	return true
}
