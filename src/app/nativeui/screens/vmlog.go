package screens

import (
	"context"
	"net/url"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A VM's own log (vmlog.go, the page's #vmLogDialog): every copy round,
// cutover, test and fix-up step, kept on this computer, with its recent
// actions. It reads GET /api/vmlog?vm= every 3 s while open.

// VMLogAction is one of the log's recent actions (vmactions.go).
type VMLogAction struct {
	At     string `json:"at"`
	Action string `json:"action"`
	Where  string `json:"where"`
	By     string `json:"by"`
	Result string `json:"result"`
	Text   string `json:"text"`
}

// VMLogRead is GET /api/vmlog.
type VMLogRead struct {
	Text    string        `json:"text"`
	Path    string        `json:"path"`
	Exists  bool          `json:"exists"`
	Actions []VMLogAction `json:"actions"`
}

// VMLogWindow is the open log.
type VMLogWindow struct {
	j      *Jobs
	name   string
	d      *ui.Drawer
	text   *ui.TextArea
	path   *ui.Label
	status *ui.Label
	follow *ui.Checkbox
	fold   *foldHere
	acts   *ui.LinkButton
	list   []VMLogAction
	loaded bool
	last   string
	closed bool
	stop   chan struct{}
	close  func()
}

var (
	logFill = ui.Hex("#111827")
	logLine = ui.Hex("#202a3b")
	logInk  = ui.Hex("#d2d9e5")
)

// openVMLog is openVmLog.
func (j *Jobs) openVMLog(name string) *VMLogWindow {
	if j.ctx == nil {
		return nil
	}
	w := &VMLogWindow{j: j, name: name, stop: make(chan struct{})}
	w.text = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, FzMin: 10.5, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk, Value: "Loading…"}
	w.text.MinH, w.text.Rows = 180, 26
	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.path = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.path.Wrap = true
	copyB := ui.SecondaryButton("Copy all", "", w.copyAll)
	save := ui.SecondaryButton("Save as…", "", w.save)
	folder := ui.SecondaryButton("Open log folder", "", func() { j.postThen("/api/open", map[string]any{"kind": "vmlogfolder"}) })
	w.follow = ui.NewCheckbox("Follow new lines", true, func(on bool) {
		if on {
			w.text.CaretToEnd()
			j.relayout()
		}
	})
	bar := ui.HBox(8, copyB, save, folder, w.follow, w.status)
	bar.Wrap, bar.RowGap, bar.Align = true, 8, ui.AlignCenter
	fold := newFoldHere("Recent actions", 12.5, true, "#334156", 8, j.relayout)
	fold.fill = w.drawActions
	w.fold, w.acts = fold, fold.link
	kids := []ui.Widget{bar, w.path}
	if name != "" {
		kids = append(kids, noteFrame(fold.box))
	}
	kids = append(kids, w.text)
	title := "Log"
	if name != "" {
		title = "Log: " + name
	}
	w.d = ui.NewDrawer(title, ui.VBox(8, kids...))
	w.d.Width = 1100
	w.d.OnClose = func() {
		if !w.closed {
			w.closed = true
			close(w.stop)
		}
	}
	w.close = w.d.Open(j.ctx)
	j.logWin = w
	w.load()
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				w.load()
			}
		}
	}()
	return w
}

func (w *VMLogWindow) setStatus(s string) {
	w.status.Text = s
	w.j.relayout()
}

// load is vmLogLoad.
func (w *VMLogWindow) load() {
	api, name := w.j.api, w.name
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
		defer c()
		path := "/api/vmlog"
		if name != "" {
			path += "?vm=" + url.QueryEscape(name)
		}
		var rd VMLogRead
		err := api.Get(ctx, path, &rd)
		w.j.onUI(func() {
			if w.closed {
				return
			}
			if err != nil {
				w.status.Text = err.Error()
				if !w.loaded {
					w.text.Value = "The log could not be read: " + err.Error()
				}
				w.j.relayout()
				return
			}
			w.path.Text = rd.Path
			w.setActions(rd.Actions)
			text := rd.Text
			if text == "" && !rd.Exists {
				n := name
				if n == "" {
					n = "VMware"
				}
				text = "Nothing has been logged for " + n + " yet. Lines appear here as soon as it is copied, cut over, tested or fixed up."
			}
			if text != w.last || !w.loaded {
				atEnd := w.text.AtEnd(w.j.ctx)
				w.last = text
				if w.follow.Checked && (atEnd || !w.loaded) {
					w.text.SetValue(text)
				} else {
					w.text.Value = text
				}
				w.loaded = true
			}
			w.j.relayout()
		})
	}()
}

