package screens

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// mvTest is Move VMs over the demo's fictional vCenter.
type mvTest struct {
	t   *testing.T
	s   *VmPlatforms
	api *discAPI
	u   *ui.UI
	q   uiThread
	st  map[string]any
	// what the hooks were asked.
	migrated []string
}

const mvLocalState = `{"canPrepare":true,"hyperVHere":true,"moveCopyRoot":"C:\\ClusterStorage\\Volume1\\Hyper-V\\Copies","guestAuto":{"user":"","hasPassword":false,"rememberOn":false},
 "hostStorage":{"known":true,"vhdPath":"C:\\ClusterStorage\\Volume1\\Hyper-V\\Copies","vmPath":"C:\\ClusterStorage\\Volume1\\Hyper-V","clustered":true,
  "volumes":[{"path":"C:\\ClusterStorage\\Volume1","freeBytes":5386962731008,"totalBytes":8796093022208,"csv":true},{"path":"D:\\","freeBytes":1073741824,"totalBytes":536870912000}],"switches":["vSwitch-Prod","vSwitch-DMZ"]},
 "hvRemote":{"connected":false,"serial":0},"target":{"platform":"","connected":false,"receivers":{},"created":{}}}`

func newMvTest(t *testing.T, size ui.Size) *mvTest {
	t.Helper()
	nativeuitest.LoadIcons(t)
	ui.Motion.Setting = "off"
	state, inv, plans := vmFixture(t)
	x := &mvTest{t: t, api: newDiscAPI(), q: make(uiThread, 256)}
	if err := json.Unmarshal([]byte(state), &x.st); err != nil {
		t.Fatal(err)
	}
	x.api.get["/api/vmware/inventory"] = inv
	x.api.get["/api/plans"] = plans
	x.set(mvLocalState)
	x.s = NewMoveVMs(x.api)
	x.s.Post = x.q.post
	x.s.Now = func() time.Time { return time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC) }
	x.s.MigrateVMs = func(ids []string) { x.migrated = ids }
	x.s.OpenVMLog, x.s.ReadServers, x.s.SetWave = func(string) {}, func([]string) {}, func(string) {}
	jobs := NewJobs(x.api)
	jobs.Now, jobs.Post = x.s.Now, x.q.post
	x.s.Jobs = jobs
	x.u = ui.NewUI(ui.Light, nativeuitest.NewHost(), x.s)
	x.u.Resize(size)
	x.s.stop = make(chan struct{})
	x.s.startMove()
	t.Cleanup(x.s.Stop)
	x.load()
	x.wait(func() bool { return x.s.m.inv != nil && x.s.m.plans != nil })
	x.u.Layout()
	return x
}

// set merges vmware fields into the state the server answers.
func (x *mvTest) set(vmware string) {
	x.t.Helper()
	var add map[string]any
	if err := json.Unmarshal([]byte(vmware), &add); err != nil {
		x.t.Fatal(err)
	}
	v := x.st["vmware"].(map[string]any)
	for k, val := range add {
		v[k] = val
	}
	b, _ := json.Marshal(x.st)
	x.api.mu.Lock()
	x.api.get["/api/state"] = string(b)
	x.api.mu.Unlock()
}

func (x *mvTest) wait(ok func() bool) {
	x.t.Helper()
	cnWait(x.q, ok)
	if !ok() {
		x.t.Fatal("timed out")
	}
}

func (x *mvTest) load() {
	x.t.Helper()
	done := false
	go func() { x.s.load(); x.q <- func() { done = true } }()
	x.wait(func() bool { return done })
	if x.u != nil {
		x.u.Layout()
	}
}

func (x *mvTest) open(name string) {
	x.t.Helper()
	for _, vm := range x.s.m.vms() {
		if vm.s("name") == name {
			x.s.OpenMove(vm.s("id"))
			x.u.Layout()
			return
		}
	}
	x.t.Fatal("no VM " + name)
}

