package screens

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// vmInv is the inventory (#vmInv): at the left the four views with their
// icons, the view's name, the filter and the tree (renderVmInvTree); at
// the right the selected object's page (renderVmDrawer) with Back, its
// kind, icon, title, meta line and tabs, the tab's body and the Tasks
// column (vmRenderObjTasks). Every name links to its own page; Back walks
// back through the pages opened.
type vmInv struct {
	ui.Box
	s *VmPlatforms

	// The selection's bulk row and panel drawer (disc_vmbulk.go).
	pickByW, waveSel *ui.Select
	bulkOpen         string
	bulkClose        func()
	bulkBody         *ui.Box
	pf               *PreflightPanel
	pfKey            string
	titleRoles       *ui.Box

	// placeKey is the connection whose place is shown (disc_vmplace.go).
	placeKey string
	placed   vmInvPlace

	view    string
	opened  map[string]bool
	showAll map[string]bool
	stack   []vmRef
	objTab  map[string]string
	q       string
	filter  string
	curTab  string
	cache   *vmInvNode
	cacheK  string
	rows    []ui.TreeRow
	byID    map[string]*vmInvNode
	hidden  int

	nav      *ui.Box
	views    *dxStrip
	viewName *ui.Label
	find     *ui.TextField
	tree     *ui.Tree
	note     *ui.Label

	back   *vmBackW
	kindL  *ui.Label
	icon   *dxKindIcon
	title  *ui.Label
	meta   *ui.Box
	tabs   *dxStrip
	body   *ui.Box
	scroll *ui.Scroll
	main   *ui.Box
	tasks  *ui.TaskList
	page   *ui.Box
	wrap   *ui.Box // the body beside, or in a narrow window above, its Tasks

	// The readiness list (#vmListPanel).
	list   *ui.Box
	vmList *ui.List
	// ackAt is where each row draws Acknowledge.
	ackAt    map[string]ui.Rect
	search   *ui.TextField
	listNote *ui.Label
	ackAll   *ui.Button
	// openRep, saveRep and openDir show only once there is something to open.
	openRep, saveRep, openDir *ui.Button
	selN                      *ui.Label
	matchAll                  *ui.Button
	clearSel                  *ui.Button
	listMsg                   *ui.Label
	hiddenW                   *ui.Box
	movedW                    *ui.Box
	ids                       []string
	matches                   []string
	byVM                      map[string]jv
}

// vmInvNode is one node of a view's tree (vmInvNode).
type vmInvNode struct {
	id, label, kind, dot, title, search string
	ref                                 vmRef
	off                                 bool
	kids                                []*vmInvNode
	vm                                  jv
}

var vmInvViews = [][3]string{{"hosts", "Hosts", "host"}, {"vms", "VMs", "vm"}, {"storage", "Storage", "datastore"}, {"network", "Networking", "network"}}
var vmInvTips = map[string]string{"hosts": "Hosts and clusters", "vms": "VMs and templates, by folder", "storage": "Datastores, volumes and Cluster Shared Volumes", "network": "Switches, port groups and VLANs"}
var vmInvViewNames = map[string]string{"hosts": "Hosts and clusters", "vms": "VMs and templates", "storage": "Storage", "network": "Networking"}

const (
	vmInvChildLimit = 200
	vmInvLimit      = 800
)

func newVmInv(s *VmPlatforms) *vmInv {
	v := &vmInv{s: s, view: "hosts", opened: map[string]bool{"root": true}, showAll: map[string]bool{}, objTab: map[string]string{}, byID: map[string]*vmInvNode{}}
	v.Axis = ui.AxisRow
	v.Align = ui.AlignStretch

	v.views = newDxStrip(true, func(id string) {
		v.view = id
		v.draw()
		v.s.relayout()
	})
	v.views.Tint = true
	for _, it := range vmInvViews {
		v.views.Items = append(v.views.Items, dxStripItem{ID: it[0], Label: it[1], Icon: it[2], Tip: vmInvTips[it[0]]})
	}
	v.viewName = vmText("", 11, ui.WeightBold, ui.ToneMuted)
	v.viewName.Upper, v.viewName.Spacing = true, 0.44
	vn := ui.VBox(0, v.viewName)
	vn.Style.Padding = ui.Insets{Top: 8, Right: 8, Left: 8}
	v.find = ui.NewTextField("Filter by name, guest OS or IP", func(t string) { v.q = strings.ToLower(strings.TrimSpace(t)); v.draw() })
	v.find.Clear = true
	fbox := ui.VBox(0, v.find)
	fbox.StyleFn = treeFilterPad
	v.tree = ui.NewTree(func() []ui.TreeRow { return v.rows })
	v.tree.Label = "Inventory"
	v.tree.OnSelect = func(id string) {
		if n := v.byID[id]; n != nil {
			cur := v.current()
			if !cur.eq(n.ref) {
				v.openRef(n.ref, "", false)
			}
		}
	}
	v.tree.OnContext = func(id string, at ui.Point) {
		if n := v.byID[id]; n != nil && v.s.ctx != nil {
			treeMenu(v.s.ctx, at, n.label, func() []rowAct {
				// In the page's own order: Write report… stands first.
				_, data, ok := v.m().resolve(v.current())
				if !ok {
					return nil
				}
				var out, first []rowAct
				for _, a := range v.actions(v.current(), data) {
					if a.sel || a.fn == nil {
						continue
					}
					ra := rowAct{label: a.label, tip: a.tip, off: a.disabled, first: a.primary, target: a.data, run: a.fn}
					if a.label == "Write report…" {
						first = append(first, ra)
					} else {
						out = append(out, ra)
					}
				}
				return append(first, out...)
			}, v.s.Consoles)
		}
	}
	v.tree.OnToggle = func(id string) {
		if n := v.byID[id]; n != nil && len(n.kids) > 0 {
			v.opened[id] = !v.opened[id]
			v.draw()
		}
	}
	v.tree.OnMore = func(id string) {
		v.showAll[strings.TrimPrefix(id, "more:")] = true
		v.draw()
	}
	v.note = discHelp("")
	v.note.Hidden = true
	nb := ui.VBox(0, v.note)
	nb.Style.Padding = ui.Insets{Right: 8, Bottom: 6, Left: 8}
	v.nav = ui.VBox(0, v.views, vn, fbox, v.tree, nb)
	v.nav.StyleFn = func(x *ui.Ctx) ui.Style {
		n := narrowInv(x)
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e0e6ee"), ui.TwinFill), BorderSides: ui.Sides(false, !n, n, false)}
	}

	v.back = newBackPill(func() { v.goBack() })
	v.titleRoles = ui.HBox(3)
	v.titleRoles.Hidden = true
	v.tabs = newDxStrip(false, func(id string) { v.showTab(id) })
	head := newObjHead(v.back, v.tabs).with(v.titleRoles, nil)
	v.kindL, v.icon, v.title, v.meta = head.kind, head.icon, head.name, head.meta
	v.body = ui.VBox(10)
	v.body.StyleFn = vmDetailPad
	v.scroll = ui.NewScroll(v.body)
	v.scroll.ID, v.tree.ID = vmScrollIDs[1], vmScrollIDs[0]
	v.main = ui.VBox(0, v.scroll)
	v.main.Grow, v.main.Shrink = 1, true
	v.tasks = &ui.TaskList{Page: true, Flow: true}
	v.tasks.ID = "vm-tasks"
	v.wrap = ui.HBox(0, v.main, v.tasks)
	v.wrap.Align = ui.AlignStretch
	v.wrap.Grow = 1
	v.page = ui.VBox(0, head, v.wrap)
	v.page.Grow, v.page.Shrink = 1, true
	v.Children = []ui.Widget{v.nav, v.page}
	v.buildList()
	return v
}

func (v *vmInv) m() *vmModel { return v.s.m }

func (v *vmInv) current() vmRef {
	if len(v.stack) == 0 {
		return vmRef{kind: "root"}
	}
	return v.stack[len(v.stack)-1]
}

// refresh redraws the tree, the list and the page; fresh opens a newly
// read inventory at its top (vmInvDefaults).
func (v *vmInv) refresh(fresh bool) {
	v.cache = nil
	if fresh {
		v.snapshot()
		v.defaults()
		v.placeKey = vmInvPlaceKey(v.m().inv)
		top := [2]float64{}
		if back := v.placeOf(v.placeKey); back != nil {
			v.applyPlace(back)
			top = [2]float64{back.TreeTop, back.PageTop}
		}
		v.tree.SetScrollTop(top[0])
		v.scroll.Offset = top[1]
	}
	v.renderList()
	v.draw()
}

