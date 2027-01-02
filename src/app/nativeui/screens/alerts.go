package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// AlertFix is one card of the drawer's "Needs you" list (sdFixesRender):
// a server that needs a person, its stage, why, and its fix.
type AlertFix struct {
	Key, Name, Stage, Text string
	// FixText and Fix are the row's own fix (dpFixButton); without one the
	// card offers Open details….
	FixText string
	Fix     func()
	// Show picks the server in its list, behind the drawer.
	Show func()
	// Open shows the server in its list, for Open details….
	Open func()
	// Check reads the state again now.
	Check func()
}

// AlertsOpts is what the window around Alerts gives it.
type AlertsOpts struct {
	// Fixes lists the servers that need you, for the drawer's top section.
	Fixes func() []AlertFix
	// Places remembers the picked channel or rule (place.pick.al) and holds
	// the Reports options that Use report branding copies.
	Places *Places
	// Notice shows the page's short pop-up notice.
	Notice func(text string, bad bool)
	// Read is told each answer, for the status bar's bell.
	Read func(AlView)
}

// alMsg is a channel's last test or sign-in result.
type alMsg struct {
	text  string
	error bool
}

// Alerts is the page's "Needs you" drawer (#alertsDrawer): the fixes
// waiting on you, then Alerts (#tabAlerts, rule 107): Sending, the
// channels (Where alerts go), the rules (What is sent where) with the
// picked one edited in a pane pinned under the lists, and Sent recently.
type Alerts struct {
	x    *ui.Ctx
	api  API
	post func(func())
	o    AlertsOpts

	state   *AlState
	draft   *alDraft
	taken   string
	gen     int
	dirty   bool
	busy    bool
	closed  bool
	loadErr string
	pick    string
	testing map[string]bool
	chMsg   map[string]alMsg
	stop    chan struct{}

	drawer  *ui.Drawer
	closeFn func()

	fixTitle *ui.Label
	fixList  *ui.Box
	fixSig   string

	errLine  *setStatus
	enabled  *ui.Checkbox
	repeat   *ui.TextField
	offline  *ui.TextField
	saveBtn  *ui.Button
	status   *setStatus
	chList   *ui.List
	ruleList *ui.List
	histList *ui.List
	clearBtn *ui.Button

	pane     *ui.DetailsPane
	paneBody *ui.Box
	paneOn   *ui.Checkbox
	paneRm   *ui.Button
	tasks    *ui.TaskList
	paneSig  string
	hidden   bool
	// live are the pane's status lines, redrawn by renderLive.
	live []func()

	mail *alMailSetup
	// openedAt is when the window opened, so a test can say it is new.
	openedAt time.Time
}

// OpenAlerts opens the drawer and starts reading /api/alerts every 5 s.
func OpenAlerts(x *ui.Ctx, api API, post func(func()), o AlertsOpts) *Alerts {
	if post == nil {
		post = func(f func()) { f() }
	}
	a := &Alerts{x: x, api: api, post: post, o: o, testing: map[string]bool{}, chMsg: map[string]alMsg{}, openedAt: time.Now()}
	a.build()
	if x != nil && x.UI != nil {
		a.closeFn = a.drawer.Open(x)
	}
	a.Start()
	return a
}

// Close closes the drawer and stops reading.
func (a *Alerts) Close() {
	if a.closeFn != nil {
		f := a.closeFn
		a.closeFn = nil
		f()
		return
	}
	a.shut()
}

// Closed says whether the drawer was closed.
func (a *Alerts) Closed() bool { return a.closed }

func (a *Alerts) shut() {
	a.closed = true
	if a.stop != nil {
		close(a.stop)
		a.stop = nil
	}
	if a.mail != nil {
		a.mail.close()
	}
}

func (a *Alerts) relayout() {
	if a.x != nil && a.x.UI != nil {
		a.x.UI.Layout()
		a.x.Invalidate()
	}
}

// Start reads now and every 5 seconds (alOpen).
func (a *Alerts) Start() {
	if a.stop != nil {
		return
	}
	stop := make(chan struct{})
	a.stop = stop
	go func() {
		a.load()
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				a.load()
			}
		}
	}()
}

// load is alLoad.
func (a *Alerts) load() {
	gen := a.gen
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var st AlState
	err := a.api.Get(ctx, "/api/alerts", &st)
	a.post(func() {
		// A read that started before a save must not replace its result.
		if a.closed || a.busy || gen != a.gen {
			return
		}
		a.apply(&st, err)
		a.relayout()
	})
}

// apply takes a read on the UI thread.
func (a *Alerts) apply(st *AlState, err error) {
	if err != nil {
		a.loadErr = err.Error()
		a.errLine.Say(a.loadErr, true)
		return
	}
	a.loadErr = ""
	a.errLine.Say("", false)
	// Each read draws the fixes again, so a Check now that was pressed
	// shows its card as it is now.
	a.fixSig = "\x00"
	a.state = st
	if a.o.Read != nil {
		a.o.Read(st.Alerts)
	}
	raw, _ := json.Marshal(st.Alerts.Settings)
	if a.draft == nil || (!a.dirty && string(raw) != a.taken) {
		a.takeDraft(&st.Alerts.Settings)
		a.render()
	}
	a.renderLive()
}

