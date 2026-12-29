package nativeui

import "math"

// ToolCard is a tool's card (.card with .card-header): the white panel
// every tool sits in, with a one-line header (the tool's name and its About
// toggle, rule: tool headers one line + About) and the body below.
type ToolCard struct {
	Node
	head  *Box
	title *Label
	About *AboutToggle
	body  *Box
	// page holds the body and scrolls it in a window too short for even the
	// least of a list tool's parts, as the page does (800x600).
	page *Scroll
	foot *Box
	// ShortHead leaves the header out on a window 560 px tall or less (the
	// page's @media (max-height:560px) .card-header rule).
	ShortHead bool
	// NoHead leaves the header out now, whatever the window's height, and
	// halves the gaps: there is little room.
	NoHead bool
	// Dock is a list tool's card (.dock-list): wider padding, and DockGap
	// (scaled; 8 px when 0, none below) between its parts.
	Dock    bool
	DockGap float64
}

// AsDock marks the card a list tool's, with gap between its parts.
func (k *ToolCard) AsDock(gap float64) *ToolCard {
	k.Dock, k.DockGap = true, gap
	return k
}

// NewToolCard makes the card; onAbout opens the tool's About drawer.
func NewToolCard(title string, onAbout func(), body ...Widget) *ToolCard {
	k := &ToolCard{}
	k.title = &Label{Text: title, Size: 13, Weight: WeightSemibold}
	k.title.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(Hex("#101828"), TwinText) }
	k.About = &AboutToggle{OnClick: onAbout}
	k.About.Focusable, k.About.Cursor, k.About.Label = true, CursorHand, "About"
	k.About.Tooltip = "What this screen does, what it works with and where it runs"
	k.About.Hidden = onAbout == nil
	k.head = HBox(8, k.title, k.About, Spacer())
	k.body = VBox(8.4, body...)
	k.body.Grow = 1
	k.page = NewScroll(k.body)
	k.Children = []Widget{k.head, k.page}
	return k
}

// AboutAtRight puts the About toggle at the header's right end, as a card
// with no title shows it (Plan settings).
func (k *ToolCard) AboutAtRight() {
	k.head.Children = []Widget{k.title, Spacer(), k.About}
}

// Body is the card's content column.
func (k *ToolCard) Body() *Box { return k.body }

// Least is the height the card needs for every part to show whole, with a
// few rows of its list and the first lines of its details.
func (k *ToolCard) Least(x *Ctx, w float64) float64 {
	return math.Max(k.head.Bounds.H, 40*x.Fz()) + 2 + k.body.leastH(x, w-2, false)
}

func (k *ToolCard) Measure(x *Ctx, avail Size) Size { return avail }

func (k *ToolCard) Layout(x *Ctx, r Rect) {
	k.Bounds = r
	sp, fz := x.Sp(), x.Fz()
	in := r.Inset(Uniform(1))
	hh := 40 * fz
	k.head.Style.Padding = Insets{Top: 7 * sp, Right: 12 * sp, Bottom: 7 * sp, Left: 12 * sp}
	// 40 is the head's least height: a 28 px control in it makes it taller
	// where the window scales the rest down.
	hh = math.Max(hh, math.Ceil(MeasureOf(x, k.head, Size{W: in.W, H: math.Inf(1)}).H))
	k.head.Hidden = false
	if h := x.WindowSize().H; k.NoHead || k.ShortHead && h > 0 && h <= 560 {
		k.head.Hidden, hh = true, 0
	}
	k.head.Layout(x, Rect{in.X, in.Y, in.W, hh})
	ScaleText(k.body)
	k.body.Gap = 12 * sp
	k.body.Style.Padding = Insets{Top: 10 * sp, Right: 12 * sp, Bottom: 10 * sp, Left: 12 * sp}
	if k.NoHead {
		k.body.Gap = 6 * sp
	}
	for _, w := range k.body.Children {
		if b, ok := w.(*DockBand); ok {
			b.Hidden = !anyShown(b.Children)
		}
	}
	if k.Dock {
		top, side := dockPad(x)
		k.body.Gap = 8
		if k.DockGap > 0 {
			k.body.Gap = k.DockGap * sp
		} else if k.DockGap < 0 {
			k.body.Gap = 0
		}
		k.body.Style.Padding = Insets{Top: top, Right: side, Bottom: top, Left: side}
	}
	fh := 0.0
	if k.foot != nil && !k.foot.Hidden {
		k.foot.Gap = 8 * sp
		fh = math.Min(in.H-hh, MeasureOf(x, k.foot, Size{W: in.W, H: math.Inf(1)}).H)
		k.foot.Layout(x, Rect{in.X, in.Bottom() - fh, in.W, fh})
	}
	room := Rect{in.X, in.Y + hh, in.W, in.H - hh - fh}
	// The least height is worked out only for a list tool in a short window.
	k.page.MinH = 1
	if k.Dock && room.H < 600 && overflows(k.body.leastH(x, room.W, true)-k.body.Style.Padding.Bottom, room.H) {
		k.page.MinH = k.body.leastH(x, room.W-scrollBarW, false)
	}
	k.page.Layout(x, room)
}

