package screens

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Virtualization Platforms' model: the inventory as the page keeps it
// (vmInventory, read loosely as jv), its relations (vmRelations) and the
// lookups the pages use (vmResolve, vmScope, vmReadiness). Everything here
// is a port of the page's vm* helpers of the same names.

// vmRef is the page's ref: {kind, id} for a VM, {kind, key} for the rest.
type vmRef struct{ kind, id, key string }

func (r vmRef) eq(o vmRef) bool { return r.kind == o.kind && r.id == o.id && r.key == o.key }

type vmDiskRef struct{ vm, disk jv }
type vmNicRef struct{ vm, nic jv }

type vmHostN struct {
	h          jv
	key        string
	vms        []jv
	datastores []string
	on, vcpus  int
	memMb      float64
}

type vmDsN struct {
	ds        jv
	key       string
	disks     []vmDiskRef
	vms       map[string]bool
	vmCount   int
	diskBytes float64
}

type vmNetN struct {
	net     jv
	key     string
	nics    []vmNicRef
	vms     map[string]bool
	vmCount int
}

type vmClN struct {
	name, key string
	cluster   jv // nil for "Standalone hosts"
	hosts     []*vmHostN
	vms       int
}

type vmRel struct {
	clusters   []*vmClN
	hosts      []*vmHostN
	datastores []*vmDsN
	networks   []*vmNetN
	unplaced   []jv
	hostBy     map[string]*vmHostN
	dsBy       map[string]*vmDsN
	netBy      map[string]*vmNetN
	clusterBy  map[string]*vmClN
	licenses   []jv
}

// vmSwitchD is a switch page's data; vmFolderD a folder page's.
type vmSwitchD struct {
	key, name, datacenter string
	networks              []*vmNetN
}

type vmFolderD struct {
	key, name, datacenter string
	vms                   []jv
}

// vmScopeD is vmScope: what an object contains. A nil list is "not shown".
type vmScopeD struct {
	hosts                            []*vmHostN
	vms                              []jv
	datastores                       []*vmDsN
	networks                         []*vmNetN
	clusters                         []*vmClN
	hasHosts, hasVMs, hasDS, hasNets bool
}

// vmModel holds one inventory and what the page derives from it.
type vmModel struct {
	inv       jv
	plan      jv
	state     jv // /api/state's vmware
	target    string
	attention []string
	plans     jv // /api/plans, once asked
	now       func() time.Time
	rel       *vmRel
	// picked holds the VMs ticked in the list (vmPicked).
	picked map[string]bool
	// records are state's cutovers on record, read once per state.
	records []RBRecord
}

func vmKey(dc, name string) string { return dc + "\x00" + name }

