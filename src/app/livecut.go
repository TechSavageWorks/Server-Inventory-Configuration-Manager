package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A live target move (rule 195, rule 197) is one replication job: the old
// server's system disk replicates into this computer's receiver as a copy it
// can start from, and its other drives are copied into volumes of this
// computer (volsync). The job's one Cut over runs every remaining step in
// order: the job's own cutover (its services stopped and a verified final
// round), the last copy of every other drive, shutting the old server down,
// preparing this computer to start from the copy (drivers, IP settings,
// drive letters) and, when chosen, the restart. Each step is skipped when it
// is already done, so Cut over again after a failure carries on where it
// stopped.

// lcStep is one step of the cutover as the page shows it.
type lcStep struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	State           string    `json:"state"` // pending, running, done, failed, skipped
	Detail          string    `json:"detail,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	FinishedAt      time.Time `json:"finishedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds,omitempty"`
	// Drives is the drives step's per-drive progress (rule 294, lcDrive):
	// method (journal or walk) and why, files and bytes, rate and time left.
	Drives []lcDrive `json:"drives,omitempty"`
	// About says what the step does, beside its title (the title names the
	// machine it acts on).
	About string `json:"about,omitempty"`
	// Marks and Checks are the drives step's parts (rule 296): each
	// drive's final copy and each check after it, kept across attempts.
	Marks  []lcDriveMark `json:"marks,omitempty"`
	Checks []lcCheck     `json:"checks,omitempty"`
	// Stages lists the step's sub-stages, Stage is the one that runs now
	// with its counts, rate and time left, and Warnings what it noticed
	// that does not stop it (rule 303, livecut_stage.go).
	Stages   []lcStageItem `json:"stages,omitempty"`
	Stage    *lcStage      `json:"stage,omitempty"`
	Warnings *lcWarnings   `json:"warnings,omitempty"`
	// Reused lists the checks made ahead of the cutover that this step
	// reused ("Checked at 11:42, still valid") or made again with why
	// (rule 306).
	Reused []ahReuse `json:"reused,omitempty"`
}

// lcView is the state of the job's cutover.
type lcView struct {
	Agent    string    `json:"agent"`
	Job      string    `json:"job"`
	Running  bool      `json:"running"`
	Done     bool      `json:"done"`
	Error    string    `json:"error,omitempty"`
	Steps    []lcStep  `json:"steps"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
	// HeardAt is set when the target's last report never arrived and the
	// moved server's own answer ended this record (rule 446). Finished is
	// then when that Windows started, or else when it answered: the cutover
	// ended before.
	HeardAt time.Time `json:"heardAt,omitempty"`
	// EarlierSeconds is how long the runs before this one took, EarlierRuns
	// how many there were: a cutover that was continued took all of them.
	EarlierSeconds float64 `json:"earlierSeconds,omitempty"`
	EarlierRuns    int     `json:"earlierRuns,omitempty"`
	// DownSince is when the old server's services stopped for this cutover,
	// kept while it is stopped and continued (rule 437).
	DownSince time.Time `json:"downSince,omitempty"`
	// RolledBack is when Roll back returned the old server to service
	// after this stopped cutover (rule 291): nothing of it carries on.
	RolledBack time.Time `json:"rolledBack,omitempty"`
	// CameBack is when the old server was found running again during this
	// cutover (rule 441): it may have been written to since its last copy.
	CameBack time.Time `json:"cameBack,omitempty"`
	// AskedOff is when the old server was first asked to shut down: from
	// then on a stopped cutover carries its last copy on (rule 726).
	AskedOff time.Time `json:"askedOff,omitempty"`
	// StartedAgain is when that was certain (rule 672): its Windows started
	// after it had been asked to shut down, so it wrote after its last copy.
	// Kept while the cutover is continued.
	StartedAgain time.Time `json:"startedAgain,omitempty"`
	// Failover: the old server was down, so its job knows no cutover.
	Failover bool `json:"failover,omitempty"`
	// StopAsked is when a person asked this running cutover to stop (rule
	// 447). From then on it never restarts this computer.
	StopAsked time.Time `json:"stopAsked,omitempty"`
	// NeverStarted: this computer is known not to have started as the moved
	// server, so nothing new is on it. Armed: its next start would be that
	// one. Both are worked out when the record is read (rule 445).
	NeverStarted bool `json:"neverStarted,omitempty"`
	Armed        bool `json:"armed,omitempty"`
	// Disarmed: it is prepared for this job, but its next start is its own
	// Windows. Restart in the app sets that right first (rule 672).
	Disarmed bool `json:"disarmed,omitempty"`
	// FinalVerify is the verification chosen for the final drive copy
	// (rule 294: after, changed, before or downtime).
	FinalVerify string `json:"finalVerify,omitempty"`
	// Paused is the part the cutover waits at for a person (rule 299):
	// its findings, classified; the old server's services stay stopped.
	Paused *cutPause `json:"paused,omitempty"`
	// Overrides are the Continue anyway decisions of this cutover, each
	// with who, when and exactly what was accepted.
	Overrides []cutOverride `json:"overrides,omitempty"`
}

// lcOps is what the cutover does; livecut_windows.go implements it and the
// tests replace it.
type lcOps interface {
	// JobCutDone reports whether the job is cut over; failed is the job's
	// message when a cutover ran and rolled back.
	JobCutDone() (done bool, err error)
	// Cutover asks the job to cut over and waits for it to finish.
	Cutover() error
	// DrivesDone reports whether every other drive had its last copy,
	// finished after since: the time this cutover saw the old server's
	// services stopped (zero: unknown, so never done).
	DrivesDone(since time.Time) bool
	// FinalPass copies every other drive a last time.
	FinalPass() error
	// Shutdown asks the old server to shut down.
	Shutdown() error
	// Prepared reports whether this computer already starts from the copy.
	Prepared() bool
	// Prepare prepares this computer to start from the copy and waits.
	Prepare() error
	// Restart restarts this computer into the copy.
	Restart() error
}

// lcDNSOps changes the job's DNS records (rule 223); a failure or a list
// waiting for approval never stops the cutover.
type lcDNSOps interface {
	DNS() (state, detail string)
}

// lcHistoryEvent is emitted by lcRunner before Restart() and on completion.
type lcHistoryEvent struct {
	View   lcView
	Source string
	Target string
	Mode   string // "files", "vhdx", "failover"
	Final  bool
}

// lcHistoryOps lets an lcOps implementation persist cutover history without
// requiring every caller of lcRunner.Run to wire a separate callback.
type lcHistoryOps interface {
	RecordLiveCutHistory(ev lcHistoryEvent)
}

// lcSteps lists the steps for a plan.
// lcRehearsalFailure is the error a rehearsal of a failed final copy
// (rule 268) gives in place of a real copy failure.
const lcRehearsalFailure = "Rehearsal: the final drive copy was failed on purpose and nothing was copied"

func lcSteps(plan *vsPlan) []lcStep {
	steps := lcStepsBare(plan)
	for i := range steps {
		steps[i].Stages = lcStageDefs(steps[i].ID, plan)
	}
	return steps
}

