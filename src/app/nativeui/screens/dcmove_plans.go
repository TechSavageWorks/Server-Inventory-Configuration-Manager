package screens

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The saved plans (renderDcPlans): one card per plan with its phases and
// steps, the checks, the last domain check, the passwords the next phase
// needs, the phase buttons, Stop, the schedule, Roll back, the guide, Open
// in Jobs, Change settings and Delete this plan….

var dcPhaseWarn = map[string]string{
	"build":   "The new server may be joined to the domain and restarts once when it is promoted. Nothing changes on the old DC.",
	"cutover": "The FSMO roles move to the new DC, the new PDC emulator takes its time from the source chosen, and DHCP and the other DCs are pointed at the new DC if chosen. Roll back puts all of it back.",
	"retire":  "The old DC is demoted and restarts as a member server (or, when it is dead, its records are removed from the directory). After this, Roll back is no longer one click.",
}

var dcPhaseWarnKind = map[string]map[string]string{
	"add":    {"build": "The new server may be joined to the domain and restarts once when it is promoted. Nothing else in the domain changes."},
	"forest": {"build": "The server becomes the first domain controller of a new forest and restarts once. Its local accounts other than the built-in Administrator are removed, and it then answers DNS for the new domain."},
}

// planPasswords is dcPlanPasswords: the passwords the next phase needs
// that this application does not hold.
func (d *DomainControllers) planPasswords(p *DcPlan, next string) [][2]string {
	s := d.state
	var need [][2]string
	if p.User != "" && s.User != p.User {
		need = append(need, [2]string{"password", "Password for " + p.User})
	}
	if !s.phaseDone(p, "build") && !s.HasDSRM {
		what := "DC"
		if dcKindOf(p) == "forest" {
			what = "forest"
		}
		need = append(need, [2]string{"dsrm", "Directory Services Restore Mode password for the new " + what})
	}
	if next == "retire" && !p.Settings.OldDead && !s.HasLocal {
		need = append(need, [2]string{"localAdmin", "New local Administrator password for the old server (after demotion)"})
	}
	return need
}

func (d *DomainControllers) setPlanStatus(id string) func(string, bool) {
	return func(s string, bad bool) {
		d.planStatus[id], d.planStatusBad[id] = s, bad
		d.plansSig = ""
	}
}

// passField keeps a plan's password box across redraws.
func (d *DomainControllers) passField(id, key string) *ui.TextField {
	m := d.planInputs[id]
	if m == nil {
		m = map[string]*ui.TextField{}
		d.planInputs[id] = m
	}
	f := m[key]
	if f == nil {
		f = formInput("", 0)
		f.Password = true
		m[key] = f
	}
	return f
}

// renderPlans redraws the plan cards when anything they show changed.
func (d *DomainControllers) renderPlans() {
	s := d.state
	sig, _ := json.Marshal([]any{s.Plans, s.Running, s.Ready, s.Checks, s.Rollback, s.Guide, s.User, s.HasDSRM, s.HasLocal, s.HasNewLocal, ui.ConfirmStyle, d.planStatus, d.schedPhase, d.rbNew})
	if string(sig) == d.plansSig {
		return
	}
	d.plansSig = string(sig)
	d.plans.Children = nil
	d.cards = map[string]ui.Widget{}
	for i := range s.Plans {
		c := d.planCard(&s.Plans[i])
		d.cards[s.Plans[i].ID] = c
		d.plans.Children = append(d.plans.Children, c)
	}
	d.plans.Hidden = len(s.Plans) == 0
}

