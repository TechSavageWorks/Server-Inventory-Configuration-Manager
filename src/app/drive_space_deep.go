//go:build drivetoolkit

package main

// The detailed map of the Space page (rule 456): every file and folder that
// is large enough to be seen, folders with what is in them inside. Files have
// the color of their kind. The simple map (rule 453) is the usual one.

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// spDeep draws a folder as a map: every file and folder gets its share of
// the area, folders with what is in them inside. Files have the color of
// their kind.
type spDeepBox struct {
	id    int32 // -1 for several small ones together
	in    int32 // the folder they are in
	r     ui.Rect
	title bool // a folder whose content is drawn below its name
}

type spDeep struct {
	ui.Node
	s     *mvScreen
	x     *spIndex
	root  int32
	side  bool // beside the list of folders
	free  int64
	spare ui.Rect // the free space
	boxes []spDeepBox
	hover int
}

const (
	spMapDepth = 6
	spMapLeast = 40 // square pixels, below which entries are drawn together
)

func (t *spDeep) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: math.Min(a.H, 420)} }

func (t *spDeep) Layout(_ *ui.Ctx, r ui.Rect) {
	if t.Bounds == r && t.boxes != nil {
		return
	}
	t.Bounds, t.boxes = r, []spDeepBox{}
	r, t.spare = spFreePart(r, t.x.nodes[t.root].Bytes, t.free)
	t.fill(t.root, r, 0)
}

func (t *spDeep) fill(folder int32, r ui.Rect, depth int) {
	kids, all := t.x.items(folder), float64(t.x.nodes[folder].Bytes)
	if all <= 0 || r.W < 4 || r.H < 4 {
		return
	}
	least := all * spMapLeast / (r.W * r.H)
	var sizes []float64
	left := 0.0
	n := 0
	for ; n < len(kids) && float64(t.x.nodes[kids[n]].Bytes) >= least; n++ {
		sizes = append(sizes, float64(t.x.nodes[kids[n]].Bytes))
	}
	for _, k := range kids[n:] {
		left += float64(t.x.nodes[k].Bytes)
	}
	if left > 0 {
		sizes = append(sizes, left)
	}
	// The small ones together can be large; the map needs the largest first.
	place := len(sizes) - 1
	if left > 0 {
		for place > 0 && sizes[place-1] < left {
			sizes[place], place = sizes[place-1], place-1
		}
		sizes[place] = left
	}
	for i, b := range spMap(sizes, r) {
		if b.W < 2 || b.H < 2 {
			continue
		}
		if left > 0 && i == place {
			t.boxes = append(t.boxes, spDeepBox{id: -1, in: folder, r: b})
			continue
		}
		if left > 0 && i > place {
			i--
		}
		id := kids[i]
		box := spDeepBox{id: id, in: folder, r: b}
		if !t.x.has(id, spDir) || len(t.x.items(id)) == 0 || depth+1 >= spMapDepth || b.W < 12 || b.H < 12 {
			t.boxes = append(t.boxes, box)
			continue
		}
		box.title = b.W >= 56 && b.H >= 40
		t.boxes = append(t.boxes, box)
		inside := ui.Rect{X: b.X + 2, Y: b.Y + 2, W: b.W - 5, H: b.H - 5}
		if box.title {
			inside.Y, inside.H = inside.Y+17, inside.H-17
		}
		t.fill(id, inside, depth+1)
	}
}

func (t *spDeep) at(p ui.Point) int {
	for i := len(t.boxes) - 1; i >= 0; i-- { // the innermost come last
		if t.boxes[i].r.Contains(p) {
			return i
		}
	}
	return -1
}