func (x *mvTest) shot(name string, w, h float64) {
	x.u.Resize(ui.Size{W: w, H: h})
	x.u.Layout()
	nativeuitest.Render(x.t, x.u, ui.Size{W: w, H: h}, name)
}

func (x *mvTest) task(label string) *ui.Task {
	x.t.Helper()
	var all []string
	l := x.s.inv.tasks
	list := append([]*ui.Task{l.Primary}, l.Danger...)
	for _, g := range l.Groups {
		list = append(list, g.Tasks...)
	}
	for _, k := range list {
		if k == nil {
			continue
		}
		if k.Text == label {
			return k
		}
		all = append(all, k.Text)
	}
	x.t.Fatalf("no task %q in %q", label, all)
	return nil
}

func (x *mvTest) has(label string) bool {
	l := x.s.inv.tasks
	if l.Primary != nil && l.Primary.Text == label {
		return true
	}
	for _, g := range append(l.Groups, ui.TaskGroup{Tasks: l.Danger}) {
		for _, k := range g.Tasks {
			if k.Text == label {
				return true
			}
		}
	}
	return false
}

// text is everything a widget says, hidden parts left out.
func mvSays(w ui.Widget) string {
	var b strings.Builder
	var walk func(w ui.Widget)
	walk = func(w ui.Widget) {
		if w == nil || w.Base().Hidden {
			return
		}
		switch k := w.(type) {
		case *ui.Label:
			b.WriteString(k.Text + "\n")
		case *mvStatus:
			b.WriteString(k.Text + "\n")
		case *ui.Button:
			b.WriteString("[" + k.Text + "]\n")
		case *ui.LinkButton:
			b.WriteString("[" + k.Text + "]\n")
		case *ui.Checkbox:
			b.WriteString(fmt.Sprintf("(%v) %s\n", k.Checked, k.Text))
		case *mvPick:
			b.WriteString("<" + k.text + ">\n")
		case *mvRoute:
			b.WriteString("<" + k.Label + ">\n")
		case *mvRichW:
			b.WriteString(k.lead + " " + k.text + "\n")
		case *mvPill:
			b.WriteString(k.text + "\n")
		case *ui.Chip:
			b.WriteString(k.Text + "\n")
		case *vmPillW:
			b.WriteString(k.text + "\n")
		case *vmFoldRow:
			b.WriteString("[" + k.Title + "]\n")
		}
		for _, c := range w.Base().Children {
			walk(c)
		}
	}
	walk(w)
	return b.String()
}

func (x *mvTest) says(want ...string) {
	x.t.Helper()
	got := mvSays(x.s.inv.body)
	for _, w := range want {
		if !strings.Contains(got, w) {
			x.t.Errorf("the tab should say %q:\n%s", w, got)
		}
	}
}

func mvFindW(w ui.Widget, ok func(ui.Widget) bool) ui.Widget {
	if w == nil || w.Base().Hidden {
		return nil
	}
	if ok(w) {
		return w
	}
	for _, c := range w.Base().Children {
		if f := mvFindW(c, ok); f != nil {
			return f
		}
	}
	return nil
}

func (x *mvTest) press(label string) {
	x.t.Helper()
	w := mvFindW(x.s.inv.body, func(w ui.Widget) bool {
		switch k := w.(type) {
		case *ui.Button:
			return k.Text == label
		case *mvPick:
			return strings.HasPrefix(k.text, label)
		case *mvRoute:
			return k.Label == label
		}
		return false
	})
	switch k := w.(type) {
	case *ui.Button:
		if k.Disabled {
			x.t.Fatalf("%q is disabled", label)
		}
		k.OnClick()
	case *mvPick:
		k.fn()
	case *mvRoute:
		k.pick()
	default:
		x.t.Fatalf("no button %q:\n%s", label, mvSays(x.s.inv.body))
	}
	x.u.Layout()
}

