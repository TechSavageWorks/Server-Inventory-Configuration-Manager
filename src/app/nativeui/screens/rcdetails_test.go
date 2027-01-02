package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type tcBoxAPI struct{ fakeAPI }

func (a *tcBoxAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/plans":
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{"node":"HV01"},"vms":[
 {"id":"v5","name":"SQL03","state":"testing","seeded":true,"roles":["sql"],"test":{"name":"SQL03-TEST","vmId":"77aa"},"testCheck":{"state":"failed","testVM":"SQL03-TEST"}}]}]}`), out)
	case "/api/state":
		return json.Unmarshal([]byte(`{"signedInAccount":"EXAMPLE\\admin","vmware":{"guestAuto":{"hasPassword":true,"user":"EXAMPLE\\admin"},
 "roleChecks":[{"vm":"SQL03-TEST","roles":["sql"],"state":"failed","message":"Database Sales is not online.","finished":"2026-12-21T08:10:00Z",
  "checks":[{"name":"Reach Windows","state":"pass","expected":"Answers","found":"Answered"},{"name":"Database Sales","state":"fail","expected":"Online","found":"Recovery pending","why":"The log disk is missing."}]}]}}`), out)
	case "/api/rolecheck?vm=SQL03-TEST":
		return json.Unmarshal([]byte(`{"check":{"vm":"SQL03-TEST","roles":["sql"],"finished":"2026-12-21T08:10:00Z","message":"Database Sales is not online.",
  "checks":[{"name":"Database Sales","state":"fail","expected":"Online","found":"Recovery pending","why":"The log disk is missing."}],"raw":{"databases":[{"name":"Sales","state":"RECOVERY_PENDING"}]}}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// A plan VM's test VM that failed its SQL Server checks shows
// mpTestCheckBox: the message, each check, Run the checks on the test VM
// as the fix, and Copy the evidence.
func TestTestCheckBox(t *testing.T) {
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v5", Kind: "plan", Plan: "p1", VM: "v5", Method: "Migration plan", Name: "SQL03", State: "testing", StateText: "Testing", Percent: -1})
	api := &tcBoxAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	host := nativeuitest.NewHost()
	u := ui.NewUI(ui.Light, host, j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) && j.plansMore != nil && j.after != nil })
	j.list.Selected = "plan:p1|v5"
	j.showPane()
	u.Layout()
	got := hbTexts(j.body)
	for _, want := range []string{"SQL Server on the test VM: ", "Database Sales is not online.", "Database Sales\nFailed\nOnline\nRecovery pending\nThe log disk is missing.\nReach Windows\nPassed\nAnswers\nAnswered"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "rc-table")
	if b := findButton(j.body, "Run the checks on the test VM"); b == nil || b.Kind != ui.BtnPrimary {
		t.Fatal("test checks button")
	}
	findButton(j.body, "Copy the evidence").OnClick()
	q.drain(func() bool { return host.Clip != "" })
	if strings.Contains(host.Clip, "Z\n") {
		t.Error("a raw time in the evidence")
	}
	if !strings.HasPrefix(host.Clip, "Role checks of SQL03-TEST (SQL Server), 2026-12-21") || !strings.Contains(host.Clip, "- Database Sales: FAILED; expected Online; found Recovery pending. The log disk is missing.") || !strings.Contains(host.Clip, "RECOVERY_PENDING") {
		t.Fatal(host.Clip)
	}
	findButton(j.body, "Run the checks on the test VM").OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted()[0]; p["action"] != "testChecks" || p["id"] != "p1" || p["vmIds"].([]any)[0] != "v5" {
		t.Fatal(p)
	}
}
