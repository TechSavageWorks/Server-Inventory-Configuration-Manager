package screens

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// How of New migration (renderNwHow): the ways that fit, recommended
// first, the ways that don't with the reason, and a migration plan's
// options. The page's folds open as right-side drawers (rule 330).

// methodIDs is nwMethodIds.
func (m *NewMigration) methodIDs() []string {
	s, t := m.source, m.target
	switch s {
	case "vms":
		if t == "here" {
			return []string{"plans", "movevms", "replicate"}
		}
		if t == "hvremote" {
			if m.invType() == "hyperv" {
				return []string{"replicate"}
			}
			return []string{"plans", "onevmhv", "replicate"}
		}
		return []string{"movevms", "replicate", "convert"}
	case "servers":
		return []string{"replicate", "sendbyhand"}
	case "shares":
		return []string{"shares"}
	case "sqldbs":
		return []string{"sqlmove"}
	case "dcs":
		return []string{"dcmove"}
	case "roles":
		return []string{"servermove", "restorepkg"}
	case "images":
		return []string{"convert"}
	}
	return nil
}

func (m *NewMigration) targetKind() string {
	if m.target == "here" || m.target == "hvremote" {
		return "hyperv"
	}
	return m.target
}

// methodsFor is nwMethodsFor.
func (m *NewMigration) methodsFor() []string {
	t := m.targetKind()
	var out []string
	for _, id := range m.methodIDs() {
		md := ModeByID(id)
		if md == nil || t == "" || contains(md.To, t) {
			out = append(out, id)
		}
	}
	return out
}

// isBatchPlan is nwIsBatchPlan: VMs going to Hyper-V in a migration plan.
func (m *NewMigration) isBatchPlan() bool {
	return m.source == "vms" && m.method == "plans" && (m.target == "here" || (m.target == "hvremote" && m.invType() == "vmware"))
}

type otherWay struct {
	mode   *MigrationMode
	reason string
}

// otherWays is nwOtherWays.
func (m *NewMigration) otherWays() []otherWay {
	t := m.targetKind()
	shown := m.methodsFor()
	inv := m.invType()
	src := map[string][]string{"vms": {"vmware", "hyperv"}, "servers": {"server"}, "shares": {"shares"}, "images": {"image"}, "roles": {"serverroles"}, "sqldbs": {"sqldbs"}, "dcs": {"dcs"}}[m.source]
	if m.source == "vms" && inv != "" {
		src = []string{inv}
	}
	names := func(ids []string) string {
		var list []string
		for _, x := range ids {
			n := modeTargetNames[x]
			if n == "" {
				n = x
			}
			if !contains(list, n) {
				list = append(list, n)
			}
		}
		if len(list) > 1 {
			return strings.Join(list[:len(list)-1], ", ") + " or " + list[len(list)-1]
		}
		if len(list) == 1 {
			return list[0]
		}
		return ""
	}
	why := map[string]string{
		"plans":      "A plan to another Hyper-V host takes VMware VMs only; Replicate servers copies these.",
		"movevms":    "From an admin computer to another Hyper-V host, Move VMs from one console does this.",
		"convert":    "It reads the disk files of a VM that is shut down or exported: choose Disk image files as what to move.",
		"sendbyhand": "It runs inside one Windows computer at a time: choose Windows or Linux servers as what to move.",
		"replicate":  "It needs an agent in each server: choose Windows or Linux servers as what to move.",
	}
	if m.target == "here" {
		why["onevmhv"] = "It is for a Hyper-V host or cluster reached from another computer; the target here is this Hyper-V host."
	} else {
		why["onevmhv"] = "It moves VMware VMs only."
	}
	var out []otherWay
	for i := range migrationModes {
		md := &migrationModes[i]
		if contains(shown, md.ID) {
			continue
		}
		from := false
		for _, f := range md.From {
			from = from || contains(src, f)
		}
		if !from {
			continue
		}
		dup := false
		for _, o := range out {
			dup = dup || o.mode.Name == md.Name
		}
		if dup {
			continue
		}
		reason := why[md.ID]
		if reason == "" {
			reason = "It is not offered for this choice of what and where."
		}
		if t != "" && !contains(md.To, t) {
			tn := modeTargetNames[t]
			if tn == "" {
				tn = t
			}
			reason = "It moves to " + names(md.To) + ", not " + tn + "."
		}
		out = append(out, otherWay{md, reason})
	}
	return out
}

