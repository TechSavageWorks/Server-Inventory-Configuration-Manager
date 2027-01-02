package nativeui

import (
	"math"
	"reflect"
)

// keepFocus finds the focused control again after its screen made it anew:
// many parts, the window's bars included, build their controls on every
// layout or poll. It must be the same kind of control under the same name;
// with several, the nearest one.
func (u *UI) keepFocus() {
	old := u.focus
	if old == nil || contains(u.Root, old) {
		return
	}
	for _, o := range u.overlays {
		if contains(o.Widget, old) {
			return
		}
	}
	name := focusName(old)
	if name == "" {
		return
	}
	roots := []Widget{u.Root}
	for _, o := range u.overlays {
		roots = append(roots, o.Widget)
	}
	var best Widget
	near, at := math.Inf(1), old.Base().Bounds
	for _, r := range roots {
		for _, w := range focusables(r) {
			if reflect.TypeOf(w) != reflect.TypeOf(old) || focusName(w) != name {
				continue
			}
			if n, ok := w.(PartNamer); ok && !hasPart(n, u.partName) {
				continue // another screen's tasks, not these made anew
			}
			b := w.Base().Bounds
			if d := math.Abs(b.X-at.X) + math.Abs(b.Y-at.Y); d < near {
				best, near = w, d
			}
		}
	}
	if best != nil {
		// Every paint lays the window out, so a repaint asked for here
		// would never end while a bar makes its buttons anew each time.
		u.adopting = true
		part := u.partName
		u.handFocus(old, best)
		u.partName = part
		u.adopting = false
	}
}

// handFocus gives the focus to what its screen made in place of from. A text
// field also takes over the cursor and the selection, and with the same text
// what Ctrl+Z knows.
func (u *UI) handFocus(from, to Widget) {
	a, _ := from.(*TextField)
	b, _ := to.(*TextField)
	if a == nil || b == nil || a == b {
		u.SetFocus(to)
		return
	}
	caret, anchor, scroll := a.caret, a.anchor, a.scroll
	u.SetFocus(to)
	n := len([]rune(b.Value))
	if caret > n {
		caret = n
	}
	if anchor > n {
		anchor = n
	}
	b.caret, b.anchor, b.scroll = caret, anchor, scroll
	if a.Value == b.Value && !b.Password {
		b.undo, b.redo = a.undo, a.redo
	}
}

// KeepField runs build, which makes the controls under root() anew, and gives
// the field being typed in its place back: the field at the same place among
// as many, else the only one with the same hint and text. It returns the
// field from before and the one in its place, both nil when neither applies.
func (u *UI) KeepField(root func() Widget, build func()) (from, to *TextField) {
	fields := func() (list []*TextField) {
		for _, w := range focusables(root()) {
			if f, ok := w.(*TextField); ok {
				list = append(list, f)
			}
		}
		return
	}
	old, _ := u.focus.(*TextField)
	at, before := -1, 0
	if old != nil {
		list := fields()
		before = len(list)
		for i, f := range list {
			if f == old {
				at = i
			}
		}
	}
	build()
	if at < 0 {
		return nil, nil
	}
	list := fields()
	var same []*TextField
	for _, f := range list {
		if f == old {
			return nil, nil // not made anew
		}
		if f.Placeholder == old.Placeholder && f.Value == old.Value {
			same = append(same, f)
		}
	}
	switch {
	case len(list) == before && list[at].Placeholder == old.Placeholder:
		to = list[at]
	case len(same) == 1:
		to = same[0]
	default:
		return nil, nil
	}
	u.handFocus(old, to)
	return old, to
}

// focusShows reports whether the focused control, or the one its screen made
// anew in its place, is on screen.
func (u *UI) focusShows() bool {
	u.keepFocus()
	return u.focus != nil && contains(u.rootOf(u.focus), u.focus)
}

// placeOf is where w is in list, or the control its screen made anew in its
// place; -1 without either.
func placeOf(list []Widget, w Widget) int {
	if w == nil {
		return -1
	}
	for i, have := range list {
		if have == w {
			return i
		}
	}
	if name := focusName(w); name != "" {
		for i, have := range list {
			if reflect.TypeOf(have) == reflect.TypeOf(w) && focusName(have) == name {
				return i
			}
		}
	}
	return -1
}

// FocusedPart is which part of w has the focus, -1 without it.
func (x *Ctx) FocusedPart(w Widget) int {
	parts := keyParts(w)
	if x.UI == nil || x.UI.focus != w || len(parts) == 0 {
		return -1
	}
	return x.UI.partAt(parts)
}

func focusName(w Widget) string {
	b := w.Base()
	if b.ID != "" {
		return "#" + b.ID
	}
	switch v := w.(type) {
	case *Button:
		return v.Text + "|" + b.Label
	case *LinkButton:
		return v.Text + "|" + b.Label
	case *Checkbox:
		return v.Text + "|" + b.Label
	}
	if asParter(w) != nil && b.Label == "" {
		return "parts"
	}
	return b.Label
}

