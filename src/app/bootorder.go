package main

// Boot order (AGENTS rule 220): a migration plan's VMs cut over, or start as
// test VMs, in groups, one group after another.
// Each group starts all its VMs at once and the next group waits until every
// VM of this one is ready: started, fixed up, or with its role checks passed
// (the group's Wait), plus an optional delay. A group that fails or takes
// longer than its time limit puts the run on hold with the reason; the
// operator retries the group, continues to the next one, or stops.
//
// Every cutover and test goes through the plan's own steps
// (ScheduleCutoverAt and the sweep, StartTestAt), so all their checks,
// gates and confirmations apply unchanged. A run only decides when to ask.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	boWaitStarted = "started"
	boWaitFixedUp = "fixedup"
	boWaitChecks  = "checks"

	boModeCutover = "cutover"
	boModeTest    = "test"

	boMaxGroups         = 20
	boMaxDelayMinutes   = 120
	boMaxTimeoutMinutes = 24 * 60
	boDefaultTimeout    = 60

	// Run states.
	boRunning = "running"
	boHold    = "hold"
	boDone    = "done"
	boStopped = "stopped"

	// Group and VM states.
	boPending  = "pending"
	boStarting = "starting"
	boWaiting  = "waiting"
	boDelay    = "delay"
	boReady    = "ready"
	boFailed   = "failed"
	boSkipped  = "skipped"
)

// boGroup is one step of a plan's boot order.
type boGroup struct {
	Name string   `json:"name"`
	VMs  []string `json:"vms"`
	// Wait is what each VM must reach before the next group starts:
	// started (its new VM is made and on), fixedup (its fix-up finished) or
	// checks (fixed up and, for SQL Server and domain controllers, its role
	// checks passed). Empty is checks.
	Wait           string `json:"wait,omitempty"`
	DelayMinutes   int    `json:"delayMinutes,omitempty"`
	TimeoutMinutes int    `json:"timeoutMinutes,omitempty"`
}

// boOrder is a plan's boot order (mbSettings.BootOrder).
type boOrder struct {
	Groups []boGroup `json:"groups"`
}

func boWaitOf(g boGroup) string {
	switch g.Wait {
	case boWaitStarted, boWaitFixedUp:
		return g.Wait
	}
	return boWaitChecks
}

func boTimeoutOf(g boGroup) time.Duration {
	if g.TimeoutMinutes <= 0 {
		return boDefaultTimeout * time.Minute
	}
	return time.Duration(g.TimeoutMinutes) * time.Minute
}

// boWaitText says a group's wait in plain words.
func boWaitText(wait string) string {
	switch wait {
	case boWaitStarted:
		return "started"
	case boWaitFixedUp:
		return "fixed up"
	}
	return "fixed up and checked"
}

// boCheck checks an order against a plan and drops VMs no longer in it.
// Every VM may be in one group only; a group needs a name and a VM.
func boCheck(order *boOrder, plan *mbPlan) error {
	if order == nil {
		return nil
	}
	if len(order.Groups) > boMaxGroups {
		return fmt.Errorf("a boot order has at most %d groups", boMaxGroups)
	}
	known := map[string]bool{}
	for _, vm := range plan.VMs {
		known[vm.ID] = true
	}
	seen := map[string]string{}
	groups := []boGroup{}
	for i, g := range order.Groups {
		g.Name = strings.TrimSpace(g.Name)
		if g.Name == "" {
			g.Name = fmt.Sprintf("Group %d", i+1)
		}
		if len(g.Name) > 64 {
			return errors.New("a group's name is at most 64 characters")
		}
		switch g.Wait {
		case "", boWaitStarted, boWaitFixedUp, boWaitChecks:
		default:
			return errors.New("choose what each group waits for: started, fixed up, or fixed up and checked")
		}
		if g.DelayMinutes < 0 || g.DelayMinutes > boMaxDelayMinutes {
			return fmt.Errorf("a group's delay is 0 to %d minutes", boMaxDelayMinutes)
		}
		if g.TimeoutMinutes != 0 && (g.TimeoutMinutes < 5 || g.TimeoutMinutes > boMaxTimeoutMinutes) {
			return fmt.Errorf("a group's time limit is 5 to %d minutes", boMaxTimeoutMinutes)
		}
		vms := []string{}
		for _, id := range g.VMs {
			if !known[id] {
				continue
			}
			if other, ok := seen[id]; ok {
				name := id
				for _, vm := range plan.VMs {
					if vm.ID == id {
						name = vm.Name
					}
				}
				return fmt.Errorf("%s is in %s and %s; put it in one group", name, other, g.Name)
			}
			seen[id] = g.Name
			vms = append(vms, id)
		}
		if len(vms) == 0 {
			continue
		}
		g.VMs = vms
		groups = append(groups, g)
	}
	order.Groups = groups
	return nil
}