// methodCard is one .nw-method button.
func (m *NewMigration) methodCard(id string, first bool) ui.Widget {
	md := ModeByID(id)
	picked := m.method == id
	name := bodyText(md.Name, 13.5, ui.WeightBold, "#1f2a3a")
	name.Wrap = false
	badge := func(text, bg, ink string) ui.Widget {
		return &vmPillW{text: text, bg: ui.Hex(bg), fg: ui.Hex(ink), weight: ui.WeightBold}
	}
	top := []ui.Widget{name, ui.Spacer()}
	if first {
		top = append(top, badge("Recommended", "#e8f0fe", "#1f4f9d"))
	}
	whole := (id == "plans" && m.source == "vms" && (m.target == "here" || (m.target == "hvremote" && m.invType() == "vmware"))) || (id == "replicate" && m.source == "servers" && m.target != "")
	if whole {
		top = append(top, badge("Runs from here, start to finish", "#e9f6ee", "#1d6b43"))
	} else {
		top = append(top, badge("Ends in Jobs", "#e8f0fe", "#1f4f9d"))
	}
	head := ui.HBox(4.2, top...)
	head.Align = ui.AlignCenter
	when := mvRich("Pick this when", "#14532d", md.When, "#24324a", nil)
	when.leadGap = 2
	note := formHelp(md.Note)
	var tags []ui.Widget
	for _, t := range []string{md.Agent, md.Live} {
		if t != "" {
			n := modeTagNames[t]
			if n == "" {
				n = t
			}
			p := &mvPill{text: n, bg: "#f5f8fd", line: "#c9d6ea", ink: "#2b4a7a", weight: ui.WeightSemibold}
			switch t {
			case "agent":
				p.bg, p.line, p.ink = "#fff8e8", "#e7c98b", "#7a5410"
			case "offline":
				p.bg, p.line, p.ink = "#faf5fe", "#d7c3e8", "#5b3a7a"
			}
			tags = append(tags, p)
		}
	}
	tagRow := ui.HBox(2.8, tags...)
	b := ui.VBox(3.5, head, mvTopPx(2, when), mvTopPx(2, note), tagRow)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		st := ui.Style{BorderW: 1, Radius: 9, Border: x.Theme.Themed(ui.Hex("#cfd8e4"), ui.TwinFill), Padding: ui.Insets{Top: 1 + 10*x.Sp(), Right: 1 + 12*x.Sp(), Bottom: 1 + 10*x.Sp(), Left: 1 + 12*x.Sp()}, Background: x.Theme.Surface}
		if picked {
			st.BorderW, st.Border, st.Background = 2, ui.Hex("#2563eb"), x.Theme.Themed(ui.Hex("#eef4ff"), ui.TwinFill)
		}
		return st
	}
	b.OnClick = func() {
		m.method = id
		if m.reached < 2 {
			m.reached = 2
		}
		m.render()
		m.relayout()
	}
	b.Cursor = ui.CursorHand
	return b
}

// richLine is a bold lead-in and text that wrap together (.tool-when).
type richLine struct {
	ui.Node
	bold, text string
	words      []richWord
	lineH      float64
}

type richWord struct {
	s    string
	bold bool
	x, y float64
}

func (r *richLine) fonts() (ui.Font, ui.Font) {
	return ui.Font{Family: "Segoe UI", Size: 12, Weight: ui.WeightBold}, ui.Font{Family: "Segoe UI", Size: 12, Weight: ui.WeightNormal}
}

// flow places the words in width w and returns the height.
func (r *richLine) flow(x *ui.Ctx, w float64) float64 {
	b, n := r.fonts()
	r.words = r.words[:0]
	for _, t := range strings.Fields(r.bold) {
		r.words = append(r.words, richWord{s: t, bold: true})
	}
	for _, t := range strings.Fields(r.text) {
		r.words = append(r.words, richWord{s: t})
	}
	r.lineH = x.Measure(n, "Ag").H + 3
	space := x.Measure(n, " ").W
	cx, cy := 0.0, 0.0
	for i := range r.words {
		f := n
		if r.words[i].bold {
			f = b
		}
		ww := x.Measure(f, r.words[i].s).W
		if cx > 0 && cx+ww > w {
			cx, cy = 0, cy+r.lineH
		}
		r.words[i].x, r.words[i].y = cx, cy
		cx += ww + space
	}
	return cy + r.lineH
}