// defaults is vmInvDefaults: the first levels open.
func (v *vmInv) defaults() {
	v.opened, v.showAll, v.stack, v.objTab, v.q = map[string]bool{"root": true}, map[string]bool{}, []vmRef{{kind: "root"}}, map[string]string{}, ""
	v.find.SetValue("")
	m := v.m()
	if m.inv == nil {
		return
	}
	rel := m.relations()
	few := len(rel.hosts) <= 4
	for _, dc := range m.datacenters() {
		v.opened["dc:"+dc] = true
	}
	for _, c := range rel.clusters {
		if c.cluster != nil {
			v.opened["cl:"+c.key] = true
		}
		if few {
			for _, h := range c.hosts {
				v.opened["h:"+h.key] = true
			}
		}
	}
	for _, n := range rel.networks {
		if n.net.s("switch") != "" {
			v.opened["sw:"+vmKey(n.net.s("datacenter"), n.net.s("switch"))] = true
		}
	}
	folders := map[string]bool{}
	for _, vm := range m.vms() {
		if vm.s("folder") != "" {
			folders[vmKey(vm.s("datacenter"), vm.s("folder"))] = true
		}
	}
	if len(folders) <= 5 {
		for k := range folders {
			v.opened["f:"+k] = true
		}
	}
}

func (v *vmInv) vmNode(vm jv) *vmInvNode {
	m := v.m()
	r := m.readiness(vm)
	kind := "vm"
	p := "Power " + strings.ToLower(vmPower(vm))
	if vmPower(vm) == "" {
		p = "Power unknown"
	}
	if vm.b("template") {
		kind, p = "template", "Template"
	}
	return &vmInvNode{id: "vm:" + vm.s("id"), ref: vmRef{kind: "vm", id: vm.s("id")}, label: vm.s("name"), kind: kind, dot: r.s("status"), off: vm.s("powerState") != "poweredOn",
		title: vm.s("name") + " · " + p + " · " + vmStatusLabel(r.s("status")), search: strings.ToLower(strings.Join([]string{vm.s("name"), vm.s("guestHostName"), vm.s("ipAddress"), vm.s("guestOsRunning"), vm.s("guestOs")}, " ")), vm: vm}
}

func vmNodeOf(id string, ref vmRef, label, kind, title string) *vmInvNode {
	return &vmInvNode{id: id, ref: ref, label: label, kind: kind, title: title, search: strings.ToLower(label)}
}

// build is vmInvBuild: a view's tree, once per inventory and target.
func (v *vmInv) build(view string) *vmInvNode {
	m := v.m()
	key := view + "|" + m.tgt()
	if v.cache != nil && v.cacheK == key {
		return v.cache
	}
	inv := m.inv
	rel := m.relations()
	skip := m.skipDC()
	w := m.words()
	root := vmNodeOf("root", vmRef{kind: "root"}, inv.s("server"), "root", vmJoin([]string{inv.s("server"), inv.s("serverType"), inv.s("product")}, " · "))
	if root.label == "" {
		root.label = "Inventory"
	}
	parents := map[string]*vmInvNode{}
	if !skip {
		for _, dc := range m.datacenters() {
			l := dc
			if l == "" {
				l = "Datacenter"
			}
			n := vmNodeOf("dc:"+dc, vmRef{kind: "datacenter", key: dc}, l, "datacenter", "")
			parents[dc] = n
			root.kids = append(root.kids, n)
		}
	}
	dcOf := func(dc string) *vmInvNode {
		if skip {
			return root
		}
		if p := parents[dc]; p != nil {
			return p
		}
		return root
	}
	switch view {
	case "hosts":
		for _, c := range rel.clusters {
			holder := dcOf(c.hosts[0].h.s("datacenter"))
			if c.cluster != nil {
				cn := vmNodeOf("cl:"+c.key, vmRef{kind: "cluster", key: c.key}, c.name, "cluster", c.name+" · "+vmPlural(len(c.hosts), "host")+", "+vmPlural(c.vms, "VM"))
				holder.kids = append(holder.kids, cn)
				holder = cn
			}
			for _, h := range c.hosts {
				bad := h.h.b("maintenance") || h.h.s("connectionState") != "" && h.h.s("connectionState") != "connected"
				n := vmNodeOf("h:"+h.key, vmRef{kind: "host", key: h.key}, h.h.s("name"), "host", h.h.s("name")+" · "+vmHostState(h.h)+" · "+vmPlural(len(h.vms), "VM"))
				if bad {
					n.dot, n.off = "review", true
				}
				for _, vm := range h.vms {
					n.kids = append(n.kids, v.vmNode(vm))
				}
				holder.kids = append(holder.kids, n)
			}
		}
		for _, vm := range rel.unplaced {
			p := dcOf(vm.s("datacenter"))
			p.kids = append(p.kids, v.vmNode(vm))
		}
	case "vms":
		folders := map[string]*vmInvNode{}
		fParent := map[string]*vmInvNode{}
		var fOrder []string
		type loose struct {
			p    *vmInvNode
			list []*vmInvNode
		}
		looseBy := map[string]*loose{}
		var looseOrder []string
		vms := append([]jv{}, m.vms()...)
		sort.SliceStable(vms, func(i, j int) bool { return vmByName(vms[i], vms[j]) })
		for _, vm := range vms {
			p := dcOf(vm.s("datacenter"))
			if f := vm.s("folder"); f != "" {
				k := vmKey(vm.s("datacenter"), f)
				fn := folders[k]
				if fn == nil {
					fn = vmNodeOf("f:"+k, vmRef{kind: "folder", key: k}, f, "folder", "")
					folders[k], fParent[k] = fn, p
					fOrder = append(fOrder, k)
				}
				fn.kids = append(fn.kids, v.vmNode(vm))
				continue
			}
			l := looseBy[p.id]
			if l == nil {
				l = &loose{p: p}
				looseBy[p.id] = l
				looseOrder = append(looseOrder, p.id)
			}
			l.list = append(l.list, v.vmNode(vm))
		}
		sort.SliceStable(fOrder, func(i, j int) bool {
			return strings.ToLower(folders[fOrder[i]].label) < strings.ToLower(folders[fOrder[j]].label)
		})
		for _, k := range fOrder {
			fParent[k].kids = append(fParent[k].kids, folders[k])
		}
		for _, id := range looseOrder {
			l := looseBy[id]
			l.p.kids = append(l.p.kids, l.list...)
		}
	case "storage":
		for _, n := range rel.datastores {
			d := n.ds
			node := vmNodeOf("ds:"+n.key, vmRef{kind: "datastore", key: n.key}, d.s("name"), "datastore",
				d.s("name")+" · "+vmJoin([]string{d.s("type"), formatBytesShort(d.n("freeBytes")) + " free of " + formatBytesShort(d.n("capacityBytes")), vmPlural(n.vmCount, "VM")}, " · "))
			if a, ok := d["accessible"].(bool); ok && !a {
				node.dot = "blocked"
			}
			for _, vm := range vmDiskVMs(n.disks) {
				node.kids = append(node.kids, v.vmNode(vm))
			}
			p := dcOf(d.s("datacenter"))
			p.kids = append(p.kids, node)
		}
	default:
		switches := map[string]*vmInvNode{}
		var swOrder []string
		swParent := map[string]*vmInvNode{}
		for _, n := range rel.networks {
			x := n.net
			p := dcOf(x.s("datacenter"))
			vlan := ""
			if x.s("vlan") != "" && x.s("vlan") != "None" {
				vlan = "VLAN " + x.s("vlan")
			}
			node := vmNodeOf("net:"+n.key, vmRef{kind: "network", key: n.key}, x.s("name"), "network", vmJoin([]string{x.s("name"), vlan, x.s("kind"), vmPlural(n.vmCount, "VM")}, " · "))
			node.search = strings.ToLower(x.s("name") + " " + x.s("vlan"))
			for _, vm := range vmNicVMs(n.nics) {
				node.kids = append(node.kids, v.vmNode(vm))
			}
			if x.s("switch") == "" {
				p.kids = append(p.kids, node)
				continue
			}
			k := vmKey(x.s("datacenter"), x.s("switch"))
			sw := switches[k]
			if sw == nil {
				kind := x.s("kind")
				if kind == "" {
					kind = "switch"
				}
				sw = vmNodeOf("sw:"+k, vmRef{kind: "switch", key: k}, x.s("switch"), "switch", x.s("switch")+" · "+kind)
				switches[k], swParent[k] = sw, p
				swOrder = append(swOrder, k)
				p.kids = append(p.kids, sw)
			}
			sw.kids = append(sw.kids, node)
		}
		// A Hyper-V switch without VLANs is one network: show it once.
		for _, k := range swOrder {
			sw := switches[k]
			if len(sw.kids) == 1 && sw.kids[0].label == sw.label {
				p := swParent[k]
				for i, c := range p.kids {
					if c == sw {
						p.kids[i] = sw.kids[0]
					}
				}
			}
		}
	}
	_ = w
	v.cache, v.cacheK = root, key
	return root
}