func vmJoin(parts []string, sep string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func vmDot(parts ...string) string { return vmJoin(parts, " · ") }

func vmPlural(n int, word string) string {
	if n == 1 {
		return formatCount(n) + " " + word
	}
	return formatCount(n) + " " + word + "s"
}

func vmPercent(part, whole float64) int {
	if whole == 0 {
		return 0
	}
	p := int(part*100/whole + 0.5)
	if part*100/whole < 0 {
		p = int(part*100/whole - 0.5)
	}
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

func vmByName(a, b jv) bool { return strings.ToLower(a.s("name")) < strings.ToLower(b.s("name")) }

func (m *vmModel) vms() []jv {
	if m.inv == nil {
		return nil
	}
	return m.inv.a("vms")
}

func (m *vmModel) hv() bool { return m.inv != nil && m.inv.s("serverType") == "Hyper-V host" }

// vmTarget: the plan's target, else the one chosen here.
func (m *vmModel) tgt() string {
	if m.plan != nil && m.plan.s("target") != "" {
		return m.plan.s("target")
	}
	if m.target == "" {
		return "hyperv"
	}
	return m.target
}

func (m *vmModel) find(id string) jv {
	for _, v := range m.vms() {
		if v.s("id") == id {
			return v
		}
	}
	return nil
}

type vmWordsT struct{ datastores, datastore, networks, network, snapshots, snapshot, tools, version string }

func (m *vmModel) words() vmWordsT {
	if m.hv() {
		return vmWordsT{"Storage", "storage location", "Virtual switches", "virtual switch", "Checkpoints", "checkpoint", "Integration services", "Windows"}
	}
	return vmWordsT{"Datastores", "datastore", "Networks", "network", "Snapshots", "snapshot", "VMware Tools", "ESXi"}
}

var vmTargetList = [][2]string{{"hyperv", "Hyper-V"}, {"scale", "Scale HyperCore"}, {"nutanix", "Nutanix AHV"}, {"proxmox", "Proxmox VE"}, {"azure", "Azure"}, {"aws", "AWS EC2"}, {"physical", "a physical server"}}

var vmStatusLabels = map[string]string{"ready": "Ready", "review": "Review first", "blocked": "Blocked", "skip": "Not moved"}

func vmStatusLabel(s string) string {
	if l := vmStatusLabels[s]; l != "" {
		return l
	}
	return s
}

// planEntry is vmPlanEntry: the plan's row for a VM.
func (m *vmModel) planEntry(id string) jv {
	if m.plan == nil {
		return nil
	}
	for _, p := range m.plan.a("vms") {
		if p.s("id") == id {
			return p
		}
	}
	return nil
}

func vmAckNeeded(r jv) []jv {
	var out []jv
	for _, f := range r.a("findings") {
		if f.s("severity") == "warning" {
			out = append(out, f)
		}
	}
	return out
}

// readiness is vmReadiness with vmEffective: a Review first VM whose every
// warning is acknowledged counts as ready.
func (m *vmModel) readiness(vm jv) jv {
	t := m.tgt()
	for _, r := range vm.a("readiness") {
		if r.s("target") != t {
			continue
		}
		if r.s("status") != "review" {
			return r
		}
		p := m.planEntry(vm.s("id"))
		need := vmAckNeeded(r)
		if p == nil || len(need) == 0 {
			return r
		}
		acks := map[string]bool{}
		for _, a := range p.sa("acknowledged") {
			acks[a] = true
		}
		for _, f := range need {
			if !acks[t+":"+f.s("code")] {
				return r
			}
		}
		cp := jv{}
		for k, v := range r {
			cp[k] = v
		}
		cp["status"], cp["acknowledged"] = "ready", true
		return cp
	}
	return jv{"target": t, "status": "review", "findings": []any{}}
}

func (m *vmModel) status(vm jv) string { return m.readiness(vm).s("status") }

// cutOverBy and movedReason are vmCutOverBy and vmMovedReason.
func (m *vmModel) movedReason(vm jv) string {
	if vm == nil {
		return ""
	}
	if m.plans != nil {
		for _, p := range m.plans.a("plans") {
			for _, v := range p.a("vms") {
				if v.s("id") == vm.s("id") && v.s("state") == "done" {
					if rb := v.o("rolledBack"); rb != nil && !when(rb.s("again")) {
						return rolledBackIn(p.s("name"), halfJV(rb))
					}
					return "Already cut over by the migration plan " + p.s("name") + "."
				}
			}
		}
	}
	if t := m.state.o("target"); t != nil {
		if made := t.o("created").o(vm.s("id")); made != nil && vmMadeCutOver(made) {
			return "Already cut over to " + vmTargetName(made.s("platform")) + "."
		}
	}
	if rb := m.state.o("rollback"); rb != nil && m.inv != nil {
		if m.records == nil {
			raw, _ := json.Marshal(rb["records"])
			m.records = []RBRecord{}
			discJSON(raw, &m.records)
		}
		if by := movedOnRecord(m.records, m.inv.s("server"), m.inv.s("collectedAt"), vm.s("id"), vm.s("powerState")); by != "" {
			return by
		}
	}
	for _, r := range vm.a("readiness") {
		for _, f := range r.a("findings") {
			if f.s("code") == "already-moved" {
				return "Its name says it was already migrated or retired."
			}
		}
	}
	return ""
}

// halfJV is rbHalf on the plan's own record.
func halfJV(rb jv) bool {
	partial, _ := rb["partial"].(bool)
	return rbHalfDone(partial, rb.s("message"))
}

// vmMadeCutOver: a target VM this application made was cut over.
func vmMadeCutOver(made jv) bool {
	if made == nil {
		return false
	}
	t := made.s("cutOver")
	return t != "" && !strings.HasPrefix(t, "0001-") && !strings.HasPrefix(t, "1970-")
}

// groupPick is vmGroupPick: what a select-all ticks.
func (m *vmModel) groupPick(ids []string) []string {
	var out []string
	for _, id := range ids {
		vm := m.find(id)
		if vm != nil && m.movedReason(vm) == "" && m.status(vm) != "skip" {
			out = append(out, id)
		}
	}
	return out
}

func vmPower(vm jv) string {
	switch vm.s("powerState") {
	case "poweredOn":
		return "On"
	case "poweredOff":
		return "Off"
	case "suspended":
		return "Suspended"
	}
	return vm.s("powerState")
}

// relations is vmRelations.
func (m *vmModel) relations() *vmRel {
	if m.rel != nil {
		return m.rel
	}
	inv := m.inv
	if inv == nil {
		inv = jv{}
	}
	rel := &vmRel{hostBy: map[string]*vmHostN{}, dsBy: map[string]*vmDsN{}, netBy: map[string]*vmNetN{}, clusterBy: map[string]*vmClN{}}
	for _, h := range inv.a("hosts") {
		n := &vmHostN{h: h, key: vmKey(h.s("datacenter"), h.s("name"))}
		rel.hosts = append(rel.hosts, n)
		rel.hostBy[n.key] = n
		if rel.hostBy["*"+h.s("name")] == nil {
			rel.hostBy["*"+h.s("name")] = n
		}
	}
	for _, d := range inv.a("datastores") {
		n := &vmDsN{ds: d, key: vmKey(d.s("datacenter"), d.s("name")), vms: map[string]bool{}}
		rel.datastores = append(rel.datastores, n)
		rel.dsBy[n.key] = n
		if rel.dsBy["*"+d.s("name")] == nil {
			rel.dsBy["*"+d.s("name")] = n
		}
		for _, name := range d.sa("hosts") {
			h := rel.hostBy[vmKey(d.s("datacenter"), name)]
			if h == nil {
				h = rel.hostBy["*"+name]
			}
			if h != nil {
				h.datastores = append(h.datastores, d.s("name"))
			}
		}
	}
	for _, x := range inv.a("networks") {
		n := &vmNetN{net: x, key: vmKey(x.s("datacenter"), x.s("name")), vms: map[string]bool{}}
		rel.networks = append(rel.networks, n)
		if rel.netBy[n.key] == nil {
			rel.netBy[n.key] = n
		}
		if rel.netBy["*"+x.s("name")] == nil {
			rel.netBy["*"+x.s("name")] = n
		}
	}
	for _, vm := range inv.a("vms") {
		h := rel.hostBy[vmKey(vm.s("datacenter"), vm.s("host"))]
		if h == nil && vm.s("host") != "" {
			h = rel.hostBy["*"+vm.s("host")]
		}
		if h != nil {
			h.vms = append(h.vms, vm)
			if vm.s("powerState") == "poweredOn" {
				h.on++
			}
			h.vcpus += vm.i("cpus")
			h.memMb += vm.n("memoryMb")
		} else {
			rel.unplaced = append(rel.unplaced, vm)
		}
		for _, d := range vm.a("disks") {
			ds := rel.dsBy[vmKey(vm.s("datacenter"), d.s("datastore"))]
			if ds == nil && d.s("datastore") != "" {
				ds = rel.dsBy["*"+d.s("datastore")]
			}
			if ds != nil {
				ds.disks = append(ds.disks, vmDiskRef{vm, d})
				ds.diskBytes += d.n("capacityBytes")
				if !ds.vms[vm.s("id")] {
					ds.vms[vm.s("id")] = true
					ds.vmCount++
				}
			}
		}
		for _, nic := range vm.a("nics") {
			net := rel.netBy[vmKey(vm.s("datacenter"), nic.s("network"))]
			if net == nil && nic.s("network") != "" {
				net = rel.netBy["*"+nic.s("network")]
			}
			if net != nil {
				net.nics = append(net.nics, vmNicRef{vm, nic})
				if !net.vms[vm.s("id")] {
					net.vms[vm.s("id")] = true
					net.vmCount++
				}
			}
		}
	}
	for _, h := range rel.hosts {
		sort.SliceStable(h.vms, func(i, j int) bool { return vmByName(h.vms[i], h.vms[j]) })
		sort.Strings(h.datastores)
	}
	sort.SliceStable(rel.unplaced, func(i, j int) bool { return vmByName(rel.unplaced[i], rel.unplaced[j]) })
	for _, d := range rel.datastores {
		sort.SliceStable(d.disks, func(i, j int) bool { return vmByName(d.disks[i].vm, d.disks[j].vm) })
	}
	for _, n := range rel.networks {
		sort.SliceStable(n.nics, func(i, j int) bool { return vmByName(n.nics[i].vm, n.nics[j].vm) })
	}
	for _, c := range inv.a("clusters") {
		n := &vmClN{name: c.s("name"), key: vmKey(c.s("datacenter"), c.s("name")), cluster: c}
		rel.clusterBy[n.key] = n
		rel.clusters = append(rel.clusters, n)
	}
	for _, h := range rel.hosts {
		k := vmKey(h.h.s("datacenter"), "\x00solo")
		if h.h.s("cluster") != "" {
			k = vmKey(h.h.s("datacenter"), h.h.s("cluster"))
		}
		c := rel.clusterBy[k]
		if c == nil {
			name := h.h.s("cluster")
			if name == "" {
				name = "Standalone hosts"
			}
			c = &vmClN{name: name, key: k}
			rel.clusterBy[k] = c
			rel.clusters = append(rel.clusters, c)
		}
		c.hosts = append(c.hosts, h)
		c.vms += len(h.vms)
	}
	kept := rel.clusters[:0]
	for _, c := range rel.clusters {
		if len(c.hosts) > 0 {
			kept = append(kept, c)
		}
	}
	rel.clusters = kept
	rel.licenses = inv.a("licenses")
	m.rel = rel
	return rel
}

func (r *vmRel) host(dc, name string) *vmHostN {
	if n := r.hostBy[vmKey(dc, name)]; n != nil {
		return n
	}
	if name == "" {
		return nil
	}
	return r.hostBy["*"+name]
}

func (r *vmRel) ds(dc, name string) *vmDsN {
	if n := r.dsBy[vmKey(dc, name)]; n != nil {
		return n
	}
	if name == "" {
		return nil
	}
	return r.dsBy["*"+name]
}

func (r *vmRel) netw(dc, name string) *vmNetN {
	if n := r.netBy[vmKey(dc, name)]; n != nil {
		return n
	}
	if name == "" {
		return nil
	}
	return r.netBy["*"+name]
}

func (m *vmModel) datacenters() []string {
	inv := m.inv
	if inv == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, d := range inv.sa("datacenters") {
		add(d)
	}
	for _, k := range []string{"hosts", "vms", "datastores", "networks"} {
		for _, x := range inv.a(k) {
			add(x.s("datacenter"))
		}
	}
	return out
}

// skipDC is vmSkipDatacenters.
func (m *vmModel) skipDC() bool {
	d := m.datacenters()
	return m.hv() || len(d) == 0 || (len(d) == 1 && d[0] == "")
}

func vmUniqueVms(list []jv) []jv {
	seen := map[string]bool{}
	var out []jv
	for _, vm := range list {
		if !seen[vm.s("id")] {
			seen[vm.s("id")] = true
			out = append(out, vm)
		}
	}
	return out
}

func vmDiskVMs(refs []vmDiskRef) []jv {
	l := make([]jv, len(refs))
	for i, r := range refs {
		l[i] = r.vm
	}
	return vmUniqueVms(l)
}

func vmNicVMs(refs []vmNicRef) []jv {
	l := make([]jv, len(refs))
	for i, r := range refs {
		l[i] = r.vm
	}
	return vmUniqueVms(l)
}

func (m *vmModel) switchNetworks(key string) []*vmNetN {
	var out []*vmNetN
	for _, n := range m.relations().networks {
		if n.net.s("switch") != "" && vmKey(n.net.s("datacenter"), n.net.s("switch")) == key {
			out = append(out, n)
		}
	}
	return out
}

func (m *vmModel) folderVms(key string) []jv {
	var out []jv
	for _, vm := range m.vms() {
		if vm.s("folder") != "" && vmKey(vm.s("datacenter"), vm.s("folder")) == key {
			out = append(out, vm)
		}
	}
	return out
}

// resolve is vmResolve: the title and data of ref, or ok false.
func (m *vmModel) resolve(ref vmRef) (title string, data any, ok bool) {
	if m.inv == nil {
		return "", nil, false
	}
	rel := m.relations()
	switch ref.kind {
	case "root":
		t := m.inv.s("server")
		if t == "" {
			t = "Inventory"
		}
		return t, rel, true
	case "datacenter":
		for _, d := range m.datacenters() {
			if d == ref.key && !m.skipDC() {
				t := ref.key
				if t == "" {
					t = "Datacenter"
				}
				return t, ref.key, true
			}
		}
	case "vm":
		if vm := m.find(ref.id); vm != nil {
			return vm.s("name"), vm, true
		}
	case "host":
		if n := rel.hostBy[ref.key]; n != nil {
			return n.h.s("name"), n, true
		}
	case "cluster":
		if n := rel.clusterBy[ref.key]; n != nil && len(n.hosts) > 0 {
			return n.name, n, true
		}
	case "datastore":
		if n := rel.dsBy[ref.key]; n != nil {
			return n.ds.s("name"), n, true
		}
	case "network":
		if n := rel.netBy[ref.key]; n != nil {
			return n.net.s("name"), n, true
		}
	case "switch":
		if l := m.switchNetworks(ref.key); len(l) > 0 {
			sw := l[0].net.s("switch")
			return sw, &vmSwitchD{key: ref.key, name: sw, datacenter: l[0].net.s("datacenter"), networks: l}, true
		}
	case "folder":
		if l := m.folderVms(ref.key); len(l) > 0 {
			return l[0].s("folder"), &vmFolderD{key: ref.key, name: l[0].s("folder"), datacenter: l[0].s("datacenter"), vms: l}, true
		}
	case "license":
		i, err := strconv.Atoi(ref.key)
		if err == nil && i >= 0 && i < len(rel.licenses) {
			l := rel.licenses[i]
			t := l.s("name")
			if t == "" {
				t = l.s("edition")
			}
			if t == "" {
				t = "License"
			}
			return t, l, true
		}
	}
	return "", nil, false
}

var vmDrawerKinds = map[string]string{"root": "Inventory", "datacenter": "Datacenter", "cluster": "Cluster", "host": "Host", "vm": "Virtual machine", "datastore": "Datastore", "network": "Network", "switch": "Switch", "folder": "Folder", "license": "License"}

// kindLabel is vmKindLabel.
func (m *vmModel) kindLabel(ref vmRef, data any) string {
	hv := m.hv()
	switch ref.kind {
	case "root":
		if m.inv != nil && m.inv.s("serverType") != "" {
			return m.inv.s("serverType")
		}
		return "Inventory"
	case "vm":
		if vm, _ := data.(jv); vm != nil && vm.b("template") {
			return "Template"
		}
		return "Virtual machine"
	case "cluster":
		if hv {
			return "Failover cluster"
		}
	case "datastore":
		if n, _ := data.(*vmDsN); n != nil {
			if n.ds.s("type") == "CSV" {
				return "Cluster Shared Volume"
			}
			if hv {
				return "Storage"
			}
			return "Datastore"
		}
	case "network":
		if hv {
			return "Virtual switch"
		}
	}
	return vmDrawerKinds[ref.kind]
}

// scope is vmScope.
func (m *vmModel) scope(ref vmRef, data any) vmScopeD {
	rel := m.relations()
	var out vmScopeD
	dsOfHosts := func(hosts []*vmHostN) []*vmDsN {
		seen := map[string]bool{}
		var list []*vmDsN
		for _, h := range hosts {
			for _, n := range h.datastores {
				if node := rel.ds(h.h.s("datacenter"), n); node != nil && !seen[node.key] {
					seen[node.key] = true
					list = append(list, node)
				}
			}
		}
		return list
	}
	dsOfVms := func(vms []jv, list []*vmDsN) []*vmDsN {
		seen := map[string]bool{}
		for _, n := range list {
			seen[n.key] = true
		}
		for _, vm := range vms {
			for _, d := range vm.a("disks") {
				if d.s("datastore") == "" {
					continue
				}
				if node := rel.ds(vm.s("datacenter"), d.s("datastore")); node != nil && !seen[node.key] {
					seen[node.key] = true
					list = append(list, node)
				}
			}
		}
		return list
	}
	netOfVms := func(vms []jv, hosts []*vmHostN) []*vmNetN {
		seen := map[string]bool{}
		var list []*vmNetN
		add := func(n *vmNetN) {
			if n != nil && !seen[n.key] {
				seen[n.key] = true
				list = append(list, n)
			}
		}
		for _, vm := range vms {
			for _, n := range vm.a("nics") {
				if n.s("network") != "" {
					add(rel.netw(vm.s("datacenter"), n.s("network")))
				}
			}
		}
		for _, h := range hosts {
			for _, s := range h.h.o("details").a("switches") {
				for _, p := range s.sa("portgroups") {
					add(rel.netw(h.h.s("datacenter"), p))
				}
			}
		}
		return list
	}
	hostsOfVms := func(vms []jv) []*vmHostN {
		seen := map[string]bool{}
		var list []*vmHostN
		for _, vm := range vms {
			if h := rel.host(vm.s("datacenter"), vm.s("host")); h != nil && vm.s("host") != "" && !seen[h.key] {
				seen[h.key] = true
				list = append(list, h)
			}
		}
		return list
	}
	all := func() { out.hasHosts, out.hasVMs, out.hasDS, out.hasNets = true, true, true, true }
	switch ref.kind {
	case "root", "datacenter":
		all()
		dc, _ := data.(string)
		in := func(x string) bool { return ref.kind == "root" || m.skipDC() || x == dc }
		for _, h := range rel.hosts {
			if in(h.h.s("datacenter")) {
				out.hosts = append(out.hosts, h)
			}
		}
		for _, vm := range m.vms() {
			if in(vm.s("datacenter")) {
				out.vms = append(out.vms, vm)
			}
		}
		for _, n := range rel.datastores {
			if in(n.ds.s("datacenter")) {
				out.datastores = append(out.datastores, n)
			}
		}
		for _, n := range rel.networks {
			if in(n.net.s("datacenter")) {
				out.networks = append(out.networks, n)
			}
		}
		for _, c := range rel.clusters {
			if c.cluster != nil && in(c.cluster.s("datacenter")) {
				out.clusters = append(out.clusters, c)
			}
		}
	case "cluster":
		all()
		c := data.(*vmClN)
		out.hosts = c.hosts
		for _, h := range c.hosts {
			out.vms = append(out.vms, h.vms...)
		}
		out.datastores = dsOfVms(out.vms, dsOfHosts(c.hosts))
		out.networks = netOfVms(out.vms, c.hosts)
	case "host":
		out.hasVMs, out.hasDS, out.hasNets = true, true, true
		h := data.(*vmHostN)
		out.vms = h.vms
		out.datastores = dsOfVms(h.vms, dsOfHosts([]*vmHostN{h}))
		out.networks = netOfVms(h.vms, []*vmHostN{h})
	case "datastore":
		out.hasVMs, out.hasHosts = true, true
		d := data.(*vmDsN)
		out.vms = vmDiskVMs(d.disks)
		mounted := map[string]bool{}
		for _, n := range d.ds.sa("hosts") {
			if h := rel.host(d.ds.s("datacenter"), n); h != nil && !mounted[h.key] {
				mounted[h.key] = true
				out.hosts = append(out.hosts, h)
			}
		}
		for _, h := range hostsOfVms(out.vms) {
			if !mounted[h.key] {
				mounted[h.key] = true
				out.hosts = append(out.hosts, h)
			}
		}
	case "network":
		out.hasVMs, out.hasHosts = true, true
		n := data.(*vmNetN)
		out.vms = vmNicVMs(n.nics)
		list := hostsOfVms(out.vms)
		seen := map[string]bool{}
		for _, h := range list {
			seen[h.key] = true
		}
		for _, h := range rel.hosts {
			if seen[h.key] {
				continue
			}
			for _, s := range h.h.o("details").a("switches") {
				found := false
				for _, p := range s.sa("portgroups") {
					if p == n.net.s("name") {
						found = true
					}
				}
				if found {
					seen[h.key] = true
					list = append(list, h)
					break
				}
			}
		}
		out.hosts = list
	case "switch":
		out.hasNets, out.hasVMs, out.hasHosts = true, true, true
		s := data.(*vmSwitchD)
		out.networks = s.networks
		var vms []jv
		for _, n := range s.networks {
			vms = append(vms, vmNicVMs(n.nics)...)
		}
		out.vms = vmUniqueVms(vms)
		out.hosts = hostsOfVms(out.vms)
	case "folder":
		all()
		f := data.(*vmFolderD)
		out.vms = f.vms
		out.hosts = hostsOfVms(f.vms)
		out.datastores = dsOfVms(f.vms, nil)
		out.networks = netOfVms(f.vms, nil)
	}
	return out
}

// hostState is vmHostState.
func vmHostState(h jv) string {
	d := h.o("details")
	var parts []string
	if cs := h.s("connectionState"); cs != "" && cs != "connected" {
		parts = append(parts, cs)
	}
	if h.b("maintenance") {
		parts = append(parts, "maintenance mode")
	}
	if ps := h.s("powerState"); ps != "" && ps != "poweredOn" {
		parts = append(parts, ps)
	}
	if os := d.s("overallStatus"); os != "" && os != "green" && os != "gray" {
		parts = append(parts, "health "+os)
	}
	if s := vmJoin(parts, ", "); s != "" {
		return s
	}
	return "Connected"
}

// licenseIndex is vmLicenseIndex.
func (r *vmRel) licenseIndex(l jv) int {
	for i, x := range r.licenses {
		if x.s("key") == l.s("key") && (l.s("name") == "" || x.s("name") == l.s("name") || x.s("name") == "") {
			return i
		}
	}
	for i, x := range r.licenses {
		if l.s("name") != "" && x.s("name") == l.s("name") {
			return i
		}
	}
	return -1
}

// ipList is vmIpList: each address once, the guest's primary first.
func vmIpList(vm jv) []string {
	seen := map[string]int{}
	var out []string
	key := func(ip string) string { return strings.ToLower(strings.SplitN(ip, "/", 2)[0]) }
	for _, n := range vm.a("nics") {
		for _, ip := range n.sa("ipAddresses") {
			k := key(ip)
			if _, ok := seen[k]; !ok {
				seen[k] = len(out)
				out = append(out, ip)
			}
		}
	}
	if ip := vm.s("ipAddress"); ip != "" {
		if i, ok := seen[key(ip)]; ok {
			x := out[i]
			out = append(out[:i], out[i+1:]...)
			out = append([]string{x}, out...)
		} else {
			out = append([]string{ip}, out...)
		}
	}
	return out
}

func vmIPs(list []string) string {
	o := make([]string, len(list))
	for i, s := range list {
		o[i] = IPMaskText(s)
	}
	return strings.Join(o, ", ")
}

// toolsText is vmToolsText.
func vmToolsText(vm jv) string {
	if vm.s("source") == "hyperv" {
		w := map[string]string{"ok": "responding", "noContact": "not answering", "lostCommunication": "lost contact", "disabled": "turned off", "degraded": "degraded"}[vm.s("integrationServices")]
		if w == "" {
			w = vm.s("integrationServices")
		}
		v := ""
		if vm.s("integrationVersion") != "" {
			v = "version " + vm.s("integrationVersion")
		}
		if s := vmJoin([]string{w, v}, ", "); s != "" {
			return s
		}
		return "Unknown"
	}
	v, r := "", ""
	if vm.s("toolsVersion") != "" {
		v = "version " + vm.s("toolsVersion")
	}
	if vm.b("toolsRunning") {
		r = "running"
	}
	if s := vmJoin([]string{vm.s("toolsStatus"), v, r}, ", "); s != "" {
		return s
	}
	return "Not reported"
}

// statusCounts is vmStatusCounts, from the VM list itself.
func (m *vmModel) statusCounts() map[string]int {
	c := map[string]int{}
	for _, vm := range m.vms() {
		c["all"]++
		c[m.status(vm)]++
	}
	return c
}

// matches is vmMatches.
func vmMatches(vm jv, q string) bool {
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(strings.Join([]string{vm.s("name"), vm.s("guestOs"), vm.s("guestOsRunning"), vm.s("host"), vm.s("cluster"), vm.s("folder"), vm.s("ipAddress"), vm.s("guestHostName")}, " ")), q)
}

// topFinding is vmTopFinding: every reason, worst first.
func vmTopFinding(r jv) []string {
	if r.s("status") == "skip" {
		return []string{"VMware system VM, not moved."}
	}
	var list []jv
	for _, f := range r.a("findings") {
		if f.s("severity") != "info" {
			list = append(list, f)
		}
	}
	if len(list) == 0 {
		return []string{"Nothing to fix."}
	}
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].s("severity") == "blocker" && list[j].s("severity") != "blocker"
	})
	out := make([]string, len(list))
	for i, f := range list {
		out[i] = f.s("message")
	}
	return out
}

