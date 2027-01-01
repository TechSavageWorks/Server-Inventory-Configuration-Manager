package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// rowFix is dpFixButton for a Jobs row: the one button that fixes what the
// row needs, shown in the row after its hint and in the details pane. It
// covers the fixes the native window can run now: resuming an overdue
// cutover and copying a plan VM again after a failure the catalog says a
// new copy fixes (asRetryRow).
func (j *Jobs) rowFix(r JobRow) (string, func()) {
	if v := j.movedRoll(r); v != nil {
		if b := j.halfAgain(v); b != nil {
			return b.Text, b.OnClick
		}
		return "", nil
	}
	if r.StillOn {
		return shutOffText, func() { j.askShutOff(r) }
	}
	if r.RestartReady && j.RestartOf != nil {
		if t, fn := j.RestartOf(j.ctx, r.Agent, r.Job); fn != nil {
			return t, fn
		}
	}
	if _, v := j.planVM(r); v != nil && r.PlanHint != "" && (r.PlanTone == "bad" || r.PlanTone == "warn") && v.Live == nil {
		// The plan's own words stand in the row, with the plan's fix; when
		// it has none, the row's own (asRowState).
		if t, fn := j.planFix(r); fn != nil {
			return t, fn
		}
		r.PlanHint = ""
	}
	if r.Placement != nil && r.Kind == "plan" && !(r.Rebalance != nil && r.Rebalance.State == "running") {
		if t, fn := j.placeFix(r); fn != nil {
			return t, fn
		}
	}
	if r.Kind == "plan" && rowDownCut(r) && r.Down.Step == "" {
		return "Finish the cutover", func() { j.askFinishCut(r.Plan, r.PlanName, r.VM, r.Name) }
	}
	if r.Kind == "plan" {
		if t, fn := j.leftoverFix(r, false); fn != nil {
			return t, fn
		}
	}
	if e := j.explain(r); e != nil && r.Leftover == nil && r.Placement == nil && !(r.Down != nil && r.Down.Interrupted) {
		if run := j.errFix(r, e.Fix); run != nil {
			return e.FixText, run
		}
	}
	if containsStr(r.Actions, "resumecutover") {
		return resumeCutLabel(r), func() { j.askResumeCut(r) }
	}
	if containsStr(r.Actions, "oldvm") {
		return oldVMLabel(r), func() { j.askOldVM(r) }
	}
	if r.State == "cutover" && r.Kind == "plan" {
		return j.acFix(r)
	}
	return "", nil
}

