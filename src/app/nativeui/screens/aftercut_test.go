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

type acAPI struct{ fakeAPI }

func (a *acAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/plans":
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{"cluster":true,"node":"HV01"},"vms":[
 {"id":"v5","name":"SQL01","state":"done","roles":["sql"],"hyperVId":"6b0c…","notes":["Created on HV02.","The old VM was renamed."],
  "oldVM":{"name":"SQL01","powerState":"poweredOff","lines":[{"text":"Off in vCenter, renamed MIGRATED - DO NOT POWER ON."}]},
  "ha":{"state":"added","cluster":"CLU01","owner":"HV02","status":"Online"}}]}],
 "cutovers":[{"vm":"SQL01","steps":[{"key":"ip","title":"New IP address","state":"done"},{"key":"dns","title":"DNS records","state":"done"}]}]}`), out)
	case "/api/state":
		return json.Unmarshal([]byte(`{"ui":{"confirmStyle":"tick"},"targetCheckpoints":[{"id":"cp1","vm":"SQL01","name":"SIMM before first start","state":"kept","created":"2026-12-14T09:00:00Z","old":true}],"vmware":{"guestAuto":{"hasPassword":true},"server":"vc01.example.com","account":"administrator@vsphere.local","canPrepare":true,
 "rollback":{"records":[{"id":"rb1","name":"SQL01","state":"ready","source":{"kind":"vmware","server":"vc01.example.com","name":"SQL01","adapterRecord":"a1","nameRecord":"n1"},"new":{"kind":"move","name":"SQL01","host":"HV02"},
  "window":"The old VM is kept unchanged until 2026-12-23 6:00 PM.","dataWarning":"Changes made on the new VM since the cutover stay on it."}]},
 "fixups":[{"vm":"SQL01","hyperVId":"6b0c…","via":"PowerShell Direct","state":"warning","message":"Fixed up with 1 step to check.","steps":[{"step":"IP settings","status":"done","message":"192.0.2.41/255.255.255.0 set."},{"step":"Activation","status":"warning","message":"Windows is not activated yet."}]}],
 "roleChecks":[{"vm":"SQL01","roles":["sql"],"state":"failed","message":"SQL Server MSSQLSERVER did not start. The service stopped with error 17058.","finished":"2026-12-21T13:40:00Z",
  "checks":[{"name":"SQL Server service","state":"fail","expected":"Running","found":"Stopped"},{"name":"Reach Windows","state":"pass","expected":"Answers","found":"Answered"}]}]}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func TestAfterCutoverChecklist(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v5", Kind: "plan", Plan: "p1", VM: "v5", Method: "Migration plan", Name: "SQL01", State: "cutover", StateText: "Cut over", Percent: -1, Roles: []string{"sql"}})
	api := &acAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	r := j.row("plan:p1|v5")
	if r.PlanHint != "Role checks failed" || r.PlanTone != "bad" || !strings.HasPrefix(r.PlanTitle, "Needs attention: role checks failed on Hyper-V (HV02)") {
		t.Fatal(r.PlanHint, r.PlanTone, r.PlanTitle)
	}
	c := j.acContext(r)
	if it := c.cpItem(); it == nil || it.state != "warn" || !strings.Contains(it.text, "data-loss risk") || it.action.label != "Remove now…" {
		t.Fatal(it)
	}
	if txt, fn := j.rowFix(r); fn == nil || txt != "Roll back…" {
		t.Fatal(txt)
	}
	j.list.Selected = r.Key
	j.showPane()
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "aftercut-checklist")
	_, fn := j.rowFix(r)
	fn()
	w := j.rbWin
	if w == nil || !w.go_.Disabled || w.needsSignIn() {
		t.Fatal("roll back window")
	}
	steps := RBPlannedSteps(w.r, w.o)
	if len(steps) != 5 || !strings.HasPrefix(steps[0], "Shut the new VM SQL01 down on HV02, turning it off") || steps[4] != "Start SQL01 on vc01.example.com." {
		t.Fatal(steps)
	}
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "rollback-window")
	w.tick.Checked = true
	w.sync()
	w.run()
	// The window closes once the answer is in, a moment after the request.
	q.drain(func() bool { return len(api.posted()) > 0 && len(u.Overlays()) == 0 })
	if p := api.posted()[0]; p["_path"] != "/api/rollback/run" || p["id"] != "rb1" || p["confirm"] != "SQL01" || p["start"] != true {
		t.Fatal(p)
	}
	var gotVM, gotHost string
	j.OpenGuest = func(vm, host string) { gotVM, gotHost = vm, host }
	j.openACDetails(r)
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "aftercut-details")
	// Details follows the row while it is open: marked as fixed up, it says so.
	says := func() string { return shownText(u.Overlays()[len(u.Overlays())-1].Widget) }
	if s := says(); !strings.Contains(s, "Done with steps to check: ") || !strings.Contains(s, "Fix up now") {
		t.Fatal(s)
	}
	f := &j.after.Fixups[0]
	was2 := *f
	f.State, f.Message = "done", "Marked as fixed up by hand."
	j.refresh()
	if s := says(); !strings.Contains(s, "Done: Marked as fixed up by hand.") || strings.Contains(s, "Fix up now") {
		t.Fatal(s)
	}
	*f = was2
	j.refresh()
	// Open Prepare and fix up presets the guest tool on the new VM and the
	// host it was created on (acDetails' vmGuestTargetNewVm(c.name, c.host)).
	var open *ui.Button
	for _, o := range u.Overlays() {
		ui.Walk(o.Widget, func(w ui.Widget) bool {
			if b, ok := w.(*ui.Button); ok && b.Text == "Open Prepare and fix up" {
				open = b
			}
			return true
		})
	}
	if open == nil {
		t.Fatal("no Open Prepare and fix up")
	}
	open.OnClick()
	if gotVM != "SQL01" || gotHost != "HV02" {
		t.Fatal(gotVM, gotHost)
	}
	if n := len(u.Overlays()); n != 0 {
		t.Fatal("Details stays open over the tool", n)
	}
}

