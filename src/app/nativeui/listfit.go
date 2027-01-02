package nativeui

import "math"

// A list with FitCols sizes its columns by what is in them, as the page's
// tables do (table-layout: auto with cells that don't wrap): each column asks
// for its heading or its widest cell, the room to spare is shared out in
// proportion, and a list without the room for them scrolls sideways.

const (
	fitRoom = 4000.0 // the cell a painted column is measured in
	fitRows = 300    // how many rows are measured
)

// extent is a canvas that draws nothing and notes how far right a cell goes.
type extent struct {
	x     *Ctx
	right float64
	clips []float64
}

func (e *extent) reach(x float64) {
	if n := len(e.clips); n > 0 {
		x = math.Min(x, e.clips[n-1])
	}
	e.right = math.Max(e.right, x)
}

func (e *extent) FillRect(r Rect, c Color) {
	if c.A > 0 {
		e.reach(r.Right())
	}
}
func (e *extent) FillRoundRect(r Rect, _ float64, c Color)      { e.FillRect(r, c) }
func (e *extent) StrokeRoundRect(r Rect, _, _ float64, c Color) { e.FillRect(r, c) }
func (e *extent) Line(a, b Point, _ float64, _ Color)           { e.reach(math.Max(a.X, b.X)) }
func (e *extent) StrokePath(lines [][]Point, _ float64, c Color) {
	e.FillPath(lines, c)
}
func (e *extent) FillPath(lines [][]Point, _ Color) {
	for _, l := range lines {
		for _, p := range l {
			e.reach(p.X)
		}
	}
}
func (e *extent) Text(f Font, _ Color, x, _ float64, s string) { e.reach(x + e.x.Measure(f, s).W) }
func (e *extent) MeasureText(f Font, s string) Size            { return e.x.Measure(f, s) }
func (e *extent) PushClip(r Rect) {
	right := r.Right()
	if n := len(e.clips); n > 0 {
		right = math.Min(right, e.clips[n-1])
	}
	e.clips = append(e.clips, right)
}
func (e *extent) PopClip() { e.clips = e.clips[:len(e.clips)-1] }

// contentWidth is how wide key's cell of col is drawn, less its padding, or
// -1 for a cell that fills whatever room it gets and has no FitW.
func (l *List) contentWidth(x *Ctx, col *ListColumn, key string) float64 {
	switch {
	case col.FitW != nil:
		return col.FitW(x, key)
	case col.Paint == nil && col.Text == nil:
		return 0
	case col.Paint == nil:
		return x.Measure(l.rowFont(col), col.Text(key)).W
	}
	e := &extent{x: x}
	col.Paint(x, e, key, Rect{W: fitRoom, H: l.rowHOf(key) - 1})
	if e.right > fitRoom/2 {
		return -1
	}
	return e.right
}

// fitColumns measures every column's content for a list with FitCols.
func (l *List) fitColumns(x *Ctx) {
	l.fits = nil
	if !l.FitCols {
		return
	}
	pad := 2 * l.padX()
	fits := make([]float64, len(l.Columns))
	for i, col := range l.Columns {
		if col.Hidden {
			continue
		}
		w, n := math.Max(l.heads[i], col.MinW), 0
		for _, k := range l.order {
			if IsGroupRow(k) {
				continue
			}
			if n++; n > fitRows {
				break
			}
			cw := l.contentWidth(x, col, k)
			if cw < 0 {
				w = math.Max(w, col.Width)
				break
			}
			w = math.Max(w, math.Ceil(cw+pad))
		}
		fits[i] = w
	}
	l.fits = fits
}

// RoomFor is the widest that column key's content can be before the list is
// wider than its place, while every other column keeps its own width: where a
// page table breaks the one cell that may break. A width a person dragged
// stands.
func (l *List) RoomFor(x *Ctx, key string) float64 {
	if w, ok := l.rooms[key]; ok {
		return w
	}
	pad := 2 * l.padX()
	w := l.measureW - l.checkW()
	for i, c := range l.Columns {
		if c.Hidden || c.Key == key {
			continue
		}
		w -= math.Max(math.Ceil(l.headWidth(x, i)), l.cellsW(x, c))
	}
	for i, c := range l.Columns {
		if v := l.sized[l.colLabel(i)]; c.Key == key && v > 0 {
			w = v
		}
	}
	if l.rooms == nil {
		l.rooms = map[string]float64{}
	}
	l.rooms[key] = w - pad
	return w - pad
}

// fitWidths are the measured columns' widths in w.
func (l *List) fitWidths(w float64) []float64 {
	out, sum := make([]float64, len(l.fits)), 0.0
	for _, f := range l.fits {
		sum += f
	}
	k := 1.0
	if sum > 0 && sum < w {
		k = w / sum
	}
	for i, f := range l.fits {
		out[i] = math.Floor(f * k)
	}
	return out
}

// tickLabel names the tick column in the remembered widths, as the page does.
const tickLabel = "#0"

// checkW is the width of the tick column. In a FitCols list it is the box and
// its padding, and it grows with the other columns.
func (l *List) checkW() float64 {
	if l.Tight {
		return 15 + 2*l.padX()
	}
	if !l.FitCols {
		return ListCheckW
	}
	least := 15 + 2*l.padX()
	if l.TickFixed {
		return least
	}
	if len(l.sized) > 0 {
		if w := l.sized[tickLabel]; w > 0 {
			return math.Max(least, w)
		}
		return ListCheckW
	}
	sum := least
	for _, f := range l.fits {
		sum += f
	}
	if w := l.viewW(); sum < w && len(l.fits) > 0 {
		return least * w / sum
	}
	return least
}

// tickX is where the tick box starts in its column.
func (l *List) tickX() float64 {
	if l.FitCols || l.Tight {
		return l.padX()
	}
	return (ListCheckW - 15) / 2
}
