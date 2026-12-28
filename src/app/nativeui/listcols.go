package nativeui

import (
	"math"
	"strconv"
)

// Column widths work as the page's: untouched columns give way together
// until the list fits, never below their headings, and only then does it
// scroll sideways. The first
// resize freezes every column; from then on the list always fits its box,
// and widening one column takes the room the last one has to spare first,
// then that of the columns to its right (tcSet).

const (
	colLeast      = 40.0 // tcMinW: the narrowest a resized column gets
	colSqueeze    = 0.72 // how far untouched columns narrow to fit
	colSqueezeNil = 0.5  // the same with no rows, when only headings show
)

// colLabel names a column in the remembered widths, as the page names it.
func (l *List) colLabel(i int) string {
	if t := l.Columns[i].Title; t != "" {
		return t
	}
	if l.Checks {
		i++ // the page counts the tick-box column
	}
	return "#" + strconv.Itoa(i)
}

// colWidths is each column's width in a view w wide. The last shown column
// takes what is left, so its width is the least it may have.
func (l *List) colWidths(w float64) []float64 {
	if l.Checks {
		w -= l.checkW()
	}
	out := make([]float64, len(l.Columns))
	last, sum := l.lastShown(), 0.0
	for i, c := range l.Columns {
		if c.Hidden {
			continue
		}
		out[i] = c.Width
		if out[i] <= 0 {
			out[i] = c.minW()
		}
		sum += out[i]
	}
	if len(l.sized) > 0 {
		sum = 0
		for i := range out {
			if v := l.sized[l.colLabel(i)]; v > 0 && !l.Columns[i].Hidden {
				out[i] = v
			}
			if i != last {
				sum += out[i]
			}
		}
		k := 1.0
		if w > 0 && sum > w-colLeast+2 {
			k = math.Max(0.2, (w-colLeast)/sum)
		}
		for i := range out {
			if i == last {
				out[i] = colLeast
			} else if out[i] > 0 {
				out[i] = math.Max(math.Min(colLeast, out[i]), math.Floor(out[i]*k))
			}
		}
		return out
	}
	if len(l.fits) == len(l.Columns) && w > 0 {
		return l.fitWidths(w)
	}
	least := l.Squeeze
	if least <= 0 {
		least = colSqueeze
	}
	if len(l.order) == 0 {
		least = math.Min(least, colSqueezeNil)
	}
	if w <= 0 {
		return out
	}
	if l.Spread && sum > 0 && sum < w {
		l.share(out, w)
		return out
	}
	// Width to spare goes to every column in proportion, as in the page's
	// tables; the last one asks for no more than its own content.
	if last >= 0 && sum-out[last]+math.Max(out[last], l.lastW) < w {
		out[last] = math.Max(out[last], l.lastW)
		l.share(out, w)
		return out
	}
	// A heading is never cut (the page's th don't wrap): a column that would
	// get narrower than its heading keeps that width, and the others give
	// way for it.
	kept := make([]bool, len(out))
	for again := true; again; {
		again = false
		held, rest := 0.0, 0.0
		for i := range out {
			if kept[i] {
				held += l.heads[i]
			} else {
				rest += out[i]
			}
		}
		k := 1.0
		if held+rest > w && rest > 0 {
			k = math.Max(least, math.Min(1, (w-held)/rest))
		}
		for i := range out {
			if !kept[i] && out[i] > 0 && i < len(l.heads) && math.Floor(out[i]*k) < l.heads[i] {
				kept[i], again = true, true
			}
		}
		if !again {
			for i := range out {
				if kept[i] {
					out[i] = l.heads[i]
				} else if k < 1 {
					out[i] = math.Floor(out[i] * k)
				}
			}
		}
	}
	return out
}

// contentW is the columns' full width in a view w wide.
func (l *List) contentW(w float64) float64 {
	sum := 0.0
	if l.Checks {
		sum = l.checkW()
	}
	for _, cw := range l.colWidths(w) {
		sum += cw
	}
	return sum
}

