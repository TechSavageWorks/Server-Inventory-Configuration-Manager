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

// ptAPI is one fictional plan with SQL01's three recovery points.
type ptAPI struct {
	mu    sync.Mutex
	posts []map[string]any
}

func (a *ptAPI) Get(_ context.Context, path string, out any) error {
	return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","vms":[
	 {"id":"v1","name":"SQL01","state":"ready","seeded":true,"points":[
	  {"at":"2026-12-21T15:45:00Z","latest":true},
	  {"at":"2026-12-21T15:30:00Z","bytes":1610612736},
	  {"at":"2026-12-21T14:00:00Z","bytes":5368709120}]},
	 {"id":"v2","name":"APP02","state":"copying","points":[]}]}]}`), out)
}

func (a *ptAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	return nil
}

func (a *ptAPI) last() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.posts) == 0 {
		return nil
	}
	return a.posts[len(a.posts)-1]
}

func TestRecoveryPoints(t *testing.T) {
	ui.Motion.Setting = "off"
	was := ui.ConfirmStyle
	ui.ConfirmStyle = "tick"
	defer func() { ui.ConfirmStyle = was }()
	api := &ptAPI{}
	q := make(uiThread, 32)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, formHelp("Jobs")))
	u.Resize(ui.Size{W: 1366, H: 768})
	w := OpenRecoveryPoints(&u.Ctx, api, q.post, "p1", "v1")
	w.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return w.vm != nil })
	if w.dlg.Title != "Recovery points of SQL01" || len(w.list.Children) != 3 || w.chosen != "2026-12-21T15:45:00Z" {
		t.Fatal(w.dlg.Title, len(w.list.Children), w.chosen)
	}
	rows := []*ptRow{}
	for _, c := range w.list.Children {
		rows = append(rows, c.(*ptRow))
	}
	if rows[0].Desc != "Newest copy" || rows[0].Size != "" || rows[1].Desc != "Earlier copy" || rows[1].Size != "1.5 GB kept" {
		t.Fatalf("%+v %+v", *rows[0], *rows[1])
	}
	if w.test.Disabled || w.cut.Disabled {
		t.Fatal("buttons", w.why.Text)
	}
	// Pick the earlier point and test from it.
	rows[1].OnPick()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "recovery-points")
	w.startTest()
	q.drain(func() bool { return w.closed })
	if p := api.last(); p["_path"] != "/api/plans" || p["action"] != "test" || p["point"] != "2026-12-21T15:30:00Z" || p["id"] != "p1" {
		t.Fatal(p)
	}
	// Cut over to an earlier point warns and sends the point.
	w = OpenRecoveryPoints(&u.Ctx, api, q.post, "p1", "v1")
	w.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return w.vm != nil })
	w.chosen = "2026-12-21T14:00:00Z"
	w.render()
	w.startCut()
	var tick *ui.ConfirmTick
	var go_ *ui.Button
	var texts []string
	for _, o := range u.Overlays() {
		ui.Walk(o.Widget, func(x ui.Widget) bool {
			switch v := x.(type) {
			case *ui.ConfirmTick:
				tick = v
			case *ui.Button:
				if v.Text == "Shut down and cut over" {
					go_ = v
				}
			case *ui.Label:
				texts = append(texts, v.Text)
			}
			return true
		})
	}
	all := strings.Join(texts, "\n")
	if tick == nil || go_ == nil || !strings.Contains(all, "will not be on the new VM") {
		t.Fatal(all)
	}
	tick.Checked = true
	if tick.OnChange != nil {
		tick.OnChange(true)
	}
	go_.OnClick()
	q.drain(func() bool { p := api.last(); return p != nil && p["action"] == "cutover" })
	if p := api.last(); p["point"] != "2026-12-21T14:00:00Z" || p["at"] != "now" {
		t.Fatal(p)
	}
	// A VM with no points says so and offers nothing.
	w = OpenRecoveryPoints(&u.Ctx, api, q.post, "p1", "v2")
	q.drain(func() bool { return w.vm != nil })
	if !w.test.Disabled || !w.cut.Disabled || w.why.Text != "No point to start from." || !strings.HasPrefix(w.intro.Text, "No recovery points are kept for APP02") {
		t.Fatal(w.why.Text, w.intro.Text)
	}
}
