package screens

import (
	"context"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Verification (vrOpen, #vrDialog): one saved job's evidence in five views,
// Test failover, Applications, Services, Trends and Findings, all through
// POST /api/repl/readiness with action "verification" (or "trends" and
// "closeout"). A snapshot of one job: background reads never replace what
// the operator is typing or retarget a save.

// RdyCheck is one readiness check (rdyCheck).
type RdyCheck struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Required   bool   `json:"required"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	Source     string `json:"source"`
	ObservedAt string `json:"observedAt"`
	ExpiresAt  string `json:"expiresAt"`
	Fix        string `json:"fix"`
	Action     string `json:"action"`
	// Shares are the shared folders of drives that stay behind (rule 750).
	Shares    []string `json:"shares"`
	Exception *struct {
		Owner   string `json:"owner"`
		Reason  string `json:"reason"`
		Expires string `json:"expires"`
	} `json:"exception"`
}

// RdyAhead is what was checked ahead of the cutover (rule 306).
type RdyAhead struct {
	Running Truthy `json:"running"` // which checks are running, as text
	Pressed string `json:"pressed"`
	Items   []struct {
		ID     string `json:"id"`
		State  string `json:"state"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
		At     string `json:"at"`
		Action string `json:"action"`
		Label  string `json:"label"`
	} `json:"items"`
	Downtime *struct {
		Total      float64 `json:"total"`
		Min        float64 `json:"min"`
		Max        float64 `json:"max"`
		Unknown    bool    `json:"unknown"`
		Confidence string  `json:"confidence"`
		Steps      []struct {
			ID      string  `json:"id"`
			Label   string  `json:"label"`
			Seconds float64 `json:"seconds"`
			Unknown bool    `json:"unknown"`
			Long    bool    `json:"long"`
			Source  string  `json:"source"`
			Basis   string  `json:"basis"`
		} `json:"steps"`
		Flags []struct {
			ID       string  `json:"id"`
			Severity string  `json:"severity"`
			AddsSec  float64 `json:"addsSec"`
			Text     string  `json:"text"`
			Action   string  `json:"action"`
			Label    string  `json:"label"`
		} `json:"flags"`
	} `json:"downtime"`
}

// RdyResult is the readiness answer (rdyResult).
type RdyResult struct {
	Revision  string `json:"revision"`
	Evaluated string `json:"evaluated"`
	Decision  string `json:"decision"`
	Summary   string `json:"summary"`
	Copy      struct {
		State string `json:"state"`
		Text  string `json:"text"`
	} `json:"copy"`
	Checks   []RdyCheck `json:"checks"`
	Approval *struct {
		At      string `json:"at"`
		Current bool   `json:"current"`
	} `json:"approval"`
	Ahead *RdyAhead `json:"ahead"`
}

// VrObservation is vrObservation.
type VrObservation struct {
	At     string `json:"at"`
	Owner  string `json:"owner"`
	Status string `json:"status"`
	Note   string `json:"note"`
}

// VrTest is vrTest: an isolated test copy and its recorded result.
type VrTest struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Platform         string         `json:"platform"`
	Server           string         `json:"server"`
	SourceVM         string         `json:"sourceVM"`
	SourceID         string         `json:"sourceID"`
	VMID             string         `json:"vmID"`
	Revision         string         `json:"revision"`
	RecoveryPoint    string         `json:"recoveryPoint"`
	Started          string         `json:"started"`
	Updated          string         `json:"updated"`
	Cleanup          string         `json:"cleanup"`
	StartUnconfirmed bool           `json:"startUnconfirmed"`
	Result           *VrObservation `json:"result"`
}

// VrApp is one application check (vrApp).
type VrApp struct {
	Kind     string `json:"kind"`
	Target   string `json:"target"`
	Expected string `json:"expected,omitempty"`
}

// VrAppResult is vrAppResult.
type VrAppResult struct {
	VrObservation
	Check    VrApp  `json:"check"`
	Phase    string `json:"phase"`
	Revision string `json:"revision"`
	Endpoint string `json:"endpoint"`
	Origin   string `json:"origin"`
	Cutover  string `json:"cutover"`
}

