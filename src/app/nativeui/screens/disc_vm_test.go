package screens

import (
	"os"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The demo's fictional vCenter (example.com, 192.0.2.x; rule 13): four
// hosts in two clusters and a branch, sixteen VMs.
func vmFixture(t *testing.T) (state, inv, plans string) {
	t.Helper()
	s, err := os.ReadFile("testdata/vm_state.json")
	if err != nil {
		t.Fatal(err)
	}
	i, err := os.ReadFile("testdata/vm_inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	pl, err := os.ReadFile("testdata/vm_plans.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(s), string(i), string(pl)
}

func vmPerfFixture(t *testing.T) string {
	b, err := os.ReadFile("testdata/vm_vcperf.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestVirtualizationPlatforms(t *testing.T) {
	nativeuitest.LoadIcons(t)
	state, inv, plans := vmFixture(t)
	api := newDiscAPI()
	api.get["/api/state"] = state
	api.get["/api/vmware/inventory"] = inv
	api.get["/api/plans"] = plans
	api.get["/api/vcperf"] = vmPerfFixture(t)
	api.get["/api/output-root/tidy"] = `{"outputRoot":"D:\\Reports","folders":[{"folder":"C:\\Users\\admin\\Desktop","items":[{"name":"VMware_old","what":"Discovery read"},{"name":"Inventory.zip","what":"Package"}]}]}`
	s := NewVmPlatforms(api)
	q := make(uiThread, 64)
	s.Post = q.post
	s.Now = func() time.Time { return time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC) }
	var migrated []string
	s.MigrateVMs = func(ids []string) { migrated = ids }
	var read []string
	s.ReadServers = func(names []string) { read = names }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})

	go s.load()
	go s.loadTidy()
	q.drain(func() bool { return s.m.inv != nil && s.m.plans != nil && s.read.tidyText.Text != "" })
	u.Layout()

	// A VM renamed after its move is found by its id, or by the id its
	// cutover recorded; a name still finds the others.
	first := s.m.vms()[0]
	id := first.s("id")
	for _, c := range [][4]string{{id, "Not its name", "", id}, {"", "Not its name", id, id}, {"", first.s("name"), "", id}, {"gone", "Not its name", "", ""}} {
		if got := s.InventoryID(c[0], c[1], c[2]); got != c[3] {
			t.Fatalf("inventory id of %v: %q", c, got)
		}
	}
	if v, ok := s.InventoryVM(id); !ok || v.s("name") != first.s("name") {
		t.Fatal("a VM by its id")
	}

	// One VMware tab, the read sections folded into the read bar.
	if len(s.conn.spots) != 4 || s.conn.spots[0].server != "vcenter.example.com" || !s.conn.spots[0].sel {
		t.Fatalf("tabs %+v", s.conn.spots)
	}
	if !s.read.box.Hidden || s.readBar.Hidden || !strings.HasPrefix(s.readBarText.Text, "vcenter.example.com as EXAMPLE\\svc-migrate, read ") {
		t.Fatalf("read bar %v %q", s.read.box.Hidden, s.readBarText.Text)
	}
	c := s.counts.c
	if s.counts.hosts != 4 || c["all"] != 16 || c["blocked"] != 2 || c["skip"] != 2 || s.counts.hostsSub != "2 clusters, 2 licenses" {
		t.Fatalf("counts %d %v %q", s.counts.hosts, c, s.counts.hostsSub)
	}
	if s.countsTitle.Text != "Readiness for Hyper-V" || !strings.Contains(s.countsNote.Text, "2 VMware system VMs stay behind") {
		t.Fatalf("counts head %q %q", s.countsTitle.Text, s.countsNote.Text)
	}
	// The inventory opens at its top: the vCenter's page, its hosts open.
	v := s.inv
	if v.title.Text != "vcenter.example.com" || v.kindL.Text != "vCenter Server" || v.tree.Selected != "root" {
		t.Fatalf("page %q %q %q", v.title.Text, v.kindL.Text, v.tree.Selected)
	}
	if len(v.rows) < 8 || v.rows[1].Icon != "datacenter" {
		t.Fatalf("tree %+v", v.rows)
	}
	var tabs []string
	for _, it := range v.tabs.Items {
		tabs = append(tabs, it.Label+it.Count)
	}
	if strings.Join(tabs, ",") != "Summary,Utilization,Hosts4,VMs16,Datastores4,Networks4,Licenses2" {
		t.Fatalf("tabs %q", tabs)
	}
	if v.tasks.Primary == nil || v.tasks.Primary.Text != "Migrate 6 VMs…" || len(v.tasks.Groups) < 2 || v.tasks.Groups[0].Name != "Reports" {
		t.Fatalf("tasks %q", v.tasks.Primary.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-home")

	// Utilization reads /api/vcperf and draws tiles, hosts, datastores
	// and the busiest VMs; the VM table sorts from its head.
	v.showTab("utilization")
	if !s.util.shown || !s.liveWant.Load() {
		t.Fatalf("util not watched %v %v", s.util.shown, s.liveWant.Load())
	}
	q.drain(func() bool { return s.liveView != nil })
	if s.liveView.s("status") != "live" || s.util.sections["vms"] == nil || s.util.sections["hosts"] == nil {
		t.Fatalf("util %v %v", s.liveView.s("status"), s.util.sections)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-util")
	s.utilGo("vms", "mem")()
	if s.util.sort != "mem" || s.util.dir != -1 {
		t.Fatalf("sort %q %d", s.util.sort, s.util.dir)
	}
	// The tables below the tiles.
	u.Resize(ui.Size{W: 1366, H: 1900})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1900}, "discovery-vm-util-tables")
	u.Resize(ui.Size{W: 1366, H: 768})
	// One VM's utilization.
	dc := ""
	for _, vm := range s.m.vms() {
		if vm.s("name") == "DC01" {
			dc = vm.s("id")
		}
	}
	// A role scan's hits show as badges in the tree, the list and beside
	// the title; the VM page offers its console and Read this server.
	s.m.find(dc)["roleScan"] = map[string]any{"checkedAt": "2026-12-20T12:00:00Z", "found": []any{
		map[string]any{"role": "dns", "evidence": "DNS Server service running"}, map[string]any{"role": "dc", "evidence": "NTDS service running"}}}
	s.Consoles = func() *Consoles { return nil }
	var waveFor string
	s.SetWave = func(id string) { waveFor = id }
	v.openRef(vmRef{kind: "vm", id: dc}, "utilization", true)
	if len(v.titleRoles.Children) != 2 || v.titleRoles.Hidden || v.titleRoles.Children[0].(*ui.Chip).Text != "Domain controller" {
		t.Fatalf("title roles %d", len(v.titleRoles.Children))
	}
	var vmTasks []string
	if v.tasks.Primary != nil {
		vmTasks = append(vmTasks, v.tasks.Primary.Text)
	}
	for _, g := range v.tasks.Groups {
		for _, tk := range g.Tasks {
			vmTasks = append(vmTasks, tk.Text)
		}
	}
	if got := strings.Join(vmTasks, ","); !strings.Contains(got, "Console") || !strings.Contains(got, "Read this server") {
		t.Fatalf("vm tasks %q", got)
	}
	for _, g := range v.tasks.Groups {
		for _, tk := range g.Tasks {
			if tk.Text == "Set its wave" {
				tk.OnClick()
			}
		}
	}
	if waveFor != dc {
		t.Fatalf("set its wave %q", waveFor)
	}
	var treeRoles []string
	for _, r := range v.rows {
		if r.Label == "DC01" {
			treeRoles = r.Roles
		}
	}
	if strings.Join(treeRoles, ",") != "dc,dns" {
		t.Fatalf("tree roles %q", treeRoles)
	}
	if v.current().kind != "vm" || s.util.scope.kind != "vm" {
		t.Fatalf("vm util %+v %+v", v.current(), s.util.scope)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-util-vm")
	v.openRef(vmRef{kind: "root"}, "summary", true)

	// The held vCenter sign-in (the fixture's) puts live rows on the Summary.
	v.showTab("summary")
	if len(s.liveItems) == 0 {
		t.Fatal("no live rows on the summary")
	}
	q.drain(func() bool { return s.liveItems[0].status.Text != "" })
	u.Resize(ui.Size{W: 1366, H: 1300})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1300}, "discovery-vm-live")
	u.Resize(ui.Size{W: 1366, H: 768})
	v.showTab("summary")

	// A VM's page from the tree: readiness and its findings.
	var vmID string
	for _, vm := range s.m.vms() {
		if s.m.status(vm) == "blocked" && vmID == "" {
			vmID = vm.s("id")
		}
	}
	v.tree.OnSelect("vm:" + vmID)
	if v.current().kind != "vm" || v.kindL.Text != "Virtual machine" || v.back.Hidden {
		t.Fatalf("vm page %+v %q", v.current(), v.kindL.Text)
	}
	// No Next step without Move VMs, so no task stands out (dpPickPrimaryTask).
	if v.tasks.Primary != nil || len(v.tasks.Groups) == 0 || v.tasks.Groups[0].Name != "This VM" {
		t.Fatalf("vm tasks %+v", v.tasks.Primary)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-vm")
	v.showTab("readiness")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-vm-ready")
	// A Windows VM's readiness also shows its server roles and the SQL
	// Server and DC checks (renderVmServerRoles, renderVmPreflight).
	if vm := s.m.find(vmID); !PfWindows(vm.s("guestOsRunning"), vm.s("guestOs"), vm.s("guestId"), vm.b("template")) {
		t.Fatal("the blocked VM is not Windows")
	} else if PfWindows(vm.s("guestOsRunning"), vm.s("guestOs"), vm.s("guestId"), vm.b("template")) {
		got := hbTexts(v.page)
		if !strings.Contains(got, "Server roles") || !strings.Contains(got, "Detect roles again") || !strings.Contains(got, "Domain controller and SQL Server checks") {
			t.Fatal(got)
		}
	}
	v.goBack()
	if v.current().kind != "root" {
		t.Fatalf("back %+v", v.current())
	}

	// A host's Configure folds open as drawers; its page lists them.
	h := s.m.relations().hosts[0]
	v.openRef(vmRef{kind: "host", key: h.key}, "configure", true)
	if v.curTab != "configure" || len(v.body.Children) != 1 {
		t.Fatalf("host configure %q %d", v.curTab, len(v.body.Children))
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-host-conf")
	v.showTab("summary")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-host")

	// The Blocked tile shows the VM list, filtered; ticking two VMs
	// puts Migrate selected VMs… first in the Tasks.
	s.counts.pick("blocked")
	if v.curTab != "vms" || len(v.ids) != 2 || v.listNote.Text != "2 VMs shown" {
		t.Fatalf("list %q %q %q", v.curTab, v.ids, v.listNote.Text)
	}
	s.counts.pick("all")
	if len(v.ids) != 16 {
		t.Fatalf("all %d", len(v.ids))
	}
	v.vmList.Checked[v.ids[0]], v.vmList.Checked[v.ids[1]] = true, true
	v.picksChanged()
	if v.selN.Text != "2 VMs selected" || v.tasks.Primary != nil || v.tasks.Groups[0].Name != "2 VMs selected" || v.tasks.Groups[0].Tasks[0].Text != "Migrate selected VMs…" {
		t.Fatalf("picked %q %+v", v.selN.Text, v.tasks.Groups)
	}
	v.tasks.Groups[0].Tasks[0].OnClick()
	if len(migrated) != 2 {
		t.Fatalf("migrate %v", migrated)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-list")
	// Small windows: every column in view without scrolling sideways, no word
	// broken. At 800x600 the tree stands above the page and Tasks under it.
	for _, z := range []ui.Size{{W: 744, H: 449}, {W: 968, H: 610}} {
		u.Resize(z)
		u.Layout()
		s.scroll.Offset = 99999
		u.Layout()
		tree, list, tasks := v.tree.Bounds, v.vmList.Bounds, v.tasks.Bounds
		if n := v.vmList.Overflow(); n > 0 {
			t.Errorf("%v: the VMs list is %.0f px too wide", z, n)
		}
		if above := tree.Bottom() <= list.Y && tasks.Y >= list.Bottom(); above != (z.W < 900) {
			t.Errorf("%v: tree %v, list %v, tasks %v", z, tree, list, tasks)
		}
		if list.H < 250 {
			t.Errorf("%v: the list is only %.0f px high", z, list.H)
		}
		for _, l := range v.views.labels {
			if len(l) != 1 {
				t.Errorf("%v: view name broken: %q", z, l)
			}
		}
	}
	// Every finding stands in the row in full, and Acknowledge under it works.
	u.Resize(ui.Size{W: 1366, H: 3000})
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 3000})
	fix := v.vmList.Columns[len(v.vmList.Columns)-1]
	for _, id := range v.ids {
		lines, _ := v.vmList.LinesOf(fix, id)
		said := strings.Join(lines, "")
		for _, want := range strings.Fields(fix.Text(id)) {
			if !strings.Contains(strings.ReplaceAll(said, " ", ""), want) {
				t.Errorf("%s: %q is not in %q", id, want, said)
			}
		}
		if v.ackLabel(id) == "" {
			continue
		}
		at := v.ackAt[id]
		if at.W == 0 || fix.Tip(id, ui.Point{X: at.X + 2, Y: at.Y + 2}, ui.Rect{}) == "" || fix.Click(id, ui.Point{X: at.X + 2, Y: at.Y - 4}, ui.Rect{}) {
			t.Errorf("%s: Acknowledge is not at %v", id, at)
		}
	}
	u.Resize(ui.Size{W: 1366, H: 768})

	// The selection's plan actions follow Read these servers…; Put in
	// wave with A new wave puts both in wave 1 and saves the plan.
	var labels []string
	for _, tk := range v.tasks.Groups[0].Tasks {
		labels = append(labels, tk.Text)
	}
	if got := strings.Join(labels, ","); got != "Migrate selected VMs…,SQL and DC checks…,Read these servers…,Put in wave,Hold,Exclude,Include,Prepare on VMware…,Networks of these VMs…" {
		t.Fatalf("selection tasks %q", got)
	}
	if v.waveSel.Hidden || v.waveSel.Value != "new" || v.pickByW.Options[0].Text != "Select by…" {
		t.Fatalf("bulk row %v %q %q", v.waveSel.Hidden, v.waveSel.Value, v.pickByW.Options[0].Text)
	}
	picked := v.picked()
	v.tasks.Groups[0].Tasks[3].OnClick()
	q.drain(func() bool { p := api.lastPost(); return p != nil && p["_path"] == "/api/vmware/plan" && !s.busy })
	if p := s.m.planEntry(picked[0]); p.i("wave") != 1 || !p.b("manual") || len(s.m.waveNumbers()) != 1 || s.m.waveTitle(1) != "Wave 1" {
		t.Fatalf("wave %v %v", p, s.m.waveNumbers())
	}
	if !strings.Contains(v.listMsg.Text, "2 VMs put in a new wave.") {
		t.Fatalf("wave msg %q", v.listMsg.Text)
	}
	// Select by… a wave ticks its VMs.
	v.vmList.Checked = map[string]bool{}
	v.picksChanged()
	v.pickByW.OnChange("wave\x001")
	if len(v.picked()) != 2 {
		t.Fatalf("pick by wave %v", v.picked())
	}
	// SelectVMs (Plan and runbook's Prepare or move these VMs) shows the
	// list with them ticked.
	s.SelectVMs(picked)
	if v.curTab != "vms" || len(v.picked()) != 2 || v.selN.Text != "2 VMs selected" {
		t.Fatalf("select vms %q %v", v.curTab, v.picked())
	}
	// Networks of these VMs… opens as a wide right-side drawer.
	v.toggleBulk("networks")
	if v.bulkOpen != "networks" || v.bulkClose == nil {
		t.Fatal("networks drawer did not open")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-networks")
	v.toggleBulk("preflight")
	if v.bulkOpen != "preflight" || v.pf == nil {
		t.Fatal("checks drawer did not open")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-checks")
	v.vmList.Checked = map[string]bool{}
	v.picksChanged()
	if v.bulkOpen != "" || v.bulkClose != nil {
		t.Fatal("drawer stayed open with nothing selected")
	}
	v.readVMs(v.picked())
	if len(read) == 0 && v.listMsg.Text == "" {
		t.Fatal("read servers did nothing")
	}

	// Write report… builds the document of the object shown.
	doc, title := s.treeReport(vmRef{kind: "root"}, nil)
	if title != "vcenter.example.com" || len(doc.Sections) < 6 || doc.Sections[0].Blocks[0].Table.Rows[0].Cells[1].Text != "vCenter Server" {
		t.Fatalf("report %q %d", title, len(doc.Sections))
	}

	// Add vCenter or ESXi opens the read sections with only its own; a
	// read posts the sign-in and shows Reading… in the tab.
	s.chooseConn(s.conn.spots[1])
	if s.read.box.Hidden || s.read.vc.Hidden || !s.read.hv.Hidden || s.read.vcServer.Value != "" {
		t.Fatalf("add %v %v %v %q", s.read.box.Hidden, s.read.vc.Hidden, s.read.hv.Hidden, s.read.vcServer.Value)
	}
	if s.read.tidyRow.Hidden || !strings.HasPrefix(s.read.tidyText.Text, "2 earlier items") {
		t.Fatalf("tidy %q", s.read.tidyText.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-vm-add")
	s.read.vcServer.SetValue("vc02.example.com")
	s.read.vcUser.SetValue("readonly@vsphere.local")
	s.connectVmware("")
	if !strings.Contains(s.read.vcStatus.Text, "password") {
		t.Fatalf("no password %q", s.read.vcStatus.Text)
	}
	s.read.vcPass.SetValue("fictional")
	s.connectVmware("")
	q.drain(func() bool {
		p := api.lastPost()
		return p != nil && p["_path"] == "/api/vmware/connect" && s.running()
	})
	if p := api.lastPost(); p["server"] != "vc02.example.com" || p["user"] != "readonly@vsphere.local" || s.read.vcPass.Value != "" {
		t.Fatalf("connect %v", p)
	}
	q.drain(func() bool { return false })
}
