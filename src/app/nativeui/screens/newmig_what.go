package screens

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// What and Where of New migration (renderNwWhat, renderNwWhere).

// renderWhat is renderNwWhat.
func (m *NewMigration) renderWhat() {
	// Migrations running on this host (.nw-running).
	if m.plans != nil {
		var btns []ui.Widget
		for _, p := range m.plans.Plans {
			if p.Summary.Total == 0 || p.Summary.Done >= p.Summary.Total {
				continue
			}
			p := p
			t := fmt.Sprintf("%s · %d of %d cut over", p.Name, p.Summary.Done, p.Summary.Total)
			if p.Summary.Failed > 0 {
				t += fmt.Sprintf(" · %d failed", p.Summary.Failed)
			}
			b := ui.SecondaryButton(t, "", func() {
				m.openStatus(p.ID)
			})
			b.Tooltip = "Show its live status"
			btns = append(btns, b)
		}
		if len(btns) > 0 {
			if m.OpenJobs != nil {
				btns = append(btns, ui.NewLinkButton("Open in Jobs", func() { m.OpenJobs("", "", "") }))
			}
			head := ui.Text("Migrations running on this host", 12.5, ui.WeightBold, ui.ToneText)
			row := ui.HBox(8, append([]ui.Widget{head}, btns...)...)
			row.Align, row.Wrap, row.RowGap = ui.AlignCenter, true, 4.2
			nb := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea")}
			nb.Children = []ui.Widget{row}
			m.add(nb)
		}
	}
	if m.srvState != nil && len(m.srvState.agents) > 0 {
		n := len(m.srvState.agents)
		head := ui.Text("Servers replicating from New migration", 12.5, ui.WeightBold, ui.ToneText)
		b := ui.SecondaryButton("Show the status of "+plural(n, "server"), "", func() {
			m.statusKind, m.source = "servers", "servers"
			m.srv().chosen = map[string]bool{}
			m.step, m.reached = 5, 5
			m.srvLoad()
			m.rerender()
		})
		row := ui.HBox(8, head, b)
		row.Align, row.Wrap, row.RowGap = ui.AlignCenter, true, 6
		nb := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea")}
		nb.Children = []ui.Widget{row}
		m.add(nb)
	}
	m.renderDrafts()
	m.add(m.hereFacts(), mvGap(1.4))

	m.heading("Set up replication")
	rep := ui.NewChoiceGrid(
		&ui.Choice{Title: "Full Windows server", Desc: "Move Windows, apps and data to another running Windows server."},
		&ui.Choice{Title: "Files and folders", Desc: "Sync selected folders and shares until failover. No agent required."},
		&ui.Choice{Title: "Start from a restored copy", Desc: "Use restored disks for a job or VM before the first copy finishes."},
	)
	rep.OnPick = func(i int) {
		rep.Selected = -1
		if i == 1 && m.NewFolderJob != nil {
			// Files and folders opens Replicate folders' New job wizard.
			m.NewFolderJob()
			return
		}
		mode := "live"
		if i == 2 {
			mode = "seed"
		}
		m.openReplica(mode)
	}
	m.add(rep)

	m.heading("What do you want to move in a migration plan?")
	var cs []*ui.Choice
	sel := -1
	for i, s := range NwSources {
		cs = append(cs, &ui.Choice{Title: s.Name, Desc: s.Detail})
		if s.ID == m.source {
			sel = i
		}
	}
	src := ui.NewChoiceGrid(cs...)
	src.Selected = sel
	src.OnPick = func(i int) {
		id := NwSources[i].ID
		if id != m.source {
			m.source, m.target, m.method, m.filled, m.reached = id, "", "", "", 0
		}
		if id == "servers" {
			m.srvLoad()
		}
		m.render()
		m.relayout()
	}
	m.add(src)
	if m.source != "vms" {
		if m.source == "servers" {
			m.renderSrvWhat()
		} else if m.source != "" {
			m.renderTaskWhat()
		}
		return
	}
	m.heading("Where are the VMs now?")
	if m.source2 == nil {
		m.source2 = NewSourcePicker(m.api, m.Post, "Moving from", "", nil)
		m.source2.Changed = func() { m.load(false) }
		m.source2.Relayout = m.relayout
		m.source2.Live = func() bool { return m.stop != nil }
	}
	// .src-picker is a box of its own.
	in := &NoteBox{Fill: ui.Hex("#fbfcfe"), Line: ui.Hex("#cfd8e4"), Pad: ui.Insets{Top: 10, Right: 8.4, Bottom: 10, Left: 8.4}}
	in.Children = []ui.Widget{m.source2}
	m.add(in, mvGap(1))
	if m.inv == nil {
		if m.invErr != "" {
			l := formHelp("The inventory could not be read: " + m.invErr)
			l.Tone = ui.ToneBad
			m.add(l)
		}
		return
	}
	v := m.st.VMware
	if m.invType() == "vmware" && !v.CanPrepare && !(v.Running && vmReadActions[v.Action]) {
		m.add(m.signInPanel())
	}
	m.renderVMList()
}

