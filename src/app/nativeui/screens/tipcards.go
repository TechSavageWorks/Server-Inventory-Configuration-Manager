package screens

import (
	"context"
	"math"
	"net/url"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The cards of the info marks (.simm-tip): why a source drive holds more
// than is copied, and a cutover's estimated phases.

// tipSeg is one colored part of a card's bar.
type tipSeg struct {
	col  ui.Color
	part float64
}

// tipBar is .simm-tip-bar.
type tipBar struct {
	ui.Node
	segs []tipSeg
	// least is a part's least share of the width.
	least float64
}

func (b *tipBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 8} }
func (b *tipBar) Layout(_ *ui.Ctx, r ui.Rect)              { b.Bounds = r }
func (b *tipBar) Event(*ui.Ctx, *ui.Event) bool            { return false }

func (b *tipBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, 4, x.Theme.Themed(ui.Hex("#f0f3f8"), ui.TwinFill))
	at, room := r.X+1, r.W-2-float64(len(b.segs)-1)
	for _, s := range b.segs {
		w := math.Max(3, room*math.Max(b.least, math.Min(1, s.part)))
		if w = math.Min(w, r.Right()-1-at); w > 0 {
			c.FillRect(ui.Rect{X: at, Y: r.Y + 1, W: w, H: r.H - 2}, s.col)
		}
		at += w + 1
	}
	c.StrokeRoundRect(r, 4, 1, x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
}

// tipDot is .simm-tip-dot.
type tipDot struct {
	ui.Node
	col ui.Color
}

func (d *tipDot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 8, H: 8} }
func (d *tipDot) Layout(_ *ui.Ctx, r ui.Rect)      { d.Bounds = r }
func (d *tipDot) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (d *tipDot) Paint(_ *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(ui.Rect{X: d.Bounds.X, Y: d.Bounds.Y + (d.Bounds.H-8)/2, W: 8, H: 8}, 2, d.col)
}

func tipText(s string, size, least float64, weight int, ink string) *ui.Label {
	l := bodyText(s, size, weight, ink)
	l.FzMin = least
	return l
}

// tipHead is .simm-tip-head: the card's title and a small label.
func tipHead(title, pill string) ui.Widget {
	head := ui.HBox(8, grow(tipText(title, 12.5, 11.5, ui.WeightBold, "#101828")))
	head.Align = ui.AlignCenter
	if pill != "" {
		p := ui.HBox(0, tipText(pill, 10.5, 10, ui.WeightSemibold, "#52647c"))
		p.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Themed(ui.Hex("#f6f8fc"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill), BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 2, Right: 8, Bottom: 2, Left: 8}}
		}
		head.Children = append(head.Children, p)
	}
	return head
}

// tipRow is .simm-tip-row; sep puts a line over it.
func tipRow(dot *ui.Color, name, value string, sep bool) ui.Widget {
	row := ui.HBox(6)
	if dot != nil {
		row.Children = append(row.Children, &tipDot{col: *dot})
	}
	v := tipText(value, 11.5, 11, ui.WeightSemibold, "#101828")
	v.Wrap = false
	row.Children = append(row.Children, grow(tipText(name, 11.5, 11, ui.WeightNormal, "#344054")), v)
	row.Align = ui.AlignCenter
	if !sep {
		return row
	}
	return tipLine(8, row)
}

// tipLine puts a hairline over w, top above its text.
func tipLine(top float64, w ui.Widget) ui.Widget {
	b := ui.VBox(0, w)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderSides: &[4]bool{true, false, false, false}, Border: x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill), BorderW: 1, Padding: ui.Insets{Top: top}}
	}
	return b
}

func tipFoot(text string) ui.Widget {
	return tipLine(7, tipText(text, 11, 10.5, ui.WeightNormal, "#52647c"))
}

// exTip is what simmRenderExcludedTip shows.
type exTip struct {
	title, pill, usedLabel, copyLabel, verifiedLabel, foot string
	used, copyable, vss, other, verified                   int64
	active                                                 bool
}

func (t exTip) card() ui.Widget {
	src, own, vss, sys := ui.Hex("#cbd5e1"), ui.Hex("#1d8a52"), ui.Hex("#d08a14"), ui.Hex("#94a3b8")
	if t.active {
		own = ui.Hex("#2563eb")
	}
	or := func(s, d string) string {
		if s == "" {
			return d
		}
		return s
	}
	b := func(v int64) string { return BytesShort(float64(v)) }
	kids := []ui.Widget{tipHead(or(t.title, "Why source drive size differs"), t.pill)}
	bar, total := &tipBar{}, math.Max(1, float64(t.used))
	for _, s := range []struct {
		v   int64
		col ui.Color
	}{{t.copyable, own}, {t.vss, vss}, {t.other, sys}} {
		if s.v > 0 {
			bar.segs = append(bar.segs, tipSeg{s.col, float64(s.v) / total})
		}
	}
	if len(bar.segs) > 0 {
		kids = append(kids, bar)
	}
	rows := ui.VBox(5)
	add := func(col *ui.Color, name string, v int64, sep bool) {
		if v > 0 {
			rows.Children = append(rows.Children, tipRow(col, name, b(v), sep))
		}
	}
	add(&src, or(t.usedLabel, "Source drive used"), t.used, false)
	add(&own, or(t.copyLabel, "Copyable files"), t.copyable, false)
	add(&vss, "Volume Shadow Copies (not copied)", t.vss, false)
	other := "Excluded shadow, system / recycle"
	if t.vss > 0 {
		other = "Other excluded system / recycle"
	}
	add(&sys, other, t.other, false)
	add(nil, or(t.verifiedLabel, "Verified on this computer"), t.verified, true)
	kids = append(kids, rows)
	if t.foot != "" {
		kids = append(kids, tipFoot(t.foot))
	}
	return ui.VBox(9, kids...)
}

