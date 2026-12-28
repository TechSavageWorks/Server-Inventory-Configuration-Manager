package nativeui

import (
	"math"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// rec is a recording canvas with a fixed-width font (7 px per rune at 12 px).
type rec struct {
	ops   []string
	clips int
}

func (r *rec) FillRect(x Rect, c Color)                   { r.ops = append(r.ops, "rect "+c.String()) }
func (r *rec) FillRoundRect(x Rect, rad float64, c Color) { r.ops = append(r.ops, "round "+c.String()) }
func (r *rec) StrokeRoundRect(x Rect, rad, w float64, c Color) {
	r.ops = append(r.ops, "stroke "+c.String())
}
func (r *rec) Line(a, b Point, w float64, c Color)        { r.ops = append(r.ops, "line") }
func (r *rec) StrokePath(l [][]Point, w float64, c Color) { r.ops = append(r.ops, "path") }
func (r *rec) FillPath(l [][]Point, c Color)              { r.ops = append(r.ops, "fill") }
func (r *rec) Text(f Font, c Color, x, y float64, s string) {
	r.ops = append(r.ops, "text "+s)
}
func (r *rec) MeasureText(f Font, s string) Size {
	return Size{float64(len([]rune(s))) * f.Size * 7 / 12, LineHeight(f)}
}
func (r *rec) PushClip(Rect) { r.clips++ }
func (r *rec) PopClip()      { r.clips-- }

type host struct {
	c       *rec
	clip    string
	timers  int
	cursor  Cursor
	invalid int
}

func (h *host) Invalidate()                        { h.invalid++ }
func (h *host) SetCursor(c Cursor)                 { h.cursor = c }
func (h *host) ClipboardText() (string, bool)      { return h.clip, true }
func (h *host) SetClipboardText(s string) bool     { h.clip = s; return true }
func (h *host) After(time.Duration, func()) func() { h.timers++; return func() {} }
func (h *host) Measurer() Canvas                   { return h.c }
func (h *host) Close()                             {}

func newTestUI(root Widget) (*UI, *host) {
	h := &host{c: &rec{}}
	u := NewUI(Dark, h, root)
	u.Resize(Size{1280, 800})
	return u, h
}

func readIndex(t *testing.T) string {
	b, err := os.ReadFile("../index.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestThemeMatchesTheCSSTokens(t *testing.T) {
	src := readIndex(t)
	start := strings.Index(src, "Stage design (rule 323")
	if start < 0 {
		t.Fatal("Stage design block not found in index.html")
	}
	block := func(prefix string) map[string]string {
		i := strings.Index(src[start:], prefix)
		if i < 0 {
			t.Fatalf("%s not found", prefix)
		}
		i += start
		body := src[i+len(prefix) : i+strings.Index(src[i:], "}")]
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`--([a-z0-9-]+):\s*(#[0-9a-fA-F]+)`).FindAllStringSubmatch(body, -1) {
			out[m[1]] = strings.ToLower(m[2])
		}
		return out
	}
	check := func(name string, tok, css map[string]string) {
		if len(css) != len(tok) {
			t.Errorf("%s: the CSS has %d color tokens, the native theme %d", name, len(css), len(tok))
		}
		for k, v := range tok {
			if want, ok := css[k]; !ok {
				t.Errorf("%s: --%s missing from the CSS", name, k)
			} else if Hex(want) != Hex(v) {
				t.Errorf("%s: --%s is %s in the CSS, %s here", name, k, want, v)
			}
		}
	}
	check("light", StageLightTokens, block(":root {"))
	check("dark", StageDarkTokens, block(`:root[data-theme="dark"] {`))
}

func TestIconTableParsesAndDraws(t *testing.T) {
	if err := LoadIcons([]byte(readIndex(t))); err != nil {
		t.Fatal(err)
	}
	if len(Icons) < 50 {
		t.Fatalf("only %d icons", len(Icons))
	}
	for name, d := range Icons {
		if _, err := ParsePath(d); err != nil {
			t.Errorf("icon %s: %v", name, err)
		}
	}
	c := &rec{}
	Icon(c, "servers", Rect{0, 0, 14, 14}, Dark.Text)
	if len(c.ops) == 0 {
		t.Fatal("the servers icon drew nothing")
	}
}

func TestPathArcsAndCurves(t *testing.T) {
	lines, err := ParsePath("M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0 M12 7v5l3 2 C1 2 3 4 5 6 Q7 8 9 10 Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) < 2 {
		t.Fatalf("got %d subpaths", len(lines))
	}
}

func TestColorMixMatchesCSS(t *testing.T) {
	// color-mix(in srgb, #ff0000 25%, #0000ff)
	if got := Mix(Hex("#ff0000"), 0.25, Hex("#0000ff")); got != Hex("#4000bf") {
		t.Fatalf("got %s", got)
	}
	if got := Mix(Hex("#6eabff"), 0.13, Transparent); got.A != 33 || got.R != 0x6e {
		t.Fatalf("got %s", got)
	}
}

func TestBoxGrowsJustifiesAndShrinks(t *testing.T) {
	a := &Fixed{Node: Node{FixedW: 100, FixedH: 20}}
	b := &Fixed{Node: Node{FixedW: 50, FixedH: 30}}
	g := Spacer()
	row := HBox(10, a, g, b)
	u, _ := newTestUI(row)
	u.Layout()
	if a.Bounds.X != 0 || b.Bounds.Right() != 1280 {
		t.Fatalf("a %v b %v", a.Bounds, b.Bounds)
	}
	if a.Bounds.Y != 390 { // centered in 800
		t.Fatalf("a not centered: %v", a.Bounds)
	}
	col := &Box{Node: Node{Children: []Widget{&Fixed{Node: Node{FixedW: 10, FixedH: 10}}}}, Axis: AxisColumn, Justify: AlignEnd, Style: Style{Padding: Uniform(20)}}
	u2, _ := newTestUI(col)
	u2.Layout()
	if got := col.Children[0].Base().Bounds; got.Bottom() != 780 || got.W != 1240 {
		t.Fatalf("column child %v", got)
	}
}

func TestButtonClickFocusAndKeyboard(t *testing.T) {
	clicks := 0
	b1 := NewButton("First", "", BtnPrimary, func() { clicks++ })
	b2 := NewButton("Second", "", BtnDefault, func() { clicks += 10 })
	u, h := newTestUI(HBox(8, b1, b2))
	u.Layout()
	p := Point{b1.Bounds.X + 5, b1.Bounds.Y + 5}
	u.Dispatch(&Event{Kind: MouseMove, Pos: p})
	if h.cursor != CursorHand {
		t.Fatalf("cursor %v", h.cursor)
	}
	u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft, Clicks: 1})
	u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	if clicks != 1 || u.Focus() != b1 {
		t.Fatalf("clicks %d focus %v", clicks, u.Focus())
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
	if u.Focus() != b2 {
		t.Fatal("Tab did not move to the second button")
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnter})
	if clicks != 11 {
		t.Fatalf("Enter: clicks %d", clicks)
	}
	// A press inside and a release outside is not a click.
	u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft, Clicks: 1})
	u.Dispatch(&Event{Kind: MouseUp, Pos: Point{1000, 700}, Button: ButtonLeft})
	if clicks != 11 {
		t.Fatal("a release outside clicked")
	}
	c := &rec{}
	u.Paint(c)
	if c.clips != 0 {
		t.Fatalf("unbalanced clips: %d", c.clips)
	}
}

