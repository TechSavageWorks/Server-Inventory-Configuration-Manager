package screens

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Live utilization (rules 92, 93, 94): the Capacity and usage rows of a
// Summary (hvsLive) and the Utilization tab (renderHvUtilization). Both
// read the same read-only watch: GET /api/hvperf?host= for Hyper-V, GET
// /api/vcperf?server= for vCenter and ESXi (the Discovery sign-in). The
// poll goroutine asks only while a live card or the tab shows (liveWant,
// set on the UI thread), every 5 s, or every second during the first
// reading.

const (
	vmLiveEvery = 5 * time.Second
	vmLiveQuick = time.Second
)

// vmLiveItem is one card's live rows (hvsLive's it).
type vmLiveItem struct {
	o      vmLiveO
	rows   map[string]*vmUsageW
	facts  *ui.Label
	status *ui.Label
}

// vmUtil is the Utilization tab (hvu): its scope, sort and box.
type vmUtil struct {
	shown  bool
	scope  vmUtilScope
	sort   string
	dir    int
	allVMs bool
	box    *ui.Box
	why    string
	// sections are the tables the tiles scroll to (hvuGo).
	sections map[string]ui.Widget
}

type vmUtilScope struct {
	kind, name, id, dc, label, key string
	hosts                          []string
	vmIDs                          map[string]bool
}

// liveLoop is the poll goroutine's step: one read when one is wanted.
func (s *VmPlatforms) liveLoop() {
	if !s.liveWant.Load() {
		return
	}
	p, _ := s.livePath.Load().(string)
	if p == "" {
		return
	}
	key, _ := s.liveKeyA.Load().(string)
	var raw json.RawMessage
	err := discGet(s.api, p, &raw)
	s.onUI(func() { s.liveApply(key, raw, err) })
}

func (s *VmPlatforms) liveEvery() time.Duration {
	if s.liveQuick.Load() {
		return vmLiveQuick
	}
	return vmLiveEvery
}

// liveVC is hvuVC: the read is vCenter or ESXi.
func (s *VmPlatforms) liveVC() bool { return s.m.inv != nil && !s.m.hv() }

// liveServerKey is hvuServerKey.
func (s *VmPlatforms) liveServerKey() string {
	if s.m.inv == nil {
		return ""
	}
	if s.liveVC() {
		return "vc:" + s.m.inv.s("server")
	}
	return "hv:" + s.m.inv.s("server")
}

// liveSummary is vmLiveSummary: a vCenter or ESXi read whose sign-in is
// held shows live figures; a saved inventory keeps the read's figures.
func (s *VmPlatforms) liveSummary() bool {
	if !s.liveVC() {
		return false
	}
	sv := strings.ToLower(s.m.inv.s("server"))
	for _, c := range s.st.a("connections") {
		if c.s("kind") == "vsphere" && c.b("signedIn") && strings.ToLower(c.s("server")) == sv {
			return true
		}
	}
	return false
}

// liveBegin forgets the cards of the page drawn before (drawPage).
func (s *VmPlatforms) liveBegin() {
	s.liveItems = nil
	s.util.shown = false
	s.pg.liveSummary = s.liveSummary()
}

// liveSync tells the poll goroutine what to read after a page is drawn.
func (s *VmPlatforms) liveSync() {
	want := len(s.liveItems) > 0 || s.util.shown
	s.liveWant.Store(want && s.m.inv != nil)
	if s.m.inv == nil {
		s.livePath.Store("")
		return
	}
	host := s.m.inv.s("server")
	if s.liveVC() {
		s.livePath.Store("/api/vcperf?server=" + url.QueryEscape(host))
	} else {
		s.livePath.Store("/api/hvperf?host=" + url.QueryEscape(host))
	}
	s.liveKeyA.Store(s.liveServerKey())
	s.liveQuick.Store(want && vmLiveFirst(s.liveView))
	if want && (s.liveView == nil || s.liveViewKey != s.liveServerKey()) && !s.liveAsked {
		// Read at once, as the page's setTimeout(hvsPoll, 0) does.
		s.liveAsked = true
		go s.liveLoop()
	}
}

// liveApply takes a reading (hvsPoll and hvuPoll's answer).
func (s *VmPlatforms) liveApply(key string, raw json.RawMessage, err error) {
	s.liveAsked = false
	if err != nil {
		host := ""
		if s.m.inv != nil {
			host = s.m.inv.s("server")
		}
		s.liveView = jv{"ok": false, "host": host, "status": "failed", "error": err.Error()}
	} else if v := jvParse(raw); v != nil {
		s.liveView = v
	}
	s.liveViewKey = key
	if key != s.liveServerKey() {
		return
	}
	for _, it := range s.liveItems {
		s.liveFill(it, s.liveView)
	}
	if s.util.shown {
		s.utilDraw()
	}
	s.liveQuick.Store(vmLiveFirst(s.liveView))
	s.relayout()
	if s.ctx != nil {
		s.ctx.Invalidate()
	}
}

// vmLiveFirst is hvuFirstReading.
func vmLiveFirst(v jv) bool {
	return v != nil && v.s("status") != "failed" && (v.s("startedAt") != "" || v.b("warming") || v.s("at") == "")
}

// liveCard is hvsLive: the live rows in a Capacity and usage card.
func (s *VmPlatforms) liveCard(card *vmCardW, o vmLiveO) bool {
	it := &vmLiveItem{o: o, rows: map[string]*vmUsageW{}}
	row := func(k, label string) {
		u := vmUsage(label, "Reading…", 0)
		it.rows[k] = u
		card.add(u)
	}
	row("cpu", "CPU in use")
	row("mem", "Memory in use")
	if o.kind != "vm" {
		row("given", "Memory given to VMs")
		row("storage", "Storage used")
		row("net", "Network")
	}
	it.facts = vmLine(" ")
	it.facts.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText) }
	it.facts.MinLines, it.facts.LineHeight = 2, 1.4
	card.add(it.facts)
	it.status = vmLine("Reading live figures…")
	it.status.LineHeight = 1.4
	it.status.ColorFn = func(x *ui.Ctx) ui.Color {
		if it.status.Tone == ui.ToneBad {
			return x.Theme.Themed(ui.Hex("#a12a1f"), ui.TwinText)
		}
		return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText)
	}
	card.add(it.status)
	card.link("Utilization", func() { s.inv.showTab("utilization") })
	s.liveItems = append(s.liveItems, it)
	if s.liveView != nil && s.liveViewKey == s.liveServerKey() {
		s.liveFill(it, s.liveView)
	}
	return true
}

// vmLivePct is hvuPct.
func vmLivePct(n float64) int { return int(math.Max(0, math.Min(100, math.Round(n)))) }

func vmLiveSet(u *vmUsageW, detail string, pct float64, label string) {
	if label != "" {
		u.Label = label
	}
	u.Detail, u.Pct = detail, vmLivePct(pct)
}

// liveSameHost is hvuSameHost (with hvuAlias: a host read by address is
// listed under its own computer name).
func (s *VmPlatforms) liveSameHost(a, b string) bool {
	a, b = s.liveAlias(a), s.liveAlias(b)
	return a == b || (!s.liveVC() && vmLiveShort(a) == vmLiveShort(b))
}

func (s *VmPlatforms) liveAlias(n string) string {
	n = strings.ToUpper(n)
	v := s.liveView
	if v != nil && !s.liveVC() && v.s("entryHost") != "" && v.s("host") != "" {
		e := strings.ToUpper(v.s("host"))
		if n == e || vmLiveShort(n) == vmLiveShort(e) {
			return strings.ToUpper(v.s("entryHost"))
		}
	}
	return n
}

