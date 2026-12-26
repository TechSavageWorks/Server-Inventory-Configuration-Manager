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

type wcAPI struct{ plansAPI }

func (a *wcAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/vmware/inventory" {
		return json.Unmarshal([]byte(`{"inventory":{"server":"vcenter.example.com","vms":[{"id":"vm-1","name":"APP01","readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-4","name":"SQL01","readiness":[{"target":"hyperv","status":"blocked","findings":[{"code":"sql-memory","severity":"blocker","message":"SQL Server max memory is above what the new VM gets.","detail":"max server memory (MB) = 65536; the new VM has 32768 MB."},{"code":"vmware-tools","severity":"warning","message":"Not a role finding."}]}]}]}}`), out)
	}
	return a.plansAPI.Get(ctx, path, out)
}

func TestWaveChecks(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &wcAPI{plansAPI{fakeAPI{rows: sampleRows()}}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	s := j.openPlanSettings()
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return s.loaded && s.roleFind != nil })
	u.Resize(ui.Size{W: 1366, H: 768})
	s.gobar.OnOpen(3)
	if s.goDlg == nil || len(s.goRows.Children) != 3 {
		t.Fatal("wave checks did not open")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "wave-checks")
	w4 := s.gobar.Waves[2]
	var sqlCheck *GoCheck
	for i := range w4.Checks {
		if strings.HasPrefix(w4.Checks[i].Text, "SQL Server or domain controller check, 1 problem") {
			sqlCheck = &w4.Checks[i]
		}
	}
	if sqlCheck == nil || sqlCheck.Kind != "block" || len(sqlCheck.Items) != 1 || sqlCheck.Items[0].Text != "SQL01: SQL Server max memory is above what the new VM gets." {
		t.Fatalf("%+v", w4.Checks)
	}
	if c := s.gobar.Waves[0].Checks; !strings.HasPrefix(c[len(c)-2].Text, "No SQL Server or domain controller problem found") {
		t.Fatalf("%+v", c)
	}
	first := s.goRows.Children[0]
	if findButton(first, "Cut over wave 3…") == nil || !findButton(first, "Cut over wave 3…").Disabled {
		t.Fatal("wave 3 first and blocked")
	}
	go2 := findButton(s.goRows.Children[1], "Cut over wave 2…")
	if go2 == nil || go2.Disabled {
		t.Fatal("wave 2 can go")
	}
	var mark *ui.LinkButton
	var walk func(w ui.Widget)
	walk = func(w ui.Widget) {
		if l, ok := w.(*ui.LinkButton); ok && strings.HasPrefix(l.Text, "I tested") {
			mark = l
		}
		for _, c := range w.Base().Children {
			walk(c)
		}
	}
	walk(first)
	if mark == nil || mark.Text != "I tested it" {
		t.Fatal("no I tested it")
	}
	mark.OnClick()
	q.drain(func() bool { return !s.busy })
	if p := api.posted(); len(p) != 1 || p[0]["action"] != "markTested" || p[0]["vmIds"].([]any)[0] != "vm-3" {
		t.Fatal(p)
	}
	go2.OnClick()
	if s.goDlg != nil || j.pickLabel != "Cut over" || len(j.pickKeys) != 2 {
		t.Fatal("cut over wave", j.pickLabel)
	}
}
