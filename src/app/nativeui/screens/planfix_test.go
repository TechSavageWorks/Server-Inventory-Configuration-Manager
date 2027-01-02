package screens

import (
	"context"
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type planFixAPI struct{ fakeAPI }

func (a *planFixAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{},"vms":[
 {"id":"v1","name":"WEB01","state":"failed","seeded":true,"error":"Cutover failed: the job ended early"},
 {"id":"v2","name":"WEB02","state":"ready","seeded":true,"gate":{"blocks":["A backup is running."]}},
 {"id":"v3","name":"WEB03","state":"testing","seeded":true,"roles":["sql"],"test":{"name":"WEB03-test"},"testCheck":{"state":"failed","testVM":"WEB03-test"}},
 {"id":"v4","name":"WEB04","state":"ready","seeded":true,"rolledBack":{"at":"2026-12-20T10:00:00Z"}},
 {"id":"v5","name":"WEB05","state":"failed","seeded":true,"error":"The snapshot chain does not end in the disk the VM ran on"},
 {"id":"v6","name":"WEB06","state":"failed","seeded":true,"error":"Fix that and sync again to copy it through VDDK while it runs"},
 {"id":"v7","name":"WEB07","state":"failed","seeded":true,"leftover":{"canClean":true}}]}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// A plan VM's row has the first fix its details have (dpFixButton).
func TestPlanRowFix(t *testing.T) {
	loadCatalog(t)
	want := map[string]string{"v1": "Copy again", "v2": "Check the old server again", "v3": "Run the checks on the test VM", "v4": "Migrate again", "v5": "Consolidate the disks", "v6": "Retry with VDDK", "v7": "Clean up and cut over again"}
	var rows []JobRow
	for id := range want {
		rows = append(rows, JobRow{Key: "plan:p1|" + id, Kind: "plan", Plan: "p1", VM: id, Method: "Migration plan", Name: "WEB0" + id[1:], State: "failed", StateText: "Failed", Percent: -1})
	}
	api := &planFixAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	moved := ""
	j.OpenMove = func(id, _ string) { moved = id }
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	for id, text := range want {
		got, run := j.rowFix(j.row("plan:p1|" + id))
		if got != text || (run != nil) != (text != "") {
			t.Errorf("%s: %q, want %q", id, got, text)
		}
	}
	// The Needs you card of a rolled-back VM has its Migrate again.
	card := ""
	for _, f := range j.Fixes() {
		if f.Key == "plan:p1|v4" && f.Fix != nil {
			card = f.FixText
		}
	}
	if card != "Migrate again" {
		t.Errorf("the rolled-back card's button is %q", card)
	}
	if _, run := j.rowFix(j.row("plan:p1|v5")); run != nil {
		run()
	}
	if moved != "v5" {
		t.Error("Consolidate the disks opens", moved)
	}
	if _, run := j.rowFix(j.row("plan:p1|v1")); run != nil {
		run()
	}
	q.drain(func() bool { return len(api.posted()) == 1 })
	if p := api.posted()[0]; p["action"] != "sync" {
		t.Error(p)
	}
}