// vmLiveShort is hvuShort.
func vmLiveShort(n string) string {
	isAddr := n != ""
	for _, r := range n {
		if !(r >= '0' && r <= '9' || r == '.') {
			isAddr = false
			break
		}
	}
	if isAddr || strings.Contains(n, ":") {
		return strings.ToUpper(n)
	}
	return strings.ToUpper(strings.SplitN(n, ".", 2)[0])
}

// vmLiveTotals is hvuSum.
type vmLiveTotals struct {
	cpuPercent, memoryUsed, memoryTotal, netBps, netRx, netTx, netLink, diskRead, diskWrite float64
	hostsUp, hosts, processors, vcpusRunning                                                int
	cpuUsedMhz, cpuTotalMhz                                                                 float64
}

func vmLiveSum(hosts, vms []jv) vmLiveTotals {
	t := vmLiveTotals{hosts: len(hosts)}
	w, c := 0.0, 0.0
	for _, h := range hosts {
		st := h.s("state")
		if h.s("error") != "" || !(st == "up" || st == "maintenance" || st == "paused" || st == "joining") {
			continue
		}
		t.hostsUp++
		p := math.Max(1, h.n("logicalProcessors"))
		t.processors += h.i("logicalProcessors")
		c += h.n("cpuPercent") * p
		w += p
		if h.n("memoryTotal") > 0 {
			t.memoryTotal += h.n("memoryTotal")
			t.memoryUsed += math.Max(0, h.n("memoryTotal")-h.n("memoryFree"))
		}
		t.netRx += h.n("netRxBps")
		t.netTx += h.n("netTxBps")
		t.netLink += h.n("netLinkBps")
		t.diskRead += h.n("diskReadBps")
		t.diskWrite += h.n("diskWriteBps")
		t.cpuUsedMhz += h.n("cpuUsedMhz")
		t.cpuTotalMhz += h.n("cpuTotalMhz")
	}
	if w > 0 {
		t.cpuPercent = c / w
	}
	t.netBps = t.netRx + t.netTx
	for _, x := range vms {
		if x.s("state") == "running" {
			t.vcpusRunning += x.i("vcpus")
		}
	}
	return t
}

func vmLiveTotalsOf(v jv) vmLiveTotals {
	t := v.o("totals")
	return vmLiveTotals{cpuPercent: t.n("cpuPercent"), memoryUsed: t.n("memoryUsed"), memoryTotal: t.n("memoryTotal"), netBps: t.n("netBps"), netRx: t.n("netRxBps"), netTx: t.n("netTxBps"),
		netLink: t.n("netLinkBps"), diskRead: t.n("diskReadBps"), diskWrite: t.n("diskWriteBps"), hostsUp: t.i("hostsUp"), hosts: t.i("hosts"), processors: t.i("processors"),
		vcpusRunning: t.i("vcpusRunning"), cpuUsedMhz: t.n("cpuUsedMhz"), cpuTotalMhz: t.n("cpuTotalMhz")}
}

// vmLiveBits is hvuBits: bytes per second as bits per second.
func vmLiveBits(bps float64) string {
	n, u, i := bps*8, []string{"bps", "Kbps", "Mbps", "Gbps", "Tbps"}, 0
	for n >= 1000 && i < len(u)-1 {
		n /= 1000
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d %s", int(math.Round(n)), u[i])
	case n >= 100:
		return fmt.Sprintf("%.0f %s", n, u[i])
	}
	return fmt.Sprintf("%.1f %s", n, u[i])
}

// vmLiveRate is hvuRate.
func vmLiveRate(bps float64) string { return formatBytesShort(math.Round(bps)) + "/s" }

// vmLiveUptime is hvuUptime.
func vmLiveUptime(sec float64) string {
	s := int(sec)
	if s <= 0 {
		return ""
	}
	d, h, m := s/86400, s%86400/3600, s%3600/60
	switch {
	case d > 0:
		return fmt.Sprintf("%d d %d h", d, h)
	case h > 0:
		return fmt.Sprintf("%d h %d min", h, m)
	}
	return fmt.Sprintf("%d min", m)
}

// vmLiveGHz is hvuGHz.
func vmLiveGHz(mhz float64) string { return fmt.Sprintf("%.1f GHz", mhz/1000) }

// liveClock is hvuClock: local time with seconds (rule 148).
func (s *VmPlatforms) liveClock(ts string) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil || t.Year() < 2000 {
		return ""
	}
	t = t.In(s.Now().Location())
	return clockOf(t, true)
}

// vmPowerWord and vmHeartbeatWord are the page's words for a live state.
func vmPowerWord(state string) string {
	if w, ok := map[string]string{"running": "Running", "off": "Off", "saved": "Saved", "paused": "Paused", "starting": "Starting", "saving": "Saving", "stopping": "Stopping", "pausing": "Pausing", "resuming": "Resuming"}[state]; ok {
		return w
	}
	return "Other"
}

func vmHeartbeatWord(h string) string {
	if w, ok := map[string]string{"ok": "OK", "noContact": "No contact", "lostCommunication": "Lost contact", "error": "Error", "disabled": "Turned off", "degraded": "Degraded"}[h]; ok {
		return w
	}
	return h
}

// vmLiveStep is hvuStepText.
func vmLiveStep(v jv) string {
	p := v.o("progress")
	h := v.s("host")
	if h == "" {
		h = "the host"
	}
	if p == nil {
		if v.b("partial") {
			return "Reading the rest"
		}
		return "Starting"
	}
	switch p.s("step") {
	case "connect":
		return "Connecting to " + h
	case "cluster":
		return "Finding the cluster's nodes"
	case "nodes":
		if p.n("total") > 0 {
			return "Reading hosts: " + formatCount(p.i("done")) + " of " + formatCount(p.i("total")) + " done"
		}
		return "Reading hosts"
	case "signin":
		return "Signing in to " + h
	case "counters":
		return "Reading the list of vSphere counters (once per server)"
	case "inventory":
		return "Reading hosts, VMs and datastores"
	case "rates":
		return "Reading network, disk and CPU ready figures"
	}
	return "Reading"
}

// vmLiveStepPct is hvuStepPercent.
func vmLiveStepPct(v jv) int {
	p := v.o("progress")
	if p == nil {
		if v.b("partial") {
			return 85
		}
		return 3
	}
	switch p.s("step") {
	case "connect":
		return 8
	case "cluster":
		return 20
	case "nodes":
		if p.n("total") > 0 {
			return 20 + int(math.Round(75*math.Min(p.n("done"), p.n("total"))/p.n("total")))
		}
		return 25
	case "signin":
		return 10
	case "counters":
		return 30
	case "inventory":
		return 50
	case "rates":
		return 80
	}
	return 5
}

