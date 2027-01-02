package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Drive Inspector (#rpDriveDrawer): a right-side drawer over the Jobs
// list for one card of a replication job, with a switch between the job's
// drives, what is happening, the current transfer, the drive's sync
// history, the error detail and Sync disk now (renderDriveInspector).

// jobItems is driveItemsForJob for a row: its disks with the page's speed
// measurement, then the drives a live target move on this computer copies
// as files for the job.
func (j *Jobs) jobItems(r JobRow) []DriveItem {
	if r.JobStatus == nil {
		return nil
	}
	if j.meter == nil {
		j.meter = &RateMeter{}
	}
	var out []DriveItem
	away := false
	if j.rp != nil {
		for _, a := range j.rp.Agents {
			away = away || a.ID == r.Agent && rpAway(a, r.JobStatus.State)
		}
	}
	for _, d := range r.JobStatus.Disks {
		out = append(out, DiskItemAt(d, *r.JobStatus, r.Job, j.meter, j.Now(), away))
	}
	pl, dest, _ := j.jobPlan(r)
	if pl == nil {
		return out
	}
	agentErr := ""
	if r.State == "unreachable" {
		agentErr = r.Reason
	}
	filesOnly := false
	if j.rp != nil {
		for _, a := range j.rp.Agents {
			if a.ID != r.Agent {
				continue
			}
			if a.Live.Error != "" {
				agentErr = a.Live.Error
			}
			for _, x := range a.Live.Jobs {
				if x.Spec.ID == r.Job {
					filesOnly = x.Spec.FilesOnly && len(x.Spec.Disks) == 0
				}
			}
		}
	}
	for _, p := range ShownPairs(pl, filesOnly) {
		out = append(out, PairItem(p, agentErr, pl, dest, j.Now()))
	}
	return out
}

// jobPlan is the drive plan a job's files travel by, the computer that
// holds it in words, and that paired target's id ("" for this computer).
func (j *Jobs) jobPlan(r JobRow) (pl *VSPlan, dest, target string) {
	job := RpJob{}
	job.Spec.ID = r.Job
	if j.rp != nil {
		for _, a := range j.rp.Agents {
			for _, x := range a.Live.Jobs {
				if a.ID == r.Agent && x.Spec.ID == r.Job {
					job = x
				}
			}
		}
	}
	pl, t := rpLivePlanIn(j.rp, j.vs, r.Agent, job)
	if pl == nil {
		return j.vs.PlanFor(r.Agent, r.Job), "this computer", ""
	}
	if t == nil {
		return pl, "this computer", ""
	}
	if t.Name != "" {
		return pl, t.Name, t.ID
	}
	return pl, t.Address, t.ID
}

// readVolsync reads this computer's live move plan when a row's job could
// be bound to it (the page's vs.state for driveItemsForJob).
func (j *Jobs) readVolsync(ctx context.Context, st JobsState) (*VSState, error) {
	any := false
	for _, r := range st.Rows {
		if r.Job != "" {
			any = true
			break
		}
	}
	if !any {
		return nil, nil
	}
	var vs VSState
	if err := j.api.Get(ctx, "/api/repl/volsync", &vs); err != nil {
		return nil, err
	}
	return &vs, nil
}

// readRepl reads the agents and targets, whose own drive plans the job
// rows' cards show; nil keeps what was read before.
func (j *Jobs) readRepl(ctx context.Context, st JobsState) *RpFull {
	for _, r := range st.Rows {
		if r.Job != "" {
			var rp RpFull
			if j.api.Get(ctx, "/api/repl/state", &rp) == nil {
				return &rp
			}
			break
		}
	}
	return nil
}

// loadVolsync reads the plan again after an action and refreshes.
func (j *Jobs) loadVolsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var vs VSState
		err := j.api.Get(ctx, "/api/repl/volsync", &vs)
		j.onUI(func() {
			if err == nil {
				j.vs = &vs
			}
			j.refresh()
		})
	}()
}

// JobItems is driveItemsForJob without a speed measurement (tests).
func JobItems(r JobRow) []DriveItem {
	if r.JobStatus == nil {
		return nil
	}
	var out []DriveItem
	for _, d := range r.JobStatus.Disks {
		out = append(out, DiskItem(d, *r.JobStatus))
	}
	return out
}

