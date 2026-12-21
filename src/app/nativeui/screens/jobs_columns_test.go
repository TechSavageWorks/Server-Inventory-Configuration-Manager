package screens

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// placeAPI keeps ui-place.json as the server does: GET gives it back,
// POST replaces it whole.
type placeAPI struct {
	fakeAPI
	place map[string]any
	saves int
}

func (p *placeAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/ui-place" {
		p.mu.Lock()
		b, _ := json.Marshal(map[string]any{"ok": true, "place": p.place})
		p.mu.Unlock()
		return json.Unmarshal(b, out)
	}
	return p.fakeAPI.Get(ctx, path, out)
}

func (p *placeAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/ui-place" {
		b, _ := json.Marshal(body)
		p.mu.Lock()
		p.place = map[string]any{}
		_ = json.Unmarshal(b, &p.place)
		p.saves++
		p.mu.Unlock()
		return nil
	}
	return p.fakeAPI.Post(ctx, path, body, out)
}

func TestColumnsAndRememberedView(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &placeAPI{fakeAPI: fakeAPI{rows: sampleRows()}, place: map[string]any{
		"schema": 1, "top": "migration", "tools": map[string]any{"migration": "servers"},
		"cols": map[string]any{"as": map[string]any{"stage": false}},
		"pick": map[string]any{"migView": "servers", "plan": "p1"},
	}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	j.Places = NewPlaces(api)
	j.Places.After = func(_ time.Duration, f func()) { f() }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.Start()
	defer j.Stop()
	q.drain(func() bool { return j.servers && len(j.keys) == 5 })
	if !j.servers {
		t.Fatal("the Servers view was not remembered")
	}
	hidden := map[string]bool{}
	for _, c := range j.list.Columns {
		hidden[c.Key] = c.Hidden
	}
	if !hidden["stage"] || hidden["method"] || !hidden["next"] || !hidden["cutover"] || hidden["now"] {
		t.Fatal(hidden)
	}
	j.setMode(false)
	d := j.openColumns()
	if d == nil {
		t.Fatal("no dialog")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "columns-light")
	j.setCol("next", true)
	j.setCol("stage", true)
	api.mu.Lock()
	cols := api.place["cols"].(map[string]any)["as"].(map[string]any)
	top, pick := api.place["top"], api.place["pick"].(map[string]any)
	api.mu.Unlock()
	if cols["next"] != true || len(cols) != 1 || top != "migration" || pick["plan"] != "p1" || pick["migView"] != "jobs" {
		t.Fatalf("saved %v top %v pick %v", cols, top, pick)
	}
	for _, c := range j.list.Columns {
		if c.Key == "next" && c.Hidden {
			t.Fatal("Next sync not shown")
		}
	}
	d.Close()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "columns-next-shown")
}
