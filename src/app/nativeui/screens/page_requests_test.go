package screens

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The steps that need a password can't run in the test labs, so what they
// send is compared with the page instead. testdata/requests/cases.json holds
// each flow's steps and every request the page (index.html) sent for them,
// recorded from the page itself; here the same steps run on the native
// screen, which must send the same. The states are fictional (rule 13).
//
// A step is the text of what is pressed, or:
//
//	=PLACEHOLDER=value   fill the field that shows this when it is empty
//	+LABEL=value         fill the field under this label
//	!LABEL               tick or untick the box
//	@OLD=NEW             in the list that shows OLD, choose NEW
//	%                    let the screen settle
//
// N| in front of a text, or a number in front of +, names the Nth of several.
type pageCase struct {
	Name   string            `json:"name"`
	Screen string            `json:"screen"`
	State  string            `json:"state"`
	Steps  []string          `json:"steps"`
	Want   []json.RawMessage `json:"want"`
}

type pageAPI struct {
	mu      sync.Mutex
	answers map[string]json.RawMessage
	sent    []map[string]any
}

func (a *pageAPI) answer(key string, out any) error {
	a.mu.Lock()
	b := a.answers[key]
	a.mu.Unlock()
	if b == nil {
		b = json.RawMessage(`{"ok":true}`)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

func (a *pageAPI) Get(_ context.Context, path string, out any) error {
	return a.answer("GET "+strings.SplitN(path, "?", 2)[0], out)
}

func (a *pageAPI) Post(_ context.Context, path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var v any
	_ = json.Unmarshal(b, &v)
	a.mu.Lock()
	a.sent = append(a.sent, map[string]any{"path": path, "body": v})
	a.mu.Unlock()
	return a.answer("POST "+path, out)
}

// requests are the ones that count: places and window state are the
// screen's own.
func (a *pageAPI) requests() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []map[string]any
	for _, r := range a.sent {
		if r["path"] != "/api/ui-place" {
			out = append(out, r)
		}
	}
	return out
}

func pageKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// noEmpty drops what the engine reads the same as a missing field.
func noEmpty(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			switch e = noEmpty(e); y := e.(type) {
			case nil:
			case string:
				if y != "" {
					out[k] = y
				}
			case bool:
				if y {
					out[k] = y
				}
			case float64:
				if y != 0 {
					out[k] = y
				}
			case []any:
				if len(y) > 0 {
					out[k] = y
				}
			case map[string]any:
				if len(y) > 0 {
					out[k] = y
				}
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = noEmpty(e)
		}
		return out
	}
	return v
}

type pageRun struct {
	t *testing.T
	u *ui.UI
	q uiThread
}

// settle runs what the screen queued until nothing new comes for quiet.
func (p *pageRun) settle(quiet time.Duration) {
	for more := true; more; {
		select {
		case fn := <-p.q:
			fn()
		case <-time.After(quiet):
			more = false
		}
	}
	p.u.Layout()
	nativeuitest.SVG(p.u, p.u.WindowSize())
}

func (p *pageRun) top() ui.Widget {
	if o := p.u.Overlays(); len(o) > 0 {
		return o[len(o)-1].Widget
	}
	return p.u.Root
}

// nth splits "2|text" and "2+text".
func nth(s string) (int, string) {
	if len(s) > 1 && s[0] >= '1' && s[0] <= '9' {
		switch s[1] {
		case '|':
			return int(s[0] - '0'), s[2:]
		case '+':
			return int(s[0] - '0'), s[1:]
		}
	}
	return 1, s
}

func (p *pageRun) step(s string) bool {
	n, s := nth(s)
	switch s[0] {
	case '%':
		// Some requests follow the last one after a moment.
		p.settle(700 * time.Millisecond)
		return true
	case '=', '+':
		byHint := s[0] == '='
		if byHint {
			n, s = nth(s[1:])
		} else {
			s = s[1:]
		}
		at := strings.Index(s, "=")
		return p.fill(byHint, n, s[:at], s[at+1:])
	case '@':
		at := strings.Index(s, "=")
		return p.choose(s[1:at], s[at+1:])
	case '!':
		return p.tick(pageKey(s))
	}
	return p.press(n, s)
}

