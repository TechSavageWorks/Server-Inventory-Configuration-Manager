package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Cutover actions (rule 119): per VM a new address, gateway and DNS
// servers, services to restart and one command in the guest after the
// fix-up; for the plan the re-IP rules (rule 219), the DNS records that
// move with a new address and scripts before and after each cutover
// (cxEditor, #mpCutover). Nothing changes until a cutover.

// DNSPreview is one VM's DNS preview (POST /api/cutover preview).
type DNSPreview struct {
	Key     string `json:"key"`
	VM      string `json:"vm"`
	FQDN    string `json:"fqdn"`
	Old     string `json:"old"`
	New     string `json:"new"`
	Block   string `json:"block"`
	Hash    string `json:"hash"`
	Notes   []string
	Changes []struct {
		Op, Type, Name, Zone, Data string
	}
}

// ChangeText is one record change in words.
func (p DNSPreview) ChangeText(i int) string {
	ch := p.Changes[i]
	op := "Remove "
	if ch.Op == "add" {
		op = "Add "
	}
	name := ch.Name
	if ch.Zone != "" {
		name += "." + ch.Zone
	}
	return op + ch.Type + " " + name + " → " + ch.Data
}

// CxEditor is cxEditor in a widget.
type CxEditor struct {
	*ui.Box
	api    API
	post   func(func())
	ctx    func() *ui.Ctx
	c      *Cx
	vms    []InvVM
	server string
	locked bool
	// OnChange runs after every edit.
	OnChange func()

	sets     []ReipSet
	usedBy   map[string][]string
	setsErr  string
	reipBox  *ui.Box
	notes    []func()
	previews []DNSPreview
	stale    bool
	busy     bool
	msg      string
	msgBad   bool
	dnsBox   *ui.Box
	prevBox  *ui.Box
	prevBtn  *ui.Button
	prevStat *ui.Label
	tags     map[string]*ui.Box
	guess    [4]string
}

func cxHeading(s string) *ui.Label {
	l := ui.Text(s, 13, 650, ui.ToneText)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#33445c"), ui.TwinText) }
	return l
}

func cxCard(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(4.2, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 1 + 8*x.Sp(), Right: 1 + 10*x.Sp(), Bottom: 1 + 8*x.Sp(), Left: 1 + 10*x.Sp()}}
	}
	return b
}

func noteLabel(s string, col string) *ui.Label {
	l := ui.Text(s, 12, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex(col), ui.TwinText) }
	return l
}

// NewCxEditor builds the editor for vms; server is the plan's VMware
// server (sent with the DNS preview).
func NewCxEditor(api API, post func(func()), ctx func() *ui.Ctx, c *Cx, vms []InvVM, server string) *CxEditor {
	e := &CxEditor{api: api, post: post, ctx: ctx, c: c, vms: vms, server: server, usedBy: map[string][]string{}, tags: map[string]*ui.Box{}}
	e.Box = ui.VBox(0)
	e.build()
	e.loadSets(nil)
	return e
}

func (e *CxEditor) relayout() {
	if x := e.ctx(); x != nil && x.UI != nil {
		x.UI.Layout()
	}
}

func (e *CxEditor) changed() {
	if e.previews != nil && !e.stale {
		e.stale = true
		e.drawPreviews()
	}
	if e.OnChange != nil {
		e.OnChange()
	}
}

func (e *CxEditor) field(label string, w ui.Widget, tag ui.Widget) ui.Widget {
	l := bodyText(label, 14, ui.WeightNormal, "#1b2333")
	head := ui.Widget(l)
	if tag != nil {
		h := ui.HBox(6, l, tag)
		h.Align = ui.AlignCenter
		head = h
	}
	b := ui.VBox(4, head, w)
	b.Style.Padding.Top = 8
	return b
}

func (e *CxEditor) input(val, ph string, on func(string)) *ui.TextField {
	f := ui.NewTextField(ph, nil)
	f.SetValue(val)
	f.Height, f.Pad, f.Disabled = 28, 2, e.locked
	f.OnChange = func(v string) { on(v); e.changed() }
	return f
}

func row3(a, b, c ui.Widget) ui.Widget {
	r := newEqualCols(3, 8.4)
	r.Children = []ui.Widget{a, b, c}
	return r
}

