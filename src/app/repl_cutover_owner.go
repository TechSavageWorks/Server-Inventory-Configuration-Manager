package main

// One console drives a cutover (rule 289). An agent keeps up to three
// consoles' keys, so two operators can each open the same job; on
// 2026-12-16 a colleague's Pause from another console broke a running live
// cutover. The console that asks for the cutover owns it while it is still
// heard from (every console polls its agents every 10 seconds): another
// console's Cut over, Pause, Resume, Rollback and the like get a plain
// refusal naming the console that is cutting over. Once the owner has not
// been heard from for replCutoverLease, the other console may press Take
// over. Every time here is this agent's own clock, measured from when it
// received a request, so a console whose clock is wrong never shortens or
// lengthens a lease.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
)

// replConsoleHeader carries the console computer's name, shown in a refusal.
const replConsoleHeader = "X-Replication-Console"

const (
	replPauseDuringCutover = "The cutover of this server is running: its services are stopped and the last changes are being sent. Pausing now stops the cutover and starts the services again. Wait for the cutover to finish, or press Pause anyway."
	replPauseQueuedCutover = "A cutover of this job was asked for and has not stopped any service yet. Wait for it, or press Pause anyway to cancel it."
)

type replConsoleSeen struct {
	Name string
	Seen time.Time
}

// replCutoverOwnerView is what Jobs shows about the console driving a
// cutover; You is set only in the answer to that console itself.
type replCutoverOwnerView struct {
	Console      string `json:"console"`
	You          bool   `json:"you,omitempty"`
	Stale        bool   `json:"stale,omitempty"`
	QuietSeconds int64  `json:"quietSeconds"`
}

// replConsoleID names a console by its key's hash, never by the key.
func replConsoleID(keyHash string) string {
	if len(keyHash) < 16 {
		return ""
	}
	return strings.ToLower(keyHash[:16])
}

// replCleanConsoleName keeps a console's name printable and short.
func replCleanConsoleName(name string) string {
	out := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '.' || r == '_' || r == ' ' {
			return r
		}
		return -1
	}, strings.TrimSpace(name))
	if len(out) > 63 {
		out = out[:63]
	}
	return strings.TrimSpace(out)
}

// replSince is now-then, never negative.
func replSince(now, then time.Time) time.Duration {
	d := now.Sub(then)
	if d < 0 {
		return 0
	}
	return d
}

// noteConsole records that a console was heard from now.
func (a *replAgent) noteConsole(id, name string) {
	if id == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.consoles == nil {
		a.consoles = map[string]replConsoleSeen{}
	}
	seen := a.consoles[id]
	if name = replCleanConsoleName(name); name != "" {
		seen.Name = name
	}
	seen.Seen = a.now()
	a.consoles[id] = seen
}

// Caller holds a.mu.
func (a *replAgent) consoleNameLocked(id string) string {
	if seen, ok := a.consoles[id]; ok && seen.Name != "" {
		return seen.Name
	}
	return "Another console"
}

// consoleWordsLocked is " by <console>" for the job log; empty for the
// agent's own callers.
func (a *replAgent) consoleWordsLocked(id string) string {
	if id == "" {
		return ""
	}
	if seen, ok := a.consoles[id]; ok && seen.Name != "" {
		return " by the console on " + seen.Name
	}
	return " by a console"
}

// cutoverLeaseLocked reports the console driving the job's cutover and how
// long it has been quiet. held is false when no console drives it now: no
// cutover asked for or running, or the job's own cutover is over. A live
// target cutover stays held after the job is cut over until the console
// asked the source to shut down, because its final copy runs after it.
// Caller holds a.mu.
func (a *replAgent) cutoverLeaseLocked(job *replJob) (owner string, held bool, quiet time.Duration) {
	if job.cutoverBy == "" {
		return "", false, 0
	}
	st := job.status.State
	active := job.cutover || st == replStateCutover ||
		st == replStateCutDone && (job.liveAttempt != "" || job.status.FinalCopyByTarget) && !job.shutdownRequested
	if !active {
		job.cutoverBy = ""
		return "", false, 0
	}
	seen, ok := a.consoles[job.cutoverBy]
	if !ok {
		// The agent has not heard from it since it started: count from
		// the cutover's own start on this agent's clock.
		return job.cutoverBy, true, replCutoverLease
	}
	return job.cutoverBy, true, replSince(a.now(), seen.Seen)
}

// replOwnedActions are the actions only the console driving a cutover may
// take while it does.
var replOwnedActions = map[string]bool{
	"cutover": true, "pause": true, "pause-anyway": true, "pause-consistent": true, "resume": true,
	"sync": true, "rescan": true, "verify-copy": true, "verify-ahead": true, "cancel-cutover": true, "rollback": true,
	"recover-final-pass": true, "finish-by-hand": true, "shutdown": true, "delete": true, replActLastRound: true,
	"take-over-cutover": true, "retry-part": true, "roll-back": true,
}