// boSuggest drafts a boot order from the plan: domain controllers first,
// then SQL Server, then one group per wave (wave 0 last as Everything else).
// VMs already cut over or rolled back are left out. roles gives each VM's
// roles (by ID), as decoratePlanRoles found them.
func boSuggest(plan *mbPlan, roles map[string][]string) *boOrder {
	has := func(id, role string) bool {
		for _, r := range roles[id] {
			if r == role {
				return true
			}
		}
		return false
	}
	var dcs, sqls []string
	waves := map[int][]string{}
	for _, vm := range plan.VMs {
		if vm.State == mbDone || mbRolledBackHeld(vm) {
			continue
		}
		switch {
		case has(vm.ID, "dc"):
			dcs = append(dcs, vm.ID)
		case has(vm.ID, "sql"):
			sqls = append(sqls, vm.ID)
		default:
			waves[vm.Wave] = append(waves[vm.Wave], vm.ID)
		}
	}
	order := &boOrder{}
	if len(dcs) > 0 {
		order.Groups = append(order.Groups, boGroup{Name: "Domain controllers", VMs: dcs, Wait: boWaitChecks, DelayMinutes: 1})
	}
	if len(sqls) > 0 {
		order.Groups = append(order.Groups, boGroup{Name: "SQL Server", VMs: sqls, Wait: boWaitChecks})
	}
	nums := []int{}
	for w := range waves {
		nums = append(nums, w)
	}
	sort.Ints(nums)
	for _, w := range nums {
		if w == 0 {
			continue
		}
		order.Groups = append(order.Groups, boGroup{Name: fmt.Sprintf("Wave %d", w), VMs: waves[w], Wait: boWaitFixedUp})
	}
	if len(waves[0]) > 0 {
		name := "Everything else"
		if len(order.Groups) == 0 {
			name = "All VMs"
		}
		order.Groups = append(order.Groups, boGroup{Name: name, VMs: waves[0], Wait: boWaitFixedUp})
	}
	return order
}

// boRunVM is one VM of a run's group.
type boRunVM struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
	// Asked is set once the run asked the plan to cut over or test it.
	Asked bool `json:"asked,omitempty"`
}

// boRunGroup is a group as the run took it when it started.
type boRunGroup struct {
	Name           string    `json:"name"`
	Wait           string    `json:"wait"`
	DelayMinutes   int       `json:"delayMinutes,omitempty"`
	TimeoutMinutes int       `json:"timeoutMinutes,omitempty"`
	State          string    `json:"state"`
	StartedAt      time.Time `json:"startedAt,omitempty"`
	ReadyAt        time.Time `json:"readyAt,omitempty"`
	EndedAt        time.Time `json:"endedAt,omitempty"`
	VMs            []boRunVM `json:"vms"`
}

