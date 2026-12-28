package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// A rehearsal is a different operation all the way down to the agent.
// There is no transition from this operation into a cutover. In particular
// an earlier agent that doesn't know this route can only refuse it.
type replRehearsal struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

func replRehearsalRequest(j replJobView) replRehearsal {
	spec := j.Spec
	replHideCodes(&spec)
	data, _ := json.Marshal(struct {
		Spec      replJobSpec
		Point     time.Time
		Rehearsed time.Time
		Rounds    int
	}{spec, j.Status.RecoveryPoint, j.Status.RehearsedAt, j.Status.Rounds})
	sum := sha256.Sum256(data)
	return replRehearsal{ID: spec.ID, Revision: hex.EncodeToString(sum[:])}
}

func (c *replAgentClient) rehearseServices(ctx context.Context, req replRehearsal) error {
	return c.call(ctx, http.MethodPost, "rehearse-services", nil, req, nil)
}

// Publish the pause and recovery intent before any stop. stopForCutover
// re-reads dependencies and durably appends each affected name. A disconnected
// console cannot cancel the corresponding service recovery.
func (a *replAgent) rehearseServices(req replRehearsal) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	job := a.jobs[req.ID]
	if job == nil || req.ID == "" || req != replRehearsalRequest(a.viewLocked(job, a.now())) {
		return errors.New("the source job changed. Review its services and recovery point again")
	}
	if _, ok := a.platform.(replServiceSource); !ok || a.platform.Name() == "Linux" {
		return errors.New("a Windows source agent with service recovery is required")
	}
	if a.nativeHeldLocked() {
		return errors.New(nativeHeld)
	}
	if a.stopping || job.running || job.recovering || job.restartServices || job.pending != nil || job.cutover ||
		job.spec.CutoverAt != nil || a.moved[req.ID] || job.status.State != replStateIdle && job.status.State != replStatePaused ||
		job.status.RecoveryPoint.IsZero() || job.status.Rounds == 0 || !job.status.Consistent || job.status.PauseAfterRound {
		return errors.New("wait for a complete copy and clear any scheduled cutover before rehearsing")
	}
	if len(job.spec.StopServices) == 0 {
		return errors.New("choose the services to rehearse in the job settings first")
	}
	for _, other := range a.jobs {
		if other.recovering || other.restartServices || other.cutover || other.spec.CutoverAt != nil || other.status.State == replStateCutover {
			return errors.New("wait for the other cutover or service recovery on this server to finish")
		}
	}
	oldStatus, oldRecovery := job.status, job.recovery
	job.recovery = &replServiceRecovery{RestartPending: true}
	job.status.State, job.status.NextRun = replStatePaused, time.Time{}
	job.status.Message = "Rehearsing service recovery. The job is paused."
	job.status.Rehearsing = true
	job.status.RehearsedAt = a.now().UTC()
	if !job.status.RehearsedAt.After(oldStatus.RehearsedAt) {
		job.status.RehearsedAt = oldStatus.RehearsedAt.Add(time.Nanosecond)
	}
	job.recovering = true
	if err := a.saveLocked(); err != nil {
		job.status, job.recovery, job.recovering = oldStatus, oldRecovery, false
		return fmt.Errorf("could not save the recovery plan: %w", err)
	}
	a.logLocked(job, "Service rehearsal started. No copy or takeover will run.")
	a.wg.Add(1)
	go a.runServiceRehearsal(job, append([]string(nil), job.spec.StopServices...))
	return nil
}

func (a *replAgent) rehearsingLocked() bool {
	for _, other := range a.jobs {
		if other.status.Rehearsing {
			return true
		}
	}
	return false
}

func (a *replAgent) runServiceRehearsal(job *replJob, selected []string) {
	defer a.wg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	log := a.jobLog(job)
	var stopErr error
	func() {
		defer func() {
			if recover() != nil {
				stopErr = errors.New("the service check stopped unexpectedly")
			}
		}()
		stopErr = a.stopForCutover(ctx, job, selected, log)
	}()
	a.mu.Lock()
	restore := job.restoreNames()
	a.mu.Unlock()
	if stopErr == nil {
		log(lcRehearsalFailure)
	}
	var restartErr error
	a.unlockShares(job, log)
	if len(restore) > 0 {
		log("Restoring services after the rehearsal.")
		func() {
			defer func() {
				if recover() != nil {
					restartErr = errors.New("the service restart was interrupted")
				}
			}()
			restartErr = a.platform.StartServices(restore, log)
		}()
	}
	msg := "Rehearsal complete. The job is paused. "
	switch {
	case restartErr != nil:
		msg = "Service recovery is incomplete after the rehearsal. The job is paused. Check the source: " + restartErr.Error()
	case stopErr != nil:
		msg = "Rehearsal stopped. The job is paused. Check the source: " + stopErr.Error()
	case len(restore) == 0:
		msg += "None of the selected services were running."
	default:
		msg += "Restored " + strings.Join(restore, ", ") + ". Verify application access before resuming."
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	job.recovering, job.recovery.RestartPending, job.status.Rehearsing = false, false, false
	job.status.Message = msg
	if restartErr != nil || stopErr != nil {
		a.alertLocked(job, "error", "service-recovery", msg)
	} else {
		a.noteLocked(job, "rehearsal", msg)
	}
	if err := a.saveLocked(); err != nil {
		a.alertLocked(job, "error", "service-recovery", "Could not save the rehearsal result. Check service states on the source before resuming.")
	}
}
