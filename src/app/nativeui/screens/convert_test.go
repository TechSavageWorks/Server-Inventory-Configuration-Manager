package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type cvAPI struct {
	mu    sync.Mutex
	state string
	posts []map[string]any
}

const cvFormatsJSON = `[{"id":"vhdx","name":"VHDX","extension":".vhdx","use":"Hyper-V, Windows Server 2012 and later","limit":70368744177664},
 {"id":"vhd","name":"VHD","extension":".vhd","use":"Older Hyper-V and Azure","limit":2190433320960},
 {"id":"vmdk","name":"VMDK","extension":".vmdk","use":"VMware ESXi and Workstation","limit":0},
 {"id":"qcow2","name":"qcow2","extension":".qcow2","use":"Proxmox VE, Nutanix AHV and KVM","limit":0},
 {"id":"raw","name":"Raw image","extension":".img","use":"Scale HyperCore and any tool that reads raw disks","limit":0}]`

func (a *cvAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state
	if st == "" {
		st = `{"convert":{"status":"idle","formats":` + cvFormatsJSON + `}}`
	}
	return json.Unmarshal([]byte(st), out)
}

func (a *cvAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	switch path {
	case "/api/convert/inspect":
		return json.Unmarshal([]byte(`{"ok":true,"info":{"path":"D:\\VMs\\app01\\app01.vmdk","format":"vmdk","formatName":"VMDK","variant":"monolithic sparse","virtualSize":3221225472000,"dataBytes":85899345920,"chain":["app01-000001.vmdk","app01.vmdk"],"notes":["The snapshot chain is merged into one disk."]},
		 "boot":{"partitionStyle":"MBR","firmware":"bios"},"suggested":"D:\\VMs\\app01\\app01.vhdx"}`), out)
	case "/api/convert/localdisks":
		return json.Unmarshal([]byte(`{"ok":true,"disks":[{"number":0,"size":256060514304,"system":true,"volumes":[{"mounts":["C:\\"]}]},{"number":1,"size":1000204886016,"volumes":[{"mounts":["E:\\"]}]}]}`), out)
	}
	if out != nil {
		return json.Unmarshal([]byte(`{"ok":true}`), out)
	}
	return nil
}

func TestConvert(t *testing.T) {
	api := &cvAPI{}
	c := NewConvert(api)
	q := make(uiThread, 64)
	c.Post = q.post
	c.Now = func() time.Time { return time.UnixMilli(1766332800000 + 754000) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), c)
	u.Resize(ui.Size{W: 1366, H: 768})
	go c.load()
	q.drain(func() bool { return c.state != nil })
	u.Layout()
	if len(c.grid.Choices) != 5 || c.grid.Selected != 0 || !c.start.Disabled || c.summary.Text != "Choose a disk to convert." {
		t.Fatalf("start %d %d %v %q", len(c.grid.Choices), c.grid.Selected, c.start.Disabled, c.summary.Text)
	}
	c.starting = true
	if c.render(); !strings.HasPrefix(c.summary.Text, "Checking the disk and the target.") {
		t.Fatal(c.summary.Text)
	}
	c.starting = false
	c.render()
	// Up to 720 px high the formats show only their names, as in the page.
	tall := c.grid.Bounds.H
	u.Resize(ui.Size{W: 1366, H: 720})
	u.Layout()
	if low := c.grid.Bounds.H; low >= tall-10 {
		t.Fatalf("formats in a low window: %v, in a tall one %v", low, tall)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	c.source.SetValue(`D:\VMs\app01\app01.vmdk`)
	c.doInspect()
	q.drain(func() bool { return c.info != nil })
	if c.target.Value != `D:\VMs\app01\app01.vhdx` || c.start.Disabled || c.summary.Text != "Ready to convert to VHDX." {
		t.Fatalf("after check %q %v %q", c.target.Value, c.start.Disabled, c.summary.Text)
	}
	// VHD holds at most 2 TB; this disk is 3 TB.
	if !c.grid.Choices[1].Faded || !strings.HasPrefix(c.grid.Choices[1].Tooltip, "VHD holds at most") {
		t.Fatalf("vhd %+v", c.grid.Choices[1])
	}
	c.chooseFormat("qcow2")
	if c.target.Value != `D:\VMs\app01\app01.qcow2` {
		t.Fatalf("target %q", c.target.Value)
	}
	c.chooseFormat("vhdx")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "convert")
	c.listLocal()
	q.drain(func() bool { return c.localShown })
	if len(c.localBox.Children) != 3 {
		t.Fatalf("local %d", len(c.localBox.Children))
	}
	c.verify.Checked = false
	c.doStart()
	q.drain(func() bool { return !c.pending })
	var got map[string]any
	for _, p := range api.posts {
		if p["_path"] == "/api/convert/start" {
			got = p
		}
	}
	if got == nil || got["format"] != "vhdx" || got["verify"] != false || got["target"] != `D:\VMs\app01\app01.vhdx` {
		t.Fatalf("start %v", got)
	}
	// A running conversion: the bar, the stats and Stop.
	api.mu.Lock()
	api.state = `{"running":true,"convert":{"running":true,"status":"running","task":"convert","target":"D:\\VMs\\app01\\app01.vhdx","startedAtUnixMs":1766332800000,
	 "message":"Copying data","formats":` + cvFormatsJSON + `,"progress":{"pass":1,"chunks":200,"done":84,"bytesRead":36507222016,"bytesWritten":34359738368,"changed":84},"log":["12:00:01 Started","12:00:02 Reading the chain"]}}`
	api.mu.Unlock()
	go c.load()
	q.drain(func() bool { return c.state != nil && c.state.Convert.Running })
	if c.prog.Hidden || c.runTitle.Text != "Converting 42%" || c.stopB.Hidden || !c.start.Disabled || c.runAge.Text != "00:12:34" {
		t.Fatalf("running %v %q %v %q", c.prog.Hidden, c.runTitle.Text, c.stopB.Hidden, c.runAge.Text)
	}
	if !strings.Contains(c.stats.Text, "Changed chunks: 84") || c.summary.Text != "Converting. Updates, collections and other steps wait until it finishes." {
		t.Fatalf("stats %q %q", c.stats.Text, c.summary.Text)
	}
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	c.openLog()
	if c.logW == nil || !strings.Contains(c.logW.text.Value, "Reading the chain") {
		t.Fatal("log drawer")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "convert-running")
}