// hereFacts is renderGdHere: this computer's facts as small buttons.
func (m *NewMigration) hereFacts() ui.Widget {
	st := m.st
	comp := st.ComputerName
	if comp == "" {
		comp = "this computer"
	}
	yes := func(b bool) string {
		if b {
			return "Yes"
		}
		return "No"
	}
	inv := "None"
	if m.inv != nil {
		inv = m.inv.Inventory.Server
		if inv == "" {
			inv = "Yes"
		}
	}
	recv := "No"
	if r := st.VMware.Receiver; r.Running {
		port := r.Port
		if port == 0 {
			port = 44380
		}
		recv = "Yes, port " + strconv.Itoa(port)
	}
	facts := [][3]string{
		{"This computer", comp, "Open Discovery, Servers"},
		{"Administrator", yes(st.IsAdministrator), "This application is running as administrator"},
		{"Hyper-V host", yes(st.VMware.HyperVHere), "Open Move VMs, which runs on the Hyper-V host"},
		{"Inventory open", inv, "Open Virtualization Platforms discovery"},
		{"Receiving", recv, "Open Receive and send disks"},
	}
	if !st.IsAdministrator {
		facts[1][2] = "Most steps need administrator rights here. Click to restart as administrator (Windows asks you to allow it)."
	}
	var kids []ui.Widget
	for i, f := range facts {
		b := &gdFact{label: f[0] + ": ", value: f[1]}
		b.Tooltip = f[2]
		b.Label, b.Focusable, b.Cursor = f[0]+": "+f[1], true, ui.CursorHand
		id := []string{"server", "admin", "movevms", "environment", "diskcopy"}[i]
		b.OnClick = func() {
			if m.OpenFact != nil {
				m.OpenFact(id, m.st.IsAdministrator)
			}
		}
		kids = append(kids, b)
	}
	row := ui.HBox(9.8, kids...)
	row.Wrap, row.RowGap = true, 4
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#f8fafc"), ui.TwinFill), Padding: ui.Insets{Top: 1 + 8*x.Sp(), Right: 1 + 12*x.Sp(), Bottom: 1 + 8*x.Sp(), Left: 1 + 12*x.Sp()}}
	}
	return row
}

// gdFact is .gd-fact: a bold label and its value in the facts bar; it opens
// the tool it names.
type gdFact struct {
	ui.Node
	label, value string
	OnClick      func()
	hover        bool
}

func (g *gdFact) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	z := x.FzSize(12.5, 10.5)
	return x.Theme.SansFont(z, ui.WeightBold), x.Theme.SansFont(z, ui.WeightNormal)
}

