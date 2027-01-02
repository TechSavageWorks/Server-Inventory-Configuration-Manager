package screens

import (
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The job's overview cards (#rpJobOverviewCards, renderRpDetails): the
// Status & progress tiles, Ongoing replication (rpTransferSnapshot with
// its meters) and the Source & target server tiles.

// autoGrid is CSS grid-template-columns: repeat(auto-fit, minmax(Min, 1fr)):
// equal columns at least Min wide, rows as tall as their tallest child.
type autoGrid struct {
	ui.Node
	Min, Gap float64
	// Most is the most columns, 0 for as many as fit.
	Most int
}

func newAutoGrid(min, gap float64, kids ...ui.Widget) *autoGrid {
	g := &autoGrid{Min: min, Gap: gap}
	g.Children = kids
	return g
}

func (g *autoGrid) cols(w float64) int {
	n := len(g.Children)
	c := int(math.Floor((w + g.Gap) / (g.Min + g.Gap)))
	if c < 1 {
		c = 1
	}
	if g.Most > 0 && c > g.Most {
		c = g.Most
	}
	if c > n && n > 0 {
		c = n
	}
	return c
}

func (g *autoGrid) colW(w float64, c int) float64 { return (w - float64(c-1)*g.Gap) / float64(c) }

func (g *autoGrid) rowHeights(x *ui.Ctx, w float64) []float64 {
	c := g.cols(w)
	cw := g.colW(w, c)
	var hs []float64
	for i, k := range g.Children {
		h := k.Measure(x, ui.Size{W: cw, H: math.Inf(1)}).H
		if i%c == 0 {
			hs = append(hs, h)
		} else if h > hs[len(hs)-1] {
			hs[len(hs)-1] = h
		}
	}
	return hs
}

func (g *autoGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = g.Min * float64(len(g.Children))
	}
	h := 0.0
	for i, rh := range g.rowHeights(x, w) {
		if i > 0 {
			h += g.Gap
		}
		h += rh
	}
	return ui.Size{W: w, H: h}
}

func (g *autoGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	c := g.cols(r.W)
	cw := g.colW(r.W, c)
	hs := g.rowHeights(x, r.W)
	y := r.Y
	for i, k := range g.Children {
		row, col := i/c, i%c
		if col == 0 && row > 0 {
			y += hs[row-1] + g.Gap
		}
		k.Layout(x, ui.Rect{X: r.X + float64(col)*(cw+g.Gap), Y: y, W: cw, H: hs[row]})
	}
}

func (g *autoGrid) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *autoGrid) Event(*ui.Ctx, *ui.Event) bool { return false }

var rpTileInk = map[string]ui.Color{"good": ui.Hex("#1d7a3e"), "warning": ui.Hex("#9a5b00"), "danger": ui.Hex("#a3261b"), "active": ui.Hex("#1b5fb0")}

// rpTile is .rp-tile: a value over its label, colored by tone, with the
// page's title as the tooltip.
func rpTile(label, value, tone, title string, small bool) ui.Widget {
	size := 15.5
	if small {
		size = 14
	}
	v := &ui.Label{Text: value, Size: size, Weight: ui.WeightBold, Wrap: true, ColorFn: func(x *ui.Ctx) ui.Color {
		if c, ok := rpTileInk[tone]; ok {
			return x.Theme.Themed(c, ui.TwinText)
		}
		return x.Theme.Text
	}}
	l := ui.Text(label, 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	t := ui.VBox(0, v, l)
	t.Tooltip = title
	t.StyleFn = func(x *ui.Ctx) ui.Style {
		fill, line := x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), x.Theme.Themed(ui.Hex("#e3e8ef"), ui.TwinFill)
		if tone == "warning" {
			fill, line = x.Theme.Themed(ui.Hex("#fff8eb"), ui.TwinFill), x.Theme.Themed(ui.Hex("#e7b866"), ui.TwinFill)
		}
		return ui.Style{Background: fill, Border: line, BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 9, Right: 11, Bottom: 9, Left: 11}}
	}
	return t
}

// tileInfo puts an info mark after a tile's label (.rp-tile-info).
func tileInfo(tile ui.Widget, label string, card func() ui.Widget) {
	b := tile.Base()
	l := b.Children[1].(*ui.Label)
	l.Shrink = true
	row := ui.HBox(5, l, ui.NewInfoDot(label, card))
	row.Align = ui.AlignCenter
	b.Children[1] = row
}

