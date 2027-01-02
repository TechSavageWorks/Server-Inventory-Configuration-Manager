package screens

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Application recovery tests (trialOpen, #trialDialog, recovery_trial.go):
// a historical owner report kept apart from readiness and cutover. Only
// Record starting state and Check servers and save read live state; the
// form never changes a provider.

// TrialRun is trialRun.
type TrialRun struct {
	ID         string   `json:"id"`
	Method     string   `json:"method"`
	SourceName string   `json:"sourceName"`
	TargetName string   `json:"targetName"`
	Version    string   `json:"version"`
	Drives     []string `json:"drives"`
	Started    string   `json:"started"`
	Opening    string   `json:"opening"`
}

// TrialCheck is trialCheck.
type TrialCheck struct {
	Label  string `json:"label"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// TrialResult is trialResult.
type TrialResult struct {
	Run       TrialRun     `json:"run"`
	Finished  string       `json:"finished"`
	Owner     string       `json:"owner"`
	Reference string       `json:"reference"`
	Digest    string       `json:"digest"`
	Outcome   string       `json:"outcome"`
	Closing   string       `json:"closing"`
	Checks    []TrialCheck `json:"checks"`
}

// TrialHistory is trialHistory.
type TrialHistory struct {
	Sequence uint64        `json:"sequence"`
	Pending  *TrialRun     `json:"pending"`
	Results  []TrialResult `json:"results"`
}

// TrialField is trialField.
type TrialField struct {
	Group string `json:"group"`
	Key   string `json:"key"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

type trialReply struct {
	History *TrialHistory `json:"history"`
	Fields  []TrialField  `json:"fields"`
	Preview *TrialResult  `json:"preview"`
	Do      string        `json:"do"`
	Next    string        `json:"next"`
}

var trialMethods = []struct{ id, label, help string }{
	{"storage-replica", "Storage Replica", "Begin while both servers hold a healthy relationship. After the storage owner returns the volumes to file copies, compare the two file manifests. Run a fresh full comparison and pause again before saving."},
	{"sql", "SQL Server availability group", "Begin with synchronized copies. The DBA controls the switch and return. Keep the client commit list, the unfinished ID, queue readings and integrity results for each stage."},
	{"exchange", "Exchange mailbox database", "Begin with a healthy passive copy. The Exchange owner controls activation and return. Keep a queue report and unique inbound and outbound test tags for all three stages."},
	{"restore", "VSS or clean-stop restore", "Use a paused file job without a native copy. Record writer or clean-stop evidence, a rejected failure case, the isolated restore log and a client transaction."},
}

func trialName(m string) string {
	for _, x := range trialMethods {
		if x.id == m {
			return x.label
		}
	}
	return "Recovery test"
}

func trialOutcome(r TrialResult) string {
	switch r.Outcome {
	case "matched":
		return "Report matched"
	case "review":
		return "Needs review"
	}
	return "Incomplete"
}

type trialGroup struct {
	name   string
	fields []TrialField
}

type trialWin struct {
	r                  *Replicate
	agent, job, target string
	method             string
	busy, closed       bool
	dirty              bool
	history            *TrialHistory
	preview            *TrialResult
	groups             []trialGroup
	values             map[string]string
	step               int
	d                  *ui.Drawer
	body               *ui.Box
	note               *ui.Label
	buttons            []*ui.Button
	sel                *ui.Select
}

// canTrial is the page's canView for #rpTrialOpen: a file job with no disks
// and no more targets.
func canTrial(spec RpSpec) bool {
	return spec.FilesOnly && len(spec.Disks) == 0 && len(spec.Also) == 0
}

// openTrial is trialOpen for the job.
func (r *Replicate) openTrial(agent, job string) *trialWin {
	_, j, ok := r.job(agent, job)
	if r.ctx == nil || !ok || !j.Spec.FilesOnly {
		return nil
	}
	target, pl, _ := r.growJobInfo(agent, job)
	if target == "_local" {
		target = ""
	}
	method := "restore"
	if m := trialHeldMethod(j.Status.Native); m != "" {
		method = m
	} else if pl != nil && len(pl.Native) > 0 {
		var w struct {
			Plan *struct {
				Method string `json:"method"`
			} `json:"plan"`
		}
		if readJSON(pl.Native, &w) == nil && w.Plan != nil && w.Plan.Method != "" {
			method = w.Plan.Method
		}
	}
	v := &trialWin{r: r, agent: agent, job: job, target: target, method: method, values: map[string]string{}}
	v.body = ui.VBox(13)
	v.note = trialNoteText("")
	name := j.Spec.Name
	if name == "" {
		name = job
	}
	v.d = ui.NewDrawer("Application recovery tests", v.body).Center(750)
	v.d.SetSub(name)
	v.d.SetLook(ui.DrawerLook{Mark: "M9 5H5v16h14V5h-4M9 3h6v4H9zM8 14l3 3 5-6", Title: 19, TitleMin: 17.55, SubSize: 12.35,
		PadX: [3]float64{14, 2, 22}, HeadTop: 14, HeadBottom: 14, BodyTop: 17, BodyBottom: 17, FootY: 12})
	v.d.SetFootLead(grow(v.note), nil)
	v.d.OnClose = func() { v.closed = true }
	// trialClose: never while a request runs; unsaved fields ask first.
	v.d.Hold = func(close func()) bool {
		if v.busy {
			return true
		}
		if v.dirty {
			r.ask("Discard unsaved report fields?", []string{"The test will remain open. You can re-enter the report when you return."}, "Discard fields", false, close)
			return true
		}
		return false
	}
	v.d.Open(r.ctx)
	v.request("history")
	return v
}

func trialHeldMethod(native any) string {
	if m, ok := native.(map[string]any); ok {
		if s, ok := m["method"].(string); ok {
			return s
		}
	}
	return ""
}

func (v *trialWin) say(s string, bad bool) {
	v.note.Text, v.note.Tone = s, ui.ToneMuted
	if bad {
		v.note.Tone = ui.ToneBad
	}
	v.r.relayout()
}

func (v *trialWin) setButtons(b ...*ui.Button) {
	v.buttons = b
	ws := make([]ui.Widget, len(b))
	for i := range b {
		ws[i] = b[i]
	}
	v.d.SetButtons(ws...)
}

func (v *trialWin) setBusy(on bool) {
	v.busy = on
	for _, b := range v.buttons {
		b.Disabled = on
	}
	v.r.relayout()
}

var trialBusyText = map[string]string{"history": "Opening test history…", "begin": "Checking both servers…", "preview": "Comparing the report…", "finish": "Checking both servers before saving…", "end": "Saving the incomplete result…"}

// request is trialRequest: POST /api/repl/recovery-trial.
func (v *trialWin) request(action string) {
	if v.closed || v.busy {
		return
	}
	q := map[string]any{"agent": v.agent, "job": v.job, "target": v.target, "action": action, "sequence": uint64(0)}
	if v.history != nil {
		q["sequence"] = v.history.Sequence
	}
	if action == "begin" {
		q["method"] = v.method
	}
	if v.history != nil && v.history.Pending != nil {
		q["id"] = v.history.Pending.ID
		switch action {
		case "end":
			q["values"] = map[string]string{"owner": v.values["owner"], "reference": v.values["reference"]}
		case "preview", "finish":
			vals := map[string]string{}
			for k, x := range v.values {
				vals[k] = x
			}
			q["values"] = vals
		}
		if action == "finish" && v.preview != nil {
			q["digest"] = v.preview.Digest
		}
	}
	v.setBusy(true)
	v.say(trialBusyText[action], false)
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		var out trialReply
		err := v.r.api.Post(ctx, "/api/repl/recovery-trial", q, &out)
		v.r.onUI(func() {
			if v.closed {
				return
			}
			v.setBusy(false)
			if err != nil || out.History == nil {
				msg := "The check could not be completed."
				if err != nil {
					msg = err.Error()
				}
				if why := firstNonEmpty(out.Do, out.Next); why != "" {
					msg += " " + why
				}
				v.say(msg, true)
				if v.history == nil {
					v.setButtons(ui.PrimaryButton("Try again", func() { v.request("history") }))
				}
				return
			}
			v.history, v.preview = out.History, out.Preview
			if action != "preview" {
				v.values, v.dirty, v.step = map[string]string{}, false, 0
			}
			v.groups = nil
			for _, f := range out.Fields {
				if n := len(v.groups); n == 0 || v.groups[n-1].name != f.Group {
					v.groups = append(v.groups, trialGroup{name: f.Group})
				}
				g := &v.groups[len(v.groups)-1]
				g.fields = append(g.fields, f)
			}
			v.render()
			if action == "finish" || action == "end" {
				v.say("Result saved in this console’s job history.", false)
			}
		})
	}()
}

// render is trialRender.
func (v *trialWin) render() {
	v.body.Children = nil
	v.setButtons()
	v.say("", false)
	run := v.history.Pending
	if run == nil {
		v.start()
	} else {
		v.body.Children = append(v.body.Children, trialNoteText(trialName(run.Method)+" · Started "+FmtWhen(run.Started, v.r.Now(), false)+" · Version "+run.Version), trialRoute(*run))
		if v.preview != nil {
			v.review(*run)
		} else {
			v.form(*run)
		}
	}
	v.r.relayout()
}

// trialNoteText is .trial-note: the window's quiet lines.
func trialNoteText(s string) *ui.Label {
	l := mutedVar(ui.Text(s, 12.35, ui.WeightNormal, ui.ToneMuted))
	l.Wrap = true
	return l
}

// trialText is the window's own text.
func trialText(s string, weight int) *ui.Label {
	l := ui.Text(s, 13, weight, ui.ToneText)
	l.Wrap = true
	return l
}

// trialField is .vm-field in this window: its name in semibold over the input.
func trialField(label string, w ui.Widget) ui.Widget {
	return ui.VBox(5, trialText(label, ui.WeightSemibold), w)
}

// trialSoft is a box on the soft accent color (.trial-route, .nrp-callout).
func trialSoft(b *ui.Box) *ui.Box {
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: softBlue(x), Radius: 10, Padding: ui.Insets{Top: 12, Right: 14, Bottom: 12, Left: 14}}
	}
	return b
}

