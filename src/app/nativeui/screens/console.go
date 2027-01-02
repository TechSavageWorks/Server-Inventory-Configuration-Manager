package screens

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The in-app VM console (the page's #consoleDialog and its cn* code): one
// window over the whole app with a tab per open console, the toolbar
// (Ctrl+Alt+Del, Keys, sticky Ctrl/Alt/Win, Paste as typing, Copy out,
// Files, Fit to window, the platform's own console, What works here), the
// screen and the status line. It uses the page's routes: /api/console/open,
// stream (event stream of size, tiles, cursor, clip and state), input,
// keys, type, file, text, ocr, native and close.

// Streamer is the long-lived answer the console's picture needs
// (engine.Client.Stream). An API without it opens consoles with no picture.
type Streamer interface {
	Stream(ctx context.Context, method, path string, body any) (io.ReadCloser, error)
}

// ConsoleTarget is consoleTarget.
type ConsoleTarget struct {
	Platform string `json:"platform"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
}

// ConsoleCaps is consoleCaps: what this console can do for this VM, and why.
type ConsoleCaps struct {
	Display      string   `json:"display"`
	Rate         string   `json:"rate"`
	Fallback     string   `json:"fallback"`
	Keyboard     bool     `json:"keyboard"`
	Mouse        bool     `json:"mouse"`
	MouseWhy     string   `json:"mouseWhy"`
	TypeText     bool     `json:"typeText"`
	TypeWhy      string   `json:"typeWhy"`
	ClipToGuest  bool     `json:"clipToGuest"`
	ClipFromWhy  string   `json:"clipFromWhy"`
	ClipFrom     bool     `json:"clipFrom"`
	FilesTo      bool     `json:"filesTo"`
	FilesFrom    bool     `json:"filesFrom"`
	FilesWhy     string   `json:"filesWhy"`
	FilesHow     string   `json:"filesHow"`
	Native       []string `json:"native"`
	EnhancedWhy  string   `json:"enhancedWhy"`
	Notes        []string `json:"notes"`
	KeyboardNote string   `json:"keyboardNote"`
}

// ConsoleFileJob is a copy into or out of the VM.
type ConsoleFileJob struct {
	Direction string `json:"direction"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	Bytes     int64  `json:"bytes"`
}

// ConsoleView is consoleView: one session as the app reports it.
type ConsoleView struct {
	ID      string          `json:"id"`
	Target  ConsoleTarget   `json:"target"`
	Where   string          `json:"where"`
	Caps    ConsoleCaps     `json:"caps"`
	Status  string          `json:"status"`
	Message string          `json:"message"`
	Typing  bool            `json:"typing"`
	File    *ConsoleFileJob `json:"file"`
}

var cnPlatformNames = map[string]string{"vmware": "VMware", "hyperv": "Hyper-V", "proxmox": "Proxmox VE", "nutanix": "Nutanix AHV", "scale": "Scale HyperCore"}

func cnPlatformName(p string) string {
	if n := cnPlatformNames[p]; n != "" {
		return n
	}
	return p
}

// cnSpecialKeys is the Keys menu: combo, what it does, the keys.
var cnSpecialKeys = [][3]string{{"win", "Windows key", "Win"}, {"winr", "Run", "Win+R"}, {"wine", "File Explorer", "Win+E"}, {"winx", "Quick link menu", "Win+X"}, {"winl", "Lock", "Win+L"}, {"alttab", "Switch window", "Alt+Tab"}, {"altf4", "Close window", "Alt+F4"}, {"ctrlesc", "Start menu", "Ctrl+Esc"}, {"ctrlshiftesc", "Task Manager", "Ctrl+Shift+Esc"}, {"menu", "Context menu", "Menu"}, {"print", "Print Screen", "PrtSc"}, {"altprint", "Window to clipboard", "Alt+PrtSc"}, {"esc", "Escape", "Esc"}, {"f8", "Boot options", "F8"}, {"f12", "Boot menu", "F12"}, {"ctrlaltf1", "Linux console 1", "Ctrl+Alt+F1"}, {"ctrlaltf2", "Linux console 2", "Ctrl+Alt+F2"}, {"ctrlaltf7", "Linux desktop", "Ctrl+Alt+F7"}, {"ctrlaltbs", "Restart X", "Ctrl+Alt+Backspace"}}

// cnEvent is one input event (consoleInput's events): a key (t "k", keysym
// s, down d) or the pointer (t "p", x, y and buttons b).
type cnEvent struct {
	T string `json:"t"`
	S uint32 `json:"s"`
	D bool   `json:"d"`
	X int    `json:"x"`
	Y int    `json:"y"`
	B byte   `json:"b"`
}

// cnSession is one open console.
type cnSession struct {
	key        string
	target     ConsoleTarget
	id         string
	view       *ConsoleView
	pending    bool
	err        string
	needSignIn string
	fb         *ui.Image
	cursor     *ui.CursorImage // the VM's own pointer
	cancel     context.CancelFunc
	pressed    map[ui.Key]uint32
	held       []uint32
	heldFor    ui.Key
	pasteK     ui.Key // a paste key whose key up the VM must not see
	buttons    byte
	lastX      int
	lastY      int
	lastMove   time.Time
	queue      []cnEvent
	inflight   bool
	flushing   bool
	lastError  string
	nativeNote string
	pasteNote  string
	clip       string
	clipUnread bool
	outText    string
	outMsg     string
	outErr     bool
	outBusy    bool
	selecting  bool
	selFrom    *ui.Point
	selTo      ui.Point
	textGuest  string
	textUser   string
}

func (s *cnSession) live() bool {
	return s != nil && s.id != "" && s.view != nil && s.view.Status == "connected"
}

func cnKey(t ConsoleTarget) string {
	return t.Platform + "|" + strings.ToLower(t.ID) + "|" + strings.ToLower(t.Host)
}

// Consoles holds the open consoles and their window.
type Consoles struct {
	api      API
	post     func(func())
	x        *ui.Ctx
	mu       sync.Mutex
	sessions []*cnSession
	active   string
	panel    string // paste, clip, files or info
	fit      bool
	sticky   struct{ ctrl, alt, win bool }
	win      *cnWindow
	closeWin func()
	// OnHidden is told how many consoles are open with the window hidden.
	OnHidden func(n int)
	// Places keeps the order the console tabs were put in (rule 131).
	Places *Places
	move   *ui.TabMover
	// Now is the clock (tests).
	Now func() time.Time
	// OpenDiscovery shows Virtualization Platforms, where a console that
	// needs a sign-in is signed in (cnRender's needSignIn).
	OpenDiscovery func()
}

// NewConsoles makes the console holder. post runs fn on the UI thread.
func NewConsoles(api API, post func(func())) *Consoles {
	return &Consoles{api: api, post: post, fit: true, Now: time.Now}
}

func (c *Consoles) onUI(fn func()) {
	if c.post != nil {
		c.post(func() {
			fn()
			c.invalidate()
		})
		return
	}
	fn()
}

func (c *Consoles) invalidate() {
	if c.x != nil {
		c.x.Invalidate()
	}
}

func (c *Consoles) current() *cnSession {
	for _, s := range c.sessions {
		if s.key == c.active {
			return s
		}
	}
	return nil
}

// ordered is the open consoles in the order their tabs were put in.
func (c *Consoles) ordered() []*cnSession {
	if c.Places == nil {
		return c.sessions
	}
	ids := make([]string, len(c.sessions))
	for i, s := range c.sessions {
		ids[i] = s.key
	}
	out := make([]*cnSession, 0, len(ids))
	for _, i := range ui.SavedOrder(ids, c.Places.Order("consoles")) {
		out = append(out, c.sessions[i])
	}
	return out
}

// mover moves the console tabs; nil without a place to keep the order.
func (c *Consoles) mover() *ui.TabMover {
	if c.move == nil && c.Places != nil {
		c.move = c.Places.TabMover("consoles", func() []string {
			var ids []string
			for _, s := range c.ordered() {
				ids = append(ids, s.key)
			}
			return ids
		}, func() []ui.Rect {
			if c.win == nil {
				return nil
			}
			var rs []ui.Rect
			for _, w := range c.win.tabs.Children {
				rs = append(rs, w.Base().Bounds)
			}
			return rs
		})
		move, reset := c.move.Move, c.move.Reset
		c.move.Move = func(from, to int) { move(from, to); c.win.render() }
		c.move.Reset = func() { reset(); c.win.render() }
	}
	return c.move
}

// Count is how many consoles still show a screen, or are about to
// (cnOpenCount): one whose VM is gone is no console to go back to (rule 723).
func (c *Consoles) Count() int {
	n := 0
	for _, s := range c.sessions {
		if s.pending || s.live() {
			n++
		}
	}
	return n
}

// Open opens (or shows again) a VM's console: openConsole.
func (c *Consoles) Open(x *ui.Ctx, t ConsoleTarget) {
	if t.ID == "" {
		return
	}
	c.x = x
	key := cnKey(t)
	var s *cnSession
	for _, have := range c.sessions {
		if have.key == key {
			s = have
		}
	}
	if s != nil && (s.pending || s.live()) {
		c.active = key
		c.show()
		return
	}
	if s == nil {
		s = &cnSession{key: key, target: t, pressed: map[ui.Key]uint32{}}
		c.sessions = append(c.sessions, s)
	}
	s.pending, s.err, s.needSignIn, s.view = true, "", "", nil
	c.active = key
	c.show()
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
		defer cancel()
		var out struct {
			OK         bool        `json:"ok"`
			Error      string      `json:"error"`
			NeedSignIn string      `json:"needSignIn"`
			Session    ConsoleView `json:"session"`
		}
		err := api.Post(ctx, "/api/console/open", t, &out)
		c.onUI(func() {
			s.pending = false
			if err != nil || !out.OK {
				s.err = out.Error
				if s.err == "" && err != nil {
					s.err = err.Error()
				}
				if s.err == "" {
					s.err = "The console could not be opened."
				}
				s.needSignIn = out.NeedSignIn
				c.render()
				return
			}
			for _, other := range c.sessions {
				if other != s && other.id == out.Session.ID {
					c.drop(s)
					c.active = other.key
					c.render()
					return
				}
			}
			v := out.Session
			s.id, s.view = v.ID, &v
			c.stream(s)
			c.render()
			if s.key == c.active && c.win != nil && c.x != nil {
				c.x.Focus(c.win.screen)
			}
		})
	}()
}

