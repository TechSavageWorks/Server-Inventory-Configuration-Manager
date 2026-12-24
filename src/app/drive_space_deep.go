//go:build drivetoolkit

package main

// The detailed map of the Space page (rule 456): the blocks of the simple map
// (rule 453), with folders inside folders down to single files. It has the
// simple map's look: a color for each of the largest folders, round corners,
// gaps and no outlines. A folder inside another one is a shade darker.

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

type spDeepBox struct {
	id    int32 // -1 for the small things together
	in    int32 // the folder they are in
	r     ui.Rect
	hue   int
	depth int
	bytes int64
	head  bool     // a folder whose content is drawn below its name
	title string   // of a folder, such as "Users › Alex"
	lines []string // the name as it is drawn, none when there is no room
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
	spMapLeast = 260 // square pixels, below which entries are drawn together
)

func (t *spDeep) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: math.Min(a.H, 420)} }

func (t *spDeep) Layout(c *ui.Ctx, r ui.Rect) {
	if t.Bounds == r && t.boxes != nil {
		return
	}
	t.Bounds, t.boxes = r, []spDeepBox{}
	r, t.spare = spFreePart(r, t.x.nodes[t.root].Bytes, t.free)
	t.fill(c, t.root, r, 0, 0)
}

// alike says that a folder holds many files of much the same size. Seven of
// them in colors and all others gray would say nothing, so they get one color.
func (t *spDeep) alike() bool {
	kids, sum := t.x.items(t.root), int64(0)
	if len(kids) <= len(spHues[0]) {
		return false
	}
	for _, k := range kids[:len(spHues[0])] {
		if t.x.has(k, spDir|spGroup) {
			return false
		}
		sum += t.x.nodes[k].Bytes
	}
	return sum < t.x.nodes[t.root].Bytes/2
}

