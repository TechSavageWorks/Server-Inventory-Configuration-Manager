package screens

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The object pages of Virtualization Platforms' inventory: vmObjTabs and
// every render function behind its tabs, one for one with the page.

type vmTab struct {
	id, label string
	count     int
	hasCount  bool
	draw      func() []ui.Widget
}

// vmPg builds pages for one model; the screen gives it the ways to move.
type vmPg struct {
	m *vmModel
	// open shows ref's page (tab "" keeps the remembered tab).
	open func(ref vmRef, tab string)
	// tab switches the page shown to tab id.
	tab func(id string)
	// fold opens a right-side drawer (the page's folds, rule 330).
	fold func(title string, body ui.Widget)
	// list is the readiness list shown in the inventory's VMs tab.
	list func() ui.Widget
	// live puts the live usage rows into a card (hvsLive); nil shows the
	// figures of the read.
	live func(card *vmCardW, o vmLiveO) bool
	// target changes the target platform (Readiness tab's other targets).
	target func(t string)
	// ways are a finding's one-click ways out (vmWaysOut).
	ways func(f, vm jv) ui.Widget
	// again reads a cluster of which one node was read; convert is a
	// disk's file with Convert (nil without one).
	again   func() ui.Widget
	convert func(d jv) ui.Widget
	// liveSummary is vmLiveSummary: a vCenter or ESXi read whose sign-in is held.
	liveSummary bool
	// utilFn draws the Utilization tab (renderHvUtilization).
	utilFn func(ref vmRef, data any) []ui.Widget
	// readyMore is the Readiness tab's Server roles and SQL Server and DC
	// checks (renderVmServerRoles, renderVmPreflight).
	// moveTab draws a VM's Move tab (Move VMs only).
	moveTab   func(vm jv) []ui.Widget
	readyMore func(vm jv) []ui.Widget
}

// vmLiveO is the object hvsLive watches.
type vmLiveO struct {
	kind, id, name string
	hosts          []string
	memoryBytes    float64
	memGiven       float64
	hasGiven       bool
	threads        float64
	memoryMb       float64
	vcpus          int
}

func (p *vmPg) refLink(ref vmRef, text string) ui.Widget {
	return ui.NewLinkButton(text, func() { p.open(ref, "") })
}

func (p *vmPg) vmLink(vm jv) ui.Widget {
	l := ui.NewLinkButton(vm.s("name"), func() { p.open(vmRef{kind: "vm", id: vm.s("id")}, "") })
	l.Tooltip = "Show " + vm.s("name") + ": readiness, disks, networks and actions"
	return l
}

func (p *vmPg) hostLink(dc, name string) ui.Widget {
	if name == "" {
		return nil
	}
	if n := p.m.relations().host(dc, name); n != nil {
		return p.refLink(vmRef{kind: "host", key: n.key}, name)
	}
	return vmLine(name)
}

func (p *vmPg) dsLink(dc, name string) ui.Widget {
	if name == "" {
		return nil
	}
	if n := p.m.relations().ds(dc, name); n != nil {
		return p.refLink(vmRef{kind: "datastore", key: n.key}, name)
	}
	return vmLine(name)
}

func (p *vmPg) netLink(dc, name string) ui.Widget {
	if name == "" {
		return nil
	}
	if n := p.m.relations().netw(dc, name); n != nil {
		return p.refLink(vmRef{kind: "network", key: n.key}, name)
	}
	return vmLine(name)
}

func (p *vmPg) clusterLink(dc, name string) ui.Widget {
	if name == "" {
		return nil
	}
	if n := p.m.relations().clusterBy[vmKey(dc, name)]; n != nil {
		return p.refLink(vmRef{kind: "cluster", key: n.key}, name)
	}
	return vmLine(name)
}

func (p *vmPg) licenseLink(l jv, text string) ui.Widget {
	if l == nil {
		return nil
	}
	if text == "" {
		text = l.s("name")
	}
	if i := p.m.relations().licenseIndex(l); i >= 0 {
		if text == "" {
			text = "License"
		}
		return p.refLink(vmRef{kind: "license", key: strconv.Itoa(i)}, text)
	}
	if text == "" {
		return nil
	}
	return vmLine(text)
}

func nz(w ui.Widget) ui.Widget {
	if w == nil {
		return nil
	}
	return w
}

func kvw(label string, w ui.Widget) vmKV { return vmKV{label: label, w: w} }
func kvs(label, text string) vmKV        { return vmKV{label: label, text: text} }

// tabs is vmObjTabs (Discovery's tool, vmToolId environment).
func (p *vmPg) tabs(ref vmRef, data any) []vmTab {
	m, w, rel := p.m, p.m.words(), p.m.relations()
	var tabs []vmTab
	add := func(id, label string, draw func() []ui.Widget, count ...int) {
		t := vmTab{id: id, label: label, draw: draw}
		if len(count) > 0 {
			t.count, t.hasCount = count[0], true
		}
		tabs = append(tabs, t)
	}
	if ref.kind == "vm" {
		vm := data.(jv)
		add("summary", "Summary", func() []ui.Widget { return p.vmSummary(vm) })
		if !vm.b("template") {
			add("utilization", "Utilization", func() []ui.Widget { return p.utilization(ref, data) })
		}
		add("readiness", "Readiness", func() []ui.Widget { return p.vmReadinessTab(vm) })
		add("configure", "Configure", func() []ui.Widget { return p.vmConfigure(vm) })
		add("datastores", w.datastores, func() []ui.Widget { return p.vmStorage(vm) }, len(vm.a("disks")))
		add("networks", "Networks", func() []ui.Widget { return p.vmNetworks(vm) }, len(vm.a("nics")))
		add("snapshots", w.snapshots, func() []ui.Widget { return p.vmSnapshots(vm) }, len(vm.a("snapshots")))
		if p.moveTab != nil {
			add("move", "Move", func() []ui.Widget { return p.moveTab(vm) })
		}
		return tabs
	}
	if ref.kind == "license" {
		l := data.(jv)
		add("summary", "Summary", func() []ui.Widget { return p.licensePage(l) })
		add("hosts", "Assigned to", func() []ui.Widget { return p.licenseHosts(l) }, len(l.sa("assignedTo")))
		return tabs
	}
	sc := m.scope(ref, data)
	add("summary", "Summary", func() []ui.Widget { return p.summaryFor(ref, data, sc) })
	if ref.kind == "root" || ref.kind == "cluster" || ref.kind == "host" || ref.kind == "datacenter" || (ref.kind == "datastore" && !m.hv()) {
		add("utilization", "Utilization", func() []ui.Widget { return p.utilization(ref, data) })
	}
	if ref.kind == "host" && !m.hv() {
		h := data.(*vmHostN)
		add("monitor", "Monitor", func() []ui.Widget { return p.hostMonitor(h) })
		add("configure", "Configure", func() []ui.Widget { return p.hostConfigure(h) })
	}
	if ref.kind == "cluster" && data.(*vmClN).cluster != nil && !m.hv() {
		c := data.(*vmClN)
		add("configure", "Configure", func() []ui.Widget { return p.clusterConfigure(c) })
	}
	if sc.hasHosts && ref.kind != "host" {
		add("hosts", "Hosts", func() []ui.Widget { return []ui.Widget{p.hostTable(sc.hosts)} }, len(sc.hosts))
	}
	if sc.hasVMs {
		switch ref.kind {
		case "root":
			add("vms", "VMs", func() []ui.Widget { return []ui.Widget{p.list()} }, len(sc.vms))
		case "datastore":
			d := data.(*vmDsN)
			add("vms", "VMs", func() []ui.Widget {
				return []ui.Widget{vmFactsLine(vmPlural(len(sc.vms), "VM") + " with " + vmPlural(len(d.disks), "disk") + " (" + formatBytesShort(d.diskBytes) + ") here."), vmTable([]string{"VM", "Host", "Disk", "Size", "Provisioning", "File"}, p.diskRows(d.disks, false))}
			}, len(sc.vms))
		case "network":
			n := data.(*vmNetN)
			add("vms", "VMs", func() []ui.Widget {
				return []ui.Widget{vmFactsLine(vmPlural(len(n.nics), "adapter") + " of " + vmPlural(len(sc.vms), "VM") + " use this " + w.network + "."), vmTable([]string{"VM", "Host", "Adapter", "MAC", "Connected", "Guest addresses"}, p.nicRows(n.nics))}
			}, len(sc.vms))
		default:
			add("vms", "VMs", func() []ui.Widget { return p.vmTableOf(sc.vms) }, len(sc.vms))
		}
	}
	if sc.hasDS && ref.kind != "datastore" {
		add("datastores", w.datastores, func() []ui.Widget { return []ui.Widget{p.dsTable(sc.datastores)} }, len(sc.datastores))
	}
	if sc.hasNets && ref.kind != "network" {
		label := w.networks
		if ref.kind == "switch" {
			label = "Port groups"
		}
		add("networks", label, func() []ui.Widget { return []ui.Widget{p.netTable(sc.networks)} }, len(sc.networks))
	}
	if ref.kind == "root" && len(rel.licenses) > 0 {
		idx := make([]int, len(rel.licenses))
		for i := range idx {
			idx[i] = i
		}
		add("licenses", "Licenses", func() []ui.Widget { return []ui.Widget{p.licenseTable(idx)} }, len(rel.licenses))
	}
	return tabs
}

// meta is vmObjMeta: chips and the most useful facts under the title.
func (p *vmPg) meta(ref vmRef, data any) []ui.Widget {
	var out []ui.Widget
	txt := func(s string) {
		if s != "" {
			l := vmText(s, 12, ui.WeightNormal, ui.ToneMuted)
			l.Shrink = true
			out = append(out, l)
		}
	}
	switch ref.kind {
	case "vm":
		vm := data.(jv)
		r := p.m.readiness(vm)
		out = append(out, vmChip(r.s("status")))
		if vm.b("template") {
			out = append(out, vmPill("Template"))
		} else {
			pw := vmPower(vm)
			if pw == "" {
				pw = "unknown"
			}
			out = append(out, vmPill("Power "+strings.ToLower(pw)))
		}
		if r.s("generation") != "" {
			txt("Hyper-V generation " + r.s("generation"))
		}
		os := vm.s("guestOsRunning")
		if os == "" {
			os = vm.s("guestOs")
		}
		txt(vmDot(os, vm.s("guestHostName"), vm.s("ipAddress")))
	case "host":
		h := data.(*vmHostN).h
		st := "Connected"
		if h.b("maintenance") {
			st = "Maintenance mode"
		} else if cs := h.s("connectionState"); cs != "" && cs != "connected" {
			st = cs
		}
		out = append(out, vmPill(st))
		b := ""
		if h.s("build") != "" {
			b = "build " + h.s("build")
		}
		txt(vmDot(vmJoin([]string{h.s("vendor"), h.s("model")}, " "), vmJoin([]string{h.s("version"), b}, " ")))
	case "root":
		prod := p.m.inv.s("product")
		if prod == "" {
			prod = p.m.state.o("summary").s("product")
		}
		txt(vmDot(prod, "read "+p.m.readAt()))
	}
	return out
}