// SetFoot puts row under the body as the page's action bar
// (.setup-action-bar): a tinted band across the card with 32 px buttons.
func (k *ToolCard) SetFoot(row *Box) {
	k.foot = row
	row.Align = AlignCenter
	row.StyleFn = func(x *Ctx) Style {
		sp := x.Sp()
		return Style{Background: x.Theme.Themed(Hex("#fbfcfe"), TwinFill), BorderW: 1, Border: x.Theme.Themed(Hex("#e3e8ef"), TwinFill),
			BorderSides: Sides(true, false, false, false), Padding: Insets{Top: 1 + 12*sp, Right: 18 * sp, Bottom: 12 * sp, Left: 18 * sp}}
	}
	for _, c := range row.Children {
		if b, ok := c.(*Button); ok {
			b.Height = 32
		}
	}
	ScaleText(row)
	k.Children = []Widget{k.head, k.page, row}
}

func (k *ToolCard) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	fill := t.Themed(Hex("#ffffff"), TwinFill)
	c.FillRoundRect(k.Bounds, 8, fill)
	c.PushClip(k.Bounds)
	PaintChildren(x, c, &k.Node)
	if h := k.head; !h.Hidden {
		c.FillRect(Rect{h.Bounds.X, h.Bounds.Bottom() - 1, h.Bounds.W, 1}, t.LineToken)
	}
	c.PopClip()
	c.StrokeRoundRect(k.Bounds, 8, 1, t.LineToken)
}

func (k *ToolCard) Event(*Ctx, *Event) bool { return false }

// AboutToggle is the tool header's About pill (.info-toggle): a blue "i"
// disc, the word About and a small chevron that turns up while open.
type AboutToggle struct {
	Node
	Open    bool
	OnClick func()
	press   bool
}

func aboutFont() Font { return Font{Family: "Segoe UI", Size: 11.5, Weight: WeightSemibold} }

func (a *AboutToggle) Measure(x *Ctx, _ Size) Size {
	return Size{math.Ceil(1 + 8 + 13 + 4 + x.Measure(aboutFont(), "About").W + 4 + 2 + 8.5 + 8 + 1), 22}
}

func (a *AboutToggle) Layout(_ *Ctx, r Rect) { a.Bounds = r }

func (a *AboutToggle) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := a.Bounds
	bg := Hex("#ffffff")
	if x.Hovered(a) {
		bg = Hex("#eef4fd")
	}
	ink := t.Themed(Hex("#1f4f9d"), TwinText)
	c.FillRoundRect(r, r.H/2, t.Themed(bg, TwinFill))
	c.StrokeRoundRect(r, r.H/2, 1, t.Themed(Hex("#d5deea"), TwinFill))
	disc := Rect{r.X + 9, r.Y + (r.H-13)/2, 13, 13}
	c.FillRoundRect(disc, 6.5, Hex("#1f4f9d")) // a vivid fill with white text keeps both in dark
	i := Font{Family: "Georgia", Size: 9.5, Weight: WeightHeavy, Italic: true}
	c.Text(i, Hex("#ffffff"), disc.X+(13-c.MeasureText(i, "i").W)/2, disc.Y+(13-c.MeasureText(i, "i").H)/2, "i")
	f := aboutFont()
	tx := disc.Right() + 4
	TextCentered(c, f, ink, tx, r, "About")
	cx := tx + c.MeasureText(f, "About").W + 4 + 2 + 4.25
	cy := r.Y + r.H/2
	if a.Open {
		c.StrokePath([][]Point{{{cx - 3, cy + 1.5}, {cx, cy - 1.5}, {cx + 3, cy + 1.5}}}, 1.5, ink)
	} else {
		c.StrokePath([][]Point{{{cx - 3, cy - 1.5}, {cx, cy + 1.5}, {cx + 3, cy - 1.5}}}, 1.5, ink)
	}
	if x.FocusVisible(a) {
		focusRing(c, x, r, r.H/2)
	}
}