// trialRoute is .trial-route: the two servers in halves, an arrow between.
func trialRoute(run TrialRun) ui.Widget {
	side := func(cap, name string) ui.Widget {
		return ui.VBox(0, trialNoteText(cap), trialText(name, ui.WeightBold))
	}
	g := &trialHalves{*newEqualCols(2, 14+21+14)}
	g.Top = true
	g.Children = []ui.Widget{side("Source", run.SourceName), side("Destination", run.TargetName)}
	return trialSoft(ui.VBox(0, g))
}

// trialHalves is the route's two equal halves with the arrow between them.
type trialHalves struct{ equalCols }

func (h *trialHalves) Paint(x *ui.Ctx, c ui.Canvas) {
	h.equalCols.Paint(x, c)
	b := h.Bounds
	m := nrpMark{path: nrpArrowMark}
	m.Bounds = ui.Rect{X: b.X + (b.W-21)/2, Y: b.Y, W: 21, H: b.H}
	m.Paint(x, c)
}

// trialChecks is .trial-results: each check under a line, those that need
// review first.
func trialChecks(checks []TrialCheck) ui.Widget {
	cs := append([]TrialCheck(nil), checks...)
	sort.SliceStable(cs, func(a, b int) bool { return !cs[a].OK && cs[b].OK })
	box := ui.VBox(0)
	box.Style.Padding.Top = 8
	for _, c := range cs {
		text, fill, ink := "Met", "#def6e9", "#166347"
		if !c.OK {
			text, fill, ink = "Review", "#fff0cc", "#794905"
		}
		l := inked(ui.Text(text, 11.7, 650, ui.ToneText), ink)
		l.LineHeight = 1.5
		badge := ui.HBox(0, l)
		badge.FixedW, badge.Justify = 75.4, ui.AlignCenter
		badge.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), Radius: 6, Padding: ui.Insets{Top: 2, Right: 4, Bottom: 2, Left: 4}}
		}
		txt := ui.VBox(0, trialText(c.Label, ui.WeightNormal))
		if c.Detail != "" {
			d := trialNoteText(c.Detail)
			d.Size = 11.96
			txt.Children = append(txt.Children, d)
		}
		row := ui.HBox(8, badge, grow(txt))
		row.Align = ui.AlignStart
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Border: x.Theme.Border, BorderW: 1, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 8, Bottom: 7}}
		}
		box.Children = append(box.Children, row)
	}
	return box
}