// find is vmInvFind: the path from the top to ref.
func vmInvFind(n *vmInvNode, ref vmRef, path []*vmInvNode) []*vmInvNode {
	path = append(path, n)
	if n.ref.eq(ref) {
		return path
	}
	for _, c := range n.kids {
		if p := vmInvFind(c, ref, append([]*vmInvNode{}, path...)); p != nil {
			return p
		}
	}
	return nil
}

// reveal is vmInvReveal: switches to the view ref lives in and opens its
// parents.
func (v *vmInv) reveal(ref vmRef) {
	if v.m().inv == nil {
		return
	}
	prefer := map[string]string{"host": "hosts", "cluster": "hosts", "datastore": "storage", "network": "network", "switch": "network", "folder": "vms"}[ref.kind]
	path := vmInvFind(v.build(v.view), ref, nil)
	if path == nil && prefer != "" && prefer != v.view {
		v.view = prefer
		path = vmInvFind(v.build(v.view), ref, nil)
	}
	if path != nil {
		for _, n := range path[:len(path)-1] {
			v.opened[n.id] = true
		}
		if len(path) > 1 {
			parent, last := path[len(path)-2], path[len(path)-1]
			for i, k := range parent.kids {
				if k == last && i >= vmInvChildLimit {
					v.showAll[parent.id] = true
				}
			}
		}
	}
}

// drawTree is renderVmInvTree.
func (v *vmInv) drawTree() {
	v.views.Active = v.view
	name := vmInvViewNames[v.view]
	if v.m().hv() && v.view == "storage" {
		name += ": volumes, CSVs and shares"
	} else if v.m().hv() && v.view == "network" {
		name += ": virtual switches"
	}
	v.viewName.Text = name
	v.rows, v.byID, v.hidden = v.rows[:0], map[string]*vmInvNode{}, 0
	discSay(v.note, "")
	if v.m().inv == nil {
		return
	}
	root := v.build(v.view)
	var keep map[string]string
	if v.q != "" {
		keep = map[string]string{}
		var mark func(n *vmInvNode) bool
		mark = func(n *vmInvNode) bool {
			hit := strings.Contains(n.search, v.q)
			any := false
			for _, c := range n.kids {
				if mark(c) {
					any = true
				}
			}
			if any {
				keep[n.id] = "path"
			} else if hit {
				keep[n.id] = "hit"
			}
			return hit || any
		}
		mark(root)
	}
	cur := v.current()
	drawn := 0
	var draw func(n *vmInvNode, level int)
	draw = func(n *vmInvNode, level int) {
		if keep != nil && keep[n.id] == "" {
			return
		}
		if drawn >= vmInvLimit {
			v.hidden++
			return
		}
		drawn++
		open := len(n.kids) > 0 && (v.opened[n.id] || keep != nil && keep[n.id] == "path")
		row := ui.TreeRow{ID: n.id, Level: level, Label: n.label, Icon: n.kind, HasKids: len(n.kids) > 0, Open: open, Off: n.off, Dot: n.dot, Tooltip: n.title}
		if n.vm != nil {
			row.Roles = rolesOfVM(n.vm).roles()
		}
		if n.dot != "" {
			row.Warn = true
		}
		if len(n.kids) > 0 {
			row.Right = formatCount(len(n.kids))
		}
		v.rows = append(v.rows, row)
		v.byID[n.id] = n
		if n.ref.eq(cur) {
			v.tree.Selected = n.id
		}
		if !open {
			return
		}
		limit := len(n.kids)
		if !v.showAll[n.id] && keep == nil && limit > vmInvChildLimit {
			limit = vmInvChildLimit
		}
		for _, c := range n.kids[:limit] {
			draw(c, level+1)
		}
		if limit < len(n.kids) {
			v.rows = append(v.rows, ui.TreeRow{ID: "more:" + n.id, Level: level + 1, Label: "Show all " + formatCount(len(n.kids)), More: true})
		}
	}
	draw(root, 1)
	if v.q != "" && drawn == 0 {
		v.rows = append(v.rows, ui.TreeRow{ID: "none", Level: 1, Label: "Nothing matches.", Note: true})
	}
	if v.hidden > 0 {
		discSay(v.note, "Showing the first "+formatCount(vmInvLimit)+" items. Type more of a name to narrow the tree.")
	}
}

// draw is renderVmInvTree and renderVmDrawer.
func (v *vmInv) draw() {
	v.drawTree()
	v.drawPage()
	v.snapshot()
}

// openRef is vmOpenDrawer.
func (v *vmInv) openRef(ref vmRef, tab string, reveal bool) {
	if len(v.stack) == 0 {
		v.stack = []vmRef{{kind: "root"}}
	}
	if !v.current().eq(ref) {
		v.stack = append(v.stack, ref)
	}
	if len(v.stack) > 30 {
		v.stack = append(v.stack[:1], v.stack[2:]...)
	}
	if tab != "" {
		v.objTab[v.tabKey(ref)] = tab
	}
	if reveal {
		v.reveal(ref)
	}
	if v.scroll != nil {
		v.scroll.Offset = 0
	}
	v.draw()
	v.s.relayout()
}

// openRoot leaves the page that is open for the inventory's own.
func (v *vmInv) openRoot() {
	v.stack = nil
	v.openRef(vmRef{kind: "root"}, "", true)
}

func vmTabKey(ref vmRef) string { return ref.kind }

// tabKey keeps Move VMs' own last tab of a VM.
func (v *vmInv) tabKey(ref vmRef) string {
	if v.s.moving && ref.kind == "vm" {
		return "vm-move"
	}
	return vmTabKey(ref)
}

func (v *vmInv) goBack() {
	if len(v.stack) > 1 {
		v.stack = v.stack[:len(v.stack)-1]
		v.reveal(v.current())
		v.scroll.Offset = 0
		v.draw()
		v.s.relayout()
	}
}

// showTab is vmShowTab.
func (v *vmInv) showTab(id string) {
	v.objTab[v.tabKey(v.current())] = id
	v.scroll.Offset = 0
	v.drawPage()
	v.snapshot()
	v.s.relayout()
}

// drawPage is renderVmDrawer.
func (v *vmInv) drawPage() {
	m := v.m()
	v.s.liveBegin()
	defer v.s.liveSync()
	if m.inv == nil {
		v.stack = nil
		v.body.Children = nil
		v.tabs.Items = nil
		v.title.Text, v.kindL.Text = "", ""
		v.meta.Children = nil
		v.tasks.Primary, v.tasks.Groups, v.tasks.Danger = nil, nil, nil
		v.tasks.Hidden = true
		return
	}
	if len(v.stack) == 0 {
		v.stack = []vmRef{{kind: "root"}}
	}
	var title string
	var data any
	for len(v.stack) > 0 {
		t, d, ok := m.resolve(v.current())
		if ok {
			title, data = t, d
			break
		}
		v.stack = v.stack[:len(v.stack)-1]
	}
	if len(v.stack) == 0 {
		v.stack = []vmRef{{kind: "root"}}
		title, data, _ = m.resolve(v.stack[0])
	}
	ref := v.current()
	kind := ref.kind
	if ref.kind == "vm" && data.(jv).b("template") {
		kind = "template"
	}
	v.kindL.Text = m.kindLabel(ref, data)
	v.title.Text = title
	// The role badges beside a VM's name (roleAfter(dt, data, true)).
	v.titleRoles.Children, v.titleRoles.Hidden = nil, true
	if ref.kind == "vm" {
		if b := vmRoleBadges(data.(jv), true); b != nil {
			v.titleRoles.Children, v.titleRoles.Hidden = b.Children, false
		}
	}
	v.icon.Kind = kind
	v.back.Hidden = len(v.stack) < 2
	if len(v.stack) >= 2 {
		pt, _, _ := m.resolve(v.stack[len(v.stack)-2])
		v.back.Text = "‹ " + pt
		v.back.Tooltip = "Back to " + pt
	}
	v.meta.Children = v.s.pg.meta(ref, data)
	v.meta.Hidden = len(v.meta.Children) == 0
	tabs := v.s.pg.tabs(ref, data)
	want := v.objTab[v.tabKey(ref)]
	tab := tabs[0]
	for _, t := range tabs {
		if t.id == want {
			tab = t
		}
	}
	v.curTab = tab.id
	v.tabs.Items = v.tabs.Items[:0]
	for _, t := range tabs {
		it := dxStripItem{ID: t.id, Label: t.label}
		if t.hasCount {
			it.Count = formatCount(t.count)
		}
		v.tabs.Items = append(v.tabs.Items, it)
	}
	v.tabs.Active = tab.id
	// The readiness list scrolls in its own rows with its header pinned;
	// every other tab scrolls as one page.
	if ref.kind == "root" && tab.id == "vms" {
		v.main.Children = []ui.Widget{v.list}
		v.renderList()
	} else {
		v.body.Children = tab.draw()
		v.main.Children = []ui.Widget{v.scroll}
	}
	v.renderTasks(ref, data)
}

