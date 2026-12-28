package nativeui

import (
	"math"
)

// Tree is the inventory tree of Discovery (.vm-inv-tree, used by Directory
// and Exchange's Directory view and Virtualization Platforms' inventory):
// one row per shown node, indented 14 px a level, with the twisty, the
// kind's icon in its color, the label, a count or short note at the right
// and an amber dot for a node that needs a look. Rows are virtualized; the
// owner flattens the open nodes into Rows. Clicking the twisty or double
// clicking a row opens or closes it; clicking selects it. Arrow keys move,
// Right opens and Left closes or goes to the parent, as the page's tree.
type Tree struct {
	Node
	// Rows returns the shown rows, already flattened in order.
	Rows func() []TreeRow
	// Selected is the selected row's ID.
	Selected string
	// Empty is shown when there are no rows.
	Empty string

	OnSelect func(id string)
	OnToggle func(id string)
	// OnMore runs for a "Show N more" row (TreeRow.More).
	OnMore func(id string)
	// OnNote runs for a click on a note row (Could not read: retry).
	OnNote func(id string)
	// OnContext opens the right-click menu for id at p.
	OnContext func(id string, p Point)

	offset float64
	hover  int
	rows   []TreeRow
	lineH  float64
}

// TreeRow is one shown node.
type TreeRow struct {
	ID    string
	Level int
	Label string
	// Icon is the vmIconPaths kind ("domain", "ou", "vm"); "" draws none.
	Icon string
	// Right is the count or short note at the right of the row.
	Right   string
	HasKids bool
	Open    bool
	// Off dims the icon (a disabled account or a powered-off VM).
	Off bool
	// Warn draws the amber review dot; Dot overrides its color class
	// (ready, review, blocked, skip).
	Warn bool
	Dot  string
	// Note is a line without an icon (Reading…, Could not read) that
	// can't be selected; More is a "Show N more" link row (.vm-inv-more).
	Note bool
	More bool
	// Tooltip is the row's full text.
	Tooltip string
	// Roles are the detected server roles drawn as short badges after
	// the label (roleBadges beside .vm-inv-label).
	Roles []string
}

// rowH is a row's height (min-height 25*fz, never under a line of its text).
func (t *Tree) rowH() float64 {
	if t.lineH > 0 {
		return t.lineH
	}
	return 20.5
}

func (t *Tree) measureRow(x *Ctx) {
	t.lineH = math.Max(25*x.Fz(), x.FzSize(12.5, 10.5)*1.45)
}

// TreeIconColor is .vm-ico.k-<kind>'s color.
var TreeIconColor = map[string]Color{
	"root": Hex("#1b2942"), "datacenter": Hex("#475a75"), "cluster": Hex("#6a4fc2"), "host": Hex("#36506f"), "vm": Hex("#2f6fd6"),
	"template": Hex("#64748b"), "datastore": Hex("#a8620d"), "network": Hex("#0f7f62"), "switch": Hex("#0f7f62"), "folder": Hex("#a07a20"),
	"license": Hex("#8a6100"), "domain": Hex("#1b2942"), "exorg": Hex("#1b2942"), "tenant": Hex("#1b2942"), "ou": Hex("#a07a20"),
	"container": Hex("#a07a20"), "user": Hex("#2f6fd6"), "contact": Hex("#2f6fd6"), "msa": Hex("#2f6fd6"), "admin": Hex("#2f6fd6"),
	"group": Hex("#6a4fc2"), "computer": Hex("#36506f"), "dc": Hex("#36506f"), "exserver": Hex("#36506f"), "gpo": Hex("#0e7490"),
	"link": Hex("#0e7490"), "site": Hex("#0f7f62"), "subnet": Hex("#0f7f62"), "sitelink": Hex("#0f7f62"), "zone": Hex("#0f7f62"),
	"trust": Hex("#0f7f62"), "database": Hex("#a8620d"), "dag": Hex("#a8620d"), "mailbox": Hex("#475a75"), "connector": Hex("#475a75"),
	"accepted": Hex("#475a75"),
}

var treeDot = map[string]Color{"ready": Hex("#1f9d55"), "review": Hex("#d9a33b"), "blocked": Hex("#d14343"), "skip": Hex("#94a3b8")}

// NewTree makes a tree.
func NewTree(rows func() []TreeRow) *Tree {
	t := &Tree{Rows: rows, hover: -1}
	t.Focusable, t.Grow = true, 1
	return t
}

// Refresh reads the rows again (after the owner changed them).
func (t *Tree) Refresh() {
	if t.Rows != nil {
		t.rows = t.Rows()
	} else {
		t.rows = nil
	}
	t.clamp()
}

func (t *Tree) Measure(_ *Ctx, avail Size) Size {
	h := avail.H
	if math.IsInf(h, 1) {
		h = 300
	}
	return Size{avail.W, h}
}

// NaturalH is the height that shows every row.
func (t *Tree) NaturalH(x *Ctx) float64 {
	t.measureRow(x)
	t.Refresh()
	return float64(len(t.rows))*t.rowH() + 8
}

