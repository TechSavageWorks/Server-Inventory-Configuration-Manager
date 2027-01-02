package main

import (
	"errors"
	"time"
)

// Rule 728: a cutover that was stopped and is continued before the old server
// was asked to shut down has that server send its disks once more. Windows
// copied as a virtual disk ended with the round of the first run, and what was
// saved there since was lost.

// replActLastRound repeats the last round of a finished cutover. Agents before
// 3.6.196 answer "unknown action".
const replActLastRound = "last-round"

// lcAgainSender is a cutover whose old server can send its disks once more.
type lcAgainSender interface {
	SendsAgain() bool
	SendAgain() error
}

// lcLastRoundFresh is how old a last round may be without being repeated: a
// Retry right after a stop goes on at once.
const lcLastRoundFresh = 2 * time.Minute

func lcLastRoundOld(at, now time.Time) bool {
	return !at.IsZero() && (now.Sub(at) > lcLastRoundFresh || at.After(now))
}

// lcLastDisksFresh is how old the last round may be right before the shutdown
// without being repeated (rule 731).
const lcLastDisksFresh = 10 * time.Second

// lcDisksAgain says whether the old server sends its disks once more right
// before its shutdown, or what to tell when that would take too long: its
// services are stopped meanwhile.
func lcDisksAgain(j replJobView, now time.Time) (again bool, left string) {
	at := j.Status.RecoveryPoint
	if j.Status.State != replStateCutDone || j.Spec.FilesOnly || len(j.Spec.Disks) == 0 || at.IsZero() || !at.After(now) && now.Sub(at) <= lcLastDisksFresh {
		return false, ""
	}
	if j.Status.LastDuration > lcLookWait.Seconds() {
		return false, "What was saved on the old server's copied disks after " + uiClock(at) + " is not on this computer: sending them once more would have taken about " + lcDurationText(int(j.Status.LastDuration)) + "."
	}
	return true, ""
}

// lastRoundAgainLocked runs the last round of a finished cutover once more.
// Its services are still stopped. What it stopped stays on the list of a
// recovery, and the time of the stop stays, so drives that the target copied
// since still count. Caller holds a.mu.
func (a *replAgent) lastRoundAgainLocked(job *replJob) error {
	switch {
	case job.status.State != replStateCutDone || job.status.CutoverAt.IsZero():
		return errors.New("the job has not been cut over, so there is no last round to repeat")
	case job.running || job.cutover:
		return errors.New("a round is running")
	case job.shutdownRequested || job.spec.ShutdownAfterCutover || job.status.Shutdown != nil:
		return errors.New("this server was already asked to shut down")
	case a.moved[job.spec.ID] || job.status.LeavingMoved || job.boot != nil || job.spec.ReturnID != "":
		return errors.New("the moved server runs already, so its disks must not be written again")
	case job.spec.FilesOnly || len(job.spec.Disks) == 0:
		return errors.New("this job copies no disks")
	}
	before, recovery := job.status, job.recovery
	job.cutover, job.stoppedAt = true, job.status.CutoverAt
	a.logLocked(job, "The last round is made once more, because the cutover was stopped after it.")
	if err := a.startLocked(job, true, false); err != nil {
		job.status, job.recovery = before, recovery
		job.cutover, job.stoppedAt = false, time.Time{}
		return err
	}
	if job.recovery != nil && recovery != nil {
		job.recovery.Names = append([]string(nil), recovery.Names...)
		job.recovery.Prestopped = append([]string(nil), recovery.Prestopped...)
	}
	return nil
}

// lcDisksNew says whether the old server's disks are sent yet another time
// before its shutdown: its agent names something new, and there is time.
func lcDisksNew(j replJobView, done int, spent time.Duration) bool {
	return j.Status.Late != nil && j.Status.Late.Count > 0 && done < lcLookRounds && spent < lcLookWait
}
