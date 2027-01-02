package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Fictional data: APP01 moved from VMware to the Hyper-V host HV01.

const gtStateDirect = `{"computerName":"HV01","signedInAccount":"EXAMPLE\\admin","isAdministrator":true,"ui":{"confirmStyle":"tick"},
 "vmware":{"hyperVHere":true,"guestSerial":3,"inventorySerial":5,
  "guestTarget":{"mode":"direct","modeName":"PowerShell Direct","label":"APP01","vm":"APP01","user":"EXAMPLE\\admin","hasPassword":true,"kept":"vcenter","keptSource":"vCenter","keptAt":"2026-12-20T15:00:00Z"},
  "guestAuto":{"user":"EXAMPLE\\admin","hasPassword":true},
  "linuxFix":{"accounts":[{"key":"vm:web02","user":"root","address":"192.0.2.52"}],
   "runs":[{"key":"vm:web02","vm":"WEB02","address":"192.0.2.52","mode":"fixup","modeTitle":"Fix up after the cutover","state":"running","message":"Installing the Hyper-V daemons.","started":"2026-12-21T16:38:00Z",
     "steps":[{"step":"Network","status":"done","message":"eth0 keeps 192.0.2.52/24."},{"step":"VMware Tools","status":"warning","message":"open-vm-tools is still running."}]}]}}}`

const gtGuest = `{"ok":true,"serial":3,"result":{
 "State":{"ComputerName":"APP01","Domain":"example.com","OperatingSystem":"Windows Server 2019 Standard","Firmware":"UEFI","SecureBoot":true,"Platform":{"Name":"Hyper-V"},
  "Adapters":[{"InterfaceIndex":7,"Name":"Ethernet 2","Description":"Microsoft Hyper-V Network Adapter","MacAddress":"00-15-5D-01-02-03","Addresses":[{"Address":"169.254.10.4","PrefixLength":16,"Origin":"WellKnown"}]}],
  "Disks":[{"Number":0,"FriendlyName":"Msft Virtual Disk","SizeBytes":137438953472,"IsBoot":true,"IsSystem":true},{"Number":1,"FriendlyName":"Msft Virtual Disk","SizeBytes":536870912000,"IsOffline":true,"OfflineReason":"Policy"}],
  "VmwareTools":{"Installed":true,"Version":"12.3.0"}},
 "Capture":{"CapturedAt":"2026-12-20T15:00:00Z","Findings":[{"Severity":"warning","Message":"BitLocker is off on every drive."}],
  "State":{"Adapters":[{"Name":"Ethernet0","MacAddress":"00-50-56-AA-BB-CC","Static":true,"Addresses":[{"Address":"192.0.2.40","PrefixLength":24,"Origin":"Manual"}],"Gateways":[{"NextHop":"192.0.2.1"}]}]}},
 "TargetChecks":[{"Target":"hyperv","Severity":"good","Message":"The Hyper-V storage and network drivers are in the driver store."}],
 "Ghosts":[{"InstanceId":"PCI\\VEN_15AD&DEV_07B0\\1","Description":"vmxnet3 Ethernet Adapter","Vmware":true}],
 "MissingAddresses":["192.0.2.40"],
 "Activation":{"Severity":"warning","Message":"Windows is not activated.","Licensed":false,"Channel":"Volume:GVLK","Status":"Notification","CanActivate":true},
 "RollbackAvailable":false}}`

const gtVMs = `{"vms":[{"name":"APP01","id":"8a2e0c11-0000-4000-8000-000000000001","state":"Running","cutOver":"2026-12-20T16:00:00Z","via":"Move VMs","fix":"warning"},{"name":"TEST05","id":"8a2e0c11-0000-4000-8000-000000000002","state":"Off"}]}`

const gtInv = `{"inventory":{"serverType":"vCenter","vms":[
 {"id":"vm-101","name":"APP01","source":"vmware","guestOs":"Microsoft Windows Server 2019","biosUuid":"4211aaaa-bbbb-cccc-dddd-eeeeffff0001","biosSerial":"APP01-SERIAL","nics":[{"guestKnown":true,"ipAddresses":["192.0.2.40"]}]},
 {"id":"vm-102","name":"WEB02","source":"vmware","guestOs":"Ubuntu Linux (64-bit)","nics":[{"guestKnown":true,"ipAddresses":["192.0.2.52"]}]}]},
 "plan":{"target":"hyperv"}}`

