package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// nwHvAPI answers like a computer that is not a Hyper-V host and connects
// to the fictional cluster hvclu01.example.com.
type nwHvAPI struct {
	nwAPI
	mu        sync.Mutex
	connected bool
}

const nwHvInfo = `{"connected":true,"host":"hvclu01.example.com","user":"","serial":3,"info":{"host":"hvclu01.example.com","computer":"HVN1","cluster":"HVCLU01","clusterModule":true,
 "vhdPath":"C:\\ClusterStorage\\Volume1\\Hyper-V","vmPath":"","nodes":[{"name":"HVN1","state":"Up"},{"name":"HVN2","state":"Up"},{"name":"HVN3","state":"Paused"}],
 "volumes":[{"path":"C:\\ClusterStorage\\Volume1","freeBytes":4398046511104,"csv":true},{"path":"C:\\","freeBytes":64424509440}],
 "switches":[{"name":"LAN","type":"External"},{"name":"Backup","type":"Internal"}],"vms":["WEB01"],"supported":true,"support":"Windows Server 2022 with Hyper-V."}}`

func (a *nwHvAPI) Get(ctx context.Context, path string, out any) error {
	if path != "/api/state" {
		return a.nwAPI.Get(ctx, path, out)
	}
	var v map[string]any
	_ = json.Unmarshal([]byte(nwState), &v)
	vm := v["vmware"].(map[string]any)
	vm["hyperVHere"] = false
	vm["hostStorage"] = map[string]any{}
	a.mu.Lock()
	if a.connected {
		var h map[string]any
		_ = json.Unmarshal([]byte(nwHvInfo), &h)
		vm["hvRemote"] = h
	}
	a.mu.Unlock()
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func (a *nwHvAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/hvremote/connect" {
		a.mu.Lock()
		a.connected = true
		a.mu.Unlock()
	}
	return a.nwAPI.Post(ctx, path, body, out)
}