// boRun is one run of a plan's boot order.
type boRun struct {
	PlanID   string       `json:"planId"`
	PlanName string       `json:"planName"`
	Mode     string       `json:"mode"`
	State    string       `json:"state"`
	By       string       `json:"by,omitempty"`
	Started  time.Time    `json:"started"`
	Ended    time.Time    `json:"ended,omitempty"`
	Group    int          `json:"group"`
	Message  string       `json:"message,omitempty"`
	Groups   []boRunGroup `json:"groups"`

	stop  func() bool      // set while a step works on its own copy
	clock func() time.Time // the time after a step's blocking asks, when set
}

// boOps is what a run needs from the plans, fix-ups and role checks.
type boOps interface {
	Plan(id string) *mbPlanView
	StartCutover(planID string, vmIDs []string) error
	StartTest(planID, vmID string) error
	Fixup(name string) *guestFixStatus
	RoleCheck(name string) *rcStatus
}

// boNewRun takes the plan's boot order as it is now.
func boNewRun(plan mbPlanView, mode, by string, now time.Time) (*boRun, error) {
	if mode != boModeCutover && mode != boModeTest {
		return nil, errors.New("choose to cut over or to test in this order")
	}
	order := plan.Settings.BootOrder
	if order == nil || len(order.Groups) == 0 {
		return nil, errors.New("this plan has no boot order yet; open Boot order and save one")
	}
	names := map[string]*mbVMView{}
	for i := range plan.VMs {
		names[plan.VMs[i].ID] = &plan.VMs[i]
	}
	run := &boRun{PlanID: plan.ID, PlanName: plan.Name, Mode: mode, State: boRunning, By: by, Started: now.UTC()}
	var scheduled []string
	for _, g := range order.Groups {
		rg := boRunGroup{Name: g.Name, Wait: boWaitOf(g), DelayMinutes: g.DelayMinutes, TimeoutMinutes: g.TimeoutMinutes, State: boPending}
		for _, id := range g.VMs {
			v := names[id]
			if v == nil {
				continue
			}
			vm := boRunVM{ID: id, Name: v.Name, State: boPending}
			if mode == boModeCutover && !v.CutoverAt.IsZero() && v.State != mbDone && v.State != mbCutting {
				// The plan's own scheduler would cut it over at that
				// time whatever group it waits in.
				scheduled = append(scheduled, v.Name)
			}
			if mode == boModeCutover && v.State == mbDone && v.RolledBack == nil {
				// Already cut over: the run waits for it like any other,
				// without asking again.
				vm.Asked = true
			}
			if mode == boModeTest && v.State == mbTesting {
				vm.Asked = true
			}
			rg.VMs = append(rg.VMs, vm)
		}
		if len(rg.VMs) > 0 {
			run.Groups = append(run.Groups, rg)
		}
	}
	if len(scheduled) > 0 {
		return nil, fmt.Errorf("%s already %s a scheduled cutover, which would run outside the boot order. Clear the schedule first, then cut over in this order", strings.Join(scheduled, ", "), map[bool]string{true: "has", false: "have"}[len(scheduled) == 1])
	}
	if len(run.Groups) == 0 {
		return nil, errors.New("no VM of the boot order is in the plan any more; open Boot order and save it again")
	}
	if mode == boModeCutover {
		left := 0
		for _, g := range run.Groups {
			for _, vm := range g.VMs {
				if !vm.Asked {
					left++
				}
			}
		}
		if left == 0 {
			return nil, errors.New("every VM of the boot order is already cut over")
		}
	}
	return run, nil
}

