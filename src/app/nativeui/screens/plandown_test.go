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

const downInterruptedText = "The application stopped during the cutover. Check the source VM, then cut over again."

type planDownAPI struct {
	fakeAPI
	vm string
}

func (a *planDownAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{},"vms":[`+a.vm+`]}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// A cutover that stopped and left the server off says so in the row, the
// track and the details, and offers both ways on after asking (rule 569).
func TestStoppedCutoverServerOff(t *testing.T) {
	loadCatalog(t)
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	open := func(down, errText string) (*Jobs, *planDownAPI, uiThread, *ui.UI) {
		row := JobRow{Key: "plan:p1|vm-a", Kind: "plan", Plan: "p1", PlanName: "Wave 1", VM: "vm-a", Name: "APPSRV2", Method: "Migration plan", State: "failed", StateText: "Failed", Percent: -1, Seeded: true, Reason: errText, Actions: []string{"sync"}}
		if err := json.Unmarshal([]byte(down), &row.Down); err != nil {
			t.Fatal(err)
		}
		msg, _ := json.Marshal(errText)
		api := &planDownAPI{fakeAPI{rows: []JobRow{row}}, `{"id":"vm-a","name":"APPSRV2","state":"failed","seeded":true,"placement":{"why":"No Hyper-V host has room for APPSRV2 now."},"error":` + string(msg) + `,"down":` + down + `}`}
		j := NewJobs(api)
		q := make(uiThread, 32)
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		j.load()
		q.drain(func() bool { return len(j.keys) == 1 && j.row("plan:p1|vm-a").PlanHint != "" })
		j.list.Selected = "plan:p1|vm-a"
		j.showPane()
		u.Resize(ui.Size{W: 1366, H: 768})
		return j, api, q, u
	}
	button := func(j *Jobs, label string) *ui.Button {
		return findButton(ui.VBox(0, j.planMain(j.row("plan:p1|vm-a"))...), label)
	}

	// Not read yet: it may be off, and its old VM is not started.
	unknown := `{"stopped":"2026-12-28T03:10:00Z","interrupted":true,"state":"unknown","problem":"Read hv01 in Discovery, so this row can say whether the old VM runs."}`
	j, api, q, _ := open(unknown, downInterruptedText)
	r := j.row("plan:p1|vm-a")
	if r.PlanHint != "Server may be off" || r.PlanTone != "bad" {
		t.Error(r.PlanHint, r.PlanTone)
	}
	if button(j, "Start the old VM") != nil || button(j, "Finish the cutover") == nil || button(j, "Retry") != nil {
		t.Error("an old VM that was not read is not started, and nothing says Retry")
	}
	button(j, "Check now").OnClick()
	q.drain(func() bool { return len(api.posted()) == 1 })
	if p := api.posted()[0]; p["action"] != "checkDown" || p["vmIds"].([]any)[0] != "vm-a" {
		t.Error(p)
	}

	off := `{"stopped":"2026-12-28T03:10:00Z","interrupted":true,"state":"off"}`
	j, api, q, u := open(off, downInterruptedText)
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "cutover-server-off")
	r = j.row("plan:p1|vm-a")
	fixText, fix := j.rowFix(r)
	if r.PlanHint != "Server is off" || fixText != "Finish the cutover" || fix == nil {
		t.Error(r.PlanHint, fixText)
	}
	p, v := j.planVM(r)
	if st := planTrackStates(v, p, nil); st[1] != trkDone || st[3] != trkFailed {
		t.Error(st)
	}
	if next := planNext(v, p, j); !strings.HasPrefix(next, "Next: finish the cutover, or start the old VM.") {
		t.Error(next)
	}
	// Finish the cutover is the next step; Cut over… stands with the server's
	// other tools, not first under Actions.
	if j.tasks.Primary == nil || j.tasks.Primary.Text != "Finish the cutover" {
		t.Error("next step", j.tasks.Primary)
	}
	for i, g := range j.tasks.Groups {
		for _, x := range g.Tasks {
			if x.Text == "Cut over…" && i != len(j.tasks.Groups)-1 {
				t.Error("Cut over… stands under", g.Name)
			}
		}
	}
	if jobTask(j, "Cut over…") == nil {
		t.Error("no Cut over…")
	}
	fix()
	if len(api.posted()) != 0 {
		t.Fatal("it asks first")
	}
	confirm := func(n int) map[string]any {
		j.planConfirmLast.tick.Checked = true
		j.planConfirmLast.run.Disabled = false
		j.planConfirmLast.run.OnClick()
		q.drain(func() bool { return len(api.posted()) >= n })
		return api.posted()[n-1]
	}
	if p := confirm(1); p["action"] != "cutover" || p["at"] != "now" || p["id"] != "p1" || p["confirm"] != "Wave 1" {
		t.Error(p)
	}
	button(j, "Start the old VM").OnClick()
	if p := confirm(2); p["action"] != "startOld" || p["confirm"] != "APPSRV2" || p["vmIds"].([]any)[0] != "vm-a" {
		t.Error(p)
	}

	// While it starts there is nothing to press.
	j, _, _, _ = open(`{"stopped":"2026-12-28T03:10:00Z","state":"off","step":"start"}`, "The switch was not found.")
	if button(j, "Start the old VM") != nil || button(j, "Finish the cutover") != nil || j.row("plan:p1|vm-a").PlanHint != "Starting the old VM" {
		t.Error("not started twice")
	}
	d := &PlanDown{Stopped: "2026-12-28T03:10:00Z", State: "off"}
	if s := DownText(d, "APPSRV2", time.Now()); !strings.Contains(s, "APPSRV2 is off: its cutover stopped on ") || !strings.Contains(s, ", after the old VM was shut down. Nobody can use this server.") {
		t.Error(s)
	}
}
