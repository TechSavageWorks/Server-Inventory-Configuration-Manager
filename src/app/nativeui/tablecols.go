package nativeui

import (
	"math"
	"strconv"
	"strings"
)

// TableCols gives a small table what every table of the page has: headings
// that sort (lowest first, highest first, then the usual order) and columns
// that resize by their right edge. Both are remembered under the page's key
// for the table (place.sort, place.colw), so a redraw keeps them.
type TableCols struct {
	Heads []string
	// Key is the page's key for the table; empty makes it from Class and
	// the headings, as the page does (tsKeyOf).
	Key, Class string
	// NoSort leaves the order to the screen (data-nosort).
	NoSort bool

	drag     int // the column being resized + 1
	from, w0 float64
	widths   map[string]float64 // while dragging
	laid     []float64
	room     float64
}

// TableMemory is where tables keep their sort and widths, by key. Until a
// screen's saved places take over, they are kept for this run.
var TableMemory = func(key string) ListMemory {
	m := runTables[key]
	if m == nil {
		m = &runMemory{}
		runTables[key] = m
	}
	return m
}

var runTables = map[string]*runMemory{}

type runMemory struct {
	w     map[string]float64
	title string
	desc  bool
}

func (m *runMemory) ListWidths() map[string]float64     { return m.w }
func (m *runMemory) SetListWidths(w map[string]float64) { m.w = w }
func (m *runMemory) ListSort() (string, bool)           { return m.title, m.desc }
func (m *runMemory) SetListSort(t string, d bool)       { m.title, m.desc = t, d }

func (t *TableCols) memory() ListMemory {
	key := t.Key
	if key == "" {
		if key = t.Class; key == "" {
			key = "table"
		}
		labels := []rune(strings.Join(t.Heads, "|"))
		if len(labels) > 180 {
			labels = labels[:180]
		}
		key += "|" + string(labels)
	}
	return TableMemory(key)
}

func (t *TableCols) label(i int) string {
	if t.Heads[i] != "" {
		return t.Heads[i]
	}
	return "#" + strconv.Itoa(i)
}

// CanSort is whether heading i sorts.
func (t *TableCols) CanSort(i int) bool { return !t.NoSort && i >= 0 && t.Heads[i] != "" }

// Sorted is the sorted column, or -1.
func (t *TableCols) Sorted() (col int, desc bool) {
	if t.NoSort {
		return -1, false
	}
	title, desc := t.memory().ListSort()
	for i, h := range t.Heads {
		if h != "" && h == title {
			return i, desc
		}
	}
	return -1, false
}

// Press is a click on heading i.
func (t *TableCols) Press(i int) {
	if !t.CanSort(i) {
		return
	}
	switch col, desc := t.Sorted(); {
	case col != i:
		t.memory().SetListSort(t.Heads[i], false)
	case !desc:
		t.memory().SetListSort(t.Heads[i], true)
	default:
		t.memory().SetListSort("", false)
	}
}

// SortTip is a sortable heading's tooltip.
func (t *TableCols) SortTip(i int) string {
	if !t.CanSort(i) {
		return ""
	}
	h := t.Heads[i]
	switch col, desc := t.Sorted(); {
	case col != i:
		return "Sort by " + h
	case desc:
		return "Sorted by " + h + ", highest first. Click to return to the usual order."
	}
	return "Sorted by " + h + ", lowest first. Click to sort highest first."
}

// Order is the rows' order now. A row with a single cell in a wider table
// belongs to the row above it, unless the table starts with one: then such
// rows head groups, each sorted inside.
func (t *TableCols) Order(rows [][]string) []int {
	col, desc := t.Sorted()
	out := make([]int, 0, len(rows))
	if col < 0 || len(rows) == 0 {
		for i := range rows {
			out = append(out, i)
		}
		return out
	}
	wide := func(i int) bool { return len(rows[i]) == 1 && len(t.Heads) > 1 }
	grouped := wide(0)
	var units [][]int
	flush := func() {
		texts := make([]string, len(units))
		for i, u := range units {
			if r := rows[u[0]]; col < len(r) {
				texts[i] = r[col]
			}
		}
		keys := make([]string, len(units))
		for i := range keys {
			keys[i] = strconv.Itoa(i)
		}
		sortRows(keys, &ListColumn{Title: t.Heads[col], Text: func(k string) string {
			i, _ := strconv.Atoi(k)
			return texts[i]
		}}, desc)
		for _, k := range keys {
			i, _ := strconv.Atoi(k)
			out = append(out, units[i]...)
		}
		units = nil
	}
	for i := range rows {
		switch {
		case wide(i) && grouped:
			flush()
			out = append(out, i)
		case wide(i):
			units[len(units)-1] = append(units[len(units)-1], i)
		default:
			units = append(units, []int{i})
		}
	}
	flush()
	return out
}

// Lay is the columns' widths in a table w wide whose own widths are own:
// those until one is resized; from then on the set ones, scaled to fit,
// with the last column taking what is left (tcLay).
func (t *TableCols) Lay(own []float64, w float64) []float64 {
	set := t.widths
	if t.drag == 0 {
		set = t.memory().ListWidths()
	}
	out := append([]float64(nil), own...)
	if len(set) > 0 && len(out) > 1 {
		last, sum := len(out)-1, 0.0
		for i := range out[:last] {
			if v := set[t.label(i)]; v > 0 {
				out[i] = v
			}
			sum += out[i]
		}
		k := 1.0
		if sum > w-colLeast+2 {
			k = math.Max(0.2, (w-colLeast)/sum)
		}
		sum = 0
		for i := range out[:last] {
			out[i] = math.Max(math.Min(colLeast, out[i]), math.Floor(out[i]*k))
			sum += out[i]
		}
		out[last] = math.Max(colLeast, w-sum)
	}
	t.laid, t.room = out, w
	return out
}

