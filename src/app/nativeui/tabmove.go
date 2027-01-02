package nativeui

import "sort"

// TabMover lets the tabs of one strip be put in another order, as the
// page's tmMovable (rule 131): drag a tab (a line shows where it lands),
// press Ctrl+Shift+Left or Right on it, or right-click it for Move left,
// Move right, Move to the start, Move to the end and Put back the original
// order. The strip hands it its events with the tab's position first, and
// draws Paint over each tab. It outlives the tabs, which most strips make
// again on every layout, so a drag goes on when they do.
type TabMover struct {
	// Rects are the tabs' places in the order shown.
	Rects func() []Rect
	// Move puts tab from at position to and saves the order. Saved says
	// whether a changed order is saved; Reset puts back the original one.
	Move  func(from, to int)
	Saved func() bool
	Reset func()

	press, drag, after bool
	from, drop         int
	at                 Point
}

// tabDragStart is how far a pressed tab moves before it is a drag.
const tabDragStart = 4.0

func (m *TabMover) count() int {
	if m.Rects == nil {
		return 0
	}
	return len(m.Rects())
}

// moveTo moves tab i to position to, kept inside the strip (tmMoveTo).
func (m *TabMover) moveTo(x *Ctx, i, to int) {
	if n := m.count(); to > n-1 {
		to = n - 1
	}
	if to < 0 {
		to = 0
	}
	if to == i || i < 0 || i >= m.count() || m.Move == nil {
		return
	}
	m.Move(i, to)
	relayoutNow(x)
}

// Event handles e for tab i and reports whether the tab must not see it.
func (m *TabMover) Event(x *Ctx, e *Event, i int) bool {
	if m == nil || m.Move == nil || i < 0 {
		return false
	}
	switch e.Kind {
	case MouseDown:
		if e.Button == ButtonRight {
			m.openMenu(x, i, e.Pos)
			return true
		}
		if e.Button == ButtonLeft {
			m.press, m.drag, m.from, m.drop, m.at = true, false, i, -1, e.Pos
		}
	case MouseMove:
		if !m.press {
			return false
		}
		if !m.drag {
			dx, dy := e.Pos.X-m.at.X, e.Pos.Y-m.at.Y
			if dx*dx+dy*dy < tabDragStart*tabDragStart {
				return false
			}
			m.drag = true
		}
		m.drop = -1
		for k, r := range m.Rects() {
			if k != m.from && r.Contains(e.Pos) {
				m.drop, m.after = k, e.Pos.X > r.X+r.W/2
			}
		}
		x.Invalidate()
		return true
	case MouseUp:
		if e.Button == ButtonRight {
			return true
		}
		was := m.drag
		m.press, m.drag = false, false
		if !was {
			return false
		}
		x.Invalidate()
		if to := m.drop; to >= 0 {
			if m.after {
				to++
			}
			if m.from < to {
				to--
			}
			m.moveTo(x, m.from, to)
		}
		return true
	case KeyDown:
		if m.drag && e.Key == KeyEscape {
			m.press, m.drag = false, false
			x.Invalidate()
			return true
		}
		if isMenuKey(e) {
			r := m.Rects()[i]
			m.openMenu(x, i, Point{X: r.X, Y: r.Bottom() + 2})
			return true
		}
		if e.Ctrl() && e.Shift() && !e.Alt() && (e.Key == KeyArrowLeft || e.Key == KeyArrowRight) {
			to := i + 1
			if e.Key == KeyArrowLeft {
				to = i - 1
			}
			m.moveTo(x, i, to)
			return true
		}
	}
	return false
}

func (m *TabMover) openMenu(x *Ctx, i int, at Point) {
	n := m.count()
	if i >= n {
		return
	}
	saved := m.Saved != nil && m.Saved()
	OpenMenuAt(x, at, []MenuItem{
		{Text: "Move left", Disabled: i == 0, Action: func() { m.moveTo(x, i, i-1) }},
		{Text: "Move right", Disabled: i == n-1, Action: func() { m.moveTo(x, i, i+1) }},
		{Text: "Move to the start", Disabled: i == 0, Action: func() { m.moveTo(x, i, 0) }},
		{Text: "Move to the end", Disabled: i == n-1, Action: func() { m.moveTo(x, i, n-1) }},
		{Text: "Put back the original order", Disabled: !saved, Action: func() {
			if m.Reset != nil {
				m.Reset()
				relayoutNow(x)
			}
		}},
	}, 215) // .help-list's min-width
}

// Paint marks tab i, drawn at r on bg: faded while it is dragged, with a
// line on the side where the dragged tab lands (.tm-before, .tm-after).
func (m *TabMover) Paint(x *Ctx, c Canvas, i int, r Rect, bg Color) {
	if m == nil || !m.drag {
		return
	}
	switch i {
	case m.from:
		c.FillRect(r, bg.WithAlpha(0.45))
	case m.drop:
		bar := Rect{X: r.X, Y: r.Y, W: 3, H: r.H}
		if m.after {
			bar.X = r.Right() - 3
		}
		c.FillRect(bar, x.Theme.Primary)
	}
}

// SavedOrder is the order ids are shown in: the positions in ids, those the
// saved order names first and in its order, the others after them (tmApply).
func SavedOrder(ids, saved []string) []int {
	rank := map[string]int{}
	for i, id := range saved {
		rank[id] = i
	}
	out := make([]int, len(ids))
	for i := range out {
		out[i] = i
	}
	at := func(i int) int {
		if r, ok := rank[ids[i]]; ok {
			return r
		}
		return len(saved) + i
	}
	sort.SliceStable(out, func(a, b int) bool { return at(out[a]) < at(out[b]) })
	return out
}

// MoveID is ids with the one at from put at position to.
func MoveID(ids []string, from, to int) []string {
	out := make([]string, 0, len(ids))
	for i, id := range ids {
		if i != from {
			out = append(out, id)
		}
	}
	if from < 0 || from >= len(ids) || to < 0 || to > len(out) {
		return append([]string(nil), ids...)
	}
	return append(out[:to], append([]string{ids[from]}, out[to:]...)...)
}

func relayoutNow(x *Ctx) {
	if x.UI != nil {
		x.UI.Layout()
	}
	x.Invalidate()
}