// ---- The Tasks column (vmObjActions, vmRenderObjTasks).

type vmAct struct {
	label, tip, group string
	primary           bool
	disabled          bool
	sel               bool
	fn                func()
	// order sorts a Move VMs task (data-dp-order, 50 when not set);
	// danger puts it under the Tasks' red actions.
	order  int
	danger bool
	// data is the console's VM, for the right-click menu.
	data any
}

func (v *vmInv) actions(ref vmRef, data any) []vmAct {
	s, m := v.s, v.m()
	var out []vmAct
	add := func(a vmAct) { out = append(out, a) }
	if ref.kind == "vm" {
		vm := data.(jv)
		r := m.readiness(vm)
		movable := r.s("status") != "skip" && !vm.b("template")
		for _, a := range v.vmPageActs(vm) {
			add(a)
		}
		if !s.moving && v.curTab != "readiness" {
			add(vmAct{label: "Check readiness", tip: "Everything to fix before moving " + vm.s("name") + " to " + vmTargetName(m.tgt()), group: "This VM", fn: func() { v.showTab("readiness") }})
		}
		if !s.moving && movable && s.MigrateVMs != nil {
			id := vm.s("id")
			add(vmAct{label: "Migrate in New migration", tip: "Open New migration with " + vm.s("name") + " ticked", group: "This VM", fn: func() { s.MigrateVMs([]string{id}) }})
		}
		if !s.moving && movable && s.MoveVMs != nil {
			id := vm.s("id")
			add(vmAct{label: "Move this VM", tip: "Prepare, copy and cut over " + vm.s("name") + " in Build & Move, Move VMs", group: "Next step", primary: true, fn: func() { s.MoveVMs(id) }})
		}
		if s.moving {
			for _, a := range v.moveActs(vm) {
				add(a)
			}
		}
		// Set its wave: Plan and runbook with this VM, when the plan has it.
		if s.SetWave != nil && m.planEntry(vm.s("id")) != nil {
			id := vm.s("id")
			add(vmAct{label: "Set its wave", tip: "Open this VM in Plan and runbook", group: "This VM", fn: func() { s.SetWave(id) }})
		}
		for _, a := range v.vaActs(vm) {
			add(a)
		}
	} else if s.moving {
		// Move VMs has no Migrate… of a whole object.
	} else if ref.kind == "root" || ref.kind == "datacenter" || ref.kind == "cluster" || ref.kind == "host" || ref.kind == "folder" || ref.kind == "datastore" || ref.kind == "network" {
		var ids []string
		for _, vm := range m.scope(ref, data).vms {
			ids = append(ids, vm.s("id"))
		}
		var scoped []string
		for _, id := range m.groupPick(ids) {
			if m.pickable(m.find(id)) {
				scoped = append(scoped, id)
			}
		}
		if len(scoped) > 0 && s.MigrateVMs != nil {
			add(vmAct{label: "Migrate " + vmPlural(len(scoped), "VM") + "…", tip: "Open New migration with the VMs here ticked (system VMs and VMs already moved are left out)", group: "Next step", primary: true, fn: func() { s.MigrateVMs(scoped) }})
		}
	}
	if ref.kind == "root" {
		st := s.st
		rep := func(label, tip, kind string, have bool) {
			if have {
				add(vmAct{label: label, tip: tip, group: "Reports", fn: func() { s.openKind(kind) }})
			}
		}
		rep("Readiness report", "Interactive HTML: readiness of every VM for each target, issues with their fixes, and the whole inventory", "vmwarereport", st.s("reportPath") != "")
		rep("Discovery report", "Interactive HTML opening at the hosts: hardware, BIOS, network, storage, services, software packages and alarms", "vmwarediscovery", st.s("discoveryPath") != "")
		rep("Report in Word", "The same report as a Word document with clickable contents and links between hosts, VMs and issues", "vmwarereportdocx", st.s("reportDocxPath") != "")
		rep("Report as PDF", "The same report as a PDF with bookmarks, page numbers and links", "vmwarereportpdf", st.s("reportPdfPath") != "")
		if items := s.reportCopies(); len(items) > 0 {
			add(vmAct{label: "Save a copy…", tip: "Save a copy of the readiness and discovery reports (web page, Word or PDF) where you choose", group: "Reports", fn: func() { s.openSaveCopies(items) }})
		}
	}
	if s.moving {
		return out
	}
	add(vmAct{label: "Write report…", tip: "Export the selected object and its inventory", group: "More", fn: func() { s.openTreeReport(ref, data) }})
	return out
}

var vmTaskRank = map[string]int{"Move": 0, "Prepare": 1, "Next step": 2, "This VM": 3, "Reports": 4, "Actions": 5, "More": 6}

// vmOrderActs drops a label shown already and sorts by order, as the page's
// Tasks do once one of them names its place.
func vmOrderActs(acts []vmAct) []vmAct {
	seen, out, any := map[string]bool{}, []vmAct{}, false
	for _, a := range acts {
		k := strings.ToLower(a.label)
		if seen[k] {
			continue
		}
		seen[k] = true
		a.danger = a.danger || vmDestructive.MatchString(a.label)
		any = any || a.order != 0
		if a.order == 0 {
			a.order = 50
		}
		out = append(out, a)
	}
	if any {
		sort.SliceStable(out, func(i, j int) bool { return out[i].order < out[j].order })
	}
	return out
}

func (v *vmInv) renderTasks(ref vmRef, data any) {
	acts := v.actions(ref, data)
	if ref.kind == "root" && v.curTab == "vms" {
		acts = append(v.selActions(), acts...)
	}
	if v.s.moving && v.curTab == "move" && v.s.mv != nil {
		acts = append(acts, v.s.mv.tasks()...)
	}
	if v.s.moving {
		acts = vmOrderActs(acts)
	}
	t := v.tasks
	t.Head, t.Primary, t.Groups, t.Danger = "Tasks", nil, nil, nil
	t.Hidden = len(acts) == 0
	anySel := false
	for _, a := range acts {
		anySel = anySel || a.sel
	}
	// dpPickPrimaryTask: an enabled primary in Next step, then any enabled
	// primary, then any enabled Next step, then a disabled primary.
	pick := -1
	if !anySel {
		for _, ok := range []func(a vmAct) bool{
			func(a vmAct) bool { return a.primary && a.group == "Next step" && !a.disabled },
			func(a vmAct) bool { return a.primary && !a.disabled },
			func(a vmAct) bool { return a.group == "Next step" && !a.disabled },
			func(a vmAct) bool { return a.primary },
		} {
			for i, a := range acts {
				if pick < 0 && !a.danger && ok(a) {
					pick = i
				}
			}
		}
	}
	task := func(a vmAct) *ui.Task {
		return &ui.Task{Text: a.label, Tooltip: a.tip, Disabled: a.disabled, OnClick: a.fn, Sel: a.sel, Data: a.data}
	}
	var order []string
	by := map[string][]*ui.Task{}
	for i, a := range acts {
		if a.danger {
			t.Danger = append(t.Danger, task(a))
			continue
		}
		if i == pick {
			t.Primary = task(a)
			continue
		}
		if _, ok := by[a.group]; !ok {
			order = append(order, a.group)
		}
		by[a.group] = append(by[a.group], task(a))
	}
	sel := map[string]bool{}
	for _, a := range acts {
		if a.sel {
			sel[a.group] = true
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		si, sj := sel[order[i]], sel[order[j]]
		if si != sj {
			return si
		}
		ri, ok := vmTaskRank[order[i]]
		if !ok {
			ri = 5
		}
		rj, ok := vmTaskRank[order[j]]
		if !ok {
			rj = 5
		}
		return ri < rj
	})
	for _, g := range order {
		name := g
		if len(order) == 1 && !sel[g] {
			name = ""
		}
		t.Groups = append(t.Groups, ui.TaskGroup{Name: name, Tasks: by[g]})
	}
}