func TestTextFieldEditing(t *testing.T) {
	changes := 0
	f := NewTextField("Hostname or IP address", nil)
	f.OnChange = func(string) { changes++ }
	u, h := newTestUI(VBox(0, f))
	u.Layout()
	u.SetFocus(f)
	for _, r := range "192.0.2.1" {
		u.Dispatch(&Event{Kind: Char, Rune: r})
	}
	if f.Value != "192.0.2.1" || changes != 9 {
		t.Fatalf("value %q changes %d", f.Value, changes)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyBack, Mods: ModCtrl})
	if f.Value != "192.0.2." {
		t.Fatalf("Ctrl+Backspace: %q", f.Value)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyA, Mods: ModCtrl})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyC, Mods: ModCtrl})
	if h.clip != "192.0.2." {
		t.Fatalf("copy: %q", h.clip)
	}
	h.clip = "line1\nline2"
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyV, Mods: ModCtrl})
	if f.Value != "line1 line2" {
		t.Fatalf("paste: %q", f.Value)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyZ, Mods: ModCtrl})
	if f.Value != "192.0.2." {
		t.Fatalf("undo: %q", f.Value)
	}
}

func TestMenuOpensChoosesAndDismisses(t *testing.T) {
	chosen := ""
	var sel *Select
	sel = NewSelect([]Option{{Value: "a", Text: "Alpha"}, {Value: "b", Text: "Beta"}}, "a", func(v string) { chosen = v })
	u, _ := newTestUI(VBox(0, sel))
	u.Layout()
	u.SetFocus(sel)
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyArrowDown, Mods: ModAlt})
	if len(u.Overlays()) != 1 {
		t.Fatal("Alt+Down did not open the list")
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyArrowDown})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnter})
	if chosen != "b" || len(u.Overlays()) != 0 {
		t.Fatalf("chosen %q overlays %d", chosen, len(u.Overlays()))
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyArrowDown, Mods: ModAlt})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEscape})
	if len(u.Overlays()) != 0 || u.Focus() != sel {
		t.Fatal("Escape did not close the list and return focus")
	}
}

