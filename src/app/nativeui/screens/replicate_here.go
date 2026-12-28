package screens

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// This computer's role (#rpHereForm, rpHereOpen, rpHereRenderBar and
// rpHereStart, rule 123): what this computer is now (source agent, target
// service, Hyper-V host), Install the agent here with its port and the tick
// box (rule 55), the install's progress, and the server, certificate
// thumbprint and agent key to add it on a console, each with Copy and Copy
// all. Set up as target receiver opens Receive and send disks.

// hereResult is POST /api/repl/agent install-here's answer, or its refusal.
type hereResult struct {
	OK         bool   `json:"ok"`
	Computer   string `json:"computer"`
	Server     string `json:"server"`
	Thumbprint string `json:"thumbprint"`
	Key        string `json:"key"`
	Say        string `json:"say"`
	Do         string `json:"do"`
	Details    string `json:"details"`
	Fix        *struct {
		Label  string `json:"label"`
		Action string `json:"action"`
	} `json:"fix"`
}

type hereWin struct {
	r       *Replicate
	d       *ui.Drawer
	closeFn func()
	closed  bool
	busy    bool
	started time.Time
	result  *hereResult

	statusText, statusMeta *ui.Label
	statusCard             *ui.Box
	intro, again           *ui.Label
	port                   *ui.TextField
	tick                   *ui.ConfirmTick
	setup                  *ui.Box
	progress               *ui.Box
	elapsed                *ui.Label
	res                    *ui.Box
	recv                   *ui.Button
	why                    *ui.Label
	cancel, copyAll, goB   *ui.Button
}

func (r *Replicate) hereName() string {
	if r.state != nil && r.state.Computer != "" {
		return r.state.Computer
	}
	if c := r.localInfo().Computer; c != "" {
		return c
	}
	return "this server"
}

// OpenHere opens This computer's role (the role chip, Set up this
// computer…).
func (r *Replicate) OpenHere() {
	if r.ctx == nil {
		return
	}
	if r.here != nil && !r.here.closed {
		return
	}
	w := &hereWin{r: r}
	r.here = w
	name := r.hereName()
	w.statusText = least(ui.Text("", 13, ui.WeightSemibold, ui.ToneText), 11.5)
	w.statusText.Wrap = true
	w.statusMeta = formHelp("")
	w.statusCard = ui.VBox(4, w.statusText, w.statusMeta)

	w.intro = formHelp("Installs the replication agent on " + name + " as the service Server Inventory and Migration Manager Replication Agent, starts it and opens its port in Windows Firewall. Nothing is installed anywhere else. You then get the server name, certificate thumbprint and agent key to add it in a console.")
	w.again = ui.Text("", 12, ui.WeightNormal, ui.ToneWarn)
	w.again.Wrap = true
	w.port = formInput("44390", 0)
	w.port.OnChange = func(string) { w.sync() }
	w.tick = typedAs(ui.NewConfirmTick("I understand the replication agent service is installed on "+name, func(bool) { w.sync() }), name, "Type this server's name to confirm")
	w.setup = ui.VBox(10, w.again, formField("Port (empty for 44390)", w.port), w.tick)
	w.elapsed = formHelp("")
	bar := &busyBar{}
	w.progress = ui.VBox(6, ui.HBox(8, ui.Text("Installing the agent service on this server…", 12.5, ui.WeightSemibold, ui.ToneText), w.elapsed), bar)
	w.progress.Hidden = true
	w.res = ui.VBox(8)
	src := ui.VBox(8, tipText("Use as a source server (sending)", 12.5, 11.5, ui.WeightBold, "#101828"), w.intro, w.setup, w.progress, w.res)

	w.recv = ui.SecondaryButton("Set up as target receiver", "", func() {
		w.closeFn()
		if r.OpenTool != nil {
			r.OpenTool("diskcopy")
		}
	})
	tgt := ui.VBox(8, tipText("Use as a target server (receiving)", 12.5, 11.5, ui.WeightBold, "#101828"),
		formHelp("Receive disk and drive copies from source servers, run live cutovers, or boot copies here. Configure the target receiver folder, port, and pairing details in Receive and send disks."),
		ui.HBox(0, w.recv, ui.Spacer()))
	sect := func(b *ui.Box) *ui.Box {
		b.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Themed(ui.Hex("#f8f9fb"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill), BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 8, Right: 9.4, Bottom: 8, Left: 9.4}}
		}
		return b
	}
	body := ui.VBox(12, w.statusCard, sect(src), sect(tgt))

	w.why = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.why.Wrap, w.why.Shrink = true, true
	w.cancel = ui.SecondaryButton("Cancel", "", func() { w.closeFn() })
	w.copyAll = ui.SecondaryButton("Copy all", "", w.doCopyAll)
	w.copyAll.Base().Hidden = true
	w.goB = ui.PrimaryButton("Install the agent", w.start)
	w.d = ui.NewDrawer("This computer’s role — "+name, body, w.cancel, w.copyAll, w.goB).Cross(false)
	w.d.Fields = ui.RowFields
	w.d.TitleSize, w.d.TitleMin = 15, 13.5
	w.d.Width = 520
	w.d.SetFootLead(ui.Spacer(), w.why)
	w.d.OnClose = func() {
		w.closed = true
		if r.here == w {
			r.here = nil
		}
	}
	h := r.hereInfo()
	if h.Port != 0 && h.Port != 44390 {
		w.port.SetValue(strconv.Itoa(h.Port))
	}
	w.closeFn = w.d.Open(r.ctx)
	w.render()
	if r.state == nil {
		go r.load()
	}
}