type gtAPI struct{ dkAPI }

func (a *gtAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	body := a.state
	switch {
	case path == "/api/vmware/guest":
		body = gtGuest
	case strings.HasPrefix(path, "/api/vmware/guest-target/vms"):
		body = gtVMs
	case path == "/api/vmware/inventory":
		body = gtInv
	}
	a.mu.Unlock()
	return json.Unmarshal([]byte(body), out)
}

func newGtTest(t *testing.T, state string, size ui.Size) (*GuestFix, *gtAPI, *ui.UI, uiThread) {
	t.Helper()
	api := &gtAPI{dkAPI{state: state, answers: map[string]string{}}}
	g := NewGuestFix(api)
	q := make(uiThread, 64)
	g.Post = q.post
	g.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 40, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), g)
	u.Resize(size)
	g.ctx = &u.Ctx
	go g.load()
	q.drain(func() bool { return g.st != nil && g.result != nil && g.inv != nil && len(g.vms) > 0 })
	u.Layout()
	return g, api, u, q
}

func TestGuestFixSignIn(t *testing.T) {
	g, _, u, _ := newGtTest(t, gtStateDirect, ui.Size{W: 1366, H: 768})
	if g.mode() != "direct" || g.machines.Selected != 0 {
		t.Fatalf("the target's mode is picked: %q %d", g.mode(), g.machines.Selected)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "guest-machine")
	g.goStep(1)
	u.Layout()
	if g.vmName.Value != "APP01" || g.vmPick.Value != "APP01" {
		t.Fatalf("the VM is filled and picked: %q %q", g.vmName.Value, g.vmPick.Value)
	}
	if g.vmPick.Options[1].Group != "Cut over by this application" || !strings.Contains(g.vmPick.Options[1].Text, "by Move VMs") {
		t.Fatalf("cut-over VMs first: %+v", g.vmPick.Options[1])
	}
	if g.offline.Hidden || g.offlineB.Disabled {
		t.Fatal("Fix up without an account is offered for a listed VM")
	}
	if g.use.Hidden || g.use.Disabled {
		t.Fatalf("Sign in and continue shows: %q", g.why.Text)
	}
	if g.signIn.isCurrent() {
		t.Fatal("PowerShell Direct needs an account of the VM")
	}
	if !g.signedIn() {
		t.Fatal("the machine chosen is the one signed in")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "guest-signin")
	g.goStep(2)
	u.Layout()
	if !g.captureB.Hidden || g.recordNote.Hidden || !strings.Contains(g.recordNote.Text, "recorded from vCenter") {
		t.Fatalf("a cut-over VM says which recording the fix-up uses: %q", g.recordNote.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "guest-record")
}

func TestGuestFixCheck(t *testing.T) {
	g, api, u, q := newGtTest(t, gtStateDirect, ui.Size{W: 1366, H: 768})
	g.goStep(3)
	u.Layout()
	if g.cards.Hidden || !g.empty.Hidden {
		t.Fatal("the cards show once the machine was read")
	}
	items := g.applyItems()
	if len(items) != 1 || items[0]["capture"] != "00-50-56-AA-BB-CC" || items[0]["interfaceIndex"] != 7 {
		t.Fatalf("the recorded adapter goes to the one there now: %v", items)
	}
	if g.applyB.Disabled || g.ghostsB.Disabled || g.disksB.Disabled || g.activateB.Disabled || g.toolsB.Disabled {
		t.Fatal("every fix is ready")
	}
	if got := gtChosen(g.diskChoices); len(got) != 1 || got[0] != "1" {
		t.Fatalf("only the offline data disk: %v", got)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "guest-check")
	u.Resize(ui.Size{W: 1024, H: 768})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "guest-check-1024")
	// Bring online asks with the machine's name, then posts the disk.
	ui.ConfirmStyle = "none"
	defer func() { ui.ConfirmStyle = "tick" }()
	g.askDisks()
	q.drain(func() bool { return api.last("/api/vmware/guest/online-disks") != nil })
	p := api.last("/api/vmware/guest/online-disks")
	if p == nil || p["confirm"] != "APP01" {
		t.Fatalf("online-disks %v", p)
	}
	if its, _ := p["items"].([]any); len(its) != 1 || its[0].(map[string]any)["number"] != float64(1) {
		t.Fatalf("items %v", p["items"])
	}
}

