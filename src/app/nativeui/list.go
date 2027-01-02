package nativeui

import (
	"math"
	"sort"
	"strings"
)

// List is the app's one list pattern (rules 105, 137, 152, 245; owner rule
// 2026-12-20: headers stay pinned while the list scrolls): one line per row,
// a pinned header with sortable, resizable columns, an optional tick-box
// column, the selected row marked like the page's .dp-selected (row-selected
// fill and a 3 px primary bar on the left), progress and status drawn in the
// row itself by each column's painter, right-click menus and virtualized
// rows. Sizes are the web page's #asTable at 1366x768: a 31 px header
// (600 11px uppercase, 0.44 px letter spacing, ink-2 on surface-2), 12.5px
// rows, 6px 8px cell padding, 1 px line borders and a 39 px tick-box column.
type List struct {
	listSpots
	Node
	// Pin is the scrolling area a list of its rows' own height is in: the
	// header stays at its top and a picked row is scrolled into view.
	Pin     *Scroll
	Columns []*ListColumn
	// Rows returns the row keys in their natural order.
	Rows func() []string
	// Checks shows the tick-box column; Checked holds the ticked keys.
	Checks  bool
	Checked map[string]bool
	// DarkBack is the rows' fill in dark on a panel with one of its own.
	DarkBack Color
	// BodyInk draws the text cells in the body color, not a table cell's
	// (#23334b).
	BodyInk bool
	// PlainHeads leaves the sort mark off every heading but the sorted
	// one's (.nw-sort).
	PlainHeads bool
	// RowH is the row height (the page's rows are 33 to 37 px tall).
	RowH float64
	// Tall says which rows hold a second small line under the name
	// (.vm-count-sub); nil means none.
	Tall func(key string) bool
	// TallBy is what a Tall row adds; 0 is a second small line.
	TallBy float64
	// Top draws every cell from the row's first line (vertical-align: top),
	// not centered in a taller row; a column's Paint gets that line's place.
	Top bool
	// More, when set, is what each row adds instead of Tall and TallBy.
	More func(key string) float64
	// MaxH is the tallest the list grows with its rows; 0 leaves it to the
	// room it is given.
	MaxH float64
	// Dense is the page's .vm-table, every list but Jobs: headings as they
	// are written, 10.5px text that grows with the window (--fz) and tighter
	// cells (--sp).
	Dense  bool
	fz, sp float64
	// Frame is the corner radius of the thin line round the list, header and
	// all (.vm-table-wrap 10, .mh-table-wrap 8); 0 draws none.
	Frame float64
	outer Rect
	// Selected is the key of the selected row ("" for none).
	Selected string
	// Empty is shown when there are no rows.
	Empty string
	// EmptyTitle turns the empty line into the page's empty state
	// (emptyState(title, text)): a dashed, tinted box with the title in
	// bold over Empty, wrapped (the Needs you drawer's channel and rule
	// tables).
	EmptyTitle string
	// EmptyCard stands in the list's body while there are no rows, 20 px
	// under the header (td:has(> .empty-modern)); nil shows Empty.
	EmptyCard Widget
	// CardAfter shows EmptyCard under the rows as well, scrolling with
	// them: Servers has only its own row until others are added.
	CardAfter bool
	cardH     float64

	OnSelect  func(key string)
	OnOpen    func(key string) // double click or Enter
	OnEnter   func(key string) // Enter, when it is not OnOpen's
	OnChecked func()
	// OnContext opens the right-click menu for key at p (window coordinates).
	OnContext func(key string, p Point)
	// Memory keeps the column widths and the sort between runs.
	Memory ListMemory
	// Squeeze is how far untouched columns narrow to fit (default 0.72).
	Squeeze float64
	// Tight spares the sort marks of the columns the list isn't sorted by and
	// narrows the cells' sides and the tick column, for a list in a small window.
	Tight bool
	// Whole keeps every column as wide as its widest cell (its Text, or its
	// FitW), as the page's tables with white-space: nowrap; a list narrower
	// than that scrolls sideways.
	Whole bool
	// Spread shares spare width among untouched columns, as the page's plain
	// tables do; without it the last column takes it all.
	Spread bool
	// FitCols sizes the columns by what is in them (listfit.go); fits are
	// the measured widths.
	FitCols bool
	// TickFixed keeps a FitCols list's tick column at its least width, for a
	// page table whose first column does not grow with the others.
	TickFixed bool
	// GroupH is a group heading's height where it is not the rows' own.
	GroupH  float64
	fits    []float64
	wrapped map[cellID]wrappedCell // the Wrap columns' lines (listwrap.go)
	rooms   map[string]float64     // RoomFor's answers since the last measure
	// heads is the least room each column needs (its heading, its row
	// button), measured at layout.
	// carded: EmptyCard is laid out.
	carded bool
	heads  []float64
	// sized are the widths by column title once one was resized.
	sized map[string]float64

	SortKey  string
	SortDesc bool
	// SortFixed keeps a sorted list sorted: a third press on the heading
	// sorts lowest first again instead of returning to the usual order.
	SortFixed bool

	// GroupOf puts each row in a named group; rows are kept together by
	// group (in the order groups first appear in Rows), each group under a
	// full-width heading row (the page's tr.ha-group) titled by
	// GroupTitle. Heading rows can't be selected or ticked. Headings show
	// only while more than one group has rows, as the page draws them.
	GroupOf    func(key string) string
	GroupTitle func(group string) string
	// GroupNames, when set, names the groups to show in their order, also
	// one alone or without rows (the Jobs list's plans, asDrawGrouped); no
	// names leaves the list ungrouped.
	GroupNames func() []string
	// GroupHead is a group's heading as a widget with its own buttons,
	// instead of GroupTitle's text. It is asked for at every paint, so the
	// screen keeps the widget and makes a new one only when it changes.
	GroupHead func(group string) Widget
	// OnGroupContext is a right-click on a heading.
	OnGroupContext func(group string, p Point)

	offset float64
	// scrollX moves the columns sideways when they are wider than the
	// list (the page's .table-wrap overflow-x: auto); hdrag drags its bar.
	scrollX float64
	// measureW is the width the last Measure offered.
	measureW float64
	// emptyLeast is the wrapped empty line's height, 0 with rows.
	emptyLeast float64
	// eatUp drops the release after a column edge's double-click.
	eatUp   bool
	lastW   float64 // the last column's own width (lastOwnW)
	hdrag   bool
	hgrab   float64
	order   []string
	groupAt []int // the group rows in order, ascending
	// toShow is a row or heading chosen before the list had a size; its first
	// layout scrolls to it.
	toShow string
	// NoMark leaves the selected row unmarked, while the details are about
	// all ticked rows.
	NoMark bool
	// PickedAnew is a row picked because the last one is gone (asPickedAnew):
	// a remembered scroll must leave it in view.
	PickedAnew string
	reveal     bool
	// tops is what the second lines above each row add, while holdTops holds.
	tops     []float64
	hoverRow int
	// cut are the painted cells whose text did not fit.
	cut  map[cellID]bool
	drag *listDrag
	memo sortMemo
}