// planFix is dpFixButton(mpStateCell(v)): the first of the plan VM's own
// fixes, in the order its details show them. A first fix that is off now
// leaves the row without a button.
func (j *Jobs) planFix(r JobRow) (string, func()) {
	p, v := j.planVM(r)
	if v.RolledBack != nil && !when(v.RolledBack.Again) {
		if v.isHalfBack() {
			if b := j.halfAgain(v); b != nil {
				return b.Text, b.OnClick
			}
			return "", nil
		}
		if b := j.againButton(p, v); !b.Disabled {
			return b.Text, b.OnClick
		}
		return "", nil
	}
	if v.pastCutover() {
		return j.acFix(r)
	}
	if v.CutoverBlocked != "" && (p.Paused || v.Paused) {
		return "Resume and cut over now", func() { j.askPlanCut(p, v) }
	}
	if v.missed() && v.Test == nil && v.Leftover == nil && v.State != "testing" && (v.Method == "offline" || v.Seeded) {
		return "Cut over now…", func() { j.askPlanCut(p, v) }
	}
	if r.Placement != nil && v.State == "failed" && v.Leftover == nil && !v.isDown() && !(r.Rebalance != nil && r.Rebalance.State == "running") {
		if t, fn := j.placeFix(r); fn != nil {
			return t, fn
		}
	}
	if v.isDown() && v.Down.Step == "" && !v.Down.newRuns() && !v.Down.newMaybe() && v.canCut() {
		return "Finish the cutover", func() { j.askFinishCut(p.ID, p.Name, v.ID, v.Name) }
	}
	lo := r
	lo.Leftover, lo.Down = v.Leftover, v.Down
	if t, fn := j.leftoverFix(lo, v.isDown()); fn != nil && v.State != "cutting" {
		return t, fn
	}
	if v.Gate != nil && !v.Gate.Test && !v.Gate.Running && v.State != "done" {
		b := j.gateCheckButton(p, v)
		return b.Text, b.OnClick
	}
	if v.Attention != "" && v.State != "done" {
		if e := ErrorExplain(v.Attention); e != nil {
			if run := j.errFix(r, e.Fix); run != nil && (e.Fix != "retry" || v.Test == nil && v.Method != "offline" && v.State != "cutting") {
				return e.FixText, run
			}
		}
	}
	if b := j.testRunButton(p, v); b != nil {
		return b.Text, b.OnClick
	}
	noRoom := r.Placement != nil && v.State == "failed" && v.Leftover == nil && !v.isDown()
	if v.Error == "" || noRoom || v.isDown() && v.Down.Interrupted || v.Leftover != nil && v.Leftover.FromCutover && v.Leftover.CreateError != "" {
		return "", nil
	}
	retry := v.State == "failed" && !v.isDown() && v.Leftover == nil && v.Test == nil && v.Method != "offline"
	if e := ErrorExplain(v.Error); e != nil && !(e.Fix == "retry" && !retry) && !(e.Fix == "leftover" && v.Leftover != nil) {
		if run := j.errFix(r, e.Fix); run != nil {
			return e.FixText, run
		}
	}
	if enc := mpEncHomeRe.MatchString(v.Error); retry && !enc {
		text, _ := v.retryWords()
		return text, func() { j.run("sync", r.Key) }
	} else if enc && v.State != "done" && v.Method != "offline" && mpEncHomeVddkRe.MatchString(v.Error) {
		return "Retry with VDDK", func() { j.planPost(map[string]any{"action": "sync", "id": p.ID, "vmIds": []string{v.ID}}) }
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
	if fix == "elevate" && j.Elevate != nil {
		return j.Elevate
	}
	if server, ok := strings.CutPrefix(fix, trustFixKind); ok && j.ctx != nil {
		return func() {
			askTrust(j.ctx, j.api, j.onUI, server, func(text string, bad bool) {
				j.ctx.UI.Notice(text, bad)
				j.showPane()
				j.relayout()
			})
		}
	}
	if r.Kind != "plan" {
		return nil
	}
	switch fix {
	case "consolidate", "snapshots":
		if j.OpenMove != nil {
			return func() { j.OpenMove(r.VM, r.Name) }
		}
	case "decrypt":
		if j.MigrateVMs != nil {
			return func() { j.MigrateVMs([]string{r.VM}) }
		}
	case "netmap":
		return func() { j.openPlanNetworks(r.Plan) }
	case "retry":
		return func() { j.run("sync", r.Key) }
	case "leftover":
		return func() { j.askCleanup(r) }
	case "leftcheckpoint":
		return func() { j.askLeftCheckpoint(r) }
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

// askLeftCheckpoint is mpLeftCheckpoint: a checkpoint this computer has no
// record of; only a person knows whether another computer copies (rule 630).
func (j *Jobs) askLeftCheckpoint(r JobRow) {
	if j.ctx == nil {
		return
	}
	cfmAskAlways(j.ctx, "Remove the checkpoint of an earlier copy", []string{
		"Only do this when no other computer copies " + r.Name + " right now: its copy would end. Hyper-V merges the checkpoint into the disks, whether " + r.Name + " runs or is off, then the copy starts again.",
		`Only the checkpoint named "Server Inventory and Migration Manager copy" is removed. Other checkpoints stay.`,
		cfmNames([]string{r.Name})}, "Remove and copy again", func() {
		j.planPost(map[string]any{"action": "sync", "id": r.Plan, "vmIds": []string{r.VM}, "removeCheckpoint": true})
	})
}

// resumeCutLabel is asResumeCutButton's text: a missed cutover (rule 408)
// is not paused, so there is nothing to resume.
func resumeCutLabel(r JobRow) string {
	if r.CutoverMissed != "" {
		return "Cut over now…"
	}
	return "Resume and cut over now"
}

// oldVMLabel is asOldVMButton's text: what the plan chose for the old VM.
func oldVMLabel(r JobRow) string {
	if r.OldVMFix != "" {
		return r.OldVMFix
	}
	return "Change the old VM"
}

// askResumeCut is the confirmation of Resume and cut over now, and of Cut
// over now for a missed cutover: the same question as the plan's own buttons
// (rule 552).
func (j *Jobs) askResumeCut(r JobRow) {
	title, button := "Resume and cut over "+r.Name, resumeCutLabel(r)
	text := r.Name + " is resumed by itself (the rest of its plan stays as it is) and its scheduled cutover starts now: "
	if r.CutoverMissed != "" {
		title = "Cut over " + r.Name + " now"
		text = "Its cutover did not start at its time. It starts now instead: "
		if strings.Contains(r.CutoverMissed, cutStoppedMark) {
			text = r.CutoverMissed + " It starts again now: "
		} else if _, v := j.planVM(r); v != nil && when(v.CutoverMissed) {
			text = "Its cutover was scheduled for " + FmtWhen(v.CutoverMissed, j.Now(), false) + " and did not start. It starts now instead: "
		}
	}
	var vms []string
	if r.Kind == "plan" && r.VM != "" {
		vms = []string{r.VM}
	}
	j.askRowAct(title, button, text+"its guest is shut down, its last changes are copied and verified, and the Hyper-V VM is created.",
		"I understand "+r.Name+" is shut down and moved now", r.Name, map[string]any{"action": "resumecutover", "keys": []string{r.Key}, "confirm": "1"}, j.cutNotesBox(vms))
}

// askOldVM is the confirmation for the old VM of a job cut over before the
// update (rule 409).
func (j *Jobs) askOldVM(r JobRow) {
	j.askRowAct(oldVMLabel(r)+"?", oldVMLabel(r),
		"Changes the powered-off old VMware VM "+r.OldVM+" as the plan chose. "+r.Name+" was cut over before this version was installed, so nothing is changed without you. Records are saved first, so a rollback puts it back.",
		"", "", // the page always asks this one, without a box
		map[string]any{"action": "oldvm", "keys": []string{r.Key}}, formHelp(cfmNames([]string{r.OldVM})))
}

// askRowAct asks before a row's action is posted: with a tick box, or, when
// understand is empty, with the question alone in every style. name is what
// the typed style asks for.
func (j *Jobs) askRowAct(title, button, text, understand, name string, body map[string]any, more ...ui.Widget) {
	if j.ctx == nil {
		return
	}
	tick := ui.NewConfirmTick(understand, nil)
	if name != "" {
		typedAs(tick, name, "Type the server's name to confirm")
	}
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, append(append([]ui.Widget{formHelp(text)}, more...), tick, status)...), run, cancel).Confirm(640)
	var closeFn, failed func()
	tick.OnChange = func(on bool) { run.Disabled = j.busy || !on; j.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if tick.Checked {
			j.postForm(d, status, run, body, &closeFn, func() { failed() })
		}
	}
	startConfirm(d, j.ctx, tick, run, understand == "", &closeFn, &failed)
	j.planConfirmLast = &planConfirmUI{tick: tick, run: run}
}

// fixBorder is a fix button's edge (.dp-fix in the Stage design).
var fixBorder = ui.Hex("#e5c07b")

// fixLead is where a fix button's words start: after its icon, when its
// words have one (uiIconFor), as the page puts one in every fix button.
func fixLead(x *ui.Ctx, text string) (string, float64) {
	if ic := ui.IconFor(text); ui.HasIcon(ic) {
		return ic, 23 + 5*x.Sp()
	}
	return "", 11
}

// fixW is the width of a row's fix button.
func fixW(x *ui.Ctx, text string) float64 {
	_, lead := fixLead(x, text)
	return lead + x.Measure(x.Theme.SansFont(12, ui.WeightSemibold), text).W + 11
}

// paintFix draws the row's fix button (24 px, 600 12px) at x in cell and
// returns its rectangle.
func paintFix(x *ui.Ctx, c ui.Canvas, text string, at float64, cell ui.Rect) ui.Rect {
	t := x.Theme
	return paintFixAs(x, c, text, at, cell, t.WarningSoft, t.Themed(fixBorder, ui.TwinFill), t.WarningInk)
}

// paintFixAs is paintFix in other colors: outside Jobs a row's fix looks
// like any secondary button.
func paintFixAs(x *ui.Ctx, c ui.Canvas, text string, at float64, cell ui.Rect, fill, line, ink ui.Color) ui.Rect {
	t := x.Theme
	f := t.SansFont(12, ui.WeightSemibold)
	ic, lead := fixLead(x, text)
	w := fixW(x, text)
	if at+w > cell.Right() {
		at = cell.Right() - w
	}
	b := ui.Rect{X: at, Y: cell.Y + (cell.H-24)/2, W: w, H: 24}
	c.FillRoundRect(b, 6, fill)
	c.StrokeRoundRect(b, 6, 1, line)
	if ic != "" {
		ui.Icon(c, ic, ui.Rect{X: b.X + 9, Y: b.Y + 5, W: 14, H: 14}, ink)
	}
	ui.TextCentered(c, f, ink, b.X+lead, b, text)
	ui.RowButton(x, b)
	return b
}

// ErrHelpBox is .err-help: what failed, in plain words, with the fix.
type ErrHelpBox struct {
	ui.Node
	// said is the answer that took the refusal's place: the box is green.
	said bool
	box  *ui.Box
}

// NewErrHelp makes the box for e; run is nil when the fix is not here.
func NewErrHelp(e *ErrorHelp, fixText string, run func()) *ErrHelpBox {
	kids := []ui.Widget{mvRich(e.Title+".", "#8f1d14", e.Text, "#3b2420", nil)}
	said := trustSaid(e.Fix)
	if said != "" {
		kids = []ui.Widget{trustDone(said)}
	} else if run != nil {
		kids = append(kids, mvTop(5, ui.HBox(0, stateBtn(ui.SecondaryButton(fixText, "", run)), ui.Spacer())))
	}
	h := &ErrHelpBox{said: said != "", box: ui.VBox(0, kids...)}
	h.Children = []ui.Widget{h.box}
	return h
}

func (h *ErrHelpBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	px, py := 9*x.Sp(), 6*x.Sp()
	in := ui.MeasureOf(x, h.box, ui.Size{W: avail.W - 3 - 2*px, H: avail.H})
	return ui.Size{W: avail.W, H: in.H + 2*py}
}

func (h *ErrHelpBox) Layout(x *ui.Ctx, r ui.Rect) {
	h.Bounds = r
	px, py := 9*x.Sp(), 6*x.Sp()
	h.box.Layout(x, ui.Rect{X: r.X + 3 + px, Y: r.Y + py, W: r.W - 3 - 2*px, H: r.H - 2*py})
}

func (h *ErrHelpBox) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, h.Bounds
	back, edge := "#fff6f5", "#c0392b"
	if h.said {
		back, edge = "#f2fbf5", "#1d6b43"
	}
	c.FillRoundRect(r, 6, t.Themed(ui.Hex(back), ui.TwinFill))
	c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: 6, H: r.H}, t.Themed(ui.Hex(back), ui.TwinFill))
	c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H}, t.Themed(ui.Hex(edge), ui.TwinText))
	ui.PaintChildren(x, c, &h.Node)
}

