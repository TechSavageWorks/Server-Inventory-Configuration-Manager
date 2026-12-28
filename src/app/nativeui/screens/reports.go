package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Write reports is the page's #srDialog (statusreports.go): pick the
// reports (nothing ticked), what they hold and how they look, the formats,
// look at a preview, then write them into the output folder's
// Status-Reports folder. Writing reads only what this application holds
// and changes nothing.

// ReportKind is srKindInfo.
type ReportKind struct {
	ID, Title, What, For, Group, Needs string
}

// ReportFormat is srFormat.
type ReportFormat struct{ ID, Name, What string }

// ReportChoice is one option of a select the server lists.
type ReportChoice struct{ ID, Name string }

// ReportList is POST /api/servers/report {list:true}.
type ReportList struct {
	Kinds        []ReportKind   `json:"kinds"`
	Formats      []ReportFormat `json:"formats"`
	Environments []struct {
		Server, Name string
	} `json:"environments"`
	Options struct {
		Details []ReportChoice `json:"details"`
		Groups  []ReportChoice `json:"groups"`
		Sorts   []ReportChoice `json:"sorts"`
		Themes  []ReportChoice `json:"themes"`
		Accents []ReportChoice `json:"accents"`
	} `json:"options"`
}

// ReportCell, ReportTable, ReportBlock, ReportSection, ReportDoc are the
// preview's srDoc.
type ReportCell struct {
	Text, Sub, Tone string
	Bold            bool
	Badges          []string
}

type ReportTable struct {
	Columns []string `json:"columns"`
	Weights []int    `json:"weights"`
	Rows    []struct {
		Cells []ReportCell `json:"cells"`
	} `json:"rows"`
	Empty string `json:"empty"`
}

type ReportBlock struct {
	Kind  string       `json:"kind"`
	Text  string       `json:"text"`
	Pairs [][2]string  `json:"pairs"`
	Table *ReportTable `json:"table"`
	Chart *struct {
		Title, Unit string
		Bars        []struct {
			Label      string
			Value, Max float64
			Text, Tone string
		}
	} `json:"chart"`
}

type ReportSection struct {
	Title, Part, Lead, Group string
	Level                    int
	Blocks                   []ReportBlock
}

type ReportDoc struct {
	Title, Subtitle string
	Facts           [][2]string
	Tiles           []struct{ Value, Label, Detail, Tone string }
	Sections        []ReportSection
	Look            struct{ Theme, Accent, AccentHex string }
}

// ReportOptKeys is SR_OPT_KEYS.
var ReportOptKeys = []string{"detail", "since", "until", "environment", "group", "sort", "noCharts", "theme", "accent", "title", "preparedFor", "preparedBy", "notes", "logo", "skip", "hideColumns"}

// ReportSteps is SR_STEPS.
var ReportSteps = []string{"Reports", "Options", "Formats", "Preview", "Written"}

var reportGroups = [][2]string{{"migration", "Migration"}, {"environment", "Environment, as it runs now"}, {"operations", "Operations and audit"}}

// Reports is the wizard.
type Reports struct {
	api    API
	Places *Places
	Post   func(func())
	ctx    *ui.Ctx

	step     int
	list     *ReportList
	err      string
	picked   map[string]bool
	fpicked  map[string]bool
	opt      map[string]any
	preview  string
	docs     map[string]*ReportDoc
	shapes   map[string]*reportShape
	written  map[string]any
	busy     bool
	building bool

	dlg     *ui.Dialog
	stepper *ui.Stepper
	body    *ui.Box
	scroll  *ui.Scroll
	foot    *ui.WizardFooter
	back    *ui.Button
	next    *ui.Button
	frame   *ui.Box
	// closed is set once the Write reports window closed.
	closed bool
	// src chooses or opens the source environment reports read (#sr-src).
	src *SourcePicker
	// OnDone is the embedded wizard's Done (back to the Report Viewer).
	OnDone func()
}

// OpenReports opens Write reports (srOpen).
func OpenReports(x *ui.Ctx, api API, places *Places, post func(func())) *Reports {
	r := newReports(api, places, post)
	r.ctx = x
	r.scroll.Between = wizardStepH
	r.dlg = ui.NewDialog("Write reports", r.frame)
	wizardWindow(r.dlg)
	r.dlg.OnClose = func() { r.closed = true }
	r.dlg.Show(x)
	r.why("Reading the reports this version writes…", false)
	r.render()
	r.loadList()
	return r
}