func (c *Consoles) drop(s *cnSession) {
	for i, have := range c.sessions {
		if have == s {
			c.sessions = append(c.sessions[:i], c.sessions[i+1:]...)
			return
		}
	}
}

// cnRetryWait is the pause before a lost console connection is tried again.
var cnRetryWait = 3 * time.Second

// stream reads the session's picture and state (cnStream).
func (c *Consoles) stream(s *cnSession) {
	if s.cancel != nil {
		s.cancel()
	}
	st, ok := c.api.(Streamer)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	id := s.id
	go func() {
		// A subscription starts with the current screen and state, so a lost
		// connection is tried again; a refusal or a finished session is not.
		for ctx.Err() == nil {
			ended := false
			body, err := st.Stream(ctx, http.MethodGet, "/api/console/stream?id="+url.QueryEscape(id), nil)
			if err == nil {
				_ = cnReadEvents(body, func(event string, data []byte) bool {
					ended = ctx.Err() != nil || !c.streamEvent(s, event, data)
					return !ended
				})
				body.Close()
			}
			var refused interface{ ErrBody() []byte }
			if ended || errors.As(err, &refused) {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(cnRetryWait):
			}
		}
		if ctx.Err() != nil {
			return
		}
		c.onUI(func() {
			if s.cancel != nil {
				s.cancel = nil
			}
			if s.view != nil && s.view.Status == "connected" {
				s.view.Status = "failed"
				s.view.Message = "The connection to the console was lost. Open it again."
			}
			c.render()
		})
	}()
}

