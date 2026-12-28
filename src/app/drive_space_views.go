//go:build drivetoolkit

package main

// The views of the Space page (rule 448). They all show the same scan, the
// same folder and the same picked entry.

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

const (
	spViewMap = iota
	spViewRings
	spViewFolders
	spViewFiles
	spViewTypes
	spViewAge
	spViewChanges
	spViewClean
)

var spViewNames = [...]string{"Map", "Rings", "Folders", "Largest files", "Types", "Age", "What grew", "Clean up"}

const (
	spMostFiles = 1000
	spMostRows  = 5000 // of the folder tree
)

// spHues are the colors of the kinds of files and, in the rings, of the
// largest folders. They stay apart for people with color blindness on both
// backgrounds; everything else is gray.
var spHues = [2][]ui.Color{
	{ui.Hex("#257de0"), ui.Hex("#f47230"), ui.Hex("#00b894"), ui.Hex("#f2a600"), ui.Hex("#ee7fac"), ui.Hex("#008a17"), ui.Hex("#6a4ce2")},
	{ui.Hex("#338ced"), ui.Hex("#e76624"), ui.Hex("#00a888"), ui.Hex("#d28e05"), ui.Hex("#e24d8b"), ui.Hex("#0aac23"), ui.Hex("#9887ef")},
}

// spHue is color n of the palette, 1 being the first; others are gray.
func spHue(t *ui.Theme, n int) ui.Color {
	hues := spHues[0]
	if t.IsDark() {
		hues = spHues[1]
	}
	if n < 1 || n > len(hues) {
		return t.Muted
	}
	return hues[n-1]
}

// spResult is what a view shows when it took a look at every file for it.
type spResult struct {
	key     string
	view    int
	types   spTypes
	ages    []spSum
	found   spFound
	changes []spChange
}

func (s *mvScreen) showIndex(x *spIndex) {
	h := &s.space
	h.rest = nil
	h.x, h.at, h.sel, h.side, h.res, h.asked, h.past = x, 0, -1, -1, spResult{}, "", -1
	h.opened, h.lists = map[int32]bool{}, map[int]*ui.List{}
	if x != nil {
		h.at = x.root
		s.countNames()
	}
}

// countNames shows the scan the way that was chosen: each file once, or at
// each of its names (rule 457). The second way is worked out when it is asked
// for the first time. Every place in the window stays.
func (s *mvScreen) countNames() {
	h := &s.space
	base := h.x.base()
	if base == nil {
		return
	}
	show := func(x *spIndex) {
		if x == h.x {
			return
		}
		h.x, h.res, h.asked, h.lists = x, spResult{}, "", map[int]*ui.List{}
		if int(h.sel) >= len(x.nodes) {
			h.sel = -1
		}
		if int(h.side) >= len(x.nodes) {
			h.side = -1
		}
	}
	switch {
	case !h.opt.Every || len(base.links) == 0:
		show(base)
	case h.every != nil && h.every.once == base:
		show(h.every)
	default:
		show(base)
		go func() {
			x := base.every()
			s.Post(func() {
				if h.x.base() == base && h.opt.Every {
					h.every = x
					show(x)
					s.render()
				}
			})
		}()
	}
}

// ask works out in the background what the view needs. The answer is in
// h.res when it says true; an older answer for the same view stays until then.
func (s *mvScreen) ask() (ready bool) {
	h := &s.space
	x, at, view, find, past := h.x, h.at, h.view, h.find, s.comparedWith()
	key := fmt.Sprintf("%d|%d|%d|%+v", view, at, past, find)
	if h.res.key == key {
		return true
	}
	if h.asked != key {
		h.asked = key
		scans, once := h.scan.Past, h.x.base()
		go func() {
			r := spResult{key: key, view: view}
			switch now := time.Now(); view {
			case spViewFiles:
				r.found = x.search(at, find, spMostFiles, now)
			case spViewTypes:
				r.types = x.types(at)
			case spViewAge:
				r.ages = x.ages(at, now)
			case spViewChanges:
				r.changes = once.changes(at, scans[past]) // earlier scans count each file once
			}
			s.Post(func() {
				if h.x == x && h.asked == key {
					h.res = r
					if s.tab == mvTabSpace && h.view == view {
						s.render()
					}
				}
			})
		}()
	}
	return h.res.view == view && h.res.key != ""
}

// comparedWith is the earlier scan the changes are counted from: the newest
// that is about a day old, or else the oldest.
func (s *mvScreen) comparedWith() int {
	h := &s.space
	if h.past >= 0 && h.past < len(h.scan.Past) {
		return h.past
	}
	for i := len(h.scan.Past) - 1; i >= 0; i-- {
		if time.Since(h.scan.Past[i].When) > 20*time.Hour {
			return i
		}
	}
	return 0
}

// enter shows a folder.
func (s *mvScreen) enter(id int32) {
	h := &s.space
	if !h.x.has(id, spDir) {
		return
	}
	h.rest, h.at, h.sel, h.side, s.say = nil, id, -1, -1, ""
	for _, l := range h.lists {
		l.ToStart()
	}
	s.render()
}

func (s *mvScreen) pick(id int32) {
	if h := &s.space; h.sel != id || h.rest != nil {
		h.rest, h.sel, s.say = nil, id, ""
		s.render()
	}
}

func (s *mvScreen) rowMenu(id int32, p ui.Point) {
	h := &s.space
	if id < 0 {
		return
	}
	s.pick(id)
	x := h.x
	var items []ui.MenuItem
	if x.has(id, spDir) {
		items = append(items, ui.MenuItem{Text: "Open", Icon: "folder", Action: func() { s.enter(id) }},
			ui.MenuItem{Text: "Largest files in it", Icon: "search", Action: func() { h.view = spViewFiles; s.enter(id) }})
	} else if up := x.nodes[id].Up; up != h.at {
		items = append(items, ui.MenuItem{Text: "Go to its folder", Icon: "folder", Action: func() { s.enter(up); s.pick(id) }})
	}
	if x.real(id) {
		root, g := x.path(id), s.eng.FilesGuard()
		if fixed := g.fixed(root) != ""; x.has(id, spDir) && (!fixed || g.linked(root) == "") {
			items = append(items, ui.MenuItem{Text: "Move to another place…", Icon: "forward", Action: func() { s.organize(flMove, root) }})
			if !fixed {
				items = append(items, ui.MenuItem{Text: "Find duplicates in it", Icon: "copy", Action: func() { s.organize(flTwins, root) }})
			}
		}
		items = append(items, ui.MenuItem{Text: "Create a link to it…", Icon: "external", Action: func() { s.linkTo(root) }}, ui.MenuItem{Divider: true},
			ui.MenuItem{Text: "Show in Explorer", Icon: "external", Action: func() { s.explore(id) }},
			ui.MenuItem{Text: "Copy path", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), x.path(id), "Path") }})
	}
	ui.OpenRowMenu(s.Ctx(), p, items, nil)
}

