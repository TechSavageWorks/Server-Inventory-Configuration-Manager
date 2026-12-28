//go:build drivetoolkit

package main

// The map of the Space page (rule 453): a few large blocks with their names,
// and in each of them the largest things in it. Nothing is drawn that is too
// small for its name; that is one block together, which opens as a list.

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

const (
	spMapBlocks = 10   // most blocks of the folder shown
	spMapInside = 8    // most tiles in a block
	spMapChain  = 0.85 // a folder that is nearly all of its own folder is shown with it
	spMapRest   = "Everything else"
	spMapHead   = 30.0
	spMapGap    = 6.0
)

type spBox struct {
	id    int32 // -1 for the small things together
	in    int32 // the folder they are in
	r     ui.Rect
	hue   int
	high  float64 // of the name above the tiles
	inner bool    // a tile in a block
	head  bool    // a block with tiles below its name
	title string  // of a block, such as "Users › Alex"
	bytes int64
	n     int      // how many small things
	cut   bool     // the name is longer than the block
	lines []string // the name as it is drawn, none when there is no room
}

// spTree draws a folder as a map: every block has its share of the area.
type spTree struct {
	ui.Node
	s     *mvScreen
	x     *spIndex
	root  int32
	boxes []spBox
	hover int
	side  bool // beside the list of folders
	free  spFree

	blocks, inside int  // the most of each
	cuts           bool // more blocks, and some long names are cut
}

func (t *spTree) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: math.Min(a.H, 420)} }

func (t *spTree) Layout(c *ui.Ctx, r ui.Rect) {
	if t.Bounds == r && t.boxes != nil {
		return
	}
	t.Bounds, t.boxes = r, []spBox{}
	r = t.free.split(c, r, t.x.nodes[t.root].Bytes)
	// The gap is taken from every block, so the outer edge gets it back.
	area := ui.Rect{X: r.X, Y: r.Y, W: r.W + spMapGap, H: r.H + spMapGap}
	for _, b := range t.share(c, t.root, t.x.nodes[t.root].Bytes, area, t.blocks, spMapGap, 34) {
		if b.id >= 0 {
			b.hue = t.x.rank(t.root, b.id)
		}
		at := len(t.boxes)
		t.boxes = append(t.boxes, b)
		if b.id < 0 || !t.x.has(b.id, spDir) || b.r.W < 90 || b.r.H < 80 {
			continue
		}
		name := c.Measure(c.Theme.SansFont(13, ui.WeightSemibold), b.title).W
		if name+18 > b.r.W {
			continue // its name needs two lines
		}
		title := c.Theme.SansFont(13, ui.WeightSemibold)
		deep, long := spChain(c, t.x, title, b.id, b.r.W-34-c.Measure(c.Theme.SansFont(12.5, ui.WeightNormal), spSize(b.bytes)).W)
		b.title = long
		// The size stands beside the name, or below it when there is no room.
		b.high = spMapHead
		if c.Measure(c.Theme.SansFont(13, ui.WeightSemibold), b.title).W+c.Measure(c.Theme.SansFont(12.5, ui.WeightNormal), spSize(b.bytes)).W+34 > b.r.W {
			b.high = 44
		}
		inside := ui.Rect{X: b.r.X + 6, Y: b.r.Y + b.high, W: b.r.W - 12 + 3, H: b.r.H - b.high - 6 + 3}
		tiles := t.share(c, deep, b.bytes, inside, t.inside, 3, 22)
		if len(tiles) == 0 || len(tiles) == 1 && tiles[0].id < 0 {
			continue
		}
		b.head = true
		t.boxes[at] = b
		for _, k := range tiles {
			k.hue, k.inner = b.hue, true
			t.boxes = append(t.boxes, k)
		}
	}
}

// spChain leads through folders that hold hardly more than one other folder,
// and puts their names in the block's title while there is room.
func spChain(c *ui.Ctx, x *spIndex, f ui.Font, at int32, room float64) (int32, string) {
	title := x.name(at)
	for {
		next := x.only(at)
		if next < 0 {
			return at, title
		}
		longer := title + " › " + x.name(next)
		if c.Measure(f, longer).W > room {
			return at, title
		}
		at, title = next, longer
	}
}