func TestGuestFixUseTarget(t *testing.T) {
	g, api, u, q := newGtTest(t, gtStateDirect, ui.Size{W: 1366, H: 768})
	g.pickMode("winrm")
	g.goStep(1)
	g.computer.SetValue("app01.example.com")
	g.computer.OnChange("app01.example.com")
	u.Layout()
	if !g.signIn.isCurrent() && g.signIn.reason() != "" {
		t.Fatal("PowerShell remoting can use the current sign-in")
	}
	g.signIn.cur.OnPick()
	g.useTarget()
	q.drain(func() bool { return api.last("/api/vmware/guest-target") != nil && !g.busy })
	p := api.last("/api/vmware/guest-target")
	if p == nil || p["mode"] != "winrm" || p["computer"] != "app01.example.com" || p["user"] != "" {
		t.Fatalf("guest-target %v", p)
	}
	if g.step != 2 {
		t.Fatalf("goes on to Record settings, got step %d", g.step)
	}
}

func TestGuestFixLinux(t *testing.T) {
	g, api, u, q := newGtTest(t, gtStateDirect, ui.Size{W: 1366, H: 768})
	g.PresetFor("WEB02", "192.0.2.52")
	if g.os != "linux" || g.lxVm.Value != "WEB02" || g.lxAddress.Value != "192.0.2.52" || g.lxUser.Value != "root" {
		t.Fatalf("a Linux VM opens the SSH sign-in: %q %q %q %q", g.os, g.lxVm.Value, g.lxAddress.Value, g.lxUser.Value)
	}
	if g.lxSignWhy() != "" {
		t.Fatalf("the held account signs in: %q", g.lxSignWhy())
	}
	g.goStep(2)
	g.lxMode.Value = "check"
	g.lxSync()
	u.Layout()
	if !g.runB.Disabled || !strings.Contains(g.lxWhy, "running") {
		t.Fatalf("a running fix-up holds Run: %q", g.lxWhy)
	}
	if len(g.lxRunBox.Children) == 0 {
		t.Fatal("the run shows")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "guest-linux")
	// Another machine: a change needs the tick box.
	g.lxVm.Value = ""
	g.lxAddress.SetValue("192.0.2.60")
	g.lxUser.SetValue("admin")
	g.lxPass.SetValue("example-pass")
	g.lxMode.Value = "fixup"
	g.lxSync()
	if !g.runB.Disabled || g.lxWhy != "Tick the box to confirm." {
		t.Fatalf("why %q", g.lxWhy)
	}
	g.lxTick.Checked = true
	g.lxSync()
	if g.runB.Disabled {
		t.Fatalf("Run is ready: %q", g.lxWhy)
	}
	api.answers["/api/linuxfix"] = `{"ok":true}`
	g.lxRun("")
	q.drain(func() bool { return api.last("/api/linuxfix") != nil })
	p := api.last("/api/linuxfix")
	if p == nil || p["mode"] != "fixup" || p["confirm"] != "192.0.2.60" || p["address"] != "192.0.2.60" || p["port"] != float64(22) {
		t.Fatalf("linuxfix %v", p)
	}
}

