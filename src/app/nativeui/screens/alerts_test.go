package screens

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/shell"
)

// alAPI answers /api/alerts with fictional settings (rule 13) and keeps
// what was saved.
type alAPI struct {
	mu       sync.Mutex
	settings map[string]any
	posts    []string
	bodies   []map[string]any
	failTest bool
	// empty serves no history (the first open, before anything is sent).
	empty bool
}

func newAlAPI() *alAPI {
	return &alAPI{settings: map[string]any{
		"enabled": true, "repeatMinutes": 60, "offlineMinutes": 5,
		"channels": []any{
			map[string]any{"id": "c1", "name": "Service desk", "kind": "smtp", "enabled": true, "host": "smtp.example.com", "port": 587, "security": "starttls", "auth": "password", "user": "alerts@example.com", "from": "alerts@example.com", "to": []any{"ops@example.com"}, "quiet": map[string]any{"enabled": false, "start": "22:00", "end": "07:00", "urgent": true}, "has": map[string]any{"password": true}},
			map[string]any{"id": "c2", "name": "Migration channel", "kind": "teams", "enabled": true, "urlHint": "https://example.webhook.office.com", "quiet": map[string]any{"enabled": true, "start": "22:00", "end": "07:00", "days": []any{1, 2}, "urgent": true}, "has": map[string]any{"url": true}},
		},
		"rules": []any{map[string]any{"id": "r1", "name": "Failures, cutovers and tests", "enabled": true, "events": []any{"jobfailed", "cutoverdone"}, "channels": []any{"c1", "c2"}, "plans": []any{}, "match": ""}},
	}}
}

func (a *alAPI) view() map[string]any {
	v := map[string]any{
		"accents":       []any{map[string]any{"id": "blue", "name": "Blue"}},
		"mailProviders": map[string]any{"m365": true, "gmail": false},
		"settings":      a.settings,
		"events": []any{
			map[string]any{"id": "jobfailed", "title": "A job or copy failed", "desc": "Any failed copy."},
			map[string]any{"id": "cutoverdone", "title": "A cutover finished", "desc": "A server was cut over."},
			map[string]any{"id": "agentoffline", "title": "An agent is offline", "desc": "No word from an agent."},
		},
		"history": []any{
			map[string]any{"time": "2026-12-21T14:05:09Z", "channel": "c1", "name": "Service desk", "subject": "APP01: cutover finished", "count": 1, "result": "sent"},
			map[string]any{"time": "2026-12-21T13:40:00Z", "channel": "c2", "name": "Migration channel", "subject": "FS01: copy failed", "count": 2, "result": "failed", "error": "The webhook answered 404."},
		},
		"queued": 0,
	}
	if a.empty {
		v["history"] = []any{}
	}
	return v
}

func (a *alAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := map[string]any{"ok": true, "alerts": a.view(), "plans": []any{map[string]any{"id": "p1", "name": "Finance wave 1"}}, "computer": "HV01", "redirect": map[string]any{"microsoft": "http://localhost", "google": "http://127.0.0.1"}}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func (a *alAPI) Post(_ context.Context, path string, body, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	a.posts = append(a.posts, path)
	a.bodies = append(a.bodies, m)
	switch path {
	case "/api/alerts/save":
		// The server keeps only what it stores: secrets become "has".
		var kept map[string]any
		_ = json.Unmarshal(b, &kept)
		m = kept
		chs, _ := m["channels"].([]any)
		for _, c := range chs {
			cm := c.(map[string]any)
			has := map[string]any{}
			if s, ok := cm["secrets"].(map[string]any); ok {
				for k := range s {
					has[k] = true
				}
			}
			delete(cm, "secrets")
			delete(cm, "clear")
			cm["has"] = has
		}
		a.settings = m
	case "/api/alerts/test":
		if a.failTest {
			return errors.New("The test was not sent: the server refused the sign-in.")
		}
	}
	if out != nil {
		b, _ := json.Marshal(map[string]any{"ok": true, "alerts": a.view()})
		return json.Unmarshal(b, out)
	}
	return nil
}

func (a *alAPI) last() (string, map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.posts) == 0 {
		return "", nil
	}
	return a.posts[len(a.posts)-1], a.bodies[len(a.bodies)-1]
}

func TestAlertsDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := newAlAPI()
	q := make(uiThread, 256)
	st := &shell.State{Area: shell.AreaDiscovery, Tool: map[shell.Area]string{shell.AreaDiscovery: "server"}, Connected: true, Computer: "HV01", Role: "HV01 · Admin console", RoleTone: "console"}
	frame := shell.New(st, shell.Callbacks{}, ui.VBox(0))
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), frame)
	u.Resize(ui.Size{W: 1366, H: 768})
	checked := false
	fixes := []AlertFix{{Key: "job:a1:FS02", Name: "FS02", Stage: "Replicate", Text: "The snapshot on C: failed; 303 files are waiting for cutover.", Check: func() { checked = true }}}
	a := OpenAlerts(&u.Ctx, api, q.post, AlertsOpts{Fixes: func() []AlertFix { return fixes }})
	defer a.Close()
	q.drain(func() bool { return a.state != nil })
	u.Layout()
	if a.fixTitle.Text != "1 server needs you" || len(a.fixList.Children) != 1 {
		t.Fatal("fixes", a.fixTitle.Text)
	}
	if got := a.chList.Order(); len(got) != 2 || a.pick != "ch:c1" || a.pane.Hidden {
		t.Fatal("channels", got, a.pick)
	}
	if w, _, _ := a.rowStatus("c1"); w != "Ready" {
		t.Fatal("status", w)
	}
	if a.status.Text != "On." {
		t.Fatal("sending", a.status.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "alerts-drawer")
	// The drawer is one scroll, as in the page: the lists show whole and the
	// pane stands under them, also with many fixes.
	for n := 0; n < 2; n++ {
		if h, p := a.clearBtn.Bounds, a.pane.Bounds; p.Y < h.Bottom() || p.H < 300 || p.Y < 768 {
			t.Fatalf("the pane %+v isn't under the lists, which end at %v", p, h.Bottom())
		}
		one := fixes[0]
		for len(fixes) < 8 {
			fixes = append(fixes, one)
		}
		a.renderFixes()
		u.Layout()
	}
	fixes = fixes[:1]
	a.renderFixes()
	u.Layout()

	// The Teams channel's pane, then the rule's; no secret comes back.
	a.pickKey("ch:c2", true)
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "alerts-teams")
	a.pickKey("rule:r1", true)
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "alerts-rule")

	// Add Slack: the one rule gets it, and Save sends the whole draft with
	// only the secrets typed.
	a.addChannel("slack")
	u.Layout()
	if !a.dirty || a.status.Text != "Changes are not saved yet." || len(a.draft.Rules[0].Channels) != 3 {
		t.Fatal("add", a.status.Text)
	}
	a.draft.Channels[2].Secrets["url"] = "https://hooks.slack.com/services/T000/B000/XXXX"
	a.save(nil)
	q.drain(func() bool { return !a.busy })
	p, b := api.last()
	chs := b["channels"].([]any)
	if p != "/api/alerts/save" || len(chs) != 3 {
		t.Fatal(p, b)
	}
	if s := chs[0].(map[string]any)["secrets"]; s != nil && len(s.(map[string]any)) != 0 {
		t.Fatal("a blank secret was sent", s)
	}
	if chs[2].(map[string]any)["secrets"].(map[string]any)["url"] == nil {
		t.Fatal("the typed secret was not sent")
	}
	if a.dirty {
		t.Fatal("still unsaved after the save")
	}

	// A failed test says so in the row and the pane.
	api.failTest = true
	a.pickKey("ch:c1", true)
	a.sendTest("c1")
	q.drain(func() bool { _, ok := a.chMsg["c1"]; return ok })
	if w, full, tone := a.rowStatus("c1"); w != "Test failed" || tone != "error" || full == "" {
		t.Fatal("test", w, full)
	}

	// Check now on a fix reads again.
	a.fixList.Children[0].(*NoteBox).Children[0].(*ui.Box).Children[2].(*ui.Box).Children[0].(*ui.Box).Children[1].(*ui.Button).OnClick()
	if !checked {
		t.Fatal("Check now")
	}

	// The 800x600 window keeps the drawer and its pane usable (rule 19).
	u.Resize(ui.Size{W: 800, H: 600})
	u.Layout()
	if a.pane.Hidden || a.pane.Bounds.H < 120 {
		t.Fatal("pane at 800x600", a.pane.Bounds)
	}
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "alerts-800")
}