// cnReadEvents reads an event stream (text/event-stream) and calls fn for
// each event until fn returns false or the stream ends.
func cnReadEvents(r io.Reader, fn func(event string, data []byte) bool) error {
	br := bufio.NewReaderSize(r, 256<<10)
	event := ""
	var data bytes.Buffer
	for {
		line, err := br.ReadString('\n')
		if err != nil && line == "" {
			if err == io.EOF {
				return nil
			}
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if data.Len() > 0 || event != "" {
				if !fn(event, append([]byte(nil), data.Bytes()...)) {
					return nil
				}
			}
			event = ""
			data.Reset()
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		if err != nil {
			return nil
		}
	}
}

// cnTile is a decoded piece of the screen.
type cnTile struct {
	x, y, w, h int
	bgra       []byte
}

// cnDecodeCursor reads the VM's pointer picture; nil when it can't be read.
func cnDecodeCursor(b64 string, hotX, hotY int) *ui.CursorImage {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	c := &ui.CursorImage{W: b.Dx(), H: b.Dy(), HotX: hotX, HotY: hotY}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			c.Pix = append(c.Pix, p.B, p.G, p.R, p.A)
		}
	}
	return c
}

// cnDecodeTile turns a PNG piece of the screen into BGRA rows.
func cnDecodeTile(x, y int, b64 string) (cnTile, bool) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return cnTile{}, false
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return cnTile{}, false
	}
	b := img.Bounds()
	t := cnTile{x: x, y: y, w: b.Dx(), h: b.Dy(), bgra: make([]byte, b.Dx()*b.Dy()*4)}
	i := 0
	switch m := img.(type) {
	case *image.RGBA:
		for yy := b.Min.Y; yy < b.Max.Y; yy++ {
			row := m.Pix[(yy-b.Min.Y)*m.Stride:]
			for xx := 0; xx < t.w; xx++ {
				p := row[xx*4:]
				t.bgra[i], t.bgra[i+1], t.bgra[i+2], t.bgra[i+3] = p[2], p[1], p[0], 0xff
				i += 4
			}
		}
	case *image.NRGBA:
		for yy := b.Min.Y; yy < b.Max.Y; yy++ {
			row := m.Pix[(yy-b.Min.Y)*m.Stride:]
			for xx := 0; xx < t.w; xx++ {
				p := row[xx*4:]
				t.bgra[i], t.bgra[i+1], t.bgra[i+2], t.bgra[i+3] = p[2], p[1], p[0], 0xff
				i += 4
			}
		}
	default:
		for yy := b.Min.Y; yy < b.Max.Y; yy++ {
			for xx := b.Min.X; xx < b.Max.X; xx++ {
				r, g, bl, _ := img.At(xx, yy).RGBA()
				t.bgra[i], t.bgra[i+1], t.bgra[i+2], t.bgra[i+3] = byte(bl>>8), byte(g>>8), byte(r>>8), 0xff
				i += 4
			}
		}
	}
	return t, true
}