// Opened from Jobs, the tool has not read the connected host yet: the form is
// filled in again once it has, unless it was changed meanwhile.
func TestGuestFixPresetsTheNewVMOnceTheHostIsKnown(t *testing.T) {
	const remote = `{"vmware":{"hyperVHere":false,"hvRemote":{"connected":true,"info":{"nodes":[{"name":"HV01"},{"name":"HV02"}]}}}}`
	for _, w := range []struct{ state, mode, computer, host string }{
		{remote, "hostdirect", "", "HV02"},
		{`{"vmware":{"hyperVHere":false}}`, "winrm", "APP01", "HV02"},
		{`{"vmware":{"hyperVHere":true}}`, "direct", "", "HV02"},
	} {
		g := NewGuestFix(&gtAPI{dkAPI{state: w.state, answers: map[string]string{}}})
		q := make(uiThread, 64)
		g.Post = q.post
		g.PresetNewVM("APP01", "HV02")
		go g.load()
		q.drain(func() bool { return g.inv != nil && g.again == nil })
		if g.form.Mode != w.mode || g.form.VM != "APP01" || g.form.Computer != w.computer || g.form.Host != w.host || g.step != 1 {
			t.Errorf("%s: %+v, step %d", w.mode, g.form, g.step)
		}
		if w.mode == "hostdirect" && (g.host.Value != "HV02" || g.hostF.Base().Hidden || g.vmName.Value != "APP01") {
			t.Error("the host and the VM are not filled in", g.host.Value, g.vmName.Value)
		}
	}
	g := NewGuestFix(&gtAPI{dkAPI{state: remote, answers: map[string]string{}}})
	q := make(uiThread, 64)
	g.Post = q.post
	g.PresetNewVM("APP01", "HV02")
	g.pickMode("winrm")
	go g.load()
	q.drain(func() bool { return g.inv != nil && g.again == nil })
	if g.form.Mode != "winrm" {
		t.Error("a choice made meanwhile is lost", g.form.Mode)
	}
}

// A fix-up without an account shows its progress and result where it was
// started, and the VM list follows (rule 595).
func TestGuestFixShowsHowTheFixUpGoes(t *testing.T) {
	with := func(fix string) string {
		return strings.Replace(gtStateDirect, `"guestSerial":3,`, `"guestSerial":3,"fixups":[{"vm":"APP01","hyperVId":"8a2e0c11-0000-4000-8000-000000000001","via":"the Hyper-V host",`+fix+`}],`, 1)
	}
	g, api, u, q := newGtTest(t, with(`"state":"waiting","message":"APP01 is starting.","started":"2026-12-21T16:35:00Z"`), ui.Size{W: 1366, H: 768})
	g.goStep(1)
	u.Layout()
	if g.fixState.Hidden || !strings.Contains(g.vmPick.Options[1].Text, "fix-up waiting") {
		t.Fatal("the wait does not show", g.fixState.Hidden, g.vmPick.Options[1].Text)
	}
	was := newsFor
	newsFor = 20 * time.Millisecond
	defer func() { newsFor = was }()
	b := findButton(g.fixState, "Check now")
	if b == nil {
		t.Fatal("the wait has no Check now")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "guest-fix-waiting")
	b.OnClick()
	q.drain(func() bool { return g.fixSaid != "" })
	if p := api.last("/api/checknow"); p == nil || p["kind"] != "fixup" || p["name"] != "APP01" {
		t.Fatal("check now", p)
	}
	q.drain(func() bool { return g.fixSaid == "" })
	api.mu.Lock()
	api.state = with(`"state":"failed","message":"Windows did not start within 15 minutes of the last restart, so the fix-up could not write the IP settings it had recorded before the move, and the VM was left as it was. Open its console to see what Windows is waiting for, sign in there if it asks, and then press Fix up without an account again to write the settings.","steps":[{"step":"IP settings","status":"failed","message":"Not written."}]`)
	api.mu.Unlock()
	go g.load()
	q.drain(func() bool { return g.vm().Fixups[0].State == "failed" })
	u.Layout()
	if g.fixState.Hidden || findButton(g.fixState, "Check now") != nil || !strings.Contains(g.vmPick.Options[1].Text, "fix-up failed") {
		t.Fatal("the result does not show", g.vmPick.Options[1].Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "guest-fix-failed")
	g.vmName.SetValue("TEST05")
	g.render()
	if !g.fixState.Hidden {
		t.Fatal("another VM shows APP01's fix-up")
	}
}
