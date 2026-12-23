package main

// Checks made ahead of the cutover (rule 306). James, 2026-12-16: "this all
// has to be prepared for and automated for the future for this kind of
// migration/replication" and "i do not want cutover windows to be extended
// a lot". The downtime window should only make the journal-based final
// copy, re-check the changed set, shut the old server down, Prepare and
// restart. Everything slow or failure-prone runs while the old server is
// still in production: in the background on the computer that holds a
// live-target job's drive plan (throttled, one at a time, never during a
// cutover) and when Check before cutover is pressed. Results are kept with
// the time they were made and what they rest on, reused at the cutover
// while still valid ("Checked at 11:42, still valid") and made again only
// when something they rest on changed ("Checked again: <reason>").
//
// This file is the Windows-free model: the WinRE storage-driver check, the
// Prepare rehearsal hook, validity and reuse, the orchestrator's choice of
// what to run next, and the expected downtime with its flags. The Windows
// side is ahead_windows.go.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------
// The WinRE storage driver (the target's boot disk controller).

// sfBootStorage is one storage controller of the computer that holds the
// stage whose driver starts at boot (SCSIAdapter or HDC class, Start 0):
// on Scale HyperCore the Red Hat VirtIO controller (viostor).
// Switch-ToCopy.ps1 Get-BootStorage reads it read-only from the device
// list and the registry.
type sfBootStorage struct {
	Name     string `json:"name"`
	Service  string `json:"service"`
	File     string `json:"file"` // the driver file, viostor.sys
	Inf      string `json:"inf,omitempty"`
	Provider string `json:"provider,omitempty"`
	// Inbox: the package ships with Windows (its INF is not oemNN.inf), so
	// every Windows Recovery image of the same Windows has it.
	Inbox bool `json:"inbox"`
	// InStore: the third-party package is in this computer's driver store,
	// so it can be added to the swap image.
	InStore bool `json:"inStore"`
	// InWinRE: the recovery image lists the driver file (nil: the image
	// could not be listed).
	InWinRE *bool `json:"inWinre,omitempty"`
}

// sfWinRE is what the recovery image holds, read without mounting it
// (DISM /List-Image): the driver files and whether it ships its own
// winpeshl.ini, which the swap image step takes over (3.6.6).
type sfWinRE struct {
	Path     string   `json:"path,omitempty"`
	Listed   bool     `json:"listed"`
	Error    string   `json:"error,omitempty"`
	Drivers  []string `json:"drivers,omitempty"`
	Winpeshl bool     `json:"winpeshl,omitempty"`
	// Tools: takeown.exe and icacls.exe, which the 3.6.6 swap image step
	// uses to take the image's own winpeshl.ini over, are on this computer.
	Tools bool `json:"tools"`
}

// sfStorageVerdict is the WinRE storage-driver check's result.
type sfStorageVerdict struct {
	Status  string   // rdyPass, rdyFail, rdyWarn, rdyUnknown, rdyNA
	Detail  string   // plain words
	Missing []string // controllers whose driver the image lacks
}

// sfStorageCheck decides whether Windows Recovery, started from this
// computer's own Winre.wim for the swap, can see the boot disk: every boot
// storage controller's driver must be in the image, or be added to the
// swap image by Prepare (injects, from the Prepare rehearsal hook when it
// says so). An inbox driver is in every recovery image of that Windows.
func sfStorageCheck(list []sfBootStorage, winre *sfWinRE, injects bool) sfStorageVerdict {
	if len(list) == 0 {
		if winre == nil {
			return sfStorageVerdict{Status: rdyUnknown, Detail: "This computer's boot disk controller was not read yet. It is read with the next Windows swap check."}
		}
		return sfStorageVerdict{Status: rdyPass, Detail: "No boot disk controller needs a driver Windows Recovery lacks."}
	}
	var ok, missing, unknown, noStore []string
	for _, d := range list {
		name := d.Name
		if name == "" {
			name = d.Service
		}
		file := strings.ToLower(strings.TrimSpace(d.File))
		if file == "" && d.Service != "" {
			file = strings.ToLower(d.Service) + ".sys"
		}
		label := name + " (" + file + ")"
		has := (*bool)(nil)
		if d.InWinRE != nil {
			has = d.InWinRE
		} else if winre != nil && winre.Listed {
			v := sfListHas(winre.Drivers, file)
			has = &v
		}
		switch {
		case has != nil && *has:
			ok = append(ok, label)
		case has == nil && d.Inbox:
			ok = append(ok, label)
		case has == nil:
			unknown = append(unknown, label)
		default:
			missing = append(missing, label)
			if !d.Inbox && !d.InStore {
				noStore = append(noStore, label)
			}
		}
	}
	sort.Strings(missing)
	sort.Strings(unknown)
	switch {
	case len(missing) > 0 && injects && len(noStore) == 0:
		return sfStorageVerdict{Status: rdyPass, Missing: missing, Detail: "Windows Recovery here lacks the driver of " + strings.Join(missing, ", ") + "; Prepare adds it to the swap image from this computer's driver store."}
	case len(missing) > 0:
		d := "Windows Recovery here lacks the driver of the boot disk controller " + strings.Join(missing, ", ") + ", so it could not see the disk to swap the old server in at the restart."
		if len(noStore) > 0 {
			d += " The driver package is not in this computer's driver store either."
		}
		return sfStorageVerdict{Status: rdyFail, Missing: missing, Detail: d}
	case len(unknown) > 0:
		why := "the recovery image could not be listed"
		if winre != nil && winre.Error != "" {
			why += " (" + strings.TrimSuffix(winre.Error, ".") + ")"
		}
		return sfStorageVerdict{Status: rdyWarn, Detail: "Not confirmed: " + why + ", and " + strings.Join(unknown, ", ") + " does not ship with Windows."}
	}
	return sfStorageVerdict{Status: rdyPass, Detail: "Windows Recovery here has the driver of every boot disk controller: " + strings.Join(ok, ", ") + "."}
}

func sfListHas(list []string, file string) bool {
	for _, f := range list {
		if strings.EqualFold(strings.TrimSpace(f), file) {
			return true
		}
	}
	return false
}

