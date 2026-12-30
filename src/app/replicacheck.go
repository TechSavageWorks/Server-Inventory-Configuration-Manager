package main

// Scheduled replica checks (AGENTS rule 216). On a
// schedule, or now, a migration plan VM's copy is started as its ordinary
// isolated test VM (the plan's own Test, on differencing disks), Windows is
// waited for through the Hyper-V heartbeat, read-only checks run inside it
// (services, domain controller services and shares, pings on the test
// network, the operator's own script), SQL Server is checked by the test
// VM's existing role checks, and the test VM is always removed again through
// End test. Every run keeps Pass, Review or Fail per check with what was
// expected and found, writes a report as a web page, Word and PDF, and can
// send an alert. Nothing here changes the old server, the copies or the plan
// beyond what Test and End test already do.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Run states, and check states (pass, warn, fail, skip).
const (
	rckRunning = "running"
	rckQueued  = "queued"
	rckPassed  = "passed"
	rckWarning = "warning"
	rckFailed  = "failed"
	rckStopped = "stopped"
	rckSkipped = "skipped"

	rckPass = "pass"
	rckWarn = "warn"
	rckFail = "fail"
	rckSkip = "skip"
)

// Steps of a run, in order.
const (
	rckStepStart   = "start"
	rckStepBoot    = "boot"
	rckStepSettle  = "settle"
	rckStepGuest   = "guest"
	rckStepSQL     = "sql"
	rckStepCleanup = "cleanup"
	rckStepReport  = "report"
)

var rckStepText = map[string]string{
	rckStepStart:   "Starting the test VM",
	rckStepBoot:    "Waiting for Windows to start",
	rckStepSettle:  "Letting services start",
	rckStepGuest:   "Checking inside Windows",
	rckStepSQL:     "Waiting for the SQL Server checks",
	rckStepCleanup: "Removing the test VM",
	rckStepReport:  "Writing the report",
}

const (
	rckDefaultBootMinutes = 15
	rckMinBootMinutes     = 5
	rckMaxBootMinutes     = 60
	rckMaxRuns            = 200
	rckMaxPing            = 10
	rckMaxServices        = 20
	rckMaxScriptBytes     = 64 << 10
	// rckLate: a scheduled time missed by more than this (the application
	// was closed) is skipped and the next one is used.
	rckLate = 6 * time.Hour
)

var (
	rckPollEvery = 15 * time.Second
	rckSettle    = 90 * time.Second
	rckSQLWait   = 30 * time.Minute
	rckRetryWait = time.Minute
	rckEndTries  = 3
)

