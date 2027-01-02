package screens

import (
	"fmt"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// A migration's details (mhRenderDetail), in the History pane and in the
// History & Cutover drawer: the totals, the four-phase cutover estimate, a
// card for each drive, the recorded errors, the sync runs and the cutovers.

// mhShown is how many sync runs the details list.
const mhShown = 40

// mhSec is .mh-sec: a title over its content.
func mhSec(title string, kids ...ui.Widget) ui.Widget {
	t := bodyMin(title, 13, 12, ui.WeightBold, "#101828")
	return ui.VBox(8, append([]ui.Widget{t}, kids...)...)
}

// bodyMin is bodyText with its own smallest size (font-size:max(min, size)).
func bodyMin(s string, size, min float64, weight int, ink string) *ui.Label {
	l := bodyText(s, size, weight, ink)
	l.FzMin = min
	return l
}

// mhCard is a bordered card of the details.
func mhCard(gap float64, line, fill string, pad ui.Insets, kids ...ui.Widget) *ui.Box {
	b := ui.VBox(gap, kids...)
	l, f := ui.Hex(line), ui.Hex(fill)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(f, ui.TwinFill), Border: x.Theme.Themed(l, ui.TwinFill), BorderW: 1, Radius: 8, Padding: pad}
	}
	return b
}

var mhItemPad = ui.Insets{Top: 7, Right: 10, Bottom: 7, Left: 10}

// mhMono is .ce-phase-time: a figure.
func mhMono(s string) *ui.Label {
	return &ui.Label{Text: s, Size: 12, FzMin: 11, Mono: true, Weight: ui.WeightBold, Tone: ui.ToneText}
}

// mhPlain is a run's own name.
func mhPlain(s string) *ui.Label {
	l := bodyMin(s, 12, 11, ui.WeightBold, "#101828")
	l.Wrap = false
	return l
}

// mhRunCard is .mh-sync-item: what ran, how it went, when and how long,
// over one line of details.
func (h *HistoryView) mhRunCard(label, status, started, finished string, seconds float64, bits []string) ui.Widget {
	st, tone := MhState(status)
	at := bodyMin(h.when(started, h.when(finished, "Unknown time")), 12, 11, ui.WeightNormal, "#344054")
	at.Wrap = false
	top := ui.HBox(10, mhPlain(label), newBadge(st, tone), ui.Spacer(), at, mhMono(MhDur(seconds)))
	top.Align = ui.AlignCenter
	card := mhCard(3, "#e4e8ef", "#ffffff", mhItemPad, top)
	if len(bits) > 0 {
		card.Children = append(card.Children, bodyText(strings.Join(bits, " · "), 11.5, ui.WeightNormal, "#52647c"))
	}
	return card
}

