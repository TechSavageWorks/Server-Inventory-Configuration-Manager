package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The page's job editor (#rpEditor, openRpEditor and saveRpJob): New
// replication job on a server, or Change for a saved one. It reads the
// server's disks from its agent, asks the receiver which disks it can write,
// and saves POST /api/repl/job {agent, action: save, spec}.

// RpSrcDisk is one disk the agent lists ({action: disks, layoutOnly}).
type RpSrcDisk struct {
	SrvDisk
	Bus       string `json:"bus"`
	Removable bool   `json:"removable"`
}

// rpRecvDisk is a disk the receiver can write (receiverdisks).
type rpRecvDisk struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Size  int64  `json:"size"`
	// Device is the receiver's stable hardware identity of the disk.
	Device string `json:"device"`
}

// rpRecvInfo is what the receiver check found (rpReceiver).
type rpRecvInfo struct {
	Folder  bool
	Disks   []rpRecvDisk
	Checked bool
}

// rpDiskPick is a disk row's choice kept across re-renders.
type rpDiskPick struct {
	On     bool
	Target string
	// How is how the disk goes to a target that takes files: vhdx, files,
	// or for the system disk auto, vhdx or sysfiles.
	How string
}

// rpEditor is the open editor.
type rpEditor struct {
	r      *Replicate
	agent  string
	job    *RpJob
	d      *ui.Drawer
	close  func()
	closed bool

	name *ui.TextField

	// Where the copy goes.
	localOpt, remoteOpt *radioOpt
	useLocal            bool
	localBox            *ui.Box
	localFolder         *ui.TextField
	localFolderF        ui.Widget
	localBrowse         *ui.Button
	localNote           *ui.Label
	localOther          *ui.LinkButton
	folderOpen          bool
	remoteBox           *ui.Box
	recvComputer        *ui.TextField
	recvFolder          *ui.TextField
	recvUser, recvPass  *ui.TextField
	recvSign            *installSignIn
	recvStart           *ui.Button
	recvStartNote       *ui.Label
	recvStartMore       *failDetails
	targetSel           *ui.Select
	// onClosed runs once the editor has closed (New migration's
	// Configure job goes back when nothing was saved).
	onClosed   func()
	fields     *RecvFields
	finder     *ReceiverFinder
	recvCheck  *ui.Button
	recvNote   *ui.Label
	receiver   *rpRecvInfo
	recvFailed bool

	// Disks.
	disks      []RpSrcDisk
	seen       map[string]RpSrcDisk
	picks      map[string]*rpDiskPick
	touched    bool
	reading    bool
	readFailed bool
	readAt     time.Time
	disksBox   *ui.Box
	refresh    *ui.Button
	readNote   *ui.Label
	fixedBox   *ui.Box
	fixed      *ui.Select

	// planNote says the job follows its migration plan (rule 371).
	planNote *ui.Box
	plan     *PlanFormPlan

	// Schedule and network.
	interval                                   *ui.Select
	rpo                                        *ui.TextField
	compress                                   *ui.Checkbox
	level                                      *ui.Select
	limit, bizLimit                            *ui.TextField
	bizStart, bizEnd                           *ui.TextField
	spacePct, spaceGB                          *ui.TextField
	services                                   *ui.TextField
	pick                                       *ui.Button
	noStops                                    *ui.Checkbox
	shutdown, lockShares                       *ui.Checkbox
	cutHint                                    *ui.Label
	rescanFirst, growJournal, fullRead, liveCp *ui.Checkbox

	// More targets and chains.
	fanThen *rpLink
	fanAlso []*rpAlso
	fanList *ui.Box
	fanAdd  *ui.Button
	fanWhy  *ui.Label
	fanFold *foldHere
	// The editor's other folds open in place too.
	features, checks, methodFold *foldHere
	checksMore                   *ui.LinkButton
	fanNote                      *ui.Label

	// Checks (rpRenderChecks, mcRender).
	compat      *rpCompat
	lastChecks  []rpCheck
	mcPeers     *rpPeersW
	mcSummary   *ui.LinkButton
	mcCheck     *ui.LinkButton
	mcMessage   *ui.Label
	mcBusy      bool
	mcError     string
	checkTotals *ui.Box
	hidePassed  *ui.Checkbox
	checkedAt   *ui.Label
	checkList   *ui.Box
	featList    *ui.Box

	// fv is the drive copy block (drives copied as files).
	fv *rpFiles
	// pf is the disk and snapshot preflight.
	pf rpPfState
	// review is Verify replication while Job checks is open.
	review *rpReview
	// cutover is the Cutover settings draft, saved with the job.
	cutover *RpcoEntry
	coNote  *ui.Label
	// method is the link to the settings this copy method uses.
	method     *ui.LinkButton
	methodRows []rpMethodRow
	methodBox  *ui.Box

	status *ui.Label
	save   *ui.Button
}

// openEditor is openRpEditor: job is nil for a new job.
func (r *Replicate) openEditor(agentID string, job *RpJob) *rpEditor {
	a, ok := r.agent(agentID)
	if !ok || r.ctx == nil {
		return nil
	}
	if r.editor != nil && r.editor.close != nil {
		r.editor.close()
	}
	if r.add != nil && r.add.close != nil {
		r.add.close()
	}
	e := &rpEditor{r: r, agent: agentID, job: job, picks: map[string]*rpDiskPick{}}
	e.build(a)
	r.editor = e
	e.close = e.d.Open(r.ctx)
	e.readDisks(false)
	e.readPlan()
	return e
}

func rpSafeName(t string) string {
	s := regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(t, "-")
	s = strings.Trim(s, "-.")
	if len(s) > 80 {
		s = s[:80]
	}
	if s == "" {
		return "server"
	}
	return s
}

// rpDefaultTarget is the VHDX file name a disk gets on the receiver.
func rpDefaultTarget(name, id string) string {
	return rpSafeName(name) + "-disk" + strings.TrimPrefix(rpSafeName(id), "dev-") + ".vhdx"
}

func (r *Replicate) localInfo() LocalReceiver {
	return r.state.localReceiver()
}