func (r *Replicate) hereInfo() (h struct {
	Installed bool `json:"installed"`
	Running   bool `json:"running"`
	Port      int  `json:"port"`
}) {
	if r.state != nil {
		h = r.state.Here
	}
	return h
}

// renderBar is rpHereRenderBar: the role card and the subtitle.
func (w *hereWin) renderBar() {
	r := w.r
	h, loc, name := r.hereInfo(), r.localInfo(), r.hereName()
	recvOn, hv := loc.Running, loc.HyperV
	tone, sub := "", "No agent installed"
	switch {
	case h.Installed && h.Running && recvOn:
		tone, sub = "good", "Source & target"
	case h.Installed && h.Running:
		tone, sub = "good", "Source agent"
	case h.Installed:
		tone, sub = "warning", "Agent stopped"
	case recvOn:
		tone, sub = "info", "Target service"
	case hv:
		sub = "Hyper-V host"
	}
	w.d.SetSub(name + " · " + sub)
	t := "This server, " + name + ": "
	switch {
	case h.Installed && h.Running:
		t += "the agent runs here"
		if h.Port != 0 {
			t += " on port " + strconv.Itoa(h.Port)
		}
		t += "."
	case h.Installed:
		t += "the agent is installed here but not running."
	default:
		t += "no agent installed."
	}
	w.statusText.Text = t
	var bits []string
	if recvOn {
		b := "Target service running"
		if loc.Port != 0 {
			b += " on port " + strconv.Itoa(loc.Port)
		}
		if loc.Folder != "" {
			b += " · " + loc.Folder
		}
		bits = append(bits, b)
	}
	if hv {
		bits = append(bits, "Hyper-V host")
	}
	w.statusMeta.Text = strings.Join(bits, " · ")
	w.statusMeta.Hidden = len(bits) == 0
	cols := map[string][2]ui.Color{"good": {ui.Hex("#e9f6ee"), ui.Hex("#a7d8b8")}, "warning": {ui.Hex("#fff9ea"), ui.Hex("#f0cf8a")}, "info": {ui.Hex("#eff6ff"), ui.Hex("#b7cbef")}}
	c, ok := cols[tone]
	w.statusCard.StyleFn = func(x *ui.Ctx) ui.Style {
		s := ui.Style{Background: x.Theme.Surface2, Border: x.Theme.Line, BorderW: 1, Radius: 8, Padding: ui.Uniform(12)}
		if ok {
			s.Background, s.Border = x.Theme.Themed(c[0], ui.TwinFill), x.Theme.Themed(c[1], ui.TwinFill)
		}
		return s
	}
	w.goB.Text = "Install the agent"
	if h.Installed {
		w.goB.Text = "Install the agent again"
		w.again.Text = "The agent is already installed here. Installing again gives it a new key: a console that already added " + name + " must add it again with the new key."
	}
	w.again.Hidden = !h.Installed
	w.recv.Text = "Set up as target receiver"
	if recvOn {
		w.recv.Text = "Manage target receiver"
	}
}