func (a *Alerts) takeDraft(s *AlSettings) {
	raw, _ := json.Marshal(s)
	a.taken = string(raw)
	a.gen++
	a.draft = alTakeDraft(s)
	a.dirty = false
}

// setDirty is alSetDirty.
func (a *Alerts) setDirty() {
	a.dirty = true
	a.renderLive()
	a.relayout()
}

func (a *Alerts) saved(id string) *AlChannelView {
	if a.state == nil {
		return nil
	}
	for i := range a.state.Alerts.Settings.Channels {
		if c := &a.state.Alerts.Settings.Channels[i]; c.ID == id {
			return c
		}
	}
	return nil
}

// has is alHas: the saved channel has this secret and the draft keeps it.
func (a *Alerts) has(c *alDraftChannel, name string) bool {
	v := a.saved(c.ID)
	return v != nil && v.Has[name] && !alHasStr(c.Clear, name)
}

// --- building ---

func (a *Alerts) build() {
	a.fixTitle = fixedText("Nothing needs you", 13, ui.WeightSemibold, ui.ToneText)
	a.fixTitle.ColorFn = pageInk
	a.fixList = ui.VBox(10)
	a.fixList.Style.Padding = ui.Insets{Top: 12, Right: 12, Bottom: 12, Left: 12}
	fixes := ui.VBox(6, a.fixTitle, a.fixList)
	fixes.Style.Padding = ui.Insets{Top: 10, Right: 14, Bottom: 4, Left: 14}

	a.errLine = newSetStatus()
	a.enabled = ui.NewCheckbox("Send alerts", false, func(v bool) {
		if a.draft != nil {
			a.draft.Enabled = v
			a.setDirty()
		}
	})
	a.repeat = setInput("", func(v string) {
		if a.draft != nil {
			a.draft.RepeatMinutes, _ = strconv.Atoi(strings.TrimSpace(v))
			a.setDirty()
		}
	})
	a.offline = setInput("", func(v string) {
		if a.draft != nil {
			a.draft.OfflineMinutes, _ = strconv.Atoi(strings.TrimSpace(v))
			a.setDirty()
		}
	})
	a.enabled.ColorFn = quietInk
	a.saveBtn = setButton("Save", true, func() { a.save(nil) })
	a.status = newSetStatus()
	sending := alCard(ui.VBox(8,
		alCardTitle("Sending"),
		a.enabled,
		setGrid(2, quietField("Send the same alert again after (minutes)", a.repeat), quietField("An agent counts as offline after (minutes)", a.offline)),
		setActions(a.saveBtn, a.status.Label)))

	a.chList = ui.NewList(a.chColumns(), a.chKeys)
	a.chList.Whole = true
	remember(a.chList, "al-channels", func() *Places { return a.o.Places })
	// The page's emptyState boxes (title over its line), in the table.
	a.chList.EmptyCard = emptyCell("No channels yet", "Add an e-mail address, a Teams or Slack channel, or a webhook. Each can have its own quiet hours.")
	a.chList.RowH = 24
	a.chList.Dense = true
	a.chList.OnSelect = func(k string) { a.pickKey(k, true) }
	a.ruleList = ui.NewList(a.ruleColumns(), a.ruleKeys)
	a.ruleList.Whole = true
	remember(a.ruleList, "al-rules", func() *Places { return a.o.Places })
	a.ruleList.EmptyCard = emptyCell("No rules yet", "A rule sends the events you tick, for every server or only some plans or names, to the channels you tick.")
	a.ruleList.RowH = 24
	a.ruleList.Dense = true
	a.ruleList.OnSelect = func(k string) { a.pickKey(k, true) }
	a.histList = ui.NewList(a.histColumns(), a.histKeys)
	a.histList.Whole = true
	remember(a.histList, "alHistory", func() *Places { return a.o.Places })
	a.histList.Empty = "Nothing sent yet."
	a.histList.RowH = 29
	a.histList.Dense = true
	for _, l := range []*ui.List{a.chList, a.ruleList, a.histList} {
		l.Grow, l.Frame = 0, 10
	}
	adds := []ui.Widget{}
	for _, k := range [][2]string{{"smtp", "Add e-mail"}, {"teams", "Add Microsoft Teams"}, {"slack", "Add Slack"}, {"webhook", "Add webhook (JSON)"}, {"snmp", "Add SNMP traps"}} {
		kind := k[0]
		adds = append(adds, setButton(k[1], false, func() {
			if a.draft == nil {
				return
			}
			if kind == "smtp" {
				a.startMailSetup()
				return
			}
			a.addChannel(kind)
		}))
	}
	addRow := ui.HBox(6, adds...)
	addRow.Wrap, addRow.RowGap = true, 6
	a.clearBtn = setButton("Clear the list", false, a.clearHistory)
	content := ui.VBox(12,
		a.errLine.Label,
		sending,
		alHeading("Where alerts go"), a.chList, addRow,
		alHeading("What is sent where"), a.ruleList, setActions(setButton("Add rule", false, a.addRule)),
		alHeading("Sent recently"), a.histList, setActions(a.clearBtn))
	content.Style.Padding = ui.Insets{Top: 12, Right: 16, Bottom: 12, Left: 16}

	a.paneBody = ui.VBox(8)
	a.tasks = &ui.TaskList{Head: "Tasks"}
	a.pane = ui.NewDetailsPane(a.paneBody, a.tasks)
	pagePane(a.pane, "al", func() *Places { return a.o.Places }, a.relayout)
	for _, l := range []*ui.List{a.chList, a.ruleList} {
		rowMenus{ctx: func() *ui.Ctx { return a.x }, list: l, pane: a.pane}.attach()
	}
	a.pane.InDialog = true
	a.paneOn = ui.NewCheckbox("On", false, nil)
	a.paneOn.FontSize, a.paneOn.FzMin, a.paneOn.ColorFn = 14, 10.5, alInk
	a.paneRm = ui.SecondaryButton("Remove", ui.IconFor("Remove"), nil)
	a.paneRm.Height = 28
	a.pane.SetTools(a.paneOn, a.paneRm)
	if a.o.Places != nil {
		a.pick = a.o.Places.Pick("al")
	}

	lay := &alLayout{a: a, fixes: fixes, body: content}
	lay.Children = []ui.Widget{fixes, content, a.pane}
	root := ui.NewScroll(lay)
	root.Grow = 1
	done := setButton("Done", false, nil)
	a.drawer = ui.NewDrawer("Needs you", root, done)
	a.drawer.Width = ui.DrawerWide
	a.drawer.Fill = true
	a.drawer.SetBodyPadding(ui.Insets{})
	a.drawer.TitleSize = 13.12
	a.drawer.SetSub("Fixes waiting on you, then alerts and where they are sent")
	a.drawer.SetStatus("Alerts are sent while this application is open on this computer.")
	done.OnClick = func() { a.Close() }
	a.drawer.OnClose = a.shut
}