// tileText is a tile's label and value.
func tileText(tile ui.Widget) (label, value string) {
	k := tile.Base().Children
	l, ok := k[1].(*ui.Label)
	if !ok {
		l = k[1].Base().Children[0].(*ui.Label)
	}
	return l.Text, k[0].(*ui.Label).Text
}

// rpNamedMeter is one of rpTransferMeters' rows.
type rpNamedMeter struct {
	Name string
	*DiskMeter
}

// text is the meter in Copy all.
func (m rpNamedMeter) text() []string {
	head := m.Name + " " + m.Phase
	or := func(v string) string {
		if v == "" {
			return "—"
		}
		return v
	}
	out := []string{head, m.LeftLabel + " " + or(m.Left), "Read speed " + or(m.Rate), "Network " + or(m.Wire), "Time left " + or(m.Eta)}
	for _, f := range m.Facts {
		out = append(out, f[0]+" "+f[1])
	}
	return out
}

// rpTransfers is rpTransferSnapshot's result.
type rpTransfers struct {
	Meters  []rpNamedMeter
	At      string
	Age     int64 // -1 when unknown
	Waiting string
	Rows    [][2]string
	Live    string
	Half    string
}

func rpPlural(n int64, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return formatCount(int(n)) + " " + word + "s"
}

