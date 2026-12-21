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

// Fixtures are fictional (rule 13): example.com, 192.0.2.x.
type hbAPI struct {
	mu    sync.Mutex
	hv    string
	vm    string
	inv   string
	posts []map[string]any
	reply map[string]string
}

func (a *hbAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch path {
	case "/api/state":
		vm := a.vm
		if vm != "" {
			vm += ","
		}
		return json.Unmarshal([]byte(`{"ui":{"confirmStyle":"tick"},"vmware":{`+vm+`"hvBuild":{`+a.hv+`}}}`), out)
	case "/api/vmware/inventory":
		inv := a.inv
		if inv == "" {
			inv = "null"
		}
		return json.Unmarshal([]byte(`{"inventory":`+inv+`}`), out)
	case "/api/hostarchive":
		return json.Unmarshal([]byte(`{"records":[{"key":"esx1","name":"esx1.example.com","kind":"host","platform":"vmware","server":"vc.example.com","cluster":"Prod","status":"removed","nics":4,"buildable":true,"managementIp":"192.0.2.21/24","lastSeen":"2026-12-20T15:00:00Z"},{"key":"esx2","name":"esx2.example.com","kind":"host","platform":"vmware","server":"vc.example.com","cluster":"Prod","status":"present","nics":4,"buildable":true}]}`), out)
	}
	return json.Unmarshal([]byte(`{}`), out)
}

func (a *hbAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	r := a.reply[path]
	a.mu.Unlock()
	if r == "" {
		r = `{"ok":true}`
	}
	if out != nil {
		return json.Unmarshal([]byte(r), out)
	}
	return nil
}

func (a *hbAPI) last(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.posts) - 1; i >= 0; i-- {
		if a.posts[i]["_path"] == path {
			return a.posts[i]
		}
	}
	return nil
}

func newHbTest(t *testing.T, hv string) (*HvBuild, *hbAPI, *ui.UI, uiThread) {
	t.Helper()
	ui.Motion.Setting = "off"
	api := &hbAPI{hv: hv, reply: map[string]string{}}
	h := NewHvBuild(api)
	q := make(uiThread, 64)
	h.Post = q.post
	h.Now = func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), h)
	u.Resize(ui.Size{W: 1366, H: 768})
	go h.load()
	q.drain(func() bool { return h.s != nil })
	u.Layout()
	return h, api, u, q
}

func TestHvBuildStart(t *testing.T) {
	h, api, u, q := newHbTest(t, `"serial":1,"plan":null,"savedPlans":[{"file":"hv-lab.json","name":"HV lab","kind":"Failover cluster","nodes":2,"savedAt":"2026-12-20T20:00:00Z"}]`)
	if h.plan != nil || h.page != 0 || len(h.startSlot.Children) != 1 || h.startSlot.Hidden || !h.next.Hidden {
		t.Fatal("start footer")
	}
	if b := h.startSlot.Children[0].(*ui.Button); b.Text != "Start host plan" {
		t.Fatal(b.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "hvbuild-start")
	// A new cluster: Start cluster plan makes a two-node plan with a unique name.
	h.sections[0].Children[1].(*ui.ChoiceGrid).OnPick(1)
	b := h.startSlot.Children[0].(*ui.Button)
	if b.Text != "Start cluster plan" {
		t.Fatal(b.Text)
	}
	b.OnClick()
	if h.plan == nil || !h.dirty || h.page != 1 || len(hbArr(h.plan, "nodes")) != 2 || !hbBool(hbObjOf(h.plan["cluster"]), "enabled") || hbStr(h.plan, "name") != "Hyper-V cluster" {
		t.Fatalf("blank plan %v", h.plan)
	}
	if h.next.Hidden || h.next.Text != "Next: Networking" || h.back.Hidden {
		t.Fatalf("guided footer %q", h.next.Text)
	}
	// Join needs a read first.
	h.plan, h.mode = nil, ""
	h.renderEditor()
	h.sections[0].Children[1].(*ui.ChoiceGrid).OnPick(2)
	if h.draftAvailable() || !strings.Contains(h.why.Text, "cluster's name") {
		t.Fatalf("join why %q", h.why.Text)
	}
	*h.existName = "hvclu.example.com"
	h.readExisting()
	q.drain(func() bool { return api.last("/api/hvbuild/readexisting") != nil })
	if r := api.last("/api/hvbuild/readexisting"); r["name"] != "hvclu.example.com" || r["kind"] != "join" {
		t.Fatalf("read %v", r)
	}
	// Recorded hosts: tick one, the draft posts the archive keys and saves.
	h.mode, h.imp = "cluster", true
	h.renderEditor()
	q.drain(func() bool { return h.records != nil })
	h.picks = []string{"esx1", "esx2"}
	if !h.draftAvailable() {
		t.Fatal("draft off")
	}
	api.reply["/api/hvbuild/suggest"] = `{"ok":true,"plan":{"name":"Prod","nodes":[{"name":"","esxi":"esx1.example.com"},{"name":"","esxi":"esx2.example.com"}],"switches":[],"cluster":{}}}`
	h.suggest(false, false)
	q.drain(func() bool { return api.last("/api/hvbuild/save") != nil })
	if r := api.last("/api/hvbuild/suggest"); len(r["archive"].([]any)) != 2 || r["cluster"] != "" {
		t.Fatalf("suggest %v", r)
	}
	q.drain(func() bool { return h.page == 1 })
	if !hbBool(hbObjOf(h.plan["cluster"]), "enabled") {
		t.Fatal("cluster flag")
	}
	// Delete saved plan asks with a tick box.
	h.plan = nil
	h.renderEditor()
	if h.savedText(hbMaps(h.s, "savedPlans")[0]) == "" {
		t.Fatal("saved text")
	}
}
