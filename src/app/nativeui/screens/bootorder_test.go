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

// bootAPI answers /api/plans with a plan that has a boot order and a run
// on hold.
type bootAPI struct{ fakeAPI }

const bootJSON = `{"plans":[{"id":"p1","name":"Head Office","server":"vcenter.example.com","throttle":"no limit","settings":{"syncMinutes":15,"concurrency":2,
 "bootOrder":{"groups":[{"name":"Domain controllers","vms":["vm-5"],"wait":"checks"},{"name":"SQL Server","vms":["vm-4"],"wait":"fixedup","delayMinutes":5}]}},
 "summary":{"total":5,"copying":2,"ready":2,"done":1},
 "vms":[{"id":"vm-1","name":"APP01","wave":2,"state":"ready"},{"id":"vm-2","name":"APP02","wave":2,"state":"ready"},{"id":"vm-3","name":"FS01","wave":3,"state":"copying"},
  {"id":"vm-4","name":"SQL01","wave":4,"state":"copying","roles":["sql"]},{"id":"vm-5","name":"DC01","wave":1,"state":"ready","roles":["dc"]}]}],
 "bootRuns":[{"planId":"p1","mode":"cutover","state":"hold","group":1,"message":"SQL01 did not pass its SQL Server checks in 60 min.","started":"2026-12-21T08:00:00Z",
  "groups":[{"name":"Domain controllers","state":"done","vms":[{"id":"vm-5","state":"done"}]},{"name":"SQL Server","state":"failed","vms":[{"id":"vm-4","state":"failed","why":"SQL Server checks failed"}]}]}]}`

func (b *bootAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(bootJSON), out)
	}
	return b.fakeAPI.Get(ctx, path, out)
}

func (b *bootAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/plans" {
		m, _ := json.Marshal(body)
		var v map[string]any
		_ = json.Unmarshal(m, &v)
		if v["action"] == "bootSuggest" {
			return json.Unmarshal([]byte(`{"bootOrder":{"groups":[{"name":"Domain controllers","vms":["vm-5"]},{"name":"Wave 2","vms":["vm-1","vm-2"]}]}}`), out)
		}
	}
	return b.fakeAPI.Post(ctx, path, body, out)
}

func TestBootOrder(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &bootAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	s := j.openPlanSettings()
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return s.loaded })
	s.apply()
	if s.bootBtn.Text != "Boot order (2 groups)…" || s.bootStrip.Hidden {
		t.Fatal(s.bootBtn.Text, s.bootStrip.Hidden)
	}
	var acts []string
	for _, a := range s.bootStrip.acts.Children {
		acts = append(acts, a.(*ui.Button).Text)
	}
	if strings.Join(acts, "|") != "Retry the group|Continue with the next group|Stop|Show the groups" {
		t.Fatal(acts)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "boot-strip")
	b := s.openBootOrder()
	u.Resize(ui.Size{W: 1366, H: 768})
	// A run is on hold: the run buttons say why they are off.
	if !b.run.Disabled || b.why.Text != "A run of this boot order is already going; stop it first." {
		t.Fatal(b.why.Text)
	}
	if !strings.Contains(b.status.Text, "3 VMs in no group") {
		t.Fatal(b.status.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "boot-order")
	// Move SQL Server above Domain controllers with the keyboard.
	b.handles[1].Move(1, 0)
	if b.groups[0].Name != "SQL Server" || !b.dirty || b.why.Text != "Save your changes first." {
		t.Fatal(b.groups[0].Name, b.why.Text)
	}
	b.suggest()
	q.drain(func() bool { return len(b.groups) == 2 && b.groups[1].Name == "Wave 2" })
	if b.status.Text != "Suggested. Change anything, then Save." || b.groups[1].Wait != "checks" {
		t.Fatal(b.status.Text)
	}
	b.groups = append(b.groups, BootGroup{Name: "Empty", Wait: "checks"})
	b.save()
	q.drain(func() bool { return !b.dirty })
	var saved map[string]any
	for _, p := range api.posted() {
		if p["action"] == "bootOrder" {
			saved = p
		}
	}
	gs := saved["bootOrder"].(map[string]any)["groups"].([]any)
	if len(gs) != 2 || gs[1].(map[string]any)["name"] != "Wave 2" {
		t.Fatal(gs)
	}
	s.bootStrip.acts.Children[0].(*ui.Button).OnClick()
	q.drain(func() bool { return strings.HasPrefix(s.status.Text, "Trying") })
	if s.status.Text != "Trying SQL Server again." {
		t.Fatal(s.status.Text)
	}
}
