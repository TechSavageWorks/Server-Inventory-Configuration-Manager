package main

import (
	"errors"
	"fmt"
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
}

// lcOps is what the cutover does; livecut_windows.go implements it and the
// tests replace it.
type lcOps interface {
	// JobCutDone reports whether the job is cut over; failed is the job's
	// message when a cutover ran and rolled back.
	JobCutDone() (done bool, err error)
	// Cutover asks the job to cut over and waits for it to finish.
	Cutover() error
	// DrivesDone reports whether every other drive had its last copy.
	DrivesDone() bool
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
	files := vsFilesSystem(plan)
	first := "Stop the old server's services and copy the system disk a last time"
	if files {
		first = "Stop the old server's services and end its replication"
	}
	steps := []lcStep{{ID: "cutover", Title: first}}
	if drives := vsDriveNames(plan); drives != "" {
		title := "Copy " + drives + " a last time"
		if files {
			title += " and verify shares, ownership, access and auditing"
		}
		steps = append(steps, lcStep{ID: "drives", Title: title})
	}
	if plan != nil && plan.Shutdown {
		steps = append(steps, lcStep{ID: "shutdown", Title: "Shut the old server down"})
	}
	dns := lcStep{ID: "dns", Title: "Point the server's DNS records at its new address"}
	if files {
		steps = append(steps, lcStep{ID: "prepare", Title: "Prepare the old server's Windows to start here (drivers, IP settings, drive letters) and the swap at the restart"})
		if plan.DNS {
			steps = append(steps, dns)
		}
		steps = append(steps, lcStep{ID: "restart", Title: "Restart: Windows Recovery swaps the files in, then the moved server starts"})
		return steps
	}
	steps = append(steps, lcStep{ID: "prepare", Title: "Prepare this computer to start as the old server (drivers, IP settings, drive letters)"})
	if plan != nil && plan.DNS {
		steps = append(steps, dns)
	}
	if plan != nil && plan.Restart {
		steps = append(steps, lcStep{ID: "restart", Title: "Restart this computer into it"})
	}
	return steps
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
	view             *lcView
	source           string
	target           string
	mode             string
	onHistory        func(lcHistoryEvent)
	// carried lists the steps a stopped cutover of the same job finished
	// once the old server was asked to shut down: the next Cut over skips
	// them, because an old server that is off can no longer answer for its
	// own final round (lcCarried).
	carried map[string]bool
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

// lcCarried returns the steps to skip on the next Cut over of a stopped
// cutover. Only once the old server was asked to shut down (the shutdown
// step done or failed) are the earlier steps final: before that, a failed
// drive copy restarts the old server's services, so its final round must run
// again.
func lcCarried(prev *lcView, agent, job string) map[string]bool {
	if prev == nil || prev.Done || prev.Running || prev.Agent != agent || prev.Job != job {
		return nil
	}
	asked := false
	for _, s := range prev.Steps {
		if s.ID == "shutdown" && (s.State == "done" || s.State == "failed") {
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

// lcOffChecks checks in a row, lcOffEvery apart, must find nothing of the
// old server answering before it counts as off; lcOffWait is how long a
// shutdown may take (SQL Server and Exchange can take many minutes).
const (
	lcOffChecks = 3
	lcOffEvery  = 10 * time.Second
	lcOffWait   = 20 * time.Minute
)

// lcWaitOff waits until probe finds nothing of the old server answering on
// lcOffChecks checks in a row. probe returns what still answered ("" for
// nothing); progress gets a line while it waits. It returns what the person
// sees beside the finished step, or an error when the old server still
// answers after wait: then nothing on this computer has changed, so it is
// safe to turn the old server off and choose Cut over again.
func lcWaitOff(probe func() string, progress func(string), wait, every time.Duration, sleep func(time.Duration), now func() time.Time) (string, error) {
	start := now()
	quiet, last := 0, ""
	for {
		if what := probe(); what != "" {
			quiet, last = 0, what
			if progress != nil {
				progress("Waiting for it to turn off. Still answering: " + what + ".")
			}
		} else {
			quiet++
			if quiet >= lcOffChecks {
				secs := int(now().Sub(start).Seconds() + 0.5)
				return fmt.Sprintf("Confirmed off: nothing answered on %d checks in a row (%s after the request)", lcOffChecks, lcDurationText(secs)), nil
			}
			if progress != nil {
				progress(fmt.Sprintf("No answer on %d of %d checks. Making sure it stays off.", quiet, lcOffChecks))
			}
		}
		if now().Sub(start) >= wait {
			return "", fmt.Errorf("the old server still answers (%s) %s after it was asked to shut down. Nothing on this computer was changed. Turn the old server off, then choose Cut over again", last, lcDurationText(int(wait.Seconds())))
		}
		sleep(every)
	}
}

func lcDurationText(secs int) string {
	if secs < 90 {
		return fmt.Sprintf("%d seconds", secs)
	}
	return fmt.Sprintf("%d minutes", (secs+30)/60)
}

func (r *lcRunner) View() *lcView {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return nil
	}
	v := *r.view
	v.Steps = append([]lcStep(nil), r.view.Steps...)
	return &v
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
	if len(carried) != 0 && binding != r.binding {
		return errors.New("the drive, network or shutdown plan changed after the source shutdown step. Restore the original plan and review the cutover before retrying")
	}
	r.binding = binding
	if !carried["askedShutdown"] {
		r.shutdownAccepted = false
	}
	r.source = ""
	r.mode = "vhdx"
	if plan != nil {
		r.source = plan.Source
		if vsFilesSystem(plan) {
			r.mode = "files"
		}
	}
	r.carried = carried
	r.view = &lcView{Agent: agent, Job: job, Running: true, Steps: lcSteps(plan), Started: now}
	return nil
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
	steps := []lcStep{{ID: "prepare", Title: "Prepare this computer to start as the old server from its last copy (drivers, IP settings, drive letters)"}}
	if restart {
		steps = append(steps, lcStep{ID: "restart", Title: "Restart this computer into it"})
	}
	r.view = &lcView{Agent: agent, Job: job, Running: true, Steps: steps, Started: now}
	return nil
}

func (r *lcRunner) set(id, state, detail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			r.view.Steps[i].State, r.view.Steps[i].Detail = state, detail
		}
	}
}

func (r *lcRunner) startStep(id string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			r.view.Steps[i].State = "running"
			r.view.Steps[i].Detail = ""
			r.view.Steps[i].StartedAt = at.UTC()
			r.view.Steps[i].FinishedAt = time.Time{}
			r.view.Steps[i].DurationSeconds = 0
		}
	}
}

