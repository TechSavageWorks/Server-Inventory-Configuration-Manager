package nativeui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// What a screen reader is told about the window: a tree of the controls
// with their names, states and actions, and all other text as it is drawn.
// The host asks for it only while a screen reader (or another program that
// reads windows) is there, so it costs nothing otherwise.

// AccRole is what kind of thing an AccNode is.
type AccRole int

const (
	AccGroup AccRole = iota
	AccWindow
	AccText
	AccButton
	AccLink
	AccCheck
	AccRadio
	AccEdit
	AccCombo
	AccSlider
	AccTabs
	AccTab
	AccList
	AccRow
	AccHeader
	AccTree
	AccTreeRow
	AccMenu
	AccMenuItem
	AccSplit
)

// AccRootKey is the key of the window itself.
const AccRootKey = "window"

// AccNode is one thing in the window.
type AccNode struct {
	// Key names the node; it stays the same while its screen is only
	// drawn again.
	Key               string
	Role              AccRole
	Name, Value, Help string
	Bounds            Rect
	Disabled          bool
	Focusable         bool
	Password          bool
	ReadOnly          bool
	// Tick is a tick box's state and Fold an opening part's.
	Tick, Fold AccState
	// Picks is set for one of several to pick from; Picked is the chosen one.
	Picks, Picked bool
	// Off is set for what is scrolled out of view.
	Off bool
	// Live is a notice that is read out when it appears.
	Live bool
	// Level is a tree row's depth; At and Of its place among its rows.
	Level, At, Of int

	Up   *AccNode
	Kids []*AccNode

	// Act presses it, Pick selects it, Set fills it in and Focus moves the
	// keyboard focus to it; nil where it can't. They run on the window's
	// thread.
	Act, Pick, Focus func()
	// Flip changes Tick where Act does something else.
	Flip func()
	Set  func(string)
}

// AccState is a two-way state, or none.
type AccState int

const (
	AccNone AccState = iota
	AccOff
	AccOn
)

func accState(on bool) AccState {
	if on {
		return AccOn
	}
	return AccOff
}

// AccView is the window as a screen reader finds it.
type AccView struct {
	Root  *AccNode
	Focus *AccNode
	By    map[string]*AccNode
}

// At is the deepest node under p.
func (t *AccView) At(p Point) *AccNode {
	n := t.Root
	for {
		var in *AccNode
		for _, k := range n.Kids { // the last drawn lies on top
			if !k.Off && k.Bounds.Contains(p) {
				in = k
			}
		}
		if in == nil {
			return n
		}
		n = in
	}
}

// Hearing collects the text a canvas draws. A canvas that can be read has
// a Hearing method that returns it, nil while nobody listens.
type Hearing struct {
	layer Widget
	runs  []heardRun
	whole map[string]string
}

type heardRun struct {
	layer Widget
	text  string
	at    Rect
}

// Reset starts a new picture.
func (h *Hearing) Reset() { h.layer, h.runs, h.whole = nil, h.runs[:0], nil }

// Text notes s drawn at r, of which only seen shows.
func (h *Hearing) Text(s string, r, seen Rect) {
	if h.layer == nil || seen.W < 2 || seen.H < r.H/3 || strings.TrimSpace(s) == "" {
		return
	}
	if full := h.whole[s]; full != "" {
		s = full
	}
	h.runs = append(h.runs, heardRun{h.layer, s, seen})
}

type hearer interface{ Hearing() *Hearing }

func hearing(c Canvas) *Hearing {
	if hc, ok := c.(hearer); ok {
		return hc.Hearing()
	}
	return nil
}

// hearCut remembers that short stands for a longer text.
func hearCut(c Canvas, short, full string) {
	if h := hearing(c); h != nil {
		if h.whole == nil {
			h.whole = map[string]string{}
		}
		h.whole[short] = full
	}
}

func hearLayer(c Canvas, w Widget) {
	if h := hearing(c); h != nil {
		h.layer = w
	}
}

// AccPart is one of the places a control is made of, or the control itself
// where it is the only one.
type AccPart struct {
	// Name is left empty for the text drawn there.
	Name, Help       string
	At               Rect
	Role             AccRole
	Tick             AccState
	Picked, Disabled bool
	// Active is the one the keyboard is on.
	Active bool
}

// AccParter is a control that says itself what a screen reader is told.
type AccParter interface{ AccParts(x *Ctx) []AccPart }

type accBuild struct {
	u     *UI
	tree  *AccView
	texts map[Widget][]heardRun
	taken map[string]int
	// view is what shows of the part being read; the rest is scrolled away.
	view Rect
	// said is the text read last, which names a field that has no name of
	// its own.
	said *AccNode
}