// NewEmbeddedReports is the same wizard inside Reports > Generate reports
// (srOpenEmbedded): Done goes back to the Report Viewer and reads the
// saved reports again (OnDone).
func NewEmbeddedReports(api API, places *Places, post func(func())) *Reports {
	r := newReports(api, places, post)
	r.frame.Grow = 1
	return r
}

// Frame is the wizard's step bar, body and footer.
func (r *Reports) Frame() ui.Widget { return r.frame }

// Open starts the embedded wizard again when it has never read its list
// or has written its reports (srOpenEmbedded).
func (r *Reports) Open(x *ui.Ctx) {
	r.ctx = x
	if r.list == nil || r.written != nil {
		kinds, formats, options := r.remembered()
		_ = kinds
		r.step, r.picked, r.fpicked, r.preview, r.docs, r.written, r.err = 0, map[string]bool{}, map[string]bool{}, "", map[string]*ReportDoc{}, nil, ""
		r.opt = map[string]any{}
		for _, f := range formats {
			r.fpicked[f] = true
		}
		for _, k := range ReportOptKeys {
			if v, ok := options[k]; ok {
				r.opt[k] = v
			}
		}
	}
	if r.list == nil {
		r.why("Reading the reports this version writes…", false)
		r.loadList()
	}
	r.render()
}

func newReports(api API, places *Places, post func(func())) *Reports {
	r := &Reports{api: api, Places: places, Post: post, picked: map[string]bool{}, fpicked: map[string]bool{}, opt: map[string]any{}, docs: map[string]*ReportDoc{}, shapes: map[string]*reportShape{}}
	kinds, formats, options := r.remembered()
	_ = kinds
	for _, f := range formats {
		r.fpicked[f] = true
	}
	for _, k := range ReportOptKeys {
		if v, ok := options[k]; ok {
			r.opt[k] = v
		}
	}
	r.stepper = ui.NewStepper(ReportSteps...)
	r.stepper.OnPick = func(i int) {
		if r.busy || !r.canGo(i) || (r.written != nil && i < 4) {
			return
		}
		r.step = i
		if i == 1 {
			r.loadList()
		}
		r.render()
	}
	r.body = ui.VBox(10)
	r.scroll = ui.NewScroll(r.body)
	r.scroll.Grow = 1
	r.back = ui.SecondaryButton("Back", "", func() {
		if r.step > 0 && !r.busy {
			r.step--
			r.render()
		}
	})
	r.next = ui.PrimaryButton("Next", r.onNext)
	r.foot = ui.NewWizardFooter(r.next)
	r.foot.Children = append([]ui.Widget{r.back}, r.foot.Children...)
	r.frame = ui.VBox(10, r.stepper, r.scroll, r.foot)
	return r
}

func (r *Reports) post(fn func()) {
	if r.Post != nil {
		r.Post(fn)
	} else {
		fn()
	}
}

func (r *Reports) relayout() {
	if r.ctx != nil && r.ctx.UI != nil {
		r.ctx.UI.Layout()
	}
}

// remembered is srRemembered: last time's kinds, formats and options.
func (r *Reports) remembered() (kinds, formats []string, options map[string]any) {
	options = map[string]any{}
	if r.Places == nil {
		return
	}
	var v struct {
		Formats []string       `json:"formats"`
		Kinds   []string       `json:"kinds"`
		Options map[string]any `json:"options"`
	}
	_ = json.Unmarshal(r.Places.Raw("reports"), &v)
	if v.Options != nil {
		options = v.Options
	}
	return v.Kinds, v.Formats, options
}

// remember is srRemember.
func (r *Reports) remember() {
	if r.Places == nil {
		return
	}
	o := map[string]any{}
	for _, k := range ReportOptKeys {
		if k == "since" || k == "until" {
			continue
		}
		if v, ok := r.opt[k]; ok && !emptyOpt(v) {
			o[k] = v
		}
	}
	r.Places.SetRaw("reports", map[string]any{"formats": r.chosenFormatIDs(), "kinds": r.chosenIDs(), "options": o})
}

func emptyOpt(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case bool:
		return !t
	case []any:
		return len(t) == 0
	case []string:
		return len(t) == 0
	}
	return false
}

