package screens

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// A plan VM's own state in the Jobs list (asMpVm): what runs for it other
// than a copy round (rowWork) and its few words (mpRowHint), read from
// GET /api/plans, with the fix-ups and role checks of GET /api/state.

// PlanVMMore is the part of mbVMView the Jobs row reads beyond PlanVM.
type PlanVMMore struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Seeded bool   `json:"seeded"`
	// Source is hyperv for a VM on a Hyper-V host.
	Source string `json:"source"`
	// Method is how it is copied (offline: at its cutover, while shut
	// down); Overrides its own settings (#ovDialog).
	Method string `json:"method"`
	// Role is set by hand ("" found automatically); RoleWhy how it was found.
	Role    string `json:"role"`
	RoleWhy string `json:"roleWhy"`
	Wave    int    `json:"wave"`
	// The last round (mpReadInfo) and where the copies are.
	readRound
	LastSync string `json:"lastSync"`
	// Late: its newest copy is older than its syncs allow (rule 682).
	Late       bool   `json:"late"`
	CutOver    string `json:"cutOver"`
	CopyFolder string `json:"copyFolder"`
	Volumes    []struct {
		Kind      string `json:"kind"`
		Disk      int    `json:"disk"`
		Partition int    `json:"partition"`
		SizeBytes int64  `json:"sizeBytes"`
	} `json:"volumes"`
	// Node is the host chosen to start on, Size the new VM's own size.
	Node           string         `json:"node"`
	Size           *VMSize        `json:"size"`
	Overrides      map[string]any `json:"overrides"`
	Error          string         `json:"error"`
	NextSync       string         `json:"nextSync"`
	CutoverAt      string         `json:"cutoverAt"`
	TestedAt       string         `json:"testedAt"`
	CutoverBlocked string         `json:"cutoverBlocked"`
	// CutoverMissed is a cutover time that passed while the application was
	// closed; it waits for a person (rule 408).
	CutoverMissed string `json:"cutoverMissed"`
	// CutoverWhy is why that cutover stopped before the old server was shut
	// down (rule 605).
	CutoverWhy string   `json:"cutoverWhy"`
	Attention  string   `json:"attention"`
	Paused     bool     `json:"paused"`
	Held       string   `json:"held"`
	Waiting    string   `json:"waiting"`
	Roles      []string `json:"roles"`
	Live       any      `json:"live"`
	// UsableAt is the newest whole copy; Points lists every recovery point.
	UsableAt   string            `json:"usableAt"`
	Points     []json.RawMessage `json:"points"`
	RolledBack *PlanRollback     `json:"rolledBack"`
	Leftover   *Leftover         `json:"leftover"`
	Down       *PlanDown         `json:"down"`
	Placement  *Placement        `json:"placement"`
	Disks      []json.RawMessage `json:"disks"`
	Test       *struct {
		Name       string `json:"name"`
		VMID       string `json:"vmId"`
		Error      string `json:"error"`
		NotStarted bool   `json:"notStarted"`
		Ending     bool   `json:"ending"`
	} `json:"test"`
	Gate *struct {
		Blocks    []string `json:"blocks"`
		Running   bool     `json:"running"`
		Test      bool     `json:"test"`
		Skipped   string   `json:"skipped"`
		CheckedAt string   `json:"checkedAt"`
		Notes     []string `json:"notes"`
	} `json:"gate"`
	// RDM is "leave" when physical-mode RDMs stay out of the copy, with
	// PassThrough the host disks the new VM gets; ResetCBT is set when the
	// next round resets change tracking (mpStateCell).
	RDM         string         `json:"rdm"`
	PassThrough map[string]any `json:"passThrough"`
	ResetCBT    bool           `json:"resetCbt"`
	TestCheck   *struct {
		State   string `json:"state"`
		Message string `json:"message"`
		TestVM  string `json:"testVM"`
	} `json:"testCheck"`
	Verify *struct {
		Passed         bool   `json:"passed"`
		Summary        string `json:"summary"`
		Report         string `json:"report"`
		Running        bool   `json:"running"`
		Percent        int    `json:"percent"`
		Bytes          int64  `json:"bytes"`
		TotalBytes     int64  `json:"totalBytes"`
		BytesPerSecond int64  `json:"bytesPerSecond"`
		SecondsLeft    int64  `json:"secondsLeft"`
	} `json:"verify"`
	Seed *struct {
		Passed         bool   `json:"passed"`
		Summary        string `json:"summary"`
		Running        bool   `json:"running"`
		Phase          string `json:"phase"`
		Disk           int    `json:"disk"`
		Disks          []any  `json:"disks"`
		Percent        int    `json:"percent"`
		Bytes          int64  `json:"bytes"`
		TotalBytes     int64  `json:"totalBytes"`
		BytesPerSecond int64  `json:"bytesPerSecond"`
		SecondsLeft    int64  `json:"secondsLeft"`
	} `json:"seed"`
	HA *struct {
		State   string `json:"state"`
		Cluster string `json:"cluster"`
		Owner   string `json:"owner"`
		Status  string `json:"status"`
		At      string `json:"at"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	} `json:"ha"`
	HyperVID string     `json:"hyperVId"`
	Notes    []string   `json:"notes"`
	OldVM    *PlanOldVM `json:"oldVM"`
	Diag     *PlanDiag  `json:"diag"`
}

// PlanOldVM is what was last read of a cut-over VM's old VM (mbOldVM).
type PlanOldVM struct {
	// Source is hyperv for a VM on a Hyper-V host.
	Source     string `json:"source"`
	Name       string `json:"name"`
	PowerState string `json:"powerState"`
	Fix        string `json:"fix"`
	Checked    string `json:"checked"`
	Lines      []struct {
		Text string `json:"text"`
		Warn bool   `json:"warn"`
	} `json:"lines"`
}

// oldNow is mpOldNow: a Hyper-V VM's reading has lines only while something
// is wrong, and after a roll back the old VM is the one in use (rule 636).
func (v *PlanVMMore) oldNow() *PlanOldVM {
	if v == nil || v.OldVM == nil {
		return nil
	}
	if o := v.OldVM; o.Source != "hyperv" || len(o.Lines) > 0 && !v.isRolledBack() {
		return o
	}
	return nil
}

// PlanMore is a plan with its VMs as Jobs reads them.
type PlanMore struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Paused bool   `json:"paused"`
	// Blocked says why the plan cannot copy now.
	Blocked  string       `json:"blocked"`
	VMs      []PlanVMMore `json:"vms"`
	Summary  PlanSummary  `json:"summary"`
	Settings struct {
		FixUp          *bool  `json:"fixUp"`
		KeepSourceName bool   `json:"keepSourceName"`
		Cluster        bool   `json:"cluster"`
		Node           string `json:"node"`
		RemoteHost     string `json:"remoteHost"`
		TestSwitch     string `json:"testSwitch"`
		// TrustRoleCBT lets a SQL Server or domain controller cut over on
		// changed blocks alone.
		TrustRoleCBT bool `json:"trustRoleCBT"`
		EjectMedia   bool `json:"ejectMedia"`
	} `json:"settings"`
}

// PlansMore is GET /api/plans as Jobs reads it.
type PlansMore struct {
	Plans         []PlanMore    `json:"plans"`
	Cutovers      []CxNow       `json:"cutovers"`
	ReplicaChecks ReplicaChecks `json:"replicaChecks"`
}

// AfterCutover is the fix-ups, role checks and guest account of
// GET /api/state.
type AfterCutover struct {
	Fixups     []FixupNow     `json:"fixups"`
	RoleChecks []RoleCheckNow `json:"roleChecks"`
	GuestAuto  GuestAutoState `json:"guestAuto"`
	// SignedInAccount is GET /api/state's account this window runs as
	// (the guest account panel's "use my sign-in").
	SignedInAccount string `json:"-"`
	// Rollback is every cutover that can be rolled back; Server, Account
	// and CanPrepare say which vCenter is signed in here.
	Rollback struct {
		Running string     `json:"running"`
		Error   string     `json:"error"`
		Records []RBRecord `json:"records"`
	} `json:"rollback"`
	Server     string `json:"server"`
	Account    string `json:"account"`
	CanPrepare bool   `json:"canPrepare"`
	// ConfirmStyle is GET /api/state's ui.confirmStyle (Help > Settings);
	// Checkpoints its targetCheckpoints.
	ConfirmStyle string       `json:"-"`
	Checkpoints  []Checkpoint `json:"-"`
}

func (a *AfterCutover) fixup(name string) *FixupNow {
	if a == nil {
		return nil
	}
	for i := range a.Fixups {
		if strings.EqualFold(a.Fixups[i].VM, name) {
			return &a.Fixups[i]
		}
	}
	return nil
}

func (a *AfterCutover) roleCheck(name string) string {
	if a == nil {
		return ""
	}
	for _, r := range a.RoleChecks {
		if strings.EqualFold(r.VM, name) {
			return r.State
		}
	}
	return ""
}

// when is mpTime's test: a time that is set (Go writes the zero time).
func when(t string) bool { return t != "" && rpTime(t) != "" }

var mpDiagStep = map[string]string{"read": "Checking the new VM and its disk", "turnoff": "Turning the new VM off", "boottest": "Making the boot test VM", "watch": "Boot test: waiting for Windows", "cleanup": "Removing the boot test VM", "identity": "Giving the new VM its own hardware ID", "secureboot": "Correcting the new VM's Secure Boot", "start": "Checking that the old VM is off, then starting the new VM"}

var rcRoleWords = map[string]string{"sql": "SQL Server", "dc": "Domain controller"}

func rcRolesText(roles []string) string {
	if len(roles) == 0 {
		return "None"
	}
	var out []string
	for _, r := range roles {
		if w := rcRoleWords[r]; w != "" {
			out = append(out, w)
		} else {
			out = append(out, r)
		}
	}
	return strings.Join(out, " and ")
}

// workOf is dpWorkOf.
func workOf(short, text string, pct int, bits []string, verify bool) *Step {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if text == "" {
		text = short
	}
	st := &Step{Short: short, Text: text, Pct: pct, Busy: pct == 0, Verify: verify, Own: true, Bits: bits}
	if pct > 0 {
		st.Bits = append(append([]string{}, bits...), itoa(pct)+"%")
	}
	return st
}

func itoa(n int) string { return formatCount(n) }

var fxUpRe = regexp.MustCompile(`Windows has been running for (\d+) s`)

// fxWaitLabel is the page's fxWaitLabel.
func fxWaitLabel(lastTry string) string {
	switch {
	case strings.Contains(lastTry, "fix-up has started inside it"):
		return "The fix-up is running inside Windows"
	case fxUpRe.MatchString(lastTry):
		return "Windows is up; waiting for the fix-up to report"
	}
	return "Waiting for Windows to start"
}

// RowWork is rowWork for a plan VM.
func RowWork(v PlanVMMore, p *PlanMore, rck *PlansMore, after *AfterCutover) *Step {
	if v.Diag != nil && v.Diag.Step != "" {
		s := "Checking"
		if v.Diag.Step == "watch" {
			s = "Boot test"
		}
		t := mpDiagStep[v.Diag.Step]
		if t == "" {
			t = "Checking"
		}
		return workOf(s, t, 0, nil, false)
	}
	if rb := v.RolledBack; rb != nil && rb.Step != "" {
		s := "Checking copies"
		if rb.Step == "delete" || (rb.Step == "again" && !when(rb.Deleted) && rb.NewID != "") {
			s = "Deleting the new VM"
		}
		t := ""
		switch {
		case rb.Step == "delete":
			n := rb.NewName
			if n == "" {
				n = v.Name
			}
			t = "Deleting the new VM " + n + "…"
		case rb.Step == "again" && (when(rb.Deleted) || rb.NewID == ""):
			t = "Checking the copies: each record is rebuilt from what the copy holds, so the next sync sends only what changed…"
		case rb.Step == "again":
			t = "Deleting the new VM, then checking the copies…"
		}
		return workOf(s, t, rb.Percent, nil, false)
	}
	if lo := v.Leftover; lo != nil && lo.Step != "" {
		s := map[string]string{"check": "Checking the host", "delete": "Removing the VM", "copies": "Checking copies"}[lo.Step]
		if s == "" {
			s = "Cleaning up"
		}
		t := loStepText[lo.Step]
		if t == "" {
			t = "Cleaning up…"
		}
		pct := 0
		if lo.Step == "copies" {
			pct = lo.Percent
		}
		return workOf(s, t, pct, nil, false)
	}
	if sd := v.Seed; sd != nil && sd.Running {
		d := ""
		if sd.Disk > 0 {
			d = " (disk " + itoa(sd.Disk)
			if len(sd.Disks) > 1 {
				d += " of " + itoa(len(sd.Disks))
			}
			d += ")"
		}
		t := "Checking the restored copy" + d
		if sd.Phase == "copy" {
			t = "Reading the restored copy" + d
		}
		return workOf("Restored copy", t, sd.Percent, verifyBits(float64(sd.Bytes), float64(sd.TotalBytes), float64(sd.BytesPerSecond), float64(sd.SecondsLeft)), false)
	}
	if vf := v.Verify; vf != nil && vf.Running {
		return workOf("Verifying", "Verifying the copy", vf.Percent, verifyBits(float64(vf.Bytes), float64(vf.TotalBytes), float64(vf.BytesPerSecond), float64(vf.SecondsLeft)), true)
	}
	if rck != nil {
		if a := rck.ReplicaChecks.Active; a != nil && a.VMID == v.ID && (p == nil || a.PlanID == p.ID) && a.State == "running" {
			t := a.StepText
			if t == "" {
				t = "Checking the copy as a test VM"
			}
			return workOf("Replica check", t, 0, nil, false)
		}
	}
	if v.HA != nil && v.HA.State == "running" {
		return workOf("Adding to cluster", "Making "+v.Name+" highly available in its failover cluster", 0, nil, false)
	}
	if v.State == "done" || v.State == "cutover" {
		fx := after.fixup(v.Name)
		if fx != nil && fx.State == "running" {
			return workOf("Fixing up", "Fixing up "+v.Name+" on Hyper-V", fx.Percent, nil, false)
		}
		if fx != nil && fx.State == "waiting" {
			if fxStuck(fx, time.Now()) != "" {
				return nil
			}
			wl := fxWaitLabel(fx.LastTry)
			s := "Waiting for Windows"
			switch {
			case strings.HasPrefix(wl, "The fix-up is running"):
				s = "Fixing up"
			case strings.HasPrefix(wl, "Windows is up"):
				s = "Fix-up starting"
			}
			return workOf(s, wl, 0, nil, false)
		}
		if rc := after.roleCheck(v.Name); rc == "waiting" || rc == "running" {
			roles := "its roles"
			if len(v.Roles) > 0 {
				roles = rcRolesText(v.Roles)
			}
			return workOf("Checking roles", "Checking that "+roles+" came up", 0, nil, false)
		}
	}
	return nil
}

// cutFailed is mpCutFailed: Copy again after it only copies.
func (v *PlanVMMore) cutFailed() bool { return v.State == "failed" && cutRe.MatchString(v.Error) }

// retryWords is the button's text and tooltip that copies a failed VM again.
func (v *PlanVMMore) retryWords() (text, tip string) {
	if v.cutFailed() {
		text = "Copy again"
		if v.CutoverWhy != "" {
			// It stopped before the old server was shut down and lost
			// nothing: a sync is all it needs (rule 605).
			text = "Sync now"
		}
		return text, "Copies " + v.Name + " again now. It does not cut over: choose Cut over for that."
	}
	return "Retry", "Copies " + v.Name + " again now"
}

// cutNotStarted is cutNotStarted: a cutover that was refused before it
// touched the old server, such as a host without the memory, did not fail
// (rule 593).
func cutNotStarted(text string) bool { return cutNotStartedRe.MatchString(text) }

// Some reasons begin with it, others end with it.
var cutNotStartedRe = regexp.MustCompile(`(?i)(^the|, so (the|this|its)) cutover did not start`)

// refused is a VM whose cutover was refused after its first copy: nothing
// changed, so the copy is as good as before.
func (v *PlanVMMore) refused() bool {
	return v.State == "failed" && v.Seeded && cutNotStarted(v.Error)
}

// stopped is mpCutStopped: a cutover that stopped before the old server was
// shut down, so nothing was lost (rules 605, 611).
func (v *PlanVMMore) stopped() bool {
	return v.State == "failed" && v.CutoverWhy != "" && v.CutoverWhy == v.Error
}

// cutStoppedText names it, also in a row's stateText (asCutoverStopped).
const cutStoppedText = "Cutover stopped"

var cutRe = regexp.MustCompile(`(?i)cutover|cut over`)

// PlanRowHint is mpRowHint for a plan VM that is not done: the plan's own
// few words and their tone. A cut-over VM's words come from its
// post-cutover checklist, which the native window has not got yet, so it
// says nothing here and the row keeps its own words.
func PlanRowHint(v PlanVMMore, p *PlanMore, after *AfterCutover, now time.Time) (text, tone, title string) {
	if v.isHalfBack() {
		if after.runsNow(v.Name) {
			return "Rolling back", "warn", ""
		}
		return bothOffText, "bad", ""
	}
	if v.State == "done" && !v.isRolledBack() && after.backOpen(v.Name) {
		return "Server may be down", "bad", ""
	}
	if v.RolledBack != nil && !when(v.RolledBack.Again) {
		if c := v.RolledBack.SourceCheck; c != nil && !c.Running && len(c.Blocks) > 0 {
			return "Rolled back, old server checks failed", "bad", ""
		}
		text, tone = rbOldHint(v.RolledBack)
		return text, tone, ""
	}
	if v.Placement != nil && v.Placement.Chosen == "" && v.State == "failed" && !v.isDown() {
		return noRoomText(p != nil && p.Paused || v.Paused), "bad", ""
	}
	if v.isDown() {
		text, tone = downHint(v.Down)
		return text, tone, ""
	}
	if v.Leftover != nil && v.State != "done" {
		return "A VM is in the way", "bad", ""
	}
	if v.State == "failed" && v.Error != "" {
		held := ""
		if v.Paused || p != nil && p.Paused {
			held = ", paused"
		}
		switch {
		case cutNotStarted(v.Error):
			return "Cutover did not start" + held, "bad", v.Error
		case v.CutoverWhy != "":
			return "Cutover stopped" + held, "bad", v.Error
		case v.cutFailed():
			return "Cutover failed" + held, "bad", ""
		}
		return "Failed" + held, "bad", ""
	}
	if v.CutoverBlocked != "" {
		return "Cutover overdue", "warn", ""
	}
	if v.missed() {
		what := "Cutover missed "
		if v.CutoverWhy != "" {
			what = "Cutover stopped "
		}
		return what + FmtWhen(v.CutoverMissed, now, false), "warn", v.missedText(now)
	}
	if g := v.Gate; g != nil && !g.Test && len(g.Blocks) > 0 && !g.Running && v.State != "done" {
		return "Checks failed", "bad", ""
	}
	if v.Attention != "" && v.State != "done" {
		return "Needs attention", "warn", ""
	}
	if v.Test != nil && v.Test.Error != "" {
		if v.Test.NotStarted {
			return "Test VM did not start", "bad", ""
		}
		return "Test failed", "bad", ""
	}
	if v.Gate != nil && v.Gate.Test && v.State != "done" {
		return "Cutover waiting for a tested copy", "warn", ""
	}
	if tc := v.TestCheck; tc != nil && v.State != "done" {
		switch tc.State {
		case "failed", "skipped":
			return "Test checks failed", "bad", ""
		case "account":
			return "Test checks need an account", "warn", ""
		case "unreached":
			return "Couldn't check the test VM", "warn", ""
		}
	}
	paused := p != nil && p.Paused
	if v.State != "done" && (paused || v.Paused) {
		text = "Paused"
		if paused {
			text = "Paused with the plan"
		}
		if w := FmtWhen(v.CutoverAt, now, false); w != "" {
			// A set time does not start a paused VM (rule 572).
			return text + ", cutover won't start", "warn", "Its cutover is set for " + w + " and does not start until you press Resume."
		}
		return text, "warn", ""
	}
	if v.State == "ready" && p != nil && p.Blocked != "" {
		return "Not copying", "warn", p.Blocked
	}
	if v.Held != "" {
		return "Held", "warn", ""
	}
	if v.Waiting != "" {
		return "Waiting", "warn", ""
	}
	if v.Verify != nil && v.Verify.Running {
		return "Verifying", "", ""
	}
	if v.State == "done" {
		return "", "", ""
	}
	short, next := planTrackWords(v, p, now)
	return short, "", next
}

// noRoomText adds that nothing is copied meanwhile (rule 682).
func noRoomText(paused bool) string {
	if paused {
		return "No host has room, paused"
	}
	return "No host has room"
}

// lagOf is how many seconds ago a copy was made.
func lagOf(at string, now time.Time) float64 {
	t, err := time.Parse(time.RFC3339, rpTime(at))
	if err != nil {
		return 0
	}
	return now.Sub(t).Seconds()
}

// planTrackWords is planTrack's short words and its Next line.
func planTrackWords(v PlanVMMore, p *PlanMore, now time.Time) (short, next string) {
	// held names what is paused: nothing copies by itself (rules 678, 682).
	held := ""
	if v.Paused {
		held = "this VM"
	} else if p != nil && p.Paused {
		held = "the plan"
	}
	if v.isHalfBack() {
		return bothOffText, "Partly rolled back: both VMs are off. Next: Roll back again."
	}
	if v.RolledBack != nil && !when(v.RolledBack.Again) {
		return "Rolled back", "Rolled back: " + rbOldNow(v.RolledBack.Message) + ". Next: Migrate again when ready."
	}
	if v.isDown() {
		short, _ = downHint(v.Down)
		return short, downNext(v.Down)
	}
	if v.inTheWay() {
		return "A VM is in the way", "Nothing is copied while a VM named " + v.Name + " is on the Hyper-V host. Next: settle that below."
	}
	switch v.State {
	case "failed":
		if v.refused() {
			next = "The copy carries on by itself."
			if held != "" {
				next = "Nothing is copied while " + held + " is paused."
			}
			return "Cutover did not start", "Next: see the reason below, then cut over again. " + next
		}
		if v.Seeded && v.stopped() {
			return cutStoppedText, "Next: see the reason below, sync now, then cut over again."
		}
		if held != "" {
			return "Paused", "Next: fix the cause, then Resume. Nothing is copied while " + held + " is paused."
		}
		if v.Seeded {
			return "Retrying", "Next: it copies again by itself; fix the cause if it keeps failing."
		}
		return "Retrying", "Next: it retries by itself; fix the cause if it keeps failing."
	case "waiting":
		if w := FmtWhen(v.NextSync, now, false); w != "" {
			return "Waiting to copy", "Next: first copy " + w + "."
		}
		return "Waiting to copy", "Next: its first copy."
	case "copying":
		if v.Seeded {
			return "Syncing", "Syncing the changes."
		}
		return "First copy", "First copy running."
	case "ready":
		if p != nil && p.Blocked != "" {
			return "Not copying", "Not copying now, and it can't cut over: " + p.Blocked
		}
		if w := FmtWhen(v.CutoverAt, now, false); w != "" {
			// A set time does not start a paused VM (rule 581).
			if held != "" {
				return "Cutover waits: paused", "The cutover at " + w + " does not start while " + held + " is paused. Next: Resume."
			}
			return "Cutover " + w, "Next: cutover " + w + "."
		}
		if v.awaitsSync() {
			return awaitsSyncText, "Its copies still hold what the new VM wrote. Next: its first sync after Migrate again, then test it."
		}
		if v.Late {
			next = "Next: sync now, then "
			if !when(v.TestedAt) {
				next += "test it and "
			}
			next += "cut over."
			if held != "" {
				next = "Nothing is copied while " + held + " is paused. Next: Resume."
			}
			return "Behind", "Its newest copy is " + mpDuration(lagOf(v.LastSync, now)) + " old. " + next
		}
		if when(v.TestedAt) {
			return "Ready to cut over", "Next: cut over when you are ready."
		}
		return "Test, then cut over", "Next: test it, then cut over."
	case "testing":
		if v.testEnding() {
			return testEndingText, "Removing the test VM and its test disks. Syncs resume by themselves afterwards."
		}
		if v.testOff() {
			return "Test VM did not start", "The test VM did not start. Next: see the reason below, then End test and test again."
		}
		return "Check the test VM", "Next: check the test VM, then End test."
	case "cutting":
		return "Cutting over", "Cutting over now."
	}
	return "", ""
}

// readPlansMore reads the plans when the list has a plan VM.
func (j *Jobs) readPlansMore(ctx context.Context, st JobsState) (*PlansMore, error) {
	any := false
	for _, r := range st.Rows {
		if r.Kind == "plan" {
			any = true
			break
		}
	}
	if !any {
		return nil, nil
	}
	var out PlansMore
	if err := j.api.Get(ctx, "/api/plans", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// planVM is asMpVm: the plan VM behind a row.
func (j *Jobs) planVM(r JobRow) (*PlanMore, *PlanVMMore) {
	if r.Kind != "plan" || j.plansMore == nil {
		return nil, nil
	}
	for i := range j.plansMore.Plans {
		p := &j.plansMore.Plans[i]
		if p.ID != r.Plan {
			continue
		}
		for k := range p.VMs {
			if p.VMs[k].ID == r.VM {
				return p, &p.VMs[k]
			}
		}
	}
	return nil, nil
}

// withPlan fills a plan VM row's Work and plan words (asRowState's
// rowWork and mpRowHint) before it is drawn.
func (j *Jobs) withPlan(r JobRow) JobRow {
	p, v := j.planVM(r)
	if v == nil || v.Live != nil {
		return r
	}
	r.Work = RowWork(*v, p, j.plansMore, j.after)
	// A running role check shows its own bar, try count and words in the
	// row (rcRowProgress): the new VM's after a cutover, or the test VM's.
	rcName := ""
	if r.State == "cutover" {
		rcName = v.Name
	} else if v.Test != nil && v.Test.Name != "" && v.State != "done" {
		rcName = v.Test.Name
	}
	if rcName != "" && j.after != nil {
		for i := range j.after.RoleChecks {
			if strings.EqualFold(j.after.RoleChecks[i].VM, rcName) {
				if pg := rcProgress(&j.after.RoleChecks[i], j.Now()); pg != nil {
					title := pg.text
					if len(pg.bits) > 0 {
						title += " · " + strings.Join(pg.bits, " · ")
					}
					r.Work = &Step{Short: pg.short, Text: title, Busy: true, Own: true, Sub: pg.tries}
				}
			}
		}
	}
	r.PlanHint, r.PlanTone, r.PlanTitle = PlanRowHint(*v, p, j.after, j.Now())
	if r.State == "cutover" {
		// A cut-over VM's words are its checklist's headline (asRowHint).
		if t, tone, title, ok := j.acHint(r); ok {
			r.PlanHint, r.PlanTone, r.PlanTitle = t, tone, title
		}
	}
	return r
}

// readAfterCutover reads this computer's state when the Drive Inspector
// shows (its receiver) or a plan VM is cut over (its fix-up and role
// checks), as the page reads /api/state every second.
func (j *Jobs) readAfterCutover(ctx context.Context, st JobsState) (*ReceiverNow, *AfterCutover, error) {
	need := j.insp != nil
	for _, r := range st.Rows {
		// A test VM's SQL Server checks are role checks too (mpTestCheckBox).
		if r.Kind == "plan" && (r.State == "cutover" || r.State == "done" || r.State == "testing") {
			need = true
			break
		}
	}
	if !need {
		return nil, nil, nil
	}
	var out struct {
		VMware struct {
			Receiver *ReceiverNow `json:"receiver"`
			AfterCutover
		} `json:"vmware"`
		UI struct {
			ConfirmStyle string `json:"confirmStyle"`
		} `json:"ui"`
		Checkpoints     []Checkpoint `json:"targetCheckpoints"`
		SignedInAccount string       `json:"signedInAccount"`
	}
	if err := j.api.Get(ctx, "/api/state", &out); err != nil {
		return nil, nil, err
	}
	out.VMware.AfterCutover.ConfirmStyle = out.UI.ConfirmStyle
	out.VMware.AfterCutover.Checkpoints = out.Checkpoints
	out.VMware.AfterCutover.SignedInAccount = out.SignedInAccount
	a := out.VMware.AfterCutover
	return out.VMware.Receiver, &a, nil
}