// Access makes the tree of what shows now, with the text h heard while it
// was drawn.
func (u *UI) Access(h *Hearing) *AccView {
	b := &accBuild{u: u, view: Rect{0, 0, u.size.W, u.size.H}, texts: map[Widget][]heardRun{}, taken: map[string]int{}}
	root := &AccNode{Key: AccRootKey, Role: AccGroup, Bounds: Rect{0, 0, u.size.W, u.size.H}}
	b.tree = &AccView{Root: root, By: map[string]*AccNode{root.Key: root}}
	layers := []Widget{}
	if u.Root != nil {
		layers = append(layers, u.Root)
	}
	overs := map[Widget]*Overlay{}
	for _, o := range u.overlays {
		if o.Modal { // what lies under it can't be used
			layers = layers[:0]
		}
		layers, overs[o.Widget] = append(layers, o.Widget), o
	}
	if h != nil {
		b.hear(layers, h.runs)
	}
	for _, w := range layers {
		o := overs[w]
		if o == nil {
			b.add(root, w, root.Bounds)
			continue
		}
		if _, menu := w.(*Menu); menu {
			b.add(root, w, root.Bounds)
			continue
		}
		n := &AccNode{Role: AccWindow, Bounds: w.Base().Bounds, Live: o.notice()}
		if !o.Modal {
			n.Role = AccGroup
		}
		switch v := w.(type) {
		case *Drawer:
			n.Name = v.Title
		case *Dialog:
			n.Name = v.Title
		default:
			n.Name = w.Base().Label
		}
		b.put(root, n, "over|"+n.Name)
		b.add(n, w, root.Bounds)
		if n.Name == "" || n.Live {
			n.Name = accAll(n)
		}
	}
	for _, n := range b.tree.By {
		b.fallback(n)
	}
	if b.tree.Focus == nil && len(root.Kids) > 0 {
		if top := root.Kids[len(root.Kids)-1]; top.Role == AccWindow {
			b.tree.Focus = top
		}
	}
	return b.tree
}

// fallback names a control that has no name: a tick box by the text after
// it (its row's), another by its hint or the text before it.
func (b *accBuild) fallback(n *AccNode) {
	switch n.Role {
	case AccButton, AccLink, AccCheck, AccRadio, AccEdit, AccCombo, AccSlider:
	default:
		return
	}
	if n.Name != "" || n.Up == nil {
		return
	}
	before, after, past := "", "", false
	for _, k := range n.Up.Kids {
		switch {
		case k == n:
			past = true
		case k.Name == "" || k.Role != AccText:
		case !past:
			before = k.Name
		case after == "":
			after = k.Name
		}
	}
	if n.Role == AccCheck || n.Role == AccRadio {
		n.Name = after
	}
	for _, s := range []string{n.Help, before} {
		if n.Name == "" {
			n.Name = s
		}
	}
	if n.Help == n.Name {
		n.Help = ""
	}
}

// AccMark changes when what has the focus, its state or the open windows do,
// so a screen reader is told only then.
func (u *UI) AccMark() string {
	out := fmt.Sprintf("%p %d", u.focus, u.part)
	for _, o := range u.overlays {
		out += fmt.Sprintf(" %p", o)
	}
	switch v := u.focus.(type) {
	case nil:
	case *Checkbox:
		out += fmt.Sprint(v.Checked)
	case *ConfirmTick:
		out += fmt.Sprint(v.Checked)
	case *disclosureHead:
		out += fmt.Sprint(v.d.Open)
	case *Button:
		out += fmt.Sprint(v.Selected)
	case *TextField:
		out += v.Value
	case *TextArea:
		out += fmt.Sprint(len(v.Value))
	case *Select:
		out += v.Value
	case *Slider:
		out += fmt.Sprint(v.Value)
	case *List:
		out += v.Selected + fmt.Sprint(v.Checked[v.Selected], v.spotKey, v.spotN)
	case *Tree:
		out += v.Selected
		if i := v.index(v.Selected); i >= 0 {
			out += fmt.Sprint(v.rows[i].Open)
		}
	case *Table:
		out += fmt.Sprint(v.Selected)
	case *Menu:
		out += fmt.Sprint(v.Active)
	case *Tabs:
		out += v.Active
	case *SegSwitch:
		out += fmt.Sprint(v.Active)
	case *ChoiceGrid:
		out += fmt.Sprint(v.Selected, v.Picked)
	case *StageTiles:
		out += v.Selected
	case AccParter:
		for _, p := range v.AccParts(&u.Ctx) {
			out += fmt.Sprint(p.Picked, p.Active, p.Tick)
		}
	}
	return out
}

// hear gives every heard text to the control it is drawn on, less what
// something above it covers.
func (b *accBuild) hear(layers []Widget, runs []heardRun) {
	place := map[Widget]int{}
	for i, w := range layers {
		place[w] = i + 1
	}
	for _, r := range runs {
		i := place[r.layer]
		if i == 0 {
			continue
		}
		mid, covered := Point{r.at.X + r.at.W/2, r.at.Y + r.at.H/2}, false
		for _, above := range layers[i:] {
			covered = covered || above.Base().Bounds.Contains(mid)
		}
		if covered {
			continue
		}
		w := HitTest(r.layer, mid)
		if w == nil {
			w = r.layer
		}
		b.texts[w] = append(b.texts[w], r)
	}
}