// options is srOptions: the set options only.
func (r *Reports) options() map[string]any {
	o := map[string]any{}
	for _, k := range ReportOptKeys {
		if v, ok := r.opt[k]; ok && !emptyOpt(v) {
			o[k] = v
		}
	}
	return o
}

func (r *Reports) optKey() string {
	b, _ := json.Marshal(r.options())
	return string(b)
}

func (r *Reports) chosen() []ReportKind {
	var out []ReportKind
	if r.list != nil {
		for _, k := range r.list.Kinds {
			if r.picked[k.ID] {
				out = append(out, k)
			}
		}
	}
	return out
}

func (r *Reports) chosenIDs() []string {
	out := []string{}
	for _, k := range r.chosen() {
		out = append(out, k.ID)
	}
	return out
}

func (r *Reports) chosenFormats() []ReportFormat {
	var out []ReportFormat
	if r.list != nil {
		for _, f := range r.list.Formats {
			if r.fpicked[f.ID] {
				out = append(out, f)
			}
		}
	}
	return out
}

func (r *Reports) chosenFormatIDs() []string {
	out := []string{}
	for _, f := range r.chosenFormats() {
		out = append(out, f.ID)
	}
	return out
}

// canGo is srCanGo.
func (r *Reports) canGo(i int) bool {
	switch {
	case i <= 0:
		return true
	case len(r.chosen()) == 0:
		return false
	case i >= 3 && len(r.chosenFormats()) == 0:
		return false
	case i >= 4 && r.written == nil:
		return false
	}
	return true
}

func (r *Reports) why(text string, bad bool) {
	r.foot.Say(text, bad)
}

// sourcePicker is the environment reports' own source picker (srcPicker).
func (r *Reports) sourcePicker(changed func()) *SourcePicker {
	if r.src == nil || r.src.Stopped() {
		r.src = NewSourcePicker(r.api, r.post, "Environment", "Pick a host, cluster or vCenter to report on, or sign in to one.", nil)
		r.src.Relayout = r.relayout
		r.src.Changed = changed
		// It reads while Options shows; another step or a closed window
		// ends that.
		r.src.Live = func() bool {
			return r.step == 1 && !r.closed
		}
	}
	return r.src
}

func (r *Reports) loadList() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var l ReportList
		err := r.api.Post(ctx, "/api/servers/report", map[string]any{"list": true}, &l)
		r.post(func() {
			if err != nil {
				r.err = err.Error()
			} else {
				r.err = ""
				first := r.list == nil
				r.list = &l
				if first {
					for f := range r.fpicked {
						known := false
						for _, x := range l.Formats {
							known = known || x.ID == f
						}
						if !known {
							delete(r.fpicked, f)
						}
					}
				}
			}
			r.render()
			r.relayout()
		})
	}()
}

func (r *Reports) onNext() {
	switch {
	case r.step < 3:
		if r.canGo(r.step + 1) {
			r.step++
			if r.step == 1 {
				r.loadList()
			}
			r.render()
		}
	case r.step == 3:
		r.write()
	default:
		if r.dlg != nil {
			r.dlg.Close()
		} else if r.OnDone != nil {
			r.OnDone()
		}
	}
}

// render is srRender.
func (r *Reports) render() {
	for i, st := range r.stepper.Steps {
		switch {
		case i == r.step:
			st.State = ui.StepCurrent
		case i < r.step || (i == 4 && r.written != nil):
			st.State = ui.StepDone
		case r.busy || !r.canGo(i) || (r.written != nil && i < 4):
			st.State = ui.StepTodo
		default:
			st.State = ui.StepOpen
		}
		st.Sum = ""
	}
	if n := len(r.chosen()); n > 0 && r.step > 0 {
		r.stepper.Steps[0].Sum = plural(n, "report")
	}
	if r.step > 1 {
		r.stepper.Steps[1].Sum = r.optSummary()
	}
	if f := r.chosenFormats(); len(f) > 0 && r.step > 2 {
		var n []string
		for _, x := range f {
			n = append(n, x.Name)
		}
		r.stepper.Steps[2].Sum = strings.Join(n, ", ")
	}
	r.back.Disabled = r.step == 0 || r.busy || r.step == 4
	r.back.Hidden = r.step == 4
	r.body.Children = nil
	if r.err != "" && r.list == nil {
		r.why(r.err, true)
		r.next.Disabled = true
		return
	}
	if r.list == nil {
		r.next.Disabled = true
		return
	}
	if len(r.list.Kinds) == 0 {
		r.body.Children = []ui.Widget{inked(formHelp("No reports could be listed."), "#23334b")}
		r.why("This version listed no reports. Close this window and open Write reports again; if it stays empty, export a support bundle from Help and send it in.", true)
		r.next.Disabled = true
		return
	}
	[]func(){r.stepReports, r.stepOptions, r.stepFormats, r.stepPreview, r.stepWritten}[r.step]()
}