// ---- VM pages.

func (p *vmPg) findingsList(vm, r jv, limit int) (ui.Widget, int) {
	fs := vmSortedFindings(r)
	var items []ui.Widget
	shown := 0
	for _, f := range fs {
		if limit > 0 && shown >= limit {
			break
		}
		shown++
		var extra []ui.Widget
		if d := f.s("detail"); d != "" {
			extra = append(extra, vmFactsLine(d))
		}
		if p.ways != nil {
			if wo := p.ways(f, vm); wo != nil {
				extra = append(extra, wo)
			}
		}
		items = append(items, vmFinding(f.s("severity"), f.s("message"), f.s("action"), extra...))
	}
	if len(items) == 0 {
		msg := "Nothing to fix before moving to " + vmTargetName(p.m.tgt()) + "."
		if r.s("status") == "skip" {
			msg = "This VMware system VM is not moved."
		}
		items = append(items, vmFinding("good", msg, ""))
	}
	return vmFindings(items...), len(fs) - shown
}

func (p *vmPg) vmSummary(vm jv) []ui.Widget {
	m, w := p.m, p.m.words()
	r := m.readiness(vm)
	dc := vm.s("datacenter")
	disks, nics := vm.a("disks"), vm.a("nics")
	g := newVmCards()
	guest := g.card("Guest OS", false)
	power := "Unknown"
	if vm.b("template") {
		power = "Template"
	} else if pw := vmPower(vm); pw != "" {
		power = pw
	}
	os := vm.s("guestOsRunning")
	if os == "" {
		os = vm.s("guestOs")
	}
	if os == "" {
		os = "Unknown"
	}
	enc := "Not encrypted"
	if vm.b("encrypted") {
		enc = "Encrypted"
		if vm.s("source") == "hyperv" {
			enc = "Shielded"
		}
	}
	sb := vmJoin([]string{map[bool]string{true: "Secure Boot"}[vm.b("secureBoot")], map[bool]string{true: "virtual TPM"}[vm.b("vtpm")]}, ", ")
	if sb == "" {
		sb = "None"
	}
	var ipw ui.Widget
	if ips := vmIpList(vm); len(ips) > 0 {
		var ls []ui.Widget
		for _, ip := range ips {
			ls = append(ls, vmLine(IPMaskText(ip)))
		}
		ipw = vmLinesW(ls)
	}
	guest.add(vmKv([]vmKV{kvs("Power status", power), kvs("Guest OS", os), kvs(w.tools, vmToolsText(vm)), kvs("DNS name", vm.s("guestHostName")), kvw("IP addresses", ipw), kvs("Encryption", enc), kvs("Secure boot and TPM", sb)}))

	ready := g.card("Readiness for "+vmTargetName(m.tgt()), false)
	ready.headAdd(vmChip(r.s("status")))
	list, more := p.findingsList(vm, r, 3)
	ready.add(list)
	lt := "Details"
	if more > 0 {
		lt = fmt.Sprintf("All %d findings", more+3)
	}
	ready.link(lt, func() { p.tab("readiness") })

	hw := g.card("VM hardware", false)
	cpu := vm.s("cpus") + " vCPU"
	if vm.i("coresPerSocket") > 1 {
		cpu += " (" + vm.s("coresPerSocket") + " cores per socket)"
	}
	mem := formatBytesShort(vm.n("memoryMb") * 1048576)
	if vm.b("dynamicMemory") {
		mem += " (Dynamic Memory)"
	}
	total := 0.0
	for _, d := range disks {
		total += d.n("capacityBytes")
	}
	hd := vmPlural(len(disks), "disk")
	if len(disks) > 0 {
		hd += ", " + formatBytesShort(total)
	}
	compat := vm.s("hardwareVersion")
	if vm.s("source") == "hyperv" {
		g2, cv := "", ""
		if vm.s("generation") != "" {
			g2 = "Generation " + vm.s("generation")
		}
		if vm.s("configVersion") != "" {
			cv = "version " + vm.s("configVersion")
		}
		compat = vmJoin([]string{g2, cv}, ", ")
	}
	hw.add(vmKv([]vmKV{kvs("CPU", cpu), kvs("Memory", mem), kvs("Hard disks", hd), kvs("Network adapters", vmPlural(len(nics), "adapter")), kvs("Firmware", strings.ToUpper(vm.s("firmware"))), kvs("Compatibility", compat)}))
	hw.link("Configure", func() { p.tab("configure") })

	cp := g.card("Capacity and usage", false)
	liveOK := !vm.b("template") && ((m.hv() && vm.s("source") == "hyperv") || (!m.hv() && vm.s("source") != "hyperv"))
	live := false
	if liveOK && p.live != nil {
		live = p.live(cp, vmLiveO{kind: "vm", id: vm.s("id"), name: vm.s("name"), memoryMb: vm.n("memoryMb"), vcpus: vm.i("cpus")})
	}
	prov, used := vm.n("provisionedBytes"), vm.n("usedBytes")
	cp.add(vmUsage("Storage used", formatBytesShort(used)+" of "+formatBytesShort(prov)+" provisioned", vmPercent(used, prov)))
	gd := vm.a("guestDisks")
	for i, gdk := range gd {
		if i >= 4 {
			break
		}
		c, free := gdk.n("capacityBytes"), gdk.n("freeBytes")
		cp.add(vmUsage("Volume "+gdk.s("path"), formatBytesShort(free)+" free of "+formatBytesShort(c), vmPercent(c-free, c)))
	}
	if len(gd) == 0 {
		t := "Volumes inside the guest are reported only while " + w.tools + " runs."
		if vm.s("source") == "hyperv" {
			t = "Volumes inside the guest are not read from Hyper-V."
		}
		cp.add(vmFactsLine(t))
	}
	_ = live

	rc := g.card("Related objects", false)
	stores, nets := []string{}, []string{}
	seenS, seenN := map[string]bool{}, map[string]bool{}
	for _, d := range disks {
		if n := d.s("datastore"); n != "" && !seenS[n] {
			seenS[n] = true
			stores = append(stores, n)
		}
	}
	for _, n := range nics {
		if x := n.s("network"); x != "" && !seenN[x] {
			seenN[x] = true
			nets = append(nets, x)
		}
	}
	var sl, nl []ui.Widget
	for _, s := range stores {
		sl = append(sl, p.dsLink(dc, s))
	}
	for _, s := range nets {
		nl = append(nl, p.netLink(dc, s))
	}
	var dcw, fw ui.Widget
	if !m.skipDC() {
		t := dc
		if t == "" {
			t = "Datacenter"
		}
		dcw = p.refLink(vmRef{kind: "datacenter", key: dc}, t)
	}
	if vm.s("folder") != "" {
		fw = p.refLink(vmRef{kind: "folder", key: vmKey(dc, vm.s("folder"))}, vm.s("folder"))
	}
	rc.add(vmKv([]vmKV{kvw("Datacenter", dcw), kvw("Cluster", nz(p.clusterLink(dc, vm.s("cluster")))), kvw("Host", nz(p.hostLink(dc, vm.s("host")))), kvw("Folder", fw), kvw(w.datastores, vmLinks(sl, "None")), kvw("Networks", vmLinks(nl, "None"))}))

	snaps := vm.a("snapshots")
	if len(snaps) > 0 || vm.b("consolidationNeeded") {
		sc := g.card(w.snapshots, false)
		t := vmPlural(len(snaps), w.snapshot)
		if vm.b("consolidationNeeded") {
			t += "; its disks need consolidation"
		}
		l := vmLine(t + ".")
		if len(snaps) > 0 {
			l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
		}
		sc.add(l)
		sc.link("Show", func() { p.tab("snapshots") })
	}
	return []ui.Widget{g}
}

func (p *vmPg) vmReadinessTab(vm jv) []ui.Widget {
	m := p.m
	r := m.readiness(vm)
	list, _ := p.findingsList(vm, r, 0)
	head := ui.HBox(8, vmText("Readiness for "+vmTargetName(m.tgt()), 13, ui.WeightBold, ui.ToneText), vmChip(r.s("status")))
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head, list}
	var others []jv
	for _, x := range vm.a("readiness") {
		if x.s("target") != m.tgt() {
			others = append(others, x)
		}
	}
	if len(others) > 0 && r.s("status") != "skip" {
		row := ui.HBox(6, vmText("Other platforms:", 12, ui.WeightNormal, ui.ToneMuted))
		row.Wrap, row.RowGap = true, 6
		row.Align = ui.AlignCenter
		for _, x := range others {
			t := x.s("target")
			b := ui.SecondaryButton(vmTargetName(t)+": "+vmStatusLabel(x.s("status")), "Check every VM for "+vmTargetName(t), func() {
				if p.target != nil {
					p.target(t)
				}
			})
			b.Height = 24
			row.Children = append(row.Children, b)
		}
		kids = append(kids, row)
	}
	where := "vCenter or ESXi"
	if vm.s("source") == "hyperv" {
		where = "the Hyper-V host"
	}
	sec := ui.VBox(6, kids...)
	sec.Style.Padding = ui.Insets{Top: 4}
	out := []ui.Widget{sec, vmFactsLine("Readiness is checked again whenever the inventory is read or the target platform changes. Nothing on " + where + " is changed by checking.")}
	if r.s("status") != "skip" && p.readyMore != nil {
		out = append(out, p.readyMore(vm)...)
	}
	return out
}