// noteFrame is .nw-advanced: a fold in its own pale card.
func noteFrame(w ui.Widget) *ui.Box {
	b := ui.VBox(0, w)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), Padding: ui.Insets{Top: 7, Right: 11, Bottom: 7, Left: 11}}
	}
	return b
}

// setActions is vmLogActions.
func (w *VMLogWindow) setActions(list []VMLogAction) {
	w.list = list
	failed := 0
	for _, a := range list {
		if a.Result == "failed" {
			failed++
		}
	}
	t := "Recent actions (" + formatCount(len(list))
	if failed > 0 {
		t += ", " + formatCount(failed) + " failed"
	}
	w.acts.Text = t + ")"
	if w.fold.open() {
		w.drawActions()
	}
}

var vlResult = map[string]string{"done": "Done", "failed": "Failed", "started": "Started"}
var vlResultInk = map[string]string{"done": "#1f6a3a", "failed": "#9b2c22", "started": "#1f4fa8"}

// drawActions fills the recent actions table.
func (w *VMLogWindow) drawActions() {
	cell := func(s string, wd float64, wrap bool) *ui.Label {
		l := ui.Text(s, 12, ui.WeightNormal, ui.ToneText)
		l.Wrap = wrap
		if wd > 0 {
			l.Base().FixedW = wd
		} else {
			l.Base().Grow = 1
		}
		return l
	}
	line := func(r *ui.Box) *ui.Box {
		r.Align = ui.AlignStart
		r.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Top: 3, Right: 6, Bottom: 3, Left: 6}, Border: x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(false, false, true, false)}
		}
		return r
	}
	head := func(s string, wd float64) *ui.Label {
		l := cell(s, wd, false)
		l.Weight, l.Tone = ui.WeightSemibold, ui.ToneMuted
		return l
	}
	rows := []ui.Widget{line(ui.HBox(12, head("When", 150), head("Action", 200), head("By", 140), head("Result", 70), head("Details", 0)))}
	if len(w.list) == 0 {
		rows = append(rows, line(ui.HBox(0, cell("None recorded yet: Sync now, tests, cutovers, rollbacks and fix-ups appear here.", 0, true))))
	}
	now := w.j.Now()
	for _, a := range w.list {
		act := a.Action
		if a.Where != "" {
			act += " (" + a.Where + ")"
		}
		res := cell(vlResult[a.Result], 70, false)
		if res.Text == "" {
			res.Text = a.Result
		}
		if ink, ok := vlResultInk[a.Result]; ok {
			c := ui.Hex(ink)
			res.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
			if a.Result == "failed" {
				res.Weight = ui.WeightSemibold
			}
		}
		rows = append(rows, line(ui.HBox(12, cell(FmtWhen(a.At, now, false), 150, false), cell(act, 200, true), cell(a.By, 140, true), res, cell(a.Text, 0, true))))
	}
	w.fold.body.Children = []ui.Widget{newCapBox(0.3, ui.VBox(0, rows...))}
}

// copyAll is vmLogCopy.
func (w *VMLogWindow) copyAll() {
	text := w.text.Value
	n := 0
	for _, l := range strings.Split(text, "\n") {
		if l != "" {
			n++
		}
	}
	if w.j.ctx.Host != nil && w.j.ctx.Host.SetClipboardText(strings.ReplaceAll(text, "\n", "\r\n")) {
		w.setStatus("Copied " + formatCount(n) + " lines.")
		return
	}
	w.setStatus("Could not copy: select the text and press Ctrl+C.")
}

// save is vmLogSave: the app asks where and writes a copy.
func (w *VMLogWindow) save() {
	w.setStatus("Choose where to save it…")
	api, name := w.j.api, w.name
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
		defer c()
		var out struct {
			Path      string `json:"path"`
			Cancelled bool   `json:"cancelled"`
		}
		err := api.Post(ctx, "/api/vmlog", map[string]any{"vm": name}, &out)
		w.j.onUI(func() {
			switch {
			case err != nil:
				w.setStatus(err.Error())
			case out.Cancelled:
				w.setStatus("")
			default:
				w.setStatus("Saved to " + out.Path)
			}
		})
	}()
}

func hasNewConsole(r JobRow) bool {
	for _, c := range r.Consoles {
		if c.Label == "New VM" {
			return true
		}
	}
	return false
}