func trialHead(s string) ui.Widget { return ui.Text(s, 14.69, 650, ui.ToneText) }

// historyList is trialHistoryList: up to 20 results, each opening in a
// right-side drawer (rule 330).
func (v *trialWin) historyList() {
	rows := v.history.Results
	if len(rows) == 0 {
		return
	}
	v.body.Children = append(v.body.Children, trialHead("Recent results"), trialNoteText("Up to 20 historical results from this console. A past test cannot confirm the current copy or approve a takeover."))
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		label := trialOutcome(r) + " · " + trialName(r.Run.Method) + " · " + r.Reference + " · " + FmtWhen(r.Finished, v.r.Now(), false)
		v.body.Children = append(v.body.Children, trialRecord(label, func() { v.openResult(r) }))
	}
}

// trialRecord is a past result's card (.trial-record's summary).
func trialRecord(label string, open func()) ui.Widget {
	l := foldText(label, 13, true, "#1b2333", open)
	l.Size = 13
	b := ui.HBox(0, l, ui.Spacer())
	b.OnClick = open
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Panel, Border: x.Theme.Border, BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 12, Right: 14, Bottom: 12, Left: 14}}
	}
	return b
}

func (v *trialWin) openResult(r TrialResult) {
	run := r.Run
	body := ui.VBox(13, trialNoteText(r.Owner+" · Started "+FmtWhen(run.Started, v.r.Now(), false)+" · Version "+run.Version), trialRoute(run), trialText(strings.TrimSpace(run.Opening+" "+r.Closing), ui.WeightNormal))
	if r.Digest != "" {
		body.Children = append(body.Children, trialNoteText("Report fingerprint · "+r.Digest))
	}
	if len(r.Checks) > 0 {
		body.Children = append(body.Children, trialChecks(r.Checks))
	}
	d := ui.NewDrawer(trialOutcome(r)+" · "+trialName(run.Method), body)
	d.Width = 560
	d.SetSub(r.Reference + " · " + FmtWhen(r.Finished, v.r.Now(), false))
	d.Open(v.r.ctx)
}