// alLayout stacks the fixes, the Alerts card and the details pane. The whole
// drawer is one scroll, as in the page: the pane ends the card and isn't pinned.
type alLayout struct {
	ui.Node
	a           *Alerts
	fixes, body ui.Widget
}

// alPaneFrame is the pane's height around its body, with the strip it is on.
const alPaneFrame = 75

// heights are the parts' own heights at width w. The pane's share is that of
// the finished card, itself included.
func (l *alLayout) heights(x *ui.Ctx, w float64) (fixes, body, pane float64) {
	own := func(p ui.Widget) float64 {
		return math.Ceil(ui.MeasureOf(x, p, ui.Size{W: w, H: math.Inf(1)}).H)
	}
	fixes, body = own(l.fixes), own(l.body)
	a := l.a
	a.pane.Hidden = a.draft == nil
	if !a.pane.Hidden {
		a.pane.SetRoom(ui.Size{W: w, H: math.Round((body + alPaneFrame) / 0.66)})
		pane = a.pane.Measure(x, ui.Size{W: w - 32}).H
	}
	return fixes, body, pane
}

func (l *alLayout) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	f, b, p := l.heights(x, avail.W)
	if p > 0 {
		p += 21
	}
	return ui.Size{W: avail.W, H: f + 1 + b + p}
}

func (l *alLayout) Layout(x *ui.Ctx, r ui.Rect) {
	l.Bounds = r
	f, b, p := l.heights(x, r.W)
	l.fixes.Layout(x, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: f})
	l.body.Layout(x, ui.Rect{X: r.X, Y: r.Y + f + 1, W: r.W, H: b})
	if p > 0 {
		l.a.pane.Layout(x, ui.Rect{X: r.X + 16, Y: r.Y + f + 1 + b + 9, W: r.W - 32, H: p})
	}
}

func (l *alLayout) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRect(ui.Rect{X: l.Bounds.X, Y: l.body.Base().Bounds.Y - 1, W: l.Bounds.W, H: 1}, x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
	if !l.a.pane.Hidden {
		p := l.a.pane.Bounds
		// .dock-bar: the pane's strip on white above a #d5deea line.
		c.FillRect(ui.Rect{X: l.Bounds.X, Y: p.Y - 9, W: l.Bounds.W, H: p.H + 21}, x.Theme.Surface)
		c.FillRect(ui.Rect{X: l.Bounds.X, Y: p.Y - 9, W: l.Bounds.W, H: 1}, x.Theme.Themed(ui.Hex("#d5deea"), ui.TwinFill))
	}
	ui.PaintChildren(x, c, &l.Node)
}

func (l *alLayout) Event(*ui.Ctx, *ui.Event) bool { return false }

// alCard is .migrate-card: white, a #dbe3ed edge, 10 px inside.
func alCard(body ui.Widget) ui.Widget {
	nb := &NoteBox{Fill: ui.Hex("#ffffff"), Line: ui.Hex("#dbe3ed"), Pad: ui.Insets{Top: 10, Right: 10, Bottom: 10, Left: 10}}
	nb.Children = []ui.Widget{body}
	return nb
}

