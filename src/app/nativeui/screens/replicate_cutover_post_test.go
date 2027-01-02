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

type rpPostAPI struct{ rpAPI }

func (a *rpPostAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/repl/jobdns?") {
		return json.Unmarshal([]byte(`{"entry":{"plan":{"network":"keep","storage":"match","checked":{"backup":true}},"settings":{"auto":true}}}`), out)
	}
	return a.rpAPI.Get(ctx, path, out)
}

func (a *rpPostAPI) Post(ctx context.Context, path string, body, out any) error {
	m, _ := body.(map[string]any)
	switch path {
	case "/api/repl/aftercut":
		_ = a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"checks":[
		 {"id":"name","name":"Moved server answers as SQL01","result":"pass","evidence":"SQL01 answered on 192.0.2.11.","covers":"network"},
		 {"id":"svc","name":"Required services","result":"warn","evidence":"SQLSERVERAGENT is stopped.","fix":"readsweep"}]}`), out)
	case "/api/repl/vss":
		_ = a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"computer":"SQL01","target":{"computer":"SQL01"},"source":{"computer":"SQL01"},
		 "plan":{"volumes":[{"letter":"D","source":{"letter":"D"},"target":{"letter":"D","diffArea":{"maxBytes":10737418240}}}]}}`), out)
	case "/api/repl/jobdns":
		_ = a.fakeAPI.Post(ctx, path, body, nil)
		if m["action"] == "save" {
			return json.Unmarshal([]byte(`{"entry":{"plan":{"network":"keep","storage":"match"},"settings":{}}}`), out)
		}
		return json.Unmarshal([]byte(`{"services":{}}`), out)
	}
	return a.rpAPI.Post(ctx, path, body, out)
}

func TestReplicatePostCutoverChecklist(t *testing.T) {
	api := &rpPostAPI{}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	r.list.Selected = "j|a1|j1"
	r.showPane()
	var open *ui.Task
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			if tk.Text == "Post-cutover checklist…" {
				open = tk
			}
		}
	}
	if open == nil {
		t.Fatal("no Post-cutover checklist task on a cut-over job")
	}
	open.OnClick()
	c := r.rpco
	if c == nil || c.post == nil {
		t.Fatal("checklist not open")
	}
	q.drain(func() bool {
		return len(c.post.ticks) > 0 && acCached(c.acKey()) != nil && len(c.post.auto.Children) > 2 && c.audit != nil && !c.post.verify.Disabled
	})
	if !c.netCardHidden() || !c.storageF.Base().Hidden {
		t.Fatal("the plan's network card and storage choice show in the checklist")
	}
	u.Layout()
	text := hbTexts(c.d)
	for _, want := range []string{"Post-cutover checklist - SQL01 to HV01", "After startup", "Checked by the app", "Moved server answers as SQL01", "Pass", "Warn",
		"SQLSERVERAGENT is stopped.", "Target management", "Responded - SQL01", "D: shadow storage", "Bounded", "(checked by the app)", "Save checklist"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
	if !c.post.ticks["network"].Checked || !c.post.ticks["backup"].Checked || c.post.ticks["apps"].Checked {
		t.Fatal("ticks", c.post.ticks["network"].Checked, c.post.ticks["backup"].Checked)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-post-checklist")
	c.post.ticks["apps"].Checked = true
	c.save.OnClick()
	q.drain(func() bool { return lastAction(api.posted(), "save") != nil })
	saved := lastAction(api.posted(), "save")
	plan, _ := saved["plan"].(map[string]any)
	ck, _ := plan["checked"].(map[string]any)
	if ck["apps"] != true || ck["network"] != true || ck["services"] != false {
		t.Fatalf("saved %v", plan)
	}
	q.drain(func() bool { return c.closed })
	if r.note != "Checklist saved." {
		t.Fatal("note", r.note)
	}
}

// netCardHidden reports whether the Network and DNS card is hidden (the
// checklist shows only what happened after startup).
func (c *rpcoCtx) netCardHidden() bool {
	return c.network != nil && hiddenUp(c.network, c.d)
}

// hiddenUp reports whether w or a box holding it is hidden.
func hiddenUp(w ui.Widget, root ui.Widget) bool {
	var found, hid bool
	var walk func(ui.Widget, bool)
	walk = func(x ui.Widget, h bool) {
		if found || x == nil {
			return
		}
		h = h || x.Base().Hidden
		if x == w {
			found, hid = true, h
			return
		}
		for _, k := range x.Base().Children {
			walk(k, h)
		}
	}
	walk(root, false)
	return hid
}
