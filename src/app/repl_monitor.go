package main

// Failover monitoring for replication jobs (AGENTS.md rule 218). The console
// that pairs an agent checks the old server on a heartbeat. When a number
// of beats in a row go unanswered it alerts, and, as the job's setting
// says, offers a confirmed failover. An answered witness does not prove
// the original stopped accepting writes. This file holds the settings, the
// saved state and the decision, so they are tested on any platform;
// repl_monitor_windows.go reads the network and runs the failover.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	rmModeOff      = "off"      // not watched
	rmModeAlert    = "alert"    // alert only
	rmModeOneClick = "oneclick" // alert and offer Fail over now
	rmModeAuto     = "auto"     // retained preference, requires operator confirmation

	rmDefaultBeat   = 30 // seconds between beats
	rmMinBeat       = 10
	rmMaxBeat       = 600
	rmDefaultMissed = 10 // beats in a row before the server counts as down
	rmMinMissed     = 2
	rmMaxMissed     = 120

	// States of a watched job, as the page shows them.
	rmWatching   = "watching"   // the server answers
	rmMissed     = "missed"     // some beats missed, not yet down
	rmAgentOnly  = "agentonly"  // the server answers, only the agent does not
	rmCutOff     = "cutoff"     // this computer reaches nothing else either
	rmDown       = "down"       // missed beats reached the limit
	rmFailing    = "failing"    // failover runs now
	rmFailedOver = "failedover" // the copy runs as the server now
	rmFailFailed = "failfailed" // failover stopped with an error
	rmBack       = "back"       // the old server answered after failover
	rmNotWatched = "off"        // monitoring is off or cannot run for this job

	// Kinds of failover, from where the copies are.
	rmKindHyperV = "hyperv" // a VM is made from the copies on this Hyper-V host
	rmKindHere   = "here"   // this computer starts from the copy (live target)
)

// rmSettings is one job's monitoring setting. It holds no secret.
type rmSettings struct {
	// The generation this console most recently acknowledged. A different
	// generation must be reviewed before local checks can resume.
	ReviewedOwner string `json:"reviewedOwner,omitempty"`
	Agent         string `json:"agent"`
	Job           string `json:"job"`
	Mode          string `json:"mode"`
	Beat          int    `json:"beatSeconds"`
	Missed        int    `json:"missed"`
	// Witness is a computer that should always answer (a domain controller,
	// a switch). A missed beat counts only while it, or another paired
	// server, still answers, so a network problem on this computer is never
	// taken for the server going down.
	Witness string `json:"witness,omitempty"`
	// What a Hyper-V failover makes: empty values come from the copy's
	// recorded source machine.
	VMName  string `json:"vmName,omitempty"`
	Switch  string `json:"switch,omitempty"`
	VLAN    int    `json:"vlan,omitempty"`
	Cluster bool   `json:"cluster,omitempty"`
	// NoStart leaves the new VM off (stored as the inverse so the default
	// starts it).
	NoStart bool `json:"noStart,omitempty"`
	// Restart restarts this computer into the copy after a live target
	// failover (otherwise it is prepared and waits for a restart).
	Restart bool      `json:"restart,omitempty"`
	Updated time.Time `json:"updated,omitempty"`
}

// rmStatus is what the monitor knows about one job now.
type rmStatus struct {
	Decision    string    `json:"decision,omitempty"`
	ReviewRoles bool      `json:"reviewRoles,omitempty"`
	Agent       string    `json:"agent"`
	Job         string    `json:"job"`
	State       string    `json:"state"`
	Missed      int       `json:"missed"`
	LastBeat    time.Time `json:"lastBeat,omitempty"`
	LastCheck   time.Time `json:"lastCheck,omitempty"`
	DownSince   time.Time `json:"downSince,omitempty"`
	Detail      string    `json:"detail,omitempty"`
	FailedAt    time.Time `json:"failedAt,omitempty"`
	FailedTo    string    `json:"failedTo,omitempty"`
	FailedPoint time.Time `json:"failedPoint,omitempty"`
	Auto        bool      `json:"auto,omitempty"`
	Error       string    `json:"error,omitempty"`
	BackAt      time.Time `json:"backAt,omitempty"`
	Paused      bool      `json:"paused,omitempty"`
	Step        string    `json:"step,omitempty"`
}