func TestDialogStaysOpenWhenADragEndsOutside(t *testing.T) {
	closed := 0
	field := NewTextField("", nil)
	d := NewDialog("Edit", field, NewButton("Cancel", "", BtnDefault, nil))
	d.OnClose = func() { closed++ }
	u, _ := newTestUI(VBox(0))
	d.Show(&u.Ctx)
	u.Layout()
	in := Point{field.Bounds.X + 3, field.Bounds.Y + 3}
	u.Dispatch(&Event{Kind: MouseDown, Pos: in, Button: ButtonLeft, Clicks: 1})
	u.Dispatch(&Event{Kind: MouseUp, Pos: Point{5, 5}, Button: ButtonLeft})
	if closed != 0 || len(u.Overlays()) != 1 {
		t.Fatal("a drag that ended outside closed the dialog")
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEscape})
	if closed != 1 || len(u.Overlays()) != 0 {
		t.Fatal("Escape did not close the dialog")
	}
}

func TestTableIsVirtualized(t *testing.T) {
	cells := 0
	tbl := NewTable([]Column{{Title: "Address", Mono: true}, {Title: "Time", Width: 80, Right: true}},
		func() int { return 1_000_000 }, func(r, c int) string { cells++; return "192.0.2.1" })
	u, _ := newTestUI(VBox(0, tbl))
	u.Layout()
	u.SetFocus(tbl)
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnd})
	if tbl.Selected != 999_999 {
		t.Fatalf("End selected %d", tbl.Selected)
	}
	u.Paint(&rec{})
	if cells > 100 {
		t.Fatalf("painted %d cells for one screen", cells)
	}
}