// loadSets is riLoad.
func (e *CxEditor) loadSets(done func()) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Sets   []ReipSet           `json:"sets"`
			UsedBy map[string][]string `json:"usedBy"`
		}
		err := e.api.Get(ctx, "/api/reip", &out)
		e.post(func() {
			if err != nil {
				e.setsErr = err.Error()
			} else {
				e.setsErr, e.sets, e.usedBy = "", out.Sets, out.UsedBy
				if e.usedBy == nil {
					e.usedBy = map[string][]string{}
				}
			}
			e.drawReip()
			if done != nil {
				done()
			}
			e.relayout()
		})
	}()
}

func (e *CxEditor) useSet(set ReipSet) {
	e.c.Reip = &CxReip{SetID: set.ID, Name: set.Name, Rules: RulesFrom(set.Rules)}
	e.drawReip()
	e.redrawNotes()
	e.changed()
	e.relayout()
}

func (e *CxEditor) redrawNotes() {
	for _, f := range e.notes {
		f()
	}
}

// drawReip is drawRi.
func (e *CxEditor) drawReip() {
	opts := []ui.Option{{Value: "", Text: "No rules: addresses stay unless typed for a VM below"}}
	have := false
	cur := ""
	for _, s := range e.sets {
		opts = append(opts, ui.Option{Value: s.ID, Text: s.Name + " (" + plural(len(s.Rules), "rule") + ")"})
		if e.c.Reip != nil && e.c.Reip.SetID == s.ID {
			have, cur = true, s.ID
		}
	}
	if e.c.Reip != nil && !have {
		name := e.c.Reip.Name
		if name == "" {
			name = "This plan's rules"
		}
		opts = append(opts, ui.Option{Value: "__own", Text: name + " (this plan's copy)"})
		cur = "__own"
	}
	sel := pageSelect(opts, cur)
	sel.Disabled = e.locked
	sel.OnChange = func(v string) {
		switch v {
		case "__own":
			return
		case "":
			e.c.Reip = nil
			e.drawReip()
			e.redrawNotes()
			e.changed()
			e.relayout()
		default:
			for _, s := range e.sets {
				if s.ID == v {
					e.useSet(s)
				}
			}
		}
	}
	mg := ui.SecondaryButton("Manage rule sets…", "", func() {
		setID := ""
		if e.c.Reip != nil {
			setID = e.c.Reip.SetID
		}
		e.openRuleSets(setID)
	})
	mg.Disabled = e.locked
	head := ui.HBox(8, e.field("Rule set", sel, nil), mg)
	head.Align = ui.AlignEnd
	kids := []ui.Widget{head}
	if e.setsErr != "" {
		kids = append(kids, noteLabel("The saved rule sets could not be read: "+e.setsErr, "#9b2c22"))
	}
	if e.c.Reip != nil {
		for _, r := range e.c.Reip.Rules {
			var errs []string
			o := RulesOut([]ReipRule{r}, &errs)
			t := "Not complete: " + strings.Join(errs, ". ")
			if len(o) > 0 {
				t = RuleText(o[0])
			}
			kids = append(kids, noteLabel("•  "+t, "#1f2937"))
		}
		n := 0
		for _, v := range e.vms {
			if r := e.c.Resolve(v); r != nil && r.From == "rule" && r.Addr != "" {
				n++
			}
		}
		kids = append(kids, formHelp(fmt.Sprintf("%d of %s get a new address from these rules. Each VM below says what it gets.", n, plural(len(e.vms), "VM"))))
	}
	e.reipBox.Children = kids
}

func (e *CxEditor) build() {
	e.reipBox = ui.VBox(4)
	cards := ui.VBox(5.6)
	kids := []ui.Widget{below(7, cxHeading("Re-IP rules")), below(2.8, e.reipBox), below(7, cxHeading("Each VM")), below(2.8, cards)}
	e.drawReip()
	for _, vm := range e.vms {
		cards.Children = append(cards.Children, e.vmCard(vm))
	}
	kids = append(kids, below(10.5, formHelp("A new address replaces the recorded one during the fix-up, which needs Fix up: a typed address goes on the VM's first adapter, a rule's on the adapter whose address it matches. Services restart and the command runs inside the new VM through PowerShell Direct after the fix-up; a failure is reported on the VM and does not undo the cutover.")))
	kids = append(kids, below(10.5, cxHeading("DNS records")))
	kids = append(kids, e.dnsPart()...)
	kids = append(kids, below(7, cxHeading("Scripts on this computer")))
	pre := e.input(e.c.Pre, "None", func(v string) { e.c.Pre = v })
	post := e.input(e.c.Post, "None", func(v string) { e.c.Post = v })
	mins := e.input(e.c.Minutes, "10", func(v string) { e.c.Minutes = strings.TrimSpace(v) })
	browse := func(f *ui.TextField) ui.Widget {
		f.Grow = 1
		b := PathBrowse(e.api, e.post, f, nil, PathPick{Kind: "file", Filter: "script", Title: "Choose a .ps1, .cmd, .bat or .exe file to run on this computer"})
		return ui.HBox(4.2, f, b)
	}
	kids = append(kids, below(2.8, row3(e.field("Before each cutover (a failure stops that cutover)", browse(pre), nil), e.field("After each cutover and its fix-up", browse(post), nil), e.field("Time limit for each script (minutes)", mins, nil))))
	last := below(10.5, formHelp("Scripts run here with your Windows account (PowerShell scripts with execution policy RemoteSigned), once per VM, and get SIMM_PHASE, SIMM_PLAN, SIMM_VM, SIMM_OLD_ADDRESS, SIMM_NEW_ADDRESS, SIMM_HYPERV_ID and SIMM_HOST. Their output goes to the VM's log."))
	last.Style.Padding.Bottom = 10.5
	kids = append(kids, last)
	e.Children = kids
}