func (s *mvScreen) explore(id int32) {
	if err := s.eng.Show(s.space.x.path(id)); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
	}
}

func (s *mvScreen) export() {
	h := &s.space
	x, at := h.x, h.at
	var only []int32
	if h.view == spViewFiles {
		if only = h.res.found.IDs; len(only) == 0 {
			return
		}
	}
	name := "Space on " + strings.ReplaceAll(spFolderName(h.letter), ":", "") + " " + time.Now().Format("2006-01-02") + ".csv"
	go func() {
		path, err := s.eng.SaveTable(name, func(w io.Writer) error { return x.export(w, at, only) })
		s.Post(func() {
			if err != nil {
				s.tell("The list was not saved. "+err.Error(), ui.ToneBad)
			} else if path != "" {
				s.tell("Saved as "+path, ui.ToneGood)
			}
			s.render()
		})
	}()
}

func (s *mvScreen) viewPage() (page, foot []ui.Widget) {
	h := &s.space
	if h.scan.Error != "" {
		return []ui.Widget{ui.Notice("safetyWarn", spPlace(h.letter)+" could not be read. "+h.scan.Error, ui.ToneBad)}, nil
	}
	if h.x == nil {
		h.bar, h.note = &mvBar{}, mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
		s.spaceNumbers()
		if h.stopped {
			again := ui.SecondaryButton("Scan again", "refresh", s.scanNow)
			return []ui.Widget{mvCard(mvText("The scan of "+spPlace(h.letter)+" was stopped", 14, ui.WeightBold, ui.ToneText), ui.HBox(0, again, ui.Spacer()))}, nil
		}
		if !h.scan.Running {
			text := "Drive Toolkit reads a drive only when you ask for it. The result stays here until you close the app."
			return []ui.Widget{s.askFirst("See what uses the space on "+spPlace(h.letter), text, "Scan "+spPlace(h.letter), s.scanNow)}, nil
		}
		card := mvCard(mvText("Looking through "+spPlace(h.letter), 14, ui.WeightBold, ui.ToneText))
		if !spIsFolder(h.letter) { // nobody knows beforehand how much is in a folder
			card.Children = append(card.Children, h.bar)
		}
		h.note.Grow, h.note.Shrink = 1, true
		card.Children = append(card.Children, ui.HBox(12, h.note, ui.SecondaryButton("Stop", "", s.stopScan)))
		return []ui.Widget{card}, nil
	}
	s.scroll.MinH = 480
	page = []ui.Widget{s.trail()}
	add := func(w ...ui.Widget) { page = append(page, w...) }
	fill := func(w ui.Widget) ui.Widget {
		w.Base().Grow, w.Base().Shrink = 1, true
		return w
	}
	empty := len(h.x.items(h.at)) == 0
	switch {
	case empty && h.x.has(h.at, spShut):
		add(mvText("Windows did not let Drive Toolkit look into this folder.", 13, ui.WeightNormal, ui.ToneMuted))
	case empty:
		add(mvText("This folder is empty.", 13, ui.WeightNormal, ui.ToneMuted))
	case h.view == spViewMap:
		add(fill(s.mapOf(h.at, false)))
	case h.view == spViewRings:
		rings := &spRings{s: s, x: h.x, root: h.at, hover: -1}
		rings.Grow, rings.Shrink = 11, true
		list := s.ringList()
		list.Grow, list.Shrink = 10, true
		row := ui.HBox(14, rings, list)
		row.Align = ui.AlignStretch
		add(fill(row))
	case h.view == spViewFolders:
		add(fill(s.foldersView()))
	case h.view == spViewFiles:
		add(s.fileFilter())
		if s.ask() {
			add(fill(s.fileList()))
		}
	case h.view == spViewTypes:
		if s.ask() {
			bars := s.kindBars()
			bars.Grow, bars.Shrink = 10, true
			list := s.typeList()
			list.Grow, list.Shrink = 11, true
			row := ui.HBox(14, bars, list)
			row.Align = ui.AlignStretch
			add(fill(row))
		}
	case h.view == spViewAge:
		if s.ask() {
			add(s.agePage()...)
		}
	case h.view == spViewChanges:
		add(s.changePage(fill)...)
	}
	return page, s.details()
}

// trail says which folder is shown and leads back up.
func (s *mvScreen) trail() ui.Widget {
	h := &s.space
	trail := ui.HBox(6)
	trail.Wrap, trail.Grow, trail.Shrink = true, 1, true
	var ups []int32
	for i := h.at; ; i = h.x.nodes[i].Up {
		ups = append([]int32{i}, ups...)
		if i == h.x.root {
			break
		}
	}
	for n, i := range ups {
		i, name := i, h.x.name(i)
		if n == 0 {
			name = s.volume().title()
		}
		if n == len(ups)-1 {
			trail.Children = append(trail.Children, ui.Text(name, 13, ui.WeightBold, ui.ToneText))
		} else {
			trail.Children = append(trail.Children, ui.NewLinkButton(name, func() { s.enter(i) }), ui.Text("›", 13, ui.WeightNormal, ui.ToneMuted))
		}
	}
	n := h.x.nodes[h.at]
	text := spSize(n.Bytes) + " in " + spCount(int64(n.Files), "file")
	if h.x.once != nil {
		text = spSize(n.Bytes) + " with every name counted, " + spSize(h.x.once.nodes[h.at].Bytes) + " in use"
	}
	if h.at == h.x.root && !h.scan.When.IsZero() {
		text += ", scanned " + uiWhen(h.scan.When)
		if h.scan.Took >= time.Second {
			text += fmt.Sprintf(" in %d s", int(h.scan.Took.Seconds()+0.5))
		}
	}
	trail.Children = append(trail.Children, ui.Text(text, 12.5, ui.WeightNormal, ui.ToneMuted))
	save := ui.SecondaryButton("Export…", "", s.export)
	save.Tooltip = "Save this list as a table for Excel"
	if h.view == spViewFolders {
		return ui.HBox(8, trail, s.levelPick(), save)
	}
	return ui.HBox(12, trail, save)
}