func (d *DomainControllers) planCard(p *DcPlan) ui.Widget {
	s := d.state
	running := s.Running[p.ID]
	next := s.nextPhase(p)
	kind := dcKindOf(p)
	var what string
	switch kind {
	case "forest":
		what = " New forest " + p.Settings.DomainName + " (" + p.Settings.NetBIOSName + ") on " + p.Target + "."
	case "add":
		dom := "the domain"
		if p.Old != nil && p.Old.Domain != "" {
			dom = p.Old.Domain
		}
		what = " Add " + p.Target + " to " + dom + ", read through " + p.Source + "."
	default:
		what = " " + p.Source + " to " + p.Target + "."
	}
	what += " Wave " + strconv.Itoa(p.Wave) + "."
	if p.Schedule != nil && when(p.Schedule.At) {
		what += " " + s.phaseName(p, p.Schedule.Phase) + " is scheduled for " + FmtWhen(p.Schedule.At, d.Now(), false) + "."
	}
	sub := formHelp(what)
	sub.Wrap = true
	kids := []ui.Widget{planTitle(p.Name, sub)}

	// The phases and their steps.
	phases := newEqualCols(len(s.phasesOf(p)), 5.6)
	phases.Stretch = true
	for _, ph := range s.phasesOf(p) {
		head := bodyText(s.phaseName(p, ph), 12, ui.WeightBold, "#52647c")
		list := ui.VBox(2.8)
		for _, id := range s.PhaseSteps[ph] {
			st, ok := p.Steps[id]
			if !ok {
				st = DcStep{State: "pending"}
			}
			if kind != "replace" && st.State == "skipped" {
				continue
			}
			tone := ui.ChipNeutral
			switch st.State {
			case "done":
				tone = ui.ChipGood
			case "failed":
				tone = ui.ChipDanger
			case "running":
				tone = ui.ChipWarning
			}
			txt := dcStepStateText[st.State]
			if txt == "" {
				txt = st.State
			}
			row := ui.HBox(4.2, ui.NewChip(txt, tone), bodyText(s.stepName(p, id), 12, ui.WeightNormal, "#52647c"))
			row.Align = ui.AlignCenter
			item := ui.VBox(2, row)
			if st.Message != "" {
				ink := vmNoteInk
				if st.State == "failed" {
					ink = mpErrInk
				}
				item.Children = append(item.Children, inkErrLine(st.Message, ink))
			}
			list.Children = append(list.Children, item)
		}
		box := ui.VBox(2.8, head, list)
		cur := ph == next
		box.StyleFn = func(x *ui.Ctx) ui.Style {
			line := x.Theme.Themed(ui.Hex("#d9e1ec"), ui.TwinFill)
			if cur {
				line = x.Theme.Themed(ui.Hex("#7aa7e8"), ui.TwinFill)
			}
			return ui.Style{BorderW: 1, Border: line, Radius: 8, Padding: ui.Uniform(6.6)}
		}
		phases.Children = append(phases.Children, box)
	}
	kids = append(kids, phases)

	// The checks: a summary that opens them in a right-side drawer (rule 330).
	// One that blocks the next phase shows them under it from the start.
	if checks := s.Checks[p.ID]; len(checks) > 0 {
		nb := 0
		for _, c := range checks {
			if c.Severity == "blocker" {
				nb++
			}
		}
		text := plural(len(checks), "note") + " from the checks"
		if nb > 0 {
			text = plural(nb, "thing") + " to fix before the next phase"
		}
		list := checks
		title := p.Name + ": checks"
		open := nb > 0 && !d.checksShut[p.ID]
		id := p.ID
		line := boldFold(text, 12, "#52647c", func() {
			if !open {
				d.openFindings(title, list)
				return
			}
			if d.checksShut == nil {
				d.checksShut = map[string]bool{}
			}
			d.checksShut[id] = true
			d.plansSig = ""
			d.renderPlans()
			d.relayout()
		})
		line.Opened = open
		kids = append(kids, ui.HBox(0, line, ui.Spacer()))
		if open {
			for _, f := range list {
				kids = append(kids, d.findingRow(f))
			}
		}
	}
	if len(p.Health) > 0 {
		var parts []string
		for _, h := range p.Health {
			n := strings.Split(h.DC, ".")[0]
			bad := false
			for _, f := range h.Findings {
				if f.Severity == "blocker" {
					bad = true
				}
			}
			switch {
			case h.Error != "":
				n += " (could not be reached)"
			case bad:
				n += " (problems)"
			default:
				n += " (healthy)"
			}
			parts = append(parts, n)
		}
		hl := formHelp("Domain checked " + FmtWhen(p.Health[0].CheckedAt, d.Now(), false) + ": " + strings.Join(parts, ", ") + ".")
		hl.Wrap = true
		kids = append(kids, hl)
	}
	if ready := s.Ready[p.ID]; ready != "" && running == "" {
		kids = append(kids, warnAlert(ready))
	}
	if next != "" {
		if need := d.planPasswords(p, next); len(need) > 0 {
			var cols []ui.Widget
			for _, n := range need {
				cols = append(cols, ui.VBox(4, dcLabel(n[1]), d.passField(p.ID, n[0])))
			}
			for len(cols)%3 != 0 {
				cols = append(cols, ui.Spacer())
			}
			for i := 0; i < len(cols); i += 3 {
				kids = append(kids, dcThree(cols[i:i+3]...))
			}
		}
	}

	// The phase buttons and Stop.
	busy := running != ""
	acts := ui.HBox(8)
	acts.Wrap = true
	btn := func(b *ui.Button, off bool, tip string) {
		b.Disabled = off
		if off {
			b.Tooltip = tip
		}
		acts.Children = append(acts.Children, b)
	}
	checkText := "Check the domain"
	if kind == "forest" {
		checkText = "Check the server"
	}
	btn(ui.SecondaryButton(checkText, "", func() { d.doCheck(p) }), busy, "A step is running.")
	for _, ph := range s.phasesOf(p) {
		ph := ph
		mk := ui.SecondaryButton
		var b *ui.Button
		if ph == next {
			b = ui.PrimaryButton(s.phaseName(p, ph), func() { d.doRun(p, ph) })
		} else {
			b = mk(s.phaseName(p, ph), "", func() { d.doRun(p, ph) })
		}
		tip := "A step is running."
		if !busy && ph != next {
			tip = "Waits for the earlier phase."
			if s.phaseDone(p, ph) {
				tip = "Done."
			}
		}
		btn(b, busy || ph != next, tip)
	}
	stop := ui.SecondaryButton("Stop", "", func() { d.post("stop", map[string]any{"id": p.ID}, d.setPlanStatus(p.ID), nil) })
	stop.Kind = ui.BtnDanger
	btn(stop, !busy, "Nothing is running.")
	kids = []ui.Widget{ui.VBox(4.2, kids...), acts}
	if t := d.planStatus[p.ID]; t != "" {
		tone := ui.ToneMuted
		if d.planStatusBad[p.ID] {
			tone = ui.ToneBad
		}
		kids = append(kids, d.longLine(t, tone))
	}

	// Schedule (replace only).
	if kind == "replace" {
		ph := d.schedPhase[p.ID]
		if ph == "" {
			ph = "cutover"
			if next == "retire" {
				ph = "retire"
			}
		}
		sel := ui.NewSelect([]ui.Option{{Value: "cutover", Text: "Move the roles"}, {Value: "retire", Text: "Retire the old DC"}}, ph, func(v string) {
			d.schedPhase[p.ID] = v
			d.render()
			d.relayout()
		})
		sel.PageLook, sel.Label = true, "Step to schedule"
		at := d.passField(p.ID, "schedAt")
		at.Password = false
		asWhen(at)
		at.FixedW = 180
		sb := ui.SecondaryButton("Schedule", "", func() { d.doSchedule(p, sel.Value, at.Value) })
		sb.Disabled = busy || next == "" || next == "build"
		cb := ui.SecondaryButton("Clear schedule", "", func() {
			d.post("schedule", map[string]any{"id": p.ID, "phase": "", "at": ""}, d.setPlanStatus(p.ID), nil)
		})
		cb.Disabled = p.Schedule == nil
		row := ui.HBox(8, sel, at, sb, cb, ui.Spacer())
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}

	// Roll back (not for a new forest).
	rbWhy, hasWhy := s.Rollback[p.ID]
	_ = hasWhy
	if kind != "forest" {
		off := busy || rbWhy != ""
		row := ui.HBox(8)
		row.Align, row.Wrap = ui.AlignStart, true
		if kind != "add" {
			cbx := ui.NewCheckbox("Also demote the new DC", d.rbNew[p.ID], func(on bool) { d.rbNew[p.ID] = on })
			cbx.Disabled, cbx.ColorFn = off, quietInk
			row.Children = append(row.Children, under8(cbx))
		}
		rp := d.passField(p.ID, "rbPass")
		rp.Disabled = off
		rp.FixedW = 198
		row.Children = append(row.Children, under8(ui.VBox(4, dcLabel("Its new local Administrator password"), rp)))
		text := "Roll back…"
		if kind == "add" {
			text = "Roll back (demote the new DC)…"
		}
		rbb := ui.SecondaryButton(text, "", func() { d.doRollback(p) })
		rbb.Kind = ui.BtnDanger
		rbb.Disabled = off
		if rbWhy != "" {
			rbb.Tooltip = rbWhy
		}
		row.Children = append(row.Children, rbb)
		kids = append(kids, row)
	}
	if rbWhy != "" {
		w := formHelp(rbWhy)
		w.Wrap = true
		kids = append(kids, w)
	}
	if guide := s.Guide[p.ID]; len(guide) > 0 {
		show := rbWhy != "" || kind == "add"
		if kind == "forest" {
			st := p.Steps["forest"].State
			show = st == "done" || st == "failed"
		}
		if show {
			title := "How to go back after the old DC is retired"
			switch kind {
			case "forest":
				title = "How to remove the forest again"
			case "add":
				title = "What Roll back does"
			}
			g := guide
			kids = append(kids, ui.HBox(0, foldText(title, 12, false, "#52647c", func() { d.openGuide(title, g) }), ui.Spacer()))
		}
	}
	if p.Note != "" {
		kids = append(kids, inkErrLine(p.Note, vmNoteInk))
	}
	links := ui.HBox(12)
	links.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 4 * x.Sp(), Left: 8 * x.Sp()}}
	}
	if d.OpenJobs != nil {
		links.Children = append(links.Children, ui.NewLinkButton("Open in Jobs", func() { d.OpenJobs("task:dc:" + p.ID) }))
	}
	ed := ui.NewLinkButton("Change settings", func() { d.doEdit(p) })
	ed.Disabled = busy
	del := ui.NewLinkButton("Delete this plan…", func() { d.doDelete(p) })
	del.Disabled = busy
	links.Children = append(links.Children, ed, del, ui.Spacer())
	kids = append(kids, links)

	return cardLook(ui.VBox(8, kids...))
}