func (e *CxEditor) vmCard(vm InvVM) ui.Widget {
	x := e.c.VMs[vm.ID]
	if x == nil {
		x = &CxVM{}
		e.c.VMs[vm.ID] = x
	}
	var nic InvNIC
	if len(vm.NICs) > 0 {
		nic = vm.NICs[0]
	}
	now := ""
	for _, a := range nic.StaticAddresses {
		if now == "" {
			now = a
		}
	}
	for _, a := range nic.IPAddresses {
		if now == "" && !strings.Contains(a, ":") {
			now = a
		}
	}
	if now == "" {
		now = vm.IPAddress
	}
	nowText := "No address recorded"
	if now != "" {
		nowText = "Now " + IPMaskText(now)
		if nic.DHCP {
			nowText += " (DHCP)"
		}
		nowText += " on its first adapter"
	}
	rn := noteLabel("", "#1f6a3a")
	head := ui.HBox(7, bodyText(vm.Name, 14, ui.WeightBold, "#1b2333"), bodyText(nowText, 12, ui.WeightNormal, "#596b80"))
	head.Align, head.Wrap, head.RowGap = ui.AlignCenter, true, 4
	kids := []ui.Widget{head, rn}
	lin := vm.IsLinux()
	if lin {
		kids = append(kids, inked(formHelp("Linux: a new address is put on by the Linux fix-up over SSH, which rewrites the network file that holds the old one. Service restarts and a command run inside Windows only."), "#6a7a8e"))
	}
	ai := e.input(x.Address, "Keep the old address", func(v string) { x.Address = v })
	gi := e.input(x.Gateway, "None", func(v string) { x.Gateway = v })
	di := e.input(x.DNS, "Keep the old ones", func(v string) { x.DNS = v })
	kids = append(kids, row3(e.field("New address and subnet mask", ai, nil), e.field("New gateway", gi, nil), e.field("New DNS servers", di, nil)))
	var draw func()
	keep := nwCheck("Keep its recorded address (the re-IP rules do not apply to it)", x.Keep, func(on bool) { x.Keep = on; draw(); e.changed(); e.relayout() })
	keep.Disabled = e.locked
	kids = append(kids, below(8, keep))
	draw = func() {
		r := e.c.Resolve(vm)
		for _, f := range []*ui.TextField{ai, gi, di} {
			f.Disabled = e.locked || x.Keep
		}
		defer func() { rn.Hidden = rn.Text == "" }()
		rn.Text = ""
		rn.ColorFn = func(c *ui.Ctx) ui.Color { return c.Theme.Themed(ui.Hex("#1f6a3a"), ui.TwinText) }
		if r != nil && r.From == "rule" {
			rn.Text = fmt.Sprintf("New: %s on adapter %d from the rule %s → %s", IPMaskText(r.Addr), r.NIC, IPMaskText(r.Rule.From), IPMaskText(r.Rule.To))
			ai.Placeholder = "From the rule: " + IPMaskText(r.Addr)
			gi.Placeholder = "None"
			if r.Rule.Gateway != "" {
				gi.Placeholder = "From the rule: " + r.Rule.Gateway
			}
			di.Placeholder = "Keep the old ones"
			if len(r.Rule.DNSServers) > 0 {
				di.Placeholder = "From the rule: " + strings.Join(r.Rule.DNSServers, ", ")
			}
			return
		}
		ai.Placeholder, gi.Placeholder, di.Placeholder = "Keep the old address", "None", "Keep the old ones"
		if r != nil && r.From == "hand" {
			rn.Text = "New: " + IPMaskText(r.Addr) + ", typed for this VM"
		} else if r != nil && r.Why != "" && e.c.Reip != nil {
			rn.Text = "Keeps its address: " + r.Why
			rn.ColorFn = func(c *ui.Ctx) ui.Color { return c.Theme.Themed(ui.Hex("#4a5568"), ui.TwinText) }
		}
	}
	ai.OnChange = func(v string) { x.Address = v; draw(); e.changed(); e.relayout() }
	e.notes = append(e.notes, draw)
	draw()
	win := func(f *ui.TextField) *ui.TextField {
		if lin {
			f.Disabled, f.Placeholder = true, "Windows VMs only"
			f.SetValue("")
		}
		return f
	}
	svc := win(e.input(x.Services, "None (service names, commas between)", func(v string) { x.Services = v }))
	cmd := win(e.input(x.Command, "None", func(v string) { x.Command = v }))
	cm := win(e.input(x.CmdMinutes, "10", func(v string) { x.CmdMinutes = strings.TrimSpace(v) }))
	kids = append(kids, row3(e.field("Services to restart, in order", svc, nil), e.field("Command to run in Windows after the fix-up", cmd, nil), e.field("Command time limit (minutes)", cm, nil)))
	return cxCard(kids...)
}