// details tells about the picked entry, always in the same place.
func (s *mvScreen) details() []ui.Widget {
	h := &s.space
	if s.say != "" {
		return []ui.Widget{ui.HBox(0)}
	}
	if r := h.rest; r != nil && (h.view == spViewMap || h.view == spViewFolders) {
		name := ui.Text(spMapRest+" in "+h.x.path(r.in), 13, ui.WeightSemibold, ui.ToneText)
		name.Shrink, name.Tooltip = true, name.Text
		col := ui.VBox(1, name, mvText(spSize(r.bytes)+" in "+spCount(int64(r.n), "item")+", too small to draw at this size. Open the folder to see more of them.", 12.5, ui.WeightNormal, ui.ToneMuted))
		col.Grow, col.Shrink = 1, true
		out := []ui.Widget{col}
		if h.view == spViewMap {
			if r.in != h.at {
				out = append(out, ui.SecondaryButton("Open", "folder", func() { s.dive(r.in) }))
			}
			out = append(out, ui.SecondaryButton("Show as a list", "", func() { s.listed(r.in) }))
		}
		return out
	}
	if h.sel < 0 {
		tip := map[int]string{spViewFiles: "Click a file to see more about it.", spViewTypes: "Double-click a type to see its files.", spViewAge: "Click a bar to see its files."}[h.view]
		if tip == "" {
			tip = "Click anything to see what it is. Double-click a folder to open it."
			if h.view == spViewMap {
				tip += " The palest blocks are everything too small to draw."
			}
		}
		l := mvText(tip, 12.5, ui.WeightNormal, ui.ToneMuted)
		facts := ui.HBox(12, s.scanFacts()...)
		line := ui.VBox(1, facts, l)
		line.Grow, line.Shrink = 1, true
		return []ui.Widget{line}
	}
	x, id := h.x, h.sel
	n := x.nodes[id]
	path := x.path(id)
	if !x.real(id) {
		path = x.name(id)
	}
	name := ui.Text(path, 13, ui.WeightSemibold, ui.ToneText)
	name.Shrink, name.Tooltip = true, path
	parts := []string{spSize(n.Bytes)}
	if n.Flags&spDir != 0 {
		parts = append(parts, spCount(int64(n.Files), "file"))
	} else if n.Flags&spGroup == 0 {
		parts = append(parts, spKindNames[n.Kind])
	}
	if n.When != 0 {
		parts = append(parts, "changed "+spWhen(n.When))
	}
	if n.Flags&spShut != 0 {
		parts = append(parts, "Windows did not let Drive Toolkit look inside")
	}
	text := strings.Join(parts, " · ")
	if why := spExplain(x, id); why != "" {
		text += ". " + why
	}
	if n.Flags&(spDir|spGroup) == spDir {
		if more := x.further(id); more >= 16*growMiB && x.once != nil {
			text += ". Each file counted once: " + spSize(n.Bytes-more) + "."
		} else if more >= 16*growMiB {
			text += ". Some files in it have more names, here or in other folders, and count once. With every name counted, as in some other programs: " + spSize(n.Bytes+more) + "."
		}
	} else if n.Flags&spGroup == 0 {
		if also := x.also(id); len(also) > 0 {
			text += ". The same file is also " + also[0]
			if len(also) > 1 {
				text += " and has " + spCount(int64(len(also)-1), "more name")
			}
		}
	}
	col := ui.VBox(1, name, mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted))
	col.Grow, col.Shrink = 1, true
	out := []ui.Widget{col}
	if x.has(id, spDir) && (h.view == spViewMap || h.view == spViewRings) {
		out = append(out, ui.SecondaryButton("Open", "folder", func() { s.dive(id) }))
	}
	if x.has(id, spGroup) && x.name(id) == spShutName {
		out = append(out, ui.SecondaryButton("Show these folders", "", s.showShut))
		if s.shell != nil && s.shell.Limited {
			out = append(out, s.adminButton(true))
		}
	}
	if x.real(id) {
		out = append(out, ui.SecondaryButton("Copy path", "copy", func() { ui.CopyNotice(s.Ctx(), path, "Path") }),
			ui.SecondaryButton("Show in Explorer", "", func() { s.explore(id) }))
	}
	return out
}

func spKey(id int32) string { return strconv.Itoa(int(id)) }
func spID(key string) int32 {
	n, err := strconv.Atoi(key)
	if err != nil {
		return -1
	}
	return int32(n)
}

// list is a view's list; it keeps its place while the page is drawn again.
func (s *mvScreen) list(view int, rows func() []string, cols ...*ui.ListColumn) *ui.List {
	h := &s.space
	l := h.lists[view]
	if l == nil {
		l = ui.NewList(cols, rows)
		l.RowH, l.Squeeze = 28, 0.5
		l.SortKey, l.SortDesc, l.SortFixed = "size", true, true
		h.lists[view] = l
		l.OnSelect = func(key string) { s.pick(spID(key)) }
		l.OnOpen = func(key string) {
			if id := spID(key); h.x.has(id, spDir) {
				s.enter(id)
			} else {
				s.explore(id)
			}
		}
		l.OnContext = func(key string, p ui.Point) { s.rowMenu(spID(key), p) }
	}
	l.Rows = rows
	l.Selected = ""
	if h.sel >= 0 {
		l.Selected = spKey(h.sel)
	}
	return l
}

// spRoom is what a column needs so that its cells are never cut, whatever the
// window's size: the widest of the texts that can be in it.
func spRoom(weight int, texts func() []string) func(x *ui.Ctx) float64 {
	return func(x *ui.Ctx) float64 {
		w := 0.0
		for _, t := range texts() {
			w = math.Max(w, x.Measure(x.Theme.SansFont(13, weight), t).W)
		}
		return w + 2
	}
}

// spSizeRoom is that for sizes up to most, in the unit chosen now.
func spSizeRoom(weight int, most int64) func(x *ui.Ctx) float64 {
	return spRoom(weight, func() []string {
		return []string{spSize(most), spSize(1023 * growMiB), spSize(1023*growGiB + growGiB*9/10)}
	})
}

func spNumberRoom(most int64) func(x *ui.Ctx) float64 {
	return spRoom(ui.WeightNormal, func() []string { return []string{hpNumber(most)} })
}

