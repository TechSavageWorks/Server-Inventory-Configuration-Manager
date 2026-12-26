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

type rckBoxAPI struct{ fakeAPI }

func (a *rckBoxAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{"node":"HV01"},"vms":[
 {"id":"v8","name":"WEB03","state":"copying","seeded":true}]}],
 "replicaChecks":{"runs":[{"id":"r9","planId":"p1","vmId":"v8","vm":"WEB03","state":"failed","started":"2026-12-21T06:00:00Z","finished":"2026-12-21T06:14:00Z","message":"1 check failed.","report":"C:\\reports\\r9.html",
  "checks":[{"name":"Reach Windows","state":"pass","expected":"Answers","found":"Answered in 52 s"},{"name":"Service W3SVC","state":"fail","expected":"Running","found":"Stopped","evidence":"Service Control Manager event 7000."},{"name":"Ping 192.0.2.10","state":"warn","expected":"Replies","found":"No reply (isolated network)"}]}]}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func (a *rckBoxAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/replicachecks" {
		a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"queued":[{"planId":"p1","vmId":"v8"}],"skipped":{}}`), out)
	}
	return a.fakeAPI.Post(ctx, path, body, out)
}

func TestReplicaCheckBox(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	if got := RckLine(nil, nil, false, now); !strings.HasPrefix(got, "not checked yet.") {
		t.Fatal(got)
	}
	if got := RckLine(&ReplicaCheckRun{StepText: "Waiting for Windows", TestVM: "WEB03-test"}, nil, false, now); got != "Waiting for Windows (WEB03-test)." {
		t.Fatal(got)
	}
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v8", Kind: "plan", Plan: "p1", VM: "v8", Method: "Migration plan", Name: "WEB03", State: "sync", StateText: "In sync", Percent: -1})
	api := &rckBoxAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) && j.plansMore != nil })
	r := j.row("plan:p1|v8")
	box := j.rckBox(r)
	if box == nil {
		t.Fatal("no box")
	}
	solo := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, box))
	solo.Resize(ui.Size{W: 900, H: 300})
	nativeuitest.Render(t, solo, ui.Size{W: 900, H: 300}, "replica-check-box")
	b := findButton(box, "Run the replica check again")
	if b == nil || b.Kind != ui.BtnPrimary {
		t.Fatal("run button")
	}
	if findButton(box, "PDF") == nil {
		t.Fatal("report buttons")
	}
	b.OnClick()
	q.drain(func() bool { return strings.HasPrefix(j.note, "The replica check is queued.") })
	if p := api.posted()[0]; p["_path"] != "/api/replicachecks" || p["plan"] != "p1" || p["only"] != true {
		t.Fatal(p)
	}
}