func (g *gdFact) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	b, n := g.fonts(x)
	return ui.Size{W: x.Measure(b, g.label).W + x.Measure(n, g.value).W + 10, H: 21}
}
func (g *gdFact) Layout(_ *ui.Ctx, r ui.Rect) { g.Bounds = r }
func (g *gdFact) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	if g.hover {
		c.StrokeRoundRect(g.Bounds, 6, 1, t.Themed(ui.Hex("#9db8e6"), ui.TwinFill))
	}
	if x.FocusVisible(g) {
		c.StrokeRoundRect(g.Bounds, 6, 2, t.Themed(ui.Hex("#2d6fd6"), ui.TwinFill))
	}
	b, n := g.fonts(x)
	w := x.Measure(b, g.label).W
	y := g.Bounds.Y + (g.Bounds.H-c.MeasureText(b, "Ag").H)/2
	c.Text(b, t.Themed(ui.Hex("#1f2a3a"), ui.TwinText), g.Bounds.X+5, y, g.label)
	c.Text(n, t.Themed(ui.Hex("#334156"), ui.TwinText), g.Bounds.X+5+w, y, g.value)
}
func (g *gdFact) Event(x *ui.Ctx, e *ui.Event) bool {
	click := false
	switch e.Kind {
	case ui.MouseMove, ui.MouseLeave:
		if on := e.Kind == ui.MouseMove; on != g.hover {
			g.hover = on
			x.Invalidate()
		}
		return true
	case ui.MouseUp:
		click = e.Button == ui.ButtonLeft && g.Bounds.Contains(e.Pos)
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case ui.KeyDown:
		click = e.Key == ui.KeyEnter || e.Key == ui.KeySpace
	}
	if click && g.OnClick != nil {
		g.OnClick()
	}
	return click
}

