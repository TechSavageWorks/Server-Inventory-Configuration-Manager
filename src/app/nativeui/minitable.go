package nativeui

import (
	"math"
	"sort"
	"strings"
)

// MiniTable is the page's small table inside a details pane (.vm-table in a
// .vm-table-wrap): columns as wide as their content needs, sharing what is
// left, cells that wrap, and headings that sort. A row with fewer cells than
// there are headings gives its last cell the rest of the row (colspan).
type MiniTable struct {
	Node
	Heads []string
	Rows  [][]string
	Mono  map[int]bool

	sortBy  int // 1-based; 0 keeps the given order
	desc    bool
	order   []int
	widths  []float64
	heights []float64
	least   float64 // the narrowest the columns can be
}

// NewMiniTable makes a table of rows under heads.
func NewMiniTable(heads []string, rows [][]string, mono map[int]bool) *MiniTable {
	t := &MiniTable{Heads: heads, Rows: rows, Mono: mono}
	t.resort()
	return t
}

func (t *MiniTable) resort() {
	t.order = t.order[:0]
	for i := range t.Rows {
		t.order = append(t.order, i)
	}
	if t.sortBy == 0 {
		return
	}
	at := func(i int) string {
		if r := t.Rows[i]; t.sortBy <= len(r) {
			return strings.ToLower(r[t.sortBy-1])
		}
		return ""
	}
	sort.SliceStable(t.order, func(i, j int) bool {
		a, b := at(t.order[i]), at(t.order[j])
		if t.desc {
			a, b = b, a
		}
		return naturalLess(a, b)
	})
}

func (t *MiniTable) font(x *Ctx, col int) Font {
	if t.Mono[col] {
		return x.Theme.MonoFont(x.FzSize(11.5, 10.5), WeightNormal)
	}
	return x.Theme.SansFont(x.FzSize(12, 10.5), WeightNormal)
}

func (t *MiniTable) headFont(x *Ctx) Font {
	return x.Theme.SansFont(x.FzSize(11.5, 10.5), WeightSemibold)
}

func (t *MiniTable) headH(x *Ctx) float64 { return LineHeight(t.headFont(x)) + 12*x.Sp() + 1 }

const miniSortW = 14

// place works out the columns for width w, as a browser lays out a table:
// each gets its natural width and a share of what is left, or, when they do
// not fit, shrinks toward its longest word.
func (t *MiniTable) place(x *Ctx, w float64) float64 {
	n := len(t.Heads)
	pad := 16 * x.Sp()
	least, want := make([]float64, n), make([]float64, n)
	for i, h := range t.Heads {
		least[i] = x.Measure(t.headFont(x), h).W + pad + miniSortW
		want[i] = least[i]
	}
	for _, r := range t.Rows {
		for i, s := range r {
			if i >= n || i == len(r)-1 && len(r) < n {
				continue
			}
			f := t.font(x, i)
			want[i] = math.Max(want[i], x.Measure(f, s).W+pad+1)
			for _, word := range strings.Fields(s) {
				least[i] = math.Max(least[i], math.Min(160, x.Measure(f, word).W+pad+1))
			}
		}
	}
	sum := func(v []float64) float64 {
		s := 0.0
		for _, a := range v {
			s += a
		}
		return s
	}
	ws, ls := sum(want), sum(least)
	t.least = ls
	t.widths = make([]float64, n)
	for i := range want {
		switch {
		case ws <= w:
			t.widths[i] = want[i] * w / ws
		case ls < w && ws > ls:
			t.widths[i] = least[i] + (want[i]-least[i])*(w-ls)/(ws-ls)
		default:
			t.widths[i] = least[i] * w / ls
		}
	}
	h := t.headH(x)
	t.heights = t.heights[:0]
	for _, k := range t.order {
		rh := 0.0
		for i, s := range t.Rows[k] {
			if i >= n {
				break
			}
			f := t.font(x, i)
			rh = math.Max(rh, float64(len(wrapText(x, f, s, t.cellW(x, k, i))))*LineHeight(f))
		}
		rh += 10*x.Sp() + 1
		t.heights = append(t.heights, rh)
		h += rh
	}
	return h
}