// sortedFindings orders findings blocker, warning, info.
func vmSortedFindings(r jv) []jv {
	l := r.a("findings")
	o := map[string]int{"blocker": 0, "warning": 1, "info": 2}
	rank := func(s string) int {
		if v, ok := o[s]; ok {
			return v
		}
		return 3
	}
	sort.SliceStable(l, func(i, j int) bool { return rank(l[i].s("severity")) < rank(l[j].s("severity")) })
	return l
}

// readAt is vmReadAt: when the inventory was read, in local time.
func (m *vmModel) readAt() string {
	if m.inv == nil {
		return ""
	}
	return m.when(m.inv.s("collectedAt"))
}

// when is vmWhen.
func (m *vmModel) when(t string) string {
	if t == "" {
		return ""
	}
	now := time.Now
	if m.now != nil {
		now = m.now
	}
	if s := FmtWhen(t, now(), false); s != "" {
		return s
	}
	s := strings.Replace(t, "T", " ", 1)
	if strings.HasSuffix(s, "Z") {
		s = strings.TrimSuffix(s, "Z")
		if i := strings.LastIndex(s, "."); i > 0 && i > strings.LastIndex(s, ":") {
			s = s[:i]
		}
		s += " UTC"
	}
	return s
}

// pickable is !nwPickWhy(vm, nwInPlans()): New migration can tick it.
// A VM in a plan not finished, a cut-over VM, a template, a system VM and
// a blocked VM are left out, except a blocked VM whose only blockers New
// migration's Review can handle (encrypted disks, physical RDMs).
func (m *vmModel) pickable(vm jv) bool {
	if vm == nil || m.movedReason(vm) != "" || vm.b("template") {
		return false
	}
	if m.plans != nil {
		for _, p := range m.plans.a("plans") {
			for _, v := range p.a("vms") {
				if v.s("id") == vm.s("id") && v.s("state") != "done" {
					return false
				}
			}
		}
	}
	switch m.status(vm) {
	case "skip":
		return false
	case "blocked":
		raw, err := json.Marshal(vm)
		if err != nil {
			return false
		}
		var n NwVM
		if readJSON(raw, &n) != nil {
			return false
		}
		return nwDecryptable(n) || nwRdmOnly(n)
	}
	return true
}