var (
	inspTone = map[string][3]ui.Color{
		"":        {ui.Hex("#f8f9fb"), ui.Hex("#e4e8ef"), ui.Hex("#101828")},
		"danger":  {ui.Hex("#fff4f3"), ui.Hex("#f1b3ad"), ui.Hex("#9b2c22")},
		"warning": {ui.Hex("#fff9ea"), ui.Hex("#f0cf8a"), ui.Hex("#74551f")},
		"good":    {ui.Hex("#e9f6ee"), ui.Hex("#a7d8b8"), ui.Hex("#1d6b43")},
	}
	inspInk   = ui.Hex("#52647c")
	inspLine  = ui.Hex("#e4e8ef")
	errFill   = ui.Hex("#111827")
	errLine   = ui.Hex("#283247")
	errInk    = ui.Hex("#d2d9e5")
	badgeTone = map[string]ui.ChipTone{"danger": ui.ChipDanger, "warning": ui.ChipWarning, "good": ui.ChipGood, "active": ui.ChipActive}
)

// drivePill is .drive-insp-pill: one drive of the switch.
type drivePill struct {
	ui.Node
	Text, Tone string
	On         bool
	OnClick    func()
}

func (p *drivePill) font(x *ui.Ctx) ui.Font {
	w := ui.WeightMedium
	if p.On {
		w = ui.WeightSemibold
	}
	return x.Theme.SansFont(x.FzSize(12, 11), w)
}
func (p *drivePill) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	return ui.Size{W: x.Measure(p.font(x), p.Text).W + 20, H: 26}
}
func (p *drivePill) Layout(_ *ui.Ctx, r ui.Rect) { p.Bounds = r }
func (p *drivePill) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	fill, line, ink := t.Themed(ui.Hex("#f8f9fb"), ui.TwinFill), t.Themed(inspLine, ui.TwinFill), t.Themed(ui.Hex("#1b2333"), ui.TwinText)
	switch p.Tone {
	case "danger":
		ink = t.Themed(ui.Hex("#9b2c22"), ui.TwinText)
	case "good":
		ink = t.Themed(ui.Hex("#1d6b43"), ui.TwinText)
	}
	switch {
	case p.On:
		fill, line, ink = t.Themed(ui.Hex("#e3ebfb"), ui.TwinFill), t.Themed(ui.Hex("#2563eb"), ui.TwinFill), t.Themed(ui.Hex("#1d4ed8"), ui.TwinText)
	case x.Hovered(p):
		fill, line = t.Themed(ui.Hex("#ffffff"), ui.TwinFill), t.Themed(ui.Hex("#9db8e6"), ui.TwinFill)
	}
	c.FillRoundRect(p.Bounds, 7, fill)
	c.StrokeRoundRect(p.Bounds, 7, 1, line)
	ui.TextCentered(c, p.font(x), ink, p.Bounds.X+10, p.Bounds, p.Text)
	if x.FocusVisible(p) {
		c.StrokeRoundRect(p.Bounds.Inset(ui.Uniform(-2)), 9, 2, t.Accent.WithAlpha(0.5))
	}
}
func (p *drivePill) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if p.Bounds.Contains(e.Pos) && p.OnClick != nil {
			p.OnClick()
		}
		return true
	case ui.KeyDown:
		if (e.Key == ui.KeySpace || e.Key == ui.KeyEnter) && p.OnClick != nil {
			p.OnClick()
			return true
		}
	}
	return false
}

// inspSection is .drive-insp-sec: an uppercase title, an optional note or
// link at the right, then its body.
func inspSection(title *ui.Label, right ui.Widget, body ui.Widget) *ui.Box {
	title.Upper, title.Spacing = true, 0.33
	title.Wrap, title.Shrink = true, true
	title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
	head := ui.HBox(8, title, ui.Spacer())
	if right != nil {
		head.Children = append(head.Children, right)
	}
	head.Align = ui.AlignCenter
	return ui.VBox(6, head, body)
}