// confirm ticks the open window's confirmation, presses its button and
// returns what was posted.
func (x *mvTest) confirm(button string) map[string]any {
	x.t.Helper()
	n := len(x.api.posts)
	b := findButtonUI(x.u, button)
	if b == nil {
		x.t.Fatalf("no window with %q", button)
	}
	for _, o := range x.u.Overlays() {
		if w := mvFindW(o.Widget, func(w ui.Widget) bool { _, ok := w.(*ui.ConfirmTick); return ok }); w != nil {
			k := w.(*ui.ConfirmTick)
			k.Checked = true
			k.OnChange(true)
		}
	}
	x.u.Layout()
	if b.Disabled {
		x.t.Fatalf("%q stays disabled after the tick", button)
	}
	b.OnClick()
	x.wait(func() bool { x.api.mu.Lock(); defer x.api.mu.Unlock(); return len(x.api.posts) > n })
	return x.api.lastPost()
}

func mvJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestMoveVMsTab(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.shot("move-vms-home", 1366, 768)
	x.open("APP01")
	x.shot("move-vms-tab", 1366, 768)
	x.shot("move-vms-tab-tall", 1366, 2600)
	x.shot("move-vms-tab-1024", 1024, 768)
	x.shot("move-vms-tab-800", 800, 600)
	t.Log(mvSays(x.s.inv.body))
}

func TestMoveVMsLocal(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.open("APP01")
	f := x.s.mv.own("local", "vm-1005")
	f.fields["folder"].SetValue(`D:\VMs\APP01`)
	x.press("Cluster Shared Volume")
	if got := f.val("folder"); got != `C:\ClusterStorage\Volume1\APP01` {
		t.Fatalf("folder %q", got)
	}
	if !f.ticked("cluster", false) {
		t.Fatal("a Cluster Shared Volume should tick highly available")
	}
	x.task("Copy disks…").OnClick()
	got := x.confirm("Copy disks")
	if got["_path"] != "/api/vmware/move" || got["vmId"] != "vm-1005" || got["action"] != "copy" || got["confirm"] != "APP01" || got["copyFolder"] != `C:\ClusterStorage\Volume1\APP01` ||
		got["quiesce"] != true || got["keepMac"] != true || got["cluster"] != true || got["start"] != true || got["newIdentity"] != true || got["disconnectSource"] != true || got["keepSourceName"] != false || got["fixUp"] != true {
		t.Fatalf("copy %s", mvJSON(got))
	}
	x.wait(func() bool { return x.s.st.b("running") })
	if !x.task("Cut over…").Disabled || !x.task("Copy disks…").Disabled {
		t.Fatal("a running copy should hold the tasks")
	}
	// Back to rest after a copy: Copy changes, Open in Jobs and the disks.
	x.set(`{"running":false,"move":{"vm":"APP01","cutover":false,"round":{"disks":[{"label":"Hard disk 1","mode":"full","bytesWritten":64424509440,"verified":true}]}}}`)
	x.load()
	x.task("Copy changes…")
	x.says("Hard disk 1: ", "written, verified.")
	x.task("Cut over…").OnClick()
	got = x.confirm("Shut down and cut over")
	if got["action"] != "cutover" || got["_path"] != "/api/vmware/move" {
		t.Fatalf("cut over %s", mvJSON(got))
	}
	x.set(`{"running":false,"move":null}`)
	x.load()
	x.press("Move it with New migration")
	if strings.Join(x.migrated, ",") != "vm-1005" {
		t.Fatalf("migrated %q", x.migrated)
	}
	// Too little room holds the copy, not the cutover.
	x.press("Host default D:")
	if !x.task("Copy disks…").Disabled || x.task("Cut over…").Disabled {
		t.Fatal("a short volume should hold only the copy")
	}
}

