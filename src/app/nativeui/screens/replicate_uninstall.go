package screens

import (
	"context"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Uninstall agent (rpUnOpen, rule 123): its own window with the account,
// the live steps and a plain result with a fix. The removal runs in the
// background; /api/repl/state's uninstall says how it goes.

// RpUninstall is the removal in progress or just ended.
type RpUninstall struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Target   string   `json:"target"`
	Running  bool     `json:"running"`
	OK       bool     `json:"ok"`
	Started  string   `json:"started"`
	Log      []string `json:"log"`
	Say      string   `json:"say"`
	Do       string   `json:"do"`
	Fix      string   `json:"fix"`
	Details  string   `json:"details"`
	Leftover bool     `json:"leftover"`
}

var rpUnStamp = regexp.MustCompile(`^\S+(\s[AP]M)?\s+`)

type unWin struct {
	r                *Replicate
	id, name, os     string
	local            *RpUninstall
	closed           bool
	user, pass       *ui.TextField
	sign             *installSignIn
	tick             *ui.ConfirmTick
	setup, prog, res *ui.Box
	step, elapsed    *ui.Label
	logBox           *logPane
	why              *ui.Label
	goB, stopB       *ui.Button
	forgetB, cancelB *ui.Button
	close            func()
}

// openUninstall is rpUnOpen.
func (r *Replicate) openUninstall(id string) *unWin {
	if r.ctx == nil {
		return nil
	}
	a, have := r.agent(id)
	var run *RpUninstall
	if r.state != nil {
		run = r.state.Uninstall
	}
	if run != nil && run.Running && run.ID != id {
		r.setNote("The agent is already being removed from "+run.Name+". Wait for it to finish.", true)
		return nil
	}
	if !have && !(run != nil && run.ID == id) {
		return nil
	}
	w := &unWin{r: r, id: id}
	if have {
		w.name, w.os = agentName(a), a.OS
	} else {
		w.name = run.Name
	}
	if run != nil && run.ID == id && !run.Running {
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
			defer c()
			_ = r.api.Post(ctx, "/api/repl/agent", map[string]any{"action": "clear-uninstall"}, nil)
		}()
		r.state.Uninstall = nil
	}
	via := "PowerShell remoting, signed in by the server's name"
	platform := "windows"
	if w.os == "Linux" {
		via, platform = "SSH", "linux"
	}
	w.user = formInput("EXAMPLE\\admin", 0)
	w.pass = formInput("", 0)
	w.pass.Password = true
	userF, passF := formField("Account", w.user), formField("Password", w.pass)
	plat := pageSelect([]ui.Option{{Value: platform, Text: platform}}, platform)
	w.sign = &installSignIn{key: "rpUninstall", user: w.user, pass: w.pass, userF: userF, passF: passF, platform: plat, relayout: r.relayout, admin: "Your account needs administrator rights on the server."}
	w.sign.build()
	w.sign.readFrom(r.api, r.onUI)
	w.user.OnChange = func(string) { w.sync() }
	w.pass.OnChange = func(string) { w.sync() }
	w.cur(func() { w.sync() })
	w.tick = typedAs(ui.NewConfirmTick("I understand the agent is removed from "+w.name+" and its jobs stop", func(bool) { w.sync() }), w.name, "Type the server name to confirm")
	acct := newEqualCols(2, 10)
	acct.Children = []ui.Widget{userF, passF}
	w.setup = ui.VBox(10, w.sign.box, acct, w.tick)
	w.step = ui.Text("", 12.5, ui.WeightSemibold, ui.ToneText)
	w.elapsed = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	stepRow := ui.HBox(8, w.step, w.elapsed)
	stepRow.Align = ui.AlignCenter
	w.logBox = lightLogPane("Log", r.api, func() *ui.Ctx { return r.ctx }, r.onUI)
	w.prog = ui.VBox(8, stepRow, &progressBar{}, w.logBox.box)
	w.res = ui.VBox(8)
	w.why = actWhy()
	w.goB = ui.PrimaryButton("Uninstall agent", w.start)
	w.stopB = ui.SecondaryButton("Stop", "", func() {
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
			defer c()
			_ = r.api.Post(ctx, "/api/repl/agent", map[string]any{"action": "stop-uninstall", "id": w.id}, nil)
			r.onUI(func() { go r.load() })
		}()
	})
	w.forgetB = ui.SecondaryButton("Remove from list only", "", w.forget)
	w.forgetB.Tooltip = "Takes the agent off this list only. It keeps running on the server."
	w.cancelB = ui.SecondaryButton("Cancel", "", func() { w.close() })
	body := ui.VBox(12, formHelp("This removes the replication agent from "+w.name+" through "+via+", then takes it off this list. Its jobs stop. Copies already on receivers are left as they are."), w.setup, w.prog, w.res)
	d := ui.NewDrawer("Uninstall agent from "+w.name, body, w.goB, w.stopB, w.forgetB, w.cancelB).Center(520)
	d.Fields = ui.RowFields
	d.SetFootLead(grow(w.why), nil)
	d.OnClose = func() {
		w.closed = true
		r.unRedraw = nil
	}
	w.close = d.Open(r.ctx)
	r.unRedraw = w.render
	w.render()
	return w
}