func (r *lcRunner) endStep(id, state, detail string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at = at.UTC()
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			s := &r.view.Steps[i]
			s.State, s.Detail, s.FinishedAt = state, detail, at
			if !s.StartedAt.IsZero() && at.After(s.StartedAt) {
				s.DurationSeconds = at.Sub(s.StartedAt).Seconds()
			}
		}
	}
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
	carried := r.carried
	failover := r.mode == "failover"
	r.mu.Unlock()
	finish := func(err error) {
		r.mu.Lock()
		r.view.Running, r.view.Finished = false, now()
		if err != nil {
			r.view.Error = err.Error()
		} else {
			r.view.Done = true
		}
		r.mu.Unlock()
		r.emitHistory(ops, true)
	}
	for _, step := range steps {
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
			}
		}
		if carried[step.ID] && step.ID != "dns" && step.ID != "prepare" {
			r.set(step.ID, "done", "Already done.")
			continue
		}
		switch step.ID {
		case "cutover":
			checkAt := now()
			done, err := ops.JobCutDone()
			if err != nil {
				r.startStep(step.ID, checkAt)
				r.endStep(step.ID, "failed", err.Error(), now())
				finish(err)
				return
			}
			skip, run = done, ops.Cutover
		case "drives":
			skip, run = ops.DrivesDone(), ops.FinalPass
		case "shutdown":
			run = ops.Shutdown
		case "prepare":
			skip, run = ops.Prepared(), ops.Prepare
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
			if started {
				r.endStep(step.ID, "done", "Already done.", now())
			} else {
				r.set(step.ID, "done", "Already done.")
			}
			continue
		}
		start()
		if step.ID == "restart" {
			// Persist all completed cutover phases synchronously before OS
			// restart can terminate the process.
			r.emitHistory(ops, false)
		}
		log(step.Title + ".")
		if err := run(); err != nil {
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
	log("The cutover finished.")
	finish(nil)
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

// lcSaved is a stopped cutover's record kept on disk, so an update or an
// application restart between the shutdown step and Prepare carries on at
// Prepare (PCRODBROCNEW, 2026-12-16: 3.6.6 had to be installed after step 4
// failed with the old server already off, and the steps done were in memory
// only).
type lcSaved struct {
	View             lcView    `json:"view"`
	Binding          string    `json:"binding"`
	ShutdownAccepted bool      `json:"shutdownAccepted"`
	Saved            time.Time `json:"saved"`
}

// lcSavedMaxAge is how long a saved stopped cutover is offered again.
const lcSavedMaxAge = 12 * time.Hour

// Saved returns what to keep on disk: a stopped cutover whose earlier steps
// may be carried; nil when there is nothing to keep.
func (r *lcRunner) Saved(now time.Time) *lcSaved {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || r.view.Running || r.view.Done || r.mode == "failover" {
		return nil
	}
	v := *r.view
	v.Steps = append([]lcStep(nil), r.view.Steps...)
	return &lcSaved{View: v, Binding: r.binding, ShutdownAccepted: r.shutdownAccepted, Saved: now.UTC()}
}

// Restore puts back a saved stopped cutover when this run has none yet.
func (r *lcRunner) Restore(s *lcSaved, now time.Time) bool {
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
	return true
}

// lcOffAlready is the record of a cutover whose steps up to the shutdown
// finished in an earlier run that kept no record: the old server answers
// nothing and every drive's final copy is recent. The next Cut over then
// carries those steps and starts at Prepare, which still waits until the
// old server is confirmed off.
func lcOffAlready(agent, job string, plan *vsPlan, binding string, now time.Time) *lcSaved {
	steps := lcSteps(plan)
	for i := range steps {
		switch steps[i].ID {
		case "cutover", "drives", "shutdown":
			steps[i].State, steps[i].Detail = "done", "Done before the application restarted."
		case "prepare":
			steps[i].State = "failed"
		}
	}
	return &lcSaved{
		View:             lcView{Agent: agent, Job: job, Steps: steps, Started: now.UTC(), Finished: now.UTC(), Error: "The application restarted after the old server was shut down."},
		Binding:          binding,
		ShutdownAccepted: true,
		Saved:            now.UTC(),
	}
}
