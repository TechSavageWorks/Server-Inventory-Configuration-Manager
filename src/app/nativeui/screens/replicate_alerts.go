package screens

import (
	"math"
	"sort"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Open alerts (rule 233, the page's #rpAlertDialog and rpOpenAlerts): the
// Alerts tile filters the list to the jobs with an open alert and opens a
// window that says what each alert means, whether a running round is already
// clearing it, and offers its fix.

// rpAlertItem is one open alert with the server it came from.
type rpAlertItem struct {
	agent RpAgentRow
	alert RpAlert
}

// openAlertItems is rpOpenAlertItems: every alert not yet cleared, newest first.
func (r *Replicate) openAlertItems() []rpAlertItem {
	var items []rpAlertItem
	for _, a := range r.agents() {
		for _, al := range a.Live.Alerts {
			if !al.Cleared {
				if al.Kind == "late-changes" && al.Job != "" && r.rpLateSteps(a.ID, al.Job) {
					al.Text = rpLateWords
				}
				items = append(items, rpAlertItem{a, al})
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].alert.Time > items[j].alert.Time })
	return items
}

// alertJob is rpAlertJob: the job the alert is about, if it is still there.
func rpAlertJob(it rpAlertItem) *RpJob {
	for i := range it.agent.Live.Jobs {
		if it.agent.Live.Jobs[i].Spec.ID == it.alert.Job {
			return &it.agent.Live.Jobs[i]
		}
	}
	return nil
}

var rpAlertMeans = map[string]string{
	"rpo":     "The newest complete copy is older than the job's recovery point limit, so a failover now would lose more than you allowed.",
	"failing": "Several copy rounds in a row have failed. The job keeps trying on its own.",
	"cutover": "A cutover was stopped and rolled back. The old server runs as before.",
	"missed":  "The old server runs as before and copies carry on. Open the job to cut over now, choose another time or clear it.",
	"stopped": "The agent on this server stopped unexpectedly, or was ended from outside. It started again by itself.",
}

// rpAlertMeaning is rpAlertMeaning: what the alert means, what is happening
// about it now, and whether a running round is clearing it.
func rpAlertMeaning(it rpAlertItem, job *RpJob) (mean, now string, running bool) {
	k := it.alert.Kind
	mean = rpAlertMeans[k]
	var st RpStatus
	if job != nil {
		st = job.Status
	}
	running = st.State == "syncing" || st.State == "cutting-over"
	switch {
	case job == nil:
		now = "This job is no longer on the server."
	case running && (k == "rpo" || k == "failing"):
		now = "A copy round is running now"
		if st.Message != "" {
			now += " (" + st.Message + ")"
		}
		now += ". The alert clears by itself when it finishes."
	case k == "rpo" && rpJobBucket(*job) == "healthy":
		now = "The job is within its limit again. The alert clears at the next round."
	case st.State == "paused":
		now = "The job is paused, so nothing will clear it until you resume."
	case st.State == "error" && st.LastError != "":
		now = "Last error: " + st.LastError
	}
	return
}

// rpAlertWin is the open window.
type rpAlertWin struct {
	dlg    *ui.Dialog
	cards  *ui.Box
	closed bool
}

// openAlerts is rpOpenAlerts.
func (r *Replicate) openAlerts() {
	if r.ctx == nil {
		return
	}
	if w := r.alertWin; w != nil && !w.closed {
		r.renderAlerts()
		r.relayout()
		return
	}
	w := &rpAlertWin{cards: ui.VBox(8)}
	w.dlg = actDialog(r.ctx, "Open alerts", w.cards)
	w.dlg.OnClose = func() { w.closed = true }
	r.alertWin = w
	r.renderAlerts()
	w.dlg.Show(r.ctx)
}

// renderAlerts fills the open window again (renderRpAlerts redraws it while
// it is open).
func (r *Replicate) renderAlerts() {
	w := r.alertWin
	if w == nil || w.closed {
		return
	}
	w.cards.Children = nil
	items := r.openAlertItems()
	if len(items) == 0 {
		w.cards.Children = append(w.cards.Children, formHelp("No alerts are open now."))
	}
	now := r.Now()
	for _, it := range items {
		job := rpAlertJob(it)
		mean, nowText, running := rpAlertMeaning(it, job)
		title := it.agent.Name
		if it.alert.JobName != "" {
			title += " · " + it.alert.JobName
		}
		head := ui.Text(title, 12.5, ui.WeightBold, ui.ToneText)
		head.Wrap, head.Grow, head.Shrink = true, 1, true
		when := ui.Text(FmtWhen(it.alert.Time, now, false), 12, ui.WeightNormal, ui.ToneMuted)
		top := ui.HBox(8, head, when)
		top.Align = ui.AlignStart
		text := ui.Text(it.alert.Text, 12.5, ui.WeightSemibold, ui.ToneText)
		text.Wrap = true
		kids := []ui.Widget{top, text}
		if mean != "" {
			kids = append(kids, formHelp(mean))
		}
		if nowText != "" {
			l := ui.Text(nowText, 12.5, ui.WeightNormal, ui.ToneMuted)
			if running {
				l.Tone = ui.ToneGood
			}
			l.Wrap = true
			kids = append(kids, l)
		}
		if job != nil {
			agent, id := it.agent.ID, job.Spec.ID
			row := ui.HBox(8)
			row.Wrap, row.RowGap = true, 6
			row.Children = append(row.Children, ui.SecondaryButton("Open the job", "", func() {
				w.dlg.Close()
				r.OpenJob(agent, id)
			}))
			kind := it.alert.Kind
			if !running && (kind == "rpo" || kind == "failing") && job.Status.State != "paused" {
				row.Children = append(row.Children, ui.PrimaryButton("Copy now", func() {
					w.dlg.Close()
					r.OpenJob(agent, id)
					r.jobAction(agent, id, "sync", nil)
				}))
			}
			if job.Status.State == "paused" {
				row.Children = append(row.Children, ui.PrimaryButton("Open the job to resume it", func() {
					w.dlg.Close()
					r.OpenJob(agent, id)
				}))
			}
			kids = append(kids, row)
		}
		accent := ui.Hex("#d08a12")
		if it.alert.Level == "error" {
			accent = ui.Hex("#c8372d")
		}
		w.cards.Children = append(w.cards.Children, &rpAlertCard{Node: ui.Node{Children: []ui.Widget{ui.VBox(4, kids...)}}, Accent: accent})
	}
}

// rpAlertCard is .rp-alert-card: a white card with a 1 px #dbe3ed border,
// a 4 px left edge in the alert's color and 12 px padding.
type rpAlertCard struct {
	ui.Node
	Accent ui.Color
}

func (c *rpAlertCard) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	in := ui.MeasureOf(x, c.Children[0], ui.Size{W: avail.W - 4 - 1 - 24, H: avail.H})
	return ui.Size{W: avail.W, H: in.H + 2 + 24}
}

func (c *rpAlertCard) Layout(x *ui.Ctx, r ui.Rect) {
	c.Bounds = r
	c.Children[0].Layout(x, ui.Rect{X: r.X + 4 + 12, Y: r.Y + 1 + 12, W: r.W - 4 - 1 - 24, H: r.H - 2 - 24})
}

func (c *rpAlertCard) Paint(x *ui.Ctx, cv ui.Canvas) {
	b := c.Bounds
	cv.FillRoundRect(b, 8, x.Theme.Themed(c.Accent, ui.TwinFill))
	inner := ui.Rect{X: b.X + 4, Y: b.Y, W: b.W - 4, H: b.H}
	cv.FillRoundRect(inner, 5, x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill))
	cv.FillRoundRect(ui.Rect{X: inner.X, Y: inner.Y + 1, W: inner.W - 1, H: inner.H - 2}, 4, x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill))
	ui.PaintChildren(x, cv, &c.Node)
}