func (p *pageRun) fill(byHint bool, n int, what, value string) bool {
	last, done := "", false
	ui.Walk(p.top(), func(w ui.Widget) bool {
		if done || !ui.Visible(w) {
			return false
		}
		switch f := w.(type) {
		case *ui.Label:
			if strings.TrimSpace(f.Text) != "" {
				last = f.Text
			}
		case *ui.TextField:
			hit := f.Placeholder == what
			if !byHint {
				k := pageKey(what)
				hit = strings.HasPrefix(pageKey(last), k) || strings.HasPrefix(pageKey(f.Label), k) || strings.HasPrefix(pageKey(f.Placeholder), k)
			}
			if !hit || f.Disabled {
				return true
			}
			if n--; n > 0 {
				return true
			}
			done = true
			f.SetValue(value)
			if f.OnChange != nil {
				f.OnChange(value)
			}
		}
		return true
	})
	return done
}

func (p *pageRun) choose(old, text string) bool {
	done := false
	ui.Walk(p.top(), func(w ui.Widget) bool {
		if done || !ui.Visible(w) {
			return false
		}
		if f, ok := w.(*ui.Select); ok {
			now, next := "", ""
			for _, o := range f.Options {
				if o.Value == f.Value {
					now = o.Text
				}
				if o.Text == text {
					next = o.Value
				}
			}
			if now == old && next != "" {
				done = true
				f.Value = next
				f.OnChange(next)
			}
		}
		return true
	})
	return done
}

func (p *pageRun) tick(k string) bool {
	done := false
	ui.Walk(p.top(), func(w ui.Widget) bool {
		if done || !ui.Visible(w) {
			return false
		}
		switch f := w.(type) {
		case *ui.ConfirmTick:
			if strings.HasPrefix(pageKey(f.Text), k) {
				done = true
				f.Checked = !f.Checked
				if f.OnChange != nil {
					f.OnChange(f.Checked)
				}
			}
		case *ui.Checkbox:
			if strings.HasPrefix(pageKey(f.Text), k) {
				done = true
				f.Checked = !f.Checked
				if f.OnChange != nil {
					f.OnChange(f.Checked)
				}
			}
		}
		return true
	})
	return done
}

// press presses what a screen reader finds under that name, whole or, with
// nothing named just that, at its start.
func (p *pageRun) press(n int, text string) bool {
	k, asks := pageKey(text), strings.HasSuffix(text, "…")
	var nodes []*ui.AccNode
	var walk func(*ui.AccNode)
	walk = func(a *ui.AccNode) {
		if !a.Disabled && (a.Act != nil || a.Pick != nil) {
			nodes = append(nodes, a)
		}
		for _, c := range a.Kids {
			walk(c)
		}
	}
	walk(nativeuitest.Read(p.u).Root)
	for _, whole := range []bool{true, false} {
		for _, a := range nodes {
			name := pageKey(a.Name)
			if whole && (name != k || strings.Contains(a.Name, "…") != asks) || !strings.HasPrefix(name, k) {
				continue
			}
			if n--; n > 0 {
				continue
			}
			if a.Act != nil {
				a.Act()
			} else {
				a.Pick()
			}
			return true
		}
	}
	return false
}

// names lists what could be pressed, for a failed step.
func (p *pageRun) names() (out []string) {
	var walk func(*ui.AccNode)
	walk = func(a *ui.AccNode) {
		if a.Act != nil || a.Pick != nil {
			name := a.Name
			if a.Disabled {
				name += " (off)"
			}
			out = append(out, name)
		}
		for _, c := range a.Kids {
			walk(c)
		}
	}
	walk(nativeuitest.Read(p.u).Root)
	return out
}

