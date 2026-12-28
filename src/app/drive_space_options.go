//go:build drivetoolkit

package main

// How the Space page shows a scan is each person's choice (rule 456).

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

const (
	spDetailSimple = iota
	spDetailMore
	spDetailAll
)

const (
	spBesideRight = iota
	spBesideBelow
	spBesideOff
)

// spOptions is kept in window.json; its zero value is how the page looks at
// first.
type spOptions struct {
	Detail  int      `json:"detail,omitempty"`
	Free    bool     `json:"free,omitempty"`   // the map shows a drive's free space too
	Small   bool     `json:"small,omitempty"`  // as a narrow strip, so that what is used gets the room
	Beside  int      `json:"beside,omitempty"` // where the map stands in the view of folders
	Unit    string   `json:"unit,omitempty"`
	Every   bool     `json:"every,omitempty"` // a file with several names counts at each
	Columns []string `json:"columns,omitempty"`
}

const mvPrefSpace = "space"

// spColumns are the ones a person can choose, in their order.
var spColumns = []struct{ Key, Name string }{
	{"share", "Share of the folder it is in"},
	{"size", "Size on the drive"},
	{"long", "File size, as Explorer shows it"},
	{"files", "Number of files"},
	{"dirs", "Number of folders"},
	{"when", "Last changed"},
}

var spUsualColumns = []string{"share", "size", "files", "when"}

func (o *spOptions) shows(column string) bool {
	list := o.Columns
	if len(list) == 0 {
		if list = spUsualColumns; o.Beside == spBesideRight {
			list = list[:3] // no room for dates
		}
	}
	for _, c := range list {
		if c == column {
			return true
		}
	}
	return false
}

func (o *spOptions) load(p *mvPrefs) {
	*o = spOptions{}
	p.get(mvPrefSpace, o)
	if o.Detail < 0 || o.Detail > spDetailAll {
		o.Detail = spDetailSimple
	}
	if o.Beside < 0 || o.Beside > spBesideOff {
		o.Beside = spBesideRight
	}
	if o.Unit != "GB" && o.Unit != "MB" && o.Unit != "KB" {
		o.Unit = ""
	}
	spUnit.Store(o.Unit)
}

// spaceOptions changes how the page looks; every choice shows at once.
func (s *mvScreen) spaceOptions() {
	h := &s.space
	o := &h.opt
	changed := func() {
		spUnit.Store(o.Unit)
		if err := s.shell.Prefs.set(mvPrefSpace, o); err != nil {
			s.shell.toast.Notice("The choice could not be saved: "+err.Error(), true)
		}
		delete(h.lists, spViewFolders) // its columns may be others
		s.countNames()
		s.render()
	}
	pick := func(names []string, at int, on func(int)) ui.Widget {
		seg := ui.NewSegSwitch(names, nil)
		seg.Active = at
		seg.OnPick = func(i int) { seg.Active = i; on(i); changed() }
		return ui.HBox(0, seg, ui.Spacer())
	}
	head := func(text string) ui.Widget { return mvText(text, 13, ui.WeightSemibold, ui.ToneText) }
	units := []string{"", "GB", "MB", "KB"}
	unit := 0
	for i, u := range units {
		if u == o.Unit {
			unit = i
		}
	}
	free := ui.NewCheckbox("Show the free space of a drive too", o.Free, func(on bool) { o.Free = on; changed() })
	small := ui.NewCheckbox("Keep the free space small, so that what is used gets the room", o.Small, func(on bool) { o.Small = on; changed() })
	small.Disabled = !o.Free
	free.OnChange = func(on bool) { o.Free, small.Disabled = on, !on; changed() }
	every := ui.NewCheckbox("Count a file at each of its names, as some other programs do", o.Every, func(on bool) { o.Every = on; changed() })
	every.Tooltip = "Folders then show more than they really take. Use it to compare sizes with such a program."
	left, right := ui.VBox(6), ui.VBox(6)
	for i, c := range spColumns {
		key := c.Key
		tick := ui.NewCheckbox(c.Name, o.shows(key), func(on bool) {
			var list []string
			for _, c := range spColumns {
				if c.Key == key && on || c.Key != key && o.shows(c.Key) {
					list = append(list, c.Key)
				}
			}
			if len(list) == 0 {
				list = []string{"none"} // only the names
			}
			o.Columns = list
			changed()
		})
		if i%2 == 0 {
			left.Children = append(left.Children, tick)
		} else {
			right.Children = append(right.Children, tick)
		}
	}
	left.Grow, right.Grow = 1, 1
	done := ui.PrimaryButton("Done", nil)
	d := ui.NewDialog("What the Space page shows", ui.VBox(9,
		head("Map"), pick([]string{"Simple", "More blocks", "All that fits"}, o.Detail, func(i int) { o.Detail = i }), free, small,
		head("Map in the Folders view"), pick([]string{"On the right", "Below", "Hidden"}, o.Beside, func(i int) { o.Beside = i }),
		head("Columns in the Folders view"), ui.HBox(12, left, right),
		head("Sizes"), pick([]string{"Fitting unit", "GB", "MB", "KB"}, unit, func(i int) { o.Unit = units[i] }), every), done)
	done.OnClick = d.Close
	d.Width = 560
	d.Show(s.Ctx())
	s.Ctx().Focus(done)
	s.Relay()
}

