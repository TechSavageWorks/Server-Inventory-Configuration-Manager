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

type diAPI struct{ fakeAPI }

func (a *diAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/history/migrations?agent=a1&job=") {
		return json.Unmarshal([]byte(`{"migration":{"id":"m1","syncCount":15,"totalActiveSeconds":9000,"lastSyncAt":"2026-12-20T11:08:00Z",
 "drives":[{"key":"disk:C:","label":"C:","syncCount":14,"failedCount":1,"totalSeconds":7400,"initialSeconds":5400,"lastSeconds":180,"medianDeltaSeconds":160,"lastSyncAt":"2026-12-20T11:08:00Z"}],
 "syncs":[{"seq":13,"startedAt":"2026-12-20T10:05:00Z","durationSeconds":170,"status":"completed","drives":[{"key":"disk:C:","status":"completed","startedAt":"2026-12-20T10:05:00Z","durationSeconds":160}]},
          {"seq":14,"startedAt":"2026-12-20T11:05:00Z","durationSeconds":190,"status":"failed","drives":[{"key":"disk:C:","status":"failed","startedAt":"2026-12-20T11:05:00Z","durationSeconds":175}]}]}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func TestDriveInspector(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := sampleRows()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	st := dcStatus()
	st.State = "syncing"
	st.Disks[0] = DiskStatus{Source: "C:", Target: "HV02", Size: 128849018880, Chunks: 1920, Done: 640, Read: 42949672960, Sent: 6442450944,
		Transfer: &DiskTransfer{Planned: 42949672960, Remaining: 21474836480, Confirmed: 19327352832, SampledAt: now.Add(-5 * time.Second).Format(time.RFC3339), RateKnown: true, ReadRate: 104857600, SendRate: 31457280}}
	rows[1].JobStatus, rows[1].Agent, rows[1].Job, rows[1].Host = st, "a1", "j1", "DC01"
	api := &diAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	j.Now = func() time.Time { return now }
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.byKey) > 0 })
	r := j.row("job:a1:DC01")
	items := j.jobItems(r)
	c := items[0]
	if c.Badge != "Copying" || c.Tone != "active" || c.Pct != 50 || c.Amount != "20.0 GB to check" || c.Rate != "100 MB/s" || c.Eta != "3 minutes left" || c.Ctx != "30.0 MB/s sent" {
		t.Fatalf("%+v", c)
	}
	if c.Live == nil || c.Live.Facts[0][0] != "Disk progress" || c.Live.Facts[1][0] != "Checked" || c.Switch != "Disk C: · 50%" {
		t.Fatalf("live %+v %q", c.Live, c.Switch)
	}
	if tone, title, text := DriveDiag(c); tone != "" || title != "Copying disk C:" || text != "20.0 GB to check at 100 MB/s." {
		t.Fatal(tone, title, text)
	}
	if tone, title, _ := DriveDiag(items[1]); tone != "danger" || title != "Disk D: Data needs attention" || items[1].Switch != "Disk D: Data · Failed" {
		t.Fatal(tone, title)
	}
	n := j.openDriveInspector(r, "disk:D: Data")
	q.drain(func() bool { return n.hist.migration != nil })
	if n.d.Title != "D: Data — Drive Inspector" || n.errSec.Hidden || n.errText.Text != "The receiver refused the copy." || !n.liveSec.Hidden || len(n.pills.Children) != 2 {
		t.Fatal("inspector on D:", n.d.Title)
	}
	if n.histMet.Text != "15 job runs" {
		t.Fatal(n.histMet.Text)
	}
	n.pills.Children[0].(*drivePill).OnClick()
	if n.selected != "disk:C:" || n.liveSec.Hidden || !n.errSec.Hidden || n.histMet.Text != "14 runs" || !n.retry.Disabled {
		t.Fatal("switch to C:", n.selected, n.histMet.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "drive-inspector")
	n.pills.Children[1].(*drivePill).OnClick()
	n.syncNow()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted(); p[0]["action"] != "sync" || p[0]["keys"].([]any)[0] != "job:a1:DC01" {
		t.Fatal(p)
	}
	var m RateMeter
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m.Measure("k", 0, 0, 100<<20, t0)
	if sp, left := m.Measure("k", 10<<20, 10<<20, 100<<20, t0.Add(2*time.Second)); sp != "5.0 MB/s" || left != "under a minute" {
		t.Fatal(sp, left)
	}
}

func TestReceiverSide(t *testing.T) {
	var r ReceiverNow
	_ = json.Unmarshal([]byte(`{"running":true,"transfers":[
 {"label":"Disk 0","target":"FS01-disk0.vhdx","state":"done","held":10737418240,"fileSize":11811160064},
 {"label":"Disk 0","target":"FS01-disk0.vhdx","state":"running","pass":2,"chunks":400,"done":100,"held":21474836480,"fileSize":22548578304}]}`), &r)
	got := ReceiverSide(&r, "fs01-disk0.vhdx", 42949672960)
	if len(got) != 2 || got[0] != "Receiver here: writing pass 2, 25%" || got[1] != "In the copy: 20.0 GB of data of about 40.0 GB in use on the old server (50%); copy file 21.0 GB on this computer" {
		t.Fatal(got)
	}
	if ReceiverSide(&r, "other.vhdx", 0) != nil || ReceiverSide(nil, "fs01-disk0.vhdx", 0) != nil {
		t.Fatal("matched another disk")
	}
}
