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
	// Waiting is the in-use files waiting for cutover on this drive.
	Waiting int
	// Excluded is the card's note on data that stays behind.
	Excluded string

	// What the Drive Inspector shows (driveDiskMetrics' other fields).
	Kind, Where, Sub, Last, Switch string
	Rate, Eta, Ctx                 string
	RateMuted, Running             bool
	TechError                      string
	Live                           *DriveLive
	Disk                           *DiskStatus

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
func DiskItem(d DiskStatus, st JobStatus) DriveItem { return DiskItemAt(d, st, "", nil, time.Now()) }

// rpAge is the page's rpAge.
func rpAge(sec float64) string {
	s := math.Max(0, sec)
	switch {
	case s < 90:
		return fmt.Sprintf("%d seconds", int(math.Round(s)))
	case s < 7200:
		return fmt.Sprintf("%d minutes", int(math.Round(s/60)))
	case s < 172800:
		return fmt.Sprintf("%.1f hours", s/3600)
	}
	return fmt.Sprintf("%.1f days", s/86400)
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

// MetaStrip is .as-meta-strip's right side: label then bold value pairs.
type MetaStrip struct {
	ui.Node
	Pairs [][2]string
	// Tips are the hover texts of pairs, by name.
	Tips map[string]string
	at   map[string]ui.Rect
}

// TipAt is the pair's own hover text.
func (m *MetaStrip) TipAt(p ui.Point) string {
	for k, r := range m.at {
		if r.Contains(p) {
			return m.Tips[k]
		}
	}
	return ""
}

var (
	metaLabel = ui.Hex("#52647c")
	metaValue = ui.Hex("#101828")
)

func (m *MetaStrip) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	return x.Theme.SansFont(11, ui.WeightNormal), x.Theme.SansFont(11, ui.WeightSemibold)
}

// lines splits the pairs over as many lines as w needs, as the page's
// wrapping row does, and gives each line's width.
func (m *MetaStrip) lines(measure func(ui.Font, string) float64, x *ui.Ctx, w float64) (rows [][][2]string, widths []float64) {
	lf, vf := m.fonts(x)
	for _, p := range m.Pairs {
		pw := measure(lf, p[0]+" ") + measure(vf, p[1])
		if n := len(rows) - 1; n >= 0 && widths[n]+10+pw <= w {
			rows[n], widths[n] = append(rows[n], p), widths[n]+10+pw
			continue
		}
		rows, widths = append(rows, [][2]string{p}), append(widths, pw)
	}
	return rows, widths
}

func (m *MetaStrip) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	rows, _ := m.lines(func(f ui.Font, s string) float64 { return x.Measure(f, s).W }, x, avail.W)
	return ui.Size{W: avail.W, H: 4 + 15.9*math.Max(1, float64(len(rows)))}
}

func (m *MetaStrip) Layout(_ *ui.Ctx, r ui.Rect) { m.Bounds = r }