func TestMoveVMsPrepare(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.open("FS01")
	x.task("Prepare VM…").OnClick()
	got := x.confirm("Prepare VM")
	if steps, _ := got["steps"].(map[string]any); got["_path"] != "/api/vmware/prepare" || got["vmId"] != "vm-1003" || steps["snapshots"] != true || steps["decrypt"] != false {
		t.Fatalf("prepare %s", mvJSON(got))
	}
	// It runs: vSphere's own percentage, live on the page.
	x.set(`{"running":true,"action":"prepare","prepareBatch":[{"id":"vm-1003","vm":"FS01","state":"running","step":"Deleting snapshots","task":"Remove all snapshots","percent":42,"startedAt":"2026-12-22T02:58:30Z"},{"id":"vm-1004","vm":"SQL01","state":"waiting"}]}`)
	x.load()
	x.says("Preparing on VMware", "1 min 30 s", "Remove all snapshots: 42% (as vSphere reports it)")
	x.shot("move-vms-preparing", 1366, 768)
	// The list shows the whole batch.
	x.s.SelectVMs([]string{"vm-1003", "vm-1005", "vm-2001"})
	x.u.Layout()
	if got := mvSays(x.s.head.batch); !strings.Contains(got, "Prepare on VMware: 0 of 2 done") || !strings.Contains(got, "SQL01: Waiting") {
		t.Fatalf("batch:\n%s", got)
	}
	x.shot("move-vms-batch", 1366, 768)
	// Prepare the selected VMs.
	x.set(`{"running":false,"prepareBatch":null}`)
	x.load()
	x.s.OpenPrepare([]string{"vm-1003", "vm-1005", "vm-2001"})
	x.u.Layout()
	x.shot("move-vms-prepare-many", 1366, 768)
	b := findButtonUI(x.u, "Prepare 1 VM…")
	if b == nil || b.Disabled {
		t.Fatalf("bulk prepare: %s", mvSays(x.s.inv.bulkBody))
	}
	b.OnClick()
	x.u.Layout()
	got = x.confirm("Prepare 1 VM")
	if mvJSON(got["items"]) != `[{"steps":{"decrypt":false,"removeTpm":false,"shutdown":false,"snapshots":true},"vmId":"vm-1003"}]` || got["confirm"] != "1 VM" {
		t.Fatalf("bulk %s", mvJSON(got))
	}
}

const mvConnected = `{"hvRemote":{"connected":true,"serial":2,"host":"hvclu01.example.com","user":"EXAMPLE\\hvadmin","message":"","info":{"host":"hvclu01.example.com","computer":"HV01","cluster":"HVCLU01","clusterModule":true,"supported":true,"support":"Windows Server 2022 can run this VM.",
 "vhdPath":"C:\\ClusterStorage\\Volume1","vmPath":"C:\\ClusterStorage\\Volume1\\VMs","nodes":[{"name":"HV01","state":"Up"},{"name":"HV02","state":"Up"},{"name":"HV03","state":"Down"}],
 "volumes":[{"path":"C:\\ClusterStorage\\Volume1","freeBytes":5386962731008,"totalBytes":8796093022208,"csv":true},{"path":"D:\\","freeBytes":1099511627776,"totalBytes":2199023255552}],
 "switches":[{"name":"vSwitch-Prod","type":"External"}],"vms":["PRINT01"],"warnings":["HV03 is down."]}}}`

