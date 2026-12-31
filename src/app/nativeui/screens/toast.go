package screens

import (
	"encoding/json"
	"errors"
	"math"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Toaster is the page's short pop-up notice (#appNotice.app-toast): a
// 206 px card at the bottom left of the window, 25 px in and 42 px up, with
// a 3 px left edge in the primary color, wrapping 10.5 px text and a plain
// Dismiss. A plain notice hides after 9 s unless the pointer or focus is on
// it; an error notice (red) stays until dismissed. A newer notice replaces
// the one showing, as the page's single #appNotice does.
type Toaster struct {
	// Ctx is the window's context; nil until the window exists.
	Ctx func() *ui.Ctx
	// API and Post let the notice offer the fix of an explained error.
	API   API
	Post  func(func())
	x     *ui.Ctx
	card  *toastCard
	close func()
	timer func()
}

// NewToaster makes the window's notice host.
func NewToaster(ctx func() *ui.Ctx) *Toaster { return &Toaster{Ctx: ctx} }

// toastHide is the page's auto-hide delay for plain notices.
const toastHide = 9 * time.Second

// Notice shows text; bad shows the error look and keeps it until dismissed.
// An empty text hides the notice.
func (t *Toaster) Notice(text string, bad bool) { t.show(text, bad, nil) }

// NoticeErr says why a request was refused. An answer with its own words
// (say) stands with what to do and Details, however short it is.
func (t *Toaster) NoticeErr(err error) {
	if err != nil {
		t.show(err.Error(), true, err)
	}
}

func (t *Toaster) show(text string, bad bool, err error) {
	if t == nil || t.Ctx == nil {
		return
	}
	if t.x = t.Ctx(); t.x == nil || t.x.UI == nil {
		return
	}
	t.Hide()
	if text == "" {
		return
	}
	c := newToastCard(text, bad, t.Hide)
	if bad && t.API != nil && t.Post != nil {
		c.explain(t.x, t.API, t.Post, t.Hide, err)
	}
	t.card = c
	ov := &ui.Overlay{Widget: c, PassShortcuts: true, Motion: ui.MotionWindow}
	ov.Place = func(x *ui.Ctx, win ui.Rect) ui.Rect {
		s := c.Measure(x, ui.Size{W: win.W, H: win.H})
		left, up := 25.0, 42.0
		if x.ViewW() <= 1100 {
			left, up = 16, 38
		}
		return ui.Rect{X: win.X + left, Y: win.Bottom() - s.H - up, W: s.W, H: s.H}
	}
	t.close = t.x.UI.Open(ov)
	if !bad {
		t.arm()
	}
}

// arm starts the auto-hide timer; a hovered or focused notice waits again.
func (t *Toaster) arm() {
	c := t.card
	t.timer = t.x.Host.After(toastHide, func() {
		t.timer = nil
		if t.card != c {
			return
		}
		if c.held(t.x) {
			t.arm()
			return
		}
		t.Hide()
	})
}

// Hide closes the notice now.
func (t *Toaster) Hide() {
	if t == nil {
		return
	}
	if t.timer != nil {
		t.timer()
		t.timer = nil
	}
	if t.close != nil {
		t.close()
		t.close = nil
	}
	t.card = nil
}

// Showing is the notice on screen now, if any ("" when none).
func (t *Toaster) Showing() string {
	if t == nil || t.card == nil {
		return ""
	}
	return t.card.text.Text
}

const toastW = 206.0 // max-width on a wide window

// toastCard is the notice itself: padding 10/8/10/14 inside a 1 px border
// with the 3 px left edge, text then Dismiss at the bottom right.
type toastCard struct {
	ui.Node
	bad     bool
	text    *ui.Label
	dismiss *toastDismiss
	fix     float64 // the width of the fix button
}

func newToastCard(text string, bad bool, dismiss func()) *toastCard {
	c := &toastCard{bad: bad}
	c.text = ui.Text(text, 10.5, ui.WeightNormal, ui.ToneText)
	c.text.Wrap, c.text.LineHeight = true, 1.45
	c.text.ColorFn = func(x *ui.Ctx) ui.Color {
		if c.bad {
			return x.Theme.Themed(ui.Hex("#8c2626"), ui.TwinText)
		}
		return x.Theme.Themed(ui.Hex("#101828"), ui.TwinText)
	}
	b := &toastDismiss{OnClick: dismiss}
	b.Focusable, b.Cursor, b.Label = true, ui.CursorHand, "Dismiss"
	c.dismiss = b
	body := ui.VBox(3, c.text, ui.HBox(0, ui.Spacer(), b))
	body.Style.Padding = ui.Insets{Top: 10, Right: 8, Bottom: 10, Left: 3 + 14}
	c.Children = []ui.Widget{body}
	return c
}

// explain is notice's msgLine: a long error, or one that needs administrator
// rights, is said in plain words with its fix, and stands under Details.
func (c *toastCard) explain(x *ui.Ctx, api API, onUI func(func()), hide func(), err error) {
	raw := c.text.Text
	if !saidOwn(err) {
		err = errors.New(raw)
		if e := ErrorExplain(raw); len([]rune(raw)) <= 140 && (e == nil || e.Fix != "elevate") {
			return
		}
	}
	line := newRefusalLine(x, api, onUI, hide)
	line.Show(err)
	c.body().(*ui.Box).Children[0] = line
	for _, k := range line.Children {
		if m, ok := k.(*ui.MsgLine); ok {
			c.fix = m.FixWidth(x)
		}
	}
}

// saidOwn is an answer that came with its own words (data.say).
func saidOwn(err error) bool {
	var body interface{ ErrBody() []byte }
	var data struct{ Say string }
	return errors.As(err, &body) && json.Unmarshal(body.ErrBody(), &data) == nil && data.Say != ""
}

func (c *toastCard) body() ui.Widget { return c.Children[0] }

// toastPad is what stands beside the notice's text.
const toastPad = 3 + 14 + 8

// width is the notice's: 206 px on a wide window, where it stays inside the
// left rail, else as wide as its text up to 460 px. A fix button is never cut.
func (c *toastCard) width(x *ui.Ctx) float64 {
	w := toastW
	if vw := x.ViewW(); vw <= 1100 {
		w = 460
		if c.fix == 0 {
			w = math.Min(w, math.Max(toastW, math.Ceil(x.Measure(x.Theme.SansFont(10.5, ui.WeightNormal), c.text.Text).W)+toastPad+2))
		}
		w = math.Min(w, vw-32)
	}
	return math.Max(w, c.fix+toastPad)
}

func (c *toastCard) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := c.width(x)
	s := c.body().Measure(x, ui.Size{W: w, H: avail.H})
	return ui.Size{W: w, H: s.H}
}