// boJudge says whether one VM has reached what its group waits for.
// It returns boReady, boWaiting or boFailed with the reason.
func boJudge(mode, wait string, v *mbVMView, settings mbSettings, fix *guestFixStatus, rc *rcStatus) (string, string) {
	if v == nil {
		return boFailed, "is no longer in the plan"
	}
	if mbRolledBackHeld(&v.mbVM) {
		return boFailed, "was rolled back"
	}
	if mode == boModeTest {
		switch {
		case v.State != mbTesting || v.Test == nil:
			return boFailed, "has no test VM running"
		case v.Test.Error != "":
			return boFailed, "its test VM did not start: " + acFirstSentence(v.Test.Error)
		case wait != boWaitChecks || !hasRole(v.Roles, "sql"):
			return boReady, "test VM started"
		case v.TestCheck != nil && !v.Test.Started.IsZero() && v.TestCheck.Started.Before(v.Test.Started):
			// A result kept from an earlier test VM says nothing about
			// this one.
			return boWaiting, "waiting for the checks on its test VM"
		case v.TestCheck.Passed():
			return boReady, "checks passed on the test VM"
		case v.TestCheck != nil && v.TestCheck.State == rcFailed:
			return boFailed, "checks on the test VM failed: " + acFirstSentence(v.TestCheck.Message)
		}
		return boWaiting, "waiting for the checks on its test VM"
	}
	switch {
	case v.State == mbDone:
	case v.State == mbCutting:
		return boWaiting, "cutting over"
	case !v.CutoverAt.IsZero():
		if v.CutoverBlocked != "" {
			return boWaiting, "cutover waiting: " + acFirstSentence(v.CutoverBlocked)
		}
		return boWaiting, "cutover about to start"
	case !v.CutoverMissed.IsZero() && v.CutoverWhy != "":
		return boFailed, "cutover stopped: " + acFirstSentence(v.CutoverWhy)
	case !v.CutoverMissed.IsZero():
		return boFailed, "its cutover did not start at its time: the application was closed or the migration was paused. Start it from the server's row"
	case v.Gate != nil && len(v.Gate.Blocks) > 0:
		return boFailed, "checks before the cutover failed: " + acFirstSentence(strings.Join(v.Gate.Blocks, "; "))
	case v.Error != "":
		return boFailed, "cutover failed: " + acFirstSentence(v.Error)
	default:
		return boFailed, "cutover stopped before the new VM was made"
	}
	s := mbSettingsFor(settings, &v.mbVM)
	if !s.StartVMs {
		// Made but left off on purpose: nothing after it can rely on it.
		return boFailed, "is set not to start after its cutover, so the groups after it cannot wait for it (turn on Start after cutover for it)"
	}
	if wait == boWaitStarted {
		return boReady, "started"
	}
	if s.StartVMs && s.FixUp {
		if fix != nil && boStaleFor(v, fix.HyperVID, time.Time{}) {
			fix = nil
		}
		switch {
		case fix == nil || fix.State == guestFixWaiting:
			return boWaiting, "waiting for its fix-up"
		case fix.State == guestFixFailed:
			return boFailed, "fix-up failed: " + acFirstSentence(fix.Message)
		case fix.State != guestFixDone && fix.State != guestFixWarning:
			return boWaiting, "fixing up"
		}
	}
	if wait == boWaitFixedUp || len(v.Roles) == 0 {
		return boReady, "fixed up"
	}
	if rc != nil && boStaleFor(v, rc.HyperVID, rc.Started) {
		// A result kept from an earlier new VM of this name (before a
		// rollback and Migrate again) says nothing about this one.
		rc = nil
	}
	switch {
	case rcGatesDone(rc):
		return boReady, "role checks passed"
	case rc == nil:
		return boWaiting, "waiting for its role checks"
	case rc.State == rcFailed:
		return boFailed, "role checks failed: " + acFirstSentence(rc.Message)
	case rc.State == rcAccount:
		return boWaiting, "role checks need a guest account (open the VM's checklist)"
	case rc.State == rcUnreached:
		return boWaiting, "role checks could not reach Windows yet"
	}
	return boWaiting, "running its role checks"
}

// boStaleFor reports a fix-up or role check result that belongs to another
// new VM than the plan VM's current one: a different Hyper-V ID, or checks
// that started before the VM's cutover finished.
func boStaleFor(v *mbVMView, id string, started time.Time) bool {
	if id != "" && v.HyperVID != "" && !strings.EqualFold(id, v.HyperVID) {
		return true
	}
	return !started.IsZero() && !v.CutOver.IsZero() && started.Before(v.CutOver)
}

