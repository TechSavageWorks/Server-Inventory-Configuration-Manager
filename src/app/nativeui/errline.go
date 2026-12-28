package nativeui

import (
	"math"
	"strings"
	"sync"
)

// errOpen holds the long lines opened now, by their whole text: a screen
// drawn again keeps them open (the page's errOpen).
var errOpen sync.Map

// ErrLine is the page's errLine: a text over 120 characters shows its first
// sentence and an underlined Details after it. Pressing it shows the whole
// text in place, ending in Less, which folds it again.
type ErrLine struct {
	Node
	// Drawer is a line in a drawer, where the page ends Details in a small
	// arrow.
	Drawer bool
	text   *Label
	link   *LinkButton
	lines  []string
	ctx    *Ctx
}

// NewErrLine makes the line of l, which holds the whole text; a short one is
// the label itself.
func NewErrLine(l *Label) Widget {
	l.Wrap = true
	if !longText(l.Text) {
		return l
	}
	return NewErrText(l)
}

func longText(s string) bool { return len([]rune(s)) > 120 }

// NewErrText is NewErrLine for a label whose text changes while it shows.
func NewErrText(l *Label) *ErrLine {
	l.Wrap = true
	e := &ErrLine{text: l}
	e.link = NewLinkButton("", nil)
	e.link.Plain = true
	e.link.OnClick = e.toggle
	e.Children = []Widget{e.link}
	return e
}

// Open says whether the whole text shows.
func (e *ErrLine) Open() bool {
	_, on := errOpen.Load(e.text.Text)
	return on
}

func (e *ErrLine) toggle() {
	if e.Open() {
		errOpen.Delete(e.text.Text)
	} else {
		errOpen.Store(e.text.Text, true)
	}
	if e.ctx != nil && e.ctx.UI != nil {
		e.ctx.UI.Layout()
	}
}

// Shown is the text drawn now, without its link.
func (e *ErrLine) Shown() string {
	if e.Open() || !longText(e.text.Text) {
		return e.text.Text
	}
	return ErrHead(e.text.Text)
}

// flow breaks the text for width w and says where the link goes.
func (e *ErrLine) flow(x *Ctx, w float64) (at Point, h float64) {
	f := e.text.font(x)
	e.link.Text, e.link.Size = "Details", f.Size
	if e.Drawer {
		e.link.Text += "▾" // summary::after in a drawer
	}
	if e.Open() {
		e.link.Text = "Less"
	}
	e.link.Label, e.link.Hidden = e.link.Text, !longText(e.text.Text)
	if math.IsInf(w, 1) || w <= 0 {
		w = 100000
	}
	e.lines = wrapText(x, f, LocalText(e.Shown()), w)
	lh, n := e.text.lh(f), len(e.lines)
	if n > 0 {
		at = Point{x.Measure(f, e.lines[n-1]+" ").W, lh * float64(n-1)}
	}
	if e.link.Hidden {
		return Point{}, lh * float64(n)
	}
	if at.X > 0 && at.X+MeasureOf(x, e.link, Size{w, lh}).W > w {
		at = Point{0, lh * float64(n)}
		n++
	}
	return at, lh * float64(n)
}

func (e *ErrLine) Measure(x *Ctx, avail Size) Size {
	at, h := e.flow(x, avail.W)
	f, widest := e.text.font(x), 0.0
	if !e.link.Hidden {
		widest = at.X + MeasureOf(x, e.link, avail).W
	}
	for _, s := range e.lines {
		widest = math.Max(widest, x.Measure(f, s).W)
	}
	return Size{widest, h}
}

func (e *ErrLine) Layout(x *Ctx, r Rect) {
	e.Bounds, e.ctx = r, x
	at, _ := e.flow(x, r.W)
	e.link.Layout(x, Rect{r.X + at.X, r.Y + at.Y, MeasureOf(x, e.link, Size{r.W, r.H}).W, e.text.lh(e.text.font(x))})
}

func (e *ErrLine) Paint(x *Ctx, c Canvas) {
	f := e.text.font(x)
	col := e.text.Tone.Color(x.Theme)
	if e.text.ColorFn != nil {
		col = e.text.ColorFn(x)
	}
	lh := e.text.lh(f)
	for i, s := range e.lines {
		c.Text(f, col, e.Bounds.X, e.Bounds.Y+float64(i)*lh+(lh-c.MeasureText(f, "Ag").H)/2, s)
	}
	PaintChildren(x, c, &e.Node)
}

func (e *ErrLine) Event(*Ctx, *Event) bool { return false }

// ErrHead is the page's errHead: the first sentence of 20 to 110
// characters, or the first 100 cut at a word, with an ellipsis. A colon does
// not end it: "Name: Details" would hide the reason (rule 528).
func ErrHead(t string) string {
	r := []rune(t)
	for i := 20; i < len(r) && i <= 110; i++ {
		if (r[i] == '.' || r[i] == ';') && (i+1 == len(r) || r[i+1] == ' ' || r[i+1] == '\n' || r[i+1] == '\t') {
			return string(r[:i+1])
		}
	}
	if len(r) > 100 {
		r = r[:100]
	}
	s := string(r)
	if i := strings.LastIndexAny(s, " \t\n"); i > 0 {
		s = s[:i]
	}
	return s + "…"
}