func TestMoveVMsRemote(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.open("APP01")
	x.press("Another Hyper-V host or cluster")
	x.says("1. Connect to the Hyper-V host or cluster", "Works with", "On this computer")
	if x.has("Copy disks…") {
		t.Fatal("nothing to copy to before Connect")
	}
	x.shot("move-vms-remote-connect", 1366, 1200)
	x.s.mv.shared["hv"].fields["host"].SetValue("hvclu01.example.com")
	x.press("Connect")
	x.wait(func() bool { return x.api.lastPost()["_path"] == "/api/hvremote/connect" })
	if p := x.api.lastPost(); p["host"] != "hvclu01.example.com" || p["user"] != "" || p["password"] != "" {
		t.Fatalf("connect %s", mvJSON(p))
	}
	x.wait(func() bool { return !x.s.busy })
	x.set(`{"running":false}`)
	x.set(mvConnected)
	x.load()
	x.says("Connected to HV01 in failover cluster HVCLU01 as EXAMPLE\\hvadmin. Windows Server 2022 can run this VM.", "HV03 is down.", "2. Choose the node and storage", "3. How the disks get to the node", "4. Copy, then cut over")
	x.shot("move-vms-remote", 1366, 3000)
	x.shot("move-vms-remote-800", 800, 600)
	x.press("Drive D:")
	x.press("Through a receiver on the node")
	x.says("Receiver address (host:port)", "Pairing code", "Thumbprint")
	f := x.s.mv.shared["hv"]
	f.recv.Address.SetValue("hv01.example.com:8443")
	f.recv.Code.SetValue("ABCDE-FGHIJ-KLMNO-PQRST")
	x.task("Copy disks…").OnClick()
	got := x.confirm("Copy disks")
	if got["_path"] != "/api/hvremote/move" || got["node"] != "HV01" || got["copyFolder"] != `D:\Hyper-V\APP01` || got["vmFolder"] != "" || got["path"] != "receiver" || got["address"] != "hv01.example.com:8443" || got["code"] == "" || got["keepMac"] != true {
		t.Fatalf("copy %s", mvJSON(got))
	}
	x.wait(func() bool { return !x.s.busy && f.recv.Code.Value == "" })
	x.set(`{"running":false}`)
	x.load()
	x.press("Over the node's administrative share")
	x.press("Forget")
	x.wait(func() bool { return x.api.lastPost()["_path"] == "/api/hvremote/forget" })
}

func TestMoveVMsTarget(t *testing.T) {
	for _, target := range []string{"proxmox", "nutanix", "scale", "physical"} {
		x := newMvTest(t, ui.Size{W: 1366, H: 768})
		x.s.targetLocal, x.s.m.target = target, target
		if x.s.m.plan != nil {
			x.s.m.plan["target"] = target
		}
		x.open("APP01")
		x.shot("move-vms-"+target, 1366, 2600)
		if target == "physical" {
			x.says("Move this VM to a physical server", "1. Receiver media", "2. Receiver", "3. Copy and cut over", "Check receiver")
			continue
		}
		x.press("Connect")
		x.says("Type the server and the user name or token ID.")
		c := x.s.mv.shared["target|"+target]
		c.fields["server"].SetValue("pve1.example.com")
		c.fields["user"].SetValue("migrate@pve!move")
		c.fields["password"].SetValue("fictional")
		x.press("Connect")
		x.wait(func() bool { return x.api.lastPost()["_path"] == "/api/vmware/target/connect" && !x.s.busy })
		if p := x.api.lastPost(); p["platform"] != target || p["server"] != "pve1.example.com" || p["password"] != "fictional" || c.raw("password") != "" {
			t.Fatalf("connect %s", mvJSON(p))
		}
		x.set(`{"target":{"platform":"` + target + `","server":"pve1.example.com","user":"migrate@pve!move","connected":true,"iso":"local/receiver-app01.iso","mediaPath":"D:\\Media\\receiver.iso","receivers":{},"created":{},
		 "inventory":{"version":"8.2.4","storages":[{"id":"local-zfs","name":"local-zfs","detail":"1.2 TB free"}],"networks":[{"id":"vmbr0","name":"vmbr0"},{"id":"vmbr1","name":"vmbr1"}]}}}`)
		x.load()
		x.says("Connected to pve1.example.com: 8.2.4.", "Uploaded: local/receiver-app01.iso")
		x.press("Create VM…")
		got := x.confirm("Create VM")
		if got["_path"] != "/api/vmware/target/create" || got["vmId"] != "vm-1005" || got["name"] != "APP01" || got["bus"] != "virtio" || !strings.Contains(mvJSON(got["networks"]), `"network":"vmbr0"`) {
			t.Fatalf("create %s", mvJSON(got))
		}
		// Created, waiting for its receiver, then paired.
		x.wait(func() bool { return !x.s.busy })
		x.set(`{"running":false,"target":{"platform":"` + target + `","server":"pve1.example.com","connected":true,"iso":"local/receiver-app01.iso","receivers":{},
		 "created":{"vm-1005":{"platform":"` + target + `","pairingName":"pair-app01","vm":{"id":"101","name":"APP01"}}}}}`)
		x.load()
		x.says("Pairs by itself", "[Pair by hand instead]", "as APP01 (101)")
		x.shot("move-vms-"+target+"-created", 1366, 2600)
		x.task("Copy disks…").OnClick()
		if got := x.confirm("Copy disks"); got["_path"] != "/api/vmware/target/move" || got["action"] != "copy" || got["quiesce"] != true {
			t.Fatalf("copy %s", mvJSON(got))
		}
	}
}

