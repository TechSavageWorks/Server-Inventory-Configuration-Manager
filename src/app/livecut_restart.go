package main

import (
	"errors"
	"time"
)

// A cutover whose target server restarts when a person says so (rule 478).
// With "Restart the target server when the copy is ready" off, the cutover
// ends after Prepare, for a disk copy and for files alike, and Restart runs
// the one step that is left.

// lcActRestart is a person's Restart of a prepared cutover.
const lcActRestart = "restart-prepared"

// lcWaitsForRestart says whether the cutover ended with the target prepared
// and its restart left to a person.
func lcWaitsForRestart(v *lcView) bool {
	if v == nil || v.Running || !v.tookOver() {
		return false
	}
	prepared := false
	for _, s := range v.Steps {
		if s.ID == "restart" {
			return false
		}
		prepared = prepared || s.ID == "prepare" && s.State == "done"
	}
	return prepared
}

// Failover says whether the job's last run here was a failover: its old
// server was gone, so this computer was only prepared (rule 702).
func (r *lcRunner) Failover(job string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mode == "failover" && r.view != nil && r.view.Job == job
}

// AddRestart opens a prepared cutover again for its restart alone; Run then
// checks once more that the old server is off and restarts this computer.
func (r *lcRunner) AddRestart(agent, job string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || r.view.Job != job || agent != "" && r.view.Agent != "" && r.view.Agent != agent || !lcWaitsForRestart(r.view) {
		return errors.New("the cutover of this job does not wait for a restart")
	}
	r.behind = map[string]bool{}
	for _, s := range r.view.Steps {
		r.behind[s.ID] = true
	}
	step := lcRestartStep(r.mode == "files")
	step.Stages = lcStageDefs(step.ID, nil)
	r.view.Steps = append(r.view.Steps, step)
	r.view.Running, r.view.Done, r.view.Error, r.view.Finished = true, false, "", time.Time{}
	r.stopAsked, r.stopWhy, r.restarting = false, nil, false
	r.saveLocked()
	return nil
}

// OldOnAgain ends the wait for a person's restart: the old server is on again,
// so its last copy here is no longer all of it (rule 673). It leaves the same
// record as a restart that was refused for it.
func (r *lcRunner) OldOnAgain(agent, job, answering string, now time.Time) bool {
	if r.AddRestart(agent, job) != nil {
		return false
	}
	why := lcOnAgainText(answering)
	r.endStep("restart", "failed", why, now)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.view.Running, r.view.Error, r.view.Finished = false, lcFailoverWords(r.view, why), now.UTC()
	r.view.CameBack, r.view.StartedAgain = now.UTC(), now.UTC()
	r.saveLocked()
	return true
}

// Again forgets who had the last report of the cutover started at run: it
// runs on, so there is a newer last one.
func (t *lcReports) Again(run time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.run.Equal(run) {
		for host := range t.hosts {
			t.hosts[host] = false
		}
	}
}