func (h *ErrHelpBox) Event(*ui.Ctx, *ui.Event) bool { return false }

// asReason is .as-reason: a row's own words, folded when long.
func asReason(text string, explained bool) ui.Widget {
	l := ui.Text(text, 11.5, ui.WeightNormal, ui.ToneText)
	l.FzMin, l.Wrap, l.ColorFn = 10.5, true, mvColor("#52647c")
	if explained {
		l.Size, l.ColorFn = 11, mvColor(explainedInk)
	}
	return mvTop(3, capWide(340, ui.NewErrLine(l)))
}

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
	out = append(out, j.rollbackOf(r)...)
	if r.Placement != nil && r.Kind == "plan" {
		out = append(out, j.placeBox(r))
		r.Reason = ""
	}
	if r.Down != nil && r.Kind == "plan" {
		out = append(out, j.downBox(r.Down, r.Plan, r.PlanName, r.VM, r.Name, rowDownCut(r), rowDownWhy(r.Reason)))
		if r.Down.Interrupted {
			r.Reason = ""
		}
	}
	if r.Leftover != nil && r.Kind == "plan" {
		if !r.Leftover.saidByDown(r.Down) {
			out = append(out, j.leftoverBox(r, r.Down != nil))
		}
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
		return out
	}
	e := j.explain(r)
	if e != nil {
		out = append(out, NewErrHelp(e, e.FixText, j.errFix(r, e.Fix)))
	}
	out = append(out, asReason(r.Reason, e != nil))
	return out
}