func (t *spDeep) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if n := t.at(e.Pos); n != t.hover {
			t.hover, t.Tooltip = n, ""
			if n >= 0 {
				if b := t.boxes[n]; b.id >= 0 {
					t.Tooltip = spTip(t.x, b.id)
				} else {
					t.Tooltip = "Small things in " + t.x.name(b.in)
				}
			}
			x.Invalidate()
		}
	case ui.MouseLeave:
		t.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if n := t.at(e.Pos); n >= 0 {
			id := t.boxes[n].id
			if id < 0 {
				id = t.boxes[n].in
			}
			if e.Clicks >= 2 && e.Button == ui.ButtonLeft {
				// Open the outermost folder under the pointer that is not
				// open yet, so each double-click goes one step in.
				for id != t.root && t.x.nodes[id].Up != t.root {
					id = t.x.nodes[id].Up
				}
			}
			if id != t.root {
				t.s.clickedMap(t.side, id, e)
			}
		}
		return true
	}
	return false
}

func (t *spDeep) Paint(x *ui.Ctx, c ui.Canvas) {
	th := &x.Theme
	c.PushClip(t.Bounds)
	defer c.PopClip()
	bold, small := th.SansFont(12, ui.WeightSemibold), th.SansFont(11, ui.WeightNormal)
	sel := t.s.space.sel
	spPaintFree(x, c, t.spare, t.free)
	var mark *ui.Rect
	for i := range t.boxes {
		b := &t.boxes[i]
		r := ui.Rect{X: b.r.X, Y: b.r.Y, W: b.r.W - 1, H: b.r.H - 1}
		if b.id < 0 {
			c.FillRect(r, ui.Mix(th.LineStrong, 0.45, th.Surface))
			continue
		}
		n := &t.x.nodes[b.id]
		if b.id == sel {
			mark = &r
		}
		over := 0.0
		if i == t.hover {
			over = 0.12
		}
		if n.Flags&spDir != 0 {
			fill := ui.Mix(th.LineStrong, 0.22+over, th.Surface)
			c.FillRect(r, fill)
			if r.W >= 20 && r.H >= 20 {
				c.StrokeRoundRect(r, 0, 1, th.LineStrong)
			}
			if b.title {
				size := spSize(n.Bytes)
				room := r.W - 10
				if w := c.MeasureText(small, size).W; room > w+60 {
					c.Text(small, th.Ink2, r.Right()-6-w, r.Y+2.5, size)
					room -= w + 8
				}
				c.Text(bold, th.Ink, r.X+5, r.Y+1.5, ui.TextFits(c, bold, t.x.name(b.id), room))
			}
			continue
		}
		part := 0.42
		if n.Flags&spGroup != 0 {
			part = 0.3
		}
		c.FillRect(r, ui.Mix(spMark(x, n), part+over, th.Surface))
		if n.Flags&spGroup != 0 {
			c.StrokeRoundRect(r, 0, 1, th.LineStrong)
		}
		if r.W < 46 || r.H < 17 {
			continue
		}
		c.Text(small, th.Ink, r.X+4, r.Y+1.5, ui.TextFits(c, small, t.x.name(b.id), r.W-8))
		if r.H >= 32 {
			c.Text(small, th.Ink2, r.X+4, r.Y+16, ui.TextFits(c, small, spSize(n.Bytes), r.W-8))
		}
	}
	if mark != nil {
		c.StrokeRoundRect(*mark, 0, 2, th.Ink)
	}
}

type spLegendRow struct{ ui.Node }

func spLegend() ui.Widget { return &spLegendRow{} }

func (l *spLegendRow) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: 16} }
func (l *spLegendRow) Layout(_ *ui.Ctx, r ui.Rect)          { l.Bounds = r }
func (l *spLegendRow) Event(*ui.Ctx, *ui.Event) bool        { return false }
func (l *spLegendRow) Paint(x *ui.Ctx, c ui.Canvas) {
	f := x.Theme.SansFont(11.5, ui.WeightNormal)
	at := l.Bounds.X
	for n := 1; n <= spKindCount; n++ {
		k := n % spKindCount // "Other files" last
		c.FillRoundRect(ui.Rect{X: at, Y: l.Bounds.Y + 3, W: 10, H: 10}, 3, spHue(&x.Theme, k))
		name := spKindNames[k]
		ui.TextCentered(c, f, x.Theme.Ink2, at+15, l.Bounds, name)
		at += 15 + c.MeasureText(f, name).W + 14
	}
}