func (p *vmPg) vmConfigure(vm jv) []ui.Widget {
	m, w, dc := p.m, p.m.words(), vm.s("datacenter")
	os := vm.s("guestOsRunning")
	if g := vm.s("guestOs"); g != "" && g != os {
		os = vmJoin([]string{os, "configured as " + g}, ", ")
	}
	if os == "" {
		os = "Unknown"
	}
	cpu := vm.s("cpus") + " vCPU"
	if vm.i("coresPerSocket") > 1 {
		cpu += " (" + vm.s("coresPerSocket") + " cores per socket)"
	}
	cpu += ", " + formatBytesShort(vm.n("memoryMb")*1048576)
	yes := func(b bool, s string) string {
		if b {
			return s
		}
		return ""
	}
	fw := vmJoin([]string{strings.ToUpper(vm.s("firmware")), yes(vm.b("secureBoot"), "Secure Boot"), yes(vm.b("vtpm"), "virtual TPM"), yes(vm.b("encrypted"), "encrypted")}, ", ")
	gen := ""
	if vm.s("generation") != "" {
		gen = "Generation " + vm.s("generation")
	}
	cbt := ""
	if vm.s("source") != "hyperv" {
		cbt = "Off"
		if vm.b("changeTracking") {
			cbt = "On"
		}
	}
	other := vmJoin([]string{yes(vm.i("usbDevices") > 0, vmPlural(vm.i("usbDevices"), "USB device")), yes(vm.i("serialPorts") > 0, vmPlural(vm.i("serialPorts"), "serial port")), yes(vm.i("parallelPorts") > 0, vmPlural(vm.i("parallelPorts"), "parallel port"))}, ", ")
	dcs := dc
	if m.skipDC() {
		dcs = ""
	}
	set := vmKv([]vmKV{kvw("Host", nz(p.hostLink(dc, vm.s("host")))), kvw("Cluster", nz(p.clusterLink(dc, vm.s("cluster")))), kvs("Datacenter", dcs), kvs("Folder", vm.s("folder")),
		kvs("Guest OS", os), kvs("DNS name", vm.s("guestHostName")), kvs("IP address", vm.s("ipAddress")), kvs("CPU and memory", cpu),
		kvs("Storage", formatBytesShort(vm.n("provisionedBytes"))+" provisioned, "+formatBytesShort(vm.n("usedBytes"))+" used"),
		kvs("Firmware", fw), kvs("Hardware version", vm.s("hardwareVersion")), kvs("Generation", gen), kvs("Configuration version", vm.s("configVersion")),
		kvs(w.tools, vmToolsText(vm)), kvs("Dynamic Memory", yes(vm.b("dynamicMemory"), "On")), kvs("Changed block tracking", cbt), kvs("Fault tolerance", yes(vm.b("faultTolerance"), "On")),
		kvs("Connected media", strings.Join(vm.sa("connectedMedia"), ", ")), kvs("Passthrough devices", strings.Join(vm.sa("passthrough"), ", ")), kvs("Other devices", other)})
	out := []ui.Widget{vmSection("Settings", "", set)}
	if vols := vm.a("guestDisks"); len(vols) > 0 {
		var rows [][]any
		for _, g := range vols {
			rows = append(rows, []any{g.s("path"), formatBytesShort(g.n("capacityBytes")), formatBytesShort(g.n("freeBytes"))})
		}
		out = append(out, vmSection("Volumes inside the guest", vmPlural(len(vols), "volume"), vmTable([]string{"Volume", "Size", "Free"}, rows)))
	}
	return out
}

func (p *vmPg) vmStorage(vm jv) []ui.Widget {
	m, w, dc := p.m, p.m.words(), vm.s("datacenter")
	disks := vm.a("disks")
	var rows [][]any
	for _, d := range disks {
		name := d.s("label")
		if d.s("controller") != "" {
			name += " (" + d.s("controller") + ")"
		}
		var where any = p.dsLink(dc, d.s("datastore"))
		if d.s("rdm") != "" {
			where = "Raw device " + d.s("rdm")
		}
		mode := ""
		if d.s("mode") != "" && d.s("mode") != "persistent" {
			mode = d.s("mode")
		}
		shared := ""
		if d.s("sharing") != "" && d.s("sharing") != "sharingNone" {
			shared = "shared"
		}
		var file any = d.s("file")
		if p.convert != nil {
			if w := p.convert(d); w != nil {
				file = w
			}
		}
		rows = append(rows, []any{name, formatBytesShort(d.n("capacityBytes")), where, vmJoin([]string{d.s("provisioning"), mode, shared}, ", "), file})
	}
	col := "Datastore"
	if m.hv() {
		col = "Storage"
	}
	out := []ui.Widget{vmSection("Virtual disks", vmPlural(len(disks), "disk"), vmTable([]string{"Disk", "Size", col, "Type", "File"}, rows))}
	f := &vmFolderD{vms: []jv{vm}}
	if st := m.scope(vmRef{kind: "folder"}, f).datastores; len(st) > 0 {
		out = append(out, vmSection(w.datastores, vmPlural(len(st), w.datastore), p.dsTable(st)))
	}
	return out
}

func (p *vmPg) vmNetworks(vm jv) []ui.Widget {
	m, w, dc := p.m, p.m.words(), vm.s("datacenter")
	nics := vm.a("nics")
	var rows [][]any
	for _, n := range nics {
		name := n.s("label")
		if n.s("adapterType") != "" {
			name += " (" + n.s("adapterType") + ")"
		}
		if !n.b("connected") {
			name += ", disconnected"
		}
		var net any = p.netLink(dc, n.s("network"))
		if n.s("network") == "" {
			net = "No network"
		}
		mac := n.s("mac")
		if n.b("manualMac") {
			mac += " (manual)"
		}
		addr := vmIPs(n.sa("ipAddresses"))
		if n.b("static") {
			addr += " (static)"
		}
		rows = append(rows, []any{name, net, mac, addr})
	}
	col := "Network"
	if m.hv() {
		col = "Switch"
	}
	out := []ui.Widget{vmSection("Network adapters", vmPlural(len(nics), "adapter"), vmTable([]string{"Adapter", col, "MAC", "Addresses"}, rows))}
	f := &vmFolderD{vms: []jv{vm}}
	if ns := m.scope(vmRef{kind: "folder"}, f).networks; len(ns) > 0 {
		out = append(out, vmSection(w.networks, vmPlural(len(ns), w.network), p.netTable(ns)))
	}
	return out
}

func (p *vmPg) vmSnapshots(vm jv) []ui.Widget {
	w := p.m.words()
	snaps := vm.a("snapshots")
	var kids []ui.Widget
	if vm.b("consolidationNeeded") {
		l := vmLine("Its disks need consolidation.")
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
		kids = append(kids, l)
	}
	if len(snaps) > 0 {
		var rows [][]any
		for _, s := range snaps {
			q := "No"
			if s.b("quiesced") {
				q = "Yes"
			}
			rows = append(rows, []any{s.s("name"), p.m.when(s.s("created")), q})
		}
		kids = append(kids, vmTable([]string{strings.TrimSuffix(w.snapshots, "s"), "Taken", "Quiesced"}, rows))
	} else {
		kids = append(kids, vmFactsLine("This VM has no "+w.snapshot+"s."))
	}
	return []ui.Widget{vmSection(w.snapshots, vmPlural(len(snaps), w.snapshot), kids...)}
}

// ---- Host pages.

