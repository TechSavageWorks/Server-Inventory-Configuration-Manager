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
 {"id":"v8","name":"WEB03","state":"failed","seeded":true,"usableAt":"2026-12-21T06:00:00Z","points":[{},{},{}],"method":"offline","overrides":{"keepMac":false,"syncMinutes":15},"held":"Held: the datastore has less than 10% free.","error":"The VM's files are encrypted. Tick Eject CD/DVD and floppy images in the plan settings.","gate":{"blocks":["SQL Server database Sales is not online."]},"rdm":"leave","passThrough":{"F:":"3"}},
 {"id":"v9","name":"APP04","state":"done","seeded":true}]}],
 "switches":[{"name":"vSwitch-LAN"},{"name":"Test-Isolated"}]}`

func (a *planVMAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/plans") {
		return json.Unmarshal([]byte(planVMPlans), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func jobTask(j *Jobs, text string) *ui.Task {
	if t := j.tasks.Primary; t != nil && t.Text == text {
		return t
	}
	for _, t := range j.tasks.Also {
		if t.Text == text {
			return t
		}
	}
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
		JobRow{Key: "plan:p1|v8", Kind: "plan", Plan: "p1", VM: "v8", Method: "Migration plan", Name: "WEB03", State: "failed", StateText: "Failed", Percent: -1, UsableAt: "2026-12-21T06:00:00Z", EarlierPoints: 2},
		JobRow{Key: "plan:p1|v9", Kind: "plan", Plan: "p1", VM: "v9", Method: "Migration plan", Name: "APP04", State: "cutover", StateText: "Cut over", Percent: -1})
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
	for _, want := range []string{"Log", "Settings…", "Plan settings", "History…", takeOutText} {
		if jobTask(j, want) == nil {
			t.Fatalf("no task %q", want)
		}
	}
	for _, want := range []string{"Held: the datastore", "Production protection settings", "Copied at its cutover, while shut down", "Copy it while it runs instead", "host disk 3 for F:", "Cutover stopped by the old server's checks", "SQL Server database Sales is not online.", "Check the old server again", "Cut over without the checks", "Reset change tracking and copy every block…", "Eject the CD/DVD images and copy again"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("state cell missing %q", want)
		}
	}
	// New migration's Status step draws the same cell with its actions as
	// buttons, and a cut-over VM's checklist (mpStateCell, mpDoneCell).
	cell, _ := j.PlanVMState(&u.Ctx, "p1", "v8")
	ct := hbTexts(cell)
	for _, want := range []string{"Usable copy from", "Check the old server again", "Reset change tracking and copy every block…", "Log"} {
		if !strings.Contains(ct, want) {
			t.Fatalf("status cell missing %q in %s", want, ct)
		}
	}
	if strings.Contains(ct, "Plan settings") || strings.Contains(ct, "Take out of the plan") {
		t.Fatal("status cell has Jobs' own tasks", ct)
	}
	if cell, _ = j.PlanVMState(&u.Ctx, "p1", "v9"); !strings.Contains(hbTexts(cell), "Copy verified") {
		t.Fatal("cut-over cell", hbTexts(cell))
	}
	if cell, _ = j.PlanVMState(&u.Ctx, "p1", "nope"); cell != nil {
		t.Fatal("a VM Jobs has not read")
	}
	before := j.PlanSig("p1")
	j.plansMore.Plans[0].Paused = true
	if j.PlanSig("p1") == before {
		t.Fatal("a paused plan must draw the status again")
	}
	j.plansMore.Plans[0].Paused = false
	// The server only names the plan in a failed row, so the confirmation
	// must take it from the plan itself: it is refused without the name.
	if got := j.planKeyOf("Head Office", "web03"); got != "plan:p1|v8" {
		t.Fatalf("plan row %q", got)
	}
	for _, b := range []string{"Cut over without the checks", "Reset change tracking and copy every block…"} {
		findButton(j.body, b).OnClick()
		j.planConfirmLast.tick.Checked = true
		j.planConfirmLast.run.Disabled = false
		j.planConfirmLast.run.OnClick()
		q.drain(func() bool { return len(api.posted()) >= 1 })
		if p := api.posted()[0]; p["confirm"] != "Head Office" {
			t.Fatalf("%s: %v", b, p)
		}
		api.mu.Lock()
		api.posts = nil
		api.mu.Unlock()
		q.flush()
		j.list.Selected = "plan:p1|v8"
		j.showPane()
	}
	tab := ""
	j.OpenSettings = func(s string) { tab = s }
	findLinkText(j.body, "Production protection settings").OnClick()
	if tab != "production" {
		t.Fatal("production settings")
	}
	findButton(j.body, "Check the old server again").OnClick()
	q.drain(func() bool { return len(api.posted()) >= 1 })
	if p := api.posted()[0]; p["action"] != "checkGate" || p["id"] != "p1" {
		t.Fatalf("gate %v", p)
	}
	api.mu.Lock()
	api.posts = nil
	api.mu.Unlock()
	q.flush()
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

	// While the VM is rolled back it can't be taken out (rule 603).
	wasAfter := j.after
	j.after = &AfterCutover{}
	j.after.Rollback.Records = []RBRecord{{Name: j.byKey[j.list.Selected].Name, State: "running"}}
	_, pv := j.planVM(j.byKey[j.list.Selected])
	state := pv.State
	pv.State = "done"
	j.showPane()
	if jobTask(j, takeOutText) != nil {
		t.Fatal("offered during the roll back")
	}
	pv.State = state
	j.after = wasAfter
	j.showPane()

	// Take out of the plan… asks first, then posts remove (rule 611).
	had := len(api.posted())
	jobTask(j, takeOutText).OnClick()
	q.flush()
	if n := len(api.posted()); n != had {
		t.Fatal("one click takes nothing out", api.posted()[had:])
	}
	u = j.ctx.UI
	u.Layout()
	d := u.Overlays()[len(u.Overlays())-1]
	tick := cutTick(d.Widget)
	tick.Checked = true
	if tick.OnChange != nil {
		tick.OnChange(true)
	}
	findButton(d.Widget, "Take out of the plan").OnClick()
	q.drain(func() bool { return len(api.posted()) > had })
	if p := api.posted()[had]; p["action"] != "remove" || p["id"] != "p1" || p["confirm"] == "" {
		t.Fatalf("remove %v", p)
	}
}

func findLinkText(w ui.Widget, text string) *ui.LinkButton {
	if l, ok := w.(*ui.LinkButton); ok && l.Text == text {
		return l
	}
	for _, c := range w.Base().Children {
		if l := findLinkText(c, text); l != nil {
			return l
		}
	}
	return nil
}