func lcStepsBare(plan *vsPlan) []lcStep {
	files := vsFilesSystem(plan)
	// Each title names the machine the step acts on: the old server (the
	// source) or the target server (this computer, which becomes the
	// moved server); About says what the step does.
	first := lcStep{ID: "cutover", Title: "Stop the old server's services and send its last changes", About: "The old server's agent stops the job's services and sends the system disk's last changes to the target server, then checks them."}
	if files {
		first = lcStep{ID: "cutover", Title: "Stop the old server's services and end its replication", About: "The old server's agent stops the job's services; the target server copies its drives next."}
	}
	steps := []lcStep{first}
	if drives := vsDriveNames(plan); drives != "" {
		s := lcStep{ID: "drives", Title: "Make the final copy of " + drives + " to the target server", About: "The target server copies what changed on the old server's drives since the last pass."}
		if files {
			s.Title += " and check shares, ownership, access and auditing"
			s.About += " It then checks ownership, access and auditing of what it copied, and the old server's shares."
		}
		steps = append(steps, s)
	}
	if plan != nil && plan.Shutdown {
		steps = append(steps, lcStep{ID: "shutdown", Title: "Shut down the old server", About: "The target server asks the old server to shut down and waits until nothing of it answers."})
	}
	dns := lcStep{ID: "dns", Title: "Point DNS at the target server", About: "The old server's DNS records get the target server's address."}
	if files {
		steps = append(steps, lcStep{ID: "prepare", Title: "Prepare the target server with the old server's Windows", About: "Drivers, IP settings, drive letters and the swap of Windows at the restart."})
		if plan.DNS {
			steps = append(steps, dns)
		}
		if plan.Restart {
			steps = append(steps, lcRestartStep(true))
		}
		return steps
	}
	steps = append(steps, lcStep{ID: "prepare", Title: "Prepare the target server to start as the old server", About: "Drivers, IP settings and drive letters, from the copy of the old server's system disk."})
	if plan != nil && plan.DNS {
		steps = append(steps, dns)
	}
	if plan != nil && plan.Restart {
		steps = append(steps, lcRestartStep(false))
	}
	return steps
}

// lcPrepareWaits says that this run of the cutover never began Prepare. A step
// that was not reached has no state yet. A stop asked for before it began ends
// it as failed, with an end but no start.
func lcPrepareWaits(v *lcView) bool {
	if v == nil {
		return false
	}
	for _, s := range v.Steps {
		if s.ID == "prepare" {
			return s.State == "" || s.State == "pending" || s.State == "failed" && s.StartedAt.IsZero() && !s.FinishedAt.IsZero()
		}
	}
	return false
}

func lcRestartStep(files bool) lcStep {
	s := lcStep{ID: "restart", Title: "Restart the target server as the moved server", About: "It starts from the copy of the old server's system disk."}
	if files {
		s.About = "Windows Recovery swaps the old server's Windows in, then the moved server starts."
	}
	return s
}

// vsDriveNames lists the drives that get a volume of this computer, "D:, E:".
func vsDriveNames(plan *vsPlan) string {
	if plan == nil {
		return ""
	}
	var names []string
	for _, p := range plan.Pairs {
		if p.Dest != "" {
			names = append(names, strings.ToUpper(p.Letter)+":")
		}
	}
	return strings.Join(names, ", ")
}

// lcRunner holds the one cutover that runs at a time.
type lcRunner struct {
	mu               sync.Mutex
	binding          string
	shutdownAccepted bool
	// shutdownTried: a shutdown request of this cutover went unanswered;
	// the next Continue the cutover only confirms the old server is off.
	shutdownTried bool
	view          *lcView
	source        string
	target        string
	mode          string
	onHistory     func(lcHistoryEvent)
	// carried lists the steps a stopped cutover of the same job finished
	// once the old server was asked to shut down: the next Cut over skips
	// them, because an old server that is off can no longer answer for its
	// own final round (lcCarried).
	carried map[string]bool
	// behind lists the steps that ended before a person chose Restart on a
	// prepared cutover (AddRestart): the run leaves them as they are.
	behind map[string]bool
	// file keeps the cutover's record on disk (lcSaved), so a cutover the
	// application's exit, a crash, a restart or a power cut interrupted
	// shows where it stopped when the application opens again, and
	// Continue the cutover carries on from that step (rule 293).
	file string
	// cutConfirmed is when this run saw the job's cutover done (its
	// services stopped); a final drive copy counts only after it.
	cutConfirmed time.Time
	// stageSaved is when a sub-stage's counts were last written to disk.
	stageSaved time.Time
	// log is the running cutover's log (rule 394).
	log func(string)
	// Rule 305: when the old server accepted the shutdown, what the next
	// shutdown wait does (a person's answer) and the evidence of the wait
	// that ended before it.
	offAskedAt time.Time
	offNext    *lcOffNext
	offPrev    *lcOffWaitInfo
	// Rule 441: when the old server was first asked to shut down, and that
	// this run was rolled back while it worked (livecut_again.go).
	offFirstAt time.Time
	stopAsked  bool
	stopWhy    error // errLcRolledBack or errLcHeld
	restarting bool  // the restart was given out: nothing here stops it
}

// lcSaved is the runner's record on disk.
type lcSaved struct {
	View             *lcView `json:"view"`
	Binding          string  `json:"binding,omitempty"`
	ShutdownAccepted bool    `json:"shutdownAccepted,omitempty"`
	ShutdownTried    bool    `json:"shutdownTried,omitempty"`
	Source           string  `json:"source,omitempty"`
	Target           string  `json:"target,omitempty"`
	Mode             string  `json:"mode,omitempty"`
	// Rule 305: the shutdown wait.
	OffAskedAt time.Time  `json:"offAskedAt,omitempty"`
	OffFirstAt time.Time  `json:"offFirstAt,omitempty"`
	OffNext    *lcOffNext `json:"offNext,omitempty"`
}

// lcFileName is the runner's record beside the drive copies' plan.
func lcFileName(appDataRoot string) string {
	if appDataRoot == "" {
		return ""
	}
	return filepath.Join(appDataRoot, "Replication", "livecut.json")
}

// lcRunningText refuses starting a Target Service again during a cutover.
const lcRunningText = "a live cutover is running on this target server, and starting its service again would interrupt it. Wait for the cutover to finish or pause it, then try again"

// lcRecordRunning reports whether the cutover record under appDataRoot is of
// a running cutover. Attach marks an interrupted one stopped, so while the
// service that owns the record runs, the record is right (rule 372).
func lcRecordRunning(appDataRoot string) bool {
	data, err := os.ReadFile(lcFileName(appDataRoot))
	if err != nil {
		return false
	}
	var saved lcSaved
	return json.Unmarshal(data, &saved) == nil && saved.View != nil && saved.View.Running
}

// lcInterrupted is what a step that was running when the application
// stopped says once it opens again: what happened and what Continue the
// cutover does from there.
func lcInterrupted(id string, shutdownAccepted bool) string {
	const lead = "The application closed or this computer restarted during this step. "
	switch id {
	case "cutover":
		return lead + "Continue the cutover checks the old server's job and carries on from its state; services it already stopped stay stopped."
	case "drives":
		return lead + "A copy that did not finish does not count. A drive whose final copy had finished is kept when the old server's services stayed stopped and its change journal shows no change since; the others are copied again. Checks that passed are kept. The old server's services stay stopped."
	case "shutdown":
		if shutdownAccepted {
			return lead + "The old server had accepted the shutdown. Continue the cutover only checks that it is off; it does not ask again."
		}
		return lead + "Continue the cutover asks the old server to shut down and checks that it is off."
	case "prepare":
		return lead + "Continue the cutover checks that the old server is still off, then prepares the target server again."
	case "dns":
		return lead + "Continue the cutover changes the DNS records again."
	case "restart":
		return "The target server started its own Windows again instead of the moved server, so the switch did not happen. Continue the cutover checks the preparation and restarts again."
	}
	return lead + "Continue the cutover carries on from this step."
}