func TestAlertsEmailSetup(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := newAlAPI()
	q := make(uiThread, 256)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	a := OpenAlerts(&u.Ctx, api, q.post, AlertsOpts{})
	defer a.Close()
	q.drain(func() bool { return a.state != nil })
	a.startMailSetup()
	m := a.mail
	if m == nil {
		t.Fatal("no setup")
	}
	u.Layout()
	if b := findButton(m.dlg, "Cancel"); b == nil || b.Bounds.W < 20 || findButton(m.dlg, "Close") != nil {
		t.Fatal("the window's Cancel does not stand in its header", b)
	}
	// A Gmail address suggests Gmail with an app password (Google sign-in
	// is not in this build).
	addr := fieldControl(m.fields.Children[0]).(*ui.TextField)
	addr.SetValue("alerts@gmail.com")
	addr.OnChange(addr.Value)
	sel := fieldControl(m.fields.Children[1]).(*ui.Select)
	if sel.Value != "smtp-gmail" {
		t.Fatal("suggest", sel.Value)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "alerts-email-1")
	m.right[0].(*ui.Button).OnClick() // Next
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "alerts-email-2")
	// As in the page: the account and its password share a row, and typing
	// goes into the first field.
	if a, b := m.all[0].Base().Bounds, m.all[1].Base().Bounds; a.Y != b.Y || b.X <= a.Right() || u.Focus() != m.all[0] {
		t.Fatal("fields", a, b, u.Focus())
	}
	// Save and continue refuses a missing password, then saves the channel off.
	save := m.right[0].(*ui.Button)
	save.OnClick()
	if m.status.tone != "error" {
		t.Fatal("no password accepted")
	}
	var pass, to *ui.TextField
	for _, w := range m.all {
		if f, ok := w.(*ui.TextField); ok {
			if f.Password {
				pass = f
			}
			to = f
		}
	}
	pass.SetValue("abcd efgh ijkl mnop")
	to.SetValue("ops@example.com, oncall@example.com")
	save.OnClick()
	q.drain(func() bool { return m.steps.at == 3 })
	_, b := api.last()
	var added map[string]any
	for _, c := range b["channels"].([]any) {
		if c.(map[string]any)["id"] == m.id {
			added = c.(map[string]any)
		}
	}
	if added == nil || added["enabled"] != false || added["host"] != "smtp.gmail.com" || added["secrets"].(map[string]any)["password"] != "abcdefghijklmnop" {
		t.Fatal("saved", added)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "alerts-email-3")
}

func TestToast(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	st := &shell.State{Area: shell.AreaDiscovery, Tool: map[shell.Area]string{shell.AreaDiscovery: "server"}, Connected: true, Computer: "HV01", Role: "HV01 · Admin console", RoleTone: "console"}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), shell.New(st, shell.Callbacks{}, ui.VBox(0)))
	u.Resize(ui.Size{W: 1366, H: 768})
	tt := NewToaster(func() *ui.Ctx { return &u.Ctx })
	tt.Notice("Version 3.6.41 is available. See what's new in the update bar at the top.", false)
	u.Layout()
	r := tt.card.Bounds
	if r.X != 25 || r.W != 206 || 768-r.Bottom() != 42 {
		t.Fatal("place", r)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "toast")
	tt.Notice("The update could not be downloaded: the connection was closed.", true)
	u.Layout()
	if tt.timer != nil || !tt.card.bad {
		t.Fatal("an error notice must stay until dismissed")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "toast-error")
	tt.card.dismiss.OnClick()
	if tt.Showing() != "" || len(u.Overlays()) != 0 {
		t.Fatal("dismiss")
	}
}

// TestAlertsDrawerEmpty is the first open: no channels, rules or history.
// Each table shows the page's empty state rather than a bare header, and
// the list can scroll its last heading and table clear of the details
// pane.
func TestAlertsDrawerEmpty(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := newAlAPI()
	api.empty = true
	api.settings["channels"], api.settings["rules"] = []any{}, []any{}
	q := make(uiThread, 256)
	st := &shell.State{Area: shell.AreaDiscovery, Tool: map[shell.Area]string{shell.AreaDiscovery: "server"}, Connected: true, Computer: "HV01", Role: "HV01 · Admin console", RoleTone: "console"}
	frame := shell.New(st, shell.Callbacks{}, ui.VBox(0))
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), frame)
	u.Resize(ui.Size{W: 1366, H: 768})
	a := OpenAlerts(&u.Ctx, api, q.post, AlertsOpts{Fixes: func() []AlertFix { return nil }})
	defer a.Close()
	q.drain(func() bool { return a.state != nil })
	u.Layout()
	for _, l := range []*ui.List{a.chList, a.ruleList, a.histList} {
		if len(l.Order()) != 0 || l.Bounds.H < ui.ListHeadH+20 {
			t.Fatalf("empty table %q is %v high", l.Empty, l.Bounds.H)
		}
	}
	for l, want := range map[*ui.List]string{a.chList: "No channels yet", a.ruleList: "No rules yet"} {
		if l.EmptyCard == nil || mvFindW(l.EmptyCard, func(w ui.Widget) bool { x, ok := w.(*ui.Label); return ok && x.Text == want }) == nil {
			t.Fatal("no empty card", want)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "alerts-empty")
}

// fieldControl is a setField's control: its last child, under the label.
func fieldControl(w ui.Widget) ui.Widget {
	k := w.(*ui.Box).Children
	return k[len(k)-1]
}