func (t *MiniTable) cellW(x *Ctx, row, col int) float64 {
	w := t.widths[col]
	if r := t.Rows[row]; col == len(r)-1 {
		for i := col + 1; i < len(t.widths); i++ {
			w += t.widths[i]
		}
	}
	return math.Max(1, w-16*x.Sp())
}

func (t *MiniTable) Measure(x *Ctx, avail Size) Size {
	w := avail.W
	if math.IsInf(w, 1) {
		t.place(x, 1)
		w = t.least + 2
	}
	return Size{w, t.place(x, w-2) + 2}
}

func (t *MiniTable) Layout(x *Ctx, r Rect) {
	t.Bounds = r
	t.place(x, r.W-2)
}

func (t *MiniTable) Paint(x *Ctx, c Canvas) {
	th, in := x.Theme, t.Bounds.Inset(Uniform(1))
	hh, px := t.headH(x), 8*x.Sp()
	c.FillRoundRect(t.Bounds, 9, th.Surface)
	c.FillRoundRect(Rect{in.X, in.Y, in.W, hh}, 8, th.Themed(Hex("#f8f9fb"), TwinFill))
	c.FillRect(Rect{in.X, in.Y + hh - 9, in.W, 8}, th.Themed(Hex("#f8f9fb"), TwinFill))
	line := th.Themed(Hex("#e6eaf0"), TwinFill)
	c.FillRect(Rect{in.X, in.Y + hh - 1, in.W, 1}, line)
	hf, at := t.headFont(x), in.X
	for i, h := range t.Heads {
		cell := Rect{at, in.Y, t.widths[i], hh - 1}
		at += t.widths[i]
		s := TextFits(c, hf, h, cell.W-2*px-miniSortW+4)
		TextCentered(c, hf, th.Ink2, cell.X+px, cell, s)
		glyph, col := "⇅", th.Ink2.WithAlpha(0.5)
		if t.sortBy == i+1 {
			if glyph, col = "▲", th.Primary; t.desc {
				glyph = "▼"
			}
		}
		gf := Font{Family: "Segoe UI", Size: 9, Weight: WeightNormal}
		TextCentered(c, gf, col, cell.X+px+c.MeasureText(hf, s).W+4, cell, glyph)
		if i < len(t.Heads)-1 {
			c.FillRect(Rect{cell.Right() - 1, cell.Y + 6, 1, cell.H - 12}, th.LineToken)
		}
	}
	y, ink := in.Y+hh, th.Themed(Hex("#23334b"), TwinText)
	for n, k := range t.order {
		if n > 0 {
			c.FillRect(Rect{in.X, y - 1, in.W, 1}, line)
		}
		at = in.X
		for i, s := range t.Rows[k] {
			if i >= len(t.Heads) {
				break
			}
			f := t.font(x, i)
			for j, l := range wrapText(x, f, s, t.cellW(x, k, i)) {
				c.Text(f, ink, at+px, y+5*x.Sp()+float64(j)*LineHeight(f)+(LineHeight(f)-c.MeasureText(f, l).H)/2, l)
			}
			at += t.widths[i]
		}
		y += t.heights[n]
	}
	c.StrokeRoundRect(t.Bounds, 9, 1, line)
}

func (t *MiniTable) Event(x *Ctx, e *Event) bool {
	if e.Kind == MouseDown && e.Button == ButtonRight {
		y := t.Bounds.Y + 1 + t.headH(x)
		for i, h := range t.heights {
			if e.Pos.Y >= y && e.Pos.Y < y+h {
				OpenCopyRow(x, e.Pos, joinCells(t.Rows[t.order[i]]))
				return true
			}
			y += h
		}
		return false
	}
	if e.Kind != MouseDown || e.Pos.Y > t.Bounds.Y+1+t.headH(x) {
		return false
	}
	at := t.Bounds.X + 1
	for i, w := range t.widths {
		if at += w; e.Pos.X < at {
			if t.sortBy == i+1 {
				t.desc = !t.desc
			} else {
				t.sortBy, t.desc = i+1, false
			}
			t.resort()
			t.place(x, t.Bounds.W-2)
			x.Invalidate()
			return true
		}
	}
	return false
}