// kvGrid is .drive-insp-kv: label and value pairs in two columns, in a
// white bordered box.
func kvGrid(facts [][2]string, copies ...string) ui.Widget {
	g := newEqualCols(2, 12)
	for _, f := range facts {
		dt := ui.Text(f[0], 11, ui.WeightNormal, ui.ToneMuted)
		dt.Wrap = true
		dt.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
		dd := least(ui.Text(f[1], 12.5, ui.WeightSemibold, ui.ToneText), 11.5)
		dd.Wrap = true
		var val ui.Widget = dd
		for _, c := range copies {
			if c == f[0] {
				dd.Shrink = true
				val = copyAfter(dd, f[1], strings.ToLower(c))
			}
		}
		g.Children = append(g.Children, ui.VBox(2, dt, val))
	}
	rows := ui.VBox(8)
	// equalCols lays one row; split the facts into rows of two.
	for i := 0; i < len(g.Children); i += 2 {
		r := newEqualCols(2, 12)
		r.Top = true
		r.Children = append([]ui.Widget{}, g.Children[i])
		if i+1 < len(g.Children) {
			r.Children = append(r.Children, g.Children[i+1])
		} else {
			r.Children = append(r.Children, ui.Spacer())
		}
		rows.Children = append(rows.Children, r)
	}
	rows.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}, BorderW: 1, Radius: 9,
			Border: x.Theme.Themed(inspLine, ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill)}
	}
	return rows
}

// DriveInspector is the drawer.
type DriveInspector struct {
	j        *Jobs
	h        *inspEnv
	row      string
	agent    string
	job      string
	server   string
	items    []DriveItem
	selected string

	d       *ui.Drawer
	close   func()
	badge   *ui.Chip
	pills   *ui.Box
	diag    *ui.Box
	dTone   string
	dTitle  *ui.Label
	dText   *ui.Label
	extra   *ui.Box
	liveSec *ui.Box
	liveT   *ui.Label
	liveBox *ui.Box
	histSec *ui.Box
	histMet *ui.Label
	histBox *ui.Box
	verSec  *ui.Box
	verBox  *ui.Box
	files   *fileSection
	vss     *vssSection
	errSec  *ui.Box
	errLbl  *ui.Label
	errText *ui.Label
	copyErr *ui.LinkButton
	retry   *ui.Button
	primary *ui.Button

	hist struct {
		key       string
		pending   bool
		until     time.Time
		migration *Migration
	}
}

// inspEnv is what the inspector needs from the screen that opened it:
// Jobs (source as) or Replicate servers (source rp).
type inspEnv struct {
	api         func() API
	ctx         func() *ui.Ctx
	Now         func() time.Time
	onUI        func(func())
	relayout    func()
	showPane    func()
	rx          func() *ReceiverNow
	vs          func() *VSState
	loadVolsync func()
	// target is the paired target that holds the job's drive plan, "" for
	// this computer: its copies are asked there (vsCurrentTargetId).
	target func() string
	// dest is that computer in words (driveInspDest).
	dest      func() string
	current   func() *DriveInspector
	setVSSWin func(*VSSWindow)
	vss       func() *vssCache
	paused    func() bool
	sync      func()
	// closed runs when the drawer closes (the screen forgets it).
	closed func(n *DriveInspector)
}