func (e *rpEditor) build(a RpAgentRow) {
	r := e.r
	var spec RpSpec
	if e.job != nil {
		spec = e.job.Spec
	} else {
		spec = RpSpec{Name: agentName(a), RPOMinutes: 15, Compress: true, ShutdownAfterCutover: true}
	}
	sp := RpSpace{ReservePercent: 10, ReserveGB: 20}
	if spec.Space != nil {
		sp = *spec.Space
	}
	host := agentName(a)
	e.name = formInput("", 0)
	e.name.SetValue(spec.Name)
	e.name.OnChange = func(string) { e.renderDisks() }

	// Where the copy goes.
	e.localOpt = &radioOpt{Wrap: true, Body: true, OnPick: func() { e.setTarget(true) }}
	e.remoteOpt = &radioOpt{Wrap: true, Body: true, Text: "Another server: running Windows Target Service (live target or Hyper-V host), or blank VM / physical server booted from receiver media", OnPick: func() { e.setTarget(false) }}
	e.localFolder = formInput(`C:\ClusterStorage\Volume1\Replicas`, 0)
	e.localBrowse = ui.SecondaryButton("Browse", "", e.browseLocal)
	e.localBrowse.BodyInk = false
	lf := grow(e.localFolder)
	row := ui.HBox(8, lf, e.localBrowse)
	row.Align = ui.AlignCenter
	e.localFolderF = formField("Destination folder on this computer", row)
	e.localNote = formHelp("")
	e.localOther = ui.NewLinkButton("Use another folder", func() { e.folderOpen = true; e.localTexts() })
	e.localBox = ui.VBox(6, e.localFolderF, ui.HBox(6, e.localNote, e.localOther))

	e.recvComputer = formInput("NEWSERVER01", 0)
	e.recvFolder = formInput("Received, on the drive its Windows runs from", 0)
	e.recvUser = formInput("EXAMPLE\\admin", 0)
	e.recvPass = formInput("", 0)
	e.recvPass.Password = true
	recvNote := formHelp("")
	recvNote.Hidden, recvNote.Tone = true, ui.ToneBad
	recvRow := ui.HBox(8, grow(e.recvFolder), PathBrowse(r.api, r.onUI, e.recvFolder, recvNote, PathPick{Title: "Choose the folder for the copies.", NoHost: "Type the new computer's name first.", Remote: func() string { return e.recvComputer.Value }}))
	recvRow.Align = ui.AlignCenter
	recvFolderF := ui.VBox(4, formField("Folder on it for the copies (optional)", recvRow), recvNote)
	rc, rf := grow(formField("New computer (its name)", e.recvComputer)), grow(recvFolderF)
	ru, rp := grow(formField("Account", e.recvUser)), grow(formField("Password", e.recvPass))
	winOnly := ui.NewSelect([]ui.Option{{Value: "windows", Text: "Windows"}}, "windows", nil)
	e.recvSign = &installSignIn{key: "rpPush", user: e.recvUser, pass: e.recvPass, userF: ru, passF: rp, platform: winOnly, relayout: r.relayout,
		admin: "Your account needs administrator rights on that computer."}
	e.recvSign.build()
	e.recvSign.readFrom(r.api, r.onUI)
	e.recvStart = ui.SecondaryButton("Start the receiver on it", "", e.startReceiver)
	e.recvStartNote = formHelp("")
	e.recvStartMore = newFailDetails(func() *ui.Ctx { return e.r.ctx })
	startRow := ui.HBox(8, e.recvStart, e.recvStartNote, e.recvStartMore.w)
	startRow.Align = ui.AlignCenter
	recvStartHelp := richHelp("Starts the receiver on that Windows computer through PowerShell remoting, as Install agents does, and fills in the receiver below. A receiver already running, or receiver media on a new machine, can be picked with **Find receivers** instead.")
	two := newEqualCols(2, 10)
	two.Children = []ui.Widget{rc, rf}
	for _, f := range []ui.Widget{ru, rp} {
		if b, ok := f.(*ui.Box); ok {
			b.Style.Padding.Top = 8
		}
	}
	startBox := ui.VBox(8, spaceOver(8, 0, two), ui.VBox(0, e.recvSign.box, ui.HBox(10, ru, rp)), ui.VBox(4, startRow, recvStartHelp))

	e.targetSel = pageSelect(nil, "")
	e.targetSel.OnChange = func(string) { e.pickTarget() }
	e.fields = NewRecvFields()
	e.fields.Address.SetValue(spec.Receiver.Address)
	e.fields.SetAlternates(spec.Receiver.Alternates)
	e.fields.Thumb.SetValue(spec.Receiver.Thumbprint)
	if e.job != nil {
		e.fields.Code.Placeholder = "Unchanged unless you type a new code"
	} else {
		e.fields.Code.Placeholder = ""
	}
	e.fields.Changed = func() {
		if t := e.targetObj(); t != nil && thumbHex(e.fields.Thumb.Value) != thumbHex(t.Thumb) {
			e.targetSel.Value = ""
			e.fields.Code.Placeholder = ""
		}
		e.sync()
	}
	e.fields.AcceptPaste(r.api, r.onUI)
	e.finder = NewReceiverFinder(r.api, r.onUI, r.relayout, e.fields)
	e.finder.DisksOnly = true
	e.recvCheck = ui.SecondaryButton("Check receiver", "", e.checkReceiver)
	e.recvNote = formHelp("")
	chkRow := ui.HBox(8, e.recvCheck, e.recvNote)
	chkRow.Align = ui.AlignCenter
	e.remoteBox = ui.VBox(8, startBox,
		formField("Paired target service", e.targetSel),
		formField("Receiver (name or address, with :port if not 44380)", e.fields.Address),
		e.finder.Widget(),
		formField("Receiver certificate thumbprint", e.fields.Thumb),
		formField("Receiver pairing code", e.fields.Code),
		chkRow)

	e.fanLoad(spec)
	fanRow := e.fanFold.box

	// Disks.
	e.refresh = ui.SecondaryButton("Refresh disks", "", func() { e.readDisks(true) })
	e.refresh.Tooltip = "Read this server's disks again, for a disk plugged in or removed since"
	e.readNote = formHelp("")
	diskHead := ui.HBox(10, subhead("Disks to replicate"), e.refresh, e.readNote)
	diskHead.Align = ui.AlignCenter
	e.disksBox = ui.VBox(0)
	e.fixed = pageSelect([]ui.Option{{Value: "", Text: "Grow as data is written (dynamic, recommended)"}, {Value: "fixed", Text: "Take their full size now (fixed)"}}, "")
	if spec.FixedDisks {
		e.fixed.Value = "fixed"
	}
	e.fixedBox = ui.VBox(4, formField("Disk files on the receiver", e.fixed),
		formHelp("Dynamic disk files use only the space the data needs. Fixed ones take each disk's whole size on the receiver at once, which some database servers prefer. Disk files already on the receiver keep their type."))

	// Schedule and network.
	e.planNote = ui.VBox(2)
	e.planNote.Hidden = true
	e.interval = pageSelect([]ui.Option{{Value: "0", Text: "Continuously (a new round a minute after each ends)"}, {Value: "5", Text: "Every 5 minutes"}, {Value: "15", Text: "Every 15 minutes"}, {Value: "30", Text: "Every 30 minutes"}, {Value: "60", Text: "Every hour"}, {Value: "240", Text: "Every 4 hours"}, {Value: "1440", Text: "Once a day"}}, strconv.Itoa(spec.IntervalMinutes))
	if e.interval.Value != "0" && optionMissing(e.interval, e.interval.Value) {
		e.interval.Value = "0"
	}
	rpo := spec.RPOMinutes
	if rpo == 0 {
		rpo = 15
	}
	e.rpo = numField(strconv.Itoa(rpo), 0)
	e.compress = ui.NewCheckbox("Compress data on the network", spec.Compress, nil)
	e.level = pageSelect([]ui.Option{{Value: "", Text: "Fast: least processor time"}, {Value: "normal", Text: "Normal: smaller on slow links"}, {Value: "best", Text: "Best: smallest, for slow WAN links"}}, spec.CompressLevel)
	e.level.Label = "Compression level"
	e.compress.OnChange = func(bool) { e.sync() }
	t := spec.Throttle
	e.limit = numField(strconv.Itoa(t.LimitMbps), 0)
	e.bizLimit = numField(strconv.Itoa(t.BusinessMbps), 0)
	e.bizStart = numField(strconv.Itoa(t.BusinessStart), 0)
	e.bizEnd = numField(strconv.Itoa(t.BusinessEnd), 0)
	e.spacePct = numField(strconv.Itoa(sp.ReservePercent), 0)
	e.spaceGB = numField(strconv.Itoa(sp.ReserveGB), 0)

	// Cutover.
	e.services = ui.NewTextField("Service names, separated by commas", nil)
	e.services.Height = 28
	e.services.SetValue(strings.Join(spec.StopServices, ", "))
	e.pick = ui.SecondaryButton("Select services...", "", e.pickServices)
	e.pick.Tooltip = "Read services from " + host
	e.noStops = ui.NewCheckbox("No services need to stop on this source", spec.NoStopFor == e.agent, nil)
	e.services.OnChange = func(string) { e.sync() }
	e.cutHint = formHelp("")
	e.cutHint.Text = e.cutHintText()
	e.shutdown = ui.NewCheckbox("Shut down source server "+svcName(a)+" after the final copy succeeds", spec.ShutdownAfterCutover, nil)
	e.lockShares = ui.NewCheckbox("Make the source's file shares read-only for clients during the final copy", !spec.KeepSharesWritable, nil)
	e.lockShares.Base().Tooltip = "Clients can still read the shares. The shares get their permissions back on cancel, rollback and on the moved server's first start."
	e.rescanFirst = ui.NewCheckbox("The receiver's disks already hold an older copy of this server (a failback): compare them first and send only what differs", spec.RescanFirst, nil)
	e.growJournal = ui.NewCheckbox("Make small change journals on the source larger, so rounds stay short", !spec.KeepJournalSize, nil)
	e.growJournal.Base().Tooltip = "Windows keeps a list of what changed on each drive, its change journal. When it is too small for a busy server, a round has to read everything in use. The app makes it up to 512 MB large before the first copy, and up to 1 GB if that is still too small. It never makes one smaller, leaves a drive that is short of space alone, and the size stays after the move."
	e.fullRead = ui.NewCheckbox("Read every used block in the last round instead of only what changed (safest, but the services stay stopped longer)", spec.FullReadAtCutover, nil)
	e.liveCp = ui.NewCheckbox("If Volume Shadow Copy is unavailable, copy volumes as they are (the copy may be inconsistent)", spec.AllowLive, nil)
	bodyCheck("#1b2333", e.compress, e.noStops, e.shutdown, e.lockShares, e.rescanFirst, e.growJournal, e.fullRead, e.liveCp)
	for _, c := range []*ui.Checkbox{e.rescanFirst, e.growJournal, e.fullRead, e.liveCp, e.shutdown, e.lockShares} {
		c.Wrap = true
	}
	coBtn := ui.SecondaryButton("Cutover settings…", "", e.openCutover)
	e.coNote = formHelp("Optional. Review the network and shadow copies now or at cutover.")
	coRow := ui.HBox(8, coBtn, grow(e.coNote))
	coRow.Align = ui.AlignCenter
	coRow.Hidden = e.job != nil

	svcLabel := ui.Text("Services to stop on "+host+" at cutover", 12, ui.WeightSemibold, ui.ToneText)
	svcRow := ui.HBox(8, grow(e.services), e.pick)
	svcRow.Align = ui.AlignCenter
	compRow := ui.HBox(12, e.compress, e.level)
	compRow.Align = ui.AlignCenter

	help := formHelp("Runs on " + host + ": its agent takes the snapshots and sends the disks straight to the receiver.")
	e.compat = &rpCompat{}
	e.mcPeers = &rpPeersW{}
	e.features = newFoldHere("Check selected features", 14, true, "#2563eb", 6, r.relayout)
	e.mcSummary, e.featList = e.features.link, e.features.body
	e.features.fill = e.drawFeatures
	e.mcCheck = ui.NewLinkButton("Check versions", e.mcRefresh)
	e.mcMessage = bodyText("", 14, ui.WeightNormal, "#1b2333")
	e.mcMessage.Hidden = true
	mcLinks := ui.HBox(8, e.mcSummary, ui.Spacer(), e.mcCheck)
	mcLinks.Align = ui.AlignCenter
	mcFoot := ui.VBox(6, mcLinks, e.featList, e.mcMessage)
	mcFoot.Style.Padding = ui.Insets{Top: 7, Right: 12, Bottom: 7, Left: 12}
	health := linedBox(11, ui.Insets{Top: 1, Right: 1, Bottom: 1, Left: 1}, e.mcPeers, mcFoot)
	e.checkTotals = ui.HBox(5)
	e.checks = newFoldHere("Job checks", 12, true, "#1f5fbf", 7, r.relayout)
	e.checks.fill, e.checks.gone = e.fillChecks, e.leaveChecks
	checksLink := e.checks.link
	checksLink.Bare, checksLink.Fold = true, false
	toggle := func() { e.checks.set(!e.checks.open()) }
	more := ui.NewLinkButton("›", toggle)
	more.Bare, more.Label = true, "Open Job checks"
	e.checksMore = more
	checksRow := ui.HBox(5, checksLink, e.checkTotals, more)
	checksRow.Align = ui.AlignCenter
	checksBox := linedBox(8, ui.Insets{Top: 5.6, Right: 8.4, Bottom: 5.6, Left: 8.4}, checksRow, e.checks.body)
	e.buildFiles()
	e.methodFold = newFoldHere("Settings this copy method uses", 12, false, "#52647c", 7, r.relayout)
	e.method, e.methodBox = e.methodFold.link, e.methodFold.body
	e.methodFold.fill = e.drawMethod
	methodCard := linedBox(9, ui.Insets{Top: 11, Right: 11, Bottom: 11, Left: 11}, e.methodFold.box)
	intervalF := grow(formField("Replicate", e.interval))
	e.fv.intervalF = intervalF
	recvHelp := richHelp("The copies are written by a **receiver**: a small listener on the new host that saves each disk as a VHDX file (or writes a new machine's disks). The agent on the server sends to it.")
	over := func(top float64, w ui.Widget) ui.Widget { return spaceOver(top, 0, w) }
	targets := ui.VBox(8, e.localOpt, e.remoteOpt)
	targets.Style.Padding = ui.Insets{Top: 10, Bottom: 4.2}
	body := ui.VBox(8,
		over(2.8, help), spaceOver(0, 8, health), over(8, checksBox),
		over(8, formField("Job name", e.name)),
		over(8.4, subhead("Where the copy goes")), over(2.8, recvHelp),
		targets,
		e.localBox, e.remoteBox, over(8, fanRow),
		over(8.4, diskHead),
		over(2.8, formHelp("Replicate every disk, including the one Windows starts from, so the new machine boots and runs as the old one did. USB and other removable disks start unticked.")),
		e.disksBox, e.fixedBox, e.fv.box, methodCard,
		over(8.4, subhead("Schedule and network")),
		e.planNote, e.fv.intervalNote,
		over(8, endRow(intervalF, grow(formField("Alert when the recovery point is older than (minutes)", e.rpo)))),
		over(8, compRow),
		over(8, endRow(grow(formField("Bandwidth limit in Mbps (0 for no limit)", e.limit)), grow(formField("During business hours, in Mbps (0 for no limit)", e.bizLimit)))),
		over(8, endRow(grow(formField("Business hours start (hour, 0 to 24)", e.bizStart)), grow(formField("Business hours end (same as start for none)", e.bizEnd)))),
		over(8, endRow(grow(formField("Keep free on a Windows server's volumes (% of each, 0 and 0 for no check)", e.spacePct)), grow(formField("and at least (GB)", e.spaceGB)))),
		over(8.4, formHelp("A round waits, instead of taking its shadow copies, while a volume it reads has less free space than this, and checks again every 5 minutes. Waiting is not a failure.")),
		over(8.4, subhead("Cutover")),
		over(8, ui.VBox(4, svcLabel, svcRow)), e.noStops, over(4, formHelp(noStopsNote)), over(8, e.shutdown), over(8, e.lockShares), e.cutHint,
		over(8, e.rescanFirst), over(8, e.growJournal), over(8, e.fullRead), over(8, e.liveCp), coRow)

	title := "New replication job on " + host
	saveText := "Save and start"
	if e.job != nil {
		title, saveText = "Change "+spec.Name, "Save"
	}
	e.status = ui.Text("", 12, ui.WeightSemibold, ui.ToneMuted)
	e.status.Wrap, e.status.Right = true, true
	est := ui.SecondaryButton("Estimate time, bandwidth and space…", "", e.openEstimate)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	e.save = ui.PrimaryButton(saveText, e.saveJob)
	e.d = ui.NewDrawer(title, body, est, cancel, e.save)
	e.d.Fields = ui.RowFields
	e.d.Width = ui.DrawerWide
	sub := orText(a.Name, a.Address)
	if e.job != nil && spec.Receiver.Address != "" {
		sub += " · Target: " + spec.Receiver.Address
	}
	e.d.SetSub(sub)
	if e.job != nil {
		// A saved job's cutover settings open from the head.
		e.d.SetHeadButton(coBtn)
	}
	e.d.SetFootLead(ui.Spacer(), e.status)
	e.d.OnClose = func() {
		e.closed = true
		e.fv.close()
		e.fields.Code.SetValue("")
		e.recvPass.SetValue("")
		if r.editor == e {
			r.editor = nil
		}
		if e.onClosed != nil {
			e.onClosed()
		}
	}
	cancel.OnClick = func() {
		if e.close != nil {
			e.close()
		}
	}

	// The target: a saved job keeps its own; a new job starts on this
	// computer when it runs a receiver or is a Hyper-V host.
	e.syncTargets()
	e.localTexts()
	// The line names this computer once the choice is on it (rpTargetSwitch).
	e.localOpt.Text = "This computer"
	local := r.localInfo()
	if e.job != nil {
		if t := e.r.targetFor(spec.Receiver); t != nil && !e.r.state.isLocal(spec.Receiver.Address) {
			e.targetSel.Value = t.ID
			e.fields.Code.Placeholder = "Stored securely on Admin console"
		}
		e.setTarget(e.r.state.isLocal(spec.Receiver.Address))
	} else {
		e.setTarget(local.HyperV || local.Running)
	}
}