// alCardTitle is the card's h4 (10.66 px bold, #1b2942).
func alCardTitle(s string) *ui.Label {
	l := ui.Text(s, 10.66, ui.WeightBold, ui.ToneText)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1b2942"), ui.TwinText) }
	return l
}

// quietField is setField with a card's quiet label (.migrate-card .vm-field).
func quietField(label string, control ui.Widget) *ui.Box {
	return ui.VBox(4, formHelp(label), control)
}

// alHeading is .rb-heading (11.48 px bold, #23334b).
func alHeading(s string) *ui.Label {
	l := ui.Text(s, 11.48, ui.WeightBold, ui.ToneText)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText) }
	return l
}

// alSub is .al-sub (10.5 px bold, #334156).
func alSub(s string) *ui.Label {
	l := ui.Text(s, 10.5, ui.WeightBold, ui.ToneText)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#334156"), ui.TwinText) }
	return l
}

// alWhy is .al-why: a 10.5 px line, red on an error and green when good.
type alWhy struct {
	*ui.Label
	tone string
}

func newAlWhy() *alWhy {
	w := &alWhy{Label: ui.Text("", 10.5, ui.WeightNormal, ui.ToneMuted)}
	w.Wrap = true
	w.ColorFn = func(x *ui.Ctx) ui.Color {
		switch w.tone {
		case "error":
			return x.Theme.Bad
		case "good":
			return x.Theme.Themed(ui.Hex("#1f6a3a"), ui.TwinText)
		}
		return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText)
	}
	return w
}

func (w *alWhy) Say(text, tone string) {
	w.Text, w.tone = text, tone
	w.Weight = ui.WeightNormal
	if tone == "good" {
		w.Weight = ui.WeightSemibold
	}
}

// --- the fixes ---

func (a *Alerts) renderFixes() {
	var fixes []AlertFix
	if a.o.Fixes != nil {
		fixes = a.o.Fixes()
	}
	sig := ""
	for _, f := range fixes {
		sig += f.Key + "\x00" + f.Stage + "\x00" + f.Text + "\x00" + f.FixText + "\x01"
	}
	if sig == a.fixSig && a.fixList.Children != nil {
		return
	}
	a.fixSig = sig
	if len(fixes) == 0 {
		a.fixTitle.Text = "Nothing needs you"
	} else {
		a.fixTitle.Text = plural(len(fixes), "server") + " need" + map[bool]string{true: "s", false: ""}[len(fixes) == 1] + " you"
	}
	kids := []ui.Widget{}
	for _, f := range fixes {
		kids = append(kids, a.fixCard(f))
	}
	a.fixList.Children = kids
	a.fixList.Hidden = len(kids) == 0
}

// fixCard is .sd-fix-card: amber, the name in mono, the stage chip, why,
// then the fix (or Open details…) and Check now.
func (a *Alerts) fixCard(f AlertFix) ui.Widget {
	name := fixedText(f.Name, 13, ui.WeightBold, ui.ToneText)
	name.ColorFn = pageInk
	name.Mono = true
	var who ui.Widget = name
	if f.Show != nil {
		b := &chipLink{chip: name, open: f.Show}
		b.Cursor, b.Label, b.Tooltip = ui.CursorHand, f.Name, "Show "+f.Name+" in the list"
		b.Children = []ui.Widget{name}
		who = b
	}
	head := ui.HBox(8, who, ui.Spacer())
	if f.Stage != "" {
		// .sd-fix-stage
		pill := ui.HBox(0, quiet2(fixedText(f.Stage, 11, ui.WeightMedium, ui.ToneMuted)))
		pill.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Top: 2, Right: 8, Bottom: 2, Left: 8}, BorderW: 1, Radius: 999,
				Border: x.Theme.Page().LineToken, Background: x.Theme.Page().Surface}
		}
		head.Children = append(head.Children, pill)
	}
	text := quiet2(fixedText(f.Text, 12, ui.WeightNormal, ui.ToneMuted))
	text.Wrap = true
	var main *ui.Button
	if f.Fix != nil && f.FixText != "" {
		main = setButton(f.FixText, true, func() { f.Fix() })
	} else {
		main = setButton("Open details…", true, func() {
			if f.Open != nil {
				f.Open()
			}
			a.Close()
		})
	}
	var check *ui.Button
	check = setButton("Check now", false, func() {
		check.Disabled, check.Text = true, "Checking…"
		if f.Check != nil {
			f.Check()
		}
		a.relayout()
	})
	check.Tooltip = "Read " + f.Name + "’s state again"
	nb := &NoteBox{Warn: true, Line: ui.Hex("#f0d9a8"), Pad: ui.Insets{Top: 13, Right: 13, Bottom: 13, Left: 13}}
	acts := ui.VBox(0, setActions(main, check))
	acts.Style.Padding.Top = 2
	nb.Children = []ui.Widget{ui.VBox(8, head, text, acts)}
	return nb
}

// --- lists ---