// rpTransferSnapshot is rpTransferSnapshot: what the job copies now, its
// recovery age and the rows of Ongoing replication.
func rpTransferSnapshot(j RpJob, plan *VSPlan, offline bool, now time.Time) rpTransfers {
	st := j.Status
	out := rpTransfers{Age: -1}
	when := func(t string) string { return FmtWhen(t, now, false) }
	b := func(v int64) string { return BytesShort(float64(v)) }
	disk := !(j.Spec.FilesOnly && len(j.Spec.Disks) == 0)
	if disk {
		for _, d := range st.Disks {
			if m := diskMeter(d, st.JobStatus, offline, now); m != nil {
				out.Meters = append(out.Meters, rpNamedMeter{"Disk " + d.Source, m})
			}
		}
	}
	var pairs []VSPair
	if plan != nil {
		pairs = plan.Pairs
		for _, p := range pairs {
			sn := p.SnapNow
			if p.State != "running" || sn == nil || rpTime(sn.SampledAt) == "" || sn.FileSize == 0 || sn.FileDone > sn.FileSize || sn.FileDone < 0 || sn.Payload < 0 {
				continue
			}
			t0, _ := time.Parse(time.RFC3339, sn.StartedAt)
			t1, _ := time.Parse(time.RFC3339, sn.SampledAt)
			secs := t1.Sub(t0).Seconds()
			fresh := !offline && meterFresh(sn.SampledAt, 30*time.Second, now)
			speed := fresh && secs >= 1 && sn.Sent > 0
			left := sn.FileSize - sn.FileDone
			name := sn.Name
			if name == "" {
				name = "Checking"
			}
			m := &DiskMeter{Pct: int(100 * sn.FileDone / sn.FileSize), Left: b(left), LeftLabel: "Left in file", Live: fresh}
			m.Facts = [][2]string{{"Current file", name}, {"File progress", b(sn.FileDone) + " of " + b(sn.FileSize)}, {"Batch checked", b(sn.Sent)}, {"Batch sent", b(sn.Payload)}, {"Sample", when(sn.SampledAt)}}
			if sn.ResumedAt > 0 {
				m.Facts = append(m.Facts, [2]string{"Resumed at", b(sn.ResumedAt)})
			}
			switch {
			case offline:
				m.Phase = "Offline"
			case !fresh:
				m.Phase = "Last sample"
			case sn.ResumedAt > 0:
				m.Phase = "Resuming"
			case sn.Journal:
				m.Phase = "Changed file"
			default:
				m.Phase = "Shadow copy"
			}
			if speed {
				m.Rate = BytesShort(float64(sn.Sent)/secs) + "/s"
				m.Wire = BytesShort(float64(sn.Payload)/secs) + "/s"
				if left > 0 {
					m.Eta = XferDuration(math.Ceil(float64(left) * secs / float64(sn.Sent)))
				}
			}
			out.Meters = append(out.Meters, rpNamedMeter{p.Letter + ": · File " + itoa(sn.File) + " of " + itoa(sn.Files), m})
		}
	}
	watch := plan != nil && plan.Agent != "" && plan.Job != "" && (plan.Watch || !plan.WatchOff)
	var times, halves []string
	deferred, copying := false, false
	var pending int
	var bytes int64
	unknown, bytesUnknown := false, false
	if disk {
		times = append(times, st.RecoveryPoint)
		if st.Rounds > 0 && st.LastRead != nil {
			out.Rows = append(out.Rows, [2]string{"Last disk round", b(*st.LastRead) + " read, " + b(st.LastSent) + " sent (measured)"})
		}
		compared := ""
		for i := len(st.RecentRounds) - 1; i >= 0; i-- {
			if r := st.RecentRounds[i]; r.Status == "ok" && rpTime(r.FinishedAt) != "" {
				compared = r.FinishedAt
				break
			}
		}
		if compared == "" && st.Failures == 0 {
			compared = rpTime(st.LastEnd)
		}
		v := "None yet"
		switch {
		case compared != "":
			v = when(compared)
			if st.Failures > 0 {
				v += " · " + rpPlural(int64(st.Failures), "round") + " failed since"
			}
		case st.Rounds > 0:
			v = "Not known from this agent"
		}
		out.Rows = append(out.Rows, [2]string{"Last complete comparison", v})
	}
	if plan != nil {
		if len(pairs) == 0 {
			times = append(times, "")
			out.Rows = append(out.Rows, [2]string{"File copies", "Waiting for drive details"})
			if j.Recovery == nil {
				return out
			}
		}
		mode := "Manual"
		switch {
		case watch && plan.Every > 0:
			mode = "Changes copied within seconds, full check every " + itoa(plan.Every) + " minutes"
		case watch:
			mode = "Changes copied within seconds, full checks only when needed"
		case plan.Every > 0:
			mode = "Every " + itoa(plan.Every) + " minutes"
		}
		out.Rows = append(out.Rows, [2]string{"File copies", mode})
		for _, p := range pairs {
			ok := rpTime(p.LastOK)
			if ok == "" && p.FinalOK {
				ok = rpTime(p.FinalAt)
			}
			if ok == "" && p.State == "done" && p.Failed == 0 && !p.SnapMissed && !p.Full && p.Error == "" {
				ok = rpTime(p.LastPass)
			}
			times = append(times, ok)
			var info []string
			var w *VSWatch
			if watch {
				w = p.WatchStatus
			}
			checked := ""
			if w != nil {
				checked = rpTime(w.CheckedAt)
			}
			if p.Error != "" || p.SnapError != "" || p.Full || p.Failed > 0 || p.State == "failed" {
				e := p.Error
				switch {
				case e != "":
				case p.SnapError != "":
					e = p.SnapError
				case p.Full:
					e = "Free space needed"
				case p.Failed > 0:
					e = rpPlural(p.Failed, "file") + " not copied"
				default:
					e = "Copy failed"
				}
				info = append(info, e)
			}
			if watch && !p.FinalOK && !ntfsRe.MatchString(p.FileSystem) {
				info = append(info, "Scheduled copies only")
			} else if watch && !p.FinalOK {
				state := "waiting"
				if w != nil && w.Mode != "" {
					state = w.Mode
				}
				label := map[string]string{"waiting": "Waiting for check", "idle": "Checked", "pending": "Changes found", "copying": "Copying changes", "deferred": "Next scheduled copy", "unavailable": "Quick checks unavailable"}[state]
				if label == "" {
					label = "Unknown"
				}
				observed := !offline && w != nil && w.Pending >= 0 && state != "waiting" && state != "unavailable" && checked != "" && meterFresh(checked, 120*time.Second, now)
				if observed {
					pending += w.Pending
					if w.Pending > 0 {
						if w.BytesKnown {
							bytes += w.PendingBytes
						} else {
							bytesUnknown = true
						}
					}
				} else {
					unknown = true
				}
				if state == "deferred" {
					deferred = true
				}
				if observed && state == "copying" {
					copying = true
				}
				if checked != "" {
					label += " at " + when(checked)
				}
				info = append(info, label)
				if observed {
					s := rpPlural(int64(w.Pending), "path") + " pending"
					if w.Pending > 0 && w.BytesKnown {
						s += ", about " + b(w.PendingBytes) + " to copy"
					}
					if w.Pending > 0 && rpTime(w.Since) != "" {
						s += " since " + when(w.Since)
					}
					info = append(info, s)
				}
				if w != nil && rpTime(w.SentAt) != "" {
					info = append(info, "Last quick copy sent "+b(w.SentBytes)+" across "+rpPlural(w.Files, "file")+" at "+when(w.SentAt))
				}
				if w != nil && w.Detail != "" {
					info = append(info, w.Detail)
				}
			}
			if ok != "" {
				info = append(info, "Last successful copy "+when(ok))
			} else {
				info = append(info, "No successful copy yet")
			}
			if h := halfText(p, now); h != "" {
				info, halves = append(info, h), append(halves, h)
			}
			out.Rows = append(out.Rows, [2]string{p.Letter + ":", strings.Join(info, " · ")})
		}
	}
	all := len(times) > 0
	var oldest time.Time
	for _, t := range times {
		tt, err := time.Parse(time.RFC3339, rpTime(t))
		if rpTime(t) == "" || err != nil {
			all = false
			break
		}
		if oldest.IsZero() || tt.Before(oldest) {
			oldest = tt
		}
	}
	if all {
		out.At = oldest.Format(time.RFC3339)
		if d := now.Sub(oldest); d >= 0 {
			out.Age = int64(d.Seconds())
		} else {
			out.At, unknown = "", true
		}
	}
	if rec := j.Recovery; rec != nil {
		out.Age, out.At = -1, ""
		if rec.AgeSeconds >= 0 {
			out.Age, out.At = rec.AgeSeconds, rpTime(rec.CopyAt)
		}
		v := "Unknown"
		if out.At != "" {
			v = rpAge(float64(out.Age)) + " old · " + when(out.At)
			if len(halves) > 0 {
				v += " · partly overwritten since"
			}
		} else if rpTime(rec.CopyAt) != "" {
			v += " · reported " + when(rec.CopyAt)
		}
		out.Rows = append(out.Rows, [2]string{"Last complete copy", v})
		if rpTime(rec.CompletedAt) != "" {
			out.Rows = append(out.Rows, [2]string{"Copy finished", when(rec.CompletedAt)})
		}
		k := "Last verified primary disks"
		if rec.VerifiedCurrent {
			k = "Verified primary disks"
		}
		v = "Unknown"
		if rec.VerifiedAgeSeconds >= 0 && rpTime(rec.VerifiedAt) != "" {
			v = rpAge(float64(rec.VerifiedAgeSeconds)) + " old · " + when(rec.VerifiedAt)
		}
		out.Rows = append(out.Rows, [2]string{k, v})
		if rpTime(rec.ObservedAt) != "" {
			v = when(rec.ObservedAt)
			if rec.Stale {
				v += " · last known"
			}
			out.Rows = append(out.Rows, [2]string{"Source observed", v})
		}
		if rec.QueueBytes != nil {
			out.Rows = append(out.Rows, [2]string{"Remaining read", b(*rec.QueueBytes)})
		}
		if rec.Rate != nil {
			k = "Read rate"
			if rec.Files {
				k = "File copy rate"
			}
			out.Rows = append(out.Rows, [2]string{k, b(*rec.Rate) + "/s"})
		}
	} else if len(times) > 0 {
		missing := 0
		for _, t := range times {
			if rpTime(t) == "" {
				missing++
			}
		}
		v := "None yet"
		switch {
		case out.At != "":
			v = rpAge(float64(out.Age)) + " (the oldest complete copy, " + when(out.At) + ")"
		case missing < len(times):
			v = "Unknown: " + rpPlural(int64(missing), "drive") + " without a complete copy"
		}
		out.Rows = append(out.Rows, [2]string{"Recovery age", v})
	}
	if len(halves) > 0 {
		out.Half = strings.Join(halves, " ")
		out.Rows = append([][2]string{{"Not finished", out.Half}}, out.Rows...)
	}
	if len(halves) == 0 && !offline && watch && len(pairs) > 0 && (j.Recovery == nil || !j.Recovery.ClockError && !j.Recovery.Stale) {
		var caught []string
		allCaught := true
		for _, p := range pairs {
			if p.FinalOK || !ntfsRe.MatchString(p.FileSystem) {
				continue
			}
			w := p.WatchStatus
			t := ""
			if w != nil && w.Mode == "idle" && w.Pending == 0 && w.Observed == 0 && rpTime(w.CheckedAt) != "" && meterFresh(w.CheckedAt, 120*time.Second, now) {
				t = rpTime(w.CheckedAt)
			}
			if t == "" {
				allCaught = false
			}
			caught = append(caught, t)
		}
		if len(caught) > 0 && allCaught {
			min := caught[0]
			for _, t := range caught[1:] {
				if t < min {
					min = t
				}
			}
			out.Live = min
			out.Rows = append([][2]string{{"Live copy", "Every change copied up to " + when(min)}}, out.Rows...)
		}
	}
	if watch {
		switch {
		case copying:
			out.Waiting = "Copying changes"
		case pending > 0:
			s := ""
			if unknown {
				s = "At least "
			}
			s += rpPlural(int64(pending), "path") + " pending"
			if !bytesUnknown {
				if unknown {
					s += ", at least "
				} else {
					s += ", about "
				}
				s += b(bytes) + " still to copy"
			}
			out.Waiting = s
		case deferred:
			out.Waiting = "Changes deferred"
		case unknown:
			out.Waiting = "Unknown: quick checks have not reported, so this is not zero"
		}
		if out.Waiting != "" {
			v := out.Waiting
			if deferred {
				v += " · Use Sync now to run the scheduled copy early."
			}
			out.Rows = append([][2]string{{"Observed changes", v}}, out.Rows...)
		}
	}
	return out
}