// put adds n under p; name tells it from the others there.
func (b *accBuild) put(p, n *AccNode, name string) *AccNode {
	key := p.Key + "/" + strconv.Itoa(int(n.Role)) + name
	b.taken[key]++
	if c := b.taken[key]; c > 1 {
		key += "#" + strconv.Itoa(c)
	}
	n.Key, n.Up = key, p
	n.Disabled = n.Disabled || p.Disabled
	if n.Bounds.Intersect(b.view).Empty() {
		n.Off = true
	}
	p.Kids = append(p.Kids, n)
	b.tree.By[key] = n
	return n
}

// say adds a text.
func (b *accBuild) say(p *AccNode, s string, at Rect) {
	if s = strings.TrimSpace(s); s == "" {
		return
	}
	// Its words are not in its key: a count that changes is the same text.
	b.said = b.put(p, &AccNode{Role: AccText, Name: s, Bounds: at}, "")
}

// accJoin is the runs as one text: pieces of a line that touch are one word.
func accJoin(runs []heardRun) (string, Rect) {
	var out strings.Builder
	var box Rect
	for i, r := range runs {
		if i > 0 {
			l := runs[i-1]
			if l.text == r.text && math.Abs(l.at.X-r.at.X)+math.Abs(l.at.Y-r.at.Y) < 2 {
				continue // drawn twice
			}
			if math.Abs(l.at.Bottom()-r.at.Bottom()) > 3 || r.at.X-l.at.Right() > 1.5 || r.at.X < l.at.X {
				out.WriteByte(' ')
			}
			x, y := math.Min(box.X, r.at.X), math.Min(box.Y, r.at.Y)
			box = Rect{x, y, math.Max(box.Right(), r.at.Right()) - x, math.Max(box.Bottom(), r.at.Bottom()) - y}
		} else {
			box = r.at
		}
		out.WriteString(r.text)
	}
	return strings.Join(strings.Fields(out.String()), " "), box
}

// in is the text w drew within r, and what it drew elsewhere.
func (b *accBuild) in(w Widget, r Rect) (string, []heardRun) {
	var have, rest []heardRun
	for _, t := range b.texts[w] {
		if r.Contains(Point{t.at.X + t.at.W/2, t.at.Y + t.at.H/2}) {
			have = append(have, t)
		} else {
			rest = append(rest, t)
		}
	}
	s, _ := accJoin(have)
	return s, rest
}

// all is the text of w and what is in it.
func (b *accBuild) all(w Widget) string {
	var parts []string
	Walk(w, func(c Widget) bool {
		s := ""
		if l, ok := c.(*Label); ok {
			s = l.Text
		} else {
			s, _ = accJoin(b.texts[c])
		}
		if s != "" {
			parts = append(parts, s)
		}
		return true
	})
	return strings.Join(parts, " ")
}

func accAll(n *AccNode) string {
	var out []string
	for _, k := range n.Kids {
		if k.Name != "" {
			out = append(out, k.Name)
		}
		if k.Role == AccGroup || k.Role == AccWindow {
			out = append(out, accAll(k))
		}
	}
	return strings.TrimSpace(strings.Join(out, " "))
}