// liveFill is hvsFill.
func (s *VmPlatforms) liveFill(it *vmLiveItem, v jv) {
	o, r := it.o, it.rows
	if v == nil || v.s("at") == "" {
		failed := v != nil && v.s("status") == "failed"
		for _, u := range r {
			if failed {
				vmLiveSet(u, "Not read", 0, "")
			} else {
				vmLiveSet(u, "Reading…", 0, "")
			}
		}
		it.status.Tone = ui.ToneMuted
		if failed {
			e := v.s("error")
			if e == "" {
				e = "no answer"
			}
			it.status.Text = "Could not read live figures: " + e + ". Open Utilization to read as another account."
			it.status.Tone = ui.ToneBad
		} else {
			step := "starting"
			if v != nil {
				step = vmLiveStep(v)
			}
			it.status.Text = "Reading live figures: " + strings.ToLower(step[:1]) + step[1:] + "…"
		}
		return
	}
	it.status.Tone = ui.ToneMuted
	c := s.liveClock(v.s("at"))
	it.status.Text = "Live"
	if c != "" {
		it.status.Text += ", updated " + c
	}
	it.status.Text += ". Read only."
	if o.kind == "vm" {
		var vm jv
		id := strings.ToUpper(o.id)
		for _, x := range v.a("vms") {
			if vm == nil && id != "" && strings.ToUpper(x.s("id")) == id {
				vm = x
			}
		}
		for _, x := range v.a("vms") {
			if vm == nil && x.s("name") == o.name {
				vm = x
			}
		}
		if vm == nil {
			vmLiveSet(r["cpu"], "Not in the live read", 0, "")
			vmLiveSet(r["mem"], "Not in the live read", 0, "")
			it.facts.Text = " "
			return
		}
		if vm.s("state") != "running" {
			vmLiveSet(r["cpu"], vmPowerWord(vm.s("state")), 0, "")
			vmLiveSet(r["mem"], formatBytesShort(o.memoryMb*1048576)+" assigned", 0, "")
			it.facts.Text = vmPowerWord(vm.s("state")) + "."
			return
		}
		vc := vm.i("vcpus")
		if vc == 0 {
			vc = o.vcpus
		}
		vmLiveSet(r["cpu"], fmt.Sprintf("%d%% of %s", vmLivePct(vm.n("cpuPercent")), vmPlural(vc, "vCPU")), vm.n("cpuPercent"), "")
		assigned, avail := vm.n("memoryMB")*1048576, vm.n("memoryAvailablePercent")
		switch {
		case vm.n("activeMB") > 0 && assigned > 0:
			vmLiveSet(r["mem"], formatBytesShort(vm.n("activeMB")*1048576)+" active of "+formatBytesShort(assigned), float64(vmPercent(vm.n("activeMB")*1048576, assigned)), "")
		case avail > 0:
			vmLiveSet(r["mem"], fmt.Sprintf("%d%% of %s assigned", 100-vmLivePct(avail), formatBytesShort(assigned)), 100-avail, "")
		default:
			vmLiveSet(r["mem"], formatBytesShort(assigned)+" assigned", float64(vmPercent(assigned, o.memoryMb*1048576)), "")
		}
		var bits []string
		if vm.n("uptimeSeconds") > 0 {
			bits = append(bits, "Up for "+vmLiveUptime(vm.n("uptimeSeconds")))
		}
		if vm.s("heartbeat") != "" {
			bits = append(bits, "heartbeat "+strings.ToLower(vmHeartbeatWord(vm.s("heartbeat"))))
		}
		it.facts.Text = vmJoin(bits, ", ") + "."
		return
	}
	inSet := func(n string) bool {
		switch o.kind {
		case "host":
			return s.liveSameHost(n, o.name)
		case "set":
			for _, x := range o.hosts {
				if s.liveSameHost(n, x) {
					return true
				}
			}
			return false
		}
		return true
	}
	var hosts, vms []jv
	for _, h := range v.a("hosts") {
		if inSet(h.s("name")) {
			hosts = append(hosts, h)
		}
	}
	for _, x := range v.a("vms") {
		for _, h := range hosts {
			if s.liveSameHost(h.s("name"), x.s("host")) {
				vms = append(vms, x)
				break
			}
		}
	}
	if len(hosts) == 0 {
		for _, u := range r {
			vmLiveSet(u, "Not in the live read", 0, "")
		}
		it.facts.Text = " "
		return
	}
	t := vmLiveSum(hosts, vms)
	memU, memT := t.memoryUsed, t.memoryTotal
	if memT == 0 {
		memT = o.memoryBytes
	}
	vmLiveSet(r["cpu"], fmt.Sprintf("%d%% of %s threads", vmLivePct(t.cpuPercent), formatCount(t.processors)), t.cpuPercent, "")
	vmLiveSet(r["mem"], fmt.Sprintf("%d%% of %s", vmPercent(memU, memT), formatBytesShort(memT)), float64(vmPercent(memU, memT)), "")
	if o.kind == "host" && o.hasGiven {
		vmLiveSet(r["given"], formatBytesShort(o.memGiven)+" of "+formatBytesShort(memT), float64(vmPercent(o.memGiven, memT)), "")
	} else {
		run := 0.0
		for _, x := range vms {
			if x.s("state") == "running" {
				run += x.n("memoryMB") * 1048576
			}
		}
		vmLiveSet(r["given"], formatBytesShort(run)+" of "+formatBytesShort(memT), float64(vmPercent(run, memT)), "Memory of running VMs")
	}
	var vols []jv
	for _, x := range v.a("volumes") {
		if o.kind == "all" || x.b("csv") || (x.s("host") != "" && inSet(x.s("host"))) {
			vols = append(vols, x)
			continue
		}
		for _, n := range x.sa("hostNames") {
			if inSet(n) {
				vols = append(vols, x)
				break
			}
		}
	}
	cp, free, csvs := 0.0, 0.0, 0
	for _, x := range vols {
		cp += x.n("capacity")
		free += x.n("free")
		if x.b("csv") {
			csvs++
		}
	}
	st := "Not read yet"
	if s.liveVC() {
		st = "No datastores read yet"
	}
	if cp > 0 {
		st = formatBytesShort(cp-free) + " of " + formatBytesShort(cp)
		if csvs > 0 {
			st += ", CSV"
		}
		word := "volume"
		if s.liveVC() {
			word = "datastore"
		}
		r["storage"].Tooltip = formatBytesShort(free) + " free on " + vmPlural(len(vols), word)
		if csvs > 0 {
			r["storage"].Tooltip += ", " + vmPlural(csvs, "Cluster Shared Volume")
		}
	} else {
		r["storage"].Tooltip = ""
	}
	vmLiveSet(r["storage"], st, float64(vmPercent(cp-free, cp)), "")
	net, link := t.netBps, t.netLink
	nt, np := vmLiveBits(net), 0.0
	if link > 0 {
		nt += " of " + vmLiveBits(link/8)
		np = float64(vmPercent(net*8, link))
	}
	vmLiveSet(r["net"], nt, np, "")
	r["net"].Tooltip = "Received " + vmLiveBits(t.netRx) + ", sent " + vmLiveBits(t.netTx)
	threads := t.processors
	if threads == 0 {
		threads = int(o.threads)
	}
	f := ""
	if !(o.kind == "host" || len(hosts) == 1) {
		f = formatCount(t.hostsUp) + " of " + vmPlural(t.hosts, "host") + " up. "
	}
	f += formatCount(t.vcpusRunning) + " vCPU running"
	if threads > 0 {
		f += fmt.Sprintf(" on %s threads (%s per thread)", formatCount(threads), vmLiveRatio(float64(t.vcpusRunning), float64(threads)))
	}
	it.facts.Text = f + "."
}