// ListColumn is one column.
type ListColumn struct {
	Key   string
	Title string
	// Width is the column's width; the last column takes what is left.
	Width float64
	// MinW is the narrowest a drag can make it (default 48).
	MinW float64
	// Text is the cell's plain text (also used for sorting when Less is nil).
	Text func(key string) string
	// Paint draws the cell instead of Text (badges, stage bars, progress).
	Paint func(x *Ctx, c Canvas, key string, cell Rect)
	// Less sorts by this column; nil sorts by Text, and NoSort turns sorting off.
	Less   func(a, b string) bool
	NoSort bool
	Mono   bool
	// BodyInk is List.BodyInk for a column that paints its own text.
	BodyInk bool
	// Weight is the cell text's weight (600 for the server name column).
	Weight int
	// Ink, when set, is the color (and whether bold) of key's text.
	Ink   func(key string) (Color, bool)
	Right bool
	// Click handles a left click at p in key's cell (in is the cell less
	// its padding, as Paint gets it), such as the row's fix button
	// (dpFixButton). Returning true keeps the click from selecting the row.
	Click func(key string, p Point, in Rect) bool
	// Tip is what resting the pointer at p in key's cell says (the page's
	// title on a cell and its parts); "" and columns without it show a cut
	// cell's whole text.
	Tip func(key string, p Point, in Rect) string
	// Hidden leaves the column out (Columns…); sorting by it still works.
	Hidden bool
	// FitW is the width a Paint cell needs for key (less padding), for the
	// column edge's double-click; nil leaves such a column's width alone.
	FitW func(x *Ctx, key string) float64
	// Wrap breaks a long Text into lines and makes its row taller, as the
	// page's table cells do, instead of cutting it off.
	Wrap bool
	// WrapText is what a Wrap column that paints itself breaks into lines
	// instead of Text (see List.LinesOf), and WrapIndent the room its lines
	// leave at the left.
	WrapText   func(key string) string
	WrapIndent float64
	// Least is the room the column's cells need whatever the list's width
	// (less padding), such as its row button's.
	Least func(x *Ctx) float64
}

type cellID struct {
	key string
	col int
}

type listDrag struct {
	col    int
	startX float64
	startW float64
}

// Sizes of the page's list.
const (
	ListHeadH   = 31
	ListCheckW  = 39
	listPadX    = 8
	listGripW   = 6
	listScrollW = 8
)

// NewList makes a list.
func NewList(cols []*ListColumn, rows func() []string) *List {
	l := &List{Columns: cols, Rows: rows, RowH: 33, Checked: map[string]bool{}, hoverRow: -1}
	l.Focusable, l.Grow = true, 1
	return l
}

// Order is the rows in their shown (sorted) order.
func (l *List) Order() []string {
	var rows []string
	if l.Rows != nil {
		rows = append(rows, l.Rows()...)
	}
	col := l.column(l.SortKey)
	if col != nil && !col.NoSort {
		l.sortRows(rows, col)
	}
	if l.GroupOf != nil {
		rows = l.grouped(rows)
	}
	l.order, l.groupAt = rows, l.groupAt[:0]
	for i, k := range rows {
		if IsGroupRow(k) {
			l.groupAt = append(l.groupAt, i)
		}
	}
	return rows
}

// groupH is a group heading's height: the row's, but shorter in the tools'
// Dense lists.
func (l *List) groupH() float64 {
	if l.GroupH > 0 {
		return l.GroupH
	}
	if l.Dense {
		return math.Min(l.RowH, denseGroupH)
	}
	return l.RowH
}

const denseGroupH = 21.8

// rowTop is where row i starts under the header, before scrolling.
func (l *List) rowTop(i int) float64 {
	n := sort.SearchInts(l.groupAt, i)
	top := float64(i)*l.RowH - float64(n)*(l.RowH-l.groupH())
	if l.uneven() {
		if len(l.tops) == len(l.order)+1 {
			return top + l.tops[i]
		}
		for _, k := range l.order[:i] {
			top += l.tallBy(k)
		}
	}
	return top
}

// holdTops adds up what the second lines take above each row once, until the
// function it returns runs. One layout asks for a row's place many times, and
// every place depends on all the rows above it.
func (l *List) holdTops() (release func()) {
	if !l.uneven() {
		return func() {}
	}
	l.tops = append(l.tops[:0], 0)
	for i, k := range l.order {
		l.tops = append(l.tops, l.tops[i]+l.tallBy(k))
	}
	return func() { l.tops = l.tops[:0] }
}

// tallBy is what a second line adds to key's row.
func (l *List) tallBy(key string) float64 {
	return math.Max(l.secondLine(key), l.wrapBy(key))
}

func (l *List) secondLine(key string) float64 {
	if l.More != nil && !IsGroupRow(key) {
		return l.More(key)
	}
	if l.Tall == nil || IsGroupRow(key) || !l.Tall(key) {
		return 0
	}
	if l.TallBy > 0 {
		return l.TallBy
	}
	return 1.45 * math.Max(10.5, 11*l.fz)
}

// rowHOf is the height of key's row.
func (l *List) rowHOf(key string) float64 { return l.RowH + l.tallBy(key) }

// rowsH is the height of every row.
func (l *List) rowsH() float64 { return l.rowTop(len(l.order)) }

// rowUnder is the row that holds y (as rowTop counts), which may be past
// the last one.
func (l *List) rowUnder(y float64) int {
	if l.groupH() == l.RowH && !l.uneven() {
		return int(math.Floor(y / l.RowH))
	}
	if y < 0 {
		return -1
	}
	return sort.Search(len(l.order), func(i int) bool { return l.rowTop(i+1) > y })
}

// groupPrefix marks a heading row's key.
const groupPrefix = "\x00group:"

// IsGroupRow reports whether key is a group heading row.
func IsGroupRow(key string) bool { return strings.HasPrefix(key, groupPrefix) }

// groupHeadBox holds one heading's widget, cut to the rows' area so that a
// heading half under the header takes no press there.
type groupHeadBox struct {
	Node
	row Rect
}

func (b *groupHeadBox) Measure(*Ctx, Size) Size { return Size{b.row.W, b.row.H} }
func (b *groupHeadBox) Layout(*Ctx, Rect)       {}
func (b *groupHeadBox) Paint(x *Ctx, c Canvas) {
	c.PushClip(b.Bounds)
	PaintChildren(x, c, &b.Node)
	c.PopClip()
}
func (b *groupHeadBox) Event(*Ctx, *Event) bool { return false }

// placeHeads lays out the headings in view (GroupHead).
const listCardPad = 20

func (l *List) showsCard() bool { return l.EmptyCard != nil && (len(l.order) == 0 || l.CardAfter) }

