package screens

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// When of New migration (renderNwWhen): when the first copies start, the
// waves (all in one, the plan's, suggested, or a rolling conversion) and
// each wave's cutover.

// nwCut is nw.cut[wave].
type nwCut struct {
	Mode string // manual or at
	At   string // typed as 2026-12-22 6:00 PM
}

// planEntry is vmPlanEntry from the inventory's plan.
func (m *NewMigration) planEntry(id string) (wave int, hold, exclude, ok bool) {
	if m.inv == nil || m.inv.Plan == nil {
		return
	}
	for _, p := range m.inv.Plan.VMs {
		if p.ID == id {
			return p.Wave, p.Hold, p.Exclude, true
		}
	}
	return
}

// waveOf is nwWaveOf.
func (m *NewMigration) waveOf(id string) int {
	if w := m.waves[id]; w > 0 {
		return w
	}
	w, hold, ex, ok := m.planEntry(id)
	if (m.waveMode == "plan" || m.waveMode == "rolling") && ok && w > 0 && !hold && !ex {
		return w
	}
	return 1
}

// waveList is nwWaveList.
func (m *NewMigration) waveList() []int {
	set := map[int]bool{}
	for _, vm := range m.pickedVMs() {
		set[m.waveOf(vm.ID)] = true
	}
	var out []int
	for w := range set {
		out = append(out, w)
	}
	sort.Ints(out)
	return out
}

// waveTitle is vmWaveTitle.
func (m *NewMigration) waveTitle(n int) string {
	t := "Wave " + strconv.Itoa(n)
	if m.inv != nil && m.inv.Plan != nil {
		for _, w := range m.inv.Plan.Waves {
			if w.Wave == n && w.Title != "" && !strings.EqualFold(w.Title, t) {
				return t + ": " + w.Title
			}
		}
	}
	return t
}

// rollingOffered is nwRollingOffered.
func (m *NewMigration) rollingOffered() bool {
	return m.inv != nil && m.inv.Plan != nil && m.invType() == "vmware" && (m.target == "here" || m.target == "hvremote")
}

func (m *NewMigration) planRolling() bool {
	return m.inv != nil && m.inv.Plan != nil && m.inv.Plan.Scenario == "rolling"
}

// radioRow is a row of radio choices.
func radioRow(value string, opts [][2]string, disabled map[string]bool, pick func(string)) ui.Widget {
	var kids []ui.Widget
	for _, o := range opts {
		o := o
		r := &radioOpt{Text: o[1], On: value == o[0], Disabled: disabled[o[0]]}
		r.Focusable = true
		r.OnPick = func() { pick(o[0]) }
		kids = append(kids, r)
	}
	b := ui.HBox(18, kids...)
	b.Wrap, b.RowGap, b.Align = true, 4.2, ui.AlignCenter
	b.Style.Padding = ui.Insets{Top: 1.5, Bottom: 2, Left: 5}
	return b
}

