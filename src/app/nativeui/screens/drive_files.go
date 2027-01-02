package screens

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Drive Inspector's sections for a drive copied as files: Copy
// verification (renderDriveInspectorVerify) and the files waiting for
// cutover or not copied (renderDriveInspectorFiles), plus Retry shadow copy.

var (
	segCopy   = ui.Hex("#1d8a52")
	segActive = ui.Hex("#2563eb")
	segVSS    = ui.Hex("#d08a14")
	segSys    = ui.Hex("#94a3b8")
)

type cmpSeg struct {
	Bytes int64
	Color ui.Color
}

// cmpTrack is .drive-insp-cmp-item: a name, a total and a bar of segments
// scaled against the largest size shown.
type cmpTrack struct {
	ui.Node
	Name, Total string
	Segs        []cmpSeg
	Max         int64
}

func (t *cmpTrack) font(x *ui.Ctx) ui.Font {
	return x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightSemibold)
}
func (t *cmpTrack) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: math.Ceil(x.Measure(t.font(x), "Ag").H) + 4 + 10}
}
func (t *cmpTrack) Event(*ui.Ctx, *ui.Event) bool { return false }
func (t *cmpTrack) Layout(_ *ui.Ctx, r ui.Rect)   { t.Bounds = r }
func (t *cmpTrack) Paint(x *ui.Ctx, c ui.Canvas) {
	th, f, b := x.Theme, t.font(x), t.Bounds
	tot := c.MeasureText(f, t.Total).W
	c.Text(f, th.Themed(ui.Hex("#101828"), ui.TwinText), b.X+b.W-tot, b.Y, t.Total)
	c.Text(f, th.Themed(ui.Hex("#344054"), ui.TwinText), b.X, b.Y, ui.TextFits(c, f, t.Name, b.W-tot-8))
	tr := ui.Rect{X: b.X, Y: b.Y + b.H - 10, W: b.W, H: 10}
	c.FillRoundRect(tr, 5, th.Themed(ui.Hex("#f0f3f8"), ui.TwinFill))
	c.PushClip(tr)
	in := tr.Inset(ui.Uniform(1))
	at, max := in.X, float64(t.Max)
	if max < 1 {
		max = 1
	}
	for _, s := range t.Segs {
		if s.Bytes <= 0 {
			continue
		}
		w := math.Max(3, in.W*math.Max(1.5, math.Min(100, float64(s.Bytes)*100/max))/100)
		if at+w > in.X+in.W {
			w = in.X + in.W - at
		}
		if w <= 0 {
			break
		}
		c.FillRect(ui.Rect{X: at, Y: in.Y, W: w, H: in.H}, s.Color)
		at += w + 1
	}
	c.PopClip()
	c.StrokeRoundRect(tr, 5, 1, th.Themed(inspLine, ui.TwinFill))
}

// legendDot is .simm-tip-dot.
type legendDot struct {
	ui.Node
	Color ui.Color
}

func (d *legendDot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 8, H: 8} }
func (d *legendDot) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (d *legendDot) Layout(_ *ui.Ctx, r ui.Rect)      { d.Bounds = r }
func (d *legendDot) Paint(_ *ui.Ctx, c ui.Canvas)     { c.FillRoundRect(d.Bounds, 2, d.Color) }

// oneLine is a label cut with an ellipsis (white-space:nowrap with
// text-overflow:ellipsis); the whole text is its tooltip.
type oneLine struct {
	ui.Node
	Text  string
	Size  float64
	Mono  bool
	Color ui.Color
}

func (l *oneLine) font(x *ui.Ctx) ui.Font {
	if l.Mono {
		return x.Theme.MonoFont(x.FzSize(l.Size, 11), ui.WeightNormal)
	}
	return x.Theme.SansFont(x.FzSize(l.Size, 11), ui.WeightSemibold)
}
func (l *oneLine) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	m := x.Measure(l.font(x), l.Text)
	w := m.W
	if avail.W > 0 && w > avail.W {
		w = avail.W
	}
	return ui.Size{W: w, H: math.Ceil(ui.LineHeight(l.font(x)))}
}
func (l *oneLine) Event(*ui.Ctx, *ui.Event) bool { return false }
func (l *oneLine) Layout(_ *ui.Ctx, r ui.Rect)   { l.Bounds = r; l.Tooltip = l.Text }
func (l *oneLine) Paint(x *ui.Ctx, c ui.Canvas) {
	f := l.font(x)
	c.Text(f, x.Theme.Themed(l.Color, ui.TwinText), l.Bounds.X, l.Bounds.Y, ui.TextFits(c, f, l.Text, l.Bounds.W))
}