// rpMeterBox is .rp-meter: name, phase and percent, the bar, the four
// figures, and its facts in a right-side drawer (rule 330).
func (r *Replicate) rpMeterBox(m rpNamedMeter) ui.Widget {
	phase := &ui.Label{Text: m.Phase, Size: 12, Weight: ui.WeightSemibold, ColorFn: func(x *ui.Ctx) ui.Color { return x.Theme.Accent }}
	ph := ui.HBox(0, phase)
	ph.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.AccentBg, Radius: 7, Padding: ui.Insets{Top: 3, Right: 8, Bottom: 3, Left: 8}}
	}
	pct := ""
	if m.Pct >= 0 {
		pct = itoa(m.Pct) + "%"
	}
	head := ui.HBox(9, ui.Text(m.Name, 13, ui.WeightBold, ui.ToneText), ph, ui.Spacer(), ui.Text(pct, 13, ui.WeightBold, ui.ToneText))
	head.Align = ui.AlignCenter
	head.StyleFn = func(*ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Right: 3}} }
	kids := []ui.Widget{head}
	if m.Pct >= 0 {
		kids = append(kids, &progressBar{Pct: m.Pct, Known: true})
	}
	fig := func(label, v string) ui.Widget {
		if v == "" {
			v = "—"
		}
		return ui.VBox(3, tipText(label, 12, 11, ui.WeightNormal, "#52647c"), tipText(v, 15, 14, ui.WeightSemibold, "#1b2333"))
	}
	kids = append(kids, newAutoGrid(104, 8, fig(m.LeftLabel, m.Left), fig("Read speed", m.Rate), fig("Network", m.Wire), fig("Time left", m.Eta)))
	if len(m.Facts) > 0 {
		facts := m.Facts
		name := m.Name
		kids = append(kids, ui.NewLinkButton("Transfer details", func() {
			rows := ui.VBox(8, discKV(facts), formHelp("Time left covers this pass or file at the measured read speed. A dash means no current measurement. The next round checks the copy before using a saved position."))
			d := ui.NewDrawer(name+" transfer details", rows)
			d.Width = 480
			d.Open(r.ctx)
		}))
	}
	b := ui.VBox(8, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Panel, Border: x.Theme.Border, BorderW: 1, Radius: 11, Padding: ui.Insets{Top: 13, Right: 15, Bottom: 13, Left: 15}}
	}
	return b
}