// VrPlan is vrStartupPlan.
type VrPlan struct {
	Mode    string   `json:"mode"`
	Timeout int      `json:"timeout"`
	Names   []string `json:"names"`
	Skipped []string `json:"skipped"`
	Saved   string   `json:"saved"`
}

// VrRun is vrStartupRun.
type VrRun struct {
	Cutover  string `json:"cutover"`
	Plan     VrPlan `json:"plan"`
	Started  string `json:"started"`
	State    string `json:"state"`
	Outcomes []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Detail string `json:"detail"`
		At     string `json:"at"`
	} `json:"outcomes"`
}

// VrLink is vrLink: a result a finding can start from.
type VrLink struct {
	Key      string `json:"key"`
	Category string `json:"category"`
	Label    string `json:"label"`
	At       string `json:"at"`
}

// VrStep is vrStep.
type VrStep struct {
	VrObservation
	Scope struct {
		Phase string `json:"phase"`
	} `json:"scope"`
}

// VrFinding is vrFinding.
type VrFinding struct {
	ID       string   `json:"id"`
	Category string   `json:"category"`
	Title    string   `json:"title"`
	Evidence *VrLink  `json:"evidence"`
	Events   []VrStep `json:"events"`
}

// VrRecord is the display record (vrRecord).
type VrRecord struct {
	Sequence    uint64        `json:"sequence"`
	Tests       []VrTest      `json:"tests"`
	Apps        []VrApp       `json:"apps"`
	RTO         int           `json:"rto"`
	AppResults  []VrAppResult `json:"appResults"`
	ServicePlan *VrPlan       `json:"servicePlan"`
	ServiceRuns []VrRun       `json:"serviceRuns"`
	Findings    []VrFinding   `json:"findings"`
	Acceptance  []VrStep      `json:"acceptance"`
}

// VrReview is vrReview.
type VrReview struct {
	Token    string `json:"token"`
	Findings []struct {
		ID      string   `json:"id"`
		Owner   string   `json:"owner"`
		State   string   `json:"state"`
		Allowed []string `json:"allowed"`
	} `json:"findings"`
	Open       int    `json:"open"`
	Resolved   int    `json:"resolved"`
	Exceptions int    `json:"exceptions"`
	Accepted   bool   `json:"accepted"`
	Pending    string `json:"pending"`
}

// VrData is the verification answer (vrHandle).
type VrData struct {
	Readiness      RdyResult       `json:"readiness"`
	Verification   *VrRecord       `json:"verification"`
	Review         *VrReview       `json:"review"`
	Links          []VrLink        `json:"links"`
	CurrentTests   map[string]bool `json:"currentTests"`
	Live           bool            `json:"live"`
	Phase          string          `json:"phase"`
	Cutover        string          `json:"cutover"`
	Stops          []string        `json:"stops"`
	ServiceCurrent bool            `json:"serviceCurrent"`
	ServiceProblem string          `json:"serviceProblem"`
	ServiceReview  string          `json:"serviceReview"`
	Computer       string          `json:"computer"`
}

// vrWin is vrView: the open window's state.
type vrWin struct {
	r         *Replicate
	agent, id string
	tab       string
	data      *VrData
	busy      bool
	closed    bool
	// testDraft is a test result typed and not recorded yet: a finished
	// cleanup then leaves the form alone.
	testDraft bool
	// editor, owner and removeApp are the application being edited, given
	// an owner's outcome or asked about removal (-1 a new check; nil none).
	editor, owner, removeApp *int
	follow                   string // a finding id, "new" or "decision"
	link                     *VrLink
	filter                   string
	rehearse                 bool
	trendMode                string
	trendWindow              int
	trendToken               int
	trends                   *TrendSummary
	timer                    *time.Timer

	d       *ui.Drawer
	nav     *vrNav
	body    *ui.Box
	msg     *ui.Label
	refresh *ui.Button
	closeFn func()
}

func intp(i int) *int { return &i }