// freeRoom is the free space the map shows for the whole drive.
func (s *mvScreen) freeRoom(root int32) int64 {
	h := &s.space
	if !h.opt.Free || spIsFolder(h.letter) || root != h.x.root {
		return 0
	}
	return s.volume().Free
}

// spFree is the block of a drive's free space beside a map. It has its true
// share of the area, or it is a strip that still says how much is free.
type spFree struct {
	r     ui.Rect
	bytes int64
	small bool
	folds bool // a click changes its size
}

const spFreeHover = -2 // the pointer is over the free space

// split gives the free space its part of r and returns the rest.
func (f *spFree) split(x *ui.Ctx, r ui.Rect, used int64) ui.Rect {
	f.r, f.folds = ui.Rect{}, false
	if f.bytes <= 0 || used <= 0 {
		return r
	}
	w := math.Round(r.W * float64(f.bytes) / float64(f.bytes+used))
	strip := math.Ceil(math.Max(x.Measure(x.Theme.SansFont(12.5, ui.WeightNormal), spSize(f.bytes)).W, x.Measure(x.Theme.SansFont(13, ui.WeightSemibold), "Free").W+16)) + 20
	if f.folds = w > strip; f.folds && f.small {
		w = strip
	}
	f.r = ui.Rect{X: r.Right() - w, Y: r.Y, W: w, H: r.H}
	return ui.Rect{X: r.X, Y: r.Y, W: math.Max(1, r.W-w-6), H: r.H}
}

func (f *spFree) over(p ui.Point) bool { return f.folds && f.r.Contains(p) }

func (f *spFree) tip() string {
	if f.small {
		return "Free space: " + spSize(f.bytes) + ". Click to show it at its true size."
	}
	return "Free space: " + spSize(f.bytes) + ". Click to make it small, so that what is used gets the room."
}

func (f *spFree) paint(x *ui.Ctx, c ui.Canvas, hover bool) {
	r := f.r
	if r.W < 3 {
		return
	}
	th := &x.Theme
	line := th.LineStrong
	if hover {
		line = th.Ink2
	}
	c.StrokeRoundRect(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, math.Min(8, r.W/2-1), 1, line)
	name, small := th.SansFont(13, ui.WeightSemibold), th.SansFont(12.5, ui.WeightNormal)
	if c.MeasureText(name, "Free").W+18 <= r.W {
		c.Text(name, th.Ink2, r.X+9, r.Y+8, "Free")
		if c.MeasureText(small, spSize(f.bytes)).W+16 <= r.W {
			c.Text(small, th.Ink2, r.X+9, r.Y+25, spSize(f.bytes))
		}
	}
	if f.folds {
		// An arrow to the side that its edge moves to.
		at, d := ui.Point{X: r.Right() - 14, Y: r.Y + 13}, 4.0
		if f.small {
			d = -4
		}
		c.StrokePath([][]ui.Point{{{X: at.X - d/2, Y: at.Y - 4}, {X: at.X + d/2, Y: at.Y}, {X: at.X - d/2, Y: at.Y + 4}}}, 1.5, th.Ink2)
	}
}

