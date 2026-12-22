package screens

import (
	ui "serverinventory/src/app/nativeui"
)

// rowFix is dpFixButton for a Jobs row: the one button that fixes what the
// row needs, shown in the row after its hint and in the details pane. It
// covers the fixes the native window can run now: resuming an overdue
// cutover and copying a plan VM again after a failure the catalog says a
// new copy fixes (asRetryRow).
func (j *Jobs) rowFix(r JobRow) (string, func()) {
	if r.State == "cutover" && r.Kind == "plan" {
		if t, fn := j.acFix(r); fn != nil {
			return t, fn
		}
	}
	if r.Placement != nil && r.Kind == "plan" && !(r.Rebalance != nil && r.Rebalance.State == "running") {
		if t, fn := j.placeFix(r); fn != nil {
			return t, fn
		}
	}
	if containsStr(r.Actions, "resumecutover") {
		return "Resume and cut over now", func() { j.askResumeCut(r) }
	}
	if e := j.explain(r); e != nil {
		if run := j.errFix(r, e.Fix); run != nil {
			return e.FixText, run
		}
	}
	return "", nil
}

// explain is the catalog entry for a failed row's reason (errorHelp is
// shown for failed and unreachable rows only).
func (j *Jobs) explain(r JobRow) *ErrorHelp {
	if r.Reason == "" || (r.State != "failed" && r.State != "unreachable") {
		return nil
	}
	return ErrorExplain(r.Reason)
}

// errFix is asDetailMain's fixes for a plan VM, those the native window
// has: retry copies the VM again.
func (j *Jobs) errFix(r JobRow, fix string) func() {
	if r.Kind != "plan" {
		return nil
	}
	switch fix {
	case "retry":
		return func() { j.run("sync", r.Key) }
	case "leftover":
		return func() { j.askCleanup(r) }
	case "signin":
		return func() { j.signInFor(r, false) }
	case "readagain":
		return func() { j.signInFor(r, true) }
	}
	return nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// askResumeCut is the page's Resume and cut over now confirmation.
func (j *Jobs) askResumeCut(r JobRow) {
	if j.ctx == nil {
		return
	}
	tick := ui.NewConfirmTick("I understand "+r.Name+" is shut down and cut over now", nil)
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	run := ui.PrimaryButton("Resume and cut over now", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Resume and cut over "+r.Name+"?", ui.VBox(12,
		formHelp(r.Name+" is resumed by itself (the rest of its plan stays as it is) and its scheduled cutover starts now: its guest is shut down, its last changes are copied and verified, and the Hyper-V VM is created."),
		tick, status), run, cancel)
	var closeFn func()
	run.Disabled = true
	tick.OnChange = func(on bool) { run.Disabled = j.busy || !on; j.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if tick.Checked {
			j.postForm(d, status, run, map[string]any{"action": "resumecutover", "keys": []string{r.Key}, "confirm": "1"}, &closeFn)
		}
	}
	closeFn = d.Open(j.ctx)
}

// Fix button colors (.dp-fix in the Stage design).
var (
	fixFill   = ui.Hex("#fff9ea")
	fixInk    = ui.Hex("#78350f")
	fixBorder = ui.Hex("#e5c07b")
)

// paintFix draws the row's fix button (24 px, 600 12px) at x in cell and
// returns its rectangle.
func paintFix(x *ui.Ctx, c ui.Canvas, text string, at float64, cell ui.Rect) ui.Rect {
	t := x.Theme
	f := t.SansFont(12, ui.WeightSemibold)
	w := c.MeasureText(f, text).W + 20
	if at+w > cell.Right() {
		at = cell.Right() - w
	}
	b := ui.Rect{X: at, Y: cell.Y + (cell.H-24)/2, W: w, H: 24}
	c.FillRoundRect(b, 6, t.Themed(fixFill, ui.TwinFill))
	c.StrokeRoundRect(b, 6, 1, t.Themed(fixBorder, ui.TwinFill))
	ui.TextCentered(c, f, t.Themed(fixInk, ui.TwinText), b.X+10, b, text)
	return b
}

// ErrHelpBox is .err-help: what failed, in plain words, with the fix.
type ErrHelpBox struct {
	ui.Node
	box *ui.Box
}

// TourChapterNames is tourChapterNames: the feature tour's chapters an
// explained error links to.
var TourChapterNames = map[string]string{"plans": "Migration plans", "movevms": "Move VMs", "wizard": "New migration", "vmware": "Virtualization Platforms discovery", "safety": "Safety and endpoint protection", "guard": "Protecting production", "replicate": "Replicate servers"}

