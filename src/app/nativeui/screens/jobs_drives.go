package screens

import (
	"fmt"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A replication job's details (asPaneRender for a job): the meta strip
// (rounds, recovery point, sent, readiness, cutover), its drive cards
// (driveDiskMetrics as the Stage design pane draws them: name, amount,
// a thin bar in the drive's tone) and the Network speed and Hard errors
// boxes with the in-use files waiting for cutover (sdPaneGrid).

// JobStatus is replJobStatus, the fields the pane reads.
type JobStatus struct {
	State         string  `json:"state"`
	Rounds        int     `json:"rounds"`
	RecoveryPoint string  `json:"recoveryPoint"`
	InitialCopyAt string  `json:"initialCopyAt"`
	LastDuration  float64 `json:"lastDurationSeconds"`
	LastSent      int64   `json:"lastSent"`
	LastRead      *int64  `json:"lastRead"`
	RecentRounds  []struct {
		Status     string `json:"status"`
		FinishedAt string `json:"finishedAt"`
	} `json:"recentRounds"`
	TotalSent int64        `json:"totalSent"`
	Failures  int          `json:"failures"`
	LastError string       `json:"lastError"`
	Disks     []DiskStatus `json:"disks"`
	// CutoverAsked: a cutover was asked for and everything is compared
	// first, while the services run (rule 424).
	CutoverAsked string `json:"cutoverAsked"`
	// ShortJournals are the drives read whole because their change journal
	// is too short (rule 425).
	ShortJournals []ShortJournal `json:"shortJournals"`
}

// DiskStatus is replDiskStatus.
type DiskStatus struct {
	Source    string `json:"source"`
	Target    string `json:"target"`
	Size      int64  `json:"size"`
	Verified  bool   `json:"verified"`
	Chunks    int    `json:"chunks"`
	Passes    int    `json:"passes"`
	Done      int    `json:"done"`
	Read      int64  `json:"read"`
	Sent      int64  `json:"sent"`
	WorkTotal int64  `json:"workTotal"`
	WorkDone  int64  `json:"workDone"`
	Error     string `json:"error"`
	ResumedAt int64  `json:"resumedAt"`
	DiskSize  int64  `json:"diskSize"`
	// Transfer is the round's own meter (replTransfer, rpDiskMeter).
	Transfer *DiskTransfer `json:"transfer"`
	// Forward is the copy passed on to the next receiver (rpForwardText).
	Forward *DiskForward `json:"forward"`
}

// DriveItem is one drive card.
type DriveItem struct {
	Key, Name, Amount string
	Pct               int
	// Tone is the bar's color: danger, warning, active, good or muted.
	Tone, Badge string
	// Held: a VM runs from the copy, so nothing is written into it.
	Held bool
	// Waiting is the in-use files waiting for cutover on this drive.
	Waiting int
	// Excluded is the card's note on data that stays behind.
	Excluded string

	// What the Drive Inspector shows (driveDiskMetrics' other fields).
	Kind, Where, Sub, Last, Switch string
	Rate, Eta, Ctx, CtxTip         string
	RateMuted, Running             bool
	TechError                      string
	// Half is halfText: the drive's last copy is not finished.
	Half string
	// Silent is silentText while the old server does not answer.
	Silent string
	Live   *DriveLive
	Disk   *DiskStatus

	// A drive copied as files (drivePairMetrics).
	Pair    *VSPair
	Plan    *VSPlan
	Files   []VSFailedFile
	ErrKind ErrKind
	Snap    snapTel
	Dest    string
	NoPct   bool
	Ex      *Excluded
	Review  bool
}

// DriveLive is an item's liveInfo: the Current transfer facts.
type DriveLive struct {
	Title   string
	Facts   [][2]string
	CurFile string
}

// diskCover is rpDiskCover: how much of a resumed disk is covered.
func diskCover(d DiskStatus) float64 {
	if !(d.ResumedAt > 0 && d.DiskSize > 0 && d.WorkTotal > 0) {
		return -1
	}
	f := math.Min(1, float64(d.WorkDone)/float64(d.WorkTotal))
	return math.Min(1, (float64(d.ResumedAt)+float64(d.DiskSize-d.ResumedAt)*f)/float64(d.DiskSize))
}

// DiskItem is driveDiskMetrics without a speed measurement.
func DiskItem(d DiskStatus, st JobStatus) DriveItem {
	return DiskItemAt(d, st, "", nil, time.Now(), false)
}

// rpAge is the page's rpAge.
func rpAge(sec float64) string {
	s := math.Max(0, sec)
	switch {
	case s < 90:
		return plural(int(math.Round(s)), "second")
	case s < 7200:
		return plural(int(math.Round(s/60)), "minute")
	case s < 172800:
		return fixed(s/3600, 1) + " hours"
	}
	return fixed(s/86400, 1) + " days"
}

// formatCount is the page's formatCount (thousands commas).
func formatCount(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return s
	}
	var out []string
	for len(s) > 3 {
		out = append([]string{s[len(s)-3:]}, out...)
		s = s[:len(s)-3]
	}
	return strings.Join(append([]string{s}, out...), ",")
}

