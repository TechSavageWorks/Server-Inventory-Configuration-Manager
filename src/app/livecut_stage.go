package main

import (
	"fmt"
	"strings"
	"time"
)

// Live, structured progress of every live cutover step (rule 303,
// 2026-12-16, James: "right now just saying Running means nothing"). Each
// step lists its sub-stages (lcStep.Stages, a mini stepper on the page) and
// carries the one that runs now (lcStep.Stage): what it does, done of total
// in a unit when known, the rate, the time left and when it began, plus what
// it waits on in plain words. Warnings that do not stop the cutover are
// counted on the step (lcStep.Warnings) with the first lcWarnMax listed.

// lcStage is the sub-stage a running step is in.
type lcStage struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	// Done of Total in Unit (files, folders, items, bytes, services,
	// drives, attempts, checks); Total 0 is unknown (the page then draws
	// an animated bar with the live count).
	Done       int64     `json:"done,omitempty"`
	Total      int64     `json:"total,omitempty"`
	Unit       string    `json:"unit,omitempty"`
	RatePerSec float64   `json:"ratePerSec,omitempty"`
	EtaSec     int64     `json:"etaSec,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitempty"`
	// Items are the parts the sub-stage works through one by one (the
	// old server's services as its agent stops them), each with its state.
	Items []lcStageItem `json:"items,omitempty"`
	// Ran only notes that this sub-stage ran: it ended between two
	// readings, so it was never seen running.
	Ran bool `json:"-"`
}

// lcStageItem is one sub-stage of a step: pending, running, done, skipped
// or failed.
type lcStageItem struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	State string `json:"state"`
}

// lcWarnings counts what a step noticed that does not stop it; Items holds
// the first lcWarnMax, Link names where the rest are (the job's log).
type lcWarnings struct {
	Count int      `json:"count"`
	Items []string `json:"items,omitempty"`
	Link  string   `json:"link,omitempty"`
	// Files are all files the warnings name only a few of (rule 742).
	Files []string `json:"files,omitempty"`
}

// warnFiles keeps every file that step id leaves behind, data drives first.
func (r *lcRunner) warnFiles(id string, files []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || len(files) == 0 {
		return
	}
	for i := range r.view.Steps {
		if s := &r.view.Steps[i]; s.ID == id && s.Warnings != nil {
			s.Warnings.Files = lcLeftFiles(s.Warnings.Files, files)
			r.saveLocked()
		}
	}
}

const (
	lcWarnMax = 50
	// lcStageEvery: counts reach the page (and the record on disk) at most
	// this often; a new sub-stage is shown at once.
	lcStageEvery = 2 * time.Second
)

// lcStageLabels names every sub-stage in plain words.
var lcStageLabels = map[string]string{
	// Stop the old server's services.
	"preflight":    "Check the old server's drives can be read",
	"swap":         "Check the Windows swap",
	"roles":        "Check the server's roles",
	"network":      "Check the network settings",
	"catch-up":     "Send what is missing first",
	"perms-first":  "Compare permissions first",
	"verify-first": "Compare every file first",
	"request":      "Ask the old server to stop",
	"services":     "Stop services",
	"round":        "Send the last changes",
	"end":          "End replication",
	// Final copy.
	"keep":        "Check earlier copies",
	"snapshot":    "Take snapshots",
	"reading":     "Read changes",
	"copying":     "Copy changes",
	"verifying":   "Check the copy",
	"recopy":      "Copy again",
	"permissions": "Check permissions",
	"shares":      "Check shares",
	// Shut down.
	"last-look":   "Copy the last changes",
	"request-off": "Ask it to shut down",
	"wait-off":    "Wait until it is off",
	// Prepare.
	"guard":        "Confirm the old server is off",
	"check":        "Check the copy",
	"download":     "Download drivers",
	"drivers":      "Copy this computer's drivers",
	"mount":        "Open the copy",
	"guestdrivers": "Add platform drivers",
	"adddrivers":   "Add drivers",
	"bootdrivers":  "Drive letters and boot drivers",
	"stage":        "IP settings and start-up fix-up",
	"recovery":     "Build the swap image",
	"boot":         "Add the boot entry",
	// DNS and restart.
	"dns":     "Change the DNS records",
	"restart": "Restart into the moved server",
}