func optionMissing(s *ui.Select, v string) bool {
	for _, o := range s.Options {
		if o.Value == v {
			return false
		}
	}
	return true
}

func subhead(t string) *ui.Label {
	return least(inked(ui.Text(t, 14, ui.WeightBold, ui.ToneText), "#23334b"), 10.5)
}

// svcName is svcSourceName for an agent row.
func svcName(a RpAgentRow) string {
	if a.Live.Computer != "" {
		return a.Live.Computer
	}
	return agentName(a)
}

// targetFor is rpTargetByReceiver: the paired target a receiver link names.
func (r *Replicate) targetFor(rc RpReceiver) *RpTargetRow {
	if r.state == nil {
		return nil
	}
	return rpTargetByReceiver(r.state.Targets, rc)
}

func (e *rpEditor) targetObj() *RpTargetRow {
	if e.useLocal || e.targetSel.Value == "" {
		return nil
	}
	t, ok := e.r.target(e.targetSel.Value)
	if !ok {
		return nil
	}
	return &t
}

// syncTargets is rpSyncRemoteTargetSelect.
func (e *rpEditor) syncTargets() {
	keep := e.targetSel.Value
	opts := []ui.Option{{Value: "", Text: "Manual receiver (address + pairing code)"}}
	found := false
	if e.r.state != nil {
		for _, t := range e.r.state.Targets {
			kind := "Paired target"
			switch {
			case t.Live.Info != nil && t.Live.Info.IsHyperV:
				kind = "Hyper-V host"
			case t.Live.Info != nil:
				kind = "Running Windows target"
			case !t.Live.Reachable:
				kind = "Not answering"
			}
			n := t.Name
			if n == "" {
				n = t.Address
			}
			opts = append(opts, ui.Option{Value: t.ID, Text: n + " (" + t.Address + ") · " + kind})
			if t.ID == keep {
				found = true
			}
		}
	}
	e.targetSel.Options = opts
	if !found {
		keep = ""
	}
	e.targetSel.Value = keep
}