// openDriveInspector is a card's click (asJobDisks): the inspector on the
// row's drives with that one chosen.
func (j *Jobs) openDriveInspector(r JobRow, key string) *DriveInspector {
	if j.ctx == nil {
		return nil
	}
	if j.insp != nil && j.insp.close != nil {
		j.insp.close()
	}
	row := r.Key
	h := &inspEnv{
		api: func() API { return j.api }, ctx: func() *ui.Ctx { return j.ctx }, Now: j.Now, onUI: j.onUI,
		relayout: j.relayout, showPane: j.showPane, rx: func() *ReceiverNow { return j.rx },
		vs: func() *VSState { return j.vs }, loadVolsync: j.loadVolsync,
		current: func() *DriveInspector { return j.insp }, setVSSWin: func(w *VSSWindow) { j.vssWin = w }, vss: j.vssAll,
		paused: func() bool { return j.row(row).State == "paused" }, sync: func() { j.run("sync", row) },
		target: func() string { _, _, id := j.jobPlan(j.row(row)); return id },
		dest:   func() string { _, dest, _ := j.jobPlan(j.row(row)); return dest },
	}
	h.closed = func(n *DriveInspector) {
		if j.insp == n {
			j.insp = nil
			j.showPane()
			j.relayout()
		}
	}
	server := r.Host
	if server == "" {
		server = r.Name
	}
	primary := ui.PrimaryButton("Open in Replicate servers", nil)
	primary.Disabled, primary.Tooltip = true, "Replicate servers opens in the native window in a later step."
	if j.OpenReplicateJob != nil && r.Agent != "" && r.Job != "" {
		agent, job := r.Agent, r.Job
		primary.Disabled, primary.Tooltip = false, ""
		primary.OnClick = func() {
			if j.insp != nil && j.insp.close != nil {
				j.insp.close()
			}
			j.OpenReplicateJob(agent, job)
		}
	}
	n := newDriveInspector(h, server, r.Agent, r.Job, j.jobItems(r), key, primary)
	n.j, n.row = j, r.Key
	j.insp = n
	n.close = n.d.Open(j.ctx)
	n.render()
	j.showPane()
	j.relayout()
	return n
}

// newDriveInspector builds the drawer (#rpDriveDrawer); the caller opens it.
func newDriveInspector(h *inspEnv, server, agent, job string, items []DriveItem, key string, primary *ui.Button) *DriveInspector {
	n := &DriveInspector{h: h, agent: agent, job: job, server: server, selected: key, items: items}
	n.badge = ui.NewChip("", ui.ChipNeutral)
	n.pills = ui.HBox(6)
	n.pills.Wrap, n.pills.RowGap = true, 6
	n.dTitle = least(ui.Text("", 13, ui.WeightBold, ui.ToneText), 12)
	n.dTitle.Wrap = true
	n.dTitle.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspTone[n.dTone][2], ui.TwinText) }
	n.dText = least(ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted), 11.5)
	n.dText.Wrap = true
	n.dText.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
	n.extra = ui.VBox(4)
	n.diag = ui.VBox(6, n.dTitle, n.dText, n.extra)
	n.diag.StyleFn = func(x *ui.Ctx) ui.Style {
		c := inspTone[n.dTone]
		return ui.Style{Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}, BorderW: 1, Radius: 9,
			Background: x.Theme.Themed(c[0], ui.TwinFill), Border: x.Theme.Themed(c[1], ui.TwinFill)}
	}
	n.liveT = ui.Text("Current transfer", 11, ui.WeightBold, ui.ToneMuted)
	n.liveBox = ui.VBox(0)
	n.liveSec = inspSection(n.liveT, nil, n.liveBox)
	n.histMet = least(ui.Text("", 12, ui.WeightNormal, ui.ToneMuted), 11)
	n.histBox = ui.VBox(8)
	n.histSec = inspSection(ui.Text("Drive sync history", 11, ui.WeightBold, ui.ToneMuted), n.histMet, n.histBox)
	n.errLbl = ui.Text("Error Detail", 11, ui.WeightBold, ui.ToneMuted)
	n.errText = least(ui.Text("", 12, ui.WeightNormal, ui.ToneText), 11)
	n.errText.Wrap, n.errText.Mono = true, true
	n.errText.ColorFn = func(*ui.Ctx) ui.Color { return errInk }
	errBox := ui.VBox(0, n.errText)
	// The error block stays dark in both themes, as the page's does.
	errBox.Style = ui.Style{Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}, BorderW: 1, Radius: 8, Background: errFill, Border: errLine}
	n.copyErr = ui.NewLinkButton("Copy error", n.copyError)
	n.errSec = inspSection(n.errLbl, n.copyErr, errBox)
	n.verBox = ui.VBox(0)
	n.verSec = inspSection(ui.Text("Copy verification", 11, ui.WeightBold, ui.ToneMuted), nil, n.verBox)
	n.files = n.newFileSection()
	n.vss = n.newVSSSection()
	body := ui.VBox(14, n.diag, n.liveSec, n.verSec, n.histSec, n.vss.sec, n.errSec, n.files.sec)
	n.retry = ui.SecondaryButton("Sync disk now", "", n.syncNow)
	n.primary = primary
	n.d = ui.NewDrawer("Drive Inspector", body, n.retry, n.primary)
	n.d.TitleSize, n.d.TitleMin = 16, 14
	n.d.Width = 440
	n.d.Cross(true).SetHead(n.badge, n.pills)
	n.d.OnClose = func() {
		if h.closed != nil {
			h.closed(n)
		}
	}
	return n
}