// lcStageWaits is what a step that has not reported anything yet waits on.
var lcStageWaits = map[string]string{
	"preflight":    "Reading the old server's drives and shares.",
	"swap":         "Checking that Windows here can swap the old server in at the restart.",
	"roles":        "Checking the old server's roles before any service stops.",
	"network":      "Reading the network settings of both servers.",
	"request":      "Asking the old server's agent to stop the job's services.",
	"services":     "Waiting for the old server's agent to stop the services.",
	"round":        "Waiting for the old server's final round.",
	"end":          "Waiting for the old server's agent to end its replication.",
	"keep":         "Checking whether an earlier final copy still counts.",
	"snapshot":     "Taking a snapshot of each drive on the old server.",
	"reading":      "Reading what changed on the old server's drives.",
	"copying":      "Copying what changed.",
	"verifying":    "Checking the copied files against the old server.",
	"permissions":  "Comparing ownership, access and auditing with the old server.",
	"shares":       "Comparing the old server's shares with the copy.",
	"last-look":    "Reading what changed on the old server since its last copy.",
	"request-off":  "Asking the old server to shut down.",
	"wait-off":     "Waiting until nothing of the old server answers.",
	"guard":        "Making sure the old server is off.",
	"check":        "Checking the copy of the old server's Windows.",
	"drivers":      "Copying this computer's drivers.",
	"bootdrivers":  "Writing drive letters and boot drivers into the copy.",
	"stage":        "Writing IP settings and the start-up fix-up into the copy.",
	"recovery":     "Building the swap image from Windows Recovery.",
	"boot":         "Adding the one-time boot entry.",
	"dns":          "Changing the old server's DNS records to this server's address.",
	"restart":      "Asking Windows to restart into the moved server.",
	"verify-first": "Comparing every file while the old server still runs.",
	"catch-up":     "Sending what changed while the old server still runs.",
	"perms-first":  "Comparing every owner and permission while the old server still runs. Nothing is stopped yet.",
}

// lcStageLabel is a sub-stage's label; an unknown name is shown as given.
func lcStageLabel(name string) string {
	if l := lcStageLabels[name]; l != "" {
		return l
	}
	return name
}

// lcStageWait is what a sub-stage waits on before it reports anything.
func lcStageWait(name string) string {
	if w := lcStageWaits[name]; w != "" {
		return w
	}
	return lcStageLabel(name) + "."
}

func lcItems(names ...string) []lcStageItem {
	out := make([]lcStageItem, 0, len(names))
	for _, n := range names {
		out = append(out, lcStageItem{Name: n, Label: lcStageLabel(n), State: "pending"})
	}
	return out
}

// lcStageDefs lists a step's sub-stages for the plan. A sub-stage that
// turns out to be needed (Verify everything first, the check of an
// earlier copy, the old server's off check at Prepare) is added when it
// starts.
func lcStageDefs(id string, plan *vsPlan) []lcStageItem {
	files := vsFilesSystem(plan)
	nics := plan != nil && len(plan.Network) > 0
	switch id {
	case "cutover":
		names := []string{}
		if files {
			names = append(names, "preflight", "swap")
		}
		names = append(names, "roles")
		if nics {
			names = append(names, "network")
		}
		names = append(names, "request", "services")
		if files {
			names = append(names, "end")
		} else {
			names = append(names, "round")
		}
		return lcItems(names...)
	case "drives":
		names := []string{"snapshot", "reading", "copying", "verifying"}
		if files {
			names = append(names, "permissions", "shares")
		}
		return lcItems(names...)
	case "shutdown":
		names := []string{"roles"}
		if files {
			names = append(names, "swap")
		}
		if vsDriveNames(plan) != "" {
			names = append(names, "last-look") // rule 725
		}
		return lcItems(append(names, "request-off", "wait-off")...)
	case "prepare":
		if files {
			return lcItems("check", "drivers", "guestdrivers", "adddrivers", "bootdrivers", "stage", "recovery", "boot")
		}
		return lcItems("check", "drivers", "mount", "guestdrivers", "adddrivers", "bootdrivers", "stage", "boot")
	case "dns":
		return lcItems("dns")
	case "restart":
		return lcItems("restart")
	}
	return nil
}

