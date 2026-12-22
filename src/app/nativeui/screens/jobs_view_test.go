package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/shell"
)

// fakeAPI answers /api/servers with fictional rows and records posts.
type fakeAPI struct {
	mu    sync.Mutex
	rows  []JobRow
	posts []map[string]any
}

func (f *fakeAPI) posted() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any{}, f.posts...)
}

// uiThread stands in for win32.Window.Post: work from the screen's
// goroutines waits until the test runs it on the test's own goroutine.
type uiThread chan func()

func (q uiThread) post(fn func()) { q <- fn }

// flush runs the work queued now and what it queues, until 50 ms pass
// with nothing new.
func (q uiThread) flush() {
	for {
		select {
		case fn := <-q:
			fn()
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

// drain runs queued work until want reports true or 2 s pass.
func (q uiThread) drain(want func() bool) {
	deadline := time.After(2 * time.Second)
	for !want() {
		select {
		case fn := <-q:
			fn()
		case <-deadline:
			return
		}
	}
}

func (f *fakeAPI) Get(_ context.Context, path string, out any) error {
	b, _ := json.Marshal(map[string]any{"ok": true, "rows": f.rows, "summary": map[string]any{"total": len(f.rows)}})
	return json.Unmarshal(b, out)
}

func (f *fakeAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	f.mu.Lock()
	f.posts = append(f.posts, m)
	f.mu.Unlock()
	if path == "/api/plans" && m["action"] == "placement" && out != nil {
		b, _ := json.Marshal(map[string]any{"ok": true, "placement": samplePlacement()})
		return json.Unmarshal(b, out)
	}
	if path == "/api/receivers/find" && out != nil {
		b, _ := json.Marshal(map[string]any{"ok": true, "receivers": []map[string]any{
			{"name": "HV02", "thumbprint": "AB12CD34", "disks": 0, "folder": true, "freeBytes": 2199023255552, "version": "3.6.33", "fingerprint": "AB12-CD34", "seen": []string{"127.0.0.1:44380", "192.0.2.20:44380"}},
			{"name": "OLD", "seen": []string{"192.0.2.30:44380"}},
		}})
		return json.Unmarshal(b, out)
	}
	return nil
}

func sampleRows() []JobRow {
	return []JobRow{
		{Key: "plan:p1:PRINT01", Kind: "plan", Method: "Migration plan", Name: "PRINT01", State: "finished", StateText: "Finished", Percent: -1, LastSync: "2026-12-20T15:14:00Z", Wave: 1, PlanName: "Branch office", Found: []RoleHit{{Role: "print"}}},
		{Key: "job:a1:DC01", Kind: "job", Method: "Agent replication", Detail: "to HV02", Name: "DC01", State: "insync", StateText: "In sync", Percent: -1, Seeded: true, LastSync: "2026-12-20T11:08:00Z", Wave: 2, Found: []RoleHit{{Role: "dc"}, {Role: "dns"}}, Actions: []string{"cutover", "test", "sync", "pause"}, Readiness: readyRow(), LastRound: rctRound(), JobStatus: dcStatus()},
		{Key: "job:a2:BR-FS01", Kind: "job", Method: "Agent replication", Name: "BR-FS01", State: "seeding", StateText: "Initial copy", Percent: 42, BytesRead: 1, BytesPerSecond: 923795456, SecondsLeft: 240, Wave: 3, Actions: []string{"pause"}},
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
	q := make(uiThread, 8)
	j.Post = q.post
	sync.OnClick()
	q.drain(func() bool { return !j.busy && len(api.posted()) == 1 })
	q.drain(func() bool { return len(q) == 0 })
	if p := api.posted(); len(p) != 1 || p[0]["action"] != "sync" {
		t.Fatalf("posts %v", p)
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
		// The smallest window: every toolbar button stays whole.
		uu.Resize(ui.Size{W: 784, H: 561})
		uu.Layout()
		for _, c := range j.bar.Children {
			if b := c.Base().Bounds; b.Right() > j.Bounds.Right()-7 {
				t.Fatalf("a Jobs toolbar control ends at %v of %v", b.Right(), j.Bounds.Right())
			}
		}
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

func TestBulkPane(t *testing.T) {
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	j.list.Checked = map[string]bool{"job:a1:DC01": true, "job:a3:FS01": true}
	j.list.OnChecked()
	g := j.tasks.Groups
	// The bulk actions, then Add to plan… (asPlanButton).
	if len(g) != 1 || len(g[0].Tasks) != len(bulkActs)+1 || g[0].Tasks[len(bulkActs)].Text != "Add to plan…" {
		t.Fatalf("groups %+v", g)
	}
	var syncT *ui.Task
	for _, task := range g[0].Tasks {
		if task.Text == "Sync now (2)" {
			syncT = task
		}
	}
	if syncT == nil || syncT.Disabled {
		t.Fatal("Sync now (2)")
	}
	q := make(uiThread, 8)
	j.Post = q.post
	syncT.OnClick()
	q.drain(func() bool { return !j.busy && len(api.posted()) == 1 })
	if p := api.posted(); len(p) != 1 || len(p[0]["keys"].([]any)) != 2 {
		t.Fatalf("posts %v", p)
	}
}

func TestTestFailoverDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	rows := []JobRow{j.row("job:a1:DC01")}
	if !j.openForm("test", rows) {
		t.Fatal("no form")
	}
	d := u.Overlays()[0].Widget.(*ui.Drawer)
	if d.Title != "Test failover for the selected servers" {
		t.Fatal(d.Title)
	}
	u.CloseOverlay(u.Overlays()[0])
	if !j.openForm("wave", rows) || j.openForm("sync", rows) {
		t.Fatal("wave form / install")
	}
}

func TestInstallDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	rows := []JobRow{{Key: "a", Host: "fs01.example.com"}, {Key: "b", Host: "sql01.example.com"}}
	f := j.openInstall(j.ctx, rows)
	d := u.Overlays()[0].Widget.(*ui.Drawer)
	if d.Title != "Install the agent on the selected servers" || f.list.Value != "fs01.example.com\nsql01.example.com" {
		t.Fatal(d.Title, f.list.Value)
	}
	if !f.sign.isCurrent() || !f.sign.userF.Base().Hidden || f.sign.note.Text != "Your account needs administrator rights on each server." {
		t.Fatal("starts with the current sign-in")
	}
	f.sign.platform.Value = "linux"
	f.sign.apply()
	if f.sign.isCurrent() || !f.sign.cur.Disabled || !strings.HasPrefix(f.sign.why.Text, "Your current sign-in cannot be used here: Linux servers") || f.sign.userF.Base().Hidden {
		t.Fatal("Linux needs an account")
	}
	f.sign.platform.Value = "windows"
	f.sign.oth.OnPick()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "install-signin")
	fields := []*ui.TextField{f.user, f.pass, f.port}
	fields[0].SetValue("EXAMPLE\\admin")
	fields[1].SetValue("not-a-real-password")
	fields[2].SetValue("80")
	f.run.OnClick()
	if len(api.posted()) != 0 || len(u.Overlays()) != 1 {
		t.Fatal("port 80 was taken")
	}
	fields[2].SetValue("44390")
	f.run.OnClick()
	q.drain(func() bool { return !j.busy && len(u.Overlays()) == 0 })
	p := api.posted()
	if len(p) != 1 || p[0]["_path"] != "/api/repl/push" || p[0]["port"] != float64(44390) || p[0]["platform"] != "windows" || p[0]["user"] != "EXAMPLE\\admin" {
		t.Fatalf("posts %v", p)
	}
	if fields[1].Value != "" || !strings.HasPrefix(j.note, "Installing the agent.") {
		t.Fatal("password kept or no note")
	}
}

func TestCreateJobDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	rows := []JobRow{{Key: "agent:a7", Agent: "a7", Name: "APP01"}, {Key: "agent:a8", Agent: "a8", Name: "APP02"}}
	f := j.openCreateJob(j.ctx, rows)
	if f.local() || !f.run.Disabled || f.shutdown.Text != "Shut down each source server after the final copy succeeds" {
		t.Fatal("not a Hyper-V host: Another host first, run waits for the receiver")
	}
	f.services.SetValue("Spooler, Spooler ,W3SVC")
	f.services.OnChange(f.services.Value)
	f.source.OnChange("a8")
	if f.services.Value != "" || f.current != 1 {
		t.Fatal("second source keeps its own services")
	}
	f.noStops.Checked = true
	f.noStops.OnChange(true)
	f.address.SetValue("192.0.2.20")
	f.thumb.SetValue("AB:12 CD:34")
	f.code.SetValue("SHORT")
	f.code.OnChange("SHORT")
	if f.run.Disabled {
		t.Fatal("run stays off with every receiver field filled")
	}
	f.run.OnClick()
	if len(api.posted()) != 0 {
		t.Fatal("short pairing code was posted")
	}
	f.code.SetValue("ABCDE-FGHIJ-KLMNO-PQRST")
	f.rpo.SetValue("0")
	f.run.OnClick()
	if len(api.posted()) != 0 {
		t.Fatal("RPO 0 was posted")
	}
	f.rpo.SetValue("45")
	f.run.OnClick()
	q.drain(func() bool { return !j.busy && len(u.Overlays()) == 0 })
	p := api.posted()
	if len(p) != 1 || p[0]["action"] != "createjob" {
		t.Fatalf("posts %v", p)
	}
	tm := p[0]["template"].(map[string]any)
	rc := tm["receiver"].(map[string]any)
	if rc["thumbprint"] != "AB12CD34" || tm["rpoMinutes"] != float64(45) || tm["intervalMinutes"] != float64(15) {
		t.Fatalf("template %v", tm)
	}
	by := tm["servicesByAgent"].(map[string]any)
	if len(by["a7"].([]any)) != 2 || len(by["a8"].([]any)) != 0 || tm["noStopsByAgent"].(map[string]any)["a8"] != true {
		t.Fatalf("services %v / %v", by, tm["noStopsByAgent"])
	}
	if f.code.Value != "" {
		t.Fatal("pairing code kept")
	}
}

func TestCreateJobFindReceivers(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	f := j.openCreateJob(j.ctx, []JobRow{{Key: "agent:a7", Agent: "a7", Name: "APP01"}})
	f.findBtn.OnClick()
	q.drain(func() bool { return len(f.found.Children) == 1 })
	row := f.found.Children[0].(*ui.Box)
	use := row.Children[1].(*ui.Button)
	if use.Text != "Use this receiver" {
		t.Fatal(use.Text)
	}
	use.OnClick()
	if f.address.Value != "192.0.2.20:44380" || f.thumb.Value != "AB12CD34" {
		t.Fatal(f.address.Value, f.thumb.Value)
	}
	if f.found.Children[0].(*ui.Box).Children[1].(*ui.Button).Text != "Chosen" {
		t.Fatal("not marked chosen")
	}
	for _, th := range []struct {
		name  string
		theme ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		u.SetTheme(th.theme)
		u.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "createjob-"+th.name)
	}
}

func readyRow() *struct {
	Decision string `json:"decision"`
	Summary  string `json:"summary"`
	Fix      string `json:"fix"`
} {
	r := JobRow{}
	_ = json.Unmarshal([]byte(`{"readiness":{"decision":"ready"}}`), &r)
	return r.Readiness
}

func rctRound() *struct {
	Mode string `json:"lastMode"`
	Via  string `json:"lastVia"`
} {
	r := JobRow{}
	_ = json.Unmarshal([]byte(`{"lastRound":{"lastMode":"changed","lastVia":"rct"}}`), &r)
	return r.LastRound
}

func TestServersView(t *testing.T) {
	api := &fakeAPI{rows: append(sampleRows(), JobRow{Key: "agent:a9", Kind: "agent", Name: "dc01", State: "unreachable", StateText: "Not answering", Reason: "No answer", Percent: -1})}
	j := NewJobs(api)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	if len(j.groups) != 5 || j.groups[1].Key != "dc01" || len(j.groups[1].Rows) != 2 {
		t.Fatalf("groups %+v", j.groups)
	}
	dc := j.groups[1].Rows
	if ServerRole(dc) != "Source · agent" || ServerJobs(dc) != "1" {
		t.Fatal(ServerRole(dc), ServerJobs(dc))
	}
	if c, tone := ServerConn(dc); c != "Not answering" || tone != "warn" {
		t.Fatal(c)
	}
	if _, need := ServerNeed(dc); need != "Not answering" {
		t.Fatal(need)
	}
	if c, _ := ServerConn(j.group("sql01").Rows); c != "Not set up" || ServerRole(j.group("sql01").Rows) != "Found in Discovery" {
		t.Fatal(c)
	}
	j.view.Pick(1)
	if !j.list.Hidden || j.srv.Hidden {
		t.Fatal("servers list not shown")
	}
	j.srv.OnSelect("fs01")
	if j.list.Selected != "job:a3:FS01" {
		t.Fatal(j.list.Selected)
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
		nativeuitest.Render(t, uu, ui.Size{W: 1366, H: 768}, "live-servers-"+th.name)
	}
}

func dcStatus() *JobStatus {
	return &JobStatus{State: "idle", Rounds: 14, LastDuration: 180, RecoveryPoint: "2026-12-20T11:08:00Z", TotalSent: 871878361088, Disks: []DiskStatus{
		{Source: "C:", Size: 128849018880, Chunks: 1920, Done: 1920, Read: 128849018880, Verified: true},
		{Source: "D: Data", Size: 396210733056, Chunks: 5904, Done: 5800, Read: 389000000000, Error: "The receiver refused the copy."},
	}}
}

// A ticked row the filter hides stays selected and is named, with
// Unselect the hidden ones (syncAs).
func TestBulkHiddenByFilter(t *testing.T) {
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	j.list.Checked = map[string]bool{"job:a1:DC01": true, "job:a3:FS01": true}
	j.search.SetValue("DC01")
	j.search.OnChange("DC01")
	j.list.OnChecked()
	got := hbTexts(j.body)
	if len(j.ticked()) != 2 || !strings.Contains(got, "1 hidden by the filter: FS01.") {
		t.Fatalf("%d ticked, %q", len(j.ticked()), got)
	}
	b := findLinkText(j.body, "Unselect the hidden ones")
	if b == nil {
		t.Fatal("no Unselect the hidden ones")
	}
	b.OnClick()
	if len(j.ticked()) != 1 || j.list.Checked["job:a3:FS01"] {
		t.Fatal(j.list.Checked)
	}
}