// refresh is refreshDriveInspector: the row read again.
func (n *DriveInspector) refresh(r JobRow) {
	n.items = n.j.jobItems(r)
	if len(n.items) == 0 {
		if n.close != nil {
			n.close()
		}
		return
	}
	n.render()
}

func (n *DriveInspector) item() *DriveItem {
	for i := range n.items {
		if n.items[i].Key == n.selected {
			return &n.items[i]
		}
	}
	if len(n.items) == 0 {
		return nil
	}
	n.selected = n.items[0].Key
	return &n.items[0]
}

func (n *DriveInspector) say(text string, bad bool) {
	n.d.SetStatus(text)
	_ = bad
	n.h.relayout()
}

// render is renderDriveInspector.
func (n *DriveInspector) render() {
	it := n.item()
	if it == nil {
		return
	}
	n.d.Title = it.Name + " — Drive Inspector"
	n.badge.Text = it.Badge
	n.badge.Colors = ui.NewChip("", badgeTone[it.Tone]).Colors
	n.d.SetSub(it.Sub)
	n.pills.Children = nil
	for _, x := range n.items {
		x := x
		p := &drivePill{Text: x.Switch, On: x.Key == it.Key}
		if x.Tone == "danger" || x.Tone == "good" {
			p.Tone = x.Tone
		}
		p.Focusable, p.Cursor, p.Label = true, ui.CursorHand, x.Switch
		p.OnClick = func() {
			n.selected = x.Key
			n.files.q = ""
			n.files.filter.SetValue("")
			n.say("", false)
			n.render()
			n.h.showPane()
			n.h.relayout()
		}
		n.pills.Children = append(n.pills.Children, p)
	}
	if it.Kind == "file" {
		n.dTone, n.dTitle.Text, n.dText.Text = PairDiag(*it, n.server)
	} else {
		n.dTone, n.dTitle.Text, n.dText.Text = DriveDiag(*it)
	}
	n.extra.Children = nil
	if it.Disk != nil {
		if lines := ReceiverSide(n.h.rx(), it.Disk.Target, it.Disk.WorkTotal); len(lines) > 0 {
			for _, l := range lines {
				t := least(ui.Text(l, 12, ui.WeightNormal, ui.ToneMuted), 11)
				t.Wrap = true
				if strings.HasPrefix(l, "In the copy:") {
					t.Tooltip = "Data: chunks of the old disk the receiver has written that are not empty. Empty space is never written, so the copy file stays near the data in use, not the disk size."
				}
				n.extra.Children = append(n.extra.Children, t)
			}
		}
	}
	if it.Disk != nil && it.Disk.Forward != nil {
		f := least(ui.Text("Next receiver: "+ForwardText(it.Disk.Forward, n.h.Now()), 12, ui.WeightNormal, ui.ToneMuted), 11)
		if it.Disk.Forward.State == "failed" {
			f.Tone = ui.ToneBad
		}
		f.Wrap, f.Tooltip = true, it.Disk.Forward.Error
		n.extra.Children = append(n.extra.Children, f)
	}
	if it.Kind == "file" && it.Pair != nil && it.Pair.Restored {
		n.extra.Children = append(n.extra.Children, n.seedLine(*it.Pair, it.Pair.State == "running"))
	}
	n.extra.Hidden = len(n.extra.Children) == 0
	n.liveSec.Hidden = it.Live == nil
	if it.Live != nil {
		n.liveT.Text = it.Live.Title
		if n.liveT.Text == "" {
			n.liveT.Text = "Current transfer"
		}
		n.liveBox.Children = []ui.Widget{kvGrid(it.Live.Facts)}
		if it.Live.CurFile != "" {
			path := least(ui.Text(it.Live.CurFile, 12, ui.WeightNormal, ui.ToneText), 11)
			path.Wrap, path.Mono = true, true
			n.liveBox.Gap = 6
			n.liveBox.Children = append(n.liveBox.Children, ui.VBox(2, vLabel("Current file"), path))
		}
	}
	n.verSec.Hidden = true
	if it.Pair != nil {
		dest := "this computer"
		if n.h.dest != nil {
			dest = n.h.dest()
		}
		if v := verifyBox(*it, dest); v != nil {
			n.verBox.Children = []ui.Widget{v}
			n.verSec.Hidden = false
		}
	}
	n.history(*it)
	n.vss.render(it)
	n.errSec.Hidden = it.TechError == ""
	n.errLbl.Text = "Disk Replication Error Detail"
	if it.Kind == "file" {
		n.errLbl.Text = "Shadow Copy Error Detail"
		if it.Waiting > 0 && !postErr.MatchString(it.TechError) {
			n.errLbl.Text = "File Copy Error Detail"
		}
	}
	n.errText.Text = it.TechError
	n.files.render()
	n.retry.Text = "Sync disk now"
	paused := n.h.paused()
	n.retry.Disabled = it.Running || paused
	// Stopping services on a server that doesn't answer helps nobody (rule 719).
	n.primary.Hidden = it.gone() && n.primary.Text == listServices
	if it.Kind == "file" {
		n.retry.Text = "Retry shadow copy"
		if it.gone() {
			n.retry.Text = "Copy again"
		}
		n.retry.Disabled = it.Running || paused || it.Badge == "Paused" || (n.h.vs() != nil && n.h.vs().Running)
	}
}

