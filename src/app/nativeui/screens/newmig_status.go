package screens

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Status of New migration (renderNwStatus): the migration just started, its
// counts, each wave's VMs with their state and cutover, Cut over selected
// VMs… and Start another like this.

var mpStateNames = map[string]string{"waiting": "Waiting for its first copy", "copying": "Copying", "ready": "In sync", "testing": "Test VM running", "cutting": "Cutting over", "done": "Cut over", "failed": "Failed"}

// testOff is mpTestOff: a test VM that never started is no test (rule 500).
func (v PlanVM) testOff() bool {
	off, _ := v.Test["notStarted"].(bool)
	return off && v.State == "testing" && !v.testEnding()
}

func (v *PlanVMMore) testOff() bool {
	return v.State == "testing" && v.Test != nil && v.Test.NotStarted && !v.Test.Ending
}

const testEndingText = "Removing the test VM"

// testStartingText is a test whose VM is not made yet.
const testStartingText = "Starting the test VM"

// testEnding is mpTestEnding: End test is removing the test VM now.
func (v PlanVM) testEnding() bool {
	on, _ := v.Test["ending"].(bool)
	return on && v.State == "testing"
}

func (v *PlanVMMore) testEnding() bool {
	return v.State == "testing" && v.Test != nil && v.Test.Ending
}

// isRolledBack is mpRolledBack.
func (v PlanVM) isRolledBack() bool { return v.RolledBack != nil && !when(v.RolledBack.Again) }

// allTestsMaking is whether every VM under test still has its test VM made.
func allTestsMaking(vms []PlanVM) bool {
	for _, v := range vms {
		if v.State == "testing" && v.Test != nil {
			return false
		}
	}
	return true
}

func anyTestOff(vms []PlanVM) bool {
	for _, v := range vms {
		if v.testOff() {
			return true
		}
	}
	return false
}

// mpStateText is mpStateText.
func mpStateText(state string, testOff, blocked bool) string {
	if blocked && state == "ready" {
		return "Not copying" // its plan can't copy now (rule 502)
	}
	if testOff {
		return "Test VM did not start"
	}
	if t := mpStateNames[state]; t != "" {
		return t
	}
	return state
}

// statusPlan is nwPlan.
func (m *NewMigration) statusPlan() *Plan {
	if m.plans == nil {
		return nil
	}
	for i := range m.plans.Plans {
		if m.plans.Plans[i].ID == m.planID {
			return &m.plans.Plans[i]
		}
	}
	return nil
}

// mpCanCutOverView is mpCanCutOverView: why a VM can't be cut over, or "".
func mpCanCutOverView(v PlanVM) string {
	switch {
	case v.isRolledBack():
		return v.RolledBack.cutWhy()
	case v.State == "done":
		return "already cut over"
	case v.State == "testing":
		return "a test VM is running"
	case v.State == "cutting":
		return "being cut over"
	case !v.Seeded && v.Method != "offline":
		return "its first copy has not finished"
	}
	return ""
}

// chosenRows is nwChosen.
func (m *NewMigration) chosenRows() []PlanVM {
	p := m.statusPlan()
	if p == nil {
		return nil
	}
	var out []PlanVM
	for _, v := range p.VMs {
		if m.rowsChosen[v.ID] {
			out = append(out, v)
		}
	}
	return out
}

// cutWhy is nwCutWhy before the confirmation.
func (m *NewMigration) cutWhy() string {
	if m.statusPlan() == nil {
		return "No migration open."
	}
	list := m.chosenRows()
	if len(list) == 0 {
		return "Select the VMs to cut over."
	}
	for _, v := range list {
		if why := mpCanCutOverView(v); why != "" {
			return v.Name + ": " + why + "."
		}
	}
	return ""
}