func (p *vmPg) hostSummary(h *vmHostN, sc vmScopeD, root bool) []ui.Widget {
	m, w := p.m, p.m.words()
	host := h.h
	d := host.o("details")
	dc := host.s("datacenter")
	g := newVmCards()
	hv := m.hv()
	if hv && host.s("readError") != "" {
		c := g.card("Not read", false)
		l := vmLine(host.s("name") + " could not be read: " + host.s("readError"))
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
		c.add(l)
		if a := host.sa("addresses"); len(a) > 0 {
			c.add(vmFactsLine("Cluster addresses: " + strings.Join(a, ", ") + ". It is tried by name, then by each address."))
		}
		if p.again != nil {
			c.add(p.again())
		}
		nc := g.card("Configuration", false)
		var cl ui.Widget
		if host.s("cluster") != "" {
			cl = p.clusterLink(dc, host.s("cluster"))
		}
		nc.add(vmKv([]vmKV{kvs("State", vmHostState(host)), kvw("Cluster", cl)}))
		return []ui.Widget{g}
	}
	hw := g.card("Hardware", false)
	cpuName := host.s("cpuModel")
	if cpuName == "" {
		cpuName = "CPU"
	}
	procs := fmt.Sprintf("%d x %s", host.i("sockets"), cpuName)
	if host.i("cores") > 0 {
		procs += ", " + host.s("cores") + " cores"
	}
	if host.i("threads") > 0 {
		procs += ", " + host.s("threads") + " threads"
	}
	hw.add(vmKv([]vmKV{kvs("Hardware", vmJoin([]string{host.s("vendor"), host.s("model")}, " ")), kvs("Processors", procs), kvs("Memory", formatBytesShort(host.n("memoryBytes"))), kvs("Serial number", d.s("serialNumber")), kvs("BIOS", vmJoin([]string{d.s("biosVendor"), d.s("biosVersion")}, " "))}))
	if !hv {
		hw.link("Configure", func() { p.tab("configure") })
	}
	conf := g.card("Configuration", false)
	var read []vmKV
	if root {
		read = []vmKV{kvs("Read at", m.readAt()), kvs("Read by", m.inv.s("collectedBy"))}
	}
	build := ""
	if host.s("build") != "" {
		build = "build " + host.s("build")
	}
	var cl ui.Widget = vmLine("Standalone")
	if host.s("cluster") != "" {
		cl = p.clusterLink(dc, host.s("cluster"))
	}
	if hv {
		hs := d.o("hyperV")
		lm := hs.s("liveMigration")
		if lm == "On" && hs.s("liveMigrationMax") != "" {
			lm += ", " + hs.s("liveMigrationMax") + " at once"
		}
		ip := d.s("managementIp")
		if ip != "" {
			ip = IPMaskText(ip)
		}
		conf.add(vmKv(append([]vmKV{kvs("Windows", vmJoin([]string{host.s("version"), build}, " ")), kvs("State", vmHostState(host)), kvs("Management IP", ip), kvs("Domain", d.s("domain")), kvw("Cluster", cl), kvs("Last boot", m.when(d.s("bootTime"))),
			kvs("VM folder", hs.s("vmPath")), kvs("Virtual disk folder", hs.s("vhdPath")), kvs("Enhanced session", hs.s("enhancedSession")), kvs("NUMA spanning", hs.s("numaSpanning")), kvs("Live migration", lm)}, read...)))
	} else {
		var lic ui.Widget
		if l := host.o("license"); l != nil {
			lic = p.licenseLink(l, l.s("name"))
		}
		health := d.s("overallStatus")
		if health == "gray" {
			health = ""
		}
		conf.add(vmKv(append([]vmKV{kvs(w.version, vmJoin([]string{host.s("version"), build}, " ")), kvs("State", vmHostState(host)), kvs("Management IP", d.s("managementIp")), kvw("Cluster", cl),
			kvw("License", lic), kvs("Last boot", m.when(d.s("bootTime"))), kvs("Health", health)}, read...)))
	}
	cp := g.card("Capacity and usage", false)
	live := false
	if (hv || p.liveSummary) && p.live != nil {
		th := host.n("threads")
		if th == 0 {
			th = host.n("cores")
		}
		live = p.live(cp, vmLiveO{kind: "host", name: host.s("name"), memGiven: h.memMb * 1048576, hasGiven: true, memoryBytes: host.n("memoryBytes"), threads: th})
	}
	if !live {
		if d.has("cpuUsagePercent") && d.s("cpuUsagePercent") != "" {
			cp.add(vmUsage("CPU in use", d.s("cpuUsagePercent")+"%", int(d.n("cpuUsagePercent"))))
		}
		if d.has("memUsagePercent") && d.s("memUsagePercent") != "" {
			cp.add(vmUsage("Memory in use", d.s("memUsagePercent")+"% of "+formatBytesShort(host.n("memoryBytes")), int(d.n("memUsagePercent"))))
		}
		alloc := h.memMb * 1048576
		cp.add(vmUsage("Memory given to VMs", formatBytesShort(alloc)+" of "+formatBytesShort(host.n("memoryBytes")), vmPercent(alloc, host.n("memoryBytes"))))
		th, word := host.n("threads"), "threads"
		if th == 0 {
			th, word = host.n("cores"), "cores"
		}
		line := fmt.Sprintf("%d vCPU given to VMs", h.vcpus)
		if th > 0 {
			per := "thread"
			if word == "cores" {
				per = "core"
			}
			line += fmt.Sprintf(" on %s %s (%s per %s)", jvString(th), word, jvString(math.Round(float64(h.vcpus)*10/th)/10), per)
		}
		cp.add(vmFactsLine(line + "."))
	}
	rc := g.card("Related objects", false)
	rc.add(vmStats([]*vmStatW{
		{Count: len(h.vms), Text: "VMs", Sub: formatCount(h.on) + " on", OnClick: func() { p.tab("vms") }},
		{Count: len(sc.datastores), Text: w.datastores, OnClick: func() { p.tab("datastores") }},
		{Count: len(sc.networks), Text: w.networks, OnClick: func() { p.tab("networks") }},
	}))
	var notes []string
	if hv {
		if root {
			notes = append(notes, m.attention...)
		}
		notes = append(notes, m.inv.sa("warnings")...)
		iss := p.issues(g, notes)
		if host.s("cluster") != "" && m.onlyOneNode() && p.again != nil {
			iss.add(p.again())
		}
		return []ui.Widget{g}
	}
	if root {
		notes = append(append(notes, m.attention...), m.inv.sa("warnings")...)
	} else {
		notes = vcHostIssues([]*vmHostN{h})
	}
	mon := p.issues(g, notes)
	if len(d.sa("alarms"))+len(d.sa("configIssues")) > 0 {
		mon.link("Monitor", func() { p.tab("monitor") })
	}
	return []ui.Widget{g}
}

// issues is hvsIssues: the Alarms and issues card.
func (p *vmPg) issues(g *vmCardsW, notes []string) *vmCardW {
	c := g.card("Alarms and issues", false)
	var items []ui.Widget
	for _, t := range notes {
		items = append(items, vmBullet(t, ""))
	}
	if len(items) == 0 {
		items = append(items, vmBullet("Nothing was reported.", "good"))
	}
	c.add(ui.VBox(3, items...))
	return c
}

// vmBullet is an .vm-attention item: a dot and the text.
func vmBullet(t, tone string) ui.Widget {
	col := ui.Hex("#74551f")
	if tone == "good" {
		col = ui.Hex("#74551f")
	}
	l := vmText("•  "+t, 12, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.Shrink = true, true
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(col, ui.TwinText) }
	return l
}

func vcHostIssues(hosts []*vmHostN) []string {
	var out []string
	for _, h := range hosts {
		d := h.h.o("details")
		for _, a := range append(d.sa("alarms"), d.sa("configIssues")...) {
			if len(hosts) > 1 {
				a = h.h.s("name") + ": " + a
			}
			out = append(out, a)
		}
		if st := vmHostState(h.h); st != "Connected" {
			out = append(out, h.h.s("name")+": "+st)
		}
	}
	return out
}

func (p *vmPg) hostMonitor(h *vmHostN) []ui.Widget {
	d := h.h.o("details")
	alarms, issues, services := d.sa("alarms"), d.sa("configIssues"), d.a("services")
	var items []ui.Widget
	for _, a := range append(alarms, issues...) {
		items = append(items, vmFinding("warning", a, ""))
	}
	if len(items) == 0 {
		items = append(items, vmFinding("good", "No alarms or configuration issues were reported when the inventory was read.", ""))
	}
	pc := func(k string) string {
		if d.s(k) == "" || d.n(k) == 0 {
			return ""
		}
		return d.s(k) + "%"
	}
	health := d.s("overallStatus")
	if health == "" {
		health = "Not reported"
	}
	running := 0
	var rows [][]any
	for _, s := range services {
		r := "No"
		if s.b("running") {
			r = "Yes"
			running++
		}
		lab := s.s("label")
		if lab == "" {
			lab = s.s("key")
		}
		rows = append(rows, []any{lab, r, s.s("policy")})
	}
	return []ui.Widget{
		vmSection("Alarms and configuration issues", vmPlural(len(alarms)+len(issues), "item"), vmFindings(items...)),
		vmSection("Health and usage", "", vmKv([]vmKV{kvs("Overall health", health), kvs("CPU in use", pc("cpuUsagePercent")), kvs("Memory in use", pc("memUsagePercent")), kvs("Last boot", p.m.when(d.s("bootTime"))), kvs("State", vmHostState(h.h))})),
		vmSection("Services", formatCount(running)+" of "+formatCount(len(services))+" running", vmTable([]string{"Service", "Running", "Startup policy"}, rows)),
	}
}