func TestMoveVMsProgress(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.open("APP01")
	x.set(`{"running":true,"action":"move","moveStatus":{"vmId":"vm-1005","vm":"APP01","action":"cutover","state":"running","stage":"copy","stages":["connect","shutdown","copy","cleanup","create"],"detail":"Hard disk 2 (2 of 2)","started":"2026-12-22T02:50:00Z"},
	 "transfers":[{"id":"move-vm-1005|1","kind":"move","source":"APP01 (Hard disk 1)","target":"C:\\ClusterStorage\\Volume1\\APP01\\disk1.vhdx","state":"done","verified":true,"percent":100,"bytesRead":1073741824,"started":"2026-12-22T02:51:00Z"},
	  {"id":"move-vm-1005|2","kind":"move","source":"APP01 (Hard disk 2)","target":"C:\\ClusterStorage\\Volume1\\APP01\\disk2.vhdx","state":"running","percent":50,"bytesRead":2147483648,"bytesPerSecond":104857600,"etaSeconds":600,"chunks":100,"done":50,"started":"2026-12-22T02:55:00Z"}]}`)
	x.load()
	x.says("Cutting over APP01", "✓ Connect to the source", "▶ Copy the disks", "75% of the copy, 3.0 GB read, 100 MB/s, ", "left on this disk", "Running for 10 min", "Disks being copied", "1 disk copying, 50% overall", "to C:\\ClusterStorage\\Volume1\\APP01\\disk2.vhdx")
	x.shot("move-vms-progress", 1366, 2600)
	// A copy that failed on disks needing consolidation offers it.
	x.set(`{"running":false,"moveStatus":{"vmId":"vm-1005","vm":"APP01","action":"copy","state":"failed","stage":"snapshot","stages":["connect","snapshot","copy"],"started":"2026-12-22T02:50:00Z","finished":"2026-12-22T02:50:40Z","result":"The snapshot failed. Consolidate the disks, then copy again."},"transfers":[]}`)
	x.load()
	x.says("Failed", "✕ Take the replication snapshot", "Took 40 s.", "Consolidate the disks, then copy again.")
	x.task("Consolidate disks…").OnClick()
	if got := x.confirm("Consolidate disks"); got["_path"] != "/api/vmware/prepare" || mvJSON(got["steps"]) != `{"snapshots":true}` {
		t.Fatalf("consolidate %s", mvJSON(got))
	}
}