// sizeColumns are the ones that every list of files and folders ends with.
func (s *mvScreen) sizeColumns(of func(id int32) int64) []*ui.ListColumn {
	node := func(key string) *spNode { return &s.space.x.nodes[spID(key)] }
	top := s.space.x.nodes[s.space.x.root]
	return []*ui.ListColumn{
		{Key: "share", Title: "Share", Width: 110, Paint: func(x *ui.Ctx, c ui.Canvas, key string, r ui.Rect) {
			part := float64(node(key).Bytes) / math.Max(1, float64(of(spID(key))))
			spShare(x, c, r, part, x.Theme.Primary)
		}, Less: func(a, b string) bool { return node(a).Bytes < node(b).Bytes }},
		{Key: "size", Title: "Size", Width: 76, Right: true, Weight: ui.WeightSemibold, Text: func(key string) string { return spSize(node(key).Bytes) },
			Least: spSizeRoom(ui.WeightSemibold, top.Bytes),
			Less:  func(a, b string) bool { return node(a).Bytes < node(b).Bytes }},
	}
}

func spShare(x *ui.Ctx, c ui.Canvas, r ui.Rect, part float64, color ui.Color) {
	bar := ui.Rect{X: r.X, Y: r.Y + (r.H-8)/2, W: r.W, H: 8}
	c.FillRoundRect(bar, 4, x.Theme.Surface3)
	if part > 0 {
		bar.W = math.Max(3, bar.W*math.Min(1, part))
		c.FillRoundRect(bar, math.Min(4, bar.W/2), color)
	}
}

func (s *mvScreen) whenColumn() *ui.ListColumn {
	x := s.space.x
	return &ui.ListColumn{Key: "when", Title: "Changed", Width: 150, Text: func(key string) string { return spWhen(x.nodes[spID(key)].When) },
		Least: spRoom(ui.WeightNormal, func() []string {
			day := time.Date(2028, 12, 28, 10, 48, 0, 0, time.Local)
			return []string{uiWhen(day), uiWhen(day.Add(12 * time.Hour))}
		}),
		Less: func(a, b string) bool { return x.nodes[spID(a)].When < x.nodes[spID(b)].When }}
}

func (x *spIndex) before(a, b int32) bool {
	return strings.ToLower(x.name(a)) < strings.ToLower(x.name(b))
}

func spMark(x *ui.Ctx, n *spNode) ui.Color {
	switch {
	case n.Flags&spGroup != 0:
		return x.Theme.LineStrong
	case n.Flags&spDir != 0:
		return x.Theme.Ink2
	}
	return spHue(&x.Theme, int(n.Kind))
}

// spName draws an entry's name with a small sign for what it is.
func spName(x *ui.Ctx, c ui.Canvas, ix *spIndex, id int32, r ui.Rect, color ui.Color) {
	n := &ix.nodes[id]
	box := ui.Rect{X: r.X, Y: r.Y + (r.H-10)/2, W: 10, H: 10}
	if n.Flags&spDir != 0 {
		c.FillRoundRect(ui.Rect{X: box.X, Y: box.Y, W: 6, H: 4}, 1, color)
		c.FillRoundRect(ui.Rect{X: box.X, Y: box.Y + 2, W: 12, H: 8}, 1.5, color)
	} else {
		c.FillRoundRect(box, 3, color)
	}
	f, name := x.Theme.SansFont(12.5, ui.WeightNormal), ix.name(id)
	if n.Flags&spShut != 0 {
		name += " (could not be opened)"
	}
	ui.TextCentered(c, f, x.Theme.Ink, r.X+18, r, ui.TextFits(c, f, name, r.W-18))
}

// The folder tree.

func (s *mvScreen) folderList() *ui.List {
	h := &s.space
	x := h.x
	depth := func(id int32) int {
		d := 0
		for i := x.nodes[id].Up; i != h.at && i != x.root; i = x.nodes[i].Up {
			d++
		}
		return d
	}
	var l *ui.List
	place := map[string]int{}
	// The rows of a folder stay below it whatever the list is sorted by, so
	// the order is made here and every column's Less only keeps it.
	rows := func() []string {
		var out []string
		var add func(id int32)
		add = func(id int32) {
			kids := x.items(id)
			if l.SortKey != "size" && l.SortKey != "share" || !l.SortDesc {
				kids = append([]int32(nil), kids...)
				spSort(x, kids, l.SortKey, l.SortDesc)
			}
			for _, k := range kids {
				if len(out) >= spMostRows {
					return
				}
				out = append(out, spKey(k))
				if h.opened[k] {
					add(k)
				}
			}
		}
		add(h.at)
		for k := range place {
			delete(place, k)
		}
		for i, k := range out {
			place[k] = i
		}
		return out
	}
	keep := func(a, b string) bool {
		if l.SortDesc {
			return place[a] > place[b]
		}
		return place[a] < place[b]
	}
	if l = h.lists[spViewFolders]; l != nil {
		l.Selected = ""
		if h.sel >= 0 {
			l.Selected = spKey(h.sel)
		}
		return l
	}
	toggle := func(id int32) {
		if x.has(id, spDir) {
			h.opened[id] = !h.opened[id]
			s.Relay()
		}
	}
	name := &ui.ListColumn{Key: "name", Title: "Name", Width: 380, Less: keep,
		Least: func(*ui.Ctx) float64 { return 170 },
		Paint: func(c *ui.Ctx, v ui.Canvas, key string, r ui.Rect) {
			id := spID(key)
			in := float64(depth(id)) * 16
			r.X, r.W = r.X+in, r.W-in
			if len(x.items(id)) > 0 {
				a := ui.Point{X: r.X + 3, Y: r.Y + r.H/2 - 4}
				line := []ui.Point{a, {X: a.X + 4, Y: a.Y + 4}, {X: a.X, Y: a.Y + 8}}
				if h.opened[id] {
					line = []ui.Point{{X: a.X - 2, Y: a.Y + 2}, {X: a.X + 2, Y: a.Y + 6}, {X: a.X + 6, Y: a.Y + 2}}
				}
				v.StrokePath([][]ui.Point{line}, 1.5, c.Theme.Ink2)
			}
			r.X, r.W = r.X+16, r.W-16
			spName(c, v, x, id, r, spMark(c, &x.nodes[id]))
		},
		Click: func(key string, p ui.Point, r ui.Rect) bool {
			id := spID(key)
			if from := r.X + float64(depth(id))*16; p.X < from-4 || p.X > from+14 {
				return false
			}
			toggle(id)
			return true
		}}
	all := append(s.sizeColumns(func(id int32) int64 { return x.nodes[x.nodes[id].Up].Bytes }),
		&ui.ListColumn{Key: "long", Title: "File size", Width: 84, Right: true, Text: func(key string) string { return spSize(x.sizes[spID(key)]) },
			Least: spSizeRoom(ui.WeightNormal, x.sizes[x.root])},
		&ui.ListColumn{Key: "files", Title: "Files", Width: 80, Right: true, Text: func(key string) string { return hpNumber(int64(x.nodes[spID(key)].Files)) },
			Least: spNumberRoom(int64(x.nodes[x.root].Files))},
		&ui.ListColumn{Key: "dirs", Title: "Folders", Width: 80, Right: true, Text: func(key string) string { return hpNumber(int64(x.nodes[spID(key)].Dirs)) },
			Least: spNumberRoom(int64(x.nodes[x.root].Dirs))}, s.whenColumn())
	cols := []*ui.ListColumn{name}
	for _, c := range all {
		if h.opt.shows(c.Key) {
			cols = append(cols, c)
		}
	}
	if h.opt.Beside == spBesideRight {
		name.Width = 240
	}
	for _, c := range cols {
		if (c.Key == "size" || c.Key == "long") && h.opt.Unit != "" {
			c.Width = 116
		}
	}
	for _, c := range cols {
		c.Less = keep
	}
	l = s.list(spViewFolders, rows, cols...)
	l.OnOpen = func(key string) { toggle(spID(key)) }
	l.OnSelect = func(key string) {
		id := spID(key)
		if h.side = id; !x.has(id, spDir) {
			h.side = x.nodes[id].Up
		}
		s.pick(id)
	}
	return l
}

