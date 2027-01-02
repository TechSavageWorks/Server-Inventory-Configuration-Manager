package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// ActItem is one entry of the status bar's activity popover
// (collectLiveActivities): a name, a muted line, an optional bar and
// where a click goes.
type ActItem struct {
	Name, Meta string
	// Pct is the bar's fill (0-100); below 0 there is no bar.
	Pct float64
	// Tone is run, verify or warn (.act-pop-fill's color).
	Tone   string
	Filter string
	Run    func()
}

// Activity is the status bar's "N active" pill and its popover
// (#activityPill, #activityPopover, renderActivity): what is running
// now across the app, read from /api/state, /api/remotediscovery and
// Jobs' rows.
type Activity struct {
	api  API
	Post func(func())
	Now  func() time.Time
	// Changed gets the pill's text ("" hides it) and whether anything
	// waits on someone (the amber dot).
	Changed func(summary string, attention bool)
	// OnState gets each /api/state answer, for what else reads it.
	OnState func(st jv)
	// OnBadges is told after each read of the state (RailBadges).
	OnBadges func(st map[string]any)
	// OpenTool shows a tool: a Migration tool id, or "discovery:<id>".
	OpenTool func(tool string)
	// OpenServer shows Discovery's Servers list with key picked
	// (rdShow); OpenJobs shows Jobs filtered by a state tile
	// (asOpenFor + asFilter); "" is every row.
	OpenServer func(key string)
	OpenJobs   func(filter string)

	st    jv
	rd    []jv
	rows  []JobRow
	stop  chan struct{}
	close func()
	last  string
}

// WatchProduction keeps the production banner in step with the state.
func (a *Activity) WatchProduction(b *PgBanner, changed func()) {
	a.OnState = func(st jv) {
		if b.Set(st.o("production")) {
			changed()
		}
	}
}

// NewActivity makes the activity reader.
func NewActivity(api API) *Activity { return &Activity{api: api, Now: time.Now} }

