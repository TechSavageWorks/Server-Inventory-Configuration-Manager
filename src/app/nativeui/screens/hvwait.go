package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// HvWaitNow is one of vmware.hvRemote.waiting: a Hyper-V host that plans
// copy to and that waits to be connected.
type HvWaitNow struct {
	Host       string `json:"host"`
	User       string `json:"user"`
	Connecting bool   `json:"connecting"`
	Text       string `json:"text"`
	// Details are Windows' own words.
	Details string `json:"details"`
}

// hvWaits is renderHvWait (data-hv-wait): one box per Hyper-V host the
// plans wait for, with the account to connect as and Connect and sync.
// The boxes are rebuilt only when the list changes, so typing is kept.
type hvWaits struct {
	ui.Node
	ctx      *ui.Ctx
	api      API
	onUI     func(func())
	relayout func()
	// only keeps the hosts a plan uses (Plan settings: its remote host);
	// nil keeps every host (Jobs).
	only func() string
	// changed runs after a read (Plan settings hides its blocked line).
	changed func()
	sig     string
	parts   map[string]*hvWaitPart
	forms   map[string]*hvWaitPart // the boxes with fields (hvWaitForm)
	list    []HvWaitNow
	// trying is on from Connect and sync until its try has ended.
	trying bool
}

type hvWaitPart struct {
	box    *NoteBox
	text   *ui.Label
	more   *ui.LinkButton
	words  string
	user   *ui.TextField
	pass   *ui.TextField
	rem    *ui.Checkbox
	go_    *ui.Button
	status *ui.Label
	choice *installSignIn
}

func newHvWaits(api API, onUI func(func()), relayout func()) *hvWaits {
	w := &hvWaits{api: api, onUI: onUI, relayout: relayout, parts: map[string]*hvWaitPart{}, forms: map[string]*hvWaitPart{}}
	in := ui.VBox(8)
	in.Style.Padding = ui.Insets{Bottom: 8}
	w.Children = []ui.Widget{in}
	w.Hidden = true
	return w
}

func (w *hvWaits) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.MeasureOf(x, w.Children[0], avail)
}
func (w *hvWaits) Layout(x *ui.Ctx, r ui.Rect)   { w.ctx, w.Bounds = x, r; w.Children[0].Layout(x, r) }
func (w *hvWaits) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &w.Node) }
func (w *hvWaits) Event(*ui.Ctx, *ui.Event) bool { return false }

// refresh reads GET /api/state for the waiting hosts; post runs the
// answer on the UI thread (nothing is read without one).
func (w *hvWaits) refresh(post func(func())) {
	if post == nil {
		return
	}
	w.onUI = post
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var st struct {
			SignInState
			VMware struct {
				Status   string `json:"status"`
				HvRemote struct {
					Waiting []HvWaitNow `json:"waiting"`
				} `json:"hvRemote"`
			} `json:"vmware"`
		}
		if err := w.api.Get(ctx, "/api/state", &st); err != nil {
			return
		}
		post(func() {
			w.set(st.VMware.HvRemote.Waiting, st.SignInState)
			w.follow(st.VMware.Status == "hvconnecting")
		})
	}()
}

// shown is the list after the filter.
func (w *hvWaits) shown() []HvWaitNow {
	if w.only == nil {
		return w.list
	}
	host := w.only()
	var out []HvWaitNow
	for _, h := range w.list {
		if host != "" && strings.EqualFold(h.Host, host) {
			out = append(out, h)
		}
	}
	return out
}

func (w *hvWaits) set(list []HvWaitNow, si SignInState) {
	w.list = list
	w.apply(si)
	if w.changed != nil {
		w.changed()
	}
}

// follow reads again every 2 seconds while a try from this box runs, as the
// page does. Once the try has ended the box no longer says that it connects.
func (w *hvWaits) follow(running bool) {
	if !w.trying {
		return
	}
	if running {
		post := w.onUI
		time.AfterFunc(hvWaitEvery, func() { post(func() { w.refresh(post) }) })
		return
	}
	w.trying = false
	for _, list := range []map[string]*hvWaitPart{w.parts, w.forms} {
		for _, p := range list {
			if p.status != nil && p.status.Tone != ui.ToneBad {
				p.status.Text, p.status.Hidden = "", true
			}
		}
	}
	w.relayout()
}

var hvWaitEvery = 2 * time.Second

