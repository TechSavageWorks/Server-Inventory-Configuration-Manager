package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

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
		return json.Unmarshal([]byte(`{"vmware":{"guestAuto":{"hasPassword":true},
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
	if txt, fn := j.rowFix(r); fn == nil || txt != "Run the role checks again" {
		t.Fatal(txt)
	}
	j.list.Selected = r.Key
	j.showPane()
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "aftercut-checklist")
	_, fn := j.rowFix(r)
	fn()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted()[0]; p["_path"] != "/api/rolecheck" || p["vm"] != "SQL01" {
		t.Fatal(p)
	}
	j.openACDetails(r)
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "aftercut-details")
}
