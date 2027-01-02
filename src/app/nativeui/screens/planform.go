package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The plan form is #mpNew: Change settings fills it from a plan and posts
// {action:"update", id, settings}; New plan posts {action:"create", name,
// settings, vmIds, waves, methods}. The settings are built from the form as
// mpSettingsFromForm builds them, so the server sees what the page sends.

// PlanThrottle is vmThrottleSchedule.
type PlanThrottle struct {
	BusinessMbps  int `json:"businessMbps"`
	LimitMbps     int `json:"limitMbps"`
	BusinessStart int `json:"businessStart"`
	BusinessEnd   int `json:"businessEnd"`
}

// PlanWaveLimit is mbWaveLimit.
type PlanWaveLimit struct {
	Wave        int          `json:"wave"`
	Concurrency int          `json:"concurrency"`
	Throttle    PlanThrottle `json:"throttle"`
}

// PointPolicy is vmPointPolicy (Help > Settings' recovery points).
type PointPolicy struct {
	Keep                int  `json:"keep"`
	MaxHours            int  `json:"maxHours"`
	MinFreePercent      int  `json:"minFreePercent"`
	MinFreeGB           int  `json:"minFreeGB"`
	MaxPercent          int  `json:"maxPercent"`
	NoCheckpoint        bool `json:"noCheckpoint"`
	CheckpointHours     int  `json:"checkpointHours"`
	CheckpointWarnHours int  `json:"checkpointWarnHours"`
}

// PointDefaults is ptDefaults.
var PointDefaults = PointPolicy{Keep: 8, MaxHours: 48, MinFreePercent: 15, MinFreeGB: 20, MaxPercent: 100, CheckpointHours: 72, CheckpointWarnHours: 24}

// PlanFormSettings is the part of mbSettings the form reads.
type PlanFormSettings struct {
	StartAt          string          `json:"startAt"`
	SyncMinutes      int             `json:"syncMinutes"`
	Concurrency      int             `json:"concurrency"`
	Throttle         PlanThrottle    `json:"throttle"`
	Waves            []PlanWaveLimit `json:"waves"`
	CopyRoot         string          `json:"copyRoot"`
	VMFolder         string          `json:"vmFolder"`
	KeepMAC          bool            `json:"keepMac"`
	StartVMs         bool            `json:"startVms"`
	Cluster          bool            `json:"cluster"`
	Quiesce          bool            `json:"quiesce"`
	TestSwitch       string          `json:"testSwitch"`
	DisconnectSource bool            `json:"disconnectSource"`
	KeepSourceName   bool            `json:"keepSourceName"`
	RenameAfterHours int             `json:"renameAfterHours"`
	NewIdentity      bool            `json:"newIdentity"`
	KeepIdentity     bool            `json:"keepIdentity"`
	KeepTimeSync     bool            `json:"keepTimeSync"`
	TrustRoleCBT     bool            `json:"trustRoleCBT"`
	SkipRoleGate     bool            `json:"skipRoleGate"`
	FixUp            bool            `json:"fixUp"`
	FixUpOffline     bool            `json:"fixUpOffline"`
	EjectMedia       bool            `json:"ejectMedia"`
	RemoteHost       string          `json:"remoteHost"`
	Node             string          `json:"node"`
	Points           *PointPolicy    `json:"points"`
}

// PlanFormPlan is one plan of GET /api/plans as the form reads it.
type PlanFormPlan struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Server   string           `json:"server"`
	Networks []NetMap         `json:"networks"`
	Settings PlanFormSettings `json:"settings"`
	VMs      []struct {
		ID         string        `json:"id"`
		Name       string        `json:"name"`
		State      string        `json:"state"`
		RolledBack *PlanRollback `json:"rolledBack"`
	} `json:"vms"`
}

