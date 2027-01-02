package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Plan settings is Build & Move > Plan settings (#tabPlans, movebatch.go):
// one migration plan's settings, counts and whole-plan actions, opened as
// the page's pane drawer over the Jobs list. A plan's VMs are Jobs rows
// (rule 324), so the counts show those VMs in the Jobs list (rule 356).

// PlanVM is mbVMView, the fields the screen reads.
type PlanVM struct {
	// Paused: this VM alone; its plan can be paused too.
	Paused bool   `json:"paused"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Wave   int    `json:"wave"`
	State  string `json:"state"`
	Error  string `json:"error"`
	// CutoverWhy is why its cutover stopped before the shutdown (rule 605).
	CutoverWhy string         `json:"cutoverWhy"`
	Seeded     bool           `json:"seeded"`
	LastSync   string         `json:"lastSync"`
	NextSync   string         `json:"nextSync"`
	CutoverAt  string         `json:"cutoverAt"`
	TestedAt   string         `json:"testedAt"`
	Test       map[string]any `json:"test"`
	Roles      []string       `json:"roles"`
	Overrides  map[string]any `json:"overrides"`
	// RolledBack is the VM's rollback record (mbRollback), an object.
	RolledBack *PlanRollback `json:"rolledBack"`
	Volumes    []struct {
		Kind string `json:"kind"`
	} `json:"volumes"`
	// Method is offline for a VM copied at its cutover; CopyFolder is where
	// its disks are copied; CutOver is when it was cut over; Live is its
	// running round (mpLivePhase).
	Method     string `json:"method"`
	CopyFolder string `json:"copyFolder"`
	CutOver    string `json:"cutOver"`
	Live       any    `json:"live"`
	// Seed and Verify are a restored copy being taken in and a running
	// check (nwReplicaSeeds leaves such VMs out).
	Seed *struct {
		Running bool `json:"running"`
	} `json:"seed"`
	Verify *struct {
		Running bool `json:"running"`
	} `json:"verify"`
	// Leftover and Down hold its syncs until its cutover is settled.
	Leftover *Leftover `json:"leftover"`
	Down     *PlanDown `json:"down"`
	// rolling: its roll back runs now (markRolling).
	rolling bool
}

// PlanRollback is mbRollback, the part the screens read.
type PlanRollback struct {
	At      string `json:"at"`
	Message string `json:"message"`
	NewID   string `json:"newId"`
	NewName string `json:"newName"`
	Host    string `json:"host"`
	Deleted string `json:"deleted"`
	Step    string `json:"step"`
	Percent int    `json:"percent"`
	Error   string `json:"error"`
	Again   string `json:"again"`
	// Partial marks a rollback that undid only part of the cutover;
	// SourceCheck is the read-only check of the old server once it runs
	// again (movebatch_rollback.go).
	Partial     bool `json:"partial"`
	SourceCheck *struct {
		Running   bool     `json:"running"`
		Blocks    []string `json:"blocks"`
		Notes     []string `json:"notes"`
		CheckedAt string   `json:"checkedAt"`
	} `json:"sourceCheck"`
}

// PlanSummary is mbSummary.
type PlanSummary struct {
	Total     int `json:"total"`
	Waiting   int `json:"waiting"`
	Copying   int `json:"copying"`
	Ready     int `json:"ready"`
	Testing   int `json:"testing"`
	Scheduled int `json:"scheduled"`
	Done      int `json:"done"`
	Failed    int `json:"failed"`
	// NotStarted are the failed ones whose cutover was refused before it
	// changed anything.
	NotStarted int `json:"notStarted"`
	// Stopped are the failed ones whose cutover stopped before the old VM
	// was shut down.
	Stopped int `json:"stopped"`
	// RolledBack VMs are not cut over any more: the old VM runs again.
	RolledBack int `json:"rolledBack"`
	// HalfBack counts those of RolledBack whose old VM did not start, and
	// Rolling the VMs whose roll back runs now (markRolling).
	HalfBack int `json:"halfBack"`
	Rolling  int `json:"-"`
	// Unsure are the VMs whose roll back did not finish (mpBackOpen).
	Unsure int `json:"-"`
	unsure []string
}

func (s PlanSummary) of(key string) int {
	return map[string]int{"total": s.Total, "waiting": s.Waiting, "copying": s.Copying, "ready": s.Ready, "testing": s.Testing, "scheduled": s.Scheduled, "done": s.Done, "failed": s.Failed, "rolledBack": s.RolledBack, "rolling": s.Rolling}[key]
}

// Plan is mbPlanView.
type Plan struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Server   string `json:"server"`
	Paused   bool   `json:"paused"`
	Throttle string `json:"throttle"`
	Cutovers int    `json:"cutovers"`
	Blocked  string `json:"blocked"`
	Settings struct {
		StartAt          string   `json:"startAt"`
		SyncMinutes      int      `json:"syncMinutes"`
		Concurrency      int      `json:"concurrency"`
		Cluster          bool     `json:"cluster"`
		DisconnectSource bool     `json:"disconnectSource"`
		KeepSourceName   bool     `json:"keepSourceName"`
		RenameAfterHours int      `json:"renameAfterHours"`
		EjectMedia       bool     `json:"ejectMedia"`
		FixUp            bool     `json:"fixUp"`
		FixUpOffline     bool     `json:"fixUpOffline"`
		RemoteHost       string   `json:"remoteHost"`
		StartVMs         bool     `json:"startVms"`
		KeepMAC          bool     `json:"keepMac"`
		TestSwitch       string   `json:"testSwitch"`
		Node             string   `json:"node"`
		TrustRoleCBT     bool     `json:"trustRoleCBT"`
		CutoverActions   *CxSaved `json:"cutoverActions"`
		BootOrder        *struct {
			Groups []BootGroup `json:"groups"`
		} `json:"bootOrder"`
	} `json:"settings"`
	Summary PlanSummary `json:"summary"`
	VMs     []PlanVM    `json:"vms"`
	// Networks is where the plan's own VMs connect (rule 586).
	Networks []NetMap `json:"networks"`
}

// mpHvBlockedRe is a plan's blocked text that the Hyper-V host's own
// connect box below says better (renderMp).
var mpHvBlockedRe = regexp.MustCompile(`the Hyper-V host \S+ (?:below|with|again)`)

// PlansState is GET /api/plans.
type PlansState struct {
	// Error, Blocked and HyperVHere are mpState's error, why no plan can
	// copy yet, and whether this computer is a Hyper-V host (renderMp).
	Error      string    `json:"error"`
	Blocked    string    `json:"blocked"`
	HyperVHere *bool     `json:"hyperVHere"`
	Plans      []Plan    `json:"plans"`
	BootRuns   []BootRun `json:"bootRuns"`
	// ReplicaChecks is mpState.replicaChecks (rule 216).
	ReplicaChecks ReplicaChecks `json:"replicaChecks"`
}

// PlanTiles is mpTiles: filter, label and tone.
var PlanTiles = [][3]string{{"total", "VMs", ""}, {"waiting", "Waiting", ""}, {"copying", "Copying", "active"}, {"ready", "In sync", "good"}, {"testing", "Testing", "warning"}, {"scheduled", "Cutover scheduled", "warning"}, {"done", "Cut over", "good"}, {"rolling", "Rolling back", "warning"}, {"rolledBack", "Rolled back", "warning"}, {"failed", "Failed", "danger"}}

// planTilesFor leaves out Rolling back and Rolled back while no VM is.
func planTilesFor(sm PlanSummary) [][3]string {
	var out [][3]string
	for _, t := range PlanTiles {
		if t[0] == "failed" {
			t[1] = sm.failedWord()
		}
		if t[0] != "rolledBack" && t[0] != "rolling" || sm.of(t[0]) > 0 {
			out = append(out, t)
		}
	}
	return out
}

// planTileTip is a count tile's title: what it shows, or why it shows nothing.
func planTileTip(t [3]string, n int) string {
	what, word := t[1], strings.ToLower(t[1])
	switch {
	case t[0] == "total" && n == 0:
		return "This plan has no VMs."
	case n == 0:
		if t[0] == "waiting" {
			word = "waiting for its first copy"
		} else if t[0] == "scheduled" {
			word = "scheduled for cutover"
		}
		return "No VM of this plan is " + word + " now."
	case t[0] == "total":
		return "Show this plan’s " + plural(n, "VM") + " in the Jobs list"
	case t[0] == "failed" && what != "Failed":
		return "Show this plan’s " + plural(n, "VM") + " whose cutover stopped, did not start or failed, in the Jobs list"
	}
	return "Show this plan’s " + plural(n, word+" VM") + " in the Jobs list"
}

// PlanMatches is mpMatches.
func PlanMatches(v PlanVM, f string) bool {
	switch f {
	case "", "total":
		return true
	case "scheduled":
		return rpTime(v.CutoverAt) != "" && v.State != "done"
	case "copying":
		return v.State == "copying" || v.State == "cutting"
	case "rolling":
		return v.rolling
	}
	if v.rolling {
		return false
	}
	switch f {
	case "rolledBack":
		return v.State == "done" && v.isRolledBack()
	case "done":
		return v.State == "done" && !v.isRolledBack()
	}
	// Migrated again and not synced since: it waits (rule 671).
	if v.State == "ready" && v.awaitsSync() {
		return f == "waiting"
	}
	return v.State == f
}

// failedText is mpFailedText, the failed VMs of a plan in words: a cutover
// that didn't start or that stopped before the shutdown isn't a failed VM
// (rule 611).
func (s PlanSummary) failedText() string {
	var out []string
	if bad := s.Failed - s.NotStarted - s.Stopped; bad > 0 {
		out = append(out, itoa(bad)+" failed")
	}
	add := func(n int, how string) {
		if n > 0 && s.Failed == 1 {
			out = append(out, "Cutover "+how)
		} else if n > 0 {
			out = append(out, plural(n, "cutover")+" "+how)
		}
	}
	add(s.Stopped, "stopped")
	add(s.NotStarted, "did not start")
	return strings.Join(out, ", ")
}

// failedWord is mpFailedWord: the same for the count tile and the progress
// bar, where the number stands beside it (rule 617).
func (s PlanSummary) failedWord() string {
	switch halted := s.NotStarted + s.Stopped; {
	case s.Failed == 0 || halted == 0:
		return "Failed"
	case s.Failed > halted:
		return "Failed or stopped"
	case s.NotStarted == 0:
		return "Cutover stopped"
	case s.Stopped == 0:
		return "Cutover did not start"
	}
	return "Cutover not finished"
}

// PlanState is mpPlanState: the picker's words and tone.
func PlanState(sm PlanSummary, paused bool) (string, string) {
	switch {
	case sm.HalfBack > 0:
		return itoa(sm.HalfBack) + " partly rolled back", "failed"
	case sm.Unsure > 0:
		return backOpenText, "failed"
	case sm.Rolling > 0:
		return "Rolling back", "rolledback"
	case paused:
		return "Paused", "paused"
	case sm.Failed > 0:
		return sm.failedText(), "failed"
	case sm.Total > 0 && sm.Done == sm.Total:
		return "Done", "done"
	case sm.RolledBack > 0:
		return fmt.Sprintf("%d rolled back", sm.RolledBack), "rolledback"
	case sm.Copying > 0:
		return "Copying", "copying"
	}
	return "", ""
}

func renameWindow(h int) string {
	if h%24 == 0 {
		return plural(h/24, "day")
	}
	return plural(h, "hour")
}

// rolledBackOnly names the rolled-back VMs of a plan that has nothing left to
// copy: every VM of it is cut over or rolled back (rule 605).
func rolledBackOnly(vms []PlanVM) string {
	n, name := 0, ""
	for _, v := range vms {
		if v.isRolledBack() {
			n, name = n+1, v.Name
		} else if v.State != "done" {
			return ""
		}
	}
	switch n {
	case 0:
		return ""
	case 1:
		return name + " was"
	}
	return itoa(n) + " VMs were"
}

// PlanAdvice is mpAdvice.
func PlanAdvice(p Plan, now time.Time) string {
	s := p.Summary
	if p.Paused {
		return ""
	}
	start := rpTime(p.Settings.StartAt)
	switch {
	case s.Failed > 0 && s.Failed == s.Stopped:
		who, it := "A cutover", "it"
		if s.Failed > 1 {
			who, it = itoa(s.Failed)+" cutovers", "each one"
		}
		return who + " stopped before the old VM was shut down, so the old VM keeps running. Read the message under " + it + ", choose Sync now, then cut over again."
	case s.Failed > 0:
		return fmt.Sprintf("%d VM(s) failed. Read the message under each one: copies retry by themselves, but a failed cutover waits for you (start the old VM again to go back, or fix the cause and cut over again).", s.Failed)
	case halfAdvice(p) != "":
		return halfAdvice(p)
	case rolledBackOnly(p.VMs) != "":
		return rolledBackOnly(p.VMs) + " rolled back, so nothing is copied. Choose Migrate again in the row when you are ready."
	case s.Total == 0:
		return "This migration has no VMs. Delete it if you don't need its settings."
	case s.Done == s.Total:
		return "Every VM is cut over. Prepare and fix up each new VM (VMware Tools removal, drivers, activation), then delete the plan. Copied disks are the VMs' disks: keep them."
	}
	if s.Waiting > 0 && start != "" {
		if t, err := time.Parse(time.RFC3339, start); err == nil && t.After(now) {
			return "The first copies start at " + FmtWhen(start, now, false) + ". Choose Sync all now to start sooner."
		}
	}
	switch {
	case s.Copying > 0:
		return "Copying. Each VM syncs again " + mpDuration(float64(p.Settings.SyncMinutes*60)) + " after its last round. Test a VM once it is in sync."
	case anyTestOff(p.VMs):
		return "A test VM did not start, so nothing was tested. Read the message under it, choose End test, fix the cause and test again."
	case s.Testing > 0 && allTestsMaking(p.VMs):
		return "A test VM is being made from the copy. Check it once it runs, then End test: syncs for that VM wait until then."
	case s.Testing > 0:
		return "A test VM is running. Check it, then End test: syncs for that VM wait until then."
	case s.Ready > 0 && s.Scheduled == 0:
		return "VMs in sync are ready. Test one, then select the VMs and cut over. To cut over at a set time, use Cut over in Jobs."
	case s.Scheduled > 0:
		return fmt.Sprintf("%d VM(s) will cut over at their scheduled time. Keep this application open on this host.", s.Scheduled)
	}
	return "Copies start shortly."
}

// GoCheck is one line of mpGoChecks.
type GoCheck struct {
	Kind, Text string
	// Items are the SQL Server and domain controller findings, each with
	// its detail.
	Items []GoItem
	// Untested are the VM IDs "I tested these" marks (markTested).
	Untested []string
}

// GoItem is one finding under a check.
type GoItem struct{ Text, Detail string }

// RoleFinder is mpRoleFindings: a VM's SQL Server, domain controller and
// preflight findings for Hyper-V from the inventory read last.
type RoleFinder func(vmID string) []PickFinding

// RoleFindings is mpRoleFindings over an inventory.
func RoleFindings(vms []PickVM) RoleFinder {
	by := map[string]*PickVM{}
	for i := range vms {
		by[vms[i].ID] = &vms[i]
	}
	return func(id string) []PickFinding {
		var out []PickFinding
		vm := by[id]
		if vm == nil {
			return nil
		}
		for _, r := range vm.Readiness {
			if r.Target != "hyperv" {
				continue
			}
			for _, f := range r.Findings {
				if (strings.HasPrefix(f.Code, "dc-") || strings.HasPrefix(f.Code, "sql-") || strings.HasPrefix(f.Code, "preflight-")) && f.Severity != "info" {
					out = append(out, f)
				}
			}
		}
		return out
	}
}

// GoChecks is mpGoChecks; rf, once the inventory is read, adds the SQL
// Server and domain controller findings.
func GoChecks(p Plan, vms []PlanVM, now time.Time, rf ...RoleFinder) []GoCheck {
	var list []GoCheck
	add := func(k, t string) { list = append(list, GoCheck{Kind: k, Text: t}) }
	names := func(a []PlanVM) string {
		var n []string
		for i, v := range a {
			if i == 4 {
				break
			}
			n = append(n, v.Name)
		}
		s := strings.Join(n, ", ")
		if len(a) > 4 {
			s += fmt.Sprintf(" and %d more", len(a)-4)
		}
		return s
	}
	pick := func(f func(PlanVM) bool) []PlanVM {
		var out []PlanVM
		for _, v := range vms {
			if f(v) {
				out = append(out, v)
			}
		}
		return out
	}
	unseeded := pick(func(v PlanVM) bool { return !v.Seeded })
	failed := pick(func(v PlanVM) bool { return v.State == "failed" })
	testing := pick(func(v PlanVM) bool { return v.State == "testing" || v.Test != nil })
	cutting := pick(func(v PlanVM) bool { return v.State == "cutting" })
	if len(unseeded) > 0 {
		add("block", plural(len(unseeded), "VM")+" still on the first copy: "+names(unseeded)+".")
	} else {
		add("ok", "Every VM has a whole copy.")
	}
	if len(failed) > 0 {
		add("block", plural(len(failed), "VM")+" failed: "+names(failed)+". Read the message in the list.")
	}
	still := pick(func(v PlanVM) bool { return (p.Paused || v.Paused) && v.State != "done" && v.State != "cutting" })
	if len(still) > 0 {
		t := "The plan is paused"
		if !p.Paused {
			t = plural(len(still), "VM") + " paused: " + names(still)
		}
		add("warn", t+". Nothing is copied and no scheduled cutover starts until you press Resume.")
	}
	if len(testing) > 0 {
		add("block", plural(len(testing), "VM")+" with a test VM running: "+names(testing)+". End the test first.")
	}
	if len(cutting) > 0 {
		add("info", plural(len(cutting), "VM")+" cutting over now.")
	}
	sm := p.Settings.SyncMinutes
	if sm == 0 {
		sm = 60
	}
	limit := time.Duration(2*sm) * time.Minute
	if limit < 30*time.Minute {
		limit = 30 * time.Minute
	}
	stale := pick(func(v PlanVM) bool {
		t, err := time.Parse(time.RFC3339, rpTime(v.LastSync))
		return v.Seeded && (err != nil || now.Sub(t) > limit)
	})
	if len(stale) > 0 {
		add("warn", plural(len(stale), "VM")+" not synced in the last "+mpDuration(limit.Seconds())+": "+names(stale)+". Sync now to shorten the final copy.")
	} else if len(unseeded) == 0 {
		add("ok", "Every copy synced recently.")
	}
	if untested := pick(func(v PlanVM) bool { return rpTime(v.TestedAt) == "" }); len(untested) > 0 {
		add("warn", plural(len(untested), "VM")+" not tested yet: "+names(untested)+". Test starts an isolated copy; production is untouched.")
		for _, v := range untested {
			list[len(list)-1].Untested = append(list[len(list)-1].Untested, v.ID)
		}
	} else {
		add("ok", "Every VM was tested.")
	}
	if len(rf) > 0 && rf[0] != nil {
		var blockers, warns []GoItem
		for _, v := range vms {
			for _, f := range rf[0](v.ID) {
				it := GoItem{Text: v.Name + ": " + f.Message, Detail: f.Detail}
				if f.Severity == "blocker" {
					blockers = append(blockers, it)
				} else {
					warns = append(warns, it)
				}
			}
		}
		if len(blockers) > 0 {
			list = append(list, GoCheck{Kind: "block", Text: "SQL Server or domain controller check, " + plural(len(blockers), "problem") + ":", Items: blockers})
		}
		if len(warns) > 0 {
			list = append(list, GoCheck{Kind: "warn", Text: "SQL Server or domain controller check, " + plural(len(warns), "item") + " to review:", Items: warns})
		}
		if len(blockers) == 0 && len(warns) == 0 {
			add("ok", "No SQL Server or domain controller problem found (the checks are optional: SQL and DC checks in Discovery).")
		}
	}
	locked := pick(func(v PlanVM) bool {
		for _, x := range v.Volumes {
			if x.Kind == "bitlocker" {
				return true
			}
		}
		return false
	})
	read := pick(func(v PlanVM) bool { return len(v.Volumes) > 0 })
	if len(locked) > 0 {
		add("warn", "BitLocker is on in "+plural(len(locked), "VM")+": "+names(locked)+". The new VM gets a new TPM, so Windows asks for the recovery key. Suspend BitLocker inside Windows before the cutover (Prepare and fix up), or have each recovery key ready.")
	} else if len(read) == len(vms) && len(vms) > 0 {
		add("ok", "No disk is BitLocker-encrypted (read from the copies).")
	}
	if roles := pick(func(v PlanVM) bool { return len(v.Roles) > 0 }); len(roles) > 0 {
		how := "every block read in the final copy"
		if p.Settings.TrustRoleCBT {
			how = "final copy uses changed block tracking (full read turned off for this plan)"
		}
		add("info", plural(len(roles), "SQL Server or domain controller VM")+" ("+names(roles)+"): shut down first, "+how+", roles checked after the fix-up. Allow more time for their cutover.")
	}
	var at []string
	for _, v := range vms {
		if t := rpTime(v.CutoverAt); t != "" {
			at = append(at, t)
		}
	}
	if len(at) > 0 {
		sort.Strings(at)
		s := "Cutover scheduled for " + FmtWhen(at[0], now, false)
		if len(at) < len(vms) {
			s += fmt.Sprintf(" (%d of %d VMs)", len(at), len(vms))
		}
		add("info", s+".")
	}
	return list
}

// WaveVerdict is a wave's pill in "Ready to cut over?" (renderMpGoNoGo).
type WaveVerdict struct {
	Wave    int
	VMs     []PlanVM
	Checks  []GoCheck
	Verdict string // Go, Check first, Not yet
	Tone    string // good, warning, danger
}

// Waves is renderMpGoNoGo's waves: each wave still to cut over.
func Waves(p Plan, now time.Time, rf ...RoleFinder) []WaveVerdict {
	by := map[int][]PlanVM{}
	for _, v := range p.VMs {
		if v.State != "done" {
			by[v.Wave] = append(by[v.Wave], v)
		}
	}
	var keys []int
	for w := range by {
		keys = append(keys, w)
	}
	sort.Ints(keys)
	var out []WaveVerdict
	for _, w := range keys {
		checks := GoChecks(p, by[w], now, rf...)
		block, warn := false, false
		for _, c := range checks {
			block = block || c.Kind == "block"
			warn = warn || c.Kind == "warn"
		}
		v := WaveVerdict{Wave: w, VMs: by[w], Checks: checks, Verdict: "Go", Tone: "good"}
		if block {
			v.Verdict, v.Tone = "Not yet", "danger"
		} else if warn {
			v.Verdict, v.Tone = "Check first", "warning"
		}
		out = append(out, v)
	}
	return out
}

// PlanPick is the plan picker button (.mp-planpick-button): the plan's name,
// its state and how many VMs are cut over, with a caret.
type PlanPick struct {
	ui.Node
	Name, State, StateTone, Badge string
	OnOpen                        func(x *ui.Ctx)
	// open is while the menu shows: a blue ring and the caret turned.
	open bool
}

var planStateInk = map[string]ui.Color{"": ui.Hex("#52647c"), "failed": ui.Hex("#9b2c22"), "paused": ui.Hex("#74551f"), "copying": ui.Hex("#1f5fbf"), "done": ui.Hex("#52647c"), "rolledback": ui.Hex("#52647c")}

func (p *PlanPick) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := x.ViewW()
	return ui.Size{W: math.Max(260, math.Min(520, 0.34*w)), H: 26.2}
}
func (p *PlanPick) Layout(_ *ui.Ctx, r ui.Rect) { p.Bounds = r }

func (p *PlanPick) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, p.Bounds
	border, fill := ui.Hex("#bcc9d9"), ui.Hex("#ffffff")
	if x.Hovered(p) {
		border, fill = ui.Hex("#94a8c4"), ui.Hex("#f7f9fc")
	}
	c.FillRoundRect(r, 7, t.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(r, 7, 1, t.Themed(border, ui.TwinFill))
	right := r.Right() - 7
	cw := 10.0
	cy := r.Y + (r.H-6)/2
	base, tip := cy, cy+6
	if p.open {
		c.StrokeRoundRect(r, 7, 2, ui.Hex("#2563eb"))
		base, tip = tip, base
	}
	c.FillPath([][]ui.Point{{{X: right - cw, Y: base}, {X: right, Y: base}, {X: right - cw/2, Y: tip}}}, t.Themed(ui.Hex("#52647c"), ui.TwinText))
	right -= cw + 8
	right = paintPlanBadge(x, c, r, right, 8, p.Badge, p.State, p.StateTone)
	nf := t.SansFont(10.66, ui.WeightSemibold)
	ui.TextCentered(c, nf, t.Themed(ui.Hex("#1f2d3d"), ui.TwinText), r.X+8.4, r, ui.TextFits(c, nf, p.Name, right-r.X-8.4))
}

// paintPlanBadge draws a plan's state and count, ending at right, and
// returns where the name must end.
func paintPlanBadge(x *ui.Ctx, c ui.Canvas, r ui.Rect, right, gap float64, badge, state, tone string) float64 {
	t := x.Theme
	bf := t.SansFont(10.5, ui.WeightBold)
	if badge != "" {
		bw := c.MeasureText(bf, badge).W + 8.4
		if bw < 31.5 {
			bw = 31.5
		}
		b := ui.Rect{X: right - bw, Y: r.Y + (r.H-17.2)/2, W: bw, H: 17.2}
		ink, bg := ui.Hex("#41526a"), ui.Hex("#eef2f7")
		switch tone {
		case "done":
			ink, bg = ui.Hex("#1d6b3a"), ui.Hex("#e3f4e8")
		case "failed":
			ink, bg = ui.Hex("#9b2c22"), ui.Hex("#fde8e6")
		}
		c.FillRoundRect(b, 8.6, t.Themed(bg, ui.TwinFill))
		ui.TextCentered(c, bf, t.Themed(ink, ui.TwinText), b.X+(bw-c.MeasureText(bf, badge).W)/2, b, badge)
		right = b.X - gap
	}
	if state != "" {
		sf := t.SansFont(10.5, ui.WeightSemibold)
		sw := c.MeasureText(sf, state).W
		ui.TextCentered(c, sf, t.Themed(planStateInk[tone], ui.TwinText), right-sw, r, state)
		right -= sw + gap
	}
	return right
}

func (p *PlanPick) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if p.Bounds.Contains(e.Pos) && p.OnOpen != nil {
			p.OnOpen(x)
		}
		return true
	case ui.KeyDown:
		if e.Key == ui.KeyEnter || e.Key == ui.KeySpace || e.Key == ui.KeyF4 {
			if p.OnOpen != nil {
				p.OnOpen(x)
			}
			return true
		}
	}
	return false
}

// StatTiles is #mpSummary: the plan's counts, each a button that shows
// those VMs in the Jobs list; a count of 0 is gray and does nothing.
type StatTiles struct {
	ui.Node
	Tiles  [][3]string // key, label, tone
	Counts map[string]int
	OnPick func(key string)
	// Pressed is the tile shown as the list's filter (aria-pressed).
	Pressed string
	// Dock marks tiles in a .dock-top summary bar: on a window 760 px tall
	// or less they shrink to one line, count then label (the page's
	// @media (max-height:760px) .dock-top .mp-stat rule).
	Dock bool
	// Wrap lets a label take two lines in a narrow window instead of making
	// its tile wider than the others (#mpSummary, rule 564).
	Wrap  bool
	hover int
	at    []ui.Rect
	// Tips are what a tile shows when picked, by its key (title).
	Tips map[string]string
}

// TipAt is the tooltip of the tile under p.
func (s *StatTiles) TipAt(p ui.Point) string {
	for i, r := range s.rects() {
		if r.Contains(p) {
			return s.Tips[s.Tiles[i][0]]
		}
	}
	return ""
}

func (s *StatTiles) compact(x *ui.Ctx) bool {
	if !s.Dock || x == nil {
		return false
	}
	h := x.WindowSize().H
	return h > 0 && h <= 760
}

var statTone = map[string][2]ui.Color{
	"":        {ui.Hex("#fbfcfe"), ui.Hex("#dbe3ed")},
	"active":  {ui.Hex("#fbfcfe"), ui.Hex("#dbe3ed")},
	"good":    {ui.Hex("#f2fbf5"), ui.Hex("#a7d8b8")},
	"warning": {ui.Hex("#fff9ea"), ui.Hex("#f0cf8a")},
	"danger":  {ui.Hex("#fff4f3"), ui.Hex("#f1b3ad")},
	"zero":    {ui.Hex("#f1f4f8"), ui.Hex("#e4e8ef")},
}

func (s *StatTiles) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	at := s.place(x, avail.W)
	if len(at) == 0 {
		return ui.Size{W: avail.W}
	}
	return ui.Size{W: avail.W, H: at[len(at)-1].Bottom()}
}

func (s *StatTiles) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	s.at = s.place(x, r.W)
	for i := range s.at {
		s.at[i].X += r.X
		s.at[i].Y += r.Y
	}
}

// place is the page's wrapping row (.mp-summary): each tile is 86 px wide or
// more and shares what its row has left. A tile is never narrower than its
// words, so they are not cut.
func (s *StatTiles) place(x *ui.Ctx, w float64) []ui.Rect {
	const gap = 5.6
	h := 47.2
	compact := s.compact(x)
	if compact {
		h = 30.3
	}
	least := make([]float64, len(s.Tiles))
	for i, t := range s.Tiles {
		need := 17.0
		words := []string{t[1]}
		if s.Wrap {
			words = strings.Fields(t[1])
		}
		wide := 0.0
		for _, word := range words {
			wide = math.Max(wide, x.Measure(x.Theme.SansFont(10.5, ui.WeightNormal), word).W)
		}
		need += wide
		if compact {
			need += x.Measure(x.Theme.SansFont(14, ui.WeightBold), formatCount(s.Counts[t[0]])).W + 12
		}
		least[i] = math.Max(86, need)
	}
	out := make([]ui.Rect, 0, len(s.Tiles))
	y := 0.0
	for from := 0; from < len(least); {
		to, sum := from+1, least[from]
		for to < len(least) && sum+gap+least[to] <= w+0.01 {
			sum += gap + least[to]
			to++
		}
		n := float64(to - from)
		// Every tile the same width, save one whose words need more.
		room, share := w-gap*(n-1), 0.0
		fixed := map[int]bool{}
		for {
			left, free := room, 0.0
			for i := from; i < to; i++ {
				if fixed[i] {
					left -= least[i]
				} else {
					free++
				}
			}
			if free == 0 {
				break
			}
			share = left / free
			again := false
			for i := from; i < to; i++ {
				if !fixed[i] && least[i] > share {
					fixed[i], again = true, true
				}
			}
			if !again {
				break
			}
		}
		at, rowH := 0.0, h
		for i := from; s.Wrap && i < to; i++ {
			tw := share
			if fixed[i] {
				tw = least[i]
			}
			if len(s.label(x, i, tw)) > 1 {
				rowH = h + 15.2
			}
		}
		for i := from; i < to; i++ {
			tw := share
			if fixed[i] {
				tw = least[i]
			}
			if to-from == 1 {
				tw = w
			}
			out = append(out, ui.Rect{X: at, Y: y, W: tw, H: rowH})
			at += tw + gap
		}
		y += rowH + gap
		from = to
	}
	return out
}

// label is tile i's words, in the lines they take in a tile w wide.
func (s *StatTiles) label(x *ui.Ctx, i int, w float64) []string {
	f, t := x.Theme.SansFont(10.5, ui.WeightNormal), s.Tiles[i]
	room := w - 16
	if s.compact(x) {
		room = w - 28 - x.Measure(x.Theme.SansFont(14, ui.WeightBold), formatCount(s.Counts[t[0]])).W
	}
	if words := strings.Fields(t[1]); s.Wrap && len(words) == 2 && x.Measure(f, t[1]).W > room {
		return words
	}
	return []string{t[1]}
}

func (s *StatTiles) rects() []ui.Rect { return s.at }

func (s *StatTiles) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	for i, r := range s.rects() {
		tl := s.Tiles[i]
		n := s.Counts[tl[0]]
		tone := tl[2]
		if n == 0 {
			tone = "zero"
		}
		col := statTone[tone]
		border := col[1]
		if n > 0 && x.Hovered(s) && s.hover == i {
			border = ui.Hex("#9db8e6")
		}
		if s.Pressed != "" && s.Pressed == tl[0] {
			c.FillRoundRect(r, 9, t.Themed(ui.Hex("#f7faff"), ui.TwinFill))
			c.StrokeRoundRect(r, 9, 2, t.Themed(ui.Hex("#2563eb"), ui.TwinFill))
		} else {
			c.FillRoundRect(r, 9, t.Themed(col[0], ui.TwinFill))
			c.StrokeRoundRect(r, 9, 1, t.Themed(border, ui.TwinFill))
		}
		ink := ui.Hex("#1b2942")
		if n == 0 {
			ink = ui.Hex("#52647c")
		}
		if s.compact(x) {
			// One line: 14 px count, 6 px gap, label on its baseline.
			vf, lf := t.SansFont(14, ui.WeightBold), t.SansFont(10.5, ui.WeightNormal)
			num := formatCount(n)
			ui.TextCentered(c, vf, t.Themed(ink, ui.TwinText), r.X+11, ui.Rect{X: r.X, Y: r.Y + 5, W: r.W, H: 20.3}, num)
			lines := s.label(x, i, r.W)
			lx := r.X + 11 + c.MeasureText(vf, num).W + 6
			for j, l := range lines {
				ui.TextCentered(c, lf, t.Themed(ui.Hex("#52647c"), ui.TwinText), lx, ui.Rect{X: r.X, Y: r.Y + 9 + 15.2*float64(j), W: r.W, H: 15.2}, ui.TextFits(c, lf, l, r.Right()-11-lx))
			}
			continue
		}
		vf, lf := t.SansFont(13.94, ui.WeightBold), t.SansFont(10.5, ui.WeightNormal)
		// Its words stand in the middle of a tile a longer label made taller.
		lines := s.label(x, i, r.W)
		top := r.Y + (r.H-32-15.2*float64(len(lines)))/2
		ui.TextCentered(c, vf, t.Themed(ink, ui.TwinText), r.X+8, ui.Rect{X: r.X, Y: top + 5.9, W: r.W, H: 20.2}, formatCount(n))
		for j, l := range lines {
			ui.TextCentered(c, lf, t.Themed(ui.Hex("#52647c"), ui.TwinText), r.X+8, ui.Rect{X: r.X, Y: top + 26.1 + 15.2*float64(j), W: r.W, H: 15.2}, ui.TextFits(c, lf, l, r.W-16))
		}
	}
}

func (s *StatTiles) Event(x *ui.Ctx, e *ui.Event) bool {
	at := -1
	for i, r := range s.rects() {
		if r.Contains(e.Pos) {
			at = i
		}
	}
	switch e.Kind {
	case ui.MouseMove:
		if at != s.hover {
			s.hover = at
			x.Invalidate()
		}
		return at >= 0
	case ui.MouseDown:
		return at >= 0
	case ui.MouseUp:
		if at >= 0 && s.Counts[s.Tiles[at][0]] > 0 && s.OnPick != nil {
			s.OnPick(s.Tiles[at][0])
		}
		return at >= 0
	}
	return false
}

// GoBar is #mpGoBar: "Ready to cut over?" and each wave's verdict.
type GoBar struct {
	ui.Node
	Waves []WaveVerdict
	// OnOpen opens the wave checks at this wave (the pill clicked, or the
	// first).
	OnOpen func(wave int)
	pills  []ui.Rect
	// Stack is the bar in a column of actions: the waves wrap under the
	// question when they don't fit beside it.
	Stack bool
}

func (g *GoBar) fonts(x *ui.Ctx) (ui.Font, ui.Font, ui.Font) {
	return x.Theme.SansFont(12, ui.WeightMedium), x.Theme.SansFont(12, ui.WeightMedium), x.Theme.SansFont(10.5, ui.WeightMedium)
}

func waveName(w int) string {
	if w == 0 {
		return "No wave"
	}
	return fmt.Sprintf("Wave %d", w)
}

func (g *GoBar) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if g.Stack {
		_, h := g.stack(avail.W, func(f ui.Font, s string) float64 { return x.Measure(f, s).W }, x)
		return ui.Size{W: avail.W, H: h}
	}
	tf, pf, cf := g.fonts(x)
	w := 10 + x.Measure(tf, "Ready to cut over?").W + 8
	for i, v := range g.Waves {
		if i > 0 {
			w += 4
		}
		w += x.Measure(pf, waveName(v.Wave)).W + 4 + x.Measure(cf, v.Verdict).W + 16
	}
	return ui.Size{W: w + 10, H: 28}
}

func (g *GoBar) Layout(_ *ui.Ctx, r ui.Rect) { g.Bounds = r }

func (g *GoBar) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, g.Bounds
	border := ui.Hex("#d0d7e2")
	if x.Hovered(g) {
		border = ui.Hex("#94a8c4")
	}
	c.FillRoundRect(r, 6, t.Themed(ui.Hex("#ffffff"), ui.TwinFill))
	c.StrokeRoundRect(r, 6, 1, t.Themed(border, ui.TwinFill))
	c.PushClip(ui.Rect{X: r.X + 1, Y: r.Y, W: r.W - 10, H: r.H})
	defer c.PopClip()
	tf, pf, cf := g.fonts(x)
	ink := t.ButtonInk
	if g.Stack {
		at, _ := g.stack(r.W, func(f ui.Font, s string) float64 { return c.MeasureText(f, s).W }, x)
		th := 14.4
		if len(at) > 0 && at[0].Y < th {
			th = 24
		}
		ui.TextCentered(c, tf, ink, r.X+11, ui.Rect{X: r.X, Y: r.Y + 5, W: r.W, H: th}, "Ready to cut over?")
		g.pills = g.pills[:0]
		for i, p := range at {
			p.X, p.Y = p.X+r.X, p.Y+r.Y
			g.wave(x, c, p, g.Waves[i])
			g.pills = append(g.pills, p)
		}
		return
	}
	xx := r.X + 10
	g.pills = g.pills[:0]
	ui.TextCentered(c, tf, ink, xx, r, "Ready to cut over?")
	xx += c.MeasureText(tf, "Ready to cut over?").W + 8
	for _, v := range g.Waves {
		n := waveName(v.Wave)
		ui.TextCentered(c, pf, t.Themed(ui.Hex("#41526a"), ui.TwinText), xx, r, n)
		xx += c.MeasureText(pf, n).W + 4
		cc := mhBadge[v.Tone].Themed(t)
		cw := c.MeasureText(cf, v.Verdict).W + 16
		b := ui.Rect{X: xx, Y: r.Y + 3, W: cw, H: 22}
		c.FillRoundRect(b, 10, cc.Fill)
		c.StrokeRoundRect(b, 10, 1, cc.Border)
		ui.TextCentered(c, cf, cc.Ink, xx+8, b, v.Verdict)
		g.pills = append(g.pills, ui.Rect{X: b.X - 4 - c.MeasureText(pf, n).W, Y: r.Y, W: c.MeasureText(pf, n).W + 4 + cw, H: r.H})
		xx += cw + 4
	}
}

// stack places each wave for a bar w wide, measured from its corner, and
// says how tall the bar is.
func (g *GoBar) stack(w float64, width func(ui.Font, string) float64, x *ui.Ctx) ([]ui.Rect, float64) {
	tf, pf, cf := g.fonts(x)
	const pillH, gap = 24, 4
	in := w - 22
	ws, all := make([]float64, len(g.Waves)), 0.0
	for i, v := range g.Waves {
		ws[i] = math.Min(in, width(pf, waveName(v.Wave))+4+width(cf, v.Verdict)+18)
		all += ws[i] + gap
	}
	if tw := width(tf, "Ready to cut over?") + 8; tw+all-gap <= in {
		out, at := make([]ui.Rect, len(ws)), 11+tw
		for i := range ws {
			out[i] = ui.Rect{X: at, Y: 5, W: ws[i], H: pillH}
			at += ws[i] + gap
		}
		return out, 10 + pillH
	}
	out, at, y := make([]ui.Rect, len(ws)), 11.0, 5+14.4+gap
	for i := range ws {
		if at > 11 && at+ws[i] > 11+in {
			at, y = 11, y+pillH+gap
		}
		out[i] = ui.Rect{X: at, Y: y, W: ws[i], H: pillH}
		at += ws[i] + gap
	}
	return out, y + pillH + 5
}

// wave draws one wave's name and its verdict chip in r.
func (g *GoBar) wave(x *ui.Ctx, c ui.Canvas, r ui.Rect, v WaveVerdict) {
	t := x.Theme
	_, pf, cf := g.fonts(x)
	n := waveName(v.Wave)
	ui.TextCentered(c, pf, t.Themed(ui.Hex("#41526a"), ui.TwinText), r.X, r, n)
	cc := mhBadge[v.Tone].Themed(t)
	cw := c.MeasureText(cf, v.Verdict).W + 18
	b := ui.Rect{X: r.Right() - cw, Y: r.Y, W: cw, H: r.H}
	c.FillRoundRect(b, 10, cc.Fill)
	c.StrokeRoundRect(b, 10, 1, cc.Border)
	ui.TextCentered(c, cf, cc.Ink, b.X+9, b, v.Verdict)
}

// Event opens the wave checks (#mpGoBar's click).
func (g *GoBar) Event(_ *ui.Ctx, e *ui.Event) bool {
	open := func(i int) {
		if g.OnOpen != nil && i < len(g.Waves) {
			g.OnOpen(g.Waves[i].Wave)
		}
	}
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if !g.Bounds.Contains(e.Pos) {
			return true
		}
		for i, p := range g.pills {
			if p.Contains(e.Pos) {
				open(i)
				return true
			}
		}
		open(0)
		return true
	case ui.KeyDown:
		if e.Key == ui.KeyEnter || e.Key == ui.KeySpace {
			open(0)
			return true
		}
	}
	return false
}

// PlanSettings is the screen.
type PlanSettings struct {
	// OpenRunbook is #mpRunbook: the Runbook and network map tool.
	OpenRunbook func()
	// OpenTool opens another tool of the window, such as New migration.
	OpenTool func(id string)
	// StartElsewhere opens New migration for a new plan on a computer that
	// is no Hyper-V host, with these VMs ticked; nil ids came from New plan.
	StartElsewhere func(ids []string)
	// newIDs and newName are the VMs and the name the next new plan starts
	// with.
	newIDs  []string
	newName string
	runbook *ui.Button

	ui.Node
	// profiles and profileKeeps are the Saved defaults list and what each
	// bar shows (the page's profiles and profileKeep).
	profiles     profileStore
	profileKeeps map[string]*profileKeep
	api          API
	Post         func(func())
	Now          func() time.Time
	// ShowInJobs shows a plan's VMs in that state in the Jobs list
	// (mpShowInJobs): label for the filter bar and the rows' keys.
	ShowInJobs func(label string, keys map[string]bool)
	// Places remembers the picked plan and the plans' order.
	Places *Places
	// Close closes the drawer.
	Close func()
	// CutOver opens the Cut over form for these Jobs rows (Cut over wave).
	CutOver func(keys map[string]bool)
	// RollsNow says that a roll back of this VM runs (rbRunsNow).
	RollsNow func(name string) bool
	// BackOpen says that its last roll back did not finish (rbUnsure).
	BackOpen func(name string) bool

	state    *PlansState
	closed   bool
	err      string
	loaded   bool
	selected string
	// net is the plan's Network now.
	net  *LocalNet
	busy bool

	pick     *PlanPick
	empty    *ui.Label
	detail   *ui.Box
	title    *ui.Label
	chip     *ui.Chip
	progress *planProgress
	cards    *dxGrid
	// bodyScroll scrolls the pane with the picked plan's overview (detail).
	bodyScroll *ui.Scroll
	advice     *ui.Label
	adviceBox  *NoteBox
	tiles      *StatTiles
	sync       *ui.Button
	pause      *ui.Button
	edit       *ui.Button
	del        *ui.Button
	gobar      *GoBar
	goDlg      *ui.Dialog
	goRows     *ui.Box
	goFirst    int
	// roleFind is mpRoleFindings over the inventory read once Plan
	// settings opens (nil until it is read).
	roleFind RoleFinder
	// inv is that inventory; wantNets opens Change settings at the networks
	// once the plans are read (openPlanNetworks).
	inv       *NwInventory
	wantNets  bool
	invAsked  bool
	bootBtn   *ui.Button
	rckBtn    *ui.Button
	cxBtn     *ui.Button
	actions   *autoGrid
	cx        *CutoverActionsWin
	rck       *ReplicaChecksWin
	bootStrip *BootStrip
	boot      *BootOrder
	status    *ui.Label
	errLine   *ui.Label
	ctx       *ui.Ctx
	newPlan   *ui.Button
	// form is #mpNew while Change settings or New plan shows it, in
	// formBox in place of the plan's detail (renderMp).
	form     *PlanForm
	formBox  *ui.Scroll
	formWait *ui.Label
	formSeq  int
	// blocked and mpErr are #mpBlocked and #mpError; signIn is #mpSignIn.
	blocked *NoteBox
	// none is the card that stands in for the plans while there are none.
	none ui.Widget
	// count is #mpPlanCount: how many plans the picker holds.
	count      *ui.Label
	blockedTxt *ui.Label
	mpErr      *NoteBox
	mpErrTxt   *ui.Label
	signIn     *planSignIn
	hvw        *hvWaits
}

// NewPlanSettings builds the screen; call Load to read it.
func NewPlanSettings(api API) *PlanSettings {
	s := &PlanSettings{api: api, Now: time.Now}
	s.pick = &PlanPick{Name: "Choose a plan"}
	s.pick.Focusable, s.pick.Cursor, s.pick.Label = true, ui.CursorHand, "Plan"
	s.pick.OnOpen = func(x *ui.Ctx) { s.openPick(x) }
	newPlan := ui.PrimaryButton("New plan", func() { s.startNew(nil, "") })
	s.newPlan = newPlan
	plabel := inked(ui.Text("Plan", 10.5, ui.WeightBold, ui.ToneText), "#334156")
	s.count = inked(ui.Text("", 12, ui.WeightNormal, ui.ToneMuted), "#52647c")
	s.count.FzMin = 10.5
	planBar := ui.HBox(8, plabel, s.pick, s.count, ui.Spacer(), newPlan)
	planBar.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Border: x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill), BorderW: 1, BorderSides: &[4]bool{false, false, true, false},
			Padding: ui.Insets{Top: 2.8, Bottom: 3.8}}
	}
	s.empty = formHelp("")
	s.empty.Hidden = true
	open := func(id string) {
		if s.Close != nil {
			s.Close()
		}
		if s.OpenTool != nil {
			s.OpenTool(id)
		}
	}
	s.none = emptyModern("No plans yet", "Start a new migration and it builds the plan with you.",
		emptyAction{Label: "Start in New migration", Primary: true, Run: func() { open("wizard") }},
		emptyAction{Label: "Read a virtualization platform in Discovery", Run: func() { open("environment") }})
	s.none.Base().Hidden = true
	s.title = inked(ui.Text("", 11.48, ui.WeightBold, ui.ToneText), "#1b2942")
	s.title.Grow, s.title.Shrink = 1, true
	s.bootBtn = ui.SecondaryButton("Boot order…", "", func() { s.openBootOrder() })
	s.bootBtn.Tooltip = "Cut over or test the plan's VMs in groups, one group after another, each waiting until the one before is ready"
	s.bootStrip = newBootStrip(s)
	s.rckBtn = ui.SecondaryButton("Replica checks…", "", func() { s.openReplicaChecks() })
	s.rckBtn.Tooltip = "Start copies as isolated test VMs on a schedule, check them and remove them again"
	s.cxBtn = ui.SecondaryButton("Cutover actions…", "", func() { s.openCutoverActions() })
	s.cxBtn.Tooltip = "New addresses, DNS records, services, a command and scripts at each VM's cutover"
	s.chip = ui.NewChip("", ui.ChipNeutral)
	titleRow := ui.HBox(8, s.title, s.chip)
	s.progress = newPlanProgress()
	s.cards = newDxGrid(210, 8, 8)
	s.advice = ui.Text("", 10.5, ui.WeightNormal, ui.ToneText)
	s.advice.Wrap = true
	s.adviceBox = &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea")}
	s.adviceBox.Children = []ui.Widget{drawerErr(s.advice)}
	adviceBox := s.adviceBox
	s.tiles = &StatTiles{Dock: true, Wrap: true, Tiles: planTilesFor(PlanSummary{}), Counts: map[string]int{}, hover: -1}
	s.tiles.OnPick = s.showInJobs
	s.sync = ui.SecondaryButton("Sync all now", "", s.syncAll)
	s.pause = ui.SecondaryButton("Pause the whole plan", "", s.togglePause)
	s.edit = ui.SecondaryButton("Change settings", "", func() { s.openForm(true) })
	s.runbook = ui.SecondaryButton("Runbook and network map…", "", func() {
		if s.OpenRunbook != nil {
			s.OpenRunbook()
		}
	})
	s.runbook.Tooltip = "Waves, network map and the runbook (HTML and Word)"
	s.del = ui.SecondaryButton("Delete plan", "", s.askDelete)
	s.gobar = &GoBar{Stack: true}
	s.gobar.Tooltip = "Open the cutover checks of each wave still to cut over"
	s.gobar.Focusable, s.gobar.Cursor, s.gobar.Label = true, ui.CursorHand, "Ready to cut over?"
	s.gobar.OnOpen = s.openGo
	// Network now ends the row (#mpBwBox) for the picked plan's VMs.
	s.net = newLocalNet(api, s.post, s.relayout, func(*bwMeters, time.Time) ([]bwRow, bool) {
		if s.state == nil {
			return nil, false
		}
		return planNetRows(s.plan()), true
	})
	netRow := ui.HBox(8, ui.Spacer(), s.net.W)
	s.actions = newAutoGrid(210, 8,
		planGroup("Run", "Copies keep every VM in sync until its cutover.", s.sync, s.pause),
		planGroup("Cutover", "What happens when the VMs move, and in what order.", s.cxBtn, s.bootBtn, s.rckBtn, s.gobar),
		planGroup("Plan", "Change, document or remove the whole plan.", s.edit, s.runbook, s.del))
	s.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	s.status.Wrap = true
	s.detail = ui.VBox(10, titleRow, s.bootStrip, adviceBox, s.progress, ui.VBox(8, s.tiles, netRow),
		planHead("Settings"), s.cards, planHead("Actions"), s.actions, s.status)
	s.detail.Style.Padding.Top = 8
	purpose := fixedText("Settings and actions for the whole plan. Each VM's own progress and tools are in its row in the Jobs list.", 13, ui.WeightNormal, ui.ToneMuted)
	quiet2(purpose)
	purpose.Wrap, purpose.LineHeight = true, 1.4
	s.errLine = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	s.errLine.Wrap, s.errLine.Hidden = true, true
	s.formWait = formHelp("Loading the plan's settings…")
	s.formWait.Hidden = true
	s.formBox = ui.NewScroll(ui.VBox(0))
	s.formBox.Hidden, s.formBox.Gutter = true, true
	alert := func(fill, line, ink string) (*NoteBox, *ui.Label) {
		l := inked(ui.Text("", 12, ui.WeightNormal, ui.ToneText), ink)
		l.Wrap, l.FzMin = true, 10.5
		nb := &NoteBox{Fill: ui.Hex(fill), Line: ui.Hex(line), Pad: ui.Insets{Top: 7, Right: 8.4, Bottom: 7, Left: 8.4}}
		nb.Children = []ui.Widget{drawerErr(l)}
		nb.Hidden = true
		return nb, l
	}
	s.blocked, s.blockedTxt = alert("#fff9ea", "#f0cf8a", "#74551f")
	s.mpErr, s.mpErrTxt = alert("#fff2f2", "#f0b4b4", "#8c2626")
	s.mpErr.Children = []ui.Widget{s.mpErrTxt}
	s.signIn = newPlanSignIn(s)
	// #mpHvConnect: the plan's Hyper-V host when it waits to connect.
	s.hvw = newHvWaits(api, s.post, s.relayout)
	s.hvw.only = func() string {
		if p := s.plan(); p != nil && s.form == nil && s.formWait.Hidden {
			return p.Settings.RemoteHost
		}
		return ""
	}
	s.hvw.changed = func() { s.apply(); s.relayout() }
	// The whole pane scrolls, its first lines too (.mp-body); the form scrolls
	// by itself under them.
	top := ui.VBox(8.4, s.errLine, purpose, s.blocked, s.signIn.box, s.hvw, s.mpErr, planBar, s.empty, s.none, s.detail)
	top.GapFn = func(x *ui.Ctx, w ui.Widget) float64 {
		if w == ui.Widget(s.blocked) || w == ui.Widget(s.mpErr) {
			return 24 * x.Sp()
		}
		return 12 * x.Sp()
	}
	s.bodyScroll = ui.NewScroll(top)
	card := ui.NewToolCard("", s.openAbout, s.bodyScroll, s.formWait, s.formBox)
	card.Grow = 1
	card.AboutAtRight()
	s.Children = []ui.Widget{card}
	s.Grow = 1
	s.apply()
	return s
}

func (s *PlanSettings) post(fn func()) {
	if s.Post != nil {
		s.Post(fn)
	} else {
		fn()
	}
}

func (s *PlanSettings) relayout() {
	if s.ctx != nil && s.ctx.UI != nil {
		s.ctx.UI.Layout()
	}
}

// Load is mpLoad.
func (s *PlanSettings) Load() {
	if !s.invAsked {
		s.invAsked = true
		s.readRoles()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var st PlansState
		err := s.api.Get(ctx, "/api/plans", &st)
		s.post(func() {
			s.loaded = true
			s.hvw.refresh(s.Post)
			if err != nil {
				s.err = "Could not read the migration plans from this server: " + err.Error() + ". Check now reads them again."
			} else {
				markRolling(st.Plans, s.RollsNow, s.BackOpen)
				s.err, s.state = "", &st
				if s.selected == "" && s.Places != nil {
					s.selected = s.Places.Pick("plan")
				}
				if s.net.W.Off {
					// The page draws it with the plan, not at its next read.
					defer s.net.Render()
				}
			}
			s.apply()
			s.relayout()
			s.openNets()
		})
	}()
}

// readRoles reads the inventory for the wave checks' SQL Server and
// domain controller findings (vmInventory).
func (s *PlanSettings) readRoles() {
	go func() {
		nets, raw := readInventory(context.Background(), s.api)
		var inv PickInventory
		if nets == nil || json.Unmarshal(raw, &inv) != nil {
			return
		}
		s.post(func() {
			s.inv = nets
			s.roleFind = RoleFindings(inv.Inventory.VMs)
			s.apply()
			s.relayout()
		})
	}()
}

// nameWritten puts the plan that is being written in the Plan box: its
// name, or New plan (rule 544).
func (s *PlanSettings) nameWritten() {
	if s.form == nil {
		return
	}
	s.pick.Name, s.pick.State, s.pick.Badge = "New plan", "", ""
	if s.form.edit != nil {
		s.pick.Name = s.form.edit.Name
	}
}

// plan is mpPlan: the chosen plan, or the first one.
func (s *PlanSettings) plan() *Plan {
	if s.state == nil || len(s.state.Plans) == 0 {
		return nil
	}
	for i := range s.state.Plans {
		if s.state.Plans[i].ID == s.selected {
			return &s.state.Plans[i]
		}
	}
	s.selected = s.state.Plans[0].ID
	return &s.state.Plans[0]
}

// apply is renderMp and renderMpDetail.
func (s *PlanSettings) apply() {
	s.errLine.Text, s.errLine.Hidden = s.err, s.err == ""
	p := s.plan()
	editing := s.form != nil || !s.formWait.Hidden
	s.detail.Hidden = p == nil || editing
	s.bodyScroll.Grow = 1
	if editing {
		s.bodyScroll.Grow, s.bodyScroll.Offset = 0, 0
	}
	s.count.Text = ""
	if s.state != nil && len(s.state.Plans) > 1 {
		s.count.Text = fmt.Sprintf("%d plans", len(s.state.Plans))
	}
	s.empty.Hidden = p != nil || editing || s.loaded
	s.none.Base().Hidden = p != nil || editing || !s.loaded
	s.newPlan.Selected = editing && (s.form == nil || s.form.edit == nil)
	s.edit.Disabled = s.busy
	// renderMp's banners: the server's error, why the plan cannot copy
	// yet, and the inline sign-in when it waits for vCenter or ESXi.
	var notes []string
	if st := s.state; st != nil {
		s.mpErrTxt.Text, s.mpErr.Hidden = st.Error, st.Error == ""
		if st.HyperVHere != nil && !*st.HyperVHere && !(p != nil && p.Settings.RemoteHost != "") {
			notes = append(notes, "This computer is not a Hyper-V host. Choose New migration, then Another Hyper-V host or cluster, to run the plan from here.")
		}
		if p != nil && p.Blocked != "" && !(mpHvBlockedRe.MatchString(p.Blocked) && len(s.hvw.list) > 0) {
			notes = append(notes, p.Blocked)
		} else if st.Blocked != "" {
			notes = append(notes, "Waiting: "+st.Blocked)
		}
	}
	s.blockedTxt.Text, s.blocked.Hidden = strings.Join(notes, " "), len(notes) == 0
	if editing {
		s.signIn.render(nil)
	} else {
		s.signIn.render(p)
	}
	if p == nil {
		s.pick.Name, s.pick.State, s.pick.Badge = "Choose a plan", "", ""
		s.nameWritten()
		s.empty.Text = "Loading the migration plans…"
		return
	}
	now := s.Now()
	st, tone := PlanState(p.Summary, p.Paused)
	s.pick.Name, s.pick.State, s.pick.StateTone = p.Name, st, tone
	s.pick.Badge = fmt.Sprintf("%d/%d", p.Summary.Done, p.Summary.Total)
	s.nameWritten()
	s.title.Text = p.Name
	if p.Paused {
		s.title.Text += " (paused)"
	}
	s.overview(*p, now)
	adv := PlanAdvice(*p, now)
	s.advice.Text = adv
	s.adviceBox.Hidden = adv == ""
	s.tiles.Tiles = planTilesFor(p.Summary)
	s.tiles.Tips = map[string]string{}
	for _, t := range s.tiles.Tiles {
		n := p.Summary.of(t[0])
		s.tiles.Counts[t[0]], s.tiles.Tips[t[0]] = n, planTileTip(t, n)
	}
	n := len(p.VMs)
	if p.Paused {
		s.pause.Text = "Resume the whole plan"
	} else {
		s.pause.Text = "Pause the whole plan (" + plural(n, "VM")
		if p.Cutovers > 0 {
			s.pause.Text += ", " + plural(p.Cutovers, "scheduled cutover")
		}
		s.pause.Text += ")"
	}
	s.sync.Disabled = s.busy || p.Paused
	s.pause.Disabled, s.del.Disabled = s.busy, s.busy
	n = 0
	if p.Settings.BootOrder != nil {
		n = len(p.Settings.BootOrder.Groups)
	}
	s.bootBtn.Text = "Boot order…"
	if n > 0 {
		s.bootBtn.Text = fmt.Sprintf("Boot order (%s)…", plural(n, "group"))
	}
	s.bootStrip.show(p, BootRunOf(s.state, p.ID), now)
	left := 0
	for _, v := range p.VMs {
		if v.State != "done" {
			left++
		}
	}
	s.cxBtn.Hidden = left == 0
	if s.boot != nil && s.boot.id == p.ID && !s.boot.dirty && !s.boot.closed {
		s.boot.reload(p)
	}
	if s.rck != nil && s.rck.id == p.ID && !s.rck.closed {
		s.rck.runsAndStop()
	}
	s.gobar.Waves = Waves(*p, now, s.roleFind)
	s.gobar.Hidden = len(s.gobar.Waves) == 0
	s.goRefresh()
}

// showInJobs is mpShowInJobs: the plan's VMs in that state, in Jobs.
func (s *PlanSettings) showInJobs(f string) {
	p := s.plan()
	if p == nil || s.ShowInJobs == nil {
		return
	}
	label := p.Name
	keys := map[string]bool{}
	for _, t := range PlanTiles {
		if t[0] == f && f != "total" {
			label += " · " + t[1]
		}
	}
	for _, v := range p.VMs {
		if PlanMatches(v, f) {
			keys["plan:"+p.ID+"|"+v.ID] = true
		}
	}
	s.ShowInJobs(label, keys)
	if s.Close != nil {
		s.Close()
	}
}

// do posts one whole-plan action and reads the plans again.
func (s *PlanSettings) do(body map[string]any, busyText string, after func(err error, out map[string]any)) {
	if s.busy {
		return
	}
	s.busy = true
	s.status.Text, s.status.Tone = busyText, ui.ToneMuted
	s.apply()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		out := map[string]any{}
		err := s.api.Post(ctx, "/api/plans", body, &out)
		s.post(func() {
			s.busy = false
			if err != nil {
				s.status.Text, s.status.Tone = err.Error(), ui.ToneBad
			} else {
				s.status.Text = ""
			}
			if after != nil {
				after(err, out)
			}
			s.apply()
			s.relayout()
		})
		s.Load()
	}()
}

var syncSignInRe = regexp.MustCompile(`^(Read the inventory of|Read \S+ in Discovery|Sign in to) `)

// SyncText is mpSyncText.
func SyncText(a map[string]any) (string, bool) {
	q, _ := a["queued"].(float64)
	var skipped []string
	if l, ok := a["skipped"].([]any); ok {
		for _, x := range l {
			skipped = append(skipped, fmt.Sprint(x))
		}
	}
	left := ""
	if len(skipped) > 0 {
		left = " Left alone: " + strings.Join(skipped, "; ") + "."
	}
	if q == 0 {
		return "Nothing to sync." + left, true
	}
	t := plural(int(q), "VM") + " asked to sync"
	if p, _ := a["paused"].(bool); p {
		return t + ", but the plan is paused. Resume it to copy." + left, true
	}
	if w, _ := a["waiting"].(string); w != "" {
		if syncSignInRe.MatchString(w) {
			w += " Sign in above and it syncs."
		}
		return t + ", but the plan cannot copy yet: " + w + left, true
	}
	return t + ". Copying starts within 20 seconds; each VM shows its progress below." + left, false
}

func (s *PlanSettings) syncAll() {
	p := s.plan()
	if p == nil {
		return
	}
	s.do(map[string]any{"action": "sync", "id": p.ID, "vmIds": []string{}}, "Asking every VM to sync…", func(err error, out map[string]any) {
		if err != nil {
			return
		}
		a, _ := out["sync"].(map[string]any)
		text, bad := SyncText(a)
		s.status.Text = text
		if bad {
			s.status.Tone = ui.ToneBad
		}
	})
}

func (s *PlanSettings) togglePause() {
	p := s.plan()
	if p == nil {
		return
	}
	if p.Paused || p.Cutovers == 0 {
		act := "pause"
		if p.Paused {
			act = "resume"
		}
		s.do(map[string]any{"action": act, "id": p.ID}, "", nil)
		return
	}
	held := "is"
	does := "does"
	if p.Cutovers != 1 {
		held, does = "are", "do"
	}
	s.confirm("Pause the whole plan "+p.Name, "Pause the whole plan",
		fmt.Sprintf("Every VM of %s stops syncing. Its %s %s not start while the plan is paused, and one whose time passes waits until you choose Cut over now. To hold one VM only, use Pause on its row.", p.Name, plural(p.Cutovers, "scheduled cutover"), does),
		fmt.Sprintf("I understand %s %s held while the plan is paused", plural(p.Cutovers, "scheduled cutover"), held),
		map[string]any{"action": "pause", "id": p.ID, "confirm": p.Name}, nil)
}

func (s *PlanSettings) askDelete() {
	p := s.plan()
	if p == nil {
		return
	}
	s.confirm("Delete the plan "+p.Name, "Delete plan",
		"The plan stops syncing and its scheduled cutovers are canceled. Copied disks and created VMs are left in place.",
		"I understand the plan "+p.Name+" is deleted and its schedules stop",
		map[string]any{"action": "delete", "id": p.ID, "confirm": p.Name}, func() { s.selected = "" })
}

// confirm is openMigrateDialog with the tick-box confirmation (rule 55).
func (s *PlanSettings) confirm(title, button, text, understand string, body map[string]any, after func()) {
	if s.ctx == nil {
		return
	}
	tick := ui.NewConfirmTick(understand, nil)
	if exp := bodyExpected(body); exp != "" {
		typedAs(tick, exp, "Type the plan's name to confirm: "+exp)
	}
	var closeFn, failed func()
	status := newRefusalLine(s.ctx, s.api, s.post, func() { closeFn() })
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, formHelp(text), tick, status), run, cancel).Confirm(640)
	tick.OnChange = func(on bool) { run.Disabled = !on; s.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		ready := confirmSending(d, tick, run, cancel)
		status.Clear()
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 60*time.Second)
			defer c()
			err := s.api.Post(ctx, "/api/plans", body, nil)
			s.post(func() {
				ready()
				if err != nil {
					status.Show(err)
					failed()
					s.relayout()
					return
				}
				if after != nil {
					after()
				}
				closeFn()
			})
			s.Load()
		}()
	}
	startConfirm(d, s.ctx, tick, run, false, &closeFn, &failed)
}

func (s *PlanSettings) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (s *PlanSettings) Layout(x *ui.Ctx, r ui.Rect) {
	s.ctx = x
	s.Bounds = r
	s.Children[0].Layout(x, r)
}

func (s *PlanSettings) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &s.Node) }
func (s *PlanSettings) Event(*ui.Ctx, *ui.Event) bool { return false }

// OpenPlanSettings opens Plan settings as a pane drawer and reads it.
func OpenPlanSettings(x *ui.Ctx, api API, post func(func()), show func(string, map[string]bool)) *PlanSettings {
	s := NewPlanSettings(api)
	s.Post, s.ShowInJobs = post, show
	d := ui.NewDrawer("Plan settings", s)
	d.TitleInk()
	d.Kind, d.Fill, d.PaneW = ui.DrawerPane, true, 780
	// The page reads the plans every 3 s while they show (mpLoad's poll).
	stop := make(chan struct{})
	d.OnClose = func() { s.closed = true; close(stop); s.net.Stop() }
	s.Close = d.Open(x)
	s.Load()
	s.net.Start()
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				s.Load()
			}
		}
	}()
	return s
}

// NoteBox is a rounded, tinted box around one widget (.mp-advice and the
// page's other callouts), its colors themed.
type NoteBox struct {
	ui.Node
	Fill, Line ui.Color
	// Warn fills it with the look's soft warning color instead of Fill.
	Warn bool
	// Pad is the inner padding; zero means the advice box's 5.6 x 7.
	Pad ui.Insets
}

func (n *NoteBox) pad() ui.Insets {
	if n.Pad != (ui.Insets{}) {
		return n.Pad
	}
	return ui.Insets{Top: 5.6, Right: 7, Bottom: 5.6, Left: 7}
}

func (n *NoteBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	p := n.pad()
	in := ui.MeasureOf(x, n.Children[0], ui.Size{W: avail.W - p.Left - p.Right - 2, H: avail.H})
	return ui.Size{W: avail.W, H: in.H + p.Top + p.Bottom + 2}
}

func (n *NoteBox) Layout(x *ui.Ctx, r ui.Rect) {
	n.Bounds = r
	p := n.pad()
	n.Children[0].Layout(x, ui.Rect{X: r.X + 1 + p.Left, Y: r.Y + 1 + p.Top, W: r.W - 2 - p.Left - p.Right, H: r.H - 2 - p.Top - p.Bottom})
}

func (n *NoteBox) Paint(x *ui.Ctx, c ui.Canvas) {
	fill := x.Theme.Themed(n.Fill, ui.TwinFill)
	if n.Warn {
		fill = x.Theme.WarningSoft
	}
	c.FillRoundRect(n.Bounds, 8, fill)
	c.StrokeRoundRect(n.Bounds, 8, 1, x.Theme.Themed(n.Line, ui.TwinFill))
	ui.PaintChildren(x, c, &n.Node)
}

func (n *NoteBox) Event(*ui.Ctx, *ui.Event) bool { return false }

// openAbout is the card's About: the tool's intro in a fold drawer (rule 330).
func (s *PlanSettings) openAbout() {
	if s.ctx == nil {
		return
	}
	d := ui.NewDrawer("About Migration plans", aboutBox("plans",
		formHelp("Move a group of VMs from any platform Discovery reads to this Hyper-V host together. A plan copies every VM while it runs, keeps the copies in sync on a schedule, lets you test any VM on an isolated copy, and cuts VMs over now or at a time you choose. Nothing is installed in the VMs."),
		formHelp("Plans run while this application is open on this computer, signed in to vCenter or ESXi in Discovery. Leave it open for scheduled copies and cutovers.")))
	d.Kind = ui.DrawerFold
	d.Open(s.ctx)
}

// say shows a short result under the plan's actions (the page's notice).
func (s *PlanSettings) say(text string) {
	s.status.Text, s.status.Tone = text, ui.ToneMuted
	s.relayout()
}

// checkNow is checkNowButton: ask again now, changing nothing.
func (s *PlanSettings) checkNow(kind, name string, btn *ui.Button) {
	btn.Disabled = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Message string `json:"message"`
		}
		err := s.api.Post(ctx, "/api/checknow", map[string]any{"kind": kind, "name": name}, &out)
		s.post(func() {
			btn.Disabled = false
			switch {
			case err != nil:
				s.status.Text, s.status.Tone = err.Error(), ui.ToneBad
			case out.Message != "":
				s.say(out.Message)
			default:
				s.say("Asking again now.")
			}
			s.relayout()
		})
	}()
}

// ask is cfmAsk with force: a plain question with Cancel and the action.
func (s *PlanSettings) ask(title, text, button string, fn func()) {
	cfmAskAlways(s.ctx, title, []string{text}, button, fn)
}

// profileKeep is profileKeep[id], made on first use.
func (s *PlanSettings) profileKeep(id string) *profileKeep {
	if s.profileKeeps == nil {
		s.profileKeeps = map[string]*profileKeep{}
	}
	if s.profileKeeps[id] == nil {
		s.profileKeeps[id] = &profileKeep{}
	}
	return s.profileKeeps[id]
}

// KeyParts are the tiles that hold something.
func (s *StatTiles) KeyParts() []ui.Rect {
	var out []ui.Rect
	for i, r := range s.rects() {
		if s.OnPick != nil && s.Counts[s.Tiles[i][0]] > 0 {
			out = append(out, r)
		}
	}
	return out
}

// drawerErr is errLine in a drawer.
func drawerErr(l *ui.Label) *ui.ErrLine {
	e := ui.NewErrText(l)
	e.Drawer = true
	return e
}