func hasRole(roles []string, role string) bool {
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

// acFirstSentence keeps a message to its first sentence.
func acFirstSentence(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.Index(text, ". "); i > 0 && i < 200 {
		return text[:i+1]
	}
	if len(text) > 200 {
		return text[:197] + "..."
	}
	return text
}

// boStep moves a run on as far as it can go now. It returns true when the
// run changed.
func boStep(run *boRun, ops boOps, now time.Time) bool {
	if run.State != boRunning || run.Group >= len(run.Groups) || run.stopped() {
		return false
	}
	plan := ops.Plan(run.PlanID)
	if plan == nil {
		run.State, run.Message = boHold, "The plan was deleted."
		return true
	}
	view := map[string]*mbVMView{}
	for i := range plan.VMs {
		view[plan.VMs[i].ID] = &plan.VMs[i]
	}
	g := &run.Groups[run.Group]
	changed := false
	if g.State == boPending {
		g.State, g.StartedAt, g.ReadyAt = boStarting, now.UTC(), time.Time{}
		changed = true
		boAsk(run, g, view, ops)
		g.State = boWaiting
		// Asking for tests can take many minutes: time the group's
		// readiness and delay from when the asks returned.
		if run.clock != nil {
			now = run.clock()
		}
		// Judge what the plan says now, after the ask.
		if plan = ops.Plan(run.PlanID); plan == nil {
			run.State, run.Message = boHold, "The plan was deleted."
			return true
		}
		view = map[string]*mbVMView{}
		for i := range plan.VMs {
			view[plan.VMs[i].ID] = &plan.VMs[i]
		}
	}
	if g.State == boWaiting {
		ready, failed, wait := 0, []string{}, ""
		for i := range g.VMs {
			vm := &g.VMs[i]
			if vm.State == boFailed {
				failed = append(failed, vm.Name+" "+vm.Why)
				continue
			}
			var fix *guestFixStatus
			var rc *rcStatus
			if v := view[vm.ID]; v != nil {
				fix, rc = ops.Fixup(v.Name), ops.RoleCheck(v.Name)
			}
			state, why := boJudge(run.Mode, g.Wait, view[vm.ID], plan.Settings, fix, rc)
			if state != vm.State || why != vm.Why {
				vm.State, vm.Why = state, why
				changed = true
			}
			switch state {
			case boReady:
				ready++
			case boFailed:
				failed = append(failed, vm.Name+" "+why)
			default:
				if wait == "" {
					wait = vm.Name + " " + why
				}
			}
		}
		switch {
		case len(failed) > 0:
			run.State = boHold
			run.Message = fmt.Sprintf("%s did not finish: %s. Retry the group, continue with the next one, or stop.", g.Name, strings.Join(failed, "; "))
			return true
		case ready == len(g.VMs):
			g.State, g.ReadyAt = boDelay, now.UTC()
			changed = true
		case now.Sub(g.StartedAt) > boTimeoutOf(boGroup{TimeoutMinutes: g.TimeoutMinutes}):
			run.State = boHold
			run.Message = fmt.Sprintf("%s took longer than its time limit (%s): %s. Retry, continue with the next group, or stop.", g.Name, boMinutesText(int(boTimeoutOf(boGroup{TimeoutMinutes: g.TimeoutMinutes})/time.Minute)), wait)
			return true
		default:
			if run.Message != g.Name+": "+wait {
				run.Message = g.Name + ": " + wait
				changed = true
			}
		}
	}
	if g.State == boDelay {
		if now.Before(g.ReadyAt.Add(time.Duration(g.DelayMinutes) * time.Minute)) {
			msg := fmt.Sprintf("%s is ready; the next group starts after %s", g.Name, boMinutesText(g.DelayMinutes))
			if run.Message != msg {
				run.Message = msg
				changed = true
			}
			return changed
		}
		g.State, g.EndedAt = boDone, now.UTC()
		run.Group++
		changed = true
		if run.Group >= len(run.Groups) {
			run.State, run.Ended = boDone, now.UTC()
			if run.Mode == boModeTest {
				run.Message = "Every group's test VMs started in order. End the tests when you have looked at them."
			} else {
				run.Message = "Every group cut over in order."
			}
			return true
		}
		return boStep(run, ops, now) || true
	}
	return changed
}

// boAsk asks the plan to cut over or test the group's VMs not asked yet.
func boAsk(run *boRun, g *boRunGroup, view map[string]*mbVMView, ops boOps) {
	ids := []string{}
	for i := range g.VMs {
		vm := &g.VMs[i]
		if vm.Asked {
			continue
		}
		v := view[vm.ID]
		if v == nil {
			vm.State, vm.Why = boFailed, "is no longer in the plan"
			continue
		}
		if run.stopped() {
			// Stop was given while an earlier VM's test VM was made: ask
			// nothing more.
			return
		}
		if run.Mode == boModeTest {
			vm.Asked = true
			if v.State == mbTesting {
				// Its test VM is already there (a retry after its checks
				// failed): judge it again without making another.
				continue
			}
			if err := ops.StartTest(run.PlanID, vm.ID); err != nil {
				vm.State, vm.Why = boFailed, "could not start its test VM: "+acFirstSentence(err.Error())
			}
			continue
		}
		if v.State == mbDone && v.RolledBack == nil {
			// Already cut over (a retry after its checks failed): wait for
			// it again without asking.
			vm.Asked = true
			continue
		}
		if why := mbCanCutOver(&v.mbVM); why != "" {
			vm.State, vm.Why = boFailed, "cannot cut over: "+strings.TrimPrefix(why, v.Name+" ")
			continue
		}
		vm.Asked = true
		ids = append(ids, vm.ID)
	}
	if len(ids) > 0 {
		if err := ops.StartCutover(run.PlanID, ids); err != nil {
			for i := range g.VMs {
				for _, id := range ids {
					if g.VMs[i].ID == id {
						g.VMs[i].State, g.VMs[i].Why = boFailed, "cutover not started: "+acFirstSentence(err.Error())
					}
				}
			}
		}
	}
}

func boMinutesText(m int) string {
	switch {
	case m == 1:
		return "1 minute"
	case m%60 == 0 && m >= 60:
		if m == 60 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", m/60)
	}
	return fmt.Sprintf("%d minutes", m)
}

// boRetry starts the held group's VMs that are not ready again.
func boRetry(run *boRun) error {
	if run.State != boHold || run.Group >= len(run.Groups) {
		return errors.New("only a run on hold can retry its group")
	}
	g := &run.Groups[run.Group]
	for i := range g.VMs {
		if g.VMs[i].State != boReady {
			g.VMs[i].State, g.VMs[i].Why, g.VMs[i].Asked = boPending, "", false
		}
	}
	g.State = boPending
	run.State, run.Message = boRunning, ""
	return nil
}

// boContinue leaves the held group's VMs that are not ready and starts the
// next group.
func boContinue(run *boRun, now time.Time) error {
	if run.State != boHold || run.Group >= len(run.Groups) {
		return errors.New("only a run on hold can continue")
	}
	g := &run.Groups[run.Group]
	for i := range g.VMs {
		if g.VMs[i].State != boReady {
			g.VMs[i].State = boSkipped
		}
	}
	g.State, g.EndedAt = boSkipped, now.UTC()
	run.Group++
	run.State, run.Message = boRunning, ""
	if run.Group >= len(run.Groups) {
		run.State, run.Ended, run.Message = boDone, now.UTC(), "Finished; some VMs were left as they were."
	}
	return nil
}

// boStop ends a run; nothing already started is undone.
func boStop(run *boRun, now time.Time) error {
	if run.State != boRunning && run.State != boHold {
		return errors.New("that run has already ended")
	}
	run.State, run.Ended = boStopped, now.UTC()
	run.Message = "Stopped. Cutovers and test VMs already started carry on; nothing was undone."
	return nil
}

// boStore keeps the newest run of each plan, saved to a file so a run
// survives a restart (it is loaded on hold, to continue by hand).
type boStore struct {
	mu   sync.Mutex
	path string
	runs map[string]*boRun
	// busy is set while a step runs, so ticks never overlap.
	busy map[string]bool
	// ending holds the run whose test VMs are being ended, so no new run
	// takes the plan (and adopts those VMs) until that ends.
	ending map[string]*boRun
}

func newBoStore(path string) *boStore {
	s := &boStore{path: path, runs: map[string]*boRun{}, busy: map[string]bool{}, ending: map[string]*boRun{}}
	if raw, err := os.ReadFile(path); err == nil {
		runs := []*boRun{}
		if json.Unmarshal(raw, &runs) == nil {
			for _, run := range runs {
				if run == nil || run.PlanID == "" {
					continue
				}
				if run.State == boRunning {
					run.State = boHold
					run.Message = "The application stopped while this run waited. Continue it with Retry, or stop it."
				}
				s.runs[run.PlanID] = run
			}
		}
	}
	return s
}

// Caller holds s.mu.
func (s *boStore) saveLocked() {
	if s.path == "" {
		return
	}
	runs := []*boRun{}
	for _, run := range s.runs {
		runs = append(runs, run)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].PlanID < runs[j].PlanID })
	raw, err := json.MarshalIndent(runs, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0700)
	_ = replWriteFileAtomic(s.path, raw)
}

