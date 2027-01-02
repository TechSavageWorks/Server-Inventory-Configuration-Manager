package screens

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// cnAPI answers the console routes and streams one screen.
type cnAPI struct {
	fakeAPI
	stream string
}

func (a *cnAPI) Post(ctx context.Context, path string, body, out any) error {
	_ = a.fakeAPI.Post(ctx, path, body, nil)
	if out == nil {
		return nil
	}
	switch path {
	case "/api/console/open":
		return json.Unmarshal([]byte(`{"ok":true,"session":{"id":"c1","target":{"platform":"hyperv","id":"9f1e","name":"APP02","host":"HV01"},"where":"HV01 (Hyper-V)","status":"connected",
 "caps":{"display":"live","keyboard":true,"mouse":true,"typeText":true,"clipFrom":false,"clipFromWhy":"Hyper-V does not pass the VM's clipboard to this console.","filesTo":true,"filesFrom":true,"filesHow":"PowerShell Direct with an account of the VM's Windows.","native":["vmconnect","enhanced"],"notes":["The picture comes from Hyper-V's own console connection."]}}}`), out)
	case "/api/plans":
		return json.Unmarshal([]byte(`{"vmId":"t-41","state":"Off"}`), out)
	}
	return json.Unmarshal([]byte(`{"ok":true}`), out)
}

func (a *cnAPI) Stream(ctx context.Context, method, path string, _ any) (io.ReadCloser, error) {
	a.mu.Lock()
	a.posts = append(a.posts, map[string]any{"_path": path, "_method": method})
	a.mu.Unlock()
	return io.NopCloser(io.MultiReader(strings.NewReader(a.stream), cnHold{ctx})), nil
}

// cnHold keeps the stream open until the console closes, as the app's does.
type cnHold struct{ ctx context.Context }

func (h cnHold) Read([]byte) (int, error) {
	<-h.ctx.Done()
	return 0, io.EOF
}