// lcRecover turns a record that was running when the application stopped
// into a stopped cutover: the step that ran is failed with what happened,
// and the view says where it stopped. Done steps stay done.
func lcRecover(v *lcView, shutdownAccepted bool, now time.Time) {
	if v == nil || !v.Running {
		return
	}
	at := ""
	for i := range v.Steps {
		s := &v.Steps[i]
		if s.State != "running" {
			continue
		}
		s.State, s.Detail = "failed", lcInterrupted(s.ID, shutdownAccepted)
		s.FinishedAt = now.UTC()
		lcFinishStages(s, "failed")
		if at == "" {
			at = s.Title
		}
	}
	v.Running, v.Finished = false, now
	if at == "" {
		v.Error = "The cutover stopped when the application closed or this computer restarted. Done steps stay done; choose Continue the cutover to carry on." + lcSpaced(lcDownText(v.DownSince))
		return
	}
	v.Error = "The cutover stopped at \"" + at + "\" when the application closed or this computer restarted. Done steps stay done; choose Continue the cutover to carry on from that step." + lcSpaced(lcDownText(v.DownSince))
}

// Attach reads the runner's record from path and keeps it there from now
// on. A record that was running is shown as stopped where it stopped.
func (r *lcRunner) Attach(path string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.file = path
	if path == "" || r.view != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var saved lcSaved
	if json.Unmarshal(data, &saved) != nil || saved.View == nil {
		return
	}
	interrupted := saved.View.Running
	lcRecover(saved.View, saved.ShutdownAccepted, now)
	lcKnowStartedAgain(saved.View)
	r.view = saved.View
	r.binding, r.shutdownAccepted, r.shutdownTried = saved.Binding, saved.ShutdownAccepted, saved.ShutdownTried
	r.source, r.target, r.mode = saved.Source, saved.Target, saved.Mode
	r.offAskedAt, r.offNext, r.offFirstAt = saved.OffAskedAt, saved.OffNext, saved.OffFirstAt
	if interrupted {
		r.saveLocked()
	}
}

// saveLocked writes the runner's record; a failure to write never stops the
// cutover (the record is what the page shows after a restart).
func (r *lcRunner) saveLocked() {
	if r.file == "" || r.view == nil {
		return
	}
	data, err := json.MarshalIndent(lcSaved{View: r.view, Binding: r.binding, ShutdownAccepted: r.shutdownAccepted, ShutdownTried: r.shutdownTried, Source: r.source, Target: r.target, Mode: r.mode, OffAskedAt: r.offAskedAt, OffFirstAt: r.offFirstAt, OffNext: r.offNext}, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(r.file), 0o700)
	temp := r.file + ".new"
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	_, werr := f.Write(data)
	// A power cut must not leave an empty record: flush before the rename.
	serr := f.Sync()
	if cerr := f.Close(); werr != nil || serr != nil || cerr != nil {
		os.Remove(temp)
		return
	}
	if os.Rename(temp, r.file) != nil {
		os.Remove(temp)
	}
}

// AcceptShutdown records that the old server accepted the shutdown request,
// on disk at once: a restart then never asks it again.
func (r *lcRunner) AcceptShutdown() { r.AcceptShutdownAt(time.Now()) }

// AcceptShutdownAt is AcceptShutdown at a given time (when the wait of
// rule 305 counts from).
func (r *lcRunner) AcceptShutdownAt(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shutdownAccepted = true
	if r.offAskedAt.IsZero() {
		r.offAskedAt = at.UTC()
	}
	r.saveLocked()
}

// MarkShutdownTried records that a shutdown request went unanswered.
func (r *lcRunner) MarkShutdownTried() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shutdownTried = true
	r.saveLocked()
}

// ShutdownTried says whether a shutdown request of this cutover went
// unanswered before.
func (r *lcRunner) ShutdownTried() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shutdownTried
}

// ShutdownAccepted says whether the old server accepted the shutdown.
func (r *lcRunner) ShutdownAccepted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shutdownAccepted
}

// Running says whether a cutover runs now, and for which agent.
func (r *lcRunner) Running() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || !r.view.Running {
		return false, ""
	}
	return true, r.view.Agent
}

// Do not carry a completed final pass to a remapped drive or another
// adapter plan. Sampling and progress are intentionally not part of the key.
func lcBinding(plan *vsPlan) string {
	if plan == nil {
		return ""
	}
	key := plan.Agent + "\x00" + plan.Job + "\x00" + strings.ToLower(plan.Source) + "\x00" + rdyRevision(rdyInput{Plan: plan})
	for _, p := range plan.Pairs {
		if p.System {
			key += "\x00" + p.Letter
		}
	}
	return key
}

// Only live moves have a reachable source to check. The explicit disaster
// failover path already has its own preflight and confirmation.
type lcTakeoverGuard interface{ BeforeTakeover(step string) error }

// lcNoter is an optional part of lcOps: what a finished step found, shown
// beside it (the shutdown step says how the old server was seen to be off).
type lcNoter interface {
	Note(step string) string
}

// lcProgresser is an optional part of lcOps: a running step reports what it
// is waiting for, shown beside it while it runs.
type lcProgresser interface {
	SetProgress(func(detail string))
}

// lcDriveReporter is an optional part of lcOps: the drives step reports
// each drive's final copy (rule 294), shown under the step.
type lcDriveReporter interface {
	SetDrives(func(drives []lcDrive))
}

// SetFinalVerify records the verification chosen for the final drive copy.
func (r *lcRunner) SetFinalVerify(mode string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil {
		r.view.FinalVerify = mode
		r.saveLocked()
	}
}

// setDrives records the drives of a running step.
func (r *lcRunner) setDrives(id string, drives []lcDrive) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			r.view.Steps[i].Drives = append([]lcDrive(nil), drives...)
		}
	}
	r.saveLocked()
}

// lcCarried returns the steps to skip on the next Cut over of a stopped
// cutover. Only once the old server was asked to shut down (the shutdown
// step done or failed) are the earlier steps final: before that, a failed
// drive copy restarts the old server's services, so its final round must run
// again.
func lcCarried(prev *lcView, agent, job string) map[string]bool {
	if prev == nil || prev.Done || prev.Running || prev.Agent != agent || prev.Job != job || !prev.RolledBack.IsZero() {
		return nil
	}
	asked := false
	for _, s := range prev.Steps {
		// A stop pressed before the shutdown ends that step as failed
		// without having begun it: the old server was never asked.
		if s.ID == "shutdown" && (s.State == "done" || s.State == "failed" && (!prev.AskedOff.IsZero() || !s.StartedAt.IsZero())) {
			asked = true
		}
		// Rule 305: a shutdown that waits for a person was asked.
		if s.ID == "shutdown" && s.State == cfStateNeedsYou && prev.Paused != nil && prev.Paused.Part == lcPartOffWait {
			asked = true
		}
	}
	if !asked {
		return nil
	}
	out := map[string]bool{}
	for _, s := range prev.Steps {
		if s.State == "done" || s.State == "skipped" {
			out[s.ID] = true
		}
	}
	out["askedShutdown"] = true
	return out
}

// lcOffUnsure starts the message that asks a person whether the old server
// was used again. The page looks for these words to show its tick.
const lcOffUnsure = "The old server is off, so nobody can tell from here whether it was used again after its last copy"