func (a *Alerts) chKeys() []string {
	if a.draft == nil {
		return nil
	}
	var out []string
	for _, c := range a.draft.Channels {
		out = append(out, "ch:"+c.ID)
	}
	return out
}

func (a *Alerts) ruleKeys() []string {
	if a.draft == nil {
		return nil
	}
	var out []string
	for _, r := range a.draft.Rules {
		out = append(out, "rule:"+r.ID)
	}
	return out
}

func (a *Alerts) histKeys() []string {
	if a.state == nil {
		return nil
	}
	var out []string
	for i := range a.state.Alerts.History {
		if i >= 50 {
			break
		}
		out = append(out, strconv.Itoa(i))
	}
	return out
}

func (a *Alerts) chOf(k string) *alDraftChannel {
	if a.draft == nil || !strings.HasPrefix(k, "ch:") {
		return nil
	}
	return a.draft.channel(k[3:])
}

func (a *Alerts) ruleOf(k string) *AlRule {
	if a.draft == nil || !strings.HasPrefix(k, "rule:") {
		return nil
	}
	return a.draft.rule(k[5:])
}

func (a *Alerts) chName(c *alDraftChannel) string {
	if c.Name != "" {
		return c.Name
	}
	return alKind(c.Kind)
}

func onOff(on bool) string {
	if on {
		return "On"
	}
	return "Off"
}

func (a *Alerts) chColumns() []*ui.ListColumn {
	text := func(f func(c *alDraftChannel) string) func(string) string {
		return func(k string) string {
			if c := a.chOf(k); c != nil {
				return f(c)
			}
			return ""
		}
	}
	status := &ui.ListColumn{Key: "status", Title: "Status", Text: func(k string) string {
		w, _, _ := a.rowStatus(k[3:])
		return w
	}}
	status.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		w, _, tone := a.rowStatus(k[3:])
		col := x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText)
		switch tone {
		case "error":
			col = x.Theme.Bad
		case "good":
			col = x.Theme.Themed(ui.Hex("#1f6a3a"), ui.TwinText)
		}
		ui.TextCentered(c, x.Theme.SansFont(10.5, ui.WeightNormal), col, r.X, r, w)
	}
	return []*ui.ListColumn{
		{Key: "name", Title: "Channel", Width: 223, Text: text(a.chName)},
		{Key: "kind", Title: "Kind", Width: 210, Text: text(func(c *alDraftChannel) string { return alKind(c.Kind) })},
		{Key: "on", Title: "On", Width: 86, Text: text(func(c *alDraftChannel) string { return onOff(c.Enabled) })},
		status,
	}
}

// rowStatus is alRowStatus: a few words for the row, the whole line and
// its tone.
func (a *Alerts) rowStatus(id string) (word, full, tone string) {
	c := a.saved(id)
	if c == nil {
		if d := a.draft.channel(id); d != nil && d.Enabled {
			return "Not saved yet", "Save to start sending on this channel.", ""
		}
		return "Not saved yet", "", ""
	}
	msg, hasMsg := a.chMsg[id]
	switch {
	case a.testing[id]:
		return "Sending a test…", "Sending a test…", ""
	case hasMsg:
		word = "Test sent"
		tone = "good"
		if msg.error {
			word, tone = "Test failed", "error"
		}
		return word, msg.text, tone
	case c.Problem != "":
		return "Needs attention", c.Problem, "error"
	case c.QuietNow:
		full = "In quiet hours."
		if c.Held > 0 {
			full = fmt.Sprintf("In quiet hours: %d held.", c.Held)
		}
		return "Quiet hours", full, ""
	case c.Held > 0:
		return fmt.Sprintf("%d held", c.Held), fmt.Sprintf("%d held.", c.Held), ""
	}
	if c.Enabled {
		return "Ready", "", ""
	}
	return "Off", "", ""
}

func (a *Alerts) ruleColumns() []*ui.ListColumn {
	text := func(f func(r *AlRule) string) func(string) string {
		return func(k string) string {
			if r := a.ruleOf(k); r != nil {
				return f(r)
			}
			return ""
		}
	}
	return []*ui.ListColumn{
		{Key: "name", Title: "Rule", Width: 198, Text: text(func(r *AlRule) string {
			if r.Name == "" {
				return "Rule"
			}
			return r.Name
		})},
		{Key: "events", Title: "Events", Width: 90, Text: text(func(r *AlRule) string { return plural(len(r.Events), "event") })},
		{Key: "to", Title: "Send to", Width: 170, Text: text(a.ruleTo)},
		{Key: "only", Title: "Only", Width: 120, Text: text(func(r *AlRule) string {
			var parts []string
			if len(r.Plans) > 0 {
				parts = append(parts, plural(len(r.Plans), "plan"))
			}
			if r.Match != "" {
				parts = append(parts, "names with "+r.Match)
			}
			if len(parts) == 0 {
				return "Everything"
			}
			return strings.Join(parts, ", ")
		})},
		{Key: "on", Title: "On", Text: text(func(r *AlRule) string { return onOff(r.Enabled) })},
	}
}