// pickTarget is the paired target select's change.
func (e *rpEditor) pickTarget() {
	if t := e.targetObj(); t != nil {
		e.fields.Address.SetValue(t.Address)
		e.fields.Thumb.SetValue(t.Thumb)
		e.fields.Code.SetValue("")
		e.fields.Code.Placeholder = "Stored securely on Admin console"
		e.renderDisks()
		e.checkReceiver()
		return
	}
	e.fields.Code.Placeholder = ""
	if e.job != nil {
		e.fields.Code.Placeholder = "Unchanged unless you type a new code"
	}
	e.renderDisks()
}

// setTarget is rpSetTarget.
func (e *rpEditor) setTarget(local bool) {
	e.useLocal = local
	e.localOpt.On, e.remoteOpt.On = local, !local
	e.localBox.Hidden, e.remoteBox.Hidden = !local, local
	if local {
		e.localTexts()
		e.receiver = &rpRecvInfo{Folder: true}
	} else {
		e.syncTargets()
		if e.receiver != nil && len(e.receiver.Disks) == 0 && !e.receiver.Checked {
			e.receiver = nil
		}
		if e.receiver != nil && e.receiver.Folder && !e.receiver.Checked {
			e.receiver = nil
		}
	}
	e.renderDisks()
}

// localTexts is rpLocalTexts('rp').
func (e *rpEditor) localTexts() {
	l := e.r.localInfo()
	name := l.Computer
	if name == "" {
		name = "this computer"
	}
	what := "This computer"
	if l.HyperV {
		what = "This Hyper-V host"
	}
	e.localOpt.Text = what + " (" + name + "). The receiver here is started and paired for you; nothing to set up."
	if l.Running {
		e.localFolder.SetValue(l.Folder)
		e.localFolder.ReadOnly = true
		e.localNote.Text = "The receiver here is running and saves every copy in this folder, each server's disks named after it. To use another folder, stop it in Receive and send disks while nothing is being received."
	} else {
		e.localFolder.ReadOnly = false
		if strings.TrimSpace(e.localFolder.Value) == "" {
			e.localFolder.SetValue(l.DefaultFolder)
		}
		e.localNote.Text = "The receiver here starts when you save and keeps this folder for every job. Choose a Cluster Shared Volume folder if the new VMs will be highly available."
	}
	e.localBrowse.Disabled = l.Running
	auto := !l.HyperV && !e.folderOpen
	e.localFolderF.Base().Hidden = auto
	e.localOther.Hidden = true
	if auto {
		where := strings.TrimSpace(e.localFolder.Value)
		if where == "" {
			where = l.DefaultFolder
		}
		verb := "The copies will be kept in "
		if l.Running {
			verb = "The copies are kept in "
		}
		e.localNote.Text = verb + where + ", on the drive Windows runs from. "
		e.localOther.Hidden = l.Running
	}
	e.localNote.Wrap, e.localNote.Shrink = true, true
	e.r.relayout()
}

func (e *rpEditor) browseLocal() {
	r := e.r
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Selected bool   `json:"selected"`
			Path     string `json:"path"`
		}
		err := r.api.Post(ctx, "/api/repl/local", map[string]any{"action": "browse"}, &out)
		r.onUI(func() {
			if err != nil {
				e.say(err.Error(), true)
			} else if out.Selected {
				e.localFolder.SetValue(out.Path)
			}
			e.sync()
		})
	}()
}

func (e *rpEditor) say(t string, bad bool) {
	e.status.Text, e.status.Tone = t, ui.ToneMuted
	if bad {
		e.status.Tone = ui.ToneBad
	}
	e.r.relayout()
}

