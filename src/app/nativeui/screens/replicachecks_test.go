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

type rckAPI struct{ fakeAPI }

const rckJSON = `{"plans":[{"id":"p1","name":"Head Office","server":"vcenter.example.com","throttle":"no limit","settings":{"syncMinutes":15,"concurrency":2},
 "summary":{"total":3,"ready":2,"copying":1},
 "vms":[{"id":"vm-1","name":"APP01","state":"ready","seeded":true},{"id":"vm-2","name":"SQL01","state":"ready","seeded":true,"roles":["sql"]},{"id":"vm-3","name":"FS01","state":"copying"}]}],
 "replicaChecks":{"schedules":[{"planId":"p1","enabled":true,"at":"02:00","days":[1,3,5],"vms":["vm-2"],"bootMinutes":20,"services":["MSSQLSERVER"],"next":"2026-12-22T07:00:00Z"}],
  "active":{"id":"r3","planId":"p1","vmId":"vm-1","vm":"APP01","state":"running","stepText":"Waiting for Windows to start","started":"2026-12-21T08:55:00Z"},
  "runs":[{"id":"r2","planId":"p1","vmId":"vm-2","vm":"SQL01","state":"warning","started":"2026-12-21T07:00:00Z","finished":"2026-12-21T07:21:00Z","message":"SQL Server started; one database is in recovery.","report":"r2.html"},
          {"id":"r1","planId":"p1","vmId":"vm-1","vm":"APP01","state":"passed","started":"2026-12-20T07:00:00Z","finished":"2026-12-20T07:15:00Z","message":"Every check passed.","report":"r1.html"}]}}`

func (a *rckAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(rckJSON), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func (a *rckAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/replicachecks" {
		a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"queued":["vm-2"],"skipped":{"FS01":"not copied yet"},"schedule":{"enabled":true,"next":"2026-12-22T07:00:00Z"}}`), out)
	}
	return a.fakeAPI.Post(ctx, path, body, out)
}

func TestReplicaChecks(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &rckAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	s := j.openPlanSettings()
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return s.loaded })
	w := s.openReplicaChecks()
	if !w.enabled.Checked || w.at.Value != "02:00" || w.boot.Value != "20" || w.which.Active != 1 || !w.vmBoxes[1].Checked || w.vmBoxes[0].Checked || len(w.vmBoxes) != 3 {
		t.Fatal("schedule not filled")
	}
	if !w.days[1].Checked || w.days[0].Checked || w.stop.Hidden || len(w.runs.Children) != 1 || len(w.runs.Children[0].(*vmTableW).cells) != 3 {
		t.Fatal("days, stop or runs", len(w.runs.Children))
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replica-checks")
	// The buttons stay in view below the form at every size, and a result
	// takes no more height than its text (lab RR).
	for _, size := range []ui.Size{{W: 1366, H: 768}, {W: 800, H: 600}} {
		u.Resize(size)
		u.Layout()
		if b := w.save.Bounds; b.H == 0 || b.Y+b.H > size.H {
			t.Fatalf("Save at %v in %v", b, size)
		}
		for i, h := range w.runs.Children[0].(*vmTableW).rowH {
			if h > 90 {
				t.Fatalf("row %d is %v high in %v", i, h, size)
			}
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "replica-checks-800")
	u.Resize(ui.Size{W: 1366, H: 768})
	w.vmBoxes[1].Checked = false
	w.sync()
	if !w.save.Disabled {
		t.Fatal("Save should wait for a ticked VM")
	}
	w.which.Active = 0
	w.sync()
	w.saveSchedule()
	q.drain(func() bool { return strings.HasPrefix(w.status.Text, "Saved") })
	p := api.posted()
	sc := p[len(p)-1]["schedule"].(map[string]any)
	if sc["at"] != "02:00" || len(sc["vms"].([]any)) != 0 || sc["bootMinutes"] != 20.0 || sc["services"].([]any)[0] != "MSSQLSERVER" {
		t.Fatal(sc)
	}
	w.run()
	q.drain(func() bool { return strings.HasPrefix(w.status.Text, "The replica") })
	if w.status.Text != "The replica check is queued. It starts a test VM, checks it and removes it again. Left out: FS01 (not copied yet)." {
		t.Fatal(w.status.Text)
	}
}
