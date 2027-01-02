package main

import (
	"strconv"
	"strings"
	"time"
)

// The planned shutdown of the old server after its cutover (rule 686). It is
// saved with the finished cutover, so an agent that ends before it happened
// (its own update, a crash, a stopped service) carries it out when it starts
// again, and a server that stays on after it is said in red.

const (
	// replShutdownGrace is how long the server may take to go off before the
	// agent, which still runs in it, says that it did not.
	replShutdownGrace = 5 * time.Minute
	// replShutdownLate ends the wait for an agent that starts again: a server
	// is never turned off by surprise long after its cutover.
	replShutdownLate = 15 * time.Minute
	// replShutdownResume is how long a started agent waits before it carries
	// a saved shutdown out.
	replShutdownResume = 5 * time.Second
	// replBackGrace leaves a roll back time to tell this agent about it.
	replBackGrace = 2 * time.Minute

	replShutdownAlert = "source-on"
	replShutdownAsked = "Shutdown requested"
)

// replShutdownPlan is one shutdown of the source server. It is replaced,
// never changed in place, so a view copied under the lock stays as it was.
type replShutdownPlan struct {
	Cutover time.Time `json:"cutover"`         // the cutover it belongs to
	Due     time.Time `json:"due"`             // when the server is told to shut down
	Asked   time.Time `json:"asked,omitempty"` // when the operating system took the request
	// StillOn is when the agent found the server still on.
	StillOn time.Time `json:"stillOn,omitempty"`
	// Back is when the server started that had gone off and was turned on
	// again (rule 698).
	Back time.Time `json:"back,omitempty"`
}

// replSourceWas names the old server by its computer and its system disk. A
// new server made from its copy has another disk, whatever else is the same.
type replSourceWas struct {
	Cutover time.Time `json:"cutover"`
	Machine string    `json:"machine,omitempty"`
	Disk    string    `json:"disk,omitempty"`
}

// replShuttingDown says whether a job's server is about to go off: nothing
// may restart its agent before that.
func replShuttingDown(status replJobStatus) bool {
	return status.State == replStateCutDone && status.Shutdown != nil && status.Shutdown.StillOn.IsZero()
}

// replStillOnText says what a server that did not go off means.
func replStillOnText(name string) string {
	return "The old server is still on. " + name + " was cut over and should have shut down after that, but it did not. The services the cutover stopped are still off, and what is saved on it now is not on the new server. Shut it down before the new server is used, or roll the move back."
}

func replBackText(name string) string {
	return "The old server is on again. " + name + " was cut over and went off after that, and then it was turned on. Its services run again, and what is saved on it now is not on the new server. Shut it down, or roll the move back to go on using it."
}

// cameBackLocked returns when this server started, if it is the old server of
// a finished cutover, had gone off after it and runs again. Caller holds a.mu.
func (a *replAgent) cameBackLocked(job *replJob) time.Time {
	was, at := job.status.SourceWas, job.status.CutoverAt
	if was == nil || job.status.State != replStateCutDone || at.IsZero() || !was.Cutover.Equal(at) ||
		was.Machine == "" && was.Disk == "" || was.Machine != a.machine || was.Disk != a.bootDisk ||
		a.moved[job.spec.ID] || a.targetsBootDevice(job.spec) {
		return time.Time{}
	}
	if boot := a.sourceBootedAt(); boot.After(at) {
		return boot
	}
	return time.Time{}
}

// provenSourceLocked says whether an order to shut down may be carried out
// here. The old and the new server often share one name, address and agent
// certificate, so the computer itself decides: the disk and machine noted at
// the cutover, or a run that began before it. The cutover's own first order
// has neither yet, and no new server runs at that point. Caller holds a.mu.
func (a *replAgent) provenSourceLocked(job *replJob) bool {
	if a.moved[job.spec.ID] || a.targetsBootDevice(job.spec) {
		return false
	}
	if was := job.status.SourceWas; was != nil && (was.Machine != "" || was.Disk != "") {
		return was.Machine == a.machine && was.Disk == a.bootDisk
	}
	return job.status.Shutdown == nil || job.status.Shutdown.StillOn.IsZero() || a.sameRunLocked(job)
}

// sourceBootedAt is when this server started, zero when that is unknown.
func (a *replAgent) sourceBootedAt() time.Time {
	if a.bootedAt != nil {
		return a.bootedAt()
	}
	if p, ok := a.platform.(interface{ BootedAt() time.Time }); ok {
		return p.BootedAt()
	}
	return time.Time{}
}

