package screens

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// srcAPI answers the state and sources with fictional hosts.
type srcAPI struct {
	pfAPI
	mu     sync.Mutex
	active string
}

const srcSources = `{"sources":[
 {"server":"vcenter.example.com","kind":"vsphere","serverType":"VirtualCenter","saved":true,"folder":"C:\\Reads\\vc","savedAt":"2026-12-20T15:00:00Z","vms":40},
 {"server":"esx02.example.com","kind":"vsphere","serverType":"ESXi HostAgent","saved":true,"folder":"C:\\Reads\\esx02","savedAt":"2026-12-19T15:00:00Z","vms":6},
 {"server":"hv01.example.com","kind":"hyperv","recorded":2,"removed":1}]}`

func (a *srcAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/vmware/sources":
		return json.Unmarshal([]byte(srcSources), out)
	case "/api/state":
		a.mu.Lock()
		act := a.active
		a.mu.Unlock()
		st := map[string]any{"computerName": "ADMIN01", "vmware": map[string]any{"inventorySerial": 3,
			"connections": []map[string]any{{"server": "vcenter.example.com", "kind": "vsphere", "serverType": "VirtualCenter", "active": act == "vcenter.example.com", "signedIn": true, "vms": 40, "hosts": 3, "collectedAt": "2026-12-21T13:00:00Z"},
				{"server": "esx02.example.com", "kind": "vsphere", "serverType": "ESXi HostAgent", "active": act == "esx02.example.com", "vms": 6}}}}
		b, _ := json.Marshal(st)
		return json.Unmarshal(b, out)
	}
	return a.pfAPI.Get(ctx, path, out)
}

func (a *srcAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/vmware/switch" {
		a.fakeAPI.Post(ctx, path, body, nil)
		a.mu.Lock()
		a.active = body.(map[string]any)["server"].(string)
		a.mu.Unlock()
		return nil
	}
	if path == "/api/vmware/open-inventory" {
		a.fakeAPI.Post(ctx, path, body, nil)
		return nil
	}
	return a.pfAPI.Post(ctx, path, body, out)
}

func TestSourcePicker(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &srcAPI{pfAPI: pfAPI{fakeAPI{rows: sampleRows()}}, active: "vcenter.example.com"}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	s := j.openPlanSettings()
	q.drain(func() bool { return s.loaded })
	s.openForm(false)
	q.drain(func() bool { return s.form != nil && s.form.pick.source.read && s.form.pick.inv != nil })
	p := s.form.pick.source
	defer p.Stop()
	o := p.sel.Options
	if len(o) != 3 || p.sel.Value != "vsphere:vcenter.example.com" || o[0].Group != "Open now" || o[1].Group != "Open now" || o[2].Group != "Recorded hosts (sign in to read)" {
		t.Fatal("options", o)
	}
	if o[0].Text != "vcenter.example.com (vCenter) · shown now · signed in · 40 VMs" || o[1].Text != "esx02.example.com (ESXi) · open in Discovery · not signed in · 6 VMs" || o[2].Text != "hv01.example.com (Hyper-V) · 2 recorded hosts (1 removed)" {
		t.Fatal(o[0].Text, "|", o[1].Text, "|", o[2].Text)
	}
	if p.again.Disabled || p.add.Disabled || p.info.Text == "" {
		t.Fatal("buttons")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "plan-source-picker")
	// The row wraps as the page's .src-row: with too little room the last
	// button has a line of its own, else all four share one.
	u.Layout()
	if room := p.sel.Bounds.W >= 320; !room || (p.add.Bounds.Y > p.sel.Bounds.Bottom()) == (p.add.Bounds.Right() > p.again.Bounds.Right()) {
		t.Fatal("source row", p.sel.Bounds, p.again.Bounds, p.add.Bounds)
	}
	// Choosing an open one shows it.
	p.sel.OnChange("vsphere:esx02.example.com")
	q.drain(func() bool {
		return p.msg == "Showing esx02.example.com." && p.sel.Value == "vsphere:esx02.example.com"
	})
	// A recorded host asks for its sign-in in the picker, filled in.
	p.sel.OnChange("hyperv:hv01.example.com")
	if !p.connect || p.signIn.kind != "hyperv" || p.signIn.host != "hv01.example.com" || p.add.Text != "Close" || len(p.Children) != 5 {
		t.Fatal(p.connect, p.signIn.kind, p.signIn.host, p.add.Text)
	}
	p.add.OnClick()
	if p.connect || p.add.Text != "Connect to another host or vCenter…" || len(p.Children) != 3 {
		t.Fatal("Close keeps the sign-in open")
	}
	// Read again without a sign-in held asks for it here.
	p.again.OnClick()
	if !p.connect || p.signIn.host != "esx02.example.com" || p.msg != "Sign in to read esx02.example.com again." {
		t.Fatal(p.signIn.host, p.msg)
	}
	form := p.signIn.form
	p.poll(false)
	q.drain(func() bool { return true })
	p.signIn.user, p.signIn.pass = "root", "example-only"
	if p.signIn.form != form {
		t.Fatal("a read of the state builds the form again")
	}
	p.signIn.readVCenter("")
	q.drain(func() bool { return p.from && p.msg == "" })
	sent := api.posted()[len(api.posted())-1]
	if sent["_path"] != "/api/vmware/connect" || sent["server"] != "esx02.example.com" || sent["user"] != "root" {
		t.Fatal(sent)
	}
	q.drain(func() bool { return !p.connect && p.signIn.pass == "" })
	// Saved only: opens its saved read.
	api.mu.Lock()
	api.active = ""
	api.mu.Unlock()
	SourceEntries(SignInState{}, nil, nil)
	e := SourceEntry{Server: "old.example.com", Kind: "vsphere", Saved: true, Folder: `C:\Reads\old`}
	p.choose(&e)
	q.drain(func() bool { return p.msg == "Opened the saved read of old.example.com." })
	found := false
	for _, m := range api.posted() {
		if m["_path"] == "/api/vmware/open-inventory" && m["folder"] == `C:\Reads\old` {
			found = true
		}
	}
	if !found {
		t.Fatal("no open-inventory")
	}
	// Closing the drawer ends the reads.
	s.Close()
	s.closed = true
	p.poll(false)
	q.drain(func() bool {
		select {
		case <-p.stop:
			return true
		default:
			return false
		}
	})
}

func TestSignInChooseKind(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &srcAPI{pfAPI: pfAPI{fakeAPI{rows: sampleRows()}}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	w := j.openSignInWith("", "", false, true, nil)
	if w == nil || !w.chooseKind {
		t.Fatal("no choose")
	}
	q.drain(func() bool { return w.read })
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "signin-choose-kind")
}