func (c *toastCard) Layout(x *ui.Ctx, r ui.Rect) {
	c.Bounds = r
	c.body().Layout(x, r)
}

func (c *toastCard) colors(t ui.Theme) (fill, edge, left ui.Color) {
	if c.bad {
		return t.Themed(ui.Hex("#fff4f3"), ui.TwinFill), t.Themed(ui.Hex("#f0c6c2"), ui.TwinFill), ui.Hex("#c2413a")
	}
	return t.Surface, t.Themed(ui.Hex("#d6dce5"), ui.TwinFill), ui.Hex("#2563eb")
}

func (c *toastCard) Paint(x *ui.Ctx, cv ui.Canvas) {
	r := c.Bounds
	fill, edge, left := c.colors(x.Theme)
	// box-shadow 0 10px 28px rgba(16,24,40,.16), 0 2px 6px rgba(16,24,40,.08)
	for i, a := range []string{"#1018280a", "#1018280a", "#10182810"} {
		d := float64(3 - i)
		cv.FillRoundRect(ui.Rect{X: r.X - d, Y: r.Y + 2 + d, W: r.W + 2*d, H: r.H + d}, 10+d, ui.Hex(a))
	}
	cv.FillRoundRect(r, 10, edge)
	// The 3 px left edge, then the fill inside the 1 px border.
	cv.PushClip(ui.Rect{X: r.X, Y: r.Y, W: 10, H: r.H})
	cv.FillRoundRect(r, 10, left)
	cv.PopClip()
	cv.FillRoundRect(ui.Rect{X: r.X + 3, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}, 9, fill)
	ui.PaintChildren(x, cv, &c.Node)
}

// held is the pointer or keyboard focus on the notice (the page's
// :hover/:focus-within keeps it up).
func (c *toastCard) held(x *ui.Ctx) bool {
	return x.Hovered(c) || x.Hovered(c.text) || x.Hovered(c.dismiss) || x.Focused(c.dismiss)
}

// Clicks on the card's text go nowhere else; Dismiss handles its own.
func (c *toastCard) Event(*ui.Ctx, *ui.Event) bool { return false }

// toastDismiss is #dismissNotice: plain 10.5 px text with 2.8/5.6 px
// padding and no box, underlined while the pointer is on it.
type toastDismiss struct {
	ui.Node
	OnClick func()
}

func (b *toastDismiss) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(10.5, ui.WeightNormal) }

func (b *toastDismiss) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	return ui.Size{W: math.Ceil(x.Measure(b.font(x), "Dismiss").W + 11.2), H: 21}
}

func (b *toastDismiss) Layout(_ *ui.Ctx, r ui.Rect) { b.Bounds = r }

func (b *toastDismiss) Paint(x *ui.Ctx, c ui.Canvas) {
	col := x.Theme.Themed(ui.Hex("#101828"), ui.TwinText)
	f := b.font(x)
	ui.TextCentered(c, f, col, b.Bounds.X+5.6, b.Bounds, "Dismiss")
	if x.Hovered(b) || x.FocusVisible(b) {
		w := x.Measure(f, "Dismiss").W
		c.FillRect(ui.Rect{X: b.Bounds.X + 5.6, Y: b.Bounds.Y + b.Bounds.H/2 + 6, W: w, H: 1}, col)
	}
}

func (b *toastDismiss) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case ui.MouseUp:
		if e.Button == ui.ButtonLeft && b.Bounds.Contains(e.Pos) && b.OnClick != nil {
			b.OnClick()
		}
		return true
	case ui.KeyDown:
		if (e.Key == ui.KeySpace || e.Key == ui.KeyEnter) && b.OnClick != nil {
			b.OnClick()
			return true
		}
	}
	return false
}
