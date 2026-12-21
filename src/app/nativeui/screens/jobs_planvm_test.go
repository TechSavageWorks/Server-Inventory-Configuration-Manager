package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type planVMAPI struct{ fakeAPI }

const planVMPlans = `{"plans":[{"id":"p1","name":"Head Office","settings":{"node":"HV01","keepMac":true,"syncMinutes":60,"newIdentity":false},"vms":[
 {"id":"v8","name":"WEB03","state":"failed","seeded":true,"method":"offline","overrides":{"keepMac":false,"syncMinutes":15}},
 {"id":"v9","name":"APP04","state":"done","seeded":true}]}],
 "switches":[{"name":"vSwitch-LAN"},{"name":"Test-Isolated"}]}`

func (a *planVMAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/plans") {
		return json.Unmarshal([]byte(planVMPlans), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func jobTask(j *Jobs, text string) *ui.Task {
	for _, g := range j.tasks.Groups {
		for _, t := range g.Tasks {
			if t.Text == text {
				return t
			}
		}
	}
	for _, t := range j.tasks.Danger {
		if t.Text == text {
			return t
		}
	}
	return nil
}

func TestJobsPlanVMDetails(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	if got := OvFactText(map[string]any{"keepMac": false, "syncMinutes": 15.0}); got != "Its own: Sync: every 15 min; Keep each adapter's MAC address: off. The rest as the plan." {
		t.Fatal(got)
	}
	if got := OvFactText(nil); got != "As the plan" {
		t.Fatal(got)
	}
	if HistoryKeyOf(JobRow{Kind: "job", Agent: "a1", Job: "j2"}) != "job:a1|j2" || HistoryKeyOf(JobRow{Kind: "plan", Plan: "p1", VM: "v8"}) != "plan:p1:v8" {
		t.Fatal("history keys")
	}
	rows := append(sampleRows(),
		JobRow{Key: "plan:p1|v8", Kind: "plan", Plan: "p1", VM: "v8", PlanName: "Head Office", Method: "Migration plan", Name: "WEB03", State: "failed", StateText: "Failed", Percent: -1, UsableAt: "2026-12-21T06:00:00Z", EarlierPoints: 2},
		JobRow{Key: "plan:p1|v9", Kind: "plan", Plan: "p1", VM: "v9", PlanName: "Head Office", Method: "Migration plan", Name: "APP04", State: "cutover", StateText: "Cut over", Percent: -1})
	api := &planVMAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.ctx = &u.Ctx
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) && j.plansMore != nil })
	j.list.Selected = "plan:p1|v8"
	j.showPane()
	txt := hbTexts(j.body)
	for _, want := range []string{"Usable copy from", "+2 earlier", "Copy method", "At its cutover, while shut down", "Its own: Sync: every 15 min", "Change this VM's settings…"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q in %s", want, txt)
		}
	}
	for _, want := range []string{"Retry", "Settings…", "Plan settings", "History…", "Take out of the plan"} {
		if jobTask(j, want) == nil {
			t.Fatalf("no task %q", want)
		}
	}
	// A cut-over VM has no Settings… and says its settings were used.
	j.list.Selected = "plan:p1|v9"
	j.showPane()
	if jobTask(j, "Settings…") != nil || jobTask(j, "Retry") != nil {
		t.Fatal("done VM tasks")
	}
	j.list.Selected = "plan:p1|v8"
	j.showPane()

	// Settings…: the window shows the VM's own values, and Save posts them.
	jobTask(j, "Settings…").OnClick()
	lastOvWin = nil
	q.drain(func() bool { return lastOvWin != nil })
	w := lastOvWin
	if w.Sel["keepMac"].Value != "off" || w.Sel["syncMinutes"].Value != "15" || w.Sel["quiesce"].Value != "" {
		t.Fatalf("values %q %q %q", w.Sel["keepMac"].Value, w.Sel["syncMinutes"].Value, w.Sel["quiesce"].Value)
	}
	if w.Tags["keepMac"].Text != "This VM" || w.Tags["quiesce"].Text != "Plan" {
		t.Fatal("tags")
	}
	if w.Sel["syncMinutes"].Options[0].Text != "As the plan (every 1 h)" {
		t.Fatal(w.Sel["syncMinutes"].Options[0].Text)
	}
	found := false
	for _, o := range w.Sel["testSwitch"].Options {
		found = found || o.Value == "Test-Isolated"
	}
	if !found {
		t.Fatal("switches")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "vm-settings")
	w.Sel["newIdentity"].Value = "on"
	w.Sel["keepMac"].Value = ""
	w.Save.OnClick()
	q.drain(func() bool { return len(api.posted()) >= 1 })
	p := api.posted()[0]
	ov, _ := p["overrides"].(map[string]any)
	if p["action"] != "overrides" || p["id"] != "p1" || fmt.Sprint(ov["syncMinutes"]) != "15" || ov["newIdentity"] != false || ov["keepMac"] != nil {
		t.Fatalf("post %v", p)
	}
	q.flush()

	// Take out of the plan posts remove.
	jobTask(j, "Take out of the plan").OnClick()
	q.drain(func() bool { return len(api.posted()) >= 2 })
	if p := api.posted()[1]; p["action"] != "remove" || p["id"] != "p1" {
		t.Fatalf("remove %v", p)
	}
}