func (p *vmPg) hostConfigure(h *vmHostN) []ui.Widget {
	host, m := h.h, p.m
	d := host.o("details")
	dc := host.s("datacenter")
	rel := m.relations()
	nics, switches, vmk := d.a("physicalNics"), d.a("switches"), d.a("vmkernel")
	adapters, luns, packages := d.a("storageAdapters"), d.a("luns"), d.a("packages")
	var out []ui.Widget
	node := func(title, sub string, build func() []ui.Widget) {
		out = append(out, &vmFoldRow{Title: title, Sub: sub, OnOpen: func() {
			p.fold(title+": "+host.s("name"), ui.VBox(10, build()...))
		}})
		f := out[len(out)-1].(*vmFoldRow)
		f.Focusable, f.Cursor, f.Label = true, ui.CursorHand, title
	}
	bios := ""
	if d.s("biosVersion") != "" {
		bios = "BIOS " + d.s("biosVersion")
	}
	node("Hardware and firmware", vmJoin([]string{host.s("vendor"), host.s("model"), bios}, " "), func() []ui.Widget {
		bd := ""
		if d.s("biosDate") != "" {
			bd = "(" + d.s("biosDate") + ")"
		}
		sp := ""
		if host.s("cpuMhz") != "" && host.n("cpuMhz") != 0 {
			sp = host.s("cpuMhz") + " MHz"
		}
		use := vmJoin([]string{map[bool]string{true: "CPU " + d.s("cpuUsagePercent") + "%"}[d.n("cpuUsagePercent") != 0], map[bool]string{true: "memory " + d.s("memUsagePercent") + "%"}[d.n("memUsagePercent") != 0]}, ", ")
		return []ui.Widget{vmKv([]vmKV{kvs("Vendor and model", vmJoin([]string{host.s("vendor"), host.s("model")}, " ")), kvs("Serial number", d.s("serialNumber")), kvs("Asset tag", d.s("assetTag")), kvs("UUID", d.s("uuid")),
			kvs("BIOS", vmJoin([]string{d.s("biosVendor"), d.s("biosVersion"), bd}, " ")), kvs("Firmware", d.s("firmware")),
			kvs("CPU model", host.s("cpuModel")), kvs("Sockets, cores, threads", vmJoin([]string{host.s("sockets"), host.s("cores"), host.s("threads")}, " / ")), kvs("CPU speed", sp), kvs("Hyperthreading", d.s("hyperthreading")),
			kvs("Memory", formatBytesShort(host.n("memoryBytes"))), kvs("Usage", use), kvs("Last boot", m.when(d.s("bootTime"))), kvs("Health", d.s("overallStatus"))})}
	})
	ntp := ""
	if len(d.sa("ntpServers")) > 0 {
		ntp = "NTP stopped"
		if d.b("ntpRunning") {
			ntp = "NTP running"
		}
	}
	node("Management, DNS and time", vmDot(d.s("managementIp"), ntp), func() []ui.Widget {
		ns := strings.Join(d.sa("ntpServers"), ", ")
		if len(d.sa("ntpServers")) > 0 {
			if d.b("ntpRunning") {
				ns += " (running)"
			} else {
				ns += " (not running)"
			}
		}
		ce := ""
		if d.s("certificateExpiry") != "" {
			ce = "expires " + d.s("certificateExpiry")
		}
		ci := ""
		if d.s("certificateIssuer") != "" {
			ci = "issued by " + d.s("certificateIssuer")
		}
		return []ui.Widget{vmKv([]vmKV{kvs("Host name", vmJoin([]string{d.s("hostName"), d.s("domain")}, ".")), kvs("Management IP", d.s("managementIp")), kvs("Default gateway", d.s("defaultGateway")), kvs("DNS servers", strings.Join(d.sa("dnsServers"), ", ")), kvs("Search domains", strings.Join(d.sa("searchDomains"), ", ")),
			kvs("NTP servers", ns), kvs("Time zone", d.s("timeZone")), kvs("Lockdown mode", d.s("lockdownMode")), kvs("Certificate", vmJoin([]string{ce, ci}, ", ")), kvs("Software acceptance level", d.s("acceptanceLevel"))})}
	})
	lic := host.o("license")
	ls := "Not read"
	if lic != nil {
		ls = lic.s("name")
	}
	node("Licensing", ls, func() []ui.Widget {
		if lic == nil {
			return []ui.Widget{vmFactsLine("Licenses were not read for this host. Read vCenter or ESXi again to include them.")}
		}
		l := lic
		if i := rel.licenseIndex(lic); i >= 0 {
			l = rel.licenses[i]
		}
		ut, ex := "", ""
		if l.has("total") {
			tot := "unlimited"
			if l.n("total") != 0 {
				tot = l.s("total")
			}
			un := ""
			if l.s("unit") != "" {
				un = " " + l.s("unit")
			}
			ut = jvString(l.n("used")) + " / " + tot + un
			ex = l.s("expires")
			if ex == "" {
				ex = "Never"
			}
		}
		return []ui.Widget{vmKv([]vmKV{kvw("License", p.licenseLink(lic, lic.s("name"))), kvs("Key", l.s("key")), kvs("Product", vmJoin([]string{l.s("product"), l.s("version")}, " ")), kvs("Used / total", ut), kvs("Expires", ex)})}
	})
	sw := "switches"
	if len(switches) == 1 {
		sw = "switch"
	}
	node("Network", vmJoin([]string{vmPlural(len(nics), "physical adapter"), formatCount(len(switches)) + " " + sw, vmPlural(len(vmk), "VMkernel adapter")}, ", "), func() []ui.Widget {
		var r1, r2, r3 [][]any
		for _, n := range nics {
			name := n.s("device")
			if n.s("pci") != "" {
				name += " (" + n.s("pci") + ")"
			}
			speed := "Down"
			if s := n.n("speedMb"); s > 0 {
				if s >= 1000 {
					speed = jvString(s/1000) + " Gb"
				} else {
					speed = jvString(s) + " Mb"
				}
				if n.b("duplex") {
					speed += " full"
				}
			}
			r1 = append(r1, []any{name, speed, n.s("driver"), n.s("firmware"), n.s("mac"), n.s("switch")})
		}
		for _, s := range switches {
			var pg []ui.Widget
			for _, x := range s.sa("portgroups") {
				pg = append(pg, p.netLink(dc, x))
			}
			mtu := ""
			if s.n("mtu") != 0 {
				mtu = s.s("mtu")
			}
			r2 = append(r2, []any{s.s("name"), s.s("kind"), mtu, strings.Join(s.sa("uplinks"), ", "), vmLinks(pg, "")})
		}
		for _, k := range vmk {
			addr := vmJoin([]string{k.s("ip"), k.s("mask")}, " / ")
			if k.b("dhcp") {
				addr = "DHCP " + k.s("ip")
			}
			mtu := ""
			if k.n("mtu") != 0 {
				mtu = k.s("mtu")
			}
			r3 = append(r3, []any{k.s("device"), k.s("portgroup"), addr, mtu, strings.Join(k.sa("services"), ", ")})
		}
		return []ui.Widget{vmTable([]string{"Adapter", "Speed", "Driver", "Firmware", "MAC", "Switch"}, r1), vmTable([]string{"Switch", "Kind", "MTU", "Uplinks", "Port groups"}, r2), vmTable([]string{"VMkernel", "Port group", "Address", "MTU", "Services"}, r3)}
	})
	node("Storage", vmJoin([]string{vmPlural(len(h.datastores), "datastore"), vmPlural(len(adapters), "adapter"), vmPlural(len(luns), "device")}, ", "), func() []ui.Widget {
		var r1, r2, r3 [][]any
		for _, n := range h.datastores {
			node := rel.ds(dc, n)
			t, f, c := "", "", ""
			if node != nil {
				t = node.ds.s("type")
				f = formatBytesShort(node.ds.n("freeBytes")) + " of " + formatBytesShort(node.ds.n("capacityBytes"))
				c = formatCount(node.vmCount)
			}
			r1 = append(r1, []any{p.dsLink(dc, n), t, f, c})
		}
		for _, a := range adapters {
			name := a.s("device")
			if a.s("identifier") != "" {
				name += " " + a.s("identifier")
			}
			r2 = append(r2, []any{name, a.s("kind"), a.s("model"), a.s("driver"), a.s("status")})
		}
		for _, l := range luns {
			name := l.s("displayName")
			if name == "" {
				name = l.s("canonicalName")
			}
			t := l.s("type")
			if l.b("ssd") {
				t += ", SSD"
			}
			loc := "No"
			if l.b("local") {
				loc = "Yes"
			}
			r3 = append(r3, []any{name, t, vmJoin([]string{l.s("vendor"), l.s("model")}, " "), formatBytesShort(l.n("capacityBytes")), loc, l.s("state")})
		}
		return []ui.Widget{vmTable([]string{"Datastore", "Type", "Free", "VMs"}, r1), vmTable([]string{"Adapter", "Kind", "Model", "Driver", "Status"}, r2), vmTable([]string{"Device", "Type", "Vendor and model", "Size", "Local", "State"}, r3)}
	})
	acc := ""
	if d.s("acceptanceLevel") != "" {
		acc = " · acceptance " + d.s("acceptanceLevel")
	}
	node("Software packages", vmPlural(len(packages), "package")+acc, func() []ui.Widget {
		var rows [][]any
		for _, x := range packages {
			rows = append(rows, []any{x.s("name"), x.s("version"), x.s("vendor"), x.s("acceptance"), x.s("created")})
		}
		return []ui.Widget{vmTable([]string{"Package", "Version", "Vendor", "Acceptance", "Installed"}, rows)}
	})
	return []ui.Widget{ui.VBox(6, out...)}
}

// ---- Clusters and licenses.

