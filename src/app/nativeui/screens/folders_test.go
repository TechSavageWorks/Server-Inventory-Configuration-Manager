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
)

// ffAPI answers /api/filejobs with fictional jobs.
type ffAPI struct {
	mu    sync.Mutex
	posts []map[string]any
}

const ffJobsJSON = `{"thisComputer":"FS02","jobs":[
 {"id":"j1","name":"FS01 to FS02 folders","source":"FS01.example.com","sourceUser":"EXAMPLE\\svc-copy","target":"","minutes":15,"bandwidthMbps":200,
  "state":"insync","lastSync":"2026-12-21T15:55:00Z","nextSync":"2026-12-21T16:10:00Z","createdAt":"2026-12-20T14:00:00Z","sourceHeld":true,"totalBytes":182536110080,"totalFiles":412880,
  "failover":{"shutdown":true,"takeAddress":true,"address":"192.0.2.11/24"},
  "items":[{"name":"Finance","share":"Finance","path":"D:\\Shares\\Finance","destPath":"D:\\Shares\\Finance","destName":"Finance","synced":true,"lastSync":"2026-12-21T15:55:00Z","files":120400,"bytes":52536110080,"owned":true},
           {"name":"Projects","share":"Projects","path":"E:\\Projects","destPath":"D:\\Shares\\Projects","destName":"Projects","synced":true,"lastSync":"2026-12-21T15:55:00Z","files":292480,"bytes":130000000000,"failedFiles":2,"owned":true}],
  "check":{"at":"2026-12-21T15:50:00Z","shares":[{"name":"Finance","ok":true},{"name":"Projects","ok":true,"warnings":["2 files were in use and are copied next time."]}],"space":[{"drive":"D:","neededBytes":182536110080,"freeBytes":700000000000,"ok":true}]}},
 {"id":"j2","name":"APP01 reports","source":"APP01.example.com","target":"FS03.example.com","targetUser":"EXAMPLE\\admin","minutes":30,
  "state":"syncing","activity":{"kind":"sync","step":"Copying Reports","percent":42,"item":"Reports"},"createdAt":"2026-12-21T13:00:00Z",
  "items":[{"name":"Reports","share":"Reports","path":"C:\\Reports","destPath":"E:\\Reports","destName":"Reports","status":"copying","percent":42}]},
 {"id":"j3","name":"HR archive","source":"HR01.example.com","minutes":60,"state":"needspassword","sourceUser":"EXAMPLE\\hr-copy","createdAt":"2026-12-19T10:00:00Z",
  "lastError":"The password for EXAMPLE\\hr-copy is not held: type it again to keep copying.",
  "items":[{"name":"Archive","share":"Archive$","path":"F:\\Archive","destPath":"D:\\Shares\\Archive","destName":"Archive$"}]}]}`

func (a *ffAPI) Get(_ context.Context, path string, out any) error {
	if path == "/api/state" {
		return json.Unmarshal([]byte(`{"computerName":"FS02","signedInAccount":"EXAMPLE\\admin"}`), out)
	}
	return json.Unmarshal([]byte(ffJobsJSON), out)
}

func (a *ffAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	ans := `{"ok":true}`
	switch m["action"] {
	case "discover":
		ans = `{"shares":[{"name":"Finance","path":"D:\\Shares\\Finance","description":"Finance team"},{"name":"Finance2","path":"D:\\Shares\\Finance"},
		 {"name":"Projects","path":"E:\\Projects"},{"name":"ADMIN$","path":"C:\\Windows","system":true}]}`
	case "save":
		ans = `{"id":"j9"}`
	case "failoverPreview":
		ans = `{"preview":{"steps":[{"id":"last","title":"Make a last copy from FS01"},{"id":"share","title":"Share the folders on FS02"},{"id":"ip","title":"Give 192.0.2.11 / 255.255.255.0 to FS02"}],
		 "hash":"h1","confirm":"FS01"}}`
	}
	if out != nil {
		return json.Unmarshal([]byte(ans), out)
	}
	return nil
}

func (a *ffAPI) last() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.posts) == 0 {
		return nil
	}
	return a.posts[len(a.posts)-1]
}