func (r *Reports) optSummary() string {
	var bits []string
	if r.opt["detail"] == "summary" {
		bits = append(bits, "Summary")
	}
	if s, _ := r.opt["group"].(string); s != "" {
		bits = append(bits, "Grouped")
	}
	if s1, _ := r.opt["since"].(string); s1 != "" {
		bits = append(bits, "Dates")
	} else if s2, _ := r.opt["until"].(string); s2 != "" {
		bits = append(bits, "Dates")
	}
	if r.opt["theme"] == "dark" {
		bits = append(bits, "Dark")
	}
	if len(bits) == 0 {
		return "every server"
	}
	return strings.Join(bits, ", ")
}

func heading(s string) *ui.Label {
	return inked(ui.Text(s, 12.5, ui.WeightBold, ui.ToneText), "#1f2a3a")
}

// stepReports is srStepReports.
func (r *Reports) stepReports() {
	kids := []ui.Widget{heading("Which reports?")}
	tools := ui.HBox(8,
		ui.SecondaryButton("Select all", "", func() {
			for _, k := range r.list.Kinds {
				r.picked[k.ID] = true
			}
			r.render()
			r.relayout()
		}),
		ui.SecondaryButton("Select none", "", func() { r.picked = map[string]bool{}; r.render(); r.relayout() }))
	kinds, _, _ := r.remembered()
	var last []string
	for _, id := range kinds {
		for _, k := range r.list.Kinds {
			if k.ID == id {
				last = append(last, id)
			}
		}
	}
	if len(last) > 0 {
		tools.Children = append(tools.Children, ui.SecondaryButton(fmt.Sprintf("Pick last time’s (%d)", len(last)), "", func() {
			r.picked = map[string]bool{}
			for _, id := range last {
				r.picked[id] = true
			}
			r.render()
			r.relayout()
		}))
	}
	tools.Children = append(tools.Children, ui.Spacer())
	kids = append(kids, tools)
	known := map[string]bool{}
	for _, g := range reportGroups {
		known[g[0]] = true
	}
	for _, g := range append(reportGroups, [2]string{"", "Other reports"}) {
		var in []ReportKind
		for _, k := range r.list.Kinds {
			id := strings.ToLower(k.Group)
			if id == "" {
				id = "migration"
			}
			if (g[0] != "" && id == g[0]) || (g[0] == "" && !known[id]) {
				in = append(in, k)
			}
		}
		if len(in) == 0 {
			continue
		}
		kids = append(kids, inked(ui.Text(g[1], 13, ui.WeightBold, ui.ToneText), "#23334b"))
		grid := ui.NewChoiceGrid()
		grid.Multi, grid.Picked, grid.Bar = true, map[int]bool{}, 9
		for i, k := range in {
			ch := &ui.Choice{Title: k.Title, Desc: k.What, For: "For: " + k.For}
			switch {
			case k.Needs == "environment" && len(r.list.Environments) == 0:
				ch.Needs = "Needs a host, cluster or vCenter: connect one in Options."
			case k.Needs == "backups":
				ch.Needs = "Reads Backups and identity; says so when it is not signed in."
			case k.Needs == "directory":
				ch.Needs = "Reads Directory and Exchange in Discovery; says so when nothing is read yet."
			}
			grid.Choices = append(grid.Choices, ch)
			grid.Picked[i] = r.picked[k.ID]
		}
		grid.OnPick = func(i int) {
			r.picked[in[i].ID] = !r.picked[in[i].ID]
			r.render()
			r.relayout()
		}
		kids = append(kids, grid)
	}
	r.body.Children = kids
	n := len(r.chosen())
	r.next.Text, r.next.Disabled = "Next", n == 0
	if n > 0 {
		r.why(plural(n, "report")+" chosen.", false)
	} else {
		r.why("Pick one or more reports.", false)
	}
}

