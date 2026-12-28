package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The page's .log-line- colors and .log-empty.
var (
	logWarnInk  = ui.Hex("#f1cf77")
	logErrorInk = ui.Hex("#ff9a9a")
	logGoodInk  = ui.Hex("#89d8ad")
	logEmptyInk = ui.Hex("#9dacbf")
)

// logLineInk colors a log's line by its [ERROR], [WARN] or [OK] mark.
func logLineInk(line string) ui.Color {
	u := strings.ToUpper(line)
	switch {
	case strings.Contains(u, "[ERROR]"):
		return logErrorInk
	case strings.Contains(u, "[WARN"):
		return logWarnInk
	case strings.Contains(u, "[OK]"):
		return logGoodInk
	}
	return ui.Color{}
}

// logPane is a log with the page's bar under it (logToolsFor): Copy all,
// Save as… and what came of them. Every log the app shows has both, except
// the windows with their own.
type logPane struct {
	name  string
	api   API
	ctx   func() *ui.Ctx
	onUI  func(func())
	text  *ui.TextArea
	say   *ui.Label
	saveB *ui.Button
	box   *ui.Box
	bar   *ui.Box
	// empty is what the log says while it has no lines.
	empty string
	light bool
	// source, when set, is the text the bar copies and saves in place of
	// this pane's own.
	source func() string
}

// newLogPane makes the dark .log-view called name.
func newLogPane(name string, api API, ctx func() *ui.Ctx, onUI func(func())) *logPane {
	p := &logPane{name: name, api: api, ctx: ctx, onUI: onUI, empty: "Nothing logged yet."}
	p.text = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, FzMin: 10.5, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk}
	p.text.Label = name
	p.text.LineInk = func(line string) ui.Color {
		if line == p.empty || strings.HasSuffix(line, " messages yet.") {
			return logEmptyInk
		}
		return logLineInk(line)
	}
	p.say = bodyText("", 12, ui.WeightNormal, "#516072")
	p.say.Hidden = true
	small := func(text string, fn func()) *ui.Button {
		b := ui.SecondaryButton(text, "", fn)
		b.FontSize, b.PadX, b.Height, b.ExactHeight = 10.5, 9, 20, true
		return b
	}
	p.saveB = small("Save as…", p.save)
	p.bar = ui.HBox(8, small("Copy all", p.copyAll), p.saveB, p.say)
	p.bar.Wrap, p.bar.RowGap, p.bar.Align = true, 4, ui.AlignCenter
	p.box = ui.VBox(4, p.text, p.bar)
	return p
}

// lightLogPane is the page's .rp-log: a light box as tall as its text, up
// to 180 px.
func lightLogPane(name string, api API, ctx func() *ui.Ctx, onUI func(func())) *logPane {
	p := newLogPane(name, api, ctx, onUI)
	p.light = true
	p.text.FontSize, p.text.FzMin = 11, 11
	p.text.LineInk = nil
	p.text.Pad = &ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 8}
	p.text.MinH, p.text.MaxH = 30, 180
	return p
}

// set shows lines and keeps the newest in view; without a change it leaves
// the reader's place alone.
func (p *logPane) set(lines []string) {
	if p.light {
		th := ui.Light
		if x := p.ctx(); x != nil {
			th = x.Theme
		}
		p.text.Fill, p.text.Line, p.text.Ink = th.Themed(ui.Hex("#f7f9fc"), ui.TwinFill), th.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), th.Themed(ui.Hex("#23334b"), ui.TwinText)
	}
	v := strings.Join(lines, "\n")
	if v == "" {
		v = p.empty
	}
	if v == p.text.Value {
		return
	}
	p.text.SetValue(v)
	p.text.CaretToEnd()
}

func (p *logPane) status(s string) {
	p.say.Text, p.say.Hidden = s, s == ""
	if x := p.ctx(); x != nil && x.UI != nil {
		x.UI.Layout()
		x.Invalidate()
	}
}

// words is what the bar copies and saves.
func (p *logPane) words() string {
	if p.source != nil {
		return strings.TrimSpace(p.source())
	}
	return strings.TrimSpace(p.text.Value)
}

func (p *logPane) copyAll() {
	t := p.words()
	if t == "" || t == p.empty {
		p.status("Nothing to copy yet.")
		return
	}
	x := p.ctx()
	if x == nil || x.Host == nil || !x.Host.SetClipboardText(strings.Replace(t, "\n", "\r\n", -1)) {
		p.status("Copying was refused. Select the lines and press Ctrl+C.")
		return
	}
	p.status("Copied " + plural(strings.Count(t, "\n")+1, "line") + ".")
}

func (p *logPane) save() {
	t := p.words()
	if t == "" || t == p.empty {
		p.status("Nothing to save yet.")
		return
	}
	p.saveB.Disabled = true
	p.status("Choose where to save it…")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Path      string `json:"path"`
			Cancelled bool   `json:"cancelled"`
		}
		err := p.api.Post(ctx, "/api/savetext", map[string]any{"name": p.name, "text": t}, &out)
		p.onUI(func() {
			p.saveB.Disabled = false
			switch {
			case err != nil:
				p.status(err.Error())
			case out.Cancelled:
				p.status("")
			default:
				p.status("Saved to " + firstNonEmpty(out.Path, "the file you chose") + ".")
			}
		})
	}()
}

// logDrawer is a log's own right-side drawer (details.migrate-log-block,
// rule 330): the log at the drawer's height with its bar under it.
type logDrawer struct {
	*logPane
	d *ui.Drawer
}

// openLogDrawer opens the drawer called title; lines is what it shows now,
// and closed runs when it goes.
func openLogDrawer(x *ui.Ctx, title string, api API, onUI func(func()), lines []string, closed func()) *logDrawer {
	w := &logDrawer{logPane: newLogPane(title, api, func() *ui.Ctx { return x }, onUI)}
	w.text.MinH, w.text.Grow = 120, 1
	w.box.Grow = 1
	w.set(lines)
	w.d = ui.NewDrawer(title, w.box)
	w.d.Kind, w.d.Stay, w.d.PaneW, w.d.Fill, w.d.FillMin = ui.DrawerFold, true, 560, true, 160
	w.d.OnClose = closed
	w.d.Open(x)
	return w
}

// openFoldLog is a log in an ordinary fold (.sq-log): a 600 px drawer with
// the log as tall as its lines.
func openFoldLog(x *ui.Ctx, title string, api API, onUI func(func()), lines []string, closed func()) *logDrawer {
	w := &logDrawer{logPane: newLogPane(title, api, func() *ui.Ctx { return x }, onUI)}
	w.text.MinH, w.text.MaxH = 78, 6000
	w.set(lines)
	w.d = ui.NewDrawer(title, w.box)
	w.d.Kind = ui.DrawerFold
	w.d.OnClose = closed
	w.d.Open(x)
	return w
}
