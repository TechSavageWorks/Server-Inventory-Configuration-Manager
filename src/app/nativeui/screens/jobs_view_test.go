package screens

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/shell"
)

// fakeAPI answers /api/servers with fictional rows and records posts.
type fakeAPI struct {
	rows  []JobRow
	posts []map[string]any
}

func (f *fakeAPI) Get(_ context.Context, path string, out any) error {
	b, _ := json.Marshal(map[string]any{"ok": true, "rows": f.rows, "summary": map[string]any{"total": len(f.rows)}})
	return json.Unmarshal(b, out)
}

func (f *fakeAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	f.posts = append(f.posts, m)
	return nil
}

func sampleRows() []JobRow {
	return []JobRow{
		{Key: "plan:p1:PRINT01", Kind: "plan", Method: "Migration plan", Name: "PRINT01", State: "finished", StateText: "Finished", Percent: -1, LastSync: "2026-12-20T15:14:00Z", Wave: 1, PlanName: "Branch office", Found: []RoleHit{{Role: "print"}}},
		{Key: "job:a1:DC01", Kind: "job", Method: "Agent replication", Detail: "to HV02", Name: "DC01", State: "insync", StateText: "In sync", Percent: -1, Seeded: true, LastSync: "2026-12-20T11:08:00Z", Wave: 2, Found: []RoleHit{{Role: "dc"}, {Role: "dns"}}, Actions: []string{"cutover", "test", "sync", "pause"}},
		{Key: "job:a2:BR-FS01", Kind: "job", Method: "Agent replication", Name: "BR-FS01", State: "seeding", StateText: "Initial copy", Percent: 42, BytesRead: 1, Wave: 3, Actions: []string{"pause"}},
		{Key: "job:a3:FS01", Kind: "job", Method: "Agent replication", Name: "FS01", State: "behind", StateText: "Behind", Reason: "The last copy is 3 hours old; FS01 did not answer.", Percent: -1, Seeded: true, Wave: 3, Actions: []string{"sync", "resume"}},
		{Key: "vm:SQL01", Kind: "vm", Name: "SQL01", State: "notconfigured", StateText: "Not configured", Percent: -1, Roles: []string{"sql"}},
	}
}

func TestJobsScreen(t *testing.T) {
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	loc := time.FixedZone("ET", -5*3600)
	j.Now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, loc) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 728})
	j.load()
	if got := j.tiles.Tiles[0].Value; got != "5" {
		t.Fatalf("All tile %s", got)
	}
	if v := j.tiles.Tiles[6].Value; v != "1" || !j.tiles.Tiles[6].Alert {
		t.Fatalf("Needs you tile %s %v", v, j.tiles.Tiles[6].Alert)
	}
	if j.tiles.Tiles[3].Need != "1 needs you" {
		t.Fatalf("Replicate need %q", j.tiles.Tiles[3].Need)
	}
	j.tiles.OnPick("replicate")
	if len(j.keys) != 3 {
		t.Fatalf("replicate shows %v", j.keys)
	}
	j.tiles.OnPick("all")
	j.text = "fs01"
	j.refresh()
	if len(j.keys) != 2 {
		t.Fatalf("text filter %v", j.keys)
	}
	j.text = ""
	j.refresh()
	j.list.Selected = "job:a1:DC01"
	j.showPane()
	var sync *ui.Task
	for _, g := range j.tasks.Groups {
		for _, task := range g.Tasks {
			if task.Text == "Sync now" {
				sync = task
			}
		}
	}
	if sync == nil || j.tasks.Primary == nil || j.tasks.Primary.Text != "Cut over…" {
		t.Fatalf("tasks %+v primary %+v", j.tasks.Groups, j.tasks.Primary)
	}
	sync.OnClick()
	deadline := time.Now().Add(2 * time.Second)
	for len(api.posts) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(api.posts) != 1 || api.posts[0]["action"] != "sync" {
		t.Fatalf("posts %v", api.posts)
	}
	if LastText(j.row("job:a1:DC01"), j.Now()) != "6:08 AM" {
		t.Fatal("last copy")
	}
	nativeuitest.LoadIcons(t)
	for _, th := range []struct {
		name string
		t    ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		st := &shell.State{Area: shell.AreaMigration, Tool: map[shell.Area]string{shell.AreaMigration: "servers"}, Connected: true, Computer: "ADMIN01"}
		f := shell.New(st, shell.Callbacks{}, j)
		uu := ui.NewUI(th.t, nativeuitest.NewHost(), f)
		uu.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, uu, ui.Size{W: 1366, H: 768}, "live-jobs-"+th.name)
	}
}

func TestCutoverDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	loc := time.FixedZone("ET", -5*3600)
	j.Now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, loc) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	j.list.Selected = "job:a1:DC01"
	j.showPane()
	if j.tasks.Primary == nil || j.tasks.Primary.Disabled {
		t.Fatal("Cut over task off")
	}
	j.tasks.Primary.OnClick()
	if len(u.Overlays()) != 1 {
		t.Fatal("no drawer")
	}
	d := u.Overlays()[0].Widget.(*ui.Drawer)
	if d.Title != "Cut over the selected servers" {
		t.Fatalf("title %q", d.Title)
	}
	waves := CutTimes([]JobRow{{Wave: 2}, {Wave: 1}, {Wave: 2}}, j.Now(), 60)
	if len(waves) != 2 || waves[0].Wave != 1 || waves[1].Count != 2 || waves[1].At.Sub(waves[0].At) != time.Hour {
		t.Fatalf("waves %+v", waves)
	}
	if tm, ok := parseLocal("2026-12-22 6:00 pm", loc); !ok || tm.Hour() != 18 {
		t.Fatalf("parse %v %v", tm, ok)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "live-cutover-light")
}