// openVerification is vrOpen.
func (r *Replicate) openVerification(agent, id, tab string) *vrWin {
	_, j, ok := r.job(agent, id)
	if !ok || r.ctx == nil {
		return nil
	}
	if tab == "" {
		tab = "tests"
	}
	v := &vrWin{r: r, agent: agent, id: id, tab: tab, trendMode: "age"}
	v.body = ui.VBox(13)
	v.nav = &vrNav{onPick: v.pickTab, hover: -1}
	v.msg = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	v.msg.Wrap = true
	v.msg.ColorFn = func(x *ui.Ctx) ui.Color {
		if v.msg.Tone == ui.ToneBad {
			return x.Theme.Bad
		}
		return v.msg.Tone.Color(x.Theme)
	}
	v.refresh = ui.SecondaryButton("Refresh", "", func() {
		if v.tab == "trends" {
			v.draw()
		} else {
			v.send(map[string]any{"action": "get"}, "")
		}
	})
	name := j.Spec.Name
	if name == "" {
		name = "Saved migration"
	}
	outer := ui.VBox(0, v.nav, spaceOver(16, 0, v.body))
	v.d = ui.NewDrawer("Verification", outer, v.refresh).Center(800)
	v.d.SetSub(name)
	outer.Bleed = 21
	v.d.SetLook(ui.DrawerLook{Mark: "M8 5H5v16h14V5h-3M8 3h8v4H8zM8 14l3 3 5-6", Title: 19, TitleMin: 17, SubSize: 12,
		PadX: [3]float64{13, 2, 21}, HeadTop: 14, HeadBottom: 11, BodyBottom: 20, FootY: 11, NoLine: true})
	v.d.SetFootLead(grow(v.msg), nil)
	v.d.OnClose = func() { v.closed = true; v.stopTimer() }
	v.closeFn = v.d.Open(r.ctx)
	if v.tab == "trends" {
		v.draw()
	} else {
		v.send(map[string]any{"action": "get"}, "")
	}
	return v
}

func (v *vrWin) stopTimer() {
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
}

func (v *vrWin) relayout() { v.r.relayout() }

func (v *vrWin) when(t string) string {
	if rpTime(t) == "" {
		return ""
	}
	return FmtWhen(t, v.r.Now(), false)
}

// message is vrMessage.
func (v *vrWin) message(text string, bad bool) {
	v.msg.Text = text
	v.msg.Tone = ui.ToneMuted
	if bad {
		v.msg.Tone = ui.ToneBad
	}
	v.relayout()
}

func (v *vrWin) pickTab(id string) {
	if v.tab == id || v.busy {
		return
	}
	v.follow, v.link = "", nil
	v.tab = id
	if v.data == nil && id != "trends" {
		v.send(map[string]any{"action": "get"}, "")
		return
	}
	v.draw()
	v.message("", false)
}

// send is vrSend.
func (v *vrWin) send(q map[string]any, success string) {
	if v.closed || v.busy {
		return
	}
	if v.data != nil && v.data.Verification != nil {
		q["revision"] = v.data.Readiness.Revision
		q["sequence"] = v.data.Verification.Sequence
	}
	v.busy = true
	v.refresh.Disabled = true
	v.nav.disabled = true
	switch q["action"] {
	case "get":
		v.message("Reading the saved job…", false)
	case "run":
		v.message("Checking applications…", false)
	default:
		v.message("Saving evidence…", false)
	}
	body := map[string]any{"agent": v.agent, "id": v.id, "action": "verification", "verification": q}
	api := v.r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 3*time.Minute)
		defer c()
		var out VrData
		err := api.Post(ctx, "/api/repl/readiness", body, &out)
		v.r.onUI(func() {
			if v.closed {
				return
			}
			v.busy = false
			v.refresh.Disabled = false
			v.nav.disabled = false
			if err != nil || out.Verification == nil {
				msg := "The console did not return verification details."
				if err != nil {
					msg = err.Error()
				}
				v.message(msg, true)
				return
			}
			v.data = &out
			v.editor, v.owner, v.removeApp, v.follow, v.link = nil, nil, nil, "", nil
			v.draw()
			if success == "" {
				success = "Reviewed " + v.when(out.Readiness.Evaluated)
			}
			v.message(success, false)
		})
	}()
}