// spSort orders the entries of one folder by a column of the tree.
func spSort(x *spIndex, ids []int32, by string, down bool) {
	less := func(a, b int32) bool { return x.nodes[a].Bytes < x.nodes[b].Bytes }
	switch by {
	case "name":
		less = x.before
	case "long":
		less = func(a, b int32) bool { return x.sizes[a] < x.sizes[b] }
	case "dirs":
		less = func(a, b int32) bool { return x.nodes[a].Dirs < x.nodes[b].Dirs }
	case "files":
		less = func(a, b int32) bool { return x.nodes[a].Files < x.nodes[b].Files }
	case "when":
		less = func(a, b int32) bool { return x.nodes[a].When < x.nodes[b].When }
	}
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := ids[i], ids[j]
		if down {
			return less(b, a)
		}
		return less(a, b)
	})
}

// The largest files, and the search.

func (s *mvScreen) fileFilter() ui.Widget {
	h := &s.space
	if h.field == nil {
		h.field = ui.NewTextField("Search names, or *.mp4", func(v string) { h.find.Text = strings.TrimSpace(v); s.render() })
		h.field.Search = true
	}
	h.field.Value = strings.TrimRight(h.field.Value, "\n")
	h.field.MinW, h.field.MaxW, h.field.FixedW = 0, 0, 230
	kinds := []ui.Option{{Value: "0", Text: "All kinds of files"}}
	for k := 1; k < spKindCount; k++ {
		kinds = append(kinds, ui.Option{Value: strconv.Itoa(k + 1), Text: spKindNames[k]})
	}
	kinds = append(kinds, ui.Option{Value: "1", Text: spKindNames[0]})
	kind := ui.NewSelect(kinds, strconv.Itoa(h.find.Kind), func(v string) { h.find.Kind, _ = strconv.Atoi(v); s.render() })
	ages := []ui.Option{{Value: "0", Text: "Changed at any time"}}
	for i, a := range spAges {
		ages = append(ages, ui.Option{Value: strconv.Itoa(i + 1), Text: a.Name})
	}
	age := ui.NewSelect(ages, strconv.Itoa(h.find.Age), func(v string) { h.find.Age, _ = strconv.Atoi(v); s.render() })
	for _, w := range []*ui.Select{kind, age} {
		w.PageLook, w.FixedW = true, 186
	}
	text := "Searching…"
	if h.res.view == spViewFiles && h.res.key != "" {
		f := h.res.found
		text = spSize(f.Bytes) + " in " + spCount(f.Files, "file")
		if f.Dirs > 0 {
			text += ", and " + spCount(f.Dirs, "folder")
		}
		if f.Files+f.Dirs > int64(len(f.IDs)) {
			text += fmt.Sprintf(". The largest %s are listed.", hpNumber(int64(len(f.IDs))))
		}
	}
	note := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneMuted)
	note.Shrink = true
	return ui.HBox(8, h.field, kind, age, note)
}

func (s *mvScreen) fileList() *ui.List {
	h := &s.space
	x := h.x
	rows := func() []string {
		out := make([]string, len(h.res.found.IDs))
		for i, id := range h.res.found.IDs {
			out[i] = spKey(id)
		}
		return out
	}
	cols := []*ui.ListColumn{
		{Key: "name", Title: "Name", Width: 270, Paint: func(c *ui.Ctx, v ui.Canvas, key string, r ui.Rect) {
			spName(c, v, x, spID(key), r, spMark(c, &x.nodes[spID(key)]))
		}, Less: func(a, b string) bool { return x.before(spID(a), spID(b)) }},
		{Key: "size", Title: "Size", Width: 76, Right: true, Weight: ui.WeightSemibold, Text: func(key string) string { return spSize(x.nodes[spID(key)].Bytes) },
			Least: spSizeRoom(ui.WeightSemibold, x.nodes[x.root].Bytes),
			Less:  func(a, b string) bool { return x.nodes[spID(a)].Bytes < x.nodes[spID(b)].Bytes }},
		s.whenColumn(),
		{Key: "folder", Title: "Folder", Width: 300, Text: func(key string) string { return x.path(x.nodes[spID(key)].Up) }},
	}
	l := s.list(spViewFiles, rows, cols...)
	l.Empty = "No file fits."
	return l
}

// The rings.

func (s *mvScreen) ringList() *ui.List {
	h := &s.space
	x := h.x
	rows := func() []string {
		kids := x.items(h.at)
		if len(kids) > spMostFiles {
			kids = kids[:spMostFiles]
		}
		out := make([]string, len(kids))
		for i, id := range kids {
			out[i] = spKey(id)
		}
		return out
	}
	name := &ui.ListColumn{Key: "name", Title: "Name", Width: 230, Paint: func(c *ui.Ctx, v ui.Canvas, key string, r ui.Rect) {
		spName(c, v, x, spID(key), r, spHue(&c.Theme, x.rank(h.at, spID(key))))
	}, Less: func(a, b string) bool { return x.before(spID(a), spID(b)) }}
	return s.list(spViewRings, rows, append([]*ui.ListColumn{name}, s.sizeColumns(func(id int32) int64 { return x.nodes[x.nodes[id].Up].Bytes })...)...)
}

