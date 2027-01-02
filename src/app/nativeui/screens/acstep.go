package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// acMark is .ac-label::before: a step's sign and its color.
var acMark = map[string][2]string{"ok": {"✓", "#1d8a52"}, "run": {"…", "#2563eb"}, "warn": {"!", "#b7791f"}, "fail": {"✕", "#c2413a"}, "todo": {"○", "#7a889b"}, "skip": {"–", "#9aa6b5"}}

// acStep is one li.ac-step of the after-cutover checklist: its sign and
// name in 11em, its words beside them (at least 14em) and its buttons at
// the right, on a line of their own when they do not fit.
type acStep struct {
	ui.Node
	state string
	name  *ui.Label
	text  ui.Widget
	btns  []ui.Widget
	last  bool
	// under goes below the step in its text column (.rc-account).
	under ui.Widget
}

func newAcStep(state, name, tip string, text ui.Widget, btns []ui.Widget, last bool) *acStep {
	s := &acStep{state: state, name: paneInk(name, 12.5, ui.WeightSemibold, "#1b2942"), text: text, btns: btns, last: last}
	s.name.Tooltip = tip
	s.Children = append([]ui.Widget{s.name, text}, btns...)
	return s
}

const acStepPad = 4.0

// below puts a form under the step.
func (s *acStep) below(w ui.Widget) {
	s.under = w
	s.Children = append(s.Children, w)
}

// place lays the step out in w and tells its height; with at it sets the
// children there.
func (s *acStep) place(x *ui.Ctx, w float64, at *ui.Point) float64 {
	em := x.FzSize(12.5, 10.5)
	labW, mark := 11*em, 1.4*em
	big := ui.Size{W: math.Inf(1), H: math.Inf(1)}
	var sizes []ui.Size
	btnW := 0.0
	for _, b := range s.btns {
		z := ui.MeasureOf(x, b, big)
		sizes = append(sizes, z)
		btnW += 8 + z.W
	}
	same := labW+8+14*em+btnW <= w
	textW := math.Max(1, w-labW-8)
	if same {
		textW -= btnW
	}
	nz := ui.MeasureOf(x, s.name, ui.Size{W: labW - mark, H: math.Inf(1)})
	tz := ui.MeasureOf(x, s.text, ui.Size{W: textW, H: math.Inf(1)})
	h := math.Max(nz.H, tz.H)
	if same {
		for _, z := range sizes {
			h = math.Max(h, z.H)
		}
	}
	put := func(c ui.Widget, px, py, cw, ch float64) {
		if at != nil {
			c.Layout(x, ui.Rect{X: at.X + px, Y: at.Y + py, W: cw, H: ch})
		}
	}
	put(s.name, mark, acStepPad+(h-nz.H)/2, labW-mark, nz.H)
	put(s.text, labW+8, acStepPad+(h-tz.H)/2, textW, tz.H)
	y, line := acStepPad, h
	if len(sizes) > 0 {
		if !same {
			y += h + 4
			line = 0
			for _, z := range sizes {
				line = math.Max(line, z.H)
			}
		}
		px := w - btnW + 8
		for i, z := range sizes {
			put(s.btns[i], math.Max(0, px), y+(line-z.H)/2, math.Min(z.W, w), z.H)
			px += z.W + 8
		}
	}
	y += line
	if s.under != nil {
		in := 12.4 * em
		z := ui.MeasureOf(x, s.under, ui.Size{W: math.Max(1, w-in), H: math.Inf(1)})
		put(s.under, in, y+4, math.Max(1, w-in), z.H)
		y += 4 + z.H
	}
	return y + acStepPad + 1
}

func (s *acStep) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	return ui.Size{W: a.W, H: s.place(x, a.W, nil)}
}

func (s *acStep) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	s.place(x, r.W, &ui.Point{X: r.X, Y: r.Y})
}

func (s *acStep) Paint(x *ui.Ctx, c ui.Canvas) {
	ui.PaintChildren(x, c, &s.Node)
	m := acMark[s.state]
	f := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightBold)
	n := s.name.Bounds
	line := n
	line.H = math.Min(n.H, f.Size*1.45)
	ui.TextCentered(c, f, x.Theme.Themed(ui.Hex(m[1]), ui.TwinText), s.Bounds.X, line, m[0])
	if !s.last {
		b := s.Bounds
		c.FillRect(ui.Rect{X: b.X, Y: b.Bottom() - 1, W: b.W, H: 1}, x.Theme.Themed(inspLine, ui.TwinFill))
	}
}

func (s *acStep) Event(*ui.Ctx, *ui.Event) bool { return false }