func vLabel(s string) *ui.Label {
	l := ui.Text(s, 11, ui.WeightSemibold, ui.ToneMuted)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
	return l
}

func vNote(s string) ui.Widget {
	l := least(ui.Text(s, 12, ui.WeightNormal, ui.ToneMuted), 11)
	l.Wrap = true
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
	b := ui.VBox(0, l)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 6}, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(true, false, false, false)}
	}
	return b
}

func filesWord(n int64) string {
	if n == 1 {
		return "file"
	}
	return "files"
}

// VerifyRows is renderDriveInspectorVerify's rows and note, without the
// bars (tests read them).
func VerifyRows(p VSPair, dest string) (rows [][2]string, notes []string) {
	b := func(v int64) string { return BytesShort(float64(v)) }
	staged := p.System && p.Dest != ""
	hasPass := rpTime(p.LastPass) != "" || rpTime(p.LastOK) != "" || p.FinalOK
	ex := ExcludedOf(p)
	if comparingStage(p) {
		if ex == nil && p.UsedBytes > 0 {
			rows = append(rows, [2]string{"Source drive", b(p.UsedBytes) + " used"})
		}
		if ex == nil && p.DestUsed > 0 {
			rows = append(rows, [2]string{"Staged on " + dest, b(p.DestUsed)})
		}
		if l := currentListing(p); l != nil {
			rows = append(rows, [2]string{"Files listed this pass", formatCount(int(l.Files)) + " files (" + b(l.Bytes) + ")"})
		}
		v := "Waiting for a successful comparison of the existing files."
		if p.State == "running" {
			v = "Comparing existing files. Verified totals appear when the pass finishes."
		}
		rows = append(rows, [2]string{"Verification", v})
		if ex != nil {
			notes = append(notes, ex.DetailNote)
		}
		return
	}
	tf, sb := p.Files, p.SourceBytes
	if tf > 0 || sb > 0 {
		var s string
		switch {
		case tf > 0 && sb > 0:
			s = formatCount(int(tf)) + " " + filesWord(tf) + " (" + b(sb) + ")"
		case tf > 0:
			s = formatCount(int(tf)) + " " + filesWord(tf)
		default:
			s = b(sb)
		}
		rows = append(rows, [2]string{"Copyable files on source", s})
	}
	sf, sbt := p.SyncedFiles, p.SyncedBytes
	if sf > 0 || sbt > 0 || (hasPass && (tf > 0 || sb > 0) && p.DestUsed > 0) {
		var parts []string
		paren := ""
		if sbt > 0 {
			paren = " (" + b(sbt) + ")"
		}
		switch {
		case sf > 0 && tf > 0:
			parts = append(parts, formatCount(int(sf))+" of "+formatCount(int(tf))+" files"+paren)
		case sf > 0:
			parts = append(parts, formatCount(int(sf))+" "+filesWord(sf)+paren)
		case sbt > 0:
			parts = append(parts, b(sbt))
		}
		if p.DestUsed > 0 && !staged {
			parts = append(parts, b(p.DestUsed)+" used on drive")
		}
		if len(parts) > 0 {
			on := "Verified on "
			if halfText(p, time.Time{}) != "" {
				on = "Verified before the stop on "
			}
			rows = append(rows, [2]string{on + dest, strings.Join(parts, ", ")})
		}
	}
	if staged && p.DestUsed > 0 {
		rows = append(rows, [2]string{"Estimated space for staged files", b(p.DestUsed)})
		notes = append(notes, "Verified totals add up file sizes. The space estimate uses changes in Windows drive usage, including other activity on "+dest+".")
	}
	snaps := int64(len(p.SnapFiles))
	if hasPass && (p.Copied > 0 || p.Bytes > 0 || p.SkippedFiles > 0 || p.SkippedBytes > 0 || snaps > 0 || p.SnapBytes > 0) {
		lp := formatCount(int(p.Copied)) + " " + filesWord(p.Copied) + " changed"
		if p.Bytes > 0 {
			lp += " (" + b(p.Bytes) + ")"
		}
		parts := []string{lp}
		if p.SkippedFiles > 0 || p.SkippedBytes > 0 {
			parts = append(parts, formatCount(int(p.SkippedFiles))+" already up to date")
		}
		if snaps > 0 || p.SnapBytes > 0 {
			s := formatCount(int(snaps)) + " open " + filesWord(snaps) + " from shadow copy"
			if p.SnapBytes > 0 {
				s += " (" + b(p.SnapBytes) + ")"
			}
			parts = append(parts, s)
		}
		rows = append(rows, [2]string{"Last pass", strings.Join(parts, ", ")})
	}
	if ex != nil {
		notes = append(notes, ex.DetailNote)
	}
	return
}