// rank is an entry's place by size among the first in its folder, from 1.
func (x *spIndex) rank(folder, id int32) int {
	for i, k := range x.items(folder) {
		if k == id && !x.has(id, spGroup) {
			return i + 1
		}
		if i == len(spHues[0]) {
			break
		}
	}
	return 0
}

type spArc struct {
	id       int32 // -1 for the small things together
	in       int32 // the folder they are in
	ring     int
	from, to float64 // 0 to 1, clockwise from the top
	hue      int
}

// spRings draws a folder as rings: the inner one is what is in it, the next
// one what is in those, and so on.
type spRings struct {
	ui.Node
	s     *mvScreen
	x     *spIndex
	root  int32
	arcs  []spArc
	mid   ui.Point
	hole  float64
	deep  float64 // of one ring
	hover int
}

const (
	spRingCount = 3
	spRingLeast = 9.0 // pixels along the ring; what is smaller is drawn together
)

func (g *spRings) Measure(_ *ui.Ctx, a ui.Size) ui.Size {
	return ui.Size{W: a.W, H: math.Min(a.H, 420)}
}

func (g *spRings) Layout(_ *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.mid = ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	radius := math.Min(r.W, r.H)/2 - 2
	g.hole = radius * 0.3
	g.deep = (radius - g.hole) / spRingCount
	g.arcs = g.arcs[:0]
	var add func(folder int32, ring int, from, to float64, hue int)
	add = func(folder int32, ring int, from, to float64, hue int) {
		all := float64(g.x.nodes[folder].Bytes)
		if all <= 0 {
			return
		}
		at := from
		for i, k := range g.x.items(folder) {
			end := at + (to-from)*float64(g.x.nodes[k].Bytes)/all
			if (end-at)*2*math.Pi*(g.hole+g.deep*float64(ring+1)) < spRingLeast {
				// Too thin to see or hit, and so is all that follows.
				if (to-at)*2*math.Pi*(g.hole+g.deep*float64(ring+1)) >= 2 {
					g.arcs = append(g.arcs, spArc{-1, folder, ring, at, to, hue})
				}
				break
			}
			h := hue
			if ring == 0 {
				h = 0
				if i < len(spHues[0]) && !g.x.has(k, spGroup) {
					h = i + 1
				}
			}
			g.arcs = append(g.arcs, spArc{k, folder, ring, at, end, h})
			if ring+1 < spRingCount {
				add(k, ring+1, at, end, h)
			}
			at = end
		}
	}
	add(g.root, 0, 0, 1, 0)
}

func (g *spRings) at(p ui.Point) int {
	dx, dy := p.X-g.mid.X, p.Y-g.mid.Y
	far := math.Hypot(dx, dy)
	if far < g.hole || g.deep <= 0 {
		return -1
	}
	ring := int((far - g.hole) / g.deep)
	turn := math.Atan2(dx, -dy) / (2 * math.Pi)
	if turn < 0 {
		turn++
	}
	for i, a := range g.arcs {
		if a.ring == ring && turn >= a.from && turn < a.to {
			return i
		}
	}
	return -1
}

func (g *spRings) inHole(p ui.Point) bool {
	return math.Hypot(p.X-g.mid.X, p.Y-g.mid.Y) < g.hole && g.root != g.x.root
}

func (g *spRings) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		n := g.at(e.Pos)
		g.Cursor = ui.CursorArrow
		if n >= 0 || g.inHole(e.Pos) {
			g.Cursor = ui.CursorHand
		}
		if n != g.hover {
			g.hover, g.Tooltip = n, ""
			if n >= 0 {
				if a := g.arcs[n]; a.id >= 0 {
					g.Tooltip = spTip(g.x, a.id)
				} else {
					g.Tooltip = spMapRest + " in " + g.x.name(a.in) + ". Click to see it as a list."
				}
			}
			x.Invalidate()
		}
	case ui.MouseLeave:
		g.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if g.inHole(e.Pos) && e.Button == ui.ButtonLeft {
			g.s.enter(g.x.nodes[g.root].Up)
		} else if n := g.at(e.Pos); n >= 0 {
			if a := g.arcs[n]; a.id >= 0 {
				g.s.clicked(a.id, e)
			} else if e.Button == ui.ButtonLeft && e.Clicks < 2 {
				g.s.listed(a.in)
			}
		}
		return true
	}
	return false
}

func spTip(x *spIndex, id int32) string { return x.name(id) + ": " + spSize(x.nodes[id].Bytes) }

// clicked is a click on an entry of the map or the rings.
func (s *mvScreen) clicked(id int32, e *ui.Event) {
	switch {
	case e.Button == ui.ButtonRight:
		s.rowMenu(id, e.Pos)
	case e.Clicks >= 2 && s.space.x.has(id, spDir):
		s.dive(id)
	default:
		s.pick(id)
	}
}

func (g *spRings) Paint(x *ui.Ctx, c ui.Canvas) {
	t := &x.Theme
	for i, a := range g.arcs {
		in := g.hole + g.deep*float64(a.ring) + 1
		out := in + g.deep - 2
		color := ui.Mix(spHue(t, a.hue), 0.9-0.2*float64(a.ring), t.Surface)
		if a.id < 0 {
			color = ui.Mix(spHue(t, a.hue), 0.16, t.Surface)
		}
		if i == g.hover {
			color = ui.Mix(t.Ink, 0.18, color)
		}
		shape := spSector(g.mid, in, out, a.from, a.to)
		c.FillPath([][]ui.Point{shape}, color)
		if a.id >= 0 && a.id == g.s.space.sel {
			c.StrokePath([][]ui.Point{append(shape, shape[0])}, 2.5, t.Ink)
		}
	}
	bold, small := t.SansFont(15, ui.WeightBold), t.SansFont(11, ui.WeightNormal)
	write := func(f ui.Font, color ui.Color, y float64, text string) {
		text = ui.TextFits(c, f, text, g.hole*1.8)
		c.Text(f, color, g.mid.X-c.MeasureText(f, text).W/2, y, text)
	}
	write(bold, t.Ink, g.mid.Y-14, spSize(g.x.nodes[g.root].Bytes))
	if g.root != g.x.root {
		write(small, t.PrimaryText, g.mid.Y+6, "Go up")
	}
}