// List returns a copy of every run.
func (s *boStore) List() []boRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []boRun{}
	for _, run := range s.runs {
		out = append(out, boCopyRun(run))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PlanID < out[j].PlanID })
	return out
}

func boCopyRun(run *boRun) boRun {
	c := *run
	c.Groups = make([]boRunGroup, len(run.Groups))
	for i, g := range run.Groups {
		c.Groups[i] = g
		c.Groups[i].VMs = append([]boRunVM(nil), g.VMs...)
	}
	return c
}

// Running says whether a plan has a run going or on hold.
func (s *boStore) Running(planID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[planID]
	return run != nil && (run.State == boRunning || run.State == boHold)
}

// Start begins a run; a plan has one run going at a time.
func (s *boStore) Start(run *boRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.runs[run.PlanID]; old != nil && (old.State == boRunning || old.State == boHold) {
		return errors.New("this plan's boot order is already running; stop that run first")
	}
	if s.ending[run.PlanID] != nil {
		return errors.New("this plan's test VMs are still being ended; start again once that finishes")
	}
	s.runs[run.PlanID] = run
	s.saveLocked()
	return nil
}

// BeginEnding marks a stopped or finished test run as ending its test VMs
// and returns them, last group first. Until EndEnding no new run starts
// for the plan.
func (s *boStore) BeginEnding(planID string) (*boRun, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[planID]
	switch {
	case run == nil:
		return nil, nil, errors.New("this plan has no boot order run")
	case run.Mode != boModeTest:
		return nil, nil, errors.New("only a test run has test VMs to end")
	case run.State == boRunning || run.State == boHold:
		return nil, nil, errors.New("stop the test run first, or let it finish")
	case s.ending[planID] != nil:
		return nil, nil, errors.New("the test VMs of this run are already being ended")
	case s.busy[planID]:
		// A stopped step may still be making a test VM; its bookkeeping
		// lands when it returns, so the list of VMs to end waits for it.
		return nil, nil, errors.New("the last step of the stopped run is still finishing; try again in a moment")
	}
	ids := boEndOrder(run)
	if len(ids) == 0 {
		return nil, nil, errors.New("no test VM of this run is running")
	}
	run.Message = "Ending the test VMs, last group first."
	s.ending[planID] = run
	s.saveLocked()
	return run, ids, nil
}