// MetaStrip is .as-meta-strip: the usable copy on the left, then label and
// bold value pairs. The pairs stand on the right while all of them fit there
// on one line. Otherwise they go under the left part, from the left edge, and
// a pair wider than the strip wraps, so no text is cut off.
type MetaStrip struct {
	ui.Node
	Left  ui.Widget // the badge, or nil
	Pairs [][2]string
}

var (
	metaLabel = ui.Hex("#52647c")
	metaValue = ui.Hex("#101828")
)

const (
	metaLineH              = 15.95
	metaGapX               = 10
	metaGapY               = 6
	metaBetween, metaUnder = 16, 8
	metaFoot               = 4
)

func (m *MetaStrip) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	return x.Theme.SansFont(11, ui.WeightNormal), x.Theme.SansFont(11, ui.WeightSemibold)
}

// metaPair is a pair as it is drawn: its value's lines, the first of them
// after the label.
type metaPair struct {
	label string
	lines []string
	at    ui.Rect // from the strip's top left corner
}

// wrapPair breaks a value after a label of width first into lines of width w.
func wrapPair(x *ui.Ctx, f ui.Font, s string, first, w float64) []string {
	var lines []string
	line, room := "", w-first
	for _, word := range strings.Fields(s) {
		next := word
		if line != "" {
			next = line + " " + word
		}
		if x.Measure(f, next).W > room && (line != "" || len(lines) == 0 && first > 0) {
			lines = append(lines, line)
			line, room = word, w
			continue
		}
		line = next
	}
	return append(lines, line)
}

// place says where everything stands at width w, and the strip's height.
func (m *MetaStrip) place(x *ui.Ctx, w float64) (left ui.Rect, pairs []metaPair, h float64) {
	lf, vf := m.fonts(x)
	if m.Left != nil {
		s := ui.MeasureOf(x, m.Left, ui.Size{W: w, H: math.Inf(1)})
		left = ui.Rect{W: math.Min(w, s.W), H: s.H}
	}
	all := 0.0
	for i, p := range m.Pairs {
		if i > 0 {
			all += metaGapX
		}
		one := metaPair{label: p[0] + " ", lines: []string{p[1]}}
		one.at = ui.Rect{X: all, W: x.Measure(lf, one.label).W + x.Measure(vf, p[1]).W, H: metaLineH}
		all += one.at.W
		pairs = append(pairs, one)
	}
	if left.W+metaBetween+all <= w {
		h = math.Max(left.H, metaLineH)
		left.Y = (h - left.H) / 2
		for i := range pairs {
			pairs[i].at.X += w - all
			pairs[i].at.Y = (h - metaLineH) / 2
		}
		return left, pairs, h + metaFoot
	}
	at, y, rowH := 0.0, left.H+metaUnder, metaLineH
	for i := range pairs {
		p := &pairs[i]
		if p.at.W > w {
			p.lines = wrapPair(x, vf, p.lines[0], x.Measure(lf, p.label).W, w)
			p.at.W, p.at.H = w, metaLineH*float64(len(p.lines))
		}
		if at > 0 && at+p.at.W > w+0.01 {
			at, y, rowH = 0, y+rowH+metaGapY, metaLineH
		}
		p.at.X, p.at.Y = at, y
		at += p.at.W + metaGapX
		rowH = math.Max(rowH, p.at.H)
	}
	return left, pairs, y + rowH + metaFoot
}

