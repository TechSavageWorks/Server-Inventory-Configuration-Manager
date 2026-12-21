package screens

import (
	"context"
	"io"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Cluster validation report (the page's #hbValDialog and hbValOpen): Verify's
// cluster test rows open Microsoft's validation report at the test's section.
// The page shows /api/hvbuild/validationreport in a sandboxed frame; here the
// same answer is read by the native report reader (reportdoc.go), opened on
// the test's section, with Open full report (/api/open hvbuildreport) for
// the original page.

// hbValWin is the open window.
type hbValWin struct {
	dlg    *ui.Dialog
	frame  *hbValFrame
	status *ui.Label
	closed bool
	// reader is the report once read (tests).
	reader *ReportReader
}

// hbValFrame is .hb-val-frame: the report at min(70vh, 720px) with a
// 1 px #d6dbe3 border and 6 px corners.
type hbValFrame struct {
	ui.Node
}

func (f *hbValFrame) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 720.0
	if x != nil && x.UI != nil {
		if vh := x.UI.WindowSize().H; vh > 0 {
			h = math.Min(h, math.Max(240, 0.7*vh))
		}
	}
	return ui.Size{W: avail.W, H: h}
}

func (f *hbValFrame) Layout(x *ui.Ctx, r ui.Rect) {
	f.Bounds = r
	if len(f.Children) > 0 {
		f.Children[0].Layout(x, ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2})
	}
}

func (f *hbValFrame) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(f.Bounds, 6, x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill))
	ui.PaintChildren(x, c, &f.Node)
	c.StrokeRoundRect(f.Bounds, 6, 1, x.Theme.Themed(ui.Hex("#d6dbe3"), ui.TwinFill))
}

func (f *hbValFrame) Event(*ui.Ctx, *ui.Event) bool { return false }

// openValReport is hbValOpen(section): section is the test's anchor in the
// report and test its name ("" opens the report from its start).
func (h *HvBuild) openValReport(section, test string) *hbValWin {
	if h.ctx == nil {
		return nil
	}
	if w := h.valWin; w != nil && !w.closed {
		w.dlg.Close()
	}
	w := &hbValWin{frame: &hbValFrame{}}
	w.status = ui.Text("Reading the validation report…", 12.5, ui.WeightNormal, ui.ToneMuted)
	w.status.Wrap = true
	w.frame.Children = []ui.Widget{ui.VBox(0, w.status)}
	w.frame.Children[0].(*ui.Box).Style.Padding = ui.Insets{Top: 16, Right: 16, Bottom: 16, Left: 16}
	full := ui.SecondaryButton("Open full report", "", func() { h.open("hvbuildreport") })
	full.Tooltip = "Opens Microsoft's report in your browser"
	actions := ui.HBox(8, full, ui.Spacer())
	w.dlg = actDialog(h.ctx, "Cluster validation report", ui.VBox(10, w.frame, actions))
	w.dlg.Width = 1100
	w.dlg.OnClose = func() { w.closed = true }
	h.valWin = w
	w.dlg.Show(h.ctx)
	s, ok := h.api.(streamer)
	if !ok {
		w.status.Text, w.status.Tone = "This window cannot read the report. Open full report shows it.", ui.ToneBad
		return w
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var src string
		body, err := s.Stream(ctx, "GET", "/api/hvbuild/validationreport", nil)
		if err == nil {
			data, rerr := io.ReadAll(io.LimitReader(body, 64<<20))
			body.Close()
			src, err = string(data), rerr
		}
		h.onUI(func() {
			if w.closed {
				return
			}
			if err != nil {
				w.status.Text, w.status.Tone = "The validation report could not be read: "+err.Error()+" Open full report shows the saved file.", ui.ToneBad
				h.relayout()
				return
			}
			doc := ParseReport(src)
			if len(doc.Sections) == 0 {
				w.status.Text, w.status.Tone = "The validation report has no sections to show. Open full report shows it as it is.", ui.ToneWarn
				h.relayout()
				return
			}
			w.reader = NewReportReader(doc)
			w.reader.Show(hbValSection(doc, src, section, test))
			w.frame.Children = []ui.Widget{w.reader}
			h.relayout()
		})
	}()
	return w
}

// hbValSection picks the section a test row links to: the first section
// whose heading follows the anchor in the report, else the one named for
// the test, else the first.
func hbValSection(doc *RDoc, src, anchor, test string) int {
	low := strings.ToLower(src)
	if anchor != "" {
		at := -1
		for _, pat := range []string{`name="` + anchor + `"`, `id="` + anchor + `"`, `name='` + anchor + `'`, `id='` + anchor + `'`, `name=` + anchor + `>`} {
			if i := strings.Index(low, strings.ToLower(pat)); i >= 0 {
				at = i
				break
			}
		}
		if at >= 0 {
			best, bestAt := -1, -1
			for i, s := range doc.Sections {
				if s.ID == anchor {
					return i
				}
				t := strings.ToLower(strings.TrimSpace(s.Title))
				if t == "" {
					continue
				}
				if j := strings.Index(low[at:], t); j >= 0 && (bestAt < 0 || j < bestAt) {
					best, bestAt = i, j
				}
			}
			if best >= 0 {
				return best
			}
		}
	}
	if test != "" {
		for i, s := range doc.Sections {
			if strings.EqualFold(strings.TrimSpace(s.Title), strings.TrimSpace(test)) {
				return i
			}
		}
	}
	return 0
}