// vmLiveRatio is Math.round(a*10/b)/10 as JavaScript prints it.
func vmLiveRatio(a, b float64) string {
	v := math.Round(a*10/b) / 10
	if v == math.Trunc(v) {
		return fmt.Sprintf("%d", int(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// ---- The Utilization tab (renderHvUtilization, hvuDraw).

// utilization sets the tab's scope from the object shown and returns its
// box; the box is filled again on every reading.
func (s *VmPlatforms) utilization(ref vmRef, data any) []ui.Widget {
	u := &s.util
	if u.box == nil {
		u.box = ui.VBox(0)
		u.box.Align = ui.AlignStretch
		if u.sort == "" {
			u.sort, u.dir = "cpu", -1
		}
	}
	sc := vmUtilScope{kind: "all"}
	switch ref.kind {
	case "vm":
		vm := data.(jv)
		sc = vmUtilScope{kind: "vm", name: vm.s("name"), id: strings.ToUpper(vm.s("id"))}
	case "host":
		sc = vmUtilScope{kind: "host", name: data.(*vmHostN).h.s("name")}
	}
	if s.liveVC() && (ref.kind == "cluster" || ref.kind == "datacenter" || ref.kind == "datastore") {
		scope := s.m.scope(ref, data)
		var names []string
		for _, h := range scope.hosts {
			names = append(names, h.h.s("name"))
		}
		switch ref.kind {
		case "datastore":
			d := data.(*vmDsN)
			ids := map[string]bool{}
			for _, x := range scope.vms {
				ids[strings.ToUpper(x.s("id"))] = true
			}
			sc = vmUtilScope{kind: "datastore", name: d.ds.s("name"), dc: d.ds.s("datacenter"), hosts: names, vmIDs: ids}
		case "cluster":
			c := data.(*vmClN)
			sc = vmUtilScope{kind: "set", name: c.name, hosts: names, label: c.name}
			if c.cluster != nil {
				sc.label = "Cluster " + c.name
				sc.key = "cluster:" + strings.ToUpper(c.cluster.s("datacenter")+"/"+c.name) + ":"
			}
		default:
			dc, _ := data.(string)
			if !s.m.skipDC() && len(s.m.datacenters()) > 1 {
				sc = vmUtilScope{kind: "set", name: dc, hosts: names, label: "Datacenter " + dc, key: "dc:" + strings.ToUpper(dc) + ":"}
			}
		}
	}
	u.scope, u.allVMs, u.shown = sc, false, true
	s.utilDraw()
	return []ui.Widget{u.box}
}

func (s *VmPlatforms) utilView() jv {
	if s.liveView != nil && s.liveViewKey == s.liveServerKey() {
		return s.liveView
	}
	return nil
}

// utilStatusText is hvuStatusText.
func (s *VmPlatforms) utilStatusText(v jv) string {
	if v == nil {
		return "Starting to read utilization…"
	}
	if v.s("status") == "failed" {
		e := v.s("error")
		if e == "" {
			e = "no answer"
		}
		return "Could not read utilization: " + e + ". Trying again in 30 seconds."
	}
	var bits []string
	if v.s("status") == "starting" || v.s("at") == "" {
		h := v.s("host")
		if h == "" {
			h = "the host"
		}
		bits = append(bits, "First reading of "+h)
	} else {
		switch {
		case v.b("partial"):
			bits = append(bits, "First reading in progress")
		case v.b("warming"):
			bits = append(bits, "Live, first reading in progress")
		default:
			bits = append(bits, "Live")
		}
		iv := v.i("interval")
		if iv == 0 {
			iv = 10
		}
		bits = append(bits, fmt.Sprintf("every %d s", iv))
		if c := s.liveClock(v.s("at")); c != "" {
			bits = append(bits, "updated "+c)
		}
	}
	acct := v.s("account")
	if s.liveVC() {
		if acct == "" {
			acct = "the Discovery sign-in"
		}
		bits = append(bits, "read as "+acct+" through vSphere")
	} else {
		if acct == "" {
			acct = "your current sign-in"
		}
		bits = append(bits, "read as "+acct)
	}
	bits = append(bits, "read only")
	return strings.Join(bits, " · ")
}

// utilHosts, utilVMs and utilVolumes are hvuScopeHosts, hvuScopeVMs and
// hvuScopeVolumes.
func (s *VmPlatforms) utilHosts(v jv) []jv {
	sc := s.util.scope
	var out []jv
	for _, h := range v.a("hosts") {
		switch sc.kind {
		case "host":
			if s.liveSameHost(h.s("name"), sc.name) {
				out = append(out, h)
			}
		case "set", "datastore":
			for _, n := range sc.hosts {
				if s.liveSameHost(h.s("name"), n) {
					out = append(out, h)
					break
				}
			}
		default:
			out = append(out, h)
		}
	}
	return out
}

func (s *VmPlatforms) utilVMs(v jv, hosts []jv) []jv {
	var out []jv
	for _, x := range v.a("vms") {
		if s.util.scope.kind == "datastore" {
			if s.util.scope.vmIDs[strings.ToUpper(x.s("id"))] {
				out = append(out, x)
			}
			continue
		}
		for _, h := range hosts {
			if s.liveSameHost(h.s("name"), x.s("host")) {
				out = append(out, x)
				break
			}
		}
	}
	return out
}

func (s *VmPlatforms) utilVolumes(v jv, hosts []jv) []jv {
	sc := s.util.scope
	var out []jv
	for _, x := range v.a("volumes") {
		switch {
		case sc.kind == "datastore":
			if x.s("path") == sc.name && (sc.dc == "" || x.s("datacenter") == "" || x.s("datacenter") == sc.dc) {
				out = append(out, x)
			}
		case sc.kind == "all":
			out = append(out, x)
		case s.liveVC():
			hit := false
			for _, n := range x.sa("hostNames") {
				for _, h := range hosts {
					if s.liveSameHost(h.s("name"), n) {
						hit = true
					}
				}
			}
			if hit {
				out = append(out, x)
			}
		default:
			if x.b("csv") || s.liveSameHost(x.s("host"), sc.name) {
				out = append(out, x)
			}
		}
	}
	return out
}

// vmLiveSeries reads one history series; -1 is a missing reading.
func vmLiveSeries(hist jv, key string) []float64 {
	raw, ok := hist[key].([]any)
	if !ok {
		return nil
	}
	out := make([]float64, 0, len(raw))
	for _, p := range raw {
		f, ok := p.(float64)
		if !ok {
			f = -1
		}
		out = append(out, f)
	}
	return out
}

// utilGo is hvuGo: sorts a table when asked and scrolls to it.
func (s *VmPlatforms) utilGo(id, sortKey string) func() {
	return func() {
		if sortKey != "" {
			s.util.sort, s.util.dir = sortKey, -1
			s.utilDraw()
			s.relayout()
		}
		if w := s.util.sections[id]; w != nil && s.inv != nil && s.inv.scroll != nil {
			s.scroll.Offset = math.Max(0, w.Base().Bounds.Y-s.body.Bounds.Y)
			s.relayout()
			if s.ctx != nil {
				s.ctx.Invalidate()
			}
		}
	}
}

// utilDraw is hvuDraw: fills the tab's box from the last reading.
func (s *VmPlatforms) utilDraw() {
	u := &s.util
	if u.box == nil {
		return
	}
	u.sections = map[string]ui.Widget{}
	v := s.utilView()
	var kids []ui.Widget
	// The status line (.hvu-status): the first reading's bar and step,
	// then the words.
	st := s.utilStatusText(v)
	stl := vmText(st, 12, ui.WeightNormal, ui.ToneMuted)
	stl.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#516178"), ui.TwinText) }
	failed := v != nil && v.s("status") == "failed"
	if failed {
		stl.Wrap, stl.Shrink = true, true
		stl.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#a12a1f"), ui.TwinText) }
	} else {
		stl.Shrink = true
	}
	stl.Tooltip = st
	line := ui.HBox(8)
	line.Align = ui.AlignCenter
	if v != nil && !failed && (v.s("startedAt") != "" || v.s("at") == "") {
		bar := vmUsage("", "", vmLiveStepPct(v))
		bar.BarOnly, bar.FixedW = true, 120
		step := vmText(vmLiveStep(v)+"…", 12, ui.WeightNormal, ui.ToneMuted)
		line.Children = append(line.Children, bar, step)
	}
	line.Children = append(line.Children, grow(stl))
	line.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Bottom: 8 * x.Sp()}} }
	kids = append(kids, line)
	if v == nil || v.s("at") == "" {
		var tiles []ui.Widget
		for _, l := range []string{"CPU", "Memory", "Storage", "Network", "Virtual machines"} {
			t := &vmHvuTile{label: l, value: "—", sub: "Reading…", wait: true}
			tiles = append(tiles, t)
		}
		kids = append(kids, vmHvuTiles(tiles))
		kids = append(kids, s.utilAccount()...)
		u.box.Children = kids
		return
	}
	hist := v.o("history")
	if u.scope.kind == "vm" {
		kids = append(kids, s.utilVM(v, hist)...)
		kids = append(kids, s.utilAccount()...)
		u.box.Children = kids
		return
	}
	hosts := s.utilHosts(v)
	vms := s.utilVMs(v, hosts)
	vols := s.utilVolumes(v, hosts)
	one := u.scope.kind == "host"
	vc := s.liveVC()
	if one && len(hosts) == 0 {
		n := u.scope.name
		if n == "" {
			n = "This host"
		}
		kids = append(kids, vmFactsLine(n+" is not in the utilization read of "+v.s("host")+"."))
		u.box.Children = kids
		return
	}
	if u.scope.kind == "datastore" {
		kids = append(kids, s.utilDatastore(v, hist, hosts, vms, vols)...)
		u.box.Children = kids
		return
	}
	set := u.scope.kind == "set"
	var t vmLiveTotals
	if set {
		t = vmLiveSum(hosts, vms)
	} else {
		t = vmLiveTotalsOf(v)
	}
	if vc && !set && !one {
		h := v.o("totals").i("hosts")
		t = vmLiveSum(hosts, vms)
		if h > 0 {
			t.hosts = h
		} else {
			t.hosts = len(hosts)
		}
	}
	var h0 jv
	if one {
		h0 = hosts[0]
	}
	cpu, memT, memU, net, link := t.cpuPercent, t.memoryTotal, t.memoryUsed, t.netBps, t.netLink
	mhzU, mhzT := t.cpuUsedMhz, t.cpuTotalMhz
	procs := t.processors
	key := "total:"
	if one {
		cpu, memT = h0.n("cpuPercent"), h0.n("memoryTotal")
		memU = memT - h0.n("memoryFree")
		net, link = h0.n("netRxBps")+h0.n("netTxBps"), h0.n("netLinkBps")
		mhzU, mhzT = h0.n("cpuUsedMhz"), h0.n("cpuTotalMhz")
		procs = h0.i("logicalProcessors")
		key = "host:" + strings.ToUpper(h0.s("name")) + ":"
	} else if set {
		key = u.scope.key
	}
	run := 0
	for _, x := range vms {
		if x.s("state") == "running" {
			run++
		}
	}
	scap, sfree, csvs := 0.0, 0.0, 0
	for _, x := range vols {
		scap += x.n("capacity")
		sfree += x.n("free")
		if x.b("csv") {
			csvs++
		}
	}
	series := func(k string) []float64 {
		if key == "" {
			return nil
		}
		return vmLiveSeries(hist, key+k)
	}
	var tiles []ui.Widget
	cpuSub := formatCount(procs) + " logical processors"
	if vc && mhzT > 0 {
		cpuSub = vmLiveGHz(mhzU) + " of " + vmLiveGHz(mhzT)
	}
	tiles = append(tiles, &vmHvuTile{label: "CPU", value: fmt.Sprintf("%d%%", vmLivePct(cpu)), sub: cpuSub, series: series("cpu"), max: 100, title: "Show the VMs using the most CPU", go_: s.utilGo("vms", "cpu")})
	tiles = append(tiles, &vmHvuTile{label: "Memory", value: fmt.Sprintf("%d%%", vmPercent(memU, memT)), sub: formatBytesShort(memU) + " of " + formatBytesShort(memT), series: series("mem"), max: 100, title: "Show the VMs using the most memory", go_: s.utilGo("vms", "mem")})
	stLabel, stTitle := "Storage", "Show the volumes"
	if vc {
		stLabel, stTitle = "Datastores", "Show the datastores"
	} else if csvs > 0 {
		stLabel = "Cluster Shared Volumes"
	}
	stt := &vmHvuTile{label: stLabel, value: "—", sub: "Not read yet", title: stTitle}
	if scap > 0 {
		stt.value = fmt.Sprintf("%d%% used", vmPercent(scap-sfree, scap))
		stt.sub = formatBytesShort(sfree) + " free of " + formatBytesShort(scap)
	}
	if len(vols) > 0 {
		stt.go_ = s.utilGo("volumes", "")
	}
	tiles = append(tiles, stt)
	nsub := "Received and sent"
	if link > 0 {
		nsub = "of " + vmLiveBits(link/8) + " links"
	}
	ntitle := "Show the hosts by network use"
	if one {
		ntitle = "Show this host"
	}
	tiles = append(tiles, &vmHvuTile{label: "Network", value: vmLiveBits(net), sub: nsub, series: series("net"), title: ntitle, go_: s.utilGo("hosts", "net")})
	if vc {
		d := t.diskRead + t.diskWrite
		if one {
			d = h0.n("diskReadBps") + h0.n("diskWriteBps")
		}
		tiles = append(tiles, &vmHvuTile{label: "Disk", value: vmLiveRate(d), sub: "Read and written", series: series("disk"), title: "Show the VMs by disk use", go_: s.utilGo("vms", "disk")})
	}
	tiles = append(tiles, &vmHvuTile{label: "Virtual machines", value: formatCount(run) + " running", sub: formatCount(len(vms)) + " in all", title: "Show the virtual machines", go_: s.utilGo("vms", "cpu")})
	if !one {
		lab := "Hosts"
		if set {
			lab = u.scope.label
		} else if v.s("cluster") != "" {
			lab = "Cluster " + v.s("cluster")
		}
		tiles = append(tiles, &vmHvuTile{label: lab, value: formatCount(t.hostsUp) + " of " + formatCount(t.hosts) + " up", sub: formatCount(t.vcpusRunning) + " vCPUs running", title: "Show the hosts", go_: s.utilGo("hosts", "")})
	}
	kids = append(kids, vmHvuTiles(tiles))
	kids = append(kids, s.utilWarnings(v, hosts)...)
	kids = append(kids, s.utilHostsTable(hosts, hist))
	if w := s.utilVolumesTable(vols, hist); w != nil {
		kids = append(kids, w)
	}
	kids = append(kids, s.utilVMsTable(vms, hist, !one && len(hosts) > 1))
	kids = append(kids, s.utilAccount()...)
	u.box.Children = kids
}

func (s *VmPlatforms) utilWarnings(v jv, hosts []jv) []ui.Widget {
	var out []ui.Widget
	warn := func(t string) {
		l := vmFactsLine(t)
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#8a5612"), ui.TwinText) }
		out = append(out, l)
	}
	for _, w := range v.sa("warnings") {
		warn(w)
	}
	for _, h := range hosts {
		switch {
		case h.s("error") != "":
			warn(h.s("name") + ": " + h.s("error"))
		case h.b("hyperVMissing"):
			warn(h.s("name") + ": Hyper-V is not installed, so it runs no VMs.")
		case h.s("vmError") != "":
			warn(h.s("name") + ": the VMs could not be read: " + h.s("vmError"))
		}
	}
	return out
}

// utilSection is hvuSection: a titled block the tiles can scroll to.
func (s *VmPlatforms) utilSection(id, title, sub string, body ...ui.Widget) ui.Widget {
	w := vmSection(title, sub, body...)
	s.util.sections[id] = w
	return w
}

// utilTable is hvuTable: a vCenter or ESXi reading's cells never wrap
// (.hvu-vc td), so a wide table scrolls sideways.
func (s *VmPlatforms) utilTable(heads []string, rows [][]any) *vmTableW {
	t := vmTable(heads, rows)
	t.NoWrap, t.Cols.Class = s.liveVC(), "hvu-table"
	if t.NoWrap {
		t.Cols.Class = "hvu-table.hvu-vc"
	}
	return t
}

// vmHvuTwo is hvuTwo: two lines in one cell.
func vmHvuTwo(a, b string) ui.Widget { return ui.VBox(0, vmLine(a), vmLine(b)) }

// vmHvuMeter is hvuMeter: a 70 px bar, the text and a sparkline.
func vmHvuMeter(pct float64, text string, series []float64, max float64) ui.Widget {
	bar := vmUsage("", "", vmLivePct(pct))
	bar.BarOnly, bar.FixedW = true, 70
	row := ui.HBox(8, bar, vmLine(text))
	row.Align = ui.AlignCenter
	if series != nil {
		sp := &vmSpark{series: series, max: max}
		sp.FixedW, sp.FixedH = 72, 20
		row.Children = append(row.Children, sp)
	}
	return row
}

func (s *VmPlatforms) hostCell(name string) ui.Widget {
	rel := s.m.relations()
	for _, h := range rel.hosts {
		if strings.EqualFold(h.h.s("name"), name) {
			key := h.key
			return vmLinkInk(ui.NewLinkButton(name, func() { s.inv.openRef(vmRef{kind: "host", key: key}, "", true); s.relayout() }))
		}
	}
	for _, h := range rel.hosts {
		if s.liveSameHost(h.h.s("name"), name) {
			key := h.key
			return vmLinkInk(ui.NewLinkButton(h.h.s("name"), func() { s.inv.openRef(vmRef{kind: "host", key: key}, "", true); s.relayout() }))
		}
	}
	return vmLine(name)
}

func (s *VmPlatforms) vmCell(v jv) ui.Widget {
	id := strings.ToUpper(v.s("id"))
	var hit, byName jv
	for _, x := range s.m.vms() {
		if hit == nil && id != "" && strings.ToUpper(x.s("id")) == id {
			hit = x
		}
		if byName == nil && x.s("name") == v.s("name") {
			byName = x
		}
	}
	if hit == nil {
		hit = byName
	}
	if hit == nil {
		n := v.s("name")
		if n == "" {
			n = v.s("id")
		}
		return vmLine(n)
	}
	vid := hit.s("id")
	return vmLinkInk(ui.NewLinkButton(hit.s("name"), func() { s.inv.openRef(vmRef{kind: "vm", id: vid}, "", true); s.relayout() }))
}

// utilHostsTable is hvuHostsTable.
func (s *VmPlatforms) utilHostsTable(hosts []jv, hist jv) ui.Widget {
	u := &s.util
	list := append([]jv(nil), hosts...)
	if u.sort == "net" {
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].n("netRxBps")+list[i].n("netTxBps") > list[j].n("netRxBps")+list[j].n("netTxBps")
		})
	}
	vc := s.liveVC()
	showCluster := false
	if vc && u.scope.kind != "set" && u.scope.kind != "host" {
		for _, h := range hosts {
			if h.s("cluster") != "" {
				showCluster = true
			}
		}
	}
	heads := []string{"Host", "State", "CPU", "Memory", "Network", "Disk", "VMs"}
	if showCluster {
		heads = []string{"Host", "Cluster", "State", "CPU", "Memory", "Network", "Disk", "VMs"}
	}
	var rows [][]any
	for _, h := range list {
		var r []any
		r = append(r, s.hostCell(h.s("name")))
		if showCluster {
			if h.s("cluster") != "" {
				r = append(r, h.s("cluster"))
			} else {
				r = append(r, "Standalone")
			}
		}
		state := h.s("state")
		switch {
		case h.s("error") != "":
			state = "Not answering"
			if vc {
				state = strings.TrimSuffix(h.s("error"), ".")
			}
		case state == "up":
			state = "Up"
		case state == "maintenance":
			state = "Maintenance mode"
		}
		r = append(r, state)
		if h.s("error") != "" {
			rows = append(rows, append(r, "", "", "", "", ""))
			continue
		}
		k := "host:" + strings.ToUpper(h.s("name")) + ":"
		ct := fmt.Sprintf("%d%%", vmLivePct(h.n("cpuPercent")))
		if vc && h.n("cpuTotalMhz") > 0 {
			ct += " · " + vmLiveGHz(h.n("cpuUsedMhz"))
		}
		memU := h.n("memoryTotal") - h.n("memoryFree")
		r = append(r, vmHvuMeter(h.n("cpuPercent"), ct, vmLiveSeries(hist, k+"cpu"), 100))
		r = append(r, vmHvuMeter(float64(vmPercent(memU, h.n("memoryTotal"))), formatBytesShort(memU)+" of "+formatBytesShort(h.n("memoryTotal")), nil, 0))
		noRates := vc && !h.b("ratesRead") && s.liveView != nil && s.liveView.b("partial")
		if noRates {
			r = append(r, "Reading…", "Reading…")
		} else {
			r = append(r, vmHvuTwo("↓ "+vmLiveBits(h.n("netRxBps"))+" in", "↑ "+vmLiveBits(h.n("netTxBps"))+" out"),
				vmHvuTwo(vmLiveRate(h.n("diskReadBps"))+" read", vmLiveRate(h.n("diskWriteBps"))+" written"))
		}
		r = append(r, vmHvuTwo(formatCount(h.i("vmsRunning"))+" running", formatCount(h.i("vmsTotal"))+" in all"))
		rows = append(rows, r)
	}
	return s.utilSection("hosts", "Hosts", formatCount(len(hosts)), s.utilTable(heads, rows))
}