// listServices is the blue button of Replicate servers' drive details.
const listServices = "List services to stop…"

// gone says that the drive's old server went silent, now or in its last copy.
func (it *DriveItem) gone() bool {
	return it.ErrKind.AllLost() || it.Pair != nil && (rpTime(it.Pair.NoAnswer) != "" || strings.HasPrefix(it.Pair.Error, "The old server stopped answering"))
}

var postErr = regexp.MustCompile(`(?i)^Post\s+"https?:`)

// syncNow is #rpDriveRetry for a disk: a sync round of the row.
func (n *DriveInspector) syncNow() {
	if it := n.item(); it != nil && it.Kind == "file" && it.Pair != nil {
		n.retryShadow(it.Pair.Letter)
		return
	}
	n.say("Starting sync round…", false)
	n.h.sync()
}

// copyError is #rpDriveCopyErr.
func (n *DriveInspector) copyError() {
	txt := n.errText.Text
	if txt == "" || n.h.ctx() == nil || n.h.ctx().Host == nil {
		return
	}
	ok := n.h.ctx().Host.SetClipboardText(txt)
	if ok {
		n.say("Error copied.", false)
		n.copyErr.Text = "Copied"
	} else {
		n.say("Could not copy. Select the text and press Ctrl+C.", true)
	}
	go func() {
		time.Sleep(1600 * time.Millisecond)
		n.h.onUI(func() {
			n.copyErr.Text = "Copy error"
			n.h.relayout()
		})
	}()
}

var driveLetter = regexp.MustCompile(`^([A-Za-z]):(?:\\|/|$)`)