// KeyParter is a control made of several places to press, such as a column
// of tasks or a row of tiles. Tab walks its parts one by one, as the page's
// buttons, and Enter or Space presses the one with the ring. KeyParts are
// those that can be pressed now, in window coordinates.
type KeyParter interface{ KeyParts() []Rect }

// partShower is a KeyParter that scrolls its own parts.
type partShower interface{ ShowPart(x *Ctx, part Rect) }

// tabStop reports whether Tab stops at w.
func tabStop(w Widget) bool {
	if asParter(w) != nil {
		return len(keyParts(w)) > 0
	}
	return w.Base().Focusable && !w.Base().Disabled
}

// asParter is w as a control of several places; nil for one with a single
// Tab stop, cards that are radio buttons among them.
func asParter(w Widget) KeyParter {
	if g, ok := w.(*ChoiceGrid); ok && g.radios() {
		return nil
	}
	p, _ := w.(KeyParter)
	return p
}

func keyParts(w Widget) []Rect {
	if p := asParter(w); p != nil && !w.Base().Disabled {
		return p.KeyParts()
	}
	return nil
}

// pressPart clicks the focused part.
func (u *UI) pressPart(e *Event) bool {
	if u.focus == nil || e.Kind != KeyDown || e.Mods != 0 || e.Key != KeyEnter && e.Key != KeySpace {
		return false
	}
	parts := keyParts(u.focus)
	if len(parts) == 0 {
		return false
	}
	if !u.keepPart() {
		return true // the place it was on is gone: nothing else is started
	}
	r := parts[u.partAt(parts)]
	at, w := Point{r.X + r.W/2, r.Y + r.H/2}, u.focus
	w.Event(&u.Ctx, &Event{Kind: MouseDown, Pos: at, Button: ButtonLeft, Clicks: 1, Time: e.Time})
	w.Event(&u.Ctx, &Event{Kind: MouseUp, Pos: at, Button: ButtonLeft, Clicks: 1, Time: e.Time})
	if u.capture == w {
		u.capture = nil
	}
	return true
}

// PartNamer is a KeyParter whose parts can change while one has the focus,
// such as the tasks of a server that a read brings up to date. The focus
// stays on the part of that name; once it is gone Enter starts nothing, never
// the part that took its place (rule 641).
type PartNamer interface{ PartName(part int) string }

// setPart moves the focus to a part of the focused control.
func (u *UI) setPart(part int) {
	u.part, u.partName = part, ""
	if n, ok := u.focus.(PartNamer); ok {
		if parts := keyParts(u.focus); len(parts) > 0 {
			u.partName = n.PartName(u.partAt(parts))
		}
	}
}

// hasPart reports whether n has a part of that name now ("" is any).
func hasPart(n PartNamer, name string) bool {
	if name == "" {
		return true
	}
	for i := range keyParts(n.(Widget)) {
		if n.PartName(i) == name {
			return true
		}
	}
	return false
}

// keepPart finds the focused part again after its control changed; false
// when it is gone.
func (u *UI) keepPart() bool {
	n, ok := u.focus.(PartNamer)
	if !ok || u.partName == "" {
		return true
	}
	parts := keyParts(u.focus)
	if len(parts) == 0 {
		return false
	}
	if n.PartName(u.partAt(parts)) == u.partName {
		return true
	}
	for i := range parts {
		if n.PartName(i) == u.partName {
			u.part = i
			return true
		}
	}
	return false
}

func (u *UI) partAt(parts []Rect) int {
	return int(math.Max(0, math.Min(float64(u.part), float64(len(parts)-1))))
}

// pressedPart is the control of several places whose place is pressed at p,
// and which one: a press leaves the focus on it, as on a button, so the focus
// comes back to it after the window it opened.
func (u *UI) pressedPart(target Widget, p Point) (Widget, int) {
	root := u.rootOf(target)
	for w := target; w != nil; w = Parent(root, w) {
		for i, r := range keyParts(w) {
			if r.Contains(p) {
				return w, i
			}
		}
		if w.Base().Focusable && !w.Base().Disabled {
			break
		}
	}
	return nil, 0
}

// nearestPart is the part at or nearest to where at was.
func nearestPart(parts []Rect, at Rect) int {
	best, near := 0, math.Inf(1)
	for i, r := range parts {
		if d := math.Abs(r.X-at.X) + math.Abs(r.Y-at.Y); d < near {
			best, near = i, d
		}
	}
	return best
}

// movePart goes on to the next part of the focused control; false at its
// end.
func (u *UI) movePart(forward bool) bool {
	parts := keyParts(u.focus)
	if len(parts) == 0 {
		return false
	}
	here := u.keepPart()
	to := u.partAt(parts) - 1
	if forward {
		if to += 2; !here {
			to-- // the next one stands in its place now
		}
	}
	if to < 0 || to >= len(parts) {
		return false
	}
	u.setPart(to)
	return true
}