// EndEnding records how ending the test VMs went on the run that asked for
// it (never on a later run) and lets the plan start new runs again.
func (s *boStore) EndEnding(planID string, run *boRun, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ending[planID] == run {
		delete(s.ending, planID)
	}
	if s.runs[planID] == run {
		run.Message = message
		s.saveLocked()
	}
}

// Change applies fn to a plan's run and saves it.
func (s *boStore) Change(planID string, fn func(*boRun) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[planID]
	if run == nil {
		return errors.New("this plan has no boot order run")
	}
	if err := fn(run); err != nil {
		return err
	}
	s.saveLocked()
	return nil
}

// boKeepAsked copies which VMs were asked from a step's copy into the run.
func boKeepAsked(run, work *boRun) {
	for gi := range run.Groups {
		if gi >= len(work.Groups) {
			break
		}
		for vi := range run.Groups[gi].VMs {
			for _, w := range work.Groups[gi].VMs {
				if w.ID == run.Groups[gi].VMs[vi].ID && w.Asked {
					run.Groups[gi].VMs[vi].Asked = true
				}
			}
		}
	}
}

// stopped says whether a Stop (or anything else) took the run out of
// running while this step worked on its own copy.
func (run *boRun) stopped() bool {
	return run.stop != nil && run.stop()
}