// PlanFormState is GET /api/plans?switches=1 for the form.
type PlanFormState struct {
	HyperVHere *bool          `json:"hyperVHere"`
	Plans      []PlanFormPlan `json:"plans"`
	// Shared says which plan settings a live server job follows, and
	// LiveJobs names each plan's live server jobs (rule 371).
	Shared   []PlanSharedSetting `json:"shared"`
	LiveJobs map[string][]string `json:"liveJobs"`
	Waves    map[string]int      `json:"waves"`
	Switches []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"switches"`
	Inventory struct {
		Open       bool   `json:"open"`
		Server     string `json:"server"`
		ServerType string `json:"serverType"`
	} `json:"inventory"`
}

// PlanFormGlobals is the part of GET /api/state the form reads.
type PlanFormGlobals struct {
	Production struct {
		Settings *struct {
			Bandwidth PlanThrottle `json:"bandwidth"`
		} `json:"settings"`
	} `json:"production"`
	RecoveryPoints  *PointPolicy `json:"recoveryPoints"`
	SignedInAccount string       `json:"signedInAccount"`
	VMware          struct {
		GuestAuto GuestAutoState `json:"guestAuto"`
		HvRemote  *NwHvRemote    `json:"hvRemote"`
	} `json:"vmware"`
}

// SyncOptions is #mpSync.
var SyncOptions = []ui.Option{{Value: "5", Text: "5 minutes (near real time)"}, {Value: "10", Text: "10 minutes"}, {Value: "15", Text: "15 minutes"}, {Value: "30", Text: "30 minutes"}, {Value: "60", Text: "hour"}, {Value: "120", Text: "2 hours"}, {Value: "240", Text: "4 hours"}, {Value: "720", Text: "12 hours"}, {Value: "1440", Text: "day"}}

// PointOptions is #mpPoints.
var PointOptions = []ui.Option{{Value: "", Text: "This computer's setting (Help > Settings)"}, {Value: "0", Text: "None, only the newest copy"}, {Value: "4", Text: "4"}, {Value: "8", Text: "8"}, {Value: "12", Text: "12"}, {Value: "24", Text: "24"}, {Value: "48", Text: "48"}, {Value: "96", Text: "96"}}

// RenameOptions is #mpRenameAfter.
var RenameOptions = []ui.Option{{Value: "0", Text: "Once it checks out (no wait)"}, {Value: "24", Text: "1 day after the cutover"}, {Value: "48", Text: "2 days after the cutover"}, {Value: "72", Text: "3 days after the cutover"}, {Value: "168", Text: "1 week after the cutover"}}

// HourText is hourText: a whole hour in the clock that Settings asks for
// (rule 544). 24 is the end of the day.
func HourText(h int) string {
	switch {
	case Clock24():
		return fmt.Sprintf("%02d:00", h)
	case h == 0:
		return "12:00 AM"
	case h == 24:
		return "Midnight"
	case h == 12:
		return "12:00 PM"
	case h > 12:
		return fmt.Sprintf("%d:00 PM", h-12)
	}
	return fmt.Sprintf("%d:00 AM", h)
}

// hourSelect is a list of whole hours up to last. Every list of hours is one
// of these, so a change of the clock in Settings shows in it at once.
func hourSelect(last, value int) *ui.Select {
	opts := make([]ui.Option, 0, last+1)
	for h := 0; h <= last; h++ {
		opts = append(opts, ui.Option{Value: strconv.Itoa(h), Text: HourText(h)})
	}
	s := pageSelect(opts, strconv.Itoa(value))
	s.TextOf = hourName
	return s
}

func hourName(v string) string {
	h, _ := strconv.Atoi(v)
	return HourText(h)
}

// PlanThrottleText is pgDescribe.
func PlanThrottleText(t *PlanThrottle) string {
	d := func(m int) string {
		if m > 0 {
			return fmt.Sprintf("%d Mbps", m)
		}
		return "no limit"
	}
	if t == nil {
		return "no limit"
	}
	if t.BusinessStart == t.BusinessEnd {
		return d(t.LimitMbps)
	}
	return d(t.BusinessMbps) + " from " + HourText(t.BusinessStart) + " to " + HourText(t.BusinessEnd) + " on business days, " + d(t.LimitMbps) + " otherwise"
}

// RenameWindowText is mpRenameWindowText.
func RenameWindowText(h int) string {
	if h%24 == 0 {
		return plural(h/24, "day")
	}
	return plural(h, "hour")
}

// renameOptions is mpSetRenameAfter: the choices with h among them, and h.
func renameOptions(opts []ui.Option, h int) ([]ui.Option, string) {
	v := strconv.Itoa(h)
	for _, o := range opts {
		if o.Value == v {
			return opts, v
		}
	}
	return append(append([]ui.Option(nil), opts...), ui.Option{Value: v, Text: RenameWindowText(h) + " after the cutover"}), v
}

// localInput is mpLocalInput: a saved time as the form's local text.
func localInput(t string, loc *time.Location) string {
	if t == "" {
		return ""
	}
	tm, err := time.Parse(time.RFC3339, t)
	if err != nil || tm.IsZero() || tm.Year() < 2000 {
		return ""
	}
	return whenOf(tm.In(loc), false)
}

// planWaveRow is one .mp-wave-row.
type planWaveRow struct {
	box  *ui.Box
	wave *ui.TextField
	conc *ui.Select
	biz  *ui.TextField
	off  *ui.TextField
}

// PlanForm is the form.
type PlanForm struct {
	ui.Node
	s       *PlanSettings
	edit    *PlanFormPlan // nil: a new plan
	globals PlanFormGlobals
	state   PlanFormState
	loc     *time.Location

	Title      *ui.Label
	name       *ui.TextField
	startMode  *ui.Select
	startAt    *ui.TextField
	startAtBox ui.Widget
	sync       *ui.Select
	conc       *ui.Select
	points     *ui.Select
	biz, off   *ui.TextField
	bizStart   *ui.Select
	bizEnd     *ui.Select
	globalNote *ui.Label
	sharedNote *ui.Box
	sharedFold *foldHere
	sharedWhy  map[string]string
	waveRows   *ui.Box
	waves      []*planWaveRow
	copyRoot   *ui.TextField
	vmFolder   *ui.TextField
	testSwitch *ui.Select
	// nets are the plan's networks, netsWere what they were when it opened.
	nets     []*planNetRow
	netsWere []NetMap

	keepMac, keepIdentity, roleFullRead, roleGate, timeSyncOff *ui.Checkbox
	startVMs, cluster, quiesce, eject, disconnect, markSource  *ui.Checkbox
	fixUp, fixUpOffline                                        *ui.Checkbox
	renameAfter                                                *ui.Select
	ga                                                         *GuestAutoPanel
	pick                                                       *PlanVMPicker
	profile                                                    *ProfileBar

	Create *ui.Button
	cancel *ui.Button
	status *ui.Label
	busy   bool
}

// whenInput is an input type=datetime-local in this computer's time (or
// loc): typed like 2026-12-22 6:00 PM, or picked from its calendar.
func whenInput(w float64) *ui.TextField { return asWhen(formInput("", w)) }

// whenEmpty is what an empty date and time box shows.
const whenEmpty = "mm/dd/yyyy, --:-- --"

func asWhen(f *ui.TextField) *ui.TextField {
	// An empty date and time box shows its parts, as the page's does. An
	// example here reads like a chosen date in the past.
	f.Placeholder = whenEmpty
	return f.AsWhen(ui.WhenInput{
		Parse:   func(s string) (time.Time, bool) { return parseLocal(s, time.Local) },
		Format:  func(t time.Time) string { return whenOf(t, false) },
		Now:     time.Now,
		Hours24: Clock24,
	})
}

func formInput(placeholder string, w float64) *ui.TextField {
	f := ui.NewTextField(placeholder, nil)
	f.Search, f.Height = false, 28
	if w > 0 {
		f.FixedW = w
	}
	return f
}

// NewPlanForm builds the form for edit (nil for a new plan) from the
// plans and this computer's settings, as mpFillForm fills it.
func NewPlanForm(s *PlanSettings, edit *PlanFormPlan, state PlanFormState, g PlanFormGlobals, loc *time.Location) *PlanForm {
	f := &PlanForm{s: s, edit: edit, state: state, globals: g, loc: loc, sharedWhy: map[string]string{}}
	f.markShared()
	if f.loc == nil {
		f.loc = time.Local
	}
	var st PlanFormSettings
	isNew := edit == nil
	if !isNew {
		st = edit.Settings
	}
	title := "New migration plan"
	if !isNew {
		title = "Change the settings of " + edit.Name
	}
	f.Title = bodyText(title, 13, ui.WeightBold, "#1b2942")
	help := bodyText("The VMs come from the inventory read in Discovery. Waves come from Plan and runbook; the network map there names the Hyper-V switch for each network, and the plan keeps those networks from then on.", 12, ui.WeightNormal, "#52647c")
	f.name = formInput("Wave 1 - application servers", 0)
	if !isNew {
		f.name.SetValue(edit.Name)
		f.name.Disabled = true
	}
	// Copying.
	f.startMode = pageSelect([]ui.Option{{Value: "now", Text: "Now"}, {Value: "at", Text: "At a time I choose"}}, "now")
	f.startAt = whenInput(0)
	if at := localInput(st.StartAt, f.loc); at != "" {
		f.startMode.Value = "at"
		f.startAt.SetValue(at)
	}
	f.startAtBox = planField("Start at (this computer's time)", f.startAt)
	syncV := st.SyncMinutes
	if syncV == 0 {
		syncV = 60
	}
	f.sync = pageSelect(SyncOptions, strconv.Itoa(syncV))
	concV := st.Concurrency
	if concV == 0 {
		concV = 2
	}
	f.conc = pageSelect([]ui.Option{{Value: "1", Text: "1"}, {Value: "2", Text: "2"}, {Value: "3", Text: "3"}, {Value: "4", Text: "4"}}, strconv.Itoa(concV))
	pts := append([]ui.Option(nil), PointOptions...)
	ptv := ""
	if st.Points != nil {
		ptv = strconv.Itoa(st.Points.Keep)
		found := false
		for _, o := range pts {
			found = found || o.Value == ptv
		}
		if !found {
			pts = append(pts, ui.Option{Value: ptv, Text: ptv})
		}
	}
	f.points = pageSelect(pts, ptv)
	f.biz = formInput("", 0)
	f.biz.SetValue(strconv.Itoa(st.Throttle.BusinessMbps))
	f.off = formInput("", 0)
	f.off.SetValue(strconv.Itoa(st.Throttle.LimitMbps))
	bs, be := st.Throttle.BusinessStart, st.Throttle.BusinessEnd
	if isNew {
		bs, be = 8, 18
	}
	f.bizStart = hourSelect(24, bs)
	f.bizEnd = hourSelect(24, be)
	f.bizStart.Label, f.bizEnd.Label = "Business hours start", "Business hours end"
	hours := newEqualCols(2, 8)
	hours.Children = []ui.Widget{f.bizStart, f.bizEnd}
	f.globalNote = bodyText(f.globalText(), 11, ui.WeightNormal, "#596b80")
	// .mp-three: the start time takes a column only while it shows, as
	// the page's grid closes up around the hidden field.
	modeF, syncF, concF := f.sharedField("startAt", "Start the first copies", f.startMode), f.sharedField("syncMinutes", "Sync each VM every", f.sync), f.sharedField("concurrency", "VMs copied at once", f.conc)
	copy3 := planGrid(3, 8)
	copy3b := planGrid(3, 8, f.sharedField("recoveryPoints", "Earlier recovery points to keep", f.points))
	arrange := func() {
		copy3.Children = []ui.Widget{modeF, syncF, concF}
		if f.startMode.Value == "at" {
			copy3.Children = []ui.Widget{modeF, f.startAtBox, syncF, concF}
		}
	}
	arrange()
	f.startMode.OnChange = func(string) {
		arrange()
		f.s.relayout()
	}
	bw3 := planGrid(3, 8, f.sharedField("throttle", "Limit during business hours (Mbps, 0 for none)", f.biz), planField("Limit at other times (Mbps, 0 for none)", f.off), planField("Business hours, Monday to Friday", hours))
	// Limit one wave further: shown, not folded (rule 330's no folds).
	f.waveRows = ui.VBox(8)
	for _, w := range st.Waves {
		f.addWave(w)
	}
	addWave := ui.SecondaryButton("Add a wave limit", "", func() {
		used := map[int]bool{}
		for _, w := range f.waveLimits() {
			used[w.Wave] = true
		}
		n := 1
		for used[n] {
			n++
		}
		f.addWave(PlanWaveLimit{Wave: n})
		f.s.relayout()
	})
	heading := func(t string) ui.Widget { return bodyText(t, 14, ui.WeightBold, "#1b2942") }
	waveHelp := bodyText("A wave can copy fewer VMs at once and use less bandwidth than the plan, for example a wave of busy database servers during the working day. Its bandwidth uses the plan's business hours.", 11, ui.WeightNormal, "#596b80")
	// The new VMs.
	note := ui.Text("", 11.5, ui.WeightNormal, ui.ToneBad)
	note.Wrap, note.Hidden = true, true
	f.copyRoot = formInput("C:\\ClusterStorage\\Volume1\\Migrations", 0)
	f.copyRoot.SetValue(st.CopyRoot)
	f.copyRoot.Grow = 1
	if !isNew {
		for _, v := range edit.VMs {
			if v.State != "waiting" {
				f.copyRoot.Disabled = true
			}
		}
	}
	copyBrowse := PathBrowse(s.api, s.Post, f.copyRoot, note, PathPick{Title: "Choose the folder on this Hyper-V host for the copied disks. Each VM gets its own folder inside it, and runs from it after the cutover."})
	copyBrowse.Disabled = f.copyRoot.Disabled
	f.vmFolder = formInput("", 0)
	f.vmFolder.SetValue(st.VMFolder)
	f.vmFolder.Grow = 1
	vmBrowse := PathBrowse(s.api, s.Post, f.vmFolder, note, PathPick{Title: "Choose the folder on this Hyper-V host for the new VMs' configuration files."})
	folders := planGrid(2, 0,
		f.sharedField("copyRoot", "Folder for the copied disks (blank for the host's default)", ui.HBox(4, f.copyRoot, copyBrowse)),
		f.sharedField("vmFolder", "Folder for the VMs (blank for the host's default)", ui.HBox(4, f.vmFolder, vmBrowse)))
	sw := []ui.Option{{Value: "", Text: "Disconnected (recommended)"}}
	for _, x := range state.Switches {
		sw = append(sw, ui.Option{Value: x.Name, Text: x.Name + " (" + x.Type + ")"})
	}
	swv := st.TestSwitch
	found := false
	for _, o := range sw {
		found = found || o.Value == swv
	}
	if !found {
		swv = ""
	}
	f.testSwitch = pageSelect(sw, swv)
	check := func(text string, on bool) *ui.Checkbox {
		c := ui.NewCheckbox(text, on, nil)
		c.Side, c.Gap, c.Height, c.Wrap = 13, 8, 17, true
		c.FontSize, c.FzMin, c.Weight, c.ColorFn = 12.5, 10.5, ui.WeightNormal, mvColor("#52647c")
		return c
	}
	f.keepMac = check("Keep each adapter's MAC address", isNew || st.KeepMAC)
	f.keepIdentity = check("Keep the old VM's BIOS UUID and serial number, so RMM, monitoring and remote access agents may see the same machine (off by default: Hyper-V's own values always start safely, and an RMM that still lists the new VM twice just needs the old record removed; test VMs get new ones; only for VMs whose whole identity fits Hyper-V)", st.KeepIdentity && !st.NewIdentity)
	f.roleFullRead = check("Read SQL Server and domain controller VMs in full at their cutover instead of trusting changed block tracking (only the pieces that differ are written; the read takes longer while the old VM is shut down)", !st.TrustRoleCBT)
	f.roleGate = check("Check SQL Server and domain controllers on the old server before their cutover", !st.SkipRoleGate)
	f.roleGate.Tooltip = "Read only. Databases online, a recent full backup, healthy replication and SYSVOL; a failing check stops the cutover before anything changes."
	f.timeSyncOff = check("For domain controllers, turn off Hyper-V's time synchronization on the new VM, so they keep their time from the domain and not from the host (other VMs keep it on)", !st.KeepTimeSync)
	f.startVMs = check("Start each new VM after its cutover", isNew || st.StartVMs)
	f.cluster = check("Make the new VMs highly available (the copied disks folder and the VM configuration folder must both be on a Cluster Shared Volume)", st.Cluster)
	f.quiesce = check("Application-consistent copies (VMware Tools quiesces the guest)", st.Quiesce)
	f.eject = check("Eject CD/DVD and floppy images before copying (drives set to a client device, ISO path recorded first), so a missing ISO cannot stop vSphere's export", isNew || st.EjectMedia)
	f.disconnect = check("After cutover, set the old VMware VM's adapters to not connect (recorded first)", isNew || st.DisconnectSource)
	f.markSource = check("After cutover, rename the old VMware VM \"MIGRATED - DO NOT POWER ON - name\" and add a note saying where it moved (Roll back renames it back)", !st.KeepSourceName)
	f.renameAfter = pageSelect(renameOptions(RenameOptions, st.RenameAfterHours))
	f.renameAfter.Disabled = st.KeepSourceName
	f.renameAfter.Tooltip = "Rollback window. Until it ends the old VM keeps its own name, so it stays the obvious way back; its adapters are still disconnected as chosen. SQL Server and domain controllers also wait for their role checks."
	f.markSource.OnChange = func(on bool) { f.renameAfter.Disabled = !on }
	f.fixUp = check("Fix each new VM up once Windows starts: IP settings, gateway and DNS recorded from vCenter or the Hyper-V host, VMware Tools, hidden adapters, disks and activation (needs Start)", isNew || st.FixUp)
	f.fixUpOffline = check("When no guest administrator account is held, fix it up from the Hyper-V host instead", isNew || st.FixUpOffline)
	f.fixUpOffline.Tooltip = "The new VM is shut down through Windows once, a one-time startup fix-up is written onto its disk, and it starts again. No account is created or changed."
	f.fixUpOffline.Disabled = !f.fixUp.Checked
	f.fixUp.OnChange = func(on bool) { f.fixUpOffline.Disabled = !on }
	// .mp-checks: two columns filled row by row, one in a narrow window.
	checks := newDxGrid(0, 0, 0)
	checks.Cols = narrowOne(2)
	checks.Gaps = func(sp float64) (float64, float64) { return 14 * sp, 4 * sp }
	tick := func(key string, c *ui.Checkbox) {
		b := ui.VBox(0, f.sharedCheck(key, c))
		b.Style.Padding = ui.Insets{Left: 4}
		checks.Children = append(checks.Children, b)
	}
	for _, c := range []struct {
		key string
		box *ui.Checkbox
	}{{"keepMac", f.keepMac}, {"keepIdentity", f.keepIdentity}, {"trustRoleCBT", f.roleFullRead}, {"skipRoleGate", f.roleGate}, {"keepTimeSync", f.timeSyncOff},
		{"startVms", f.startVMs}, {"cluster", f.cluster}, {"quiesce", f.quiesce}, {"ejectMedia", f.eject}, {"disconnectSource", f.disconnect}, {"markSource", f.markSource}} {
		tick(c.key, c.box)
	}
	f.renameAfter.Shrink = true
	checks.Children = append(checks.Children, newMarginCol(fixedPx(8), planField("Rename the old VM", ui.HBox(0, f.renameAfter, ui.Spacer()))))
	tick("fixUp", f.fixUp)
	tick("fixUpOffline", f.fixUpOffline)
	f.ga = NewGuestAutoPanel(s.api, s.Post, g.VMware.GuestAuto, g.SignedInAccount).StackPage()
	f.ga.Changed = s.relayout
	// Actions.
	createText := "Create plan"
	if !isNew {
		createText = "Save settings"
	}
	f.Create = ui.PrimaryButton(createText, f.submit)
	f.cancel = ui.SecondaryButton("Cancel", "", func() { s.closeForm() })
	f.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	f.status.Wrap = true
	actions := ui.HBox(8, f.Create, f.cancel)
	actions.Align = ui.AlignCenter
	// Each block brings the space over it that the page's margins give.
	kids := []any{f.Title, 8, help, fixedPx(8), planField("Plan name", f.name)}
	if isNew {
		s.profiles.bars = nil
		f.profile = NewProfileBar(s.api, s.Post, func() *ui.Ctx { return s.ctx }, &s.profiles, s.profileKeep("mpProfile"), f.profileNow, f.useProfile, s.relayout)
		kids = append(kids, fixedPx(8), f.profile)
		f.pick = newPlanVMPicker(f)
		kids = append(kids, fixedPx(8), f.pick)
	}
	over := fixedPx(8)
	kids = append(kids, over, f.sharedNote,
		4, heading("Copying"), over, copy3, over, copy3b, over, bw3, 7, f.globalNote,
		4, heading("Limit one wave further (optional)"), 7, waveHelp, 6, f.waveRows, 6, ui.HBox(0, addWave, ui.Spacer()),
		4, heading("The new VMs"), over, folders, over, note)
	if !isNew {
		if t := f.networksPart(edit.networks(s.inv)); t != nil {
			kids = append(kids, 4, heading("Networks"), 7, bodyText("Where the new VMs of this plan connect. A VM already cut over is not changed.", 11, ui.WeightNormal, "#596b80"), 6, t)
		}
	}
	kids = append(kids, over, f.sharedField("testSwitch", "Network for test VMs", f.testSwitch),
		6, checks, 6, f.ga, over, actions, 8, f.status)
	f.Children = []ui.Widget{migrateCard(ui.VBox(0, newMarginCol(kids...)))}
	return f
}

// globalText is #mpGlobalNote.
func (f *PlanForm) globalText() string {
	ps := f.globals.Production.Settings
	if ps != nil && (ps.Bandwidth.LimitMbps > 0 || ps.Bandwidth.BusinessMbps > 0) {
		return "This computer's own limit also applies to every plan (Help > Settings): " + PlanThrottleText(&ps.Bandwidth) + ". Copies use the lower of the two."
	}
	return "This computer has no bandwidth limit of its own (Help > Settings); only the plan's limit applies."
}

// addWave is mpWaveRow.
func (f *PlanForm) addWave(w PlanWaveLimit) {
	r := &planWaveRow{}
	wv := w.Wave
	if wv == 0 {
		wv = 1
	}
	r.wave = formInput("", 0)
	r.wave.SetValue(strconv.Itoa(wv))
	r.wave.Label = "Wave"
	r.conc = pageSelect([]ui.Option{{Value: "0", Text: "The plan's number"}, {Value: "1", Text: "1"}, {Value: "2", Text: "2"}, {Value: "3", Text: "3"}, {Value: "4", Text: "4"}}, strconv.Itoa(w.Concurrency))
	r.conc.Label = "VMs copied at once in this wave"
	r.biz = formInput("", 0)
	r.biz.SetValue(strconv.Itoa(w.Throttle.BusinessMbps))
	r.biz.Label = "Wave limit during business hours in Mbps"
	r.off = formInput("", 0)
	r.off.SetValue(strconv.Itoa(w.Throttle.LimitMbps))
	r.off.Label = "Wave limit at other times in Mbps"
	rm := ui.SecondaryButton("Remove", "", nil)
	cols := newEqualCols(4, 12)
	cols.Reserve = 78
	cols.Children = []ui.Widget{planField("Wave", r.wave), planField("VMs at once", r.conc), planField("Business hours (Mbps, 0 none)", r.biz), planField("Other times (Mbps, 0 none)", r.off), ui.VBox(0, ui.Spacer(), rm)}
	r.box = ui.HBox(0, grow(cols))
	rm.OnClick = func() {
		for i, x := range f.waves {
			if x == r {
				f.waves = append(f.waves[:i], f.waves[i+1:]...)
				break
			}
		}
		f.waveRows.Children = nil
		for _, x := range f.waves {
			f.waveRows.Children = append(f.waveRows.Children, x.box)
		}
		f.s.relayout()
	}
	f.waves = append(f.waves, r)
	f.waveRows.Children = append(f.waveRows.Children, r.box)
}

func atoiOr(s string, bad *bool) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		*bad = true
	}
	return n
}

// waveLimits is mpWaveLimitsFromForm.
func (f *PlanForm) waveLimits() []PlanWaveLimit {
	out := []PlanWaveLimit{}
	bs, _ := strconv.Atoi(f.bizStart.Value)
	be, _ := strconv.Atoi(f.bizEnd.Value)
	for _, r := range f.waves {
		bad := false
		c, _ := strconv.Atoi(r.conc.Value)
		out = append(out, PlanWaveLimit{Wave: atoiOr(r.wave.Value, &bad), Concurrency: c,
			Throttle: PlanThrottle{BusinessMbps: atoiOr(r.biz.Value, &bad), LimitMbps: atoiOr(r.off.Value, &bad), BusinessStart: bs, BusinessEnd: be}})
	}
	return out
}

// Settings is mpSettingsFromForm; bad is true when a bandwidth limit is
// not a number, and noTime when a start time is chosen but not read.
func (f *PlanForm) Settings() (s map[string]any, bad, noTime bool) {
	num := func(sel *ui.Select) int { n, _ := strconv.Atoi(sel.Value); return n }
	biz := atoiOr(f.biz.Value, &bad)
	off := atoiOr(f.off.Value, &bad)
	rename := 0
	if f.markSource.Checked {
		rename = num(f.renameAfter)
	}
	s = map[string]any{
		"syncMinutes": num(f.sync), "concurrency": num(f.conc),
		"copyRoot": strings.TrimSpace(f.copyRoot.Value), "vmFolder": strings.TrimSpace(f.vmFolder.Value), "testSwitch": f.testSwitch.Value,
		"keepMac": f.keepMac.Checked, "newIdentity": !f.keepIdentity.Checked, "keepIdentity": f.keepIdentity.Checked,
		"keepTimeSync": !f.timeSyncOff.Checked, "trustRoleCBT": !f.roleFullRead.Checked, "skipRoleGate": !f.roleGate.Checked,
		"startVms": f.startVMs.Checked, "cluster": f.cluster.Checked, "quiesce": f.quiesce.Checked, "disconnectSource": f.disconnect.Checked,
		"keepSourceName": !f.markSource.Checked, "renameAfterHours": rename, "ejectMedia": f.eject.Checked, "fixUp": f.fixUp.Checked, "fixUpOffline": f.fixUpOffline.Checked,
		"throttle": map[string]any{"businessMbps": biz, "limitMbps": off, "businessStart": num(f.bizStart), "businessEnd": num(f.bizEnd)},
		"waves":    f.waveLimits(),
	}
	if f.points.Value != "" {
		gp := PointDefaults
		if f.globals.RecoveryPoints != nil {
			gp = *f.globals.RecoveryPoints
		}
		ch := gp.CheckpointHours
		if ch == 0 {
			ch = 72
		}
		cw := gp.CheckpointWarnHours
		if cw == 0 {
			cw = 24
		}
		s["points"] = map[string]any{"keep": num(f.points), "maxHours": gp.MaxHours, "minFreePercent": gp.MinFreePercent, "minFreeGB": gp.MinFreeGB, "maxPercent": gp.MaxPercent, "noCheckpoint": gp.NoCheckpoint, "checkpointHours": ch, "checkpointWarnHours": cw}
	}
	if f.startMode.Value == "at" {
		if t, ok := parseLocal(f.startAt.Value, f.loc); ok {
			s["startAt"] = t.UTC().Format(time.RFC3339)
		} else {
			noTime = true
		}
	}
	// A plan run against another Hyper-V host keeps its host and node.
	if f.edit != nil && f.edit.Settings.RemoteHost != "" {
		s["remoteHost"], s["node"] = f.edit.Settings.RemoteHost, f.edit.Settings.Node
	}
	return s, bad, noTime
}

func (f *PlanForm) say(text string, bad bool) {
	f.status.Text, f.status.Tone = text, ui.ToneMuted
	if bad {
		f.status.Tone = ui.ToneBad
	}
	f.s.relayout()
}

// submit is #mpCreate's click.
func (f *PlanForm) submit() {
	if f.busy {
		return
	}
	s, bad, noTime := f.Settings()
	if noTime {
		f.say("Choose when the first copies start.", true)
		return
	}
	if bad {
		f.say("Type the bandwidth limits as numbers of Mbps (0 for none).", true)
		return
	}
	var body map[string]any
	if f.edit != nil {
		body = map[string]any{"action": "update", "id": f.edit.ID, "settings": s}
		if nets := f.netsChanged(); nets != nil {
			body["networks"] = nets
		}
	} else {
		name := strings.TrimSpace(f.name.Value)
		ids := f.pick.Chosen()
		if name == "" {
			f.say("Name the plan.", true)
			return
		}
		if len(ids) == 0 {
			f.say("Choose the VMs for the plan.", true)
			return
		}
		lw, lm := f.pick.ListWavesAndMethods(ids)
		body = map[string]any{"action": "create", "name": name, "settings": s, "vmIds": ids, "waves": lw, "methods": lm}
	}
	f.busy = true
	f.Create.Disabled = true
	f.say("Sending…", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		out := map[string]any{}
		err := f.s.api.Post(ctx, "/api/plans", body, &out)
		f.s.post(func() {
			f.busy = false
			f.Create.Disabled = false
			if err != nil {
				f.say(err.Error(), true)
				return
			}
			if id, _ := out["id"].(string); id != "" {
				f.s.selected = id
			}
			f.s.closeForm()
			f.s.status.Text = ""
			f.s.Load()
		})
	}()
}

func (f *PlanForm) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.MeasureOf(x, f.Children[0], avail)
}
func (f *PlanForm) Layout(x *ui.Ctx, r ui.Rect) {
	f.Bounds = r
	f.Children[0].Layout(x, r)
}
func (f *PlanForm) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &f.Node) }
func (f *PlanForm) Event(*ui.Ctx, *ui.Event) bool { return false }

// startNew is #mpNewButton and vmBulkToPlans: a new plan, with these VMs
// ticked and this name. The form creates VMs on this computer only, so on a
// computer that is no Hyper-V host New migration opens instead, where the
// host is chosen (mpNotHere, rule 614).
func (s *PlanSettings) startNew(ids []string, name string) {
	if st := s.state; st != nil && st.HyperVHere != nil && !*st.HyperVHere && s.StartElsewhere != nil {
		s.goElsewhere(ids)
		return
	}
	s.openForm(false)
	s.newIDs, s.newName = ids, name
}

func (s *PlanSettings) goElsewhere(ids []string) {
	s.formSeq++
	if s.Close != nil {
		s.Close()
	}
	s.StartElsewhere(ids)
}

// openForm is #mpEdit (edit) and #mpNewButton: it reads the plans with
// the host's switches and this computer's settings, then shows the form
// in place of the plan's detail.
func (s *PlanSettings) openForm(edit bool) {
	var id string
	if edit {
		p := s.plan()
		if p == nil {
			return
		}
		id = p.ID
	}
	s.formSeq++
	s.newIDs, s.newName = nil, ""
	seq := s.formSeq
	down := 0.0
	if edit {
		down = s.bodyScroll.Offset
	}
	s.form = nil
	s.formBox.Hidden = true
	s.formWait.Text, s.formWait.Tone, s.formWait.Hidden = "Loading the plan's settings…", ui.ToneMuted, false
	if !edit {
		s.formWait.Text = "Loading the inventory and this computer's settings…"
	}
	s.apply()
	s.relayout()
	have := s.inv
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var st PlanFormState
		err := s.api.Get(ctx, "/api/plans?switches=1", &st)
		var g PlanFormGlobals
		if err == nil {
			err = s.api.Get(ctx, "/api/state", &g)
		}
		inv := have
		if edit && inv == nil && err == nil {
			inv, _ = readInventory(ctx, s.api)
		}
		s.post(func() {
			if s.inv != nil {
				inv = s.inv
			}
			if seq != s.formSeq || s.formWait.Hidden {
				return
			}
			if err != nil {
				s.formWait.Text, s.formWait.Tone = "The plan's settings could not be read: "+err.Error(), ui.ToneBad
				s.relayout()
				return
			}
			if !edit && st.HyperVHere != nil && !*st.HyperVHere && s.StartElsewhere != nil {
				s.goElsewhere(s.newIDs)
				return
			}
			var plan *PlanFormPlan
			if edit {
				for i := range st.Plans {
					if st.Plans[i].ID == id {
						plan = &st.Plans[i]
					}
				}
				if plan == nil {
					s.formWait.Text, s.formWait.Tone = "The plan is gone: it was deleted on this computer.", ui.ToneBad
					s.relayout()
					return
				}
			}
			s.formWait.Hidden = true
			if inv != nil {
				s.inv = inv
			}
			s.form = NewPlanForm(s, plan, st, g, nil)
			if !edit && len(s.newIDs) > 0 {
				for _, id := range s.newIDs {
					s.form.pick.picks[id] = true // read with the inventory, those that can't move are left out
				}
				s.form.name.SetValue(s.newName)
			}
			s.formBox.Content = s.form
			s.formBox.Children = []ui.Widget{s.form}
			// The plan and its form share one scrolling body in the page, so
			// Change on a card far down opens the form as far down.
			s.formBox.Offset = down
			s.formBox.Hidden = false
			s.apply()
			s.relayout()
			if !edit && s.ctx != nil {
				s.ctx.Focus(s.form.name)
			}
			if want := s.wantNets; want {
				s.wantNets = false
				if len(s.form.nets) > 0 {
					s.form.focusNets()
				} else if s.OpenTool != nil {
					if s.Close != nil {
						s.Close()
					}
					s.OpenTool("plan")
				}
			}
		})
	}()
}

// closeForm is #mpCancelNew and a saved form: the plan's detail again.
func (s *PlanSettings) closeForm() {
	s.formSeq++
	s.form = nil
	down := s.formBox.Offset
	s.formBox.Hidden, s.formWait.Hidden = true, true
	s.apply()
	s.bodyScroll.Offset = down
	s.relayout()
}