// lcOffStarted starts it when that server was seen started again: then what it
// saved since is missing here for certain. The page looks for these words too.
const lcOffStarted = "The old server started again after its last copy"

// lcCarriedState decides whether the steps a stopped cutover finished still
// count. Carrying them on skips the last copy of the drives, so it is only
// right while the old server stays as that cutover left it. state is its job
// (and cutAt when it was cut over) as the agent answers now, "" when nothing answers; offStayed is a person's
// word that it was not used since. again: its job replicates (or waits)
// again, so every step runs again. why: nothing is started, and what to do.
func lcCarriedState(prev *lcView, agent, job, state string, cutAt time.Time, offStayed bool) (again bool, why string) {
	if len(lcCarried(prev, agent, job)) == 0 {
		return false, ""
	}
	if state != "" && state != replStateCutDone || state == replStateCutDone && lcOtherCutover(prev, cutAt) {
		return true, ""
	}
	for _, s := range prev.Steps {
		if s.ID != "shutdown" || s.State != "done" && prev.CameBack.IsZero() {
			continue
		}
		if state != "" {
			return false, "The old server was started again after its last copy, so what was saved on it after that copy is not on this computer. Nothing was changed. If it is needed, choose Roll back the move and resume the job, then cut over again. If it was started by mistake and saved nothing, turn it off and choose Continue the cutover."
		}
		if !offStayed && !prev.StartedAgain.IsZero() {
			return false, lcOffStarted + " (seen " + uiWhen(prev.StartedAgain) + "), so what was saved on it after that copy is not on this computer. Nothing was changed. Turn it on, choose Roll back the move, resume the job and cut over again. Only if it can't be turned on any more, tick that below to continue without what was saved after that copy."
		}
		if !offStayed {
			when := ""
			if s.State == "done" && !rdyZero(s.FinishedAt) { // a second Continue does not keep the time
				when = " (shut down " + uiWhen(s.FinishedAt) + ")"
			}
			if !prev.CameBack.IsZero() {
				when = " (it had started again " + uiWhen(prev.CameBack) + ")"
			}
			return false, lcOffUnsure + when + ". Nothing was changed. If it stayed off, tick that below and continue. If it was used, start over: turn it on, choose Roll back the move, resume the job and cut over again."
		}
	}
	return false, ""
}

// lcShutdownSeen says whether a cutover of this job stopped after it saw the
// old server off. That server's agent does not answer then, by design, so
// nothing waits for it and the record here says how the job stands.
func lcShutdownSeen(v *lcView, agent, job string) bool {
	if v == nil || v.Running || v.Done || !v.RolledBack.IsZero() || job == "" || v.Job != job || v.Agent != "" && agent != "" && v.Agent != agent {
		return false
	}
	for _, s := range v.Steps {
		if s.ID == "shutdown" {
			return s.State == "done" || !v.CameBack.IsZero()
		}
	}
	return false
}

// lcOffJobs is the job list to continue a cutover with while the old server
// does not answer: the jobs as last read, and false when nothing proves that
// this one was cut over. seen is lcShutdownSeen of the target's record; the
// last reading can be older than the cutover.
func lcOffJobs(cached []replJobView, job string, holdsPlan, seen bool) ([]replJobView, bool) {
	out := append([]replJobView(nil), cached...)
	for i := range out {
		if out[i].Spec.ID != job {
			continue
		}
		if seen {
			out[i].Status.State = replStateCutDone
		}
		return out, seen || holdsPlan && out[i].Status.State == replStateCutDone
	}
	return out, false
}

// lcCopiesWhyNot says why the regular drive copies of a job must not start
// again on this computer, or "". They write over the drives here, so any sign
// that this computer took over, or is about to, keeps them stopped. The old
// server's own job is checked separately (vsCheckCopyJob).
func lcCopiesWhyNot(v *lcView, job string, prepared, movedHere bool) string {
	switch {
	case movedHere:
		return "This computer runs as the moved server, so its drives hold the current data."
	case v != nil && v.Job == job && !v.RolledBack.IsZero():
		return ""
	case prepared:
		return "This computer is prepared to start as the old server."
	case v == nil || v.Job != job:
		return ""
	case v.Running:
		return "The cutover is running."
	case v.Paused != nil:
		return "The cutover waits for an answer."
	case v.Done:
		return "The cutover of this job finished here."
	}
	return ""
}

// lcPassWhyNot says why an ordinary copy of a job's drives, scheduled or
// asked for by a person, must not write on this computer after a last copy
// or a finished cutover, or "" (rule 377). The cutover's own copies pass.
func lcPassWhyNot(plan *vsPlan, v *lcView, prepared, movedHere bool) string {
	if plan == nil || plan.Job == "" {
		return ""
	}
	if v != nil && v.Job != plan.Job {
		v = nil
	}
	if v != nil && (v.Running || v.Paused != nil) || !v.tookOver() && !vsCopiesEnded(plan) {
		return ""
	}
	return lcCopiesWhyNot(v, plan.Job, prepared, movedHere)
}

// lcOffChecks checks in a row, lcOffEvery apart, must find nothing of the
// old server answering before it counts as off; lcOffWait is how long a
// shutdown may take (SQL Server and Exchange can take many minutes).
const (
	lcOffChecks = 3
	lcOffEvery  = 10 * time.Second
	// lcOffBusy is the time between checks while something still answers.
	lcOffBusy = time.Second
	lcOffWait = 20 * time.Minute
)

// lcWaitOff waits until probe finds nothing of the old server answering on
// lcOffChecks checks in a row. probe returns what still answered ("" for
// nothing); progress gets a line while it waits. It returns what the person
// sees beside the finished step, or an error when the old server still
// answers after wait: then nothing on this computer has changed, so it is
// safe to turn the old server off and choose Cut over again.
func lcWaitOff(probe func() string, progress func(string), wait, every time.Duration, sleep func(time.Duration), now func() time.Time) (string, error) {
	return lcWaitOffStaged(probe, progress, nil, "wait-off", wait, every, sleep, now)
}

// lcWaitOffStaged is lcWaitOff that also reports its sub-stage (rule 303):
// quiet checks in a row, checks so far, what still answered and the time
// left of the limit.
func lcWaitOffStaged(probe func() string, progress func(string), stage func(lcStage), name string, wait, every time.Duration, sleep func(time.Duration), now func() time.Time) (string, error) {
	note, still := lcWaitOffWatch(lcOffWatch{Probe: probe, Progress: progress, Stage: stage, Name: name, Window: wait, Every: every, Sleep: sleep, Now: now})
	if still != nil {
		return "", still
	}
	return note, nil
}

func lcDurationText(secs int) string {
	if secs < 90 {
		return fmt.Sprintf("%d seconds", secs)
	}
	return fmt.Sprintf("%d minutes", (secs+30)/60)
}

// lcFinishedText is what the log says when every step ran: a cutover with
// no restart step leaves the target server prepared, and one that asked
// Windows to restart has not finished until the moved server answers.
func lcFinishedText(steps []lcStep) string {
	for _, s := range steps {
		if s.ID == "restart" {
			return "Restarting the target server as the moved server; the after-cutover checks confirm it."
		}
	}
	return "Prepared; restart the target server to finish."
}

