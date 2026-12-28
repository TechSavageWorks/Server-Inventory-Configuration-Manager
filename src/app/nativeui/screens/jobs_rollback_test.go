package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type rbBoxAPI struct{ fakeAPI }

func (a *rbBoxAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{"node":"HV01","cluster":true},"vms":[
 {"id":"v4","name":"SQL02","state":"done","seeded":true,"rolledBack":{"at":"2026-12-21T07:40:00Z","newId":"9c1e","newName":"SQL02","host":"HV01","message":"The new VM was turned off and the old VM started.",
  "sourceCheck":{"blocks":["Database Sales is not online on the old server."],"notes":["SQL Server answered on 192.0.2.40."],"checkedAt":"2026-12-21T07:42:00Z"}}}]}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// A rolled-back plan VM's details show asRollbackBox: what happened, the
// old server's check. Tasks has Check the old server again, Migrate again and
// Delete the new VM.
func TestRollbackBox(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v4", Kind: "plan", Plan: "p1", VM: "v4", Method: "Migration plan", Name: "SQL02", State: "rolledback", StateText: "Rolled back", Percent: -1,
		Reason: "Rolled back at 7:40 AM"})
	api := &rbBoxAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) && j.plansMore != nil })
	j.list.Selected = "plan:p1|v4"
	j.showPane()
	u.Layout()
	got := hbTexts(j.body)
	for _, want := range []string{"Rolled back 2026-12-21", "The old VM runs again. The new VM SQL02 is off for review on HV01; the copies are kept.",
		"The old server did not pass its checks after the rollback", "Database Sales is not online on the old server.", "SQL Server answered on 192.0.2.40."} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "Rolled back at 7:40 AM") {
		t.Fatal("the reason repeats under the box")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-rolled-back")
	// The buttons are in Tasks: the check first while the server fails it.
	if findButton(j.body, "Migrate again") != nil {
		t.Fatal("Migrate again stands in the box too")
	}
	if p := j.tasks.Primary; p == nil || p.Text != "Check the old server again" {
		t.Fatalf("the next step is %+v", p)
	}
	heads := map[string]int{}
	seen := map[string]bool{}
	for _, g := range j.tasks.Groups {
		heads[g.Name]++
		for _, x := range g.Tasks {
			seen[x.Text] = true
		}
	}
	if !seen["Migrate again"] || heads["This server"] > 1 {
		t.Fatalf("tasks %v under %v", seen, heads)
	}
	for _, x := range j.tasks.Danger {
		if x.Text == "Delete the new VM" {
			x.OnClick()
		}
	}
	if j.planConfirmLast == nil {
		t.Fatal("Delete the new VM is not in Tasks")
	}
	if got := j.planConfirmLast.tick.Text; got != "I understand the new VM SQL02 and files saved only on it are deleted" {
		t.Fatal(got)
	}
	j.planConfirmLast.tick.Checked = true
	j.planConfirmLast.run.Disabled = false
	j.planConfirmLast.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	p := api.posted()[0]
	if p["action"] != "deleteNewVM" || p["id"] != "p1" || p["vmIds"].([]any)[0] != "v4" || p["confirm"] != "SQL02" {
		t.Fatal(p)
	}
}