// start is trialStart.
func (v *trialWin) start() {
	opts := make([]ui.Option, len(trialMethods))
	for i, m := range trialMethods {
		opts[i] = ui.Option{Value: m.id, Text: m.label}
	}
	help := ui.VBox(0)
	explain := func() {
		for _, m := range trialMethods {
			if m.id == v.method {
				help.Children = []ui.Widget{trialSoft(ui.VBox(0, trialText(m.help, ui.WeightNormal)))}
			}
		}
		v.r.relayout()
	}
	v.sel = trialSelect(opts, v.method)
	v.sel.OnChange = func(s string) { v.method = s; explain() }
	explain()
	v.body.Children = append(v.body.Children, trialHead("Record a recovery test"),
		trialNoteText("Use a disposable pair with matching versions. Pause the saved job on both Windows servers. The application owner runs the test and keeps the original report."),
		trialField("Test type", v.sel), help)
	v.historyList()
	v.setButtons(ui.PrimaryButton("Record starting state", func() { v.request("begin") }))
	v.say("Checking status leaves roles, copies and services unchanged.", false)
}

// trialSelect is a select of this window, 38 px high.
func trialSelect(opts []ui.Option, value string) *ui.Select {
	s := pageSelect(opts, value)
	s.Height, s.FontSize, s.Pad = 38, 13, 15
	return s
}

