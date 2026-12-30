package screens

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// What every confirmation window does while its request is under way and when
// it is refused (confirmMigrateDialog and msgLine in the page).

// FixTool shows a tool and FixElevate restarts the application as
// administrator, for the button under a refusal; the window sets them.
var (
	FixTool    func(tool string)
	FixElevate func()
	// FixHvAsk opens the window that asks for a Hyper-V host's account (the
	// page's hvask).
	FixHvAsk func(host string)
)

// confirmSending turns a confirmation off while its request is under way:
// its button says what runs, and Cancel, the tick box, Escape and the
// backdrop wait for the answer. The returned func turns it on again.
func confirmSending(d *ui.Drawer, tick *ui.ConfirmTick, run, cancel *ui.Button) func() {
	tip, hold := run.Tooltip, d.Hold
	run.Disabled, cancel.Disabled, tick.Disabled = true, true, true
	run.Tooltip = d.Title + " is running. Wait for its result here."
	cancel.Tooltip = run.Tooltip
	d.Hold = func(func()) bool { return true }
	return func() {
		run.Disabled, cancel.Disabled, tick.Disabled = false, false, false
		run.Tooltip, cancel.Tooltip, d.Hold = tip, "", hold
	}
}

// nameButton gives b another text, seen and read aloud.
func nameButton(b *ui.Button, text string) { b.Text, b.Label = text, text }

// refusalFix is userFix (usermsg.go): the button the engine offers.
type refusalFix struct {
	Label  string `json:"label"`
	Action string `json:"action"`
	Host   string `json:"host"`
	Tool   string `json:"tool"`
	server string
}

// refusalOf is msgParts: a refusal in plain words, its button, and the raw
// text under Details.
func refusalOf(err error) (ui.UserMsg, refusalFix) {
	var data struct {
		Error   string      `json:"error"`
		Say     string      `json:"say"`
		Do      string      `json:"do"`
		Details string      `json:"details"`
		Fix     *refusalFix `json:"fix"`
	}
	var body interface{ ErrBody() []byte }
	if errors.As(err, &body) {
		_ = json.Unmarshal(body.ErrBody(), &data)
	}
	t := strings.TrimSpace
	raw := t(data.Error)
	if raw == "" {
		raw = t(err.Error())
	}
	m := ui.UserMsg{Say: t(data.Say), Do: t(data.Do), Details: t(data.Details)}
	var fix refusalFix
	if data.Fix != nil {
		fix = *data.Fix
	}
	if m.Say == "" {
		long := m.Details
		if long == "" {
			long = raw
		}
		if e := ErrorExplain(raw); e != nil {
			m.Say, m.Do, m.Details = e.Title+".", e.Text, long
			if data.Fix == nil {
				fix = refusalFix{Label: e.FixText, Action: e.Fix}
				if server, ok := strings.CutPrefix(e.Fix, trustFixKind); ok {
					fix.Action, fix.server = "trust", server
				}
			}
		} else if len([]rune(raw)) > 140 {
			m.Say, m.Details = errHead(raw), long
		} else {
			m.Say = raw
		}
	}
	switch fix.Action {
	case "trust", "hvconnect":
	case "hvask":
		if FixHvAsk == nil {
			fix.Label = ""
		}
	case "tool":
		if FixTool == nil {
			fix.Label = ""
		}
	case "elevate":
		if FixElevate == nil {
			fix.Label = ""
		}
	default: // the page has no way of its own for it either
		fix.Label = ""
	}
	m.Fix = fix.Label
	return m, fix
}

// refusalLine is #migrateDialogError: a refusal under a confirmation, with
// the button that puts it right.
type refusalLine struct {
	ui.Box
	x     *ui.Ctx
	api   API
	onUI  func(func())
	close func() // closes the window once a fix leads elsewhere
}

func newRefusalLine(x *ui.Ctx, api API, onUI func(func()), closeWin func()) *refusalLine {
	r := &refusalLine{x: x, api: api, onUI: onUI, close: closeWin}
	r.Axis, r.Align, r.Hidden = ui.AxisColumn, ui.AlignStretch, true
	return r
}

// redraw lays the window out for what changed in the line.
func (r *refusalLine) redraw() {
	if r.x != nil && r.x.UI != nil {
		r.x.UI.Layout()
	}
}

// Clear takes the refusal away.
func (r *refusalLine) Clear() { r.Hidden, r.Children = true, nil }

// Show says why the request was refused.
func (r *refusalLine) Show(err error) {
	m, fix := refusalOf(err)
	r.Hidden = false
	if fix.server != "" {
		if said := trustSaid(trustFixKind + fix.server); said != "" {
			r.Children = []ui.Widget{trustDone(said)}
			return
		}
	}
	line := ui.NewMsgLine(m)
	r.Children = []ui.Widget{line}
	line.OnFix = func(done func(string)) {
		switch fix.Action {
		case "tool":
			tool := fix.Tool
			if tool == "" {
				tool = "environment"
			}
			done("")
			r.close()
			FixTool(tool)
		case "hvask":
			done("")
			r.close()
			FixHvAsk(fix.Host)
		case "elevate":
			done("")
			FixElevate()
		case "trust":
			done("") // the question can be closed without an answer
			askTrust(r.x, r.api, r.onUI, fix.server, func(text string, bad bool) {
				if bad {
					done(text)
				} else {
					r.Children = []ui.Widget{trustDone(text)}
				}
				r.redraw()
			})
		case "hvconnect":
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				err := r.api.Post(ctx, "/api/hvremote/connect", map[string]any{"host": fix.Host, "user": "", "password": ""}, nil)
				r.onUI(func() {
					if err != nil {
						done(err.Error())
					} else {
						done("Connecting to " + fix.Host + " with your current Windows sign-in. Try again once it is connected.")
					}
					r.redraw()
				})
			}()
		}
	}
}
