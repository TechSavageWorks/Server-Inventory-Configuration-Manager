package screens

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// nwOtherAPI answers the DC and SQL tools' reads for a fictional domain.
type nwOtherAPI struct {
	nwAPI
	mu   sync.Mutex
	read bool
}

func (a *nwOtherAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/dc/state":
		a.mu.Lock()
		read := a.read
		a.mu.Unlock()
		s := `{"dc":{"plans":[],"user":"DC01\\Administrator"}}`
		if read {
			s = `{"dc":{"plans":[],"readNew":{"name":"DC01"},"readKind":"forest","readFor":["","DC01"],"user":"DC01\\Administrator","suggest":{"domainName":"","netbiosName":"","suggested":{"netbiosName":true}}}}`
		}
		return json.Unmarshal([]byte(s), out)
	case "/api/sql/state":
		return json.Unmarshal([]byte(`{"sql":{"plans":[]}}`), out)
	}
	return a.nwAPI.Get(ctx, path, out)
}

func (a *nwOtherAPI) Post(ctx context.Context, path string, body, out any) error {
	switch path {
	case "/api/dc/read":
		a.mu.Lock()
		a.read = true
		a.mu.Unlock()
	case "/api/dc/save":
		a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"ok":true,"plan":{"id":"dc1"}}`), out)
	case "/api/servers":
		a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"ok":true,"plan":{"id":"jp1"}}`), out)
	}
	return a.nwAPI.Post(ctx, path, body, out)
}

func TestNewMigrationNewForest(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwOtherAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	var opened []string
	m.OpenJobs = func(plan, name, key string) { opened = []string{plan, name, key} }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead && m.plans != nil })
	m.source = "dcs"
	m.render()
	q.drain(func() bool { return m.dc != nil })
	o := m.o()
	o.DCKind = "forest"
	m.render()
	o.DCNew = "DC01"
	m.dcDomainField().OnChange("ad.example.com")
	if o.DCNetbios != "AD" {
		t.Fatal("netbios", o.DCNetbios)
	}
	o.DCUser, o.dcPass = `DC01\Administrator`, "fictional"
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-what-forest")
	m.readDC()
	q.drain(func() bool { return !o.busy["dc"] && m.dcRead() })
	var paths []string
	for _, p := range api.posted() {
		paths = append(paths, p["_path"].(string))
		if p["_path"] == "/api/dc/account" && p["password"] != "fictional" {
			t.Fatal("account", p)
		}
	}
	if strings.Join(paths, ",") != "/api/dc/account,/api/dc/read" || o.dcPass != "" {
		t.Fatal("reads", paths, o.dcPass)
	}
	if m.whyNot(0) != "" {
		t.Fatal(m.whyNot(0))
	}
	m.goStep(1)
	if m.foot.Why.Text != "Choose where it is going." {
		t.Fatal(m.foot.Why.Text)
	}
	m.target = "dcnew"
	m.goStep(2)
	m.method = "dcmove"
	m.goStep(3)
	m.goStep(4)
	q.drain(func() bool { return m.as != nil })
	if !strings.HasPrefix(m.name, "Domain controller ") || m.taskSummary(0) != "New forest ad.example.com" {
		t.Fatal(m.name, m.taskSummary(0))
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-review-forest")
	m.tick.OnChange(true)
	if m.foot.Why.Text != "" {
		t.Fatal(m.foot.Why.Text)
	}
	name := m.name
	m.onNext()
	q.drain(func() bool { return opened != nil })
	var save, plan map[string]any
	for _, p := range api.posted() {
		switch p["_path"] {
		case "/api/dc/save":
			save = p
		case "/api/servers":
			plan = p
		}
	}
	set, _ := save["settings"].(map[string]any)
	if save["kind"] != "forest" || save["target"] != "DC01" || set["domainName"] != "ad.example.com" || set["netbiosName"] != "AD" {
		t.Fatal("save", save)
	}
	b, _ := json.Marshal(plan["keys"])
	if plan["action"] != "newplan" || plan["name"] != name || string(b) != `["task:dc:dc1"]` || opened[0] != "jp1" || opened[2] != "task:dc:dc1" {
		t.Fatal("plan", plan, opened)
	}
}

// Checking a disk image file sends what the converter reads: path and format.
func TestNewMigrationChecksADiskImage(t *testing.T) {
	api := &cvAPI{}
	m := NewNewMigration(api)
	q := make(uiThread, 8)
	m.Post = q.post
	o := m.o()
	o.ImgSource = ` D:\VMs\app01\app01.vmdk `
	m.inspectImage()
	(<-q)()
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.posts) != 1 || api.posts[0]["path"] != `D:\VMs\app01\app01.vmdk` || api.posts[0]["format"] != "vhdx" {
		t.Fatalf("sent %v", api.posts)
	}
	if o.bad["img"] || o.msg["img"] != "VMDK ready." {
		t.Fatalf("message %q", o.msg["img"])
	}
}

// nwBadPackage refuses a restored copy's package.
type nwBadPackage struct{ nwAPI }

func (a *nwBadPackage) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/restore/scan" {
		return errors.New("The folder holds no server package.")
	}
	return a.nwAPI.Post(ctx, path, body, out)
}

// A package that can't be read adds no plan and says why (3.6.65).
func TestRestorePackageRefused(t *testing.T) {
	m := NewNewMigration(&nwBadPackage{nwAPI: nwAPI{pfAPI{fakeAPI{}}}})
	q := make(uiThread, 8)
	m.Post = q.post
	m.source, m.method = "roles", "restorepkg"
	m.o().RolePkg = `D:\Package`
	why, committed := "", false
	if !m.startOther("", func([]string, string) { committed = true }, func(s string) { why = s }) {
		t.Fatal("the package is not read")
	}
	q.drain(func() bool { return why != "" || committed })
	if committed || why != "The folder holds no server package." {
		t.Fatalf("committed %v, %q", committed, why)
	}
}