// narrowInv is @media(max-width:900px): the tree stands above the page, and
// stackedTasks @media(max-width:960px): the Tasks stand under it.
const tightList = 620.0 // the VMs list narrows its columns below this

func narrowInv(x *ui.Ctx) bool    { return x.ViewW() <= 900 }
func stackedTasks(x *ui.Ctx) bool { return x.ViewW() <= 960 }

func (v *vmInv) Layout(x *ui.Ctx, r ui.Rect) {
	v.Bounds = r
	v.widths(x, r.W)
	v.place(x, r, true)
}

// widths sets the tree's and the Tasks' width in a frame w wide.
func (v *vmInv) widths(x *ui.Ctx, frame float64) {
	// minmax(200px, clamp(264px, 16vw, 400px)).
	w := 0.16 * x.ViewW()
	if w < 264 {
		w = 264
	}
	if w > 400 {
		w = 400
	}
	if w > frame/2 {
		w = frame / 2
	}
	if w < 200 {
		w = 200
	}
	// In a window of 1024 px the tree gives the list what it can spare.
	if x.ViewW() <= 1100 {
		w = math.Min(w, 242)
	}
	if narrowInv(x) {
		w = frame - 2
	}
	v.nav.FixedW = w
	for _, b := range []*ui.Button{v.matchAll, v.clearSel} { // .vm-bulk-row's smaller buttons
		b.FontSize, b.PadX = x.FzSize(12, 10.5), 10*x.Sp()
	}
	// .vm-obj-tasks: clamp(185px, 18vw, 245px).
	tw := 0.18 * x.ViewW()
	if tw < 185 {
		tw = 185
	}
	if tw > 245 {
		tw = 245
	}
	v.tasks.FixedW, v.tasks.FixedH, v.wrap.Axis = tw, 0, ui.AxisRow
	if stackedTasks(x) {
		v.tasks.FixedW, v.wrap.Axis = 0, ui.AxisColumn
	}
}

func (v *vmInv) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	v.widths(x, avail.W)
	return ui.Size{W: avail.W, H: v.place(x, ui.Rect{W: avail.W}, false)}
}

// place is the grid of .vm-inv: as tall as the page or the tree needs, and
// 520 px at least. The card around it scrolls; the tree and the Tasks stay
// in view meanwhile (position:sticky), each no taller than the window.
func (v *vmInv) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	full := r.W
	r.W -= 2
	least, win := 520*x.Fz(), x.WindowSize().H
	port := v.s.scroll.Bounds
	inf := math.Inf(1)
	narrow, under := narrowInv(x), stackedTasks(x)
	nav := v.nav.Measure(x, ui.Size{W: v.nav.FixedW, H: inf}).H - v.tree.Measure(x, ui.Size{H: inf}).H
	pageW, beside := r.W-v.nav.FixedW, nav
	if narrow {
		nav, pageW = math.Min(300, nav+math.Min(200, v.tree.NaturalH(x))), r.W
		beside = 0
	} else {
		nav = math.Max(least, math.Min(nav+v.tree.NaturalH(x), win-120))
		beside = nav
	}
	head := v.page.Children[0].Measure(x, ui.Size{W: pageW, H: inf}).H
	tasks := 0.0
	w := pageW
	if !v.tasks.Hidden && under {
		tasks = math.Ceil(v.tasks.NaturalH(pageW) + 0.5)
		v.tasks.FixedH = tasks
	} else if !v.tasks.Hidden {
		w -= v.tasks.FixedW
		tasks = math.Min(math.Ceil(v.tasks.NaturalH(v.tasks.FixedW)+0.5), win-180)
	}
	h := 0.0
	if len(v.main.Children) > 0 && v.main.Children[0] == ui.Widget(v.list) {
		// The readiness list scrolls in its own rows, so it takes the room
		// in view, and its rows most of that whatever stands above them.
		pad := vmDetailPad(x).Padding
		v.vmList.Tight = w-pad.Left-pad.Right < tightList
		rows := v.vmList.Measure(x, ui.Size{W: w - pad.Left - pad.Right, H: inf}).H
		room := 0.75 * port.H
		if narrow {
			room = port.H - 10
		}
		h = head + math.Ceil(v.list.Measure(x, ui.Size{W: w, H: inf}).H-rows+math.Min(rows, math.Max(room, 120)))
		if !under {
			h = math.Max(h, port.H-10)
		}
	} else {
		h = head + math.Ceil(v.body.Measure(x, ui.Size{W: w, H: inf}).H)
	}
	if under {
		h += tasks
	} else {
		h = math.Max(h, head+tasks)
	}
	if narrow {
		h += nav
	}
	h = math.Max(math.Max(h, least), beside) + 2
	if !lay {
		return h
	}
	r.W = full
	// stick is where a box of height bh stays between top and the bottom.
	stick := func(top, bh float64) float64 {
		return math.Max(top, math.Min(port.Y, r.Bottom()-bh))
	}
	r = r.Inset(ui.Uniform(1))
	if narrow {
		v.nav.Layout(x, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: nav})
		v.page.Layout(x, ui.Rect{X: r.X, Y: r.Y + nav, W: r.W, H: r.H - nav})
		return h
	}
	v.nav.Layout(x, ui.Rect{X: r.X, Y: stick(r.Y, nav), W: v.nav.FixedW, H: nav})
	v.page.Layout(x, ui.Rect{X: r.X + v.nav.FixedW, Y: r.Y, W: r.W - v.nav.FixedW, H: r.H})
	if !v.tasks.Hidden && !under {
		at := v.tasks.Bounds
		at.H = tasks
		at.Y = stick(at.Y, at.H)
		v.tasks.Layout(x, at)
	}
	return h
}

// Paint draws the frame and the nav's fill rounded at the left.
func (v *vmInv) Paint(x *ui.Ctx, c ui.Canvas) {
	if v.tree.ScrollTop() != v.placed.TreeTop || v.scroll.Offset != v.placed.PageTop {
		v.snapshot()
	}
	r := v.Bounds
	bg := x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill)
	c.FillRoundRect(r, 10, bg)
	n := v.nav.Bounds
	fill := x.Theme.Themed(ui.Hex("#f7f9fc"), ui.TwinFill)
	in := ui.Rect{X: n.X, Y: n.Y, W: n.W, H: n.H}
	c.PushClip(r)
	c.FillRoundRect(in, 9, fill)
	if narrowInv(x) {
		c.FillRect(ui.Rect{X: in.X, Y: in.Y + in.H/2, W: in.W, H: in.H / 2}, fill)
	} else {
		c.FillRect(ui.Rect{X: in.X + in.W/2, Y: in.Y, W: in.W / 2, H: in.H}, fill)
	}
	ui.PaintChildren(x, c, &v.Node)
	c.PopClip()
	c.StrokeRoundRect(r, 10, 1, x.Theme.Themed(ui.Hex("#d5dde8"), ui.TwinFill))
}

// ---- The readiness list (#vmListPanel, renderVmTable).

