package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// GuestAutoState is the page's vmware.guestAuto (guest_autofix_windows.go):
// the guest administrator account fix-ups and role checks sign in with,
// never its password.
type GuestAutoState struct {
	User        string `json:"user"`
	HasPassword bool   `json:"hasPassword"`
	Remembered  bool   `json:"remembered"`
	RememberOn  bool   `json:"rememberOn"`
	Notice      string `json:"notice"`
}

// GuestAutoText is the panel's wording for the held account (vmGuestAutoPanel).
func GuestAutoText(ga GuestAutoState) string {
	if ga.HasPassword {
		s := "Fix-ups and role checks sign in to Windows in the new VMs as " + ga.User + ". "
		if ga.Remembered {
			return s + "The password is kept encrypted for your Windows account on this computer (Remember sign-ins in Help > Settings) and used again after a restart, until Forget."
		}
		return s + "The password is held in memory only, until Forget or you close the application."
	}
	s := "The guest administrator account of the VMs being moved (a domain admin, or .\\Administrator), used only through PowerShell Direct from the Hyper-V host. "
	if ga.RememberOn {
		return s + "Remember sign-ins is on, so it is kept encrypted for your Windows account and filled in by itself after a restart."
	}
	return s + "It is held in memory only unless you tick Remember below."
}

// GuestAutoPanel is vmGuestAutoPanel: the account fix-ups use, with Forget,
// or the account and password boxes with Use this account.
type GuestAutoPanel struct {
	ui.Node
	api    API
	post   func(func())
	ga     GuestAutoState
	me     string
	user   *ui.TextField
	pass   *ui.TextField
	rem    *ui.Checkbox
	status *ui.Label
	busy   bool
	// stacked puts the password under the account, as the page's panel does
	// in a VM's Move tab, and scales the text with the window.
	stacked bool
	// page is stacked on a tool's own page: the page's fields.
	page bool
	// Changed runs after the panel redraws itself (the parent lays out).
	Changed func()
}

// NewGuestAutoPanel builds the panel for ga; me is the signed-in account
// filled in when no account is held yet.
func NewGuestAutoPanel(api API, post func(func()), ga GuestAutoState, me string) *GuestAutoPanel {
	g := &GuestAutoPanel{api: api, post: post, ga: ga, me: me}
	if g.post == nil {
		g.post = func(f func()) { f() }
	}
	g.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	g.status.Wrap, g.status.Hidden = true, true
	g.build()
	return g
}

func (g *GuestAutoPanel) build() {
	title := ui.Text("Guest administrator account", 12, ui.WeightBold, ui.ToneText)
	kids := []ui.Widget{title}
	if g.ga.HasPassword {
		line := formHelp(GuestAutoText(g.ga))
		line.Tone = ui.ToneGood
		line.Grow, line.Shrink = 1, true
		forget := ui.NewLinkButton("Forget", g.forget)
		row := ui.HBox(6, line, forget)
		row.Align = ui.AlignStart
		kids = append(kids, row)
	} else {
		kids = append(kids, formHelp(GuestAutoText(g.ga)),
			formHelp("Your account name is filled in, but its password is still needed: PowerShell Direct signs in to Windows inside each new VM, and Windows cannot pass your sign-in into a VM."))
		if g.ga.Notice != "" {
			n := formHelp(g.ga.Notice)
			n.Tone = ui.ToneBad
			kids = append(kids, n)
		}
		g.user = ui.NewTextField("EXAMPLE\\admin or .\\Administrator", func(string) { g.clearError() })
		g.user.Search, g.user.Height = false, 28
		u := g.ga.User
		if u == "" {
			u = acctDefault("guestAuto", g.me)
		}
		g.user.SetValue(u)
		acctKeep(g.user, "guestAuto")
		g.pass = ui.NewTextField("", func(string) { g.clearError() })
		g.pass.Search, g.pass.Height, g.pass.Password = false, 28, true
		g.pass.OnEnter = g.use
		grid := newEqualCols(2, 12)
		grid.Children = []ui.Widget{formField("Guest administrator account", g.user), formField("Password", g.pass)}
		if g.stacked {
			for _, f := range []*ui.TextField{g.user, g.pass} {
				if !g.page {
					mvInput(f)
				}
			}
			kids = append(kids, mvField("Guest administrator account", g.user, nil, nil), mvField("Password", g.pass, nil, nil))
		} else {
			kids = append(kids, grid)
		}
		if !g.ga.RememberOn {
			g.rem = ui.NewCheckbox("Remember sign-ins on this computer (encrypted for your Windows account; turns on the setting in Help > Settings for vCenter sign-ins too)", false, nil)
			g.rem.Wrap = true
			kids = append(kids, g.rem)
		}
		use := ui.SecondaryButton("Use this account", "", g.use)
		kids = append(kids, ui.HBox(0, use, ui.Spacer()))
	}
	kids = append(kids, g.status)
	g.Children = []ui.Widget{ui.VBox(6, kids...)}
	if g.stacked {
		mvFz(g.Children[0])
		title.Weight, title.ColorFn = ui.WeightSemibold, mvColor("#1b2942")
	}
}