// vmTasks is vaFor for a Jobs row (rule 165): the VM's consoles, its log,
// Roll back and the other views that show it. The consoles and the other
// views open in their native tools.
func (j *Jobs) vmTasks(r JobRow) []paneTask {
	var out []paneTask
	add := func(group, text, tip string, data any, run func()) {
		out = append(out, paneTask{Task: &ui.Task{Text: text, Tooltip: tip, OnClick: run, Data: data}, group: group, order: 50})
	}
	console := func(label, say string, t ConsoleTarget) {
		add("This VM", label+" console", say, t, func() { j.Consoles().Open(j.ctx, t) })
	}
	p, v := j.planVM(r)
	name := r.Name
	if v != nil && v.Name != "" {
		name = v.Name
	}
	host := planHost(p)
	rb := j.after.rbFor(name)
	inv := ""
	if j.InventoryID != nil {
		moved := ""
		if rb != nil {
			moved = rb.Source.ID
		}
		inv = j.InventoryID(r.VM, name, moved)
	}
	if v != nil && j.SourceConsole != nil && inv != "" {
		if t, why, ok := j.SourceConsole(inv); ok {
			say := why
			if say == "" {
				say = "Open the console of " + name + " (" + cnPlatformName(t.Platform) + ") in this application: keyboard, Ctrl+Alt+Del, paste as typing and files where the platform allows."
			}
			console("Source", say, t)
			out[len(out)-1].Disabled = why != ""
		}
	}
	for _, c := range r.Consoles {
		// A plan VM has the page's own names for its consoles (vaFor).
		if c.FindPlan != "" || v != nil {
			continue
		}
		console(c.Label, "Open the console of "+c.Target.Name+" ("+cnPlatformName(c.Target.Platform)+") in this application: keyboard, Ctrl+Alt+Del, paste as typing and files where the platform allows.", c.Target)
	}
	if v == nil && rb != nil && rb.New.ID != "" && rb.New.Kind != "platform" && (r.Kind == "move" || r.Kind == "vm") {
		t := ConsoleTarget{Platform: "hyperv", ID: rb.New.ID, Name: rb.New.Name, Host: rb.New.Host}
		if t.Name == "" {
			t.Name = name
		}
		if !hasNewConsole(r) {
			console("New VM", "Open the console of "+t.Name+" (Hyper-V) in this application: keyboard, Ctrl+Alt+Del, paste as typing and files where the platform allows.", t)
		}
	}
	if v != nil && v.HyperVID != "" {
		console("New VM", "Open the console of "+name+" (Hyper-V) in this application: keyboard, Ctrl+Alt+Del, paste as typing and files where the platform allows.", ConsoleTarget{Platform: "hyperv", ID: v.HyperVID, Name: name, Host: host})
	}
	if v != nil && v.Test != nil && v.Test.Name != "" {
		planID, vmID, test := p.ID, v.ID, v.Test.Name
		where := host
		if where == "" {
			where = "this host"
		}
		add("This VM", "Test VM console", "Open the console of the test VM "+test+" on "+where+" in this application.", nil, func() { j.openTestConsole(planID, vmID, test, host) })
	}
	if r.Kind != "plan" && r.Kind != "move" && r.Kind != "vm" {
		return out
	}
	if name != "" {
		add(nextStep, "Log", "Opens "+name+"'s own log: every copy round, cutover, test and fix-up step, kept on this computer", nil, func() { j.openVMLog(name) })
	}
	if rb != nil {
		id := rb.ID
		if rb.State != "done" && rb.State != "running" && (v == nil || !v.isHalfBack()) {
			add("This VM", rbLabel(rb), "Turn the new VM off and start the original "+rb.Source.Name+" again", nil, func() { j.openRollback(id) })
		}
		if j.OpenRollback != nil {
			add("This VM", "Open in Roll back", "Shows how "+name+" was cut over and how to roll it back", nil, func() { j.OpenRollback(id) })
		}
	}
	if vm := inv; j.ReadServer != nil && vm != "" && j.CanReadServer != nil && j.CanReadServer(vm) {
		add("This VM", "Read this server", "Reads the inventory of "+name+" through PowerShell remoting, as This server does, in Other servers", nil, func() { j.ReadServer(vm) })
	}
	if j.OpenInDiscovery != nil && inv != "" {
		add("This VM", "Open in Discovery", "Shows "+name+" in the inventory read in Discovery", nil, func() { j.OpenInDiscovery(inv, "") })
	}
	return out
}