func (r *Reports) optString(k string) string { s, _ := r.opt[k].(string); return s }

// srField is formField with the label in this tool's ink.
func srField(label string, w ui.Widget) ui.Widget {
	f := formField(label, w)
	inked(f.Base().Children[0].(*ui.Label), "#23334b")
	return f
}

func (r *Reports) selectField(label, key string, list []ReportChoice, why string) ui.Widget {
	var opts []ui.Option
	for _, c := range list {
		opts = append(opts, ui.Option{Value: c.ID, Text: c.Name})
	}
	s := ui.NewSelect(opts, r.optString(key), func(v string) {
		r.opt[key] = v
		r.docs = map[string]*ReportDoc{}
		r.remember()
	})
	s.PageLook = true
	f := srField(label, s)
	f.Base().Tooltip = why
	return f
}

func (r *Reports) textField(label, key, placeholder string) ui.Widget {
	t := ui.NewTextField(placeholder, nil)
	t.SetValue(r.optString(key))
	t.Height = 28
	t.OnChange = func(v string) {
		r.opt[key] = v
		r.docs = map[string]*ReportDoc{}
		r.remember()
	}
	return srField(label, t)
}

// dateField is an input type=date: a day typed or picked from the calendar,
// kept as 2026-12-31. A day that is not whole yet counts as none.
func (r *Reports) dateField(label, key string) ui.Widget {
	const shows, keeps = "01/02/2006", "2006-01-02"
	parse := func(s string) (time.Time, bool) {
		s = strings.TrimSpace(s)
		for _, f := range []string{"1/2/2006", keeps} {
			if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	}
	t := ui.NewTextField("mm/dd/yyyy", nil)
	t.Height = 28
	if d, ok := parse(r.optString(key)); ok {
		t.SetValue(d.Format(shows))
	}
	t.AsWhen(ui.WhenInput{Parse: parse, Format: func(d time.Time) string { return d.Format(shows) }, Now: time.Now, DateOnly: true})
	t.OnChange = func(v string) {
		r.opt[key] = ""
		if d, ok := parse(v); ok {
			r.opt[key] = d.Format(keeps)
		}
		r.docs = map[string]*ReportDoc{}
		r.remember()
	}
	return srField(label, t)
}

// wide marks a grid cell that spans two columns (.sr-wide).
type wide struct{ ui.Widget }

func grid4(ws ...ui.Widget) ui.Widget {
	var rows []ui.Widget
	row := newEqualCols(4, 12)
	used := 0
	for _, w := range ws {
		span := 1
		if wd, ok := w.(wide); ok {
			w, span = wd.Widget, 2
		}
		if used+span > 4 {
			rows, row, used = append(rows, row), newEqualCols(4, 12), 0
		}
		row.Children = append(row.Children, w)
		row.spans = append(row.spans, span)
		used += span
	}
	if len(row.Children) > 0 {
		rows = append(rows, row)
	}
	return ui.VBox(8, rows...)
}

// equalCols lays its children in n equal columns (CSS grid
// repeat(n,1fr)), bottoms lined up so the inputs in a row line up.
type equalCols struct {
	ui.Node
	n     int
	gap   float64
	spans []int
	// Reserve, when set, is the width of one more child after the n
	// columns (a Remove button), the columns sharing the rest.
	Reserve float64
	// Top lines the columns up at the top (a grid's align-items:start)
	// instead of the bottom, where inputs line up.
	Top bool
	// Stretch makes every column as tall as the row (align-items:stretch).
	Stretch bool
	// Fill, when set, makes as many columns as fit at this least width
	// (repeat(auto-fill,minmax(Fill,1fr))).
	Fill float64
}

func (e *equalCols) fill(w float64) {
	if e.Fill > 0 {
		e.n = int(math.Max(1, math.Floor((w+e.gap)/(e.Fill+e.gap))))
	}
}

func (e *equalCols) span(i int) float64 {
	if i < len(e.spans) && e.spans[i] > 1 {
		return float64(e.spans[i])
	}
	return 1
}

func newEqualCols(n int, gap float64) *equalCols { return &equalCols{n: n, gap: gap} }

func (e *equalCols) colW(w float64) float64 {
	if e.Reserve > 0 {
		w -= e.Reserve + e.gap
	}
	return math.Max(0, (w-e.gap*float64(e.n-1))/float64(e.n))
}

func (e *equalCols) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	e.fill(avail.W)
	cw, h := e.colW(avail.W), 0.0
	for i, c := range e.Children {
		w := cw*e.span(i) + e.gap*(e.span(i)-1)
		if e.Reserve > 0 && i == e.n {
			w = e.Reserve
		}
		h = math.Max(h, ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)}).H)
	}
	return ui.Size{W: avail.W, H: h}
}

