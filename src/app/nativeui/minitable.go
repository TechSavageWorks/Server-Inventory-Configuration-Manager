package nativeui

import (
	"math"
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
	// Buttons are the small buttons that follow a cell's text, by row and
	// column of Rows.
	Buttons map[[2]int]MiniButton

	// Notes are the ends of cells drawn quieter (.vm-note), by row and
	// column of Rows.
	Notes map[[2]int]string
	// Cols sorts and resizes, and names the table in the remembered places.
	Cols TableCols

	hits    []miniHit
	order   []int
	widths  []float64
	heights []float64
	least   float64 // the narrowest the columns can be
}

// MiniButton is a button inside a MiniTable's cell.
type MiniButton struct {
	Text    string
	OnClick func()
}

// RowButtons are the buttons in the table's cells, in the rows' order.
func (t *MiniTable) RowButtons() []MiniButton {
	var out []MiniButton
	for r := range t.Rows {
		for c := range t.Heads {
			if b, ok := t.Buttons[[2]int{r, c}]; ok && b.OnClick != nil {
				out = append(out, b)
			}
		}
	}
	return out
}

type miniHit struct {
	at Rect
	fn func()
}

const miniBtnH = 28

func miniBtnFont(x *Ctx) Font { return x.Theme.SansFont(11.5, WeightMedium) }

func miniBtnW(x *Ctx, text string) float64 {
	w := x.Measure(miniBtnFont(x), text).W + 20
	if Icons[IconFor(text)] != "" {
		w += miniBtnIcon
	}
	return w
}

// miniBtnIcon is the room a button's 13 px icon takes before its words.
const miniBtnIcon = 18

// cellH is how tall a cell's text and button are, and where the button
// goes: beside the text when it fits there, else under it.
func (t *MiniTable) cellH(x *Ctx, row, col int) (h, bx, by float64) {
	f, w, s := t.font(x, col), t.cellW(x, row, col), t.Rows[row][col]
	lines := wrapText(x, f, s, w)
	h = float64(len(lines)) * LineHeight(f)
	b, ok := t.Buttons[[2]int{row, col}]
	if !ok {
		return h, 0, 0
	}
	if bx = x.Measure(f, s).W + 4; len(lines) == 1 && bx+miniBtnW(x, b.Text) <= w {
		return math.Max(h, miniBtnH), bx, 0
	}
	return h + 2 + miniBtnH, 0, h + 2
}

