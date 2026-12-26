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
	label := mpStateNames[v.State]
	if label == "" {
		label = v.State
	}
	tone := map[string]ui.ChipTone{"ready": ui.ChipGood, "done": ui.ChipGood, "failed": ui.ChipDanger, "testing": ui.ChipWarning}[v.State]
	switch {
	case rolled:
		label, tone = "Rolled back", ui.ChipWarning
	case v.Method == "offline" && (v.State == "waiting" || v.State == "ready"):
		label = "Copies at cutover"
	}
	return ui.HBox(0, ui.NewChip(label, tone), ui.Spacer())
}

// cutCell is the Cut over column.
func (m *NewMigration) cutCell(v PlanVM) ui.Widget {
	now := m.Now()
	switch {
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
	title := ui.HBox(10, ui.Text(name, 14, ui.WeightBold, ui.ToneText), formHelp(p.Server+" to this Hyper-V host"), ui.Spacer())
	title.Align = ui.AlignCenter
	if m.OpenPlan != nil {
		id := p.ID
		title.Children = append(title.Children, ui.SecondaryButton("Open in Jobs", "", func() { m.OpenPlan(id) }),
			ui.NewLinkButton("Settings, pause and more in Migration plans", func() { m.OpenPlan(id) }))
	}
	m.add(title)
	if p.Blocked != "" {
		m.add(m.alert(p.Blocked))
	}
	tiles := &StatTiles{Tiles: PlanTiles, Counts: map[string]int{}, hover: -1, OnPick: func(k string) {
		if k == m.statusFilter || k == "total" {
			m.statusFilter = ""
		} else {
			m.statusFilter = k
		}
		m.rerender()
	}}
	for _, t := range PlanTiles {
		tiles.Counts[t[0]] = p.Summary.of(t[0])
	}
	m.add(tiles)
	if a := PlanAdvice(*p, m.Now()); a != "" {
		m.add(formHelp(a))
	}
	byWave := map[int][]PlanVM{}
	for _, v := range p.VMs {
		byWave[v.Wave] = append(byWave[v.Wave], v)
	}
	var waves []int
	for w := range byWave {
		waves = append(waves, w)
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
			if mpCanCutOverView(v) == "" {
				ready++
			}
			if v.State == "done" {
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
		head := ui.HBox(10, ui.Text(wt, 13, ui.WeightBold, ui.ToneText), formHelp(note), ui.NewLinkButton("Select the wave", func() {
			for _, v := range byWave[wave] {
				if v.State != "done" {
					m.rowsChosen[v.ID] = true
				}
			}
			m.rerender()
		}), ui.Spacer())
		head.Align = ui.AlignCenter
		sort.SliceStable(vms, func(a, b int) bool { return strings.ToLower(vms[a].Name) < strings.ToLower(vms[b].Name) })
		rows := ui.VBox(0)
		for _, v := range vms {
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
			n := ui.VBox(2, ui.Text(v.Name, 12.5, ui.WeightSemibold, ui.ToneText))
			if v.CopyFolder != "" {
				n.Children = append(n.Children, formHelp(v.CopyFolder))
			}
			n.FixedW = 240
			st := m.statusCell(v)
			st.Base().FixedW = 320
			row := ui.HBox(12, cb, n, st, grow(m.cutCell(v)))
			row.Align = ui.AlignCenter
			row.StyleFn = func(x *ui.Ctx) ui.Style {
				return ui.Style{BorderW: 1, Border: x.Theme.Line, BorderSides: &[4]bool{false, false, true, false}, Padding: ui.Insets{Top: 6, Right: 4, Bottom: 6, Left: 4}}
			}
			rows.Children = append(rows.Children, row)
		}
		m.add(ui.VBox(6, head, rows))
	}
	if shown == 0 {
		r := ui.HBox(6, formHelp("No VMs in this view."), ui.NewLinkButton("Show all", func() { m.statusFilter = ""; m.rerender() }), ui.Spacer())
		r.Align = ui.AlignCenter
		m.add(r)
	}
	m.add(m.statusActions())
	m.renderStatusNav()
}

// alert is a .restore-alert.warning box.
func (m *NewMigration) alert(text string) ui.Widget {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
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
	row := ui.HBox(10, another, m.cutOpen, grow(m.statusMsg))
	row.Align = ui.AlignCenter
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
	if m.statusSticky == "" {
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
	who := ui.Text(strings.Join(names, ", "), 12.5, ui.WeightSemibold, ui.ToneText)
	who.Wrap = true
	text := "Each chosen VM's guest is shut down now, its last changes are copied and the Hyper-V VM is created. The VMware VM is left off so you can roll back by starting it."
	tick := typedAs(ui.NewConfirmTick("I understand "+plural(len(ids), "VM")+" "+nwIt(len(ids), "is", "are")+" shut down and cut over now", nil), p.Name, "Type the migration name to confirm")
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	kids := []ui.Widget{who, formHelp(text)}
	needBox := m.needBox()
	if needBox {
		kids = append(kids, tick)
	}
	kids = append(kids, status)
	run := ui.PrimaryButton("Cut over now", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Cut over "+plural(len(ids), "VM"), ui.VBox(12, kids...), run, cancel).Center(520)
	var closeFn func()
	run.Disabled = needBox
	tick.OnChange = func(on bool) { run.Disabled = !on; m.relayout() }
	cancel.OnClick = func() { closeFn() }
	name := p.Name
	var send func()
	run.OnClick = func() {
		if needBox && !tick.Checked {
			return
		}
		cfmAsk(m.ctx, "Cut over "+plural(len(ids), "VM"), []string{text, cfmNames(names)}, "Cut over now", func() { send() })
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
	closeFn = d.Open(m.ctx)
	m.lastConfirm = &planConfirmUI{tick: tick, run: run}
}