func (r *lcRunner) View() *lcView {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return nil
	}
	v := *r.view
	v.Steps = append([]lcStep(nil), r.view.Steps...)
	v.Overrides = append([]cutOverride(nil), r.view.Overrides...)
	if r.view.Paused != nil {
		p := *r.view.Paused
		p.Findings = append([]cutFinding(nil), p.Findings...)
		v.Paused = &p
	}
	for i := range v.Steps {
		v.Steps[i].Drives = append([]lcDrive(nil), v.Steps[i].Drives...)
		v.Steps[i].Marks = append([]lcDriveMark(nil), v.Steps[i].Marks...)
		v.Steps[i].Checks = append([]lcCheck(nil), v.Steps[i].Checks...)
		lcCopyStageView(&v.Steps[i])
	}
	return &v
}

// lcOldOffNote is what this console's cutover of the job recorded when it
// confirmed the old server off (the shutdown step's note, lcWaitOff), or
// "" when no such step finished here.
func lcOldOffNote(v *lcView, agent, job string) string {
	if v == nil || v.Job != job || (agent != "" && v.Agent != "" && v.Agent != agent) {
		return ""
	}
	for _, s := range v.Steps {
		if s.ID == "shutdown" && s.State == "done" && strings.Contains(strings.ToLower(s.Detail), "confirmed off") {
			return s.Detail
		}
	}
	return ""
}

// Begin starts a cutover's record; it refuses while one runs.
func (r *lcRunner) Begin(agent, job string, plan *vsPlan, now time.Time) error {
	if plan != nil && plan.Native != nil {
		return errors.New(nativeHeld)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil && r.view.Running {
		return errors.New("the cutover is running now")
	}
	carried := lcCarried(r.view, agent, job)
	binding := lcBinding(plan)
	marks, checks := lcCarryParts(r.view, agent, job, binding == r.binding)
	overrides, verify := lcCarryOverrides(r.view, agent, job)
	if len(carried) != 0 && binding != r.binding {
		return errors.New("the drive, network or shutdown plan changed after the source shutdown step. Restore the original plan and review the cutover before retrying")
	}
	r.binding = binding
	r.offPrev, r.stopAsked, r.stopWhy, r.restarting = nil, false, nil, false
	if !carried["askedShutdown"] {
		r.shutdownAccepted, r.shutdownTried = false, false
		r.offAskedAt, r.offNext, r.offFirstAt = time.Time{}, nil, time.Time{}
	} else if r.view != nil && r.view.Paused != nil && r.view.Paused.OffWait != nil {
		info := *r.view.Paused.OffWait
		r.offPrev = &info
	}
	r.source = ""
	r.mode = "vhdx"
	if plan != nil {
		r.source = plan.Source
		if vsFilesSystem(plan) {
			r.mode = "files"
		}
	}
	r.carried, r.behind = carried, nil
	r.cutConfirmed = time.Time{}
	spent, runs := lcEarlier(r.view, agent, job)
	var startedAgain, askedOff time.Time
	if len(carried) != 0 && r.view != nil {
		startedAgain, askedOff = r.view.StartedAgain, r.view.AskedOff
		if askedOff.IsZero() {
			askedOff = now.UTC() // the record of an older version
		}
	}
	r.view = &lcView{Agent: agent, Job: job, Running: true, Steps: lcSteps(plan), Started: now, StartedAgain: startedAgain, AskedOff: askedOff, Overrides: overrides, FinalVerify: verify, EarlierSeconds: spent, EarlierRuns: runs, DownSince: lcDownCarried(r.view, agent, job)}
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == "drives" {
			r.view.Steps[i].Marks, r.view.Steps[i].Checks = marks, checks
		}
	}
	r.saveLocked()
	return nil
}

// lcEarlier is how long the runs of the cutover that v stopped took so far,
// and how many they were. A finished or rolled back one ends the count.
func lcEarlier(v *lcView, agent, job string) (seconds float64, runs int) {
	if v == nil || v.Agent != agent || v.Job != job || v.Running || v.Done || !v.RolledBack.IsZero() || v.Started.IsZero() || !v.Finished.After(v.Started) {
		return 0, 0
	}
	return v.EarlierSeconds + v.Finished.Sub(v.Started).Seconds(), v.EarlierRuns + 1
}

// setParts records the drives step's parts (rule 296).
func (r *lcRunner) setParts(id string, marks []lcDriveMark, checks []lcCheck) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			r.view.Steps[i].Marks = append([]lcDriveMark(nil), marks...)
			r.view.Steps[i].Checks = append([]lcCheck(nil), checks...)
		}
	}
	r.saveLocked()
}

// parts reads the drives step's parts.
func (r *lcRunner) parts(id string) ([]lcDriveMark, []lcCheck) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return nil, nil
	}
	for _, s := range r.view.Steps {
		if s.ID == id {
			return append([]lcDriveMark(nil), s.Marks...), append([]lcCheck(nil), s.Checks...)
		}
	}
	return nil, nil
}

// BeginFailover starts a failover's record (rule 215): the old server
// stopped answering, so there is no cutover round and no last drive copy;
// this computer starts from the copy as it is.
func (r *lcRunner) BeginFailover(agent, job string, restart bool, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil && r.view.Running {
		return errors.New("the cutover is running now")
	}
	r.source = ""
	r.mode = "failover"
	r.carried = nil
	steps := []lcStep{{ID: "prepare", Title: "Prepare the target server to start as the old server from its last copy", About: "Drivers, IP settings and drive letters."}}
	if restart {
		steps = append(steps, lcStep{ID: "restart", Title: "Restart the target server as the moved server", About: "It starts from the last copy of the old server's system disk."})
	}
	for i := range steps {
		steps[i].Stages = lcStageDefs(steps[i].ID, nil)
	}
	r.cutConfirmed = time.Time{}
	r.view = &lcView{Agent: agent, Job: job, Running: true, Steps: steps, Started: now, Failover: true}
	r.saveLocked()
	return nil
}

func (r *lcRunner) set(id, state, detail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			r.view.Steps[i].State, r.view.Steps[i].Detail = state, detail
			if state != "running" {
				lcFinishStages(&r.view.Steps[i], state)
			}
		}
	}
	r.saveLocked()
}

func (r *lcRunner) startStep(id string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			r.view.Steps[i].State = "running"
			r.view.Steps[i].Detail = ""
			r.view.Steps[i].Drives = nil
			r.view.Steps[i].StartedAt = at.UTC()
			r.view.Steps[i].FinishedAt = time.Time{}
			r.view.Steps[i].DurationSeconds = 0
			lcResetStages(&r.view.Steps[i], at)
		}
	}
	r.saveLocked()
}

func (r *lcRunner) endStep(id, state, detail string, at time.Time) {
	said := ""
	defer func() { r.say(said) }()
	r.mu.Lock()
	defer r.mu.Unlock()
	at = at.UTC()
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			s := &r.view.Steps[i]
			said = lcStageTook(s, at)
			s.State, s.Detail, s.FinishedAt = state, lcFailoverWords(r.view, detail), at
			lcFinishStages(s, state)
			if !s.StartedAt.IsZero() && at.After(s.StartedAt) {
				s.DurationSeconds = at.Sub(s.StartedAt).Seconds()
			}
			if id == "shutdown" && state == "done" && r.view.DownSince.IsZero() {
				// No service was stopped first: the server went with this step.
				r.view.DownSince = s.StartedAt
			}
		}
	}
	r.saveLocked()
}

func (r *lcRunner) emitHistory(ops lcOps, final bool) {
	r.mu.Lock()
	if r.view == nil {
		r.mu.Unlock()
		return
	}
	v := *r.view
	v.Steps = append([]lcStep(nil), r.view.Steps...)
	ev := lcHistoryEvent{
		View:   v,
		Source: r.source,
		Target: r.target,
		Mode:   r.mode,
		Final:  final,
	}
	cb := r.onHistory
	r.mu.Unlock()
	if cb != nil {
		cb(ev)
		return
	}
	if hOps, ok := ops.(lcHistoryOps); ok {
		hOps.RecordLiveCutHistory(ev)
	}
}