// normDrive is mhNormDriveMatch.
func normDrive(v string) string {
	s := strings.TrimSpace(v)
	switch {
	case s == "":
		return ""
	case driveLetter.MatchString(s):
		return strings.ToUpper(s[:1]) + ":"
	case len(s) == 1 && (s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z':
		return strings.ToUpper(s) + ":"
	case len(s) == 6 && strings.EqualFold(s[:5], "file:"):
		return strings.ToUpper(s[5:]) + ":"
	}
	return strings.ToLower(s)
}

// history is renderDriveInspectorHistory: the job's migration history,
// read once per pass and kept 30 s (10 s when there is none).
func (n *DriveInspector) history(it DriveItem) {
	if n.agent == "" || n.job == "" {
		n.histSec.Hidden = true
		return
	}
	keyParts := []any{n.agent, n.job, n.row}
	for _, x := range n.items {
		keyParts = append(keyParts, x.Key, x.Last)
	}
	b, _ := json.Marshal(keyParts)
	key := string(b)
	if n.hist.key == key && (n.hist.pending || n.h.Now().Before(n.hist.until)) {
		n.paintHistory(n.hist.migration, it)
		return
	}
	if n.hist.key != key {
		n.hist.migration = nil
	}
	n.hist.key, n.hist.pending = key, true
	n.paintHistory(n.hist.migration, it)
	agent, job := n.agent, n.job
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Migration *Migration `json:"migration"`
		}
		err := n.h.api().Get(ctx, "/api/history/migrations?agent="+url.QueryEscape(agent)+"&job="+url.QueryEscape(job), &out)
		n.h.onUI(func() {
			if n.hist.key != key || n.h.current() != n {
				return
			}
			n.hist.pending = false
			n.hist.migration = nil
			if err == nil {
				n.hist.migration = out.Migration
			}
			wait := 10 * time.Second
			if n.hist.migration != nil {
				wait = 30 * time.Second
			}
			n.hist.until = n.h.Now().Add(wait)
			if cur := n.item(); cur != nil {
				n.paintHistory(n.hist.migration, *cur)
			}
			n.h.relayout()
		})
	}()
}

// paintHistory is mhPaintDriveHistory.
func (n *DriveInspector) paintHistory(m *Migration, it DriveItem) {
	n.histBox.Children = nil
	if m == nil {
		n.histSec.Hidden, n.histMet.Text = true, ""
		return
	}
	want := normDrive(it.Key)
	if want == "" {
		want = normDrive(it.Name)
	}
	var sum *HistoryDrive
	for i := range m.Drives {
		d := m.Drives[i]
		if normDrive(d.Key) == want || strings.EqualFold(d.Key, it.Key) || (d.Label != "" && strings.EqualFold(d.Label, it.Name)) {
			sum = &m.Drives[i]
			break
		}
	}
	when := func(ts, empty string) string {
		if rpTime(ts) == "" {
			return empty
		}
		return FmtWhen(ts, n.h.Now(), false)
	}
	var facts [][2]string
	if sum != nil {
		n.histMet.Text = formatCount(sum.SyncCount) + " runs"
		facts = [][2]string{{"Total drive time", MhDur(sum.TotalSeconds)}, {"Initial copy", MhDur(sum.InitialSeconds)}, {"Last pass", MhDur(sum.LastSeconds)}, {"Median delta", MhDur(sum.MedianDeltaSeconds)},
			{"Last sync", when(sum.LastSyncAt, "Never")}}
		// A drive copied as files can have a pass the history has not
		// recorded yet.
		if it.Pair != nil {
			if pass, err := time.Parse(time.RFC3339Nano, it.Pair.LastPass); err == nil && !pass.IsZero() {
				if rec, _ := time.Parse(time.RFC3339Nano, sum.LastSyncAt); pass.After(rec) {
					facts[4][0] = "Last recorded run"
					facts = append(facts, [2]string{"Latest drive pass", when(it.Pair.LastPass, "")})
				}
			}
		}
		facts = append(facts, [2]string{"Failed runs", formatCount(sum.FailedCount)})
	} else {
		n.histMet.Text = formatCount(m.SyncCount) + " job runs"
		facts = [][2]string{{"Total active time", MhDur(m.TotalActiveSeconds)}, {"Last sync", when(m.LastSyncAt, "Never")}}
	}
	n.histBox.Children = append(n.histBox.Children, kvGrid(facts))
	runs := ui.VBox(4)
	for i := len(m.Syncs) - 1; i >= 0 && len(runs.Children) < 6; i-- {
		s := m.Syncs[i]
		var sd *struct {
			Key, Status, StartedAt string
			Seconds                float64
		}
		for _, x := range s.Drives {
			if normDrive(x.Key) == want || strings.EqualFold(x.Key, it.Key) {
				sd = &struct {
					Key, Status, StartedAt string
					Seconds                float64
				}{x.Key, x.Status, x.StartedAt, x.DurationSeconds}
				break
			}
		}
		if sd == nil && sum != nil {
			continue
		}
		status, started, dur := s.Status, s.StartedAt, s.DurationSeconds
		if sd != nil {
			if sd.Status != "" {
				status = sd.Status
			}
			if sd.StartedAt != "" {
				started = sd.StartedAt
			}
			dur = sd.Seconds
		}
		text, tone := MhState(status)
		at := when(started, when(s.FinishedAt, "Never"))
		row := ui.HBox(8, least(ui.Text(at, 12, ui.WeightNormal, ui.ToneText), 11), ui.Spacer(), ui.NewChip(text, mhChip(tone)), least(ui.Text(MhDur(dur), 12, ui.WeightSemibold, ui.ToneText), 11))
		row.Align = ui.AlignCenter
		runs.Children = append(runs.Children, row)
	}
	if len(runs.Children) > 0 {
		n.histBox.Children = append(n.histBox.Children, runs)
	}
	n.histSec.Hidden = false
}

