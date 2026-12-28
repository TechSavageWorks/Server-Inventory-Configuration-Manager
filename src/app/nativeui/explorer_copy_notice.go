package nativeui

// The source notice survives ReleaseCapture and the nested Windows OLE loop.
// It is paint-only: Windows still owns the cursor and decides whether a target
// accepts a copy. No overlay, focus, hit target, or destination is added here.
type explorerCopyNotice struct{ text string }

func (x *Ctx) ShowExplorerCopyNotice() func() {
	if x == nil || x.UI == nil {
		return func() {}
	}
	u := x.UI
	n := &explorerCopyNotice{text: "Copying to Windows Explorer… Press Escape to cancel."}
	u.explorerNotice = n
	x.Invalidate()
	return func() {
		if u.explorerNotice == n {
			u.explorerNotice = nil
			x.Invalidate()
		}
	}
}

func (u *UI) paintExplorerCopyNotice(c Canvas, win Rect) {
	n := u.explorerNotice
	if n == nil {
		return
	}
	x := &u.Ctx
	f := x.Theme.SansFont(11, WeightNormal)
	const padX, padY = 9.0, 6.0
	width := minf(560, win.W-16-2*padX)
	if width <= 0 {
		return
	}
	lines := wrapText(x, f, n.text, width)
	var widest float64
	for _, line := range lines {
		widest = max(widest, c.MeasureText(f, line).W)
	}
	r := Rect{X: 8, W: widest + 2*padX, H: LineHeight(f)*float64(len(lines)) + 2*padY}
	r.Y = max(4, win.H-16-r.H)
	c.FillRoundRect(r, 5, x.Theme.Panel)
	c.StrokeRoundRect(r, 5, 1, x.Theme.Accent)
	for i, line := range lines {
		c.Text(f, x.Theme.Text, r.X+padX, r.Y+padY+float64(i)*LineHeight(f), line)
	}
}