// blit copies a tile into the screen picture, clipped to it.
func (t cnTile) blit(fb *ui.Image) {
	if fb == nil {
		return
	}
	for row := 0; row < t.h; row++ {
		y := t.y + row
		if y < 0 || y >= fb.H {
			continue
		}
		x0, x1 := t.x, t.x+t.w
		if x0 < 0 {
			x0 = 0
		}
		if x1 > fb.W {
			x1 = fb.W
		}
		if x1 <= x0 {
			continue
		}
		src := t.bgra[(row*t.w+(x0-t.x))*4 : (row*t.w+(x1-t.x))*4]
		copy(fb.Pix[(y*fb.W+x0)*4:], src)
	}
}

// streamEvent handles one event of the stream (off the UI thread).
func (c *Consoles) streamEvent(s *cnSession, event string, data []byte) bool {
	switch event {
	case "size":
		var d struct{ W, H int }
		if readJSON(data, &d) == nil && d.W > 0 && d.H > 0 {
			c.onUI(func() {
				s.fb = ui.NewImage(d.W, d.H)
				c.renderStatus()
			})
		}
	case "tiles":
		var tiles []struct {
			X   int    `json:"x"`
			Y   int    `json:"y"`
			PNG string `json:"png"`
		}
		if readJSON(data, &tiles) != nil {
			return true
		}
		decoded := make([]cnTile, 0, len(tiles))
		for _, t := range tiles {
			if d, ok := cnDecodeTile(t.X, t.Y, t.PNG); ok {
				decoded = append(decoded, d)
			}
		}
		c.onUI(func() {
			for _, d := range decoded {
				d.blit(s.fb)
			}
		})
	case "cursor":
		var d struct {
			PNG  string `json:"png"`
			HotX int    `json:"hotX"`
			HotY int    `json:"hotY"`
		}
		if readJSON(data, &d) == nil {
			cur := cnDecodeCursor(d.PNG, d.HotX, d.HotY)
			c.onUI(func() { s.cursor = cur })
		}
	case "clip":
		var d struct {
			Text string `json:"text"`
		}
		if readJSON(data, &d) == nil {
			c.onUI(func() {
				s.clip = d.Text
				s.clipUnread = !(c.panel == "clip" && s.key == c.active)
				c.render()
			})
		}
	case "state":
		var v ConsoleView
		if readJSON(data, &v) != nil {
			return true
		}
		c.onUI(func() {
			s.view = &v
			c.render()
		})
		if v.Status != "connected" {
			return false
		}
	}
	return true
}