// driveTipCard is a drive card's makeExTipSpec; nil when nothing stays
// behind.
func driveTipCard(it DriveItem) ui.Widget {
	ex := it.Ex
	if ex == nil {
		return nil
	}
	foot := "Excluded system, shadow-copy, and recycle data stay on the old server. Click the card for full details."
	if ex.VSS > 0 {
		foot = "Windows Volume Shadow Copies (System Volume Information) stay on the old server and do not carry over. Click the card for full details."
	}
	return exTip{pill: it.Name, used: ex.Used, copyable: ex.Copyable, copyLabel: ex.CopyableLabel, vss: ex.VSS, other: ex.Other, verified: ex.Verified, active: it.Tone == "active", foot: foot}.card()
}

// tipCard says why the old drives use more than what is copied; nil when
// they do not.
func (d *rpDrives) tipCard() ui.Widget {
	const gib = int64(1073741824)
	if d.excluded < gib || d.rawUsed <= d.used {
		return nil
	}
	foot := "Excluded system, shadow-copy, and recycle data stay on the old server and do not carry over. Click any drive card for per-drive bars."
	if d.vss >= gib {
		foot = "Windows Volume Shadow Copies (System Volume Information) and excluded system files stay on the old server and do not carry over. Click any drive card for per-drive bars."
	}
	return exTip{title: "Why source totals are larger", pill: plural(d.count(), "drive"), used: d.rawUsed, usedLabel: "Source drives used", copyable: d.used,
		vss: d.vss, other: d.otherExc, verified: d.copied, verifiedLabel: "Verified on " + d.dest, active: d.running > 0, foot: foot}.card()
}

// cutTipCard is simmRenderCutoverTip: the cutover's estimated phases.
func cutTipCard(est *CeEstimate) ui.Widget {
	total := ceTimeText(est.Insufficient, est.Capped, est.TotalSeconds)
	kids := []ui.Widget{tipHead("Estimated cutover phases", total)}
	sum := 0.0
	for _, p := range est.Phases {
		if !p.off() && p.Seconds > 0 {
			sum += p.Seconds
		}
	}
	bar, rows := &tipBar{least: 0.02}, ui.VBox(5)
	for _, p := range est.Phases {
		col, v := cePhaseColor(p.ID), "Skipped"
		if !p.off() {
			v = ceTimeText(p.Insufficient, p.Capped, p.Seconds)
			if p.Seconds > 0 {
				bar.segs = append(bar.segs, tipSeg{col, p.Seconds / sum})
			}
		}
		rows.Children = append(rows.Children, tipRow(&col, p.Title, v, false))
	}
	if sum > 0 {
		kids = append(kids, bar)
	}
	conf, _ := mhConfLabel(est.Confidence)
	rows.Children = append(rows.Children, tipRow(nil, conf, total, true))
	return ui.VBox(9, append(kids, rows, tipFoot("Open Cut over… or History… for live options and full drive timings."))...)
}

// cutEstFor is rpCutEstFor: the job's own estimate once it was read, and
// typical times until then.
func (r *Replicate) cutEstFor(agent, job string, j RpJob) *CeEstimate {
	if e := r.cutEst[agent+"|"+job]; e != nil {
		return e
	}
	total, first, third := 480.0, 120.0, 180.0
	if j.files != nil {
		total, first, third = 540, 180, 150
	}
	conf := "baseline"
	if j.Status.Rounds >= 5 {
		conf = "medium"
	}
	return &CeEstimate{TotalSeconds: total, MinSeconds: 240, MaxSeconds: 960, Confidence: conf, Phases: []CePhase{
		{ID: "final_copy_source", Title: "Final copy from source", Seconds: first},
		{ID: "turn_off_source", Title: "Turn off source", Seconds: 90},
		{ID: "final_copy_destination", Title: "Final copy to destination", Seconds: third},
		{ID: "reboot_destination", Title: "Reboot into production on destination", Seconds: 120}}}
}

// fetchCutEst is rpPrefetchCutoverEstimate.
func (r *Replicate) fetchCutEst(agent, job string) {
	key := agent + "|" + job
	if r.cutEstAsk[key] {
		return
	}
	if r.cutEstAsk == nil {
		r.cutEstAsk = map[string]bool{}
	}
	r.cutEstAsk[key] = true
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
		defer c()
		var out struct {
			Estimate *CeEstimate `json:"estimate"`
		}
		err := r.api.Get(ctx, "/api/history/cutover-estimate?agent="+url.QueryEscape(agent)+"&job="+url.QueryEscape(job), &out)
		r.onUI(func() {
			delete(r.cutEstAsk, key)
			if err != nil || out.Estimate == nil {
				return
			}
			if r.cutEst == nil {
				r.cutEst = map[string]*CeEstimate{}
			}
			r.cutEst[key] = out.Estimate
		})
	}()
}