func (e *equalCols) Layout(x *ui.Ctx, r ui.Rect) {
	e.fill(r.W)
	e.Bounds = r
	cw := e.colW(r.W)
	px := r.X
	for i, c := range e.Children {
		w := cw*e.span(i) + e.gap*(e.span(i)-1)
		if e.Reserve > 0 && i == e.n {
			w = e.Reserve
		}
		h := ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)}).H
		y := r.Y + r.H - h
		if e.Top {
			y = r.Y
		}
		if e.Stretch {
			y, h = r.Y, r.H
		}
		c.Layout(x, ui.Rect{X: px, Y: y, W: w, H: h})
		px += w + e.gap
	}
}

func (e *equalCols) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &e.Node) }
func (e *equalCols) Event(*ui.Ctx, *ui.Event) bool { return false }

// stepOptions is srStepOptions (no customer choice: customer features
// were removed from the app, James 2026-12-17).
func (r *Reports) stepOptions() {
	c := r.list.Options
	envs := []ReportChoice{{"", "None open"}}
	if n := len(r.list.Environments); n > 0 {
		envs[0].Name = fmt.Sprintf("Every one open now (%d)", n)
	}
	found := false
	for _, e := range r.list.Environments {
		name := e.Name
		if name == "" {
			name = e.Server
		}
		envs = append(envs, ReportChoice{e.Server, name})
		found = found || e.Server == r.optString("environment")
	}
	if !found {
		delete(r.opt, "environment")
	}
	kids := []ui.Widget{
		heading("What the reports hold"),
		grid4(r.selectField("Environment (hosts, clusters, vCenter)", "environment", envs, ""),
			r.dateField("From (cutovers, changes, rollbacks)", "since"),
			r.dateField("To (that whole day)", "until")),
	}
	needsEnv := false
	for _, k := range r.chosen() {
		needsEnv = needsEnv || k.Needs == "environment"
	}
	if needsEnv {
		msg := "Environment reports need a host, cluster or vCenter. Open one here; nothing on it is changed."
		if len(r.list.Environments) > 0 {
			msg = "Environment reports read every host, cluster and vCenter open in Discovery. Open another here:"
		}
		reload := func() { r.docs = map[string]*ReportDoc{}; r.loadList() }
		use := ui.SecondaryButton("Use what is open now", "", reload)
		kids = append(kids, ui.VBox(8, formHelp(msg), r.sourcePicker(reload), ui.HBox(8, use, ui.Spacer())))
	}
	charts := ui.NewSelect([]ui.Option{{Value: "", Text: "Show charts"}, {Value: "off", Text: "Leave charts out"}}, "", func(v string) {
		r.opt["noCharts"] = v == "off"
		r.docs = map[string]*ReportDoc{}
		r.remember()
	})
	charts.PageLook = true
	if b, _ := r.opt["noCharts"].(bool); b {
		charts.Value = "off"
	}
	kids = append(kids, heading("How they are laid out"),
		grid4(r.selectField("Detail", "detail", c.Details, ""),
			r.selectField("Group tables by", "group", c.Groups, "Splits each table into a section per value, with a summary of the groups."),
			r.selectField("Sort rows", "sort", c.Sorts, ""),
			srField("Charts", charts)),
		heading("How they look"),
		grid4(r.textField("Title (blank: the report’s own)", "title", ""),
			r.textField("Prepared for", "preparedFor", ""),
			r.textField("Prepared by", "preparedBy", ""),
			r.selectField("Web page theme", "theme", c.Themes, "Word and PDF are always light, for printing."),
			r.selectField("Color", "accent", append([]ReportChoice{{"", "Report default"}}, c.Accents...), ""),
			wide{r.logoField()}))
	notes := ui.NewTextArea("", nil)
	notes.Rows, notes.FontSize, notes.FzMin, notes.Pad = 3, 14, 10.5, &ui.Insets{Top: 3, Right: 3, Bottom: 3, Left: 3}
	notes.SetValue(r.optString("notes"))
	notes.OnChange = func(v string) { r.opt["notes"] = v; r.docs = map[string]*ReportDoc{}; r.remember() }
	kids = append(kids, wideField("Notes at the start of every report", notes))
	r.body.Children = kids
	r.next.Text, r.next.Disabled = "Next", false
	r.why("Reports of every server. These choices are kept for next time.", false)
}