// lcApplyStage moves a step to sub-stage st: every earlier sub-stage that
// ran is done, one that never ran is skipped, an unknown sub-stage is added
// after the last one that ran. It reports whether the sub-stage changed.
func lcApplyStage(s *lcStep, st lcStage, now time.Time) bool {
	if st.Ran {
		for i := range s.Stages {
			if it := &s.Stages[i]; it.Name == st.Name && it.State != "done" && it.State != "running" {
				it.State = "done"
				return true
			}
		}
		return false
	}
	if st.Label == "" {
		st.Label = lcStageLabel(st.Name)
	}
	if st.Detail == "" {
		st.Detail = lcStageWait(st.Name)
	}
	changed := s.Stage == nil || s.Stage.Name != st.Name
	if !changed && st.StartedAt.IsZero() {
		st.StartedAt = s.Stage.StartedAt
	}
	if st.StartedAt.IsZero() {
		st.StartedAt = now.UTC()
	}
	at := -1
	for i := range s.Stages {
		if s.Stages[i].Name == st.Name {
			at = i
			break
		}
	}
	if at < 0 {
		last := -1
		for i := range s.Stages {
			if s.Stages[i].State != "pending" {
				last = i
			}
		}
		at = last + 1
		item := lcStageItem{Name: st.Name, Label: st.Label, State: "pending"}
		s.Stages = append(s.Stages, lcStageItem{})
		copy(s.Stages[at+1:], s.Stages[at:])
		s.Stages[at] = item
	}
	for i := range s.Stages {
		switch {
		case i < at && s.Stages[i].State == "running":
			s.Stages[i].State = "done"
		case i < at && s.Stages[i].State == "pending":
			s.Stages[i].State = "skipped"
		case i > at && s.Stages[i].State == "running":
			// A sub-stage that runs again (a second copy after a
			// check) leaves the later ones waiting.
			s.Stages[i].State = "pending"
		}
	}
	s.Stages[at].State = "running"
	if s.Stages[at].Label == "" {
		s.Stages[at].Label = st.Label
	}
	cp := st
	s.Stage = &cp
	return changed
}

// lcFinishStages closes a step's sub-stages: state done makes the running
// one done and leaves the rest as they ran; failed marks the running one.
func lcFinishStages(s *lcStep, state string) {
	for i := range s.Stages {
		if s.Stages[i].State != "running" {
			continue
		}
		switch state {
		case "done", "skipped":
			s.Stages[i].State = "done"
		case "failed", cfStateNeedsYou:
			s.Stages[i].State = state
		}
	}
	if state == "done" || state == "skipped" {
		for i := range s.Stages {
			if s.Stages[i].State == "pending" {
				s.Stages[i].State = "skipped"
			}
		}
		s.Stage = nil
	}
}

// lcResetStages starts a step's sub-stages again at the first one, which
// says what it waits on until the step reports.
func lcResetStages(s *lcStep, now time.Time) {
	for i := range s.Stages {
		s.Stages[i].State = "pending"
	}
	s.Stage = nil
	s.Warnings = nil
	if len(s.Stages) > 0 {
		first := s.Stages[0].Name
		lcApplyStage(s, lcStage{Name: first, Detail: lcStageWait(first)}, now)
	}
}

// lcAddWarning counts one warning on a step, keeping the first lcWarnMax.
func lcAddWarning(s *lcStep, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if s.Warnings == nil {
		s.Warnings = &lcWarnings{Link: "log"}
	}
	s.Warnings.Count++
	if len(s.Warnings.Items) < lcWarnMax {
		s.Warnings.Items = append(s.Warnings.Items, text)
	}
}

// lcStager is an optional part of lcOps: a running step reports its
// sub-stage and the warnings that do not stop it.
type lcStager interface {
	SetStage(func(lcStage))
	SetWarn(func(string))
}

// setStage records a running step's sub-stage. The page reads the record in
// memory; it is written to disk when the sub-stage changes and otherwise at
// most every lcStageEvery.
func (r *lcRunner) setStage(id string, st lcStage, now time.Time) {
	said := ""
	defer func() { r.say(said) }()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	for i := range r.view.Steps {
		s := &r.view.Steps[i]
		if s.ID != id || s.State != "running" {
			continue
		}
		if !st.Ran && s.Stage != nil && s.Stage.Name != st.Name {
			said = lcStageTook(s, now)
		}
		if lcApplyStage(s, st, now) || now.Sub(r.stageSaved) >= lcStageEvery || now.Before(r.stageSaved) {
			r.stageSaved = now
			r.saveLocked()
		}
	}
}

// say writes a line to the running cutover's log. Never call it with r.mu
// held.
func (r *lcRunner) say(line string) {
	r.mu.Lock()
	log := r.log
	r.mu.Unlock()
	if line != "" && log != nil {
		log(line)
	}
}