// Resized is whether the table has columns set by hand.
func (t *TableCols) Resized() bool { return t.drag > 0 || len(t.memory().ListWidths()) > 0 }

// GripAt is the column whose right edge is at dx from the table's left, or -1.
func (t *TableCols) GripAt(dx float64) int {
	at := 0.0
	for i, w := range t.laid {
		if at += w; i < len(t.laid)-1 && math.Abs(dx-at) <= listGripW/2+1 {
			return i
		}
	}
	return -1
}

// HeadAt is the column at dx, or -1.
func (t *TableCols) HeadAt(dx float64) int {
	at := 0.0
	for i, w := range t.laid {
		if dx >= at && dx < at+w {
			return i
		}
		at += w
	}
	return -1
}

func (t *TableCols) frozen() map[string]float64 {
	w := map[string]float64{}
	for i, v := range t.laid {
		if i < len(t.laid)-1 {
			w[t.label(i)] = math.Round(v)
		}
	}
	return w
}

func (t *TableCols) set(i int, px float64) {
	ws, last, sum := append([]float64(nil), t.laid...), len(t.laid)-1, 0.0
	for _, w := range ws[:last] {
		sum += w
	}
	delta, slack := math.Max(colLeast, math.Round(px))-ws[i], t.room-sum-colLeast
	if delta > 0 && delta > slack {
		need := delta - math.Max(0, slack)
		for j := i + 1; j < last && need > 0; j++ {
			take := math.Min(need, math.Max(0, ws[j]-colLeast))
			ws[j] -= take
			need -= take
		}
		delta -= need
	}
	ws[i] = math.Max(colLeast, ws[i]+delta)
	t.laid = ws
	t.widths = t.frozen()
}

// Event handles the header row's input for a table whose left edge is at
// left; inHead is whether the pointer is over the header. A press on a
// heading is told to the table by changed, so it takes up the new order.
func (t *TableCols) Event(x *Ctx, w Widget, e *Event, left float64, inHead bool, changed func()) bool {
	dx := e.Pos.X - left
	switch e.Kind {
	case MouseMove:
		if t.drag > 0 {
			t.set(t.drag-1, t.w0+e.Pos.X-t.from)
			changed()
			return true
		}
		n := w.Base()
		switch {
		case !inHead:
			if n.Cursor == CursorResizeEW || n.Tooltip != "" {
				n.Cursor, n.Tooltip = 0, ""
			}
		case t.GripAt(dx) >= 0:
			n.Cursor, n.Tooltip = CursorResizeEW, "Drag to resize. Double-click for its own width."
		default:
			i := t.HeadAt(dx)
			if n.Cursor, n.Tooltip = 0, t.SortTip(i); n.Tooltip != "" {
				n.Cursor = CursorHand
			}
		}
	case MouseDown:
		if !inHead || e.Button != ButtonLeft {
			return false
		}
		if g := t.GripAt(dx); g >= 0 {
			if e.Clicks >= 2 {
				keep := map[string]float64{}
				for k, v := range t.memory().ListWidths() {
					if k != t.label(g) {
						keep[k] = v
					}
				}
				t.memory().SetListWidths(keep)
			} else {
				t.drag, t.from, t.w0, t.widths = g+1, e.Pos.X, t.laid[g], t.memory().ListWidths()
				x.Capture(w)
			}
			changed()
			return true
		}
		if i := t.HeadAt(dx); t.CanSort(i) {
			t.Press(i)
			changed()
			return true
		}
	case MouseUp:
		if t.drag > 0 {
			moved := e.Pos.X != t.from
			t.drag = 0
			if moved {
				t.memory().SetListWidths(t.widths)
			}
			t.widths = nil
			changed()
			return true
		}
	}
	return false
}

// PaintHead draws heading i in cell: its text at f and ink, cut to fit,
// then its sort mark and the grip to its right.
func (t *TableCols) PaintHead(x *Ctx, c Canvas, i int, cell Rect, f Font, ink Color, pad float64) {
	th := x.Theme
	c.PushClip(Rect{cell.X, cell.Y, math.Max(0, cell.W-1), cell.H})
	TextCentered(c, f, ink, cell.X+pad, cell, t.Heads[i])
	if t.CanSort(i) {
		glyph, col := "⇅", ink.WithAlpha(0.35)
		if on, desc := t.Sorted(); on == i {
			if glyph, col = "▲", th.Primary; desc {
				glyph = "▼"
			}
		}
		TextCentered(c, Font{Family: "Segoe UI", Size: 9, Weight: WeightNormal}, col, cell.X+pad+c.MeasureText(f, t.Heads[i]).W+4, cell, glyph)
	}
	c.PopClip()
	if i < len(t.Heads)-1 {
		c.FillRect(Rect{cell.Right() - 4, cell.Y + cell.H*0.22, 1, cell.H * 0.56}, th.Themed(Hex("#cbd5e3"), TwinFill))
	}
}