func (c *rpAlertCard) Event(*ui.Ctx, *ui.Event) bool { return false }

// rpAlertsBox is #rpAlertsBox: the open alerts above the list, newest first
// and at most 30, hidden while there is none.
type rpAlertsBox struct {
	*ui.Box
	lines *ui.Box
	// first and more are the one line that a short window shows instead: the
	// page scrolls there, while this window keeps its room for the list and
	// the details.
	first       *ui.Label
	more        *ui.LinkButton
	short, full ui.Widget
	low         bool
}

func newRpAlertsBox(open func()) *rpAlertsBox {
	b := &rpAlertsBox{lines: ui.VBox(4)}
	head := func() *ui.Label { return inked(vmText("Open alerts", 13, ui.WeightBold, ui.ToneText), "#1b2942") }
	sc := ui.NewScroll(b.lines)
	sc.MaxH = 260
	b.full = ui.VBox(8, head(), sc)
	b.first = vmText("", 12, ui.WeightNormal, ui.ToneText)
	b.first.Shrink, b.first.Grow = true, 1
	b.more = ui.NewLinkButton("Show", open)
	b.more.Tooltip = "Show the open alerts, what each means and how to fix it"
	row := ui.HBox(10, head(), b.first, b.more)
	row.Align = ui.AlignCenter
	b.short = row
	b.short.Base().Hidden = true
	b.Box = ui.VBox(0, b.full, b.short)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		pad := ui.Uniform(10)
		if b.low {
			pad = ui.Insets{Top: 3, Right: 10, Bottom: 3, Left: 10}
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), BorderW: 1, Radius: 10, Padding: pad}
	}
	b.Hidden = true
	return b
}