// cnScreenPNG is a fictional sign-in screen: a blue desktop with a panel.
func cnScreenPNG(w, h int) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: uint8(10 + 20*y/h), G: uint8(60 + 60*y/h), B: uint8(140 + 60*x/w), A: 255}
			if x > w/2-150 && x < w/2+150 && y > h/2-60 && y < h/2+60 {
				c = color.RGBA{R: 238, G: 242, B: 248, A: 255}
				if y > h/2+10 && y < h/2+40 && x > w/2-110 && x < w/2+110 {
					c = color.RGBA{R: 37, G: 99, B: 235, A: 255}
				}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func cnStreamText(w, h int) string {
	return fmt.Sprintf("event: size\ndata: {\"w\":%d,\"h\":%d}\n\n", w, h) +
		fmt.Sprintf("event: tiles\ndata: [{\"x\":0,\"y\":0,\"w\":%d,\"h\":%d,\"png\":\"%s\"}]\n\n", w, h, cnScreenPNG(w, h)) +
		": ping\n\n" +
		"event: clip\ndata: {\"text\":\"ipconfig /all\"}\n\n"
}

func TestReadEvents(t *testing.T) {
	var got []string
	err := cnReadEvents(strings.NewReader("event: a\ndata: 1\ndata: 2\n\n: comment\n\nevent: b\r\ndata: {}\r\n\r\n"), func(e string, d []byte) bool {
		got = append(got, e+"="+string(d))
		return true
	})
	if err != nil || strings.Join(got, ";") != "a=1\n2;b={}" {
		t.Fatal(got, err)
	}
}

func TestVKKeysym(t *testing.T) {
	cases := []struct {
		k     ui.Key
		shift bool
		want  uint32
	}{{0x41, false, 'a'}, {0x41, true, 'A'}, {0x31, true, '!'}, {0x0D, false, 0xff0d}, {0x70, false, 0xffbe}, {0xBE, false, '.'}, {0xDE, true, '"'}, {0x11, false, 0xffe3}, {0x5B, false, 0xffeb}}
	for _, c := range cases {
		if got := cnVKKeysym(c.k, c.shift); got != c.want {
			t.Fatalf("%x shift=%v: %x, want %x", c.k, c.shift, got, c.want)
		}
	}
}

func TestSaveClipboardCommand(t *testing.T) {
	if got := cnSaveClipboardCommand(`C:\Users\O'Neil\a.txt`); got != `Get-Clipboard | Set-Content -Encoding UTF8 -LiteralPath 'C:\Users\O''Neil\a.txt'` {
		t.Fatal(got)
	}
}

func cnFind(w ui.Widget, text string) *cnBtn {
	if w == nil {
		return nil
	}
	if b, ok := w.(*cnBtn); ok && b.Text == text {
		return b
	}
	for _, c := range w.Base().Children {
		if b := cnFind(c, text); b != nil {
			return b
		}
	}
	return nil
}

func TestConsoleWindow(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v7", Kind: "plan", Plan: "p1", VM: "v7", Method: "Migration plan", Name: "APP02", State: "cutover", StateText: "Cut over", Percent: -1})
	api := &cnAPI{fakeAPI: fakeAPI{rows: rows}, stream: cnStreamText(1024, 768)}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	host := nativeuitest.NewHost()
	host.Timers = true
	host.Clip = "Passw0rd!"
	u := ui.NewUI(ui.Light, host, j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	c := j.Consoles()
	c.Open(&u.Ctx, ConsoleTarget{Platform: "hyperv", ID: "9f1e", Name: "APP02", Host: "HV01"})
	if len(u.Overlays()) == 0 {
		t.Fatal("no window")
	}
	cnWait(q, func() bool { s := c.current(); return s != nil && s.fb != nil && s.clip != "" })
	s := c.current()
	if !s.live() || s.fb == nil || s.fb.W != 1024 {
		t.Fatal("not live", s.err)
	}
	// The picture arrived: the panel's blue button is in the middle.
	p := s.fb.Pix[((768/2+20)*1024+512)*4:]
	if p[0] != 235 || p[1] != 99 || p[2] != 37 {
		t.Fatal("tile not drawn", p[:4])
	}
	if !s.clipUnread {
		t.Fatal("clip not marked")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "console-window")

	// A key goes to the VM as its keysym, down then up.
	sc := c.win.screen
	u.Ctx.Focus(sc)
	sc.Event(&u.Ctx, &ui.Event{Kind: ui.KeyDown, Key: 0x41})
	sc.Event(&u.Ctx, &ui.Event{Kind: ui.KeyUp, Key: 0x41})
	for len(host.Pending) > 0 {
		fn := host.Pending[0]
		host.Pending = host.Pending[1:]
		fn()
	}
	cnWait(q, func() bool { return !s.inflight })
	var input map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/console/input" {
			input = p
		}
	}
	if input == nil {
		t.Fatal("no input")
	}
	ev, _ := json.Marshal(input["events"])
	if string(ev) != `[{"b":0,"d":true,"s":97,"t":"k","x":0,"y":0},{"b":0,"d":false,"s":97,"t":"k","x":0,"y":0}]` {
		t.Fatal(string(ev))
	}
	// Ctrl+Alt+Del.
	cnFind(c.win, "Ctrl+Alt+Del").OnClick()
	cnWait(q, func() bool {
		for _, p := range api.posted() {
			if p["_path"] == "/api/console/keys" && p["combo"] == "ctrlaltdel" {
				return true
			}
		}
		return false
	})
	// Ctrl+V types this computer's clipboard.
	sc.Event(&u.Ctx, &ui.Event{Kind: ui.KeyDown, Key: 0x11, Mods: ui.ModCtrl})
	sc.Event(&u.Ctx, &ui.Event{Kind: ui.KeyDown, Key: ui.KeyV, Mods: ui.ModCtrl})
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !cnPosted(api, "/api/console/type"); time.Sleep(time.Millisecond) {
		for len(host.Pending) > 0 {
			fn := host.Pending[0]
			host.Pending = host.Pending[1:]
			fn()
		}
		select {
		case fn := <-q:
			fn()
		default:
		}
	}
	if tp := cnLast(api, "/api/console/type"); tp == nil || tp["text"] != "Passw0rd!" {
		t.Fatal("paste", tp)
	}
	// The panels open in the side.
	for _, name := range []string{"Paste as typing", "Copy out", "Files", "What works here"} {
		b := cnFind(c.win, name)
		if b == nil || b.Disabled {
			t.Fatal("no", name)
		}
		b.OnClick()
		u.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "console-"+strings.ToLower(strings.ReplaceAll(name, " ", "-")))
	}
	if c.panel != "info" || c.win.sideBox().Hidden {
		t.Fatal("info panel")
	}
	// The platform's own console.
	cnFind(c.win, "Virtual Machine Connection").OnClick()
	cnWait(q, func() bool { return cnPosted(api, "/api/console/native") })
	// Hide keeps the console; Consoles (1) brings it back.
	hidden := -1
	c.OnHidden = func(n int) { hidden = n }
	c.Hide()
	if c.Count() != 1 || c.closeWin != nil || hidden != 1 {
		t.Fatal("hide")
	}
	c.Reopen()
	if hidden != 0 || c.closeWin == nil {
		t.Fatal("reopen")
	}
	c.closeSession(c.current())
	cnWait(q, func() bool { return cnPosted(api, "/api/console/close") })
	if c.Count() != 0 {
		t.Fatal("close")
	}
}

