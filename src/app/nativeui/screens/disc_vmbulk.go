package screens

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The selected VMs' actions in Virtualization Platforms' VM list
// (renderVmBulkInto for "list", vmBulkDialogShow), the VM page's console,
// log and drive actions (vmConsoleButtons, vaInto) and the role badges
// (roleBadges): Select by…, the wave select with Put in wave, Hold,
// Exclude and Include, SQL and DC checks…, Prepare on VMware…, Networks
// of these VMs… and Add to a migration plan.

// vmBulkTitles is the drawer's title per panel (vmBulkTitles).
var vmBulkTitles = map[string]string{"prepare": "Prepare the selected VMs on VMware", "networks": "Networks the selected VMs use", "preflight": "SQL and DC checks of the selected VMs"}

// planLocked is vmPlanLocked.
func (s *VmPlatforms) planLocked() bool {
	return s.busy || s.st.b("running") && vmIsReadAction(s.st.s("action"))
}

// ---- Waves (vmWaveList, vmWaveNumbers, vmPlaceVms).

func (m *vmModel) waves() []jv {
	if m.plan == nil {
		return nil
	}
	return m.plan.a("waves")
}

func (m *vmModel) waveInfo(n int) jv {
	for _, w := range m.waves() {
		if w.i("wave") == n {
			return w
		}
	}
	return nil
}

// waveEnsure is vmWaveEnsure.
func (m *vmModel) waveEnsure(n int) {
	if m.waveInfo(n) != nil {
		return
	}
	l, _ := m.plan["waves"].([]any)
	l = append(l, map[string]any{"wave": float64(n), "title": "Wave " + strconv.Itoa(n), "reason": "", "edited": true})
	sort.SliceStable(l, func(i, j int) bool {
		a, _ := l[i].(map[string]any)
		b, _ := l[j].(map[string]any)
		return jv(a).n("wave") < jv(b).n("wave")
	})
	m.plan["waves"] = l
}