// signInPanel is renderNwSignIn: the read is open but copying needs the
// live sign-in, asked for in the Sign in window.
func (m *NewMigration) signInPanel() ui.Widget {
	v := m.st.VMware
	server := v.Server
	if server == "" && m.inv != nil {
		server = m.inv.Inventory.Server
	}
	if v.Running && (v.Action == "connect" || v.Action == "hyperv") {
		msg := v.Message
		if msg == "" {
			msg = "Reading the inventory. This takes a minute."
		}
		return formHelp(msg)
	}
	title := ui.Text("Sign in to "+server+" again", 12.5, ui.WeightBold, ui.ToneText)
	help := formHelp("The inventory is open, but the password is kept only while this application runs, and copying needs the live connection.")
	b := ui.PrimaryButton("Sign in again", func() {
		if m.SignIn != nil {
			m.SignIn(server, "vsphere", true, false, func() { m.load(false) })
		}
	})
	row := ui.HBox(0, b, ui.Spacer())
	nb := &NoteBox{Fill: ui.Hex("#fffbeb"), Line: ui.Hex("#f3d58a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{ui.VBox(6, title, help, row)}
	return nb
}

// The VM list's columns (nwSortCols).
func (m *NewMigration) vmColumns(off map[string]string) []*ui.ListColumn {
	byID := map[string]NwVM{}
	for _, vm := range m.vms() {
		byID[vm.ID] = vm
	}
	rank := map[string]int{"ready": 1, "review": 2, "blocked": 3}
	return []*ui.ListColumn{
		withRoles(&ui.ListColumn{Key: "name", Title: "VM", Width: 160, Weight: ui.WeightSemibold, Text: func(k string) string { return byID[k].Name }}, func(k string) vmRoles { return roleNames.ofVM(byID[k].ID) }),
		{Key: "host", Title: "Host", Width: 180, Text: func(k string) string { return byID[k].Host }},
		{Key: "power", Title: "Power", Width: 66, Text: func(k string) string { return nwPower(byID[k].PowerState) }},
		{Key: "size", Title: "Used", Width: 75, Right: true, Text: func(k string) string {
			if byID[k].UsedBytes == 0 {
				return ""
			}
			return BytesShort(byID[k].UsedBytes)
		}, Less: func(a, b string) bool { return byID[a].UsedBytes < byID[b].UsedBytes }},
		{Key: "ready", Title: "Readiness", Width: 120, Text: func(k string) string { return StatusLabels[nwReadiness(byID[k]).Status] },
			Less: func(a, b string) bool {
				ra, rb := rank[nwReadiness(byID[a]).Status], rank[nwReadiness(byID[b]).Status]
				if ra == 0 {
					ra = 4
				}
				if rb == 0 {
					rb = 4
				}
				return ra < rb
			},
			Paint: func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
				st := nwReadiness(byID[k]).Status
				label := StatusLabels[st]
				if label == "" {
					label = st
				}
				ch := vmChip(st)
				ch.text = label
				ch.minW = 0
				s := ch.Measure(x, ui.Size{W: cell.W, H: cell.H})
				ch.Layout(x, ui.Rect{X: cell.X, Y: cell.Y + (cell.H-s.H)/2, W: s.W, H: s.H})
				ch.Paint(x, c)
			}},
		{Key: "note", Title: "Notes", Width: 300, Ink: func(k string) (ui.Color, bool) {
			vm := byID[k]
			need := false
			switch {
			case off[k] != "":
				return ui.Hex("#596b80"), false
			case len(nwPhysicalRdms(vm)) > 0:
				need = nwRdmOnly(vm)
			case nwEncryptionNote(vm) != "":
				need = nwDecryptable(vm)
			default:
				return ui.Hex("#596b80"), false
			}
			if need {
				return ui.Hex("#9a3412"), true
			}
			return ui.Hex("#475569"), false
		}, Text: func(k string) string {
			vm := byID[k]
			if w := off[k]; w != "" {
				return w
			}
			if len(nwPhysicalRdms(vm)) > 0 {
				return "Physical-mode RDM: choose in Review how its LUN moves"
			}
			if e := nwEncryptionNote(vm); e != "" {
				return e
			}
			r := nwReadiness(vm)
			if r.Status == "review" {
				for _, f := range r.Findings {
					if f.Severity == "warning" {
						return f.Message
					}
				}
			}
			return ""
		}},
	}
}

const nwRowLimit = 2000

// renderVMList is the VM part of renderNwWhat and renderNwVmList.
func (m *NewMigration) renderVMList() {
	server := m.inv.Inventory.Server
	if server == "" {
		server = "the server read in Discovery"
	}
	head := ui.Text("VMs on "+server, 12.5, ui.WeightBold, ui.ToneText)
	search := ui.NewTextField("Search VMs by name, host or folder", func(s string) {
		m.filter = s
		m.render()
		m.relayout()
	})
	search.SetValue(m.filter)
	search.Grow, search.MinW, search.Label = 1, 200, "Search VMs"
	by := pageSelect(m.pickByOptions(), "")
	by.Label = "Select by"
	by.OnChange = func(v string) {
		if v != "" {
			m.pickBy(v)
		}
	}
	ready := ui.SecondaryButton("Tick every ready VM shown", "", func() {
		used := m.inPlans()
		for _, vm := range m.vms() {
			if m.matches(vm) && m.pickWhy(vm, used) == "" && nwReadiness(vm).Status == "ready" {
				m.picks[vm.ID] = true
			}
		}
		m.render()
		m.relayout()
	})
	clear := ui.NewLinkButton("Clear", func() {
		m.picks = map[string]bool{}
		m.render()
		m.relayout()
	})
	by.FixedW = 184
	row := ui.HBox(7, head, search, by, ready, clear)
	row.Align, row.Wrap, row.RowGap = ui.AlignCenter, true, 4.2
	m.add(row)

	used := m.inPlans()
	var free, off []string
	why := map[string]string{}
	shown := 0
	for _, vm := range m.vms() {
		w := m.pickWhy(vm, used)
		if w != "" && m.picks[vm.ID] {
			delete(m.picks, vm.ID)
		}
		if !m.matches(vm) {
			continue
		}
		shown++
		if shown > nwRowLimit {
			continue
		}
		if w != "" {
			why[vm.ID] = w
			off = append(off, vm.ID)
		} else {
			free = append(free, vm.ID)
		}
	}
	var table []ui.Widget
	if len(free) > 0 {
		l := ui.NewList(m.vmColumns(why), func() []string { return free })
		l.Checks, l.Checked, l.SortKey = true, m.picks, m.sortKey
		l.SortDesc, l.SortFixed, l.Memory = m.sortDir < 0, true, &m.vmMem
		l.Grow, l.Dense, l.PlainHeads, l.RowH = 0, true, true, 25.8
		l.FixedH = minF(float64(len(free))*l.RowH+l.HeadH(), 420)
		l.OnChecked = func() {
			m.sortKey, m.sortDir = l.SortKey, 1
			if l.SortDesc {
				m.sortDir = -1
			}
			m.updateCount()
			m.renderStepper()
			m.renderNav()
			m.relayout()
		}
		m.vmList = l
		table = append(table, l)
	} else if shown > 0 {
		m.add(formHelp("None of these VMs can be moved here. The reasons are below."))
	}
	if len(off) > 0 {
		offIDs := off
		link := foldText(plural(len(off), "VM")+" cannot be ticked (already in a plan, blocked or not moved). Show why", 12, false, "#52647c", func() {
			if m.ctx == nil {
				return
			}
			l := ui.NewList(m.vmColumns(why), func() []string { return offIDs })
			l.Dense, l.PlainHeads, l.RowH = true, true, 25.8
			l.FixedH = minF(float64(len(offIDs))*l.RowH+l.HeadH(), 600)
			d := ui.NewDrawer("VMs that cannot be ticked", ui.VBox(8, formHelp("Already in a plan, blocked or not moved. The reason is in Notes."), l))
			d.Width = 900
			close := d.Open(m.ctx)
			d.OnClose = close
		})
		off := ui.HBox(0, link, ui.Spacer())
		off.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Top: 4.2, Right: 7, Bottom: 4.2, Left: 7}}
		}
		table = append(table, off)
	}
	if len(table) > 0 {
		b := &NoteBox{Fill: ui.Hex("#ffffff"), Line: ui.Hex("#dbe3ed"), Pad: ui.Insets{Top: 0.01}}
		b.Children = []ui.Widget{ui.VBox(0, table...)}
		m.add(b)
	}
	if shown > nwRowLimit {
		m.add(formHelp(fmt.Sprintf("Showing the first %d of %d. Search to narrow the list.", nwRowLimit, shown)))
	}
	if shown == 0 {
		m.add(formHelp("No VM matches."))
	}
	m.count = formHelp("")
	m.dropHid = ui.NewLinkButton("Untick the hidden VMs", func() {
		for _, vm := range m.pickedVMs() {
			if !m.matches(vm) {
				delete(m.picks, vm.ID)
			}
		}
		m.render()
	})
	m.dropHid.Hidden = true
	m.count.Grow = 1
	cnt := ui.HBox(6, m.count, m.dropHid)
	cnt.Align = ui.AlignStart
	m.add(cnt)
	m.updateCount()
}