// cur hooks the sign-in choice so a change also checks the window again.
func (w *unWin) cur(then func()) {
	for _, o := range []*radioOpt{w.sign.cur, w.sign.oth} {
		pick := o.OnPick
		o.OnPick = func() { pick(); then() }
	}
}

func (w *unWin) state() *RpUninstall {
	if w.local != nil {
		return w.local
	}
	if w.r.state != nil && w.r.state.Uninstall != nil && w.r.state.Uninstall.ID == w.id {
		return w.r.state.Uninstall
	}
	return nil
}

// whyNot is rpUnWhy.
func (w *unWin) whyNot() string {
	if u := w.state(); u != nil && u.Running {
		return "Removing the agent now."
	}
	if !w.sign.isCurrent() {
		if strings.TrimSpace(w.user.Value) == "" {
			return "Type the account to sign in with, or choose your current sign-in."
		}
		if w.pass.Value == "" {
			return "Type the account's password."
		}
	}
	if !w.tick.Checked {
		return "Tick the box to confirm."
	}
	return ""
}

func (w *unWin) sync() {
	why := w.whyNot()
	u := w.state()
	w.goB.Disabled = why != ""
	w.goB.Tooltip = why
	w.why.Text = why
	if u != nil && u.Running {
		w.why.Text = ""
	}
	w.r.relayout()
}

// start is rpUnStart: one question, then the removal in the background.
func (w *unWin) start() {
	if w.whyNot() != "" {
		w.sync()
		return
	}
	body := map[string]any{"action": "uninstall", "id": w.id}
	if !w.sign.isCurrent() {
		body["user"], body["password"] = strings.TrimSpace(w.user.Value), w.pass.Value
	}
	ask, text := w.r.askCfm, []string{}
	if say := w.r.rpOpenCut(w.id); say != "" {
		ask, text = w.r.ask, []string{say, "Without the agent it can no longer be finished or rolled back from here."}
	}
	ask("Uninstall agent", append(text, "The agent is removed from "+w.name+" and its jobs stop."), "Uninstall agent", true, func() {
		w.local = &RpUninstall{ID: w.id, Name: w.name, Running: true, Started: w.r.Now().UTC().Format(time.RFC3339)}
		w.render()
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := w.r.api.Post(ctx, "/api/repl/agent", body, nil)
			w.r.onUI(func() {
				w.pass.SetValue("")
				body["password"] = ""
				if err != nil {
					w.local = &RpUninstall{ID: w.id, Name: w.name, Say: "The removal did not start.", Do: err.Error(), Fix: "retry"}
					w.render()
					return
				}
				w.local = nil
				go w.r.load()
			})
		}()
	})
}

