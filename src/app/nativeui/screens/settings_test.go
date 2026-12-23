package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/shell"
)

// setAPI answers the routes Help > Settings, About and the update windows
// read, with fictional values (rule 13).
type setAPI struct {
	mu     sync.Mutex
	posts  []string
	bodies []map[string]any
	update map[string]any
	ui     map[string]any
}

func newSetAPI() *setAPI {
	return &setAPI{
		ui: map[string]any{"schema": 1, "confirmStyle": "tick", "timeFormat": "12", "theme": ""},
		update: map[string]any{"status": "available", "title": "Update available", "message": "Version 3.6.41 is available.", "installedVersion": "3.6.40", "latestVersion": "3.6.41",
			"available": true, "canCheck": true, "canDownload": true, "releaseUrl": "https://example.com/releases/3.6.41", "channel": "stable", "autoCheck": true,
			"notes":   []string{"Native Settings, About and update windows", "Keyboard shortcuts and Export support bundle in the native window", "Fixed a typo in the Recovery Points help"},
			"details": []string{"Faster first read of Discovered systems"}, "lastCheckUnixMs": 1766329200000, "nextCheckUnixMs": 1766329500000},
	}
}

func (a *setAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var v any
	switch path {
	case "/api/state":
		pg := map[string]any{"schema": 1, "reservePercent": 10, "reserveGB": 50, "stopPercent": 5, "stopGB": 20, "growthPercent": 10, "growthMinGB": 4, "maxCopies": 4, "maxPerDatastore": 2, "maxPerSourceHost": 2, "maxPerTarget": 2, "maxRunningPerSourceHost": 1, "maxRunningPerDatastore": 1, "bandwidth": map[string]any{"businessMbps": 0, "limitMbps": 0}}
		v = map[string]any{"running": false, "defaultOutputRoot": `D:\Output`, "ui": a.ui,
			"production":     map[string]any{"settings": pg, "defaults": pg, "holds": []any{map[string]any{"owner": "APP01", "reason": "DS01 would keep 8% free; it keeps 10%.", "kind": "space"}}, "active": []any{}},
			"recoveryPoints": map[string]any{"keep": 8, "maxHours": 48, "minFreePercent": 15, "minFreeGB": 20, "maxPercent": 100, "checkpointHours": 72, "checkpointWarnHours": 24},
			"update":         a.update, "vmware": map[string]any{"planCopy": true}}
	case "/api/output-root/tidy":
		v = map[string]any{"outputRoot": `D:\Output`, "folders": []any{map[string]any{"folder": `C:\Users\admin\Desktop`, "items": []any{map[string]any{"name": "HV01-Inventory", "what": "Server inventory", "bytes": 1048576}, map[string]any{"name": "Support", "what": "Support bundles", "bytes": 52428800}}}}}
	case "/api/vmware/remember":
		v = map[string]any{"remember": map[string]any{"enabled": true, "entries": []any{map[string]any{"server": "vc01.example.com", "user": "svc-migrate@example.com", "saved": "2026-12-20T15:04:00Z"}, map[string]any{"kind": "guest", "server": "guest-administrator", "user": "EXAMPLE\\fixup"}}}}
	case "/api/vddk":
		v = map[string]any{"vddk": map[string]any{"folder": "", "ready": false, "message": "VDDK is off: each copy round of a running VMware VM streams the whole disk."}}
	case "/api/automation":
		v = map[string]any{"automation": map[string]any{"listen": true, "port": 47443, "listening": "127.0.0.1:47443", "localUrl": "https://localhost:47443/", "thumbprint": "AB12CD34EF56", "keys": []any{map[string]any{"id": "k1", "name": "Monitoring", "access": "read", "prefix": "simm_ab12"}}}}
	case "/api/support/bundle":
		v = map[string]any{"running": false, "path": `D:\Output\Support\support-HV01-20261221.zip`, "files": 42}
	default:
		v = map[string]any{"ok": true}
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func (a *setAPI) Post(_ context.Context, path string, body, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	a.posts = append(a.posts, path)
	a.bodies = append(a.bodies, m)
	var v any = map[string]any{"ok": true}
	if path == "/api/ui-settings" {
		for k, val := range m {
			a.ui[k] = val
		}
		v = map[string]any{"ok": true, "ui": a.ui}
	}
	if out != nil {
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, out)
	}
	return nil
}

func (a *setAPI) last() (string, map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.posts) == 0 {
		return "", nil
	}
	return a.posts[len(a.posts)-1], a.bodies[len(a.bodies)-1]
}