// startReceiver is Start the receiver on it (rule 200): POST
// /api/repl/receiverpush, then the receiver's details fill in.
func (e *rpEditor) startReceiver() {
	r := e.r
	comp, folder := strings.TrimSpace(e.recvComputer.Value), strings.TrimSpace(e.recvFolder.Value)
	note := func(t string, bad bool) {
		e.recvStartNote.Text, e.recvStartNote.Tone = t, ui.ToneMuted
		e.recvStartMore.set(nil)
		if bad {
			e.recvStartNote.Tone = ui.ToneBad
		}
		r.relayout()
	}
	if comp == "" {
		note("Type the new computer's name.", true)
		return
	}
	body := map[string]any{"computer": comp, "folder": folder}
	if !e.recvSign.isCurrent() {
		u, p := strings.TrimSpace(e.recvUser.Value), e.recvPass.Value
		if u == "" || p == "" {
			note("Type the account and its password, or choose your current sign-in.", true)
			return
		}
		body["user"], body["password"] = u, p
	}
	e.recvStart.Disabled = true
	note("Starting the receiver on "+comp+". Sending the program takes a minute or two…", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Computer   string   `json:"computer"`
			Address    string   `json:"address"`
			Addresses  []string `json:"addresses"`
			Port       int      `json:"port"`
			Thumbprint string   `json:"thumbprint"`
			Code       string   `json:"code"`
			Folder     string   `json:"folder"`
			TargetID   string   `json:"targetId"`
		}
		err := r.api.Post(ctx, "/api/repl/receiverpush", body, &out)
		body["password"] = ""
		if err == nil && out.TargetID != "" {
			_ = r.api.Post(ctx, "/api/repl/targets", map[string]any{"action": "refresh", "id": out.TargetID}, nil)
		}
		r.onUI(func() {
			e.recvPass.SetValue("")
			e.recvStart.Disabled = false
			if err != nil {
				note(err.Error(), true)
				e.recvStartMore.set(err)
				return
			}
			name := out.Computer
			if name == "" {
				name = comp
			}
			if e.closed {
				return
			}
			port := ""
			if out.Port != 0 && out.Port != 44380 {
				port = ":" + strconv.Itoa(out.Port)
			}
			e.fields.Address.SetValue(out.Address + port)
			e.fields.Thumb.SetValue(out.Thumbprint)
			e.fields.Code.SetValue(out.Code)
			var alt []string
			for _, x := range out.Addresses {
				if x != out.Address && len(alt) < 8 {
					alt = append(alt, x)
				}
			}
			e.fields.SetAlternates(alt)
			where := out.Folder
			if where == "" {
				where = folder
			}
			if where == "" {
				where = "Received on its Windows drive"
			}
			note("The receiver is running on "+name+" and keeps the copies in "+where+". It keeps running after a restart.", false)
			e.checkReceiver()
		})
		if out.TargetID != "" {
			r.load()
			r.onUI(func() {
				if !e.closed {
					e.syncTargets()
					e.targetSel.Value = out.TargetID
					e.sync()
				}
			})
		}
	}()
}

// checkReceiver is checkRpReceiver: the server's agent asks the receiver
// which disks it writes, trying its other addresses too.
func (e *rpEditor) checkReceiver() {
	r := e.r
	addr, thumb, code := e.fields.Values()
	asked := strings.TrimSpace(addr)
	chk := map[string]any{"action": "receiverdisks", "id": e.agent, "address": asked, "alternates": e.fields.Alternates(), "thumbprint": thumbHex(thumb), "code": strings.TrimSpace(code)}
	tid := ""
	if t := e.targetObj(); t != nil {
		tid = t.ID
		chk["target"] = tid
	}
	e.recvNote.Text = "Checking…"
	r.relayout()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			Folder  bool         `json:"folder"`
			Disks   []rpRecvDisk `json:"disks"`
			Address string       `json:"address"`
			From    string       `json:"from"`
		}
		err := r.api.Post(ctx, "/api/repl/agent", chk, &out)
		r.onUI(func() {
			a2, _, _ := e.fields.Values()
			curT := ""
			if t := e.targetObj(); t != nil {
				curT = t.ID
			}
			if e.closed || e.useLocal || strings.TrimSpace(a2) != asked || curT != tid {
				return
			}
			e.recvFailed = err != nil
			if err != nil {
				e.recvNote.Text = ""
				e.say(err.Error(), true)
				return
			}
			moved := ""
			if out.Address != "" && !strings.EqualFold(out.Address, asked) {
				e.fields.SetAlternates(append([]string{asked}, e.fields.Alternates()...))
				e.fields.Address.SetValue(out.Address)
				moved = " The server could not reach " + asked + ", so the job uses " + out.Address + ", which it reached."
			}
			e.receiver = &rpRecvInfo{Folder: out.Folder, Disks: out.Disks, Checked: true}
			text := ""
			if out.Folder {
				text = "Saves VHDX files"
			}
			if n := len(out.Disks); n > 0 {
				if out.Folder {
					text += " and writes "
				} else {
					text = "Writes "
				}
				text += plural(n, "disk") + " of the new machine"
			}
			from := map[string]string{"agent": " Checked from the server.", "console": " Checked from this computer: update the server's agent so it checks itself."}[out.From]
			e.recvNote.Text = text + "." + moved + from
			e.renderDisks()
		})
	}()
}

// readDisks is rpReadDisks: the agent lists its disks now.
func (e *rpEditor) readDisks(recheck bool) {
	if e.reading {
		return
	}
	r := e.r
	e.reading, e.readFailed = true, false
	e.readNote.Text = "Reading the disks…"
	e.status.Text = ""
	e.renderDisks()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		var out struct {
			Disks []RpSrcDisk `json:"disks"`
		}
		err := r.api.Post(ctx, "/api/repl/agent", map[string]any{"action": "disks", "id": e.agent, "layoutOnly": true}, &out)
		r.onUI(func() {
			if e.closed {
				return
			}
			e.reading = false
			if err != nil || out.Disks == nil {
				e.readFailed = true
				e.readNote.Text = "Could not read disks"
				msg := "The source did not return a disk list."
				if err != nil {
					msg = err.Error()
				}
				e.say(msg, true)
				e.renderDisks()
				return
			}
			first := e.disks == nil
			e.disks, e.readAt = out.Disks, r.Now()
			if first {
				e.seen = map[string]RpSrcDisk{}
				for _, d := range e.disks {
					e.seen[d.ID] = d
				}
			}
			e.readNote.Text = "Read at " + clock12(e.readAt.Hour(), e.readAt.Minute())
			e.renderDisks()
			addr, thumb, code := e.fields.Values()
			paired := e.targetObj() != nil
			if !e.useLocal && (paired || receiverReady(addr, thumb, code)) && (recheck || e.receiver == nil || !e.receiver.Checked) {
				e.checkReceiver()
			}
		})
	}()
}

// rpDiskChanged is rpDiskChanged: why the listed disk is not the saved one.
func rpDiskChanged(want *RpDiskMap, have RpSrcDisk) string {
	if want == nil {
		return ""
	}
	if want.Serial != "" && have.Serial != "" {
		if strings.EqualFold(want.Serial, have.Serial) {
			return ""
		}
		return "serial number " + have.Serial + ", the job's disk had " + want.Serial
	}
	if want.Size != 0 && have.Size != want.Size {
		return BytesShort(float64(have.Size)) + ", the job's disk was " + BytesShort(float64(want.Size))
	}
	return ""
}

func diskChangedSince(prev RpSrcDisk, have RpSrcDisk) string {
	m := RpDiskMap{Serial: prev.Serial, Size: prev.Size}
	return rpDiskChanged(&m, have)
}