func (p *vmPg) clusterLicenses(c *vmClN) []int {
	names := map[string]bool{}
	for _, h := range c.hosts {
		names[h.h.s("name")] = true
	}
	var out []int
	for i, l := range p.m.relations().licenses {
		for _, n := range l.sa("assignedTo") {
			if names[n] {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

func (p *vmPg) licenseTable(idx []int) ui.Widget {
	rel := p.m.relations()
	var rows [][]any
	for _, i := range idx {
		l := rel.licenses[i]
		name := l.s("name")
		if name == "" {
			name = l.s("edition")
		}
		if name == "" {
			name = "License"
		}
		var cell ui.Widget = p.refLink(vmRef{kind: "license", key: strconv.Itoa(i)}, name)
		if l.s("product") != "" {
			cell = ui.VBox(1, cell, vmFactsLine(vmJoin([]string{l.s("product"), l.s("version")}, " ")))
		}
		tot := "unlimited"
		if l.n("total") != 0 {
			tot = l.s("total")
		}
		un := ""
		if l.s("unit") != "" {
			un = " " + l.s("unit")
		}
		ex := l.s("expires")
		if ex == "" {
			ex = "Never"
		}
		var hs []ui.Widget
		for _, n := range l.sa("assignedTo") {
			hs = append(hs, p.hostLink("", n))
		}
		rows = append(rows, []any{cell, l.s("key"), jvString(l.n("used")) + " / " + tot + un, ex, vmLinks(hs, "")})
	}
	return vmTable([]string{"License", "Key", "Used / total", "Expires", "Assigned to"}, rows)
}

func (p *vmPg) clusterConfigure(c *vmClN) []ui.Widget {
	x := c.cluster
	onOff := func(b bool) string {
		if b {
			return "On"
		}
		return "Off"
	}
	adm := ""
	if x.b("ha") {
		adm = onOff(x.b("haAdmissionControl"))
	}
	evc := x.s("evcMode")
	if evc == "" {
		evc = "Off"
	}
	var pools []jv
	for _, pl := range p.m.inv.a("resourcePools") {
		if pl.s("owner") == c.name && pl.s("datacenter") == x.s("datacenter") {
			pools = append(pools, pl)
		}
	}
	var rows [][]any
	for _, pl := range pools {
		name := pl.s("name")
		if pl.b("vApp") {
			name += " (vApp)"
		}
		lim := func(v float64, unit string) string {
			if v > 0 {
				return jvString(v) + " " + unit
			}
			return "unlimited"
		}
		rows = append(rows, []any{name, pl.s("parent"), jvString(pl.n("cpuReservationMhz")) + " MHz / " + lim(pl.n("cpuLimitMhz"), "MHz"), jvString(pl.n("memReservationMb")) + " MB / " + lim(pl.n("memLimitMb"), "MB"), formatCount(pl.i("vmCount"))})
	}
	lic := p.clusterLicenses(c)
	return []ui.Widget{
		vmSection("vSphere services", "", vmKv([]vmKV{kvs("High availability", onOff(x.b("ha"))), kvs("Admission control", adm), kvs("Host monitoring", x.s("haHostMonitoring")), kvs("DRS", onOff(x.b("drs"))), kvs("DRS automation", x.s("drsBehavior")), kvs("EVC mode", evc), kvs("vSAN", onOff(x.b("vsan")))})),
		vmSection("Resource pools", vmPlural(len(pools), "pool"), vmTable([]string{"Pool", "Parent", "CPU reservation / limit", "Memory reservation / limit", "VMs"}, rows)),
		vmSection("Licensing", vmPlural(len(lic), "license"), p.licenseTable(lic)),
	}
}

func (p *vmPg) licensePage(l jv) []ui.Widget {
	g := newVmCards()
	c := g.card("License", false)
	ex := l.s("expires")
	if ex == "" {
		ex = "Never"
	}
	c.add(vmKv([]vmKV{kvs("Edition", l.s("edition")), kvs("Key", l.s("key")), kvs("Product", vmJoin([]string{l.s("product"), l.s("version")}, " ")), kvs("Expires", ex)}))
	c.add(vmFactsLine("Keys are shown with their middle groups hidden, as in vSphere's own lists."))
	u := g.card("Usage", false)
	total := l.n("total")
	tot := "unlimited"
	if total != 0 {
		tot = l.s("total")
	}
	un := ""
	if l.s("unit") != "" {
		un = " " + l.s("unit")
	}
	pct := 0
	if total != 0 {
		pct = vmPercent(l.n("used"), total)
	}
	u.add(vmUsage("Used", jvString(l.n("used"))+" of "+tot+un, pct))
	return []ui.Widget{g}
}

func (p *vmPg) licenseHosts(l jv) []ui.Widget {
	rel := p.m.relations()
	var hosts []*vmHostN
	var other []string
	for _, n := range l.sa("assignedTo") {
		if h := rel.hostBy["*"+n]; h != nil {
			hosts = append(hosts, h)
		} else {
			other = append(other, n)
		}
	}
	var out []ui.Widget
	if len(hosts) > 0 {
		out = append(out, p.hostTable(hosts))
	}
	if len(other) > 0 {
		out = append(out, vmFactsLine(strings.Join(other, ", ")))
	}
	if len(out) == 0 {
		out = append(out, vmFactsLine("Not assigned."))
	}
	return out
}

// ---- Tables.

func (p *vmPg) hostTable(hosts []*vmHostN) ui.Widget {
	var rows [][]any
	for _, h := range hosts {
		host := h.h
		var cl any = "Standalone"
		if host.s("cluster") != "" {
			cl = p.clusterLink(host.s("datacenter"), host.s("cluster"))
		}
		cpu := host.s("cpuModel")
		if cpu == "" {
			cpu = "CPU"
		}
		b := ""
		if host.s("build") != "" {
			b = "(" + host.s("build") + ")"
		}
		rows = append(rows, []any{p.refLink(vmRef{kind: "host", key: h.key}, host.s("name")), vmHostState(host), cl, vmJoin([]string{host.s("vendor"), host.s("model")}, " "),
			fmt.Sprintf("%d x %s, %s", host.i("sockets"), cpu, formatBytesShort(host.n("memoryBytes"))), vmJoin([]string{host.s("version"), b}, " "), formatCount(len(h.vms)) + " (" + formatCount(h.on) + " on)"})
	}
	return vmTable([]string{"Host", "State", "Cluster", "Hardware", "CPU and memory", p.m.words().version, "VMs"}, rows)
}

func (p *vmPg) diskLine(vm, d jv) ui.Widget {
	t := vmLine(d.s("label") + " " + formatBytesShort(d.n("capacityBytes")))
	if d.s("datastore") != "" {
		kids := []ui.Widget{t, vmLine("on"), p.dsLink(vm.s("datacenter"), d.s("datastore"))}
		if d.s("rdm") != "" {
			kids = append(kids, vmLine("(RDM)"))
		}
		row := ui.HBox(4, kids...)
		row.Wrap, row.Align = true, ui.AlignCenter
		return row
	}
	if d.s("rdm") != "" {
		t.Text += " (raw device)"
	}
	return t
}

func (p *vmPg) nicLine(vm, n jv) ui.Widget {
	var kids []ui.Widget
	if n.s("network") != "" {
		kids = append(kids, p.netLink(vm.s("datacenter"), n.s("network")))
	} else {
		kids = append(kids, vmLine("No network"))
	}
	if ips := n.sa("ipAddresses"); len(ips) > 0 {
		kids = append(kids, vmLine(vmIPs(ips)))
	}
	row := ui.HBox(4, kids...)
	row.Wrap, row.Align = true, ui.AlignCenter
	return row
}

const vmRowLimit = 200

func (p *vmPg) vmTableOf(vms []jv) []ui.Widget {
	shown := vms
	if len(shown) > vmRowLimit {
		shown = shown[:vmRowLimit]
	}
	var rows [][]any
	for _, vm := range shown {
		var name ui.Widget = p.vmLink(vm)
		if vm.b("template") {
			name = ui.VBox(1, name, vmFactsLine("Template"))
		}
		os := vm.s("guestOsRunning")
		if os == "" {
			os = vm.s("guestOs")
		}
		if os == "" {
			os = "Unknown"
		}
		var dl, nl []ui.Widget
		for _, d := range vm.a("disks") {
			dl = append(dl, p.diskLine(vm, d))
		}
		for _, n := range vm.a("nics") {
			nl = append(nl, p.nicLine(vm, n))
		}
		rows = append(rows, []any{name, vmPower(vm), vmChip(p.m.status(vm)), os, nz(p.hostLink(vm.s("datacenter"), vm.s("host"))), vm.s("cpus") + " vCPU, " + formatBytesShort(vm.n("memoryMb")*1048576), vmLinesW(dl), vmLinesW(nl)})
	}
	out := []ui.Widget{vmTable([]string{"VM", "Power", "Readiness", "Guest OS", "Host", "CPU and memory", "Storage", "Networks"}, rows)}
	if len(vms) > len(shown) {
		out = append(out, vmFactsLine(fmt.Sprintf("Showing %d of %s. Filter the tree or use the inventory's VMs tab to narrow the list.", len(shown), formatCount(len(vms)))))
	}
	return out
}

func (p *vmPg) dsTable(nodes []*vmDsN) ui.Widget {
	var rows [][]any
	for _, n := range nodes {
		d := n.ds
		c := d.n("capacityBytes")
		used := vmPercent(c-d.n("freeBytes"), c)
		var free any = formatBytesShort(d.n("freeBytes"))
		if c > 0 {
			u := vmUsage("", "", used)
			free = ui.HBox(6, vmLine(formatBytesShort(d.n("freeBytes"))), &vmMeterW{Pct: used})
			_ = u
		}
		sh := "No"
		if d.b("shared") {
			sh = "Yes"
		}
		rows = append(rows, []any{p.refLink(vmRef{kind: "datastore", key: n.key}, d.s("name")), d.s("type"), formatBytesShort(c), free, formatBytesShort(d.n("provisionedBytes")), formatCount(n.vmCount), sh})
	}
	return vmTable([]string{"Name", "Type", "Capacity", "Free", "Provisioned", "VMs", "Shared"}, rows)
}

// vmMeterW is .vm-meter: a small used-space bar beside a free figure.
type vmMeterW struct {
	ui.Node
	Pct int
}

func (v *vmMeterW) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 44, H: 16} }
func (v *vmMeterW) Layout(_ *ui.Ctx, r ui.Rect)      { v.Bounds = r }
func (v *vmMeterW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := ui.Rect{X: v.Bounds.X, Y: v.Bounds.Y + 5, W: v.Bounds.W, H: 6}
	c.FillRoundRect(r, 3, x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill))
	col := ui.Hex("#2f6fd6")
	if v.Pct >= 90 {
		col = ui.Hex("#d14343")
	}
	f := r
	f.W = r.W * float64(v.Pct) / 100
	if f.W > 0 {
		c.FillRoundRect(f, 3, col)
	}
}
func (v *vmMeterW) Event(*ui.Ctx, *ui.Event) bool { return false }

func (p *vmPg) netTable(nodes []*vmNetN) ui.Widget {
	var rows [][]any
	for _, n := range nodes {
		x := n.net
		vlan := x.s("vlan")
		if vlan == "None" {
			vlan = ""
		}
		var sw any = ""
		if x.s("switch") != "" {
			sw = p.refLink(vmRef{kind: "switch", key: vmKey(x.s("datacenter"), x.s("switch"))}, x.s("switch"))
		}
		rows = append(rows, []any{p.refLink(vmRef{kind: "network", key: n.key}, x.s("name")), vlan, x.s("kind"), sw, formatCount(n.vmCount)})
	}
	return vmTable([]string{"Name", "VLAN", "Kind", "Switch", "VMs"}, rows)
}

func (p *vmPg) diskRows(refs []vmDiskRef, showStore bool) [][]any {
	var rows [][]any
	for _, r := range refs {
		lab := r.disk.s("label")
		if r.disk.s("rdm") != "" {
			lab += " (RDM " + r.disk.s("rdm") + ")"
		}
		row := []any{p.vmLink(r.vm), nz(p.hostLink(r.vm.s("datacenter"), r.vm.s("host"))), lab, formatBytesShort(r.disk.n("capacityBytes")), r.disk.s("provisioning")}
		if showStore {
			row = append(row, r.disk.s("datastore"))
		}
		rows = append(rows, append(row, r.disk.s("file")))
	}
	return rows
}

func (p *vmPg) nicRows(refs []vmNicRef) [][]any {
	var rows [][]any
	for _, r := range refs {
		lab := r.nic.s("label")
		if r.nic.s("adapterType") != "" {
			lab += " (" + r.nic.s("adapterType") + ")"
		}
		con := "No"
		if r.nic.b("connected") {
			con = "Yes"
		}
		addr := vmIPs(r.nic.sa("ipAddresses"))
		if r.nic.b("static") {
			addr += " (static)"
		}
		rows = append(rows, []any{p.vmLink(r.vm), nz(p.hostLink(r.vm.s("datacenter"), r.vm.s("host"))), lab, r.nic.s("mac"), con, addr})
	}
	return rows
}

// ---- Container pages (vmSummaryFor).

func vmCounted(m map[string]int, n int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for i, k := range keys {
		if i >= 3 {
			break
		}
		if n > 1 {
			parts = append(parts, fmt.Sprintf("%d x %s", m[k], k))
		} else {
			parts = append(parts, k)
		}
	}
	s := strings.Join(parts, ", ")
	if len(keys) > 3 {
		s += fmt.Sprintf(", and %d more", len(keys)-3)
	}
	return s
}

func hvuGHz(mhz float64) string {
	g := mhz / 1000
	if g >= 100 {
		return fmt.Sprintf("%.1f GHz", g)
	}
	return fmt.Sprintf("%.1f GHz", g)
}

func (p *vmPg) hardwareCard(g *vmCardsW, hosts []*vmHostN) {
	hw := g.card("Hardware", false)
	models, cpus := map[string]int{}, map[string]int{}
	var sockets, cores, threads, mem, mhz float64
	up := 0
	for _, h := range hosts {
		x := h.h
		if mm := vmJoin([]string{x.s("vendor"), x.s("model")}, " "); mm != "" {
			models[mm]++
		}
		if x.s("cpuModel") != "" {
			cpus[x.s("cpuModel")]++
		}
		sockets += x.n("sockets")
		cores += x.n("cores")
		threads += x.n("threads")
		mem += x.n("memoryBytes")
		mhz += x.n("cpuMhz") * x.n("cores")
		if vmHostState(x) == "Connected" {
			up++
		}
	}
	th := ""
	if threads > 0 {
		th = formatCount(int(threads))
	}
	cap := ""
	if mhz > 0 {
		cap = hvuGHz(mhz)
	}
	hw.add(vmKv([]vmKV{kvs("Hosts", formatCount(up)+" of "+vmPlural(len(hosts), "host")+" connected"), kvs("Hardware", vmCounted(models, len(hosts))), kvs("Processors", vmCounted(cpus, len(hosts))),
		kvs("Sockets, cores, threads", vmJoin([]string{formatCount(int(sockets)), formatCount(int(cores)), th}, " / ")), kvs("CPU capacity", cap), kvs("Memory", formatBytesShort(mem))}))
	hw.link("Hosts", func() { p.tab("hosts") })
}

func vcVersions(hosts []*vmHostN) string {
	v := map[string]int{}
	for _, h := range hosts {
		b := ""
		if h.h.s("build") != "" {
			b = "build " + h.h.s("build")
		}
		if t := vmJoin([]string{h.h.s("version"), b}, " "); t != "" {
			v[t]++
		}
	}
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		if len(hosts) > 1 {
			parts = append(parts, fmt.Sprintf("%d x %s", v[k], k))
		} else {
			parts = append(parts, k)
		}
	}
	return strings.Join(parts, ", ")
}