// NewMiniTable makes a table of rows under heads.
func NewMiniTable(heads []string, rows [][]string, mono map[int]bool) *MiniTable {
	return &MiniTable{Heads: heads, Rows: rows, Mono: mono, Cols: TableCols{Heads: heads}}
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
	t.order = t.Cols.Order(t.Rows)
	n := len(t.Heads)
	pad := 16 * x.Sp()
	least, want := make([]float64, n), make([]float64, n)
	for i, h := range t.Heads {
		least[i] = x.Measure(t.headFont(x), h).W + pad + miniSortW
		want[i] = least[i]
	}
	for k, r := range t.Rows {
		for i, s := range r {
			if i >= n || i == len(r)-1 && len(r) < n {
				continue
			}
			f := t.font(x, i)
			full := x.Measure(f, s).W + pad + 1
			if b, ok := t.Buttons[[2]int{k, i}]; ok {
				bw := miniBtnW(x, b.Text)
				full += 4 + bw
				least[i] = math.Max(least[i], bw+pad+1)
			}
			want[i] = math.Max(want[i], full)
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
	t.widths = t.Cols.Lay(t.widths, w)
	h := t.headH(x)
	t.heights = t.heights[:0]
	for _, k := range t.order {
		rh := 0.0
		for i := range t.Rows[k] {
			if i >= n {
				break
			}
			ch, _, _ := t.cellH(x, k, i)
			rh = math.Max(rh, ch)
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
	c.FillRoundRect(Rect{in.X, in.Y, in.W, hh}, 8, th.Themed(Hex("#f8f9fb"), TwinFill))
	c.FillRect(Rect{in.X, in.Y + hh - 9, in.W, 8}, th.Themed(Hex("#f8f9fb"), TwinFill))
	line := th.Themed(Hex("#e6eaf0"), TwinFill)
	c.FillRect(Rect{in.X, in.Y + hh - 1, in.W, 1}, line)
	hf, at := t.headFont(x), in.X
	for i := range t.Heads {
		cell := Rect{at, in.Y, t.widths[i], hh - 1}
		at += t.widths[i]
		t.Cols.PaintHead(x, c, i, cell, hf, th.Ink2, px)
	}
	t.hits = t.hits[:0]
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
			f, off := t.font(x, i), 0.0
			if b, ok := t.Buttons[[2]int{k, i}]; ok {
				_, bx, by := t.cellH(x, k, i)
				if by == 0 {
					off = (miniBtnH - LineHeight(f)) / 2
				}
				br := Rect{at + px + bx, y + 5*x.Sp() + by, miniBtnW(x, b.Text), miniBtnH}
				c.FillRoundRect(br, 6, th.Surface)
				c.StrokeRoundRect(br, 6, 1, th.LineStrong)
				tx := br.X + 10
				if d := Icons[IconFor(b.Text)]; d != "" {
					DrawIcon(c, d, Rect{tx, br.Y + (br.H-13)/2, 13, 13}, th.Ink, IconStroke)
					tx += miniBtnIcon
				}
				TextCentered(c, miniBtnFont(x), th.Ink, tx, br, b.Text)
				t.hits = append(t.hits, miniHit{br, b.OnClick})
			}
			for j, l := range wrapText(x, f, s, t.cellW(x, k, i)) {
				ly := y + off + 5*x.Sp() + float64(j)*LineHeight(f) + (LineHeight(f)-c.MeasureText(f, l).H)/2
				note := strings.TrimSpace(t.Notes[[2]int{k, i}])
				if note != "" && strings.HasSuffix(l, note) {
					l = strings.TrimSuffix(l, note)
					c.Text(f, th.Themed(Hex("#596b80"), TwinText), at+px+c.MeasureText(f, l).W, ly, note)
				}
				c.Text(f, ink, at+px, ly, l)
			}
			at += t.widths[i]
		}
		y += t.heights[n]
	}
	c.StrokeRoundRect(t.Bounds, 9, 1, line)
}

// rowMenu is a row's right-click menu (ctxPlainRow): its buttons, then Copy
// row, whose text has the buttons' words too.
func (t *MiniTable) rowMenu(x *Ctx, row int, at Point) {
	var items []MenuItem
	var cells []string
	seen := map[string]bool{}
	for i, text := range t.Rows[row] {
		if b, ok := t.Buttons[[2]int{row, i}]; ok {
			text = strings.TrimSpace(text + " " + b.Text)
			if b.OnClick != nil && !seen[strings.ToLower(b.Text)] {
				seen[strings.ToLower(b.Text)] = true
				items = append(items, MenuItem{Text: b.Text, Action: b.OnClick})
			}
		}
		cells = append(cells, text)
	}
	OpenRowMenu(x, at, append(items, CopyRowItems(x, joinCells(cells))...), nil)
}

func (t *MiniTable) Event(x *Ctx, e *Event) bool {
	if e.Kind == MouseDown && e.Button == ButtonRight {
		y := t.Bounds.Y + 1 + t.headH(x)
		for i, h := range t.heights {
			if e.Pos.Y >= y && e.Pos.Y < y+h {
				t.rowMenu(x, t.order[i], e.Pos)
				return true
			}
			y += h
		}
		return false
	}
	if e.Kind == MouseDown {
		for _, h := range t.hits {
			if h.at.Contains(e.Pos) && h.fn != nil {
				h.fn()
				return true
			}
		}
	}
	return t.Cols.Event(x, t, e, t.Bounds.X+1, t.Bounds.Contains(e.Pos) && e.Pos.Y <= t.Bounds.Y+1+t.headH(x), func() {
		t.place(x, t.Bounds.W-2)
		x.Invalidate()
	})
}

// KeyParts are the headings and the cells' buttons.
func (t *MiniTable) KeyParts() []Rect {
	var out []Rect
	at, h := t.Bounds.X+1, 0.0
	for _, v := range t.heights {
		h += v
	}
	for i, w := range t.widths {
		if t.Cols.CanSort(i) {
			out = append(out, Rect{at, t.Bounds.Y, w, t.Bounds.H - 1 - h})
		}
		at += w
	}
	for _, b := range t.hits {
		out = append(out, b.at)
	}
	return out
}