// renderWhen is renderNwWhen for a migration plan.
func (m *NewMigration) renderWhen() {
	if m.srvEnd() {
		m.renderSrvWhen()
		return
	}
	if !m.isBatchPlan() {
		m.renderTaskWhen()
		return
	}
	planWaves := 0
	for _, vm := range m.pickedVMs() {
		if w, hold, ex, ok := m.planEntry(vm.ID); ok && w > 0 && !hold && !ex {
			planWaves++
		}
	}
	if m.waveMode == "" {
		m.waveMode = "one"
		if planWaves > 0 {
			m.waveMode = "plan"
		}
	}
	redraw := func() { m.render(); m.relayout() }
	m.heading("When do the first copies start?")
	m.add(radioRow(m.startMode, [][2]string{{"now", "Now"}, {"at", "At a time I choose"}}, nil, func(v string) { m.startMode = v; redraw() }))
	if m.startMode == "at" {
		at := whenInput(0)
		at.SetValue(m.startAt)
		at.OnChange = func(s string) { m.startAt = s; m.renderNav() }
		m.add(pageField("Start at (this computer's time)", upTo(520, at)))
	}
	m.note("Copies run while the VMs keep running. Each VM is then kept in sync every " + mpDuration(float64(m.opts.SyncMinutes*60)) + " until it is cut over.")
	m.heading("Waves")
	planText := "The waves in the plan (none yet)"
	if planWaves > 0 {
		planText = "The waves in the plan (" + plural(planWaves, "VM") + " placed)"
	}
	modes := [][2]string{{"one", "All in one wave"}, {"plan", planText}, {"suggest", "Suggest waves for me"}}
	if m.rollingOffered() {
		t := "Rolling conversion: reuse these ESXi hosts, one at a time"
		if m.planRolling() {
			t += " (" + plural(len(m.inv.Plan.Rolling.Stages), "stage") + ")"
		}
		modes = append(modes, [2]string{"rolling", t})
	}
	m.add(radioRow(m.waveMode, modes, map[string]bool{"plan": planWaves == 0}, func(v string) {
		m.waveMode, m.waves = v, map[string]int{}
		switch v {
		case "suggest":
			m.suggestWaves()
		case "rolling":
			m.useRolling()
		default:
			redraw()
		}
	}))
	m.note("A suggestion puts domain controllers, databases and application servers in sensible waves, with a reason for each. Change any VM's wave below.")
	if m.waveMode == "rolling" {
		m.renderRolling()
	}
	waves := m.waveList()
	max := 1
	for _, w := range waves {
		if w > max {
			max = w
		}
	}
	var waveOpts []ui.Option
	for i := 1; i <= max+1; i++ {
		t := "Wave " + strconv.Itoa(i)
		if i > max {
			t = "New wave " + strconv.Itoa(i)
		}
		waveOpts = append(waveOpts, ui.Option{Value: strconv.Itoa(i), Text: t})
	}
	var rows [][]any
	for _, w := range waves {
		w := w
		title := "Wave " + strconv.Itoa(w)
		if m.inv != nil && m.inv.Plan != nil && (m.waveMode == "plan" || m.waveMode == "rolling") {
			title = m.waveTitle(w)
		}
		var chips []ui.Widget
		for _, vm := range m.pickedVMs() {
			if m.waveOf(vm.ID) != w {
				continue
			}
			vm := vm
			sel := pageSelect(waveOpts, strconv.Itoa(w))
			sel.Label = "Wave of " + vm.Name
			sel.FixedW = 96
			sel.OnChange = func(v string) {
				n, _ := strconv.Atoi(v)
				m.waves[vm.ID] = n
				redraw()
			}
			name := bodyText(vm.Name, 12, ui.WeightNormal, "#23334b")
			name.Wrap = false
			chip := ui.HBox(2.8, name, sel)
			chip.Align = ui.AlignCenter
			chip.StyleFn = func(x *ui.Ctx) ui.Style {
				return ui.Style{BorderW: 1, Radius: 17, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#f8fafc"), ui.TwinFill), Padding: ui.Insets{Top: 3, Right: 3.8, Bottom: 3, Left: 6.6}}
			}
			chips = append(chips, chip)
		}
		vc := ui.HBox(4.2, chips...)
		vc.Wrap, vc.RowGap = true, 2.8
		c := m.cut[w]
		if c == nil {
			c = &nwCut{Mode: "manual"}
			m.cut[w] = c
		}
		cs := pageSelect([]ui.Option{{Value: "manual", Text: "When I press Cut over"}, {Value: "at", Text: "At a time"}}, c.Mode)
		cs.Label = "Cutover of wave " + strconv.Itoa(w)
		cs.FixedW = 148
		cs.OnChange = func(v string) { c.Mode = v; redraw() }
		cut := ui.HBox(2, cs)
		cut.Align, cut.Wrap, cut.RowGap = ui.AlignCenter, true, 4
		if c.Mode == "at" {
			ci := whenInput(180)
			ci.SetValue(c.At)
			ci.Label = "Cutover time of wave " + strconv.Itoa(w)
			ci.OnChange = func(s string) { c.At = s; m.renderNav() }
			cut.Children = append(cut.Children, ci)
		}
		rows = append(rows, []any{title, vc, cut})
	}
	m.add(mvTopPx(5.6, vmTable([]string{"Wave", "VMs", "Cut over"}, rows)))
	where := "this host"
	if m.remote() {
		where = "this computer"
	}
	m.note("A cutover shuts each guest down through its tools, copies the last changes, checks them and creates the new VM. A timed cutover whose VM has not finished its first copy by then does not run, and the status says so. Leave this application open on " + where + ".")
}

// renderRolling is renderNwRolling.
func (m *NewMigration) renderRolling() {
	m.heading("Stages")
	if !m.planRolling() || len(m.inv.Plan.Rolling.Stages) == 0 {
		if m.busy {
			m.add(formHelp("Drafting one stage per host…"))
		} else {
			m.add(formHelp("No stages yet."))
		}
		return
	}
	m.add(formHelp("Each stage moves one wave and frees one ESXi host, which you then rebuild as a Hyper-V node and add to the cluster. Cut each wave over below when its stage comes; the next stage’s VMs can move once the rebuilt node is in the cluster."))
	list := ui.VBox(4.2)
	for i, st := range m.inv.Plan.Rolling.Stages {
		i := i
		title := "Stage " + strconv.Itoa(i+1)
		if st.Host != "" {
			title += ": " + st.Host
		}
		n := 0
		for _, vm := range m.pickedVMs() {
			if st.Wave > 0 && m.waveOf(vm.ID) == st.Wave {
				n++
			}
		}
		var text string
		switch {
		case st.Wave == 0:
			text = "No VMs move in this stage"
		case st.MoveFirst:
			text = "Move wave " + strconv.Itoa(st.Wave) + " (" + plural(n, "chosen VM") + ") onto the Hyper-V nodes built so far"
		default:
			host := st.Host
			if host == "" {
				host = "the hosts"
			}
			text = "Move wave " + strconv.Itoa(st.Wave) + " (" + plural(n, "chosen VM") + ") off " + host
		}
		if st.Host != "" {
			text += ", then rebuild " + st.Host + " as a Hyper-V node in Build Hyper-V hosts and add it to the cluster."
		} else {
			text += "."
		}
		head := ui.HBox(5.6, bodyText(title, 14, ui.WeightBold, "#1b2333"))
		head.Align = ui.AlignCenter
		var rep jv
		if l := m.rollingRep.a("stages"); i < len(l) {
			rep = l[i]
		}
		if rep != nil {
			worst := "ok"
			for _, k := range []string{"source", "target"} {
				switch rep.o(k).s("status") {
				case "over":
					worst = "over"
				case "tight":
					if worst != "over" {
						worst = "tight"
					}
				}
			}
			head.Children = append(head.Children, vpStatusChip(worst))
		}
		box := ui.VBox(0, head, bodyText(text, 14, ui.WeightNormal, "#1b2333"))
		if rep != nil && len(rep.sa("localVms")) > 0 {
			box.Children = append(box.Children, formHelp("On storage only this host has: "+strings.Join(rep.sa("localVms"), ", ")+". Move them first, or they go when the host is rebuilt."))
		}
		// The stages are a numbered list.
		num := bodyText(strconv.Itoa(i+1)+".", 14, ui.WeightNormal, "#1b2333")
		num.Wrap = false
		li := ui.HBox(4, num, grow(box))
		li.Align, li.Style.Padding.Left = ui.AlignStart, 7
		list.Children = append(list.Children, li)
	}
	m.add(list)
	if m.OpenTool != nil {
		hb := ui.SecondaryButton("Build Hyper-V hosts", "", func() { m.OpenTool("hvbuild") })
		hb.Tooltip = "Draft the Hyper-V nodes from these ESXi hosts, in stage order"
		m.add(mvTopPx(7, mpRow(ui.SecondaryButton("Change the stages", "", func() { m.OpenTool("plan") }), hb)))
	}
}

// planPost posts the inventory's plan to /api/vmware/plan with extra and
// takes the plan it answers (saveVmPlan and nwSuggestWaves).
func (m *NewMigration) planPost(extra map[string]any, fail string) {
	if m.inv == nil || m.planRaw == nil {
		return
	}
	// The plan is encoded here: it can change while it is being sent.
	raw, _ := json.Marshal(m.planRaw)
	body := map[string]any{"plan": json.RawMessage(raw)}
	for k, v := range extra {
		body[k] = v
	}
	m.busy = true
	m.renderNav()
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Plan    json.RawMessage `json:"plan"`
			Rolling jv              `json:"rolling"`
		}
		err := api.Post(ctx, "/api/vmware/plan", body, &out)
		m.post(func() {
			m.busy = false
			if err != nil {
				m.errText = fail + err.Error()
			} else {
				m.errText = ""
				m.setPlan(out.Plan)
				m.rollingRep = out.Rolling
				m.waves = map[string]int{}
				if extra["suggest"] == true {
					m.waveMode = "plan"
				}
			}
			m.render()
			m.relayout()
		})
	}()
}