func (a *Alerts) ruleTo(r *AlRule) string {
	var to []string
	for _, id := range r.Channels {
		if c := a.draft.channel(id); c != nil {
			to = append(to, a.chName(c))
		}
	}
	if len(to) == 0 {
		return "Nowhere yet"
	}
	return strings.Join(to, ", ")
}

func (a *Alerts) histOf(k string) *AlHistory {
	i, err := strconv.Atoi(k)
	if err != nil || a.state == nil || i < 0 || i >= len(a.state.Alerts.History) {
		return nil
	}
	return &a.state.Alerts.History[i]
}

var alResultWords = map[string]string{"sent": "Sent", "failed": "Failed", "retrying": "Trying again", "held": "Held for quiet hours"}

func (a *Alerts) histColumns() []*ui.ListColumn {
	when := &ui.ListColumn{Key: "when", Title: "When", Width: 152, Text: func(k string) string {
		if h := a.histOf(k); h != nil {
			return fmtFull(h.Time, true)
		}
		return ""
	}}
	msg := &ui.ListColumn{Key: "msg", Title: "Message", Width: 250, Text: func(k string) string {
		h := a.histOf(k)
		if h == nil {
			return ""
		}
		if h.Count > 1 {
			return fmt.Sprintf("%s (%d)", h.Subject, h.Count)
		}
		return h.Subject
	}}
	res := &ui.ListColumn{Key: "result", Title: "Result", Text: func(k string) string {
		h := a.histOf(k)
		if h == nil {
			return ""
		}
		w := alResultWords[h.Result]
		if w == "" {
			w = h.Result
		}
		return strings.TrimSpace(w + " " + h.Error)
	}}
	res.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		h := a.histOf(k)
		if h == nil {
			return
		}
		w := alResultWords[h.Result]
		if w == "" {
			w = h.Result
		}
		tone := ui.ChipWarning
		switch h.Result {
		case "sent":
			tone = ui.ChipGood
		case "failed":
			tone = ui.ChipDanger
		}
		at := r.X
		at += paintChipAt(x, c, ui.NewChip(w, tone), at, r) + 6
		f := x.Theme.SansFont(10.5, ui.WeightNormal)
		if h.Test && at < r.Right() {
			ui.TextCentered(c, f, x.Theme.Muted, at, r, "Test")
			at += c.MeasureText(f, "Test").W + 6
		}
		if h.Error != "" && at < r.Right() {
			c.PushClip(r)
			ui.TextCentered(c, f, x.Theme.Bad, at, r, h.Error)
			c.PopClip()
		}
	}
	return []*ui.ListColumn{when, {Key: "ch", Title: "Channel", Width: 120, Text: func(k string) string {
		if h := a.histOf(k); h != nil {
			return h.Name
		}
		return ""
	}}, msg, res}
}

// fmtFull is fmtWhen: a saved time's date and time of day, "" for none.
func fmtFull(s string, seconds bool) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.IsZero() {
		return ""
	}
	return whenOf(t.Local(), seconds)
}

// --- rendering ---

// render is alRender: the Sending fields, both lists and the pane.
func (a *Alerts) render() {
	d := a.draft
	if d == nil {
		return
	}
	a.enabled.Checked = d.Enabled
	rep, off := d.RepeatMinutes, d.OfflineMinutes
	if rep == 0 {
		rep = 60
	}
	if off == 0 {
		off = 5
	}
	if !a.focused(a.repeat) {
		a.repeat.SetValue(strconv.Itoa(rep))
	}
	if !a.focused(a.offline) {
		a.offline.SetValue(strconv.Itoa(off))
	}
	keys := append(a.chKeys(), a.ruleKeys()...)
	if !alHasStr(keys, a.pick) {
		a.pick = ""
		if len(keys) > 0 {
			a.pick = keys[0]
		}
	}
	a.paneSig = ""
	a.pickKey(a.pick, false)
}

func (a *Alerts) focused(w ui.Widget) bool { return a.x != nil && a.x.Focused(w) }