// mhDriveCard is .mh-drive-card; wide is the only drive's full-width card.
func (h *HistoryView) mhDriveCard(d HistoryDrive, wide bool) ui.Widget {
	title := d.Key
	if d.Label != "" && d.Label != d.Key {
		title += " (" + d.Label + ")"
	}
	bt, tone := "Ready", "good"
	if d.FailedCount > 0 {
		bt, tone = formatCount(d.FailedCount)+" failed", "danger"
	}
	head := ui.HBox(8, grow(bodyMin(title, 13, 12, ui.WeightBold, "#101828")), newBadge(bt, tone))
	head.Align = ui.AlignCenter
	grid := ui.VBox(4)
	put := func(kv ...string) {
		pair := newEqualCols(2, 10)
		for i := 0; i+1 < len(kv); i += 2 {
			k := bodyText(kv[i], 11.5, ui.WeightNormal, "#52647c")
			row := ui.HBox(6, grow(k), mhMono(kv[i+1]))
			row.Align = ui.AlignCenter
			pair.Children = append(pair.Children, row)
		}
		grid.Children = append(grid.Children, pair)
	}
	put("Total drive time", MhDur(d.TotalSeconds), "Initial copy", MhDur(d.InitialSeconds))
	put("Last pass", MhDur(d.LastSeconds), "Median delta", MhDur(d.MedianDeltaSeconds))
	if wide {
		put("Sync passes", formatCount(d.SyncCount), "Last synced", h.when(d.LastSyncAt, "Never"))
	} else {
		// A date beside its name does not fit half of a narrow card.
		put("Sync passes", formatCount(d.SyncCount))
		last := newEqualCols(1, 0)
		row := ui.HBox(6, grow(bodyText("Last synced", 11.5, ui.WeightNormal, "#52647c")), mhMono(h.when(d.LastSyncAt, "Never")))
		row.Align = ui.AlignCenter
		last.Children = []ui.Widget{row}
		grid.Children = append(grid.Children, last)
	}
	card := mhCard(6, "#dce3ec", "#ffffff", ui.Insets{Top: 7, Right: 10, Bottom: 7, Left: 10}, head, grid)
	if d.ShadowStorageBytes > 0 {
		card.Children = append(card.Children, formHelp(BytesShort(float64(d.ShadowStorageBytes))+" Volume Shadow Copies excluded on source"))
	}
	if d.LastError != "" {
		e := mhCard(0, "#f1b3ad", "#fff4f3", ui.Insets{Top: 4, Right: 8, Bottom: 4, Left: 8}, bodyText(d.LastError, 11.5, ui.WeightNormal, "#9b2c22"))
		card.Children = append(card.Children, e)
	}
	return card
}

// mhErrCard is .mh-err-item.
func (h *HistoryView) mhErrCard(e HistoryError) ui.Widget {
	at := bodyMin(h.when(e.At, "Unknown time"), 12, 11, ui.WeightNormal, "#344054")
	at.Wrap = false
	top := ui.HBox(10, ui.Spacer(), at)
	top.Align = ui.AlignCenter
	if e.RunLabel != "" {
		top.Children = append(top.Children, newBadge(e.RunLabel, "neutral"))
	}
	if e.Drive != "" {
		top.Children = append(top.Children, newBadge(e.Drive, "warning"))
	}
	if e.Code != "" {
		top.Children = append(top.Children, newBadge("Error "+e.Code, "danger"))
	}
	card := mhCard(3, "#f1b3ad", "#fff9f8", mhItemPad, top)
	if e.Message != "" {
		card.Children = append(card.Children, bodyMin(e.Message, 12, 11, ui.WeightNormal, "#7f1d1d"))
	}
	if e.FilesCount > 0 {
		card.Children = append(card.Children, formHelp(formatCount(int(e.FilesCount))+" files affected"))
	}
	if len(e.SampleFiles) > 0 {
		l := bodyText(strings.Join(e.SampleFiles, "\n"), 11, ui.WeightNormal, "#344054")
		l.Mono = true
		card.Children = append(card.Children, mhCard(0, "#e4e8ef", "#f8fafc", ui.Insets{Top: 4, Right: 7, Bottom: 4, Left: 7}, l))
	}
	return card
}