// rpHeroTiles is #rpHeroTiles.
func (r *Replicate) rpHeroTiles(a RpAgentRow, j RpJob, tr rpTransfers, offline bool, plan *VSPlan) []ui.Widget {
	spec, st := j.Spec, j.Status
	now := r.Now()
	seeded := rpSeeded(j)
	fs, ds, eff := j.files, j.drives(), j.effState()
	inUse := ds != nil && ds.failed == 0 && ds.inUse > 0
	seedPct := -1
	if fs != nil {
		if !fs.seeded && fs.used > 0 && fs.comparing == nil {
			seedPct = fs.pct
		}
	} else if !seeded {
		var wd, wt float64
		for _, d := range st.Disks {
			cv := diskCover(d)
			switch {
			case cv >= 0:
				wd += cv * float64(d.DiskSize)
				wt += float64(d.DiskSize)
			case d.WorkTotal > 0:
				wd += float64(d.WorkDone)
				wt += float64(d.WorkTotal)
			case d.Chunks > 0:
				wd += float64(d.Done)
				wt += float64(d.Chunks)
			}
		}
		if wt > 0 {
			seedPct = int(math.Min(99, math.Floor(wd*100/wt)))
		}
	}
	var initVal, initTone string
	switch {
	case seeded:
		initVal, initTone = "Complete", "good"
	case eff == "error" && inUse:
		initVal, initTone = rpPlural(ds.failedFiles, "file")+" in use", "warning"
	case eff == "error":
		initVal, initTone = "Failed", "danger"
		if seedPct >= 0 && ds != nil && ds.running > 0 {
			initVal = itoa(seedPct) + "% · Failed"
		}
	case seedPct >= 0:
		initVal, initTone = itoa(seedPct)+"%", "active"
	case eff == "syncing":
		initVal, initTone = "Running", "active"
	default:
		initVal = "Not finished"
	}
	initTitle := ""
	if seeded {
		initTitle = "All selected drives have a copy. Review current replication before cutover."
	}
	tiles := []ui.Widget{rpTile("Initial copy", initVal, initTone, initTitle, false)}
	rpo := spec.RPOMinutes
	if rpo == 0 {
		rpo = 15
	}
	hasRP := tr.At != ""
	late := hasRP && tr.Age > int64(rpo)*60
	label := "Recovery point"
	if j.Recovery != nil {
		label = "Last complete copy"
	}
	val, tone, title := "None yet", "", ""
	if j.Recovery != nil {
		val = "Unknown"
	}
	if hasRP {
		val = rpAge(float64(tr.Age)) + " old"
		tone = "good"
		if late || offline || tr.Half != "" || j.Recovery != nil && j.Recovery.Stale {
			tone = "warning"
		}
		pre := ""
		if tr.Half != "" {
			pre = "Partly overwritten by a later copy that is not finished. "
		}
		if plan != nil {
			pre += "Oldest successful copy "
		}
		title = pre + FmtWhen(tr.At, now, false) + ", alert after " + itoa(rpo) + " minutes"
	}
	tiles = append(tiles, rpTile(label, val, tone, title, false))
	switch {
	case fs != nil && fs.comparing != nil:
		v := "Comparison pending"
		if fs.comparing.State == "running" {
			v = "Comparing files"
		}
		tiles = append(tiles, rpTile("Windows files", v, "", "Verified totals appear after the comparison.", false))
	case fs != nil:
		v := "0 B"
		if fs.used > 0 {
			v = BytesShort(float64(fs.copied)) + " of " + BytesShort(float64(fs.used))
		}
		took := ""
		if st.LastDuration > 0 {
			took = "Last took " + rpAge(st.LastDuration)
		}
		copied := rpTile("Copied · "+plural(fs.count(), "drive"), v, "", took, false)
		if fs.tipCard() != nil {
			tileInfo(copied, "Why source drive totals are larger than copied files", fs.tipCard)
		}
		tiles = append(tiles, copied)
	default:
		v := formatCount(st.Rounds)
		if st.TotalSent > 0 {
			v = BytesShort(float64(st.TotalSent))
		}
		t := ""
		if st.LastDuration > 0 {
			t = "Last took " + rpAge(st.LastDuration)
		}
		tiles = append(tiles, rpTile("Rounds · "+formatCount(st.Rounds), v, "", t, false))
	}
	cutVal, cutTone, cutTitle := "Not yet", "", ""
	var run *LcView
	if plan != nil {
		if cv := r.rpLiveCutoverFor(a.ID, spec.ID); cv != nil && cv.Job == spec.ID {
			run = cv
		}
	}
	switch {
	case run != nil && run.Running:
		cutVal, cutTone = "In progress", "active"
		if lost := r.lcAway(a.ID, run); lost != nil {
			cutVal, cutTone, cutTitle = "No answer", "warning", r.lostText(lost)
		}
	case run != nil && run.Error != "":
		cutVal, cutTone, cutTitle = "Failed", "danger", run.Error
	case st.State == "cut-over" && plan != nil && !lcDone(run):
		cutVal, cutTone, cutTitle = "Confirm target", "warning", "Source replication ended. Check the final drive copies and target startup."
	case st.State == "cut-over":
		cutVal, cutTone = "Done", "good"
	case rpCutAt(j) != "":
		cutVal = FmtWhen(rpCutAt(j), now, false)
	case rpCutMissed(j, now) != "":
		cutVal, cutTone, cutTitle = "Not started", "warning", rpCutMissed(j, now)
	case eff == "error" && inUse:
		cutVal, cutTone, cutTitle = "Needs final copy", "warning", "Some files are held open by programs on the old server. They are copied in the final copy at Cut over, once those programs are stopped and release them."
	case eff == "error":
		cutVal, cutTone, cutTitle = "Not ready", "danger", "One or more drives failed to copy. Inspect the failed drive and resolve the error before cutting over."
	case eff == "syncing":
		cutVal, cutTone = "Not yet", "active"
		if seeded {
			cutVal = "Copying"
		}
	case offline:
		cutVal, cutTone = "Check connection", "warning"
	case st.State == "error":
		cutVal, cutTone = "Not ready", "danger"
	case eff == "cutting-over" || j.cutRuns:
		cutVal, cutTone = "In progress", "active"
	case eff == "paused" || eff == "held":
		cutVal, cutTone = "Paused", "warning"
	case tr.Waiting != "" || late:
		cutVal, cutTone, cutTitle = "Sync first", "warning", tr.Waiting
		if cutTitle == "" {
			cutTitle = "Recovery point exceeds the job limit."
		}
	case seeded && hasRP:
		cutVal, cutTitle = "Review", "Review the cutover checks before switching servers."
	}
	cut := rpTile("Cutover", cutVal, cutTone, cutTitle, false)
	tileInfo(cut, "Estimated cutover phases breakdown", func() ui.Widget { return cutTipCard(r.cutEstFor(a.ID, spec.ID, j)) })
	tiles = append(tiles, cut)
	last := st.LastError
	if fs != nil {
		last = fs.firstError
	}
	if last != "" && eff == "error" {
		tiles = append(tiles, rpTile("Last error", acFirst(last), "danger", last, false))
	}
	return tiles
}