// replBootedFrom reads /proc/uptime: seconds since the start, then idle ones.
func replBootedFrom(uptime string, now time.Time) time.Time {
	fields := strings.Fields(uptime)
	if len(fields) == 0 {
		return time.Time{}
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || seconds <= 0 {
		return time.Time{}
	}
	return now.Add(-time.Duration(seconds * float64(time.Second)))
}

// sameRunLocked says whether this server has run without a restart since the
// job's cutover. The moved server, and a disk copied from the old one, start
// after it, so neither ever takes the old server's shutdown for its own.
// Caller holds a.mu.
func (a *replAgent) sameRunLocked(job *replJob) bool {
	boot, at := a.sourceBootedAt(), job.status.CutoverAt
	return !boot.IsZero() && !at.IsZero() && boot.Before(at) && !a.moved[job.spec.ID] && !a.targetsBootDevice(job.spec)
}

// settleShutdownsLocked decides what the shutdowns saved by the agent's
// previous run mean now. Caller holds a.mu.
func (a *replAgent) settleShutdownsLocked() {
	now, changed := a.now(), false
	for _, job := range a.jobs {
		plan := job.status.Shutdown
		if job.status.State != replStateCutDone {
			continue
		}
		if a.sourceBootedAt().IsZero() && !a.moved[job.spec.ID] {
			continue // unknown: never shut down by a guess, but still said in red
		}
		if !a.sameRunLocked(job) {
			if plan != nil && !plan.Back.IsZero() && a.cameBackLocked(job).Sub(plan.Back).Abs() < replBackGrace {
				continue // said already in this run of the server
			}
			if plan != nil { // it went off since: nothing is left to do
				job.status.Shutdown, changed = nil, true
				a.clearAlertsLocked(job, replShutdownAlert)
			}
			continue
		}
		if plan == nil {
			// Versions up to 3.6.166 kept the shutdown in memory only and
			// lost it when their agent ended first.
			if strings.Contains(job.status.Message, replShutdownAsked) {
				at := job.status.CutoverAt
				job.status.Shutdown, changed = &replShutdownPlan{Cutover: at, Due: at, Asked: at}, true
			}
			continue
		}
		if !plan.Cutover.Equal(job.status.CutoverAt) || !plan.StillOn.IsZero() {
			continue
		}
		if late := now.Sub(plan.Due); plan.Asked.IsZero() && late > -time.Hour && late < replShutdownLate {
			a.logLocked(job, "The agent restarted before this server was shut down after its cutover. It is shut down now.")
			delay := -late
			if delay < a.resumeShutdownDelay {
				delay = a.resumeShutdownDelay
			}
			a.queueShutdownLocked(job, delay)
			continue
		}
		job.shutdownRequested = true
	}
	if changed {
		a.saveLocked()
	}
}

// tickShutdownsLocked raises the red notice of a server that is still on
// after its shutdown. The agent answers from inside it, so this is certain.
// Caller holds a.mu.
func (a *replAgent) tickShutdownsLocked(now time.Time) bool {
	changed := false
	for _, job := range a.jobs {
		plan := job.status.Shutdown
		if boot := a.cameBackLocked(job); plan == nil && !boot.IsZero() {
			if job.backSeen.IsZero() {
				job.backSeen = now
			}
			if now.Sub(job.backSeen) < replBackGrace {
				continue
			}
			job.status.Shutdown = &replShutdownPlan{Cutover: job.status.CutoverAt, Due: now.UTC(), StillOn: now.UTC(), Back: boot.UTC()}
			job.status.Message = replBackText(job.spec.Name)
			a.logLocked(job, "This server was turned on again after its cutover.")
			a.alertLocked(job, "error", replShutdownAlert, job.status.Message)
			changed = true
			continue
		}
		job.backSeen = time.Time{}
		if !replShuttingDown(job.status) || now.Sub(plan.Due) < replShutdownGrace {
			continue
		}
		next := *plan
		next.StillOn = now.UTC()
		job.status.Shutdown = &next
		job.shutdownRequested = false // it can be asked for again
		job.status.Message = replStillOnText(job.spec.Name)
		a.logLocked(job, "This server is still on, although it should have shut down after its cutover.")
		a.alertLocked(job, "error", replShutdownAlert, job.status.Message)
		changed = true
	}
	return changed
}

// dropShutdownLocked forgets a shutdown and its red notice. Caller holds a.mu.
func (a *replAgent) dropShutdownLocked(job *replJob) {
	job.status.Shutdown, job.status.Late = nil, nil
	a.clearAlertsLocked(job, replShutdownAlert)
	a.clearAlertsLocked(job, replLateAlert)
}

// planShutdownLocked records the coming shutdown with the job, for the save
// that must come before it. Caller holds a.mu.
func (a *replAgent) planShutdownLocked(job *replJob, delay time.Duration) {
	job.status.Shutdown = &replShutdownPlan{Cutover: job.status.CutoverAt, Due: a.now().UTC().Add(delay)}
	job.status.SourceWas = &replSourceWas{Cutover: job.status.CutoverAt, Machine: a.machine, Disk: a.bootDisk}
}