// rmView is one job's monitor for the page.
type rmView struct {
	Confirmation string            `json:"confirmation,omitempty"`
	Background   *rmBackgroundView `json:"background,omitempty"`
	Settings     rmSettings        `json:"settings"`
	Status       rmStatus          `json:"status"`
	Kind         string            `json:"kind,omitempty"`
	KindWhy      string            `json:"kindWhy,omitempty"`
	// Ready is false (with Why) while failover cannot run for this job.
	Ready bool   `json:"ready"`
	Why   string `json:"why,omitempty"`
	// CanFailNow is true while Fail over now may run.
	CanFailNow bool      `json:"canFailNow"`
	FailNowWhy string    `json:"failNowWhy,omitempty"`
	NextBeat   time.Time `json:"nextBeat,omitempty"`
	Summary    string    `json:"summary"`
	Short      string    `json:"short"`
}

// rmBeat is what one heartbeat found.
type rmBeat struct {
	// Answered: the agent answered its hello.
	Answered bool
	// HostUp: something answered on the server's address (a refused
	// connection counts), so the server runs and only the agent is out.
	HostUp bool
	// Sending: the server is sending data to this computer's receiver now.
	Sending bool
	// Checked: a second check exists (a witness or another paired server).
	Checked bool
	// Reached: that second check answered.
	Reached bool
	Err     string
	// NotStarted: the failover prepared this computer, which still runs its
	// own Windows, so the old server is the only one of the two.
	NotStarted bool
}

// rmAction is what the monitor does after a beat.
type rmAction string

const (
	rmDoNothing rmAction = ""
	rmDoAlert   rmAction = "alert" // the server is down
	rmDoBack    rmAction = "back"  // the old server answered after a failover
	// rmDoEarly: it answered before this computer started in its place.
	rmDoEarly rmAction = "early"
)

var rmWitnessPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.\-]{0,252})(:[0-9]{1,5})?$`)

// rmDefaults is the setting of a job nobody set: watch and offer
// one-click failover, never fail over by itself.
func rmDefaults(agent, job string) rmSettings {
	return rmSettings{Agent: agent, Job: job, Mode: rmModeOneClick, Beat: rmDefaultBeat, Missed: rmDefaultMissed}
}

// rmCheckSettings checks and tidies a setting from the page.
func rmCheckSettings(s rmSettings) (rmSettings, error) {
	s.Agent, s.Job = strings.TrimSpace(s.Agent), strings.TrimSpace(s.Job)
	if s.Agent == "" || s.Job == "" {
		return s, errors.New("choose the job to watch")
	}
	switch s.Mode {
	case rmModeOff, rmModeAlert, rmModeOneClick, rmModeAuto:
	case "":
		s.Mode = rmModeOneClick
	default:
		return s, errors.New("choose how to watch the server")
	}
	if s.Beat == 0 {
		s.Beat = rmDefaultBeat
	}
	if s.Beat < rmMinBeat || s.Beat > rmMaxBeat {
		return s, fmt.Errorf("check the server every %d to %d seconds", rmMinBeat, rmMaxBeat)
	}
	if s.Missed == 0 {
		s.Missed = rmDefaultMissed
	}
	if s.Missed < rmMinMissed || s.Missed > rmMaxMissed {
		return s, fmt.Errorf("count the server as down after %d to %d missed checks", rmMinMissed, rmMaxMissed)
	}
	s.Witness = strings.TrimSpace(s.Witness)
	if s.Witness != "" {
		if !rmWitnessPattern.MatchString(s.Witness) || strings.Contains(s.Witness, "..") {
			return s, errors.New("type the second check as a computer name or address, with an optional :port")
		}
		if i := strings.LastIndex(s.Witness, ":"); i > 0 {
			if port, err := strconv.Atoi(s.Witness[i+1:]); err != nil || port < 1 || port > 65535 {
				return s, errors.New("the second check's port must be 1 to 65535")
			}
		}
	}
	s.VMName = strings.TrimSpace(s.VMName)
	if s.VMName != "" && !replVMNamePattern.MatchString(s.VMName) {
		return s, errors.New("type a VM name of letters, digits, spaces, dots, dashes, underscores or brackets")
	}
	s.Switch = strings.TrimSpace(s.Switch)
	if s.VLAN < 0 || s.VLAN > 4094 {
		return s, errors.New("the VLAN must be 0 to 4094")
	}
	return s, nil
}

// rmDownAfter is how long missed beats take to count as down.
func rmDownAfter(s rmSettings) time.Duration {
	return time.Duration(s.Beat*s.Missed) * time.Second
}

// rmJobReady says whether a job's copies can be failed over to: the first
// copy finished, and the job is not cut over or cutting over.
func rmJobReady(job replJobView) string {
	if !job.FailedOverAt.IsZero() {
		return "This copy already took over. Check the current roles before proceeding."
	}
	switch job.Status.State {
	case replStateCutDone:
		return "The job is cut over; nothing is watched after a cutover."
	case replStateCutover:
		return "The job is cutting over now."
	}
	// A job that copies every drive as files sends no disk copy: its drives
	// answer in rmFilesPoint.
	if !job.Spec.FilesOnly && job.Status.InitialCopyAt.IsZero() && job.Status.RecoveryPoint.IsZero() {
		return "The first copy has not finished yet, so there is nothing to fail over to."
	}
	return ""
}

// rmFilesPoint says from when this computer can start as the old server of a
// job that copies every drive as files, or why it can't (rule 697). The
// drives were copied one after another, so the oldest finished copy counts.
func rmFilesPoint(job replJobView, plan *vsPlan) (time.Time, string) {
	var at time.Time
	if plan == nil || plan.Job != job.Spec.ID {
		return at, "This computer has no drives of this job, so it can't start as the old server."
	}
	// JobUnavailable is no reason: a dead server's job can't be asked.
	if plan.Native != nil {
		return at, nativeHeld
	}
	if p := vsSystemPair(plan); !vsFilesSystem(plan) || p == nil || strings.TrimSpace(p.Dest) == "" {
		return at, "The old server's Windows drive is not copied by this job, so there is nothing to start. Its files are on this computer's drives: share the folders again from here, or add the Windows drive to the job when the old server answers again."
	}
	var missing []string
	for _, p := range plan.Pairs {
		if strings.TrimSpace(p.Dest) == "" {
			continue
		}
		if p.LastOK.IsZero() {
			missing = append(missing, strings.ToUpper(p.Letter)+":")
		} else if at.IsZero() || p.LastOK.Before(at) {
			at = p.LastOK
		}
	}
	if len(missing) > 0 {
		return time.Time{}, strings.Join(missing, ", ") + " never finished a whole copy, so the server can't start from it."
	}
	return at, ""
}

// rmStep moves one job's state on after a beat and says what to do.
func rmStep(st rmStatus, s rmSettings, job replJobView, beat rmBeat, now time.Time) (rmStatus, rmAction) {
	if st.ReviewRoles || job.Status.Monitor != nil && job.Status.Monitor.Active {
		return st, rmDoNothing
	}
	st.Agent, st.Job, st.LastCheck = s.Agent, s.Job, now
	if s.Mode == rmModeOff {
		st.State, st.Missed, st.Detail = rmNotWatched, 0, "Not watched."
		return st, rmDoNothing
	}
	alive := beat.Answered || beat.Sending
	switch st.State {
	case rmFailing:
		// A failover runs; the beat only records what it saw.
		if alive {
			st.LastBeat = now
		}
		return st, rmDoNothing
	case rmFailedOver, rmBack:
		if alive {
			st.LastBeat = now
			if st.State == rmFailedOver {
				st.State, st.BackAt = rmBack, now
				if beat.NotStarted {
					st.Detail = "The old server answers again. This computer never started in its place, so the old server is still the only one. To go on copying from it, choose Start drive copies in the job."
					return st, rmDoEarly
				}
				st.Detail = "The old server answers again while its copy runs as the server. Its job was paused so it copies nothing over the copy. Keep the old server off the network, or shut it down, so two servers never use one name and address."
				return st, rmDoBack
			}
		}
		return st, rmDoNothing
	}
	if alive {
		st.LastBeat, st.Missed, st.DownSince, st.Error = now, 0, time.Time{}, ""
		st.State = rmWatching
		st.Detail = "The server answers."
		if !beat.Answered {
			st.Detail = "The server is sending data to this computer."
		}
		return st, rmDoNothing
	}
	if (job.Status.State == replStateCutover || job.Status.State == replStateCutDone) && st.State != rmDown && st.State != rmFailFailed {
		// The cutover shuts the server down itself (rule 671).
		st.Missed, st.DownSince = 0, time.Time{}
		st.State = rmWatching
		st.Detail = "The job is cut over or cutting over, which shuts the server down. It is not counted as down."
		return st, rmDoNothing
	}
	if beat.HostUp {
		// The server runs; only the agent is out. A failover now would give
		// two servers one name and address.
		st.Missed, st.DownSince = 0, time.Time{}
		st.State = rmAgentOnly
		st.Detail = "The server answers on the network, but its agent does not. It is not counted as down."
		return st, rmDoNothing
	}
	if beat.Checked && !beat.Reached {
		// This computer reaches nothing: its own network may be out.
		st.State = rmCutOff
		st.Detail = "The server does not answer, and neither does the second check, so this computer's own network may be out. Missed checks are not counted until something answers."
		return st, rmDoNothing
	}
	st.Missed++
	if st.Missed < s.Missed {
		st.State = rmMissed
		st.Detail = fmt.Sprintf("Missed %d of %d checks in a row.", st.Missed, s.Missed)
		return st, rmDoNothing
	}
	if st.State == rmDown || st.State == rmFailFailed {
		return st, rmDoNothing
	}
	st.State = rmDown
	st.DownSince = now.Add(-time.Duration(st.Missed*s.Beat) * time.Second)
	st.Detail = fmt.Sprintf("The server missed %d checks in a row (%s).", st.Missed, rmDurationText(rmDownAfter(s)))
	if !beat.Checked {
		st.Detail += " No second check is set, so this computer's own network was not ruled out."
	}
	if s.Mode == rmModeAuto {
		st.Detail += " Automatic failover is on hold. Confirm that the original cannot accept writes before starting the copy."
	}
	return st, rmDoAlert
}

// rmCanFailNow says whether Fail over now may run.
func rmCanFailNow(st rmStatus, s rmSettings, job replJobView, kind, kindWhy string) (bool, string) {
	if st.ReviewRoles {
		return false, "Check which server is running before clearing the interrupted failover."
	}
	if job.Status.Monitor != nil && job.Status.Monitor.Active {
		return false, "The Target Service is monitoring this job for alerts only."
	}
	if s.Mode == rmModeAlert || s.Mode == rmModeOff {
		return false, "This setting does not offer failover."
	}
	if job.Status.Native != nil || job.Status.Rehearsing || job.Status.RestoringServices || job.Status.State == replStateHeld || job.Spec.CutoverAt != nil {
		return false, "The copy is reserved, held or changing roles."
	}
	if kind == "" {
		return false, kindWhy
	}
	if why := rmJobReady(job); why != "" {
		return false, why
	}
	switch st.State {
	case rmFailing:
		return false, "A failover runs now."
	case rmFailedOver, rmBack:
		return false, "The copy already runs as the server."
	case rmDown, rmFailFailed, rmMissed, rmCutOff:
		return true, ""
	case rmAgentOnly:
		return false, "The server still answers on the network; only its agent does not. Use Cut over for a planned move."
	}
	return false, "The server answers. Use Cut over to move it while it runs."
}

func rmDurationText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	case d%time.Minute == 0:
		m := int(d.Minutes())
		if m == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", m)
	}
	return fmt.Sprintf("%d minutes %d seconds", int(d.Minutes()), int(d.Seconds())%60)
}

// rmModeText names a mode in plain words.
func rmModeText(mode string) string {
	switch mode {
	case rmModeOff:
		return "Not watched"
	case rmModeAlert:
		return "Alert only"
	case rmModeAuto:
		return "Automatic preference saved. Operator confirmation required"
	}
	return "Alert and offer Fail over now"
}

// rmSummarize fills the view's one-line summary and a few words for a row.
func rmSummarize(v *rmView) {
	st, s := v.Status, v.Settings
	switch st.State {
	case rmNotWatched, "":
		if s.Mode == rmModeOff {
			v.Short, v.Summary = "", "Not watched."
		} else {
			v.Short, v.Summary = "", rmModeText(s.Mode)+": the first check has not run yet."
		}
	case rmWatching:
		v.Short = ""
		v.Summary = fmt.Sprintf("%s. Checked every %d seconds; down after %s without an answer.", rmModeText(s.Mode), s.Beat, rmDurationText(rmDownAfter(s)))
	case rmMissed:
		v.Short = fmt.Sprintf("Missed %d of %d", st.Missed, s.Missed)
		v.Summary = st.Detail
	case rmAgentOnly:
		v.Short = "Agent not answering"
		v.Summary = st.Detail
	case rmCutOff:
		v.Short = "Network check"
		v.Summary = st.Detail
	case rmDown:
		v.Short = "Server unreachable"
		v.Summary = st.Detail
		if v.CanFailNow {
			v.Summary += " Fail over now starts the copy as the server."
		}
	case rmFailing:
		v.Short = "Failing over"
		v.Summary = "Failing over: " + st.Step
	case rmFailedOver:
		v.Short = "Failed over"
		v.Summary = "Failed over to " + st.FailedTo + "."
		if !st.FailedPoint.IsZero() {
			v.Summary = "Failed over to " + st.FailedTo + " from the copy of " + uiWhen(st.FailedPoint) + "."
		}
	case rmFailFailed:
		v.Short = "Failover failed"
		v.Summary = "The failover stopped: " + st.Error
	case rmBack:
		v.Short = "Old server back"
		v.Summary = st.Detail
	}
}

// rmKey names a job in the store.
func rmKey(agent, job string) string { return agent + "|" + job }

// rmFile is the saved monitor: settings and state per job.
type rmFile struct {
	Settings []rmSettings `json:"settings"`
	Status   []rmStatus   `json:"status"`
}

// rmStore keeps the monitor in LocalAppData Replication\failover-monitor.json.
type rmStore struct {
	mu       sync.Mutex
	path     string
	loaded   bool
	settings map[string]rmSettings
	status   map[string]rmStatus
	readErr  error
}

func newRMStore(path string) *rmStore {
	return &rmStore{path: path, settings: map[string]rmSettings{}, status: map[string]rmStatus{}}
}

func (s *rmStore) loadLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if !os.IsNotExist(err) {
			s.readErr = err
		}
		return
	}
	var file rmFile
	if err := json.Unmarshal(raw, &file); err != nil {
		s.readErr = err
		return
	}
	for _, x := range file.Settings {
		s.settings[rmKey(x.Agent, x.Job)] = x
	}
	for _, x := range file.Status {
		if x.State == rmFailing {
			// The application stopped while a failover ran.
			x.State, x.Error = rmFailFailed, "the application stopped while the failover ran; check the new server before trying again"
			x.ReviewRoles = true
		}
		s.status[rmKey(x.Agent, x.Job)] = x
	}
}

func (s *rmStore) saveLocked() error {
	if s.readErr != nil {
		return errors.New("the saved monitor could not be read, check the monitor file before updating it")
	}
	file := rmFile{Settings: []rmSettings{}, Status: []rmStatus{}}
	for _, x := range s.settings {
		file.Settings = append(file.Settings, x)
	}
	for _, x := range s.status {
		// Only what must survive a restart: a failover and what led to it.
		if x.State == rmFailedOver || x.State == rmBack || x.State == rmFailFailed || x.State == rmFailing || x.State == rmDown {
			file.Status = append(file.Status, x)
		}
	}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	return replWriteFileAtomic(s.path, raw)
}

// Settings returns a job's setting (the defaults when none was saved).
func (s *rmStore) Settings(agent, job string) rmSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	if x, ok := s.settings[rmKey(agent, job)]; ok {
		return x
	}
	return rmDefaults(agent, job)
}

// SetSettings saves a job's setting; turning monitoring off clears its state.
func (s *rmStore) SetSettings(x rmSettings, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	key := rmKey(x.Agent, x.Job)
	before, had := s.settings[key]
	st, hasStatus := s.status[key]
	if st.State == rmFailing || st.ReviewRoles {
		return errors.New("check the roles after the last failover before changing monitoring")
	}
	x.Updated = now
	s.settings[key] = x
	if x.Mode == rmModeOff {
		if st, ok := s.status[rmKey(x.Agent, x.Job)]; ok && st.State != rmFailedOver && st.State != rmBack && st.State != rmFailing {
			delete(s.status, rmKey(x.Agent, x.Job))
		}
	}
	if err := s.saveLocked(); err != nil {
		if had {
			s.settings[key] = before
		} else {
			delete(s.settings, key)
		}
		if hasStatus {
			s.status[key] = st
		}
		return err
	}
	return nil
}

// Persist the operator's intent before touching a copy. Serialize this
// decision against changes of owner and concurrent clicks in this console.
func (s *rmStore) beginConfirmed(expected rmSettings, job replJobView, prompt rmConfirmation, why, confirmation string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	k := rmKey(expected.Agent, expected.Job)
	actual, ok := s.settings[k]
	if !ok {
		actual = rmDefaults(expected.Agent, expected.Job)
	}
	if expected != actual || actual.ReviewedOwner != rmOwnerID(job.Status.Monitor) {
		return errors.New("the monitoring owner or settings changed, refresh the job")
	}
	prev := s.status[k]
	if confirmation == "" || confirmation != rmConfirmKey(prev, actual, job, prompt) {
		return errors.New("the incident or copy changed, review both servers before confirming again")
	}
	if ok, msg := rmCanFailNow(prev, actual, job, prompt.Kind, why); !ok {
		return errors.New(msg)
	}
	next := prev
	next.State, next.Step, next.Error, next.Auto, next.Decision = rmFailing, "Getting the copies ready", "", false, confirmation
	s.status[k] = next
	if err := s.saveLocked(); err != nil {
		s.status[k] = prev
		return errors.New("the failover decision could not be saved, no copy was started")
	}
	return nil
}

// Network checks can overlap a handoff or an operator click. Discard
// results from the previous policy instead of overwriting the decision.
func (s *rmStore) acceptBeat(expected rmSettings, before, next rmStatus) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	k := rmKey(expected.Agent, expected.Job)
	current, ok := s.settings[k]
	if !ok {
		current = rmDefaults(expected.Agent, expected.Job)
	}
	if current != expected || s.status[k] != before || s.readErr != nil {
		return false
	}
	s.status[k] = next
	if before.State != next.State {
		if err := s.saveLocked(); err != nil {
			s.status[k] = before
			return false
		}
	}
	return true
}

// Status returns a job's state.
func (s *rmStore) Status(agent, job string) rmStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	return s.status[rmKey(agent, job)]
}

// Update changes a job's state; it saves when the state changed.
func (s *rmStore) Update(agent, job string, change func(st *rmStatus)) rmStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	key := rmKey(agent, job)
	st := s.status[key]
	before := st.State
	change(&st)
	st.Agent, st.Job = agent, job
	s.status[key] = st
	if st.State != before {
		_ = s.saveLocked()
	}
	return st
}

// Clear forgets a job's state after a failover was dealt with, so it is
// watched again from the start.
func (s *rmStore) Clear(agent, job string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	delete(s.status, rmKey(agent, job))
	_ = s.saveLocked()
}

// Forget removes a job that no longer exists.
func (s *rmStore) Forget(keep map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	changed := false
	for key, st := range s.status {
		if !keep[key] && st.State != rmFailedOver && st.State != rmBack && st.State != rmFailing && !st.ReviewRoles {
			delete(s.status, key)
			changed = true
		}
	}
	if changed {
		_ = s.saveLocked()
	}
}

// rmFailoverRequest builds the Hyper-V start of a failover from the job's
// copies (boot disk first, in the job's disk order) and the setting; empty
// values come from the source machine the agent recorded with the copy.
func rmFailoverRequest(s rmSettings, jobName string, copies []replCopyInfo) (replFailoverRequest, error) {
	if len(copies) == 0 {
		return replFailoverRequest{}, errors.New("the job has no copy in this computer's receive folder")
	}
	r := replFailoverRequest{wholeJob: true, Mode: "production", Start: !s.NoStart, Switch: s.Switch, VLAN: s.VLAN, Cluster: s.Cluster, Generation: 2, CPUs: 2, MemoryMB: 4096}
	for _, c := range copies {
		r.Copies = append(r.Copies, c.Name)
	}
	m := copies[0].Machine
	name := s.VMName
	if m != nil {
		if m.CPUs > 0 {
			r.CPUs = m.CPUs
		}
		if m.MemoryMB > 0 {
			r.MemoryMB = m.MemoryMB
		}
		if m.Firmware == "bios" {
			r.Generation = 1
		}
		if m.Adapters > 1 {
			r.Adapters = m.Adapters
		}
		if name == "" {
			name = m.Name
		}
	}
	if copies[0].Generation == 1 || copies[0].Generation == 2 {
		r.Generation = copies[0].Generation
	}
	if r.CPUs > 240 {
		r.CPUs = 240
	}
	if name == "" {
		name = jobName
	}
	r.Name = strings.TrimSpace(name)
	if !replVMNamePattern.MatchString(r.Name) {
		return r, errors.New("give the new VM a name in the job's failover setting")
	}
	if r.Generation == 2 {
		r.SecureBoot = "windows"
		if m != nil && strings.Contains(strings.ToLower(m.OS), "linux") {
			r.SecureBoot = "linux"
		}
	} else {
		r.SecureBoot = "off"
	}
	return r, nil
}

// rmOrderCopies puts a job's copies in its disk order (boot disk first).
func rmOrderCopies(spec replJobSpec, copies []replCopyInfo) []replCopyInfo {
	byName := map[string]replCopyInfo{}
	for _, c := range copies {
		byName[strings.ToLower(c.Name)] = c
	}
	out := []replCopyInfo{}
	for _, d := range spec.Disks {
		if c, ok := byName[strings.ToLower(d.Target)]; ok {
			out = append(out, c)
			delete(byName, strings.ToLower(d.Target))
		}
	}
	return out
}

// rmPickPoint chooses the point a failover starts from: the copies as they
// are when every one is a whole copy of the same round, else the newest
// point every disk keeps. revert is each disk's point number (0 leaves the
// copy as it is).
func rmPickPoint(copies []replCopyInfo, points []vmVMPoint) (at time.Time, revert []int, err error) {
	whole := len(copies) > 0
	for _, c := range copies {
		if !c.Complete || c.Round != copies[0].Round {
			whole = false
		}
	}
	if whole {
		return copies[0].RecoveryPoint, make([]int, len(copies)), nil
	}
	for _, p := range points {
		if p.Pending || len(p.Seqs) != len(copies) {
			continue
		}
		return p.At, p.Seqs, nil
	}
	return time.Time{}, nil, errors.New("the last round stopped part way and no earlier whole recovery point is kept, so no copy can be started yet")
}

// rmProbePorts are tried on a computer that does not answer its agent: a
// connection, or a refusal, means the computer runs (only file sharing,
// RPC, Remote Desktop and the web ports; never a sweep).
var rmProbePorts = []int{445, 135, 3389, 443, 80, 53}

// rmAnswers reports whether host answers on any of the ports, a refused
// connection counting as an answer. It only opens and closes connections.
func rmAnswers(host string, ports []int, timeout time.Duration) bool {
	if host == "" {
		return false
	}
	results := make(chan bool, len(ports))
	for _, port := range ports {
		go func(port int) {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
			if err == nil {
				conn.Close()
				results <- true
				return
			}
			results <- rmRefused(err)
		}(port)
	}
	up := false
	for range ports {
		if <-results {
			up = true
		}
	}
	return up
}

// rmRefused reports a connection the computer refused (it runs, nothing
// listens on that port), as opposed to no answer at all.
func rmRefused(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.Errno(10061)) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "refused")
}

// rmWitnessTarget splits a second check into its host and the ports tried.
func rmWitnessTarget(witness string) (string, []int) {
	if host, port, err := net.SplitHostPort(witness); err == nil {
		if n, err := strconv.Atoi(port); err == nil {
			return host, []int{n}
		}
	}
	return witness, rmProbePorts
}