// showFocus scrolls the focused control into view.
func (u *UI) showFocus() {
	if u.focus == nil {
		return
	}
	x := &u.Ctx
	where := func() Rect {
		if parts := keyParts(u.focus); len(parts) > 0 {
			return parts[u.partAt(parts)]
		}
		return u.focus.Base().Bounds
	}
	if s, ok := u.focus.(partShower); ok {
		s.ShowPart(x, where())
	}
	root := u.rootOf(u.focus)
	for w := Parent(root, u.focus); w != nil; w = Parent(root, w) {
		if s, ok := w.(partShower); ok {
			s.ShowPart(x, where())
			continue
		}
		v, ok := w.(scroller)
		if !ok {
			continue
		}
		s := v.scrollBox()
		if s.max() <= 0 {
			continue
		}
		r := where()
		top := r.Y - s.Bounds.Y + s.Offset
		if r.H > s.Bounds.H-16 {
			// Taller than the view: it stays where it is while it fills
			// the view, else its top comes into view.
			if r.Intersect(s.Bounds).H < s.Bounds.H*0.8 {
				s.ScrollTo(x, math.Max(0, top-8), math.Max(0, top-8)+s.Bounds.H)
			}
			continue
		}
		s.ScrollTo(x, math.Max(0, top-8), math.Min(top+r.H+8, s.content.H))
	}
}

// focusMark is a focus ring to draw.
type focusMark struct {
	r     Rect
	rad   float64
	color Color
}

// putRing leaves a focused control's ring for after its layer is drawn, so
// its neighbors and the boxes around it never cut it off.
func putRing(c Canvas, x *Ctx, m focusMark) {
	if x.UI == nil || !x.UI.painting {
		c.StrokeRoundRect(m.r, m.rad, 2, m.color)
		return
	}
	x.UI.ring = &m
}

// paintLayer draws a layer, then its focus ring; only what scrolls cuts
// the ring off.
func (u *UI) paintLayer(x *Ctx, c Canvas, layer Widget) {
	u.painting, u.ring, u.ringAsked = true, nil, false
	hearLayer(c, layer)
	layer.Paint(x, c)
	hearLayer(c, nil)
	m, asked := u.ring, u.ringAsked
	u.painting, u.ring = false, nil
	if u.focus != nil && x.FocusVisible(u.focus) && contains(layer, u.focus) {
		if parts := keyParts(u.focus); len(parts) > 0 && u.keepPart() {
			m = &focusMark{parts[u.partAt(parts)].Inset(Uniform(-2)), 7, x.Theme.Accent}
		} else if len(parts) == 0 && m == nil && !asked {
			// One that draws no focus of its own gets the usual ring, as
			// every control of the page has (:focus-visible).
			m = &focusMark{u.focus.Base().Bounds.Inset(Uniform(-3)), 9, x.Theme.Accent}
		}
	}
	if m == nil {
		return
	}
	clip := Rect{0, 0, u.size.W, u.size.H}
	if len(keyParts(u.focus)) > 0 {
		// One that scrolls its own parts (the Tasks column) cuts off the
		// ring of a part that is scrolled out of it.
		clip = clip.Intersect(ringClip(u.focus.Base().Bounds, m.r.Inset(Uniform(2)), 5))
	}
	for w := Parent(layer, u.focus); w != nil; w = Parent(layer, w) {
		switch v := w.(type) {
		case scroller, *HScroll:
			clip = clip.Intersect(ringClip(w.Base().Bounds, m.r.Inset(Uniform(3)), 5))
		case viewer:
			clip = clip.Intersect(v.ViewRect().Inset(Uniform(-2)))
		}
	}
	c.PushClip(clip)
	c.StrokeRoundRect(m.r, m.rad, 2, m.color)
	c.PopClip()
}

// ringClip is what shows of a ring in a scrolling box: room for the ring
// beside a control that is whole there, and nothing past the edge a control
// is scrolled out of, where another one stands (tools lab, point 353).
func ringClip(box, at Rect, room float64) Rect {
	out := box
	if at.Y >= box.Y-1 && at.Y < box.Bottom() {
		out.Y, out.H = out.Y-room, out.H+room
	}
	if at.Bottom() <= box.Bottom()+1 && at.Bottom() > box.Y {
		out.H += room
	}
	if at.X >= box.X-1 && at.X < box.Right() {
		out.X, out.W = out.X-room, out.W+room
	}
	if at.Right() <= box.Right()+1 && at.Right() > box.X {
		out.W += room
	}
	return out
}

// notice reports a pop-up notice, which nobody opened from a control.
func (o *Overlay) notice() bool { return o.PassShortcuts && !o.Flyout && !o.Modal && o.Dismiss == nil }