// statusCell is mpStateCell's chip, or the live step with its bar.
func (m *NewMigration) statusCell(v PlanVM) ui.Widget {
	if st := LiveStep(JobRow{Live: v.Live}); st != nil {
		pct := st.Pct
		if st.Busy {
			pct = 0
		}
		kids := []ui.Widget{ui.Text(st.Text, 12, ui.WeightSemibold, ui.ToneText), &progressBar{Pct: pct, Known: !st.Busy}}
		if len(st.Bits) > 0 {
			kids = append(kids, formHelp(strings.Join(st.Bits, " · ")))
		}
		return ui.VBox(3, kids...)
	}
	rolled := v.RolledBack != nil && !when(v.RolledBack.Again)
	p := m.statusPlan()
	label := mpStateText(v.State, v.testOff(), p != nil && p.Blocked != "")
	awaits := v.State == "ready" && v.awaitsSync()
	if awaits {
		label = awaitsSyncText
	}
	if v.testEnding() {
		label = testEndingText
	} else if v.State == "testing" && v.Test == nil {
		label = testStartingText
	} else if v.State == "failed" && cutNotStarted(v.Error) {
		label = "Cutover did not start"
	} else if v.State == "failed" && v.CutoverWhy != "" && v.CutoverWhy == v.Error {
		label = cutStoppedText
	}
	tone := map[string]ui.ChipTone{"ready": ui.ChipGood, "done": ui.ChipGood, "failed": ui.ChipDanger, "testing": ui.ChipWarning}[v.State]
	switch {
	case rolled && v.RolledBack.half() && !v.rolling:
		label, tone = halfBackText, ui.ChipDanger
	case rolled && v.RolledBack.half():
		label, tone = "Rolling back", ui.ChipWarning
	case rolled:
		label, tone = "Rolled back", ui.ChipWarning
	case v.Method == "offline" && (v.State == "waiting" || v.State == "ready"):
		label = "Copies at cutover"
	case awaits:
		tone = ui.ChipWarning
	}
	return ui.HBox(0, ui.NewChip(label, tone), ui.Spacer())
}

// cutCell is the Cut over column.
func (m *NewMigration) cutCell(v PlanVM) ui.Widget {
	now := m.Now()
	switch {
	case v.isRolledBack():
		t := "Rolled back "
		if v.RolledBack.half() {
			t = "Partly rolled back "
		}
		return formHelp(strings.TrimSpace(t + FmtWhen(v.RolledBack.At, now, false)))
	case v.State == "done":
		t := "Cut over"
		if w := FmtWhen(v.CutOver, now, false); w != "" {
			t = "Cut over " + w
		}
		return ui.Text(t, 12.5, ui.WeightNormal, ui.ToneText)
	case FmtWhen(v.CutoverAt, now, false) != "":
		return ui.HBox(0, ui.NewChip("Cutover at "+FmtWhen(v.CutoverAt, now, false), ui.ChipWarning), ui.Spacer())
	case v.Seeded:
		return formHelp("Ready when you are")
	case v.Method == "offline":
		return formHelp("Copied at cutover")
	}
	return formHelp("After its first copy")
}

// openStatus shows a running migration's Status step (data-nw-open).
func (m *NewMigration) openStatus(id string) {
	m.planID, m.statusKind, m.stepSaid = id, "plan", [5]string{}
	m.step, m.reached = 5, 5
	m.rowsChosen, m.statusSticky, m.waveScroll = map[string]bool{}, "", nil
	m.load(true)
	m.rerender()
}

// StatusRead draws the Status step again when what Jobs reads of its plan
// has changed.
func (m *NewMigration) StatusRead() {
	if m.step != 5 || m.statusKind == "servers" || m.ctx == nil {
		return
	}
	if m.signature() != m.sig {
		m.render()
		m.relayout()
	} else {
		m.renderNav()
		m.renderStatusNav()
	}
}