// pickKey is alPick: the picked channel or rule fills the pane.
func (a *Alerts) pickKey(key string, byHand bool) {
	d := a.draft
	if d == nil {
		return
	}
	a.pick = key
	a.chList.Selected, a.ruleList.Selected = "", ""
	if strings.HasPrefix(key, "ch:") {
		a.chList.Selected = key
	} else {
		a.ruleList.Selected = key
	}
	if byHand && key != "" && a.o.Places != nil {
		a.o.Places.SetPick("al", key)
	}
	c, r := a.chOf(key), a.ruleOf(key)
	sig := fmt.Sprintf("%d|%s", a.gen, key)
	if c != nil {
		if v := a.saved(c.ID); v != nil {
			sig += "|" + strings.Join(alHasKeys(v.Has), ",") + "|" + v.URLHint
		}
	}
	if a.state != nil {
		for _, p := range a.state.Plans {
			sig += "|" + p.ID + p.Name
		}
		sig += fmt.Sprintf("|%d", len(a.state.Alerts.Events))
	}
	for _, ch := range d.Channels {
		sig += "|" + ch.ID + ch.Name
	}
	if sig == a.paneSig {
		a.renderLive()
		return
	}
	a.paneSig = sig
	a.live = nil
	if c == nil && r == nil {
		a.pane.SetHead("Nothing selected", "")
		a.paneOn.Hidden, a.paneRm.Hidden = true, true
		a.tasks.Danger = nil
		a.paneBody.Children = []ui.Widget{dpEmpty("Add a channel, then pick it or a rule here to change its settings.")}
		a.relayout()
		return
	}
	a.paneOn.Hidden, a.paneRm.Hidden = false, false
	var remove func()
	if c != nil {
		a.pane.SetHead(a.chName(c), "")
		a.paneOn.Checked = c.Enabled
		a.paneOn.OnChange = func(v bool) { c.Enabled = v; a.setDirty() }
		remove = func() { a.removeChannel(c.ID) }
		a.paneBody.Children = []ui.Widget{a.channelCard(c)}
	} else {
		name := r.Name
		if name == "" {
			name = "Rule"
		}
		a.pane.SetHead(name, "")
		a.paneOn.Checked = r.Enabled
		a.paneOn.OnChange = func(v bool) { r.Enabled = v; a.setDirty() }
		remove = func() { a.removeRule(r.ID) }
		a.paneBody.Children = []ui.Widget{a.ruleCard(r)}
	}
	a.paneRm.OnClick = remove
	a.tasks.Danger = []*ui.Task{{Text: "Remove", Icon: "delete", OnClick: remove}}
	a.renderLive()
	a.relayout()
}

func alHasKeys(m map[string]bool) []string {
	var out []string
	for _, n := range []string{"password", "clientSecret", "refreshToken", "url", "headerValue", "signingKey", "community", "authKey", "privKey"} {
		if m[n] {
			out = append(out, n)
		}
	}
	return out
}

// renderLive is alRenderLive: the status line, the channels' lines and
// sign-in state, the history and the fixes.
func (a *Alerts) renderLive() {
	a.renderFixes()
	s := a.state
	if s == nil {
		return
	}
	v := s.Alerts
	if !a.busy {
		switch {
		case a.dirty:
			a.status.Say("Changes are not saved yet.", false)
		case v.LoadError != "":
			a.status.Say(v.LoadError, true)
		case v.Warning != "":
			a.status.Say(v.Warning, true)
		case v.Settings.Enabled:
			t := "On."
			if v.Queued > 0 {
				t += fmt.Sprintf(" %d waiting to be sent.", v.Queued)
			}
			a.status.Say(t, false)
		default:
			a.status.Say("Off. Nothing is sent.", false)
		}
	}
	for _, f := range a.live {
		f()
	}
	if a.mail != nil && a.mail.refresh != nil {
		a.mail.refresh()
	}
	if a.x != nil {
		a.x.Invalidate()
	}
}

// --- actions ---

// save is alSave; then runs after a save that worked.
func (a *Alerts) save(then func()) {
	if a.busy || a.draft == nil {
		return
	}
	a.busy = true
	a.status.Say("Saving…", false)
	a.saveBtn.Disabled = true
	body := a.draft.body()
	sent, _ := json.Marshal(body)
	a.postAlerts("/api/alerts/save", body, func(v *AlView, err error) {
		a.busy = false
		a.saveBtn.Disabled = false
		if err != nil {
			a.status.Say(err.Error(), true)
			if then != nil {
				a.testing = map[string]bool{}
				a.renderLive()
			}
			return
		}
		if v != nil && a.state != nil {
			a.state.Alerts = *v
		}
		// A change made while the save was on its way stays in the form, still unsaved.
		now, _ := json.Marshal(a.draft.body())
		if string(now) != string(sent) || v == nil {
			a.renderLive()
		} else {
			a.takeDraft(&v.Settings)
			a.render()
		}
		if then != nil {
			then()
		}
	})
}

// postAlerts posts and hands back the "alerts" of the answer.
func (a *Alerts) postAlerts(path string, body any, then func(v *AlView, err error)) {
	api := a.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			Alerts *AlView  `json:"alerts"`
			OAuth  *AlOAuth `json:"oauth"`
			Path   string   `json:"path"`
			Cancel bool     `json:"cancelled"`
		}
		err := api.Post(ctx, path, body, &out)
		a.post(func() {
			if a.closed {
				return
			}
			if out.OAuth != nil && a.state != nil {
				a.state.Alerts.OAuth = out.OAuth
			}
			then(out.Alerts, err)
			a.relayout()
		})
	}()
}