func mhChip(tone string) ui.ChipTone {
	switch tone {
	case "good":
		return ui.ChipGood
	case "warning":
		return ui.ChipWarning
	case "danger", "bad":
		return ui.ChipDanger
	case "active":
		return ui.ChipActive
	}
	return ui.ChipNeutral
}

// ReceiverNow is vmReceiverState: this computer's receiver and the copies
// it takes in.
type ReceiverNow struct {
	Running        bool   `json:"running"`
	ServiceRunning bool   `json:"serviceRunning"`
	Port           int    `json:"port"`
	Folder         string `json:"folder"`
	Transfers      []struct {
		// Peer is the sender's address, Updated when it last sent.
		Peer           string  `json:"peer"`
		Updated        string  `json:"updated"`
		BytesPerSecond float64 `json:"bytesPerSecond"`

		Label    string `json:"label"`
		Target   string `json:"target"`
		State    string `json:"state"`
		Pass     int    `json:"pass"`
		Chunks   int    `json:"chunks"`
		Done     int    `json:"done"`
		FileSize int64  `json:"fileSize"`
		Held     *int64 `json:"held"`
	} `json:"transfers"`
}

// ReceiverSide is rpReceiverSide: what the receiver on this computer is
// doing with a disk's copy, and what the copy holds (rule 212).
func ReceiverSide(r *ReceiverNow, target string, inUse int64) []string {
	name := strings.ToLower(target)
	if r == nil || !r.Running || name == "" {
		return nil
	}
	pick := -1
	for i, x := range r.Transfers {
		t := x.Target
		if t == "" {
			t = x.Label
		}
		if strings.ToLower(t) != name {
			continue
		}
		if pick < 0 || (x.State == "running" && r.Transfers[pick].State != "running") {
			pick = i
		}
	}
	if pick < 0 {
		return nil
	}
	t := r.Transfers[pick]
	var out []string
	if t.State == "running" {
		pct := 0
		if t.Chunks > 0 {
			pct = t.Done * 100 / t.Chunks
		}
		if strings.HasPrefix(t.Label, "Rescanning") {
			out = append(out, fmt.Sprintf("Receiver here: comparing its copy, %d%% (%s of %s chunks)", pct, formatCount(t.Done), formatCount(t.Chunks)))
		} else {
			pass := t.Pass
			if pass == 0 {
				pass = 1
			}
			out = append(out, fmt.Sprintf("Receiver here: writing pass %d, %d%%", pass, pct))
		}
	}
	if t.Held != nil || t.FileSize > 0 {
		var held int64
		if t.Held != nil {
			held = *t.Held
		}
		line := "In the copy: " + BytesShort(float64(held)) + " of data"
		if inUse > 0 {
			pct := held * 100 / inUse
			if pct > 100 {
				pct = 100
			}
			line += fmt.Sprintf(" of about %s in use on the old server (%d%%)", BytesShort(float64(inUse)), pct)
		}
		if t.FileSize > 0 {
			line += "; copy file " + BytesShort(float64(t.FileSize)) + " on this computer"
		}
		out = append(out, line)
	}
	return out
}