// fullH is what scrolls: the rows and the card under them.
func (l *List) fullH() float64 {
	if l.showsCard() {
		return l.rowsH() + l.cardH
	}
	return l.rowsH()
}

// cardSize measures the card with its margins for a list w wide.
func (l *List) cardSize(x *Ctx, w float64) float64 {
	return 2*listCardPad + MeasureOf(x, l.EmptyCard, Size{math.Max(1, w-16), math.Inf(1)}).H
}

func (l *List) placeHeads(x *Ctx) {
	if l.GroupHead == nil && l.EmptyCard == nil && !l.carded {
		return
	}
	l.Children, l.carded = l.Children[:0], false
	body := l.body()
	if l.showsCard() {
		l.cardH = l.cardSize(x, body.W)
		y := body.Y + l.rowsH() - l.offset
		l.EmptyCard.Layout(x, Rect{body.X + 8, y + listCardPad, body.W - 16, l.cardH - 2*listCardPad})
		l.Children, l.carded = append(l.Children, l.EmptyCard), true
		return
	}
	if l.GroupHead == nil {
		return
	}
	for _, i := range l.groupAt {
		row := Rect{l.Bounds.X, body.Y + l.rowTop(i) - l.offset, l.Bounds.W - l.gutter(), l.groupH()}
		in := row.Intersect(body)
		if in.Empty() {
			continue
		}
		w := l.GroupHead(strings.TrimPrefix(l.order[i], groupPrefix))
		b := &groupHeadBox{row: row}
		b.Bounds, b.Children = in, []Widget{w}
		w.Layout(x, Rect{row.X + 8, row.Y, row.W - 16, row.H - 1})
		l.Children = append(l.Children, b)
	}
}

func (l *List) grouped(rows []string) []string {
	var names []string
	by := map[string][]string{}
	for _, k := range rows {
		g := l.GroupOf(k)
		if _, ok := by[g]; !ok {
			names = append(names, g)
		}
		by[g] = append(by[g], k)
	}
	always := l.GroupNames != nil
	if always {
		if names = l.GroupNames(); len(names) == 0 {
			return rows
		}
	} else if l.Rows != nil {
		// Groups keep their natural order, whatever the sort.
		seen := map[string]bool{}
		names = names[:0]
		for _, k := range l.Rows() {
			if g := l.GroupOf(k); !seen[g] {
				seen[g] = true
				names = append(names, g)
			}
		}
	}
	out := make([]string, 0, len(rows)+len(names))
	for _, g := range names {
		if always || len(names) > 1 {
			out = append(out, groupPrefix+g)
		}
		out = append(out, by[g]...)
	}
	return out
}

func (l *List) column(key string) *ListColumn {
	for _, c := range l.Columns {
		if c.Key == key && key != "" {
			return c
		}
	}
	return nil
}

func (l *List) Measure(x *Ctx, avail Size) Size {
	if l.Frame > 0 {
		in := l.measure(x, Size{math.Max(0, avail.W-2), math.Max(0, avail.H-2)})
		return Size{in.W + 2, in.H + 2}
	}
	return l.measure(x, avail)
}

func (l *List) measure(x *Ctx, avail Size) Size {
	l.fz, l.sp = x.Fz(), x.Sp()
	l.measureW, l.emptyLeast, l.rooms = avail.W, 0, nil
	l.recall()
	n := len(l.Order())
	l.wrapRows(x, avail.W)
	h := l.headH() + l.rowsH()
	if n == 0 && l.Empty != "" {
		// A list that sizes to its rows keeps room for its empty line, so
		// "Nothing sent yet." shows instead of a bare header.
		h = l.headH() + l.emptyH(x, avail.W)
		if l.EmptyTitle == "" {
			l.emptyLeast = h - l.headH()
		}
	}
	if l.showsCard() {
		l.cardH = l.cardSize(x, avail.W)
		h = l.headH() + l.cardH
		if n > 0 {
			h += l.rowsH()
		}
		l.emptyLeast = 0
	}
	if (n > 0 || l.Empty != "") && !math.IsInf(avail.W, 1) && l.contentW(avail.W) > avail.W {
		// Room for the sideways bar under the last row or the empty line.
		h += listScrollW
	}
	if !math.IsInf(avail.H, 1) {
		h = math.Min(h, avail.H)
	}
	if l.MaxH > 0 {
		h = math.Min(h, l.MaxH)
	}
	return Size{avail.W, h}
}

// ToStart scrolls back to the first row and column, for a list that shows
// other rows from now on (each view of the page has its own table).
func (l *List) ToStart() { l.scrollX, l.offset = 0, 0 }

func (l *List) Layout(x *Ctx, r Rect) {
	l.fz, l.sp = x.Fz(), x.Sp()
	l.outer = r
	if l.Frame > 0 {
		r = r.Inset(Uniform(1))
	}
	l.Bounds, l.measureW, l.rooms = r, r.W, nil
	l.recall()
	l.Order()
	l.wrapRows(x, 0)
	defer l.holdTops()()
	l.heads = make([]float64, len(l.Columns))
	for i, c := range l.Columns {
		if c.Title != "" {
			l.heads[i] = math.Ceil(l.headWidth(x, i))
		}
		if c.Least != nil {
			l.heads[i] = math.Max(l.heads[i], math.Ceil(c.Least(x)+2*l.padX()))
		}
		if l.Whole && !c.Hidden {
			l.heads[i] = math.Max(l.heads[i], l.cellsW(x, c))
		}
	}
	l.lastW = l.lastOwnW(x)
	l.fitColumns(x)
	if k := l.toShow; k != "" && l.body().H > 0 {
		l.toShow = ""
		for i := range l.order {
			if l.order[i] == k {
				l.middle(i, l.rowTop(i+1)-l.rowTop(i))
			}
		}
	}
	l.clampOffset()
	if l.reveal && l.body().H > 0 {
		l.reveal = false
		if i := l.index(l.PickedAnew); i >= 0 && l.PickedAnew == l.Selected {
			l.nearest(i)
		}
	}
	l.scrollX = math.Max(0, math.Min(l.scrollX, l.hmax()))
	l.placeHeads(x)
}

// lastOwnW is the width the last column asks for (its heading or its widest
// cell among the first rows), for sharing out spare width.
func (l *List) lastOwnW(x *Ctx) float64 {
	i := l.lastShown()
	if i < 0 {
		return 0
	}
	col := l.Columns[i]
	w := math.Max(col.Width, l.heads[i])
	if col.Paint != nil && col.FitW == nil {
		return math.Max(w, 150)
	}
	return math.Max(w, l.cellsW(x, col))
}