// utilVolumesTable is hvuVolumesTable.
func (s *VmPlatforms) utilVolumesTable(vols []jv, hist jv) ui.Widget {
	if len(vols) == 0 {
		return nil
	}
	if s.liveVC() {
		list := append([]jv(nil), vols...)
		used := func(x jv) int { return vmPercent(x.n("capacity")-x.n("free"), x.n("capacity")) }
		sort.SliceStable(list, func(i, j int) bool { return used(list[i]) > used(list[j]) })
		var rows [][]any
		for _, x := range list {
			fs := x.s("fileSystem")
			if x.b("inaccessible") {
				fs += ", not accessible"
			}
			prov := ""
			if x.n("provisioned") > 0 {
				prov = formatBytesShort(x.n("provisioned"))
				if x.n("provisioned") > x.n("capacity") {
					prov += " (over)"
				}
			}
			k := "ds:" + strings.ToUpper(x.s("datacenter")+"/"+x.s("path")) + ":used"
			rows = append(rows, []any{s.dsCell(x), fs, formatCount(len(x.sa("hostNames"))),
				vmHvuMeter(float64(used(x)), fmt.Sprintf("%d%%", used(x)), vmLiveSeries(hist, k), 100),
				formatBytesShort(x.n("free")), formatBytesShort(x.n("capacity")), prov})
		}
		return s.utilSection("volumes", "Datastores", formatCount(len(vols)), s.utilTable([]string{"Datastore", "Type", "Hosts", "Used", "Free", "Capacity", "Provisioned"}, rows))
	}
	title := "Volumes"
	for _, x := range vols {
		if x.b("csv") {
			title = "Cluster Shared Volumes and volumes"
		}
	}
	var rows [][]any
	for _, x := range vols {
		name := x.s("path")
		if x.s("label") != "" && x.s("label") != x.s("path") {
			name += " (" + x.s("label") + ")"
		}
		kind := "Cluster Shared Volume"
		if !x.b("csv") {
			kind = x.s("fileSystem")
			if kind == "" {
				kind = "Volume"
			}
			if x.s("host") != "" {
				kind += " on " + x.s("host")
			}
		}
		used := vmPercent(x.n("capacity")-x.n("free"), x.n("capacity"))
		rows = append(rows, []any{name, kind, vmHvuMeter(float64(used), fmt.Sprintf("%d%%", used), nil, 0), formatBytesShort(x.n("free")), formatBytesShort(x.n("capacity"))})
	}
	return s.utilSection("volumes", title, formatCount(len(vols)), s.utilTable([]string{"Volume", "Kind", "Used", "Free", "Capacity"}, rows))
}