// foldFree makes the block of free space small, or shows it at its true size.
// The choice stays for every drive.
func (s *mvScreen) foldFree() {
	o := &s.space.opt
	o.Small = !o.Small
	if err := s.shell.Prefs.set(mvPrefSpace, o); err != nil {
		s.shell.toast.Notice("The choice could not be saved: "+err.Error(), true)
	}
	s.render()
}

// mapOf draws a folder with the detail that was chosen. side is the map in
// the view of folders.
func (s *mvScreen) mapOf(root int32, side bool) ui.Widget {
	h := &s.space
	if h.opt.Detail == spDetailAll {
		// Down to single files, as small as can still be pointed at.
		return &spDeep{s: s, x: h.x, root: root, side: side, free: spFree{bytes: s.freeRoom(root), small: h.opt.Small}, hover: -1}
	}
	t := &spTree{s: s, x: h.x, root: root, side: side, free: spFree{bytes: s.freeRoom(root), small: h.opt.Small}, hover: -1, blocks: spMapBlocks, inside: spMapInside}
	if h.opt.Detail == spDetailMore {
		t.blocks, t.inside, t.cuts = 3*spMapBlocks, 3*spMapInside, true
	}
	return t
}

// clickedMap is a click in a map. In the view of folders the list follows it.
func (s *mvScreen) clickedMap(side bool, id int32, e *ui.Event) {
	h := &s.space
	h.rest = nil
	if !side {
		s.clicked(id, e)
		return
	}
	s.reveal(id)
	switch {
	case e.Button == ui.ButtonRight:
		s.rowMenu(id, e.Pos)
	case e.Clicks >= 2 && h.x.has(id, spDir):
		h.side, h.sel = id, id
		s.render()
	default:
		s.pick(id)
	}
}

// spRest is what a map shows as one block, because each thing in it is too
// small to draw there.
type spRest struct {
	in    int32 // the folder
	bytes int64
	n     int
}

// pickRest shows below the map what a block of small things stands for.
func (s *mvScreen) pickRest(r spRest) {
	h := &s.space
	if h.rest != nil && *h.rest == r {
		return
	}
	h.rest, h.sel, s.say = &r, -1, ""
	s.render()
}

func (r spRest) tip(x *spIndex) string {
	return spMapRest + " in " + x.name(r.in) + ": " + spSize(r.bytes) + " in " + spCount(int64(r.n), "item")
}

// reveal opens the folders above an entry in the list.
func (s *mvScreen) reveal(id int32) {
	h := &s.space
	for up := h.x.nodes[id].Up; up != h.at && up != h.x.root; up = h.x.nodes[up].Up {
		h.opened[up] = true
	}
}

// sideRoot is the folder the map in the view of folders shows: the picked
// one, or the one a picked file is in.
func (s *mvScreen) sideRoot() int32 {
	h := &s.space
	if h.side >= 0 && len(h.x.items(h.side)) > 0 {
		return h.side
	}
	return h.at
}

// foldersView is the list of folders with a map beside it.
func (s *mvScreen) foldersView() ui.Widget {
	h := &s.space
	list := s.folderList()
	if h.opt.Beside == spBesideOff {
		return list
	}
	list.Grow, list.Shrink = 12, true
	if len(list.Columns) > 4 {
		list.Grow = 16 // so that the names keep their room
	}
	pic := s.mapOf(s.sideRoot(), true)
	pic.Base().Grow, pic.Base().Shrink = 9, true
	box := ui.HBox(12, list, pic)
	if h.opt.Beside == spBesideBelow {
		box = ui.VBox(12, list, pic)
		list.Grow, pic.Base().Grow = 5, 4
	}
	box.Align = ui.AlignStretch
	return box
}

const spMostLevels = 5

// openLevels opens the list of folders so many levels deep.
func (s *mvScreen) openLevels(levels int) {
	h := &s.space
	h.opened = map[int32]bool{}
	level := []int32{h.at}
	for n := 1; n < levels; n++ {
		var next []int32
		for _, up := range level {
			for _, k := range h.x.items(up) {
				if len(h.opened) < spMostRows && h.x.has(k, spDir) && len(h.x.items(k)) > 0 {
					h.opened[k] = true
					next = append(next, k)
				}
			}
		}
		level = next
	}
	s.render()
}