// renderDisks is renderRpJobDisks.
func (e *rpEditor) renderDisks() {
	if e.disksBox == nil {
		return
	}
	var kids []ui.Widget
	note := func(t string, tone ui.Tone) *ui.Label {
		l := ui.Text(t, 12, ui.WeightNormal, tone)
		l.Wrap = true
		return l
	}
	if e.readFailed {
		msg := "Choose Refresh disks to try again."
		if e.disks != nil {
			msg = "The list below is from an earlier read. Refresh disks before saving."
		}
		if e.job != nil && e.r.canReconnect(e.agent, e.job.Spec.ID) != nil {
			msg += " To reuse the Windows copy, close this panel and choose Reconnect Windows files under the drives."
		}
		kids = append(kids, note(msg, ui.ToneBad))
	}
	saved := map[string]*RpDiskMap{}
	if e.job != nil {
		for i := range e.job.Spec.Disks {
			d := &e.job.Spec.Disks[i]
			saved[d.Source] = d
		}
	}
	listed := map[string]bool{}
	// Until the person changes a row, each showing starts from the saved job
	// and the drive plan as they are now: the plan often arrives after the
	// disk list, and decides which drives the job copies as files.
	was := e.picks
	if !e.touched {
		e.picks = map[string]*rpDiskPick{}
	}
	switch {
	case e.disks == nil && !e.readFailed:
		kids = append(kids, note("Asking the server for its disks.", ui.ToneMuted))
	case e.disks != nil && len(e.disks) == 0:
		kids = append(kids, note("The server listed no disks.", ui.ToneMuted))
	}
	name := strings.TrimSpace(e.name.Value)
	if name == "" {
		if a, ok := e.r.agent(e.agent); ok {
			name = agentName(a)
		}
	}
	for idx, d := range e.disks {
		d := d
		listed[d.ID] = true
		sv := saved[d.ID]
		changed := rpDiskChanged(sv, d)
		_, wasSeen := e.seen[d.ID]
		isNew := e.seen != nil && !wasSeen
		replaced := ""
		if p, ok := e.seen[d.ID]; ok {
			replaced = diskChangedSince(p, d)
		}
		pk := e.picks[d.ID]
		if pk == nil {
			on := !d.Removable
			if e.job != nil {
				on = sv != nil || e.filesDefault(d, false)
			}
			if isNew || changed != "" {
				on = false
			}
			want := ""
			if sv != nil {
				want = sv.Target
			}
			// The same pick, filled anew: a list still open from the drawing
			// before sets this one (rule 735).
			if pk = was[d.ID]; pk == nil {
				pk = &rpDiskPick{}
			}
			*pk = rpDiskPick{On: on, Target: want}
			e.picks[d.ID] = pk
		}
		if replaced != "" {
			pk.On = false
		}
		var vols []string
		for _, v := range d.Volumes {
			m := strings.Join(v.Mounts, " ")
			if m == "" {
				m = "no drive letter"
			}
			if v.FileSystem != "" {
				m += " " + v.FileSystem
			}
			if v.Kind != "" && v.Kind != "simple" {
				m += " (" + v.Kind + ")"
			}
			vols = append(vols, m)
		}
		kind := ""
		switch {
		case d.Removable:
			b := d.Bus
			if b == "" {
				b = "removable"
			}
			kind = " (" + b + ", removable)"
		case d.Bus != "":
			kind = " (" + d.Bus + ")"
		}
		text := "Disk " + d.ID + ", " + BytesShort(float64(d.Size))
		if d.Model != "" {
			text += " " + d.Model
		}
		text += kind
		if d.System {
			text += " (system)"
		}
		if len(vols) > 0 {
			text += ": " + strings.Join(vols, "; ")
		}
		tick := ui.NewCheckbox(text, pk.On, func(on bool) { pk.On = on; e.touched = true; e.sync() })
		tick.Wrap = true
		row := []ui.Widget{tick}
		switch {
		case changed != "":
			row = append(row, note("This is now a different disk ("+changed+"). Tick it only to replicate this disk instead; its copy starts again.", ui.ToneWarn))
		case replaced != "":
			row = append(row, note("Disk changed since the last read. Select it again to include it.", ui.ToneMuted))
		case isNew:
			row = append(row, note("New since the editor opened.", ui.ToneMuted))
		}
		// Goes to: the receiver's disks when it writes a new machine's
		// disks, else a VHDX file name.
		var field ui.Widget
		if e.receiver != nil && len(e.receiver.Disks) > 0 {
			var opts []ui.Option
			if e.receiver.Folder {
				v := rpDefaultTarget(name, d.ID)
				opts = append(opts, ui.Option{Value: v, Text: "A VHDX file: " + v})
			}
			for _, rd := range e.receiver.Disks {
				l := rd.Label
				if l == "" {
					l = "disk"
				}
				t := rd.Name + ": " + l + ", " + BytesShort(float64(rd.Size))
				if rd.Size < d.Size {
					t += " (too small)"
				}
				opts = append(opts, ui.Option{Value: rd.Name, Text: t})
			}
			value := pk.Target
			if value != "" {
				has := false
				for _, o := range opts {
					has = has || o.Value == value
				}
				if !has {
					t := value + " (unavailable)"
					if e.receiver.Folder && strings.HasSuffix(strings.ToLower(value), ".vhdx") {
						t = "A VHDX file: " + value
					}
					opts = append(opts, ui.Option{Value: value, Text: t})
				}
			} else if !e.receiver.Folder && idx < len(e.receiver.Disks) {
				value = e.receiver.Disks[idx].Name
			} else {
				value = opts[0].Value
			}
			pk.Target = value
			sel := pageSelect(opts, value)
			sel.Label = "Where disk " + d.ID + " goes on the receiver"
			sel.OnChange = func(v string) { pk.Target = v; e.touched = true; e.sync() }
			field = sel
		} else {
			tf := formInput("", 0)
			if pk.Target == "" {
				pk.Target = rpDefaultTarget(name, d.ID)
			}
			tf.SetValue(pk.Target)
			tf.Label = "Where disk " + d.ID + " goes on the receiver"
			tf.OnChange = func(v string) { pk.Target = v; e.touched = true; e.sync() }
			field = tf
		}
		field.Base().Hidden = false
		goes := wideField("Goes to", field).(*ui.Box)
		goes.Gap = 2.8
		if e.supportsFiles() {
			how, why := e.howSelect(d, pk, sv != nil)
			mode := e.howMode(pk.How)
			field.Base().Hidden = mode == "files" || mode == "sysfiles"
			parts := []ui.Widget{goes.Children[0], how}
			if why != nil {
				why.Base().Hidden = why.Text == ""
				parts = append(parts, why)
			}
			if b := e.sysOffer(d, pk); b != nil {
				parts = append(parts, ui.HBox(0, b))
			}
			goes.Children = append(parts, field)
		}
		goes.Style.Padding = ui.Insets{Top: 2, Bottom: 4.2}
		box := &rpDiskRow{}
		box.Children = append(row, goes)
		kids = append(kids, box)
	}
	if e.job != nil {
		for _, d := range e.job.Spec.Disks {
			if listed[d.Source] || e.disks == nil {
				continue
			}
			size := ""
			if d.Size > 0 {
				size = ", " + BytesShort(float64(d.Size))
			}
			kids = append(kids, note("Disk "+d.Source+size+" is no longer attached to this server. Saving removes it from the job; its copy on the receiver is kept. Plug it in and choose Refresh disks to keep it.", ui.ToneWarn))
		}
	}
	e.disksBox.Children = kids
	e.fv.show()
	e.sync()
}

// sync is syncRpButtons for the editor, and rpRenderChecks' Fixed box.
func (e *rpEditor) sync() {
	if e.save == nil {
		return
	}
	r := e.r
	e.save.Disabled = r.busy || e.disks == nil || e.reading || e.readFailed
	e.refresh.Disabled = r.busy || e.reading
	addr, thumb, code := e.fields.Values()
	e.recvCheck.Disabled = r.busy || strings.TrimSpace(addr) == "" || strings.TrimSpace(thumb) == "" || (strings.TrimSpace(code) == "" && e.targetObj() == nil)
	e.level.Disabled = !e.compress.Checked
	e.noStops.Disabled = len(svcNames(e.services.Value)) > 0
	if e.noStops.Disabled {
		e.noStops.Checked = false
	}
	vhdx, files := false, false
	for _, d := range e.disks {
		p := e.picks[d.ID]
		if p == nil || !p.On {
			continue
		}
		if e.supportsFiles() {
			m := e.howMode(p.How)
			if m == "files" || m == "sysfiles" {
				files = true
				continue
			}
			if m == "auto" {
				continue
			}
		}
		if strings.HasSuffix(strings.ToLower(strings.TrimSpace(p.Target)), ".vhdx") {
			vhdx = true
		}
	}
	e.renderMethod(files, vhdx)
	e.fixedBox.Hidden = !vhdx
	e.fixed.Disabled = !vhdx
	e.renderChecks()
	r.relayout()
}

// pickServices opens Select services… for this source (svcOpen).
func (e *rpEditor) pickServices() {
	r := e.r
	if r.Jobs == nil {
		return
	}
	a, _ := r.agent(e.agent)
	r.Jobs.ctx = r.ctx
	live := map[string]any{"computer": a.Live.Computer, "platform": a.Live.Platform}
	r.Jobs.openServices(JobRow{Agent: e.agent, Name: agentName(a), Live: live}, e.services.Value, func(v string) {
		e.services.SetValue(v)
		e.sync()
	})
}

