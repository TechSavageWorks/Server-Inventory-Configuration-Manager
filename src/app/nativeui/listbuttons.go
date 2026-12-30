package nativeui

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
func (l *List) onSpot() *rowSpot {
	if l.spotKey == "" {
		return nil
	}
	for i := range l.spots {
		if s := &l.spots[i]; s.key == l.spotKey && s.n == l.spotN {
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

// stops are the Tab stops in order: the buttons, and nil for the chosen row,
// before its own buttons; at is the one with the keyboard.
func (l *List) stops() (list []*rowSpot, at int) {
	sel, placed := l.index(l.Selected), false
	for i := range l.spots {
		s := &l.spots[i]
		if !placed && l.index(s.key) >= sel {
			list, placed = append(list, nil), true
		}
		list = append(list, s)
	}
	if !placed {
		list = append(list, nil)
	}
	on := l.onSpot()
	for i, s := range list {
		if s == on {
			at = i
		}
	}
	return list, at
}

// tabKey goes on to the next stop of the list; false at its end.
func (l *List) tabKey(x *Ctx, forward bool) bool {
	list, at := l.stops()
	if at--; forward {
		at += 2
	}
	if at < 0 || at >= len(list) {
		return false
	}
	l.toSpot(list[at])
	x.Invalidate()
	return true
}

// tabInto is Tab reaching the list: its first stop, or its last with Shift.
func (l *List) tabInto(forward bool) {
	list, _ := l.stops()
	if forward {
		l.toSpot(list[0])
	} else {
		l.toSpot(list[len(list)-1])
	}
}

// pressSpot presses the button with the keyboard.
func (l *List) pressSpot(x *Ctx) bool {
	s := l.onSpot()
	if s == nil {
		return false
	}
	l.click(x, &Event{Kind: MouseUp, Button: ButtonLeft, Clicks: 1, Pos: Point{s.r.X + s.r.W/2, s.r.Y + s.r.H/2}})
	return true
}