func (s *mvScreen) levelPick() ui.Widget {
	options := []ui.Option{{Value: "", Text: "Open levels…"}, {Value: "1", Text: "Close all"}}
	for n := 2; n <= spMostLevels; n++ {
		options = append(options, ui.Option{Value: strconv.Itoa(n), Text: strconv.Itoa(n) + " levels"})
	}
	w := ui.NewSelect(options, "", func(v string) {
		if n, err := strconv.Atoi(v); err == nil {
			s.openLevels(n)
		}
	})
	w.PageLook, w.FixedW = true, 130
	return w
}

// facts says what is known about the scan as a whole, at the bottom of the
// page.
func (s *mvScreen) scanFacts() []ui.Widget {
	h := &s.space
	n := h.x.nodes[h.x.root]
	var parts []string
	if v := s.volume(); !spIsFolder(h.letter) && v.Bytes > 0 {
		parts = append(parts, spSize(v.Free)+" free of "+spSize(v.Bytes))
	}
	parts = append(parts, spCount(int64(n.Files), "file"), spCount(int64(n.Dirs), "folder"))
	if h.scan.Cluster >= 1024 {
		parts = append(parts, fmt.Sprintf("clusters of %d KB", h.scan.Cluster/1024))
	}
	line := ui.Text(strings.Join(parts, " · "), 12.5, ui.WeightNormal, ui.ToneMuted)
	line.Shrink = true
	out := []ui.Widget{line}
	if h.x.shut > 0 {
		out = append(out, ui.NewLinkButton(spCount(int64(h.x.shut), "folder")+" not opened", s.showShut))
	}
	if h.x.again >= 100*growMiB {
		out = append(out, ui.NewLinkButton("Other programs may show more", s.showAgain))
	}
	return append(out, ui.Spacer())
}

func (s *mvScreen) spaceNote(title string, body ...ui.Widget) *ui.Dialog {
	ok := ui.PrimaryButton("OK", nil)
	d := ui.NewDialog(title, ui.VBox(10, body...), ok)
	ok.OnClick = d.Close
	d.Width = 640
	d.Show(s.Ctx())
	s.Ctx().Focus(ok)
	s.Relay()
	return d
}

// showAgain explains why the sum differs from other programs' one.
func (s *mvScreen) showAgain() {
	x := s.space.x
	all := x.base().nodes[x.root].Bytes
	count := ui.NewCheckbox("Count every name here too, to compare", s.space.opt.Every, func(on bool) {
		s.space.opt.Every = on
		if err := s.shell.Prefs.set(mvPrefSpace, &s.space.opt); err != nil {
			s.shell.toast.Notice("The choice could not be saved: "+err.Error(), true)
		}
		s.countNames()
		s.render()
	})
	s.spaceNote("Why other programs can show more",
		mvText(fmt.Sprintf("Windows and some programs give one file several names, for example in WinSxS, WindowsApps and Microsoft Edge. It is on the drive once, so Drive Toolkit counts it once, in one of those folders: %s.", spSize(all)), 13, ui.WeightNormal, ui.ToneText),
		mvText(fmt.Sprintf("A program that counts each name shows about %s more here, %s in all. That room is not really in use. Click a folder to see both sizes of it.", spSize(x.again), spSize(all+x.again)), 13, ui.WeightNormal, ui.ToneText), count)
}

const spMostShut = 1000

// showShut lists the folders Windows did not let the scan look into.
func (s *mvScreen) showShut() {
	x := s.space.x
	var keys []string
	for i := range x.nodes {
		if x.nodes[i].Flags&(spUsed|spShut) == spUsed|spShut && len(keys) < spMostShut {
			keys = append(keys, spKey(int32(i)))
		}
	}
	path := func(key string) string { return x.path(spID(key)) }
	list := ui.NewList([]*ui.ListColumn{{Key: "path", Title: "Folder", Width: 560, Text: path}}, func() []string { return keys })
	list.RowH, list.FixedH = 28, 300
	list.OnContext = func(key string, p ui.Point) {
		ui.OpenRowMenu(s.Ctx(), p, []ui.MenuItem{{Text: "Copy path", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), path(key), "Path") }}}, nil)
	}
	text := "Windows did not let Drive Toolkit look into these folders, so what is in them is not counted by name."
	if s.shell.Limited {
		text += " Restart as administrator to see most of them."
	}
	s.spaceNote("Folders that were not opened", mvText(text, 13, ui.WeightNormal, ui.ToneText), list)
}