// Tick moves every running run on and waits for them.
func (s *boStore) Tick(ops boOps, now func() time.Time) {
	s.dispatch(ops, now).Wait()
}

// Dispatch moves every running run on without waiting: a step that asks for
// a test can take many minutes, so each plan's step runs by itself and one
// plan never holds up another. A plan never has two steps at once.
func (s *boStore) Dispatch(ops boOps, now func() time.Time) {
	s.dispatch(ops, now)
}

func (s *boStore) dispatch(ops boOps, now func() time.Time) *sync.WaitGroup {
	s.mu.Lock()
	ids := []string{}
	for id, run := range s.runs {
		if run.State == boRunning && !s.busy[id] {
			s.busy[id] = true
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	wg := &sync.WaitGroup{}
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			s.mu.Lock()
			live := s.runs[id]
			work := boCopyRun(live)
			s.mu.Unlock()
			work.stop = func() bool {
				s.mu.Lock()
				defer s.mu.Unlock()
				current := s.runs[id]
				return current != live || current.State != boRunning
			}
			work.clock = now
			changed := boStep(&work, ops, now())
			work.stop, work.clock = nil, nil
			s.mu.Lock()
			delete(s.busy, id)
			if current := s.runs[id]; changed && current == live {
				if current.State == boRunning {
					*current = work
				} else {
					// A Stop given while the step ran wins, but the VMs the
					// step did ask stay marked so End the test VMs finds them.
					boKeepAsked(current, &work)
				}
				s.saveLocked()
			}
			s.mu.Unlock()
		}(id)
	}
	return wg
}

// boSuggestFromView drafts a boot order from a plan view (its roles are
// already filled in).
func boSuggestFromView(view *mbPlanView) *boOrder {
	plan := &mbPlan{ID: view.ID, Name: view.Name, Settings: view.Settings}
	roles := map[string][]string{}
	for i := range view.VMs {
		vm := view.VMs[i].mbVM
		plan.VMs = append(plan.VMs, &vm)
		roles[vm.ID] = view.VMs[i].Roles
	}
	return boSuggest(plan, roles)
}

// boEndOrder lists a test run's VMs that were asked to test, last group
// first, so the order comes down the reverse of how it went up.
func boEndOrder(run *boRun) []string {
	ids := []string{}
	for i := len(run.Groups) - 1; i >= 0; i-- {
		for _, vm := range run.Groups[i].VMs {
			if vm.Asked {
				ids = append(ids, vm.ID)
			}
		}
	}
	return ids
}