// render is rpUnRender, run again with each read while it shows.
func (w *unWin) render() {
	if w.closed {
		return
	}
	u := w.state()
	running := u != nil && u.Running
	done := u != nil && !u.Running && u.Started != ""
	w.setup.Hidden = running || u != nil && u.OK
	w.prog.Hidden = u == nil || u.Started == ""
	if u != nil && u.Started != "" {
		last := "Connecting to " + w.name + "…"
		if u.Target != "" {
			last = "Connecting to " + u.Target + "…"
		}
		if n := len(u.Log); n > 0 {
			last = rpUnStamp.ReplaceAllString(u.Log[n-1], "")
		}
		switch {
		case running:
			w.step.Text = last
			if t, err := time.Parse(time.RFC3339, u.Started); err == nil {
				w.elapsed.Text = MhDur(w.r.Now().Sub(t).Seconds())
			}
		case u.OK:
			w.step.Text, w.elapsed.Text = "Done", ""
		default:
			w.step.Text, w.elapsed.Text = "Stopped", ""
		}
		w.prog.Children[1].Base().Hidden = !running
		w.logBox.set(u.Log)
		w.logBox.box.Hidden = len(u.Log) == 0
	}
	w.res.Children = nil
	w.res.Hidden = !done && !(u != nil && u.Say != "")
	if u != nil && !running && (u.OK || u.Say != "") {
		if u.OK {
			t := "The agent was removed from " + w.name + " and taken off the list. Its jobs stopped; the copies on receivers were left as they are."
			if u.Leftover {
				t = "The agent was removed from " + w.name + " and taken off the list. Its program folder could not be deleted yet; Windows removes it once nothing holds it open."
			}
			w.res.Children = append(w.res.Children, rdyText(t, ui.ToneGood))
		} else {
			say := u.Say
			if say == "" {
				say = "The agent was not removed."
			}
			if u.Do != "" {
				say += " " + u.Do
			}
			w.res.Children = append(w.res.Children, rcProblem(say))
			acts := ui.HBox(8)
			fix := func(label string, primary bool, run func()) {
				var b *ui.Button
				if primary {
					b = ui.PrimaryButton(label, run)
				} else {
					b = ui.SecondaryButton(label, "", run)
				}
				acts.Children = append(acts.Children, b)
			}
			if u.Fix != "forget" {
				fix("Try again", u.Fix != "account", func() { w.reset(); w.start() })
			}
			if u.Fix == "account" || u.Fix == "retry" {
				fix("Use a different account", u.Fix == "account", func() {
					w.reset()
					w.sign.current, w.sign.picked = false, true
					w.sign.apply()
					w.sync()
				})
			}
			fix("Remove from list only", u.Fix == "forget", w.forget)
			w.res.Children = append(w.res.Children, acts)
			if u.Details != "" {
				det := u.Details
				w.res.Children = append(w.res.Children, ui.NewLinkButton("Details", func() { openDetails(w.r.ctx, "Details", det) }))
			}
		}
	}
	ended := u != nil && (u.OK || u.Say != "")
	w.goB.Hidden = running || ended
	w.stopB.Hidden = !running
	w.forgetB.Hidden = running || ended
	w.cancelB.Text = "Cancel"
	if u != nil && u.OK {
		w.cancelB.Text = "Close"
	}
	w.sync()
}

// reset is rpUnReset.
func (w *unWin) reset() {
	w.local = nil
	if w.r.state != nil && w.r.state.Uninstall != nil && !w.r.state.Uninstall.Running {
		w.r.state.Uninstall = nil
	}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		_ = w.r.api.Post(ctx, "/api/repl/agent", map[string]any{"action": "clear-uninstall"}, nil)
	}()
	w.render()
}

// forget is rpUnForget.
func (w *unWin) forget() {
	ask, text := w.r.askCfm, []string{}
	if say := w.r.rpOpenCut(w.id); say != "" {
		ask, text = w.r.ask, []string{say}
	}
	ask("Remove from list only", append(text, "The agent keeps running on "+w.name+". Add it again with its key to manage it."), "Remove from list", false, func() {
		go func() {
			ctx, c := context.WithTimeout(context.Background(), time.Minute)
			defer c()
			err := w.r.api.Post(ctx, "/api/repl/agent", map[string]any{"action": "forget", "id": w.id}, nil)
			w.r.onUI(func() {
				if err != nil {
					w.why.Text = err.Error()
					w.r.relayout()
					return
				}
				w.close()
				w.r.setNote("Removed "+w.name+" from the list. The agent keeps running there.", false)
				go w.r.load()
			})
		}()
	})
}