func TestSettingsWindow(t *testing.T) {
	was, wasStyle := ui.Motion, ui.ConfirmStyle
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion, ui.ConfirmStyle = was, wasStyle }()
	api := newSetAPI()
	q := make(uiThread, 256)
	upd := NewUpdater(api)
	upd.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	upd.Ctx = func() *ui.Ctx { return &u.Ctx }
	var applied SetUI
	s := OpenSettings(&u.Ctx, api, q.post, "", SettingsOpts{Updates: upd, Applied: func(v SetUI) { applied = v }})
	q.drain(func() bool { return s.state != nil && s.tidy != nil && s.vc.view != nil && upd.st != nil })
	u.Layout()
	if s.Tab() != "general" || s.outRoot.Value != `D:\Output` || !strings.Contains(s.tidyText.Text, "2 earlier items") || s.tidyBtn.Disabled {
		t.Fatalf("open: %q %q %q", s.Tab(), s.outRoot.Value, s.tidyText.Text)
	}
	if got := s.genHint["motion"].Text; !strings.HasPrefix(got, setHints["motion"][""]) {
		t.Fatal("motion hint", got)
	}
	// Find server roles shows its whole choice, not "Automatically, inside
	// running Wind…".
	u.Layout()
	if sel := s.gen["roleDetect"]; sel.Bounds.W < ui.MeasureOf(&u.Ctx, sel, ui.Size{W: 1e9, H: 28}).W {
		t.Fatalf("Find server roles select %v too narrow", sel.Bounds)
	}
	for k, sel := range s.gen {
		if sel.Bounds.X != s.gen["roleDetect"].Bounds.X || sel.Bounds.W != s.gen["roleDetect"].Bounds.W {
			t.Fatalf("%s select %v not lined up with Find server roles %v", k, sel.Bounds, s.gen["roleDetect"].Bounds)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "settings-general")

	// Changing a choice posts it, says so and the native window follows.
	s.gen["confirmStyle"].OnChange("prompt")
	q.drain(func() bool { return ui.ConfirmStyle == "prompt" })
	if p, b := api.last(); p != "/api/ui-settings" || b["confirmStyle"] != "prompt" || applied.ConfirmStyle != "prompt" || s.genStatus.Text != "Saved. Confirmations now: Ask in a dialog." {
		t.Fatal(p, b, applied, s.genStatus.Text)
	}
	s.gen["motion"].OnChange("off")
	q.drain(func() bool { return ui.Motion.Setting == "off" && s.genStatus.Text == "Saved. Animations: Off." })
	if s.genStatus.Text != "Saved. Animations: Off." {
		t.Fatal(s.genStatus.Text)
	}
	s.gen["roleDetect"].OnChange("off")
	q.drain(func() bool { _, b := api.last(); return b["noRoleDetect"] == true })
	defer func() { strictSecurity = false }()
	if s.gen["strictSecurity"].Value != "off" || strictSecurity {
		t.Fatal("Stricter security is not off by default")
	}
	s.gen["strictSecurity"].OnChange("on")
	q.drain(func() bool { return strings.HasPrefix(s.genStatus.Text, "Saved. Stricter security") })
	if _, b := api.last(); b["strictSecurity"] != true || s.genStatus.Text != "Saved. Stricter security: On." || !strictSecurity {
		t.Fatal(b, s.genStatus.Text, strictSecurity)
	}

	for _, tab := range []string{"storage", "production", "recovery", "security", "vddk", "automation", "updates"} {
		s.Show(tab)
		q.flush()
		u.Layout()
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "settings-"+tab)
	}

	// A typed value that is not a whole number is refused before posting.
	s.Show("production")
	s.pg.in["reserveGB"].SetValue("ten")
	s.pg.doSave()
	if s.pg.status.Text != "Type each value as a whole number." || !s.pg.status.bad {
		t.Fatal(s.pg.status.Text)
	}
	s.pg.in["reserveGB"].SetValue("60")
	s.pg.doSave()
	q.drain(func() bool { return strings.HasPrefix(s.pg.status.Text, "Saved.") })
	if p, b := api.last(); p != "/api/production" || b["reserveGB"] != float64(60) {
		t.Fatal(p, b)
	}
	// Storage: a new folder is saved when the window closes.
	s.outRoot.SetValue(`E:\Reports`)
	s.Close()
	q.drain(func() bool { p, _ := api.last(); return p == "/api/output-root" })
	if p, b := api.last(); p != "/api/output-root" || b["outputRoot"] != `E:\Reports` {
		t.Fatal(p, b)
	}

	// 800x600: the window fits and the pane scrolls.
	u.Resize(ui.Size{W: 800, H: 600})
	s2 := OpenSettings(&u.Ctx, api, q.post, "production", SettingsOpts{Updates: upd})
	q.drain(func() bool { return s2.state != nil })
	u.Layout()
	if r := s2.win.Bounds; r.Y < 0 || r.Bottom() > 600 || r.W > 800 {
		t.Fatal("800x600", r)
	}
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "settings-800")
	s2.Close()
}