// renderStatus is renderNwStatus and renderNwStatusBody for a plan.
func (m *NewMigration) renderStatus() {
	if m.errText != "" {
		l := formHelp(m.errText)
		l.Tone = ui.ToneBad
		m.add(l)
	}
	p := m.statusPlan()
	if p == nil {
		t := "Loading…"
		if m.plans != nil {
			t = "This migration is no longer listed. It may have been deleted in Migration plans."
		}
		m.add(formHelp(t))
		m.add(m.statusActions())
		return
	}
	name := p.Name
	if p.Paused {
		name += " (paused)"
	}
	var tools []ui.Widget
	id := p.ID
	if m.OpenJobs != nil {
		b := ui.SecondaryButton("Open in Jobs", "", func() { m.OpenJobs(id, "", "") })
		b.Tooltip = "Monitor this migration in Jobs"
		tools = append(tools, b)
	}
	if m.OpenPlan != nil {
		tools = append(tools, ui.NewLinkButton("Settings, pause and more in Migration plans", func() { m.OpenPlan(id) }))
	}
	to := "this Hyper-V host"
	if s := p.Settings; s.RemoteHost != "" {
		if to = "Hyper-V host " + s.Node; s.Node == "" {
			to = "Hyper-V host " + s.RemoteHost
		}
	}
	title := ui.HBox(8.4, append([]ui.Widget{ui.Text(name, 15, ui.WeightBold, ui.ToneText), formHelp(p.Server + " to " + to), ui.Spacer()}, tools...)...)
	title.Align = ui.AlignCenter
	head := ui.VBox(0, title)
	blocked := p.Blocked
	if blocked == "" && m.plans.Blocked != "" {
		blocked = "Waiting: " + m.plans.Blocked
	}
	if blocked != "" {
		head.Children = append(head.Children, mvTopPx(5.6, m.alert(blocked)))
	}
	tiles := &StatTiles{Tiles: planTilesFor(p.Summary), Counts: map[string]int{}, hover: -1, Tips: map[string]string{}, Pressed: m.statusFilter, OnPick: func(k string) {
		if k == m.statusFilter || k == "total" {
			m.statusFilter = ""
		} else {
			m.statusFilter = k
		}
		m.rerender()
	}}
	for _, t := range PlanTiles {
		tiles.Counts[t[0]] = p.Summary.of(t[0])
		tiles.Tips[t[0]] = "Show " + strings.ToLower(t[1]) + " VMs"
		if t[0] == "failed" && p.Summary.failedWord() != t[1] {
			tiles.Tips[t[0]] = "Show the VMs whose cutover stopped, did not start or failed"
		}
	}
	tiles.Tips["total"] = "Show every VM"
	head.Children = append(head.Children, mvTopPx(5.6, tiles))
	if a := PlanAdvice(*p, m.Now()); a != "" {
		head.Children = append(head.Children, mvTopPx(2.8, formHelp(a)))
	}
	byWave := map[int][]PlanVM{}
	for _, v := range p.VMs {
		byWave[v.Wave] = append(byWave[v.Wave], v)
	}
	var waves []int
	for w := range byWave {
		waves = append(waves, w)
	}
	// A tick from before its cutover would hold back the next cutover.
	for _, v := range p.VMs {
		if v.State == "done" {
			delete(m.rowsChosen, v.ID)
		}
	}
	sort.Ints(waves)
	shown := 0
	for _, w := range waves {
		all := byWave[w]
		var vms []PlanVM
		for _, v := range all {
			if PlanMatches(v, m.statusFilter) {
				vms = append(vms, v)
			}
		}
		if len(vms) == 0 {
			continue
		}
		shown++
		ready, done := 0, 0
		for _, v := range all {
			if mpCanCutOverView(v) == "" && !v.awaitsSync() {
				ready++
			}
			if v.State == "done" && !v.isRolledBack() && !v.rolling {
				done++
			}
		}
		wt := "VMs"
		if w > 0 {
			wt = "Wave " + strconv.Itoa(w)
		}
		note := strconv.Itoa(done) + " of " + strconv.Itoa(len(all)) + " cut over"
		if ready > 0 && done < len(all) {
			note += " · " + strconv.Itoa(ready) + " ready to cut over"
		}
		wave := w
		wh := ui.HBox(8.4, ui.Text(wt, 14, ui.WeightBold, ui.ToneText), formHelp(note), ui.NewLinkButton("Select the wave", func() {
			for _, v := range byWave[wave] {
				if v.State != "done" {
					m.rowsChosen[v.ID] = true
				}
			}
			m.rerender()
		}), ui.Spacer())
		wh.Align = ui.AlignCenter
		sort.SliceStable(vms, func(a, b int) bool { return strings.ToLower(vms[a].Name) < strings.ToLower(vms[b].Name) })
		rows := ui.VBox(0)
		for i, v := range vms {
			rows.Children = append(rows.Children, m.statusRow(p.ID, v, i == len(vms)-1))
		}
		head.Children = append(head.Children, mvTopPx(9, wh), mvTopPx(8, m.waveBox(w, rows)))
	}
	if shown == 0 {
		r := ui.HBox(4, formHelp("No VMs in this view."), ui.NewLinkButton("Show all", func() { m.statusFilter = ""; m.rerender() }), ui.Spacer())
		r.Align = ui.AlignCenter
		head.Children = append(head.Children, mvTopPx(8, r))
	}
	m.add(head, m.statusActions())
	m.renderStatusNav()
}

// waveBox is a wave's .vm-table-wrap: bordered, 360 px at most, and
// scrolling where it was after a redraw.
func (m *NewMigration) waveBox(w int, rows ui.Widget) ui.Widget {
	sc := ui.NewScroll(rows)
	sc.MaxH = 358
	if m.waveScroll == nil {
		m.waveScroll = map[int]*ui.Scroll{}
	}
	if old := m.waveScroll[w]; old != nil {
		sc.Offset = old.Offset
	}
	m.waveScroll[w] = sc
	b := ui.VBox(0, sc)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 10, Padding: ui.Uniform(1)}
	}
	return b
}