func (m *MetaStrip) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	_, _, h := m.place(x, avail.W)
	return ui.Size{W: avail.W, H: h}
}

func (m *MetaStrip) Layout(x *ui.Ctx, r ui.Rect) {
	m.Bounds = r
	m.Children = nil
	if m.Left != nil {
		at, _, _ := m.place(x, r.W)
		at.X, at.Y = at.X+r.X, at.Y+r.Y
		m.Children = []ui.Widget{m.Left}
		m.Left.Layout(x, at)
	}
}

func (m *MetaStrip) Paint(x *ui.Ctx, c ui.Canvas) {
	lf, vf := m.fonts(x)
	ink := x.Theme.Themed(metaValue, ui.TwinText)
	_, pairs, _ := m.place(x, m.Bounds.W)
	for _, p := range pairs {
		row := ui.Rect{X: m.Bounds.X + p.at.X, Y: m.Bounds.Y + p.at.Y, W: p.at.W, H: metaLineH}
		ui.TextCentered(c, lf, x.Theme.Themed(metaLabel, ui.TwinText), row.X, row, p.label)
		for i, line := range p.lines {
			from := row.X
			if i == 0 {
				from += x.Measure(lf, p.label).W
			}
			ui.TextCentered(c, vf, ink, from, row, line)
			row.Y += metaLineH
		}
	}
	ui.PaintChildren(x, c, &m.Node)
}

func (m *MetaStrip) Event(*ui.Ctx, *ui.Event) bool { return false }

// DriveGrid is .sd-pane-grid: the drive cards on the left, the speed and
// errors boxes and the in-use files on the right (42%, at least 220 px).
type DriveGrid struct {
	ui.Node
	Items []DriveItem
	// OnPick opens the Drive Inspector on a card (rpCardsGrid's click);
	// Selected is the card it shows (syncDriveCardSelection).
	OnPick   func(key string)
	Selected string
	hover    int
	// notes are the drives' notes on data that stays behind, as drawn.
	notes []driveNote
	// halves are the amounts that stand for files missing or half written.
	halves []driveNote
	Speed  float64
	Errors int
}

// driveNote is where a drive's note stands.
type driveNote struct {
	at ui.Rect
	it DriveItem
}

// TipCard shows what of a drive stays behind, from its note.
func (g *DriveGrid) TipCard(p ui.Point) (ui.Widget, ui.Rect) {
	for _, n := range g.notes {
		if n.at.Contains(p) {
			if card := driveTipCard(n.it); card != nil {
				return card, n.at
			}
		}
	}
	return nil, ui.Rect{}
}

// TipAt names the files behind a drive's "3 files missing".
func (g *DriveGrid) TipAt(p ui.Point) string {
	for _, n := range g.halves {
		if n.at.Contains(p) {
			return n.it.Half
		}
	}
	return ""
}

// SetReason gives a job without disks its reason, under "No disk has been
// copied yet.".
func (g *DriveGrid) SetReason(text string) {
	g.Children = nil
	if text != "" {
		g.Children = []ui.Widget{asReason(text, false)}
	}
}

var (
	barBack = ui.Hex("#f0f3f8")
	toneBar = map[string]ui.Color{"danger": ui.Hex("#c2413a"), "warning": ui.Hex("#d08a14"), "active": ui.Hex("#2563eb"), "good": ui.Hex("#1d8a52"), "muted": ui.Hex("#94a3b8")}
)

// driveEmptyH is the "No disk has been copied yet." line with its margins.
const driveEmptyH = 36

func (g *DriveGrid) cardH(it DriveItem) float64 {
	if it.Excluded != "" {
		return 67.2
	}
	return 43
}

func (g *DriveGrid) cols() (float64, float64) {
	side := math.Max(220, g.Bounds.W*0.42)
	return g.Bounds.W - side - 12, side
}