// updateCount is the pick count line of renderNwVmList.
func (m *NewMigration) updateCount() {
	if m.count == nil {
		return
	}
	picked := m.pickedVMs()
	if m.dropHid != nil {
		m.dropHid.Hidden = true
	}
	if len(picked) == 0 {
		m.count.Text = "No VMs ticked yet."
		return
	}
	var hid, moved []string
	enc := 0
	for _, vm := range picked {
		if !m.matches(vm) {
			hid = append(hid, vm.Name)
		}
		if m.movedReason(vm) != "" {
			moved = append(moved, vm.Name)
		}
		if nwDecryptable(vm) {
			enc++
		}
	}
	t := plural(len(picked), "VM") + " ticked"
	if len(hid) > 0 {
		t += fmt.Sprintf(" (%d hidden by the search: %s)", len(hid), strings.Join(hid, ", "))
		if m.dropHid != nil {
			m.dropHid.Hidden = false
		}
	}
	t += ", about " + BytesShort(m.usedBytes()) + " to copy."
	if enc > 0 {
		verb, them := "have", "them"
		if enc == 1 {
			verb, them = "has", "it"
		}
		t += " " + plural(enc, "VM") + " " + verb + " encrypted disks: Review decrypts " + them + " before the copies start."
	}
	if len(moved) > 0 {
		t += " Ticked VMs whose name says they were already migrated: " + strings.Join(moved, ", ") + ". Untick them unless they really move again."
	}
	m.count.Text = t
}