func TestMoveVMsAfterCutover(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.open("APP01")
	guest := ""
	x.s.OpenGuest = func(vm, host string) { guest = vm + "@" + host }
	// A fix-up that failed, before this tool's own cutover is known.
	x.set(`{"fixups":[{"vm":"APP01","hyperVId":"6f1c7a3e","host":"HV01","via":"PowerShell Direct on HV01","state":"failed","message":"The guest did not answer.","started":"2026-12-22T02:30:00Z","steps":[{"step":"IP settings","status":"done","message":"Put back."},{"step":"Activation","status":"failed","message":"Not activated."}]}]}`)
	x.load()
	x.says("Not fixed up", "The guest did not answer.", "[2 steps · 1 to check]", "[Fix up now]", "[Fix up without an account…]", "[Mark as fixed up]")
	x.press("Open Prepare and fix up")
	if guest != "APP01@HV01" {
		t.Fatalf("guest %q", guest)
	}
	x.press("Fix up now")
	x.wait(func() bool { return x.api.lastPost()["_path"] == "/api/vmware/guest-auto/run" })
	if p := x.api.lastPost(); p["vm"] != "APP01" || p["hyperVId"] != "6f1c7a3e" || p["host"] != "HV01" {
		t.Fatalf("fix up %s", mvJSON(p))
	}
	x.wait(func() bool { return !x.s.busy })
	// Cut over by this tool: the after-cutover checklist and Roll back.
	x.set(`{"move":{"vm":"APP01","cutover":true,"hyperVId":"6f1c7a3e","node":"HV01","hyperV":{"generation":2,"clusterResult":"CLUSTER-ROLE-ADDED"},"round":{"disks":[{"label":"Hard disk 1","mode":"changes","bytesWritten":1073741824,"verified":true}]}},
	 "rollback":{"running":"","records":[{"id":"r9","name":"APP01","state":"ready","source":{"kind":"vmware","server":"vcenter.example.com","name":"APP01"},"new":{"hyperVId":"6f1c7a3e"}}]}}`)
	x.load()
	x.says("Moved to Hyper-V (HV01). One step needs you.", "Copy verified", "Highly available", "Fixed up")
	if k := x.task("Roll back…"); k.OnClick == nil {
		t.Fatal("roll back")
	}
	if p := x.s.inv.tasks.Primary; p != nil && p.Text == "Roll back…" {
		t.Fatal("Roll back is never the main task")
	}
	x.shot("move-vms-cutover", 1366, 2600)
}

func TestMoveVMsBusyAndPlace(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	opened := ""
	x.s.OpenTool = func(tool string) { opened = tool }
	x.set(`{"planCopy":{"plans":["Head Office"],"servers":["vcenter.example.com"],"vms":2,"cutover":false}}`)
	x.load()
	h := x.s.head
	if h.busy.Hidden || h.busyText.Text != "Migration plan “Head Office” is copying 2 VMs from vcenter.example.com. Steps here that change VMs or this computer are available again when it finishes." {
		t.Fatalf("busy %v %q", h.busy.Hidden, h.busyText.Text)
	}
	h.busyOpen.OnClick()
	if opened != "servers" {
		t.Fatalf("opened %q", opened)
	}
	x.open("APP01")
	if !x.task("Cut over…").Disabled || !x.task("Prepare VM…").Disabled {
		t.Fatal("a plan's copy should hold the steps")
	}
	x.shot("move-vms-busy", 1366, 768)
	if !x.s.message.Hidden {
		t.Fatalf("the read message shows: %q", x.s.message.Text)
	}
	// Its own step shows no notice, and Stop.
	x.set(`{"planCopy":null,"running":true,"action":"move"}`)
	x.load()
	if !h.busy.Hidden || h.log.Bar.Hidden {
		t.Fatal("its own copy needs Stop and no notice")
	}
	x.set(`{"running":false,"action":""}`)
	x.load()
	// Move VMs lists none of Discovery's own tasks; a VM's Move tab stays
	// the one shown for the next VM.
	x.open("WEB01")
	for _, l := range []string{"Move this VM", "Migrate in New migration", "Check readiness", "Write report…"} {
		if x.has(l) {
			t.Errorf("%q belongs to Discovery", l)
		}
	}
	x.s.inv.openRef(vmRef{kind: "vm", id: "vm-1007"}, "", true)
	if x.s.inv.curTab != "move" {
		t.Fatalf("tab %q", x.s.inv.curTab)
	}
	x.s.inv.showTab("summary")
	x.task("Prepare on VMware").OnClick()
	if x.s.inv.curTab != "move" {
		t.Fatalf("Prepare on VMware shows %q", x.s.inv.curTab)
	}
	// What is typed stays through state reads.
	f := x.s.mv.own("local", "vm-1007").fields["folder"]
	f.SetValue(`E:\VMs\WEB01`)
	x.set(`{"hyperVHere":false}`)
	x.load()
	if x.s.mv.own("local", "vm-1007").fields["folder"].Value != `E:\VMs\WEB01` {
		t.Fatal("the folder typed was lost")
	}
	// A computer that is no Hyper-V host starts on the other choice.
	x.says("1. Connect to the Hyper-V host or cluster")
	x.press("This computer is the Hyper-V host")
	x.says("This computer is not a Hyper-V host.")
}