// field is the page's trialField.
func (v *trialWin) field(f TrialField, run TrialRun) ui.Widget {
	changed := func(s string) {
		v.values[f.Key], v.dirty, v.preview = s, true, nil
	}
	var opts []ui.Option
	switch f.Kind {
	case "host":
		opts = []ui.Option{{Value: run.SourceName, Text: run.SourceName}, {Value: run.TargetName, Text: run.TargetName}}
	case "coordination":
		opts = []ui.Option{{Value: "writer", Text: "VSS writer"}, {Value: "stop", Text: "Documented clean stop"}, {Value: "none", Text: "Uncoordinated snapshot"}}
	case "state":
		opts = []ui.Option{{Value: "stable", Text: "Writer stable"}, {Value: "stopped", Text: "Drained and stopped"}, {Value: "failed", Text: "Failed or unknown"}}
	}
	switch {
	case f.Kind == "confirm":
		c := ui.NewCheckbox(f.Label, v.values[f.Key] == "yes", func(on bool) {
			if on {
				changed("yes")
			} else {
				changed("")
			}
		})
		c.ID = "trial_" + f.Key
		c.FontSize, c.Side, c.Wrap = 13, 17, true
		return c
	case f.Kind == "ids":
		a := ui.NewTextArea("One per line or comma-separated", changed)
		a.Mono, a.FontSize, a.MinH = true, 13, 70
		a.Rows, a.Value, a.ID = 2, v.values[f.Key], "trial_"+f.Key
		return trialField(f.Label, a)
	case opts != nil:
		s := trialSelect(append([]ui.Option{{Value: "", Text: "Choose…"}}, opts...), v.values[f.Key])
		s.OnChange, s.ID = changed, "trial_"+f.Key
		return trialField(f.Label, s)
	}
	ph := map[string]string{"digest": "64 hexadecimal characters", "letters": "D, E", "count": "Enter the recorded value"}[f.Kind]
	in := formInput(ph, 0)
	in.Height, in.FontSize, in.Pad = 38, 13, 11
	in.SetValue(v.values[f.Key])
	in.OnChange, in.ID = changed, "trial_"+f.Key
	return trialField(f.Label, in)
}

// owner is trialOwner: the owner and the reference are needed first.
func (v *trialWin) owner() bool {
	if strings.TrimSpace(v.values["owner"]) != "" && strings.TrimSpace(v.values["reference"]) != "" {
		return true
	}
	v.say("Enter the owner and the report or ticket ID.", true)
	return false
}