// Run runs the steps Begin listed, in order, and stops at the first failure.
func (r *lcRunner) Run(ops lcOps, log func(string), now func() time.Time) {
	steps := r.View().Steps
	r.mu.Lock()
	r.log = log
	carried, behind := r.carried, r.behind
	failover := r.mode == "failover"
	r.mu.Unlock()
	finish := func(err error) {
		r.mu.Lock()
		if err == nil && r.stopAsked && !r.restarting && len(steps) > 0 {
			// Rule 676: asked to stop during the last part, after which no
			// other part looks. Decided with the end itself, so a stop that
			// was confirmed never ends as finished.
			last := steps[len(steps)-1]
			r.mu.Unlock()
			err = r.StopWhy()
			r.endStep(last.ID, "failed", err.Error(), now())
			log(last.Title + " stopped: " + err.Error())
			r.mu.Lock()
		}
		r.view.Running, r.view.Finished = false, now()
		if err != nil {
			r.view.Error = lcFailoverWords(r.view, err.Error())
		} else {
			r.view.Done = true
		}
		r.saveLocked()
		r.mu.Unlock()
		r.emitHistory(ops, true)
	}
	// Rules 441 and 447: a roll back or a person ends the run here, before
	// the next part of it.
	stopped := func(step lcStep) bool {
		if !r.Stopped() {
			return false
		}
		why := r.StopWhy()
		r.endStep(step.ID, "failed", why.Error(), now())
		log(step.Title + " stopped: " + why.Error())
		finish(why)
		return true
	}
	for _, step := range steps {
		if behind[step.ID] {
			continue
		}
		// Before a stop is looked at: one pressed now must not take away what
		// an earlier run finished (rule 726).
		if carried[step.ID] && step.ID != "dns" && step.ID != "prepare" && step.ID != "restart" {
			r.set(step.ID, "done", "Already done.")
			log(step.Title + ": already done in an earlier run of this cutover.")
			continue
		}
		if stopped(step) {
			return
		}
		var skip bool
		var run func() error
		started := false
		start := func() {
			if started {
				return
			}
			started = true
			r.startStep(step.ID, now())
			if p, ok := ops.(lcProgresser); ok {
				id := step.ID
				p.SetProgress(func(detail string) { r.set(id, "running", detail) })
			}
			if d, ok := ops.(lcDriveReporter); ok {
				id := step.ID
				d.SetDrives(func(drives []lcDrive) { r.setDrives(id, drives) })
			}
			if g, ok := ops.(lcStager); ok {
				id := step.ID
				g.SetStage(func(st lcStage) { r.setStage(id, st, now()) })
				g.SetWarn(func(text string) { r.warn(id, text) })
			}
			if u, ok := ops.(lcReuser); ok {
				id := step.ID
				u.SetReuse(func(x ahReuse) { r.reuse(id, x) })
			}
		}
		if !failover && (step.ID == "prepare" || step.ID == "restart" || step.ID == "dns") {
			if guard, ok := ops.(lcTakeoverGuard); ok {
				start()
				if err := guard.BeforeTakeover(step.ID); err != nil {
					r.endStep(step.ID, "failed", err.Error(), now())
					log(step.Title + " stopped: " + err.Error())
					finish(err)
					return
				}
				if stopped(step) {
					return
				}
			}
		}
		if carried["restart"] && step.ID == "restart" {
			r.set(step.ID, "done", "Already done.")
			log(step.Title + ": already done in an earlier run of this cutover.")
			continue
		}
		switch step.ID {
		case "cutover":
			// Started first, so a check that waits through a network
			// drop says so beside the step.
			start()
			done, err := ops.JobCutDone()
			if err != nil {
				r.endStep(step.ID, "failed", err.Error(), now())
				log(step.Title + " stopped: " + err.Error())
				finish(err)
				return
			}
			skip = done
			if done {
				r.mu.Lock()
				r.cutConfirmed = now()
				r.mu.Unlock()
			}
			cut := ops.Cutover
			if s, ok := ops.(lcAgainSender); ok && done && s.SendsAgain() {
				skip, cut = false, s.SendAgain
			}
			run = func() error {
				if err := cut(); err != nil {
					return err
				}
				r.mu.Lock()
				r.cutConfirmed = now()
				r.mu.Unlock()
				return nil
			}
		case "drives":
			r.mu.Lock()
			since := r.cutConfirmed
			r.mu.Unlock()
			skip, run = ops.DrivesDone(since), ops.FinalPass
			if c, ok := ops.(lcCheckpointer); ok && !skip {
				marks, checks := r.parts(step.ID)
				id := step.ID
				c.SetCheckpoint(lcCheckpoint{StoppedSeen: since, Marks: marks, Checks: checks, Accepted: r.accepted(), Save: func(m []lcDriveMark, k []lcCheck) { r.setParts(id, m, k) }})
			}
		case "shutdown":
			run = ops.Shutdown
		case "prepare":
			skip, run = ops.Prepared(), ops.Prepare
			if arm, ok := ops.(lcRearmer); ok && skip {
				// A stopped cutover set the next start back (rule 672).
				if err := arm.Rearm(); err != nil {
					start()
					r.endStep(step.ID, "failed", err.Error(), now())
					log(step.Title + " stopped: " + err.Error())
					finish(err)
					return
				}
			}
		case "restart":
			run = ops.Restart
		case "dns":
			d, ok := ops.(lcDNSOps)
			if !ok {
				r.set(step.ID, "skipped", "")
				continue
			}
			start()
			log(step.Title + ".")
			state, detail := d.DNS()
			if state == cxWaiting || state == cxFailed {
				log(step.Title + ": " + detail)
				r.warn(step.ID, detail)
			}
			shown := map[string]string{cxDone: "done", cxFailed: "failed"}[state]
			if shown == "" {
				// Off, or waiting for approval in the job's DNS panel.
				shown = "skipped"
			}
			r.endStep(step.ID, shown, detail, now())
			continue
		}
		if skip {
			log(step.Title + ": already done.")
			if started {
				r.endStep(step.ID, "done", "Already done.", now())
			} else {
				r.set(step.ID, "done", "Already done.")
			}
			continue
		}
		start()
		if step.ID == "restart" {
			if !r.takeRestart() {
				stopped(step)
				return
			}
			// Persist all completed cutover phases synchronously before OS
			// restart can terminate the process.
			r.emitHistory(ops, false)
		}
		log(step.Title + ".")
		if err := run(); err != nil {
			if need, ok := cfAsNeedsYou(err); ok {
				// Rule 299: the cutover waits here for a person instead
				// of failing the step; nothing is started again.
				r.pause(step, need, now())
				log(step.Title + ": " + need.Summary)
				for _, f := range need.Findings {
					log("  " + f.Severity + ": " + f.Title + lcFindingTail(f))
				}
				r.emitHistory(ops, true)
				return
			}
			r.endStep(step.ID, "failed", err.Error(), now())
			log(step.Title + " failed: " + err.Error())
			finish(err)
			return
		}
		note := ""
		if n, ok := ops.(lcNoter); ok {
			note = n.Note(step.ID)
		}
		r.endStep(step.ID, "done", note, now())
		if note != "" {
			log(step.Title + ": " + note + ".")
		}
	}
	if finish(nil); r.View().Done {
		log(lcFinishedText(steps))
	}
}