func hbTag(text, fill, ink, tip string) ui.Widget {
	l := ui.Text(text, 10.5, 650, ui.ToneText)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex(ink), ui.TwinText) }
	b := ui.HBox(0, l)
	b.Tooltip = tip
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), Radius: 8, Padding: ui.Insets{Left: 6, Right: 6}}
	}
	return b
}

// retag is the field's Set by you or Suggested tag.
func (e *CxEditor) retag(k string) {
	h := e.tags[k]
	if h == nil {
		return
	}
	mine, val, g, why := e.c.Mine.Server, e.c.DNS.Server, e.guess[0], e.guess[2]
	if k == "zone" {
		mine, val, g, why = e.c.Mine.Zone, e.c.DNS.Zone, e.guess[1], e.guess[3]
	}
	h.Children = nil
	switch {
	case mine:
		h.Children = []ui.Widget{hbTag("Set by you", "#e9f6ee", "#17663a", "")}
	case val != "" && val == g:
		h.Children = []ui.Widget{hbTag("Suggested", "#e6eefb", "#1d4ed8", why)}
	}
}

func (e *CxEditor) dnsPart() []ui.Widget {
	srv, zone, ws, wz := CxGuess(e.vms)
	e.guess = [4]string{srv, zone, ws, wz}
	if !e.c.Mine.Server && e.c.DNS.Server == "" {
		e.c.DNS.Server = srv
	}
	if !e.c.Mine.Zone && e.c.DNS.Zone == "" {
		e.c.DNS.Zone = zone
	}
	e.dnsBox = ui.VBox(6)
	e.dnsBox.Style.Padding.Top = 6
	e.dnsBox.Hidden = !e.c.DNS.Enabled
	on := nwCheck("When a VM gets a new address, move its A record and PTR record on a Windows DNS server at the cutover (the records are read first and saved, and Roll back puts them back)", e.c.DNS.Enabled, func(v bool) {
		e.c.DNS.Enabled = v
		e.dnsBox.Hidden = !v
		e.changed()
		e.relayout()
	})
	on.Disabled = e.locked
	e.tags["server"], e.tags["zone"] = ui.HBox(0), ui.HBox(0)
	ds := e.input(e.c.DNS.Server, "dc01.example.com", func(v string) { e.c.DNS.Server, e.c.Mine.Server = v, true; e.retag("server") })
	dz := e.input(e.c.DNS.Zone, "From each VM's host name", func(v string) { e.c.DNS.Zone, e.c.Mine.Zone = v, true; e.retag("zone") })
	e.retag("server")
	e.retag("zone")
	auto := "wait"
	if e.c.DNS.Auto {
		auto = "auto"
	}
	am := pageSelect([]ui.Option{{Value: "wait", Text: "Wait for me to approve each cutover"}, {Value: "auto", Text: "Change them at cutover when approved below"}}, auto)
	am.Disabled = e.locked
	am.OnChange = func(v string) { e.c.DNS.Auto = v == "auto"; e.changed() }
	e.prevBtn = ui.SecondaryButton("Preview DNS changes", "", e.preview)
	e.prevBtn.Disabled = e.locked
	e.prevStat = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	e.prevStat.Wrap, e.prevStat.Grow, e.prevStat.Shrink = true, 1, true
	pv := ui.HBox(12, e.prevBtn, e.prevStat)
	pv.Align = ui.AlignCenter
	e.prevBox = ui.VBox(6)
	e.dnsBox.Children = []ui.Widget{
		row3(e.field("Windows DNS server", ds, e.tags["server"]), e.field("Zone", dz, e.tags["zone"]), e.field("At cutover", am, nil)),
		formHelp("Reached through PowerShell remoting with your Windows account, which needs to manage DNS on that server. Only the A record of the VM's name and the PTR records of its old and new address change; other records are listed and left alone."),
		pv, e.prevBox,
	}
	return []ui.Widget{below(8, on), e.dnsBox}
}