// rpNum is rpNumber: a whole number from min to max, or the error text.
func rpNum(f *ui.TextField, min, max int, msg string) (int, error) {
	t := strings.TrimSpace(f.Value)
	if t == "" {
		t = "0"
	}
	if !allDigits(t, 1, 6) {
		return 0, fmt.Errorf("%s", msg)
	}
	n, _ := strconv.Atoi(t)
	if n < min || n > max {
		return 0, fmt.Errorf("%s", msg)
	}
	return n, nil
}

// saveJob is saveRpJob.
func (e *rpEditor) saveJob() { e.saveJobs(false) }

// saveJobs saves the job; leave says that the question about the drives of an
// unticked disk was answered (rule 743).
func (e *rpEditor) saveJobs(leave bool) {
	r := e.r
	if e.reading || e.readFailed || e.disks == nil {
		return
	}
	var errs []error
	num := func(f *ui.TextField, min, max int, msg string) int {
		n, err := rpNum(f, min, max, msg)
		if err != nil {
			errs = append(errs, err)
		}
		return n
	}
	addr, thumb, code := e.fields.Values()
	recv := map[string]any{"address": strings.TrimSpace(addr), "alternates": e.fields.Alternates(), "thumbprint": thumbHex(thumb), "code": strings.TrimSpace(code)}
	id := ""
	if e.job != nil {
		id = e.job.Spec.ID
	}
	also, err := e.fanSpec(recv)
	if err != nil {
		e.say(err.Error(), true)
		return
	}
	interval, _ := strconv.Atoi(e.interval.Value)
	spec := map[string]any{
		"id": id, "name": strings.TrimSpace(e.name.Value), "receiver": recv, "also": also,
		"intervalMinutes": interval,
		"rpoMinutes":      num(e.rpo, 1, 10080, "Type the recovery point alert as a number of minutes from 1 to 10080."),
		"compress":        e.compress.Checked, "compressLevel": e.level.Value,
		"throttle": map[string]any{
			"limitMbps":     num(e.limit, 0, 100000, "Type the bandwidth limit in Mbps, or 0 for no limit."),
			"businessMbps":  num(e.bizLimit, 0, 100000, "Type the business-hours limit in Mbps, or 0 for no limit."),
			"businessStart": num(e.bizStart, 0, 24, "Business hours are hours from 0 to 24."),
			"businessEnd":   num(e.bizEnd, 0, 24, "Business hours are hours from 0 to 24."),
		},
		"stopServices":         svcNames(e.services.Value),
		"shutdownAfterCutover": e.shutdown.Checked,
		"keepSharesWritable":   !e.lockShares.Checked,
		"fullReadAtCutover":    e.fullRead.Checked,
		"rescanFirst":          e.rescanFirst.Checked,
		"keepJournalSize":      !e.growJournal.Checked,
		"allowLive":            e.liveCp.Checked,
		"space": map[string]any{
			"reservePercent": num(e.spacePct, 0, 50, "Keep 0 to 50% of each volume free."),
			"reserveGB":      num(e.spaceGB, 0, 100000, "Keep 0 to 100000 GB of each volume free."),
		},
	}
	if len(errs) > 0 {
		e.say(errs[0].Error(), true)
		return
	}
	if !e.fixed.Disabled && e.fixed.Value == "fixed" {
		spec["fixedDisks"] = true
	}
	if len(svcNames(e.services.Value)) == 0 && e.noStops.Checked {
		spec["noStopFor"] = e.agent
	}
	e.planStart(spec)
	body := map[string]any{"agent": e.agent, "action": "save", "spec": spec}
	if e.useLocal {
		folder := strings.TrimSpace(e.localFolder.Value)
		if folder == "" {
			e.say("Choose the destination folder on this computer.", true)
			return
		}
		lr := map[string]any{"address": "", "thumbprint": "", "code": ""}
		if t, ok := recv["then"]; ok {
			lr["then"] = t
		}
		spec["receiver"] = lr
		body["local"], body["folder"] = true, folder
	} else {
		if t := e.targetObj(); t != nil {
			body["target"] = t.ID
		}
		if c := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code)); c != "" && len(c) != 20 {
			e.say("Type the 20-character pairing code the receiver shows.", true)
			return
		}
	}
	var disks []map[string]any
	for _, d := range e.disks {
		p := e.picks[d.ID]
		if p == nil || !p.On {
			continue
		}
		entry := map[string]any{"source": d.ID, "target": strings.TrimSpace(p.Target), "size": d.Size, "serial": d.Serial}
		// A receiver disk keeps the hardware it was reviewed on (pfDiskRef).
		if t := strings.TrimSpace(p.Target); reDiskN.MatchString(t) {
			if prev, cur, _, _ := e.pfDiskRef(d.ID, t); prev != "" {
				entry["targetDevice"] = prev
			} else if cur != "" {
				entry["targetDevice"] = cur
			}
		}
		disks = append(disks, entry)
	}
	disks, filesOnly, files, why := e.filesSave(disks)
	if why != "" {
		e.say(why, true)
		return
	}
	if disks == nil {
		disks = []map[string]any{}
	}
	if filesOnly {
		spec["filesOnly"] = true
	}
	tid := e.tid()
	if files && tid != "" {
		body["driveFiles"] = true
	}
	var watchChoice, watchSet bool
	if files {
		watchChoice, watchSet = e.fv.watchChoice(e.fv.statePlan())
	}
	spec["disks"] = disks
	if c := e.firstError(); c != nil {
		e.openChecks()
		e.say(c.Detail, true)
		e.d.Reveal(e.r.ctx, e.checks.link)
		return
	}
	if gone := e.untickedPairs(); len(gone) > 0 {
		var names []string
		for _, p := range gone {
			names = append(names, p.Letter+":")
		}
		if leave {
			e.leaveOut(gone, names)
			return
		}
		r.ask("Leave "+strings.Join(names, ", ")+" out of this job?", leaveOutText(names), "Leave out", false, func() {
			if !e.closed {
				e.saveJobs(true)
			}
		})
		return
	}
	agent, isNew, draft := e.agent, e.job == nil, e.cutover
	e.save.Disabled = true
	e.say("Saving…", false)
	r.postRaw("/api/repl/job", body, func(err error, out json.RawMessage) {
		if err != nil {
			e.say(err.Error(), true)
			e.sync()
			return
		}
		var res struct {
			NotKept string `json:"notKept"`
			Job     *RpJob `json:"job"`
		}
		_ = readJSON(out, &res)
		if files && res.Job != nil {
			e.fv.bindWatch(agent, res.Job.Spec.ID, tid, watchChoice, watchSet)
		}
		if draft != nil && res.Job != nil {
			jobID := res.Job.Spec.ID
			r.rpcoPersist(agent, jobID, *draft, func(err error, e RpcoEntry) {
				if err != nil {
					r.setNote("The job was saved but its cutover plan was not. Choose Change, then Cutover settings to retry. "+err.Error(), true)
					return
				}
				if e.Settings.Enabled && e.Settings.Approved == "" {
					r.openJobDNS(agent, jobID)
				}
			})
		}
		if e.close != nil {
			e.close()
		}
		msg := "Changed. The next round uses the new settings."
		switch {
		case isNew:
			msg = "Saved. The first round starts within a few seconds; it copies every disk once, then only what changes."
		case res.Job != nil && res.Job.Status.State == "paused":
			msg = "Changed. The job is still paused: choose Resume to replicate with the new settings."
		case res.Job != nil && strings.Contains(res.Job.Status.Message, "Stopping the current round"):
			msg = "Changed. The running round is being stopped; a new round starts with the new settings and resumes where it stopped."
		}
		if res.Job != nil {
			r.list.Selected = "j|" + agent + "|" + res.Job.Spec.ID
		}
		if res.NotKept != "" {
			r.setNote(res.NotKept, true)
			return
		}
		_, hadThen := recv["then"]
		if res.Job != nil && ((len(also) > 0 && len(res.Job.Spec.Also) == 0) || (hadThen && res.Job.Spec.Receiver.Then == nil)) {
			r.setNote("Saved, but this server's agent is older and kept only the main receiver. Update its agent, then save the job again to send to the other targets.", true)
			return
		}
		r.setNote(msg, false)
	})
}