// detailKids is mhRenderDetail without its header: the totals, the export
// row (when given) and the sections.
func (h *HistoryView) detailKids(m *Migration, est *Estimate, exportRow ui.Widget) []ui.Widget {
	errTone := "good"
	if m.ErrorCount > 0 {
		errTone = "warning"
	}
	strip := &KpiStrip{Tiles: [][3]string{
		{"Active time", MhDur(m.TotalActiveSeconds), "blue"},
		{"All drives sum", MhDur(m.TotalDriveSeconds), ""},
		{"Elapsed span", MhDur(m.TotalWallSeconds), ""},
		{"Sync runs", formatCount(m.SyncCount), ""},
		{"Errors", formatCount(m.ErrorCount), errTone},
		{"Last sync", h.when(m.LastSyncAt, "Never"), ""},
	}}
	if m.FailedSyncCount > 0 {
		strip.Subs = map[string]string{"Sync runs": formatCount(m.FailedSyncCount) + " failed"}
	}
	kids := []ui.Widget{strip}
	if exportRow != nil {
		kids = append(kids, exportRow)
	}
	if b := CeBreakdown(est, false, "Estimated cutover time (4 phases)"); b != nil {
		kids = append(kids, b)
	}
	title := fmt.Sprintf("Time per drive (%s)", formatCount(len(m.Drives)))
	if len(m.Drives) == 0 {
		kids = append(kids, mhSec(title, formHelp("No per-drive timings are recorded yet.")))
	} else {
		grid := newAutoGrid(220, 8)
		for _, d := range m.Drives {
			grid.Children = append(grid.Children, h.mhDriveCard(d, len(m.Drives) == 1))
		}
		kids = append(kids, mhSec(title, grid))
	}

	errs := HistoryErrors(*m)
	if len(errs) > 0 || m.ErrorCount > 0 {
		n := len(errs)
		if m.ErrorCount > n {
			n = m.ErrorCount
		}
		list := ui.VBox(6)
		if len(errs) == 0 {
			list.Children = append(list.Children, formHelp("Errors were counted during earlier runs before detailed logs were retained."))
		}
		if len(errs) > 80 {
			errs = errs[:80]
		}
		for _, e := range errs {
			list.Children = append(list.Children, h.mhErrCard(e))
		}
		kids = append(kids, mhSec(fmt.Sprintf("Recorded errors (%s)", formatCount(n)), list))
	}

	n := m.SyncCount
	if n == 0 {
		n = len(m.Syncs)
	}
	list := ui.VBox(6)
	if len(m.Syncs) == 0 {
		list.Children = append(list.Children, formHelp("No sync runs recorded yet."))
	}
	for i := len(m.Syncs) - 1; i >= 0 && len(m.Syncs)-i <= mhShown; i-- {
		s := m.Syncs[i]
		label := map[string]string{"initial": "Initial copy", "final": "Final copy"}[s.Kind]
		if label == "" {
			label = "Incremental sync"
		}
		if s.Seq > 0 {
			label = fmt.Sprintf("#%d · %s", s.Seq, label)
		}
		var bits []string
		moved := s.BytesTransferred
		if moved == 0 {
			moved = s.BytesRead
		}
		if moved > 0 {
			bits = append(bits, BytesShort(float64(moved)))
		}
		if s.Trigger != "" {
			bits = append(bits, s.Trigger)
		}
		for _, d := range s.Drives {
			bits = append(bits, driveColon(d.Key)+" "+MhDur(d.DurationSeconds))
		}
		list.Children = append(list.Children, h.mhRunCard(label, s.Status, s.StartedAt, s.FinishedAt, s.DurationSeconds, bits))
	}
	if len(m.Syncs) > mhShown {
		list.Children = append(list.Children, formHelp(fmt.Sprintf("Showing the most recent %d of %s recorded sync runs.", mhShown, formatCount(n))))
	}
	kids = append(kids, mhSec(fmt.Sprintf("Sync runs (%s)", formatCount(n)), list))

	if len(m.Cutovers) > 0 {
		list := ui.VBox(6)
		for i := len(m.Cutovers) - 1; i >= 0; i-- {
			c := m.Cutovers[i]
			var bits []string
			for _, p := range c.Phases {
				t, v := p.Title, MhDur(p.DurationSeconds)
				if t == "" {
					t = p.ID
				}
				if p.Status == "skipped" {
					v = "Skipped"
				}
				bits = append(bits, t+": "+v)
			}
			list.Children = append(list.Children, h.mhRunCard("Cutover", c.Status, c.StartedAt, c.FinishedAt, c.DurationSeconds, bits))
		}
		kids = append(kids, mhSec(fmt.Sprintf("Recorded cutovers (%s)", formatCount(len(m.Cutovers))), list))
	}
	return kids
}

// driveColon is a drive's name before its time: "C:" keeps its own colon.
func driveColon(key string) string {
	if key == "" {
		key = "Drive"
	}
	return strings.TrimSuffix(key, ":") + ":"
}