// cellsW is the widest cell of a column among the first rows; 0 for one
// that is painted without saying its width.
func (l *List) cellsW(x *Ctx, col *ListColumn) float64 {
	if col.Paint != nil && col.FitW == nil {
		return 0
	}
	w, f := 0.0, l.rowFont(col)
	for n, k := range l.order {
		if n >= 100 {
			break
		}
		if IsGroupRow(k) {
			continue
		}
		cw := 0.0
		if col.FitW != nil {
			cw = col.FitW(x, k)
		} else if col.Text != nil {
			cw = x.Measure(f, col.Text(k)).W
		}
		w = math.Max(w, math.Ceil(cw+2*l.padX()))
	}
	return w
}

// viewW is the width the columns show in (the vertical bar's room left
// out when the rows overflow, counted without the sideways bar).
func (l *List) viewW() float64 {
	w := l.Bounds.W
	if l.fullH() > l.Bounds.H-l.headH() {
		w -= listScrollW
	}
	return w
}

// hmax is how far the columns scroll sideways; 0 when they fit.
// Overflow is how much wider than the list its columns are (0: all in view).
func (l *List) Overflow() float64 { return l.hmax() }

func (l *List) hmax() float64 { return math.Max(0, l.contentW(l.viewW())-l.viewW()) }

// hthumb is the sideways bar's thumb along the bottom (zero when the
// columns fit).
func (l *List) hthumb() Rect {
	m := l.hmax()
	if m <= 0 {
		return Rect{}
	}
	vw := l.viewW()
	w := math.Max(24, vw*vw/(vw+m))
	return Rect{l.Bounds.X + (vw-w)*l.scrollX/m, l.Bounds.Bottom() - listScrollW, w, listScrollW}
}

// gutter is the room kept at the right for the scroll bar: only while the
// rows overflow, so rows and their lines reach the edge as the header does.
func (l *List) gutter() float64 {
	if l.maxOffset() > 0 {
		return listScrollW
	}
	return 0
}

// colRects returns each column's rectangle in the header row.
func (l *List) colRects() []Rect {
	x := l.Bounds.X - l.scrollX
	if l.Checks {
		x += l.checkW()
	}
	out := make([]Rect, len(l.Columns))
	right := l.Bounds.Right() - l.gutter()
	last, widths := l.lastShown(), l.colWidths(l.viewW())
	for i, c := range l.Columns {
		if c.Hidden {
			out[i] = Rect{x, l.headY(), 0, l.headH()}
			continue
		}
		w := widths[i]
		if i == last {
			// The last column fills what is left, never narrower than its
			// own width (so scrolled to the end it shows whole).
			w = math.Max(right-x, w)
		}
		out[i] = Rect{x, l.headY(), w, l.headH()}
		x += w
	}
	return out
}

// lastShown is the index of the last column not hidden; it takes the room
// that is left.
func (l *List) lastShown() int {
	for i := len(l.Columns) - 1; i > 0; i-- {
		if !l.Columns[i].Hidden {
			return i
		}
	}
	return len(l.Columns) - 1
}

func (c *ListColumn) minW() float64 {
	if c.MinW > 0 {
		return c.MinW
	}
	return 48
}

func (l *List) body() Rect {
	h := l.Bounds.H - l.headH()
	if l.hmax() > 0 {
		h -= listScrollW
	}
	return Rect{l.Bounds.X, l.Bounds.Y + l.headH(), l.Bounds.W, math.Max(0, h)}
}

// headY is where the header stands: at the list's top, or at the top of the
// scrolling area the list is in while its rows pass under it.
func (l *List) headY() float64 {
	if l.Pin == nil {
		return l.Bounds.Y
	}
	return math.Max(l.Bounds.Y, math.Min(l.Pin.Bounds.Y, l.Bounds.Bottom()-l.headH()-l.RowH))
}

func (l *List) maxOffset() float64 {
	return math.Max(0, l.fullH()-l.body().H)
}

func (l *List) clampOffset() {
	l.offset = math.Max(0, math.Min(l.offset, l.maxOffset()))
}

func (l *List) headFont() Font {
	if l.Dense {
		return Font{Family: "Segoe UI", Size: l.denseSize(11.5), Weight: WeightSemibold}
	}
	return Font{Family: "Segoe UI", Size: 11, Weight: WeightSemibold}
}

// scale is --fz and --sp, the page's smallest before the first layout.
func (l *List) scale() (fz, sp float64) {
	if l.fz == 0 {
		return 0.82, 0.7
	}
	return l.fz, l.sp
}

func (l *List) denseSize(n float64) float64 {
	fz, _ := l.scale()
	return math.Max(10.5, n*fz)
}

func (l *List) padX() float64 {
	if l.Tight {
		return 4
	}
	if l.Dense {
		_, sp := l.scale()
		return 8 * sp
	}
	return listPadX
}

func (l *List) cellPad() Insets {
	v := 6.0
	if l.Dense {
		_, sp := l.scale()
		v = 4 * sp
	}
	return Insets{Top: v, Right: l.padX(), Bottom: v, Left: l.padX()}
}

// headH is the header's height: 6*sp above and below one line and its
// border, with room for the tick box.
func (l *List) headH() float64 {
	if !l.Dense {
		return ListHeadH
	}
	if l.Checks {
		return 28
	}
	_, sp := l.scale()
	return math.Round(12*sp + 1.4*l.denseSize(11.5) + 1)
}

// headText is a heading as shown, and its letter spacing.
func (l *List) headText(title string) (string, float64) {
	if l.Dense {
		return title, 0
	}
	return strings.ToUpper(title), 0.44
}

// HeadH is the header's height now.
func (l *List) HeadH() float64 { return l.headH() }
func (l *List) rowFont(c *ListColumn) Font {
	w := WeightNormal
	if c != nil && c.Weight > 0 {
		w = c.Weight
	}
	size := 12.5
	if l.Dense {
		size = l.denseSize(12)
	}
	if c != nil && c.Mono {
		return Font{Family: "Consolas", Size: size, Weight: w}
	}
	return Font{Family: "Segoe UI", Size: size, Weight: w}
}