// ---- the window ----

func (c *Consoles) show() {
	if c.x == nil || c.x.UI == nil {
		return
	}
	if c.win == nil {
		c.win = newCnWindow(c)
	}
	if c.closeWin == nil {
		ov := &ui.Overlay{Widget: c.win, Modal: true, Motion: ui.MotionWindow, Dismiss: c.Hide}
		ov.Place = func(_ *ui.Ctx, win ui.Rect) ui.Rect { return win }
		c.closeWin = c.x.UI.Open(ov)
		c.showReopen()
	}
	c.render()
}

// Hide hides the window; open consoles keep running (cnHide).
func (c *Consoles) Hide() {
	for _, s := range c.sessions {
		c.releaseAll(s)
	}
	if c.win != nil && c.win.full {
		c.win.switchFull() // full screen is the console's; the app gets its frame back
	}
	if c.closeWin != nil {
		c.closeWin()
		c.closeWin = nil
	}
	c.showReopen()
}

// showReopen shows how many consoles run behind the window, on the status
// bar's Consoles (N) button (cnRenderReopen); none while the window shows.
func (c *Consoles) showReopen() {
	n := c.Count()
	if c.closeWin != nil {
		n = 0
	}
	if c.OnHidden != nil {
		c.OnHidden(n)
	}
}

func (c *Consoles) closeSession(s *cnSession) {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	c.releaseAll(s)
	if s.id != "" {
		id, api := s.id, c.api
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = api.Post(ctx, "/api/console/close", map[string]any{"id": id}, nil)
		}()
	}
	i := -1
	for k, have := range c.sessions {
		if have == s {
			i = k
		}
	}
	if i >= 0 {
		c.sessions = append(c.sessions[:i], c.sessions[i+1:]...)
	}
	if c.active == s.key {
		c.active = ""
		if len(c.sessions) > 0 {
			k := i - 1
			if k < 0 {
				k = 0
			}
			c.active = c.sessions[k].key
		}
	}
	if len(c.sessions) == 0 {
		c.Hide()
		return
	}
	c.render()
}

func (c *Consoles) render() {
	if c.win != nil {
		c.win.render()
	}
	if c.closeWin == nil {
		c.showReopen()
	}
}

func (c *Consoles) renderStatus() {
	if c.win != nil {
		c.win.renderStatus()
	}
}

// ---- input ----

// cnVKKeysym maps a Windows virtual key to an X keysym, as the page's
// cnKeysym does from the browser's key names (US layout for characters).
func cnVKKeysym(k ui.Key, shift bool) uint32 {
	switch {
	case k >= 0x41 && k <= 0x5A:
		if shift {
			return uint32(k)
		}
		return uint32(k) + 0x20
	case k >= 0x30 && k <= 0x39:
		if shift {
			return uint32(")!@#$%^&*("[k-0x30])
		}
		return uint32(k)
	case k >= 0x60 && k <= 0x69:
		return 0xffb0 + uint32(k-0x60)
	case k >= 0x70 && k <= 0x87:
		return 0xffbe + uint32(k-0x70)
	}
	if v, ok := cnOEM[k]; ok {
		if shift {
			return uint32(v[1])
		}
		return uint32(v[0])
	}
	return cnVKNames[k]
}

var cnOEM = map[ui.Key][2]byte{0xBA: {';', ':'}, 0xBB: {'=', '+'}, 0xBC: {',', '<'}, 0xBD: {'-', '_'}, 0xBE: {'.', '>'}, 0xBF: {'/', '?'}, 0xC0: {'`', '~'}, 0xDB: {'[', '{'}, 0xDC: {'\\', '|'}, 0xDD: {']', '}'}, 0xDE: {'\'', '"'}}