// OpenTourChapter opens a chapter of the feature tour in the browser
// (openTourChapter: POST /api/open tour:<id>); the window sets it.
var OpenTourChapter func(id string)

// NewErrHelp makes the box for e; run is nil when the fix is not here.
func NewErrHelp(e *ErrorHelp, fixText string, run func()) *ErrHelpBox {
	title := ui.Text(e.Title+".", 12, ui.WeightBold, ui.ToneBad)
	title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#8f1d14"), ui.TwinText) }
	title.Wrap = true
	text := ui.Text(e.Text, 12, ui.WeightNormal, ui.ToneText)
	text.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#3b2420"), ui.TwinText) }
	text.Wrap = true
	kids := []ui.Widget{title, text}
	var acts []ui.Widget
	if run != nil {
		acts = append(acts, ui.SecondaryButton(fixText, "", run))
	}
	if e.Tour != "" && OpenTourChapter != nil {
		name := TourChapterNames[e.Tour]
		if name == "" {
			name = "feature tour"
		}
		id := e.Tour
		l := ui.NewLinkButton("Help: "+name, func() { OpenTourChapter(id) })
		l.Tooltip = "Opens this chapter of the feature tour in your browser, beside this window"
		acts = append(acts, l)
	}
	if len(acts) > 0 {
		row := ui.HBox(10, append(acts, ui.Spacer())...)
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	h := &ErrHelpBox{box: ui.VBox(4, kids...)}
	h.Children = []ui.Widget{h.box}
	return h
}

func (h *ErrHelpBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	in := ui.MeasureOf(x, h.box, ui.Size{W: avail.W - 21, H: avail.H})
	return ui.Size{W: avail.W, H: in.H + 12}
}

func (h *ErrHelpBox) Layout(x *ui.Ctx, r ui.Rect) {
	h.Bounds = r
	h.box.Layout(x, ui.Rect{X: r.X + 12, Y: r.Y + 6, W: r.W - 21, H: r.H - 12})
}

func (h *ErrHelpBox) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, h.Bounds
	c.FillRoundRect(r, 6, t.Themed(ui.Hex("#fff6f5"), ui.TwinFill))
	c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: 6, H: r.H}, t.Themed(ui.Hex("#fff6f5"), ui.TwinFill))
	c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H}, t.Themed(ui.Hex("#c0392b"), ui.TwinText))
	ui.PaintChildren(x, c, &h.Node)
}

func (h *ErrHelpBox) Event(*ui.Ctx, *ui.Event) bool { return false }

// reasonLines is asDetailMain's error part: the explanation box with its
// fix, then the raw reason (smaller once explained).
func (j *Jobs) reasonLines(r JobRow) []ui.Widget {
	var out []ui.Widget
	if rb := j.rollbackBox(r); rb != nil {
		// A rolled-back VM's box says what happened; its reason is not
		// repeated under it (asDetailMain).
		out = append(out, rb)
		r.Reason = ""
	}
	if r.Placement != nil && r.Kind == "plan" {
		out = append(out, j.placeBox(r))
		r.Reason = ""
	}
	if r.Leftover != nil && r.Kind == "plan" {
		out = append(out, j.leftoverBox(r))
		r.Reason = ""
	}
	if r.State == "cutover" && r.Kind == "plan" {
		// The messages give way to the after-cutover checklist (acAsCell).
		if ac := j.acPanel(r); ac != nil {
			out = append(out, ac)
			r.Reason = ""
		}
		if db := j.diagBox(r); db != nil {
			out = append(out, db)
		}
	}
	if r.Reason == "" {
		return j.resumeLine(r, out)
	}
	e := j.explain(r)
	if e != nil {
		out = append(out, NewErrHelp(e, e.FixText, j.errFix(r, e.Fix)))
	}
	l := ui.Text(r.Reason, 12, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	if e != nil {
		l.Size, l.Tone = 11, ui.ToneMuted
	}
	out = append(out, l)
	return j.resumeLine(r, out)
}

func (j *Jobs) resumeLine(r JobRow, out []ui.Widget) []ui.Widget {
	if containsStr(r.Actions, "resumecutover") {
		rc := ui.SecondaryButton("Resume and cut over now", "", func() { j.askResumeCut(r) })
		rc.Tooltip = "Resumes " + r.Name + " alone and starts its overdue cutover now"
		out = append(out, ui.HBox(0, rc, ui.Spacer()))
	}
	return out
}
