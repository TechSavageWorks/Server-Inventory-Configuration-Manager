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

type planCutAPI struct {
	fakeAPI
	mu    sync.Mutex
	asked []string
	sent  []map[string]any
	space string
}

const planCutPlans = `{"plans":[{"id":"p1","name":"Head Office","vms":[
 {"id":"v1","name":"FS01","state":"ready","seeded":true},{"id":"v2","name":"WEB01","state":"waiting"},{"id":"v3","name":"APP01","state":"testing","seeded":true}]},
 {"id":"p2","name":"Branch","vms":[{"id":"v4","name":"BR-FS01","state":"ready","seeded":true}]}]}`

func (a *planCutAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/plans") {
		return json.Unmarshal([]byte(planCutPlans), out)
	}
	if strings.HasPrefix(path, "/api/history/cutover-estimate") {
		a.mu.Lock()
		a.asked = append(a.asked, path)
		a.mu.Unlock()
		return json.Unmarshal([]byte(`{"estimate":{"totalSeconds":480,"minSeconds":360,"maxSeconds":660,"confidence":"medium","phases":[
 {"id":"final_copy_source","title":"Final copy from source","seconds":120,"minSeconds":120,"maxSeconds":180,"source":"measured","basis":"Parallel final pass across drives (longest drive sets the pace)."},
 {"id":"turn_off_source","title":"Turn off source","seconds":120,"minSeconds":60,"maxSeconds":120,"source":"baseline","basis":"Stops listed services and cleanly shuts down the source server."}],
 "assumptions":["Built from the rounds so far."]}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func (a *planCutAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/plans" {
		raw, _ := json.Marshal(body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		a.mu.Lock()
		if m["action"] == "cutoverSpace" {
			defer a.mu.Unlock()
			return json.Unmarshal([]byte(strings.Replace(`{"space":[]}`, "[]", cmpOr(a.space, "[]"), 1)), out)
		}
		a.sent = append(a.sent, m)
		a.mu.Unlock()
		return nil
	}
	return a.fakeAPI.Post(ctx, path, body, out)
}

func planCutRow(plan, planName, vm, name string, wave int) JobRow {
	return JobRow{Key: "plan:" + plan + "|" + vm, Kind: "plan", Plan: plan, Group: plan, GroupName: planName, VM: vm, Name: name, Wave: wave, State: "replicating", Percent: -1, Actions: []string{"cutover"}}
}

func TestPlanCutWindow(t *testing.T) {
	was, style := ui.Motion, ui.ConfirmStyle
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	ui.ConfirmStyle = "tick"
	defer func() { ui.Motion, ui.ConfirmStyle = was, style }()
	fs, web, app := planCutRow("p1", "Head Office", "v1", "FS01", 2), planCutRow("p1", "Head Office", "v2", "WEB01", 1), planCutRow("p1", "Head Office", "v3", "APP01", 1)
	br := planCutRow("p2", "Branch", "v4", "BR-FS01", 1)
	api := &planCutAPI{fakeAPI: fakeAPI{rows: append(sampleRows(), fs, web, app, br)}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	loc := time.FixedZone("ET", -5*3600)
	j.Now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, loc) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.ctx = &u.Ctx
	go j.load()
	q.drain(func() bool { _, v := j.planVM(fs); return v != nil && j.byKey[fs.Key].Key != "" })

	// One plan VM opens this window; several servers open the other one.
	if !j.openForm("cutover", []JobRow{fs}) || j.planCut == nil {
		t.Fatal("a plan VM's Cut over does not open its window")
	}
	w := j.planCut
	q.drain(func() bool {
		return len(w.est.Children) == 1 && !hasText(w.est, "Calculating 4-phase cutover estimate…")
	})
	u.Layout()
	if api.asked[0] != "/api/history/cutover-estimate?plan=p1&vm=v1" {
		t.Fatal(api.asked)
	}
	if w.who.Text != "1 VM: FS01" || !w.now.Disabled || !w.sched.Disabled || w.why.Text != `Tick "I understand" to cut over the selected VMs.` {
		t.Fatal(w.who.Text, w.now.Disabled, w.why.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "plan-cutover")
	svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 900})
	for _, s := range []string{"Cut over the selected VMs", "Estimated cutover breakdown", "Medium confidence", "Built from the rounds so far."} {
		if !strings.Contains(svg, s) {
			t.Errorf("the window leaves out %q", s)
		}
	}
	stood := w.now.Bounds
	w.tick.Checked = true
	w.at.SetValue("2026-12-22 6:00 PM")
	w.sync()
	if w.now.Disabled || w.sched.Disabled || w.why.Text != "" {
		t.Fatal("ticked", w.why.Text)
	}
	// The reason's line keeps its room, so the buttons stay where they are.
	if u.Layout(); w.now.Bounds.Y != stood.Y {
		t.Errorf("the buttons moved from %v to %v at the tick", stood.Y, w.now.Bounds.Y)
	}
	// With a time typed Schedule is the blue button, so Cut over now is
	// never the obvious press (rule 572).
	if w.now.Kind != ui.BtnSecondary || w.sched.Kind != ui.BtnPrimary {
		t.Error("Cut over now is still the main button with a time typed")
	}
	w.sched.OnClick()
	q.drain(func() bool { return w.closed })
	if len(api.sent) != 1 || api.sent[0]["at"] != "2026-12-22T23:00:00Z" || api.sent[0]["confirm"] != "Head Office" || api.sent[0]["id"] != "p1" {
		t.Fatal(api.sent)
	}

	// What stands in the way is said, and nothing is sent.
	for _, c := range []struct {
		r    JobRow
		want string
	}{{web, "WEB01 has not finished its first copy yet."}, {app, "APP01 has a test VM running: end the test first."}} {
		w = j.openPlanCutover(&u.Ctx, []JobRow{c.r})
		w.tick.Checked = true
		w.sync()
		if w.why.Text != c.want || !w.now.Disabled {
			t.Fatal(w.why.Text)
		}
		w.close()
	}

	// VMs of two plans: one request each, with each plan's own name.
	w = j.openPlanCutover(&u.Ctx, []JobRow{fs, br})
	if w.who.Text != "2 VMs: BR-FS01, FS01" || w.tick.Expected != "2" {
		t.Fatal(w.who.Text, w.tick.Expected)
	}
	w.tick.Checked = true
	w.sync()
	w.now.OnClick()
	q.drain(func() bool { return w.closed })
	if len(api.sent) != 3 || api.sent[1]["confirm"] != "Branch" || api.sent[2]["confirm"] != "Head Office" || api.sent[2]["at"] != "now" {
		t.Fatal(api.sent)
	}
}