// verifyBox builds the Copy verification box for a file item; nil hides
// the section.
func verifyBox(it DriveItem, dest string) ui.Widget {
	p := *it.Pair
	b := func(v int64) string { return BytesShort(float64(v)) }
	box := ui.VBox(6)
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 9, Right: 11, Bottom: 9, Left: 11}, BorderW: 1, Radius: 9,
			Border: x.Theme.Themed(inspLine, ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill)}
	}
	ex := ExcludedOf(p)
	hasPass := rpTime(p.LastPass) != "" || rpTime(p.LastOK) != "" || p.FinalOK
	if ex != nil && ex.Used > 0 {
		max := ex.Used
		for _, v := range []int64{p.DestUsed, ex.Verified} {
			if v > max {
				max = v
			}
		}
		copyCol := segCopy
		if it.Tone == "active" {
			copyCol = segActive
		}
		src := "Source drive"
		if p.Letter != "" {
			src = "Source " + p.Letter + ":"
		}
		cmp := ui.VBox(8, &cmpTrack{Name: src, Total: b(ex.Used) + " used", Max: max,
			Segs: []cmpSeg{{ex.Copyable, copyCol}, {ex.VSS, segVSS}, {ex.Other, segSys}}})
		tgt := p.DestUsed
		if tgt <= 0 {
			tgt = ex.Verified
		}
		if tgt > 0 || hasPass {
			lbl := "0 B"
			switch {
			case p.DestUsed > 0 && p.System && p.Dest != "":
				lbl = b(p.DestUsed) + " estimated"
			case p.DestUsed > 0:
				lbl = b(p.DestUsed) + " used"
			case ex.Verified > 0:
				lbl = b(ex.Verified) + " verified"
			}
			name := dest
			if strings.HasPrefix(dest, "th") {
				name = capFirst(dest)
			}
			if p.Dest != "" {
				name += " (" + p.Dest + ")"
			}
			cmp.Children = append(cmp.Children, &cmpTrack{Name: name, Total: lbl, Max: max, Segs: []cmpSeg{{tgt, copyCol}}})
		}
		leg := ui.HBox(12)
		leg.Wrap, leg.RowGap = true, 4
		add := func(col ui.Color, s string) {
			t := ui.Text(s, 11, ui.WeightNormal, ui.ToneMuted)
			t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
			h := ui.HBox(5, &legendDot{Color: col}, t)
			h.Align = ui.AlignCenter
			leg.Children = append(leg.Children, h)
		}
		if ex.Copyable > 0 {
			l := ex.CopyableLabel
			if l == "" {
				l = "Copyable files"
			}
			add(copyCol, l+" "+b(ex.Copyable))
		}
		if ex.VSS > 0 {
			add(segVSS, "Volume Shadow Copies "+b(ex.VSS))
		}
		if ex.Other > 0 {
			l := "Excluded shadow / system "
			if ex.VSS > 0 {
				l = "Other excluded "
			}
			add(segSys, l+b(ex.Other))
		}
		if len(leg.Children) > 0 {
			cmp.Children = append(cmp.Children, leg)
		}
		cmp.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Bottom: 8}, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(false, false, true, false)}
		}
		box.Children = append(box.Children, cmp)
	}
	rows, notes := VerifyRows(p, dest)
	for _, r := range rows {
		v := least(ui.Text(r[1], 12.5, ui.WeightNormal, ui.ToneText), 11.5)
		v.Wrap = true
		box.Children = append(box.Children, ui.VBox(1, vLabel(r[0]), v))
	}
	for _, n := range notes {
		box.Children = append(box.Children, vNote(n))
	}
	if len(box.Children) == 0 {
		return nil
	}
	return box
}