// only is the folder that nearly fills another one, or -1.
func (x *spIndex) only(id int32) int32 {
	kids := x.items(id)
	if len(kids) == 0 || !x.has(kids[0], spDir) || len(x.items(kids[0])) == 0 || float64(x.nodes[kids[0]].Bytes) < spMapChain*float64(x.nodes[id].Bytes) {
		return -1
	}
	return kids[0]
}

// share lays out the largest entries of a folder and the rest together. It
// takes as many as can be drawn with their whole names; when that is hardly
// any, one long name may be cut.
func (t *spTree) share(c *ui.Ctx, folder int32, all int64, r ui.Rect, most int, gap, low float64) []spBox {
	kids := t.x.items(folder)
	if all <= 0 || r.W < 40 || r.H < 20 {
		return nil
	}
	for most > 0 && (most > len(kids) || t.x.nodes[kids[most-1]].Bytes <= 0) {
		most--
	}
	var best []spBox
	for n := most; n > 0; n-- {
		boxes, cut := t.try(c, folder, kids[:n], all, r, gap, low)
		if t.cuts && boxes != nil && cut <= 1+n/3 {
			return boxes
		}
		if boxes == nil || cut > 1 {
			continue
		}
		if cut == 0 {
			if best == nil || n >= 3 {
				best = boxes
			}
			break
		}
		if best == nil {
			best = boxes
		}
	}
	return best
}

func (t *spTree) try(c *ui.Ctx, folder int32, kids []int32, all int64, r ui.Rect, gap, low float64) ([]spBox, int) {
	var boxes []spBox
	cut := 0
	left := all
	for _, k := range kids {
		n := &t.x.nodes[k]
		left -= n.Bytes
		boxes = append(boxes, spBox{id: k, in: folder, title: t.x.name(k), bytes: n.Bytes})
	}
	if left > 0 {
		// The rest can be the largest; the layout needs that order.
		at := len(boxes)
		for at > 0 && boxes[at-1].bytes < left {
			at--
		}
		boxes = append(boxes, spBox{})
		copy(boxes[at+1:], boxes[at:])
		boxes[at] = spBox{id: -1, in: folder, title: spMapRest, bytes: left, n: len(t.x.items(folder)) - len(kids)}
	}
	sizes := make([]float64, len(boxes))
	for i, b := range boxes {
		sizes[i] = float64(b.bytes)
	}
	font := c.Theme.SansFont(12.5, ui.WeightSemibold)
	if low > 30 {
		font = c.Theme.SansFont(13, ui.WeightSemibold)
	}
	for i, p := range spMap(sizes, r) {
		b := &boxes[i]
		b.r = ui.Rect{X: p.X, Y: p.Y, W: math.Max(1, p.W-gap), H: math.Max(1, p.H-gap)}
		wide := b.r.W - 16
		if b.r.H >= low && wide >= 24 {
			b.lines = spWrap(c, font, b.title, wide, int((b.r.H-8)/16))
			if b.lines == nil && b.id >= 0 && wide >= 56 {
				b.lines, b.cut = []string{b.title}, true
				cut++
			}
		}
		if b.lines == nil && b.id >= 0 {
			return nil, 0
		}
	}
	return boxes, cut
}

// spWrap breaks a name at its spaces into at most two lines, or returns nil
// when it does not fit whole.
func spWrap(c *ui.Ctx, f ui.Font, name string, w float64, most int) []string {
	if c.Measure(f, name).W <= w {
		return []string{name}
	}
	if most < 3 { // the size needs a line too
		return nil
	}
	for i := len(name) - 1; i > 0; i-- {
		if name[i] == ' ' && c.Measure(f, name[:i]).W <= w {
			if c.Measure(f, name[i+1:]).W <= w {
				return []string{name[:i], name[i+1:]}
			}
			return nil
		}
	}
	return nil
}

func (t *spTree) at(p ui.Point) int {
	for i := len(t.boxes) - 1; i >= 0; i-- { // a block's tiles come after it
		if t.boxes[i].r.Contains(p) {
			return i
		}
	}
	if t.free.over(p) {
		return spFreeHover
	}
	return -1
}