// spSector is the outline of a piece of a ring, with 2 px kept free beside it.
func spSector(mid ui.Point, in, out, from, to float64) []ui.Point {
	var shape []ui.Point
	arc := func(r, a, b float64) {
		gap := 1 / (2 * math.Pi * r)
		if to-from > 0.9999 {
			gap = 0
		}
		if a > b {
			gap = -gap
		}
		a, b = a+gap, b-gap
		if (b-a)*(gap+1e-12) < 0 && gap != 0 {
			a, b = (a+b)/2, (a+b)/2
		}
		steps := int(math.Abs(b-a)*2*math.Pi*r/4) + 1
		for i := 0; i <= steps; i++ {
			turn := 2 * math.Pi * (a + (b-a)*float64(i)/float64(steps))
			shape = append(shape, ui.Point{X: mid.X + r*math.Sin(turn), Y: mid.Y - r*math.Cos(turn)})
		}
	}
	arc(out, from, to)
	arc(in, to, from)
	return shape
}

// Types, age and changes.

type spBarRow struct {
	name, note string
	bytes      int64
	hue        int
}

// spBars compares a few sums, one bar each.
type spBars struct {
	ui.Node
	rows  []spBarRow
	open  func(i int)
	hover int
}

const spBarH = 46

func (b *spBars) Measure(_ *ui.Ctx, a ui.Size) ui.Size {
	return ui.Size{W: a.W, H: spBarH * float64(len(b.rows))}
}
func (b *spBars) Layout(_ *ui.Ctx, r ui.Rect) { b.Bounds = r }
func (b *spBars) rowH() float64 {
	return math.Min(spBarH, b.Bounds.H/math.Max(1, float64(len(b.rows))))
}
func (b *spBars) at(p ui.Point) int {
	if n := int((p.Y - b.Bounds.Y) / b.rowH()); b.Bounds.Contains(p) && n < len(b.rows) && b.rows[n].bytes > 0 {
		return n
	}
	return -1
}

func (b *spBars) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if n := b.at(e.Pos); n != b.hover {
			b.hover, b.Cursor = n, ui.CursorArrow
			if n >= 0 {
				b.Cursor = ui.CursorHand
			}
			x.Invalidate()
		}
	case ui.MouseLeave:
		b.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case ui.MouseUp:
		if n := b.at(e.Pos); n >= 0 && e.Button == ui.ButtonLeft {
			b.open(n)
			return true
		}
	}
	return false
}

func (b *spBars) Paint(x *ui.Ctx, c ui.Canvas) {
	t := &x.Theme
	most := int64(1)
	for _, r := range b.rows {
		if r.bytes > most {
			most = r.bytes
		}
	}
	name, small := t.SansFont(12.5, ui.WeightSemibold), t.SansFont(12, ui.WeightNormal)
	for i, row := range b.rows {
		r := ui.Rect{X: b.Bounds.X, Y: b.Bounds.Y + float64(i)*b.rowH(), W: b.Bounds.W, H: b.rowH()}
		if i == b.hover {
			c.FillRoundRect(r, 6, t.Surface2)
		}
		line := r.Y + (r.H-34)/2
		c.Text(name, t.Ink, r.X+6, line, row.name)
		size := spSize(row.bytes)
		w := c.MeasureText(name, size).W
		c.Text(name, t.Ink, r.Right()-6-w, line, size)
		if note := c.MeasureText(small, row.note).W; note+w+c.MeasureText(name, row.name).W+40 < r.W {
			c.Text(small, t.Ink2, r.Right()-16-w-note, line+0.5, row.note)
		}
		bar := ui.Rect{X: r.X + 6, Y: line + 21, W: r.W - 12, H: 10}
		c.FillRoundRect(bar, 4, t.Surface3)
		if row.bytes > 0 {
			bar.W = math.Max(4, bar.W*float64(row.bytes)/float64(most))
			c.FillRoundRect(bar, math.Min(4, bar.W/2), spHue(t, row.hue))
		}
	}
}

func (s *mvScreen) kindBars() *spBars {
	h := &s.space
	b := &spBars{hover: -1}
	var kinds []int
	for k := 1; k <= spKindCount; k++ {
		sum := h.res.types.Kinds[k%spKindCount]
		kinds = append(kinds, k%spKindCount)
		b.rows = append(b.rows, spBarRow{sum.Name, spCount(sum.Files, "file"), sum.Bytes, k % spKindCount})
	}
	b.open = func(i int) { s.showFiles(spFilter{Kind: kinds[i] + 1}) }
	return b
}

// showFiles opens the list of files with a filter.
func (s *mvScreen) showFiles(f spFilter) {
	h := &s.space
	h.find, h.view, h.sel = f, spViewFiles, -1
	if h.field != nil {
		h.field.SetValue(f.Text)
	} else if f.Text != "" {
		s.fileFilter()
		h.field.SetValue(f.Text)
	}
	if l := h.lists[spViewFiles]; l != nil {
		l.ToStart()
	}
	s.render()
}

func (s *mvScreen) typeList() *ui.List {
	h := &s.space
	row := func(key string) *spSum {
		if n := int(spID(key)); n >= 0 && n < len(h.res.types.Extensions) {
			return &h.res.types.Extensions[n]
		}
		return &spSum{}
	}
	rows := func() []string {
		n := len(h.res.types.Extensions)
		if n > spMostFiles {
			n = spMostFiles
		}
		out := make([]string, n)
		for i := range out {
			out[i] = strconv.Itoa(i)
		}
		return out
	}
	title := func(e *spSum) string {
		if e.Name == "" {
			return "No ending"
		}
		return "." + e.Name
	}
	l := s.list(spViewTypes, rows,
		&ui.ListColumn{Key: "name", Title: "Type", Width: 130, Text: func(key string) string { return title(row(key)) }, Paint: func(x *ui.Ctx, c ui.Canvas, key string, r ui.Rect) {
			e := row(key)
			c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y + (r.H-10)/2, W: 10, H: 10}, 3, spHue(&x.Theme, int(e.Kind)))
			f := x.Theme.SansFont(12.5, ui.WeightNormal)
			ui.TextCentered(c, f, x.Theme.Ink, r.X+18, r, ui.TextFits(c, f, title(e), r.W-18))
		}},
		&ui.ListColumn{Key: "share", Title: "Share", Width: 110, Paint: func(x *ui.Ctx, c ui.Canvas, key string, r ui.Rect) {
			e := row(key)
			spShare(x, c, r, float64(e.Bytes)/math.Max(1, float64(h.x.nodes[h.at].Bytes)), spHue(&x.Theme, int(e.Kind)))
		}, Less: func(a, b string) bool { return row(a).Bytes < row(b).Bytes }},
		&ui.ListColumn{Key: "size", Title: "Size", Width: 76, Right: true, Weight: ui.WeightSemibold, Text: func(key string) string { return spSize(row(key).Bytes) },
			Least: spSizeRoom(ui.WeightSemibold, h.x.nodes[h.x.root].Bytes),
			Less:  func(a, b string) bool { return row(a).Bytes < row(b).Bytes }},
		&ui.ListColumn{Key: "files", Title: "Files", Width: 80, Right: true, Text: func(key string) string { return hpNumber(row(key).Files) },
			Least: spNumberRoom(int64(h.x.nodes[h.x.root].Files)),
			Less:  func(a, b string) bool { return row(a).Files < row(b).Files }})
	l.Selected, l.OnSelect, l.OnContext = "", nil, nil // its rows are types, not files
	l.OnOpen = func(key string) {
		if e := row(key); e.Name != "" {
			s.showFiles(spFilter{Text: "*." + e.Name})
		}
	}
	return l
}