func (s *VmPlatforms) dsCell(x jv) ui.Widget {
	for _, d := range s.m.relations().datastores {
		if d.ds.s("name") == x.s("path") && (x.s("datacenter") == "" || d.ds.s("datacenter") == x.s("datacenter")) {
			key := d.key
			return vmLinkInk(ui.NewLinkButton(x.s("path"), func() { s.inv.openRef(vmRef{kind: "datastore", key: key}, "", true); s.relayout() }))
		}
	}
	return vmLine(x.s("path"))
}

// vmLiveReady is hvuReadyText.
func vmLiveReady(p float64) string {
	if p < 10 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%d%%", int(math.Round(p)))
}

// utilVMsTable is hvuVMsTable: sortable, the top 15 until Show all.
func (s *VmPlatforms) utilVMsTable(vms []jv, hist jv, showHost bool) ui.Widget {
	u := &s.util
	vc := s.liveVC()
	on := func(v jv, n float64) float64 {
		if v.s("state") == "running" {
			return n
		}
		return -1
	}
	num := map[string]func(v jv) float64{
		"cpu": func(v jv) float64 { return on(v, v.n("cpuPercent")) }, "mem": func(v jv) float64 { return on(v, v.n("memoryMB")) },
		"vcpus": func(v jv) float64 { return v.n("vcpus") }, "uptime": func(v jv) float64 { return v.n("uptimeSeconds") },
		"ready": func(v jv) float64 { return on(v, v.n("readyPercent")) }, "net": func(v jv) float64 { return on(v, v.n("netBps")) },
		"disk": func(v jv) float64 { return on(v, v.n("diskBps")) },
	}
	key, dir := u.sort, u.dir
	if _, ok := num[key]; !ok && key != "name" && key != "state" {
		key, dir = "cpu", -1
	}
	list := append([]jv(nil), vms...)
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		c := 0
		switch key {
		case "name":
			c = strings.Compare(strings.ToLower(a.s("name")), strings.ToLower(b.s("name")))
		case "state":
			c = strings.Compare(a.s("state"), b.s("state"))
		default:
			x, y := num[key](a), num[key](b)
			if x < y {
				c = -1
			} else if x > y {
				c = 1
			}
		}
		if c != 0 {
			return c*dir < 0
		}
		return a.s("name") < b.s("name")
	})
	limit := 15
	if u.allVMs || len(list) < limit {
		limit = len(list)
	}
	sub := formatCount(len(list))
	if len(list) > limit {
		sub = "Top " + formatCount(limit) + " of " + formatCount(len(list))
	}
	type col struct{ label, key string }
	cols := []col{{"VM", "name"}}
	if showHost {
		cols = append(cols, col{"Host", ""})
	}
	cols = append(cols, col{"State", "state"}, col{"vCPUs", "vcpus"}, col{"CPU", "cpu"})
	if vc {
		cols = append(cols, col{"CPU ready", "ready"})
	}
	cols = append(cols, col{"Memory", "mem"})
	if vc {
		cols = append(cols, col{"Network", "net"}, col{"Disk", "disk"})
	}
	cols = append(cols, col{"Up for", "uptime"})
	if vc {
		cols = append(cols, col{"VMware Tools", ""})
	} else {
		cols = append(cols, col{"Heartbeat", ""})
	}
	var heads []string
	for _, c := range cols {
		h := c.label
		if c.key != "" && c.key == u.sort {
			if u.dir < 0 {
				h += " ▾"
			} else {
				h += " ▴"
			}
		}
		heads = append(heads, h)
	}
	var rows [][]any
	for _, v := range list[:limit] {
		running := v.s("state") == "running"
		r := []any{s.vmCell(v)}
		if showHost {
			r = append(r, s.hostCell(v.s("host")))
		}
		r = append(r, vmPowerWord(v.s("state")), formatCount(v.i("vcpus")))
		if running {
			r = append(r, vmHvuMeter(v.n("cpuPercent"), fmt.Sprintf("%d%%", vmLivePct(v.n("cpuPercent"))), vmLiveSeries(hist, "vm:"+strings.ToUpper(v.s("id"))+":cpu"), 100))
		} else {
			r = append(r, "")
		}
		if vc {
			if running && v.b("ratesRead") {
				l := vmLine(vmLiveReady(v.n("readyPercent")))
				if v.n("readyPercent") >= 5 {
					l.Weight = ui.WeightSemibold
					l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#a12a1f"), ui.TwinText) }
				}
				r = append(r, l)
			} else {
				r = append(r, "")
			}
		}
		switch {
		case !running:
			r = append(r, "")
		case vc:
			r = append(r, vmHvuTwo(formatBytesShort(v.n("memoryMB")*1048576)+" consumed", formatBytesShort(v.n("activeMB")*1048576)+" active"))
		default:
			t := formatBytesShort(v.n("memoryMB") * 1048576)
			if v.n("memoryAvailablePercent") > 0 {
				t += fmt.Sprintf(", %d%% free inside", vmLivePct(v.n("memoryAvailablePercent")))
			}
			r = append(r, t)
		}
		if vc {
			if running && v.b("ratesRead") {
				r = append(r, vmLiveRate(v.n("netBps")), vmLiveRate(v.n("diskBps")))
			} else {
				r = append(r, "", "")
			}
		}
		if running {
			r = append(r, vmLiveUptime(v.n("uptimeSeconds")), vmHeartbeatWord(v.s("heartbeat")))
		} else {
			r = append(r, "", "")
		}
		rows = append(rows, r)
	}
	t := s.utilTable(heads, rows)
	t.Cols.NoSort = true // it sorts its own data
	t.OnHead = func(i int) {
		if i < 0 || i >= len(cols) || cols[i].key == "" {
			return
		}
		k := cols[i].key
		if u.sort == k {
			u.dir = -u.dir
		} else {
			u.sort = k
			u.dir = -1
			if k == "name" {
				u.dir = 1
			}
		}
		s.utilDraw()
		s.relayout()
	}
	t.HeadTip = func(i int) string {
		if i < 0 || i >= len(cols) || cols[i].key == "" {
			return ""
		}
		return "Sort by " + cols[i].label
	}
	body := []ui.Widget{t}
	if len(list) > limit {
		body = append(body, ui.NewLinkButton("Show all "+formatCount(len(list)), func() { u.allVMs = true; s.utilDraw(); s.relayout() }))
	}
	return s.utilSection("vms", "Virtual machines", sub, body...)
}

