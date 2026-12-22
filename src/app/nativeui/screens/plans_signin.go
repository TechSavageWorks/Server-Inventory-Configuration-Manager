package screens

import (
	"context"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

var mpSignInRe = regexp.MustCompile(`^(?:Read the inventory of|Sign in to) (.+?) in Discovery`)

// planSignInServer is mpSignInServer: the vCenter or ESXi a plan waits
// to be signed in to, from its blocked text.
func planSignInServer(p *Plan) string {
	if p == nil {
		return ""
	}
	if m := mpSignInRe.FindStringSubmatch(p.Blocked); m != nil {
		return m[1]
	}
	return ""
}

// planSignIn is renderMpSignIn (#mpSignIn): sign in right here when the
// plan waits for its vCenter or ESXi password, kept in memory only unless
// Remember is ticked, then read the server again and sync the plan.
type planSignIn struct {
	s      *PlanSettings
	key    string
	box    *NoteBox
	title  *ui.Label
	note   *ui.Label
	user   *ui.TextField
	pass   *ui.TextField
	go_    *ui.Button
	rem    *ui.Checkbox
	status *ui.Label
	hv     *ui.LinkButton
	server string
	planID string
}

func newPlanSignIn(s *PlanSettings) *planSignIn {
	g := &planSignIn{s: s}
	g.title = ui.Text("", 12.5, ui.WeightSemibold, ui.ToneText)
	g.note = formHelp("")
	g.user = formInput("User, for example administrator@vsphere.local", 280)
	g.pass = formInput("Password", 200)
	g.pass.Password = true
	g.go_ = ui.PrimaryButton("Sign in and sync", g.run)
	g.user.OnEnter, g.pass.OnEnter = g.run, g.run
	row := ui.HBox(8, g.user, g.pass, g.go_)
	row.Wrap, row.RowGap, row.Align = true, 8, ui.AlignCenter
	g.rem = ui.NewCheckbox("Remember it on this computer, so the plan carries on after a restart (kept encrypted by Windows for your account; use a dedicated vCenter account). Help, Settings can forget it.", false, nil)
	g.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	g.status.Wrap, g.status.Hidden = true, true
	g.hv = ui.NewLinkButton("", g.readHyperV)
	g.box = &NoteBox{Fill: ui.Hex("#fffaf0"), Line: ui.Hex("#e0c98a"), Pad: ui.Insets{Top: 12, Right: 12, Bottom: 12, Left: 12}}
	g.box.Children = []ui.Widget{ui.VBox(8, g.title, g.note, row, g.rem, g.status, g.hv)}
	g.box.Hidden = true
	return g
}

func (g *planSignIn) say(text string, bad bool) {
	g.status.Text, g.status.Hidden = text, text == ""
	g.status.Tone = ui.ToneMuted
	if bad {
		g.status.Tone = ui.ToneBad
	}
}

// render shows the box for p (nil hides it); it is rebuilt only when the
// plan or its server changes, so typing is never lost.
func (g *planSignIn) render(p *Plan) {
	server := planSignInServer(p)
	g.box.Hidden = server == ""
	if server == "" {
		g.key = ""
		return
	}
	key := p.ID + "|" + server
	if key == g.key {
		return
	}
	g.key, g.server, g.planID = key, server, p.ID
	g.title.Text = "Sign in to " + server + " so this plan can copy"
	g.note.Text = "The password is kept in memory only, so it is asked again after the application restarts. Signing in reads " + server + " again, then the plan syncs."
	g.hv.Text = "Is " + server + " a Hyper-V host? Read it as one with my current sign-in"
	g.pass.SetValue("")
	g.say("", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var st struct {
			VMware struct {
				Account string `json:"account"`
			} `json:"vmware"`
		}
		var rm struct {
			Remember struct {
				Enabled bool `json:"enabled"`
			} `json:"remember"`
		}
		e1 := g.s.api.Get(ctx, "/api/state", &st)
		e2 := g.s.api.Get(ctx, "/api/vmware/remember", &rm)
		g.s.post(func() {
			if e1 == nil && g.user.Value == "" {
				g.user.SetValue(st.VMware.Account)
			}
			if e2 == nil && rm.Remember.Enabled {
				g.rem.Checked = true
			}
			g.s.relayout()
		})
	}()
}

func (g *planSignIn) run() {
	u := strings.TrimSpace(g.user.Value)
	switch {
	case u == "":
		g.say("Type the user name.", true)
		return
	case g.pass.Value == "":
		g.say("Type the password.", true)
		return
	}
	server, planID := g.server, g.planID
	body := map[string]any{"server": server, "user": u, "password": g.pass.Value}
	if g.rem.Checked {
		body["remember"] = true
	}
	g.say("Signing in to "+server+"…", false)
	g.go_.Disabled = true
	g.s.relayout()
	api := g.s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/vmware/connect", body, nil)
		if err == nil {
			_ = api.Post(ctx, "/api/plans", map[string]any{"action": "sync", "id": planID, "vmIds": []string{}}, nil)
		}
		g.s.post(func() {
			g.pass.SetValue("")
			g.go_.Disabled = false
			if err != nil {
				g.say(err.Error(), true)
			} else {
				g.say("Signed in. Reading "+server+" again; the plan syncs as soon as the read finishes.", false)
				g.s.Load()
			}
			g.s.relayout()
		})
	}()
}

func (g *planSignIn) readHyperV() {
	server := g.server
	api := g.s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/vmware/hyperv", map[string]any{"host": server, "user": "", "password": "", "onlyThisHost": false}, nil)
		g.s.post(func() {
			if err != nil {
				g.say(err.Error(), true)
			} else {
				g.say("Reading "+server+" as a Hyper-V host.", false)
			}
			g.s.relayout()
		})
	}()
}