// lcStageTook is the log line of a sub-stage that ends now, so that the log
// shows where a cutover's time goes (rule 394). The drives step moves between
// its sub-stages with every drive and has its own lines.
func lcStageTook(s *lcStep, now time.Time) string {
	if s.Stage == nil || s.Stage.StartedAt.IsZero() || s.ID == "drives" {
		return ""
	}
	took := now.Sub(s.Stage.StartedAt)
	if took < 0 {
		took = 0
	}
	return fmt.Sprintf("%s took %.1f s.", vmNonEmpty(s.Stage.Label, s.Stage.Name), took.Seconds())
}

// lcPartTimes logs what each part of a request took: call the function it returns
// when a part ends (rule 394).
func lcPartTimes(log func(string), what string, now func() time.Time) func(part string) {
	last := now()
	return func(part string) {
		at := now()
		log(fmt.Sprintf("%s: %s took %.1f s.", what, part, at.Sub(last).Seconds()))
		last = at
	}
}

// warn counts a warning on a step.
func (r *lcRunner) warn(id, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			lcAddWarning(&r.view.Steps[i], text)
		}
	}
}

// lcReuser is an optional part of lcOps: a step reports the checks made
// ahead of the cutover it reused or made again (rule 306).
type lcReuser interface {
	SetReuse(func(ahReuse))
}

// reuse records one reuse decision on a step; the same check decided again
// replaces its line.
func (r *lcRunner) reuse(id string, x ahReuse) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	for i := range r.view.Steps {
		s := &r.view.Steps[i]
		if s.ID != id {
			continue
		}
		lcAddReuse(s, x)
		r.saveLocked()
	}
}

// lcAddReuse adds or replaces a step's line for x.Check.
func lcAddReuse(s *lcStep, x ahReuse) {
	for i := range s.Reused {
		if s.Reused[i].Check == x.Check {
			s.Reused[i] = x
			return
		}
	}
	s.Reused = append(s.Reused, x)
}

// lcCopyStageView deep-copies a step's progress for View.
func lcCopyStageView(s *lcStep) {
	s.Stages = append([]lcStageItem(nil), s.Stages...)
	s.Reused = append([]ahReuse(nil), s.Reused...)
	if s.Stage != nil {
		st := *s.Stage
		st.Items = append([]lcStageItem(nil), st.Items...)
		s.Stage = &st
	}
	if s.Warnings != nil {
		w := *s.Warnings
		w.Items = append([]string(nil), w.Items...)
		s.Warnings = &w
	}
}

// lcDrivePhaseOrder ranks a drive's final-copy phase; the step shows the
// earliest phase of a drive that has not finished.
var lcDrivePhaseOrder = map[string]int{"waiting": 0, "snapshot": 1, "reading": 2, "copying": 3, "running": 3, "verifying": 4}

// lcDrivesStage is the drives step's sub-stage from its drive cards: the
// earliest phase still running, how many drives finished, bytes (or files)
// done of total over the drives in that phase, their combined rate and the
// longest time left.
func lcDrivesStage(drives []lcDrive) (lcStage, bool) {
	if len(drives) == 0 {
		return lcStage{}, false
	}
	phase, rank, finished := "", 99, 0
	var silent time.Time // since when the old server does not answer (rule 709)
	for _, d := range drives {
		if d.State == "done" || d.State == "failed" || d.Kept {
			finished++
			continue
		}
		if !d.NoAnswer.IsZero() && (silent.IsZero() || d.NoAnswer.Before(silent)) {
			silent = d.NoAnswer
		}
		if r, ok := lcDrivePhaseOrder[d.State]; ok && r < rank {
			phase, rank = d.State, r
		}
	}
	if phase == "" {
		return lcStage{}, false
	}
	if phase == "waiting" || phase == "running" {
		phase = "copying"
	}
	st := lcStage{Name: phase}
	var letters []string
	var bytesDone, bytesTotal, filesDone, filesTotal int64
	var rate float64
	var eta int64
	var started time.Time
	walk := false
	for _, d := range drives {
		if d.State == "done" || d.State == "failed" || d.Kept || lcDrivePhaseOrder[d.State] != rank {
			continue
		}
		letters = append(letters, d.Letter+":")
		bytesDone += d.BytesDone
		bytesTotal += d.BytesTotal
		if phase == "verifying" {
			filesDone += d.Verified
			filesTotal += d.FilesCopied
		} else {
			filesDone += d.FilesCopied
			filesTotal += d.FilesChanged
		}
		rate += float64(d.RateBps)
		if d.EtaSec > eta {
			eta = d.EtaSec
		}
		if d.Method == "walk" {
			walk = true
		}
		if !d.StartedAt.IsZero() && (started.IsZero() || d.StartedAt.Before(started)) {
			started = d.StartedAt
		}
	}
	st.StartedAt = started
	st.EtaSec = eta
	switch {
	case phase == "copying" && bytesTotal > 0:
		st.Done, st.Total, st.Unit, st.RatePerSec = bytesDone, bytesTotal, "bytes", rate
	case filesTotal > 0:
		st.Done, st.Total, st.Unit = filesDone, filesTotal, "files"
	case bytesDone > 0:
		st.Done, st.Unit, st.RatePerSec = bytesDone, "bytes", rate
	}
	what := strings.Join(letters, ", ")
	switch phase {
	case "snapshot":
		st.Detail = "Taking a snapshot of " + what + " on the old server."
	case "reading":
		st.Detail = "Reading what changed on " + what + " since the last pass."
		if walk {
			st.Detail = "Comparing every file of " + what + " (no usable change journal)."
		}
	case "copying":
		st.Detail = "Copying " + what + "."
		if walk {
			st.Detail = "Comparing every file of " + what + " and copying what differs."
		}
	case "verifying":
		st.Detail = "Checking the copied files of " + what + " against the old server."
	}
	if !silent.IsZero() {
		st.EtaSec, st.RatePerSec = 0, 0
		st.Detail = "The old server has not answered since " + uiClock(silent) + ". The copy waits for it and carries on when it answers. If it stays away, the cutover stops by itself and offers Retry and Roll back."
	}
	st.Detail += fmt.Sprintf(" %d of %d drives finished.", finished, len(drives))
	return st, true
}

