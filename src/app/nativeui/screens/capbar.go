package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// CapBarOpts is renderCapBar's options: what is used, planned growth, the
// total and the safety reserve, with their legend words.
type CapBarOpts struct {
	Label                  string
	Used, Growth, Total    float64
	Reserve, Free          float64
	UsedLabel, GrowthLabel string
}

// capSeg is the bar itself (.cap-bar): used, growth (or over in red) and
// free, with the reserve floor as a dashed red line.
type capSeg struct {
	growthLabel string
	ui.Node
	used, growth, free, total, reserve float64
	over                               bool
}

func (b *capSeg) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 10} }
func (b *capSeg) Layout(_ *ui.Ctx, r ui.Rect)              { b.Bounds = r }
func (b *capSeg) Event(*ui.Ctx, *ui.Event) bool            { return false }

// TipAt names the part of the bar under the pointer.
func (b *capSeg) TipAt(p ui.Point) string {
	r := b.Bounds
	if !r.Contains(p) || r.W <= 0 || b.total <= 0 {
		return ""
	}
	at := (p.X - r.X) / r.W * 100
	if b.reserve > 0 && b.reserve < b.total && math.Abs(at-maxF(2, minF(98, (b.total-b.reserve)/b.total*100)))*r.W/100 <= 2 {
		return "Safety reserve floor: keep " + BytesShort(b.reserve) + " free"
	}
	used := minF(100, b.used/b.total*100)
	switch {
	case at < used:
		return "Used: " + BytesShort(b.used)
	case at < used+minF(100-used, b.growth/b.total*100):
		return b.growthLabel + ": " + BytesShort(b.growth)
	}
	return "Free: " + BytesShort(b.free)
}

func (b *capSeg) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, r.H/2, x.Theme.Themed(ui.Hex("#e9f6ee"), ui.TwinFill))
	c.PushClip(r)
	at := r.X
	usedW := r.W * minF(100, b.used/b.total*100) / 100
	if usedW > 0 {
		c.FillRect(ui.Rect{X: at, Y: r.Y, W: usedW, H: r.H}, ui.Hex("#2563eb"))
		at += usedW
	}
	gp := minF(maxF(0, 100-b.used/b.total*100), b.growth/b.total*100)
	if gw := r.W * gp / 100; gw > 0 {
		col := ui.Hex("#93c5fd")
		if b.over {
			col = ui.Hex("#c2413a")
		}
		c.FillRect(ui.Rect{X: at, Y: r.Y, W: gw, H: r.H}, col)
	}
	if b.reserve > 0 && b.reserve < b.total {
		left := maxF(2, minF(98, (b.total-b.reserve)/b.total*100))
		lx := r.X + r.W*left/100
		red := ui.Hex("#c2413a")
		for y := r.Y; y < r.Y+r.H; y += 4 {
			c.Line(ui.Point{X: lx, Y: y}, ui.Point{X: lx, Y: minF(y+2, r.Y+r.H)}, 2, red)
		}
	}
	c.PopClip()
	c.StrokeRoundRect(r, r.H/2, 1, x.Theme.Themed(ui.Hex("#cbd5e3"), ui.TwinFill))
}

// swatch is a legend's 8 px square.
type swatch struct {
	ui.Node
	col ui.Color
	// line is the reserve's: 2 px wide, 10 high; edge is a border.
	line bool
	edge bool
}

func (s *swatch) Measure(_ *ui.Ctx, _ ui.Size) ui.Size {
	if s.line {
		return ui.Size{W: 2, H: 10}
	}
	return ui.Size{W: 8, H: 8}
}
func (s *swatch) Layout(_ *ui.Ctx, r ui.Rect)   { s.Bounds = r }
func (s *swatch) Event(*ui.Ctx, *ui.Event) bool { return false }
func (s *swatch) Paint(x *ui.Ctx, c ui.Canvas) {
	if s.line {
		c.FillRect(s.Bounds, s.col)
		return
	}
	c.FillRoundRect(s.Bounds, 2, s.col)
	if s.edge {
		c.StrokeRoundRect(s.Bounds, 2, 1, x.Theme.Themed(ui.Hex("#a7d7b8"), ui.TwinFill))
	}
}

// CapBar is renderCapBar: the label and free space, the segmented bar and
// its legend.
func CapBar(o CapBarOpts) ui.Widget {
	used, growth, reserve, total := maxF(0, o.Used), maxF(0, o.Growth), maxF(0, o.Reserve), maxF(0, o.Total)
	if total == 0 && o.Free > 0 {
		total = used + growth + o.Free
	}
	if total == 0 {
		total = maxF(used+growth+reserve, 1)
	}
	free := maxF(0, total-used-growth)
	short := maxF(0, used+growth+reserve-total)
	label := o.Label
	if label == "" {
		label = "Storage capacity"
	}
	sum := BytesShort(free) + " free of " + BytesShort(total)
	tone := ui.ToneMuted
	if short > 0 {
		sum, tone = "Short by "+BytesShort(short)+" ("+BytesShort(free)+" free of "+BytesShort(total)+")", ui.ToneBad
	}
	head := ui.HBox(8, ui.Text(label, 12, ui.WeightSemibold, ui.ToneText), ui.Spacer(), ui.Text(sum, 12, ui.WeightSemibold, tone))
	head.Align = ui.AlignCenter
	gl0 := orText(o.GrowthLabel, "Planned / growth")
	bar := &capSeg{used: used, growth: growth, free: free, total: total, reserve: reserve, over: used+growth > total, growthLabel: gl0}
	item := func(col, text string) ui.Widget {
		r := ui.HBox(5, &swatch{col: ui.Hex(col), line: col == "#c2413a", edge: col == "#e9f6ee"}, ui.Text(text, 11.5, ui.WeightNormal, ui.ToneMuted))
		r.Align = ui.AlignCenter
		return r
	}
	ul := o.UsedLabel
	if ul == "" {
		ul = "Used"
	}
	gl := o.GrowthLabel
	if gl == "" {
		gl = "Growth"
	}
	legend := ui.HBox(12, item("#2563eb", ul+" "+BytesShort(used)))
	legend.Wrap = true
	if growth > 0 {
		legend.Children = append(legend.Children, item("#93c5fd", gl+" "+BytesShort(growth)))
	}
	legend.Children = append(legend.Children, item("#e9f6ee", "Free "+BytesShort(free)))
	if reserve > 0 {
		legend.Children = append(legend.Children, item("#c2413a", "Reserve "+BytesShort(reserve)))
	}
	legend.Children = append(legend.Children, ui.Spacer())
	return ui.VBox(6, head, bar, legend)
}