// draw is vrDraw.
func (v *vrWin) draw() {
	v.stopTimer()
	v.nav.items = [][2]string{{"tests", "Test failover"}, {"apps", "Applications"}, {"services", "Services"}, {"trends", "Trends"}, {"findings", "Findings"}}
	v.nav.active = v.tab
	v.body.Children = nil
	add := func(w ...ui.Widget) { v.body.Children = append(v.body.Children, w...) }
	switch v.tab {
	case "tests":
		add(v.tests()...)
	case "apps":
		add(v.apps()...)
	case "services":
		add(v.services()...)
	case "trends":
		add(v.trendsView()...)
	case "findings":
		add(v.findings()...)
	}
	v.relayout()
}

// vrNav is #vrNav: the views as underlined text buttons.
type vrNav struct {
	ui.Node
	items    [][2]string
	active   string
	disabled bool
	onPick   func(string)
	rects    []ui.Rect
	hover    int
}

func (n *vrNav) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(13, ui.WeightSemibold) }

func (n *vrNav) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if len(n.items) == 0 {
		return ui.Size{W: avail.W, H: 1}
	}
	return ui.Size{W: avail.W, H: 35}
}

func (n *vrNav) Layout(x *ui.Ctx, r ui.Rect) {
	n.Bounds = r
	n.rects = n.rects[:0]
	px := r.X
	for _, it := range n.items {
		w := x.Measure(n.font(x), it[1]).W + 4
		n.rects = append(n.rects, ui.Rect{X: px, Y: r.Y, W: w, H: r.H})
		px += w + 14
	}
}

func (n *vrNav) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	blue := vrInk(t, ui.Hex("#164fc0"))
	line := vrInk(t, ui.Hex("#245edb"))
	// The line runs through the window's side padding.
	pad := math.Min(21, math.Max(13, x.WindowSize().W*0.02))
	c.FillRect(ui.Rect{X: n.Bounds.X - pad, Y: n.Bounds.Bottom() - 1, W: n.Bounds.W + 2*pad, H: 1}, t.Border)
	for i, it := range n.items {
		r := n.rects[i]
		on := it[0] == n.active || i == n.hover
		col := vrInk(t, ui.Hex("#495d75"))
		if on {
			col = blue
			c.FillRect(ui.Rect{X: r.X, Y: r.Bottom() - 4, W: r.W, H: 3}, line)
		}
		ui.TextCentered(c, n.font(x), col, r.X+2, ui.Rect{X: r.X, Y: r.Y + 5, W: r.W, H: 17}, it[1])
	}
}

func (n *vrNav) Event(x *ui.Ctx, e *ui.Event) bool {
	at := -1
	for i, r := range n.rects {
		if r.Contains(e.Pos) {
			at = i
		}
	}
	switch e.Kind {
	case ui.MouseMove:
		if at != n.hover {
			n.hover = at
			x.Invalidate()
		}
	case ui.MouseLeave:
		n.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		if at >= 0 && !n.disabled && n.onPick != nil {
			n.onPick(n.items[at][0])
			return true
		}
	}
	return false
}

// rdyStatus is RDY_STATUS: each status's words.
var rdyStatus = map[string]string{"pass": "Pass", "warn": "Review", "fail": "Fail", "unknown": "Unknown", "stale": "Stale", "na": "Not needed", "exception": "Accepted", "pending": "At cutover"}

// rpcoBadgeColors are .rpco-badge and its ok, check, auto and stop colors.
var rpcoBadgeColors = map[string]ui.ChipColors{
	"":      {Ink: ui.Hex("#34465c"), Fill: ui.Hex("#e8edf4"), Border: ui.Hex("#e8edf4")},
	"ok":    {Ink: ui.Hex("#126143"), Fill: ui.Hex("#dcf5e9"), Border: ui.Hex("#dcf5e9")},
	"check": {Ink: ui.Hex("#805000"), Fill: ui.Hex("#fff0cb"), Border: ui.Hex("#fff0cb")},
	"auto":  {Ink: ui.Hex("#164b99"), Fill: ui.Hex("#e3efff"), Border: ui.Hex("#e3efff")},
	"stop":  {Ink: ui.Hex("#972529"), Fill: ui.Hex("#ffe5e5"), Border: ui.Hex("#ffe5e5")},
}