// postRaw is rpPost with the answer: one request at a time, then the state
// read again.
func (r *Replicate) postRaw(path string, body map[string]any, done func(error, json.RawMessage)) {
	if r.busy {
		return
	}
	r.busy = true
	r.refresh()
	r.relayout()
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		r.onUI(func() {
			r.busy = false
			done(err, out)
			r.refresh()
			r.relayout()
		})
		r.load()
	}()
}

// More targets and chains (rule 221, rpFan): more receivers each round goes
// to, and the receiver a target passes its copies on to. The page's fold
// opens as a right-side drawer (rule 330); its "passes its copies on to"
// part shows open in each card.

// rpLink is rpLinkEditor: a receiver's address, thumbprint and code, with
// Find receivers and a pasted set of details.
type rpLink struct {
	fields *RecvFields
	box    *ui.Box
}

func (e *rpEditor) newLink(link *RpReceiver, what string) *rpLink {
	r := e.r
	l := &rpLink{fields: NewRecvFields()}
	f := l.fields
	f.Address.Placeholder = "Paste the copied connection details, or type the address"
	codeHint := ""
	if link != nil {
		f.Address.SetValue(link.Address)
		f.Thumb.SetValue(link.Thumbprint)
		f.SetAlternates(link.Alternates)
		if link.Address != "" {
			codeHint = "Unchanged unless you type a new code"
		}
	}
	f.Thumb.Placeholder, f.Code.Placeholder = "", codeHint
	f.Changed = e.fanCount
	f.AcceptPaste(r.api, r.onUI)
	finder := NewReceiverFinder(r.api, r.onUI, r.relayout, f)
	finder.DisksOnly = true
	if what == "" {
		what = "Receiver (name or address, with :port if not 44380)"
	}
	l.box = ui.VBox(8, formField(what, f.Address), finder.Widget(),
		ui.HBox(12, grow(formField("Certificate thumbprint", f.Thumb)), grow(formField("Pairing code", f.Code))))
	return l
}

// get is the link to save, nil when empty.
func (l *rpLink) get() map[string]any {
	a, t, c := l.fields.Values()
	a, t = strings.TrimSpace(a), thumbHex(t)
	if a == "" && t == "" {
		return nil
	}
	return map[string]any{"address": a, "alternates": l.fields.Alternates(), "thumbprint": t, "code": strings.TrimSpace(c)}
}

// rpAlso is one more target's card.
type rpAlso struct {
	id   string
	name *ui.TextField
	ed   *rpLink
	then *rpLink
	card ui.Widget
}

// rpAlsoSpec is a saved job's other target.
type rpAlsoSpec struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Receiver RpReceiver `json:"receiver"`
}

// fanLoad is rpFanLoad.
func (e *rpEditor) fanLoad(spec RpSpec) {
	e.fanThen = e.newLink(spec.Receiver.Then, "Next receiver (name or address), or leave empty")
	e.fanAlso = nil
	e.fanList = ui.VBox(10)
	for _, raw := range spec.Also {
		var t rpAlsoSpec
		if readJSON(raw, &t) == nil {
			e.addAlso(t)
		}
	}
	e.fanAdd = ui.SecondaryButton("Add another target", "", func() { e.addAlso(rpAlsoSpec{}) })
	e.fanWhy = formHelp("")
	e.fanNote = formHelp("")
	addRow := ui.HBox(8, e.fanAdd, e.fanWhy)
	addRow.Align = ui.AlignCenter
	e.fanFold = newFoldHere("More targets and chains", 12, true, "#1f5fbf", 5, e.r.relayout,
		formHelp("Each round goes to every target from the same snapshot, so all of them hold the same recovery point. A receiver can also pass its copies on to the next one (A to B to C), so the server sends each change once. A target that misses a round catches up by itself. Cut over and test failover use the main receiver."),
		spaceOver(4, 0, subhead("The main receiver passes its copies on to")), e.fanThen.box,
		spaceOver(4, 0, subhead("Also send to")), e.fanList, addRow).bold()
	line := ui.HBox(6, e.fanFold.link, e.fanNote)
	line.Align = ui.AlignCenter
	e.fanFold.box.Children[0] = line
	// A job that already sends on opens with its targets shown.
	e.fanFold.set(e.fanThen.get() != nil || len(e.fanAlso) > 0)
	e.fanCount()
}

// addAlso is rpAlsoCard.
func (e *rpEditor) addAlso(t rpAlsoSpec) {
	it := &rpAlso{id: t.ID}
	it.name = formInput("DR site", 0)
	it.name.SetValue(t.Name)
	it.ed = e.newLink(&t.Receiver, "")
	it.then = e.newLink(t.Receiver.Then, "Next receiver (name or address)")
	rm := ui.SecondaryButton("Remove this target", "", nil)
	head := endRow(grow(formField("Target name", it.name)), rm)
	card := card("", head, it.ed.box, ui.Text("It passes its copies on to (optional)", 12.5, ui.WeightSemibold, ui.ToneText), it.then.box)
	it.card = card
	rm.OnClick = func() {
		var keep []*rpAlso
		for _, x := range e.fanAlso {
			if x != it {
				keep = append(keep, x)
			}
		}
		e.fanAlso = keep
		e.fanRender()
	}
	e.fanAlso = append(e.fanAlso, it)
	e.fanRender()
}

func (e *rpEditor) fanRender() {
	var kids []ui.Widget
	for _, it := range e.fanAlso {
		kids = append(kids, it.card)
	}
	e.fanList.Children = kids
	e.fanCount()
}

// fanCount is rpFanCount: the fold's count and the four-target limit.
func (e *rpEditor) fanCount() {
	if e.fanList == nil || e.fanAdd == nil {
		return
	}
	n, hops := len(e.fanAlso), 0
	if e.fanThen.get() != nil {
		hops++
	}
	for _, t := range e.fanAlso {
		if t.then.get() != nil {
			hops++
		}
	}
	var bits []string
	if n > 0 {
		bits = append(bits, plural(n, "more target"))
	}
	if hops > 0 {
		bits = append(bits, fmt.Sprintf("%d passed on", hops))
	}
	e.fanNote.Text = ""
	if len(bits) > 0 {
		e.fanNote.Text = "(" + strings.Join(bits, ", ") + ")"
	}
	e.fanAdd.Disabled = n >= 4
	e.fanWhy.Text = ""
	if n >= 4 {
		e.fanWhy.Text = "A job sends to at most 4 other targets."
	}
	e.fanAdd.Tooltip = e.fanWhy.Text
	e.r.relayout()
}

// fanSpec is rpFanSpec.
func (e *rpEditor) fanSpec(recv map[string]any) ([]map[string]any, error) {
	if then := e.fanThen.get(); then != nil {
		recv["then"] = then
	}
	also := []map[string]any{}
	for _, t := range e.fanAlso {
		rc := t.ed.get()
		if rc == nil {
			rc = map[string]any{"address": "", "thumbprint": "", "code": ""}
		}
		if th := t.then.get(); th != nil {
			rc["then"] = th
		}
		name := strings.TrimSpace(t.name.Value)
		if rc["address"] == "" {
			who := name
			if who == "" {
				who = "the other target"
			}
			return nil, fmt.Errorf("Type or find the receiver of %s, or remove it.", who)
		}
		also = append(also, map[string]any{"id": t.id, "name": name, "receiver": rc})
	}
	return also, nil
}