var cnVKNames = map[ui.Key]uint32{
	0x08: 0xff08, 0x09: 0xff09, 0x0D: 0xff0d, 0x1B: 0xff1b, 0x2E: 0xffff, 0x2D: 0xff63, 0x24: 0xff50, 0x23: 0xff57,
	0x21: 0xff55, 0x22: 0xff56, 0x25: 0xff51, 0x26: 0xff52, 0x27: 0xff53, 0x28: 0xff54, 0x14: 0xffe5, 0x90: 0xff7f,
	0x91: 0xff14, 0x13: 0xff13, 0x2C: 0xff61, 0x5D: 0xff67, 0x20: 0x20,
	0x10: 0xffe1, 0xA0: 0xffe1, 0xA1: 0xffe2, 0x11: 0xffe3, 0xA2: 0xffe3, 0xA3: 0xffe4, 0x12: 0xffe9, 0xA4: 0xffe9, 0xA5: 0xffea, 0x5B: 0xffeb, 0x5C: 0xffec,
	0x6A: 0xffaa, 0x6B: 0xffab, 0x6D: 0xffad, 0x6E: 0xffae, 0x6F: 0xffaf,
}

func cnIsModifier(ks uint32) bool { return ks >= 0xffe1 && ks <= 0xffee }

func (c *Consoles) queue(s *cnSession, e cnEvent) {
	if s.id == "" {
		return
	}
	if n := len(s.queue); n > 0 && e.T == "p" && s.queue[n-1].T == "p" && s.queue[n-1].B == e.B {
		s.queue[n-1] = e
	} else {
		s.queue = append(s.queue, e)
	}
	if !s.inflight && !s.flushing {
		s.flushing = true
		if c.x != nil && c.x.Host != nil {
			c.x.Host.After(12*time.Millisecond, func() { s.flushing = false; c.flush(s) })
		} else {
			s.flushing = false
			c.flush(s)
		}
	}
}

func (c *Consoles) flush(s *cnSession) {
	if s.inflight || len(s.queue) == 0 {
		return
	}
	n := len(s.queue)
	if n > 500 {
		n = 500
	}
	events := append([]cnEvent(nil), s.queue[:n]...)
	s.queue = s.queue[n:]
	s.inflight = true
	api, id := c.api, s.id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		err := api.Post(ctx, "/api/console/input", map[string]any{"id": id, "events": events}, &out)
		c.onUI(func() {
			s.inflight = false
			if err != nil || !out.OK {
				s.lastError = cnErr(err, out.Error)
				c.renderStatus()
			}
			if len(s.queue) > 0 {
				c.flush(s)
			}
		})
	}()
}

func cnErr(err error, msg string) string {
	if msg != "" {
		return msg
	}
	if err != nil {
		return err.Error()
	}
	return "The console did not answer."
}

// releaseAll lifts every key and button the VM thinks is held (cnReleaseAll).
func (c *Consoles) releaseAll(s *cnSession) {
	for k, ks := range s.pressed {
		c.queue(s, cnEvent{T: "k", S: ks})
		delete(s.pressed, k)
	}
	for i := len(s.held) - 1; i >= 0; i-- {
		c.queue(s, cnEvent{T: "k", S: s.held[i]})
	}
	s.held = nil
	if s.buttons != 0 {
		s.buttons = 0
		c.queue(s, cnEvent{T: "p", X: s.lastX, Y: s.lastY})
	}
}