func (l *List) Paint(x *Ctx, c Canvas) {
	defer l.holdTops()()
	t := x.Theme
	r := l.Bounds
	back := t.Surface
	if l.DarkBack.A > 0 && t.IsDark() {
		back = l.DarkBack
	}
	c.FillRect(r, back)
	cols := l.colRects()
	body := l.body()
	l.placeHeads(x)
	l.cut = map[cellID]bool{}
	l.spots = l.spots[:0]
	if x.UI != nil {
		x.UI.rowOf = l
		defer func() { x.UI.rowOf = nil }()
	}

	// Rows (only those in view).
	c.PushClip(body)
	first := l.rowUnder(l.offset)
	for i := first; i < len(l.order); i++ {
		y := body.Y + l.rowTop(i) - l.offset
		if y > body.Bottom() {
			break
		}
		key := l.order[i]
		row := Rect{r.X, y, r.W - l.gutter(), l.rowHOf(key)}
		if IsGroupRow(key) {
			row.H = l.groupH()
			if l.GroupHead != nil {
				c.FillRect(Rect{row.X, row.Bottom() - 1, row.W, 1}, t.LineToken)
				continue // PaintChildren below draws it
			}
			c.FillRect(row, t.Surface2)
			c.FillRect(Rect{row.X, row.Bottom() - 1, row.W, 1}, t.LineToken)
			title := strings.TrimPrefix(key, groupPrefix)
			if l.GroupTitle != nil {
				title = l.GroupTitle(title)
			}
			f := Font{Family: "Segoe UI", Size: 12, Weight: WeightSemibold}
			if l.Dense {
				f.Size = x.FzSize(12, 10.5)
			}
			TextCentered(c, f, t.Themed(Hex("#5b677a"), TwinText), row.X+l.padX(), row, TextFits(c, f, title, row.W-2*l.padX()))
			continue
		}
		switch {
		case l.marks(key):
			c.FillRect(row, t.RowSelected)
		case i == l.hoverRow:
			c.FillRect(row, t.Surface2)
		}
		c.FillRect(Rect{row.X, row.Bottom() - 1, row.W, 1}, t.LineToken)
		if l.Checks {
			paintTick(x, c, Rect{row.X - l.scrollX + l.tickX(), row.Y + (l.lineBand(row).H-15)/2, 15, 15}, l.Checked[key])
		}
		for ci, col := range l.Columns {
			if col.Hidden {
				continue
			}
			cell := Rect{cols[ci].X, row.Y, cols[ci].W, row.H}
			in := l.lineBand(cell).Inset(l.cellPad())
			l.drawing = key
			c.PushClip(cell)
			switch {
			case col.Paint != nil:
				col.Paint(x, c, key, in)
			case col.Text != nil:
				f := l.rowFont(col)
				ink := t.Themed(Hex("#23334b"), TwinText)
				if l.BodyInk {
					ink = t.BodyInk()
				}
				if col.Ink != nil {
					hue, bold := col.Ink(key)
					ink = t.Themed(hue, TwinText)
					if bold {
						f.Weight = WeightSemibold
					}
				}
				whole := col.Text(key)
				if v := l.wrapped[cellID{key, ci}]; col.Wrap && len(v.lines) > 1 {
					h := l.wrapLineH(col)
					y := row.Y + (row.H-h*float64(len(v.lines)))/2
					if l.Top {
						y = row.Y + (l.RowH-h)/2
					}
					for _, s := range v.lines {
						TextCentered(c, f, ink, in.X, Rect{in.X, y, in.W, h}, s)
						y += h
					}
					c.PopClip()
					continue
				}
				s := TextFits(c, f, whole, in.W)
				if s != whole {
					l.cut[cellID{key, ci}] = true
				}
				tx := in.X
				if col.Right {
					tx = in.Right() - c.MeasureText(f, s).W
				}
				TextCentered(c, f, ink, tx, l.lineBand(row), s)
			}
			c.PopClip()
		}
		if l.marks(key) {
			c.FillRect(Rect{row.X, row.Y, 3, row.H}, t.Primary)
		}
	}
	PaintChildren(x, c, &l.Node)
	if len(l.order) == 0 && l.Empty != "" && !l.showsCard() {
		if l.EmptyTitle != "" {
			l.paintEmptyState(x, c, body)
		} else {
			// The first line sits where a row's text does; a narrow list
			// wraps the rest, since sideways scrolling moves only columns.
			y := body.Y
			for _, s := range l.emptyWrap(x, body.W) {
				TextCentered(c, listEmptyFont, t.Ink2, body.X+12, Rect{body.X, y, body.W, l.RowH}, s)
				y += listEmptyLineH
			}
		}
	}
	c.PopClip()

	// Pinned header, drawn last so rows never cover it.
	head := Rect{r.X, l.headY(), r.W, l.headH()}
	c.FillRect(head, t.Surface2)
	c.FillRect(Rect{head.X, head.Bottom() - 1, head.W, 1}, t.LineToken)
	c.PushClip(head)
	if l.Checks {
		paintTick(x, c, Rect{head.X - l.scrollX + l.tickX(), head.Y + (head.H-15)/2, 15, 15}, l.allChecked())
		if !l.allChecked() && l.someChecked() {
			paintPart(x, c, Rect{head.X - l.scrollX + l.tickX(), head.Y + (head.H-15)/2, 15, 15})
		}
		l.paintGrip(c, t, Rect{head.X - l.scrollX, head.Y, l.checkW(), head.H})
	}
	hf := l.headFont()
	for ci, col := range l.Columns {
		if col.Hidden {
			continue
		}
		cr := cols[ci]
		label, gap := l.headText(col.Title)
		// The label gives way to the sort arrow, so the arrow never sits on
		// the column divider (th's padding keeps 10 px each side).
		room := cr.W - 2*l.padX()
		if l.marked(col) {
			room -= 14
		}
		if spacing := gap * float64(len([]rune(label))); c.MeasureText(hf, label).W+spacing > room {
			label = TextFits(c, hf, label, room-spacing)
		}
		c.PushClip(Rect{cr.X, cr.Y, cr.W - 1, cr.H})
		ink := t.Ink2
		if l.PlainHeads && l.SortKey == col.Key {
			ink = t.Themed(Hex("#1f4f9d"), TwinText)
		}
		if y := cr.Y + (cr.H-c.MeasureText(hf, label).H)/2; gap == 0 {
			c.Text(hf, ink, cr.X+l.padX(), y, label)
		} else {
			TextSpaced(c, hf, t.Ink2, cr.X+l.padX(), y, label, gap)
		}
		if l.marked(col) && !(l.PlainHeads && l.SortKey != col.Key) {
			w := c.MeasureText(hf, label).W + gap*float64(len([]rune(label)))
			glyph, gc := "⇅", t.Ink2.WithAlpha(0.5)
			if l.SortKey == col.Key {
				glyph, gc = "▲", t.Primary
				if l.SortDesc {
					glyph = "▼"
				}
			}
			gf := Font{Family: "Segoe UI", Size: 9, Weight: WeightNormal}
			c.Text(gf, gc, cr.X+l.padX()+w+4, cr.Y+(cr.H-c.MeasureText(gf, glyph).H)/2, glyph)
		}
		c.PopClip()
		if ci < l.lastShown() {
			l.paintGrip(c, t, cr)
		}
	}

	c.PopClip()

	// Sideways bar.
	if th := l.hthumb(); !th.Empty() {
		c.FillRect(Rect{r.X, th.Y, l.viewW(), listScrollW}, back)
		c.FillRoundRect(Rect{th.X + 2, th.Y + 1.5, th.W - 4, listScrollW - 3}, 2.5, t.ScrollThumb(l.hdrag))
	}
	// Scroll bar.
	if mo := l.maxOffset(); mo > 0 {
		track := Rect{r.Right() - listScrollW, body.Y, listScrollW, body.H}
		h := math.Max(24, body.H*body.H/(body.H+mo))
		y := track.Y + (track.H-h)*l.offset/mo
		c.FillRoundRect(Rect{track.X + 1.5, y + 2, listScrollW - 3, h - 4}, 2.5, t.ScrollThumb(false))
	}
	if l.Frame > 0 {
		frame := l.outer
		if h := l.headH() + l.fullH() + 2; h < frame.H {
			frame.H = h // the page's box ends with its rows
		}
		c.StrokeRoundRect(frame, l.Frame, 1, t.Themed(Hex("#e6eaf0"), TwinFill))
	}
	if x.FocusVisible(l) {
		if s := l.onSpot(l.spots); s != nil {
			c.PushClip(body)
			c.StrokeRoundRect(s.r.Inset(Uniform(-2)), 8, 2, t.Accent)
			c.PopClip()
		} else {
			focusRing(c, x, r, 6)
		}
	}
}