// FileGroup is a holder's files (renderDriveInspectorFiles' groups).
type FileGroup struct {
	Name  string
	Files []VSFailedFile
	Size  int64
}

// GroupFiles filters files by q (path or reason) and groups them by the
// service that usually holds them, Other open files last, then by count.
func GroupFiles(files []VSFailedFile, q string) (shown []VSFailedFile, groups []FileGroup) {
	q = strings.ToLower(strings.TrimSpace(q))
	idx := map[string]int{}
	for _, f := range files {
		if q != "" && !strings.Contains(strings.ToLower(f.Path), q) && !strings.Contains(strings.ToLower(f.Reason), q) {
			continue
		}
		shown = append(shown, f)
		g := HolderFor(f.Path)
		i, ok := idx[g]
		if !ok {
			i = len(groups)
			idx[g] = i
			groups = append(groups, FileGroup{Name: g})
		}
		groups[i].Files = append(groups[i].Files, f)
		if f.Size > 0 {
			groups[i].Size += f.Size
		}
	}
	sort.SliceStable(groups, func(a, b int) bool {
		oa, ob := groups[a].Name == HolderOther, groups[b].Name == HolderOther
		if oa != ob {
			return ob
		}
		return len(groups[a].Files) > len(groups[b].Files)
	})
	return
}

// FilesTitle is #rpDriveFilesTitle.
func FilesTitle(it DriveItem) string {
	total := it.Waiting
	if len(it.Files) > total {
		total = len(it.Files)
	}
	if it.ErrKind.AllInUse() {
		return "Files Waiting for Cutover (" + formatCount(total) + ")"
	}
	return "Files Not Copied (" + formatCount(total) + ")"
}

// fileSection is the inspector's files section state.
type fileSection struct {
	n       *DriveInspector
	sec     *ui.Box
	title   *ui.Label
	filter  *ui.TextField
	copyEx  *ui.LinkButton
	note    *ui.Label
	list    *ui.Box
	more    *ui.Label
	q       string
	open    map[string]bool
	shown   []string
	itemKey string
}

const (
	groupedNote = "Grouped by the service that usually holds these paths open."
	lostNote    = "The connection to the old server was lost while these were copied. The next copy takes them again."
)

func (n *DriveInspector) newFileSection() *fileSection {
	fs := &fileSection{n: n, open: map[string]bool{}}
	fs.title = ui.Text("Files Waiting for Cutover", 11, ui.WeightBold, ui.ToneMuted)
	fs.filter = ui.NewTextField("Filter files…", func(v string) {
		fs.q = v
		fs.render()
		n.h.relayout()
	})
	fs.filter.Search, fs.filter.FixedW, fs.filter.Height = false, 158, 28
	fs.copyEx = ui.NewLinkButton("Copy exclusion list", fs.copyExclusions)
	note := least(ui.Text(groupedNote, 11.5, ui.WeightNormal, ui.ToneMuted), 11)
	note.Wrap = true
	note.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
	fs.note = note
	tools := ui.HBox(8, grow(note), fs.copyEx)
	tools.Align = ui.AlignCenter
	fs.list = ui.VBox(0)
	fs.list.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 9, Border: x.Theme.Themed(inspLine, ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill)}
	}
	fs.more = least(ui.Text("", 12, ui.WeightNormal, ui.ToneMuted), 10.5)
	fs.more.Wrap = true
	fs.sec = inspSection(fs.title, fs.filter, ui.VBox(6, tools, fs.list, fs.more))
	return fs
}

func (fs *fileSection) item() *DriveItem { return fs.n.item() }

