package main

import (
	"errors"
	"fmt"
	"time"
)

// The moved server's agent runs Finish the move (rule 310): by a person's
// action from any console, or by itself when the job's timed finish is due
// and the after-move checks pass. The work runs outside the lock; the job's
// status shows it running and then its rows.

// finishActionLocked handles finish-move and finish-move-after:N.
// Caller holds a.mu.
func (a *replAgent) finishActionLocked(job *replJob, action string) error {
	if !a.moved[job.spec.ID] {
		return errFmNotMoved
	}
	if job.status.State != replStateCutDone {
		return errors.New("the job is not cut over, so the move cannot be finished yet")
	}
	if job.status.LeavingMoved {
		return errors.New("the moved server is switching back to its own Windows, so the move cannot be finished")
	}
	if days, ok, err := fmParseAfter(action); ok {
		if err != nil {
			return err
		}
		if job.status.MoveFinish.fmDone() {
			return errors.New("the move is already finished")
		}
		job.status.MoveFinish = fmSetAfter(job.status.MoveFinish, days, job.status.CutoverAt, a.now())
		if days == 0 {
			a.logLocked(job, "Finish the move by itself: off.")
		} else {
			a.logLocked(job, "Finish the move by itself: %d days after the cutover (%s), once the after-move checks pass.", days, uiWhen(job.status.MoveFinish.DueAt))
		}
		return a.saveLocked()
	}
	return a.startFinishLocked(job, "person")
}

// startFinishLocked starts the finish in the background. Caller holds a.mu.
func (a *replAgent) startFinishLocked(job *replJob, by string) error {
	finisher, ok := a.platform.(replMoveFinisher)
	if !ok {
		return errors.New("finishing the move is not supported on this computer")
	}
	f := job.status.MoveFinish
	if f != nil && f.Running {
		return nil
	}
	if f.fmDone() {
		return errors.New("the move is already finished")
	}
	c := fmStatus{}
	if f != nil {
		c = *f
	}
	c.Running, c.By, c.StartedAt, c.FinishedAt, c.Result, c.Rows, c.Waiting = true, by, a.now(), time.Time{}, "", nil, ""
	job.status.MoveFinish = &c
	if by == "timer" {
		a.logLocked(job, "Finishing the move by itself: %d days have passed since the cutover and the after-move checks pass.", c.AfterDays)
	} else {
		a.logLocked(job, "Finish the move was asked for: removing the way back on this computer.")
	}
	_ = a.saveLocked()
	id := job.spec.ID
	go func() {
		var lines []string
		rows, result := finisher.FinishMove(func(text string) { lines = append(lines, text) })
		a.mu.Lock()
		defer a.mu.Unlock()
		job := a.jobs[id]
		if job == nil {
			return
		}
		for _, line := range lines {
			a.logLocked(job, "%s", line)
		}
		d := fmStatus{}
		if job.status.MoveFinish != nil {
			d = *job.status.MoveFinish
		}
		d.Running, d.FinishedAt, d.Result, d.Rows = false, a.now(), result, rows
		job.status.MoveFinish = &d
		switch result {
		case "pass":
			job.status.Message = "Move finished: the way back was removed and the job is closed."
		case "review":
			job.status.Message = "Move finished with something to look at: see Finish the move."
			a.alertLocked(job, "warning", "finish", fmt.Sprintf("%s: Finish the move left something to look at.", job.spec.Name))
		default:
			job.status.Message = "Finish the move did not run: see Finish the move."
			a.alertLocked(job, "warning", "finish", fmt.Sprintf("%s: Finish the move did not run.", job.spec.Name))
		}
		_ = a.saveLocked()
	}()
	return nil
}

// tickFinishLocked starts a due timed finish, or notes why it waits.
// Caller holds a.mu.
func (a *replAgent) tickFinishLocked(job *replJob, now time.Time) bool {
	f := job.status.MoveFinish
	if f == nil || f.AfterDays <= 0 || job.status.LeavingMoved {
		return false
	}
	var health *mfHealth
	if !now.Before(f.DueAt) && f.FinishedAt.IsZero() && !f.Running {
		health = fmMoveHealth()
	}
	due, why := fmDue(f, now, health)
	if due {
		return a.startFinishLocked(job, "timer") == nil
	}
	if why != f.Waiting {
		c := *f
		c.Waiting = why
		job.status.MoveFinish = &c
		return true
	}
	return false
}