func TestNewMigrationRemoteHost(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwHvAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead && m.plans != nil })
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil && m.vmList != nil })
	m.picks["vm-4"], m.picks["vm-6"] = true, true
	m.onNext()
	m.target = "hvremote"
	m.render()
	if m.foot.Why.Text != "Connect to the Hyper-V host or cluster (above)." {
		t.Fatal(m.foot.Why.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-where-remote-connect")
	m.hvHost = "hvclu01.example.com"
	m.hvConnect(false)
	q.drain(func() bool { return !m.hvBusy })
	var sent map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/hvremote/connect" {
			sent = p
		}
	}
	if sent == nil || sent["host"] != "hvclu01.example.com" || sent["user"] != "" {
		t.Fatal("connect", sent)
	}
	m.load(false)
	q.drain(func() bool { return m.hvr() != nil })
	m.render()
	if m.node != "HVN1" || m.copyRoot != `C:\ClusterStorage\Volume1\Migrations` || m.vmFolder != `C:\ClusterStorage\Volume1\VMs` || !m.cluster {
		t.Fatal("defaults", m.node, m.copyRoot, m.vmFolder, m.cluster)
	}
	// A full C: the disks' drive takes the new VMs' own files too, and Review
	// stops as Hyper-V can't create a VM then (rule 653).
	cl := *m.hvr().Info
	alone := cl
	alone.Cluster, alone.VHDPath, alone.VMPath, alone.SystemDrive = "", `D:\Hyper-V`, `C:\ProgramData\Microsoft\Windows\Hyper-V`, "C:"
	alone.Volumes = []NwVolume{{Path: `D:\`, FreeBytes: 2 << 40}, {Path: `C:\`, FreeBytes: 0}}
	m.hvr().Info = &alone
	if got := m.cfgBeside(`D:`); got != `D:\Hyper-V\VMs` {
		t.Error("beside", got)
	}
	// Read again fills the configuration folder in beside the disks as they
	// are now, once the new read is there (tools lab, 3.6.157).
	wasFill, wasFilled, wasSerial := m.fill, m.filled, m.hvr().Serial
	wasNode, wasCluster, wasRoot, wasFolder := m.node, m.cluster, m.copyRoot, m.vmFolder
	alone.VHDPath, alone.VMPath = `E:\Hyper-V\Virtual Hard Disks`, `C:\HV-Config`
	alone.Volumes = []NwVolume{{Path: `C:\`, FreeBytes: 2 << 40}, {Path: `E:\`, FreeBytes: 1 << 40}, {Path: `T:\`, FreeBytes: 1 << 40}}
	m.filled = ""
	m.fillDefaults()
	m.copyRoot, m.vmFolder = `T:\Hyper-V\Migrations`, m.cfgBeside("T:")
	step := func(what string, cFree float64, newRead bool, want string) {
		alone.Volumes[0].FreeBytes = cFree
		if newRead {
			m.hvr().Serial++
		}
		m.fillDefaults()
		if m.vmFolder != want || m.copyRoot != `T:\Hyper-V\Migrations` {
			t.Errorf("%s: %q %q", what, m.vmFolder, m.copyRoot)
		}
	}
	step("before the new read", 0, false, "")
	step("no room on C:", 0, true, `T:\Hyper-V\VMs`)
	step("room on C: again", 2<<40, true, "")
	m.vmFolder = `E:\My VMs`
	step("typed by hand", 0, true, `E:\My VMs`)
	// On this Hyper-V host the default disk folder is a volume of its own.
	hs := NwStorage{VHDPath: `E:\Hyper-V\Virtual Hard Disks`, VMPath: `C:\HV-Config`, Volumes: []NwVolume{{Path: `E:\Hyper-V\Virtual Hard Disks`, FreeBytes: 1 << 40, SizeBytes: 4 << 40}},
		Drives: []NwVolume{{Path: `C:\`, SizeBytes: 1 << 40}, {Path: `E:\`, FreeBytes: 1 << 40, SizeBytes: 4 << 40}}}
	target, here := m.target, m.st.VMware.HostStorage
	m.target, m.st.VMware.HostStorage = "here", hs
	if got := m.cfgBeside(hs.VHDPath); got != `E:\Hyper-V\VMs` {
		t.Error("this host", got)
	}
	m.target, m.st.VMware.HostStorage = target, here
	alone.VHDPath, alone.VMPath = `D:\Hyper-V`, `C:\ProgramData\Microsoft\Windows\Hyper-V`
	alone.Volumes = []NwVolume{{Path: `D:\`, FreeBytes: 2 << 40}, {Path: `C:\`, FreeBytes: 0}}
	m.node, m.cluster, m.copyRoot, m.vmFolder, m.fill, m.filled, m.hvr().Serial = wasNode, wasCluster, wasRoot, wasFolder, wasFill, wasFilled, wasSerial
	keep, folder := m.copyRoot, m.vmFolder
	m.copyRoot, m.vmFolder = `D:\Hyper-V\Migrations`, `D:\Hyper-V\VMs`
	const full = "Hyper-V needs about 1 GB there to create a VM, whatever drive the VM is on. Free some space there, then choose Read again in Where."
	if got := nwCheckText(m.checks()); !strings.Contains(got, "block:Not enough space on the system drive of HVN1: C:\\ has 0 bytes free. "+full) || strings.Contains(got, "for the VM configuration") {
		t.Error(got)
	}
	alone.Volumes[1].FreeBytes = 1 << 40
	if got := nwCheckText(m.checks()); m.cfgBeside(`D:`) != "" || strings.Contains(got, full) {
		t.Error(m.cfgBeside(`D:`), got)
	}
	m.copyRoot, m.vmFolder = keep, folder
	m.hvr().Info = &cl
	nets := m.networks()
	// The cluster's one external switch takes both networks.
	if m.mapOf(nets[0]).Sw != "LAN" || m.mapOf(nets[1]).Sw != "LAN" {
		t.Fatal("map", m.mapOf(nets[0]), m.mapOf(nets[1]))
	}
	m.net["VM Network"] = &nwNet{Set: true, Sw: "DMZ"}
	m.render()
	if m.foot.Why.Text != "Switch DMZ is not on cluster HVCLU01. Choose a switch for VM Network." {
		t.Fatal(m.foot.Why.Text)
	}
	// A connected network left without a switch is amber, never only a green line (rule 574).
	netLine := func(want string) {
		t.Helper()
		n := 0
		for _, c := range m.checks() {
			if c.S+" "+c.T == want {
				n++
			}
			if c.S == "ok" && strings.HasPrefix(c.T, "Every network has a switch") && !strings.HasPrefix(want, "ok") {
				t.Error("also green:", c.T)
			}
		}
		if n != 1 {
			t.Errorf("%d times %q", n, want)
		}
	}
	const lost = "warn VM Network is set to Not connected%s. After the cutover the new VMs have no network there. Choose a switch in Where if they need one."
	m.net["VM Network"] = &nwNet{Set: true}
	netLine(fmt.Sprintf(lost, ""))
	// Read again of the same host keeps every choice made by hand, Not
	// connected above all, and fills the rest anew (rule 578).
	m.net["VM Network"].VLAN = "30"
	m.node, m.copyRoot = "HVN2", `C:\ClusterStorage\Volume2\Migrations`
	m.hvConnect(true)
	q.drain(func() bool { return !m.hvBusy })
	m.render()
	if n := m.net["VM Network"]; n == nil || !n.Set || n.Sw != "" || n.VLAN != "30" || m.node != "HVN2" || m.copyRoot != `C:\ClusterStorage\Volume2\Migrations` || m.vmFolder != `C:\ClusterStorage\Volume1\VMs` {
		t.Fatal("Read again changed a choice", n, m.node, m.copyRoot, m.vmFolder)
	}
	// Review's button goes to the networks, not to the top of Where.
	u.Resize(ui.Size{W: 1366, H: 768})
	m.goStep(4)
	m.ctx, m.method = &u.Ctx, "plans"
	m.fixFor(nwChk{T: "Choose a Switch for VM Network.", Fix: "where"}).(*ui.Button).OnClick()
	u.Resize(ui.Size{W: 1366, H: 768})
	sel, _ := u.Focus().(*ui.Select)
	if m.step != 1 || sel == nil || !strings.HasPrefix(sel.Label, "Switch for ") || sel.Bounds.Y < m.scroll.Bounds.Y || sel.Bounds.Bottom() > m.scroll.Bounds.Bottom() {
		t.Fatal("not at the networks", m.step, sel)
	}
	// A size chosen in the side panel: the panel stays, with the new count.
	m.openFold(m.sizeTitle(), m.sizesBody)
	fold := m.fold
	press := func(w ui.Widget, text string) bool {
		var hit *ui.Button
		ui.Walk(w, func(w ui.Widget) bool {
			if b, ok := w.(*ui.Button); ok && hit == nil && b.Text == text {
				hit = b
			}
			return true
		})
		if hit != nil {
			hit.OnClick()
		}
		return hit != nil
	}
	if !press(fold, "Change size…") {
		t.Fatal("no size button")
	}
	u.Focus().(*ui.TextField).SetValue("3")
	if !press(u.Overlays()[len(u.Overlays())-1].Widget, "Use this size") {
		t.Fatal("no Use this size")
	}
	if m.fold != fold || !strings.HasSuffix(fold.Title, "(1 changed)") || !press(fold, "Change…") {
		t.Fatal(m.fold == fold, fold.Title)
	}
	for len(u.Overlays()) > 0 {
		o := u.Overlays()
		o[len(o)-1].Dismiss()
	}
	m.sizes = map[string]*VMSize{}
	m.node, m.copyRoot = "HVN1", `C:\ClusterStorage\Volume1\Migrations`
	m.net["VM Network"] = &nwNet{Set: true}
	m.net["VM Network"].Kept = true
	netLine(fmt.Sprintf(lost, ", as in an earlier plan"))
	m.net["VM Network"] = &nwNet{Set: true, Sw: "LAN"}
	netLine("ok Every network has a switch cluster HVCLU01 has. Adapters that are not connected now stay that way.")
	m.render()
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "newmig-where-remote")
	if m.foot.Why.Text != "" {
		t.Fatal(m.foot.Why.Text)
	}
	m.copyRoot = `\\HVN1\C$\Migrations`
	if m.whyNot(1) == "" {
		t.Fatal("UNC path allowed on the remote host")
	}
	m.copyRoot = `C:\ClusterStorage\Volume1\Migrations`
	// Review: WEB01 already exists on the cluster.
	var taken, ok bool
	for _, c := range m.checks() {
		taken = taken || (c.S == "block" && strings.HasPrefix(c.T, "WEB01 already exists on cluster HVCLU01. Take it out in What, or, if the VM there is another server, rename that one first."))
		ok = ok || (c.S == "ok" && strings.Contains(c.T, "connected to cluster HVCLU01 with your current sign-in") && strings.Contains(c.T, "created on HVN1"))
	}
	if !taken || !ok {
		t.Fatal("checks", m.checks())
	}
	// A VM moved after the setup was saved stops Review (rule 613).
	first := m.pickedVMs()[0]
	var moved RBRecord
	moved.State, moved.Plan, moved.CutoverAt = "ready", "Wave 7", "2099-01-01T00:00:00Z"
	moved.Source.Kind, moved.Source.Server, moved.Source.VMID = "vmware", m.inv.Inventory.Server, first.ID
	m.st.VMware.Rollback.Records = []RBRecord{moved}
	if s := nwCheckText(m.checks()); !strings.Contains(s, "block:"+first.Name+": Already cut over by the migration plan Wave 7. To move it again, choose Roll back first. Take it out in What.|what") {
		t.Fatal(s)
	}
	// The moved server is never called a VM to rename or remove.
	for _, vm := range m.pickedVMs() {
		if vm.Name == "WEB01" {
			moved.Source.VMID = vm.ID
		}
	}
	m.st.VMware.Rollback.Records = []RBRecord{moved}
	if s := nwCheckText(m.checks()); !strings.Contains(s, "block:WEB01: Already cut over by") || strings.Contains(s, "already exists on") {
		t.Fatal(s)
	}
	// What a rolled back move left there: its time as everywhere else.
	moved.Name, moved.State, moved.New.ID, moved.Finished = "WEB01", "done", "id-1", "2026-12-29T10:15:39.8127137Z"
	m.st.VMware.Rollback.Records = []RBRecord{moved}
	if s := nwCheckText(m.checks()); !strings.Contains(s, "turned off since "+FmtWhen(moved.Finished, m.Now(), false)+", delete it") || strings.Contains(s, "39.81") {
		t.Fatal(s)
	}
	// An older host has no virtual TPM; Review names the VM (rule 625).
	inv, info := m.inv.Inventory.VMs, m.hvr().Info
	for i := range inv {
		if inv[i].Name == "WEB01" {
			inv[i].VTPM, inv[i].Firmware = true, "efi"
		}
	}
	for build, want := range map[int]bool{0: false, 9600: true, 14393: false} {
		info.Build = build
		if s := nwCheckText(m.checks()); strings.Contains(s, "warn:WEB01 has a virtual TPM, and cluster HVCLU01 can't give a VM one: that needs Windows Server 2016 or later.") != want {
			t.Error(build, s)
		}
	}
	info.Build = 0
	for i := range inv {
		if inv[i].Name == "WEB01" {
			inv[i].VTPM, inv[i].Firmware = false, ""
		}
	}
	m.st.VMware.Rollback.Records = nil
	s := m.startSettings(m.pickedVMs())
	if s["remoteHost"] != "hvclu01.example.com" || s["node"] != "HVN1" {
		t.Fatal("settings", s["remoteHost"], s["node"])
	}
}

func TestNewMigrationPlatformConnect(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwAPI{pfAPI{fakeAPI{}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead && m.plans != nil })
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil && m.vmList != nil })
	m.picks["vm-4"] = true
	m.onNext()
	m.target = "nutanix"
	m.render()
	if m.foot.Why.Text != "Connect to Nutanix AHV (above)." {
		t.Fatal(m.foot.Why.Text)
	}
	m.pfServer, m.pfUser = "prism-central.example.com", "admin"
	m.pfConnect("")
	if m.pfError != "Type the password." {
		t.Fatal(m.pfError)
	}
	m.pfSecret, m.pfNode = "fictional", "AHV1"
	m.pfConnect("")
	q.drain(func() bool { return !m.busy })
	var sent map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/vmware/target/connect" {
			sent = p
		}
	}
	if sent == nil || sent["platform"] != "nutanix" || sent["server"] != "prism-central.example.com" || sent["node"] != "AHV1" || m.pfSecret != "" {
		t.Fatal("connect", sent)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-where-platform")
	// A connected platform lets Next on.
	m.st.VMware.Target = NwTarget{Connected: true, Platform: "nutanix", Server: "prism-central.example.com"}
	m.render()
	if m.foot.Why.Text != "" {
		t.Fatal(m.foot.Why.Text)
	}
	m.target = "physical"
	m.render()
	if m.platform() || m.foot.Why.Text != "" {
		t.Fatal("physical", m.foot.Why.Text)
	}
}