// paintGrip draws the short line between two headings (.tc-grip::after).
func (l *List) paintGrip(c Canvas, t Theme, cell Rect) {
	c.FillRect(Rect{cell.Right() - 4, cell.Y + cell.H*0.22, 1, cell.H * 0.56}, t.Themed(Hex("#cbd5e3"), TwinFill))
}

func (l *List) allChecked() bool {
	if len(l.order) == len(l.groupAt) {
		return false
	}
	for _, k := range l.order {
		if !l.Checked[k] && !IsGroupRow(k) {
			return false
		}
	}
	return true
}

// someChecked is whether any row shown is ticked.
func (l *List) someChecked() bool {
	for _, k := range l.order {
		if l.Checked[k] && !IsGroupRow(k) {
			return true
		}
	}
	return false
}

// paintPart draws the tick box of a list with only some rows ticked
// (indeterminate): the filled box with a bar.
func paintPart(x *Ctx, c Canvas, box Rect) {
	t := x.Theme
	c.FillRoundRect(box, 3, t.Primary)
	c.FillRect(Rect{box.X + 3, box.Y + box.H/2 - 1, box.W - 6, 2}, t.OnPrimary)
}

// paintTick draws a row's 15 px tick box.
func paintTick(x *Ctx, c Canvas, box Rect, on bool) { PaintTickBox(x, c, box, on, false) }

// rowAt is the row index under p, or -1.
func (l *List) rowAt(p Point) int {
	b := l.body()
	if !b.Contains(p) || p.Y < l.headY()+l.headH() {
		return -1
	}
	i := l.rowUnder(p.Y - b.Y + l.offset)
	if i < 0 || i >= len(l.order) {
		return -1
	}
	return i
}

// gripAt is the column whose right edge is under p in the header, or -1.
func (l *List) gripAt(p Point) int {
	if p.Y < l.headY() || p.Y > l.headY()+l.headH() {
		return -1
	}
	for i, r := range l.colRects() {
		if i < l.lastShown() && !l.Columns[i].Hidden && math.Abs(p.X-r.Right()) <= listGripW/2 {
			return i
		}
	}
	return -1
}

// Select selects key and scrolls it into view.
func (l *List) Select(key string) {
	l.Selected = key
	for i, k := range l.order {
		if k == key {
			if l.body().H <= 0 {
				l.toShow = key
				break
			}
			l.showRow(i)
		}
	}
	if l.OnSelect != nil {
		l.OnSelect(key)
	}
}

// showRow scrolls row i just into view, also where the page scrolls instead
// of the list.
func (l *List) showRow(i int) {
	top, b := l.rowTop(i), l.body()
	if b.H <= 0 {
		return
	}
	l.nearest(i)
	if s := l.Pin; s != nil {
		s.Reveal(b.Y+top-l.offset-l.headH(), b.Y+top-l.offset+l.rowHOf(l.order[i]))
	}
}

// marks reports whether the row stands out as the one the details are about.
func (l *List) marks(key string) bool { return key == l.Selected && !l.NoMark }

// ShowPicked brings a row that was picked because the last one is gone into
// view, at the next layout (asShowPicked).
func (l *List) ShowPicked() { l.reveal = l.PickedAnew != "" }

// ShowKey scrolls a row just into view, where it stands in the list.
func (l *List) ShowKey(key string) {
	for i, k := range l.Order() {
		if k == key && key != "" {
			l.showRow(i)
			return
		}
	}
}

// nearest scrolls row i just into view (scrollIntoView block:'nearest').
func (l *List) nearest(i int) {
	top, h, b := l.rowTop(i), l.rowHOf(l.order[i]), l.body()
	if top < l.offset {
		l.offset = top
	} else if top+h > l.offset+b.H {
		l.offset = top + h - b.H
	}
	l.clampOffset()
}

func (l *List) index(key string) int {
	for i, k := range l.order {
		if k == key {
			return i
		}
	}
	return -1
}

func (l *List) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		if l.hdrag {
			th := l.hthumb()
			if track := l.viewW() - th.W; track > 0 {
				l.scrollX = math.Max(0, math.Min(l.hmax(), (e.Pos.X-l.hgrab-l.Bounds.X)/track*l.hmax()))
				x.Invalidate()
			}
			return true
		}
		if l.drag != nil {
			l.setWidth(l.drag.col, l.drag.startW+e.Pos.X-l.drag.startX)
			x.Invalidate()
			return true
		}
		if g := l.gripAt(e.Pos); g >= 0 {
			l.Cursor = CursorResizeEW
		} else {
			l.Cursor = CursorArrow
		}
		if h := l.rowAt(e.Pos); h != l.hoverRow {
			l.hoverRow = h
			x.Invalidate()
		}
	case MouseLeave:
		l.hoverRow = -1
		x.Invalidate()
	case MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		if hm := l.hmax(); hm > 0 && (e.Shift() || e.Pos.Y >= l.Bounds.Bottom()-listScrollW) {
			l.scrollX = math.Max(0, math.Min(hm, l.scrollX-e.Wheel*WheelLine))
			x.Invalidate()
			return true
		}
		if l.maxOffset() <= 0 {
			return false // nothing to scroll here: the screen may scroll
		}
		was := l.offset
		l.offset -= e.Wheel * WheelLine
		l.clampOffset()
		x.Invalidate()
		return l.offset != was // at its end the area around it scrolls
	case MouseDown:
		x.Focus(l)
		l.pressedSpot(e.Pos)
		if th := l.hthumb(); !th.Empty() && e.Button == ButtonLeft && e.Pos.Y >= th.Y-2 {
			if th.Inset(Insets{Top: -2}).Contains(e.Pos) {
				l.hdrag, l.hgrab = true, e.Pos.X-th.X
			} else {
				// A press on the track pages toward it.
				step := l.viewW() * 0.9
				if e.Pos.X < th.X {
					step = -step
				}
				l.scrollX = math.Max(0, math.Min(l.hmax(), l.scrollX+step))
				x.Invalidate()
				return true
			}
			x.Capture(l)
			return true
		}
		if e.Button == ButtonLeft {
			if g := l.gripAt(e.Pos); g >= 0 && e.Clicks >= 2 {
				// Double-click: the column takes its own width (.tc-grip).
				if w := l.fitWidth(x, g); w > 0 {
					l.setWidth(g, w)
					l.saveWidths()
					x.Invalidate()
				}
				// The release that ends the double-click must not sort by
				// the heading now under the pointer.
				l.eatUp = true
				return true
			}
			if g := l.gripAt(e.Pos); g >= 0 {
				l.drag = &listDrag{col: g, startX: e.Pos.X, startW: l.colRects()[g].W}
				x.Capture(l)
				return true
			}
		}
		return true
	case MouseUp:
		if l.eatUp {
			l.eatUp = false
			return true
		}
		if l.hdrag {
			l.hdrag = false
			return true
		}
		if th := l.hthumb(); !th.Empty() && e.Pos.Y >= th.Y-2 {
			return true
		}
		if l.drag != nil {
			l.drag = nil
			l.saveWidths()
			return true
		}
		l.click(x, e)
		return true
	case KeyDown:
		return l.key(x, e)
	}
	return false
}