func (e *CxEditor) say(text string, bad bool) {
	e.msg, e.msgBad = text, bad
	e.prevStat.Text, e.prevStat.Tone = text, ui.ToneMuted
	if bad {
		e.prevStat.Tone = ui.ToneBad
	}
	e.relayout()
}

// preview reads the DNS server (changes nothing).
func (e *CxEditor) preview() {
	s := e.c.Settings(e.vms)
	if s.Error != "" {
		e.say(s.Error+".", true)
		return
	}
	moving := []CxVMOut{}
	for _, v := range e.c.Moving(e.vms) {
		own := CxVMOut{VMID: v.ID, Name: v.Name}
		for _, o := range s.VMs {
			if o.VMID == v.ID {
				own = o
			}
		}
		moving = append(moving, own)
	}
	if len(moving) == 0 {
		e.say("Give at least one VM a new address, typed or from a re-IP rule, first.", true)
		return
	}
	e.busy = true
	e.prevBtn.Text, e.prevBtn.Disabled = "Reading the DNS server…", true
	e.say("", false)
	body := map[string]any{"action": "preview", "server": e.server, "dns": s.DNS, "reip": s.Reip, "vms": moving}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			Previews []DNSPreview `json:"previews"`
		}
		err := e.api.Post(ctx, "/api/cutover", body, &out)
		e.post(func() {
			e.busy = false
			e.prevBtn.Text, e.prevBtn.Disabled = "Preview DNS changes", e.locked
			if err != nil {
				e.say(err.Error(), true)
				return
			}
			e.previews, e.stale = out.Previews, false
			for k, h := range e.c.DNS.Approved {
				ok := false
				for _, p := range e.previews {
					ok = ok || (strings.ToLower(p.Key) == k && p.Hash == h)
				}
				if !ok {
					delete(e.c.DNS.Approved, k)
				}
			}
			e.say("Read "+s.DNS.Server+". Nothing was changed.", false)
			e.drawPreviews()
			if e.OnChange != nil {
				e.OnChange()
			}
			e.relayout()
		})
	}()
}

func (e *CxEditor) drawPreviews() {
	e.prevBox.Children = nil
	if e.previews == nil {
		return
	}
	if e.stale {
		e.prevBox.Children = append(e.prevBox.Children, noteLabel("The settings changed since this preview. Preview again before you approve.", "#7a5410"))
	}
	for _, p := range e.previews {
		p := p
		title := p.VM
		if p.FQDN != "" {
			title += " (" + p.FQDN + ")"
		}
		head := ui.HBox(10, ui.Text(title, 12.5, ui.WeightBold, ui.ToneText))
		if p.Old != "" || p.New != "" {
			o, n := p.Old, p.New
			if o == "" {
				o = "?"
			}
			if n == "" {
				n = "?"
			}
			head.Children = append(head.Children, ui.Text(o+" to "+n, 12, ui.WeightNormal, ui.ToneMuted))
		}
		kids := []ui.Widget{head}
		if p.Block != "" {
			kids = append(kids, noteLabel("Cannot change: "+p.Block, "#9b2c22"))
		}
		for i := range p.Changes {
			kids = append(kids, noteLabel("•  "+p.ChangeText(i), "#1f2937"))
		}
		for _, n := range p.Notes {
			kids = append(kids, formHelp(n))
		}
		if p.Block == "" && p.Hash != "" && len(p.Changes) > 0 {
			k := strings.ToLower(p.Key)
			cb := ui.NewCheckbox("Approve these changes for "+p.VM+"'s cutover", e.c.DNS.Approved[k] == p.Hash && !e.stale, func(on bool) {
				if on {
					e.c.DNS.Approved[k] = p.Hash
				} else {
					delete(e.c.DNS.Approved, k)
				}
				if e.OnChange != nil {
					e.OnChange()
				}
			})
			cb.Disabled = e.locked || e.stale
			kids = append(kids, cb)
		}
		e.prevBox.Children = append(e.prevBox.Children, cxCard(kids...))
	}
}

