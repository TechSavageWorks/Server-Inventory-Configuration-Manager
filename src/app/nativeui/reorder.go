package nativeui

// ReorderHandle is the page's reorder handle (roHandle, .ro-handle): a
// 22x26 grip before each item of a list the person can put in order.
// Drag it onto another item, or focus it and press the arrow keys, Home
// or End. Items reports the list's item rectangles in order and Index
// this handle's item; Move moves item from to position to.
type ReorderHandle struct {
	Node
	Name  string
	Index func() int
	Items func() []Rect
	Move  func(from, to int)
	// Drop, while a drag is over another item, is that item and whether
	// the drop goes after it; -1 when there is none. The list paints the
	// page's blue line (.ro-before, .ro-after) from it.
	Drop  int
	After bool
	drag  bool
	hover bool
}

// NewReorderHandle makes a handle for one item.
func NewReorderHandle(name string, index func() int, items func() []Rect, move func(from, to int)) *ReorderHandle {
	h := &ReorderHandle{Name: name, Index: index, Items: items, Move: move, Drop: -1}
	h.Focusable, h.Cursor = true, CursorHand
	h.Tooltip = "Drag to move " + name + ", or press the arrow keys"
	h.Label = "Move " + name
	return h
}

func (h *ReorderHandle) Measure(*Ctx, Size) Size { return Size{W: 22, H: 26} }
func (h *ReorderHandle) Layout(_ *Ctx, r Rect)   { h.Bounds = r }

func (h *ReorderHandle) Paint(x *Ctx, c Canvas) {
	col := x.Theme.Themed(Hex("#7a8aa0"), TwinText)
	if h.hover || x.FocusVisible(h) || h.drag {
		c.FillRoundRect(h.Bounds, 4, x.Theme.Themed(Hex("#e8f0fd"), TwinFill))
		col = x.Theme.Themed(Hex("#1f5fbf"), TwinText)
	}
	if x.FocusVisible(h) {
		c.StrokeRoundRect(h.Bounds, 4, 2, Hex("#2563eb"))
	}
	// Six dots, two columns of three, in a 14px square.
	cx, cy := h.Bounds.X+h.Bounds.W/2, h.Bounds.Y+h.Bounds.H/2
	for _, dx := range []float64{-2.5, 2.5} {
		for _, dy := range []float64{-4.5, 0, 4.5} {
			c.FillRoundRect(Rect{X: cx + dx - 1.25, Y: cy + dy - 1.25, W: 2.5, H: 2.5}, 1.25, col)
		}
	}
}

// target is the item under p and whether p is in its lower half.
func (h *ReorderHandle) target(p Point) (int, bool) {
	for i, r := range h.Items() {
		if p.Y >= r.Y && p.Y < r.Bottom() {
			return i, p.Y > r.Y+r.H/2
		}
	}
	return -1, false
}

func (h *ReorderHandle) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		if !h.drag {
			if v := h.Bounds.Contains(e.Pos); v != h.hover {
				h.hover = v
				x.Invalidate()
			}
			return false
		}
		t, after := h.target(e.Pos)
		if t == h.Index() {
			t = -1
		}
		if t != h.Drop || after != h.After {
			h.Drop, h.After = t, after
			x.Invalidate()
		}
		return true
	case MouseLeave:
		h.hover = false
		x.Invalidate()
	case MouseDown:
		if e.Button == ButtonLeft {
			x.Focus(h)
			h.drag, h.Drop = true, -1
			x.Capture(h)
			x.Invalidate()
			return true
		}
	case MouseUp:
		if !h.drag {
			return false
		}
		h.drag = false
		from, t, after := h.Index(), h.Drop, h.After
		h.Drop = -1
		x.Invalidate()
		if t < 0 || from < 0 {
			return true
		}
		to := t
		if after {
			to++
		}
		if to > from {
			to--
		}
		if to != from && h.Move != nil {
			h.Move(from, to)
		}
		return true
	case KeyDown:
		i, n := h.Index(), len(h.Items())
		to := -1
		switch e.Key {
		case KeyArrowUp, KeyArrowLeft:
			to = i - 1
		case KeyArrowDown, KeyArrowRight:
			to = i + 1
		case KeyHome:
			to = 0
		case KeyEnd:
			to = n - 1
		default:
			return false
		}
		if to >= 0 && to < n && to != i && h.Move != nil {
			h.Move(i, to)
		}
		return true
	}
	return false
}