func TestSendsWhatThePageSends(t *testing.T) {
	wasStyle, wasMotion := ui.ConfirmStyle, ui.Motion.Setting
	defer func() { ui.ConfirmStyle, ui.Motion.Setting = wasStyle, wasMotion }()
	ui.Motion.Setting = "off"
	dir := filepath.Join("testdata", "requests")
	b, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []pageCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	for _, c := range cases {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			ui.ConfirmStyle = "tick"
			api := &pageAPI{}
			b, err := os.ReadFile(filepath.Join(dir, c.State+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(b, &api.answers); err != nil {
				t.Fatal(err)
			}
			q := make(uiThread, 256)
			var root ui.Widget
			var load func()
			switch c.Screen {
			case "dcmove":
				s := NewDomainControllers(api)
				s.Post, s.Now, root, load = q.post, clock, s, s.load
			case "files":
				s := NewReplicateFolders(api)
				s.Post, s.Now, root, load = q.post, clock, s, s.load
			case "shares":
				s := NewMoveShares(api)
				s.Post, s.Now, root, load = q.post, clock, s, s.load
			case "restore":
				s := NewRestore(api)
				s.Post, s.Now, root, load = q.post, clock, s, s.load
			case "guest":
				s := NewGuestFix(api)
				s.Post, s.Now, root, load = q.post, clock, s, s.load
			case "diskcopy":
				s := NewDiskCopy(api)
				s.Post, s.Now, root, load = q.post, clock, s, s.load
			case "rollback":
				s := NewRollback(api)
				s.Post, s.Now, root, load = q.post, clock, s, s.load
			default:
				t.Fatal("no screen " + c.Screen)
			}
			// Tall enough that nothing has to be scrolled into view.
			u := ui.NewUI(ui.Light, nativeuitest.NewHost(), root)
			u.Resize(ui.Size{W: 1366, H: 2400})
			p := &pageRun{t: t, u: u, q: q}
			p.settle(10 * time.Millisecond)
			go load()
			p.settle(10 * time.Millisecond)
			for i, s := range c.Steps {
				ok := p.step(s)
				// An answer can take longer on a busy machine.
				for end := time.Now().Add(5 * time.Second); !ok && time.Now().Before(end); ok = p.step(s) {
					p.settle(20 * time.Millisecond)
				}
				if !ok {
					t.Fatalf("step %d, %q: nothing to press or fill among %q", i+1, s, p.names())
				}
				p.settle(10 * time.Millisecond)
			}
			got := api.requests()
			if len(got) != len(c.Want) {
				t.Fatalf("sent %d requests, the page %d: %s", len(got), len(c.Want), pageJSON(got))
			}
			for i, w := range c.Want {
				var want map[string]any
				if err := json.Unmarshal(w, &want); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(noEmpty(got[i]), noEmpty(want)) {
					t.Errorf("request %s\n  sent %s\n  page %s", strconv.Itoa(i+1), pageJSON(noEmpty(got[i])), pageJSON(noEmpty(want)))
				}
			}
		})
	}
}

func pageJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// sameAsPage compares one sent body with what the page's code builds for
// the same choices (every field, not only the ones filled).
func sameAsPage(t *testing.T, what string, sent map[string]any, page string) {
	t.Helper()
	got := map[string]any{}
	for k, v := range sent {
		if k != "_path" {
			got[k] = v
		}
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var a, w any
	if json.Unmarshal(b, &a) != nil || json.Unmarshal([]byte(page), &w) != nil {
		t.Fatal("not JSON", page)
	}
	if !reflect.DeepEqual(a, w) {
		t.Errorf("%s\n  sent %s\n  page %s", what, b, page)
	}
}

func lastSent(posts []map[string]any, path string) (last map[string]any) {
	for _, p := range posts {
		if p["_path"] == path {
			last = p
		}
	}
	return last
}

// The console's Files and Read the file (cnSendFile, cnReadText) use an
// account of the VM's Windows.
func TestConsoleFilesSendWhatThePageSends(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &cnAPI{stream: cnStreamText(320, 200)}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	c := j.Consoles()
	c.Open(&u.Ctx, ConsoleTarget{Platform: "hyperv", ID: "9f1e", Name: "APP02", Host: "HV01"})
	cnWait(q, func() bool { s := c.current(); return s != nil && s.live() })

	c.panel = "files"
	c.render()
	f := c.win.files
	for _, way := range []struct {
		pick            *radioOpt
		dir, here, away string
	}{{f.toR, "to", `C:\Transfer\setup.log`, `C:\Temp\setup.log`}, {f.fromR, "from", `C:\Transfer\from-vm.log`, `C:\Temp\app.log`}} {
		n := len(api.posted())
		way.pick.OnPick()
		f.local.SetValue(" " + way.here + " ")
		f.guest.SetValue(way.away + " ")
		f.user.SetValue(` EXAMPLE\op `)
		f.pass.SetValue(" pw1 ")
		f.goB.OnClick()
		cnWait(q, func() bool { return lastSent(api.posted()[n:], "/api/console/file") != nil && f.pass.Value == "" })
		b, _ := json.Marshal(map[string]any{"id": "c1", "direction": way.dir, "local": way.here, "guest": way.away, "user": `EXAMPLE\op`, "password": " pw1 "})
		sameAsPage(t, "Files, "+way.dir, lastSent(api.posted()[n:], "/api/console/file"), string(b))
		if f.pass.Value != "" {
			t.Error("the password stays in the field")
		}
	}

	c.panel = "clip"
	c.render()
	p := c.win.clip
	p.guest.SetValue(` C:\Temp\app.log`)
	p.user.SetValue(`EXAMPLE\op `)
	p.pass.SetValue("pw1")
	p.readB.OnClick()
	cnWait(q, func() bool { return lastSent(api.posted(), "/api/console/text") != nil && p.pass.Value == "" })
	sameAsPage(t, "Read the file", lastSent(api.posted(), "/api/console/text"), `{"id":"c1","guest":"C:\\Temp\\app.log","user":"EXAMPLE\\op","password":"pw1"}`)
	c.closeSession(c.current())
	cnWait(q, func() bool { return cnPosted(api, "/api/console/close") })
}

// Every step of Roll back the move (lmCall), with a server's controller.
func TestRollbackStepsSendWhatThePageSends(t *testing.T) {
	r, api, u, q := newRpTest(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.ctx = &u.Ctx
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	w := r.openRollback("a1", "j1")
	defer w.stop()
	q.drain(func() bool { return w.st != nil && !w.busy })
	common := func(action string) string {
		return `{"agent":"a1","job":"j1","computer":"` + w.computer + `","action":"` + action + `","reviewed":"` + w.review() + `","writes":"saved","isolated":true,"oldConfirmed":true`
	}
	w.writes.Value, w.isolated.Checked, w.old.Checked = "saved", true, true
	w.bmc.Value, w.bmcUser.Value, w.bmcPass.Value = " 192.0.2.90 ", " op ", " pw1 "
	w.cert, w.certTick.Checked = "ABAB", true
	for _, s := range []struct{ action, more string }{
		{"state", ""}, {"leave", ""}, {"rollback", ""},
		{"power", `,"power":{"bmc":"192.0.2.90","bmcUser":"op","bmcPassword":" pw1 ","bmcThumbprint":"ABAB"}`},
	} {
		n, want := len(api.posted()), common(s.action)+s.more+"}"
		w.call(s.action)
		q.drain(func() bool { return !w.busy })
		sameAsPage(t, s.action, lastSent(api.posted()[n:], "/api/repl/livetarget-rollback"), want)
		w.writes.Value, w.isolated.Checked, w.old.Checked = "saved", true, true
	}
	if w.bmcPass.Value != "" {
		t.Error("the controller's password stays in the field")
	}
}

// Every step of Finish the move (fmCall).
func TestFinishStepsSendWhatThePageSends(t *testing.T) {
	r, api, u, q := newRpTest(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.ctx = &u.Ctx
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	f := r.openFinish("a1", "j1")
	defer func() { f.closed = true }()
	q.drain(func() bool { return f.f != nil && !f.busy })
	for _, action := range []string{"state", "after", "permanent", "finish"} {
		f.tick.Checked, f.after.Value = true, "30"
		n := len(api.posted())
		f.call(action)
		q.drain(func() bool { return !f.busy })
		sameAsPage(t, action, lastSent(api.posted()[n:], "/api/repl/finish-move"), `{"agent":"a1","job":"j1","action":"`+action+`","confirmed":true,"days":30}`)
	}
}

// Prepare this package for a new server (startCollection), whose
// certificates are sealed with a passphrase.
func TestPackageForANewServerSendsWhatThePageSends(t *testing.T) {
	api := &fakeAPI{}
	s := NewServerSetup(api)
	q := make(uiThread, 64)
	s.Post = q.post
	s.SetState(&CollState{LocalState: LocalState{IsAdministrator: true}})
	s.output.SetValue(` D:\Reports `)
	inv, exp := allInv()[:2], expCats[0].Value
	s.applyPreset("clear")
	for _, v := range inv {
		s.setInv(v, true)
	}
	s.setExp(exp, true)
	s.bundle = true
	s.sync()
	s.pass1.SetValue("a long passphrase")
	s.pass2.SetValue("another passphrase")
	s.StartCollection()
	if lastSent(api.posted(), "/api/start") != nil {
		t.Fatal("started with two different passphrases")
	}
	s.pass2.SetValue("a long passphrase")
	s.StartCollection()
	q.drain(func() bool { return lastSent(api.posted(), "/api/start") != nil && !s.busy })
	b, _ := json.Marshal(map[string]any{"outputRoot": `D:\Reports`, "inventoryCategories": append(append([]string{}, inv...), exp), "exportCategories": []string{exp}, "eventLogDays": 30, "aclExportTimeoutSeconds": 120,
		"includeSensitive": false, "migrationBundle": true, "bundleWebContent": true, "bundleContentLimitGB": 10, "bundlePassphrase": "a long passphrase", "bundlePassphraseConfirm": "a long passphrase"})
	sameAsPage(t, "Start collection", lastSent(api.posted(), "/api/start"), string(b))
	if s.pass1.Value != "" || s.pass2.Value != "" {
		t.Error("the passphrase stays in the fields")
	}
}