// rpServerTiles is #rpJobServerTiles and its note.
func (r *Replicate) rpServerTiles(a RpAgentRow, j RpJob) []ui.Widget {
	alive := a.Live
	agentTone, agentWord := "warning", "Not answering"
	if alive.Reachable {
		agentTone, agentWord = "good", "Answering"
	} else if alive.Pending {
		agentWord = "Checking…"
	}
	tiles := []ui.Widget{rpTile("Source server", agentName(a), "", a.Address, true), rpTile("Source agent", agentWord, agentTone, alive.Error, true)}
	var tgt *RpTargetRow
	if r.state != nil {
		tgt = rpTargetForJob(r.state, j)
	}
	if tgt != nil {
		n := tgt.Name
		if n == "" {
			n = tgt.Address
		}
		tone := "good"
		if !tgt.Live.Reachable {
			tone = "warning"
		}
		tiles = append(tiles, rpTile("Target server", n, tone, tgt.Address, true))
	} else if j.Spec.Receiver.Address != "" {
		tiles = append(tiles, rpTile("Target receiver", j.Spec.Receiver.Address, "", j.Spec.Receiver.Address, true))
	}
	ver := r.seenVer(a)
	if ver == "" {
		ver = "Unknown"
	}
	tiles = append(tiles, rpTile("Agent version", ver, "", "", true))
	if alive.Platform != "" {
		tiles = append(tiles, rpTile("Platform", alive.Platform, "", "", true))
	}
	out := []ui.Widget{twoCols(tiles...)}
	if !alive.Reachable && alive.Error != "" {
		out = append(out, formHelp(acFirst(alive.Error)))
	}
	return out
}