// Details has an Old VM part when something was read of the old VM or vCenter
// can be asked, as in the page; never for a Hyper-V VM that nothing is known of.
func TestDetailsNameTheOldVMOnlyWhenThereIsOne(t *testing.T) {
	for _, w := range []struct {
		source string
		old    bool
		want   bool
	}{{"", false, true}, {"hyperv", false, false}, {"hyperv", true, true}} {
		v, js := &PlanVMMore{}, `{"name":"APP01"}`
		if w.old {
			js = `{"name":"APP01","oldVM":{"powerState":"poweredOff"}}`
		}
		if err := json.Unmarshal([]byte(js), v); err != nil {
			t.Fatal(err)
		}
		c := &acCtx{j: &Jobs{}, r: JobRow{Source: w.source}, p: &PlanMore{ID: "p1"}, v: v}
		if got := containsStr(c.detailNames(), "Old VM"); got != w.want {
			t.Errorf("%+v: %v", w, got)
		}
	}
}

// The answer to Check now is news: it goes away by itself, as in the page.
func TestTheAnswerToCheckNowGoesAway(t *testing.T) {
	was := newsFor
	newsFor = 20 * time.Millisecond
	defer func() { newsFor = was }()
	j := NewJobs(&fakeAPI{rows: sampleRows()})
	q := make(uiThread, 64)
	j.Post = q.post
	j.postThen("/api/checknow", map[string]any{"kind": "fixup", "name": "APP01"})
	q.drain(func() bool { return j.note != "" })
	q.drain(func() bool { return j.note == "" })
}

// The way back is not offered for removal while a fix-up runs, Remove now is
// the main button only of an old checkpoint, and after a roll back no fix-up
// is (rule 596).
func TestTheWayBackStaysWhileAFixUpRuns(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v5", Kind: "plan", Plan: "p1", VM: "v5", Name: "SQL01", State: "cutover", Percent: -1})
	j := NewJobs(&acAPI{fakeAPI{rows: rows}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	c := j.acContext(j.row("plan:p1|v5"))
	for _, state := range []string{"waiting", "running"} {
		c.fx.State = state
		if it := c.cpItem(); it.action != nil || !it.wait || it.text != "Kept until the fix-up finishes and passes." {
			t.Fatal(state, it)
		}
	}
	c.fx.State = "warning"
	list := j.after.Checkpoints
	// It is not merging yet while the app still checks (rule 601).
	busy := list[0].Busy
	for b, want := range map[string]string{"removing": "Checking whether it can be removed.", "merging": "Hyper-V is merging it into the disks."} {
		if list[0].Busy = b; c.cpItem().text != want {
			t.Fatal(b, c.cpItem().text)
		}
	}
	list[0].Busy = busy
	if it := c.cpItem(); it.plain || it.action == nil {
		t.Fatal("an old checkpoint keeps its main button", it)
	}
	list[0].Old, list[0].Note = false, "The merge failed: disk is full."
	if it := c.cpItem(); it.state != "warn" || !it.plain {
		t.Fatal("a checkpoint that is not old has no main button", it)
	}
	c.v.RolledBack = &PlanRollback{At: "2026-12-21T10:00:00Z"}
	for _, it := range c.items() {
		if it.key == "fixup" && !it.plain {
			t.Fatal("a rolled-back VM needs no fix-up")
		}
	}

	// Plan settings above the list opens the plan of the row chosen by hand.
	// Without a choice by hand it opens the plan used last.
	opened := func() (id string) {
		j.planBtn.OnClick()
		o := u.Overlays()[len(u.Overlays())-1]
		ui.Walk(o.Widget, func(w ui.Widget) bool {
			if s, ok := w.(*PlanSettings); ok {
				id = s.selected
			}
			return true
		})
		return id
	}
	j.list.Selected = "plan:p1|v5"
	if id := opened(); id != "" {
		t.Fatal("a row that nobody chose decides the plan", id)
	}
	j.list.OnSelect("plan:p1|v5")
	if id := opened(); id != "p1" {
		t.Fatal("Plan settings does not open on the row's plan", id)
	}
	if id := opened(); id != "" {
		t.Fatal("the choice counts once", id)
	}
	// A list that shows only rows of one plan opens that plan (rule 603).
	keys := j.keys
	j.keys = []string{"plan:p1|v5"}
	if id := opened(); id != "p1" {
		t.Fatal("the only plan shown is not opened", id)
	}
	j.keys = append([]string{"plan:p1|v5"}, keys...)
	if j.shownPlan() != "" {
		t.Fatal("other rows are shown too")
	}
	j.list.OnSelect("plan:p1|v5")
	j.keys = keys[:1]
	if id := opened(); id != "" {
		t.Fatal("a row the filter hides decides the plan", id)
	}
	if j.keys = nil; j.shownPlan() != "" {
		t.Fatal("nothing is shown")
	}
}