func (t *spTree) tip(b *spBox) string {
	if b.id < 0 {
		r := spRest{b.in, b.bytes, b.n}
		return r.tip(t.x) + ", too small to draw here" + mvIf(!t.side, ". Click to see it as a list.")
	}
	if t.x.has(b.id, spDir) {
		return spTip(t.x, b.id) + ". Double-click to open."
	}
	return spTip(t.x, b.id)
}

func (t *spTree) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if n := t.at(e.Pos); n != t.hover {
			t.hover, t.Tooltip, t.Cursor = n, "", ui.CursorArrow
			if n == spFreeHover {
				t.Tooltip, t.Cursor = t.free.tip(), ui.CursorHand
			}
			if n >= 0 {
				t.Tooltip, t.Cursor = t.tip(&t.boxes[n]), ui.CursorHand
			}
			x.Invalidate()
		}
	case ui.MouseLeave:
		t.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		n := t.at(e.Pos)
		if n == spFreeHover && e.Button == ui.ButtonLeft && e.Clicks < 2 {
			t.s.foldFree()
		}
		if n >= 0 {
			if b := t.boxes[n]; b.id >= 0 {
				t.s.clickedMap(t.side, b.id, e)
			} else if t.side {
				t.s.clickedMap(true, b.in, e)
			} else if e.Button == ui.ButtonLeft && e.Clicks < 2 {
				t.s.listed(b.in)
			}
		}
		return true
	}
	return false
}

// listed shows a folder as a list, for what is too small for a picture.
func (s *mvScreen) listed(folder int32) {
	s.space.view = spViewFolders
	s.enter(folder)
}

// dive opens a folder, and goes on through folders that hold hardly more
// than one other folder.
func (s *mvScreen) dive(id int32) {
	if s.space.view == spViewMap {
		for next := s.space.x.only(id); next >= 0; next = s.space.x.only(id) {
			id = next
		}
	}
	s.enter(id)
}

func (t *spTree) Paint(x *ui.Ctx, c ui.Canvas) {
	th := &x.Theme
	sel := t.s.space.sel
	t.free.paint(x, c, t.hover == spFreeHover)
	block, tile, small := th.SansFont(13, ui.WeightSemibold), th.SansFont(12.5, ui.WeightSemibold), th.SansFont(12.5, ui.WeightNormal)
	for i := range t.boxes {
		b := &t.boxes[i]
		color, part, round := spHue(th, b.hue), 0.40, 8.0
		switch {
		case b.head:
			part = 0.16
		case b.id < 0 && b.inner:
			part, round = 0.24, 4
		case b.id < 0:
			color, part = th.LineStrong, 0.40
		case b.inner:
			round = 4
		}
		if b.hue == 0 && b.id >= 0 && !b.head {
			part = 0.26
		}
		if i == t.hover {
			part += 0.12
		}
		c.FillRoundRect(b.r, math.Min(round, math.Min(b.r.W, b.r.H)/2), ui.Mix(color, part, th.Surface))
		if b.id >= 0 && b.id == sel {
			c.StrokeRoundRect(b.r, round, 2, th.Ink)
		}
		size := spSize(b.bytes)
		if b.head {
			head := ui.Rect{X: b.r.X, Y: b.r.Y, W: b.r.W, H: spMapHead}
			ui.TextCentered(c, block, th.Ink, b.r.X+9, head, ui.TextFits(c, block, b.title, b.r.W-16))
			if b.high > spMapHead {
				c.Text(small, th.Ink2, b.r.X+9, b.r.Y+23, size)
			} else {
				ui.TextCentered(c, small, th.Ink2, b.r.Right()-9-c.MeasureText(small, size).W, head, size)
			}
			continue
		}
		f, y := tile, b.r.Y+4
		if !b.inner {
			f, y = block, b.r.Y+7
		}
		for _, line := range b.lines {
			if b.cut {
				line = ui.TextFits(c, f, line, b.r.W-14)
			}
			c.Text(f, th.Ink, b.r.X+8, y, line)
			y += 16
		}
		if len(b.lines) > 0 && y+19 <= b.r.Bottom() && c.MeasureText(small, size).W <= b.r.W-12 {
			c.Text(small, th.Ink2, b.r.X+8, y, size)
		}
	}
}