// pickByOptions is vmPickByOptions.
func (m *NewMigration) pickByOptions() []ui.Option {
	opts := []ui.Option{{Value: "", Text: "Select by…"}}
	vms := m.vms()
	for _, g := range [][2]string{{"Host", "host"}, {"Cluster", "cluster"}, {"Folder", "folder"}} {
		count := map[string]int{}
		for _, vm := range vms {
			if v := nwVMField(vm, g[1]); v != "" {
				count[v]++
			}
		}
		keys := make([]string, 0, len(count))
		for k := range count {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 200 {
			keys = keys[:200]
		}
		for _, k := range keys {
			opts = append(opts, ui.Option{Value: g[1] + "\x00" + k, Text: fmt.Sprintf("%s (%d)", k, count[k]), Group: g[0]})
		}
	}
	if m.inv.Plan != nil {
		waves := map[int]bool{}
		for _, p := range m.inv.Plan.VMs {
			if p.Wave > 0 {
				waves[p.Wave] = true
			}
		}
		var ws []int
		for w := range waves {
			ws = append(ws, w)
		}
		sort.Ints(ws)
		for _, w := range ws {
			opts = append(opts, ui.Option{Value: "wave\x00" + strconv.Itoa(w), Text: fmt.Sprintf("Wave %d", w), Group: "Wave"})
		}
		for _, k := range [][2]string{{"hold", "On hold"}, {"exclude", "Not moving"}, {"none", "Not in a wave"}} {
			opts = append(opts, ui.Option{Value: "lane\x00" + k[0], Text: k[1], Group: "Wave"})
		}
	}
	for _, r := range [][2]string{{"ready", "Ready"}, {"review", "Review first"}, {"blocked", "Blocked"}} {
		n := 0
		for _, vm := range vms {
			if nwReadiness(vm).Status == r[0] {
				n++
			}
		}
		opts = append(opts, ui.Option{Value: "ready\x00" + r[0], Text: fmt.Sprintf("%s (%d)", r[1], n), Group: "Readiness"})
	}
	opts = append(opts, ui.Option{Value: "power\x00poweredOn", Text: "Running", Group: "Power"}, ui.Option{Value: "power\x00poweredOff", Text: "Powered off", Group: "Power"})
	return opts
}

func nwVMField(vm NwVM, k string) string {
	switch k {
	case "host":
		return vm.Host
	case "cluster":
		return vm.Cluster
	case "folder":
		return vm.Folder
	}
	return ""
}

// lane is vmLaneOf for the inventory's plan.
func (m *NewMigration) lane(id string) string {
	if m.inv.Plan == nil {
		return "none"
	}
	for _, p := range m.inv.Plan.VMs {
		if p.ID == id {
			switch {
			case p.Exclude:
				return "exclude"
			case p.Hold:
				return "hold"
			case p.Wave > 0:
				return strconv.Itoa(p.Wave)
			}
		}
	}
	return "none"
}

// pickBy is nwPickBy.
func (m *NewMigration) pickBy(value string) {
	parts := strings.SplitN(value, "\x00", 2)
	kind, key := parts[0], parts[1]
	used := m.inPlans()
	for _, vm := range m.vms() {
		hit := false
		switch kind {
		case "host", "cluster", "folder":
			hit = nwVMField(vm, kind) == key
		case "wave", "lane":
			hit = m.inv.Plan != nil && m.lane(vm.ID) == key
		case "ready":
			hit = nwReadiness(vm).Status == key
		case "power":
			hit = (vm.PowerState == "poweredOn") == (key == "poweredOn")
		}
		if hit && m.pickWhy(vm, used) == "" {
			m.picks[vm.ID] = true
		}
	}
	m.render()
	m.relayout()
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