// vrStatus is vrStatus: a status badge.
func vrStatus(status, label string) *ui.Box {
	col := map[string]string{"pass": "ok", "fail": "stop", "warn": "check", "stale": "check", "exception": "check", "pending": "auto"}[status]
	if label == "" {
		label = rdyStatus[status]
		if label == "" {
			label = status
		}
	}
	b := rpcoBadge(label, col)
	l := b.Children[0].(*ui.Label)
	l.LineHeight, l.Wrap = 1.46, false
	return b
}

// softBlue is the page's --accent-soft: the light fill of a summary, a
// picked choice and a reading.
func softBlue(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#eff6ff"), ui.TwinFill) }

// vrNote is .vr-note.
func vrNote(text string) *ui.Label {
	l := ui.Text(text, 12.22, ui.WeightNormal, ui.ToneMuted)
	l.Wrap, l.ColorFn = true, vrMuted
	return l
}

// vrNight are #vrDialog's own dark colors (its --vr-blue, --tr-* and
// --muted), which no dark twin replaces.
var vrNight = map[ui.Color]ui.Color{
	ui.Hex("#164fc0"): ui.Hex("#9ecaff"), ui.Hex("#245edb"): ui.Hex("#75b6ff"), ui.Hex("#007f72"): ui.Hex("#54d4bf"),
	ui.Hex("#b6610b"): ui.Hex("#ffbc57"), ui.Hex("#7951bf"): ui.Hex("#bda3ff"), ui.Hex("#495d75"): ui.Hex("#a8b8cc"),
}

// vrInk is one of the window's light colors in t's look.
func vrInk(t ui.Theme, c ui.Color) ui.Color {
	if n, ok := vrNight[c]; ok && t.IsDark() {
		return n
	}
	return t.Themed(c, ui.TwinText)
}

// vrMuted is #vrDialog's --muted.
func vrMuted(x *ui.Ctx) ui.Color { return vrInk(x.Theme, ui.Hex("#495d75")) }

func vrText(text string) *ui.Label {
	l := ui.Text(text, 13, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	return l
}

func vrH3(text string) *ui.Label {
	l := ui.Text(text, 14, ui.WeightBold, ui.ToneText)
	l.Wrap = true
	return l
}

// vrLine is .vr-line: a row; in a panel its ends are pushed apart.
func vrLine(spread bool, kids ...ui.Widget) *ui.Box {
	if spread && len(kids) > 1 {
		kids[0].Base().Grow, kids[0].Base().Shrink = 1, true
	}
	b := ui.HBox(10, kids...)
	b.Align = ui.AlignCenter
	return b
}

// vrPanel is .vr-panel.
func vrPanel(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(9, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Panel, Border: x.Theme.Border, BorderW: 1, Radius: 12, Padding: ui.Insets{Top: 13, Right: 15, Bottom: 13, Left: 15}}
	}
	return b
}

// vrHero is vrHero: the summary card of a view.
func vrHero(title, detail, status, label string) *ui.Box {
	t := ui.Text(title, 14, ui.WeightBold, ui.ToneText)
	t.Wrap = true
	line := []ui.Widget{t}
	if status != "" {
		line = append(line, vrStatus(status, label))
	}
	b := ui.VBox(4, vrLine(true, line...), vrNote(detail))
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: softBlue(x), GradTo: x.Theme.Panel, Deg: 105, Border: x.Theme.Border, BorderW: 1, Radius: 12, Padding: ui.Insets{Top: 13, Right: 15, Bottom: 13, Left: 15}}
	}
	return b
}

// vrEntry is .vr-entry: a block under a rule inside a panel.
func vrEntry(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(9, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 12}, Border: x.Theme.Border, BorderW: 1, BorderSides: &[4]bool{true, false, false, false}}
	}
	return b
}

// vrActions is .vr-actions: buttons at the right.
func vrActions(kids ...ui.Widget) *ui.Box {
	b := ui.HBox(0, ui.Spacer(), ui.HBox(10, kids...))
	b.Align = ui.AlignCenter
	return b
}

// vrFields is .vr-fields: fields side by side.
func vrFields(kids ...ui.Widget) ui.Widget { return newAutoGrid(190, 10, kids...) }

// vrIn is one .vr-field's input: a text field or a select.
type vrIn struct {
	tf  *ui.TextField
	sel *ui.Select
	box ui.Widget
}