func (v *vmInv) buildList() {
	v.search = ui.NewTextField("Search VMs, guest OS, host or IP", func(string) { v.renderList(); v.s.relayout() })
	v.search.Clear = true
	v.search.FixedW = 253
	v.listNote = vmText("", 12, ui.WeightNormal, ui.ToneMuted)
	v.listNote.Shrink = true
	v.ackAll = ui.SecondaryButton("Acknowledge all to review", "", func() {
		var list []jv
		for _, vm := range v.m().vms() {
			if v.m().status(vm) == "review" {
				list = append(list, vm)
			}
		}
		v.acknowledge(list, true)
	})
	v.ackAll.Tooltip = "Count every Review first VM as ready once you have read its items. Each row has Open again."
	open := ui.SecondaryButton("Open readiness report", "", func() { v.s.openKind("vmwarereport") })
	folder := ui.SecondaryButton("Open folder", "", func() { v.s.openKind("vmwarefolder") })
	save := ui.SecondaryButton("Save a copy…", "", func() {
		if items := v.s.reportCopies(); len(items) > 0 {
			v.s.openSaveCopies(items)
		}
	})
	save.Tooltip = "Save a copy of the readiness and discovery reports (web page, Word or PDF) where you choose"
	v.openRep, v.saveRep, v.openDir = open, save, folder
	bar := ui.HBox(6, v.search, v.listNote, v.ackAll, open, save, folder)
	bar.Align, bar.Wrap, bar.RowGap = ui.AlignCenter, true, 6
	v.selN = inked(vmText("No VMs selected", 12.5, ui.WeightBold, ui.ToneText), "#1b2942")
	v.matchAll = ui.SecondaryButton("Select every VM that matches", "", func() {
		for _, id := range v.m().groupPick(v.matches) {
			v.vmList.Checked[id] = true
		}
		v.picksChanged()
	})
	v.clearSel = ui.SecondaryButton("Clear selection", "", func() {
		v.vmList.Checked = map[string]bool{}
		v.picksChanged()
	})
	v.buildBulk()
	bulk := ui.HBox(8, v.selN, v.pickByW, v.matchAll, v.clearSel, v.waveSel, ui.Spacer())
	bulk.Wrap, bulk.RowGap = true, 8
	bulk.Align = ui.AlignCenter
	v.listMsg = discHelp("")
	v.listMsg.Hidden = true
	v.hiddenW = ui.VBox(6)
	v.movedW = ui.VBox(6)
	v.hiddenW.Hidden, v.movedW.Hidden = true, true

	v.vmList = ui.NewList(v.columns(), func() []string { return v.ids })
	remember(v.vmList, "vmTableBody", func() *Places { return v.s.Places })
	v.vmList.Checks, v.vmList.Checked = true, map[string]bool{}
	v.vmList.RowH, v.vmList.Grow, v.vmList.Dense = 30, 1, true
	v.vmList.Top, v.vmList.Squeeze = true, 0.2
	v.ackAt = map[string]ui.Rect{}
	v.vmList.DarkBack = ui.DarkTwin(ui.Hex("#fbfcfe"), ui.TwinFill)
	v.vmList.OnChecked = func() { v.picksChanged() }
	v.vmList.OnSelect = func(id string) {}
	v.vmList.OnOpen = func(id string) { v.openRef(vmRef{kind: "vm", id: id}, "", true) }
	v.list = ui.VBox(8, bar, bulk, v.hiddenW, v.movedW, v.listMsg, v.vmList)
	if h := v.s.head; h != nil {
		v.list.Children = append(v.list.Children, h.batch)
	}
	v.list.StyleFn = vmDetailPad
	v.list.Grow = 1
}

func (v *vmInv) say(t string, bad bool) {
	v.listMsg.Tone = ui.ToneMuted
	if bad {
		v.listMsg.Tone = ui.ToneBad
	}
	discSay(v.listMsg, t)
}

func (v *vmInv) setFilter(k string) {
	v.filter = k
	v.s.counts.filter = k
	v.renderList()
}

func (v *vmInv) columns() []*ui.ListColumn {
	m := func() *vmModel { return v.m() }
	vm := func(id string) jv { return v.byVM[id] }
	name := &ui.ListColumn{Key: "vm", Title: "VM", Width: 125, Text: func(k string) string { return vm(k).s("name") }}
	name.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		x0 := vm(k)
		f := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold)
		var chips []*ui.Chip
		cw := 0.0
		for _, role := range rolesOfVM(x0).roles() {
			ch := ui.NewRoleBadge(role, false)
			chips = append(chips, ch)
			cw += ch.Measure(x, ui.Size{}).W + 3
		}
		if cw > 0 && cell.W-cw-4 < 40 {
			chips, cw = nil, 0
		}
		if cw > 0 {
			cw++
		}
		lines, h := v.vmList.LinesOf(name, k)
		at := ui.Rect{X: cell.X, Y: cell.Y + (cell.H-h)/2, W: cell.W, H: h}
		n := nameLines(lines, x0.s("name"))
		if n > 1 {
			chips = nil
			for _, t := range lines[:n] {
				ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), at.X, at, t)
				at.Y += h
			}
		} else {
			nm := ui.TextFits(c, f, x0.s("name"), cell.W-cw)
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), cell.X, cell, nm)
			after := cell.X + c.MeasureText(f, nm).W + 4
			for _, ch := range chips {
				sz := ch.Measure(x, ui.Size{})
				ch.Layout(x, ui.Rect{X: after, Y: cell.Y + (cell.H-sz.H)/2, W: sz.W, H: sz.H})
				ch.Paint(x, c)
				after += sz.W + 3
			}
		}
		v.paintSub(x, c, cell, name, k, n)
	}
	// The name stands on the first line, or on two in a small window, and the
	// small text under it.
	name.Weight, name.Wrap, name.WrapText = ui.WeightSemibold, true, func(k string) string { return vm(k).s("name") + under(v.subOf(vm(k))) }
	// A name breaks only at a hyphen: its longest part always fits.
	name.Least = func(x *ui.Ctx) float64 {
		w, f := 0.0, x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold)
		for i, k := range v.ids {
			if i == 100 {
				break
			}
			for _, part := range strings.SplitAfter(vm(k).s("name"), "-") {
				w = math.Max(w, x.Measure(f, part).W+1)
			}
		}
		return math.Min(w, 109)
	}
	power := &ui.ListColumn{Key: "power", Title: "Power", Width: 60, Text: func(k string) string { return vmPower(vm(k)) }}
	os := &ui.ListColumn{Key: "os", Title: "Guest OS", Width: 150, Wrap: true, Text: func(k string) string {
		x := vm(k)
		t := x.s("guestOsRunning")
		if t == "" {
			t = x.s("guestOs")
		}
		if t == "" {
			t = "Unknown"
		}
		return t
	}}
	size := &ui.ListColumn{Key: "size", Title: "Size", Width: 100, Wrap: true, Text: func(k string) string {
		x := vm(k)
		return x.s("cpus") + " vCPU, " + formatBytesShort(x.n("memoryMb")*1048576)
	}, Less: func(a, b string) bool { return vm(a).n("memoryMb") < vm(b).n("memoryMb") }}
	disks := &ui.ListColumn{Key: "disks", Title: "Disks", Width: 70, Wrap: true, Text: func(k string) string {
		x := vm(k)
		t := formatBytesShort(x.n("provisionedBytes"))
		if n := len(x.a("disks")); n > 1 {
			t += fmt.Sprintf(" (%d)", n)
		}
		return t
	}, Less: func(a, b string) bool { return vm(a).n("provisionedBytes") < vm(b).n("provisionedBytes") }}
	rank := map[string]int{"blocked": 0, "review": 1, "ready": 2, "skip": 3}
	ready := &ui.ListColumn{Key: "readiness", Title: "Readiness", Width: 112, Text: func(k string) string { return vmStatusLabel(m().status(vm(k))) },
		Less: func(a, b string) bool { return rank[m().status(vm(a))] < rank[m().status(vm(b))] }}
	ready.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		r := m().readiness(vm(k))
		w := vmChip(r.s("status"))
		if v.vmList.Tight {
			w.minW = 0
		}
		sz := ui.MeasureOf(x, w, ui.Size{W: cell.W, H: cell.H})
		w.Layout(x, ui.Rect{X: cell.X, Y: cell.Y + (cell.H-sz.H)/2, W: sz.W, H: sz.H})
		w.Paint(x, c)
		if r.b("acknowledged") {
			v.paintSub(x, c, cell, ready, k, 1)
		}
	}
	ready.Wrap, ready.WrapText = true, func(k string) string {
		if m().readiness(vm(k)).b("acknowledged") {
			return under("Acknowledged")
		}
		return ""
	}
	ready.Least = func(x *ui.Ctx) float64 {
		w := vmChip("review")
		if v.vmList.Tight {
			w.minW = 0
		}
		return ui.MeasureOf(x, w, ui.Size{W: 300, H: 30}).W
	}
	first := &ui.ListColumn{Key: "fix", Title: "First thing to fix", Width: 260, Text: func(k string) string {
		r := m().readiness(vm(k))
		if r.b("acknowledged") {
			var parts []string
			for _, f := range vmAckNeeded(r) {
				parts = append(parts, f.s("message"))
			}
			return "Review items acknowledged: " + strings.Join(parts, " ")
		}
		return strings.Join(vmTopFinding(r), " ")
	}}
	// Every reason in full, worst first, one under the other, and Acknowledge
	// or Open again below them (vmFindingCell).
	const dot = "• "
	first.Wrap, first.WrapIndent = true, 12
	first.WrapText = func(k string) string {
		t := first.Text(k)
		if r := m().readiness(vm(k)); !r.b("acknowledged") {
			if list := vmTopFinding(r); len(list) > 1 {
				t = dot + strings.Join(list, "\n"+dot)
			}
		}
		if link := v.ackLabel(k); link != "" {
			t += "\n" + link
		}
		return t
	}
	first.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		f, ink := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal), x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText)
		link := v.ackLabel(k)
		lines, h := v.vmList.LinesOf(first, k)
		at := ui.Rect{X: cell.X, Y: cell.Y + (cell.H-h)/2, W: cell.W, H: h}
		listed := len(lines) > 0 && strings.HasPrefix(lines[0], dot)
		for i, t := range lines {
			if link != "" && i == len(lines)-1 {
				lf := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightSemibold)
				spot := ui.Rect{X: at.X, Y: at.Y, W: c.MeasureText(lf, link).W, H: h}
				ui.TextCentered(c, lf, x.Theme.Themed(x.Theme.Primary, ui.TwinText), at.X, at, link)
				ui.RowButton(x, spot)
				v.ackAt[k] = spot
				break
			}
			left := at.X
			if listed {
				if rest, ok := strings.CutPrefix(t, dot); ok {
					ui.TextCentered(c, f, ink, at.X+2, at, "•")
					t = rest
				}
				left += first.WrapIndent
			}
			ui.TextCentered(c, f, ink, left, at, t)
			at.Y += h
		}
	}
	onLink := func(k string, p ui.Point) bool { return v.ackLabel(k) != "" && v.ackAt[k].Contains(p) }
	first.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if !onLink(k, p) {
			return ""
		}
		if v.ackLabel(k) == "Open again" {
			return "Put " + vm(k).s("name") + " back in Review first"
		}
		return "I have reviewed these items for " + vm(k).s("name") + ": count it as ready"
	}
	first.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		if !onLink(k, p) {
			return false
		}
		x := vm(k)
		v.acknowledge([]jv{x}, !m().readiness(x).b("acknowledged"))
		return true
	}
	// A word is never broken across lines.
	for _, c := range []*ui.ListColumn{os, size, disks} {
		c.Least = v.longestWord(c)
	}
	// A cell without words of its own says what the row shows (tr.title).
	for _, c := range []*ui.ListColumn{power, os, size, disks, ready} {
		c.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
			return "Show " + vm(k).s("name") + ": readiness, disks, networks and actions"
		}
	}
	return []*ui.ListColumn{name, power, os, size, disks, ready, first}
}