func (r *richLine) Measure(x *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: r.flow(x, a.W)} }
func (r *richLine) Layout(x *ui.Ctx, rc ui.Rect)         { r.Bounds = rc; r.flow(x, rc.W) }
func (r *richLine) Paint(x *ui.Ctx, c ui.Canvas) {
	b, n := r.fonts()
	for _, w := range r.words {
		f := n
		if w.bold {
			f = b
		}
		c.Text(f, x.Theme.Text, r.Bounds.X+w.x, r.Bounds.Y+w.y, w.s)
	}
}
func (r *richLine) Event(*ui.Ctx, *ui.Event) bool { return false }

// drawerButton opens a fold's content as a right-side drawer (rule 330).
func (m *NewMigration) drawerButton(title string, body func() ui.Widget) ui.Widget {
	b := foldText(title, 12.5, true, "#334156", func() {
		if m.ctx == nil {
			return
		}
		d := ui.NewDrawer(title, body())
		d.Width = 640
		close := d.Open(m.ctx)
		d.OnClose = func() {
			close()
			m.render()
			m.relayout()
		}
	})
	row := ui.HBox(0, b, ui.Spacer())
	// .nw-advanced: a box of its own.
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill),
			Padding: ui.Insets{Top: 1 + 6*x.Sp(), Right: 1 + 10*x.Sp(), Bottom: 1 + 6*x.Sp(), Left: 1 + 10*x.Sp()}}
	}
	return row
}

// renderHow is renderNwHow.
func (m *NewMigration) renderHow() {
	ids := m.methodsFor()
	if !contains(ids, m.method) {
		m.method = ""
		if len(ids) > 0 {
			m.method = ids[0]
		}
	}
	m.heading("How should it move?")
	cards := newEqualCols(3, 8)
	cards.Fill, cards.Stretch = 320, true
	for i, id := range ids {
		if ModeByID(id) != nil {
			cards.Children = append(cards.Children, m.methodCard(id, i == 0))
		}
	}
	m.add(cards)
	if others := m.otherWays(); len(others) > 0 {
		m.add(mvTop(10, m.drawerButton("Other ways ("+strconv.Itoa(len(others))+")", func() ui.Widget {
			var kids []ui.Widget
			for _, o := range others {
				kids = append(kids, &richLine{bold: o.mode.Name, text: ": " + o.reason})
			}
			return ui.VBox(10, kids...)
		})))
	}
	if !m.isBatchPlan() {
		switch m.source {
		case "vms":
			m.renderTaskHow()
		case "servers":
			if m.srvEnd() {
				m.renderSrvHow()
			}
		default:
			m.renderOtherHow()
		}
		return
	}
	m.renderPlanOptions()
}