// rdyWinreStorageCheck is readiness' required check of the WinRE storage
// driver for a files-method plan (the swap runs in Windows Recovery).
func rdyWinreStorageCheck(in rdyInput, injects bool) (rdyCheck, bool) {
	if !vsFilesSystem(in.Plan) || !in.SwapSupported {
		return rdyCheck{}, false
	}
	c := rdyCheck{ID: "winre-storage", Title: "Windows Recovery sees the boot disk", Required: true, Source: "This computer's Windows swap check"}
	if in.SwapRemote {
		c.Source = "The paired target's Windows swap check"
	}
	s := in.SwapCheck
	if in.SwapRemote && s != nil && !s.At.IsZero() && s.Storage == nil && s.WinRE == nil {
		c.Status, c.Detail = rdyNA, "The target's version does not read its boot disk controller. Update it to check this before the old server is shut down."
		return c, true
	}
	if s == nil || s.At.IsZero() || (s.Storage == nil && s.WinRE == nil) {
		// An older swap check (before rule 306) did not read it.
		c.Status, c.Detail, c.Fix, c.Action = rdyUnknown, "Not checked yet. It is read with the next Windows swap check.", "Check again.", "swapcheck"
		return c, true
	}
	c.ObservedAt, c.ExpiresAt = s.At, s.At.Add(sfCheckFresh)
	v := sfStorageCheck(s.Storage, s.WinRE, injects)
	c.Status, c.Detail = v.Status, v.Detail
	switch v.Status {
	case rdyFail:
		c.Fix, c.Action = "Add the controller's driver to this computer's Windows Recovery image (Prepare does it from version 3.6.7), or copy the system drive as a virtual disk; then check again.", "swapcheck"
	case rdyWarn, rdyUnknown:
		c.Fix, c.Action = "Check again.", "swapcheck"
	}
	return c, true
}

// ---------------------------------------------------------------------
// The Prepare rehearsal hook.

// lcPrepRehearsal is a rehearsal of every write Prepare makes (the swap
// image, the driver injection, the boot entry), made on a scratch copy
// while the old server runs. The thread "Make Prepare and the restart swap
// failure-proof" builds it (3.6.7); this version only defines the hook.
type lcPrepRehearsal struct {
	At      time.Time `json:"at"`
	OK      bool      `json:"ok"`
	Seconds float64   `json:"seconds"`
	// InjectsStorage: Prepare adds the boot disk controller's driver to
	// the swap image, so the WinRE storage check passes with it.
	InjectsStorage bool   `json:"injectsStorage,omitempty"`
	Detail         string `json:"detail,omitempty"`
}

// lcPrepRehearser is what the rehearsal provides.
type lcPrepRehearser interface {
	prepareRehearsal(job string) (lcPrepRehearsal, error)
}

// errLcNoRehearsal says the rehearsal is not in this version.
var errLcNoRehearsal = errors.New("a rehearsal of Prepare is not available in this version")

type lcNoRehearsal struct{}

func (lcNoRehearsal) prepareRehearsal(string) (lcPrepRehearsal, error) {
	return lcPrepRehearsal{}, errLcNoRehearsal
}

// lcPrepRehearse is replaced by the rehearsal when it is built.
var lcPrepRehearse lcPrepRehearser = lcNoRehearsal{}

// ---------------------------------------------------------------------
// Validity and reuse.

const (
	// ahSwapReuseMax: a passed swap check with the same basis is reused at
	// the cutover for this long; after it, it is checked again.
	ahSwapReuseMax = 12 * time.Hour
	// ahRolesValid: a role reading counts ahead of the cutover this long.
	ahRolesValid = 6 * time.Hour
	// ahPressedAge: Check before cutover runs again what is older.
	ahPressedAge = time.Hour
	// ahSweepPressedAge: Check before cutover sweeps permissions again
	// when the last sweep is older than this.
	ahSweepPressedAge = 12 * time.Hour
	// ahSweepOldAge: a usable sweep older than this risks a wrapped
	// journal at the cutover (then every item is compared).
	ahSweepOldAge = 48 * time.Hour
	// ahKindGap and ahAnyGap throttle the orchestrator: one kind at most
	// every ahKindGap, any check at most every ahAnyGap.
	ahKindGap = 10 * time.Minute
	ahAnyGap  = 2 * time.Minute
	// ahRefreshRetry: a refresh pass to record a journal checkpoint is
	// started at most this often for one plan.
	ahRefreshRetry = 6 * time.Hour
)

// ahReuse is one reuse decision made at the cutover, shown in the
// timeline (lcStep.Reused).
type ahReuse struct {
	Check  string    `json:"check"`
	Label  string    `json:"label"`
	At     time.Time `json:"at,omitempty"` // when the reused result was made
	Reused bool      `json:"reused"`
	Why    string    `json:"why,omitempty"` // why it was checked again
}

// ahReuseText is the timeline line: "Checked at 11:42 AM, still valid" or
// "Checked again: <why>".
func ahReuseText(r ahReuse) string {
	if r.Reused {
		return r.Label + ": checked at " + uiClock(r.At) + ", still valid."
	}
	why := strings.TrimSuffix(strings.TrimSpace(r.Why), ".")
	if why == "" {
		return r.Label + ": checked again."
	}
	return r.Label + ": checked again: " + why + "."
}

// ahSwapReuse decides whether the cutover may use the last swap check
// instead of running CheckFiles again: it passed, for this job, is not
// older than ahSwapReuseMax, not from the future, and nothing it rests on
// (this computer's recovery image, drivers, boot settings, pending
// restart: basis) changed since.
func ahSwapReuse(c *sfCheck, job, basis string, now time.Time) ahReuse {
	r := ahReuse{Check: "swap", Label: "Windows swap at the restart"}
	switch {
	case c == nil || c.At.IsZero():
		r.Why = "it was never checked"
	case job != "" && c.Job != "" && c.Job != job:
		r.Why = "the last check was for another job"
	case c.Error != "":
		r.Why = "the last check could not run"
	case len(c.Blocks) > 0:
		r.Why = "the last check found a problem"
	case c.At.After(now.Add(time.Minute)):
		r.Why = "the last check's time is ahead of this computer's clock"
	case now.Sub(c.At) > ahSwapReuseMax:
		r.Why = "the last check is " + replAge(now.Sub(c.At)) + " old"
	case c.Basis == "" || basis == "":
		r.Why = "what the last check rested on was not recorded"
	case c.Basis != basis:
		r.Why = "Windows Recovery, the drivers or the boot settings on this computer changed since " + uiClock(c.At)
	default:
		r.Reused, r.At = true, c.At
	}
	return r
}

