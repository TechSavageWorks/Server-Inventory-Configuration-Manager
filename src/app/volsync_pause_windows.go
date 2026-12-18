//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

var errVSJobPaused = errors.New("the replication job is paused")
var errVSJobUnknown = errors.New("the source job could not be confirmed")
var errVSJobChanged = errors.New("the drive plan or job state changed")

// The source owns Pause. Every ordinary dispatch checks the live job, even
// after a service restart or a pause from a different console. Never use the
// console's last-known (possibly offline) list to authorize a new write.
type vsCopyCheck struct {
	plan       *vsPlan
	agent, job string
	epoch      uint64
}

func (c vsCopyCheck) currentLocked(s *vsState) bool {
	return c.plan != nil && c.plan == s.plan && c.agent == s.plan.Agent &&
		c.job == s.plan.Job && c.epoch == s.jobEpoch
}

func (c vsCopyCheck) allowedLocked(s *vsState) bool {
	return c.currentLocked(s) && s.plan.Native == nil && !s.plan.Paused && !s.plan.JobUnavailable && !s.verifying
}

func (a *application) vsCheckCopyJob(parent context.Context) (vsCopyCheck, error) {
	s := &a.volsync
	s.mu.Lock()
	p := a.vsLoadLocked()
	if p == nil {
		s.mu.Unlock()
		return vsCopyCheck{}, errVSJobChanged
	}
	if p.Native != nil {
		s.mu.Unlock()
		return vsCopyCheck{}, errors.New(nativeHeld)
	}
	check := vsCopyCheck{p, p.Agent, p.Job, s.jobEpoch}
	s.mu.Unlock()
	if check.job == "" {
		return check, nil // a standalone drive copy has no replication scheduler
	}

	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	var state string
	if console := a.replConsole(); console != nil && check.agent != "" {
		if client, err := console.Client(check.agent); err == nil {
			if jobs, err := client.Jobs(ctx); err == nil {
				for _, job := range jobs.Jobs {
					if job.Spec.ID == check.job {
						state = job.Status.State
						break
					}
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !check.currentLocked(s) || parent.Err() != nil {
		return vsCopyCheck{}, errVSJobChanged
	}
	if ctx.Err() != nil {
		state = ""
	}
	switch state {
	case replStatePaused:
		if err := a.vsSetJobPausedLocked(true); err != nil {
			return vsCopyCheck{}, err
		}
		return vsCopyCheck{}, errVSJobPaused
	case replStateIdle, replStateSyncing, replStateNeverRun, replStateError:
		// A failed block round has its own retries. It does not prevent an
		// otherwise eligible drive from copying files.
		if err := a.vsSetJobPausedLocked(false); err != nil {
			return vsCopyCheck{}, err
		}
		check.epoch = s.jobEpoch
		return check, nil
	case replStateCutover, replStateCutDone, replStateHeld:
		return vsCopyCheck{}, errors.New("the job is held for testing or cutover")
	default:
		if !p.JobUnavailable {
			p.JobUnavailable = true
			s.jobEpoch++
			a.vsSaveLocked()
		}
		return vsCopyCheck{}, errVSJobUnknown
	}
}

// Caller owns the plan lock. A pause interrupts normal passes and quick
// batches, never a confirmed final pass or a read-only comparison.
func (a *application) vsSetJobPausedLocked(paused bool) error {
	s := &a.volsync
	if !paused && s.plan.Native != nil {
		return errors.New(nativeHeld)
	}
	if paused {
		for _, stop := range s.ordinary {
			stop(errVSJobPaused)
		}
	}
	if s.plan.Paused == paused && !s.plan.JobUnavailable {
		return nil
	}
	s.plan.Paused, s.plan.JobUnavailable = paused, false
	s.jobEpoch++
	return a.vsSavePlanLocked()
}

// A direct notification invalidates any source reply already in flight.
// The next scheduler check reconciles a missed notification on either end.
func (a *application) vsNotifyPause(agent, job string, paused bool) error {
	s := &a.volsync
	s.mu.Lock()
	defer s.mu.Unlock()
	if agent == "" || job == "" || !volSyncPlanMatchesJob(a.vsLoadLocked(), agent, job) {
		return errVSJobChanged
	}
	if s.plan.Native != nil && !paused {
		return errors.New(nativeHeld)
	}
	s.jobEpoch++
	return a.vsSetJobPausedLocked(paused)
}

func (a *application) vsRegisterCopyLocked(parent context.Context, key string, final bool) (context.Context, context.CancelFunc) {
	s := &a.volsync
	if s.active == nil {
		s.active = make(map[string]context.CancelFunc)
	}
	ctx, stop := context.WithCancelCause(parent)
	cancel := func() { stop(context.Canceled) }
	if !final {
		if s.ordinary == nil {
			s.ordinary = make(map[string]context.CancelCauseFunc)
		}
		s.ordinary[key] = stop
	}
	s.active[key], s.running = cancel, true
	return ctx, cancel
}

func (a *application) vsUnregisterCopyLocked(key string) {
	delete(a.volsync.ordinary, key)
	delete(a.volsync.active, key)
	a.volsync.running = len(a.volsync.active) > 0
}

// Never acknowledge a partial journal scan or turn Pause into a failed
// copy. Keep the last completed pass and repeat the unfinished pass on Resume.
func vsRestorePausedPair(q *vsPair, before vsPair) {
	q.State, q.Step, q.Resume, q.SnapNow, q.Rate = "waiting", "", true, nil, 0
	q.Note, q.Error, q.SnapError = "", before.Error, before.SnapError
	q.Failed, q.FailedFiles, q.FailedDetails = before.Failed, before.FailedFiles, before.FailedDetails
	q.Copied, q.Bytes, q.SnapBytes = before.Copied, before.Bytes, before.SnapBytes
	q.SkippedFiles, q.SkippedBytes = before.SkippedFiles, before.SkippedBytes
}

func vsCheckMessage(err error) *userMsg {
	if errors.Is(err, errVSJobPaused) {
		return &userMsg{Say: "The job is paused.", Do: "Choose Resume before starting a file copy."}
	}
	if text := strings.ToLower(err.Error()); strings.Contains(text, "actively refused") || strings.Contains(text, "connection refused") {
		// Rule 288: the old server answers but its agent service is not
		// running; the console starts it by itself, and the row's Start
		// agent button does it now.
		return &userMsg{Say: "The agent service on the old server is not running, so the file copy waits.", Do: "Press Start agent in the server's row. The console also starts it by itself within a few minutes, and the copy carries on where it stopped.", Details: err.Error()}
	}
	return &userMsg{Say: "The file copy did not start.", Do: "Check the source job and try again.", Details: err.Error()}
}