// portValue is rpHerePortValue: 0 empty, -1 not a number.
func (w *hereWin) portValue() int {
	v := strings.TrimSpace(w.port.Value)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// whyOff is rpHereWhy.
func (w *hereWin) whyOff() string {
	if w.busy {
		return "Installing now."
	}
	if w.result != nil && w.result.OK {
		return ""
	}
	if p := w.portValue(); p != 0 && (p < 1024 || p > 65535) {
		return "Type a port from 1024 to 65535, or leave it empty for 44390."
	}
	if !w.tick.Checked {
		return "Tick the box to confirm."
	}
	return ""
}

func (w *hereWin) sync() {
	why := w.whyOff()
	w.goB.Disabled = why != ""
	w.goB.Tooltip = why
	if !w.busy && !strings.HasPrefix(w.why.Text, "Copied") {
		w.why.Text = why
	}
	if w.busy {
		w.why.Text = ""
	}
	w.r.relayout()
}

// render is rpHereRender.
func (w *hereWin) render() {
	if w.closed {
		return
	}
	w.renderBar()
	res := w.result
	done := res != nil && res.OK
	w.setup.Hidden = w.busy || done
	w.progress.Hidden = !w.busy
	w.goB.Base().Hidden = done
	w.copyAll.Base().Hidden = !done
	w.cancel.Text = "Cancel"
	if done {
		w.cancel.Text = "Close"
	}
	w.res.Children = nil
	switch {
	case done:
		w.res.Children = append(w.res.Children, ui.Text("The agent is installed and running on "+res.Computer+".", 12.5, ui.WeightSemibold, ui.ToneGood))
		var facts []defRow
		for _, f := range [][3]string{{"Server", res.Server, "server"}, {"Certificate thumbprint", res.Thumbprint, "thumbprint"}, {"Agent key", res.Key, "agent key"}} {
			f := f
			val := ui.Text(f[1], 12.5, ui.WeightNormal, ui.ToneText)
			val.Wrap, val.Mono = true, true
			dt := ui.Text(f[0], 12.5, ui.WeightSemibold, ui.ToneText)
			dt.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText) }
			row := ui.HBox(8, grow(val), newDxCopy(f[1], f[2]))
			row.Align = ui.AlignCenter
			facts = append(facts, defRow{dt, row})
		}
		g := newDefGrid(8, 6, facts...)
		g.Center = true
		w.res.Children = append(w.res.Children, g)
		w.res.Children = append(w.res.Children, formHelp("On a console, open Replicate servers, click Add a server (Source server), open Or add an agent by its key, and paste with Copy all into Server: all three fields fill in. The key is shown only now."))
	case res != nil:
		kids := []ui.Widget{ui.Text(res.Say, 12.5, ui.WeightSemibold, ui.ToneBad)}
		if res.Do != "" {
			kids = append(kids, formHelp(res.Do))
		}
		if res.Fix != nil && res.Fix.Action == "retry" {
			lbl := res.Fix.Label
			if lbl == "" {
				lbl = "Try again"
			}
			kids = append(kids, ui.HBox(0, ui.SecondaryButton(lbl, "", func() { w.result = nil; w.render(); w.start() }), ui.Spacer()))
		}
		if res.Details != "" {
			det := res.Details
			kids = append(kids, ui.HBox(0, ui.NewLinkButton("Details", func() {
				t := ui.Text(det, 12, ui.WeightNormal, ui.ToneText)
				t.Wrap, t.Mono = true, true
				var c func()
				d := ui.NewDrawer("Details", ui.VBox(8, t), ui.SecondaryButton("Close", "", func() { c() }))
				d.Width = 480
				c = d.Open(w.r.ctx)
			}), ui.Spacer()))
		}
		w.res.Children = kids
	}
	w.sync()
}

func (w *hereWin) copy(text, said string) {
	x := w.r.ctx
	if x != nil && x.Host != nil && x.Host.SetClipboardText(text) {
		w.why.Text = said
	} else {
		w.why.Text = "Could not copy. Select the text and press Ctrl+C."
	}
	w.r.relayout()
}

func (w *hereWin) doCopyAll() {
	r := w.result
	if r == nil || !r.OK {
		return
	}
	w.copy("Server: "+r.Server+"\r\nCertificate thumbprint: "+r.Thumbprint+"\r\nAgent key: "+r.Key, "Copied. Paste it into Server under Add a server → Source server.")
}

// start is rpHereStart: one question, then install-here.
func (w *hereWin) start() {
	if w.whyOff() != "" {
		w.sync()
		return
	}
	r := w.r
	name := r.hereName()
	body := map[string]any{"action": "install-here"}
	if p := w.portValue(); p > 0 {
		body["port"] = p
	}
	r.askCfm("Install the agent on "+name, []string{"The replication agent service is installed and started on " + name + "."}, "Install the agent", false, func() {
		if w.closed {
			return
		}
		w.busy, w.started, w.result = true, r.Now(), nil
		w.render()
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(time.Second):
				}
				r.onUI(func() {
					if w.busy {
						w.elapsed.Text = strconv.Itoa(int(r.Now().Sub(w.started).Seconds())) + " s"
						r.relayout()
					}
				})
			}
		}()
		w.elapsed.Text = "0 s"
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
			defer c()
			var raw json.RawMessage
			err := r.api.Post(ctx, "/api/repl/agent", body, &raw)
			var res hereResult
			if err == nil {
				_ = readJSON(raw, &res)
				res.OK = true
			} else {
				var eb interface{ ErrBody() []byte }
				if errors.As(err, &eb) {
					_ = readJSON(eb.ErrBody(), &res)
				}
				res.OK = false
				if res.Say == "" {
					res.Say, res.Do = "The agent was not installed on this computer.", err.Error()
					res.Fix = &struct {
						Label  string `json:"label"`
						Action string `json:"action"`
					}{"Try again", "retry"}
				}
			}
			close(stop)
			r.onUI(func() {
				w.busy = false
				w.result = &res
				w.render()
			})
			r.load()
		}()
	})
}