// Caller holds a.mu.
func (a *replAgent) cutoverOwnerCheckLocked(job *replJob, caller, action string) error {
	if caller == "" || !(replOwnedActions[action] || strings.HasPrefix(action, replStopServicePrefix)) {
		return nil
	}
	owner, held, quiet := a.cutoverLeaseLocked(job)
	if !held || owner == caller {
		return nil
	}
	name := a.consoleNameLocked(owner)
	if a.sameComputerLocked(owner, caller, quiet) {
		job.cutoverBy = caller
		a.logLocked(job, "The cutover goes on from %s, which was added again since.", name)
		return a.saveLocked()
	}
	if quiet < replCutoverLease {
		return fmt.Errorf("%s is running the cutover of this server. Wait for it to finish, or use that console", name)
	}
	if action == "take-over-cutover" {
		return nil
	}
	return fmt.Errorf("%s started the cutover of this server but has not been heard from for %s. Press Take over in the job's details to carry on from this console", name, replAge(quiet))
}

// replReturnedAfter is how long the console that drives a cutover must be
// silent before the same computer counts as come back under a new key. One
// that runs asks every few seconds.
const replReturnedAfter = 20 * time.Second

// sameComputerLocked says whether caller is the computer that drives the
// cutover, under another key: this server was taken off its list and added
// again (rule 727). Caller holds a.mu.
func (a *replAgent) sameComputerLocked(owner, caller string, quiet time.Duration) bool {
	was, now := a.consoles[owner].Name, a.consoles[caller].Name
	return was != "" && strings.EqualFold(was, now) && quiet >= replReturnedAfter
}

// takeOverCutoverLocked makes caller the console driving the cutover once
// the owner's lease has run out (cutoverOwnerCheckLocked checked it).
// Caller holds a.mu.
func (a *replAgent) takeOverCutoverLocked(job *replJob, caller string) error {
	if caller == "" {
		return errors.New("take over is asked for by a console")
	}
	owner, held, _ := a.cutoverLeaseLocked(job)
	if !held {
		return errors.New("no console is cutting this job over now, so there is nothing to take over")
	}
	if owner == caller {
		return nil
	}
	from := a.consoleNameLocked(owner)
	job.cutoverBy = caller
	a.logLocked(job, "The cutover was taken over%s from %s, which had stopped answering.", a.consoleWordsLocked(caller), from)
	return a.saveLocked()
}

// cutoverOwnerViewLocked is the owner as caller sees it. Caller holds a.mu.
func (a *replAgent) cutoverOwnerViewLocked(job *replJob, caller string) *replCutoverOwnerView {
	owner, held, quiet := a.cutoverLeaseLocked(job)
	if !held {
		return nil
	}
	return &replCutoverOwnerView{
		Console:      a.consoleNameLocked(owner),
		You:          caller != "" && (owner == caller || a.sameComputerLocked(owner, caller, quiet)),
		Stale:        quiet >= replCutoverLease,
		QuietSeconds: int64(quiet / time.Second),
	}
}

// JobsFor is Jobs as one console sees it: who drives each cutover.
func (a *replAgent) JobsFor(caller string) []replJobView {
	views := a.Jobs()
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range views {
		if job := a.jobs[views[i].Spec.ID]; job != nil {
			views[i].CutoverOwner = a.cutoverOwnerViewLocked(job, caller)
		}
	}
	return views
}

// replThisConsoleName is this computer's name, sent with every agent
// request so a refusal can say which console is cutting over.
func replThisConsoleName() string {
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return replCleanConsoleName(host)
}

// replScheduleFromDelay turns a console's "in N seconds" into a time on
// this agent's clock, counted from when the request arrived.
func replScheduleFromDelay(received time.Time, seconds int64) time.Time {
	const most = 400 * 24 * 3600 // a little over a year
	if seconds > most {
		seconds = most
	}
	if seconds < -most {
		seconds = -most
	}
	return received.Add(time.Duration(seconds) * time.Second).UTC()
}

// replPauseGuard is the console's check before it pauses or resumes a job
// (rule 289): liveHere is a live cutover of this job running on this
// computer, state the job's last known state. A plain Pause never reaches
// a cutover; Pause anyway (pause-anyway, confirmed in the page) stops a
// running cutover and starts the services again.
func replPauseGuard(action, state string, liveHere bool) *userMsg {
	switch {
	case action != asActPause && action != asActResume && action != "pause-anyway":
		return nil
	case liveHere:
		return &userMsg{Say: "The cutover of this server is running on this computer.", Do: "Wait for it to finish. Pausing or resuming the job now would leave the move half done."}
	case state == replStateCutDone && action != asActResume:
		return &userMsg{Say: "This server has been cut over, so there is nothing to pause.", Do: "Finish the cutover, or roll it back from the job's cutover actions."}
	case state == replStateCutover && action == asActPause:
		return &userMsg{Say: "This server is cutting over: its services are stopped and the last changes are being sent.", Do: "Wait for the cutover to finish, or press Pause anyway to stop it and start the services again.", Fix: &userFix{Label: "Pause anyway", Action: "pause-anyway"}}
	}
	return nil
}