func (i *vrIn) val() string {
	if i == nil {
		return ""
	}
	if i.sel != nil {
		return i.sel.Value
	}
	return strings.TrimSpace(i.tf.Value)
}

// vrField is vrField: a labeled text field, or a select when opts are given.
func vrField(title, value string, opts [][2]string, hint string, onChange func()) *vrIn {
	in := &vrIn{}
	var w ui.Widget
	if opts != nil {
		var o []ui.Option
		for _, p := range opts {
			o = append(o, ui.Option{Value: p[0], Text: p[1]})
		}
		in.sel = pageSelect(o, value)
		in.sel.Label = title
		in.sel.Height, in.sel.FontSize, in.sel.Pad = 35, 12.22, 10
		in.sel.OnChange = func(string) {
			if onChange != nil {
				onChange()
			}
		}
		w = in.sel
	} else {
		in.tf = ui.NewTextField(hint, func(string) {
			if onChange != nil {
				onChange()
			}
		})
		in.tf.Value = value
		in.tf.Label = title
		in.tf.Search = false
		in.tf.Height, in.tf.FontSize, in.tf.Pad = 35.8, 12.22, 10
		w = in.tf
	}
	w.Base().Grow = 1
	in.box = ui.VBox(4, ui.Text(title, 12.22, 550, ui.ToneText), w)
	return in
}

// vrSummary is vrSummary: the readiness check behind a view.
func (v *vrWin) vrSummary(id string) []ui.Widget {
	for _, c := range v.data.Readiness.Checks {
		if c.ID != id {
			continue
		}
		d := c.Detail
		if c.Exception != nil {
			d += " Exception approved by " + c.Exception.Owner + " until " + v.when(c.Exception.Expires) + "."
		}
		return []ui.Widget{vrHero(c.Title, d, c.Status, "")}
	}
	return nil
}

// linkFinding is vrLinkFinding: Add finding for a result that did not pass.
func (v *vrWin) linkFinding(category, status, at, name string) ui.Widget {
	if status == "" || status == "pass" || status == "na" || v.data.Review == nil {
		return nil
	}
	var match []VrLink
	for _, l := range v.data.Links {
		if l.Category == category && l.At == at && strings.HasSuffix(l.Label, " · "+name) {
			match = append(match, l)
		}
	}
	if len(match) != 1 {
		return nil
	}
	l := match[0]
	return ui.SecondaryButton("Add finding", "", func() { v.editFinding("new", &l) })
}

// editFinding is vrEditFinding.
func (v *vrWin) editFinding(id string, link *VrLink) {
	v.tab, v.follow, v.link = "findings", id, link
	v.draw()
	v.message("", false)
}

// vrTick gives a tick box this window's size of text.
func vrTick(c *ui.Checkbox) *ui.Checkbox {
	c.FontSize, c.Side, c.Gap = 13, 13, 8
	return c
}

// vrFold is a <summary> of this window, whose content opens as a right-side
// drawer (rule 330).
func (v *vrWin) vrFold(label, title string, body func() ui.Widget) *ui.LinkButton {
	b := ui.NewLinkButton(label, func() {
		d := ui.NewDrawer(title, body())
		d.Width = 560
		d.Open(v.r.ctx)
	})
	b.Fold, b.Size, b.Ink, b.DarkInk = true, 13, ui.Hex("#164fc0"), ui.Hex("#9ecaff")
	return b
}

// vrDetailsLink is a fold inside a panel, under a line of its own.
func (v *vrWin) vrDetailsLink(label, title string, body func() ui.Widget) ui.Widget {
	b := ui.VBox(0, ui.HBox(0, v.vrFold(label, title, body), ui.Spacer()))
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 12, Bottom: 3}, Border: x.Theme.Border, BorderW: 1, BorderSides: ui.Sides(true, false, false, false)}
	}
	return b
}

// vrFoldPanel is a fold that is a panel itself.
func (v *vrWin) vrFoldPanel(label, title string, body func() ui.Widget) ui.Widget {
	return vrPanel(spaceOver(3, 12, ui.HBox(0, v.vrFold(label, title, body), ui.Spacer())))
}

// KeyParts are the sections.
func (n *vrNav) KeyParts() []ui.Rect {
	if n.disabled || n.onPick == nil {
		return nil
	}
	return n.rects
}