// renderPlanOptions is the "Options for a migration plan" part.
func (m *NewMigration) renderPlanOptions() {
	if m.cx == nil {
		m.cx = NewCx() // Review lists them from here on, also with none chosen
	}
	o := &m.opts
	isVMware := m.invType() == "vmware"
	m.heading("Options for a migration plan")
	m.add(nwCheck("Keep each adapter's MAC address", o.KeepMac, func(on bool) { o.KeepMac = on }))
	id := nwCheck("Give the new VM the old VM's BIOS UUID and serial number, so RMM, monitoring and remote access agents (ScreenConnect and the like) may see the same machine instead of a new one. Off by default: Hyper-V's own values always start safely, and an RMM that still lists the VM twice just needs the old record removed (test VMs always get new ones)", o.KeepIdentity, func(on bool) { o.KeepIdentity = on })
	var picked []PickVM
	for _, vm := range m.pickedVMs() {
		picked = append(picked, vm.PickVM)
	}
	why, none := IdentityOffer(picked)
	if none {
		id.Disabled, id.Checked = true, false
		o.KeepIdentity = false
	}
	if why != "" {
		if none {
			why = "Not offered: " + why
		}
		// The note stands beside the tick's words, in the same label.
		note := formHelp(why)
		id.Grow, note.Grow = 1.6, 1
		row := ui.HBox(8, id, note)
		row.Align = ui.AlignStart
		m.add(under8(row))
	} else {
		m.add(id)
	}
	m.add(m.drawerButton("SQL Server and domain controllers: read in full, check the old server, time sync", func() ui.Widget {
		return ui.VBox(10,
			nwCheck("Read SQL Server and domain controller VMs in full at their cutover instead of trusting changed block tracking (only the pieces that differ are written; the read takes longer while the old VM is shut down)", o.RoleFullRead, func(on bool) { o.RoleFullRead = on }),
			nwCheck("Check SQL Server and domain controllers on the old server before their cutover", o.RoleGate, func(on bool) { o.RoleGate = on }),
			nwCheck("For domain controllers, turn off Hyper-V's time synchronization on the new VM, so they keep their time from the domain and not from the host (other VMs keep it on)", o.TimeSyncOff, func(on bool) { o.TimeSyncOff = on }),
		)
	}))
	m.add(nwCheck("Start each new VM after its cutover", o.StartVMs, func(on bool) { o.StartVMs = on }))
	if isVMware {
		var media []string
		n := 0
		for _, vm := range m.pickedVMs() {
			if len(vm.MediaImages) > 0 {
				n++
				var short []string
				for _, p := range vm.MediaImages {
					short = append(short, mediaShort(p))
				}
				media = append(media, vm.Name+": "+strings.Join(short, ", "))
			}
		}
		if n > 0 {
			m.add(nwCheck("Eject the CD/DVD and floppy images of "+plural(n, "VM")+" ("+strings.Join(media, "; ")+") before copying: the drives are set to a client device, not connected, and each ISO path is recorded first. vSphere cannot copy a running VM whose drive names an ISO that no longer exists.", o.EjectMedia, func(on bool) { o.EjectMedia = on }))
		}
		m.add(nwCheck("After cutover, set the old VMware VM's adapters to not connect (their settings are recorded first)", o.DisconnectSource, func(on bool) { o.DisconnectSource = on }))
		rw := pageSelect([]ui.Option{{Value: "0", Text: "Once it checks out (no wait)"}, {Value: "24", Text: "1 day after the cutover"}, {Value: "48", Text: "2 days after the cutover"}, {Value: "72", Text: "3 days after the cutover"}, {Value: "168", Text: "1 week after the cutover"}}, strconv.Itoa(o.RenameAfterHours))
		rw.Disabled = !o.MarkSource
		rw.OnChange = func(v string) { o.RenameAfterHours, _ = strconv.Atoi(v) }
		rw.MaxW, rw.Grow = 520, 1
		m.add(nwCheck(`After cutover, rename the old VMware VM "MIGRATED - DO NOT POWER ON - name" and add a note saying where it moved (Roll back renames it back)`, o.MarkSource, func(on bool) { o.MarkSource = on; rw.Disabled = !on }))
		m.add(pageField("Rename the old VM", ui.HBox(0, rw, ui.Spacer())), formHelp("Rollback window: until it ends the old VM keeps its own name, so it stays the obvious way back."))
	}
	if isVMware || m.invType() == "hyperv" {
		fix := "Fix each new VM up once Windows starts: put back the IP settings, gateway and DNS the Hyper-V host recorded from the running VM, remove the old hidden adapters, bring data disks online and check activation (needs Start)"
		if isVMware {
			fix = "Fix each new VM up once Windows starts: put back the IP settings, gateway and DNS recorded from vCenter, remove VMware Tools and the hidden VMware adapters, bring data disks online and activate Windows (needs Start)"
		}
		offline := nwCheck("If no guest administrator account is held for a VM, fix it up from the Hyper-V host instead: the new VM is shut down through Windows once, a one-time startup fix-up is written onto its disk, and it starts again (no account is created or changed)", !o.NoFixUpOffline, func(on bool) { o.NoFixUpOffline = !on })
		offline.Disabled = !o.FixUp
		m.add(nwCheck(fix, o.FixUp, func(on bool) {
			o.FixUp = on
			m.render()
			m.relayout()
		}), offline)
		if o.FixUp {
			ga := NewGuestAutoPanel(m.api, m.Post, m.st.VMware.GuestAuto, m.st.SignedInAccount).StackPage()
			ga.Changed = m.relayout
			m.add(ga)
		}
	}
	changed := 0
	for _, vm := range m.pickedVMs() {
		if m.sizes[vm.ID] != nil {
			changed++
		}
	}
	sizeTitle := "Size on Hyper-V: memory and processors"
	if changed > 0 {
		sizeTitle += " (" + strconv.Itoa(changed) + " changed)"
	}
	m.add(m.drawerButton(sizeTitle, m.sizesBody))
	m.add(m.drawerButton("Advanced: sync interval, VMs at once, bandwidth, test network", m.advancedBody))
	m.add(m.drawerButton("Cutover actions: new addresses, DNS records, services, a command and scripts", m.cutoverBody))
}

