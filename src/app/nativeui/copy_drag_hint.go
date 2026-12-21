package nativeui

// copyDragHint is a presentation-only cue for an established in-app copy
// gesture. It is not an overlay widget or a file drop target.
type copyDragHint struct {
	owner Widget
	at    Point
	text  string
}

// SetCopyDragHint gives the current pointer owner a cue without changing
// capture, focus, hit testing or what the receiver accepts.
func (x *Ctx) SetCopyDragHint(owner Widget, at Point, text string) {
	if !x.Pressed(owner) || len(x.UI.overlays) != 0 {
		return
	}
	x.UI.copyHint = copyDragHint{owner: owner, at: at, text: text}
	x.Invalidate()
}

func (x *Ctx) ClearCopyDragHint(owner Widget) {
	if x.UI != nil && x.UI.copyHint.owner == owner {
		x.UI.clearCopyDragHint()
	}
}

func (u *UI) clearCopyDragHint() {
	if u.copyHint.owner != nil {
		u.copyHint = copyDragHint{}
		u.Ctx.Invalidate()
	}
}

// CancelCopyDragHint clears only the in-app gesture which owns an active cue.
// Losing Windows mouse capture must not be interpreted as a drop.
func (u *UI) CancelCopyDragHint() bool {
	owner := u.copyHint.owner
	u.clearCopyDragHint()
	if owner != nil && owner == u.capture {
		if canceled, ok := owner.(interface{ CancelCopyDrag() }); ok {
			canceled.CancelCopyDrag()
		}
		u.capture, u.buttonDown = nil, false
		return true
	}
	return false
}

func (u *UI) paintCopyDragHint(c Canvas, win Rect) {
	h := u.copyHint
	if h.owner == nil || !u.Ctx.Pressed(h.owner) || len(u.overlays) != 0 || !win.Contains(h.at) {
		return
	}
	for w := h.owner; w != u.Root; {
		if w == nil || w.Base().Hidden || w.Base().Disabled {
			return
		}
		w = Parent(u.Root, w)
	}
	x := &u.Ctx
	f := x.Theme.SansFont(11, WeightNormal)
	const padX, padY, edge = 9.0, 6.0, 4.0
	inner := minf(240, win.W-2*edge-2*padX)
	if inner < 1 {
		return
	}
	lines := wrapText(x, f, h.text, inner)
	var widest float64
	for _, line := range lines {
		widest = max(widest, c.MeasureText(f, line).W)
	}
	height := LineHeight(f)*float64(len(lines)) + 2*padY
	r := Rect{W: widest + 2*padX, H: height}
	// Match Classic's +12/+14 hint beside the pointer, clamped to the client.
	r.X = max(edge, minf(win.W-edge-r.W, h.at.X+12))
	r.Y = max(edge, minf(win.H-edge-r.H, h.at.Y+14))
	c.FillRoundRect(r, 5, x.Theme.Panel)
	c.StrokeRoundRect(r, 5, 1, x.Theme.Accent)
	for i, line := range lines {
		c.Text(f, x.Theme.Text, r.X+padX, r.Y+padY+float64(i)*LineHeight(f), line)
	}
}