// ahSweepReuse is the permission check's decision for one drive, the same
// one lcPermFindings acts on (vsSecSweepUsable).
func ahSweepReuse(p vsPair, scope string) ahReuse {
	r := ahReuse{Check: "permissions:" + strings.ToUpper(p.Letter), Label: "Permissions of " + strings.ToUpper(p.Letter) + ":"}
	if ok, why := vsSecSweepUsable(p, scope); !ok {
		r.Why = why + ", so every item is compared"
		return r
	}
	r.Reused, r.At = true, p.SecSweep.At
	return r
}

// ---------------------------------------------------------------------
// The orchestrator's choice.

// ahRun is one ahead-of-time run of a kind of check.
type ahRun struct {
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
	Trigger  string    `json:"trigger,omitempty"` // schedule, pressed, first-pass
	Outcome  string    `json:"outcome,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// Running says whether the run has not finished.
func (r ahRun) Running() bool { return !r.Started.IsZero() && r.Finished.Before(r.Started) }

// ahJob is the orchestrator's record of one job.
type ahJob struct {
	Pressed time.Time        `json:"pressed,omitempty"`
	Runs    map[string]ahRun `json:"runs,omitempty"`
}

// ahStore keeps Replication\ahead.json: per agent|job, the runs.
type ahStore struct {
	path string
	mu   sync.Mutex
}

func ahStorePath(appDataRoot string) string {
	return filepath.Join(appDataRoot, "Replication", "ahead.json")
}

func (s *ahStore) load() map[string]ahJob {
	out := map[string]ahJob{}
	if s == nil || s.path == "" {
		return out
	}
	if raw, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// Get is a job's record.
func (s *ahStore) Get(agent, job string) ahJob {
	if s == nil {
		return ahJob{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()[agent+"|"+job]
}

// Update changes a job's record and saves it.
func (s *ahStore) Update(agent, job string, fn func(*ahJob)) {
	if s == nil || s.path == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.load()
	k := agent + "|" + job
	j := all[k]
	if j.Runs == nil {
		j.Runs = map[string]ahRun{}
	}
	fn(&j)
	all[k] = j
	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(s.path), 0o700) == nil {
		_ = replWriteFileAtomic(s.path, raw)
	}
}

// Kinds the orchestrator runs, in the order it prefers them.
const (
	ahKindSwap    = "swap"    // Windows swap check incl. WinRE storage driver and winpeshl.ini
	ahKindRoles   = "roles"   // server roles, DC and share checks (rule 298, 302)
	ahKindJournal = "journal" // a refresh pass that records a journal checkpoint (rule 294)
	ahKindPerms   = "perms"   // the permissions sweep (rule 301)
)

var ahKindOrder = []string{ahKindSwap, ahKindRoles, ahKindJournal, ahKindPerms}

// ahHeavy kinds wait while a drive pass copies.
var ahHeavy = map[string]bool{ahKindJournal: true, ahKindPerms: true}

// ahDue is whether one kind should run now and why.
type ahDue struct {
	Kind   string
	Due    bool
	Why    string
	Letter []string // drives it applies to (journal, perms)
}

// ahSched is what the orchestrator knows when it picks.
type ahSched struct {
	Now time.Time
	// CutoverRunning: a live cutover of any job runs (or waits for a
	// person) on this computer; JobState is the source job's state.
	CutoverRunning bool
	JobState       string
	// Copying: a drive pass runs now; Busy: Prepare or another check.
	Copying bool
	Busy    bool
	Job     ahJob
}

// ahPick chooses the one check to start now, or "" with why nothing runs.
// Never during a cutover or after it, never beside another ahead check,
// a heavy check never beside a drive pass, each kind at most every
// ahKindGap and any at most every ahAnyGap (a press of Check before
// cutover skips the gaps for what has not run since the press, never the
// other rules).
func ahPick(s ahSched, due []ahDue, pressed bool) (ahDue, string) {
	switch {
	case s.CutoverRunning:
		return ahDue{}, "a cutover runs"
	case s.JobState == replStateCutover || s.JobState == replStateCutDone:
		return ahDue{}, "the job is cutting over or cut over"
	case s.Busy:
		return ahDue{}, "Prepare or another check runs"
	}
	last := time.Time{}
	for _, r := range s.Job.Runs {
		if r.Running() {
			return ahDue{}, "another check made ahead of the cutover runs"
		}
		if r.Started.After(last) {
			last = r.Started
		}
	}
	// A press skips the gaps only for what has not run since the press, so
	// a check that keeps failing never runs in a loop.
	sincePress := func(t time.Time) bool { return pressed && !s.Job.Pressed.IsZero() && t.Before(s.Job.Pressed) }
	if !sincePress(last) && !last.IsZero() && s.Now.Sub(last) < ahAnyGap && !last.After(s.Now) {
		return ahDue{}, "a check started less than two minutes ago"
	}
	byKind := map[string]ahDue{}
	for _, d := range due {
		byKind[d.Kind] = d
	}
	why := "nothing is due"
	for _, k := range ahKindOrder {
		d, ok := byKind[k]
		if !ok || !d.Due {
			continue
		}
		if ahHeavy[k] && s.Copying {
			why = "a drive copy runs"
			continue
		}
		if r := s.Job.Runs[k]; !sincePress(r.Started) && !r.Started.IsZero() && s.Now.Sub(r.Started) < ahKindGap && !r.Started.After(s.Now) {
			why = "it ran a few minutes ago"
			continue
		}
		return d, ""
	}
	return ahDue{}, why
}

// ahDueSwap: the swap check is due when it never ran for this job, failed
// to run, is older than sfCheckEvery, rests on a changed basis, or Check
// before cutover was pressed and it is older than ahPressedAge.
func ahDueSwap(plan *vsPlan, c *sfCheck, basis string, pressed bool, now time.Time) ahDue {
	d := ahDue{Kind: ahKindSwap}
	if !vsFilesSystem(plan) || plan.Job == "" {
		return d
	}
	switch {
	case c == nil || c.At.IsZero() || c.Job != plan.Job:
		d.Due, d.Why = true, "not checked for this job yet"
	case c.Error != "":
		d.Due, d.Why = true, "the last check could not run"
	case c.Basis != "" && basis != "" && c.Basis != basis:
		d.Due, d.Why = true, "Windows Recovery, drivers or boot settings changed"
	case now.Sub(c.At) >= sfCheckEvery || c.At.After(now.Add(time.Minute)):
		d.Due, d.Why = true, "the last check is out of date"
	case pressed && now.Sub(c.At) >= ahPressedAge:
		d.Due, d.Why = true, "Check before cutover was pressed"
	}
	return d
}

// ahDueRoles: a role reading older than lrFreshFor (or ahPressedAge after
// a press) is read again.
func ahDueRoles(read time.Time, unsupported, pressed bool, now time.Time) ahDue {
	d := ahDue{Kind: ahKindRoles}
	switch {
	case unsupported:
	case read.IsZero():
		d.Due, d.Why = true, "the roles were not read yet"
	case now.Sub(read) >= lrFreshFor:
		d.Due, d.Why = true, "the last reading is out of date"
	case pressed && now.Sub(read) >= ahPressedAge/4:
		d.Due, d.Why = true, "Check before cutover was pressed"
	}
	return d
}

// ahDueJournal: a seeded NTFS drive with no journal checkpoint (so the
// final copy would walk every file during the downtime) gets a refresh
// pass ahead of time, at most every ahRefreshRetry unless pressed.
func ahDueJournal(plan *vsPlan, last ahRun, pressed bool, now time.Time) ahDue {
	d := ahDue{Kind: ahKindJournal}
	if plan == nil {
		return d
	}
	for _, p := range plan.Pairs {
		if p.Dest == "" || !strings.EqualFold(p.FileSystem, "NTFS") || !ceVSPairSeeded(p) || vsFinalJournalLikely(p) {
			continue
		}
		d.Letter = append(d.Letter, strings.ToUpper(p.Letter))
	}
	if len(d.Letter) == 0 {
		return d
	}
	if !pressed && !last.Started.IsZero() && now.Sub(last.Started) < ahRefreshRetry && !last.Started.After(now) {
		return d
	}
	d.Due, d.Why = true, "no journal checkpoint on "+strings.Join(d.Letter, ":, ")+":"
	return d
}

// ahDuePerms: vsSecSweepDue (daily, first complete pass) or, after a
// press, a sweep older than ahSweepPressedAge.
func ahDuePerms(plan *vsPlan, pressed bool, now time.Time) ahDue {
	d := ahDue{Kind: ahKindPerms}
	if plan == nil {
		return d
	}
	for _, p := range plan.Pairs {
		if p.Dest == "" || !strings.EqualFold(p.FileSystem, "NTFS") || p.LastOK.IsZero() || p.StagePending {
			continue
		}
		s := p.SecSweep
		if vsSecSweepDue(p, now) || pressed && s != nil && (now.Sub(s.At) >= ahSweepPressedAge || s.Through.ID == "") {
			d.Letter = append(d.Letter, strings.ToUpper(p.Letter))
		}
	}
	if len(d.Letter) > 0 {
		d.Due, d.Why = true, "the permissions of "+strings.Join(d.Letter, ":, ")+": were not compared recently"
	}
	return d
}

// ---------------------------------------------------------------------
// The expected downtime.

const (
	ahStopSec        = int64(60)  // stop services and end replication
	ahSwapCheckSec   = int64(90)  // a swap check made at the cutover
	ahDCShutdownSec  = int64(900) // a domain controller with nothing measured
	ahPermRatePerSec = 2000.0     // items a second the permission check compares (rule 300's meter)
	ahLongStepSec    = int64(15 * 60)
)

// ahDowntimeStep is one part of the downtime.
type ahDowntimeStep struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Seconds int64  `json:"seconds"`
	// Source: measured, rehearsal, estimate, default.
	Source string `json:"source"`
	Basis  string `json:"basis,omitempty"`
	Long   bool   `json:"long,omitempty"`
	// Unknown: nothing measured, Seconds leaves it out.
	Unknown bool `json:"unknown,omitempty"`
}

// ahFlag is one thing that would make the window long (or stop it), with
// the one fix the app can do now.
type ahFlag struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // block, long, info
	Text     string `json:"text"`
	AddsSec  int64  `json:"addsSec,omitempty"`
	Action   string `json:"action,omitempty"`
	Label    string `json:"label,omitempty"`
}

// ahDowntime is the expected downtime.
type ahDowntime struct {
	Steps      []ahDowntimeStep `json:"steps"`
	Total      int64            `json:"total"`
	Min        int64            `json:"min"`
	Max        int64            `json:"max"`
	Confidence string           `json:"confidence"`
	Unknown    bool             `json:"unknown,omitempty"`
	Flags      []ahFlag         `json:"flags,omitempty"`
}

// ahDowntimeInput is what the estimate rests on.
type ahDowntimeInput struct {
	Plan   *vsPlan
	Verify string
	Now    time.Time
	DC     bool
	// Measured step times from an earlier cutover of this job, 0 unknown.
	ShutdownSec, PrepareSec, RestartSec int64
	// StopSec, LastRoundSec and Apps are what ahRoundTimes and ceAppStages
	// say (rule 415); Apps is nil without services to wait for.
	StopSec, LastRoundSec int64
	LastRoundWhole        bool
	WholeDrives           []replWholeDrive
	Apps                  *ceSubstep
	Rehearsal             *lcPrepRehearsal
	// SwapReuse: the swap check will be reused (no CheckFiles in the
	// window); SwapWhy says why not.
	SwapReuse bool
	SwapWhy   string
	// PowerControl: this console can force the old server off (a VM in
	// Discovery or a recorded iDRAC/iLO).
	PowerControl bool
	// Remote: the plan is on a paired target; the fixes run there.
	Remote bool
}

// ahDowntimeOf breaks the downtime into its steps with a total, a range and
// a confidence, and flags what would make it long.
func ahDowntimeOf(in ahDowntimeInput) ahDowntime {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	out := ahDowntime{}
	plan := in.Plan
	mode := vsVerifyMode(in.Verify)
	measured, defaults := 0, 0
	add := func(s ahDowntimeStep) {
		if s.Seconds >= ahLongStepSec {
			s.Long = true
		}
		if s.Source == "measured" || s.Source == "rehearsal" {
			measured++
		} else if s.Source == "default" {
			defaults++
		}
		out.Steps = append(out.Steps, s)
	}
	flag := func(f ahFlag) {
		if in.Remote && f.Action != "" && f.Action != "swapcheck" && f.Action != "journalon" && f.Action != "journalgrow" {
			// The fix runs where the drive plan is.
			f.Text += " Do it on the target server, which holds the drive copies."
			f.Action, f.Label = "", ""
		}
		out.Flags = append(out.Flags, f)
	}

	// 1. Stop the services and end replication; the swap check again
	// unless the one made ahead is reused.
	stop := ahDowntimeStep{ID: "stop", Label: "Stop the old server's services", Seconds: ahStopSec, Source: "default", Basis: "The agent stops the listed services and ends replication."}
	if in.StopSec > 0 {
		stop.Seconds, stop.Source, stop.Basis = in.StopSec, "measured", "Measured at this job's last cutover."
	}
	if vsFilesSystem(plan) && !in.SwapReuse {
		stop.Seconds += ahSwapCheckSec * 2
		why := strings.TrimSuffix(in.SwapWhy, ".")
		if why == "" {
			why = "it was not checked ahead"
		}
		stop.Basis += " The Windows swap is checked again before the stop and before the shutdown: " + why + "."
		flag(ahFlag{ID: "swap-stale", Severity: "info", AddsSec: ahSwapCheckSec * 2, Text: "The Windows swap check is not current (" + why + "): about " + ceShortDur(ahSwapCheckSec*2) + " would be added during the downtime.", Action: "swapcheck", Label: "Check now"})
	} else if vsFilesSystem(plan) {
		stop.Basis += " The Windows swap check made ahead is reused."
	}
	add(stop)
	if in.LastRoundSec > 0 {
		s := ahDowntimeStep{ID: "lastround", Label: "Send the last changes of the disks", Seconds: in.LastRoundSec, Source: "measured", Basis: "As long as this job's last round took."}
		if in.LastRoundWhole {
			s.Basis += " It reads a whole disk, because change tracking cannot be used now."
		}
		add(s)
	}
	for i, d := range in.WholeDrives {
		f := ahFlag{ID: "whole-" + d.Drive, Severity: "long", Text: d.Text}
		if i == 0 {
			f.AddsSec = in.LastRoundSec // one round reads them all
		}
		if d.Want > 0 {
			f.Action, f.Label = "journalgrow", "Make the change journal of "+d.Drive+": larger"
		}
		flag(f)
	}

	// 2. The final copy (drives run side by side: the longest counts) and
	// 3. the re-check of the changed set and the permissions.
	var copySec, verifySec int64
	copyBasis, verifyBasis := []string{}, []string{}
	copyUnknown := false
	if plan != nil {
		for _, p := range plan.Pairs {
			if p.Dest == "" {
				continue
			}
			L := strings.ToUpper(p.Letter) + ":"
			// What a long pause left goes over before anything stops
			// (rule 406), so changes do not grow with its whole length.
			at := now
			if !p.LastPass.IsZero() && at.Sub(p.LastPass) > lcCatchUpAge {
				at = p.LastPass.Add(lcCatchUpAge)
			}
			fp := ceFileDriveFinalPass(mhDriveSummary{}, p, true, mhDriveSync{}, false, plan.Every, p.UsedBytes, 0, p.Files, 0, at)
			if fp.Insufficient {
				copyUnknown = true
				copyBasis = append(copyBasis, L+" not enough data yet")
				continue
			}
			journal := vsFinalJournalLikely(p) && mode != vsVerifyDowntime
			if text := vsJournalShortText(p); text != "" && journal {
				f := ahFlag{ID: "journal-" + strings.ToUpper(p.Letter), Severity: "info", Text: text}
				if journalWant(p.JournalShort) > 0 {
					f.Action, f.Label = "journalgrow", "Make the change journal of "+L+" larger"
				}
				flag(f)
			}
			c, v := fp.TotalSec, int64(0)
			if journal {
				// Measured, a drive may need less than the usual time.
				fixed := int64(ceJournalOverheadSec)
				if fp.ScanSec < fixed {
					fixed = fp.ScanSec
				}
				c, v = fp.CopySec+fixed, fp.ScanSec-fixed
				copyBasis = append(copyBasis, fmt.Sprintf("%s about %s changed, from the change journal", L, vmFormatBytes(fp.ChangedBytes)))
			} else {
				copyBasis = append(copyBasis, L+" "+strings.TrimSuffix(fp.Basis, "."))
				if mode != vsVerifyDowntime && strings.EqualFold(p.FileSystem, "NTFS") && ceVSPairSeeded(p) {
					walk := fp.TotalSec
					// What the journal copy would take instead.
					q := p
					q.FinalFrom = vsCursor{ID: "estimate", Next: 1}
					q.LastOK = ahNonZero(q.LastOK, q.LastPass)
					jp := ceFileDriveFinalPass(mhDriveSummary{}, q, true, mhDriveSync{}, false, plan.Every, q.UsedBytes, 0, q.Files, 0, at)
					adds := walk - jp.TotalSec
					if adds < 0 {
						adds = 0
					}
					if p.NoJournal != "" {
						// A refresh pass leaves no checkpoint either (rule 396).
						action, label := vsJournalFix(p)
						flag(ahFlag{ID: "journal-" + strings.ToUpper(p.Letter), Severity: "long", AddsSec: adds, Text: vsNoJournalText(p) + " This takes about " + ceShortDur(walk) + ".", Action: action, Label: label})
					} else {
						flag(ahFlag{ID: "journal-" + strings.ToUpper(p.Letter), Severity: "long", AddsSec: adds, Text: "Journal checkpoint missing on " + L + " the final copy would walk every file (about " + ceShortDur(walk) + "). Unless you choose another check, the cutover does that first, while the old server still works.", Action: "refreshpass", Label: "Run a refresh pass now"})
					}
				}
			}
			if c > copySec {
				copySec = c
			}
			if v > verifySec {
				verifySec = v
			}
			// Permissions of the drive (rule 301).
			if strings.EqualFold(p.FileSystem, "NTFS") {
				folders, items := p.Dirs, p.Dirs+p.Files
				perm := int64(math.Ceil(float64(folders) / ahPermRatePerSec))
				usable, why := vsSecSweepUsable(p, "")
				full := int64(math.Ceil(float64(items) / ahPermRatePerSec))
				switch {
				case mode == vsVerifyDowntime:
					perm = full
				case !usable:
					perm = full
					flag(ahFlag{ID: "perms-" + strings.ToUpper(p.Letter), Severity: "long", AddsSec: full - int64(math.Ceil(float64(folders)/ahPermRatePerSec)), Text: "Permissions of " + L + " " + why + ": comparing every item would add about " + ceShortDur(full) + " during the downtime.", Action: "secsweep", Label: "Run it now"})
				case now.Sub(p.SecSweep.At) > ahSweepOldAge:
					flag(ahFlag{ID: "perms-" + strings.ToUpper(p.Letter), Severity: "long", AddsSec: full - perm, Text: "Permissions sweep of " + L + " is " + replAge(now.Sub(p.SecSweep.At)) + " old: if the change journal no longer reaches back that far, about " + ceShortDur(full-perm) + " would be added during the downtime.", Action: "secsweep", Label: "Run it now"})
				}
				if p.SecSweep != nil && len(p.SecSweep.Left) > 0 {
					flag(ahFlag{ID: "perms-left-" + strings.ToUpper(p.Letter), Severity: "info", Text: rdyCount(len(p.SecSweep.Left), "item") + " on " + L + " still differ from the old server after the automatic fix. They are checked again at the cutover and may make it wait for you.", Action: "secsweep", Label: "Check again"})
				}
				// The content check and the permission check of a drive run
				// one after the other; drives run side by side.
				if v+perm > verifySec {
					verifySec = v + perm
				}
				if items > 0 {
					what := "every folder and what changed"
					if !usable || mode == vsVerifyDowntime {
						what = "every item"
					}
					verifyBasis = append(verifyBasis, fmt.Sprintf("%s permissions of %s (%s)", L, what, ahCountText(ahPermItems(p, usable, mode))))
				}
			}
		}
	}
	cp := ahDowntimeStep{ID: "final", Label: "Final copy of the changes", Seconds: copySec, Source: "estimate", Basis: strings.Join(copyBasis, "; ")}
	if copyUnknown && copySec == 0 {
		cp.Unknown, cp.Source = true, "default"
		out.Unknown = true
	}
	add(cp)
	vb := "The files the final copy changed are compared again"
	if mode == vsVerifyDowntime {
		vb = "Every file is compared during the downtime (your choice)"
	}
	if len(verifyBasis) > 0 {
		vb += "; " + strings.Join(verifyBasis, "; ")
	}
	add(ahDowntimeStep{ID: "verify", Label: "Quick re-check of what changed", Seconds: verifySec, Source: "estimate", Basis: vb + "."})

	// 4. The shutdown.
	sd := ahDowntimeStep{ID: "shutdown", Label: "Shut down the old server", Seconds: ceDefaultShutdownSec, Source: "default", Basis: "A typical shutdown."}
	switch {
	case in.ShutdownSec > 0:
		sd.Seconds, sd.Source, sd.Basis = in.ShutdownSec, "measured", "Measured at this server's last shutdown for a cutover."
	case in.DC:
		sd.Seconds, sd.Basis = ahDCShutdownSec, "A domain controller often takes long to shut down."
	}
	add(sd)
	if in.DC && !in.PowerControl {
		flag(ahFlag{ID: "dc-shutdown", Severity: "long", Text: "The old server is a domain controller, which can take a long time to shut down. Record its iDRAC or iLO now, so Force power off is ready if it hangs.", Action: "bmc", Label: "Record its controller"})
	}

	// 5. Prepare.
	pr := ahDowntimeStep{ID: "prepare", Label: "Prepare the target server", Seconds: ceVhdxPrepareSec, Source: "default", Basis: "A typical Prepare."}
	if vsFilesSystem(plan) {
		pr.Seconds = ceFilesPrepareSec
	}
	switch {
	case in.Rehearsal != nil && in.Rehearsal.OK && in.Rehearsal.Seconds > 0:
		pr.Seconds, pr.Source, pr.Basis = int64(math.Ceil(in.Rehearsal.Seconds)), "rehearsal", "Measured by the rehearsal of Prepare at "+uiClock(in.Rehearsal.At)+"."
	case in.PrepareSec > 0:
		pr.Seconds, pr.Source, pr.Basis = in.PrepareSec, "measured", "Measured at this job's last Prepare."
	}
	add(pr)

	// 6. The restart (and the swap in Windows Recovery).
	rs := ahDowntimeStep{ID: "restart", Label: "Restart as the moved server", Seconds: ceDefaultBootSec, Source: "default", Basis: "A typical restart."}
	if vsFilesSystem(plan) {
		rs.Seconds += ceFilesWinRESwapSec
		rs.Basis = "A typical restart, with the swap of the files in Windows Recovery."
	}
	// The step often ends once the restart is ordered: a few seconds say
	// nothing about when Windows is back (rule 415).
	if in.RestartSec > rs.Seconds {
		rs.Seconds, rs.Source, rs.Basis = in.RestartSec, "measured", "Measured at this job's last restart."
	}
	add(rs)
	if in.Apps != nil && in.Apps.Seconds > 0 {
		add(ahDowntimeStep{ID: "services", Label: "The services start again", Seconds: in.Apps.Seconds, Source: in.Apps.Source, Basis: in.Apps.Basis})
	}

	for _, s := range out.Steps {
		out.Total += s.Seconds
	}
	switch {
	case out.Unknown:
		out.Confidence = "low"
	case measured >= 3 && defaults == 0:
		out.Confidence = "high"
	case measured >= 1 || copySec > 0:
		out.Confidence = "medium"
	default:
		out.Confidence = "low"
	}
	if defaults >= 4 && out.Confidence != "low" {
		out.Confidence = "low"
	}
	lo, hi := ceBandFactors(out.Confidence)
	out.Min, out.Max = ceBounds(out.Total, lo, hi)
	sort.SliceStable(out.Flags, func(i, j int) bool {
		return ahSeverityRank(out.Flags[i].Severity) < ahSeverityRank(out.Flags[j].Severity)
	})
	return out
}

// ahMeasured takes the step times of a job's last live cutover, also of one
// that was rolled back: the same two servers took that long.
func ahMeasured(out *ahInput, v *lcView, agent, job string) {
	if v == nil || v.Job != job || v.Agent != agent {
		return
	}
	if v.FinalVerify != "" {
		out.Verify = v.FinalVerify
	}
	for _, s := range v.Steps {
		if s.State != "done" || s.DurationSeconds <= 0 {
			continue
		}
		sec := int64(s.DurationSeconds + 0.5)
		switch s.ID {
		case "shutdown":
			if sec <= ceMeasuredPhaseLimit[mhPhaseTurnOffSource] {
				out.ShutdownSec = sec
			}
		case "prepare":
			if sec <= ceMeasuredPhaseLimit[mhPhaseFinalCopyDest] {
				out.PrepareSec = sec
			}
		case "restart":
			if sec <= ceMeasuredPhaseLimit[mhPhaseRebootDest] {
				out.RestartSec = sec
			}
		}
	}
}

// ahRoundTimes reads from the job's rounds how long stopping the services took
// at its last cutover, and how long its last finished round took: the round
// after the stop reads and sends the same way. whole: that one read a disk
// completely, because tracking is off (rule 415).
func ahRoundTimes(status replJobStatus) (stop, last int64, whole bool) {
	for _, r := range status.RecentRounds {
		if r.StopServicesSeconds > 0 {
			stop = int64(math.Ceil(r.StopServicesSeconds))
		}
		if r.FinalCopyByTarget || r.Kind != "sync" || r.Status != "ok" && r.Status != "warning" || r.DurationSeconds <= 0 {
			continue
		}
		last = int64(math.Ceil(r.DurationSeconds))
	}
	for _, n := range status.Notes {
		whole = whole || last > 0 && strings.Contains(n, replReadWholeText)
	}
	return stop, last, whole
}

func ahNonZero(a, b time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return b
}

func ahSeverityRank(s string) int {
	switch s {
	case "block":
		return 0
	case "long":
		return 1
	}
	return 2
}

// ahPermItems is how many items the cutover's permission check compares.
func ahPermItems(p vsPair, usable bool, mode string) int64 {
	if usable && mode != vsVerifyDowntime {
		return p.Dirs
	}
	return p.Dirs + p.Files
}

func ahCountText(n int64) string {
	if n <= 0 {
		return "every folder"
	}
	return "about " + ahThousands(n) + " items"
}

// ahThousands writes n with thousands separators (3,000,000).
func ahThousands(n int64) string {
	s := rdyItoa(int(n))
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ---------------------------------------------------------------------
// The readiness card's view.

// ahItem is one check made ahead of the cutover, as the card shows it.
type ahItem struct {
	ID     string    `json:"id"`
	Title  string    `json:"title"`
	State  string    `json:"state"` // valid, stale, missing, failed, running, na
	At     time.Time `json:"at,omitempty"`
	Detail string    `json:"detail"`
	Action string    `json:"action,omitempty"`
	Label  string    `json:"label,omitempty"`
}

// ahView is what readiness shows of the checks made ahead.
type ahView struct {
	Items    []ahItem   `json:"items"`
	Downtime ahDowntime `json:"downtime"`
	Pressed  time.Time  `json:"pressed,omitempty"`
	Running  string     `json:"running,omitempty"`
	Remote   bool       `json:"remote,omitempty"`
}

// ahInput is what the console adds to readiness for live-target jobs.
type ahInput struct {
	Job          ahJob
	Basis        string // this computer's swap basis now; "" remote or unknown
	ShutdownSec  int64
	PrepareSec   int64
	RestartSec   int64
	Apps         *ceSubstep
	Rehearsal    *lcPrepRehearsal
	RehearsalErr string
	PowerControl bool
	Verify       string
}

// ahEvaluate builds the card's view from readiness' input. It reads
// nothing and changes nothing.
func ahEvaluate(in rdyInput, now time.Time) *ahView {
	a := in.Ahead
	plan := in.Plan
	if a == nil || plan == nil {
		return nil
	}
	v := &ahView{Pressed: a.Job.Pressed, Remote: in.SwapRemote || !rdyZero(in.TargetChecked)}
	for _, k := range ahKindOrder {
		if r := a.Job.Runs[k]; r.Running() {
			v.Running = k
		}
	}
	injects := a.Rehearsal != nil && a.Rehearsal.InjectsStorage
	dc := in.Roles != nil && in.Roles.Facts != nil && in.Roles.Facts.DomainDC
	swapReuse := ahReuse{Reused: false, Why: ""}

	// Windows swap and the WinRE storage driver.
	if vsFilesSystem(plan) {
		s := in.SwapCheck
		basis := a.Basis
		if v.Remote && s != nil {
			basis = s.Basis // the target judges its own basis
		}
		swapReuse = ahSwapReuse(s, plan.Job, basis, now)
		it := ahItem{ID: "swap", Title: "Windows swap at the restart", Action: "swapcheck", Label: "Check now"}
		switch {
		case s == nil || s.At.IsZero():
			it.State, it.Detail = "missing", "Not checked yet."
		case s.Error != "" || len(s.Blocks) > 0:
			it.State, it.At, it.Detail = "failed", s.At, sfCheckProblem(s, plan.Job, now)
		case swapReuse.Reused:
			it.State, it.At, it.Detail, it.Action, it.Label = "valid", s.At, "Valid until this computer's Windows Recovery, drivers or boot settings change, and for "+replAge(ahSwapReuseMax)+" at most: the cutover reuses it.", "", ""
		default:
			it.State, it.At, it.Detail = "stale", s.At, "Checked again at the cutover: "+swapReuse.Why+"."
		}
		v.Items = append(v.Items, it)
		if s != nil && (s.Storage != nil || s.WinRE != nil) {
			sv := sfStorageCheck(s.Storage, s.WinRE, injects)
			st := map[string]string{rdyPass: "valid", rdyFail: "failed", rdyWarn: "stale", rdyUnknown: "missing"}[sv.Status]
			si := ahItem{ID: "winre-storage", Title: "Windows Recovery sees the boot disk", State: st, At: s.At, Detail: sv.Detail}
			if sv.Status != rdyPass {
				si.Action, si.Label = "swapcheck", "Check again"
			}
			v.Items = append(v.Items, si)
			wi := ahItem{ID: "winpeshl", Title: "Windows Recovery start file", At: s.At, State: "valid"}
			switch {
			case s.WinRE == nil || !s.WinRE.Listed:
				wi.State, wi.Detail = "missing", "Not read: the recovery image could not be listed. The swap image step takes the image's own start file over either way (3.6.6)."
			case s.WinRE.Winpeshl && !s.WinRE.Tools:
				wi.State, wi.Detail = "failed", "The recovery image ships its own winpeshl.ini, owned by TrustedInstaller, and takeown.exe or icacls.exe is missing here, so the swap image step could not take it over."
			case s.WinRE.Winpeshl:
				wi.Detail = "The recovery image ships its own winpeshl.ini, owned by TrustedInstaller; the swap image step takes it over in its copy of the image (3.6.6)."
			default:
				wi.Detail = "The recovery image has no start file of its own; the swap image step writes one."
			}
			v.Items = append(v.Items, wi)
		}
	}

	// The Prepare rehearsal.
	ri := ahItem{ID: "rehearsal", Title: "Rehearsal of Prepare", State: "na", Detail: "Not available in this version: Prepare's writes are checked by the Windows swap check, and Prepare itself runs during the downtime."}
	if r := a.Rehearsal; r != nil {
		ri.At = r.At
		if r.OK {
			ri.State, ri.Detail = "valid", "Every write of Prepare was rehearsed: "+ceShortDur(int64(r.Seconds))+"."
		} else {
			ri.State, ri.Detail = "failed", rdyOr(r.Detail, "The rehearsal of Prepare failed.")
		}
	} else if a.RehearsalErr != "" && !strings.Contains(a.RehearsalErr, "not available") {
		ri.State, ri.Detail = "failed", a.RehearsalErr
	}
	v.Items = append(v.Items, ri)

	// Server roles, DC and shares (rules 298, 302).
	if r := in.Roles; r != nil {
		it := ahItem{ID: "roles", Title: "Server roles, domain controller and shares", Action: "rolecheck", Label: "Check now"}
		switch {
		case r.Unsupported:
			it.State, it.Detail, it.Action, it.Label = "na", "The old server's agent is too old to read its roles.", "", ""
		case r.Facts == nil:
			it.State, it.Detail = "missing", "Not read yet."
		case now.Sub(r.Facts.Checked) > ahRolesValid:
			it.State, it.At, it.Detail = "stale", r.Facts.Checked, "Read more than "+replAge(ahRolesValid)+" ago."
		default:
			it.State, it.At, it.Detail, it.Action, it.Label = "valid", r.Facts.Checked, "Valid for "+replAge(ahRolesValid)+"; the cutover reads the roles once more (a few seconds) to stop their services.", "", ""
			if dc {
				it.Detail += " Domain controller: Prepare marks the copy as restored from backup."
			}
		}
		v.Items = append(v.Items, it)
	}

	// Journal checkpoints and permissions per drive.
	for _, p := range plan.Pairs {
		if p.Dest == "" || !strings.EqualFold(p.FileSystem, "NTFS") {
			continue
		}
		L := strings.ToUpper(p.Letter) + ":"
		ji := ahItem{ID: "journal-" + strings.ToUpper(p.Letter), Title: "Journal checkpoint of " + L, At: p.LastOK}
		if ok, why := vsFinalEligible(p, p.FinalFrom.Scope, true, a.Verify); ok {
			ji.State, ji.Detail = "valid", "The final copy reads only what changed since the last complete pass."
		} else {
			ji.State, ji.Detail, ji.Action, ji.Label = "missing", "The final copy would walk every file: "+why+".", "refreshpass", "Run a refresh pass now"
			if p.NoJournal != "" && p.FinalFrom.ID == "" {
				ji.Detail = vsNoJournalText(p)
				ji.Action, ji.Label = vsJournalFix(p)
			}
		}
		v.Items = append(v.Items, ji)
		pi := ahItem{ID: "perms-" + strings.ToUpper(p.Letter), Title: "Permissions of " + L, Action: "secsweep", Label: "Run it now"}
		if s := p.SecSweep; s != nil {
			pi.At = s.At
		}
		if ok, why := vsSecSweepUsable(p, ""); !ok {
			pi.State, pi.Detail = "missing", "The cutover would compare every item: "+why+"."
		} else {
			pi.State, pi.Detail = "valid", "Every item was compared; the cutover checks only what the change journal lists since."
			if now.Sub(p.SecSweep.At) > ahSweepOldAge {
				pi.State = "stale"
			} else {
				pi.Action, pi.Label = "", ""
			}
			if n := len(p.SecSweep.Left); n > 0 {
				pi.Detail += " " + rdyCount(n, "item") + " still differ."
				pi.Action, pi.Label = "secsweep", "Check again"
			}
		}
		v.Items = append(v.Items, pi)
	}
	if v.Remote {
		for i := range v.Items {
			if a := v.Items[i].Action; a == "refreshpass" || a == "secsweep" {
				v.Items[i].Action, v.Items[i].Label = "", ""
				v.Items[i].Detail += " Run it on the target server, which holds the drive copies."
			}
		}
	}

	stopSec, roundSec, whole := ahRoundTimes(in.View.Status)
	v.Downtime = ahDowntimeOf(ahDowntimeInput{
		StopSec: stopSec, LastRoundSec: roundSec, LastRoundWhole: whole, WholeDrives: replWholeDrives(in.View.Status, roundSec), Apps: a.Apps,
		Plan: plan, Verify: a.Verify, Now: now, DC: dc,
		ShutdownSec: a.ShutdownSec, PrepareSec: a.PrepareSec, RestartSec: a.RestartSec,
		Rehearsal: a.Rehearsal, SwapReuse: swapReuse.Reused, SwapWhy: swapReuse.Why,
		PowerControl: a.PowerControl, Remote: v.Remote,
	})
	if vsFilesSystem(plan) && in.SwapCheck != nil && (in.SwapCheck.Storage != nil || in.SwapCheck.WinRE != nil) {
		if sv := sfStorageCheck(in.SwapCheck.Storage, in.SwapCheck.WinRE, injects); sv.Status == rdyFail {
			v.Downtime.Flags = append([]ahFlag{{ID: "winre-storage", Severity: "block", Text: "WinRE storage driver missing: " + sv.Detail + " The restart would not swap the old server in.", Action: "swapcheck", Label: "Check again"}}, v.Downtime.Flags...)
		}
	}
	return v
}
