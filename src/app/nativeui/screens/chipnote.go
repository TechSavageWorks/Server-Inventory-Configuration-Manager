package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// chipNote is a chip with a .vm-note right behind it in the same line, as
// two spans in a table cell: the words that fit stand beside the chip, the
// others start under it.
type chipNote struct {
	ui.Node
	chip        ui.Widget
	first, rest *ui.Label
	text        string
}

func newChipNote(chip ui.Widget, text string) *chipNote {
	n := &chipNote{chip: chip, first: formHelp(""), rest: formHelp(""), text: strings.TrimSpace(text)}
	n.first.Wrap = false
	n.Children = []ui.Widget{chip, n.first, n.rest}
	return n
}

// split fills the two labels for a cell w wide and gives their sizes.
func (n *chipNote) split(x *ui.Ctx, w float64) (chip, first, rest ui.Size) {
	free := ui.Size{W: math.Inf(1), H: math.Inf(1)}
	chip = ui.MeasureOf(x, n.chip, free)
	words := strings.Fields(n.text)
	n.first.Text, n.rest.Text = "", ""
	k := 0
	for ; k < len(words); k++ {
		n.first.Text = strings.Join(words[:k+1], " ")
		if s := ui.MeasureOf(x, n.first, free); chip.W+s.W > w {
			break
		}
	}
	n.first.Text, n.rest.Text = strings.Join(words[:k], " "), strings.Join(words[k:], " ")
	if n.first.Text != "" {
		first = ui.MeasureOf(x, n.first, free)
	}
	if n.rest.Text != "" {
		rest = ui.MeasureOf(x, n.rest, ui.Size{W: w, H: math.Inf(1)})
	}
	return
}

func (n *chipNote) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	c, f, r := n.split(x, a.W)
	return ui.Size{W: math.Max(c.W+f.W, r.W), H: math.Max(c.H, f.H) + r.H}
}

func (n *chipNote) Layout(x *ui.Ctx, r ui.Rect) {
	n.Bounds = r
	c, f, rest := n.split(x, r.W)
	h := math.Max(c.H, f.H)
	n.chip.Layout(x, ui.Rect{X: r.X, Y: r.Y + (h-c.H)/2, W: c.W, H: c.H})
	n.first.Layout(x, ui.Rect{X: r.X + c.W, Y: r.Y + (h-f.H)/2, W: f.W, H: f.H})
	n.rest.Layout(x, ui.Rect{X: r.X, Y: r.Y + h, W: r.W, H: rest.H})
}

func (n *chipNote) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &n.Node) }

func (n *chipNote) Event(*ui.Ctx, *ui.Event) bool { return false }