// cnWait runs UI work until want holds, also when the work being waited
// for never comes back through the UI thread.
func cnWait(q uiThread, want func() bool) {
	for end := time.Now().Add(2 * time.Second); !want() && time.Now().Before(end); {
		select {
		case fn := <-q:
			fn()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func cnPosted(api *cnAPI, path string) bool { return cnLast(api, path) != nil }

func cnLast(api *cnAPI, path string) map[string]any {
	var last map[string]any
	for _, p := range api.posted() {
		if p["_path"] == path {
			last = p
		}
	}
	return last
}

func TestTestVMConsole(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &cnAPI{fakeAPI: fakeAPI{rows: sampleRows()}, stream: cnStreamText(64, 48)}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	j.openTestConsole("p1", "v7", "APP02-test", "HV01")
	cnWait(q, func() bool { return j.planConfirmLast != nil })
	if j.planConfirmLast == nil || !j.planConfirmLast.tick.Hidden || j.planConfirmLast.run.Disabled {
		t.Fatal("no start question")
	}
	j.planConfirmLast.run.OnClick()
	cnWait(q, func() bool { return j.consoles != nil && j.consoles.current() != nil && j.consoles.current().live() })
	if tp := cnLast(api, "/api/plans"); tp == nil || tp["action"] != "startTestVM" {
		t.Fatal(tp)
	}
	if o := cnLast(api, "/api/console/open"); o == nil || o["id"] != "t-41" || o["host"] != "HV01" {
		t.Fatal(o, api.posted())
	}
}

type cnDropAPI struct {
	cnAPI
	opened int
}

// Stream drops the first connection right after its first picture.
func (a *cnDropAPI) Stream(ctx context.Context, method, path string, body any) (io.ReadCloser, error) {
	a.mu.Lock()
	a.opened++
	n := a.opened
	a.mu.Unlock()
	if n == 1 {
		return io.NopCloser(strings.NewReader(a.stream)), nil
	}
	return a.cnAPI.Stream(ctx, method, path, body)
}

// A console whose connection drops is connected again, as the page does.
func TestConsoleReconnects(t *testing.T) {
	was, wait := ui.Motion, cnRetryWait
	ui.Motion, cnRetryWait = &ui.MotionPolicy{Setting: "off"}, time.Millisecond
	defer func() { ui.Motion, cnRetryWait = was, wait }()
	api := &cnDropAPI{cnAPI: cnAPI{fakeAPI: fakeAPI{rows: sampleRows()}, stream: cnStreamText(64, 48)}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	c := j.Consoles()
	s := &cnSession{id: "c1"}
	c.stream(s)
	cnWait(q, func() bool { api.mu.Lock(); defer api.mu.Unlock(); return api.opened >= 2 })
	if s.view != nil && s.view.Status == "failed" {
		t.Fatal("the console gave up instead of connecting again")
	}
	s.cancel()
}

// The window's wiring asks for the consoles before it has a Post; their
// answers must still wait for the window's thread.
func TestConsolesMadeBeforeTheWindowStillPost(t *testing.T) {
	j := &Jobs{}
	c := j.Consoles()
	waiting, ran := 0, false
	j.Post = func(func()) { waiting++ }
	c.onUI(func() { ran = true })
	if ran || waiting != 1 {
		t.Fatalf("ran at once: %v, waiting: %d", ran, waiting)
	}
}

type fullHost struct {
	*nativeuitest.Host
	on bool
}

func (h *fullHost) ToggleFullScreen() bool { h.on = !h.on; return h.on }

// Hiding the console, by Hide or Esc, and closing the last one give the main
// window its frame back (screen lab, point 20; cnHide).
func TestHidingTheConsoleLeavesFullScreen(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	host := &fullHost{Host: nativeuitest.NewHost()}
	j := NewJobs(&cnAPI{fakeAPI: fakeAPI{rows: sampleRows()}, stream: cnStreamText(64, 48)})
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, host, j)
	u.Resize(ui.Size{W: 1366, H: 768})
	c := j.Consoles()
	for name, leave := range map[string]func(){
		"Hide":       c.Hide,
		"Esc":        func() { u.Overlays()[len(u.Overlays())-1].Dismiss() },
		"last close": func() { c.closeSession(c.current()) },
	} {
		c.Open(&u.Ctx, ConsoleTarget{Platform: "hyperv", ID: "9f1e", Name: "APP02", Host: "HV01"})
		c.win.toggleFull()
		if !host.on || c.win.fullB.Text != "Leave full screen" {
			t.Fatalf("%s: full screen is not on", name)
		}
		leave()
		if host.on || c.win.fullB.Text != "Full screen" || len(u.Overlays()) != 0 {
			t.Errorf("%s: full screen %v, button %q, %d windows", name, host.on, c.win.fullB.Text, len(u.Overlays()))
		}
		c.Hide() // hidden twice changes nothing
		if host.on {
			t.Errorf("%s: a second Hide turned full screen on", name)
		}
	}
	q.flush()
}
