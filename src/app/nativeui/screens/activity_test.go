package screens

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/shell"
)

type actAPI struct{ fakeAPI }

func (a *actAPI) Get(_ context.Context, path string, out any) error {
	var v any
	switch path {
	case "/api/state":
		v = map[string]any{"computerName": "HV01", "running": true, "progress": 42, "currentStep": "Reading roles",
			"vmware": map[string]any{"running": true, "action": "send", "message": "Sending APP01 disk 1", "percent": 63}}
	case "/api/remotediscovery":
		v = map[string]any{"view": map[string]any{"servers": []any{
			map[string]any{"name": "FS01.example.com", "state": "reading", "current": "Reading shares", "percent": 30},
			map[string]any{"name": "SQL01", "state": "ready"},
		}}}
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func TestActivity(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &actAPI{}
	a := NewActivity(api)
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local)
	a.Now = func() time.Time { return now }
	var pill string
	var attn bool
	a.Changed = func(s string, at bool) { pill, attn = s, at }
	a.load()
	a.SetRows([]JobRow{
		{Key: "a", Name: "APP01", State: "syncing"},
		{Key: "b", Name: "APP02", State: "failed"},
		{Key: "c", Name: "DB01", State: "insync", CutoverAt: now.Add(3 * time.Hour).UTC().Format(time.RFC3339)},
	})
	if pill != "4 active · 1 needs attention" || !attn {
		t.Fatalf("pill %q %v", pill, attn)
	}
	items, _, _ := a.Items()
	var names []string
	for _, it := range items {
		names = append(names, it.Name)
	}
	want := []string{"HV01 · Collection", "FS01.example.com · Remote read", "Disk transfer", "1 server needs attention", "1 syncing", "1 in sync", "Next cutover 2026-12-22 12:00 PM"}
	if len(names) != len(want) {
		t.Fatalf("items %q", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("item %d %q, want %q", i, names[i], want[i])
		}
	}
	var tool, server, filter string
	a.OpenTool = func(s string) { tool = s }
	a.OpenServer = func(k string) { server = k }
	a.OpenJobs = func(f string) { filter = f }

	st := &shell.State{Area: shell.AreaMigration, Tool: map[shell.Area]string{shell.AreaMigration: "servers"}, Connected: true, Computer: "HV01", Activity: pill, Attention: attn}
	var f *shell.Frame
	f = shell.New(st, shell.Callbacks{}, ui.VBox(0))
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	anchor := f.ActivityAnchor()
	if anchor.W == 0 || anchor.Y < 700 {
		t.Fatal("anchor", anchor)
	}
	a.Open(&u.Ctx, anchor)
	u.Layout()
	ov := u.Overlays()
	if len(ov) != 1 {
		t.Fatal("popover not open")
	}
	p := ov[0].Widget.(*actPop)
	if p.Bounds.Bottom() > anchor.Y || p.Bounds.X != anchor.X || p.Bounds.W != 380 {
		t.Fatal("place", p.Bounds, anchor)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "activity")
	rows := p.rows()
	p.choose(1)
	if server != "fs01.example.com" || len(u.Overlays()) != 0 {
		t.Fatal("remote read row", server)
	}
	a.Open(&u.Ctx, anchor)
	u.Layout()
	p = u.Overlays()[0].Widget.(*actPop)
	p.choose(2)
	if tool != "diskcopy" {
		t.Fatal("disk transfer row", tool)
	}
	a.Open(&u.Ctx, anchor)
	u.Layout()
	p = u.Overlays()[0].Widget.(*actPop)
	p.choose(3)
	if filter != "failed" {
		t.Fatal("attention row", filter, rows[3].it.Name)
	}
	a.Open(&u.Ctx, anchor)
	u.Layout()
	p = u.Overlays()[0].Widget.(*actPop)
	filter = "x"
	p.choose(-2)
	if filter != "" {
		t.Fatal("Open Jobs", filter)
	}
	// Nothing running hides the pill.
	a.SetState(jv{})
	a.rd = nil
	a.SetRows(nil)
	if pill != "" || attn {
		t.Fatal("idle", pill)
	}
}