func newFoldersTest(t *testing.T) (*ReplicateFolders, *ui.UI, uiThread, *ffAPI) {
	api := &ffAPI{}
	f := NewReplicateFolders(api)
	q := make(uiThread, 64)
	f.Post = q.post
	f.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 768})
	go f.load()
	q.drain(func() bool { return f.loaded })
	u.Layout()
	return f, u, q, api
}

func TestReplicateFoldersList(t *testing.T) {
	f, u, _, _ := newFoldersTest(t)
	if len(f.keys) != 3 || f.tiles.Counts["warning"] != 1 || f.tiles.Counts["busy"] != 1 || f.tiles.Counts["good"] != 1 {
		t.Fatalf("keys %v counts %v", f.keys, f.tiles.Counts)
	}
	// The job that needs attention is picked first, as ffRender does.
	if f.pick != "j3" {
		t.Fatalf("pick %q", f.pick)
	}
	if act, label := ffFixAct(f.state.Jobs[2]); act != "passwords" || label == "" {
		t.Fatalf("fix %q %q", act, label)
	}
	f.list.OnSelect("j1")
	u.Layout()
	var names []string
	for _, g := range f.tasks.Groups {
		for _, t := range g.Tasks {
			names = append(names, t.Text)
		}
	}
	got := strings.Join(names, ",")
	for _, want := range []string{"Copy now", "Check", "Pause", "Fail over…", "Change…", "Type passwords…"} {
		if !strings.Contains(got, want) {
			t.Fatalf("tasks %q lack %q", got, want)
		}
	}
	if d := f.tasks.Danger; len(d) != 2 || d[0].Text != "Forget passwords" || d[1].Text != "Delete…" {
		t.Fatalf("danger %+v", f.tasks.Danger)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-list")
	if got := menuFor(t, u, f.list, f.list.Selected, ""); !strings.HasPrefix(got, "Copy now|Check|Pause|Fail over…|") {
		t.Fatalf("menu %s", got)
	}
	renderDocks(t, u, f.pane, f.list, ui.Size{W: 1366, H: 768}, "folders-list")
	f.tiles.OnPick("busy")
	u.Layout()
	if len(f.keys) != 1 || f.keys[0] != "j2" {
		t.Fatalf("busy filter %v", f.keys)
	}
	u.Resize(ui.Size{W: 1024, H: 768})
	f.tiles.OnPick("all")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "folders-list-1024")
}