func (l *List) click(x *Ctx, e *Event) {
	p := e.Pos
	if p.Y < l.headY()+l.headH() {
		if l.Checks && p.X < l.Bounds.X-l.scrollX+l.checkW() {
			all := !l.allChecked()
			for _, k := range l.order {
				if !IsGroupRow(k) {
					l.Checked[k] = all
				}
			}
			if l.OnChecked != nil {
				l.OnChecked()
			}
			x.Invalidate()
			return
		}
		if e.Button != ButtonLeft {
			return
		}
		for i, r := range l.colRects() {
			col := l.Columns[i]
			if r.Contains(p) && !col.Hidden && !col.NoSort && col.Title != "" {
				l.sortBy(col)
				l.Order()
				x.Invalidate()
				return
			}
		}
		return
	}
	i := l.rowAt(p)
	if i < 0 {
		return
	}
	key := l.order[i]
	if IsGroupRow(key) {
		if e.Button == ButtonRight && l.OnGroupContext != nil {
			l.OnGroupContext(strings.TrimPrefix(key, groupPrefix), p)
		}
		return
	}
	if l.Checks && p.X < l.Bounds.X-l.scrollX+l.checkW() && e.Button == ButtonLeft {
		l.Checked[key] = !l.Checked[key]
		if l.OnChecked != nil {
			l.OnChecked()
		}
		x.Invalidate()
		return
	}
	if e.Button == ButtonLeft {
		cols := l.colRects()
		y := l.body().Y + l.rowTop(i) - l.offset
		for ci, col := range l.Columns {
			cell := Rect{cols[ci].X, y, cols[ci].W, l.rowHOf(key)}
			if col.Click != nil && !col.Hidden && cell.Contains(p) && col.Click(key, p, cell.Inset(l.cellPad())) {
				x.Invalidate()
				return
			}
		}
	}
	l.Select(key)
	switch {
	case e.Button == ButtonRight:
		l.context(x, key, p)
	case e.Button == ButtonLeft && e.Clicks >= 2 && l.OnOpen != nil:
		l.OnOpen(key)
	}
	x.Invalidate()
}

// context opens the row's right-click menu: the screen's own, or Copy row
// (the page's ctxPlainRow).
func (l *List) context(x *Ctx, key string, p Point) {
	if l.OnContext != nil {
		l.OnContext(key, p)
		return
	}
	OpenCopyRow(x, p, l.RowText(key))
}

