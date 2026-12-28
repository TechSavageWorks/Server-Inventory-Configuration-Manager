package nativeui

// The page's tick boxes and option buttons are the browser's own, tinted
// with accent-color, so both looks follow Chromium's colors rather than the
// theme's: gray edges on white, or on #3b3b3b under color-scheme:dark.
func markColors(x *Ctx, disabled bool) (fill, edge Color) {
	switch dark := x.Theme.IsDark(); {
	case dark && disabled:
		return Hex("#3b3b3b"), Hex("#626262")
	case dark:
		return Hex("#3b3b3b"), Hex("#858585")
	case disabled:
		return Hex("#f8f8f8"), Hex("#d1d1d1")
	}
	return Hex("#ffffff"), Hex("#767676")
}

// markOn is a picked mark's color and the color on it.
func markOn(x *Ctx, disabled bool) (on, inner Color) {
	switch dark := x.Theme.IsDark(); {
	case dark && disabled:
		return Hex("#757575"), Hex("#3b3b3b")
	case disabled:
		return Hex("#d1d1d1"), Hex("#f8f8f8")
	}
	return Hex("#2563eb"), Hex("#ffffff")
}

// PaintTickBox draws a tick box filling box.
func PaintTickBox(x *Ctx, c Canvas, box Rect, on, disabled bool) {
	if on {
		fill, mark := markOn(x, disabled)
		c.FillRoundRect(box, 3, fill)
		DrawIcon(c, "M3.5 8.5l3 3 6-7", box.Inset(Uniform(1)), mark, 2)
		return
	}
	fill, edge := markColors(x, disabled)
	c.FillRoundRect(box, 3, fill)
	c.StrokeRoundRect(box, 3, 1, edge)
}

// PaintRadio draws an option button filling dot, a square.
func PaintRadio(x *Ctx, c Canvas, dot Rect, on, disabled bool) {
	r := dot.W / 2
	fill, edge := markColors(x, disabled)
	if !on {
		c.FillRoundRect(dot, r, fill)
		c.StrokeRoundRect(dot, r, 1, edge)
		return
	}
	mark, inner := markOn(x, disabled)
	c.FillRoundRect(dot, r, inner)
	c.StrokeRoundRect(dot, r, 1, mark)
	in := dot.W * 0.2
	c.FillRoundRect(dot.Inset(Uniform(in)), r-in, mark)
}