func TestTextAreaEditsLinesAndSubmits(t *testing.T) {
	submitted := 0
	a := NewTextArea("", nil)
	a.Mono = true
	a.OnSubmit = func() { submitted++ }
	u, h := newTestUI(VBox(0, a))
	a.SetValue("show run\r\nshow ver")
	u.Layout()
	u.SetFocus(a)
	if a.Value != "show run\nshow ver" || a.caret != len([]rune(a.Value)) {
		t.Fatalf("value %q caret %d", a.Value, a.caret)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnter})
	for _, r := range "exit" {
		u.Dispatch(&Event{Kind: Char, Rune: r})
	}
	if a.Value != "show run\nshow ver\nexit" {
		t.Fatalf("typed %q", a.Value)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyArrowUp})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyHome})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnd, Mods: ModShift})
	if a.Selected() != "show ver" {
		t.Fatalf("selected %q", a.Selected())
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyC, Mods: ModCtrl})
	if h.clip != "show ver" {
		t.Fatalf("copied %q", h.clip)
	}
	h.clip = "a\r\nb"
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyV, Mods: ModCtrl})
	if a.Value != "show run\na\nb\nexit" {
		t.Fatalf("paste %q", a.Value)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyZ, Mods: ModCtrl})
	if a.Value != "show run\nshow ver\nexit" {
		t.Fatalf("undo %q", a.Value)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnter, Mods: ModCtrl})
	if submitted != 1 || strings.Count(a.Value, "\n") != 2 {
		t.Fatal("Ctrl+Enter")
	}
}

func TestTextAreaWrapsAndScrolls(t *testing.T) {
	a := NewTextArea("", nil)
	a.Rows = 3
	u, _ := newTestUI(VBox(0))
	a.SetValue(strings.Repeat("word ", 200))
	a.Layout(&u.Ctx, Rect{0, 0, 200, 80})
	if len(a.rows) < 20 {
		t.Fatalf("only %d rows", len(a.rows))
	}
	for _, r := range a.rows[:len(a.rows)-1] {
		if a.runes[r.end-1] != ' ' {
			t.Fatal("broke mid-word")
		}
	}
	if a.offset <= 0 {
		t.Fatal("did not scroll to the caret at the end")
	}
	c := &rec{}
	a.Paint(&u.Ctx, c)
	if c.clips != 0 {
		t.Fatal("unbalanced clips")
	}
}

type fill struct{ Fixed }

func (f *fill) Measure(_ *Ctx, avail Size) Size { return avail }

func TestRowNeverLaysOutNaNForChildrenThatFill(t *testing.T) {
	side := &Fixed{Node: Node{FixedW: 218, FixedH: 10}}
	f := &fill{}
	f.Grow = 1
	u, _ := newTestUI(&Box{Node: Node{Children: []Widget{side, f}}, Axis: AxisRow})
	u.Layout()
	if b := f.Bounds; math.IsNaN(b.W) || b.X != 218 || b.W != 1280-218 {
		t.Fatalf("fill at %v", b)
	}
}

type layered struct {
	rec
	stack []float64
}

func (l *layered) PushOpacity(a float64) { l.stack = append(l.stack, a) }
func (l *layered) PopOpacity()           { l.stack = l.stack[:len(l.stack)-1] }

func TestWithOpacityUsesTheLayerWhenThereIsOne(t *testing.T) {
	l := &layered{}
	seen := 0.0
	WithOpacity(l, 0.6, func() { seen = l.stack[len(l.stack)-1] })
	if seen != 0.6 || len(l.stack) != 0 {
		t.Fatalf("seen %v stack %v", seen, l.stack)
	}
	ran := false
	WithOpacity(&rec{}, 0.6, func() { ran = true })
	if !ran {
		t.Fatal("no fallback")
	}
}