func (w *hvWaits) apply(si SignInState) {
	list := w.shown()
	w.Hidden = len(list) == 0
	var sig []string
	for _, h := range list {
		c := "0"
		if h.Connecting {
			c = "1"
		}
		sig = append(sig, h.Host+"|"+c)
	}
	s := strings.Join(sig, "\n")
	if s == w.sig {
		// Only the words change while the boxes stay (the user may be typing).
		for _, h := range list {
			if p := w.parts[h.Host]; p != nil {
				p.say(h)
			}
		}
		w.relayout()
		return
	}
	if w.typing() {
		// As the page: nothing is taken from under a person who types an
		// account while the app tries by itself (lab, 3.6.138).
		for _, h := range list {
			if p := w.parts[h.Host]; p != nil {
				p.say(h)
			}
		}
		w.relayout()
		return
	}
	w.sig = s
	var kids []ui.Widget
	keep := map[string]*hvWaitPart{}
	for _, h := range list {
		p := w.parts[h.Host]
		if p != nil && p.go_ != nil {
			w.forms[h.Host] = p
		}
		// A box made while it connected has no fields, so after a failed try
		// the one from before comes back, with the account and the choice in
		// it (hvWaitForm), or a new one (lab, 2026-12-29).
		if h.Connecting {
			p = w.build(h, si)
		} else if p = w.forms[h.Host]; p == nil {
			p = w.build(h, si)
		}
		p.say(h)
		keep[h.Host] = p
		kids = append(kids, p.box)
	}
	w.parts = keep
	w.Children[0].(*ui.Box).Children = kids
	w.relayout()
}

// typing reports whether the keyboard is in an account or password field.
func (w *hvWaits) typing() bool {
	if w.ctx == nil || w.ctx.UI == nil {
		return false
	}
	for _, p := range w.parts {
		if f := w.ctx.UI.Focus(); f != nil && p.user != nil && (f == ui.Widget(p.user) || f == ui.Widget(p.pass)) {
			return true
		}
	}
	return false
}

func (p *hvWaitPart) say(h HvWaitNow) {
	p.text.Text, p.words = h.Text, h.Details
	p.more.Hidden = h.Details == ""
}

func (w *hvWaits) build(h HvWaitNow, si SignInState) *hvWaitPart {
	p := &hvWaitPart{}
	verb := "Connect to "
	if h.Connecting {
		verb = "Connecting to "
	}
	title := ui.Text(verb+"the Hyper-V host "+h.Host+" so the plans that use it can copy", 12.5, ui.WeightSemibold, ui.ToneText)
	p.text = formHelp(h.Text)
	p.more = ui.NewLinkButton("Details", func() { openDetails(w.ctx, h.Host, p.words) })
	p.say(h)
	kids := []ui.Widget{title, p.text, p.more}
	if !h.Connecting {
		host := h.Host
		p.user = formInput("Account, for example EXAMPLE\\admin", 280)
		p.user.SetValue(h.User)
		p.pass = formInput("Password", 200)
		p.pass.Password = true
		fields := ui.HBox(8, p.user, p.pass)
		fields.Wrap, fields.RowGap = true, 8
		p.rem = ui.NewCheckbox("Remember this account on this computer, so plans connect again by themselves after a restart (kept encrypted by Windows for your account). Help, Settings can forget it.", false, nil)
		remRow := ui.VBox(0, p.rem)
		p.choice = &installSignIn{key: "hvwait", user: p.user, pass: p.pass, userF: fields, passF: remRow, relayout: w.relayout, st: si, held: h.User != "", nearby: true, toPass: true}
		p.choice.build()
		p.go_ = ui.PrimaryButton("Connect and sync", nil)
		p.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
		p.status.Wrap, p.status.Hidden = true, true
		say := func(t string, bad bool) {
			p.status.Text, p.status.Hidden = t, t == ""
			p.status.Tone = ui.ToneMuted
			if bad {
				p.status.Tone = ui.ToneBad
			}
		}
		run := func() {
			cur := p.choice.isCurrent()
			u := ""
			if !cur {
				u = strings.TrimSpace(p.user.Value)
				if u == "" {
					say("Type the account, or choose your current sign-in.", true)
					w.relayout()
					return
				}
				if p.pass.Value == "" {
					say("Type the password for "+u+".", true)
					w.relayout()
					return
				}
			}
			body := map[string]any{"host": host, "user": u, "password": "", "plan": true}
			if !cur {
				body["password"] = p.pass.Value
				if p.rem.Checked {
					body["remember"] = true
				}
			}
			p.go_.Disabled = true
			say("Connecting to "+host+"…", false)
			w.relayout()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				err := w.api.Post(ctx, "/api/hvremote/connect", body, nil)
				w.onUI(func() {
					p.pass.SetValue("")
					p.go_.Disabled = false
					if err != nil {
						say(err.Error(), true)
					} else {
						say("Connecting. The plans copy as soon as "+host+" answers.", false)
						w.trying = true
						w.refresh(w.onUI)
					}
					w.relayout()
				})
			}()
		}
		p.go_.OnClick = run
		p.user.OnEnter, p.pass.OnEnter = run, run
		kids = append(kids, p.choice.box, fields, remRow, mpRow(p.go_), p.status)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var rm struct {
				Remember struct {
					Enabled bool `json:"enabled"`
				} `json:"remember"`
			}
			if w.api.Get(ctx, "/api/vmware/remember", &rm) == nil && rm.Remember.Enabled {
				w.onUI(func() { p.rem.Checked = true; w.relayout() })
			}
		}()
	}
	p.box = &NoteBox{Fill: ui.Hex("#fffaf0"), Line: ui.Hex("#e0c98a"), Pad: ui.Insets{Top: 12, Right: 12, Bottom: 12, Left: 12}}
	p.box.Children = []ui.Widget{ui.VBox(8, kids...)}
	return p
}