// accName is a control's name: its words, or its label where that says
// more or it shows only a sign.
func accName(label, shown string) string {
	words := strings.IndexFunc(shown, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
	if !words || strings.Contains(strings.ToLower(label), strings.ToLower(shown)) {
		return label
	}
	return shown
}

// press clicks at's middle as the mouse does, after the control is
// scrolled into view.
func (b *accBuild) press(w Widget, at func() Rect) func() {
	u := b.u
	return func() {
		x := &u.Ctx
		if w.Base().Focusable && !w.Base().Disabled {
			u.SetFocus(w)
			u.showFocus()
			u.Layout()
		}
		r := at()
		if r.Empty() {
			return
		}
		mid := Point{r.X + r.W/2, r.Y + r.H/2}
		down := &Event{Kind: MouseDown, Pos: mid, Button: ButtonLeft, Clicks: 1}
		up := &Event{Kind: MouseUp, Pos: mid, Button: ButtonLeft, Clicks: 1}
		if h := u.hit(mid); h != nil && (h == w || contains(w, h)) {
			u.Dispatch(down)
			u.Dispatch(up)
			return
		}
		w.Event(x, down) // partly out of view
		w.Event(x, up)
		if u.capture == w {
			u.capture = nil
		}
		x.Invalidate()
	}
}

func (b *accBuild) focus(w Widget) func() {
	u := b.u
	return func() {
		u.SetFocus(w)
		u.keyboard = true
		u.showFocus()
		u.Ctx.Invalidate()
	}
}

// focusPart focuses one part of w (KeyParter) and shows it.
func (b *accBuild) focusPart(w Widget, part int) func() {
	return func() {
		b.u.SetFocus(w)
		b.u.setPart(part)
		b.focus(w)()
	}
}

// control starts a node for w itself.
func (b *accBuild) control(p *AccNode, w Widget, role AccRole, name string) *AccNode {
	n := w.Base()
	node := &AccNode{Role: role, Name: name, Help: n.Tooltip, Bounds: n.Bounds, Disabled: n.Disabled, Focusable: n.Focusable}
	if node.Help == name {
		node.Help = ""
	}
	if n.Focusable {
		node.Focus = b.focus(w)
	}
	id := n.ID
	if id == "" {
		id = name
	}
	b.put(p, node, id)
	if b.u.focus == w {
		b.tree.Focus = node
	}
	return node
}

func (b *accBuild) button(p *AccNode, w Widget, role AccRole, name string) *AccNode {
	n := b.control(p, w, role, name)
	n.Act = b.press(w, func() Rect { return w.Base().Bounds })
	return n
}

// named is the name of a field: its own, or the text just before it.
func (b *accBuild) named(w Widget, placeholder string) string {
	n := w.Base()
	if n.Label != "" && n.Label != placeholder {
		return n.Label
	}
	if t := b.said; t != nil {
		r, f := t.Bounds, n.Bounds
		above := r.Bottom() <= f.Y+4 && f.Y-r.Bottom() < 24 && r.X < f.Right() && r.Right() > f.X
		beside := r.Right() <= f.X+4 && r.Y < f.Bottom() && r.Bottom() > f.Y
		if above || beside {
			return t.Name
		}
	}
	return placeholder
}

// add puts w and what is in it under p.
func (b *accBuild) add(p *AccNode, w Widget, view Rect) {
	if !Visible(w) {
		return
	}
	n := w.Base()
	u := b.u
	was := b.view
	b.view = view
	defer func() { b.view = was }()
	if v, ok := w.(AccParter); ok && b.own(p, w, v.AccParts(&u.Ctx)) {
		for _, ch := range n.Children {
			b.add(p, ch, view)
		}
		return
	}
	switch v := w.(type) {
	case *Label:
		b.say(p, v.Text, n.Bounds)
		return
	case *Button:
		node := b.button(p, w, AccButton, accName(n.Label, v.Text))
		if v.Selected {
			node.Tick = AccOn
		}
		return
	case *IconButton:
		node := b.button(p, w, AccButton, accName(n.Label, v.Glyph))
		if v.Selected {
			node.Tick = AccOn
		}
		return
	case *LinkButton:
		role := AccLink
		if v.Fold {
			role = AccButton
		}
		b.button(p, w, role, accName(n.Label, v.Text))
		return
	case *Checkbox:
		node := b.button(p, w, AccCheck, accName(n.Label, v.Text))
		node.Tick = accState(v.Checked)
		return
	case *ConfirmTick:
		if !v.Typed() {
			node := b.button(p, w, AccCheck, v.Text)
			node.Tick = accState(v.Checked)
			return
		}
	case *disclosureHead:
		node := b.button(p, w, AccButton, v.d.Summary)
		node.Fold = accState(v.d.Open)
		return
	case *TextField:
		node := b.control(p, w, AccEdit, b.named(w, v.Placeholder))
		node.ReadOnly, node.Password = v.ReadOnly, v.Password
		if !v.Password {
			node.Value = v.Value
		}
		if node.Help == "" && v.Placeholder != node.Name {
			node.Help = v.Placeholder
		}
		if !v.ReadOnly {
			node.Set = func(s string) {
				u.SetFocus(v)
				v.sync()
				v.anchor, v.caret = 0, len(v.runes)
				v.insert(s)
				u.Ctx.Invalidate()
			}
		}
		return
	case *TextArea:
		node := b.control(p, w, AccEdit, b.named(w, v.Placeholder))
		node.ReadOnly, node.Value = v.ReadOnly, v.Value
		if !v.ReadOnly {
			node.Set = func(s string) {
				u.SetFocus(v)
				v.sync()
				v.ReplaceRange(&u.Ctx, 0, len(v.runes), s)
				u.Ctx.Invalidate()
			}
		}
		return
	case *Select:
		own := ""
		if len(v.Options) > 0 && v.Options[0].Value == "" {
			own = v.Options[0].Text // "State" over the states
			if n.Label == "" && !strings.HasPrefix(own, "Choose") {
				b.said = nil
			}
		}
		node := b.button(p, w, AccCombo, b.named(w, own))
		node.Value, node.Fold = v.text(), AccOff
		node.Set = func(s string) {
			for _, o := range v.Options {
				if v.say(o) == s || o.Value == s {
					v.set(o.Value)
					u.Ctx.Invalidate()
					return
				}
			}
		}
		return
	case *Slider:
		node := b.control(p, w, AccSlider, b.named(w, ""))
		node.Value = strconv.FormatFloat(v.Value, 'f', -1, 64)
		node.Set = func(s string) {
			if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
				v.set(f)
				u.Ctx.Invalidate()
			}
		}
		return
	case *Tabs:
		g := b.control(p, w, AccTabs, n.Label)
		for i, r := range v.rects {
			if i < len(v.Items) {
				b.part(g, w, &AccNode{Role: AccTab, Name: v.Items[i].Text, Bounds: r, Picks: true, Picked: v.Items[i].ID == v.Active}, i)
			}
		}
		return
	case *SegSwitch:
		g := b.control(p, w, AccGroup, n.Label)
		for i, r := range v.rects {
			if i >= len(v.Items) {
				break
			}
			k := &AccNode{Role: AccRadio, Name: v.Items[i], Bounds: r, Picks: true, Picked: i == v.Active, Disabled: v.Off[i]}
			if v.Off[i] {
				k.Help = v.OffTip
			} else if i < len(v.Tips) {
				k.Help = v.Tips[i]
			}
			b.part(g, w, k, i)
		}
		return
	case *ChoiceGrid:
		g, spot := b.control(p, w, AccGroup, n.Label), 0
		for i, r := range v.rects {
			if i >= len(v.Choices) {
				break
			}
			ch := v.Choices[i]
			k := &AccNode{Role: AccRadio, Name: ch.Title, Bounds: r, Disabled: ch.Disabled,
				Help: strings.TrimSpace(strings.Join([]string{ch.Desc, ch.For, ch.Needs}, " "))}
			switch {
			case v.Multi:
				k.Role, k.Tick = AccCheck, accState(v.IsPicked(i))
			case !v.radios():
				k.Role, k.Tick = AccButton, accState(v.IsPicked(i))
			default:
				k.Picks, k.Picked = true, v.IsPicked(i)
			}
			if k.Help != "" { // a card reads its title and its text
				k.Name, k.Help = strings.TrimRight(k.Name, ".")+". "+k.Help, ""
			}
			b.part(g, w, k, i)
			if v.radios() {
				if u.focus == w && i == v.keyed() {
					b.tree.Focus = k
				}
			} else if !ch.Disabled {
				k.Focusable, k.Focus = true, b.focusPart(w, spot)
				if u.focus == w && u.partAt(keyParts(w)) == spot {
					b.tree.Focus = k
				}
				spot++
			}
		}
		return
	case *Stepper:
		g := b.control(p, w, AccTabs, accName(n.Label, "Steps"))
		for i, r := range v.rects {
			if i >= len(v.Steps) {
				break
			}
			st := v.Steps[i]
			k := &AccNode{Role: AccTab, Name: st.Name, Help: st.Sum, Bounds: r, Picks: true, Picked: st.State == StepCurrent,
				Disabled: st.State != StepCurrent && !v.reachable(i), At: i + 1, Of: len(v.Steps)}
			if st.State == StepDone {
				k.Name += ", done"
			}
			b.part(g, w, k, i)
		}
		return
	case *StageTiles:
		g := b.control(p, w, AccGroup, n.Label)
		for i, r := range v.rects {
			if i >= len(v.Tiles) {
				break
			}
			t := v.Tiles[i]
			k := &AccNode{Role: AccRadio, Name: accWords(t.Label, t.Value, t.Need), Help: t.Sub, Bounds: r, Picks: true, Picked: t.Key == v.Selected}
			b.part(g, w, k, i)
		}
		return
	case *TaskList:
		b.tasks(p, v)
		return
	case *List:
		b.list(p, v)
		return
	case *Tree:
		b.treeRows(p, v)
		return
	case *Table:
		b.table(p, v)
		return
	case *MiniTable:
		b.mini(p, v)
		return
	case *Menu:
		b.menu(p, v)
		return
	case scroller, *HScroll:
		b.inside(p, w, view.Intersect(n.Bounds))
		return
	case *DetailsPane:
		if v.paged() && !v.Hides() {
			g := &AccNode{Role: AccSplit, Name: "Resize the details pane", Help: "Arrow keys make it larger or smaller", Bounds: v.grip(), Focusable: true, Focus: b.focus(w)}
			b.put(p, g, "grip")
			if u.focus == w {
				b.tree.Focus = g
			}
		}
		b.inside(p, w, view)
		return
	}
	if asParter(w) != nil {
		b.parts(p, w, "")
		for _, ch := range n.Children {
			b.add(p, ch, view)
		}
		return
	}
	if n.Focusable && !b.holds(w) {
		shown := b.all(w)
		node := b.button(p, w, AccButton, n.Label)
		switch {
		case n.Label == "":
			node.Name = shown
			if shown == "" {
				node.Name = n.Tooltip
			}
		case node.Help == "" && !strings.Contains(n.Label, shown):
			node.Help = shown
		}
		return
	}
	if n.Label != "" && !n.Focusable && len(n.Children) == 0 && len(b.texts[w]) == 0 {
		b.say(p, n.Label, n.Bounds) // a picture with a name
		return
	}
	b.inside(p, w, view)
}