var (
	rckTimePattern    = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	rckHostPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$`)
	rckServicePattern = regexp.MustCompile(`^[A-Za-z0-9_.$][A-Za-z0-9_.$ ()-]{0,255}$`)
)

// errRckNoAccount: no guest administrator account is held, so nothing can
// be read inside Windows.
var errRckNoAccount = errors.New("no guest administrator account is held")

// rckSchedule is one plan's replica check settings.
type rckSchedule struct {
	PlanID  string `json:"planId"`
	Enabled bool   `json:"enabled"`
	// Days are the weekdays (0 Sunday) it runs; empty is every day.
	Days []int `json:"days,omitempty"`
	// At is the local time, HH:MM.
	At string `json:"at"`
	// VMs are the plan VM IDs checked; empty is every VM in sync.
	VMs []string `json:"vms,omitempty"`
	// Ping are addresses or names pinged from inside the test VM; they
	// answer only when the plan gives test VMs a test switch.
	Ping []string `json:"ping,omitempty"`
	// Services must be running (names or display names).
	Services []string `json:"services,omitempty"`
	// Script is a .ps1 file on this computer whose text runs inside the
	// test VM: an error, a $false or a line starting with FAIL fails it, a
	// line starting with WARN asks for review.
	Script      string    `json:"script,omitempty"`
	BootMinutes int       `json:"bootMinutes,omitempty"`
	Next        time.Time `json:"next,omitempty"`
	Saved       time.Time `json:"saved,omitempty"`
}

type rckCheck struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Expected string `json:"expected,omitempty"`
	Found    string `json:"found,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

type rckRun struct {
	ID       string     `json:"id"`
	PlanID   string     `json:"planId"`
	Plan     string     `json:"plan"`
	VMID     string     `json:"vmId"`
	VM       string     `json:"vm"`
	TestVM   string     `json:"testVm,omitempty"`
	Trigger  string     `json:"trigger"` // schedule or manual
	State    string     `json:"state"`
	Step     string     `json:"step,omitempty"`
	StepText string     `json:"stepText,omitempty"`
	Message  string     `json:"message,omitempty"`
	Started  time.Time  `json:"started"`
	Finished time.Time  `json:"finished,omitempty"`
	BootSecs int        `json:"bootSeconds,omitempty"`
	Checks   []rckCheck `json:"checks,omitempty"`
	Cleaned  bool       `json:"cleaned,omitempty"`
	Report   string     `json:"report,omitempty"`
}

// rckGuestReq is what the guest engine's ReplicaCheck mode reads.
type rckGuestReq struct {
	Services []string `json:"services,omitempty"`
	Ping     []string `json:"ping,omitempty"`
	DC       bool     `json:"dc,omitempty"`
	Script   string   `json:"script,omitempty"`
}

type rckService struct {
	Name      string `json:"name"`
	Display   string `json:"display,omitempty"`
	State     string `json:"state,omitempty"`
	StartMode string `json:"startMode,omitempty"`
	Found     bool   `json:"found"`
	Asked     string `json:"asked,omitempty"`
}

type rckPing struct {
	Target string `json:"target"`
	OK     bool   `json:"ok"`
	MS     int    `json:"ms,omitempty"`
	Error  string `json:"error,omitempty"`
}

type rckScriptResult struct {
	Ran    bool   `json:"ran"`
	Failed bool   `json:"failed"`
	Warn   string `json:"warn,omitempty"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type rckGuestFacts struct {
	Computer      string           `json:"computer"`
	UptimeMinutes int              `json:"uptimeMinutes"`
	Stopped       []rckService     `json:"stopped"`
	Requested     []rckService     `json:"requested"`
	DC            *rckDCFacts      `json:"dc"`
	Pings         []rckPing        `json:"pings"`
	Script        *rckScriptResult `json:"script"`
}

type rckDCFacts struct {
	Services []rckService `json:"services"`
	Sysvol   bool         `json:"sysvol"`
	Netlogon bool         `json:"netlogon"`
}

// rckPlanInfo and rckVMInfo are what the scheduler reads of the plans.
type rckPlanInfo struct {
	ID   string      `json:"id"`
	Name string      `json:"name"`
	VMs  []rckVMInfo `json:"vms"`
}

type rckVMInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	State     string   `json:"state"`
	Seeded    bool     `json:"seeded"`
	Scheduled bool     `json:"scheduled"`
	Held      string   `json:"held,omitempty"`    // why nobody may touch its copies now
	Network   string   `json:"network,omitempty"` // the test switch
	Linux     bool     `json:"linux,omitempty"`
	Roles     []string `json:"roles,omitempty"`
}

// rckEligibleWhy says why a VM cannot be checked now ("" when it can).
func rckEligibleWhy(v rckVMInfo) string {
	switch {
	case v.State == mbTesting:
		return v.Name + " already has a test VM; end that test first"
	case v.State == mbDone || v.State == mbCutting:
		return v.Name + " is cut over; its copy is no longer a replica"
	case v.Held != "":
		return v.Name + "'s copy is not checked " + v.Held
	case v.Scheduled:
		return v.Name + " is scheduled to cut over"
	case !v.Seeded:
		return v.Name + " has no whole copy yet"
	case v.State != mbReady:
		return v.Name + " is not in sync; its last round must finish first"
	}
	return ""
}

// rckHeld says why the copies of vm can't be started as a test VM now, or "".
func rckHeld(vm *mbVM) string {
	if why := mbCopiesInUse(vm); why != "" {
		return why
	}
	if mbAwaitsSync(vm) {
		return "before its first sync after Migrate again"
	}
	return ""
}

// rckHost is what a run needs from the rest of the application.
type rckHost interface {
	Targets() []rckPlanInfo
	StartTest(ctx context.Context, planID, vmID string) error
	// TestOf returns the VM's test VM (nil when it has none) and its SQL
	// Server test check.
	TestOf(planID, vmID string) (*mbTest, *rcTestCheck, error)
	Heartbeat(ctx context.Context, planID, vmID string, test mbTest) (state, heartbeat string, err error)
	Guest(ctx context.Context, planID, vmID string, test mbTest, req rckGuestReq) (rckGuestFacts, error)
	EndTest(ctx context.Context, planID, vmID string) error
	ReadScript(path string) (string, error)
	WriteReport(run rckRun) (string, error)
	Alert(run rckRun)
	Log(vm, text string)
}

type rckJob struct {
	PlanID  string `json:"planId"`
	VMID    string `json:"vmId"`
	VM      string `json:"vm"`
	Trigger string `json:"trigger"`
}

type rckFile struct {
	Schedules map[string]*rckSchedule `json:"schedules"`
	Runs      []rckRun                `json:"runs"`
	// Running is the check under way, saved as soon as its test VM is
	// made, so a restart can find the test VM and remove it.
	Running *rckRun `json:"running,omitempty"`
}

type rckRunner struct {
	mu      sync.Mutex
	path    string
	host    rckHost
	data    rckFile
	queue   []rckJob
	active  *rckRun
	cancel  context.CancelFunc
	working bool
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) bool
	// cleanup holds runs a restart interrupted whose test VM may remain.
	cleanup []rckRun
}

func newRCKRunner(path string, host rckHost) *rckRunner {
	return &rckRunner{path: path, host: host, data: rckFile{Schedules: map[string]*rckSchedule{}}, now: time.Now,
		sleep: func(ctx context.Context, d time.Duration) bool {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return false
			case <-t.C:
				return true
			}
		}}
}

// Open reads the saved schedules and runs. A run the application stopped
// in the middle is marked stopped, and its test VM is removed by
// CleanUpInterrupted.
func (r *rckRunner) Open() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	raw, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var f rckFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	if f.Schedules == nil {
		f.Schedules = map[string]*rckSchedule{}
	}
	if f.Running != nil {
		f.Runs = append(f.Runs, *f.Running)
		f.Running = nil
	}
	for i := range f.Runs {
		run := &f.Runs[i]
		if run.State == rckRunning || run.State == rckQueued {
			if run.TestVM != "" && !run.Cleaned {
				r.cleanup = append(r.cleanup, *run)
			}
			run.State, run.Step, run.StepText = rckStopped, "", ""
			run.Message = "The application stopped during this check. Its test VM is removed when the application starts again."
			if run.Finished.IsZero() {
				run.Finished = r.now().UTC()
			}
		}
	}
	r.data = f
	return r.saveLocked()
}

func (r *rckRunner) saveLocked() error {
	if r.path == "" {
		return nil
	}
	if len(r.data.Runs) > rckMaxRuns {
		r.data.Runs = r.data.Runs[len(r.data.Runs)-rckMaxRuns:]
	}
	r.data.Running = nil
	if r.active != nil && r.active.TestVM != "" && !r.active.Cleaned {
		cur := *r.active
		cur.Checks = append([]rckCheck(nil), cur.Checks...)
		r.data.Running = &cur
	}
	raw, err := json.MarshalIndent(r.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

// CleanUpInterrupted ends the test VMs of runs a restart stopped, only
// while the plan VM's test VM still has the name the run made.
func (r *rckRunner) CleanUpInterrupted(ctx context.Context) {
	r.mu.Lock()
	list := r.cleanup
	r.cleanup = nil
	r.mu.Unlock()
	for _, run := range list {
		test, _, err := r.host.TestOf(run.PlanID, run.VMID)
		if err != nil || test == nil || !strings.EqualFold(test.Name, run.TestVM) {
			continue
		}
		err = r.host.EndTest(ctx, run.PlanID, run.VMID)
		r.mu.Lock()
		for i := range r.data.Runs {
			if r.data.Runs[i].ID == run.ID {
				if err == nil {
					r.data.Runs[i].Cleaned = true
					r.data.Runs[i].Message = "The application stopped during this check; its test VM " + run.TestVM + " was removed when it started again."
				} else {
					r.data.Runs[i].Message = "The application stopped during this check, and its test VM " + run.TestVM + " could not be removed: " + err.Error() + ". Use End test on the VM."
				}
			}
		}
		r.saveLocked()
		r.mu.Unlock()
		if err == nil {
			r.host.Log(run.VM, "Replica check: removed the test VM "+run.TestVM+" that an interrupted check left.")
		}
	}
}

// rckCheckSchedule checks and tidies a schedule the page sent.
func rckCheckSchedule(s *rckSchedule) error {
	s.At = strings.TrimSpace(s.At)
	if s.At == "" {
		s.At = "02:00"
	}
	if !rckTimePattern.MatchString(s.At) {
		return &userMsg{Say: "The time " + s.At + " is not a time of day", Do: "Pick a time such as 2:00 AM"}
	}
	seen := map[int]bool{}
	days := []int{}
	for _, d := range s.Days {
		if d < 0 || d > 6 {
			return &userMsg{Say: "A day of the week is not valid", Do: "Tick the days again"}
		}
		if !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
	}
	sort.Ints(days)
	if len(days) == 7 {
		days = nil
	}
	s.Days = days
	if s.BootMinutes == 0 {
		s.BootMinutes = rckDefaultBootMinutes
	}
	if s.BootMinutes < rckMinBootMinutes || s.BootMinutes > rckMaxBootMinutes {
		return &userMsg{Say: fmt.Sprintf("Windows may take %d to %d minutes to start", rckMinBootMinutes, rckMaxBootMinutes), Do: "Choose a time in that range"}
	}
	clean := func(list []string, max int, pattern *regexp.Regexp, what string) ([]string, error) {
		out := []string{}
		for _, item := range list {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if !pattern.MatchString(item) {
				return nil, &userMsg{Say: item + " is not a " + what, Do: "Check the " + what + "s"}
			}
			dup := false
			for _, o := range out {
				dup = dup || strings.EqualFold(o, item)
			}
			if !dup {
				out = append(out, item)
			}
		}
		if len(out) > max {
			return nil, &userMsg{Say: fmt.Sprintf("At most %d %ss can be checked", max, what), Do: "Remove some"}
		}
		return out, nil
	}
	var err error
	if s.Ping, err = clean(s.Ping, rckMaxPing, rckHostPattern, "address or name to ping"); err != nil {
		return err
	}
	if s.Services, err = clean(s.Services, rckMaxServices, rckServicePattern, "service name"); err != nil {
		return err
	}
	s.Script = strings.TrimSpace(s.Script)
	if s.Script != "" {
		full := len(s.Script) > 2 && (s.Script[1] == ':' || strings.HasPrefix(s.Script, `\\`))
		if !full || !strings.EqualFold(filepath.Ext(s.Script), ".ps1") || strings.Contains(s.Script, "..") {
			return &userMsg{Say: "The check script must be a full path to a .ps1 file on this computer", Do: "Use Browse to pick it"}
		}
	}
	ids := []string{}
	for _, id := range s.VMs {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	s.VMs = ids
	return nil
}

// rckNextDue is the next scheduled time after after, in local time.
func rckNextDue(s rckSchedule, after time.Time) time.Time {
	if !s.Enabled || !rckTimePattern.MatchString(s.At) {
		return time.Time{}
	}
	h, _ := strconv.Atoi(s.At[:2])
	m, _ := strconv.Atoi(s.At[3:])
	local := after.Local()
	for d := 0; d <= 8; d++ {
		day := local.AddDate(0, 0, d)
		at := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, time.Local)
		if !at.After(after) {
			continue
		}
		ok := len(s.Days) == 0
		for _, w := range s.Days {
			ok = ok || int(at.Weekday()) == w
		}
		if ok {
			return at.UTC()
		}
	}
	return time.Time{}
}

// SaveSchedule stores a plan's schedule ("" plan names are refused).
func (r *rckRunner) SaveSchedule(s rckSchedule) (rckSchedule, error) {
	if strings.TrimSpace(s.PlanID) == "" {
		return s, &userMsg{Say: "No plan was named", Do: "Open the plan and try again"}
	}
	found := false
	for _, p := range r.host.Targets() {
		found = found || p.ID == s.PlanID
	}
	if !found {
		return s, &userMsg{Say: "That plan no longer exists", Do: "Refresh the list"}
	}
	if err := rckCheckSchedule(&s); err != nil {
		return s, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	s.Saved = now.UTC()
	s.Next = rckNextDue(s, now)
	saved := s
	r.data.Schedules[s.PlanID] = &saved
	return s, r.saveLocked()
}

// Forget drops a deleted plan's schedule.
func (r *rckRunner) Forget(planID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.data.Schedules[planID]; ok {
		delete(r.data.Schedules, planID)
		r.saveLocked()
	}
}

// RunNow queues the VMs given (or every VM in sync) of one plan. It answers
// what was queued and why each other VM was left out.
func (r *rckRunner) RunNow(planID string, vmIDs []string) (queued []string, skipped map[string]string, err error) {
	var plan *rckPlanInfo
	for _, p := range r.host.Targets() {
		if p.ID == planID {
			p := p
			plan = &p
		}
	}
	if plan == nil {
		return nil, nil, &userMsg{Say: "That plan no longer exists", Do: "Refresh the list"}
	}
	jobs, skipped := r.pick(*plan, vmIDs, "manual")
	if len(jobs) == 0 {
		reasons := []string{}
		for _, why := range skipped {
			reasons = append(reasons, why)
		}
		sort.Strings(reasons)
		if len(reasons) == 0 {
			return nil, skipped, &userMsg{Say: "No VM of " + plan.Name + " can be checked", Do: "Wait until a VM is in sync"}
		}
		return nil, skipped, &userMsg{Say: "Nothing was checked: " + strings.Join(reasons, "; "), Do: "Check again once the VM is in sync"}
	}
	r.mu.Lock()
	for _, j := range jobs {
		if !r.queuedLocked(j.PlanID, j.VMID) {
			r.queue = append(r.queue, j)
			queued = append(queued, j.VM)
		}
	}
	r.mu.Unlock()
	r.kick()
	return queued, skipped, nil
}

func (r *rckRunner) queuedLocked(planID, vmID string) bool {
	if r.active != nil && r.active.PlanID == planID && r.active.VMID == vmID {
		return true
	}
	for _, q := range r.queue {
		if q.PlanID == planID && q.VMID == vmID {
			return true
		}
	}
	return false
}

func (r *rckRunner) pick(plan rckPlanInfo, vmIDs []string, trigger string) ([]rckJob, map[string]string) {
	want := map[string]bool{}
	for _, id := range vmIDs {
		want[id] = true
	}
	skipped := map[string]string{}
	jobs := []rckJob{}
	for _, v := range plan.VMs {
		if len(want) > 0 && !want[v.ID] {
			continue
		}
		if why := rckEligibleWhy(v); why != "" {
			// A plan-wide pass leaves out VMs not copied yet without a word.
			if len(want) > 0 || v.Seeded {
				skipped[v.Name] = why
			}
			continue
		}
		if v.Linux {
			skipped[v.Name] = v.Name + " runs Linux; replica checks read Windows"
			continue
		}
		jobs = append(jobs, rckJob{PlanID: plan.ID, VMID: v.ID, VM: v.Name, Trigger: trigger})
	}
	return jobs, skipped
}

// Stop ends the running check of a plan (or every check when planID is
// "") and drops the queued ones. The test VM is still removed.
func (r *rckRunner) Stop(planID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	keep := r.queue[:0]
	for _, q := range r.queue {
		if planID != "" && q.PlanID != planID {
			keep = append(keep, q)
		}
	}
	r.queue = keep
	if r.active != nil && r.cancel != nil && (planID == "" || r.active.PlanID == planID) {
		r.cancel()
	}
}

// Tick queues what is due. Missed times (the application was closed for
// more than rckLate) are logged and skipped.
func (r *rckRunner) Tick() {
	now := r.now()
	targets := r.host.Targets()
	byID := map[string]rckPlanInfo{}
	for _, p := range targets {
		byID[p.ID] = p
	}
	r.mu.Lock()
	type due struct {
		s    rckSchedule
		late bool
	}
	list := []due{}
	for id, s := range r.data.Schedules {
		if _, ok := byID[id]; !ok || !s.Enabled {
			continue
		}
		if s.Next.IsZero() {
			s.Next = rckNextDue(*s, now)
			continue
		}
		if now.Before(s.Next) {
			continue
		}
		list = append(list, due{*s, now.Sub(s.Next) > rckLate})
		s.Next = rckNextDue(*s, now)
	}
	if len(list) > 0 {
		r.saveLocked()
	}
	r.mu.Unlock()
	for _, d := range list {
		plan := byID[d.s.PlanID]
		if d.late {
			r.host.Log("", "Replica checks of plan "+plan.Name+" were due while the application was closed; the next ones run at their next scheduled time.")
			continue
		}
		jobs, skipped := r.pick(plan, d.s.VMs, "schedule")
		r.mu.Lock()
		for _, j := range jobs {
			if !r.queuedLocked(j.PlanID, j.VMID) {
				r.queue = append(r.queue, j)
			}
		}
		for name, why := range skipped {
			r.data.Runs = append(r.data.Runs, rckRun{ID: rckRunID(now, plan.ID, name), PlanID: plan.ID, Plan: plan.Name, VM: name, Trigger: "schedule",
				State: rckSkipped, Message: "Not checked: " + why + ".", Started: now.UTC(), Finished: now.UTC()})
		}
		r.saveLocked()
		r.mu.Unlock()
	}
	r.kick()
}

func rckRunID(t time.Time, planID, vm string) string {
	return fmt.Sprintf("%s-%s-%s", t.UTC().Format("20060102T150405.000"), safeRCKPart(planID), safeRCKPart(vm))
}

func safeRCKPart(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' {
			b.WriteRune(c)
		}
		if b.Len() >= 24 {
			break
		}
	}
	return b.String()
}

// kick starts the worker when it is not running.
func (r *rckRunner) kick() {
	r.mu.Lock()
	if r.working || len(r.queue) == 0 {
		r.mu.Unlock()
		return
	}
	r.working = true
	r.mu.Unlock()
	go r.work()
}

func (r *rckRunner) work() {
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.working = false
			r.mu.Unlock()
			return
		}
		job := r.queue[0]
		r.queue = r.queue[1:]
		r.mu.Unlock()
		r.runOne(job)
	}
}

// Wait blocks until the queue is empty (tests).
func (r *rckRunner) Wait() {
	for {
		r.mu.Lock()
		busy := r.working
		r.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *rckRunner) setLocked(run *rckRun, step string) {
	run.Step, run.StepText = step, rckStepText[step]
	r.active = run
}

func (r *rckRunner) step(run *rckRun, step string) {
	r.mu.Lock()
	r.setLocked(run, step)
	r.mu.Unlock()
}

func (r *rckRunner) runOne(job rckJob) {
	var plan *rckPlanInfo
	var vm *rckVMInfo
	for _, p := range r.host.Targets() {
		if p.ID != job.PlanID {
			continue
		}
		for _, v := range p.VMs {
			if v.ID == job.VMID {
				p, v := p, v
				plan, vm = &p, &v
			}
		}
	}
	now := r.now()
	run := &rckRun{ID: rckRunID(now, job.PlanID, job.VM), PlanID: job.PlanID, VMID: job.VMID, VM: job.VM, Trigger: job.Trigger, State: rckRunning, Started: now.UTC()}
	finish := func() {
		r.mu.Lock()
		run.Step, run.StepText = "", ""
		if run.Finished.IsZero() {
			run.Finished = r.now().UTC()
		}
		r.data.Runs = append(r.data.Runs, *run)
		r.active, r.cancel = nil, nil
		r.saveLocked()
		r.mu.Unlock()
	}
	if plan == nil || vm == nil {
		run.State, run.Message = rckSkipped, "Not checked: the VM is no longer in its plan."
		finish()
		return
	}
	run.Plan = plan.Name
	if why := rckEligibleWhy(*vm); why != "" {
		run.State, run.Message = rckSkipped, "Not checked: "+why+"."
		finish()
		return
	}
	r.mu.Lock()
	sched := rckSchedule{}
	if s := r.data.Schedules[job.PlanID]; s != nil {
		sched = *s
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.setLocked(run, rckStepStart)
	r.mu.Unlock()
	defer cancel()
	if sched.BootMinutes == 0 {
		sched.BootMinutes = rckDefaultBootMinutes
	}
	r.host.Log(vm.Name, "Replica check: starting the isolated test VM ("+map[string]string{"manual": "asked for now", "schedule": "scheduled"}[job.Trigger]+").")

	r.check(ctx, run, plan, vm, sched)

	// Always clean up, even when the check was stopped.
	r.step(run, rckStepCleanup)
	r.cleanUp(run)
	run.State = rckVerdict(run.Checks)
	if ctx.Err() != nil {
		run.State = rckStopped
		if run.Message == "" {
			run.Message = "Stopped before every check ran."
		}
	}
	if run.Message == "" {
		run.Message = rckSummary(run)
	}
	r.step(run, rckStepReport)
	run.Finished = r.now().UTC()
	if path, err := r.host.WriteReport(*run); err == nil {
		run.Report = path
	} else {
		r.host.Log(vm.Name, "Replica check: the report could not be written: "+err.Error())
	}
	r.host.Log(vm.Name, "Replica check "+run.State+": "+run.Message)
	finish()
	if run.State == rckFailed || run.State == rckWarning {
		r.host.Alert(*run)
	}
}

func (r *rckRunner) add(run *rckRun, c rckCheck) {
	r.mu.Lock()
	run.Checks = append(run.Checks, c)
	r.mu.Unlock()
}

// check runs every check of one VM; cleanup is the caller's.
func (r *rckRunner) check(ctx context.Context, run *rckRun, plan *rckPlanInfo, vm *rckVMInfo, sched rckSchedule) {
	start := r.now()
	// A test VM someone else started is never this check's: skip the VM
	// and leave that test alone.
	if prior, _, perr := r.host.TestOf(plan.ID, vm.ID); perr == nil && prior != nil {
		r.add(run, rckCheck{Name: "Start the test VM", State: rckSkip, Expected: "No other test of this VM running", Found: "The test VM " + prior.Name + " was started outside this check; it is left as it is"})
		return
	}
	err := r.host.StartTest(ctx, plan.ID, vm.ID)
	test, _, _ := r.host.TestOf(plan.ID, vm.ID)
	if test != nil {
		r.mu.Lock()
		run.TestVM = test.Name
		r.saveLocked()
		r.mu.Unlock()
	}
	if err != nil {
		r.add(run, rckCheck{Name: "Start the test VM", State: rckFail, Expected: "An isolated test VM on differencing disks of the copy", Found: strings.TrimSuffix(err.Error(), ".")})
		return
	}
	if test == nil {
		r.add(run, rckCheck{Name: "Start the test VM", State: rckFail, Expected: "A test VM", Found: "No test VM was recorded"})
		return
	}
	r.add(run, rckCheck{Name: "Start the test VM", State: rckPass, Expected: "An isolated test VM on differencing disks of the copy", Found: test.Name + " started" + map[bool]string{true: " on the test switch " + vm.Network, false: " with no network"}[vm.Network != ""]})

	// Windows: the Hyper-V heartbeat.
	r.step(run, rckStepBoot)
	deadline := start.Add(time.Duration(sched.BootMinutes) * time.Minute)
	state, heartbeat, lastErr := "", "", error(nil)
	for {
		if cur, _, _ := r.host.TestOf(plan.ID, vm.ID); cur == nil || !strings.EqualFold(cur.Name, test.Name) {
			r.add(run, rckCheck{Name: "Windows started", State: rckFail, Expected: "The test VM keeps running until the check ends", Found: "The test VM was ended outside the check"})
			return
		} else {
			test = cur
		}
		state, heartbeat, lastErr = r.host.Heartbeat(ctx, plan.ID, vm.ID, *test)
		if lastErr == nil && strings.HasPrefix(strings.ToLower(heartbeat), "ok") {
			break
		}
		if ctx.Err() != nil {
			return
		}
		if !r.now().Before(deadline) {
			found := "Heartbeat " + rckOr(heartbeat, "not answering") + ", VM " + rckOr(state, "state unknown")
			if lastErr != nil {
				found = lastErr.Error()
			}
			r.add(run, rckCheck{Name: "Windows started", State: rckFail, Expected: fmt.Sprintf("The Hyper-V heartbeat answers within %d minutes", sched.BootMinutes), Found: found,
				Evidence: "Open the test VM's console while it runs next time to see where Windows stops, or use Diagnose start problem."})
			return
		}
		if !r.sleep(ctx, rckPollEvery) {
			return
		}
	}
	boot := r.now().Sub(start)
	r.mu.Lock()
	run.BootSecs = int(boot / time.Second)
	r.mu.Unlock()
	r.add(run, rckCheck{Name: "Windows started", State: rckPass, Expected: fmt.Sprintf("The Hyper-V heartbeat answers within %d minutes", sched.BootMinutes), Found: "Heartbeat " + heartbeat + " after " + rckDuration(boot)})

	r.step(run, rckStepSettle)
	if !r.sleep(ctx, rckSettle) {
		return
	}

	// Inside Windows: services, the domain controller and the script.
	r.step(run, rckStepGuest)
	req := rckGuestReq{Services: sched.Services, DC: rcHas(vm.Roles, rcRoleDC)}
	if vm.Network != "" {
		req.Ping = sched.Ping
	}
	scriptErr := ""
	if sched.Script != "" {
		text, err := r.host.ReadScript(sched.Script)
		if err != nil {
			scriptErr = err.Error()
		} else {
			req.Script = text
		}
	}
	var facts rckGuestFacts
	var guestErr error
	for try := 0; try < 3; try++ {
		facts, guestErr = r.host.Guest(ctx, plan.ID, vm.ID, *test, req)
		if guestErr != nil || !rckServicesStarting(req, facts) || ctx.Err() != nil {
			break
		}
		// A service asked for is still starting: give it another minute.
		if !r.sleep(ctx, rckRetryWait) {
			return
		}
	}
	switch {
	case errors.Is(guestErr, errRckNoAccount):
		r.add(run, rckCheck{Name: "Inside Windows", State: rckSkip, Expected: "Services, pings and the check script read inside Windows", Found: "Not read: no guest administrator account is held",
			Evidence: "Enter a guest administrator account (Prepare and fix up, or the SQL Server checks' account box). .\\Administrator always signs in on an isolated test VM."})
	case guestErr != nil:
		if ctx.Err() != nil {
			return
		}
		r.add(run, rckCheck{Name: "Inside Windows", State: rckFail, Expected: "PowerShell Direct reaches Windows in the test VM", Found: strings.TrimSuffix(guestErr.Error(), ".")})
	default:
		for _, c := range rckJudgeGuest(req, facts) {
			r.add(run, c)
		}
	}
	if scriptErr != "" {
		r.add(run, rckCheck{Name: "Check script", State: rckFail, Expected: "The script " + filepath.Base(sched.Script) + " runs inside the test VM", Found: "Could not read it on this computer: " + scriptErr})
	}
	if len(sched.Ping) > 0 && vm.Network == "" {
		r.add(run, rckCheck{Name: "Ping", State: rckSkip, Expected: "Replies from " + strings.Join(sched.Ping, ", "), Found: "Not tried: test VMs of this plan have no network",
			Evidence: "Choose a test switch in the plan's settings (an isolated one) to ping from the test VM."})
	}

	// SQL Server: the test VM's own role checks (rolecut_testvm.go).
	if rcHas(vm.Roles, rcRoleSQL) {
		r.step(run, rckStepSQL)
		r.add(run, r.waitSQL(ctx, run, plan.ID, vm.ID, test.Name))
	}
}

// waitSQL waits for the SQL Server checks the test VM's start began.
func (r *rckRunner) waitSQL(ctx context.Context, run *rckRun, planID, vmID, testName string) rckCheck {
	c := rckCheck{Name: "SQL Server", Expected: "SQL Server starts and its databases are online on the test VM"}
	until := r.now().Add(rckSQLWait)
	for {
		_, tc, _ := r.host.TestOf(planID, vmID)
		if tc != nil && strings.EqualFold(tc.TestVM, testName) && !tc.Started.Before(run.Started.Add(-time.Second)) {
			switch tc.State {
			case rcPassed:
				c.State, c.Found = rckPass, tc.Message
				return c
			case rcWarning:
				c.State, c.Found = rckWarn, tc.Message
				return c
			case rcFailed:
				c.State, c.Found = rckFail, tc.Message
				return c
			case rcAccount, rcUnreached, rcSkipped:
				c.State, c.Found = rckSkip, tc.Message
				return c
			}
		}
		if ctx.Err() != nil || !r.now().Before(until) {
			c.State, c.Found = rckWarn, "The SQL Server checks did not finish in time"
			return c
		}
		if !r.sleep(ctx, rckPollEvery) {
			c.State, c.Found = rckSkip, "Stopped before the SQL Server checks finished"
			return c
		}
	}
}

// cleanUp ends the test VM, tried a few times; only the run's own test VM.
func (r *rckRunner) cleanUp(run *rckRun) {
	if run.TestVM == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	var err error
	for try := 0; try < rckEndTries; try++ {
		test, _, terr := r.host.TestOf(run.PlanID, run.VMID)
		if terr == nil && (test == nil || !strings.EqualFold(test.Name, run.TestVM)) {
			run.Cleaned = true
			r.add(run, rckCheck{Name: "Remove the test VM", State: rckPass, Expected: "The test VM and its differencing disks are removed", Found: run.TestVM + " was already removed"})
			return
		}
		if err = r.host.EndTest(ctx, run.PlanID, run.VMID); err == nil {
			run.Cleaned = true
			r.add(run, rckCheck{Name: "Remove the test VM", State: rckPass, Expected: "The test VM and its differencing disks are removed", Found: run.TestVM + " removed; syncs resume"})
			return
		}
		if !r.sleep(ctx, rckRetryWait) {
			break
		}
	}
	r.add(run, rckCheck{Name: "Remove the test VM", State: rckFail, Expected: "The test VM and its differencing disks are removed", Found: "Not removed: " + strings.TrimSuffix(err.Error(), "."),
		Evidence: "Use End test on the VM in Migration plans. Syncs of the VM wait until it is removed."})
}

// rckServicesStarting: a service asked for is Start Pending.
func rckServicesStarting(req rckGuestReq, f rckGuestFacts) bool {
	for _, s := range f.Requested {
		if s.Found && strings.EqualFold(s.State, "Start Pending") {
			return true
		}
	}
	return false
}

// rckBenign are automatic services that normally stop by themselves or
// need the network, which an isolated test VM lacks.
var rckBenign = map[string]bool{
	"gupdate": true, "gupdatem": true, "edgeupdate": true, "edgeupdatem": true, "sppsvc": true, "remoteregistry": true,
	"mapsbroker": true, "cdpsvc": true, "tiledatamodelsvc": true, "wbiosrvc": true, "shellhwdetection": true,
	"trustedinstaller": true, "sysmain": true, "dosvc": true, "usosvc": true, "waasmedicsvc": true, "wuauserv": true,
	"bits": true, "onesyncsvc": true, "googleupdater": true, "stisvc": true, "wscsvc": true, "sens": false,
	"intelaudioservice": true, "rtkaudiouniversalservice": true, "brokerinfrastructure": false, "dmwappushservice": true,
}

func rckIsBenign(name string) bool {
	n := strings.ToLower(name)
	if rckBenign[n] {
		return true
	}
	for _, p := range []string{"clr_optimization_", "onesyncsvc_", "cdpusersvc_", "googleupdater", "edgeupdate"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// rckJudgeGuest turns what the guest engine read into checks.
func rckJudgeGuest(req rckGuestReq, f rckGuestFacts) []rckCheck {
	out := []rckCheck{}
	// Automatic services that are not running.
	bad := []string{}
	for _, s := range f.Stopped {
		if !rckIsBenign(s.Name) {
			bad = append(bad, rckOr(s.Display, s.Name))
		}
	}
	svc := rckCheck{Name: "Automatic services", Expected: "Every service set to start automatically is running"}
	if len(bad) == 0 {
		svc.State, svc.Found = rckPass, "Every automatic service is running"
	} else {
		sort.Strings(bad)
		svc.State = rckWarn
		svc.Found = fmt.Sprintf("%d not running: %s", len(bad), rckList(bad, 8))
		svc.Evidence = "On an isolated test VM, services that need the network may stop. Check the ones the server's work needs."
	}
	out = append(out, svc)
	for _, s := range f.Requested {
		c := rckCheck{Name: "Service " + rckOr(s.Asked, s.Name), Expected: "Running"}
		switch {
		case !s.Found:
			c.State, c.Found = rckFail, "Not installed"
		case strings.EqualFold(s.State, "Running"):
			c.State, c.Found = rckPass, "Running"
		default:
			c.State, c.Found = rckFail, rckOr(s.State, "Not running")+" (start mode "+rckOr(s.StartMode, "unknown")+")"
		}
		out = append(out, c)
	}
	if req.DC {
		if f.DC == nil {
			out = append(out, rckCheck{Name: "Domain controller", State: rckFail, Expected: "Directory services read", Found: "Not read"})
		} else {
			critical, other := []string{}, []string{}
			for _, s := range f.DC.Services {
				if strings.EqualFold(s.State, "Running") {
					continue
				}
				what := s.Name + " " + rckOr(s.State, "not installed")
				switch strings.ToLower(s.Name) {
				case "ntds", "netlogon", "kdc":
					critical = append(critical, what)
				default:
					other = append(other, what)
				}
			}
			c := rckCheck{Name: "Domain controller services", Expected: "NTDS, Netlogon, Kdc, DNS and DFSR running"}
			switch {
			case len(critical) > 0:
				c.State, c.Found = rckFail, strings.Join(append(critical, other...), ", ")
			case len(other) > 0:
				c.State, c.Found = rckWarn, strings.Join(other, ", ")
			default:
				c.State, c.Found = rckPass, "All running"
			}
			out = append(out, c)
			sh := rckCheck{Name: "SYSVOL and NETLOGON shares", Expected: "Both shared"}
			if f.DC.Sysvol && f.DC.Netlogon {
				sh.State, sh.Found = rckPass, "Both shared"
			} else {
				missing := []string{}
				if !f.DC.Sysvol {
					missing = append(missing, "SYSVOL")
				}
				if !f.DC.Netlogon {
					missing = append(missing, "NETLOGON")
				}
				sh.State, sh.Found = rckWarn, strings.Join(missing, " and ")+" not shared"
				sh.Evidence = "An isolated domain controller can wait for a replication partner before it shares SYSVOL; check it if the copy is meant to start alone."
			}
			out = append(out, sh)
		}
	}
	for _, p := range f.Pings {
		c := rckCheck{Name: "Ping " + p.Target, Expected: "Replies"}
		if p.OK {
			c.State, c.Found = rckPass, fmt.Sprintf("Replied in %d ms", p.MS)
		} else {
			c.State, c.Found = rckFail, "No reply"
			if p.Error != "" {
				c.Found += ": " + p.Error
			}
		}
		out = append(out, c)
	}
	if req.Script != "" {
		c := rckCheck{Name: "Check script", Expected: "Runs without an error, a $false or a FAIL line"}
		s := f.Script
		switch {
		case s == nil || !s.Ran:
			c.State, c.Found = rckFail, "Did not run"
		case s.Failed:
			c.State, c.Found = rckFail, rckOr(s.Error, "Failed")
		case s.Warn != "":
			c.State, c.Found = rckWarn, s.Warn
		default:
			c.State, c.Found = rckPass, "Passed"
		}
		if s != nil && s.Output != "" {
			c.Evidence = s.Output
		}
		out = append(out, c)
	}
	return out
}

// rckVerdict: any fail fails; any warn or skip asks for review.
func rckVerdict(checks []rckCheck) string {
	state := rckPassed
	if len(checks) == 0 {
		return rckFailed
	}
	for _, c := range checks {
		switch c.State {
		case rckFail:
			return rckFailed
		case rckWarn, rckSkip:
			state = rckWarning
		}
	}
	return state
}

func rckSummary(run *rckRun) string {
	pass, warn, fail := 0, 0, 0
	for _, c := range run.Checks {
		switch c.State {
		case rckPass:
			pass++
		case rckFail:
			fail++
		default:
			warn++
		}
	}
	switch run.State {
	case rckPassed:
		return fmt.Sprintf("The copy of %s starts and every check passed (%d).", run.VM, pass)
	case rckWarning:
		return fmt.Sprintf("The copy of %s starts; %d check(s) to look at, %d passed.", run.VM, warn, pass)
	}
	first := ""
	for _, c := range run.Checks {
		if c.State == rckFail {
			first = c.Name + ": " + c.Found
			break
		}
	}
	return fmt.Sprintf("%d check(s) of the copy of %s failed. %s.", fail, run.VM, strings.TrimSuffix(first, "."))
}

func rckOr(s, alt string) string {
	if strings.TrimSpace(s) == "" {
		return alt
	}
	return s
}

func rckList(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + fmt.Sprintf(" and %d more", len(items)-max)
}

func rckDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d/time.Second))
	}
	return fmt.Sprintf("%d min %d s", int(d/time.Minute), int(d%time.Minute/time.Second))
}

// rckView is what the page reads.
type rckView struct {
	Schedules []rckSchedule `json:"schedules"`
	Active    *rckRun       `json:"active,omitempty"`
	Queued    []rckJob      `json:"queued"`
	// Runs are the newest first, at most 100.
	Runs []rckRun `json:"runs"`
}

func (r *rckRunner) View() rckView {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := rckView{Schedules: []rckSchedule{}, Queued: append([]rckJob{}, r.queue...), Runs: []rckRun{}}
	for _, s := range r.data.Schedules {
		v.Schedules = append(v.Schedules, *s)
	}
	sort.Slice(v.Schedules, func(i, j int) bool { return v.Schedules[i].PlanID < v.Schedules[j].PlanID })
	if r.active != nil {
		a := *r.active
		a.Checks = append([]rckCheck{}, a.Checks...)
		v.Active = &a
	}
	for i := len(r.data.Runs) - 1; i >= 0 && len(v.Runs) < 100; i-- {
		v.Runs = append(v.Runs, r.data.Runs[i])
	}
	return v
}

// Run finds a finished run by ID.
func (r *rckRunner) Run(id string) (rckRun, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.data.Runs {
		if strings.EqualFold(run.ID, id) {
			return run, true
		}
	}
	return rckRun{}, false
}

// rckReportDoc is the report of one run.
func rckReportDoc(run rckRun) srDoc {
	verdict := map[string][2]string{
		rckPassed:  {"Passed", srGood},
		rckWarning: {"Check these", srWarn},
		rckFailed:  {"Failed", srBad},
		rckStopped: {"Stopped", srWarn},
		rckSkipped: {"Not checked", srWarn},
	}[run.State]
	if verdict[0] == "" {
		verdict = [2]string{run.State, ""}
	}
	pass, warn, fail := 0, 0, 0
	rows := []srRow{}
	for _, c := range run.Checks {
		text, tone := map[string][2]string{rckPass: {"Pass", srGood}, rckWarn: {"Review", srWarn}, rckSkip: {"Not checked", srWarn}, rckFail: {"Fail", srBad}}[c.State][0], map[string]string{rckPass: srGood, rckWarn: srWarn, rckSkip: srWarn, rckFail: srBad}[c.State]
		switch c.State {
		case rckPass:
			pass++
		case rckFail:
			fail++
		default:
			warn++
		}
		rows = append(rows, srRow{Tone: tone, Cells: []srCell{{Text: c.Name, Bold: true}, {Text: text, Tone: tone}, {Text: c.Expected}, {Text: c.Found, Sub: c.Evidence}}})
	}
	when := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return uiWhenSec(t) + " " + uiZone(t)
	}
	facts := [][2]string{{"VM", run.VM}, {"Plan", run.Plan}, {"Test VM", rckOr(run.TestVM, "None made")}, {"Started", when(run.Started)}, {"Finished", when(run.Finished)},
		{"How it started", map[string]string{"schedule": "On its schedule", "manual": "Asked for now"}[run.Trigger]}, {"Result", verdict[0]}}
	if run.BootSecs > 0 {
		facts = append(facts, [2]string{"Windows started in", rckDuration(time.Duration(run.BootSecs) * time.Second)})
	}
	facts = append(facts, [2]string{"Test VM removed", map[bool]string{true: "Yes", false: "No"}[run.Cleaned]})
	return srDoc{Kind: "replicacheck", Title: "Replica check of " + run.VM, Subtitle: run.Message, Generated: run.Finished, Generator: alProduct, Facts: facts,
		Tiles: []srTile{{Value: verdict[0], Label: "Result", Tone: verdict[1]}, {Value: strconv.Itoa(pass), Label: "Passed", Tone: srGood, Table: "checks", Filter: srGood},
			{Value: strconv.Itoa(warn), Label: "To review", Tone: srWarn, Table: "checks", Filter: srWarn}, {Value: strconv.Itoa(fail), Label: "Failed", Tone: srBad, Table: "checks", Filter: srBad}},
		Sections: []srSection{{ID: "checks", Title: "Checks", Level: 1, Lead: "The copy was started as an isolated test VM on differencing disks, checked, then removed. Nothing changed on the old server or the copies.",
			Blocks: []srBlock{{Kind: "table", Table: &srTable{ID: "checks", Columns: []string{"Check", "Result", "Expected", "Found"}, Weights: []int{3, 2, 4, 6}, Rows: rows, Empty: "No check ran."}}}}}}
}

// rckWriteReport writes a run's report as a web page, Word and PDF into
// folder; the web page's path is returned. Nothing is replaced.
func rckWriteReport(folder string, run rckRun, version string) (string, error) {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	doc := rckReportDoc(run)
	stamp := run.Finished
	if stamp.IsZero() {
		stamp = time.Now()
	}
	base := filepath.Join(folder, "Replica-Check-"+vmLogFileName(run.VM)+"-"+stamp.Local().Format("20060102-150405"))
	for n := 2; ; n++ {
		if _, err := os.Stat(base + ".html"); os.IsNotExist(err) {
			break
		}
		base = strings.TrimSuffix(base, fmt.Sprintf("-%d", n-1)) + fmt.Sprintf("-%d", n)
	}
	page, err := srReportHTML(doc, version)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(base+".html", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(page); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := writeReportDocs(base, doc, version); err != nil {
		return base + ".html", err
	}
	return base + ".html", nil
}

// ReplicaTargets lists every plan and VM for the scheduler. roles gives a
// VM's roles and is called outside the runner's lock.
func (r *mbRunner) ReplicaTargets(roles func(plan *mbPlan, vm *mbVM) ([]string, bool)) []rckPlanInfo {
	r.mu.Lock()
	type pair struct {
		plan mbPlan
		vm   mbVM
	}
	pairs := [][]pair{}
	out := []rckPlanInfo{}
	for _, p := range r.plans {
		info := rckPlanInfo{ID: p.ID, Name: p.Name}
		list := []pair{}
		for _, v := range p.VMs {
			s := mbSettingsFor(p.Settings, v)
			info.VMs = append(info.VMs, rckVMInfo{ID: v.ID, Name: v.Name, State: v.State, Seeded: v.Seeded, Scheduled: !v.CutoverAt.IsZero(), Held: rckHeld(v), Network: s.TestSwitch})
			list = append(list, pair{mbPlanFor(p, v), *v})
		}
		out = append(out, info)
		pairs = append(pairs, list)
	}
	r.mu.Unlock()
	if roles != nil {
		for i := range out {
			for j := range out[i].VMs {
				pr := pairs[i][j]
				out[i].VMs[j].Roles, out[i].VMs[j].Linux = roles(&pr.plan, &pr.vm)
			}
		}
	}
	return out
}

// TestState reads a VM's test VM and its SQL Server test check.
func (r *mbRunner) TestState(planID, vmID string) (*mbTest, *rcTestCheck, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(planID)
	if err != nil {
		return nil, nil, err
	}
	vm := mbFindVM(plan, vmID)
	if vm == nil {
		return nil, nil, errors.New("that VM is no longer in the plan")
	}
	var test *mbTest
	if vm.Test != nil {
		t := *vm.Test
		test = &t
	}
	var tc *rcTestCheck
	if vm.TestCheck != nil {
		c := *vm.TestCheck
		tc = &c
	}
	return test, tc, nil
}

// rckStateWord is a run's state in a few words.
func rckStateWord(state string) string {
	switch state {
	case rckPassed:
		return "passed"
	case rckWarning:
		return "needs a look"
	case rckFailed:
		return "failed"
	case rckStopped:
		return "stopped"
	case rckSkipped:
		return "skipped"
	case rckQueued:
		return "waiting"
	}
	return "running"
}