// comingTasks are the tasks that come and go with the row's state (the
// page's data-dp-comes), which stand last (rule 451).
func (j *Jobs) comingTasks(r JobRow) []*ui.Task {
	var out []*ui.Task
	if containsStr(r.Actions, "resumecutover") {
		t := &ui.Task{Text: resumeCutLabel(r), Icon: "cutover", Tooltip: "Resumes " + r.Name + " alone and starts its overdue cutover now", OnClick: func() { j.askResumeCut(r) }}
		if r.CutoverMissed != "" {
			t.Tooltip = "Starts the missed cutover of " + r.Name + " now"
			if strings.Contains(r.CutoverMissed, cutStoppedMark) {
				t.Tooltip = "Starts the stopped cutover of " + r.Name + " now"
			}
		}
		out = append(out, t)
	}
	if containsStr(r.Actions, "oldvm") {
		out = append(out, &ui.Task{Text: oldVMLabel(r), Tooltip: "Does what the plan chose for the powered-off old VM " + r.OldVM, OnClick: func() { j.askOldVM(r) }})
	}
	if r.Kind == "job" && j.CanGrow != nil && j.CanGrow(r.Agent, r.Job) {
		out = append(out, &ui.Task{Text: "Extend target drive…", Icon: "go", Tooltip: "Read the Windows target and connect to Scale if needed", OnClick: func() { j.GrowDrive(j.ctx, r.Agent, r.Job) }})
	}
	return out
}