// statusRow is one VM of a wave: its tick box, name and copy folder, state
// and cutover, the last three sharing the width.
func (m *NewMigration) statusRow(plan string, v PlanVM, last bool) ui.Widget {
	id := v.ID
	cb := ui.NewCheckbox("", m.rowsChosen[id], func(on bool) {
		if on {
			m.rowsChosen[id] = true
		} else {
			delete(m.rowsChosen, id)
		}
		m.renderStatusNav()
	})
	cb.Label = "Select " + v.Name
	if v.State == "done" {
		cb.Disabled, cb.Tooltip = true, v.Name+": "+mpCanCutOverView(v)+"."
	}
	n := ui.VBox(1, paneInk(v.Name, 12, ui.WeightBold, "#23334b"))
	if v.CopyFolder != "" {
		n.Children = append(n.Children, formHelp(v.CopyFolder))
	}
	var st ui.Widget
	var under []ui.Widget
	if m.PlanVMState != nil && m.ctx != nil {
		st, under = m.PlanVMState(m.ctx, plan, id)
	}
	if st == nil {
		st = m.statusCell(v)
	}
	cut := ui.VBox(6, append([]ui.Widget{m.cutCell(v)}, under...)...)
	cell := func(w ui.Widget) ui.Widget {
		b := ui.VBox(0, w)
		b.Style.Padding = ui.Insets{Top: 3.5, Right: 5.6, Bottom: 3.5, Left: 5.6}
		return b
	}
	cols := newEqualCols(3, 0)
	cols.Top = true
	cols.Children = []ui.Widget{cell(n), cell(st), cell(cut)}
	tick := cell(cb)
	tick.Base().FixedW = 34
	row := ui.HBox(0, tick, grow(cols))
	row.Align = ui.AlignStart
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		if last {
			return ui.Style{}
		}
		return ui.Style{BorderW: 1, Border: x.Theme.Line, BorderSides: ui.Sides(false, false, true, false)}
	}
	return row
}

// alert is a .restore-alert.warning box.
func (m *NewMigration) alert(text string) ui.Widget {
	l := bodyText(text, 12, ui.WeightNormal, "#74551f")
	nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{l}
	return nb
}

// statusActions is .nw-status-actions: Start another like this, Cut over
// selected VMs… and the status line.
func (m *NewMigration) statusActions() ui.Widget {
	another := ui.SecondaryButton("Start another like this", "", m.startAnother)
	another.Tooltip = "Start a new migration with the same target, way, folders, networks and options; you choose what to move"
	m.cutOpen = ui.PrimaryButton("Cut over selected VMs…", m.openCut)
	m.statusMsg = formHelp("")
	row := ui.HBox(7, another, m.cutOpen, grow(m.statusMsg))
	row.Align = ui.AlignCenter
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 5.6}}
	}
	return row
}

// renderStatusNav is nwSyncCut's button and line.
func (m *NewMigration) renderStatusNav() {
	if m.cutOpen == nil {
		return
	}
	pre := m.cutWhy()
	m.cutOpen.Disabled = m.busy || pre != ""
	m.cutOpen.Tooltip = pre
	said, bad := "", false
	if m.PlanSaid != nil {
		said, bad = m.PlanSaid()
	}
	if said != "" && m.statusSticky == "" {
		m.statusMsg.Text, m.statusMsg.Tone = said, ui.ToneMuted
		if bad {
			m.statusMsg.Tone = ui.ToneBad
		}
	} else if m.statusSticky == "" {
		m.statusMsg.Text, m.statusMsg.Tone = pre, ui.ToneMuted
	} else {
		m.statusMsg.Text, m.statusMsg.Tone = m.statusSticky, ui.ToneBad
	}
	m.relayout()
}

// startAnother is nwStartAnother: back to What with the same source,
// target, way, folders, network map and options.
func (m *NewMigration) startAnother() {
	m.step, m.reached = 0, 0
	m.picks, m.methods, m.sizes, m.filter = map[string]bool{}, map[string]string{}, map[string]*VMSize{}, ""
	if m.cx != nil {
		// The scripts, DNS choices and address rules stay, what is typed per VM goes.
		m.cx.VMs, m.cx.DNS.Approved = map[string]*CxVM{}, map[string]string{}
	}
	m.waves, m.cut, m.waveMode, m.startMode, m.startAt = map[string]int{}, map[int]*nwCut{}, "", "now", ""
	m.name, m.confirmed, m.confirmedFor, m.planID, m.busy, m.errText = "", false, "", "", false, ""
	m.statusFilter, m.recheckedAt, m.rowsChosen, m.statusSticky = "", "", map[string]bool{}, ""
	m.rdm, m.rdmAgent, m.dry = map[string]*nwRdm{}, nil, DryRun{}
	m.draftSent = ""
	m.rerender()
	m.scroll.Offset = 0
}