func (s *mvScreen) agePage() []ui.Widget {
	h := &s.space
	b := &spBars{hover: -1}
	old, all := int64(0), int64(0)
	for i, a := range h.res.ages {
		b.rows = append(b.rows, spBarRow{a.Name, spCount(a.Files, "file"), a.Bytes, 1})
		all += a.Bytes
		if spAges[i].From >= 730 {
			old += a.Bytes
		}
	}
	b.open = func(i int) { s.showFiles(spFilter{Age: i + 1}) }
	text := "When the files here were last changed. None is older than two years."
	if old > 0 {
		text = fmt.Sprintf("When the files here were last changed. %s of %s have not changed for two years or more.", spSize(old), spSize(all))
	}
	return []ui.Widget{mvText(text, 13, ui.WeightNormal, ui.ToneMuted), mvCard(b)}
}

func (s *mvScreen) changePage(fill func(ui.Widget) ui.Widget) []ui.Widget {
	h := &s.space
	past := h.scan.Past
	if len(past) == 0 {
		return []ui.Widget{ui.Notice("about", "This is the first look at "+spPlace(h.letter)+". Drive Toolkit remembers it. When you open this page again another day, it shows what grew and what shrank since.", ui.ToneMuted)}
	}
	var options []ui.Option
	for i := len(past) - 1; i >= 0; i-- {
		options = append(options, ui.Option{Value: strconv.Itoa(i), Text: uiWhen(past[i].When)})
	}
	with := s.comparedWith()
	when := ui.NewSelect(options, strconv.Itoa(with), func(v string) { h.past, _ = strconv.Atoi(v); s.render() })
	when.PageLook, when.FixedW = true, 200
	by := h.x.nodes[h.x.root].Bytes - past[with].Used
	text := fmt.Sprintf("%s uses %s more now.", spPlace(h.letter), spSize(by))
	if by < 0 {
		text = fmt.Sprintf("%s uses %s less now.", spPlace(h.letter), spSize(-by))
	} else if by < growMiB {
		text = spPlace(h.letter) + " uses as much as then."
	}
	note := mvText(text+" A folder's number counts what is in it.", 12.5, ui.WeightNormal, ui.ToneMuted)
	note.Grow, note.Shrink = 1, true
	page := []ui.Widget{ui.HBox(8, ui.Text("Compare with", 12.5, ui.WeightNormal, ui.ToneText), when, note)}
	if !s.ask() {
		return page
	}
	list := h.res.changes
	if len(list) == 0 {
		return append(page, mvText("Nothing here changed by more than "+spSize(spChangeLess)+".", 13, ui.WeightNormal, ui.ToneMuted))
	}
	row := func(key string) *spChange {
		if n := int(spID(key)); n >= 0 && n < len(h.res.changes) {
			return &h.res.changes[n]
		}
		return &spChange{ID: -1}
	}
	l := s.list(spViewChanges, func() []string {
		out := make([]string, len(h.res.changes))
		for i := range out {
			out[i] = strconv.Itoa(i)
		}
		return out
	},
		&ui.ListColumn{Key: "name", Title: "Where", Width: 400, Text: func(key string) string {
			if c := row(key); c.ID < 0 {
				return c.Path + " (gone)"
			}
			return row(key).Path
		}},
		// Growth goes right from the middle and is orange, the rest left and blue.
		&ui.ListColumn{Key: "bar", Title: "Less · More", Width: 150, Paint: func(x *ui.Ctx, c ui.Canvas, key string, r ui.Rect) {
			by, most := row(key).by(), spAbs(row("0").by())
			mid := r.X + r.W/2
			long := math.Max(2, r.W/2*float64(spAbs(by))/math.Max(1, float64(most)))
			bar := ui.Rect{X: mid + 1, Y: r.Y + (r.H-8)/2, W: long, H: 8}
			hue := 2
			if by < 0 {
				bar.X, hue = mid-1-long, 1
			}
			c.FillRoundRect(bar, math.Min(3, long/2), spHue(&x.Theme, hue))
			c.FillRect(ui.Rect{X: mid - 0.5, Y: r.Y, W: 1, H: r.H}, x.Theme.LineStrong)
		}, Less: func(a, b string) bool { return row(a).by() < row(b).by() }},
		&ui.ListColumn{Key: "size", Title: "Change", Width: 84, Right: true, Weight: ui.WeightSemibold, Text: func(key string) string { return spMore(row(key).by()) },
			Least: spRoom(ui.WeightSemibold, func() []string {
				return []string{spMore(h.x.nodes[h.x.root].Bytes), spMore(-1023 * growMiB), spMore(1023*growGiB + growGiB*9/10)}
			}),
			Less: func(a, b string) bool { return spAbs(row(a).by()) < spAbs(row(b).by()) }},
		&ui.ListColumn{Key: "now", Title: "Now", Width: 76, Right: true, Text: func(key string) string { return spSize(row(key).Now) },
			Least: spSizeRoom(ui.WeightNormal, h.x.nodes[h.x.root].Bytes),
			Less:  func(a, b string) bool { return row(a).Now < row(b).Now }})
	l.Selected = ""
	for i, c := range list {
		if c.ID >= 0 && c.ID == h.sel {
			l.Selected = strconv.Itoa(i)
		}
	}
	id := func(key string) int32 { return row(key).ID }
	l.OnSelect = func(key string) { s.pick(id(key)) }
	l.OnContext = func(key string, p ui.Point) { s.rowMenu(id(key), p) }
	l.OnOpen = func(key string) {
		if i := id(key); i >= 0 {
			if !h.x.has(i, spDir) {
				i = h.x.nodes[i].Up
			}
			h.view = spViewFolders
			s.enter(i)
		}
	}
	return append(page, fill(l))
}