// inside adds the text drawn by w itself and its children.
func (b *accBuild) inside(p *AccNode, w Widget, view Rect) {
	s, at := accJoin(b.texts[w])
	b.say(p, s, at)
	for _, ch := range w.Base().Children {
		b.add(p, ch, view)
	}
}

// holds reports whether w has controls of its own in it.
func (b *accBuild) holds(w Widget) bool {
	for _, ch := range w.Base().Children {
		if !Walk(ch, func(c Widget) bool { return !tabStop(c) }) {
			return true
		}
	}
	return false
}

func accWords(s ...string) string {
	var out []string
	for _, w := range s {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, ", ")
}

// part adds one of the places w is made of, picked or pressed by a click.
func (b *accBuild) part(g *AccNode, w Widget, k *AccNode, i int) *AccNode {
	at := k.Bounds
	click := b.press(w, func() Rect { return at })
	k.Act = click
	if k.Picks {
		k.Pick = click
	}
	b.put(g, k, k.Name)
	if b.u.focus == w && k.Picked {
		b.tree.Focus = k
	}
	return k
}

// parts adds a KeyParter's places to press, named by the text in them, and
// the rest of its text.
func (b *accBuild) parts(p *AccNode, w Widget, name string) {
	rest := b.texts[w]
	parts := keyParts(w)
	u := b.u
	for i, r := range parts {
		s, _ := b.in(w, r)
		var left []heardRun
		for _, t := range rest {
			if !r.Contains(Point{t.at.X + t.at.W/2, t.at.Y + t.at.H/2}) {
				left = append(left, t)
			}
		}
		rest = left
		if len(parts) == 1 {
			s = accName(w.Base().Label, s)
		}
		if s == "" && r.Intersect(b.view).Empty() {
			continue // it is named once it has been drawn
		}
		at, i := r, i
		n := b.put(p, &AccNode{Role: AccButton, Name: s, Bounds: r, Focusable: true,
			Act:   b.press(w, func() Rect { return at }),
			Focus: b.focusPart(w, i)}, s)
		if u.focus == w && u.partAt(parts) == i {
			b.tree.Focus = n
		}
	}
	s, at := accJoin(rest)
	b.say(p, s, at)
}

