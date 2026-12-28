package nativeui

// Columns whose text breaks into lines (ListColumn.Wrap), as the page's table
// cells do.

// wrappedCell is one cell's lines for a text and a width.
type wrappedCell struct {
	text  string
	w     float64
	font  Font
	lines []string
}

// wraps is whether a column shown breaks its text.
func (l *List) wraps() bool {
	for _, c := range l.Columns {
		if c.Wrap && !c.Hidden && c.Text != nil {
			return true
		}
	}
	return false
}

// uneven is whether rows can differ in height.
func (l *List) uneven() bool { return l.Tall != nil || l.More != nil || l.wraps() }

func (l *List) wrapLineH(c *ListColumn) float64 { return 1.45 * l.rowFont(c).Size }

// wrapRows breaks the Wrap columns' texts for a list w wide; 0 is the width it
// has now. Only cells whose text or width changed are broken again.
func (l *List) wrapRows(x *Ctx, w float64) {
	if !l.wraps() {
		return
	}
	if l.wrapped == nil {
		l.wrapped = map[cellID]wrappedCell{}
	}
	// The rows' height decides whether a scroll bar takes some of the width,
	// so a second pass uses what the first one found.
	for pass := 0; pass < 2; pass++ {
		view := w
		if w <= 0 {
			view = l.viewW()
		}
		widths, last := l.colWidths(view), l.lastShown()
		for i, c := range l.Columns {
			if !c.Wrap || c.Hidden || c.Text == nil {
				continue
			}
			room := widths[i]
			if i == last {
				left := view
				if l.Checks {
					left -= l.checkW()
				}
				for j, cw := range widths {
					if j != i && !l.Columns[j].Hidden {
						left -= cw
					}
				}
				if left > room {
					room = left
				}
			}
			room -= 2 * l.padX()
			f := l.rowFont(c)
			for _, k := range l.order {
				if IsGroupRow(k) {
					continue
				}
				id, s := cellID{k, i}, c.Text(k)
				if v, ok := l.wrapped[id]; ok && v.text == s && v.w == room && v.font == f {
					continue
				}
				l.wrapped[id] = wrappedCell{s, room, f, wrapText(x, f, s, room)}
			}
		}
	}
}

// wrapBy is what the broken texts add to key's row.
func (l *List) wrapBy(key string) float64 {
	add := 0.0
	for i, c := range l.Columns {
		if !c.Wrap || c.Hidden {
			continue
		}
		if n := len(l.wrapped[cellID{key, i}].lines); n > 1 {
			if v := float64(n-1) * l.wrapLineH(c); v > add {
				add = v
			}
		}
	}
	return add
}