// setPlan takes a plan the server answered as the inventory's plan.
func (m *NewMigration) setPlan(raw json.RawMessage) {
	if len(raw) == 0 || m.inv == nil {
		return
	}
	var p nwPlan
	if readJSON(raw, &p) == nil {
		m.inv.Plan = &p
	}
	var any map[string]any
	if readJSON(raw, &any) == nil {
		m.planRaw = any
	}
}

// suggestWaves is nwSuggestWaves.
func (m *NewMigration) suggestWaves() {
	m.planPost(map[string]any{"suggest": true, "waveSize": 0}, "")
}

// useRolling is nwUseRolling.
func (m *NewMigration) useRolling() {
	if m.planRaw == nil {
		return
	}
	if m.planRolling() && len(m.inv.Plan.Rolling.Stages) > 0 {
		m.waves = map[string]int{}
		m.render()
		m.relayout()
		return
	}
	m.planRaw["scenario"] = "rolling"
	if m.planRaw["rolling"] == nil {
		m.planRaw["rolling"] = map[string]any{"autoCapacity": true, "stages": []any{}, "sourceCluster": ""}
	}
	m.planPost(map[string]any{"suggestStages": true, "keepWaves": true}, "The stages were not drafted: ")
}

// whenWhy is nwWhyNot(3) for a migration plan.
func (m *NewMigration) whenWhy() string {
	loc := time.Local
	if m.startMode == "at" {
		if _, ok := parseLocal(m.startAt, loc); !ok {
			return "Choose when the first copies start."
		}
	}
	for _, w := range m.waveList() {
		c := m.cut[w]
		if c == nil || c.Mode != "at" {
			continue
		}
		at, ok := parseLocal(c.At, loc)
		if !ok {
			return "Choose the cutover time of wave " + strconv.Itoa(w) + "."
		}
		if at.Before(m.Now().Add(5 * time.Minute)) {
			return "The cutover time of wave " + strconv.Itoa(w) + " must be at least five minutes from now."
		}
	}
	if _, err := strconv.ParseFloat(m.opts.BizMbps, 64); err != nil {
		return "Type the bandwidth limits as numbers of Mbps (0 for none), under Advanced in How."
	}
	if _, err := strconv.ParseFloat(m.opts.OffMbps, 64); err != nil {
		return "Type the bandwidth limits as numbers of Mbps (0 for none), under Advanced in How."
	}
	return ""
}