// form is trialForm: one group of the report a step.
func (v *trialWin) form(run TrialRun) {
	if v.step >= len(v.groups) {
		v.say("Reopen the test to load the report fields.", true)
		return
	}
	g := v.groups[v.step]
	bar := &progressBar{Pct: (v.step + 1) * 100 / len(v.groups)}
	v.body.Children = append(v.body.Children, ui.HBox(10, mutedVar(ui.Text(fmt.Sprintf("Step %d of %d", v.step+1, len(v.groups)), 12.09, ui.WeightNormal, ui.ToneMuted)), grow(bar)), trialHead(g.name))
	hasIDs := false
	for _, f := range g.fields {
		hasIDs = hasIDs || f.Kind == "ids"
	}
	switch {
	case v.step == 0:
		v.body.Children = append(v.body.Children, trialNoteText(run.Opening+" Keep the original report with the owner. Enter only short references, with no passwords or customer data."))
	case hasIDs && run.Method == "sql":
		v.body.Children = append(v.body.Children, trialNoteText("Include every earlier commit and each new client write. Never include the unfinished transaction."))
	case hasIDs:
		v.body.Children = append(v.body.Children, trialNoteText("Use different test tags for every stage and direction. Leave out mail addresses and message contents."))
	case run.Method == "restore":
		v.body.Children = append(v.body.Children, trialNoteText("Mapped source drives · "+strings.Join(run.Drives, ", ")+". A missed writer or volume leaves the recovery unconfirmed."))
	case run.Method == "storage-replica":
		v.body.Children = append(v.body.Children, trialNoteText("Complete the authorized return and full file comparison before saving. Storage checks alone cannot establish database consistency."))
	}
	// .trial-grid: two columns; wide fields (confirm, digest, host) take a row.
	var half []ui.Widget
	flush := func() {
		for len(half) > 0 {
			g := newEqualCols(2, 12)
			g.Top = true
			n := 2
			if len(half) < 2 {
				n = len(half)
			}
			g.Children = append(g.Children, half[:n]...)
			if n == 1 {
				g.Children = append(g.Children, ui.Spacer())
			}
			v.body.Children = append(v.body.Children, g)
			half = half[n:]
		}
	}
	for _, f := range g.fields {
		w := v.field(f, run)
		if f.Kind == "confirm" || f.Kind == "digest" || f.Kind == "host" {
			flush()
			v.body.Children = append(v.body.Children, w)
			continue
		}
		half = append(half, w)
	}
	flush()
	last := v.step == len(v.groups)-1
	var btns []*ui.Button
	if v.step == 0 {
		btns = append(btns, ui.SecondaryButton("End incomplete", "", func() {
			if !v.owner() {
				return
			}
			v.r.ask("Close this test as incomplete?", []string{"Save the owner and reference only. This leaves every replication setting and hold in place."}, "End incomplete", false, func() { v.request("end") })
		}))
		v.historyList()
	} else {
		btns = append(btns, ui.SecondaryButton("Back", "", func() { v.step--; v.render() }))
	}
	nextText := "Next"
	if last {
		nextText = "Compare report"
	}
	btns = append(btns, ui.PrimaryButton(nextText, func() {
		if v.step == 0 && !v.owner() {
			return
		}
		if last {
			v.request("preview")
			return
		}
		v.step++
		v.render()
	}))
	v.setButtons(btns...)
	v.say("The test stays open until you save a result. Unsaved entries stay in this window.", false)
}

// review is trialReview.
func (v *trialWin) review(run TrialRun) {
	r := *v.preview
	missing := 0
	for _, c := range r.Checks {
		if !c.OK {
			missing++
		}
	}
	title, text, tone := "Owner report matched", r.Owner+" · "+r.Reference+". Both servers will be checked again before saving.", "good"
	if missing > 0 {
		title, tone = fmt.Sprintf("%d checks need review", missing), "warn"
		if missing == 1 {
			title = "One check needs review"
		}
		text = r.Owner + " · " + r.Reference + ". Return to correct the entries or record the gaps."
	}
	v.body.Children = append(v.body.Children, nrpCallout(title, text, tone),
		trialNoteText("This comparison relies on the owner’s report. It cannot confirm application consistency on its own or authorize failover."), trialChecks(r.Checks))
	save := "Check servers and save"
	if missing > 0 {
		save = "Save for review"
	}
	v.setButtons(ui.SecondaryButton("Edit report", "", func() { v.preview, v.step = nil, 0; v.render() }),
		ui.PrimaryButton(save, func() { v.request("finish") }))
	v.say("Raw test IDs and message tags stay out of history.", false)
}