func TestConvertFixUps(t *testing.T) {
	api := &cvAPI{}
	api.state = `{"isAdministrator":true,"convert":{"status":"success","task":"repair","serial":7,"message":"Fix-ups applied. Undo puts the old values back.","formats":` + cvFormatsJSON + `,
	 "result":{"target":"E:\\Hyper-V\\app01.vhdx"},
	 "repairTargets":[{"id":"hyperv","label":"Hyper-V"},{"id":"scale","label":"Scale HyperCore","virtio":true},{"id":"physical","label":"A physical server"}],"repairTarget":"scale",
	 "repair":{"boot":{"firmware":"bios","partitionStyle":"MBR"},"windows":[{"productName":"Windows Server 2019 Standard","build":17763,"architecture":"amd64","vmwareTools":true,
	   "drivers":[{"name":"viostor","present":true,"start":0,"file":true},{"name":"storahci","present":true,"start":3,"file":true}]}],
	  "findings":[{"severity":"good","message":"VirtIO block starts at boot."},{"severity":"warning","message":"VMware Tools is still installed; uninstall it after the first start."}],
	  "applied":{"changes":[{"key":"HKLM\\SYSTEM\\ControlSet001\\Services\\viostor","name":"Start","new":0}]}}}}`
	c := NewConvert(api)
	q := make(uiThread, 64)
	c.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), c)
	u.Resize(ui.Size{W: 1366, H: 768})
	go c.load()
	q.drain(func() bool { return c.state != nil })
	u.Layout()
	f := c.fix
	if f.target.Value != "scale" || f.driversLbl.Text != "VirtIO drivers folder" || f.path.Value != `E:\Hyper-V\app01.vhdx` {
		t.Fatalf("fix %q %q %q", f.target.Value, f.driversLbl.Text, f.path.Value)
	}
	if f.result.Hidden || f.status.Text != "Fix-ups applied. Undo puts the old values back." || len(f.result.Children) != 4 {
		t.Fatalf("result %v %q %d", f.result.Hidden, f.status.Text, len(f.result.Children))
	}
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	f.open()
	f.drivers.SetValue(`F:\`)
	f.tools.Checked = true
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "convert-fixups")
	f.send("apply")
	q.drain(func() bool { return !c.pending })
	var got map[string]any
	for _, p := range api.posts {
		if p["_path"] == "/api/convert/repair" {
			got = p
		}
	}
	if got == nil || got["mode"] != "apply" || got["target"] != "scale" || got["disableVMwareTools"] != true || len(got["drivers"].([]any)) != 1 {
		t.Fatalf("repair %v", got)
	}
}

func TestConvertSend(t *testing.T) {
	api := &cvAPI{}
	api.state = `{"ui":{"confirmStyle":"tick"},"convert":{"status":"success","task":"convert","formats":` + cvFormatsJSON + `,"result":{"target":"E:\\Converted\\app01-flat.vhdx"},
	 "send":{"platforms":[{"id":"vsphere","name":"ESXi or vCenter","detail":"Uploads a VMDK and registers the VM"},{"id":"hyperv","name":"Hyper-V on this computer"},{"id":"proxmox","name":"Proxmox VE"}],
	  "platform":"vsphere","server":"vcenter.example.com","user":"administrator@vsphere.local","connected":true,"version":"vCenter 8.0",
	  "vsphere":{"datacenters":["DC1"],"computes":[{"id":"domain-c7","name":"Cluster01"},{"id":"host-12","name":"esx01.example.com"}],"datastores":[{"id":"ds-1","name":"SAN01","detail":"2.1 TB free"}],"networks":[{"id":"net-1","name":"VM Network"}]}}}}`
	c := NewConvert(api)
	q := make(uiThread, 64)
	c.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), c)
	u.Resize(ui.Size{W: 1366, H: 768})
	go c.load()
	q.drain(func() bool { return c.state != nil })
	u.Layout()
	s := c.send
	if s.platform.Value != "vsphere" || s.vm.Hidden || s.name.Value != "app01" || s.folder.Value != `E:\Converted` {
		t.Fatalf("send %q %v %q %q", s.platform.Value, s.vm.Hidden, s.name.Value, s.folder.Value)
	}
	if len(s.compute.Options) != 2 || s.storage.Options[0].Text != "SAN01 (2.1 TB free)" || s.network.Options[0].Text != "Not connected" || s.storL.Text != "Datastore" {
		t.Fatalf("choices %v %v", s.compute.Options, s.storage.Options)
	}
	if !s.goB.Disabled || s.tick.Text != "I understand app01 is created on the destination" {
		t.Fatalf("go %v %q", s.goB.Disabled, s.tick.Text)
	}
	s.tick.Checked = true
	c.render()
	if s.goB.Disabled {
		t.Fatal("Send stays off after the tick")
	}
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	s.open()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "convert-send")
	s.doSend()
	q.drain(func() bool { return !c.pending })
	var got map[string]any
	for _, p := range api.posts {
		if p["_path"] == "/api/convert/send" {
			got = p
		}
	}
	spec, _ := got["spec"].(map[string]any)
	if got == nil || got["confirm"] != "app01" || spec["controller"] != "lsilogicsas" || spec["compute"] != "domain-c7" || spec["memoryMiB"] != 4096.0 || spec["windows"] != true {
		t.Fatalf("send %v", got)
	}
	// Proxmox asks for an API token and its node.
	s.platform.Value = "proxmox"
	c.render()
	if s.userL.Text != "API token ID (user@realm!token)" || s.nodeF.Hidden || !s.vm.Hidden {
		t.Fatalf("proxmox %q %v %v", s.userL.Text, s.nodeF.Hidden, s.vm.Hidden)
	}
	s.pass.SetValue("secret-example")
	s.doConnect("")
	if s.pass.Value != "" {
		t.Fatal("password kept after Connect")
	}
	q.drain(func() bool { return !c.pending })
}

func TestConvertSendTyped(t *testing.T) {
	api := &cvAPI{}
	api.state = `{"ui":{"confirmStyle":"typed"},"convert":{"status":"idle","formats":` + cvFormatsJSON + `,"result":{"target":"E:\\Converted\\app01.vhdx"},
	 "send":{"platforms":[{"id":"hyperv","name":"Hyper-V on this computer"}],"platform":"hyperv","connected":true,"hyperVHere":true,"switches":[{"id":"External","name":"External"}]}}}`
	c := NewConvert(api)
	q := make(uiThread, 64)
	c.Post = q.post
	go c.load()
	q.drain(func() bool { return c.state != nil })
	defer noteConfirmStyle("tick")
	s := c.send
	s.tick.Measure(&ui.Ctx{}, ui.Size{W: 400})
	if !s.tick.Typed() || !s.goB.Disabled {
		t.Fatalf("typed style %v %v", s.tick.Typed(), s.goB.Disabled)
	}
	if s.tick.Value() != "" {
		t.Fatal("value before typing")
	}
}