func fileRowW(f VSFailedFile) ui.Widget {
	path := &oneLine{Text: f.Path, Size: 12, Mono: true, Color: ui.Hex("#101828")}
	main := ui.VBox(2, path)
	if f.Reason != "" {
		r := least(ui.Text(f.Reason, 12, ui.WeightNormal, ui.ToneMuted), 11)
		r.Wrap = true
		r.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
		main.Children = append(main.Children, r)
	}
	row := ui.HBox(10, grow(main))
	if f.Size > 0 {
		s := least(ui.Text(BytesShort(float64(f.Size)), 12, ui.WeightNormal, ui.ToneMuted), 11)
		s.Mono = true
		row.Children = append(row.Children, s)
	}
	row.Align = ui.AlignStart
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 8, Right: 11, Bottom: 8, Left: 11}, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(true, false, false, false)}
	}
	return row
}

// render is renderDriveInspectorFiles.
func (fs *fileSection) render() {
	it := fs.item()
	total := 0
	if it != nil {
		total = it.Waiting
		if len(it.Files) > total {
			total = len(it.Files)
		}
	}
	if it == nil || it.Kind != "file" || total == 0 {
		fs.sec.Hidden = true
		fs.list.Children = nil
		return
	}
	if fs.itemKey != it.Key {
		fs.itemKey, fs.open = it.Key, map[string]bool{}
	}
	fs.sec.Hidden = false
	fs.title.Text = FilesTitle(*it)
	fs.filter.Label = "Filter files not copied"
	if it.ErrKind.AllInUse() {
		fs.filter.Label = "Filter files waiting for cutover"
	}
	shown, groups := GroupFiles(it.Files, fs.q)
	fs.note.Text, fs.copyEx.Hidden = groupedNote, it.ErrKind.AllLost()
	if it.ErrKind.AllLost() {
		fs.note.Text = lostNote
		if len(groups) > 0 {
			one := FileGroup{Name: "Connection lost", Files: shown}
			for _, g := range groups {
				one.Size += g.Size
			}
			groups = []FileGroup{one}
		}
	}
	fs.shown = fs.shown[:0]
	for _, f := range shown {
		fs.shown = append(fs.shown, f.Path)
	}
	fs.copyEx.Disabled = len(shown) == 0
	fs.list.Children = nil
	q := strings.TrimSpace(fs.q)
	if len(shown) == 0 {
		t := "See Show log for the full file list."
		if q != "" {
			t = "No files match \"" + fs.q + "\"."
		}
		e := least(ui.Text(t, 12, ui.WeightNormal, ui.ToneMuted), 11)
		e.Wrap = true
		fs.list.Children = append(fs.list.Children, ui.VBox(0, e))
		fs.list.Children[0].(*ui.Box).Style.Padding = ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}
	}
	for gi, g := range groups {
		g := g
		name := &oneLine{Text: g.Name, Size: 12, Color: ui.Hex("#101828")}
		meta := plural(len(g.Files), "file")
		if g.Size > 0 {
			meta += " · " + BytesShort(float64(g.Size))
		}
		mt := least(ui.Text(meta, 11.5, ui.WeightNormal, ui.ToneMuted), 11)
		mt.Mono = true
		mt.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#8a5a0a"), ui.TwinText) }
		head := ui.HBox(8, grow(name), mt)
		head.Align = ui.AlignCenter
		head.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Top: 7, Right: 11, Bottom: 7, Left: 11}, Background: x.Theme.Themed(ui.Hex("#f8f9fb"), ui.TwinFill)}
		}
		box := ui.VBox(0, head)
		first := gi == 0
		box.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(!first, false, false, false)}
		}
		lead := g.Files
		if q == "" && len(lead) > 3 && !fs.open[g.Name] {
			lead = lead[:3]
		}
		for _, f := range lead {
			box.Children = append(box.Children, fileRowW(f))
		}
		if rest := len(g.Files) - len(lead); rest > 0 {
			t := "Show " + formatCount(rest) + " more"
			lk := ui.NewLinkButton(t, func() {
				fs.open[g.Name] = true
				fs.render()
				fs.n.h.relayout()
			})
			r := ui.HBox(0, lk)
			r.StyleFn = func(x *ui.Ctx) ui.Style {
				return ui.Style{Padding: ui.Insets{Top: 6, Right: 11, Bottom: 6, Left: 11}, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(true, false, false, false)}
			}
			box.Children = append(box.Children, r)
		}
		fs.list.Children = append(fs.list.Children, box)
	}
	fs.more.Text = ""
	if hidden := total - len(it.Files); hidden > 0 && q == "" {
		w := " files not copied."
		if it.ErrKind.AllInUse() {
			w = " waiting files."
		}
		fs.more.Text = "Showing " + formatCount(len(it.Files)) + " of " + formatCount(total) + w + " Show log has the complete list."
	}
	fs.more.Hidden = fs.more.Text == ""
}