// mhRecordLiveCut maps lcRunner's engine steps into the 4 canonical cutover
// phases and writes them to store. Safe to call with store == nil.
func mhRecordLiveCut(store *mhStore, ev lcHistoryEvent) {
	if store == nil {
		return
	}
	byID := map[string]lcStep{}
	for _, s := range ev.View.Steps {
		byID[s.ID] = s
	}
	cutStep, hasCut := byID["cutover"]
	drvStep, hasDrv := byID["drives"]
	shutStep, hasShut := byID["shutdown"]
	prepStep, hasPrep := byID["prepare"]
	dnsStep, hasDNS := byID["dns"]
	rstStep, hasRst := byID["restart"]

	var errs []mhError
	if ev.View.Error != "" {
		errs = append(errs, mhError{At: ev.View.Finished.UTC(), Scope: "cutover", Message: ev.View.Error})
	}
	for _, o := range ev.View.Overrides {
		// Rule 299: every Continue anyway is in the history as an
		// accepted discrepancy, with who, when and what.
		var sample []string
		for i, a := range o.Accepted {
			if i == 10 {
				break
			}
			sample = append(sample, vmNonEmpty(a.Path, a.Title))
		}
		errs = append(errs, mhError{At: o.At.UTC(), Scope: "accepted", Drive: o.Part, Message: cfOverrideText(o), FilesCount: int64(len(o.Accepted)), SampleFiles: sample})
	}
	if hasDNS && dnsStep.State == "failed" && dnsStep.Detail != "" {
		errs = append(errs, mhError{At: dnsStep.FinishedAt.UTC(), Scope: "dns", Message: dnsStep.Detail})
	}

	// Phase 1: Final copy from source (cutover + drives).
	p1 := mhCombineCutoverPhase(mhPhaseFinalCopySource, cutStep, hasCut, drvStep, hasDrv)
	// Phase 2: Turn off source (shutdown).
	p2 := mhSingleCutoverPhase(mhPhaseTurnOffSource, "shutdown", shutStep, hasShut)
	// Phase 3: Final copy to destination (prepare + non-fatal dns).
	p3 := mhSingleCutoverPhase(mhPhaseFinalCopyDest, "prepare", prepStep, hasPrep)
	if hasDNS {
		if p3.EngineStep != "" {
			p3.EngineStep = "prepare+dns"
		} else {
			p3.EngineStep = "dns"
		}
		p3.DurationSeconds += dnsStep.DurationSeconds
		if p3.StartedAt.IsZero() {
			p3.StartedAt = dnsStep.StartedAt
		}
		if dnsStep.FinishedAt.After(p3.FinishedAt) {
			p3.FinishedAt = dnsStep.FinishedAt
		}
		if !hasPrep {
			p3.Status = mhStepToPhaseStatus(dnsStep.State)
		}
	}
	// Phase 4: Reboot into production on destination (restart).
	p4 := mhSingleCutoverPhase(mhPhaseRebootDest, "restart", rstStep, hasRst)

	status := "done"
	switch {
	case ev.View.Running:
		status = "running"
	case ev.View.Paused != nil:
		status = "blocked"
	case ev.View.Error != "":
		status = "failed"
	}

	id := ""
	if ev.View.Agent != "" && ev.View.Job != "" {
		id = "job:" + ev.View.Agent + "|" + ev.View.Job
	} else if ev.Source != "" {
		id = "volsync:" + strings.ToLower(strings.TrimSpace(ev.Source))
	}
	src := strings.TrimSpace(ev.Source)
	migMethod := ""
	if ev.Mode == "files" || ev.Mode == "vhdx" {
		migMethod = ev.Mode
	}
	meta := mhMigrationMeta{
		ID:      id,
		Kind:    "livetarget",
		Name:    src,
		Source:  src,
		Target:  ev.Target,
		AgentID: ev.View.Agent,
		JobID:   ev.View.Job,
		Method:  migMethod,
		State:   "active",
	}
	if status == "done" {
		meta.State = "completed"
		meta.CompletedAt = ev.View.Finished.UTC()
	}

	dedupe := "livecut:" + ev.View.Agent + "|" + ev.View.Job + "|" + ev.View.Started.UTC().Format(time.RFC3339Nano)
	fin := ev.View.Finished.UTC()
	var dur float64
	if !ev.View.Started.IsZero() && !fin.IsZero() && fin.After(ev.View.Started) {
		dur = fin.Sub(ev.View.Started).Seconds()
	} else {
		dur = p1.DurationSeconds + p2.DurationSeconds + p3.DurationSeconds + p4.DurationSeconds
	}
	_ = store.RecordCutover(meta, mhCutoverRun{
		DedupeKey:       dedupe,
		StartedAt:       ev.View.Started.UTC(),
		FinishedAt:      fin,
		DurationSeconds: dur,
		Status:          status,
		Mode:            vmNonEmpty(ev.Mode, "files"),
		Phases:          []mhCutoverPhase{p1, p2, p3, p4},
		Errors:          errs,
	})
}

func mhStepToPhaseStatus(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running":
		return "running"
	case "done":
		return "done"
	case "failed":
		return "failed"
	case "skipped":
		return "skipped"
	case cfStateNeedsYou:
		return "running"
	default:
		return "pending"
	}
}

func mhSingleCutoverPhase(phaseID, stepName string, s lcStep, present bool) mhCutoverPhase {
	if !present {
		return mhCutoverPhase{ID: phaseID, Status: "skipped"}
	}
	return mhCutoverPhase{
		ID:              phaseID,
		EngineStep:      stepName,
		StartedAt:       s.StartedAt,
		FinishedAt:      s.FinishedAt,
		DurationSeconds: s.DurationSeconds,
		Status:          mhStepToPhaseStatus(s.State),
		Detail:          s.Detail,
	}
}

func mhCombineCutoverPhase(phaseID string, a lcStep, hasA bool, b lcStep, hasB bool) mhCutoverPhase {
	if !hasA && !hasB {
		return mhCutoverPhase{ID: phaseID, Status: "skipped"}
	}
	if hasA && !hasB {
		return mhSingleCutoverPhase(phaseID, a.ID, a, true)
	}
	if !hasA && hasB {
		return mhSingleCutoverPhase(phaseID, b.ID, b, true)
	}
	start := a.StartedAt
	if start.IsZero() || (!b.StartedAt.IsZero() && b.StartedAt.Before(start)) {
		start = b.StartedAt
	}
	end := a.FinishedAt
	if b.FinishedAt.After(end) {
		end = b.FinishedAt
	}
	sa, sb := mhStepToPhaseStatus(a.State), mhStepToPhaseStatus(b.State)
	status := "pending"
	switch {
	case sa == "failed" || sb == "failed":
		status = "failed"
	case sa == "running" || sb == "running":
		status = "running"
	case sa == "done" && sb == "done":
		status = "done"
	case sa == "done" || sb == "done":
		status = "running"
	case sa == "skipped" && sb == "skipped":
		status = "skipped"
	}
	detail := a.Detail
	if b.Detail != "" {
		if detail != "" && detail != b.Detail {
			detail = detail + "; " + b.Detail
		} else {
			detail = b.Detail
		}
	}
	return mhCutoverPhase{
		ID:              phaseID,
		EngineStep:      a.ID + "+" + b.ID,
		StartedAt:       start,
		FinishedAt:      end,
		DurationSeconds: a.DurationSeconds + b.DurationSeconds,
		Status:          status,
		Detail:          detail,
	}
}