func (t *Tree) Layout(x *Ctx, r Rect) {
	t.Bounds = r
	t.measureRow(x)
	t.Refresh()
}

func (t *Tree) maxOffset() float64 {
	return math.Max(0, float64(len(t.rows))*t.rowH()+8-t.Bounds.H)
}

func (t *Tree) clamp() { t.offset = math.Max(0, math.Min(t.offset, t.maxOffset())) }

func (t *Tree) Paint(x *Ctx, c Canvas) {
	th := x.Theme
	r := t.Bounds
	c.PushClip(r)
	f := Font{Family: "Segoe UI", Size: x.FzSize(12.5, 10.5), Weight: WeightNormal}
	fs := Font{Family: "Segoe UI", Size: x.FzSize(12.5, 10.5), Weight: WeightSemibold}
	cf := Font{Family: "Segoe UI", Size: x.FzSize(11, 10.5), Weight: WeightNormal}
	first := int(t.offset / t.rowH())
	for i := first; i < len(t.rows); i++ {
		y := r.Y + float64(i)*t.rowH() - t.offset
		if y > r.Bottom() {
			break
		}
		n := t.rows[i]
		row := Rect{r.X, y, r.W, t.rowH()}
		sel := n.ID == t.Selected && !n.Note && !n.More
		switch {
		case sel:
			c.FillRect(row, th.Themed(Hex("#d6e4fb"), TwinFill))
			c.FillRect(Rect{row.X, row.Y, 3, row.H}, th.Primary)
		case i == t.hover && !n.Note:
			c.FillRect(row, th.Themed(Hex("#e7eef9"), TwinFill))
		}
		ink := th.Themed(Hex("#23334b"), TwinText)
		font := f
		if sel {
			ink, font = th.Themed(Hex("#0f2a5c"), TwinText), fs
		}
		px := row.X + 4 + float64(max(n.Level-1, 0))*14
		if n.More {
			// .vm-inv-more: a link at 34 px whatever the level.
			mf := Font{Family: "Segoe UI", Size: x.FzSize(12, 10.5), Weight: WeightNormal}
			TextCentered(c, mf, th.Primary, row.X+34, row, TextFits(c, mf, n.Label, row.W-44))
			continue
		}
		// Twisty: a 5 px wide triangle, turned down when open.
		if n.HasKids {
			tc := th.Themed(Hex("#596b80"), TwinText)
			cx, cy := px+7, row.Y+row.H/2
			if n.Open {
				c.FillPath([][]Point{{{cx - 4, cy - 2.5}, {cx + 4, cy - 2.5}, {cx, cy + 2.5}}}, tc)
			} else {
				c.FillPath([][]Point{{{cx - 2.5, cy - 4}, {cx + 2.5, cy}, {cx - 2.5, cy + 4}}}, tc)
			}
		}
		px += 14 + 5*x.Sp()
		if n.Icon != "" && !n.Note {
			col, ok := TreeIconColor[n.Icon]
			if !ok {
				col = Hex("#2f6fd6")
			}
			col = th.Themed(col, TwinText)
			if n.Off {
				col = col.WithAlpha(0.5)
			}
			name := "vm:" + n.Icon
			if _, ok := Icons[name]; !ok {
				name = "vm:vm"
			}
			if d, ok := Icons[name]; ok {
				DrawIcon(c, d, Rect{px, row.Y + (row.H-16)/2, 16, 16}, col, 1.3)
			}
			px += 16 + 5*x.Sp()
		}
		end := row.Right() - 8*x.Sp()
		if n.Warn || n.Dot != "" {
			dc := treeDot["review"]
			if n.Dot != "" {
				dc = treeDot[n.Dot]
			}
			c.FillRoundRect(Rect{end - 8, row.Y + (row.H-8)/2, 8, 8}, 4, dc)
			end -= 8 + 4
		}
		if n.Right != "" {
			rt := TextFits(c, cf, n.Right, math.Max(30, (end-px)/2))
			w := c.MeasureText(cf, rt).W
			TextCentered(c, cf, th.Themed(Hex("#6b7c91"), TwinText), end-w, row, rt)
			end -= w + 6
		}
		var chips []*Chip
		cw := 0.0
		for _, role := range n.Roles {
			ch := NewRoleBadge(role, false)
			chips = append(chips, ch)
			cw += ch.Measure(x, Size{}).W + 3
		}
		if cw > 0 && end-px-cw-4 < 40 {
			chips, cw = nil, 0
		}
		if cw > 0 {
			cw += 4 - 3
		}
		label := TextFits(c, font, n.Label, end-px-cw)
		TextCentered(c, font, ink, px, row, label)
		cx := px + c.MeasureText(font, label).W + 4
		for _, ch := range chips {
			sz := ch.Measure(x, Size{})
			ch.Layout(x, Rect{cx, row.Y + (row.H-sz.H)/2, sz.W, sz.H})
			ch.Paint(x, c)
			cx += sz.W + 3
		}
	}
	if len(t.rows) == 0 && t.Empty != "" {
		col := th.Themed(Hex("#596b80"), TwinText)
		TextCentered(c, cf, col, r.X+34, Rect{r.X, r.Y + 4, r.W, t.rowH()}, TextFits(c, cf, t.Empty, r.W-40))
	}
	if mo := t.maxOffset(); mo > 0 {
		h := math.Max(24, r.H*r.H/(r.H+mo))
		y := r.Y + (r.H-h)*t.offset/mo
		c.FillRoundRect(Rect{r.Right() - 6.5, y + 2, 5, h - 4}, 2.5, th.LineStrong)
	}
	c.PopClip()
	if x.FocusVisible(t) {
		focusRing(c, x, r, 6)
	}
}