// own adds a control that says itself what it is made of.
func (b *accBuild) own(p *AccNode, w Widget, parts []AccPart) bool {
	n := w.Base()
	if len(parts) == 0 {
		return false
	}
	g, keys := p, keyParts(w)
	rest := b.texts[w]
	if len(parts) > 1 {
		role := AccGroup
		switch parts[0].Role {
		case AccTab:
			role = AccTabs
		case AccMenuItem:
			role = AccMenu
		case AccRow:
			role = AccList
		}
		g = b.put(p, &AccNode{Role: role, Name: n.Label, Bounds: n.Bounds}, "")
	}
	for _, a := range parts {
		k := &AccNode{Role: a.Role, Name: a.Name, Help: a.Help, Bounds: a.At, Tick: a.Tick, Picked: a.Picked, Disabled: a.Disabled || n.Disabled}
		switch a.Role {
		case AccRadio, AccTab, AccRow:
			k.Picks = true
		}
		var here, left []heardRun
		for _, t := range rest {
			if a.At.Contains(Point{t.at.X + t.at.W/2, t.at.Y + t.at.H/2}) {
				here = append(here, t)
			} else {
				left = append(left, t)
			}
		}
		rest = left
		if k.Name == "" {
			k.Name, _ = accJoin(here)
			for _, s := range []string{n.Label, n.Tooltip} {
				if k.Name == "" {
					k.Name = s
				}
			}
		}
		if k.Help == k.Name {
			k.Help = ""
		}
		at := a.At
		if !k.Disabled {
			k.Act = b.press(w, func() Rect {
				if len(parts) == 1 {
					return w.Base().Bounds
				}
				return at
			})
			if k.Picks {
				k.Pick = k.Act
			}
			i := 0
			for j, r := range keys {
				if r == a.At {
					i = j
				}
			}
			if n.Focusable || len(keys) > 0 {
				k.Focusable, k.Focus = true, b.focusPart(w, i)
			}
			on := a.Active || len(parts) == 1 || a.Picked && len(keys) == 0
			if len(keys) > 0 && b.u.focus == w {
				on = keys[b.u.partAt(keys)] == a.At
			}
			if on && b.u.focus == w {
				b.tree.Focus = k
			}
		}
		b.put(g, k, k.Name)
	}
	s, at := accJoin(rest)
	b.say(g, s, at)
	return true
}

func (b *accBuild) tasks(p *AccNode, l *TaskList) {
	if l.Off || l.empty() {
		return
	}
	g := b.control(p, l, AccGroup, l.name())
	parts, i := keyParts(l), 0
	for _, s := range l.spots {
		t := s.task
		n := &AccNode{Role: AccButton, Name: t.label(), Help: l.TipAt(Point{s.r.X + s.r.W/2, s.r.Y + s.r.H/2}), Bounds: s.r, Disabled: t.off() || t.run() == nil}
		if n.Help == n.Name {
			n.Help = ""
		}
		if !n.Disabled {
			at, i0 := s.r, i
			n.Focusable = true
			n.Act = b.press(l, func() Rect { return at })
			n.Focus = b.focusPart(l, i0)
		}
		b.put(g, n, n.Name)
		if !n.Disabled {
			if b.u.focus == l && b.u.partAt(parts) == i {
				b.tree.Focus = n
			}
			i++
		}
	}
}

