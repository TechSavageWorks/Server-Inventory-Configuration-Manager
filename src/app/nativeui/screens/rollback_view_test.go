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

type rbAPI struct {
	mu    sync.Mutex
	posts map[string]map[string]any
}

const rbStateJSON = `{"ui":{"confirmStyle":"tick"},"vmware":{"server":"vc01.example.com","account":"administrator@vsphere.local","canPrepare":true,
 "rollback":{"records":[
  {"id":"rb1","name":"APP01","state":"ready","method":"move","plan":"Wave 1","cutoverAt":"2026-12-20T15:00:00Z","source":{"kind":"vmware","server":"vc01.example.com","name":"APP01","adapterRecord":"a1"},"new":{"id":"6b0c","kind":"move","name":"APP01","host":"HV02.example.com"},
   "window":"The old VM is kept unchanged until 2026-12-23 6:00 PM.","dataWarning":"Changes made on the new VM since the cutover stay on it."},
  {"id":"rb2","name":"DC01","state":"failed","dc":true,"method":"hvremote","cutoverAt":"2026-12-19T15:00:00Z","source":{"kind":"vmware","server":"vc01.example.com","name":"DC01"},"new":{"kind":"hvremote","name":"DC01","host":"HV03.example.com"},
   "message":"The original did not start: vCenter answered with an error.","steps":[{"title":"Shut down the new VM","state":"done"},{"title":"Start DC01","state":"failed","message":"vCenter answered with an error"}],"manual":["Start DC01 in vCenter."],"logPath":"C:\\Logs\\rb2.log","dcWarning":"Starting an old copy of a domain controller can cause USN rollback."},
  {"id":"rb3","name":"FILE02","state":"done","method":"platform","cutoverAt":"2026-12-18T15:00:00Z","finished":"2026-12-18T16:00:00Z","source":{"kind":"vmware","name":"FILE02"},"new":{"kind":"platform","name":"FILE02","platform":"scale","platformHost":"hc01.example.com"}}]}}}`

func (a *rbAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/state":
		return json.Unmarshal([]byte(rbStateJSON), out)
	case "/api/repl/state":
		return json.Unmarshal([]byte(`{"agents":[{"id":"ag1","name":"WEB01","live":{"jobs":[{"spec":{"id":"j1","name":"WEB01 to WEB01-NEW"},"status":{"state":"cut-over","cutoverDone":"2026-12-21T10:00:00Z"}}]}}]}`), out)
	case "/api/rollback/guides":
		return json.Unmarshal([]byte(`{"guides":[{"id":"move","title":"Move VMs or a migration plan","automatic":"yes","covers":"VMware VMs moved to Hyper-V.","steps":["Press Roll back on its line above."],"warnings":["Anything written on the new machine since the cutover is not on the old one."]},{"id":"shares","title":"Move file shares","automatic":"no","covers":"File shares.","steps":["Share the folders on the old server again.","Point users back."]}]}`), out)
	}
	return json.Unmarshal([]byte(`{}`), out)
}

func (a *rbAPI) Post(ctx context.Context, path string, body, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	raw, _ := json.Marshal(body)
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	if a.posts == nil {
		a.posts = map[string]map[string]any{}
	}
	a.posts[path] = m
	return nil
}

func (a *rbAPI) last(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.posts[path]
}

func TestRollbackView(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &rbAPI{}
	v := NewRollback(api)
	q := make(uiThread, 64)
	v.Post = q.post
	var live [2]string
	v.OpenLive = func(a, j string) { live = [2]string{a, j} }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), v)
	u.Resize(ui.Size{W: 1366, H: 900})
	go v.loadGuides()
	go v.load()
	q.drain(func() bool { return v.after != nil && v.guides != nil })
	u.Layout()
	// Newest first; the failed one is picked because it needs attention.
	if strings.Join(v.keys, ",") != "rb1,rb2,rb3" || v.paneID != "rb2" {
		t.Fatal(v.keys, v.paneID)
	}
	txt := hbTexts(v)
	for _, want := range []string{"Cutovers you can roll back", "Moves into a running computer", "WEB01 to WEB01-NEW on WEB01", "Every way of moving", "Built in: one click", "Press Roll back on its line above.",
		"This is a domain controller.", "The original did not start", "Start DC01: vCenter answered with an error", "Do this by hand:", "Start DC01 in vCenter.", "Open the log", "DC01 on HV03.example.com", "Moved to a remote Hyper-V host"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("roll back lacks %q:\n%s", want, txt)
		}
	}
	if h, tone := v.rbHint(v.byID["rb3"]); !strings.HasPrefix(h, "Rolled back ") || tone != ui.ToneGood {
		t.Fatal(h)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "rollback")
	if got := menuFor(t, u, v.list, v.keys[0], ""); !strings.HasPrefix(got, "Roll back…|-|Show details") {
		t.Fatalf("menu %s", got)
	}
	renderDocks(t, u, v.pane, v.list, ui.Size{W: 1366, H: 900}, "rollback")
	// Sort by state puts problems first.
	v.sortBy = "state"
	v.render()
	if strings.Join(v.keys, ",") != "rb2,rb1,rb3" {
		t.Fatal(v.keys)
	}
	if got := RBSorted(v.records(), "name"); got[0].Name != "APP01" || got[2].Name != "FILE02" {
		t.Fatal(got)
	}
	// The live move's Roll back opens lmOpen.
	for _, w := range v.liveBox.Children {
		if row, ok := w.(*ui.Box); ok {
			for _, c := range row.Children {
				if b, ok := c.(*ui.Button); ok {
					b.OnClick()
				}
			}
		}
	}
	if live != [2]string{"ag1", "j1"} {
		t.Fatal(live)
	}
	// Roll back… opens the window; it posts the confirmed run.
	news := newsFor
	newsFor = 300 * time.Millisecond
	defer func() { newsFor = news }()
	w := v.open("rb1")
	if w == nil {
		t.Fatal("no window")
	}
	w.tick.Checked = true
	w.sync()
	if w.go_.Disabled {
		t.Fatal("Roll back stays off")
	}
	w.run()
	q.drain(func() bool { return api.last("/api/rollback/run") != nil })
	if r := api.last("/api/rollback/run"); r["id"] != "rb1" || r["confirm"] != "APP01" {
		t.Fatal(r)
	}
	q.flush()
	if !strings.HasPrefix(v.note, "Rolling APP01 back.") {
		t.Fatal(v.note)
	}
	// Plain news goes away by itself, as the page's does.
	q.drain(func() bool { return v.note == "" })
	// The method picker shows the other guide's steps.
	v.method.Value, v.guide = "shares", "shares"
	v.renderGuide()
	if txt := hbTexts(v.guideBox); !strings.Contains(txt, "By hand: follow these steps") || !strings.Contains(txt, "Point users back.") {
		t.Fatal(txt)
	}
}