// Held is the account as the panel shows it now.
func (g *GuestAutoPanel) Held() GuestAutoState { return g.ga }

// StackPage is Stack on a tool's own page.
func (g *GuestAutoPanel) StackPage() *GuestAutoPanel {
	g.page = true
	return g.Stack()
}

// Stack makes the panel the Move tab's: one column, window-scaled text.
func (g *GuestAutoPanel) Stack() *GuestAutoPanel {
	g.stacked = true
	g.build()
	return g
}

func (g *GuestAutoPanel) clearError() {
	if g.status.Tone == ui.ToneBad {
		g.status.Text, g.status.Hidden = "", true
	}
}

func (g *GuestAutoPanel) say(text string, bad bool) {
	g.status.Text, g.status.Hidden, g.status.Tone = text, text == "", ui.ToneMuted
	if bad {
		g.status.Tone = ui.ToneBad
	}
	if g.Changed != nil {
		g.Changed()
	}
}

func (g *GuestAutoPanel) use() {
	user := strings.TrimSpace(g.user.Value)
	switch {
	case user == "":
		g.say("Type the guest administrator account, for example .\\Administrator or EXAMPLE\\admin.", true)
		return
	case g.pass.Value == "":
		g.say("Type the password of "+user+".", true)
		return
	case g.busy:
		g.say("Another step is being sent. Try again in a moment.", true)
		return
	}
	body := map[string]any{"user": user, "password": g.pass.Value}
	remember := g.ga.RememberOn
	if g.rem != nil && g.rem.Checked {
		body["remember"], remember = true, true
	}
	g.send("/api/vmware/guest-auto", body, GuestAutoState{User: user, HasPassword: true, Remembered: remember, RememberOn: remember})
}

func (g *GuestAutoPanel) forget() {
	g.send("/api/vmware/guest-auto/forget", map[string]any{}, GuestAutoState{User: g.ga.User})
}

func (g *GuestAutoPanel) send(path string, body map[string]any, after GuestAutoState) {
	g.busy = true
	g.say("Sending…", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := g.api.Post(ctx, path, body, nil)
		g.post(func() {
			g.busy = false
			if err != nil {
				g.say(err.Error(), true)
				return
			}
			g.ga = after
			g.build()
			g.say("", false)
		})
	}()
}

func (g *GuestAutoPanel) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.MeasureOf(x, g.Children[0], avail)
}
func (g *GuestAutoPanel) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.Children[0].Layout(x, r)
}
func (g *GuestAutoPanel) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *GuestAutoPanel) Event(*ui.Ctx, *ui.Event) bool { return false }

// guestSlot is a kept account panel and the state it was made from.
type guestSlot struct {
	panel *GuestAutoPanel
	from  GuestAutoState
}

// guestPanel is vmGuestAutoPanel at a role check that needs the account. It
// is kept while the pane is drawn again, so what is typed in it stays, and
// made anew when the account the server holds changes elsewhere.
func (j *Jobs) guestPanel(slot string) *GuestAutoPanel {
	now := j.after.GuestAuto
	if g := j.guests[slot]; g != nil && (g.from == now || g.panel.Held() == now) {
		g.from = now
		return g.panel
	}
	p := NewGuestAutoPanel(j.api, func(f func()) { j.onUI(f) }, now, j.after.SignedInAccount).Stack()
	p.Changed = func() {
		if j.after != nil {
			j.after.GuestAuto = p.Held()
		}
		j.relayout()
	}
	if j.guests == nil {
		j.guests = map[string]*guestSlot{}
	}
	j.guests[slot] = &guestSlot{panel: p, from: now}
	return p
}