// addChannel is alAddChannel.
func (a *Alerts) addChannel(kind string) {
	d := a.draft
	c := &alDraftChannel{AlChannel: AlChannel{ID: alNewID(), Kind: kind, Enabled: true, To: []string{}, Quiet: AlQuiet{Start: "22:00", End: "07:00", Days: []int{}, Urgent: true}}, Secrets: map[string]string{}, Clear: []string{}}
	if kind == "smtp" {
		av := a.state.Alerts.MailProviders
		c.CloudMail = av["m365"] || av["gmail"]
		c.Auth = "none"
		if av["m365"] {
			c.Auth = "microsoft"
		} else if av["gmail"] {
			c.Auth = "google"
		}
		c.Security, c.Port, c.Enabled = "starttls", 587, len(d.Rules) == 0
	}
	if kind == "snmp" {
		c.Port, c.SNMPVersion, c.SNMPAuth, c.SNMPPriv, c.Enterprise = 162, "v2c", "sha256", "aes", "1.3.6.1.4.1.32473.1"
	}
	c.Name = map[string]string{"smtp": "E-mail", "teams": "Teams", "slack": "Slack", "webhook": "Webhook", "snmp": "SNMP"}[kind]
	if len(d.Channels) > 0 {
		c.Name += " " + strconv.Itoa(len(d.Channels)+1)
	}
	d.Channels = append(d.Channels, c)
	a.pick = "ch:" + c.ID
	if len(d.Rules) == 0 {
		d.Rules = append(d.Rules, alFirstRule(c.ID))
		d.Enabled = true
	} else if kind != "smtp" && len(d.Rules) == 1 {
		d.Rules[0].Channels = append(d.Rules[0].Channels, c.ID)
	}
	a.dirty = true
	a.render()
	a.renderLive()
	a.relayout()
}

func (a *Alerts) addRule() {
	d := a.draft
	if d == nil {
		return
	}
	r := &AlRule{ID: alNewID(), Name: "Rule " + strconv.Itoa(len(d.Rules)+1), Enabled: true, Events: append([]string(nil), alDefaultEvents...), Channels: []string{}, Plans: []string{}}
	if len(d.Channels) == 1 {
		r.Channels = []string{d.Channels[0].ID}
	}
	d.Rules = append(d.Rules, r)
	a.pick = "rule:" + r.ID
	a.dirty = true
	a.render()
	a.renderLive()
	a.relayout()
}

func (a *Alerts) removeChannel(id string) {
	d := a.draft
	var keep []*alDraftChannel
	for _, c := range d.Channels {
		if c.ID != id {
			keep = append(keep, c)
		}
	}
	d.Channels = keep
	for _, r := range d.Rules {
		r.Channels = alToggle(r.Channels, id, false)
	}
	a.dirty = true
	a.render()
	a.renderLive()
	a.relayout()
}

func (a *Alerts) removeRule(id string) {
	d := a.draft
	var keep []*AlRule
	for _, r := range d.Rules {
		if r.ID != id {
			keep = append(keep, r)
		}
	}
	d.Rules = keep
	a.dirty = true
	a.render()
	a.renderLive()
	a.relayout()
}

// sendTest is Send test: save first when there are changes.
func (a *Alerts) sendTest(id string) {
	if a.busy {
		return
	}
	go1 := func() {
		a.testing[id] = true
		delete(a.chMsg, id)
		a.renderLive()
		a.postAlerts("/api/alerts/test", map[string]any{"channel": id}, func(v *AlView, err error) {
			delete(a.testing, id)
			if err != nil {
				a.chMsg[id] = alMsg{text: err.Error(), error: true}
			} else {
				a.chMsg[id] = alMsg{text: "Test sent. Check that it arrived."}
			}
			if v != nil && a.state != nil {
				a.state.Alerts = *v
			} else {
				go a.load()
			}
			a.renderLive()
		})
	}
	if a.dirty {
		a.save(go1)
		return
	}
	go1()
}

// signIn starts or stops a channel's browser sign-in.
func (a *Alerts) signIn(id string, client *ui.TextField, why *alWhy) {
	o := a.oauthOf(id)
	if o != nil && o.State == "waiting" {
		a.postAlerts("/api/alerts/oauth/cancel", map[string]any{}, func(*AlView, error) { go a.load() })
		return
	}
	if client != nil && strings.TrimSpace(client.Value) == "" {
		client.Invalid = true
		why.Say("Enter the Application (client) ID from your app registration to sign in.", "error")
		if a.x != nil {
			a.x.Focus(client)
		}
		a.relayout()
		return
	}
	start := func() {
		a.postAlerts("/api/alerts/oauth", map[string]any{"channel": id}, func(_ *AlView, err error) {
			if err != nil {
				a.chMsg[id] = alMsg{text: err.Error(), error: true}
				a.renderLive()
				return
			}
			delete(a.chMsg, id)
			go a.load()
		})
	}
	if a.dirty {
		a.save(start)
		return
	}
	start()
}

func (a *Alerts) oauthOf(id string) *AlOAuth {
	if a.state == nil || a.state.Alerts.OAuth == nil || a.state.Alerts.OAuth.Channel != id {
		return nil
	}
	return a.state.Alerts.OAuth
}

func (a *Alerts) clearHistory() {
	a.postAlerts("/api/alerts/history/clear", map[string]any{}, func(v *AlView, err error) {
		if err != nil {
			if a.o.Notice != nil {
				a.o.Notice(err.Error(), true)
			}
			return
		}
		if v != nil && a.state != nil {
			a.state.Alerts = *v
		}
		a.renderLive()
	})
}

func (a *Alerts) copyText(s string) bool {
	return a.x != nil && a.x.Host != nil && a.x.Host.SetClipboardText(s)
}