// key handles a key on the screen (cnKeyEvent).
func (c *Consoles) key(s *cnSession, e *ui.Event) {
	if !s.live() {
		return
	}
	down := e.Kind == ui.KeyDown
	if s.selecting {
		if down && e.Key == ui.KeyEscape {
			s.selecting, s.selFrom = false, nil
			c.outSet(s, s.outText, "", false)
		}
		return
	}
	// Ctrl+V and Shift+Insert type this computer's clipboard; Ctrl+Shift+V
	// sends a plain Ctrl+V to the VM.
	if down && !e.Alt() && ((e.Ctrl() && e.Key == ui.KeyV) || (!e.Ctrl() && e.Shift() && e.Key == ui.KeyInsert)) {
		if e.Ctrl() && e.Shift() {
			for _, k := range []ui.Key{0x10, 0xA0, 0xA1} {
				if ks, ok := s.pressed[k]; ok {
					c.queue(s, cnEvent{T: "k", S: ks})
					delete(s.pressed, k)
				}
			}
			c.queue(s, cnEvent{T: "k", S: 0x76, D: true})
			c.queue(s, cnEvent{T: "k", S: 0x76})
			s.pasteKey(e.Key)
			return
		}
		for k, ks := range s.pressed {
			if cnIsModifier(ks) {
				c.queue(s, cnEvent{T: "k", S: ks})
				delete(s.pressed, k)
			}
		}
		if len(s.held) > 0 {
			for i := len(s.held) - 1; i >= 0; i-- {
				c.queue(s, cnEvent{T: "k", S: s.held[i]})
			}
			s.held = nil
			c.sticky = struct{ ctrl, alt, win bool }{}
		}
		s.pasteKey(e.Key)
		text := ""
		if c.x != nil && c.x.Host != nil {
			text, _ = c.x.Host.ClipboardText()
		}
		c.typeClipboard(s, text)
		c.render()
		return
	}
	if !down && s.pasteK != 0 && s.pasteK == e.Key {
		s.pasteK = 0
		return
	}
	ks := cnVKKeysym(e.Key, e.Shift())
	if !down {
		if have, ok := s.pressed[e.Key]; ok {
			ks = have
		}
	}
	if ks == 0 {
		return
	}
	if down {
		if !cnIsModifier(ks) && (c.sticky.ctrl || c.sticky.alt || c.sticky.win) && len(s.held) == 0 {
			if c.sticky.ctrl {
				s.held = append(s.held, 0xffe3)
			}
			if c.sticky.alt {
				s.held = append(s.held, 0xffe9)
			}
			if c.sticky.win {
				s.held = append(s.held, 0xffeb)
			}
			for _, m := range s.held {
				c.queue(s, cnEvent{T: "k", S: m, D: true})
			}
			s.heldFor = e.Key
		}
		s.pressed[e.Key] = ks
		c.queue(s, cnEvent{T: "k", S: ks, D: true})
		return
	}
	delete(s.pressed, e.Key)
	c.queue(s, cnEvent{T: "k", S: ks})
	if len(s.held) > 0 && s.heldFor == e.Key {
		for i := len(s.held) - 1; i >= 0; i-- {
			c.queue(s, cnEvent{T: "k", S: s.held[i]})
		}
		s.held = nil
		s.heldFor = 0
		c.sticky = struct{ ctrl, alt, win bool }{}
		c.render()
	}
}

// pasteKey remembers a paste key so its key up does not reach the VM.
func (s *cnSession) pasteKey(k ui.Key) { s.pasteK = k }

// typeClipboard is cnTypeClipboard.
func (c *Consoles) typeClipboard(s *cnSession, text string) {
	if !s.live() {
		return
	}
	if text == "" {
		s.pasteNote, s.lastError = "", "Your clipboard holds no text to type."
		c.renderStatus()
		return
	}
	n := len([]rune(strings.ReplaceAll(text, "\r\n", "\n")))
	if n > 20000 {
		s.pasteNote, s.lastError = "", "Your clipboard holds "+itoa(n)+" characters; Ctrl+V types at most 20000. Use Paste as typing for part of it."
		c.renderStatus()
		return
	}
	s.pasteNote, s.lastError = "Ctrl+V: typing "+plural(n, "character")+" from your clipboard", ""
	delay := 15
	if c.win != nil && c.win.paste != nil {
		delay = c.win.paste.delay()
	}
	c.afterInput(s, func() { c.typeText(s, map[string]any{"id": s.id, "text": text, "delayMs": delay}, nil) })
}

// afterInput runs fn once queued key releases have reached the VM (cnAfterInput).
func (c *Consoles) afterInput(s *cnSession, fn func()) {
	until := c.Now().Add(3 * time.Second)
	var wait func()
	wait = func() {
		if (len(s.queue) == 0 && !s.inflight && !s.flushing) || c.Now().After(until) || c.x == nil || c.x.Host == nil {
			fn()
			return
		}
		c.x.Host.After(20*time.Millisecond, wait)
	}
	wait()
}

// typeText posts /api/console/type; done gets the error text ("" when it worked).
func (c *Consoles) typeText(s *cnSession, body map[string]any, done func(string)) {
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		err := api.Post(ctx, "/api/console/type", body, &out)
		c.onUI(func() {
			msg := ""
			if err != nil || !out.OK {
				msg = cnErr(err, out.Error)
			}
			if done != nil {
				done(msg)
				return
			}
			if msg != "" {
				s.pasteNote, s.lastError = "", msg
				c.renderStatus()
			}
		})
	}()
}

// sendKeys sends a key combination (cnSendKeys).
func (c *Consoles) sendKeys(combo string) {
	s := c.current()
	if !s.live() {
		return
	}
	api, id := c.api, s.id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		err := api.Post(ctx, "/api/console/keys", map[string]any{"id": id, "combo": combo}, &out)
		c.onUI(func() {
			s.lastError = ""
			if err != nil || !out.OK {
				s.lastError = cnErr(err, out.Error)
			}
			c.renderStatus()
			c.focusScreen()
		})
	}()
}