// openRuleSets is riOpen: the rule set manager, Use applies a set here.
func (e *CxEditor) openRuleSets(setID string) {
	x := e.ctx()
	if x == nil {
		return
	}
	m := &ruleSets{e: e}
	m.open(x, setID)
}

// ruleSets is #riDialog.
type ruleSets struct {
	e     *CxEditor
	x     *ui.Ctx
	dlg   *ui.Dialog
	edit  *ReipSet
	rules []ReipRule
	name  *ui.TextField
	sets  *ui.Box
	table *ui.Box
	used  *ui.Label
	why   *ui.Label
	save  *ui.Button
	del   *ui.Button
	use   *ui.Button
}

func (m *ruleSets) open(x *ui.Ctx, setID string) {
	m.x = x
	m.sets = ui.HBox(8)
	m.sets.Wrap, m.sets.RowGap = true, 8
	m.name = ui.NewTextField("Datacenter B", nil)
	m.name.Height, m.name.Pad = 28, 2
	m.table = ui.VBox(10)
	add := ui.SecondaryButton("Add a rule", "", func() {
		if m.edit == nil {
			return
		}
		m.rules = append(m.rules, ReipRule{})
		m.draw()
	})
	m.used = formHelp("")
	m.why = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	m.why.Wrap = true
	m.del = ui.SecondaryButton("Delete…", "", m.delete)
	m.save = ui.SecondaryButton("Save rule set", "", m.saveSet)
	m.use = ui.PrimaryButton("Use for this plan", func() {
		if m.edit == nil || m.edit.ID == "" {
			return
		}
		for _, s := range m.e.sets {
			if s.ID == m.edit.ID {
				m.e.useSet(s)
				m.dlg.Close()
			}
		}
	})
	acts := ui.HBox(5.6, m.del, m.save, m.use)
	body := ui.VBox(8, m.sets, below(8, wideField("Name", m.name)), m.table, below(8.4, ui.HBox(8, add, ui.Spacer())),
		below(8.4, formHelp("A VM whose recorded address is in a source subnet gets the same host part in the target subnet, with that rule's gateway and DNS servers, when it is cut over. 10.1.20.15 in 10.1.20.0 / 255.255.255.0 becomes 172.16.40.15 in 172.16.40.0 / 255.255.255.0. The first rule that matches is used. A VM's own new address, typed in its cutover actions, wins over the rules.")),
		m.used, below(8.4, acts), m.why)
	m.dlg = actDialog(x, "Re-IP rule sets", body)
	m.pick(setID)
	m.dlg.Show(x)
}

func (m *ruleSets) pick(setID string) {
	var set *ReipSet
	for i := range m.e.sets {
		if m.e.sets[i].ID == setID || (set == nil && setID == "" && i == 0) {
			set = &m.e.sets[i]
		}
	}
	m.editSet(set)
}

// editSet is riEdit.
func (m *ruleSets) editSet(set *ReipSet) {
	if set != nil {
		m.edit = &ReipSet{ID: set.ID, Name: set.Name}
		m.rules = RulesFrom(set.Rules)
	} else {
		m.edit = &ReipSet{}
		m.rules = []ReipRule{{}}
	}
	m.name.SetValue(m.edit.Name)
	m.draw()
}