// subOf is the small line under a VM's name.
func (v *vmInv) subOf(x jv) string {
	switch {
	case v.m().movedReason(x) != "":
		return v.m().movedReason(x)
	case x.b("template"):
		return "Template"
	case x.s("cluster") != "":
		return x.s("cluster")
	}
	return x.s("host")
}

// under is text for the lines below a cell's first one.
func under(text string) string {
	if text == "" {
		return ""
	}
	return "\n" + text
}

// longestWord is the width of a text column's longest word.
func (v *vmInv) longestWord(col *ui.ListColumn) func(*ui.Ctx) float64 {
	return func(x *ui.Ctx) float64 {
		w, f := 0.0, x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal)
		for i, k := range v.ids {
			if i == 100 {
				break
			}
			text := col.Text
			if col.WrapText != nil {
				text = col.WrapText
			}
			for _, word := range strings.Fields(text(k)) {
				w = math.Max(w, x.Measure(f, word).W+1)
			}
		}
		return math.Min(w, 90)
	}
}

// nameLines is how many of a cell's lines its name takes.
func nameLines(lines []string, name string) int {
	bare := func(s string) string { return strings.ReplaceAll(s, " ", "") }
	got := ""
	for i, t := range lines {
		if got += bare(t); len(got) >= len(bare(name)) {
			return i + 1
		}
	}
	return 1
}

// paintSub is .vm-sub: a cell's small lines, those after its first ones.
func (v *vmInv) paintSub(x *ui.Ctx, c ui.Canvas, cell ui.Rect, col *ui.ListColumn, k string, from int) {
	lines, h := v.vmList.LinesOf(col, k)
	f := x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
	at := ui.Rect{X: cell.X, Y: cell.Y + (cell.H-h)/2, W: cell.W, H: h}
	for i, t := range lines {
		if i >= from {
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText), at.X, at, t)
		}
		at.Y += h
	}
}

// ackLabel is the row's Acknowledge or Open again (with a plan).
func (v *vmInv) ackLabel(id string) string {
	m := v.m()
	if m.plan == nil {
		return ""
	}
	r := m.readiness(v.byVM[id])
	if r.b("acknowledged") {
		return "Open again"
	}
	if r.s("status") == "review" {
		return "Acknowledge"
	}
	return ""
}

// acknowledge is vmAcknowledge: the review items count as read.
func (v *vmInv) acknowledge(vms []jv, on bool) {
	m := v.m()
	if m.plan == nil {
		return
	}
	t := m.tgt()
	changed := 0
	for _, vm := range vms {
		p := m.planEntry(vm.s("id"))
		if p == nil {
			continue
		}
		var raw jv
		for _, x := range vm.a("readiness") {
			if x.s("target") == t {
				raw = x
			}
		}
		if raw == nil {
			continue
		}
		keys := map[string]bool{}
		for _, f := range vmAckNeeded(raw) {
			keys[t+":"+f.s("code")] = true
		}
		var acks []any
		for _, a := range p.sa("acknowledged") {
			if !keys[a] {
				acks = append(acks, a)
			}
		}
		if on {
			for k := range keys {
				acks = append(acks, k)
			}
		}
		if len(acks) > 64 {
			acks = acks[:64]
		}
		p["acknowledged"] = acks
		changed++
	}
	if changed == 0 {
		return
	}
	msg := "The review items are open again."
	if on {
		if changed == 1 {
			msg = "Acknowledged " + vms[0].s("name") + "'s review items."
		} else {
			msg = "Acknowledged the review items of " + vmPlural(changed, "VM") + "."
		}
	}
	v.s.savePlan(msg)
}

// renderList is renderVmTable.
func (v *vmInv) renderList() {
	defer v.snapshot()
	m := v.m()
	v.ids, v.matches = v.ids[:0], v.matches[:0]
	v.byVM = map[string]jv{}
	if m.inv == nil {
		v.vmList.Checked = map[string]bool{}
		return
	}
	q := strings.ToLower(strings.TrimSpace(v.search.Value))
	for _, vm := range m.vms() {
		v.byVM[vm.s("id")] = vm
		if v.filter != "" && m.status(vm) != v.filter {
			continue
		}
		if !vmMatches(vm, q) {
			continue
		}
		v.matches = append(v.matches, vm.s("id"))
	}
	v.ids = append(v.ids, v.matches...)
	if len(v.ids) > vmRowLimit && v.vmList.SortKey == "" {
		v.ids = v.ids[:vmRowLimit]
	}
	if len(v.matches) == 0 {
		v.vmList.Empty = "No VMs were found."
		if q != "" || v.filter != "" {
			v.vmList.Empty = "No VMs match."
		}
	}
	v.vmList.Order()
	if len(v.ids) > vmRowLimit {
		v.ids = v.ids[:vmRowLimit]
	}
	switch {
	case len(v.matches) > len(v.ids):
		v.listNote.Text = fmt.Sprintf("Showing %d of %s. Search to narrow the list.", len(v.ids), formatCount(len(v.matches)))
	case v.filter == "" && q == "":
		v.listNote.Text = vmPlural(len(v.matches), "VM")
	default:
		v.listNote.Text = vmPlural(len(v.matches), "VM") + " shown"
	}
	n := 0
	for _, vm := range m.vms() {
		if m.status(vm) == "review" {
			n++
		}
	}
	v.ackAll.Hidden = n == 0 || m.plan == nil
	st := v.s.st
	v.openRep.Hidden, v.openDir.Hidden = st.s("reportPath") == "", st.s("outputFolder") == ""
	v.saveRep.Hidden = len(v.s.reportCopies()) == 0
	v.ackAll.Text = "Acknowledge all " + formatCount(n) + " to review"
	v.picksChanged()
}

func (v *vmInv) picked() []string {
	var out []string
	for _, vm := range v.m().vms() {
		if v.vmList.Checked[vm.s("id")] {
			out = append(out, vm.s("id"))
		}
	}
	return out
}