func (c *Consoles) focusScreen() {
	if c.win != nil && c.x != nil && c.x.UI != nil && c.closeWin != nil && c.current().live() {
		c.x.Focus(c.win.screen)
	}
}

// nativeOpen opens the platform's own console (cnNative).
func (c *Consoles) nativeOpen(kind string) {
	s := c.current()
	if s == nil {
		return
	}
	s.lastError, s.nativeNote = "", "Opening "+kind+"…"
	c.renderStatus()
	api, target := c.api, s.target
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
			Note  string `json:"note"`
		}
		err := api.Post(ctx, "/api/console/native", map[string]any{"kind": kind, "target": target}, &out)
		c.onUI(func() {
			s.nativeNote = ""
			if err != nil || !out.OK {
				s.lastError = cnErr(err, out.Error)
			} else {
				s.nativeNote = out.Note
				if s.nativeNote == "" {
					s.nativeNote = "Opened in its own window."
				}
				if kind == "enhanced" && s.view != nil && s.view.Caps.EnhancedWhy != "" {
					s.nativeNote += " " + s.view.Caps.EnhancedWhy
				}
			}
			c.renderStatus()
		})
	}()
}

// outSet is cnOutSet.
func (c *Consoles) outSet(s *cnSession, text, msg string, isErr bool) {
	s.outText, s.outMsg, s.outErr = text, msg, isErr
	if c.win != nil && c.win.clip != nil && c.current() == s && c.panel == "clip" {
		c.win.clip.out.SetValue(text)
	}
	c.render()
}

// ocr reads the text in part of the screen (cnOcr).
func (c *Consoles) ocr(s *cnSession, r image.Rectangle) {
	if r.Dx() < 8 || r.Dy() < 8 {
		c.outSet(s, s.outText, "Choose a larger area of the screen.", true)
		return
	}
	if s.fb == nil {
		c.outSet(s, s.outText, "The screen has no picture yet.", true)
		return
	}
	scale := int(math.Max(1, math.Min(3, math.Floor(2400/math.Max(float64(r.Dx()), float64(r.Dy()))))))
	img := image.NewNRGBA(image.Rect(0, 0, r.Dx()*scale, r.Dy()*scale))
	fb := s.fb
	for y := 0; y < img.Rect.Dy(); y++ {
		sy := r.Min.Y + y/scale
		for x := 0; x < img.Rect.Dx(); x++ {
			sx := r.Min.X + x/scale
			if sx >= fb.W || sy >= fb.H {
				continue
			}
			p := fb.Pix[(sy*fb.W+sx)*4:]
			o := img.Pix[y*img.Stride+x*4:]
			o[0], o[1], o[2], o[3] = p[2], p[1], p[0], 0xff
		}
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return
	}
	s.outBusy = true
	c.outSet(s, s.outText, "Reading the text on the screen…", false)
	api, id, b64 := c.api, s.id, base64.StdEncoding.EncodeToString(buf.Bytes())
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			OK       bool   `json:"ok"`
			Error    string `json:"error"`
			Text     string `json:"text"`
			Language string `json:"language"`
		}
		err := api.Post(ctx, "/api/console/ocr", map[string]any{"id": id, "png": b64}, &out)
		c.onUI(func() {
			s.outBusy = false
			if err != nil || !out.OK {
				c.outSet(s, s.outText, cnErr(err, out.Error), true)
				return
			}
			if out.Text == "" {
				c.outSet(s, out.Text, "No text was found in that part of the screen.", true)
				return
			}
			lang := ""
			if out.Language != "" {
				lang = " (" + out.Language + ")"
			}
			c.outSet(s, out.Text, "Read from the screen"+lang+". Check it before using it.", false)
		})
	}()
}

// cnSaveClipboardCommand is the PowerShell line that saves the VM's clipboard to path.
func cnSaveClipboardCommand(path string) string {
	var b strings.Builder
	for _, r := range path {
		b.WriteRune(r)
		if r == '\'' || r == '‘' || r == '’' || r == '‚' || r == '‛' {
			b.WriteRune(r)
		}
	}
	return "Get-Clipboard | Set-Content -Encoding UTF8 -LiteralPath '" + b.String() + "'"
}