func (a *AboutToggle) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseDown:
		a.press = true
		return true
	case MouseUp:
		if a.press && a.Bounds.Contains(e.Pos) && a.OnClick != nil {
			a.press = false
			a.OnClick()
			return true
		}
		a.press = false
	case KeyDown:
		if (e.Key == KeyEnter || e.Key == KeySpace) && a.OnClick != nil {
			a.OnClick()
			return true
		}
	}
	return false
}

// AddHead puts widgets in the header after the About toggle (the target
// platform select of Virtualization Platforms, .vm-target).
func (k *ToolCard) AddHead(ws ...Widget) {
	n := len(k.head.Children)
	kids := append([]Widget{}, k.head.Children[:n-1]...)
	kids = append(kids, ws...)
	k.head.Children = append(kids, k.head.Children[n-1])
	k.head.Align = AlignCenter
}

// dockPad is the .dock-list body's padding: 19 px scaled, less in short and
// narrow windows (the page's media rules).
func dockPad(x *Ctx) (top, side float64) {
	top = 19 * x.Sp()
	side = top
	w := x.WindowSize()
	if w.W > 0 && w.W <= 800 {
		top, side = 13, 13
	}
	if w.H > 0 && w.H <= 720 {
		top, side = 12, 14
	}
	if w.H > 0 && w.H <= 560 {
		top = 9
	}
	return top, side
}

// DockBand is a band across a .dock-list card: .dock-top (the summary and
// the tools, a line under it) or .dock-bar (the details pane and the
// selection's actions, a line over it).
type DockBand struct {
	Box
	bar bool
	// tall and paneH are its and its details pane's height when it was last
	// measured, for ShrinkFloor.
	tall, paneH float64
}

// NewDockTop makes the band over the list.
func NewDockTop(kids ...Widget) *DockBand {
	b := &DockBand{Box: *VBox(8, kids...)}
	b.Style.Padding = Insets{Top: 8, Bottom: 9}
	return b
}

// NewDockBar makes the band under it.
func NewDockBar(kids ...Widget) *DockBand {
	b := &DockBand{Box: *VBox(8, kids...), bar: true}
	b.Style.Padding = Insets{Top: 9}
	return b
}

// HeldPane is the details pane in a .dock-bar.
func (b *DockBand) HeldPane() *DetailsPane {
	if !b.bar {
		return nil
	}
	return b.paneOf()
}

// Measure lets a band with a details pane give way on a short window, so the
// list over it never shows its header alone (rule 19).
func (b *DockBand) Measure(x *Ctx, avail Size) Size {
	s := b.Box.Measure(x, avail)
	b.Shrink = false
	if p := b.HeldPane(); p != nil && Visible(p) && !p.Hides() {
		b.tall, b.paneH = s.H, MeasureOf(x, p, avail).H
		b.Shrink = b.paneH > p.ShrinkFloor(false)+12
	}
	return s
}

// ShrinkFloor is what the band keeps on a short window: all but the pane's
// lower part.
func (b *DockBand) ShrinkFloor(bool) float64 {
	p := b.HeldPane()
	if p == nil || !b.Shrink {
		return math.Inf(1)
	}
	// The main button and the first values stay whole at any size.
	return b.tall - math.Max(0, b.paneH-p.ShrinkFloor(false)-12)
}

func (b *DockBand) Layout(x *Ctx, r Rect) {
	b.beside = b.bar
	b.Box.Layout(x, r)
	b.beside = false
}

func (b *DockBand) Paint(x *Ctx, c Canvas) {
	if b.beside {
		b.Box.Paint(x, c)
		return
	}
	t := x.Theme
	_, side := dockPad(x)
	line := Rect{b.Bounds.X - side, b.Bounds.Bottom() - 1, b.Bounds.W + 2*side, 1}
	col := Hex("#e6ebf2")
	if b.bar {
		line.Y, col = b.Bounds.Y, Hex("#d5deea")
	}
	c.FillRect(line, t.Themed(col, TwinFill))
	b.Box.Paint(x, c)
}

func anyShown(kids []Widget) bool {
	for _, w := range kids {
		if !w.Base().Hidden {
			return true
		}
	}
	return false
}