// copyExclusions is #rpDriveCopyExcl: the shown paths, one per line.
func (fs *fileSection) copyExclusions() {
	if len(fs.shown) == 0 || fs.n.h.ctx() == nil || fs.n.h.ctx().Host == nil {
		return
	}
	ok := fs.n.h.ctx().Host.SetClipboardText(strings.Join(fs.shown, "\r\n"))
	if ok {
		fs.n.say(plural(len(fs.shown), "path")+" copied, one per line.", false)
		fs.copyEx.Text = "Copied"
	} else {
		fs.n.say("Could not copy. Try again.", true)
	}
	go func() {
		time.Sleep(1600 * time.Millisecond)
		fs.n.h.onUI(func() {
			fs.copyEx.Text = "Copy exclusion list"
			fs.n.h.relayout()
		})
	}()
}

// retryShadow is #rpDriveRetry for a drive copied as files: a copy of that
// drive now, read as the signed-in account.
func (n *DriveInspector) retryShadow(letter string) {
	starting, started := "Starting shadow copy retry for ", "Shadow copy retry started for "+letter+":."
	if it := n.item(); it != nil && it.gone() {
		starting, started = "Starting a copy of ", "The copy of "+letter+": started. It waits if the old server still does not answer."
	}
	n.say(starting+letter+":…", false)
	api, to := n.h.api(), vsURL(n.h.target(), "")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out map[string]any
		err := api.Post(ctx, to, map[string]any{"action": "sync", "letters": []string{letter}, "password": ""}, &out)
		n.h.onUI(func() {
			if err != nil {
				n.say(err.Error(), true)
			} else {
				n.say(started, false)
			}
			n.h.loadVolsync()
		})
	}()
}

// busyBar is .dp-bar.busy: a thin bar that says work is under way.
type busyBar struct{ ui.Node }

func (b *busyBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 4} }
func (b *busyBar) Layout(_ *ui.Ctx, r ui.Rect)              { b.Bounds = r }
func (b *busyBar) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (b *busyBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, 2, x.Theme.Themed(ui.Hex("#e8edf4"), ui.TwinFill))
	c.FillRoundRect(r, 2, x.Theme.Accent.WithAlpha(0.55)) // as paintStack
}

// seedLine is vsSeedInto in the diagnosis box: a restored copy's compare.
func (n *DriveInspector) seedLine(p VSPair, running bool) ui.Widget {
	text, busy, btn := SeedLine(p)
	l := least(ui.Text(text, 12, ui.WeightNormal, ui.ToneMuted), 11)
	l.Wrap = true
	if p.Compare != nil && p.Compare.Error != "" {
		l.Tone = ui.ToneWarn
	}
	box := ui.VBox(6, l)
	switch {
	case busy:
		box.Children = append(box.Children, &busyBar{})
	case btn != "":
		letter := p.Letter
		var b *ui.Button
		b = ui.SecondaryButton(btn, "", func() {
			b.Disabled = true
			n.compare(letter)
		})
		b.Disabled = running
		box.Children = append(box.Children, ui.HBox(0, b))
	}
	return box
}

// compare is [data-vs-compare]: the restored copy compared again.
func (n *DriveInspector) compare(letter string) {
	api, to := n.h.api(), vsURL(n.h.target(), "")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out map[string]any
		err := api.Post(ctx, to, map[string]any{"action": "compare", "letter": letter}, &out)
		n.h.onUI(func() {
			if err != nil {
				n.say(err.Error(), true)
			}
			n.h.loadVolsync()
		})
	}()
}