// Discovery's own screen has no Move tab, and its Move this VM hands over.
func TestMoveTabStaysOutOfDiscovery(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.open("APP01")
	x.u.Ctx.Theme = ui.Dark
	x.u.Layout()
	x.shot("move-vms-tab-dark", 1366, 768)

	s := newVmPlatforms(x.api, false)
	s.Post, s.Now = x.q.post, x.s.Now
	if s.mv != nil || s.head != nil {
		t.Fatal("Discovery carries no Move parts")
	}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	s.stop = make(chan struct{})
	done := false
	go func() { s.load(); x.q <- func() { done = true } }()
	x.wait(func() bool { return done && s.m.inv != nil })
	s.inv.openRef(vmRef{kind: "vm", id: "vm-1005"}, "", true)
	u.Layout()
	for _, tab := range s.inv.tabs.Items {
		if tab.ID == "move" {
			t.Fatal("Discovery's VM page shows a Move tab")
		}
	}
}

// What is typed on a VM's Move tab stays with that VM (rule 369); the
// connection, the node and the storage carry over to the next.
func TestMoveVMsKeepsFormsPerVM(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.set(mvConnected)
	x.load()
	tick := func(prefix string) *ui.Checkbox {
		t.Helper()
		cb, _ := mvFindW(x.s.inv.body, func(w ui.Widget) bool {
			c, ok := w.(*ui.Checkbox)
			return ok && strings.HasPrefix(c.Text, prefix)
		}).(*ui.Checkbox)
		if cb == nil {
			t.Fatalf("no %q", prefix)
		}
		return cb
	}
	x.open("APP01")
	x.press("Cluster Shared Volume")
	for prefix, on := range map[string]bool{"Keep the VMware MAC": false, "Quiesce": false} {
		cb := tick(prefix)
		cb.Checked = on
		cb.OnChange(on)
	}
	if !tick("Make it highly available").Checked {
		t.Fatal("the volume should tick highly available")
	}
	x.open("WEB01")
	own := x.s.mv.own("remote", "vm-1007")
	if !tick("Keep the VMware MAC").Checked || tick("Make it highly available").Checked || own.val("folder") != "" {
		t.Fatal("APP01's choices carried over to WEB01")
	}
	x.open("APP01")
	if tick("Keep the VMware MAC").Checked || tick("Quiesce").Checked || !tick("Make it highly available").Checked {
		t.Fatal("APP01's own choices were lost")
	}

	// Another platform: the name and receiver are the VM's, the storage not.
	x.s.targetLocal, x.s.m.target = "proxmox", "proxmox"
	x.s.m.plan["target"] = "proxmox"
	x.open("APP01")
	a := x.s.mv.own("target|proxmox", "vm-1005")
	a.fields["name"].SetValue("APP01-NEW")
	a.recv.Address.SetValue("192.0.2.50:8443")
	x.s.mv.shared["target|proxmox"].fields["storage"].SetValue("fast-ssd")
	x.open("WEB01")
	b := x.s.mv.own("target|proxmox", "vm-1007")
	if b.val("name") != "WEB01" || b.recv.Address.Value != "" || x.s.mv.shared["target|proxmox"].val("storage") != "fast-ssd" {
		t.Fatalf("name %q address %q", b.val("name"), b.recv.Address.Value)
	}
	// The same VM id on another server is another VM.
	x.s.m.inv["server"] = "vc02.example.com"
	if x.s.mv.own("target|proxmox", "vm-1005") == a {
		t.Fatal("two servers share a form")
	}
}