// freeze keeps every column at the width it shows now.
func (l *List) freeze() {
	if len(l.sized) > 0 {
		return
	}
	w := map[string]float64{}
	if l.Checks {
		w[tickLabel] = math.Round(l.checkW())
	}
	for i, r := range l.colRects() {
		if !l.Columns[i].Hidden {
			w[l.colLabel(i)] = math.Round(r.W)
		}
	}
	l.sized = w
}

// setWidth resizes column i to px (tcSet).
func (l *List) setWidth(i int, px float64) {
	l.freeze()
	last := l.lastShown()
	if i < 0 || i >= last {
		return
	}
	ws, sum := l.colWidths(l.viewW()), 0.0
	for j, w := range ws {
		if j != last {
			sum += w
		}
	}
	room := l.viewW()
	if l.Checks {
		room -= l.checkW()
	}
	cur := ws[i]
	delta, slack := math.Max(colLeast, math.Round(px))-cur, room-sum-colLeast
	if delta > 0 && delta > slack {
		need := delta - math.Max(0, slack)
		for j := i + 1; j < last && need > 0; j++ {
			if l.Columns[j].Hidden {
				continue
			}
			take := math.Min(need, math.Max(0, ws[j]-colLeast))
			ws[j] -= take
			need -= take
		}
		delta -= need
	}
	ws[i] = math.Max(colLeast, cur+delta)
	// A new map: the one in place may be the remembered one.
	w := map[string]float64{}
	for k, v := range l.sized {
		w[k] = v
	}
	for j := range ws {
		if j != last && !l.Columns[j].Hidden {
			w[l.colLabel(j)] = ws[j]
		}
	}
	delete(w, l.colLabel(last))
	l.sized = w
}

func (l *List) saveWidths() {
	if l.Memory == nil {
		return
	}
	w := map[string]float64{}
	for k, v := range l.sized {
		w[k] = v
	}
	l.Memory.SetListWidths(w)
}

// ListMemory keeps a list's column widths and sort between runs, by the
// columns' titles.
type ListMemory interface {
	ListWidths() map[string]float64
	SetListWidths(map[string]float64)
	// ListSort is the sorted column's title, "" for the usual order.
	ListSort() (title string, desc bool)
	SetListSort(title string, desc bool)
}

// recall takes up what the memory holds, unless a column is being dragged.
func (l *List) recall() {
	if l.Memory == nil || l.drag != nil {
		return
	}
	l.sized = l.Memory.ListWidths()
	if l.SortFixed {
		return
	}
	title, desc := l.Memory.ListSort()
	l.SortKey, l.SortDesc = "", false
	for _, c := range l.Columns {
		if title != "" && c.Title == title && !c.NoSort {
			l.SortKey, l.SortDesc = c.Key, desc
		}
	}
}

// sortBy is a press on a heading: lowest first, then highest first, then
// back to the list's usual order (a SortFixed list only turns around).
func (l *List) sortBy(col *ListColumn) {
	switch {
	case l.SortKey != col.Key:
		l.SortKey, l.SortDesc = col.Key, false
	case !l.SortDesc:
		l.SortDesc = true
	case l.SortFixed:
		l.SortDesc = false
	default:
		l.SortKey, l.SortDesc = "", false
	}
	if l.Memory != nil && !l.SortFixed {
		title := ""
		if l.SortKey != "" {
			title = col.Title
		}
		l.Memory.SetListSort(title, l.SortDesc)
	}
}

// share widens out to fill w in proportion; a heading's width is the least.
func (l *List) share(out []float64, w float64) {
	kept := make([]bool, len(out))
	for {
		held, rest := 0.0, 0.0
		for i := range out {
			if kept[i] {
				held += l.heads[i]
			} else {
				rest += out[i]
			}
		}
		k, again := 1.0, false
		if rest > 0 {
			k = (w - held) / rest
		}
		for i := range out {
			if !kept[i] && out[i] > 0 && i < len(l.heads) && math.Floor(out[i]*k) < l.heads[i] {
				kept[i], again = true, true
			}
		}
		if again {
			continue
		}
		for i := range out {
			if kept[i] {
				out[i] = l.heads[i]
			} else {
				out[i] = math.Floor(out[i] * k)
			}
		}
		return
	}
}