// lcServiceSummary says, for the services a cutover stopped, which run again
// on the old server after a recovery (gap 1 of the cutover rehearsal), so the
// person never has to look for themselves.
func lcServiceSummary(states map[string]string, names []string) (bool, string) {
	var running, stopped []string
	for _, n := range names {
		state := states[strings.ToLower(n)]
		if strings.EqualFold(state, "running") {
			running = append(running, n)
		} else {
			if state == "" {
				state = "not found"
			}
			stopped = append(stopped, n+" ("+strings.ToLower(state)+")")
		}
	}
	if len(stopped) == 0 {
		return true, "Checked on the old server: " + strings.Join(running, ", ") + " running again"
	}
	text := "Checked on the old server: still not running: " + strings.Join(stopped, ", ") + ". Start them there"
	if len(running) > 0 {
		text += "; running again: " + strings.Join(running, ", ")
	}
	return false, text
}

// lcDrivesFinalAfter says whether every drive of the plan that has a volume
// here started and finished a clean final copy after since, the time the cutover saw the
// old server's services stopped. A final copy made earlier (a rehearsal, or
// Final copy by hand while applications still ran) never counts.
func lcDrivesFinalAfter(plan *vsPlan, since time.Time) bool {
	if plan == nil || since.IsZero() || vsReadyForPrepare(plan) != "" {
		return false
	}
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		if !p.FinalOK || p.FinalBegan.Before(since) || p.FinalAt.Before(since) {
			return false
		}
	}
	return true
}

// lcFinalFailText says, drive by drive, why the final copy did not finish
// and what to do, from what each drive's last pass recorded. Files that
// were left out are named (a few per drive), never passed over in silence.
func lcFinalFailText(plan *vsPlan, lastErr string) string {
	if plan == nil {
		return "The final copy did not finish."
	}
	var parts []string
	for _, p := range plan.Pairs {
		if p.Dest == "" || p.FinalOK {
			continue
		}
		name := strings.ToUpper(p.Letter) + ":"
		switch {
		case p.Full:
			why := strings.TrimSpace(p.Note)
			if why == "" {
				why = "the volume " + p.Dest + " it copies into is almost full"
			}
			parts = append(parts, name+" was not copied: "+strings.TrimSuffix(why, ".")+". Free space on "+p.Dest+" (or extend it)")
		case p.State == "running":
			parts = append(parts, name+" is still being copied")
		case p.Error != "":
			text := name + " " + strings.TrimSuffix(p.Error, ".")
			if n := len(p.FailedFiles); n > 0 {
				shown := p.FailedFiles
				if n > 3 {
					shown = shown[:3]
				}
				text += ". Not copied: " + strings.Join(shown, "; ")
				if n > 3 {
					text += fmt.Sprintf(" and %d more (see the drive's failed files)", n-3)
				}
			}
			parts = append(parts, text)
		default:
			parts = append(parts, name+" did not finish its last copy")
		}
	}
	if len(parts) == 0 {
		if lastErr != "" {
			return lastErr
		}
		return "The final copy did not finish."
	}
	return strings.Join(parts, ". ") + ". The cutover does not go on with a drive that is not completely copied"
}

// lcPasswordNeeded says what the person must do before a cutover whose
// drive copies still run can start, or "": the account the drive copies
// sign in with is typed (a workgroup or other account) and its password,
// kept only in memory unless Remember sign-ins is on, went when the
// application restarted. Asking now, once, beats a final copy that fails
// after the old server's services were stopped.
func lcPasswordNeeded(plan *vsPlan, serviceMode, hasPassword, drivesCarried bool) string {
	held := ""
	if hasPassword {
		held = "held"
	}
	if plan == nil || drivesCarried || vsDriveNames(plan) == "" || vsServiceCanRunPlan(serviceMode, plan, held) {
		return ""
	}
	if strings.TrimSpace(plan.User) == "" {
		return "The background receiver service needs a saved Windows account for " + plan.Source + " to copy the drives a last time. Open the application on this server and save an administrator account for " + plan.Source + " with Remember sign-ins turned on, then choose Continue the cutover."
	}
	return "Type the password of " + plan.User + " for the drive copies first: it is not held any more, or " + plan.Source + " refused it. Nothing was stopped; once it is typed, choose the cutover again."
}

// lcBackoff is the wait before retry n (from 0): 5, 10, 20, then 30 seconds.
func lcBackoff(n int) time.Duration {
	d := 5 * time.Second
	for i := 0; i < n && d < 30*time.Second; i++ {
		d *= 2
	}
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// lcLegacySaved is the record 3.6.7 kept in Replication\Live-Cutover.json
// (PR 1064) before rule 293's livecut.json held every cutover: a console
// updated from 3.6.7 in the middle of a cutover still carries its steps on.
type lcLegacySaved struct {
	View             lcView    `json:"view"`
	Binding          string    `json:"binding"`
	ShutdownAccepted bool      `json:"shutdownAccepted"`
	Saved            time.Time `json:"saved"`
}

// lcSavedMaxAge is how long a legacy record, or a cutover rebuilt from what
// can be seen (lcOffAlready), is offered again.
const lcSavedMaxAge = 12 * time.Hour

// RestoreLegacy puts back a 3.6.7 record when this run has none yet, and
// writes it to livecut.json so it survives the next restart too.
func (r *lcRunner) RestoreLegacy(s *lcLegacySaved, now time.Time) bool {
	if s == nil || s.View.Running || s.View.Done || s.Binding == "" || now.Sub(s.Saved) > lcSavedMaxAge || now.Sub(s.Saved) < 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil {
		return false
	}
	v := s.View
	v.Steps = append([]lcStep(nil), s.View.Steps...)
	r.view, r.binding, r.shutdownAccepted = &v, s.Binding, s.ShutdownAccepted
	r.saveLocked()
	return true
}

// lcOffAlready is the record of a cutover whose steps up to the shutdown
// finished in an earlier run that kept no record: the old server answers
// nothing and every drive's final copy is recent. The next Cut over then
// carries those steps and starts at Prepare, which still waits until the
// old server is confirmed off.
func lcOffAlready(agent, job string, plan *vsPlan, binding string, now time.Time) *lcLegacySaved {
	steps := lcSteps(plan)
	for i := range steps {
		switch steps[i].ID {
		case "cutover", "drives", "shutdown":
			steps[i].State, steps[i].Detail = "done", "Done before the application restarted."
		case "prepare":
			steps[i].State = "failed"
		}
	}
	return &lcLegacySaved{
		View:             lcView{Agent: agent, Job: job, Steps: steps, Started: now.UTC(), Finished: now.UTC(), Error: "The application restarted after the old server was shut down."},
		Binding:          binding,
		ShutdownAccepted: true,
		Saved:            now.UTC(),
	}
}

// lcCopiedSince says that the job of a cutover that stopped part way copied
// again after it: someone resumed the job, so that cutover holds nothing any
// more (rules 670 and 671).
func lcCopiedSince(v *lcView, lastStart time.Time, plan *vsPlan) bool {
	if v == nil || v.Running || v.Done || v.Error == "" || v.Finished.IsZero() {
		return false
	}
	if lastStart.After(v.Finished) {
		return true
	}
	if plan == nil || plan.Agent != v.Agent || plan.Job != v.Job {
		return false
	}
	for _, p := range plan.Pairs {
		if p.StartedAt.After(v.Finished) {
			return true
		}
	}
	return false
}