// lcMeterStage is a permission check's sub-stage from its meter (rule
// 300): items or folders checked of the drive's count when it is known,
// the rate and the time left.
func lcMeterStage(m *vsCheckMeter, now time.Time) lcStage {
	st := lcStage{Name: "permissions"}
	if m == nil {
		return st
	}
	st.Detail = vsMeterLine(m.Letter, m.Detail(now)) + "."
	st.StartedAt = m.start
	st.Done, st.Unit = m.items, m.Unit()
	total := m.TotalItems
	if m.FoldersOnly() {
		total = m.TotalFolders
	}
	elapsed := now.Sub(m.start).Seconds()
	if m.everStarted && elapsed >= 1 {
		st.RatePerSec = float64(m.items) / elapsed
	}
	if total > m.items {
		st.Total = total
		if st.RatePerSec > 0 {
			st.EtaSec = int64(float64(total-m.items) / st.RatePerSec)
		}
	}
	return st
}

// lcOffStage is the shutdown's wait until nothing of the old server
// answers: quiet checks in a row of lcOffChecks, how many checks so far,
// what still answered last and how much of the limit is left.
func lcOffStage(name string, checks, quiet int, last string, started time.Time, limit, every time.Duration, now time.Time) lcStage {
	st := lcStage{Name: name, Done: int64(quiet), Total: lcOffChecks, Unit: "quiet checks", StartedAt: started}
	left := limit - now.Sub(started)
	if left < 0 {
		left = 0
	}
	limitText := fmt.Sprintf("up to %s left of the %s limit", vsSpanText(left), vsSpanText(limit))
	if quiet > 0 {
		st.EtaSec = int64((time.Duration(lcOffChecks-quiet) * every).Seconds())
		st.Detail = fmt.Sprintf("No answer on %d of %d checks in a row (%d checks so far); %s.", quiet, lcOffChecks, checks, limitText)
		return st
	}
	if last == "" {
		st.Detail = fmt.Sprintf("Checking whether anything of it still answers (%d checks so far); %s.", checks, limitText)
		return st
	}
	st.Detail = fmt.Sprintf("Still answering: %s (%d checks so far); %s.", last, checks, limitText)
	return st
}