// Start reads every 4 s until Stop.
func (a *Activity) Start() {
	if a.stop != nil {
		return
	}
	a.stop = make(chan struct{})
	stop := a.stop
	go func() {
		for {
			a.load()
			select {
			case <-stop:
				return
			case <-time.After(4 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (a *Activity) Stop() {
	if a.stop != nil {
		close(a.stop)
		a.stop = nil
	}
}

func (a *Activity) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var st, rd json.RawMessage
	stErr := a.api.Get(ctx, "/api/state", &st)
	rdErr := a.api.Get(ctx, "/api/remotediscovery", &rd)
	a.post(func() {
		if stErr == nil {
			a.st = jvParse(st)
			if a.OnState != nil {
				a.OnState(a.st)
			}
			if a.OnBadges != nil {
				a.OnBadges(a.st)
			}
		}
		if rdErr == nil {
			a.rd = jvParse(rd).o("view").a("servers")
		}
		a.render()
	})
}

func (a *Activity) post(fn func()) {
	if a.Post != nil {
		a.Post(fn)
	} else {
		fn()
	}
}

// SetRows takes Jobs' rows (asState.rows) on the UI thread.
func (a *Activity) SetRows(rows []JobRow) {
	a.rows = rows
	a.render()
}

// SetState takes a /api/state answer read elsewhere (tests, or a tool
// that already read it).
func (a *Activity) SetState(st jv) {
	a.st = st
	a.render()
}

// Summary is the pill's text: "N active", "N need(s) attention", or
// both; "" when nothing runs.
func (a *Activity) Summary() (string, bool) {
	items, running, attn := a.Items()
	if len(items) == 0 {
		return "", false
	}
	at := ""
	if attn > 0 {
		at = fmt.Sprintf("%d need", attn)
		if attn == 1 {
			at += "s"
		}
		at += " attention"
	}
	if running > 0 {
		s := fmt.Sprintf("%d active", running)
		if at != "" {
			s += " · " + at
		}
		return s, attn > 0
	}
	if at != "" {
		return at, true
	}
	return fmt.Sprintf("%d active", len(items)), false
}

func (a *Activity) render() {
	s, attn := a.Summary()
	key := fmt.Sprint(s, attn)
	if key != a.last {
		a.last = key
		if a.Changed != nil {
			a.Changed(s, attn)
		}
	}
	if s == "" && a.close != nil {
		a.close()
	}
}

var actVmTool = regexp.MustCompile(`^(connect|hyperv)$`)

// Items is collectLiveActivities, in the page's order.
func (a *Activity) Items() (items []ActItem, running, attention int) {
	s := a.st
	open := func(tool string) func() {
		return func() {
			if a.OpenTool != nil {
				a.OpenTool(tool)
			}
		}
	}
	or := func(v, d string) string {
		if v == "" {
			return d
		}
		return v
	}
	if s.b("running") {
		running++
		items = append(items, ActItem{
			Name: or(s.s("computerName"), "This server") + " · Collection",
			Meta: or(s.s("currentStep"), "Collecting configuration") + " · " + fmt.Sprint(s.i("progress")) + "%",
			Pct:  s.n("progress"), Tone: "run", Run: open("discovery:server"),
		})
	}
	var rds []jv
	for _, r := range a.rd {
		switch r.s("state") {
		case "reading", "checking", "queued":
			if !r.b("local") {
				rds = append(rds, r)
			}
		}
	}
	if len(rds) > 0 {
		running += len(rds)
		f := rds[0]
		name := f.s("name") + " · Remote read"
		if len(rds) > 1 {
			name = fmt.Sprintf("%d remote server reads", len(rds))
		}
		meta := f.s("current")
		if meta == "" {
			meta = "Reading configuration"
			if f.s("state") == "checking" {
				meta = "Checking prerequisites"
			}
		}
		key := rdKeyOf(f.s("name"))
		items = append(items, ActItem{Name: name, Meta: meta, Pct: f.n("percent"), Tone: "run", Run: func() {
			if a.OpenServer != nil {
				a.OpenServer(key)
			}
		}})
	}
	if r := s.o("restore"); r.s("status") == "running" {
		running++
		items = append(items, ActItem{Name: "Restore & move roles", Meta: or(r.s("current"), "Restoring configuration"),
			Pct: r.n("percent"), Tone: "run", Run: open("restore")})
	}
	if m := s.o("migrate"); m.b("running") {
		running++
		items = append(items, ActItem{Name: "File share migration", Meta: or(m.s("message"), "Copying shares"),
			Pct: m.n("percent"), Tone: "run", Run: open("shares")})
	}
	if c := s.o("convert"); c.b("running") {
		running++
		items = append(items, ActItem{Name: "Convert disk images", Meta: or(c.s("message"), "Converting disk image"),
			Pct: c.n("percent"), Tone: "run", Run: open("convert")})
	}
	if v := s.o("vmware"); v.b("running") {
		running++
		act := v.s("action")
		tool, name := "movevms", "VM migration"
		switch {
		case actVmTool.MatchString(act):
			tool, name = "discovery:environment", "Discovery read"
		case act == "send" || act == "media":
			tool, name = "diskcopy", "Disk transfer"
		case act == "compare":
			tool = "compare"
		}
		if act == "compare" {
			name = "Compare before & after"
		}
		items = append(items, ActItem{Name: name, Meta: or(v.s("message"), "Working"), Pct: v.n("percent"), Tone: "run", Run: open(tool)})
	}
	// Plans and replication jobs (activityCounts).
	var copying, syncing, insync, testing, cutting, failed, behind int
	var next *JobRow
	var nextT time.Time
	for i := range a.rows {
		r := a.rows[i]
		// A task that runs on this computer has its own line already.
		if r.Kind == "task" && r.State == "running" {
			continue
		}
		switch r.State {
		case "seeding", "running":
			copying++
		case "syncing":
			syncing++
		case "insync":
			insync++
		case "testing":
			testing++
		case "cuttingover":
			cutting++
		case "failed", "unreachable":
			failed++
		case "behind":
			behind++
		}
		if Scheduled(r) {
			if t, err := time.Parse(time.RFC3339Nano, rpTime(r.CutoverAt)); err == nil && (next == nil || t.Before(nextT)) {
				next, nextT = &a.rows[i], t
			}
		}
	}
	jobs := func(f string) func() {
		return func() {
			if a.OpenJobs != nil {
				a.OpenJobs(f)
			}
		}
	}
	add := func(n int, name, meta, tone, f string) {
		items = append(items, ActItem{Name: name, Meta: meta, Pct: -1, Tone: tone, Filter: f, Run: jobs(f)})
	}
	if failed > 0 {
		attention += failed
		verb := " need"
		if failed == 1 {
			verb = " needs"
		}
		add(failed, vmPlural(failed, "server")+verb+" attention", "Failed or not answering", "warn", "failed")
	}
	if cutting > 0 {
		running += cutting
		add(cutting, fmt.Sprintf("%d cutting over", cutting), "Active cutover in progress", "run", "cuttingover")
	}
	if copying > 0 {
		running += copying
		add(copying, fmt.Sprintf("%d copying", copying), "Initial copy or run in progress", "run", "seeding")
	}
	if syncing > 0 {
		running += syncing
		add(syncing, fmt.Sprintf("%d syncing", syncing), "Delta sync running now", "run", "syncing")
	}
	if behind > 0 {
		attention += behind
		add(behind, fmt.Sprintf("%d behind", behind), "Copy is older than its target limit", "warn", "behind")
	}
	if testing > 0 {
		running += testing
		add(testing, fmt.Sprintf("%d in test", testing), "Test failover VM running", "verify", "testing")
	}
	if insync > 0 {
		add(insync, fmt.Sprintf("%d in sync", insync), "Copies are current", "verify", "insync")
	}
	if next != nil {
		now := time.Now
		if a.Now != nil {
			now = a.Now
		}
		add(0, "Next cutover "+FmtWhen(next.CutoverAt, now(), false), next.Name, "run", "scheduled")
	}
	return items, running, attention
}

// Open shows the popover above anchor, its left edge on anchor's
// (.footer.status-bar .act-pop: bottom calc(100% + 6px), left 0,
// width min(380px, 92vw), max-height min(420px, 72vh)).
func (a *Activity) Open(x *ui.Ctx, anchor ui.Rect) {
	if x == nil || x.UI == nil {
		return
	}
	if a.close != nil {
		a.close()
		return
	}
	p := &actPop{a: a, hover: -1}
	o := &ui.Overlay{Widget: p, Stage: true, Motion: ui.MotionMenu}
	a.close = func() {
		a.close = nil
		x.UI.CloseOverlay(o)
	}
	p.close = a.close
	o.Dismiss = a.close
	o.Place = func(x *ui.Ctx, win ui.Rect) ui.Rect {
		w := math.Min(380, win.W*0.92)
		h := math.Min(p.contentH(x, w), math.Min(420, win.H*0.72))
		left := math.Max(8, math.Min(anchor.X, win.W-8-w))
		y := anchor.Y - 6 - h
		if y < 8 {
			y = anchor.Bottom() + 6
		}
		return ui.Rect{X: left, Y: y, W: w, H: h}
	}
	x.UI.Open(o) // the pill keeps the focus, and Tab goes in from it
}

// KeyParts are Open Jobs and the rows, one Tab stop each.
func (p *actPop) KeyParts() []ui.Rect {
	parts := []ui.Rect{p.link}
	for _, row := range p.rows() {
		parts = append(parts, row.r)
	}
	return parts
}

// PartName is Open Jobs or a row's own name.
func (p *actPop) PartName(part int) string {
	items, _, _ := p.a.Items()
	if part <= 0 || part > len(items) {
		return "Open Jobs"
	}
	return "row " + items[part-1].Name
}

// ShowPart scrolls a row into view.
func (p *actPop) ShowPart(x *ui.Ctx, r ui.Rect) {
	if r == p.link {
		return
	}
	if top := p.Bounds.Y + actHeadH + 6; r.Y < top {
		p.scroll -= top - r.Y
	} else if low := p.Bounds.Bottom() - 6; r.Bottom() > low {
		p.scroll += r.Bottom() - low
	}
	p.scroll = math.Max(0, math.Min(p.scroll, p.contentH(x, p.Bounds.W)-p.Bounds.H))
}

// actPop draws .act-pop: a 37 px head ("Moving now", Open Jobs) on
// #f8fafc over a list of 8 x 10 px padded buttons, 4 px apart.
type actPop struct {
	ui.Node
	a      *Activity
	hover  int // item index; -2 is Open Jobs
	scroll float64
	link   ui.Rect // Open Jobs, as last laid out
	close  func()
}

const actHeadH = 37.0

type actRow struct {
	it ActItem
	r  ui.Rect
}

func actFonts(t ui.Theme) (title, name, meta ui.Font) {
	return t.SansFont(12.5, 650), t.SansFont(12.5, ui.WeightSemibold), t.SansFont(11.5, ui.WeightNormal)
}

func (p *actPop) itemH(it ActItem) float64 {
	h := 8 + 17.0 // padding + name line
	if it.Meta != "" {
		h += 5 + 15
	}
	if it.Pct > 0 {
		h += 5 + 4
	}
	return h + 8 + 2 // padding + border
}

func (p *actPop) rows() []actRow {
	items, _, _ := p.a.Items()
	var out []actRow
	y := p.Bounds.Y + actHeadH + 6 - p.scroll
	for _, it := range items {
		h := p.itemH(it)
		out = append(out, actRow{it, ui.Rect{X: p.Bounds.X + 6, Y: y, W: p.Bounds.W - 12, H: h}})
		y += h + 4
	}
	return out
}

func (p *actPop) contentH(_ *ui.Ctx, _ float64) float64 {
	items, _, _ := p.a.Items()
	h := actHeadH + 12
	for i, it := range items {
		if i > 0 {
			h += 4
		}
		h += p.itemH(it)
	}
	return h + 2
}

func (p *actPop) linkRect(x *ui.Ctx) ui.Rect {
	_, _, f := actFonts(x.Theme)
	w := x.Host.Measurer().MeasureText(ui.Font{Family: f.Family, Size: 12, Weight: ui.WeightSemibold}, "Open Jobs").W
	return ui.Rect{X: p.Bounds.Right() - 12 - w, Y: p.Bounds.Y + 9, W: w, H: actHeadH - 18}
}

func (p *actPop) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: 380, H: math.Min(p.contentH(x, 380), avail.H)}
}

func (p *actPop) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	p.link = p.linkRect(x)
	p.scroll = math.Max(0, math.Min(p.scroll, p.contentH(x, r.W)-r.H))
}

func actEllipsize(c ui.Canvas, f ui.Font, s string, w float64) string {
	if c.MeasureText(f, s).W <= w {
		return s
	}
	rs := []rune(s)
	for n := len(rs) - 1; n > 0; n-- {
		t := strings.TrimRight(string(rs[:n]), " ") + "…"
		if c.MeasureText(f, t).W <= w {
			return t
		}
	}
	return "…"
}

func (p *actPop) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	dark := t.Name == "dark"
	r := p.Bounds
	for i, a := range []string{"#10182806", "#1018280a", "#1018280d"} {
		g := float64(3-i) * 4
		c.FillRoundRect(ui.Rect{X: r.X - g, Y: r.Y + 12 - g, W: r.W + 2*g, H: r.H + 2*g}, 12+g, ui.Hex(a))
	}
	bg, edge, headBg, headLine := ui.Hex("#ffffff"), ui.Hex("#d6dce5"), ui.Hex("#f8fafc"), ui.Hex("#e4e8ef")
	ink, sub, link := ui.Hex("#101828"), ui.Hex("#52647c"), ui.Hex("#2563eb")
	itemBg, itemLine, hoverBg, hoverLine, track := ui.Hex("#ffffff"), ui.Hex("#e4e8ef"), ui.Hex("#f5f8ff"), ui.Hex("#b9cdf2"), ui.Hex("#eef1f5")
	if dark {
		bg, edge, headBg, headLine = t.Surface, t.LineToken, t.Surface2, t.LineToken
		ink, sub, link = t.Ink, t.Muted, t.Primary
		itemBg, itemLine, hoverBg, hoverLine, track = t.Surface, t.LineToken, t.Surface3, t.Primary, t.Surface3
	}
	c.FillRoundRect(r, 12, bg)
	c.PushClip(r.Inset(ui.Uniform(1)))
	head := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: actHeadH}
	c.FillRect(head, headBg)
	c.FillRect(ui.Rect{X: r.X, Y: head.Bottom() - 1, W: r.W, H: 1}, headLine)
	tf, nf, mf := actFonts(t)
	ui.TextCentered(c, tf, ink, r.X+12, head, "Moving now")
	lr := p.linkRect(x)
	lf := ui.Font{Family: mf.Family, Size: 12, Weight: ui.WeightSemibold}
	ui.TextCentered(c, lf, link, lr.X, head, "Open Jobs")
	if p.hover == -2 {
		c.FillRect(ui.Rect{X: lr.X, Y: head.Y + head.H/2 + 8, W: lr.W, H: 1}, link)
	}
	c.PushClip(ui.Rect{X: r.X, Y: head.Bottom(), W: r.W, H: r.H - actHeadH})
	for i, row := range p.rows() {
		b := row.r
		if b.Bottom() < head.Bottom() || b.Y > r.Bottom() {
			continue
		}
		fill, line := itemBg, itemLine
		if i == p.hover {
			fill, line = hoverBg, hoverLine
		}
		c.FillRoundRect(b, 8, fill)
		c.StrokeRoundRect(b, 8, 1, line)
		y := b.Y + 9
		ui.TextCentered(c, nf, ink, b.X+11, ui.Rect{X: b.X, Y: y, W: b.W, H: 17}, actEllipsize(c, nf, row.it.Name, b.W-22))
		y += 17
		if row.it.Meta != "" {
			y += 5
			ui.TextCentered(c, mf, sub, b.X+11, ui.Rect{X: b.X, Y: y, W: b.W, H: 15}, actEllipsize(c, mf, row.it.Meta, b.W-22))
			y += 15
		}
		if row.it.Pct > 0 {
			y += 5
			bar := ui.Rect{X: b.X + 11, Y: y, W: b.W - 22, H: 4}
			c.FillRoundRect(bar, 2, track)
			col := link
			switch row.it.Tone {
			case "verify":
				col = ui.Hex("#0f7f74")
			case "warn":
				col = ui.Hex("#d08a14")
			}
			fw := bar.W * math.Max(2, math.Min(100, row.it.Pct)) / 100
			c.FillRoundRect(ui.Rect{X: bar.X, Y: bar.Y, W: fw, H: 4}, 2, col)
		}
	}
	c.PopClip()
	c.PopClip()
	c.StrokeRoundRect(r, 12, 1, edge)
}

func (p *actPop) at(x *ui.Ctx, pt ui.Point) int {
	if p.linkRect(x).Contains(pt) {
		return -2
	}
	if pt.Y < p.Bounds.Y+actHeadH {
		return -1
	}
	for i, row := range p.rows() {
		if row.r.Contains(pt) {
			return i
		}
	}
	return -1
}

func (p *actPop) choose(i int) {
	if i == -2 {
		p.close()
		if p.a.OpenJobs != nil {
			p.a.OpenJobs("")
		}
		return
	}
	rows := p.rows()
	if i < 0 || i >= len(rows) {
		return
	}
	p.close()
	if rows[i].it.Run != nil {
		rows[i].it.Run()
	}
}

func (p *actPop) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if i := p.at(x, e.Pos); i != p.hover {
			p.hover = i
			x.Invalidate()
		}
		return true
	case ui.MouseLeave:
		p.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		p.choose(p.at(x, e.Pos))
		return true
	case ui.MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		p.scroll = math.Max(0, math.Min(p.scroll-e.Wheel*ui.WheelLine, p.contentH(x, p.Bounds.W)-p.Bounds.H))
		x.Invalidate()
		return true
	}
	return false
}