// logoField is the logo path with its Browse… button.
func (r *Reports) logoField() ui.Widget {
	t := ui.NewTextField(`C:\Logos\company.png`, nil)
	t.SetValue(r.optString("logo"))
	t.Height, t.Grow = 28, 1
	t.OnChange = func(v string) { r.opt["logo"] = v; r.docs = map[string]*ReportDoc{}; r.remember() }
	note := ui.Text("", 11.5, ui.WeightNormal, ui.ToneBad)
	note.Wrap = true
	b := PathBrowse(r.api, r.Post, t, note, PathPick{Kind: "file", Filter: "image", Title: "Choose the logo for the reports"})
	note.Hidden = true
	return ui.VBox(4, srField("Logo (PNG or JPEG, up to 1 MB)", ui.HBox(8, t, b)), note)
}

// stepFormats is srStepFormats.
func (r *Reports) stepFormats() {
	grid := ui.NewChoiceGrid()
	grid.Multi, grid.Picked = true, map[int]bool{}
	for i, f := range r.list.Formats {
		grid.Choices = append(grid.Choices, &ui.Choice{Title: f.Name, Desc: f.What})
		grid.Picked[i] = r.fpicked[f.ID]
	}
	grid.OnPick = func(i int) {
		id := r.list.Formats[i].ID
		r.fpicked[id] = !r.fpicked[id]
		r.remember()
		r.render()
		r.relayout()
	}
	r.body.Children = []ui.Widget{heading("Save them as"), grid}
	f := r.chosenFormats()
	r.next.Text, r.next.Disabled = "Preview", len(f) == 0
	if len(f) == 0 {
		r.why("Pick one or more formats.", false)
		return
	}
	var n []string
	for _, x := range f {
		n = append(n, x.Name)
	}
	r.why("Reports of every server, as "+strings.Join(n, ", ")+".", false)
}

// stepPreview is srStepPreview.
func (r *Reports) stepPreview() {
	chosen := r.chosen()
	ok := false
	for _, k := range chosen {
		ok = ok || k.ID == r.preview
	}
	if !ok {
		r.preview = chosen[0].ID
	}
	tabs := ui.HBox(6)
	tabs.Wrap, tabs.RowGap = true, 6
	for _, k := range chosen {
		k := k
		var b *ui.Button
		if k.ID == r.preview {
			b = ui.PrimaryButton(k.Title, nil)
		} else {
			b = ui.SecondaryButton(k.Title, "", nil)
		}
		b.OnClick = func() { r.preview = k.ID; r.render(); r.relayout() }
		tabs.Children = append(tabs.Children, b)
	}
	kids := []ui.Widget{tabs}
	if s := r.shapes[r.preview]; s != nil && len(s.parts)+len(s.cols) > 0 {
		kids = append(kids, &NoteBox{Node: ui.Node{Children: []ui.Widget{hbFold("Sections and columns", 12.5, true, "#334156", r.openShape)}}, Fill: ui.Hex("#fbfcfe"), Line: ui.Hex("#dbe3ed"), Pad: ui.Insets{Top: 4, Right: 7, Bottom: 4, Left: 7}})
	}
	key := r.preview + "\\x00" + r.optKey()
	if doc := r.docs[key]; doc != nil {
		kids = append(kids, NewReportPreview(doc, r.optString("logo") != "", r.scroll))
	} else {
		kids = append(kids, formHelp("Building the preview…"))
		if !r.building {
			r.building = true
			// The options are read here: they can change while the preview is built.
			want, opts := r.preview, r.options()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				var out struct {
					Doc *ReportDoc `json:"doc"`
				}
				err := r.api.Post(ctx, "/api/servers/report", map[string]any{"preview": want, "customer": "", "options": opts}, &out)
				r.post(func() {
					r.building = false
					if err != nil {
						r.why("The preview could not be built: "+err.Error(), true)
						return
					}
					if out.Doc != nil {
						r.docs[key] = out.Doc
						r.noteParts(want, out.Doc)
					}
					if r.step == 3 {
						r.render()
						r.relayout()
					}
				})
			}()
		}
	}
	r.body.Children = kids
	files := len(chosen) * len(r.chosenFormats())
	r.next.Text, r.next.Disabled = "Write "+plural(files, "file"), r.busy
	if r.busy {
		r.why("Writing the reports…", false)
	} else {
		r.why("They go to the Status-Reports folder of the output folder. Nothing on any server is changed.", false)
	}
}