// openFindings shows a plan's checks in a right-side drawer (the page's
// dc-checks fold, rule 330).
func (d *DomainControllers) openFindings(title string, list []DcFinding) {
	if d.ctx == nil {
		return
	}
	box := ui.VBox(10)
	for _, f := range list {
		box.Children = append(box.Children, d.findingRow(f))
	}
	dr := ui.NewDrawer(title, box)
	dr.Width = ui.DrawerDefault
	dr.Open(d.ctx)
}

func (d *DomainControllers) openGuide(title string, steps []string) {
	if d.ctx == nil {
		return
	}
	box := ui.VBox(8)
	for i, g := range steps {
		l := ui.Text(strconv.Itoa(i+1)+". "+g, 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		box.Children = append(box.Children, l)
	}
	dr := ui.NewDrawer(title, box)
	dr.Width = ui.DrawerDefault
	dr.Open(d.ctx)
}

// sendPasswords is dcSendPasswords: passwords typed on a plan go to the
// server first (kept in memory there), never with a confirmation.
func (d *DomainControllers) sendPasswords(p *DcPlan, then func()) {
	body := map[string]any{"user": p.User}
	any := false
	for _, k := range []string{"password", "dsrm", "localAdmin"} {
		if f := d.planInputs[p.ID][k]; f != nil {
			if f.Value != "" {
				body[k], any = f.Value, true
			}
			f.SetValue("")
		}
	}
	if !any {
		then()
		return
	}
	d.post("account", body, d.setPlanStatus(p.ID), func(err error, _ json.RawMessage) {
		if err == nil {
			then()
		}
	})
}

func (d *DomainControllers) dialog(o migrateDialog) {
	if o.Label == "" {
		o.Label = "Plan name"
	}
	o.Failed = func(s string) { d.setPlanStatus(o.Body["id"].(string))(s, true); d.render(); d.relayout() }
	o.After = func() { go d.load() }
	d.lastMigrateTick = openMigrateDialog(d.ctx, d.api, d.onUI, d.relayout, o)
}

func (d *DomainControllers) doCheck(p *DcPlan) {
	d.sendPasswords(p, func() { d.post("check", map[string]any{"id": p.ID}, d.setPlanStatus(p.ID), nil) })
}

// doRun asks for a phase (the page's run action).
func (d *DomainControllers) doRun(p *DcPlan, ph string) {
	s, kind := d.state, dcKindOf(p)
	var steps []string
	for _, id := range s.PhaseSteps[ph] {
		if x, ok := p.Steps[id]; ok && (x.State == "skipped" || x.State == "done") {
			continue
		}
		steps = append(steps, s.stepName(p, id))
	}
	warn := dcPhaseWarnKind[kind][ph]
	if warn == "" {
		warn = dcPhaseWarn[ph]
	}
	checked := "The domain is checked first; any problem stops the phase before it changes anything."
	button := map[string]string{"build": "Build", "cutover": "Move the roles", "retire": "Retire"}[ph]
	if kind == "forest" {
		checked = "The server and the names are checked first; any problem stops before anything changes."
		button = "Create the forest"
	}
	d.sendPasswords(p, func() {
		d.dialog(migrateDialog{Title: s.phaseName(p, ph) + ": " + p.Name + "?", Paras: []string{warn, checked}, List: steps,
			Expected: p.Name, Understand: "I understand: " + warn, Button: button, Path: "/api/dc/run", Body: map[string]any{"id": p.ID, "phase": ph}})
	})
}

// doSchedule asks to schedule a phase; the time is typed as
// 2026-12-22 6:00 PM and sent as the page's local 2006-01-02T15:04.
func (d *DomainControllers) doSchedule(p *DcPlan, phase, at string) {
	t, ok := parseLocal(at, d.Now().Location())
	if !ok {
		d.setPlanStatus(p.ID)("Choose the date and time, typed like 12/22/2026 6:00 PM.", true)
		d.render()
		d.relayout()
		return
	}
	name := strings.ToLower(d.state.Phases[phase])
	if name == "" {
		name = phase
	}
	d.sendPasswords(p, func() {
		d.dialog(migrateDialog{Title: "Schedule " + name + "?",
			Paras:    []string{dcPhaseWarn[phase], "It starts at " + FmtWhen(t.Format(time.RFC3339), d.Now(), false) + " while this application is open on this computer. If it cannot start then, it is canceled with a note, never run late."},
			Expected: p.Name, Understand: "I understand: " + dcPhaseWarn[phase], Button: "Schedule", Path: "/api/dc/schedule",
			Body: map[string]any{"id": p.ID, "phase": phase, "at": t.Format("2006-01-02T15:04")}})
	})
}

// doRollback asks to roll the plan back.
func (d *DomainControllers) doRollback(p *DcPlan) {
	removeNew := d.rbNew[p.ID]
	pf := d.passField(p.ID, "rbPass")
	pass := pf.Value
	pf.SetValue("")
	added := dcKindOf(p) == "add"
	if added {
		removeNew = true
	}
	var list []string
	para := "Everything this plan changed is put back while the old DC is still a domain controller."
	understand := "I understand the roles and settings go back to " + p.Source
	if added {
		list = []string{p.Target + " is demoted and becomes a member server of the domain again."}
		para = "The added domain controller is demoted. The other DCs and the rest of the domain are not changed."
		understand = "I understand " + p.Target + " stops being a domain controller"
	} else {
		list = []string{"Changes put back: DHCP DNS servers, the other DCs' DNS settings and the time source, as recorded."}
		if len(p.RolesMoved) > 0 {
			list = append(list, "The FSMO roles go back to "+p.Source+".")
		}
		if removeNew {
			list = append(list, p.Target+" is demoted and becomes a member server.")
		} else {
			para += " The new DC stays a domain controller, which is harmless."
		}
	}
	open := func() {
		d.dialog(migrateDialog{Title: "Roll back " + p.Name + "?", Paras: []string{para}, List: list, Expected: p.Name, Understand: understand,
			Button: "Roll back", Path: "/api/dc/rollback", Body: map[string]any{"id": p.ID, "removeNew": removeNew}})
	}
	if removeNew && pass != "" {
		d.post("account", map[string]any{"user": p.User, "newLocal": pass}, d.setPlanStatus(p.ID), func(err error, _ json.RawMessage) {
			if err == nil {
				open()
			}
		})
		return
	}
	open()
}

func (d *DomainControllers) doDelete(p *DcPlan) {
	d.dialog(migrateDialog{Title: "Delete " + p.Name + "?", Paras: []string{"The plan record is removed from this computer. Nothing changes on either server."},
		Expected: p.Name, Understand: "I understand only the plan record is removed", Button: "Delete", Path: "/api/dc/delete", Body: map[string]any{"id": p.ID}})
}

// doEdit is Change settings: the form shows the plan, its servers filled in.
func (d *DomainControllers) doEdit(p *DcPlan) {
	d.edit, d.formKey = p.ID, ""
	d.srcF.SetValue(p.Source)
	d.dstF.SetValue(p.Target)
	d.render()
	d.scroll.ShowTop(d.newBox)
	d.relayout()
}