// picksChanged is renderVmBulkInto for the list.
func (v *vmInv) picksChanged() {
	m := v.m()
	// A ticked system VM or a VM already moved can't be ticked by a
	// select-all; a tick by hand stays (the page's vmPickBox).
	ids := v.picked()
	m.picked = map[string]bool{}
	for _, id := range ids {
		m.picked[id] = true
	}
	shown := map[string]bool{}
	for _, id := range v.ids {
		shown[id] = true
	}
	var hidden, moved []string
	for _, id := range ids {
		if !shown[id] {
			hidden = append(hidden, id)
		}
		if m.movedReason(m.find(id)) != "" {
			moved = append(moved, id)
		}
	}
	n := len(ids)
	if n > 0 {
		t := vmPlural(n, "VM") + " selected"
		if len(hidden) > 0 {
			t += " (" + formatCount(len(hidden)) + " hidden by the filter)"
		}
		v.selN.Text = t
	} else {
		v.selN.Text = "No VMs selected"
	}
	v.matchAll.Disabled = len(v.matches) == 0
	v.clearSel.Disabled = n == 0
	name := func(id string) string {
		if x := m.find(id); x != nil {
			return x.s("name")
		}
		return id
	}
	v.hiddenW.Children = nil
	if len(hidden) > 0 {
		var names []string
		for _, id := range hidden {
			names = append(names, name(id))
		}
		show := ui.SecondaryButton("Show every selected VM", "", func() {
			v.search.SetValue("")
			v.setFilter("")
			v.s.relayout()
		})
		drop := ui.SecondaryButton("Unselect the "+vmPlural(len(hidden), "hidden VM"), "", func() {
			for _, id := range hidden {
				delete(v.vmList.Checked, id)
			}
			v.picksChanged()
			v.s.relayout()
		})
		v.hiddenW.Children = []ui.Widget{vmWarnBox(ui.VBox(6, vmFactsLine("Also selected but not in the list below, so every action here changes them too: "+strings.Join(names, ", ")+"."), vmRow(show, drop, ui.Spacer())))}
	}
	v.movedW.Children = nil
	if len(moved) > 0 {
		var parts []string
		for _, id := range moved {
			parts = append(parts, name(id)+" ("+strings.TrimSuffix(m.movedReason(m.find(id)), ".")+")")
		}
		drop := ui.SecondaryButton("Unselect them", "", func() {
			for _, id := range moved {
				delete(v.vmList.Checked, id)
			}
			v.picksChanged()
			v.s.relayout()
		})
		v.movedW.Children = []ui.Widget{vmWarnBox(ui.VBox(6, vmFactsLine(vmPlural(len(moved), "selected VM")+" may already be moved: "+strings.Join(parts, "; ")+"."), vmRow(drop, ui.Spacer())))}
	}
	v.hiddenW.Hidden, v.movedW.Hidden = len(v.hiddenW.Children) == 0, len(v.movedW.Children) == 0
	v.syncBulk(n)
	if v.curTab == "vms" && v.current().kind == "root" {
		_, data, _ := m.resolve(vmRef{kind: "root"})
		v.renderTasks(vmRef{kind: "root"}, data)
	}
}

// selActions are the list's actions (#vmListBulkActs): under "N VMs
// selected", or "VM list" while none is ticked.
func (v *vmInv) selActions() []vmAct {
	s := v.s
	ids := v.picked()
	n := len(ids)
	g := "VM list"
	if n > 0 {
		g = vmPlural(n, "VM") + " selected"
	}
	var out []vmAct
	if s.MigrateVMs != nil {
		tip := "Tick the VMs to migrate"
		if n > 0 {
			tip = "Open New migration with these VMs ticked"
		}
		out = append(out, vmAct{label: "Migrate selected VMs…", tip: tip, group: g, sel: true, primary: true, disabled: n == 0, fn: func() { s.MigrateVMs(v.picked()) }})
	}
	plan := v.bulkActs(g, ids)
	out = append(out, plan[0])
	if s.ReadServers != nil {
		label, tip := "Read every Windows VM…", "Read the inventory of every Windows VM that is on, through PowerShell remoting, in Servers"
		if n > 0 {
			label, tip = "Read these servers…", "Read the inventory of the selected Windows VMs through PowerShell remoting, in Servers"
		}
		out = append(out, vmAct{label: label, tip: tip, group: g, sel: true, fn: func() { v.readVMs(v.picked()) }})
	}
	return append(out, plan[1:]...)
}

var vmIPv4 = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)

// vmRdName is rdNameForVm: the VM's DNS name, its name or its address.
func vmRdName(vm jv) string {
	if h := strings.TrimSpace(vm.s("guestHostName")); h != "" && rdNamePattern.MatchString(h) {
		return h
	}
	if n := vm.s("name"); rdNamePattern.MatchString(n) && !strings.ContainsAny(n, " \t") {
		return n
	}
	if ip := vm.s("ipAddress"); vmIPv4.MatchString(ip) {
		return ip
	}
	return ""
}

// vmRdWhyNot is rdVmWhyNot: why a VM can't be read in Servers.
func vmRdWhyNot(vm jv) string {
	os := vm.s("guestOsRunning")
	if os == "" {
		os = vm.s("guestOs")
	}
	switch {
	case vm.b("template"):
		return "A template"
	case !strings.Contains(strings.ToLower(os), "windows"):
		return "Not Windows"
	case vm.s("powerState") != "poweredOn" && vm.s("powerState") != "running":
		return "Turned off"
	case vmRdName(vm) == "":
		return "No DNS name or address"
	}
	return ""
}

// readVMs is rdReadVMs: the Windows VMs that are on, read in Servers.
func (v *vmInv) readVMs(ids []string) {
	m := v.m()
	var vms []jv
	if ids == nil {
		vms = m.vms()
	} else {
		for _, id := range ids {
			if x := m.find(id); x != nil {
				vms = append(vms, x)
			}
		}
	}
	var names []string
	left := 0
	for _, x := range vms {
		if vmRdWhyNot(x) != "" {
			left++
			continue
		}
		names = append(names, vmRdName(x))
	}
	if len(names) == 0 {
		if len(vms) == 1 {
			v.say(vms[0].s("name")+" cannot be read: "+strings.ToLower(vmRdWhyNot(vms[0]))+".", true)
		} else {
			v.say("None of these VMs can be read: they must be Windows VMs that are on, with a DNS name or address.", true)
		}
		v.s.relayout()
		return
	}
	title := fmt.Sprintf("Read %d servers?", len(names))
	if len(names) == 1 {
		title = "Read " + names[0] + "?"
	}
	text := "Each server is read through PowerShell remoting with the account chosen in Servers. Reading changes nothing on them."
	if left == 1 {
		text += " 1 VM is left out (off, not Windows or no address)."
	} else if left > 1 {
		text += fmt.Sprintf(" %d VMs are left out (off, not Windows or no address).", left)
	}
	cfmAsk(v.s.ctx, title, []string{text, strings.Join(names, ", ")}, "Read", func() { v.s.ReadServers(names) })
}

// vmWarnBox is .restore-alert.warning.
func vmWarnBox(w ui.Widget) ui.Widget {
	b := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	b.Children = []ui.Widget{w}
	return b
}

// vmBackW is .vm-drawer-back: a white pill with a thin border and the
// parent's name in blue.
type vmBackW struct {
	ui.Node
	Text    string
	OnClick func()
	press   bool
}

func (b *vmBackW) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(x.FzSize(12, 10.5), 650) }
func (b *vmBackW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := x.Measure(b.font(x), b.Text).W + 20*x.Sp() + 2
	if w > avail.W && avail.W > 0 {
		w = avail.W
	}
	return ui.Size{W: w, H: 26 * x.Fz()}
}
func (b *vmBackW) Layout(_ *ui.Ctx, r ui.Rect) { b.Bounds = r }
func (b *vmBackW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	fill := ui.Hex("#ffffff")
	if x.Hovered(b) {
		fill = ui.Hex("#eef4ff")
	}
	c.FillRoundRect(r, r.H/2, x.Theme.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(r, r.H/2, 1, x.Theme.Themed(ui.Hex("#cfd8e4"), ui.TwinFill))
	f := b.font(x)
	ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#1d4ed8"), ui.TwinText), r.X+1+10*x.Sp(), r, ui.TextFits(c, f, b.Text, r.W-1-20*x.Sp()))
	if x.FocusVisible(b) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), r.H/2+2, 2, x.Theme.Primary)
	}
}
func (b *vmBackW) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		x.Invalidate()
		return true
	case ui.MouseDown:
		b.press = true
		x.Focus(b)
		return true
	case ui.MouseUp:
		if b.press && b.Bounds.Contains(e.Pos) && b.OnClick != nil {
			b.OnClick()
		}
		b.press = false
		return true
	case ui.KeyDown:
		if (e.Key == ui.KeyEnter || e.Key == ui.KeySpace) && b.OnClick != nil {
			b.OnClick()
			return true
		}
	}
	return false
}

// CanReadVM is !rdVmWhyNot for a VM of the inventory read here.
func (s *VmPlatforms) CanReadVM(id string) bool {
	if s.inv == nil || s.m.inv == nil {
		return false
	}
	vm := s.m.find(id)
	return vm != nil && vmRdWhyNot(vm) == ""
}

// ReadVM asks, then reads one VM's own inventory in Servers (rdReadVMs).
func (s *VmPlatforms) ReadVM(id string) {
	if s.CanReadVM(id) {
		s.inv.readVMs([]string{id})
	}
}