func TestReplicateFoldersWizard(t *testing.T) {
	f, u, q, api := newFoldersTest(t)
	f.OpenWizard(nil, nil)
	wz := f.wz
	q.flush()
	u.Layout()
	if wz.why() != "Type the old server's name." || !wz.next.Disabled {
		t.Fatalf("start %q", wz.why())
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-wizard-servers")
	wz.source = "FS01.example.com"
	wz.nav()
	wz.onNext()
	q.drain(func() bool { return len(wz.list) > 0 })
	u.Layout()
	// Two shares of one folder become one row with the other as Also shared.
	if len(wz.list) != 3 || len(wz.list[0].item.AlsoShares) != 1 || wz.list[0].item.AlsoShares[0].Name != "Finance2" {
		t.Fatalf("list %+v", wz.list)
	}
	if wz.why() != "Tick at least one share or add a folder." {
		t.Fatalf("folders %q", wz.why())
	}
	wz.picked[wz.list[0].key] = true
	wz.render()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-wizard-folders")
	wz.onNext()
	if !strings.Contains(wz.why(), "full folder path") {
		t.Fatalf("where %q", wz.why())
	}
	wz.root = `D:\Shares`
	wz.render()
	wz.onNext()
	wz.fo.takeAddress = true
	wz.fo.address = "192.0.2.11 / 255.255.255.0"
	if wz.why() != "" {
		t.Fatalf("when %q", wz.why())
	}
	wz.onNext()
	if wz.step != 4 || wz.name != "FS01 to FS02 folders" || wz.next.Text != "Save and start copying" {
		t.Fatalf("review %d %q %q", wz.step, wz.name, wz.next.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-wizard-review")
	wz.onNext()
	q.drain(func() bool { m := api.last(); return m != nil && m["action"] == "sync" })
	var save map[string]any
	for _, p := range api.posts {
		if p["action"] == "save" {
			save = p
		}
	}
	job := save["job"].(map[string]any)
	fo := job["failover"].(map[string]any)
	items := job["items"].([]any)
	it := items[0].(map[string]any)
	if fo["address"] != "192.0.2.11/24" || job["target"] != "" || it["destPath"] != `D:\Shares\Finance` || it["destName"] != "Finance" || job["minutes"] != 15.0 {
		t.Fatalf("save %v", save)
	}
	if f.pick != "j9" {
		t.Fatalf("saved job not picked: %q", f.pick)
	}
}

// Change… keeps every field of an item the window does not show.
func TestReplicateFoldersChangeKeepsFields(t *testing.T) {
	f, _, q, api := newFoldersTest(t)
	j, _ := f.job("j1")
	f.OpenWizard(&j, nil)
	wz := f.wz
	q.flush()
	wz.step = 4
	wz.onNext()
	q.drain(func() bool { m := api.last(); return m != nil && m["action"] == "save" })
	job := api.last()["job"].(map[string]any)
	it := job["items"].([]any)[0].(map[string]any)
	if it["owned"] != true || it["path"] != `D:\Shares\Finance` || job["id"] != "j1" {
		t.Fatalf("item %v", it)
	}
}

func TestReplicateFoldersFailover(t *testing.T) {
	f, u, q, api := newFoldersTest(t)
	j, _ := f.job("j1")
	f.openFailover(j)
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-failover")
	_ = q
	_ = api
}

// Jobs' Open on a task row opens its tool, as asListClick does.
func TestJobsOpenTaskRow(t *testing.T) {
	cases := map[string]string{"shares": "shares", "files|abc": "files", "dc:x": "dcmove", "sql": "sqlmove", "diskcopy": "diskcopy", "convert": "convert", "restore": "restore", "servermove": "restore"}
	for which, want := range cases {
		if got := TaskTool(which); got != want {
			t.Fatalf("%s: %q, want %q", which, got, want)
		}
	}
	j := &Jobs{}
	var opened string
	j.OpenTask = func(w string) { opened = w }
	task := j.openTask(JobRow{Kind: "task", Key: "task:files|abc", Name: "FS01 to FS02 folders"})
	if task == nil || task.Text != "Open" {
		t.Fatalf("task %+v", task)
	}
	task.OnClick()
	if opened != "files|abc" {
		t.Fatalf("opened %q", opened)
	}
	if rt := j.openTask(JobRow{Kind: "task", Key: "task:servermove", Name: "Move roles"}); rt == nil {
		t.Fatal("a server move row opens Restore and move roles")
	} else if rt.OnClick(); opened != "servermove" {
		t.Fatalf("opened %q", opened)
	}
	if j.openTask(JobRow{Kind: "plan", Key: "plan:1"}) != nil {
		t.Fatalf("plan rows have no task Open")
	}
	f, _, _, _ := newFoldersTest(t)
	f.Pick("j2")
	if f.pick != "j2" || f.list.Selected != "j2" {
		t.Fatalf("pick %q %q", f.pick, f.list.Selected)
	}
}

// A failover that stopped while users still have the old server goes on
// through Undo, or by saying that server is down.
func TestReplicateFoldersUndoFirst(t *testing.T) {
	f, _, _, _ := newFoldersTest(t)
	j := FfJob{ID: "x", State: "failoverfailed", LastSync: "2026-12-21T15:00:00Z", Undo: true}
	words := func() (out string) {
		for _, a := range f.actions(j) {
			out += a[0] + ":" + a[1] + "|"
		}
		return out
	}
	if s := words(); !strings.Contains(s, "failover:Fail over again…|undo:Undo failover…|") {
		t.Fatal(s)
	}
	j.UndoFirst = true
	if s := words(); strings.Contains(s, "Fail over again") || !strings.Contains(s, "undo:Undo failover…|failover:The old server is down…|") {
		t.Fatal(s)
	}
}

// A path being typed in the wizard stays while the list is read again.
func TestReplicateFoldersReadKeepsTypedPath(t *testing.T) {
	f, u, q, _ := newFoldersTest(t)
	j, _ := f.job("j1")
	f.OpenWizard(&j, nil)
	wz := f.wz
	q.flush()
	wz.step = 1
	wz.render()
	u.Layout()
	var typed *ui.TextField
	var walk func(ui.Widget)
	walk = func(w ui.Widget) {
		if tf, ok := w.(*ui.TextField); ok && tf.Placeholder == `D:\Data\Projects` {
			typed = tf
		}
		for _, c := range w.Base().Children {
			walk(c)
		}
	}
	walk(wz.body)
	if typed == nil {
		t.Fatal("no field for a path")
	}
	q.drain(func() bool { return wz.discovered != "" && !wz.discovering })
	typed = nil
	walk(wz.body)
	typed.SetValue(`E:\Drawings`)
	typed.OnChange(typed.Value)
	f.loaded = false
	go f.load()
	q.drain(func() bool { return f.loaded })
	was := typed
	typed = nil
	walk(wz.body)
	if typed != was || typed.Value != `E:\Drawings` {
		t.Fatal("the read emptied the path being typed")
	}
	wz.render()
	walk(wz.body)
	if typed == was || typed.Value != `E:\Drawings` {
		t.Fatal("drawing the step again emptied the path being typed")
	}
	typed.OnEnter()
	walk(wz.body)
	if typed.Value != "" || wz.list[len(wz.list)-1].item.Path != `E:\Drawings` {
		t.Fatal("the folder was not added, or its path stayed in the box")
	}
}

// A folder typed and added by hand gets its row in every window of a run:
// with no share ticked, with one ticked, and after Change… was closed. The
// list is read again before, between and after, as it is every 3 seconds.
func TestReplicateFoldersAddsTypedFolder(t *testing.T) {
	f, u, q, _ := newFoldersTest(t)
	read := func() {
		f.loaded = false
		go f.load()
		q.drain(func() bool { return f.loaded })
		u.Layout()
	}
	click := func(w ui.Widget) {
		b := w.Base().Bounds
		at := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		for _, k := range []ui.EventKind{ui.MouseDown, ui.MouseUp} {
			u.Dispatch(&ui.Event{Kind: k, Button: ui.ButtonLeft, Clicks: 1, Pos: at})
		}
		q.flush()
		u.Layout()
	}
	try := func(name string, tick, change, reads bool) {
		t.Helper()
		if change {
			j, _ := f.job("j1")
			f.OpenWizard(&j, nil)
			q.flush()
			read()
			f.wz.dlg.Close()
			q.flush()
		}
		f.OpenWizard(nil, nil)
		wz := f.wz
		q.flush()
		wz.source = "FS01.example.com"
		wz.nav()
		click(wz.next)
		q.drain(func() bool { return wz.discovered != "" && !wz.discovering })
		u.Layout()
		var field *ui.TextField
		var add *ui.Button
		var box *ui.Checkbox
		find := func() {
			field, add, box = nil, nil, nil
			var walk func(ui.Widget)
			walk = func(w ui.Widget) {
				switch x := w.(type) {
				case *ui.TextField:
					if x.Placeholder == `D:\Data\Projects` {
						field = x
					}
				case *ui.Button:
					if x.Text == "Add folder" {
						add = x
					}
				case *ui.Checkbox:
					if box == nil {
						box = x
					}
				}
				for _, c := range w.Base().Children {
					walk(c)
				}
			}
			walk(wz.body)
		}
		find()
		if tick {
			click(box)
			if len(wz.picked) != 1 {
				t.Fatalf("%s: the share was not ticked", name)
			}
		}
		if reads {
			read()
			find()
		}
		rows := len(wz.list)
		click(field)
		for i, r := range `E:\Drawings` {
			u.Dispatch(&ui.Event{Kind: ui.Char, Rune: r})
			if reads && i == 4 {
				read()
			}
		}
		if reads {
			read()
		}
		find()
		if field.Value != `E:\Drawings` {
			t.Fatalf("%s: typed text is %q", name, field.Value)
		}
		click(add)
		if reads {
			read()
		}
		find()
		if len(wz.list) != rows+1 || !wz.picked[ffKey(`E:\Drawings`)] || field.Value != "" {
			t.Fatalf("%s: %d rows, was %d, field %q, foot %q", name, len(wz.list), rows, field.Value, wz.why())
		}
		if !strings.Contains(nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}), "Drawings") {
			t.Fatalf("%s: the row is not on the screen", name)
		}
		wz.dlg.Close()
		q.flush()
	}
	for _, reads := range []bool{false, true} {
		try("first window, nothing ticked", false, false, reads)
		try("second window, nothing ticked", false, false, reads)
		try("a share ticked first", true, false, reads)
		try("after Change…", false, true, reads)
	}
}