// lcServicesStage is the old server's service stop as its agent reports it
// (replSvcProgress): services stopped of the list, the one it stops now.
func lcServicesStage(p *replSvcProgress) (lcStage, bool) {
	if p == nil || p.Total == 0 {
		return lcStage{}, false
	}
	st := lcStage{Name: "services", Done: int64(p.Done), Total: int64(p.Total), Unit: "services", StartedAt: p.StartedAt}
	switch {
	case p.Current != "" && p.Done < p.Total:
		st.Detail = fmt.Sprintf("Stopping %s on the old server (%d of %d stopped).", p.Current, p.Done, p.Total)
	case p.Done >= p.Total:
		st.Detail = fmt.Sprintf("All %d services stopped on the old server.", p.Total)
	default:
		st.Detail = fmt.Sprintf("%d of %d services stopped on the old server.", p.Done, p.Total)
	}
	if p.Failed != "" {
		st.Detail += " " + p.Failed + " did not stop."
	}
	for _, it := range p.Items {
		state := map[string]string{"waiting": "pending", "stopping": "running", "stopped": "done", "failed": "failed", "skipped": "failed"}[it.State]
		if state == "" {
			state = "pending"
		}
		st.Items = append(st.Items, lcStageItem{Name: it.Name, Label: vmNonEmpty(it.Display, it.Name), State: state})
	}
	if p.Done > 0 && !p.StartedAt.IsZero() && !p.UpdatedAt.IsZero() && p.UpdatedAt.After(p.StartedAt) {
		per := p.UpdatedAt.Sub(p.StartedAt).Seconds() / float64(p.Done)
		st.RatePerSec = 1 / per
		if p.Done < p.Total {
			st.EtaSec = int64(per * float64(p.Total-p.Done))
		}
	}
	return st, true
}

// lcRoundStage is a disk job's final round as its agent reports it: bytes
// of the round done of total over the disks, the rate measured between two
// reads and the time left.
func lcRoundStage(j replJobView, prevDone int64, prevAt, now time.Time) lcStage {
	st := lcStage{Name: "round", Unit: "bytes", StartedAt: j.Status.LastStart}
	for _, d := range j.Status.Disks {
		st.Done += d.WorkDone
		st.Total += d.WorkTotal
	}
	if st.Total <= 0 {
		st.Total = 0
	}
	if !prevAt.IsZero() && now.After(prevAt) && st.Done > prevDone {
		st.RatePerSec = float64(st.Done-prevDone) / now.Sub(prevAt).Seconds()
	} else if !j.Status.LastStart.IsZero() && now.After(j.Status.LastStart) && st.Done > 0 {
		st.RatePerSec = float64(st.Done) / now.Sub(j.Status.LastStart).Seconds()
	}
	if st.Total > st.Done && st.RatePerSec > 0 {
		st.EtaSec = int64(float64(st.Total-st.Done) / st.RatePerSec)
	}
	st.Detail = "The old server sends its system disk's last changes."
	if j.Status.CutoverAttempt > 1 {
		st.Detail += fmt.Sprintf(" Attempt %d of %d.", j.Status.CutoverAttempt, replCutoverAttempts)
	}
	if !j.Status.LastProgress.IsZero() && now.Sub(j.Status.LastProgress) > time.Minute {
		st.Detail += " Nothing moved for " + vsSpanText(now.Sub(j.Status.LastProgress)) + "."
	}
	return st
}

// lcPrepareStage is Prepare's sub-stage from the preparation script's
// stage marks (Write-Stage in Switch-ToCopy.ps1) and its last line.
func lcPrepareStage(stage, last string) lcStage {
	if stage == "" {
		stage = "check"
	}
	st := lcStage{Name: stage, Detail: strings.TrimSpace(last)}
	if st.Detail == "" {
		st.Detail = lcStageWait(stage)
	}
	return st
}

// lcStageMark is the line the preparation script writes when it starts a
// sub-stage; bhLine keeps it out of the log and records the stage.
const lcStageMark = "@@stage "

// lcStageOfLine returns the stage a script line marks, or "".
func lcStageOfLine(line string) string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, lcStageMark) {
		return ""
	}
	name := strings.TrimSpace(strings.TrimPrefix(line, lcStageMark))
	if name == "" || strings.ContainsAny(name, " \t") {
		return ""
	}
	return name
}

const (
	// lcRoundWaitMax is how long a cutover lets a running round finish
	// before it is cut short; lcRoundIdleMax is how long that round may
	// send nothing meanwhile.
	lcRoundWaitMax = 10 * time.Minute
	lcRoundIdleMax = time.Minute
)

// lcRoundWait says whether a cutover still waits for the old server's
// running round, and for how much longer at most.
func lcRoundWait(j replJobView, waited time.Duration) (time.Duration, bool) {
	if j.Status.State != replStateSyncing || waited >= lcRoundWaitMax || time.Duration(j.IdleSeconds)*time.Second >= lcRoundIdleMax {
		return 0, false
	}
	return lcRoundWaitMax - waited, true
}