// A wrapping label beside other widgets in a row gets the width the row
// leaves it and is as tall as its lines there, in Measure and in Layout
// (owner reports on 1.21.117: the What's new bullets ran past the panel and
// the Timestamps preview was cut off below wrapped text).
func TestRowWrapsLabelInTheWidthLeft(t *testing.T) {
	text := &Label{Text: strings.Repeat("word ", 40), Size: 12, Wrap: true}
	dot := Text("•", 12, WeightNormal, ToneText)
	fixed := &Fixed{Node: Node{FixedW: 100, FixedH: 10}}
	row := HBox(8, dot, text, fixed)
	row.Align = AlignStart
	col := VBox(0, row, Text("below", 12, WeightNormal, ToneText))
	col.Align = AlignStretch
	u, _ := newTestUI(col)
	u.Resize(Size{W: 400, H: 600})
	x := &u.Ctx
	if text.Bounds.Right() > fixed.Bounds.X {
		t.Fatalf("label %v runs into %v", text.Bounds, fixed.Bounds)
	}
	if fixed.Bounds.W != 100 || fixed.Bounds.Right() > 400.5 {
		t.Fatalf("fixed child %v", fixed.Bounds)
	}
	lines := len(text.lines)
	if lines < 2 || text.Bounds.H < LineHeight(text.font(x))*float64(lines)-0.5 {
		t.Fatalf("label %v holds %d lines", text.Bounds, lines)
	}
	if h := MeasureOf(x, row, Size{W: 400, H: math.Inf(1)}).H; h < text.Bounds.H-0.5 {
		t.Fatalf("row measures %v, label needs %v", h, text.Bounds.H)
	}
	if below := col.Children[1].Base().Bounds; below.Y < text.Bounds.Bottom()-0.5 {
		t.Fatalf("next widget at %v overlaps the label ending at %v", below.Y, text.Bounds.Bottom())
	}
}

func TestTextAreaClearButton(t *testing.T) {
	changes := []string{}
	a := NewTextArea("", func(v string) { changes = append(changes, v) })
	u, _ := newTestUI(VBox(0, a))
	a.SetValue("10.0.0.0/24")
	u.Layout()
	x := &u.Ctx
	r := a.clearRect(x)
	if r.W != 22 || r.Right() > a.Bounds.Right() || r.Y != a.Bounds.Y+4 {
		t.Fatalf("clear rect %+v in %+v", r, a.Bounds)
	}
	if a.inner().Right() > r.X {
		t.Fatal("text runs under the Clear button")
	}
	u.Dispatch(&Event{Kind: MouseDown, Button: ButtonLeft, Pos: Point{r.X + 11, r.Y + 11}})
	if a.Value != "" || len(changes) != 1 || changes[0] != "" {
		t.Fatalf("value %q changes %q", a.Value, changes)
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyZ, Mods: ModCtrl})
	if a.Value != "10.0.0.0/24" {
		t.Fatalf("undo %q", a.Value)
	}
	a.ReadOnly = true
	if a.showClear() {
		t.Fatal("read-only area shows Clear")
	}
}

func TestWrapRowPushesSpacedItemToTheEnd(t *testing.T) {
	a := &Fixed{Node: Node{FixedW: 100, FixedH: 20}}
	b := &Fixed{Node: Node{FixedW: 300, FixedH: 30}}
	c := &Fixed{Node: Node{FixedW: 120, FixedH: 27}}
	row := &Box{Node: Node{Children: []Widget{a, b, Spacer(), c}}, Axis: AxisRow, Gap: 8, RowGap: 4, Wrap: true, Align: AlignCenter}
	u, _ := newTestUI(VBox(0, row))
	u.Resize(Size{1000, 400})
	u.Layout()
	if c.Bounds.Right() != 1000 || c.Bounds.Y != 1.5 || a.Bounds.Y != 5 {
		t.Fatalf("wide: a %+v c %+v", a.Bounds, c.Bounds)
	}
	u.Resize(Size{500, 400})
	u.Layout()
	if c.Bounds.Y != 34 || c.Bounds.Right() != 500 {
		t.Fatalf("narrow: c %+v", c.Bounds)
	}
}