func (g *DriveGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 0.0
	for i, it := range g.Items {
		if i > 0 {
			h += 6
		}
		h += g.cardH(it)
	}
	if len(g.Items) == 0 {
		h = driveEmptyH
		if len(g.Children) > 0 {
			g.Bounds.W = avail.W
			left, _ := g.cols()
			h += ui.MeasureOf(x, g.Children[0], ui.Size{W: left}).H
		}
	}
	side := 49.0
	if n := g.waitingDrives(); n > 0 {
		side += 10 + 8 + 15 + 4 + float64(n)*15 + 8 + 2
	}
	return ui.Size{W: avail.W, H: math.Max(h, side)}
}

func (g *DriveGrid) waitingDrives() int {
	n := 0
	for _, it := range g.Items {
		if it.Waiting > 0 {
			n++
		}
	}
	return n
}

func (g *DriveGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	if len(g.Children) > 0 {
		left, _ := g.cols()
		g.Children[0].Layout(x, ui.Rect{X: r.X, Y: r.Y + driveEmptyH - 2, W: left, H: math.Max(0, r.H-driveEmptyH+2)})
	}
}

func (g *DriveGrid) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	fill, line := t.Surface2, t.LineToken
	left, side := g.cols()
	y := g.Bounds.Y
	g.notes, g.halves = g.notes[:0], g.halves[:0]
	name, amount := t.MonoFont(13, ui.WeightBold), t.MonoFont(12, ui.WeightNormal)
	if len(g.Items) == 0 {
		f := t.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal)
		ui.TextCentered(c, f, t.Themed(ui.Hex("#52647c"), ui.TwinText), g.Bounds.X, ui.Rect{X: g.Bounds.X, Y: y + 10.5, W: left, H: 15}, "No disk has been copied yet.")
		ui.PaintChildren(x, c, &g.Node)
	}
	for _, it := range g.Items {
		h := g.cardH(it)
		r := ui.Rect{X: g.Bounds.X, Y: y, W: left, H: h}
		c.FillRoundRect(r, 6, fill)
		switch {
		case g.Selected != "" && it.Key == g.Selected:
			c.StrokeRoundRect(r, 6, 1.5, t.Accent)
		case g.OnPick != nil && g.hover >= 0 && g.Items[g.hover].Key == it.Key:
			c.StrokeRoundRect(r, 6, 1, t.Themed(ui.Hex("#9db8e6"), ui.TwinFill))
		default:
			c.StrokeRoundRect(r, 6, 1, line)
		}
		in := ui.Rect{X: r.X + 13, Y: r.Y + 9, W: r.W - 26, H: h - 18}
		top := ui.Rect{X: in.X, Y: in.Y, W: in.W, H: 15}
		head := top
		// The amounts start under each other at the right (.rp-card-metrics),
		// and the drive's name stands beside the middle of them.
		pf := t.SansFont(10.5, ui.WeightNormal)
		mw, pw := c.MeasureText(amount, it.Amount).W, 0.0
		if it.Excluded != "" {
			pw = c.MeasureText(pf, it.Excluded).W + 31
			mw = math.Max(mw, pw)
			head.H = 39.2
		}
		ax := math.Max(in.X+math.Min(in.W*0.45, c.MeasureText(name, it.Name).W)+12, in.Right()-mw)
		ui.TextCentered(c, name, t.Ink, in.X, head, ui.TextFits(c, name, it.Name, ax-in.X-12))
		ui.TextCentered(c, amount, t.Ink, ax, top, ui.TextFits(c, amount, it.Amount, in.Right()-ax))
		if it.Half != "" {
			g.halves = append(g.halves, driveNote{ui.Rect{X: ax, Y: top.Y, W: in.Right() - ax, H: top.H}, it})
		}
		if it.Excluded != "" {
			pr := ui.Rect{X: ax, Y: top.Bottom() + 4, W: math.Min(pw, in.Right()-ax), H: 20.2}
			c.FillRoundRect(pr, 10, t.Themed(ui.Hex("#f6f8fc"), ui.TwinFill))
			c.StrokeRoundRect(pr, 10, 1, t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
			ink := t.Themed(metaLabel, ui.TwinText)
			ui.InfoMark(c, ui.Rect{X: pr.X + 6, Y: pr.Y + 4.1, W: 12, H: 12}, ink)
			g.notes = append(g.notes, driveNote{pr, it})
			ui.TextCentered(c, pf, ink, pr.X+23, pr, ui.TextFits(c, pf, it.Excluded, pr.Right()-8-pr.X-23))
		}
		bar := ui.Rect{X: in.X, Y: in.Bottom() - 4, W: in.W, H: 4}
		c.FillRoundRect(bar, 2, t.Themed(barBack, ui.TwinFill))
		c.StrokeRoundRect(bar, 2, 1, line)
		if it.Pct > 0 {
			col := toneBar[it.Tone]
			c.FillRoundRect(ui.Rect{X: bar.X + 1, Y: bar.Y + 1, W: (bar.W - 2) * math.Min(100, float64(it.Pct)) / 100, H: 2}, 1, col)
		}
		y += h + 6
	}
	// The side: two boxes, then the in-use files.
	sx := g.Bounds.X + left + 12
	kw := (side - 8) / 2
	box := func(i int, label, value string, zero bool) {
		r := ui.Rect{X: sx + float64(i)*(kw+8), Y: g.Bounds.Y, W: kw, H: 49}
		c.FillRoundRect(r, 6, fill)
		c.StrokeRoundRect(r, 6, 1, line)
		lf := t.SansFont(11, ui.WeightNormal)
		ui.TextCentered(c, lf, t.Ink2, r.X+11, ui.Rect{X: r.X, Y: r.Y + 9, W: r.W, H: 14}, label)
		vf, col := t.MonoFont(15, ui.WeightSemibold), t.Ink
		if zero {
			vf, col = t.MonoFont(15, 500), t.Ink2
		}
		ui.TextCentered(c, vf, col, r.X+11, ui.Rect{X: r.X, Y: r.Y + 23, W: r.W, H: 17}, value)
	}
	speed := "Idle"
	if g.Speed > 0 {
		speed = BytesShort(g.Speed) + "/s"
	}
	box(0, "Network speed", speed, !(g.Speed > 0))
	box(1, "Hard errors", fmt.Sprint(g.Errors), g.Errors == 0)
	if n := g.waitingDrives(); n > 0 {
		tot, title := 0, "In-use files waiting for cut over ("
		for _, it := range g.Items {
			tot += it.Waiting
			if it.Waiting > 0 && it.ErrKind.HasNonInUse() {
				title = "Files not copied yet (" // some failed for another reason
			}
		}
		h := 8 + 15 + 4 + float64(n)*15 + 8 + 2
		r := ui.Rect{X: sx, Y: g.Bounds.Y + 59, W: side, H: h}
		c.FillRoundRect(r, 6, fill)
		c.StrokeRoundRect(r, 6, 1, line)
		hf, rf, mf := t.SansFont(12, ui.WeightSemibold), t.SansFont(12, ui.WeightNormal), t.MonoFont(12, ui.WeightNormal)
		ui.TextCentered(c, hf, t.Ink, r.X+11, ui.Rect{X: r.X, Y: r.Y + 9, W: r.W, H: 15}, title+formatCount(tot)+")")
		yy := r.Y + 9 + 15 + 4
		for _, it := range g.Items {
			if it.Waiting == 0 {
				continue
			}
			row := ui.Rect{X: r.X, Y: yy, W: r.W, H: 15}
			ui.TextCentered(c, rf, t.Ink, r.X+11, row, it.Name)
			v := plural(it.Waiting, "file")
			ui.TextCentered(c, mf, t.Ink, r.Right()-11-c.MeasureText(mf, v).W, row, v)
			yy += 15
		}
	}
}