func (t *Tree) rowAt(p Point) int {
	if !t.Bounds.Contains(p) {
		return -1
	}
	i := int((p.Y - t.Bounds.Y + t.offset) / t.rowH())
	if i < 0 || i >= len(t.rows) {
		return -1
	}
	return i
}

func (t *Tree) index(id string) int {
	for i, n := range t.rows {
		if n.ID == id {
			return i
		}
	}
	return -1
}

// Reveal scrolls id into view.
func (t *Tree) Reveal(id string) {
	i := t.index(id)
	if i < 0 {
		return
	}
	top := float64(i) * t.rowH()
	if top < t.offset {
		t.offset = top
	} else if top+t.rowH() > t.offset+t.Bounds.H {
		t.offset = top + t.rowH() - t.Bounds.H
	}
	t.clamp()
}

func (t *Tree) pick(x *Ctx, id string) {
	t.Selected = id
	t.Reveal(id)
	if t.OnSelect != nil {
		t.OnSelect(id)
	}
	x.Invalidate()
}

func (t *Tree) toggle(x *Ctx, id string) {
	if t.OnToggle != nil {
		t.OnToggle(id)
	}
	t.Refresh()
	x.Invalidate()
}

func (t *Tree) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		if h := t.rowAt(e.Pos); h != t.hover {
			t.hover = h
			t.Tooltip = ""
			if h >= 0 {
				t.Tooltip = t.rows[h].Tooltip
			}
			x.Invalidate()
		}
	case MouseLeave:
		t.hover = -1
		x.Invalidate()
	case MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		if t.maxOffset() <= 0 {
			return false
		}
		t.offset -= e.Wheel * WheelLine
		t.clamp()
		x.Invalidate()
		return true
	case MouseDown:
		x.Focus(t)
		return true
	case MouseUp:
		i := t.rowAt(e.Pos)
		if i < 0 {
			return true
		}
		n := t.rows[i]
		if n.More {
			if t.OnMore != nil {
				t.OnMore(n.ID)
			}
			t.Refresh()
			x.Invalidate()
			return true
		}
		if n.Note {
			if t.OnNote != nil {
				t.OnNote(n.ID)
			}
			return true
		}
		twisty := t.Bounds.X + 4 + float64(max(n.Level-1, 0))*14
		if e.Button == ButtonLeft && n.HasKids && e.Pos.X >= twisty-2 && e.Pos.X <= twisty+16 {
			t.toggle(x, n.ID)
			return true
		}
		t.pick(x, n.ID)
		switch {
		case e.Button == ButtonRight && t.OnContext != nil:
			t.OnContext(n.ID, e.Pos)
		case e.Button == ButtonLeft && e.Clicks >= 2 && n.HasKids:
			t.toggle(x, n.ID)
		}
		return true
	case KeyDown:
		return t.key(x, e)
	}
	return false
}

func (t *Tree) key(x *Ctx, e *Event) bool {
	if len(t.rows) == 0 {
		return false
	}
	i := t.index(t.Selected)
	n := TreeRow{}
	if i >= 0 {
		n = t.rows[i]
	}
	step := func(from, dir int) {
		for j := from + dir; j >= 0 && j < len(t.rows); j += dir {
			if !t.rows[j].Note && !t.rows[j].More {
				t.pick(x, t.rows[j].ID)
				return
			}
		}
	}
	if isMenuKey(e) {
		if i < 0 || t.OnContext == nil {
			return false
		}
		t.OnContext(n.ID, Point{X: t.Bounds.X + 24, Y: t.Bounds.Y + float64(i+1)*t.rowH() - t.offset + 2})
		return true
	}
	switch e.Key {
	case KeyArrowDown:
		step(i, 1)
	case KeyArrowUp:
		if i < 0 {
			i = len(t.rows)
		}
		step(i, -1)
	case KeyHome:
		step(-1, 1)
	case KeyEnd:
		step(len(t.rows), -1)
	case KeyArrowRight:
		switch {
		case n.HasKids && !n.Open:
			t.toggle(x, n.ID)
		case n.HasKids:
			step(i, 1)
		}
	case KeyArrowLeft:
		if n.HasKids && n.Open {
			t.toggle(x, n.ID)
			return true
		}
		for j := i - 1; j >= 0; j-- {
			if t.rows[j].Level < n.Level && !t.rows[j].Note {
				t.pick(x, t.rows[j].ID)
				break
			}
		}
	case KeyEnter, KeySpace:
		if n.HasKids {
			t.toggle(x, n.ID)
		}
	default:
		return false
	}
	return true
}