func (m *MetaStrip) Paint(x *ui.Ctx, c ui.Canvas) {
	lf, vf := m.fonts(x)
	rows, widths := m.lines(func(f ui.Font, s string) float64 { return c.MeasureText(f, s).W }, x, m.Bounds.W)
	for n, pairs := range rows {
		xx := math.Max(m.Bounds.X, m.Bounds.Right()-widths[n])
		row := ui.Rect{X: m.Bounds.X, Y: m.Bounds.Y + 15.9*float64(n), W: m.Bounds.W, H: 15.9}
		for i, p := range pairs {
			if i > 0 {
				xx += 10
			}
			from := xx
			ui.TextCentered(c, lf, x.Theme.Themed(metaLabel, ui.TwinText), xx, row, p[0]+" ")
			xx += c.MeasureText(lf, p[0]+" ").W
			ui.TextCentered(c, vf, x.Theme.Themed(metaValue, ui.TwinText), xx, row, p[1])
			xx += c.MeasureText(vf, p[1]).W
			if m.Tips[p[0]] != "" {
				if m.at == nil {
					m.at = map[string]ui.Rect{}
				}
				m.at[p[0]] = ui.Rect{X: from, Y: row.Y, W: xx - from, H: row.H}
			}
		}
	}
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
	notes  []driveNote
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

// SetReason gives a job without disks its reason, under "No disk has been
// copied yet.".
func (g *DriveGrid) SetReason(text string) {
	g.Children = nil
	if text != "" {
		g.Children = []ui.Widget{asReason(text, false)}
	}
}

var (
	cardFill = ui.Hex("#f8f9fb")
	cardLine = ui.Hex("#e4e8ef")
	barBack  = ui.Hex("#f0f3f8")
	kpiInk2  = ui.Hex("#475467")
	toneBar  = map[string]ui.Color{"danger": ui.Hex("#c2413a"), "warning": ui.Hex("#d08a14"), "active": ui.Hex("#2563eb"), "good": ui.Hex("#1d8a52"), "muted": ui.Hex("#94a3b8")}
)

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
		h = 20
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
		g.Children[0].Layout(x, ui.Rect{X: r.X, Y: r.Y + 20, W: left, H: math.Max(0, r.H-20)})
	}
}

func (g *DriveGrid) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	fill, line := t.Themed(cardFill, ui.TwinFill), t.Themed(cardLine, ui.TwinFill)
	left, side := g.cols()
	y := g.Bounds.Y
	g.notes = g.notes[:0]
	name, amount := t.MonoFont(13, ui.WeightBold), t.MonoFont(12, ui.WeightNormal)
	if len(g.Items) == 0 {
		f := t.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal)
		ui.TextCentered(c, f, t.Ink2, g.Bounds.X, ui.Rect{X: g.Bounds.X, Y: y, W: left, H: 20}, "No disk has been copied yet.")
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
		if it.Excluded != "" {
			pr := ui.Rect{X: ax, Y: top.Bottom() + 4, W: math.Min(pw, in.Right()-ax), H: 20.2}
			c.FillRoundRect(pr, 10, t.Themed(ui.Hex("#f6f8fc"), ui.TwinFill))
			c.StrokeRoundRect(pr, 10, 1, line)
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
		ui.TextCentered(c, lf, t.Themed(kpiInk2, ui.TwinText), r.X+11, ui.Rect{X: r.X, Y: r.Y + 9, W: r.W, H: 14}, label)
		vf, col := t.MonoFont(15, ui.WeightSemibold), t.Ink
		if zero {
			vf, col = t.MonoFont(15, ui.WeightMedium), t.Themed(kpiInk2, ui.TwinText)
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
		tot := 0
		for _, it := range g.Items {
			tot += it.Waiting
		}
		h := 8 + 15 + 4 + float64(n)*15 + 8 + 2
		r := ui.Rect{X: sx, Y: g.Bounds.Y + 59, W: side, H: h}
		c.FillRoundRect(r, 6, fill)
		c.StrokeRoundRect(r, 6, 1, line)
		hf, rf, mf := t.SansFont(12, ui.WeightSemibold), t.SansFont(12, ui.WeightNormal), t.MonoFont(12, ui.WeightNormal)
		ui.TextCentered(c, hf, t.Ink, r.X+11, ui.Rect{X: r.X, Y: r.Y + 9, W: r.W, H: 15}, "In-use files waiting for cut over ("+formatCount(tot)+")")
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
	var left []ui.Widget
	healthy := r.State != "failed" && r.State != "seeding"
	for _, it := range items {
		if it.Tone == "danger" || it.Waiting > 0 {
			healthy = false
		}
	}
	if healthy {
		if b := j.usableBadge(r); b != nil {
			left = append(left, b)
		}
	}
	strip := ui.HBox(8, append(left, grow(&MetaStrip{Pairs: pairs}))...)
	strip.Align = ui.AlignCenter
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