// cardAt is the card under p, or -1.
func (g *DriveGrid) cardAt(p ui.Point) int {
	left, _ := g.cols()
	y := g.Bounds.Y
	for i, it := range g.Items {
		h := g.cardH(it)
		if (ui.Rect{X: g.Bounds.X, Y: y, W: left, H: h}).Contains(p) {
			return i
		}
		y += h + 6
	}
	return -1
}

func (g *DriveGrid) Event(x *ui.Ctx, e *ui.Event) bool {
	if g.OnPick == nil {
		return false
	}
	switch e.Kind {
	case ui.MouseMove:
		i := g.cardAt(e.Pos)
		if i != g.hover {
			g.hover = i
			x.Invalidate()
		}
		g.Cursor = ui.CursorArrow
		if i >= 0 {
			g.Cursor = ui.CursorHand
		}
		return i >= 0
	case ui.MouseLeave:
		g.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return g.cardAt(e.Pos) >= 0
	case ui.MouseUp:
		if i := g.cardAt(e.Pos); i >= 0 {
			g.OnPick(g.Items[i].Key)
			return true
		}
	}
	return false
}

// jobBody is the job pane's body: strip, the running step and the grid.
func (j *Jobs) jobBody(r JobRow) []ui.Widget {
	st := JobStatus{}
	if r.JobStatus != nil {
		st = *r.JobStatus
	}
	var pairs [][2]string
	rounds := formatCount(st.Rounds)
	if st.LastDuration > 0 {
		rounds += " (" + rpAge(st.LastDuration) + ")"
	}
	pairs = append(pairs, [2]string{"Rounds", rounds})
	if rc := r.Recovery; rc != nil {
		pairs = append(pairs, [2]string{"Copy status", rc.Summary})
		if rpTime(rc.ObservedAt) != "" {
			pairs = append(pairs, [2]string{"Observed", FmtWhen(rc.ObservedAt, j.Now(), false)})
		}
		if rc.QueueBytes != nil {
			pairs = append(pairs, [2]string{"Remaining read", BytesShort(float64(*rc.QueueBytes))})
		}
		if rc.Rate != nil {
			pairs = append(pairs, [2]string{"Rate", BytesShort(float64(*rc.Rate)) + "/s"})
		}
	} else if rp := rpTime(st.RecoveryPoint); rp != "" {
		pairs = append(pairs, [2]string{"Recovery point", FmtWhen(rp, j.Now(), false)})
	}
	if st.TotalSent > 0 {
		pairs = append(pairs, [2]string{"Sent", BytesShort(float64(st.TotalSent))})
	} else if st.Rounds > 0 {
		pairs = append(pairs, [2]string{"Last round", BytesShort(float64(st.LastSent))})
	}
	if t, _, _ := ReadyHint(r); t != "" {
		pairs = append(pairs, [2]string{"Readiness", t})
	}
	if r.State == "cutover" {
		v := "Done"
		if rpTime(r.CutOver) != "" {
			v = FmtWhen(r.CutOver, j.Now(), false)
		}
		pairs = append(pairs, [2]string{"Cutover", v})
	} else if Scheduled(r) {
		pairs = append(pairs, [2]string{"Cutover", FmtWhen(r.CutoverAt, j.Now(), false)})
	}
	// The track and the usable copy stand left of the figures; a job that
	// has something to look at shows no "usable" badge.
	items := j.jobItems(r)
	strip := &MetaStrip{Pairs: pairs}
	healthy := r.State != "failed" && r.State != "seeding"
	for _, it := range items {
		if it.Tone == "danger" || it.Waiting > 0 {
			healthy = false
		}
	}
	if healthy {
		if b := j.usableBadge(r); b != nil {
			strip.Left = b
		}
	}
	out := []ui.Widget{strip}
	if s := paneStep(r, 0); s != nil {
		out = append(out, s)
	}
	out = append(out, j.journalKids(r)...)
	g := &DriveGrid{hover: -1, Items: items, Speed: float64(r.BytesPerSecond), Errors: st.Failures}
	if len(items) == 0 {
		why := r.Reason
		if why == "" {
			why = st.LastError
		}
		g.SetReason(why)
	}
	if j.insp != nil && j.insp.row == r.Key {
		g.Selected = j.insp.selected
	}
	g.OnPick = func(key string) { j.openDriveInspector(r, key) }
	out = append(out, g)
	return out
}

// KeyParts are the drives' cards.
func (g *DriveGrid) KeyParts() []ui.Rect {
	if g.OnPick == nil {
		return nil
	}
	left, _ := g.cols()
	y := g.Bounds.Y
	var out []ui.Rect
	for _, it := range g.Items {
		h := g.cardH(it)
		out = append(out, ui.Rect{X: g.Bounds.X, Y: y, W: left, H: h})
		y += h + 6
	}
	return out
}