// write is srWrite.
func (r *Reports) write() {
	if r.busy {
		return
	}
	r.busy = true
	r.remember()
	r.render()
	body := map[string]any{"customer": "", "kinds": r.chosenIDs(), "formats": r.chosenFormatIDs(), "options": r.options()}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		out := map[string]any{}
		err := r.api.Post(ctx, "/api/servers/report", body, &out)
		r.post(func() {
			r.busy = false
			if err != nil {
				r.render()
				r.why(err.Error(), true)
				r.relayout()
				return
			}
			r.written, r.step = out, 4
			r.render()
			r.relayout()
		})
	}()
}

func (r *Reports) formatName(id string) string {
	for _, f := range r.list.Formats {
		if f.ID == id {
			return f.Name
		}
	}
	return id
}

// stepWritten is srStepWritten.
func (r *Reports) stepWritten() {
	files := jvList(r.written["files"])
	kids := []ui.Widget{heading("Wrote " + plural(len(files), "file") + " about every server")}
	if e, _ := r.written["error"].(string); e != "" {
		l := ui.Text(e, 12, ui.WeightNormal, ui.ToneBad)
		l.Wrap = true
		kids = append(kids, l)
	}
	status := ui.Text(" ", 12, ui.WeightNormal, ui.ToneMuted)
	status.Wrap = true
	for i, f := range files {
		m, _ := f.(map[string]any)
		title, _ := m["title"].(string)
		format, _ := m["format"].(string)
		name, _ := m["name"].(string)
		kind := fmt.Sprintf("statusreport:%d", i)
		t := ui.Text(title+" · "+r.formatName(format), 12, ui.WeightSemibold, ui.ToneText)
		n := ui.Text(name, 11.5, ui.WeightNormal, ui.ToneMuted)
		n.Grow, n.Shrink = 1, true
		kids = append(kids, ui.HBox(8, t, n,
			ui.SecondaryButton("Open", "", func() { r.openKind(kind, status) }),
			ui.SecondaryButton("Save as…", "", func() { r.saveCopy(kind, status) })))
	}
	folder, _ := r.written["folder"].(string)
	kids = append(kids, ui.HBox(8, ui.SecondaryButton("Open folder", "", func() { r.openKind("asreportfolder", status) }), ui.Text(folder, 11.5, ui.WeightNormal, ui.ToneMuted), ui.Spacer()), status)
	r.body.Children = kids
	r.next.Text, r.next.Disabled = "Done", false
	r.why("Write more by closing and choosing Write reports again.", false)
}

func (r *Reports) openKind(kind string, status *ui.Label) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := r.api.Post(ctx, "/api/open", map[string]any{"kind": kind}, nil)
		r.post(func() {
			if err != nil {
				status.Text, status.Tone = err.Error(), ui.ToneBad
				r.relayout()
			}
		})
	}()
}

// saveCopy is rcSave.
func (r *Reports) saveCopy(kind string, status *ui.Label) {
	status.Text, status.Tone = "Choose where to save the copy…", ui.ToneMuted
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Cancelled bool   `json:"cancelled"`
			Path      string `json:"path"`
		}
		err := r.api.Post(ctx, "/api/report/savecopy", map[string]any{"kind": kind}, &out)
		r.post(func() {
			switch {
			case err != nil:
				status.Text, status.Tone = err.Error(), ui.ToneBad
			case out.Cancelled:
				status.Text = "Nothing was saved."
			default:
				status.Text = "Saved a copy to " + out.Path + "."
			}
			r.relayout()
		})
	}()
}