func TestUpdaterWindows(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := newSetAPI()
	q := make(uiThread, 256)
	upd := NewUpdater(api)
	upd.Post = q.post
	st := &shell.State{Area: shell.AreaDiscovery, Tool: map[shell.Area]string{shell.AreaDiscovery: "server"}, Connected: true, Computer: "HV01", Role: "HV01 · Admin console", RoleTone: "console"}
	frame := shell.New(st, shell.Callbacks{}, ui.VBox(0))
	frame.SetBanner(upd.Banner)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), frame)
	u.Resize(ui.Size{W: 1366, H: 768})
	upd.Ctx = func() *ui.Ctx { return &u.Ctx }
	go upd.Poll()
	q.drain(func() bool { return upd.st != nil })
	u.Layout()
	if upd.Banner.Hidden || upd.Banner.title.Text != "Version 3.6.41 is available" || upd.Banner.download.Hidden || upd.Banner.later.Hidden {
		t.Fatal("bar", upd.Banner.Hidden, upd.Banner.title.Text)
	}
	// A refused update action says so as the page does (showUpdateActionError).
	upd.uiErr = "Another update is already running."
	upd.Banner.render()
	if upd.Banner.title.Text != "Update action unavailable" || upd.Banner.status.Text != upd.uiErr {
		t.Fatal("action error bar", upd.Banner.title.Text, upd.Banner.status.Text)
	}
	upd.uiErr = ""
	upd.Banner.render()
	if r, ok := frame.SpotRect("settings"); !ok || r.Y < upd.Banner.Bounds.Bottom() {
		t.Fatal("the top bar moves under the bar", r)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "update-bar")

	// Details: the notes, then Download update posts the download.
	upd.OpenDialog()
	u.Layout()
	if upd.dlg == nil || upd.dlg.dlg.Title != "Version 3.6.41 is available" || upd.dlg.goBtn().Text != "Download update" {
		t.Fatal("dialog")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "update-window")
	upd.dlg.goBtn().OnClick()
	q.drain(func() bool { p, _ := api.last(); return p == "/api/update/download" })
	// Downloaded and verified: the window moves on to the install question.
	api.mu.Lock()
	api.update["canInstall"], api.update["downloaded"], api.update["available"] = true, true, true
	api.mu.Unlock()
	go upd.Poll()
	q.drain(func() bool { return upd.st.CanInstall && upd.dlg != nil && upd.dlg.mode == "install" })
	u.Layout()
	if upd.dlg.goBtn().Text != "Install and restart" || upd.dlg.stop.Hidden || upd.Banner.in.Hidden {
		t.Fatal("install", upd.dlg.goBtn().Text, upd.dlg.stop.Hidden)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "update-install")
	upd.dlg.stop.Checked = true
	upd.dlg.goBtn().OnClick()
	q.drain(func() bool { p, _ := api.last(); return p == "/api/update/install" })
	if _, b := api.last(); b["stopCopies"] != true {
		t.Fatal(b)
	}
	upd.dlg.dlg.Close()

	// About and updates; Check for updates starts a check.
	upd.closing = false
	upd.OpenAbout("3.6.40", "3.6.40", true)
	q.drain(func() bool { p, _ := api.last(); return p == "/api/update/check" })
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "about")
	upd.about.dlg.Close()

	// Remind me tomorrow hides the bar for this version.
	upd.RemindTomorrow()
	q.drain(func() bool { p, _ := api.last(); return p == "/api/update/prefs" })
	if _, b := api.last(); b["remind"] != "install:3.6.41" {
		t.Fatal(b)
	}

	OpenShortcuts(&u.Ctx)
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "shortcuts")
	for _, o := range u.Overlays() {
		u.CloseOverlay(o)
	}
	sb := OpenSupportBundle(&u.Ctx, api, q.post)
	q.drain(func() bool { return !sb.folder.Disabled })
	u.Layout()
	if sb.start.Text != "Write another" || !strings.Contains(sb.status.Text, "42 files") {
		t.Fatal(sb.start.Text, sb.status.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "support-bundle")
}