func (p *vmPg) licenseLinks(idx []int) ui.Widget {
	rel := p.m.relations()
	var ws []ui.Widget
	for _, i := range idx {
		l := rel.licenses[i]
		n := l.s("name")
		if n == "" {
			n = l.s("edition")
		}
		if n == "" {
			n = "License"
		}
		ws = append(ws, p.refLink(vmRef{kind: "license", key: strconv.Itoa(i)}, n))
	}
	return vmLinks(ws, "None read")
}

func (p *vmPg) summaryFor(ref vmRef, data any, sc vmScopeD) []ui.Widget {
	m, w := p.m, p.m.words()
	rel := m.relations()
	if ref.kind == "host" {
		return p.hostSummary(data.(*vmHostN), sc, false)
	}
	if ref.kind == "root" && (m.hv() || m.inv.s("serverType") == "ESXi host") && len(rel.hosts) == 1 {
		h1 := rel.hosts[0]
		return p.hostSummary(h1, m.scope(vmRef{kind: "host", key: h1.key}, h1), true)
	}
	g := newVmCards()
	vms := sc.vms
	on, vcpus := 0, 0
	var mem, prov, used float64
	for _, vm := range vms {
		if vm.s("powerState") == "poweredOn" {
			on++
		}
		vcpus += vm.i("cpus")
		mem += vm.n("memoryMb") * 1048576
		prov += vm.n("provisionedBytes")
		used += vm.n("usedBytes")
	}
	vcSet := !m.hv() && (ref.kind == "root" || ref.kind == "datacenter" || ref.kind == "cluster") && len(sc.hosts) > 0
	if vcSet {
		p.hardwareCard(g, sc.hosts)
	}
	allLic := make([]int, len(rel.licenses))
	for i := range allLic {
		allLic[i] = i
	}
	if ref.kind == "root" {
		inv := m.inv
		s := m.state.o("summary")
		t := "Inventory"
		if vcSet {
			t = "Configuration"
		}
		info := g.card(t, false)
		srv := inv.s("server")
		if inv.s("serverType") != "" {
			srv += " (" + inv.s("serverType") + ")"
		}
		prod := inv.s("product")
		if prod == "" {
			prod = s.s("product")
		}
		b := ""
		if inv.s("build") != "" {
			b = "build " + inv.s("build")
		}
		ver := vmJoin([]string{prod, b}, ", ")
		if ver == "" {
			ver = "Unknown"
		}
		var vv, cls string
		var lic ui.Widget
		if vcSet {
			vv, cls, lic = vcVersions(sc.hosts), formatCount(len(inv.a("clusters"))), p.licenseLinks(allLic)
		}
		rw := ""
		if inv.s("appVersion") != "" {
			rw = "version " + inv.s("appVersion")
		}
		watch := ""
		if s.has("snapshots") {
			watch = vmPlural(s.i("snapshots"), w.snapshot) + ", " + vmPlural(s.i("staticIpVms"), "VM") + " with static IPs"
		}
		info.add(vmKv([]vmKV{kvs("Server", srv), kvs("Version", ver), kvs(w.version, vv), kvs("Clusters", cls), kvw("Licenses", lic), kvs("Read at", m.readAt()), kvs("Read by", inv.s("collectedBy")), kvs("Read with", rw), kvs("Watch for", watch)}))
	}
	if vcSet && ref.kind == "datacenter" {
		dc, _ := data.(string)
		var cl []ui.Widget
		for _, c := range m.inv.a("clusters") {
			if m.skipDC() || c.s("datacenter") == dc {
				cl = append(cl, p.clusterLink(c.s("datacenter"), c.s("name")))
			}
		}
		g.card("Configuration", false).add(vmKv([]vmKV{kvs("Datacenter", dc), kvw("Clusters", vmLinks(cl, "None")), kvs(w.version, vcVersions(sc.hosts))}))
	}
	if (ref.kind == "root" || ref.kind == "datacenter") && vcSet && !p.liveSummary {
		var sm, st, cu, cw, mu, mw, scap, sf float64
		for _, h := range sc.hosts {
			x := h.h
			d := x.o("details")
			t := x.n("threads")
			if t == 0 {
				t = x.n("cores")
			}
			mm := x.n("memoryBytes")
			sm += mm
			st += t
			if d.s("cpuUsagePercent") != "" {
				cu += d.n("cpuUsagePercent") * math.Max(1, t)
				cw += math.Max(1, t)
			}
			if d.s("memUsagePercent") != "" {
				mu += d.n("memUsagePercent") * mm / 100
				mw += mm
			}
		}
		for _, n := range sc.datastores {
			if v, ok := n.ds["accessible"].(bool); !ok || v {
				scap += n.ds.n("capacityBytes")
				sf += n.ds.n("freeBytes")
			}
		}
		cc := g.card("Capacity and usage", false)
		if cw > 0 {
			pc := int(math.Round(cu / cw))
			cc.add(vmUsage("CPU in use", fmt.Sprintf("%d%% of %s threads", pc, formatCount(int(st))), pc))
		}
		if mw > 0 {
			cc.add(vmUsage("Memory in use", fmt.Sprintf("%d%% of %s", vmPercent(mu, mw), formatBytesShort(mw)), vmPercent(mu, mw)))
		}
		cc.add(vmUsage("Memory given to VMs", formatBytesShort(mem)+" of "+formatBytesShort(sm), vmPercent(mem, sm)))
		if scap > 0 {
			cc.add(vmUsage("Datastores used", formatBytesShort(scap-sf)+" of "+formatBytesShort(scap), vmPercent(scap-sf, scap)))
		}
		cc.add(vmFactsLine("Figures from the read at " + m.readAt() + ". Sign in to " + m.inv.s("server") + " in Discovery for live figures."))
	}
	if (ref.kind == "root" || ref.kind == "datacenter") && p.liveSummary && p.live != nil {
		var rmem, rth float64
		var names []string
		for _, h := range sc.hosts {
			rmem += h.h.n("memoryBytes")
			t := h.h.n("threads")
			if t == 0 {
				t = h.h.n("cores")
			}
			rth += t
			names = append(names, h.h.s("name"))
		}
		cc := g.card("Capacity and usage", false)
		if ref.kind == "root" {
			p.live(cc, vmLiveO{kind: "all", name: m.inv.s("server"), memoryBytes: rmem, threads: rth})
		} else {
			dc, _ := data.(string)
			p.live(cc, vmLiveO{kind: "set", name: dc, hosts: names, memoryBytes: rmem, threads: rth})
		}
	}
	if ref.kind == "datastore" {
		n := data.(*vmDsN)
		d := n.ds
		yn := func(b bool) string {
			if b {
				return "Yes"
			}
			return "No"
		}
		acc := "Yes"
		if v, ok := d["accessible"].(bool); ok && !v {
			acc = "No"
		}
		dcs := d.s("datacenter")
		if m.skipDC() {
			dcs = ""
		}
		var hs []ui.Widget
		for _, h := range d.sa("hosts") {
			hs = append(hs, p.hostLink(d.s("datacenter"), h))
		}
		g.card("Details", false).add(vmKv([]vmKV{kvs("Type", d.s("type")), kvs("Shared", yn(d.b("shared"))), kvs("Accessible", acc), kvs("Datacenter", dcs), kvs("URL", d.s("url")), kvw("Mounted on", vmLinks(hs, "not reported (read the server again in Discovery to include it)"))}))
		cc := g.card("Capacity", false)
		c, free := d.n("capacityBytes"), d.n("freeBytes")
		cc.add(vmUsage("Used", formatBytesShort(c-free)+" of "+formatBytesShort(c)+" ("+formatBytesShort(free)+" free)", vmPercent(c-free, c)))
		if d.n("provisionedBytes") != 0 {
			cc.add(vmUsage("Provisioned", fmt.Sprintf("%s (%d%% of capacity)", formatBytesShort(d.n("provisionedBytes")), vmPercent(d.n("provisionedBytes"), math.Max(c, 1))), vmPercent(d.n("provisionedBytes"), c)))
		}
		cc.add(vmFactsLine(vmPlural(len(n.disks), "virtual disk") + " of " + vmPlural(n.vmCount, "VM") + ", " + formatBytesShort(n.diskBytes) + " in all."))
	}
	if ref.kind == "network" {
		n := data.(*vmNetN).net
		vlan := n.s("vlan")
		if vlan == "" || vlan == "None" {
			vlan = "None"
		}
		var sw ui.Widget
		if n.s("switch") != "" {
			sw = p.refLink(vmRef{kind: "switch", key: vmKey(n.s("datacenter"), n.s("switch"))}, n.s("switch"))
		}
		dcs := n.s("datacenter")
		if m.skipDC() {
			dcs = ""
		}
		g.card("Details", false).add(vmKv([]vmKV{kvs("VLAN", vlan), kvs("Kind", n.s("kind")), kvw("Switch", sw), kvs("Datacenter", dcs)}))
	}
	if ref.kind == "switch" {
		sd := data.(*vmSwitchD)
		var dvs jv
		for _, x := range m.inv.a("switches") {
			if x.s("name") == sd.name && x.s("datacenter") == sd.datacenter {
				dvs = x
			}
		}
		type per struct {
			h *vmHostN
			s jv
		}
		var pers []per
		for _, h := range rel.hosts {
			for _, x := range h.h.o("details").a("switches") {
				if x.s("name") == sd.name {
					pers = append(pers, per{h, x})
				}
			}
		}
		kind := sd.networks[0].net.s("kind")
		if dvs != nil || kind == "Distributed" {
			kind = "Distributed switch"
		} else if len(pers) > 0 {
			kind = pers[0].s.s("kind")
		}
		mtu, ports, disc, ver := "", "", "", ""
		var upl, hs ui.Widget
		if dvs != nil {
			ver, disc = dvs.s("version"), dvs.s("discovery")
			if dvs.n("mtu") != 0 {
				mtu = dvs.s("mtu")
			}
			if dvs.n("ports") != 0 {
				ports = formatCount(dvs.i("ports"))
			}
			if dvs.n("uplinks") != 0 {
				upl = vmLine(formatCount(dvs.i("uplinks")))
			}
			var hl []ui.Widget
			for _, x := range dvs.sa("hosts") {
				hl = append(hl, p.hostLink(sd.datacenter, x))
			}
			if len(hl) > 0 {
				hs = vmLinks(hl, "")
			}
		}
		if mtu == "" && len(pers) > 0 && pers[0].s.n("mtu") != 0 {
			mtu = pers[0].s.s("mtu")
		}
		if upl == nil && len(pers) > 0 {
			var ls []ui.Widget
			for _, x := range pers {
				u := strings.Join(x.s.sa("uplinks"), ", ")
				if u == "" {
					u = "none"
				}
				ls = append(ls, vmLine(x.h.h.s("name")+": "+u))
			}
			upl = vmLinks(ls, "")
		}
		if hs == nil && len(pers) > 0 {
			var hl []ui.Widget
			for _, x := range pers {
				hl = append(hl, p.refLink(vmRef{kind: "host", key: x.h.key}, x.h.h.s("name")))
			}
			hs = vmLinks(hl, "")
		}
		g.card("Details", false).add(vmKv([]vmKV{kvs("Kind", kind), kvs("Version", ver), kvs("MTU", mtu), kvs("Ports", ports), kvw("Uplinks", upl), kvs("Discovery protocol", disc), kvw("Hosts", hs)}))
	}
	if ref.kind == "cluster" {
		c := data.(*vmClN)
		x := c.cluster
		if x == nil {
			x = jv{}
		}
		var cores, hmem float64
		for _, h := range c.hosts {
			cores += h.h.n("cores")
			hmem += h.h.n("memoryBytes")
		}
		t := "Configuration"
		if m.hv() {
			t = "Failover cluster"
		}
		cl := g.card(t, false)
		ha := "Not a cluster"
		if c.cluster != nil {
			if m.hv() {
				ha = "Failover clustering"
			} else if x.b("ha") {
				ac, hm := "", ""
				if x.b("haAdmissionControl") {
					ac = "admission control"
				}
				if x.s("haHostMonitoring") != "" {
					hm = "host monitoring " + x.s("haHostMonitoring")
				}
				ha = vmJoin([]string{"On", ac, hm}, ", ")
			} else {
				ha = "Off"
			}
		}
		drs := ""
		if c.cluster != nil && !m.hv() {
			drs = "Off"
			if x.b("drs") {
				drs = vmJoin([]string{"On", x.s("drsBehavior")}, ", ")
			}
		}
		vsan := ""
		if x.b("vsan") {
			vsan = "On"
		}
		dcs := x.s("datacenter")
		if m.skipDC() {
			dcs = ""
		}
		var vv string
		var lic ui.Widget
		if vcSet {
			vv, lic = vcVersions(c.hosts), p.licenseLinks(p.clusterLicenses(c))
		}
		cl.add(vmKv([]vmKV{kvs("High availability", ha), kvs("DRS", drs), kvs("EVC mode", x.s("evcMode")), kvs("vSAN", vsan), kvs("Datacenter", dcs), kvs(w.version, vv), kvw("Licenses", lic)}))
		if m.onlyOneNode() && p.again != nil {
			l := vmLine("Only the node that was read is shown. Read the cluster again to list every node and its VMs.")
			l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
			cl.add(l)
			cl.add(p.again())
		}
		totalMem := x.n("memoryBytes")
		if totalMem == 0 {
			totalMem = hmem
		}
		cc0 := x.n("cpuCores")
		if cc0 == 0 {
			cc0 = cores
		}
		ct := "Capacity"
		if m.hv() || p.liveSummary {
			ct = "Capacity and usage"
		}
		cc := g.card(ct, false)
		live := false
		if m.hv() && p.live != nil {
			live = p.live(cc, vmLiveO{kind: "all", name: c.name, memoryBytes: totalMem, threads: cores})
		} else if p.liveSummary && p.live != nil {
			cc.add(vmKv([]vmKV{kvs("Hosts", formatCount(len(c.hosts))), kvs("Processor cores", formatCount(int(cc0)))}))
			var names []string
			for _, h := range c.hosts {
				names = append(names, h.h.s("name"))
			}
			live = p.live(cc, vmLiveO{kind: "set", name: c.name, hosts: names, memoryBytes: totalMem, threads: cores})
		}
		if !live && !m.hv() {
			cc.add(vmKv([]vmKV{kvs("Hosts", formatCount(len(c.hosts))), kvs("Processor cores", formatCount(int(cc0))), kvs("Memory", formatBytesShort(totalMem))}))
			cc.add(vmUsage("Memory given to VMs", formatBytesShort(mem)+" of "+formatBytesShort(totalMem), vmPercent(mem, totalMem)))
			if cc0 > 0 {
				cc.add(vmFactsLine(fmt.Sprintf("%d vCPU on %s cores (%s per core).", vcpus, jvString(cc0), jvString(math.Round(float64(vcpus)*10/cc0)/10))))
			}
		}
		if lic := p.clusterLicenses(c); len(lic) > 0 && !vcSet {
			g.card("Licensing", false).add(p.licenseLinks(lic))
		}
	}
	if ref.kind == "folder" {
		f := data.(*vmFolderD)
		dcs := f.datacenter
		if m.skipDC() {
			dcs = ""
		}
		g.card("Folder", false).add(vmKv([]vmKV{kvs("Path", f.name), kvs("Datacenter", dcs)}))
	}
	st := "Related objects"
	if (ref.kind == "root" || ref.kind == "datacenter") && !vcSet {
		st = "Contents"
	}
	sc2 := g.card(st, !vcSet)
	var stats []*vmStatW
	if len(sc.clusters) > 0 {
		stats = append(stats, &vmStatW{Count: len(sc.clusters), Text: "Clusters", OnClick: func() { p.tab("hosts") }})
	}
	if sc.hasHosts {
		stats = append(stats, &vmStatW{Count: len(sc.hosts), Text: "Hosts", OnClick: func() { p.tab("hosts") }})
	}
	if sc.hasVMs {
		stats = append(stats, &vmStatW{Count: len(vms), Text: "VMs", Sub: formatCount(on) + " on", OnClick: func() { p.tab("vms") }})
	}
	if sc.hasDS {
		stats = append(stats, &vmStatW{Count: len(sc.datastores), Text: w.datastores, OnClick: func() { p.tab("datastores") }})
	}
	if sc.hasNets {
		t := w.networks
		if ref.kind == "switch" {
			t = "Port groups"
		}
		stats = append(stats, &vmStatW{Count: len(sc.networks), Text: t, OnClick: func() { p.tab("networks") }})
	}
	if ref.kind == "root" && len(rel.licenses) > 0 {
		stats = append(stats, &vmStatW{Count: len(rel.licenses), Text: "Licenses", OnClick: func() { p.tab("licenses") }})
	}
	sc2.add(vmStats(stats))
	if len(vms) > 0 && ref.kind != "datastore" {
		g.card("Resources given to VMs", false).add(vmKv([]vmKV{kvs("vCPU", formatCount(vcpus)), kvs("Memory", formatBytesShort(mem)), kvs("Storage", formatBytesShort(prov)+" provisioned, "+formatBytesShort(used)+" used")}))
	}
	if ref.kind == "cluster" && m.hv() {
		p.issues(g, m.inv.sa("warnings"))
	}
	if vcSet && ref.kind != "root" {
		hi := p.issues(g, vcHostIssues(sc.hosts))
		for _, h := range sc.hosts {
			d := h.h.o("details")
			if len(d.sa("alarms"))+len(d.sa("configIssues")) > 0 {
				hi.link("Hosts", func() { p.tab("hosts") })
				break
			}
		}
	}
	if ref.kind == "root" && vcSet {
		p.issues(g, append(append([]string{}, m.attention...), m.inv.sa("warnings")...))
	} else if ref.kind == "root" {
		att := g.card("Needs attention", true)
		var items []ui.Widget
		for _, t := range append(append([]string{}, m.attention...), m.inv.sa("warnings")...) {
			items = append(items, vmBullet(t, ""))
		}
		if len(items) == 0 {
			items = append(items, vmBullet("Nothing was reported.", "good"))
		}
		att.add(ui.VBox(3, items...))
	}
	return []ui.Widget{g}
}

// utilization is the Utilization tab (renderHvUtilization); it is filled
// by the live watch, which the screen supplies.
func (p *vmPg) utilization(ref vmRef, data any) []ui.Widget {
	if p.utilFn != nil {
		return p.utilFn(ref, data)
	}
	return []ui.Widget{vmFactsLine("Live utilization is read while this tab is open.")}
}