// draw is riDraw.
func (m *ruleSets) draw() {
	m.sets.Children = nil
	if m.e.setsErr != "" {
		m.sets.Children = append(m.sets.Children, noteLabel(m.e.setsErr, "#9b2c22"))
	}
	for i := range m.e.sets {
		s := m.e.sets[i]
		b := ui.SecondaryButton(s.Name+" ("+plural(len(s.Rules), "rule")+")", "", func() { m.editSet(&s) })
		b.Active = m.edit != nil && m.edit.ID == s.ID
		if u := m.e.usedBy[s.ID]; len(u) > 0 {
			b.Tooltip = "Used by " + strings.Join(u, ", ")
		}
		m.sets.Children = append(m.sets.Children, b)
	}
	nb := "New rule set"
	if m.edit != nil && m.edit.ID == "" {
		nb = "New rule set (not saved yet)"
	}
	m.sets.Children = append(m.sets.Children, ui.SecondaryButton(nb, "", func() { m.editSet(nil) }))
	m.del.Disabled = m.edit == nil || m.edit.ID == ""
	m.use.Disabled = m.del.Disabled
	m.used.Text = ""
	if m.edit != nil && m.edit.ID != "" {
		if u := m.e.usedBy[m.edit.ID]; len(u) > 0 {
			m.used.Text = "Used by " + strings.Join(u, ", ") + ". Saving changes the rules of those plans too; VMs already cut over keep the address they got."
		}
	}
	m.used.Hidden = m.used.Text == ""
	head := newEqualCols(4, 10)
	head.Reserve = 66
	for _, h := range []string{"Source subnet and mask", "Target subnet and mask", "Gateway", "DNS servers"} {
		l := ui.Text(h, 12, ui.WeightSemibold, ui.ToneText)
		l.Wrap, l.Center = true, true
		head.Children = append(head.Children, l)
	}
	head.Children = append(head.Children, ui.Spacer())
	hr := head
	m.table.Children = []ui.Widget{hr}
	for i := range m.rules {
		i := i
		r := &m.rules[i]
		cells := newEqualCols(4, 10)
		for _, f := range []struct {
			v  *string
			ph string
		}{{&r.From, "10.1.20.0 255.255.255.0"}, {&r.To, "172.16.40.0 255.255.255.0"}, {&r.Gateway, "172.16.40.1"}, {&r.DNS, "172.16.0.10, 172.16.0.11"}} {
			f := f
			t := ui.NewTextField(f.ph, func(v string) { *f.v = v })
			t.SetValue(*f.v)
			t.Height, t.Pad = 28, 2
			cells.Children = append(cells.Children, t)
		}
		cells.Reserve = 66
		rm := ui.SecondaryButton("Remove", "", func() {
			m.rules = append(m.rules[:i], m.rules[i+1:]...)
			m.draw()
		})
		rm.FixedW = 66
		rm.Disabled = len(m.rules) < 2
		rm.Tooltip = fmt.Sprintf("Remove rule %d", i+1)
		if rm.Disabled {
			rm.Tooltip = "A rule set holds at least one rule"
		}
		cells.Children = append(cells.Children, rm)
		m.table.Children = append(m.table.Children, cells)
	}
	if m.x != nil && m.x.UI != nil {
		m.x.UI.Layout()
	}
}

func (m *ruleSets) say(text string) {
	m.why.Text = text
	if m.x != nil && m.x.UI != nil {
		m.x.UI.Layout()
	}
}

// saveSet is riSave.
func (m *ruleSets) saveSet() {
	if m.edit == nil {
		return
	}
	var errs []string
	rules := RulesOut(m.rules, &errs)
	if len(errs) > 0 {
		m.say(strings.Join(errs, ". ") + ".")
		return
	}
	if len(rules) == 0 {
		m.say("Add at least one rule.")
		return
	}
	m.save.Disabled = true
	m.say("Saving…")
	body := map[string]any{"action": "save", "set": map[string]any{"id": m.edit.ID, "name": strings.TrimSpace(m.name.Value), "rules": rules}}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Set          ReipSet  `json:"set"`
			PlansChanged []string `json:"plansChanged"`
		}
		err := m.e.api.Post(ctx, "/api/reip", body, &out)
		m.e.post(func() {
			m.save.Disabled = false
			if err != nil {
				m.say(err.Error())
				return
			}
			msg := "Saved " + out.Set.Name + "."
			if len(out.PlansChanged) > 0 {
				msg += " The rules of " + strings.Join(out.PlansChanged, ", ") + " changed too."
			}
			m.say(msg)
			saved := out.Set
			m.e.loadSets(func() {
				m.pick(saved.ID)
				if m.e.c.Reip != nil && m.e.c.Reip.SetID == saved.ID {
					m.e.useSet(saved)
				}
				m.say(msg)
			})
		})
	}()
}