func (t *spDeep) fill(c *ui.Ctx, folder int32, r ui.Rect, depth, hue int) {
	kids, all := t.x.items(folder), float64(t.x.nodes[folder].Bytes)
	if all <= 0 || r.W < 4 || r.H < 4 {
		return
	}
	gap := [...]float64{spMapGap, 3, 2}[int(math.Min(float64(depth), 2))]
	// The gap is taken from every block, so the outer edge gets it back.
	r.W, r.H = r.W+gap, r.H+gap
	least := all * spMapLeast / (r.W * r.H)
	n := 0
	for n < len(kids) && float64(t.x.nodes[kids[n]].Bytes) >= least {
		n++
	}
	var boxes []spDeepBox
	left := int64(0)
	for i, k := range kids {
		if i < n {
			boxes = append(boxes, spDeepBox{id: k, in: folder, hue: hue, depth: depth, bytes: t.x.nodes[k].Bytes, title: t.x.name(k)})
		} else {
			left += t.x.nodes[k].Bytes
		}
	}
	if left > 0 {
		// The small ones together can be large; the map needs that order.
		at := len(boxes)
		for at > 0 && boxes[at-1].bytes < left {
			at--
		}
		boxes = append(boxes, spDeepBox{})
		copy(boxes[at+1:], boxes[at:])
		boxes[at] = spDeepBox{id: -1, in: folder, hue: hue, depth: depth, bytes: left, title: spMapRest}
	}
	sizes := make([]float64, len(boxes))
	for i := range boxes {
		sizes[i] = float64(boxes[i].bytes)
	}
	alike := depth == 0 && t.alike()
	name, small := c.Theme.SansFont(12.5, ui.WeightSemibold), c.Theme.SansFont(12.5, ui.WeightNormal)
	high, edge := 23.0, 3.0
	if depth == 0 {
		name, high, edge = c.Theme.SansFont(13, ui.WeightSemibold), spMapHead, 6
	}
	for i, p := range spMap(sizes, r) {
		b := boxes[i]
		b.r = ui.Rect{X: p.X, Y: p.Y, W: p.W - gap, H: p.H - gap}
		if b.r.W < 2 || b.r.H < 2 {
			continue
		}
		if depth == 0 && b.id >= 0 {
			if b.hue = t.x.rank(t.root, b.id); alike {
				b.hue = 1
			}
		}
		if b.id >= 0 && t.x.has(b.id, spDir) && len(t.x.items(b.id)) > 0 && depth+1 < spMapDepth && b.r.W >= 72 && b.r.H >= high+34 {
			b.head = true
			deep, title := spChain(c, t.x, name, b.id, b.r.W-34-c.Measure(small, spSize(b.bytes)).W)
			b.title = title
			t.boxes = append(t.boxes, b)
			t.fill(c, deep, ui.Rect{X: b.r.X + edge, Y: b.r.Y + high, W: b.r.W - 2*edge, H: b.r.H - high - edge}, depth+1, b.hue)
			continue
		}
		if wide := b.r.W - 14; b.r.H >= 21 && wide >= 26 {
			b.lines = spWrap(c, name, b.title, wide, int((b.r.H-6)/16))
			if b.lines == nil && b.id >= 0 && wide >= 40 {
				b.lines = []string{b.title} // cut when it is drawn
			}
		}
		t.boxes = append(t.boxes, b)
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
			t.hover, t.Tooltip, t.Cursor = n, "", ui.CursorArrow
			if n >= 0 {
				t.Cursor = ui.CursorHand
				if b := t.boxes[n]; b.id >= 0 {
					t.Tooltip = spTip(t.x, b.id)
				} else {
					t.Tooltip = "Small things in " + t.x.name(b.in) + ": " + spSize(b.bytes)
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
	sel := t.s.space.sel
	spPaintFree(x, c, t.spare, t.free)
	first, name, small := th.SansFont(13, ui.WeightSemibold), th.SansFont(12.5, ui.WeightSemibold), th.SansFont(12.5, ui.WeightNormal)
	for i := range t.boxes {
		b := &t.boxes[i]
		// A folder is as dark as it is deep, and what is in it darker.
		color, part, round := spHue(th, b.hue), 0.16+0.07*float64(b.depth), 4.0
		if b.depth == 0 {
			round = 8
		}
		switch {
		case b.head:
		case b.id < 0 && b.depth == 0:
			color, part = th.LineStrong, 0.40
		case b.id < 0:
			// Hardly darker than the folder it is in.
			part -= 0.02
		case b.hue == 0:
			part = 0.26 + 0.07*float64(b.depth)
		default:
			part = math.Min(0.58, 0.40+0.05*float64(b.depth))
		}
		if i == t.hover {
			part += 0.12
		}
		round = math.Min(round, math.Min(b.r.W, b.r.H)/3)
		c.FillRoundRect(b.r, round, ui.Mix(color, part, th.Surface))
		if b.id >= 0 && b.id == sel {
			c.StrokeRoundRect(b.r, round, 2, th.Ink)
		}
		f := name
		if b.depth == 0 {
			f = first
		}
		size := spSize(b.bytes)
		if b.head {
			head, room := ui.Rect{X: b.r.X, Y: b.r.Y, W: b.r.W, H: 23}, b.r.W-16
			if b.depth == 0 {
				head.H = spMapHead
			}
			if w := c.MeasureText(small, size).W; c.MeasureText(f, b.title).W+w+24 <= b.r.W {
				ui.TextCentered(c, small, th.Ink2, b.r.Right()-8-w, head, size)
			}
			ui.TextCentered(c, f, th.Ink, b.r.X+8, head, ui.TextFits(c, f, b.title, room))
			continue
		}
		y := b.r.Y + 3
		if b.depth == 0 && b.r.H >= 34 {
			y = b.r.Y + 7
		}
		for _, line := range b.lines {
			c.Text(f, th.Ink, b.r.X+7, y, ui.TextFits(c, f, line, b.r.W-12))
			y += 16
		}
		if len(b.lines) > 0 && y+18 <= b.r.Bottom() && c.MeasureText(small, size).W <= b.r.W-12 {
			c.Text(small, th.Ink2, b.r.X+7, y, size)
		}
	}
}
