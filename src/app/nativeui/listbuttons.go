package nativeui

import (
	"math"
	"strings"
)

// The buttons a list's cells draw, such as Roll back… in a row, are Tab
// stops of their own as the page's are, and a window one of them opened
// gives the keyboard back to it.

// rowSpot is one button of a row, as last drawn.
type rowSpot struct {
	key string
	n   int // which one of its row
	r   Rect
}

// listSpots is what a List knows of its rows' buttons: those last drawn, the
// row being drawn, and the one with the keyboard.
type listSpots struct {
	spots   []rowSpot
	drawing string
	spotKey string
	spotN   int
}

// RowButton tells the list being drawn that r is a button of the row being
// drawn. Its column's Click runs it.
func RowButton(x *Ctx, r Rect) {
	if x.UI == nil || x.UI.rowOf == nil {
		return
	}
	l, n := x.UI.rowOf, 0
	for _, s := range l.spots {
		if s.key == l.drawing {
			n++
		}
	}
	l.spots = append(l.spots, rowSpot{l.drawing, n, r})
}

// onSpot is the button with the keyboard; nil when the row has it, or the
// button is gone.
func (l *List) onSpot(spots []rowSpot) *rowSpot {
	if l.spotKey == "" {
		return nil
	}
	for i := range spots {
		if s := &spots[i]; s.key == l.spotKey && s.n == l.spotN {
			return s
		}
	}
	return nil
}

func (l *List) toSpot(s *rowSpot) {
	if l.spotKey, l.spotN = "", 0; s != nil {
		l.spotKey, l.spotN = s.key, s.n
	}
}

// pressedSpot puts the keyboard where the mouse pressed.
func (l *List) pressedSpot(p Point) {
	l.toSpot(nil)
	for i := range l.spots {
		if l.spots[i].r.Contains(p) {
			l.toSpot(&l.spots[i])
		}
	}
}

// listStop is one Tab stop of a list: a button of a row, a control of a
// heading or of the card, or the chosen row.
type listStop struct {
	row  int // in l.order
	spot *rowSpot
	w    Widget
}

// noInk measures but draws nothing.
type noInk struct{ x *Ctx }

func (noInk) FillRect(Rect, Color)                          {}
func (noInk) FillRoundRect(Rect, float64, Color)            {}
func (noInk) StrokeRoundRect(Rect, float64, float64, Color) {}
func (noInk) Line(a, b Point, w float64, c Color)           {}
func (noInk) StrokePath([][]Point, float64, Color)          {}
func (noInk) FillPath([][]Point, Color)                     {}
func (noInk) Text(f Font, c Color, x, y float64, s string)  {}
func (n noInk) MeasureText(f Font, s string) Size           { return n.x.Measure(f, s) }
func (noInk) PushClip(Rect)                                 {}
func (noInk) PopClip()                                      {}

// rowSpots is what row i's buttons would be, drawn where the list is now.
func (l *List) rowSpots(x *Ctx, i int, body Rect, cols []Rect) []rowSpot {
	drawn, was, key := l.spots, x.UI.rowOf, l.order[i]
	l.spots, x.UI.rowOf, l.drawing = nil, l, key
	y, h := body.Y+l.rowTop(i)-l.offset, l.rowHOf(key)
	for ci, col := range l.Columns {
		if !col.Hidden && col.Paint != nil {
			col.Paint(x, noInk{x}, key, Rect{cols[ci].X, y, cols[ci].W, h}.Inset(l.cellPad()))
		}
	}
	out := l.spots
	l.spots, x.UI.rowOf = drawn, was
	return out
}

// stops are the list's Tab stops from top to bottom, those of rows out of
// view included, as the page's rows are all there; at is the one with the
// keyboard.
func (l *List) stops(x *Ctx) (list []listStop, at int) {
	defer l.holdTops()()
	drawn := l.spots
	body, cols, sel := l.body(), l.colRects(), l.index(l.Selected)
	at = -1
	add := func(s listStop) {
		on := false
		switch {
		case s.w != nil:
			on = x.UI.focus == s.w
		case x.UI.focus != Widget(l):
		case s.spot != nil:
			on = l.spotKey == s.spot.key && l.spotN == s.spot.n
		default:
			on = l.onSpot(drawn) == nil
		}
		if on {
			at = len(list)
		}
		list = append(list, s)
	}
	if sel < 0 {
		add(listStop{row: -1})
	}
	for i, key := range l.order {
		if IsGroupRow(key) {
			if l.GroupHead != nil {
				for _, w := range focusables(l.GroupHead(strings.TrimPrefix(key, groupPrefix))) {
					add(listStop{row: i, w: w})
				}
			}
			continue
		}
		if i == sel {
			add(listStop{row: i})
		}
		for _, s := range l.rowSpots(x, i, body, cols) {
			s := s
			add(listStop{row: i, spot: &s})
		}
	}
	if l.showsCard() {
		for _, w := range focusables(l.EmptyCard) {
			add(listStop{row: -1, w: w})
		}
	}
	return list, at
}

// tabKey goes on to the next stop of the list; false at its end.
func (l *List) tabKey(x *Ctx, forward bool) bool {
	if x.UI == nil {
		return false
	}
	list, at := l.stops(x)
	if at < 0 {
		return false
	}
	if at--; forward {
		at += 2
	}
	if at < 0 || at >= len(list) {
		return false
	}
	l.toStop(x, list[at])
	return true
}

// tabInto is Tab reaching the list: its first stop, or its last with Shift.
func (l *List) tabInto(x *Ctx, forward bool) {
	list, _ := l.stops(x)
	if len(list) == 0 {
		return
	}
	if forward {
		l.toStop(x, list[0])
	} else {
		l.toStop(x, list[len(list)-1])
	}
}

// toStop gives s the keyboard and scrolls it into view, as a browser does.
func (l *List) toStop(x *Ctx, s listStop) {
	l.toSpot(s.spot)
	if s.row >= 0 {
		l.showRow(s.row)
	}
	if s.spot != nil {
		if r, b := s.spot.r, l.body(); r.X < b.X {
			l.scrollX += r.X - b.X - 8
		} else if right := b.X + l.viewW(); r.Right() > right {
			l.scrollX += r.Right() - right + 8
		}
		l.scrollX = math.Max(0, math.Min(l.scrollX, l.hmax()))
	}
	if s.w != nil {
		l.placeHeads(x)
		x.UI.SetFocus(s.w)
	} else {
		x.UI.SetFocus(l)
	}
	x.Invalidate()
}

// pressSpot presses the button with the keyboard.
func (l *List) pressSpot(x *Ctx) bool {
	i := l.index(l.spotKey)
	if x.UI == nil || x.UI.focus != Widget(l) || l.spotKey == "" || i < 0 {
		return false
	}
	// Laid out again: the press may come before the list is drawn anew.
	s := l.onSpot(l.rowSpots(x, i, l.body(), l.colRects()))
	if s == nil {
		return false
	}
	l.click(x, &Event{Kind: MouseUp, Button: ButtonLeft, Clicks: 1, Pos: Point{s.r.X + s.r.W/2, s.r.Y + s.r.H/2}})
	return true
}