// fit shows one line only where the whole box would leave the list under
// three rows, or the details without their first lines: card's least height
// with the box has to fit in in, with one row more.
func (b *rpAlertsBox) fit(x *ui.Ctx, card *ui.ToolCard, side bool, in ui.Rect) {
	b.low = false
	b.full.Base().Hidden, b.short.Base().Hidden = false, true
	if b.Hidden {
		return
	}
	if side {
		b.low = in.H < 585 // the details stand beside the list and the box
	} else {
		b.low = card.Least(x, in.W)+28.5 > in.H
	}
	b.full.Base().Hidden, b.short.Base().Hidden = b.low, !b.low
}

func (b *rpAlertsBox) show(items []rpAlertItem, now time.Time) {
	b.Hidden = len(items) == 0
	b.lines.Children = nil
	if !b.Hidden {
		it := items[0]
		b.first.Text = it.agent.Name + ": " + it.alert.Text
		b.more.Text = "Show"
		if len(items) > 1 {
			b.more.Text = "Show all " + itoa(len(items))
		}
		ink := ui.Hex("#74551f")
		if it.alert.Level == "error" {
			ink = ui.Hex("#9b2c22")
		}
		b.first.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ink, ui.TwinText) }
	}
	if len(items) > 30 {
		items = items[:30]
	}
	for _, it := range items {
		hex := "#74551f"
		if it.alert.Level == "error" {
			hex = "#9b2c22"
		}
		when := inked(vmText(FmtWhen(it.alert.Time, now, false), 12, ui.WeightNormal, ui.ToneMuted), "#596b80")
		b.lines.Children = append(b.lines.Children, &rpAlertLine{Node: ui.Node{Children: []ui.Widget{mvRich(it.agent.Name+":", hex, it.alert.Text, hex, when)}}, hex: hex})
	}
}

// rpAlertLine is one li of .rp-alerts: a dot in the line's color, the
// server in bold, the alert and when.
type rpAlertLine struct {
	ui.Node
	hex string
}

func (l *rpAlertLine) in(x *ui.Ctx) float64 { return 15 * x.Sp() }

func (l *rpAlertLine) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	return ui.Size{W: a.W, H: ui.MeasureOf(x, l.Children[0], ui.Size{W: a.W - l.in(x)}).H}
}

func (l *rpAlertLine) Layout(x *ui.Ctx, r ui.Rect) {
	l.Bounds = r
	l.Children[0].Layout(x, ui.Rect{X: r.X + l.in(x), Y: r.Y, W: r.W - l.in(x), H: r.H})
}

func (l *rpAlertLine) Paint(x *ui.Ctx, c ui.Canvas) {
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	lh := math.Ceil(f.Size * 1.45)
	ui.TextCentered(c, f, mvColor(l.hex)(x), l.Bounds.X+2, ui.Rect{X: l.Bounds.X, Y: l.Bounds.Y, W: l.in(x), H: lh}, "•")
	ui.PaintChildren(x, c, &l.Node)
}

func (l *rpAlertLine) Event(*ui.Ctx, *ui.Event) bool { return false }
