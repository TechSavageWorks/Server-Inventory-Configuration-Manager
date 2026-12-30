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
			room -= 2*l.padX() + c.WrapIndent
			f := l.rowFont(c)
			for _, k := range l.order {
				if IsGroupRow(k) {
					continue
				}
				id, s := cellID{k, i}, c.wrapSource(k)
				if v, ok := l.wrapped[id]; ok && v.text == s && v.w == room && v.font == f {
					continue
				}
				l.wrapped[id] = wrappedCell{s, room, f, wrapText(x, f, s, room)}
			}
		}
	}
}

func (c *ListColumn) wrapSource(key string) string {
	if c.WrapText != nil {
		return c.WrapText(key)
	}
	return c.Text(key)
}

// LinesOf is key's text in c as it was broken, with a line's height.
func (l *List) LinesOf(c *ListColumn, key string) ([]string, float64) {
	for i, o := range l.Columns {
		if o == c {
			return l.wrapped[cellID{key, i}].lines, l.wrapLineH(c)
		}
	}
	return nil, 0
}

// lineBand is the part of a row, or of a cell in it, that its text is centered
// in: all of it, or the first line's.
func (l *List) lineBand(r Rect) Rect {
	if l.Top && r.H > l.RowH {
		r.H = l.RowH
	}
	return r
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