// delete is riDelete with the page's question.
func (m *ruleSets) delete() {
	if m.edit == nil || m.edit.ID == "" {
		return
	}
	id, name := m.edit.ID, m.edit.Name
	text := "No plan uses it."
	if u := m.e.usedBy[id]; len(u) > 0 {
		text = "The plans that use it (" + strings.Join(u, ", ") + ") keep their own copy of its rules."
	}
	var d *ui.Dialog
	yes := ui.PrimaryButton("Delete", func() {
		d.Close()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := m.e.api.Post(ctx, "/api/reip", map[string]any{"action": "delete", "id": id}, nil)
			m.e.post(func() {
				if err != nil {
					m.say(err.Error())
					return
				}
				m.e.loadSets(func() { m.pick(""); m.say("Deleted " + name + ".") })
			})
		}()
	})
	d = ui.NewDialog("Delete the rule set "+name+"?", formHelp(text), ui.SecondaryButton("Cancel", "", func() { d.Close() }), yes)
	d.Show(m.x)
}

// CutoverActionsWin is #mpCutover for a plan.
type CutoverActionsWin struct {
	s      *PlanSettings
	id     string
	ed     *CxEditor
	vms    []InvVM
	dlg    *ui.Dialog
	save   *ui.Button
	status *ui.Label
	closed bool
}

// planCxVMs is mpCxVMs: the plan's VMs not cut over, as the VMware
// inventory recorded them.
func planCxVMs(p *Plan, inv []InvVM) []InvVM {
	var out []InvVM
	for _, v := range p.VMs {
		if v.State == "done" {
			continue
		}
		x := InvVM{ID: v.ID, Name: v.Name}
		for _, i := range inv {
			if i.ID == v.ID {
				x = i
			}
		}
		out = append(out, x)
	}
	return out
}

// openCutoverActions reads the inventory, then opens the window.
func (s *PlanSettings) openCutoverActions() {
	p := s.plan()
	if p == nil || s.ctx == nil {
		return
	}
	id := p.ID
	s.cxBtn.Disabled = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Inventory *struct {
				VMs []InvVM `json:"vms"`
			} `json:"inventory"`
		}
		err := s.api.Get(ctx, "/api/vmware/inventory", &out)
		s.post(func() {
			s.cxBtn.Disabled = false
			var inv []InvVM
			if err == nil && out.Inventory != nil {
				inv = out.Inventory.VMs
			}
			for i := range s.state.Plans {
				if s.state.Plans[i].ID == id {
					s.cx = s.showCutoverActions(&s.state.Plans[i], inv)
				}
			}
		})
	}()
}

func (s *PlanSettings) showCutoverActions(p *Plan, inv []InvVM) *CutoverActionsWin {
	w := &CutoverActionsWin{s: s, id: p.ID, vms: planCxVMs(p, inv)}
	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.status.Wrap, w.status.Grow, w.status.Shrink = true, 1, true
	w.save = ui.SecondaryButton("Save cutover actions", "", w.saveActions)
	var body ui.Widget
	if len(w.vms) == 0 {
		body = formHelp("Every VM of this plan is cut over.")
		w.save.Disabled = true
	} else {
		w.ed = NewCxEditor(s.api, s.post, func() *ui.Ctx { return s.ctx }, CxFromSettings(p.Settings.CutoverActions), w.vms, p.Server)
		body = w.ed
	}
	row := ui.HBox(8, w.save, w.status)
	row.Align = ui.AlignCenter
	// #mpCutoverBody { max-height:62vh; overflow:auto }: Save stays in view.
	list := ui.NewScroll(body)
	list.Grow, list.Gutter, list.BarW = 0, true, 15
	list.Between = func(x *ui.Ctx) (float64, float64) { return 0, x.WindowSize().H * .62 }
	w.dlg = actDialog(s.ctx, "Cutover actions", ui.VBox(8, list, row))
	w.dlg.OnClose = func() { w.closed = true }
	w.dlg.Show(s.ctx)
	return w
}

func (w *CutoverActionsWin) say(text string, bad bool) {
	w.status.Text, w.status.Tone = text, ui.ToneMuted
	if bad {
		w.status.Tone = ui.ToneBad
	}
	w.s.relayout()
}

// saveActions is mpCutoverSave.
func (w *CutoverActionsWin) saveActions() {
	if w.ed == nil {
		return
	}
	st := w.ed.c.Settings(w.vms)
	if st.Error != "" {
		w.say(st.Error+".", true)
		return
	}
	var actions any = st
	if st.Empty {
		actions = nil
	}
	w.say("Saving…", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := w.s.api.Post(ctx, "/api/plans", map[string]any{"action": "cutoverActions", "id": w.id, "cutoverActions": actions}, nil)
		w.s.post(func() {
			if err != nil {
				w.say(err.Error(), true)
				return
			}
			w.say("Saved. The next cutovers use them.", false)
		})
		w.s.Load()
	}()
}

var _ = json.Marshal
