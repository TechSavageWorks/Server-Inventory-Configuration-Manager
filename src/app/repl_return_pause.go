package main

import (
	"context"
	"errors"
	"net/http"
	"time"
)

var errReturnPaused = errors.New("Open Protect in reverse on the forward job. Record a hold, block both machines and reconcile all acknowledged writes before resuming")

// The job revision does not change on a pause. Match the most recently
// consumed review as well so delayed pre-interruption cutovers cannot run.
func (s replJobStatus) returnReady(review string) bool {
	return s.ReturnPause == "" && s.ReturnReview == review && (review == "" || recoveryDigest(review)) &&
		s.State == replStateIdle && s.Consistent && !s.RescanNext && !s.PauseAfterRound && !s.RestoringServices &&
		!s.Rehearsing && s.LastError == "" && s.Failures == 0 && !s.RecoveryPoint.IsZero()
}

// Only new guided jobs with application checks opt in. A new challenge
// invalidates any approval from before another stop or source restart.
// No automatic retry, inherited boot grant or usable partial copy survives.
func (j *replJob) pauseReturn(reason string) {
	if !j.spec.ReviewOnInterrupt {
		return
	}
	j.cutover, j.boot = false, nil
	s := &j.status
	s.State, s.NextRun, s.PauseAfterRound = replStatePaused, time.Time{}, false
	s.BootReceipt, s.Consistent, s.RescanNext, s.RescanID = "", false, true, ""
	s.Message = reason + " " + errReturnPaused.Error()
	s.ReturnPause, _ = bootNonce() // An empty challenge cannot authorize a resume.
}

// The paired console sends only a single-use approval, never the owner's
// ledger. A lost reply is resolved by inspecting this exact job.
type rvResumeApproval struct {
	Job       string    `json:"job"`
	Operation string    `json:"operation"`
	Revision  string    `json:"revision"`
	Pause     string    `json:"pause"`
	Review    string    `json:"review"`
	Approved  time.Time `json:"approved"`
}

func (c *replAgentClient) resumeReturn(ctx context.Context, approval rvResumeApproval) error {
	return c.call(ctx, http.MethodPost, "resume-return", nil, approval, nil)
}

func (a *replAgent) resumeReturn(q rvResumeApproval) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	j := a.jobs[q.Job]
	now := a.now().UTC()
	if j == nil || a.stopping || j.running || j.cutover || j.recovering || j.restartServices || j.pending != nil ||
		!j.spec.ReviewOnInterrupt || q.Operation == "" || q.Operation != j.spec.ReturnID || q.Revision != rvRevision(j.spec) ||
		j.status.State != replStatePaused || !recoveryDigest(q.Pause) || q.Pause != j.status.ReturnPause ||
		!recoveryDigest(q.Review) || q.Review == j.status.ReturnReview ||
		j.status.Native != nil || a.targetsBootDevice(j.spec) || a.moved[q.Job] || q.Approved.After(now) || now.Sub(q.Approved) > time.Minute {
		return errReturnPaused
	}
	before := j.status
	j.status.State, j.status.ReturnPause, j.status.NextRun = replStateIdle, "", time.Time{}
	j.status.ReturnReview = q.Review
	j.status.RescanNext, j.status.Consistent, j.status.RescanID = true, false, ""
	j.status.Message = "Recovery reviewed. Comparing both disks before continuing the reverse copy."
	if err := a.saveLocked(); err != nil {
		j.status = before
		return errors.New("the agent could not save the reviewed resume. The reverse copy is still paused")
	}
	a.logLocked(j, "%s", j.status.Message)
	return nil
}