func (l *TaskList) name() string {
	if l.Head == "" {
		return "Tasks"
	}
	return l.Head
}

func (b *accBuild) list(p *AccNode, l *List) {
	g := b.control(p, l, AccList, b.named(l, ""))
	u, cols := b.u, l.colRects()
	if l.Checks {
		at := Rect{l.Bounds.X - l.scrollX, l.headY(), l.checkW(), l.headH()}
		b.put(g, &AccNode{Role: AccCheck, Name: "Select all", Bounds: at, Tick: accState(l.allChecked()),
			Act: b.press(l, func() Rect { return at })}, "all")
	}
	for i, r := range cols {
		c := l.Columns[i]
		if c.Hidden || c.Title == "" {
			continue
		}
		h := &AccNode{Role: AccHeader, Name: c.Title, Bounds: r}
		if l.SortKey == c.Key {
			h.Name += ", sorted lowest first"
			if l.SortDesc {
				h.Name = c.Title + ", sorted highest first"
			}
		}
		if !c.NoSort {
			c := c
			h.Act = func() { l.sortBy(c); u.Ctx.Invalidate() }
		}
		b.put(g, h, c.Key+c.Title)
	}
	body := l.body()
	of := len(l.order) - len(l.groupAt)
	groups, on := 0, l.onSpot(l.spots)
	for i, key := range l.order {
		r := Rect{body.X, body.Y + l.rowTop(i) - l.offset, body.W, l.rowHOf(key)}
		group := IsGroupRow(key)
		if group {
			groups++
		}
		shown := r.Bottom() > body.Y+1 && r.Y < body.Bottom()-1
		if !shown && key != l.Selected {
			continue // as far as the list goes, its rows are read as it scrolls
		}
		text, _ := b.in(l, r)
		if group {
			if text != "" {
				b.say(g, text, r)
			}
			continue
		}
		n := &AccNode{Role: AccRow, Bounds: r, Off: !shown, Picks: true, Picked: l.marks(key), Focusable: true, At: i + 1 - groups, Of: of}
		var cells []string
		for j, c := range l.Columns {
			if c.Hidden {
				continue
			}
			cell, _ := b.in(l, Rect{cols[j].X, r.Y, cols[j].W, r.H})
			if c.Text != nil {
				// A painted cell may say more than its text (badges after a
				// name); chips and bars are told by the text alone.
				if t := strings.Join(strings.Fields(c.Text(key)), " "); t != "" && !strings.HasPrefix(cell, t) {
					cell = t
				}
			}
			if cell == "" {
				continue
			}
			if n.Name == "" {
				n.Name = cell
			} else {
				if c.Title != "" {
					cell = c.Title + ": " + cell
				}
				cells = append(cells, cell)
			}
		}
		n.Name = accWords(append([]string{n.Name}, cells...)...)
		key := key
		n.Pick = func() { u.SetFocus(l); l.Select(key); u.Ctx.Invalidate() }
		n.Focus = n.Pick
		if l.OnOpen != nil {
			n.Act = func() { n.Pick(); l.OnOpen(key) }
		}
		if l.Checks {
			n.Tick = accState(l.Checked[key])
			n.Flip = func() {
				if l.Checked == nil {
					l.Checked = map[string]bool{}
				}
				if l.Checked[key] {
					delete(l.Checked, key)
				} else {
					l.Checked[key] = true
				}
				if l.OnChecked != nil {
					l.OnChecked()
				}
				u.Ctx.Invalidate()
			}
		}
		b.put(g, n, key)
		if u.focus == l && n.Picked && on == nil {
			b.tree.Focus = n
		}
		for i := range l.spots {
			s := l.spots[i]
			if s.key != key {
				continue
			}
			name, _ := b.in(l, s.r)
			sb := &AccNode{Role: AccButton, Name: name, Bounds: s.r, Focusable: true}
			sb.Focus = func() { u.SetFocus(l); l.toSpot(&s); u.Ctx.Invalidate() }
			sb.Act = func() { sb.Focus(); l.pressSpot(&u.Ctx) }
			b.put(n, sb, strconv.Itoa(s.n))
			if u.focus == l && on != nil && s == *on {
				b.tree.Focus = sb
			}
		}
	}
	if len(l.order) == 0 && l.EmptyCard == nil {
		b.say(g, accWords(l.EmptyTitle, l.Empty), body)
	}
	for _, ch := range l.Children {
		b.add(g, ch, b.view)
	}
}

