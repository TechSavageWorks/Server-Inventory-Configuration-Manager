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

type diagAPI struct{ fakeAPI }

func (a *diagAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/plans":
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{"node":"HV01"},"vms":[
 {"id":"v7","name":"APP02","state":"done","hyperVId":"9f1e…","notes":["Created on HV01."],
  "diag":{"at":"2026-12-21T13:10:00Z","headline":"Windows does not start on the new VM: Startup Repair ran and gave up.","level":"fail",
   "findings":[{"code":"heartbeat","level":"fail","say":"Hyper-V's heartbeat has not answered since the VM started 25 minutes ago.","fix":"turnOff"},
    {"code":"srt","level":"warn","say":"Startup Repair's log names a storage filter driver that is not on Hyper-V.","evidence":"SrtTrail.txt: Root cause found: boot critical file C:\\Windows\\system32\\drivers\\vsepflt.sys is corrupt.","fix":"bootTest"},
    {"code":"test","level":"ok","say":"The test VM started Windows on a copy of the same disks."}]}}]}]}`), out)
	case "/api/state":
		return json.Unmarshal([]byte(`{"ui":{"confirmStyle":"tick"},"vmware":{
 "fixups":[{"vm":"APP02","hyperVId":"9f1e…","via":"PowerShell Direct","state":"failed","message":"Windows did not start within 20 minutes."}]}}`), out)
	case "/api/vmlog?vm=APP02":
		return json.Unmarshal([]byte(`{"text":"2026-12-21 1:02:11 PM Cutover: the guest shut down cleanly.\n2026-12-21 1:02:40 PM Cutover: last changes copied and verified (1.2 GB).\n2026-12-21 1:03:05 PM New VM APP02 created on HV01 and started.\n2026-12-21 1:23:05 PM Fix-up: Windows did not start within 20 minutes.","path":"C:\\Users\\admin\\AppData\\Local\\Server Inventory Configuration Manager\\Logs\\VMs\\APP02.log","exists":true,
 "actions":[{"at":"2026-12-21T13:02:00Z","action":"Cut over","where":"HV01","by":"EXAMPLE\\admin","result":"done","text":"The new VM was made and started."},{"at":"2026-12-21T13:23:05Z","action":"Fix up","by":"EXAMPLE\\admin","result":"failed","text":"Windows did not start within 20 minutes."}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func TestDiagnoseStartProblem(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v7", Kind: "plan", Plan: "p1", VM: "v7", Method: "Migration plan", Name: "APP02", State: "cutover", StateText: "Cut over", Percent: -1})
	api := &diagAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	r := j.row("plan:p1|v7")
	_, v := j.planVM(r)
	if v == nil || !diagOffered(v, j.after) || len(v.Diag.Findings) != 3 {
		t.Fatal("diag not offered")
	}
	box := j.diagBox(r)
	if box == nil {
		t.Fatal("no box")
	}
	solo := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, box))
	solo.Resize(ui.Size{W: 900, H: 300})
	nativeuitest.Render(t, solo, ui.Size{W: 900, H: 300}, "diagnose-box-only")
	// A finished fix-up hides it unless a diagnosis was made.
	done := &AfterCutover{Fixups: []FixupNow{{VM: "APP02", State: "done"}}}
	plain := *v
	plain.Diag = nil
	if diagOffered(&plain, done) || !diagOffered(&plain, nil) {
		t.Fatal("offered")
	}
	j.list.Selected = r.Key
	j.showPane()
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "diagnose-box")
	// Run a boot test posts the plan action.
	b := findButton(u.Root, "Run a boot test")
	if b == nil {
		t.Fatal("no boot test button")
	}
	b.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted()[0]; p["_path"] != "/api/plans" || p["action"] != "diagBootTest" || p["id"] != "p1" {
		t.Fatal(p)
	}
	// Turn it off asks with a tick box and sends the name.
	findButton(u.Root, "Turn it off and read its disk").OnClick()
	pc := j.planConfirmLast
	if pc == nil || !pc.run.Disabled {
		t.Fatal("confirm")
	}
	pc.tick.Checked = true
	pc.tick.OnChange(true)
	pc.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 1 })
	if p := api.posted()[1]; p["action"] != "diagTurnOff" || p["confirm"] != "APP02" {
		t.Fatal(p)
	}
	// A new Windows VM whose Secure Boot is set up for Linux (rule 577).
	_, v = j.planVM(r)
	v.Diag.Findings = []DiagFinding{{Code: "secureboot", Level: "fail", Fix: "secureBoot", Say: "The new VM's Secure Boot is set up for Linux, so it refuses to start Windows."}}
	j.showPane()
	findButton(u.Root, "Correct Secure Boot and start it").OnClick()
	pc = j.planConfirmLast
	pc.tick.Checked = true
	pc.tick.OnChange(true)
	pc.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 2 })
	if p := api.posted()[2]; p["action"] != "diagSecureBoot" || p["confirm"] != "APP02" {
		t.Fatal(p)
	}
	// Windows never answered the fix-up: the way on is to find out why, then
	// to what was found, and only a VM that runs is fixed up again (rule 578).
	c := j.acContext(r)
	v = c.v
	v.Diag.Findings = []DiagFinding{{Code: "secureboot", Level: "fail", Fix: "secureBoot", Say: "Secure Boot is set up for Linux."}}
	c.fx.NoWindows, c.fx.Finished = true, "2026-12-21T18:23:05Z"
	v.Diag.At = "2026-12-21T18:00:00Z"
	if a := c.fixItem().action; a == nil || a.label != "Diagnose start problem" {
		t.Fatal("before a check", a)
	}
	v.Diag.At = "2026-12-21T18:30:00Z"
	a := c.fixItem().action
	if a == nil || a.label != "Show the cause" {
		t.Fatal("after a check", a)
	}
	j.showPane()
	u.Resize(ui.Size{W: 1366, H: 700})
	a.fn()
	fix := findButton(j.pane, "Correct Secure Boot and start it")
	if fix == nil || fix.Bounds.Y < j.pane.Bounds.Y || fix.Bounds.Bottom() > j.pane.Bounds.Bottom() {
		t.Fatal("the finding's fix is out of view")
	}
	v.Diag.Step = "facts"
	if c.fixItem().action != nil {
		t.Fatal("offered while it checks")
	}
	v.Diag.Step = ""
	v.Diag.Findings = append(v.Diag.Findings, DiagFinding{Code: "running"})
	if a := c.fixItem().action; a == nil || !strings.HasPrefix(a.label, "Fix up") {
		t.Fatal("Windows runs", a)
	}
	c.fx.NoWindows = false
	// The fix-up still waits: on for minutes without an answer, then off
	// (rules 588 and 589). Either comes before the other steps.
	was0 := *c.fx
	c.fx.State, c.fx.Started, v.Diag = "waiting", c.now.Add(-10*time.Minute).UTC().Format(time.RFC3339), nil
	for _, w := range []struct{ last, text, label string }{
		{"APP02 has been on for 120 s; Windows in it has not answered yet", "Waiting for Windows to start (", "Check now"},
		{"APP02 has been on for 420 s; Windows in it has not answered yet", "APP02 has been on for 7 min, but Windows in it has not answered. It may not start.", "Diagnose start problem"},
		{"APP02 is Off", "APP02 is off, so its fix-up cannot run. Start it to finish the move.", "Start the new VM"},
	} {
		c.fx.LastTry = w.last
		it := c.fixItem()
		if !strings.HasPrefix(it.text, w.text) || it.action == nil || it.action.label != w.label || it.lead != (w.label != "Check now") {
			t.Fatal(w.last, it.text, it.action, it.lead)
		}
		if w := RowWork(*v, c.p, nil, j.after); (w == nil) != it.lead {
			t.Fatal(w.Short, "stays a running bar", it.lead)
		}
		if l := acLead(c.items()); (l != nil) != it.lead || l != nil && l.action.label != w.label {
			t.Fatal(w.last, "the first step is", l)
		}
	}
	v.Diag = &PlanDiag{At: "2026-12-21T18:30:00Z", Error: "The old VM of APP02 is on. The new VM was not started."}
	if it := c.fixItem(); it.text != v.Diag.Error || it.action.label != "Start the new VM" {
		t.Fatal("refused", it.text)
	}
	j.showPane()
	if s := hbTexts(j.pane); strings.Contains(s, "The last check stopped") || !strings.Contains(s, v.Diag.Error) {
		t.Fatal("refusal", s)
	}
	n := len(api.posted())
	c.fixItem().action.fn()
	pc = j.planConfirmLast
	pc.tick.Checked = true
	pc.tick.OnChange(true)
	pc.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > n })
	if p := api.posted()[n]; p["action"] != "diagStart" || p["confirm"] != "APP02" {
		t.Fatal(p)
	}
	q.drain(func() bool { x, _ := j.planVM(r); return x != nil })
	c = j.acContext(r)
	v = c.v
	*c.fx, v.Diag = was0, &PlanDiag{At: "2026-12-21T18:30:00Z", Findings: []DiagFinding{{Code: "off", Level: "info", Say: "The new VM is off.", Fix: "start"}}}
	j.showPane()
	if findButton(j.pane, "Start the new VM") == nil {
		t.Fatal("the check does not offer the start")
	}
	j.showPane()
	// This VM's tasks: the log opens and reads the VM's log.
	logTask := jobTask(j, "Log")
	if logTask == nil {
		t.Fatal("no Log task")
	}
	logTask.OnClick()
	w := j.logWin
	q.drain(func() bool { return w.loaded })
	if w.acts.Text != "Recent actions (2, 1 failed)" || !w.text.ReadOnly || w.path.Text == "" {
		t.Fatal(w.acts.Text, w.path.Text)
	}
	// The actions open in place, under their line.
	w.acts.OnClick()
	if !w.fold.open() || len(w.fold.body.Children) == 0 {
		t.Fatal("actions stay closed")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "vm-log")
	w.copyAll()
	if w.status.Text != "Copied 4 lines." {
		t.Fatal(w.status.Text)
	}
	w.d.OnClose()
	if !w.closed {
		t.Fatal("still polling")
	}
}

// findButton finds a button by its words in w's tree.
func findButton(w ui.Widget, text string) *ui.Button {
	if w == nil {
		return nil
	}
	if b, ok := w.(*ui.Button); ok && b.Text == text {
		return b
	}
	for _, c := range w.Base().Children {
		if b := findButton(c, text); b != nil {
			return b
		}
	}
	return nil
}

// After Migrate again an earlier roll back is history: a VM whose new cutover
// and fix-up are done offers no diagnosis (rule 583).
func TestNoDiagnosisAfterAFinishedSecondCutover(t *testing.T) {
	after := &AfterCutover{Fixups: []FixupNow{{VM: "APP02", State: "done"}}}
	v := &PlanVMMore{Name: "APP02", State: "done", HyperVID: "new", RolledBack: &PlanRollback{At: "2026-12-20T10:00:00Z", Again: "2026-12-20T12:00:00Z"}}
	if diagOffered(v, after) {
		t.Error("offered after the second cutover")
	}
	v.RolledBack.Again = ""
	if !diagOffered(v, after) {
		t.Error("not offered for a rolled back VM")
	}
}