// openCut is #nwActForm in vm mode as a right-side drawer: the chosen VMs,
// what a cutover does, the tick box (rule 55) and Cut over now.
func (m *NewMigration) openCut() {
	p := m.statusPlan()
	if m.ctx == nil || p == nil || m.cutWhy() != "" {
		return
	}
	list := m.chosenRows()
	var ids, names []string
	for _, v := range list {
		ids, names = append(ids, v.ID), append(names, v.Name)
	}
	text := "Each chosen VM's guest is shut down now, its last changes are copied and the Hyper-V VM is created. The old VM is left off so you can roll back by starting it."
	say, off := formHelp(text), []string(nil)
	tick := typedAs(ui.NewConfirmTick("I understand the selected VMs are shut down and cut over now", nil), p.Name, "Type the migration name to confirm")
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	kids := []ui.Widget{actWho(strings.Join(names, ", ")), say}
	needBox := m.needBox()
	tick.Hidden = !needBox
	why := actWhy()
	if needBox {
		why.Text = nwCutTick
	}
	run := ui.PrimaryButton("Cut over now", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Cut over "+plural(len(ids), "VM"), ui.VBox(8, kids...), run, cancel).Center(520).KeepConfirm(tick, why, status)
	var closeFn func()
	run.Disabled = needBox
	tick.OnChange = func(on bool) {
		run.Disabled, why.Text = !on, ""
		if !on {
			why.Text = nwCutTick
		}
		m.relayout()
	}
	cancel.OnClick = func() { closeFn() }
	name := p.Name
	var send func()
	run.OnClick = func() {
		if needBox && !tick.Checked {
			return
		}
		cfmAsk(m.ctx, "Cut over "+plural(len(ids), "VM"), cutParas(append(append([]string{text}, off...), cfmNames(names))...), "Cut over now", func() { send() })
	}
	send = func() {
		run.Disabled, m.busy = true, true
		d.SetStatus("Working…")
		m.renderStatusNav()
		api := m.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, "/api/plans", map[string]any{"action": "cutover", "id": m.planID, "vmIds": ids, "at": "now", "confirm": name}, nil)
			m.post(func() {
				m.busy = false
				d.SetStatus("")
				if err != nil {
					status.Text = err.Error()
					run.Disabled = false
					m.renderStatusNav()
					return
				}
				m.rowsChosen = map[string]bool{}
				closeFn()
				m.rerender()
			})
			m.load(true)
		}()
	}
	closed := false
	d.OnClose = func() { closed = true }
	closeFn = d.Open(m.ctx)
	held := cutPausedNow(p, list)
	off, say.Text = held, strings.TrimSpace(text+" "+strings.Join(held, " "))
	readCutNotes(m.api, m.post, ids, func() bool { return !closed }, func(t []string) {
		t = append(t[:len(t):len(t)], held...)
		off, say.Text = t, strings.TrimSpace(text+" "+strings.Join(t, " "))
		m.relayout()
	})
	if needBox {
		m.ctx.Focus(tick) // the page's dialogs open on their tick box
	}
	m.lastConfirm = &planConfirmUI{tick: tick, run: run}
}

// cutPausedNow is nwCutPaused: Cut over now resumes a paused VM, so the window
// says it as the ones in Jobs do.
func cutPausedNow(p *Plan, list []PlanVM) []string {
	var names []string
	for _, v := range list {
		if p.Paused || v.Paused {
			names = append(names, v.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return []string{"Paused: " + sixNames(names) + ". Cut over now resumes " + themOrIt(len(names)) + " by itself."}
}

// nwCutTick is what the open window still waits for.
const nwCutTick = `Tick "I understand" to cut over the selected VMs.`

// actWho is #nwActWho: the names an action applies to, a paragraph.
func actWho(names string) ui.Widget {
	b := ui.VBox(0, formHelp(names))
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		em := x.FzSize(12, 10.5)
		return ui.Style{Padding: ui.Insets{Top: em, Bottom: em}}
	}
	return b
}

// actWhy is .fv-why: what an open window still waits for.
func actWhy() *ui.Label {
	l := bodyText("", 14, ui.WeightNormal, "#7a5410")
	l.MinLines = 1
	return l
}