// RowText is the row's shown cells, tab-separated (ctxRowText).
func (l *List) RowText(key string) string {
	var out []string
	for _, c := range l.Columns {
		if c.Hidden || c.Text == nil {
			continue
		}
		if s := strings.Join(strings.Fields(c.Text(key)), " "); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\t")
}

func (l *List) key(x *Ctx, e *Event) bool {
	if len(l.order) == 0 {
		return false
	}
	switch e.Key {
	case KeyTab:
		return !e.Ctrl() && l.tabKey(x, !e.Shift())
	case KeyEnter, KeySpace:
		if l.pressSpot(x) {
			return true
		}
		if k := l.spotKey; k != "" && x.UI != nil && x.UI.focus == Widget(l) {
			// The button went away since: its row has the keyboard, and the
			// press starts nothing (rule 641).
			l.toSpot(nil)
			if l.index(k) >= 0 {
				l.Select(k)
			}
			x.Invalidate()
			return true
		}
	case KeyArrowDown, KeyArrowUp, KeyPageDown, KeyPageUp, KeyHome, KeyEnd:
		l.toSpot(nil)
	}
	i := l.index(l.Selected)
	if isMenuKey(e) {
		if i < 0 {
			return false
		}
		y := l.body().Y + l.rowTop(i) - l.offset
		l.context(x, l.Selected, Point{X: l.Bounds.X + 24, Y: y + l.rowHOf(l.Selected) + 2})
		return true
	}
	page := int(math.Max(1, l.body().H/l.RowH-1))
	switch e.Key {
	case KeyArrowDown:
		i++
	case KeyArrowUp:
		i--
	case KeyPageDown:
		i += page
	case KeyPageUp:
		i -= page
	case KeyHome:
		i = 0
	case KeyEnd:
		i = len(l.order) - 1
	case KeyEnter:
		if l.Selected != "" && l.OnEnter != nil {
			l.OnEnter(l.Selected)
		} else if l.Selected != "" && l.OnOpen != nil {
			l.OnOpen(l.Selected)
		}
		return true
	case KeySpace:
		if l.Checks && l.Selected != "" {
			l.Checked[l.Selected] = !l.Checked[l.Selected]
			if l.OnChecked != nil {
				l.OnChecked()
			}
			x.Invalidate()
			return true
		}
		return false
	default:
		return false
	}
	if i < 0 {
		i = 0
	}
	if i >= len(l.order) {
		i = len(l.order) - 1
	}
	// Step over heading rows in the direction of travel.
	step := 1
	if e.Key == KeyArrowUp || e.Key == KeyPageUp || e.Key == KeyEnd {
		step = -1
	}
	for i >= 0 && i < len(l.order) && IsGroupRow(l.order[i]) {
		i += step
	}
	if i < 0 || i >= len(l.order) {
		return true
	}
	l.Select(l.order[i])
	x.Invalidate()
	return true
}

// naturalLess orders "Wave 2" before "Wave 10", as the page's column sort does.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		ad, bd := digitRun(a), digitRun(b)
		if ad > 0 && bd > 0 {
			an, bn := strings.TrimLeft(a[:ad], "0"), strings.TrimLeft(b[:bd], "0")
			if len(an) != len(bn) {
				return len(an) < len(bn)
			}
			if an != bn {
				return an < bn
			}
			a, b = a[ad:], b[bd:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digitRun(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// ColumnRects is where each column's header sits now (hidden ones are 0 wide).
func (l *List) ColumnRects() []Rect { return l.colRects() }

// The empty state's fonts and box (.empty-state: 14x16 padding, 6 px gap,
// max(10.5px, 14*fz) bold title, max(10.5px, 12.5*fz) text, 8 px margin).
func (l *List) emptyFonts(x *Ctx) (Font, Font) {
	return x.Theme.SansFont(x.FzSize(14, 10.5), WeightBold), x.Theme.SansFont(x.FzSize(12.5, 10.5), WeightNormal)
}

func (l *List) emptyLines(x *Ctx, w float64) (title, text []string) {
	tf, bf := l.emptyFonts(x)
	in := math.Max(40, w-16-32)
	return wrapText(x, tf, l.EmptyTitle, in), wrapText(x, bf, l.Empty, in)
}

var listEmptyFont = Font{Family: "Segoe UI", Size: 12.5, Weight: WeightNormal}

const listEmptyLineH = 18

// emptyWrap is the plain empty line in w, at least one line.
func (l *List) emptyWrap(x *Ctx, w float64) []string {
	if math.IsInf(w, 1) {
		return []string{l.Empty}
	}
	if s := wrapText(x, listEmptyFont, l.Empty, math.Max(60, w-24)); len(s) > 0 {
		return s
	}
	return []string{l.Empty}
}

func (l *List) emptyH(x *Ctx, w float64) float64 {
	if x == nil {
		return l.RowH
	}
	if l.EmptyTitle == "" {
		return l.RowH + float64(len(l.emptyWrap(x, w))-1)*listEmptyLineH
	}
	tf, bf := l.emptyFonts(x)
	tl, bl := l.emptyLines(x, w)
	return 8 + 14 + float64(len(tl))*math.Ceil(tf.Size*1.3) + 6 + float64(len(bl))*math.Ceil(bf.Size*1.45) + 14 + 8
}

func (l *List) paintEmptyState(x *Ctx, c Canvas, body Rect) {
	t := x.Theme
	tf, bf := l.emptyFonts(x)
	tl, bl := l.emptyLines(x, body.W)
	box := Rect{body.X + 8, body.Y + 8, body.W - 16, l.emptyH(x, body.W) - 16}
	c.FillRoundRect(box, 10, t.Themed(Hex("#f8fbff"), TwinFill))
	strokeDashedRound(c, box, 10, t.Themed(Hex("#b9c8dc"), TwinFill))
	y := box.Y + 14
	for _, s := range tl {
		lh := math.Ceil(tf.Size * 1.3)
		TextCentered(c, tf, t.Themed(Hex("#1b2942"), TwinText), box.X+16, Rect{box.X, y, box.W, lh}, s)
		y += lh
	}
	y += 6
	for _, s := range bl {
		lh := math.Ceil(bf.Size * 1.45)
		TextCentered(c, bf, t.Themed(Hex("#34465f"), TwinText), box.X+16, Rect{box.X, y, box.W, lh}, s)
		y += lh
	}
}

// ShrinkFloor is how far a column may squeeze the list on a short window:
// its header and up to two rows stay visible (one when it has one), so the
// details pane below it keeps enough room to read and act. least is the
// header and one row.
func (l *List) ShrinkFloor(least bool) float64 {
	n := 2
	if least {
		n = 1
	}
	if l.Rows != nil {
		if k := len(l.Rows()); k < n {
			n = k
		}
	}
	if n < 1 {
		n = 1
	}
	h := l.headH() + math.Max(float64(n)*l.RowH, l.emptyLeast)
	if l.contentW(l.measureW) > l.measureW {
		// The sideways bar sits under the rows, never over the last one.
		// The width being laid out counts, not the one drawn before it.
		h += listScrollW
	}
	if l.Frame > 0 {
		h += 2
	}
	return h
}

// TipAt is the page's .tc-grip title on a column edge in the header, and
// what a cell says about itself: its own words, or all of a cut text.
func (l *List) TipAt(p Point) string {
	if l.gripAt(p) >= 0 {
		return "Drag to resize. Double-click for its own width."
	}
	i := l.rowAt(p)
	if i < 0 || IsGroupRow(l.order[i]) {
		return ""
	}
	key := l.order[i]
	for ci, r := range l.colRects() {
		col := l.Columns[ci]
		if col.Hidden || p.X < r.X || p.X >= r.Right() {
			continue
		}
		if col.Tip != nil {
			cell := Rect{r.X, l.body().Y + l.rowTop(i) - l.offset, r.W, l.rowHOf(key)}
			if t := col.Tip(key, p, cell.Inset(l.cellPad())); t != "" {
				return t
			}
		}
		if l.cut[cellID{key, ci}] {
			return col.Text(key)
		}
		return ""
	}
	return ""
}

// marked is whether a heading keeps room for its sort mark.
func (l *List) marked(col *ListColumn) bool {
	return !col.NoSort && col.Title != "" && (!l.Tight || l.SortKey == col.Key)
}

// headWidth is what column i's heading needs, with the sort arrow.
func (l *List) headWidth(x *Ctx, i int) float64 {
	col := l.Columns[i]
	label, gap := l.headText(col.Title)
	w := x.Measure(l.headFont(), label).W + gap*float64(len([]rune(label))) + 2*l.padX()
	if l.marked(col) {
		w += 14
	}
	return w
}

// fitWidth is column i's own width: its heading (with the sort arrow) or
// its widest cell, whichever is wider. A column that draws its own cells
// measures them with FitW; without it the width stays as it is (0), since
// its Text (for sorting) is not what the cell shows.
func (l *List) fitWidth(x *Ctx, i int) float64 {
	col := l.Columns[i]
	if col.Paint != nil && col.FitW == nil || col.Paint == nil && col.Text == nil {
		return 0
	}
	w := l.headWidth(x, i)
	f := l.rowFont(col)
	for _, k := range l.order {
		cw := 0.0
		if col.FitW != nil {
			cw = col.FitW(x, k)
		} else {
			cw = x.Measure(f, col.Text(k)).W
		}
		w = math.Max(w, cw+2*l.padX())
	}
	return math.Max(col.minW(), math.Ceil(w))
}

// SelectMiddle selects key with its row in the middle of the list, so the
// heading and the rows around it show too (scrollIntoView block:'center').
func (l *List) SelectMiddle(key string) {
	for i, k := range l.Order() {
		if k == key {
			l.middle(i, l.rowHOf(key))
			break
		}
	}
	l.Select(key)
}

// ShowGroup scrolls the group's heading to the middle of the list.
func (l *List) ShowGroup(group string) {
	for i, k := range l.Order() {
		if k == groupPrefix+group {
			l.middle(i, l.groupH())
			return
		}
	}
}

// middle scrolls row i, h high, to the middle of the list; before the list
// has a size, its first layout does.
func (l *List) middle(i int, h float64) {
	if l.body().H <= 0 {
		l.toShow = l.order[i]
		return
	}
	l.offset = l.rowTop(i) - (l.body().H-h)/2
	l.clampOffset()
}