func TestWrappedEndAlignmentUsesEachLinesHeight(t *testing.T) {
	first := &Fixed{Node: Node{FixedW: 100, FixedH: 36}}
	field := &Fixed{Node: Node{FixedW: 120, FixedH: 52}}
	link := &Fixed{Node: Node{FixedW: 180, FixedH: 18}}
	row := HBox(14, first, field, link)
	row.Wrap, row.Align = true, AlignEnd
	u, _ := newTestUI(row)
	u.Resize(Size{480, 120})
	if first.Bounds.Bottom() != field.Bounds.Bottom() || link.Bounds.Bottom() != field.Bounds.Bottom() {
		t.Fatalf("controls do not share the row end: %v %v %v", first.Bounds, field.Bounds, link.Bounds)
	}
	u.Resize(Size{300, 120})
	if first.Bounds.Bottom() != field.Bounds.Bottom() || link.Bounds.Y < field.Bounds.Bottom() {
		t.Fatalf("wrapped controls use another line's height: %v %v %v", first.Bounds, field.Bounds, link.Bounds)
	}
}

func TestScrollbarPaintRespondsToThumbHover(t *testing.T) {
	scroll := NewScroll(&Fixed{Node: Node{FixedH: 500}})
	u, _ := newTestUI(scroll)
	u.Resize(Size{300, 120})
	for _, theme := range []Theme{Light, Dark} {
		u.SetTheme(theme)
		thumb := scroll.thumb()
		for _, item := range []struct {
			point Point
			color Color
		}{{Point{2, 2}, theme.ScrollThumb(false)}, {Point{thumb.X + thumb.W/2, thumb.Y + thumb.H/2}, theme.ScrollThumb(true)}} {
			u.Dispatch(&Event{Kind: MouseMove, Pos: item.point})
			drawn := &rec{}
			scroll.Paint(&u.Ctx, drawn)
			if len(drawn.ops) == 0 || drawn.ops[len(drawn.ops)-1] != "round "+item.color.String() {
				t.Fatalf("scrollbar at %v painted %v", item.point, drawn.ops)
			}
		}
	}
}

func TestPassiveNoticeKeepsWindowShortcutsAndRespectsDialogs(t *testing.T) {
	u, _ := newTestUI(&Box{})
	calls := 0
	u.Shortcut = func(*Ctx, *Event) bool { calls++; return true }
	key := func() { u.Dispatch(&Event{Kind: KeyDown, Key: KeyF1}) }
	notice := func() func() {
		return u.Open(&Overlay{Widget: &Box{}, PassShortcuts: true})
	}
	closeNotice := notice()
	key()
	closeNotice()
	if calls != 1 {
		t.Fatal("a passive notice blocked the shortcut")
	}
	for _, modal := range []bool{false, true} {
		closePopup := u.Open(&Overlay{Widget: &Box{}, Modal: modal})
		closeNotice := notice()
		key()
		closeNotice()
		closePopup()
		if calls != 1 {
			t.Fatalf("a notice over a popup allowed a global shortcut (modal=%v)", modal)
		}
	}
}

// A row that wraps still follows Justify on each line, as justify-content
// does with flex-wrap.
func TestWrapRowJustify(t *testing.T) {
	for _, c := range []struct {
		j    Align
		x, y float64
	}{{AlignStart, 0, 0}, {AlignCenter, 15, 40}, {AlignEnd, 30, 80}} {
		kid := func() *Fixed { return &Fixed{Node: Node{FixedW: 40, FixedH: 10}} }
		a, b, d := kid(), kid(), kid()
		row := &Box{Node: Node{Children: []Widget{a, b, d}}, Axis: AxisRow, Gap: 10, Wrap: true, Justify: c.j}
		u, _ := newTestUI(row)
		row.Layout(&u.Ctx, Rect{W: 120, H: 60})
		if a.Bounds.X != c.x || d.Bounds.X != c.y {
			t.Fatalf("justify %v: first line at %v, second at %v", c.j, a.Bounds.X, d.Bounds.X)
		}
	}
}