// utilVM is hvuDrawVM: one VM's tiles.
func (s *VmPlatforms) utilVM(v, hist jv) []ui.Widget {
	sc := s.util.scope
	var vm jv
	for _, x := range v.a("vms") {
		if vm == nil && sc.id != "" && strings.ToUpper(x.s("id")) == sc.id {
			vm = x
		}
	}
	for _, x := range v.a("vms") {
		if vm == nil && x.s("name") == sc.name {
			vm = x
		}
	}
	if vm == nil {
		return []ui.Widget{vmFactsLine(sc.name + " is not in the utilization read of " + v.s("host") + ".")}
	}
	on, vc := vm.s("state") == "running", s.liveVC()
	k := "vm:" + strings.ToUpper(vm.s("id")) + ":"
	dash := func(ok bool, t string) string {
		if ok {
			return t
		}
		return "—"
	}
	cpuSub := formatCount(vm.i("vcpus")) + " vCPUs"
	if vc && on && vm.b("ratesRead") {
		cpuSub += ", " + vmLiveReady(vm.n("readyPercent")) + " ready"
	}
	tiles := []ui.Widget{&vmHvuTile{label: "CPU", value: dash(on, fmt.Sprintf("%d%%", vmLivePct(vm.n("cpuPercent")))), sub: cpuSub, series: vmLiveSeries(hist, k+"cpu"), max: 100}}
	memLabel, memSub := "Memory assigned", " "
	if vc {
		memLabel = "Memory consumed"
		if on {
			memSub = formatBytesShort(vm.n("activeMB")*1048576) + " active in the guest"
		}
	} else if on && vm.n("memoryAvailablePercent") > 0 {
		memSub = fmt.Sprintf("%d%% free inside Windows", vmLivePct(vm.n("memoryAvailablePercent")))
	}
	tiles = append(tiles, &vmHvuTile{label: memLabel, value: dash(on, formatBytesShort(vm.n("memoryMB")*1048576)), sub: memSub, series: vmLiveSeries(hist, k+"mem")})
	if vc {
		rr := on && vm.b("ratesRead")
		tiles = append(tiles, &vmHvuTile{label: "Network", value: dash(rr, vmLiveRate(vm.n("netBps"))), sub: "Received and sent"},
			&vmHvuTile{label: "Disk", value: dash(rr, vmLiveRate(vm.n("diskBps"))), sub: "Read and written"})
	}
	up := " "
	if on {
		up = "Up for " + vmLiveUptime(vm.n("uptimeSeconds"))
	}
	tiles = append(tiles, &vmHvuTile{label: "State", value: vmPowerWord(vm.s("state")), sub: up})
	hostName := vm.s("host")
	if !vc {
		hostName = vmLiveShort(hostName)
	}
	hb := " "
	if on {
		w := vmHeartbeatWord(vm.s("heartbeat"))
		if w == "" {
			w = "unknown"
		}
		if vc {
			hb = "VMware Tools: " + w
		} else {
			hb = "Heartbeat: " + w
		}
	}
	ht := &vmHvuTile{label: "Host", value: hostName, sub: hb, title: "Show the host"}
	for _, h := range s.m.relations().hosts {
		if strings.EqualFold(h.h.s("name"), vm.s("host")) || s.liveSameHost(h.h.s("name"), vm.s("host")) {
			key := h.key
			ht.go_ = func() { s.inv.openRef(vmRef{kind: "host", key: key}, "utilization", true); s.relayout() }
			break
		}
	}
	tiles = append(tiles, ht)
	return []ui.Widget{vmHvuTiles(tiles)}
}