// waveNumbers is vmWaveNumbers.
func (m *vmModel) waveNumbers() []int {
	set := map[int]bool{}
	for _, w := range m.waves() {
		set[w.i("wave")] = true
	}
	if m.plan != nil {
		for _, p := range m.plan.a("vms") {
			if !p.b("exclude") && !p.b("hold") && p.i("wave") > 0 {
				set[p.i("wave")] = true
			}
		}
	}
	var out []int
	for n := range set {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// waveTitle is vmWaveTitle.
func (m *vmModel) waveTitle(n int) string {
	t := "Wave " + strconv.Itoa(n)
	if w := m.waveInfo(n); w != nil && w.s("title") != "" && !strings.EqualFold(w.s("title"), t) {
		t += ": " + w.s("title")
	}
	return t
}

// vmLaneOf is vmLaneOf.
func vmLaneOf(p jv) string {
	switch {
	case p.b("exclude"):
		return "exclude"
	case p.b("hold"):
		return "hold"
	case p.i("wave") > 0:
		return strconv.Itoa(p.i("wave"))
	}
	return "none"
}

// placeVMs is vmPlaceVms: where is a wave number, "new", "none", "hold",
// "exclude" or "include"; the answer is the error to show.
func (m *vmModel) placeVMs(ids []string, where string) string {
	wave := 0
	if where == "new" {
		nums := m.waveNumbers()
		wave = 1
		if len(nums) > 0 {
			wave = nums[len(nums)-1] + 1
		}
		if wave > 99 {
			return "There are already 99 waves."
		}
	} else if n, err := strconv.Atoi(where); err == nil {
		wave = n
	}
	for _, id := range ids {
		p := m.planEntry(id)
		if p == nil {
			continue
		}
		switch {
		case where == "hold":
			p["hold"], p["exclude"] = true, false
		case where == "exclude":
			p["exclude"], p["hold"] = true, false
		case where == "include":
			p["exclude"], p["hold"] = false, false
		case where == "none":
			p["wave"], p["hold"], p["exclude"] = float64(0), false, false
		default:
			p["wave"], p["hold"], p["exclude"] = float64(wave), false, false
			m.waveEnsure(wave)
		}
		// vmHand: placed by hand.
		p["manual"], p["why"] = true, ""
	}
	return ""
}

// bulkSave is vmBulkSave.
func (v *vmInv) bulkSave(msg string) {
	if v.s.planLocked() {
		v.say("Wait for the current step to finish.", false)
		v.s.relayout()
		return
	}
	v.s.savePlan(msg)
}

// ---- The bulk row: Select by… and the wave select.

// pickByOptions is vmPickByOptions.
func (v *vmInv) pickByOptions() []ui.Option {
	m := v.m()
	vms := m.vms()
	count := func(f func(jv) bool) int {
		n := 0
		for _, vm := range vms {
			if f(vm) {
				n++
			}
		}
		return n
	}
	out := []ui.Option{{Value: "", Text: "Select by…"}}
	for _, g := range [][2]string{{"Host", "host"}, {"Cluster", "cluster"}, {"Folder", "folder"}} {
		names := map[string]bool{}
		for _, vm := range vms {
			if k := vm.s(g[1]); k != "" {
				names[k] = true
			}
		}
		var keys []string
		for k := range names {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 200 {
			keys = keys[:200]
		}
		for _, k := range keys {
			key, field := k, g[1]
			out = append(out, ui.Option{Group: g[0], Text: k + " (" + strconv.Itoa(count(func(vm jv) bool { return vm.s(field) == key })) + ")", Value: field + "\x00" + k})
		}
	}
	if m.plan != nil {
		for _, n := range m.waveNumbers() {
			out = append(out, ui.Option{Group: "Wave", Text: m.waveTitle(n), Value: "wave\x00" + strconv.Itoa(n)})
		}
		for _, k := range [][2]string{{"hold", "On hold"}, {"exclude", "Not moving"}, {"none", "Not in a wave"}} {
			out = append(out, ui.Option{Group: "Wave", Text: k[1], Value: "lane\x00" + k[0]})
		}
	}
	for _, r := range [][2]string{{"ready", "Ready"}, {"review", "Review first"}, {"blocked", "Blocked"}} {
		st := r[0]
		out = append(out, ui.Option{Group: "Readiness", Text: r[1] + " (" + strconv.Itoa(count(func(vm jv) bool { return m.status(vm) == st })) + ")", Value: "ready\x00" + st})
	}
	out = append(out, ui.Option{Group: "Power", Text: "Running", Value: "power\x00poweredOn"}, ui.Option{Group: "Power", Text: "Powered off", Value: "power\x00poweredOff"})
	return out
}

// pickBy is vmPickBy: ticks every VM the choice names.
func (v *vmInv) pickBy(value string) {
	parts := strings.SplitN(value, "\x00", 2)
	if len(parts) != 2 {
		return
	}
	m, kind, key := v.m(), parts[0], parts[1]
	var ids []string
	for _, vm := range m.vms() {
		p := m.planEntry(vm.s("id"))
		hit := false
		switch kind {
		case "host", "cluster", "folder":
			hit = vm.s(kind) == key
		case "wave", "lane":
			hit = p != nil && vmLaneOf(p) == key
		case "ready":
			hit = m.status(vm) == key
		case "power":
			on := vm.s("powerState") == "poweredOn"
			hit = on == (key == "poweredOn")
		}
		if hit {
			ids = append(ids, vm.s("id"))
		}
	}
	for _, id := range m.groupPick(ids) {
		v.vmList.Checked[id] = true
	}
	v.picksChanged()
	v.s.relayout()
}

// buildBulk makes the bulk row's selects (called by buildList).
func (v *vmInv) buildBulk() {
	v.pickByW = ui.NewSelect(nil, "", nil)
	v.pickByW.PageLook = true
	v.pickByW.Tooltip = "Select VMs by host, cluster, folder, wave, readiness or power"
	v.pickByW.OnChange = func(val string) {
		v.pickByW.Value = ""
		if val != "" {
			v.pickBy(val)
		}
	}
	v.waveSel = ui.NewSelect(nil, "", nil)
	v.waveSel.PageLook = true
	v.waveSel.Tooltip = "Wave for the selected VMs"
}

// syncBulk refreshes the selects and an open panel (renderVmBulkInto).
func (v *vmInv) syncBulk(n int) {
	m := v.m()
	v.pickByW.Options = v.pickByOptions()
	v.pickByW.Value = ""
	v.waveSel.Hidden = m.plan == nil
	if m.plan != nil {
		var opts []ui.Option
		for _, k := range m.waveNumbers() {
			opts = append(opts, ui.Option{Value: strconv.Itoa(k), Text: m.waveTitle(k)})
		}
		opts = append(opts, ui.Option{Value: "new", Text: "A new wave"}, ui.Option{Value: "none", Text: "No wave"})
		keep := false
		for _, o := range opts {
			keep = keep || o.Value == v.waveSel.Value
		}
		v.waveSel.Options = opts
		if !keep {
			v.waveSel.Value = opts[0].Value
		}
		v.waveSel.Disabled = n == 0
	}
	// vmBulkDialogShow(n ? vmBulkOpen : ''): a panel closes when nothing
	// is selected, and follows the selection while open.
	if v.bulkOpen != "" {
		if n == 0 {
			v.closeBulk()
		} else {
			v.fillBulk()
		}
	}
}

// bulkActs are the selection's plan actions (#vmListBulkActs with a plan).
func (v *vmInv) bulkActs(g string, ids []string) []vmAct {
	s, m := v.s, v.m()
	n := len(ids)
	var out []vmAct
	// SQL and DC checks…: with nothing ticked, the VMs named like a
	// domain controller or SQL Server are ticked and checked.
	pfTip := "Select the VMs named like domain controllers or SQL Servers and check them, read only"
	if n > 0 {
		pfTip = "Check the selected VMs for domain controller and SQL Server health, read only"
	}
	out = append(out, vmAct{label: "SQL and DC checks…", tip: pfTip, group: g, sel: true, fn: func() {
		if n == 0 {
			var likely []string
			for _, vm := range m.vms() {
				if PfLikely(s.pfVM(vm)) != "" {
					likely = append(likely, vm.s("id"))
				}
			}
			if len(likely) == 0 {
				v.say("No VM is named like a domain controller or SQL Server. Tick the VMs to check, then press SQL and DC checks again.", false)
				s.relayout()
				return
			}
			for _, id := range likely {
				v.vmList.Checked[id] = true
			}
			v.bulkOpen = "preflight"
			v.picksChanged()
			v.openBulk("preflight")
			return
		}
		v.toggleBulk("preflight")
	}})
	if m.plan == nil {
		return out
	}
	locked := s.planLocked()
	btn := func(label, tip string, fn func()) {
		out = append(out, vmAct{label: label, tip: tip, group: g, sel: true, disabled: n == 0 || locked, fn: fn})
	}
	apply := func(where, msg string) {
		if err := m.placeVMs(v.picked(), where); err != "" {
			v.say(err, true)
			s.relayout()
			return
		}
		v.bulkSave(msg)
	}
	btn("Put in wave", "", func() {
		t := v.waveSel.Value
		label := "wave " + t
		switch t {
		case "new":
			label = "a new wave"
		case "none":
			label = "no wave"
		}
		apply(t, vmPlural(n, "VM")+" put in "+label+".")
	})
	btn("Hold", "Keep them out of every wave until they are ready", func() { apply("hold", vmPlural(n, "VM")+" on hold.") })
	btn("Exclude", "They will not move", func() { apply("exclude", vmPlural(n, "VM")+" will not move.") })
	btn("Include", "Take them off hold or out of the excluded list", func() { apply("include", vmPlural(n, "VM")+" included again.") })
	btn("Prepare on VMware…", "Delete snapshots, shut down, remove the virtual TPM or decrypt the selected VMs, one after another", func() { v.toggleBulk("prepare") })
	btn("Networks of these VMs…", "Map the networks these VMs use to the new switches and VLANs", func() { v.toggleBulk("networks") })
	if s.ToPlans != nil {
		btn("Add to a migration plan", "Copy, sync and cut over these VMs together on a Hyper-V host", func() { v.toPlans(v.picked()) })
	}
	return out
}

// toPlans is vmBulkToPlans: Migration plans' new plan with the VMs
// picked, named after their one wave.
func (v *vmInv) toPlans(ids []string) {
	m := v.m()
	waves := map[int]bool{}
	for _, id := range ids {
		if p := m.planEntry(id); p != nil && p.i("wave") > 0 && !p.b("hold") && !p.b("exclude") {
			waves[p.i("wave")] = true
		}
	}
	name := ""
	if len(waves) == 1 {
		for k := range waves {
			name = m.waveTitle(k)
		}
		if len(name) > 100 {
			name = name[:100]
		}
	}
	v.s.ToPlans(ids, name)
}

// ---- The panel drawer (#vmBulkDialog, a wide right-side drawer).

func (v *vmInv) toggleBulk(open string) {
	if v.bulkOpen == open {
		v.closeBulk()
		return
	}
	v.openBulk(open)
}

func (v *vmInv) openBulk(open string) {
	s := v.s
	if s.ctx == nil {
		v.bulkOpen = open
		return
	}
	if v.bulkClose != nil {
		c := v.bulkClose
		v.bulkClose = nil
		c()
	}
	v.bulkOpen = open
	v.bulkBody = ui.VBox(10)
	v.fillBulk()
	d := ui.NewDrawer(vmBulkTitles[open], v.bulkBody)
	d.Width = ui.DrawerWide
	d.OnClose = func() {
		if v.bulkClose != nil {
			c := v.bulkClose
			v.bulkClose = nil
			c()
		}
		v.bulkOpen, v.pf = "", nil
		s.relayout()
	}
	v.bulkClose = d.Open(s.ctx)
	s.relayout()
}

func (v *vmInv) closeBulk() {
	v.bulkOpen, v.pf = "", nil
	if v.bulkClose != nil {
		c := v.bulkClose
		v.bulkClose = nil
		c()
	}
}

// fillBulk draws the open panel for the selection.
func (v *vmInv) fillBulk() {
	if v.bulkBody == nil {
		return
	}
	ids := v.picked()
	switch v.bulkOpen {
	case "prepare":
		v.bulkBody.Children = []ui.Widget{v.prepareBody()}
	case "networks":
		v.bulkBody.Children = []ui.Widget{v.networksBody(ids)}
	case "preflight":
		var vms []PfVM
		for _, id := range ids {
			if vm := v.m().find(id); vm != nil {
				vms = append(vms, v.s.pfVM(vm))
			}
		}
		key := strings.Join(ids, ",")
		if v.pf == nil || v.pfKey != key {
			v.pf = NewPreflightPanel(v.s.api, v.s.onUI, vms, v.s.pfState, v.s.relayout, v.s.now).Titled("Domain controller and SQL Server checks for the selected VMs")
			v.pfKey = key
		}
		v.bulkBody.Children = []ui.Widget{mvTop(8, v.pf)}
	}
}

// prepareBody is renderVmBulkPrepare in Discovery: the steps change
// vSphere, so they run from Move VMs.
func (v *vmInv) prepareBody() ui.Widget {
	if v.s.mv != nil {
		return v.s.mv.bulkPrepare(v.picked())
	}
	kids := []ui.Widget{vmText("Prepare the selected VMs on VMware", 13, ui.WeightBold, ui.ToneText), vmHelp("These steps change vSphere, so they run from Move VMs. Your selection comes with you.")}
	if v.s.MoveVMs != nil {
		kids = append(kids, vmRow(ui.SecondaryButton("Open Move VMs", "", func() {
			ids := v.picked()
			v.closeBulk()
			if v.s.PrepareVMs != nil {
				v.s.PrepareVMs(ids)
				return
			}
			id := ""
			if len(ids) > 0 {
				id = ids[0]
			}
			v.s.MoveVMs(id)
		}), ui.Spacer()))
	}
	return ui.VBox(8, kids...)
}

// networksBody is renderVmBulkNetworks: the plan's network map for the
// networks the selected VMs use.
func (v *vmInv) networksBody(ids []string) ui.Widget {
	m := v.m()
	used := map[string]int{}
	for _, id := range ids {
		if vm := m.find(id); vm != nil {
			for _, nic := range vm.a("nics") {
				if nw := nicNetwork(nic.s("network"), nic.b("notConnecting")); nw != "" {
					used[nw]++
				}
			}
		}
	}
	var rows [][]any
	if m.plan != nil {
		for _, nm := range m.plan.a("networks") {
			nm := nm
			if used[nm.s("source")] == 0 {
				continue
			}
			src := nm.s("source")
			if vl := nm.s("sourceVlan"); vl != "" {
				src += " (VLAN " + vl + ")"
			}
			name := vmLimitField(180, 128, nm.s("targetName"), func(val string) { netMapName(nm, val) })
			netMapHint(nm, name)
			name.Tooltip = "New network for " + nm.s("source") + " (selected VMs)"
			vlan := vmLimitField(72, 4, nm.s("targetVlan"), func(val string) { nm["targetVlan"] = val })
			vlan.Tooltip = "New VLAN for " + nm.s("source") + " (selected VMs)"
			rows = append(rows, []any{src, strconv.Itoa(used[nm.s("source")]), ui.Widget(name), ui.Widget(vlan)})
		}
	}
	var table ui.Widget
	if len(rows) == 0 {
		table = vmTable([]string{"VMware network", "Selected VMs on it", "New network", "New VLAN"}, [][]any{{"The selected VMs have no network adapters on a known network."}})
	} else {
		table = vmTable([]string{"VMware network", "Selected VMs on it", "New network", "New VLAN"}, rows).tall()
	}
	save := ui.PrimaryButton("Save the network map", func() { v.bulkSave("Network map saved.") })
	save.Disabled = v.s.planLocked()
	return ui.VBox(8,
		vmText("Networks the selected VMs use", 13, ui.WeightBold, ui.ToneText),
		vmHelp("A network's new name and VLAN apply to every VM on it, not only the selected ones. Move VMs and new migration plans connect each adapter to the switch named here. A plan you already have keeps its own: change it in Plan settings."),
		table, vmRow(save, ui.Spacer()))
}

// vmLimitField is vmCellInput's text input with its maxlength.
func vmLimitField(w float64, max int, value string, set func(string)) *ui.TextField {
	f := formInput("", w)
	f.SetValue(value)
	f.OnChange = func(val string) {
		if r := []rune(val); len(r) > max {
			val = string(r[:max])
			f.SetValue(val)
		}
		set(val)
	}
	return f
}

// ---- SQL and DC checks (renderPreflightPanel's inputs).

// pfVM is what the checks read of an inventory VM.
func (s *VmPlatforms) pfVM(vm jv) PfVM {
	comp := vm.s("guestHostName")
	if comp == "" {
		comp = vm.s("ipAddress")
	}
	out := PfVM{ID: vm.s("id"), Name: vm.s("name"), Source: vm.s("source"), Computer: comp,
		Windows: PfWindows(vm.s("guestOsRunning"), vm.s("guestOs"), vm.s("guestId"), vm.b("template"))}
	if p, ok := vm["preflight"]; ok && p != nil {
		if b, err := json.Marshal(p); err == nil {
			var r PfResult
			if readJSON(b, &r) == nil {
				out.Preflight = &r
			}
		}
	}
	if f, ok := s.m.readiness(vm)["findings"]; ok {
		if b, err := json.Marshal(f); err == nil {
			_ = readJSON(b, &out.Readiness)
		}
	}
	return out
}

// pfState is the checks' state (vmware.preflight) and this computer.
func (s *VmPlatforms) pfState() (PfState, SignInState) {
	var st PfState
	if p, ok := s.st["preflight"]; ok && p != nil {
		if b, err := json.Marshal(p); err == nil {
			_ = readJSON(b, &st)
		}
	}
	return st, SignInState{ComputerName: s.computer, SignedInAccount: s.account}
}

func (s *VmPlatforms) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---- Role badges (rolesOfVm, roleBadges).

type vmRoleHit struct{ role, evidence string }

type vmRoles struct {
	hits    []vmRoleHit
	why     string
	suggest []string
}

var vmRoleOrder = []string{"sql", "dc", "exchange", "dns", "dhcp", "ca", "adfs", "entrasync", "wap", "iis", "rds", "hyperv", "file", "print"}

var vmZeroTime = regexp.MustCompile(`^0001-`)

// rolesOfVM is rolesOf for an inventory VM: what Windows runs (the role
// scan), else the SQL Server and DC check's facts, else name guesses.
func rolesOfVM(vm jv) vmRoles {
	var r vmRoles
	if sc := vm.o("roleScan"); sc != nil && sc.s("error") == "" && sc.s("checkedAt") != "" && !vmZeroTime.MatchString(sc.s("checkedAt")) {
		for _, h := range sc.a("found") {
			r.hits = append(r.hits, vmRoleHit{h.s("role"), h.s("evidence")})
		}
		day := sc.s("checkedAt")
		if t, err := time.Parse(time.RFC3339, day); err == nil {
			day = t.Local().Format("2006-01-02")
		}
		r.why = "Found inside Windows on " + day + "."
	} else if f := vm.o("preflight").o("facts"); f != nil {
		if n := len(f.o("sql").a("instances")); n > 0 {
			r.hits = append(r.hits, vmRoleHit{"sql", fmt.Sprintf("%d SQL Server instance(s)", n)})
		}
		if f.o("dc").b("isDC") {
			r.hits = append(r.hits, vmRoleHit{"dc", "Windows says it is a domain controller"})
		}
		if len(r.hits) > 0 {
			r.why = "Found by the SQL Server and DC check."
		}
	}
	if len(r.hits) == 0 && r.why == "" {
		if PfWindows(vm.s("guestOsRunning"), vm.s("guestOs"), vm.s("guestId"), vm.b("template")) {
			n := strings.ToLower(vm.s("name"))
			if pfDcPattern.MatchString(n) {
				r.suggest = append(r.suggest, "dc")
			}
			if pfDbPattern.MatchString(n) {
				r.suggest = append(r.suggest, "sql")
			}
		}
	}
	return r.once()
}

func (r vmRoles) roles() []string {
	var out []string
	for _, h := range r.hits {
		out = append(out, h.role)
	}
	return out
}

// vmRoleBadges is roleBadges: the hits, and with full their whole names
// and the name-only suggestions; nil when there is nothing to show.
func vmRoleBadges(vm jv, full bool) *ui.Box { return rolesOfVM(vm).badges(full) }

// badges is roleBadges of roles already found.
func (r vmRoles) badges(full bool) *ui.Box {
	if len(r.hits) == 0 && !(full && len(r.suggest) > 0) {
		return nil
	}
	b := ui.HBox(3)
	b.Align = ui.AlignCenter
	for _, h := range r.hits {
		c := ui.NewRoleBadge(h.role, full)
		c.Tooltip = r.tip(h)
		b.Children = append(b.Children, c)
	}
	if full {
		for _, k := range r.suggest {
			c := ui.NewRoleGuess(k)
			c.Tooltip = "Not confirmed: only its name suggests a " + ui.RoleKinds[k].Name + ". Detect roles to read what Windows runs."
			b.Children = append(b.Children, c)
		}
	}
	return b
}

// ---- The VM page's console, log and drive actions.

// vmConsoleWhy is consoleVmWhy.
func vmConsoleWhy(vm jv) string {
	if vm.b("template") {
		return "Templates have no console."
	}
	p := strings.ToLower(vm.s("powerState"))
	if p != "" && p != "poweredon" && p != "running" {
		pl := "vmware"
		if vm.s("source") == "hyperv" {
			pl = "hyperv"
		}
		return vm.s("name") + " is not running, so it has no console. Start it on " + cnPlatformName(pl) + " first."
	}
	return ""
}

// consoleTarget is consoleTargetOf.
func (s *VmPlatforms) consoleTarget(vm jv) ConsoleTarget {
	if vm.s("source") == "hyperv" {
		return ConsoleTarget{Platform: "hyperv", ID: vm.s("id"), Name: vm.s("name"), Host: vm.s("host")}
	}
	return ConsoleTarget{Platform: "vmware", ID: vm.s("id"), Name: vm.s("name")}
}

func (s *VmPlatforms) openConsole(t ConsoleTarget) {
	if s.Consoles == nil || s.ctx == nil {
		return
	}
	if c := s.Consoles(); c != nil {
		c.Open(s.ctx, t)
	}
}

var vmMigratedPrefix = regexp.MustCompile(`^MIGRATED(?: - DO NOT POWER ON - |-DO-NOT-POWER-ON-)`)

// newVMOf is vmNewVMOf: the plan VM this VM was cut over to.
func (s *VmPlatforms) newVMOf(vm jv) (plan, pv jv, host string) {
	server := ""
	if s.m.inv != nil {
		server = strings.ToLower(s.m.inv.s("server"))
	}
	base := strings.ToLower(vmMigratedPrefix.ReplaceAllString(vm.s("name"), ""))
	for _, pl := range s.m.plans.a("plans") {
		for _, x := range pl.a("vms") {
			// After Migrate again an earlier roll back is history (rule 583).
			rb := x.o("rolledBack")
			if x.s("hyperVId") == "" || rb != nil && !when(rb.s("again")) {
				continue
			}
			same := x.s("id") == vm.s("id") && (server == "" || pl.s("server") == "" || strings.ToLower(pl.s("server")) == server)
			byName := !same && base != strings.ToLower(vm.s("name")) && strings.ToLower(x.s("name")) == base
			if !same && !byName {
				continue
			}
			set := pl.o("settings")
			h := x.s("startedOn")
			if h == "" {
				h = set.s("node")
			}
			if h == "" {
				h = set.s("remoteHost")
			}
			if plan == nil || same {
				plan, pv, host = pl, x, h
			}
		}
	}
	return
}

// vmPageActs are vmConsoleButtons, Extend Windows drive… and vaInto's
// Log and Read this server for a VM's page.
func (v *vmInv) vmPageActs(vm jv) []vmAct {
	s := v.s
	var out []vmAct
	add := func(a vmAct) {
		if a.group == "" {
			a.group = "This VM"
		}
		out = append(out, a)
	}
	name := vm.s("name")
	if s.Consoles != nil && !vm.b("template") {
		t := s.consoleTarget(vm)
		why := vmConsoleWhy(vm)
		tip := why
		if tip == "" {
			tip = "Open the console of " + name + " (" + cnPlatformName(t.Platform) + ") in this application: keyboard, Ctrl+Alt+Del, paste as typing and files where the platform allows."
		}
		add(vmAct{label: "Console", tip: tip, disabled: why != "", fn: func() { s.openConsole(t) }, data: t})
		// The VM this application made for it (rule 68).
		if made := s.st.o("target").o("created").o(vm.s("id")); made != nil && made.o("vm").s("id") != "" {
			mt := ConsoleTarget{Platform: made.s("platform"), ID: made.o("vm").s("id"), Name: made.o("vm").s("name")}
			if mt.Name == "" {
				mt.Name = name
			}
			add(vmAct{label: "Console on " + cnPlatformName(mt.Platform), tip: "Open the console of " + mt.Name + " (" + cnPlatformName(mt.Platform) + ") in this application", fn: func() { s.openConsole(mt) }, data: mt})
		}
		if mv := s.st.o("move"); mv != nil && mv.s("vm") == name && mv.s("hyperVId") != "" {
			nt := ConsoleTarget{Platform: "hyperv", ID: mv.s("hyperVId"), Name: name, Host: mv.s("host")}
			add(vmAct{label: "Console of the new VM", tip: "Open the console of the new Hyper-V VM " + name + " in this application", fn: func() { s.openConsole(nt) }, data: nt})
		}
	}
	// A VM a migration plan cut over: its new VM's console and its row.
	if plan, pv, host := s.newVMOf(vm); pv != nil {
		if s.Consoles != nil {
			nt := ConsoleTarget{Platform: "hyperv", ID: pv.s("hyperVId"), Name: pv.s("name"), Host: host}
			add(vmAct{label: "Open new VM console", tip: "Open the console of " + pv.s("name") + " on the Hyper-V node that runs it now", fn: func() { s.openConsole(nt) }, data: nt})
		}
		if s.OpenJobs != nil {
			pid, pname, key := plan.s("id"), plan.s("name"), "plan:"+plan.s("id")+"|"+pv.s("id")
			add(vmAct{label: "Open in Jobs", tip: "Shows " + pv.s("name") + " in its plan \u201c" + pname + "\u201d with every other job and server", fn: func() { s.OpenJobs(pid, pname, key) }})
		}
	}
	// Extend Windows drive… for a HyperCore VM (growOpen).
	if !s.moving && s.m.inv != nil && vm.s("source") == "hypercore" && vm.s("id") != "" && s.m.inv.s("server") != "" {
		cluster, id := s.m.inv.s("server"), vm.s("id")
		add(vmAct{label: "Extend Windows drive…", tip: "Match the Windows guest to " + name + " on " + cluster, fn: func() {
			if s.ctx == nil {
				return
			}
			OpenGrowWindow(s.ctx, s.api, s.onUI, s.relayout, GrowOpts{VMID: id, Server: cluster, Context: "Scale · " + cluster + " · " + name + ". Choose the matching Windows target. The application verifies both the VM and disk."})
		}})
	}
	return out
}

// planVMOf is vaPlanVM: the plan VM with this VM's ID and its plan.
func (s *VmPlatforms) planVMOf(id string) (plan, pv jv) {
	for _, p := range s.m.plans.a("plans") {
		for _, x := range p.a("vms") {
			if id != "" && x.s("id") == id {
				plan, pv = p, x
			}
		}
	}
	return
}

// PlansMoved reads the plans again when sig, Jobs' own signature of them,
// has changed since: a VM planned, cut over or rolled back in another tool
// shows here too.
func (s *VmPlatforms) PlansMoved(sig string) {
	if sig == s.planSig {
		return
	}
	s.planSig = sig
	if s.m.plans != nil {
		s.ensurePlans()
	}
}

// vaActs are vaInto's entries for a VM's page: the consoles of its new and
// test VMs, its log, Roll back, the other views that show it and Read this
// server.
func (v *vmInv) vaActs(vm jv) []vmAct {
	s := v.s
	var out []vmAct
	name := vm.s("name")
	plan, pv := s.planVMOf(vm.s("id"))
	if pv != nil && pv.s("name") != "" {
		name = pv.s("name")
	}
	var rb *RBRecord
	if s.Jobs != nil {
		rb = s.Jobs.after.rbFor(name)
		if s.Jobs.ctx == nil {
			s.Jobs.ctx = s.ctx
		}
	}
	_, moved, _ := s.newVMOf(vm)
	host := plan.o("settings").s("node")
	if host == "" {
		host = plan.o("settings").s("remoteHost")
	}
	if s.Consoles != nil && moved == nil {
		t := ConsoleTarget{Platform: "hyperv", Name: name}
		if pv != nil && pv.s("hyperVId") != "" {
			t.ID, t.Host = pv.s("hyperVId"), host
		} else if rb != nil && rb.New.ID != "" && rb.New.Kind != "platform" {
			t.ID, t.Host = rb.New.ID, rb.New.Host
			if rb.New.Name != "" {
				t.Name = rb.New.Name
			}
		}
		if t.ID != "" {
			out = append(out, vmAct{label: "New VM console", tip: "Open the console of " + t.Name + " (Hyper-V) in this application: keyboard, Ctrl+Alt+Del, paste as typing and files where the platform allows.", group: "This VM", fn: func() { s.openConsole(t) }, data: t})
		}
	}
	if test := pv.o("test").s("name"); test != "" && s.Jobs != nil {
		where, pid, id := host, plan.s("id"), pv.s("id")
		if where == "" {
			where = "this host"
		}
		out = append(out, vmAct{label: "Test VM console", tip: "Open the console of the test VM " + test + " on " + where + " in this application.", group: "This VM", fn: func() { s.Jobs.openTestConsole(pid, id, test, host) }})
	}
	if s.OpenVMLog != nil && name != "" {
		out = append(out, vmAct{label: "Log", tip: "Opens " + name + "'s own log: every copy round, cutover, test and fix-up step, kept on this computer", group: "This VM", fn: func() { s.OpenVMLog(name) }})
	}
	half := false
	if pv != nil {
		old := pv.o("rolledBack")
		half = old != nil && !when(old.s("again")) && halfJV(old)
	}
	if rb != nil && rb.State != "done" && rb.State != "running" && !half {
		id := rb.ID
		out = append(out, vmAct{label: "Roll back…", tip: "Turn the new VM off and start the original " + rb.Source.Name + " again", group: "This VM", fn: func() { s.Jobs.openRollback(id) }})
	}
	if pv != nil && moved == nil && s.OpenJobs != nil {
		pid, pname, key := plan.s("id"), plan.s("name"), "plan:"+plan.s("id")+"|"+pv.s("id")
		out = append(out, vmAct{label: "Open in Jobs", tip: "Shows " + name + " with every other job and server", group: "This VM", fn: func() { s.OpenJobs(pid, pname, key) }})
	}
	if rb != nil && s.Jobs.OpenRollback != nil {
		id := rb.ID
		out = append(out, vmAct{label: "Open in Roll back", tip: "Shows how " + name + " was cut over and how to roll it back", group: "This VM", fn: func() { s.Jobs.OpenRollback(id) }})
	}
	if s.ReadServers != nil && vmRdWhyNot(vm) == "" {
		id := vm.s("id")
		out = append(out, vmAct{label: "Read this server", tip: "Reads the inventory of " + name + " through PowerShell remoting, as This server does, in Other servers", group: "This VM", fn: func() { v.readVMs([]string{id}) }})
	}
	return out
}

// OpenVMLog opens a VM's own log window from another screen (Discovery's
// Virtualization Platforms, vmLogButton).
func (j *Jobs) OpenVMLog(name string) { j.openVMLog(name) }

// SelectVMs shows the VM list with ids ticked and every filter cleared
// (Plan and runbook's Prepare or move these VMs, vmBulkOpen with
// showTool), so the selection's actions are at hand.
func (s *VmPlatforms) SelectVMs(ids []string) {
	v := s.inv
	if v == nil || v.vmList == nil || s.m.inv == nil {
		s.pendingSel = ids
		return
	}
	s.pendingSel = nil
	v.stack = []vmRef{{kind: "root"}}
	v.objTab[vmTabKey(vmRef{kind: "root"})] = "vms"
	v.search.SetValue("")
	v.setFilter("")
	v.vmList.Checked = map[string]bool{}
	for _, id := range ids {
		if s.m.find(id) != nil {
			v.vmList.Checked[id] = true
		}
	}
	v.drawPage()
	v.picksChanged()
	if s.pendingPrep {
		s.pendingPrep = false
		if len(v.picked()) > 0 {
			v.openBulk("prepare")
		}
	}
	s.relayout()
}

// OpenPrepare is SelectVMs with the Prepare panel open.
func (s *VmPlatforms) OpenPrepare(ids []string) {
	s.pendingPrep = true
	s.SelectVMs(ids)
}