func mediaShort(p string) string {
	if i := strings.LastIndexAny(p, `/\]`); i >= 0 && i < len(p)-1 {
		return strings.TrimSpace(p[i+1:])
	}
	return p
}

// sizesBody is nwSizesFold's table.
func (m *NewMigration) sizesBody() ui.Widget {
	kids := []ui.Widget{formHelp("Give a VM less memory or fewer processors so it fits the Hyper-V hosts. Only the new VM gets this size; the VMware VM is not changed.")}
	for _, vm := range m.pickedVMs() {
		vm := vm
		cpus := vm.CPUs
		if cpus == 0 {
			cpus = 1
		}
		src := BytesShort(float64(vm.MemoryMB)*1048576) + ", " + plural(cpus, "processor")
		cur := "Same as on VMware"
		label := "Change size…"
		if sz := m.sizes[vm.ID]; sz != nil {
			cur, label = SizeText(sz), "Change…"
		}
		var curL *ui.Label
		curL = formHelp(cur)
		btn := ui.SecondaryButton(label, "", func() {
			server := ""
			if m.inv != nil {
				server = m.inv.Inventory.Server
			}
			OpenSizeWindow(m.ctx, m.api, m.Post, SizeOpen{VM: vm.ID, Name: vm.Name, Server: server, Size: m.sizes[vm.ID], Source: &SizeSource{MemoryMB: vm.MemoryMB, CPUs: cpus}, OnSave: func(s *VMSize) {
				if s != nil {
					m.sizes[vm.ID] = s
					curL.Text = SizeText(s)
				} else {
					delete(m.sizes, vm.ID)
					curL.Text = "Same as on VMware"
				}
				m.relayout()
			}})
		})
		name := ui.Text(vm.Name, 12.5, ui.WeightSemibold, ui.ToneText)
		name.FixedW = 150
		srcL := formHelp(src)
		srcL.FixedW = 160
		curL.Grow = 1
		row := ui.HBox(10, name, srcL, curL, btn)
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	return ui.VBox(8, kids...)
}

// advancedBody is the Advanced fold.
func (m *NewMigration) advancedBody() ui.Widget {
	o := &m.opts
	sync := pageSelect([]ui.Option{{Value: "5", Text: "5 minutes (near real time)"}, {Value: "10", Text: "10 minutes"}, {Value: "15", Text: "15 minutes"}, {Value: "30", Text: "30 minutes"}, {Value: "60", Text: "hour"}, {Value: "120", Text: "2 hours"}, {Value: "240", Text: "4 hours"}, {Value: "720", Text: "12 hours"}, {Value: "1440", Text: "day"}}, strconv.Itoa(o.SyncMinutes))
	sync.OnChange = func(v string) { o.SyncMinutes, _ = strconv.Atoi(v) }
	conc := pageSelect([]ui.Option{{Value: "1", Text: "1"}, {Value: "2", Text: "2"}, {Value: "3", Text: "3"}, {Value: "4", Text: "4"}}, strconv.Itoa(o.Concurrency))
	conc.OnChange = func(v string) { o.Concurrency, _ = strconv.Atoi(v) }
	testOpts := []ui.Option{{Value: "", Text: "Disconnected (recommended)"}}
	for _, s := range m.switches {
		t := s.Name
		if s.Type != "" {
			t += " (" + s.Type + ")"
		}
		testOpts = append(testOpts, ui.Option{Value: s.Name, Text: t})
	}
	test := pageSelect(testOpts, o.TestSwitch)
	test.OnChange = func(v string) { o.TestSwitch = v }
	biz := formInput("", 0)
	biz.SetValue(o.BizMbps)
	biz.OnChange = func(s string) {
		o.BizMbps = strings.TrimSpace(s)
		if o.BizMbps == "" {
			o.BizMbps = "0"
		}
		m.renderNav()
	}
	off := formInput("", 0)
	off.SetValue(o.OffMbps)
	off.OnChange = func(s string) {
		o.OffMbps = strings.TrimSpace(s)
		if o.OffMbps == "" {
			o.OffMbps = "0"
		}
		m.renderNav()
	}
	var hours []ui.Option
	for h := 0; h < 24; h++ {
		hours = append(hours, ui.Option{Value: strconv.Itoa(h), Text: hour12(h)})
	}
	hs := pageSelect(hours, strconv.Itoa(o.BizStart))
	hs.OnChange = func(v string) { o.BizStart, _ = strconv.Atoi(v) }
	he := pageSelect(hours, strconv.Itoa(o.BizEnd))
	he.OnChange = func(v string) { o.BizEnd, _ = strconv.Atoi(v) }
	wc := pageSelect([]ui.Option{{Value: "0", Text: "As many as above"}, {Value: "1", Text: "1"}, {Value: "2", Text: "2"}, {Value: "3", Text: "3"}}, strconv.Itoa(o.WaveConc))
	wc.OnChange = func(v string) { o.WaveConc, _ = strconv.Atoi(v) }
	kids := []ui.Widget{
		pageField("Sync each VM every", sync), pageField("VMs copied at once", conc), pageField("Network for test VMs", test),
		pageField("Limit during business hours (Mbps, 0 for none)", biz), pageField("Limit at other times (Mbps, 0 for none)", off),
		pageField("Business hours, Monday to Friday", ui.HBox(8, hs, he)),
		pageField("VMs of one wave copied at once", wc),
		m.protectNote(),
	}
	if m.invType() == "vmware" {
		kids = append(kids, nwCheck("Application-consistent copies (VMware Tools quiesces the guest)", o.Quiesce, func(on bool) { o.Quiesce = on }))
	}
	return ui.VBox(10, kids...)
}

// protectNote is pgNote: what this computer protects on top of the plan's
// own limits, with Change.
func (m *NewMigration) protectNote() ui.Widget {
	t := formHelp(ProtectText(m.st.Production))
	t.Grow, t.Shrink = 1, true
	if m.OpenSettings == nil {
		return t
	}
	return ui.HBox(8, t, ui.NewLinkButton("Change", func() { m.OpenSettings("production") }))
}

// ProtectText says what production protection holds copies back for.
func ProtectText(v *PgView) string {
	s := v.settings()
	if s == nil {
		return "This computer's production protection is set in Help > Settings."
	}
	per := ""
	if s.MaxPerDatastore > 0 {
		per = fmt.Sprintf(" (%d per datastore)", s.MaxPerDatastore)
	}
	b := s.Bandwidth
	return fmt.Sprintf("This computer also protects production: copies wait while a datastore or volume would keep less than %d%% or %d GB free, stop below %d%% or %d GB, run at most %d at once%s, and use %s of bandwidth in all.",
		s.ReservePercent, s.ReserveGB, s.StopPercent, s.StopGB, s.MaxCopies, per,
		PlanThrottleText(&PlanThrottle{BusinessMbps: b.BusinessMbps, LimitMbps: b.LimitMbps, BusinessStart: b.BusinessStart, BusinessEnd: b.BusinessEnd}))
}

// hour12 is the business-hours choice as a 12-hour time (rule 148).
func hour12(h int) string {
	switch {
	case h == 0:
		return "12:00 AM"
	case h < 12:
		return strconv.Itoa(h) + ":00 AM"
	case h == 12:
		return "12:00 PM"
	}
	return strconv.Itoa(h-12) + ":00 PM"
}

// cutoverBody is the Cutover actions editor for the picked VMs.
func (m *NewMigration) cutoverBody() ui.Widget {
	if m.cx == nil {
		m.cx = NewCx()
	}
	var vms []InvVM
	picked := map[string]bool{}
	for _, vm := range m.pickedVMs() {
		picked[vm.ID] = true
	}
	for _, v := range m.invVMs {
		if picked[v.ID] {
			vms = append(vms, v)
		}
	}
	sort.SliceStable(vms, func(a, b int) bool { return vms[a].Name < vms[b].Name })
	server := ""
	if m.inv != nil {
		server = m.inv.Inventory.Server
	}
	return NewCxEditor(m.api, m.Post, func() *ui.Ctx { return m.ctx }, m.cx, vms, server)
}

// nwCheck is a tick box whose long label wraps beside it (nwCheck).
func nwCheck(text string, on bool, fn func(bool)) *ui.Checkbox {
	c := ui.NewCheckbox(text, on, fn)
	c.Side, c.Gap, c.Height, c.Wrap = 15, 8, 17, true
	c.FontSize, c.FzMin, c.Weight, c.ColorFn = 14, 10.5, ui.WeightNormal, mvColor("#1b2333")
	return c
}