// utilDatastore is hvuDrawDatastore.
func (s *VmPlatforms) utilDatastore(v, hist jv, hosts, vms, vols []jv) []ui.Widget {
	if len(vols) == 0 {
		return []ui.Widget{vmFactsLine(s.util.scope.name + " is not in the utilization read of " + v.s("host") + ".")}
	}
	d := vols[0]
	used := d.n("capacity") - d.n("free")
	run, io := 0, 0.0
	for _, x := range vms {
		if x.s("state") == "running" {
			run++
			io += x.n("diskBps")
		}
	}
	prov := d.n("provisioned")
	freeSub := formatBytesShort(used) + " provisioned"
	if prov > 0 {
		freeSub = formatBytesShort(prov) + " provisioned"
	}
	if prov > d.n("capacity") {
		freeSub = formatBytesShort(prov) + " provisioned (over by " + formatBytesShort(prov-d.n("capacity")) + ")"
	}
	mounted := "\u00a0"
	if d.b("inaccessible") {
		mounted = "Not accessible"
	} else if d.s("fileSystem") != "" {
		mounted = d.s("fileSystem")
	}
	k := "ds:" + strings.ToUpper(d.s("datacenter")+"/"+d.s("path")) + ":used"
	tiles := []ui.Widget{
		&vmHvuTile{label: "Used", value: fmt.Sprintf("%d%%", vmPercent(used, d.n("capacity"))), sub: formatBytesShort(used) + " of " + formatBytesShort(d.n("capacity")), series: vmLiveSeries(hist, k), max: 100, title: "Show the datastore", go_: s.utilGo("volumes", "")},
		&vmHvuTile{label: "Free", value: formatBytesShort(d.n("free")), sub: freeSub, title: "Show the datastore", go_: s.utilGo("volumes", "")},
		&vmHvuTile{label: "VM disk activity", value: vmLiveRate(io), sub: "All disks of the VMs here", title: "Show the VMs by disk use", go_: s.utilGo("vms", "disk")},
		&vmHvuTile{label: "Virtual machines", value: formatCount(run) + " running", sub: formatCount(len(vms)) + " with disks here", title: "Show the virtual machines", go_: s.utilGo("vms", "cpu")},
		&vmHvuTile{label: "Mounted on", value: vmPlural(len(d.sa("hostNames")), "host"), sub: mounted, title: "Show the hosts", go_: s.utilGo("hosts", "")},
	}
	out := []ui.Widget{vmHvuTiles(tiles)}
	out = append(out, s.utilWarnings(v, nil)...)
	if w := s.utilVolumesTable(vols, hist); w != nil {
		out = append(out, w)
	}
	out = append(out, s.utilHostsTable(hosts, hist), s.utilVMsTable(vms, hist, len(hosts) > 1))
	return out
}

// utilAccount is the Hyper-V Read as part (#hvuAccount): a link that
// opens the account in a right-side drawer (owner rule: no folds).
func (s *VmPlatforms) utilAccount() []ui.Widget {
	if s.liveVC() {
		return nil
	}
	l := vmLinkInk(ui.NewLinkButton("Read as…", func() { s.utilAccountDrawer() }))
	l.Tooltip = "Read utilization as another account"
	row := ui.HBox(8, l, ui.Spacer())
	row.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 12 * x.Sp()}} }
	return []ui.Widget{row}
}

// utilAccountDrawer is hvuBuild's account: My current sign-in or a
// different account, posted to /api/hvperf (hvuAccount).
func (s *VmPlatforms) utilAccountDrawer() {
	if s.ctx == nil || s.m.inv == nil {
		return
	}
	user := ui.NewTextField(`DOMAIN\user`, nil)
	pass := ui.NewTextField("Password", nil)
	pass.Password = true
	user.FixedW, pass.FixedW = 200, 200
	acctKeep(user, "hvperf")
	why := vmHelp(s.util.why)
	held := s.liveView != nil && s.liveView.s("account") != ""
	cur := ui.NewCheckbox("My current sign-in", !held, nil)
	cur.ColorFn = tickInk("#334156")
	fields := ui.HBox(8, user, pass)
	fields.Hidden = !held
	var close func()
	send := func(u, pw string) {
		host := s.m.inv.s("server")
		why.Text, why.Hidden = "", true
		go func() {
			err := discPost(s.api, "/api/hvperf", map[string]any{"host": host, "user": u, "password": pw}, nil)
			s.onUI(func() {
				if err != nil {
					discSay(why, err.Error())
					s.relayout()
					return
				}
				if u != "" {
					s.util.why = "Reading as " + u + "."
				} else {
					s.util.why = "Reading with your current sign-in."
				}
				s.liveView = nil
				s.utilDraw()
				s.liveSync()
				s.liveAsked = true
				go s.liveLoop()
				if close != nil {
					close()
				}
				s.relayout()
			})
		}()
	}
	cur.OnChange = func(on bool) {
		fields.Hidden = on
		if on {
			user.SetValue("")
			pass.SetValue("")
			send("", "")
		} else if user.Value == "" {
			user.SetValue(acctDefault("hvperf", s.account))
		}
		s.relayout()
	}
	use := ui.SecondaryButton("Use this account", "", func() {
		u, pw := strings.TrimSpace(user.Value), pass.Value
		if u == "" || pw == "" {
			discSay(why, "Type the user name and password, or choose your current sign-in.")
			s.relayout()
			return
		}
		pass.SetValue("")
		send(u, pw)
	})
	pass.OnEnter = func() { use.OnClick() }
	fields.Children = append(fields.Children, use)
	fields.Align = ui.AlignCenter
	body := ui.VBox(10, vmHelp("Read utilization as an account with rights on "+s.m.inv.s("server")+". It is used only for this watch and never saved."), cur, fields, why)
	dr := ui.NewDrawer("Read utilization as", body)
	close = dr.Open(s.ctx)
}