func (b *accBuild) treeRows(p *AccNode, t *Tree) {
	g := b.control(p, t, AccTree, t.Label)
	u := b.u
	for i, row := range t.rows {
		r := Rect{t.Bounds.X, t.Bounds.Y + float64(i)*t.rowH() - t.offset, t.Bounds.W, t.rowH()}
		shown := r.Bottom() > t.Bounds.Y+1 && r.Y < t.Bounds.Bottom()-1
		if !shown && row.ID != t.Selected {
			continue
		}
		n := &AccNode{Role: AccTreeRow, Name: accWords(append([]string{row.Label, row.Right}, row.Roles...)...), Help: row.Tooltip, Bounds: r, Off: !shown, Level: row.Level}
		if n.Help == row.Label {
			n.Help = ""
		}
		id := row.ID
		switch {
		case row.More || row.Note:
			at := r
			n.Act = b.press(t, func() Rect { return at })
		default:
			n.Picks, n.Picked, n.Focusable = true, id == t.Selected, true
			n.Pick = func() { u.SetFocus(t); t.pick(&u.Ctx, id) }
			n.Focus = n.Pick
			if row.HasKids {
				n.Fold = accState(row.Open)
				n.Act = func() { t.toggle(&u.Ctx, id) }
			}
		}
		b.put(g, n, id)
		if u.focus == t && n.Picked {
			b.tree.Focus = n
		}
	}
	if len(t.rows) == 0 {
		b.say(g, t.Empty, t.Bounds)
	}
}

func (b *accBuild) table(p *AccNode, t *Table) {
	g := b.control(p, t, AccList, t.Label)
	body, u, count := t.body(), b.u, t.count()
	for i := 0; i < count && t.Cell != nil && t.RowH > 0; i++ {
		if i == 0 {
			i = int(math.Max(0, t.Offset/t.RowH))
			if i >= count {
				break
			}
		}
		r := Rect{body.X, body.Y + float64(i)*t.RowH - t.Offset, body.W, t.RowH}
		if r.Y >= body.Bottom()-1 {
			break
		}
		var cells []string
		for c, col := range t.Columns {
			s := t.Cell(i, c)
			if s != "" && c > 0 && col.Title != "" {
				s = col.Title + ": " + s
			}
			cells = append(cells, s)
		}
		i := i
		n := &AccNode{Role: AccRow, Name: accWords(cells...), Bounds: r, Picks: true, Picked: i == t.Selected, Focusable: true, At: i + 1, Of: count}
		n.Pick = func() { u.SetFocus(t); t.Select(i); u.Ctx.Invalidate() }
		n.Focus = n.Pick
		if t.OnOpen != nil {
			n.Act = func() { n.Pick(); t.OnOpen(i) }
		}
		b.put(g, n, strconv.Itoa(i))
		if u.focus == t && n.Picked {
			b.tree.Focus = n
		}
	}
}

func (b *accBuild) mini(p *AccNode, t *MiniTable) {
	g := b.put(p, &AccNode{Role: AccList, Name: t.Label, Bounds: t.Bounds}, "")
	y := t.Bounds.Bottom() - 1
	for _, h := range t.heights {
		y -= h
	}
	for at, i := range t.order {
		if i >= len(t.Rows) || at >= len(t.heights) {
			break
		}
		var cells []string
		for c, s := range t.Rows[i] {
			if s = accWords(s, t.Notes[[2]int{i, c}]); s != "" && c > 0 && c < len(t.Heads) && t.Heads[c] != "" {
				s = t.Heads[c] + ": " + s
			}
			cells = append(cells, s)
		}
		b.put(g, &AccNode{Role: AccRow, Name: accWords(cells...), Bounds: Rect{t.Bounds.X, y, t.Bounds.W, t.heights[at]}, At: at + 1, Of: len(t.order)}, strconv.Itoa(i))
		y += t.heights[at]
	}
	u := b.u
	parts := keyParts(t)
	for i, r := range parts {
		s, _ := b.in(t, r)
		i, at := i, r
		n := b.put(g, &AccNode{Role: AccButton, Name: s, Bounds: r, Focusable: true,
			Act:   b.press(t, func() Rect { return at }),
			Focus: b.focusPart(t, i)}, s)
		if u.focus == t && u.partAt(parts) == i {
			b.tree.Focus = n
		}
	}
}

func (b *accBuild) menu(p *AccNode, m *Menu) {
	g := b.control(p, m, AccMenu, m.Label)
	for i, r := range m.rows() {
		it := m.Items[i]
		switch {
		case it.Divider:
			continue
		case it.Header || it.Title:
			b.say(g, accWords(it.Text, it.Sub), r)
			continue
		}
		n := &AccNode{Role: AccMenuItem, Name: accWords(it.Text, it.Sub), Help: accWords(it.Hint, it.Tip), Bounds: r, Disabled: it.Disabled, Focusable: true}
		if it.Checked {
			n.Tick = AccOn
		}
		i := i
		if !it.Disabled {
			n.Act = func() { m.choose(i); b.u.Ctx.Invalidate() }
		}
		b.put(g, n, it.Text)
		if b.u.focus == m && i == m.Active {
			b.tree.Focus = n
		}
	}
}
