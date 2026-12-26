package screens

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Trends in Verification (vrTrends, trendDashboard, trendPlot): this
// console's recovery readings and copy passes for one job, read with
// POST /api/repl/readiness action "trends".

// TrendPoint is a reading (trendPoint) or a pass (trendPass); At is in
// seconds since 1970 for both.
type TrendPoint struct {
	At        float64
	Estimated bool     `json:"estimated"`
	State     string   `json:"state"`
	Status    string   `json:"status"`
	Goal      float64  `json:"goal"`
	Age       *float64 `json:"age"`
	Pending   *float64 `json:"pending"`
	Delta     *float64 `json:"delta"`
	Kind      string   `json:"kind"`
	Gap       bool     `json:"gap"`
	Seq       int      `json:"seq"`
	Drive     string   `json:"drive"`
	Copied    *float64 `json:"copied"`
	Bytes     *struct {
		Read    *float64 `json:"read"`
		Sent    *float64 `json:"sent"`
		Written *float64 `json:"written"`
		Partial bool     `json:"partial"`
	} `json:"bytes"`
}

// UnmarshalJSON reads at as a number (a reading) or a time (a pass).
func (p *TrendPoint) UnmarshalJSON(b []byte) error {
	type plain TrendPoint
	var aux struct {
		plain
		At json.RawMessage `json:"at"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	*p = TrendPoint(aux.plain)
	var n float64
	if json.Unmarshal(aux.At, &n) == nil {
		p.At = n
		return nil
	}
	var s string
	if json.Unmarshal(aux.At, &s) == nil {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			p.At = float64(t.UnixNano()) / 1e9
		}
	}
	return nil
}

// TrendPeriod is trendPeriod.
type TrendPeriod struct {
	Minutes  int     `json:"minutes"`
	Since    float64 `json:"since"`
	Observed float64 `json:"observed"`
	Over     float64 `json:"over"`
	Unknown  float64 `json:"unknown"`
}

// TrendSummary is trendSummary.
type TrendSummary struct {
	TrendPeriod
	Periods []TrendPeriod `json:"periods"`
	Samples []TrendPoint  `json:"samples"`
	Passes  []TrendPoint  `json:"passes"`
	Access  struct {
		Goal      int      `json:"goal"`
		Confirmed string   `json:"confirmed"`
		Seconds   *float64 `json:"seconds"`
		Detail    string   `json:"detail"`
	} `json:"access"`
	Problem string `json:"problem"`
}

// trendDuration is trendDuration: 1h 5m, 4m, 30s.
func trendDuration(sec float64) string {
	n := int64(math.Max(0, math.Round(sec)))
	h, m, s := n/3600, n/60%60, n%60
	var p []string
	if h > 0 {
		p = append(p, strconv.FormatInt(h, 10)+"h")
	}
	if m > 0 {
		p = append(p, strconv.FormatInt(m, 10)+"m")
	}
	if h == 0 && s > 0 {
		p = append(p, strconv.FormatInt(s, 10)+"s")
	}
	if len(p) == 0 {
		return "0s"
	}
	return strings.Join(p, " ")
}

func trendDur(v *float64) string {
	if v == nil {
		return "Unknown"
	}
	return trendDuration(*v)
}

func trendSize(v *float64) string {
	switch {
	case v == nil:
		return "Unknown"
	case *v == 0:
		return "0 B"
	}
	return BytesShort(*v)
}

func trendDelta(v *float64) string {
	if v == nil {
		return "Unknown"
	}
	a := math.Abs(*v)
	sign := ""
	if *v < 0 {
		sign = "−"
	} else if *v > 0 {
		sign = "+"
	}
	return sign + trendSize(&a)
}

// trendTime is trendTime: the local time with seconds, the date only when
// it is not today.
func trendTime(at float64, now time.Time) string {
	t := time.Unix(0, int64(at*1e9)).In(now.Location())
	clock := clockOf(t, true)
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return clock
	}
	return t.Format("2006-01-02") + " " + clock
}

// trendLabel is trendLabel.
func trendLabel(p TrendPoint) string {
	marks := map[string]string{"failed": "Failed", "error": "Failed", "unconfirmed": "Unconfirmed target", "offline": "No contact", "held": "On hold", "idle": "Waiting", "paused": "Paused", "syncing": "Copying", "new": "Waiting for first copy", "ok": "Complete", "canceled": "Canceled", "warning": "Incomplete"}
	st := p.Status
	if st == "" {
		st = p.State
	}
	t := marks[st]
	if t == "" {
		t = "Not measured"
	}
	switch {
	case p.Drive != "":
		t = p.Drive + ": · " + t
	case p.Seq > 0:
		t = "Pass " + strconv.Itoa(p.Seq) + " · " + t
	}
	if p.Bytes != nil && p.Bytes.Partial {
		t += " · Partial totals"
	}
	if p.Estimated {
		t += " · Estimated"
	}
	return t
}

// trSeries is one line or bar series (trendSeries).
type trSeries struct {
	name   string
	col    ui.Color
	dashed bool
	get    func(p TrendPoint) *float64
}

var (
	trBlue   = ui.Hex("#245edb")
	trTeal   = ui.Hex("#007f72")
	trAmber  = ui.Hex("#b6610b")
	trViolet = ui.Hex("#7951bf")
)

func trendSeries(mode string) []trSeries {
	switch mode {
	case "age":
		return []trSeries{{"Age", trBlue, false, func(p TrendPoint) *float64 { return p.Age }},
			{"RPO goal", trAmber, true, func(p TrendPoint) *float64 { g := p.Goal; return &g }}}
	case "pending":
		return []trSeries{{"Pending files", trTeal, false, func(p TrendPoint) *float64 {
			if p.Kind == "files" {
				return p.Pending
			}
			return nil
		}}, {"Disk work left", trBlue, false, func(p TrendPoint) *float64 {
			if p.Kind == "disk" {
				return p.Pending
			}
			return nil
		}}}
	}
	b := func(f func(p TrendPoint) *float64) func(p TrendPoint) *float64 {
		return func(p TrendPoint) *float64 {
			if p.Bytes == nil {
				return nil
			}
			return f(p)
		}
	}
	return []trSeries{{"Read", trBlue, false, b(func(p TrendPoint) *float64 { return p.Bytes.Read })},
		{"Transmitted", trTeal, false, b(func(p TrendPoint) *float64 { return p.Bytes.Sent })},
		{"Written", trViolet, false, b(func(p TrendPoint) *float64 { return p.Bytes.Written })},
		{"Files copied", trAmber, false, func(p TrendPoint) *float64 { return p.Copied }}}
}

// trendsView is vrTrends: read the history, then draw the dashboard.
func (v *vrWin) trendsView() []ui.Widget {
	v.trendToken++
	token := v.trendToken
	box := ui.VBox(13, vrNote("Reading this console’s recovery history…"))
	api := v.r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var out struct {
			Trends *TrendSummary `json:"trends"`
		}
		err := api.Post(ctx, "/api/repl/readiness", map[string]any{"agent": v.agent, "id": v.id, "action": "trends"}, &out)
		v.r.onUI(func() {
			if v.closed || v.tab != "trends" || token != v.trendToken {
				return
			}
			if err != nil || out.Trends == nil {
				msg := "Refresh and check the saved job again."
				if err != nil {
					msg = err.Error()
				}
				box.Children = []ui.Widget{vrHero("Recovery readings unavailable", msg, "warn", "")}
				v.relayout()
				return
			}
			v.trends = out.Trends
			v.dashboard(box, out.Trends)
			v.message("Opened history · "+FmtWhen(v.r.Now().UTC().Format(time.RFC3339), v.r.Now(), false), false)
		})
	}()
	return []ui.Widget{box}
}

// dashboard is trendDashboard.
func (v *vrWin) dashboard(box *ui.Box, data *TrendSummary) {
	samples, passes := data.Samples, data.Passes
	period := &data.TrendPeriod
	for i := range data.Periods {
		if data.Periods[i].Minutes == v.trendWindow {
			period = &data.Periods[i]
		}
	}
	filtered := period != &data.TrendPeriod
	if filtered {
		var s, p []TrendPoint
		for _, x := range samples {
			if x.At >= period.Since {
				s = append(s, x)
			}
		}
		for _, x := range passes {
			if x.At >= period.Since {
				p = append(p, x)
			}
		}
		if len(s) > 0 {
			s[0].Delta = nil
		}
		samples, passes = s, p
	}
	var last TrendPoint
	if len(samples) > 0 {
		last = samples[len(samples)-1]
	}
	var kids []ui.Widget
	if data.Problem != "" {
		kids = append(kids, vrHero("History unavailable", data.Problem, "warn", ""))
	}
	mode := v.trendMode
	redraw := func() { v.dashboard(box, data) }
	choice := func(key, label, value, detail string) ui.Widget {
		c := &trChoice{label: label, value: value, detail: detail, on: key == mode}
		c.Grow = 1
		c.onClick = func() { v.trendMode = key; redraw() }
		return c
	}
	ageDetail := "No goal recorded"
	if last.Goal > 0 {
		ageDetail = "RPO goal " + trendDuration(last.Goal)
	}
	if last.Estimated {
		ageDetail = "Estimated · " + ageDetail
	}
	backlog := "Awaiting comparable readings"
	if last.Delta != nil {
		backlog = trendDelta(last.Delta) + " since last reading"
	}
	pd := "Recorded passes"
	if len(passes) == 1 {
		pd = "Recorded pass"
	}
	grid := ui.HBox(9, choice("age", "Recovery age", trendDur(last.Age), ageDetail),
		choice("pending", "Backlog", trendSize(last.Pending), backlog),
		choice("passes", "Transfers", strconv.Itoa(len(passes)), pd))
	grid.Align = ui.AlignStretch
	kids = append(kids, grid)
	title := map[string]string{"age": "Recovery point age", "pending": "Backlog and growth", "passes": "Primary destination · Bytes per pass"}[mode]
	head := []ui.Widget{vrH3(title)}
	chart := vrPanel()
	if len(data.Periods) > 0 {
		var opts []ui.Widget
		for _, it := range append(append([]TrendPeriod(nil), data.Periods...), TrendPeriod{}) {
			m := it.Minutes
			label := "All"
			switch {
			case m == 0:
			case m < 60:
				label = strconv.Itoa(m) + " min"
			case m == 60:
				label = "1 hour"
			default:
				label = strconv.Itoa(m/60) + " hours"
			}
			opts = append(opts, &trWindow{text: label, on: period.Minutes == m, onClick: func() { v.trendWindow = m; redraw() }})
		}
		count := len(samples)
		unit := map[bool]string{true: " reading", false: " readings"}[count == 1]
		if mode == "passes" {
			count = len(passes)
			unit = map[bool]string{true: " pass", false: " passes"}[count == 1]
		}
		row := ui.HBox(2, opts...)
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: softBlue(x), Radius: 9, Padding: ui.Uniform(3)}
		}
		w := vrLine(false, row, ui.Spacer(), trNote(strconv.Itoa(count)+unit))
		chart.Children = append(chart.Children, w)
	}
	if mode == "age" {
		st, lab := "pass", "Within goal"
		switch {
		case last.Age == nil:
			st, lab = "unknown", "No current reading"
		case *last.Age > last.Goal:
			st, lab = "warn", "Above goal"
		}
		head = append(head, vrStatus(st, lab))
	}
	chart.Children = append([]ui.Widget{vrLine(true, head...)}, chart.Children...)
	if mode == "age" {
		over, obs, unk := period.Over, period.Observed, period.Unknown
		if span := obs + unk; span > 0 {
			chart.Children = append(chart.Children, &trMeter{parts: [][2]float64{{obs - over, 0}, {over, 1}, {unk, 2}}, span: span})
			o := "Unknown"
			if obs > 0 {
				o = trendDuration(over)
			}
			chart.Children = append(chart.Children, trNote(o+" above goal · "+trendDuration(obs)+" observed · "+trendDuration(unk)+" unknown"))
		}
	}
	rows := samples
	if mode == "passes" {
		rows = passes
	}
	chart.Children = append(chart.Children, v.plot(rows, mode, filtered)...)
	chart.Children = append(chart.Children, vrNote(map[string]string{
		"age":     "The oldest complete copy sets the age. Older services show an estimate. Only known time between readings up to 90 seconds apart with the same goal counts. Gaps stay unknown.",
		"pending": "For file drives, the journal estimates pending file sizes. For disks, this shows selected work awaiting confirmation during the same pass. A journal reset or a gap starts a new comparison.",
		"passes":  "Transmitted shows the data sent over the network after compression. Written shows bytes written to the destination disk. File copies report the size of copied files separately. Partial totals are the last measured amounts. Missing values are unknown.",
	}[mode]))
	kids = append(kids, chart)
	acc := data.Access
	status := "unknown"
	if acc.Seconds != nil && acc.Goal > 0 {
		status = "warn"
		if *acc.Seconds <= float64(acc.Goal*60) {
			status = "pass"
		}
	}
	note := acc.Detail
	if note == "" {
		note = "Access needs a successful production workflow observation by its owner."
	}
	goal := "No access goal set"
	if acc.Goal > 0 {
		goal = "Access goal " + trendDuration(float64(acc.Goal*60))
	}
	tm := "Time unknown"
	if acc.Seconds != nil {
		tm = trendDuration(*acc.Seconds)
	}
	label := map[string]string{"unknown": "Awaiting evidence", "pass": "Confirmed within goal", "warn": "Confirmed after goal"}[status]
	card := vrHero("User access · "+tm, goal+". "+note, status, label)
	if rpTime(acc.Confirmed) != "" {
		card.Children = append(card.Children, vrNote("Owner confirmation · "+v.when(acc.Confirmed)))
	}
	if acc.Goal == 0 {
		card.Children = append(card.Children, vrNote("Set the recovery time goal under Applications before the move."))
	}
	kids = append(kids, card, vrNote("Stored on this console · Up to 1,440 readings and 100 passes. The console collects readings while it is open. Point at a reading to preview it. Click or use the slider to select it."))
	box.Children = kids
	v.relayout()
}

// plot is trendPlot: the legend, the chart, the slider and the reading.
func (v *vrWin) plot(rows []TrendPoint, mode string, filtered bool) []ui.Widget {
	series := trendSeries(mode)
	passes := mode == "passes"
	format := func(x *float64) string { return trendSize(x) }
	if mode == "age" {
		format = trendDur
	}
	legend := &trLegend{series: series}
	out := []ui.Widget{legend}
	if len(rows) == 0 {
		n := "No readings yet. Leave the console open while the job runs."
		if filtered {
			what := "readings"
			if passes {
				what = "passes"
			}
			n = "No " + what + " during this time. Choose a longer range or All."
		}
		return append(out, vrNote(n))
	}
	top, known := 0.0, false
	for _, s := range series {
		for _, p := range rows {
			if x := s.get(p); x != nil {
				top = math.Max(top, *x)
				if !s.dashed {
					known = true
				}
			}
		}
	}
	now := v.r.Now()
	pl := &trPlot{rows: rows, series: series, passes: passes, pending: mode == "pending", top: top, format: format, now: now}
	n := len(rows)
	readBox := ui.HBox(18)
	readBox.Align = ui.AlignStart
	readBox.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: softBlue(x), Radius: 9, Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	}
	stamp := ui.Text("", 13, ui.WeightBold, ui.ToneText)
	var slider *ui.Slider
	var prev, next *ui.Button
	choose := func(i int) {
		if i < 0 {
			i = 0
		}
		if i > n-1 {
			i = n - 1
		}
		pl.sel = i
		slider.Value = float64(i)
		prev.Disabled, next.Disabled = i == 0, i == n-1
		p := rows[i]
		stamp.Text = trendTime(p.At, now) + " · " + strconv.Itoa(i+1) + " / " + strconv.Itoa(n)
		entry := func(label, text string) ui.Widget {
			e := ui.VBox(3, trNote(label), ui.Text(text, 13, ui.WeightBold, ui.ToneText))
			e.Grow = 1
			return e
		}
		readBox.Children = []ui.Widget{entry("Status", trendLabel(p))}
		for k, s := range series {
			want := 0
			if p.Kind == "disk" {
				want = 1
			}
			if mode != "pending" || k == want {
				readBox.Children = append(readBox.Children, entry(s.name, format(s.get(p))))
			}
		}
		if mode == "pending" {
			readBox.Children = append(readBox.Children, entry("Since last reading", trendDelta(p.Delta)))
		}
		if mode == "age" {
			above := "Unknown"
			if p.Age != nil {
				above = trendDuration(math.Max(0, *p.Age-p.Goal))
			}
			readBox.Children = append(readBox.Children, entry("Above goal", above))
		}
		v.relayout()
	}
	pl.onPick = choose
	if known {
		band := ui.HBox(5, trNote("0 – "+format(&top)), ui.Spacer(), trNote(map[bool]string{true: "One group per pass", false: "Time of observation"}[passes]))
		ends := []ui.Widget{trNote(trendTime(rows[0].At, now)), ui.Spacer()}
		if n > 1 {
			ends = append(ends, trNote(trendTime(rows[n-1].At, now)))
		}
		out = append(out, band, spaceOver(6, 0, pl), ui.HBox(5, ends...))
	} else {
		n := "No confirmed measurements in this period. A missing value stays unknown."
		if mode == "pending" {
			n = "No measured backlog in these readings. File copies need a current journal count. Disk work is measured while a pass runs."
		}
		out = append(out, vrNote(n))
	}
	slider = ui.NewSlider(0, float64(n-1), float64(n-1), func(x float64) { choose(int(math.Round(x))) })
	slider.Thick = true
	slider.Disabled = n < 2
	slider.Label = "Inspect a recovery reading"
	if passes {
		slider.Label = "Inspect a copy pass"
	}
	prev = ui.SecondaryButton("‹", "", func() { choose(pl.sel - 1) })
	next = ui.SecondaryButton("›", "", func() { choose(pl.sel + 1) })
	prev.Label, next.Label = "Previous reading", "Next reading"
	scrub := ui.HBox(5, prev, ui.Spacer(), stamp, ui.Spacer(), next)
	scrub.Align = ui.AlignCenter
	out = append(out, slider, spaceOver(5, 5, scrub), readBox)
	choose(n - 1)
	out = append(out, v.vrDetailsLink("Readings table · "+strconv.Itoa(n), "Readings table", func() ui.Widget {
		heads := []string{"Observed", "State"}
		for _, s := range series {
			heads = append(heads, s.name)
		}
		if mode == "pending" {
			heads = append(heads, "Change")
		}
		var body [][]ui.Widget
		cell := func(s string) ui.Widget { return ui.Text(s, 12, ui.WeightNormal, ui.ToneText) }
		for i := n - 1; i >= 0; i-- {
			p := rows[i]
			r := []ui.Widget{cell(trendTime(p.At, now)), cell(trendLabel(p))}
			for _, s := range series {
				r = append(r, cell(format(s.get(p))))
			}
			if mode == "pending" {
				r = append(r, cell(trendDelta(p.Delta)))
			}
			body = append(body, r)
		}
		return simpleTable(heads, body)
	}))
	return out
}

// trNote is .tr-measure and a reading's small label.
func trNote(text string) *ui.Label {
	l := vrNote(text)
	l.Size, l.LineHeight = 11.7, 1.38
	return l
}

// trWindow is one .tr-window button: a time range.
type trWindow struct {
	ui.Node
	text    string
	on      bool
	onClick func()
}

func (b *trWindow) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(11.96, ui.WeightSemibold) }
func (b *trWindow) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	pad := math.Min(11, math.Max(5, x.WindowSize().W*0.014))
	return ui.Size{W: math.Ceil(x.Measure(b.font(x), b.text).W) + 2*pad + 2, H: 26}
}
func (b *trWindow) Layout(_ *ui.Ctx, r ui.Rect) { b.Bounds = r }

func (b *trWindow) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, b.Bounds
	ink := vrMuted(x)
	if x.Hovered(b) {
		ink = t.Text
	}
	if b.on {
		c.FillRoundRect(r, 7, t.Panel)
		c.StrokeRoundRect(r, 7, 1, t.Border)
		ink = t.Themed(ui.Hex("#164fc0"), ui.TwinText)
	}
	ui.TextCentered(c, b.font(x), ink, r.X+(r.W-c.MeasureText(b.font(x), b.text).W)/2, r, b.text)
}

func (b *trWindow) Event(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.MouseDown && b.onClick != nil {
		b.onClick()
		return true
	}
	return false
}

// KeyParts is the button itself.
func (b *trWindow) KeyParts() []ui.Rect { return []ui.Rect{b.Bounds} }

// trChoice is .tr-choice: a view's label, value and detail.
type trChoice struct {
	ui.Node
	label, value, detail string
	on, hover            bool
	onClick              func()
}

func (c *trChoice) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: 150, H: 100} }
func (c *trChoice) Layout(x *ui.Ctx, r ui.Rect)              { c.Bounds = r }

func (c *trChoice) Paint(x *ui.Ctx, cv ui.Canvas) {
	t := x.Theme
	r := c.Bounds
	fill, line := t.Panel, t.Border
	if c.on || c.hover {
		fill, line = softBlue(x), t.Themed(trBlue, ui.TwinText)
	}
	cv.FillRoundRect(r, 11, fill)
	cv.StrokeRoundRect(r, 11, 1, line)
	if c.on {
		cv.StrokeRoundRect(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, 10, 1, line)
	}
	w := r.W - 24
	lf, vf, df := t.SansFont(12.22, ui.WeightSemibold), t.SansFont(math.Min(22, math.Max(16, x.WindowSize().W*0.021)), ui.WeightBold), t.SansFont(11.7, ui.WeightNormal)
	ui.TextCentered(cv, lf, t.Text, r.X+12, ui.Rect{X: r.X, Y: r.Y + 13, W: r.W, H: 18}, ui.TextFits(cv, lf, c.label, w))
	ui.TextCentered(cv, vf, t.Text, r.X+12, ui.Rect{X: r.X, Y: r.Y + 35, W: r.W, H: 32}, ui.TextFits(cv, vf, c.value, w))
	ui.TextCentered(cv, df, t.Themed(ui.Hex("#495d75"), ui.TwinText), r.X+12, ui.Rect{X: r.X, Y: r.Y + 71, W: r.W, H: 16}, ui.TextFits(cv, df, c.detail, w))
}

func (c *trChoice) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if !c.hover {
			c.hover = true
			x.Invalidate()
		}
	case ui.MouseLeave:
		c.hover = false
		x.Invalidate()
	case ui.MouseDown:
		if c.onClick != nil {
			c.onClick()
			return true
		}
	}
	return false
}

// trLegend is .tr-legend.
type trLegend struct {
	ui.Node
	series []trSeries
}

func (l *trLegend) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 18} }
func (l *trLegend) Layout(x *ui.Ctx, r ui.Rect)              { l.Bounds = r }
func (l *trLegend) Event(*ui.Ctx, *ui.Event) bool            { return false }

func (l *trLegend) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	f := t.SansFont(12, ui.WeightNormal)
	px := l.Bounds.X
	y := l.Bounds.Y + l.Bounds.H/2
	for _, s := range l.series {
		col := t.Themed(s.col, ui.TwinText)
		if s.dashed {
			c.FillRect(ui.Rect{X: px, Y: y - 1.5, W: 5, H: 3}, col)
			c.FillRect(ui.Rect{X: px + 9, Y: y - 1.5, W: 5, H: 3}, col)
		} else {
			c.FillRect(ui.Rect{X: px, Y: y - 1.5, W: 14, H: 3}, col)
		}
		ui.TextCentered(c, f, t.Text, px+20, l.Bounds, s.name)
		px += 20 + c.MeasureText(f, s.name).W + 16
	}
}

// trMeter is .tr-meter: within goal, above goal and unknown time.
type trMeter struct {
	ui.Node
	parts [][2]float64
	span  float64
}

func (m *trMeter) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 8} }
func (m *trMeter) Layout(x *ui.Ctx, r ui.Rect)              { m.Bounds = r }
func (m *trMeter) Event(*ui.Ctx, *ui.Event) bool            { return false }

func (m *trMeter) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	cols := []ui.Color{t.Themed(trTeal, ui.TwinText), t.Themed(trAmber, ui.TwinText), t.Border}
	c.PushClip(m.Bounds)
	c.FillRoundRect(m.Bounds, 4, t.Border)
	px := m.Bounds.X
	for _, p := range m.parts {
		if p[0] <= 0 {
			continue
		}
		w := m.Bounds.W * p[0] / m.span
		c.FillRect(ui.Rect{X: px, Y: m.Bounds.Y, W: math.Max(0, w-1), H: m.Bounds.H}, cols[int(p[1])])
		px += w
	}
	c.PopClip()
}

// trPlot is .tr-canvas: lines over time or bars per pass, a guide at the
// picked reading and a preview of the reading under the pointer.
type trPlot struct {
	ui.Node
	rows            []TrendPoint
	series          []trSeries
	passes, pending bool
	top             float64
	sel, hover      int
	format          func(*float64) string
	now             time.Time
	onPick          func(int)
	drag            bool
}

const trPad = 14.0

func (p *trPlot) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 162} }
func (p *trPlot) Layout(x *ui.Ctx, r ui.Rect)              { p.Bounds = r; p.hover = -1 }

func (p *trPlot) x(i int) float64 {
	r, n := p.Bounds, len(p.rows)
	right := r.W - trPad
	if p.passes || n == 1 {
		return r.X + trPad + (float64(i)+.5)*(right-trPad)/float64(n)
	}
	first, last := p.rows[0].At, p.rows[n-1].At
	return r.X + trPad + (p.rows[i].At-first)*(right-trPad)/math.Max(1, last-first)
}

func (p *trPlot) y(v float64) float64 {
	top := p.top
	if top == 0 {
		top = 1
	}
	bottom := p.Bounds.H - trPad
	return p.Bounds.Y + bottom - (bottom-trPad)*v/top
}

func (p *trPlot) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	r := p.Bounds
	ui.FillGradient(c, r, 7, 7, 7, 7, 180, t.Panel, softBlue(x))
	bottom := r.Y + r.H - trPad
	for k := 0; k <= 4; k++ {
		y := r.Y + trPad + (r.H-2*trPad)*float64(k)/4
		col := t.Muted
		col.A = 50
		if k == 4 {
			c.Line(ui.Point{X: r.X + trPad, Y: y}, ui.Point{X: r.X + r.W - trPad, Y: y}, 1, col)
			continue
		}
		for px := r.X + trPad; px < r.X+r.W-trPad; px += 9 {
			c.Line(ui.Point{X: px, Y: y}, ui.Point{X: math.Min(px+4, r.X+r.W-trPad), Y: y}, 1, col)
		}
	}
	n := len(p.rows)
	for j, s := range p.series {
		col := t.Themed(s.col, ui.TwinText)
		var prevX, prevY float64
		open := false
		for i, row := range p.rows {
			v := s.get(row)
			if v == nil {
				open = false
				continue
			}
			if p.passes {
				b := math.Min(15, (r.W-2*trPad)/float64(n)/5)
				h := math.Max(1.3, bottom-p.y(*v)+.6)
				bc := col
				if row.Bytes != nil && row.Bytes.Partial {
					bc.A = 128
				}
				c.FillRect(ui.Rect{X: p.x(i) + float64(j-2)*b, Y: bottom - h, W: math.Max(.8, b*.84), H: h}, bc)
				continue
			}
			px, py := p.x(i), p.y(*v)
			split := !open || row.Gap || p.pending && row.Delta == nil
			if !split {
				if s.dashed {
					dashLine(c, prevX, prevY, px, py, col)
				} else {
					c.Line(ui.Point{X: prevX, Y: prevY}, ui.Point{X: px, Y: py}, 2.5, col)
				}
			}
			if !s.dashed && n < 75 {
				c.FillRoundRect(ui.Rect{X: px - 2.9, Y: py - 2.9, W: 5.8, H: 5.8}, 2.9, col)
			}
			prevX, prevY, open = px, py, true
		}
	}
	if p.sel >= 0 && p.sel < n {
		gx := p.x(p.sel)
		ink := t.Text
		ink.A = 165
		for y := r.Y + 3; y < r.Y+r.H-3; y += 6 {
			c.Line(ui.Point{X: gx, Y: y}, ui.Point{X: gx, Y: math.Min(y+3, r.Y+r.H-3)}, 1, ink)
		}
		if !p.passes {
			for _, s := range p.series {
				v := s.get(p.rows[p.sel])
				if v == nil {
					continue
				}
				cy := p.y(*v)
				c.FillRoundRect(ui.Rect{X: gx - 6, Y: cy - 6, W: 12, H: 12}, 6, t.Panel)
				c.FillRoundRect(ui.Rect{X: gx - 4, Y: cy - 4, W: 8, H: 8}, 4, t.Themed(s.col, ui.TwinText))
			}
		}
	}
	if p.hover >= 0 && p.hover < n {
		p.paintTip(x, c, p.hover)
	}
}

func dashLine(c ui.Canvas, x1, y1, x2, y2 float64, col ui.Color) {
	dx, dy := x2-x1, y2-y1
	l := math.Hypot(dx, dy)
	if l == 0 {
		return
	}
	for s := 0.0; s < l; s += 12 {
		e := math.Min(s+7, l)
		c.Line(ui.Point{X: x1 + dx*s/l, Y: y1 + dy*s/l}, ui.Point{X: x1 + dx*e/l, Y: y1 + dy*e/l}, 1.8, col)
	}
}

// paintTip is .tr-hover: the reading under the pointer.
func (p *trPlot) paintTip(x *ui.Ctx, c ui.Canvas, i int) {
	t := x.Theme
	row := p.rows[i]
	var parts []string
	for j, s := range p.series {
		want := 0
		if row.Kind == "disk" {
			want = 1
		}
		if p.pending && j != want {
			continue
		}
		if p.passes && (row.Kind == "files") != (j == 3) {
			continue
		}
		parts = append(parts, s.name+" "+p.format(s.get(row)))
	}
	lines := []string{trendTime(row.At, p.now), trendLabel(row), strings.Join(parts, " · ")}
	bf, f := t.SansFont(12, ui.WeightBold), t.SansFont(12, ui.WeightNormal)
	w := 0.0
	for k, l := range lines {
		ff := f
		if k == 0 {
			ff = bf
		}
		w = math.Max(w, c.MeasureText(ff, l).W)
	}
	w += 20
	h := 3*17.0 + 12
	at := p.x(i)
	left := at + 12
	if at > p.Bounds.X+p.Bounds.W/2 {
		left = at - w - 12
	}
	left = math.Max(p.Bounds.X, math.Min(p.Bounds.X+p.Bounds.W-w, left))
	box := ui.Rect{X: left, Y: p.Bounds.Y + 8, W: w, H: h}
	c.FillRoundRect(box, 8, t.Panel)
	c.StrokeRoundRect(box, 8, 1, t.Border)
	for k, l := range lines {
		ff, col := f, t.Muted
		if k == 0 {
			ff, col = bf, t.Text
		}
		ui.TextCentered(c, ff, col, box.X+10, ui.Rect{X: box.X, Y: box.Y + 6 + float64(k)*17, W: w, H: 17}, l)
	}
}

func (p *trPlot) nearest(px float64) int {
	n := len(p.rows)
	i := sort.Search(n, func(k int) bool { return p.x(k) >= px })
	if i >= n {
		return n - 1
	}
	if i > 0 && px-p.x(i-1) <= p.x(i)-px {
		return i - 1
	}
	return i
}

func (p *trPlot) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		p.drag, p.hover = true, -1
		p.onPick(p.nearest(e.Pos.X))
		return true
	case ui.MouseUp:
		p.drag = false
	case ui.MouseMove:
		if p.drag {
			p.onPick(p.nearest(e.Pos.X))
			return true
		}
		if i := p.nearest(e.Pos.X); i != p.hover {
			p.hover = i
			x.Invalidate()
		}
	case ui.MouseLeave:
		p.drag, p.hover = false, -1
		x.Invalidate()
	}
	return false
}

// closeout is the Closeout reports action.
func (v *vrWin) closeout(done func(record, summary string, err error)) {
	api := v.r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		var out struct {
			Record  string `json:"record"`
			Summary string `json:"summary"`
		}
		err := api.Post(ctx, "/api/repl/readiness", map[string]any{"agent": v.agent, "id": v.id, "action": "closeout"}, &out)
		v.r.onUI(func() {
			if !v.closed {
				done(out.Record, out.Summary, err)
			}
		})
	}()
}

// afterFunc runs fn after sec seconds.
func afterFunc(sec float64, fn func()) *time.Timer {
	return time.AfterFunc(time.Duration(sec*float64(time.Second)), fn)
}

// KeyParts is the choice itself.
func (c *trChoice) KeyParts() []ui.Rect {
	if c.onClick == nil {
		return nil
	}
	return []ui.Rect{c.Bounds}
}
