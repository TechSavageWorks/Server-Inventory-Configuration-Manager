package screens

import (
	"context"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A plan VM whose cutover found a VM of its new name already on the
// Hyper-V host (movebatch_leftover.go): the row's box (loBox) with Use this
// VM and finish the cutover, Clean up and cut over again and Check again,
// and their confirmations (mpLoAdopt, mpLoAsk, mpLoCheck).

// Leftover is mbLeftover.
type Leftover struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	State       string `json:"state"`
	Ours        bool   `json:"ours"`
	CanClean    bool   `json:"canClean"`
	Direct      bool   `json:"direct"`
	FromCutover bool   `json:"fromCutover"`
	CreateError string `json:"createError"`
	Adoptable   bool   `json:"adoptable"`
	Why         string `json:"why"`
	Detail      string `json:"detail"`
	Step        string `json:"step"`
	Percent     int    `json:"percent"`
	Error       string `json:"error"`
	// Unread stands for a VM that may exist on a host that did not answer.
	Unread bool `json:"unread"`
	// Ran is true once this VM was seen on: removing it loses what was
	// written in it since (rule 647).
	Ran bool `json:"ran"`
	// Resumes: the VM was paused when its clean-up began, and is resumed for
	// the cutover after it (rule 681).
	Resumes bool `json:"resumes"`
}

// saidByDown is whether the down box already says that the new VM may be
// there: once is enough.
func (lo *Leftover) saidByDown(d *PlanDown) bool {
	return lo.Unread && d != nil && d.New == "unknown"
}

var loStepText = map[string]string{
	"check":  "Checking the VM on the Hyper-V host again…",
	"delete": "Removing the VM an earlier cutover left…",
	"copies": "Checking the copies, so only what differs is copied…",
}

// LeftoverTitle is loBox's title.
func LeftoverTitle(lo Leftover) string {
	switch {
	case lo.Step != "":
		return "Cleaning up, then cutting over"
	case lo.Unread:
		return "The new VM may be on the Hyper-V host"
	case lo.FromCutover && lo.Ours:
		return "The new VM was made but not finished"
	case lo.Adoptable:
		return "The VM the last cutover made is still on the Hyper-V host"
	case lo.CanClean:
		return "A VM from an earlier cutover is in the way"
	}
	return "A VM of this name is already on the Hyper-V host"
}

// CleanupText is mpLoAsk's paragraphs and tick-box wording.
func CleanupText(name string, lo Leftover) (paras []string, understand string) {
	host := ""
	if lo.Host != "" {
		host = " on " + lo.Host
	}
	var first string
	switch {
	case lo.FromCutover && lo.Ours:
		why := "."
		if lo.CreateError != "" {
			why = ": " + lo.CreateError
		}
		first = "The last cutover made the Hyper-V VM " + name + host + " but stopped before finishing it" + why + " Unless that is fixed, cutting over again stops the same way. The VM is read again first and removed only if it is still off, still has the same ID and still runs on " + name + "'s copies."
	case lo.Ours:
		first = "The Hyper-V VM " + name + host + " was left by an earlier cutover of this plan. It is read again first and removed only if it is still off, still has the same ID and still runs on " + name + "'s copies."
	default:
		first = "The Hyper-V VM named " + name + host + " is read first. It is removed only if this application made it (its recorded ID or its notes), it is off and its disks are " + name + "'s copies; otherwise nothing is changed and this row says why."
	}
	lost := "If someone started it and used it in the meantime, everything written in it since then is lost. "
	if lo.Ran {
		lost = ""
	}
	paras = []string{first,
		lost + "What the VM wrote is discarded, so the copies stay as the plan made them. If it used the copies directly they are checked, so only what differs is copied.",
		"Then " + name + " is cut over at once: its guest is shut down, its last changes are copied and verified, and the new VM is created."}
	left := " an earlier cutover left"
	if lo.FromCutover {
		left = " the last cutover made"
	}
	understand = "I understand the unfinished VM " + name + left + " is removed and " + name + " is shut down and cut over now"
	if lo.Ran {
		keep := "If you need any of it, copy it out of the VM first."
		if lo.Adoptable {
			keep = "To keep it, use this VM and finish the cutover instead."
		}
		paras = append([]string{cfmForce, cfmAlert + "The new VM " + name + " has run" + host + ". Everything written in it since it started (files, database changes, mail) is lost for good. " + keep}, paras...)
		understand = "I understand that everything written in the new VM " + name + " since it started is lost, and " + name + " is cut over again now"
	}
	return
}

// AdoptText is mpLoAdopt's paragraphs.
func AdoptText(name string, lo Leftover) []string {
	host := ""
	if lo.Host != "" {
		host = " on " + lo.Host
	}
	return []string{"The last cutover made the Hyper-V VM " + name + host + " and stopped before finishing it. The Hyper-V host (and its cluster) is read again first; the VM is used only if it still has the same ID, on this host or another node.",
		"Check that the old VM is powered off first: the cutover shut it down, and it must stay off. Then " + name + " counts as cut over, and the steps after every cutover run: the old VM's network adapters are set to not connect and it is renamed as migrated (unless the plan says otherwise), Roll back is recorded, the VM is made highly available when the plan asks, and the fix-up runs. If " + name + " is off, it is started first, unless the plan leaves new VMs off. If it does not start, nothing is recorded and this row stays as it is."}
}

// progressBar is .mp-bar: a thin bar filled to Pct, or the busy look at 0.
type progressBar struct {
	ui.Node
	Pct int
	// Tone colors the fill (good, warning, danger); the accent otherwise.
	Tone string
	// Known says the share done is known, so 0 is an empty bar.
	Known bool
	// Thick is .mp-bar's own 10 px.
	Thick bool
}

func (b *progressBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	if b.Thick {
		return ui.Size{W: avail.W, H: 10}
	}
	return ui.Size{W: avail.W, H: 6}
}
func (b *progressBar) Layout(_ *ui.Ctx, r ui.Rect)   { b.Bounds = r }
func (b *progressBar) Event(*ui.Ctx, *ui.Event) bool { return false }
func (b *progressBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	track, rad := ui.Hex("#e8edf4"), 3.0
	if b.Thick {
		track, rad = barTrack, 5
	}
	c.FillRoundRect(r, rad, x.Theme.Themed(track, ui.TwinFill))
	w, waits := r.W*float64(b.Pct)/100, b.Pct <= 0 && !b.Known
	if waits {
		w = r.W
	}
	if w > 0 {
		col := x.Theme.Accent
		if t, ok := toneBar[b.Tone]; ok {
			col = t
		}
		if waits {
			col = col.WithAlpha(0.55) // as paintStack
		}
		c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, rad, col)
	}
}

// openDetails opens a technical detail in a right-side drawer (a fold the
// user opens is a drawer, rule 330).
func openDetails(x *ui.Ctx, title, text string) {
	if x == nil {
		return
	}
	l := ui.Text(text, 12, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.Mono = true, true
	d := ui.NewDrawer(title, l)
	d.Width = 520
	d.Open(x)
}

// leftoverBox is loBox for a Jobs row. While the VM is down, the box above
// has Check now, so this one has no check of its own.
func (j *Jobs) leftoverBox(r JobRow, down bool) ui.Widget { return j.leftoverBoxIn(r, down, false) }

// leftoverBoxIn is leftoverBox; held leaves its buttons out while the
// cutover that settles it runs.
func (j *Jobs) leftoverBoxIn(r JobRow, down, held bool) ui.Widget {
	lo := *r.Leftover
	kids := []ui.Widget{rbTitle(LeftoverTitle(lo))}
	busy := lo.Step != ""
	if busy {
		txt := loStepText[lo.Step]
		if txt == "" {
			txt = "Cleaning up…"
		}
		pct := 0
		if lo.Step == "copies" {
			pct = lo.Percent
			txt += fmt.Sprintf(" %d%%", pct)
		}
		kids = append(kids, ui.Text(txt, 12, ui.WeightNormal, ui.ToneText), &progressBar{Pct: pct})
	} else if lo.Why != "" {
		kids = append(kids, greenNote(lo.Why))
	}
	bad := func(s string) {
		kids = append(kids, inkErrLine(s, mpErrInk))
	}
	if lo.CreateError != "" && !busy {
		bad(lo.CreateError)
	}
	if lo.Error != "" && !busy {
		bad("Clean-up stopped: " + lo.Error)
	}
	if !busy {
		kids = append(kids, greenNote("Nothing is copied until this is settled, because the VM may run on the copies."))
	}
	if lo.Detail != "" {
		kids = append(kids, detailLink(j, r.Name, lo.Detail))
	}
	if !busy && !held {
		var row []ui.Widget
		if lo.Adoptable {
			a := ui.PrimaryButton("Use this VM and finish the cutover", func() { j.askAdopt(r) })
			a.Tooltip = "Reads the Hyper-V host again and, if it is the same VM, records it as " + r.Name + "'s new VM and runs the steps after a cutover. A VM that is off is started first."
			row = append(row, a)
		}
		if lo.CanClean {
			var c *ui.Button
			if lo.Adoptable {
				c = ui.SecondaryButton("Clean up and cut over again", "", func() { j.askCleanup(r) })
			} else {
				c = ui.PrimaryButton("Clean up and cut over again", func() { j.askCleanup(r) })
			}
			c.Tooltip = "Removes the VM an earlier cutover left (off, this application's own, on " + r.Name + "'s copies) and cuts " + r.Name + " over"
			row = append(row, c)
		}
		if !down {
			k := ui.SecondaryButton("Check again", "", func() { j.checkLeftover(r) })
			k.Tooltip = "Reads the Hyper-V host again; nothing is changed"
			row = append(row, k)
		}
		if len(row) > 0 {
			kids = append(kids, stateRow(row...))
		}
	}
	return rbPart("#fff9ea", "#f0cf8a", kids...)
}

// planConfirm is openMigrateDialog for /api/plans from a Jobs row, with the
// tick-box confirmation (rule 55).
func (j *Jobs) planConfirm(title, button string, paras []string, understand string, body map[string]any) {
	j.confirmTo("/api/plans", title, button, paras, understand, body)
}

// cfmAlert starts a confirmTo paragraph shown as the red box.
const cfmAlert = "\x00alert:"

// cfmForce as a paragraph stands for data that is lost: with Don't ask the
// question still comes, with a tick (migrateStyle).
const cfmForce = "\x00force"

// cfmWait starts a paragraph with what the button says while the request runs
// (openMigrateDialog's wait).
const cfmWait = "\x00wait:"

// confirmTo is planConfirm for another route (the role checks' own
// confirmations post /api/rolecheck).
func (j *Jobs) confirmTo(path, title, button string, paras []string, understand string, body map[string]any, more ...ui.Widget) {
	if j.ctx == nil {
		return
	}
	var kids []ui.Widget
	force, wait := false, ""
	for _, p := range paras {
		if w, ok := strings.CutPrefix(p, cfmWait); ok {
			wait = w
			continue
		}
		if p == cfmForce {
			force = true
			continue
		}
		if w, ok := strings.CutPrefix(p, cfmAlert); ok {
			// openMigrateDialog's alert: the warning box above the text.
			kids = append(kids, redAlert(w))
			continue
		}
		kids = append(kids, formHelp(p))
	}
	kids = append(kids, more...)
	tick := typedAs(ui.NewConfirmTick(understand, nil), bodyExpected(body), "")
	var closeFn, failed func()
	status := newRefusalLine(j.ctx, j.api, j.onUI, func() { closeFn() })
	kids = append(kids, tick, status)
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, kids...), run, cancel).Confirm(640)
	tick.OnChange = func(on bool) { run.Disabled = !on; j.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		ready := confirmSending(d, tick, run, cancel)
		if wait != "" {
			nameButton(run, wait)
			j.relayout()
		}
		status.Clear()
		api := j.api
		go func() {
			// Starting a VM that finds no memory is tried for two minutes.
			ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
			defer c()
			err := api.Post(ctx, path, body, nil)
			j.onUI(func() {
				ready()
				nameButton(run, button)
				if err != nil {
					status.Show(err)
					failed()
					j.relayout()
					return
				}
				closeFn()
			})
			j.load()
		}()
	}
	if force && ui.ConfirmStyle == "none" {
		tick.Hidden, tick.Checked, tick.Auto = false, false, false // typedAs hid it
		run.Disabled, failed = true, func() {}
		closeFn = d.Open(j.ctx)
	} else {
		startConfirm(d, j.ctx, tick, run, understand == "", &closeFn, &failed)
	}
	j.planConfirmLast = &planConfirmUI{tick: tick, run: run}
}

// planAsk is cfmAsk before a post: it asks only when Settings' style is a
// question in a dialog, else the button is enough. A failure shows as the
// list's error.
func (j *Jobs) planAsk(path, title, button, text string, body map[string]any, names ...string) {
	cfmAsk(j.ctx, title, []string{text, cfmNames(names)}, button, func() {
		api := j.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, path, body, nil)
			j.onUI(func() {
				if err != nil {
					j.answerErr(err)
					j.refresh()
				}
			})
			j.load()
		}()
	})
}

// planConfirmUI is the last confirmation opened (tests).
type planConfirmUI struct {
	tick *ui.ConfirmTick
	run  *ui.Button
}

// pausedNote is loPausedNote: what the pause of this VM or its whole plan
// means for a cutover that starts at once.
func (j *Jobs) pausedNote(r JobRow) string {
	switch p, v := j.planVM(r); {
	case p != nil && p.Paused:
		return " The plan is paused: " + r.Name + " is resumed for this, and the other VMs stay paused."
	case v != nil && v.Paused:
		return " " + r.Name + " is paused and is resumed for this."
	}
	return ""
}

func (j *Jobs) askCleanup(r JobRow) {
	var lo Leftover
	if r.Leftover != nil {
		lo = *r.Leftover
	}
	paras, understand := CleanupText(r.Name, lo)
	paras[len(paras)-1] += j.pausedNote(r)
	body := map[string]any{"action": "cleanupCutover", "id": r.Plan, "vmIds": []string{r.VM}, "confirm": r.Name, "discardNew": lo.Ran}
	j.planConfirm("Clean up and cut over "+r.Name+" again", "Clean up and cut over again", paras, understand, body)
}

func (j *Jobs) askAdopt(r JobRow) {
	var lo Leftover
	if r.Leftover != nil {
		lo = *r.Leftover
	}
	wait := "Starting the VM…"
	if lo.State == "Running" {
		wait = checkingHost
	}
	body := map[string]any{"action": "adoptLeftover", "id": r.Plan, "vmIds": []string{r.VM}, "confirm": r.Name}
	j.planConfirm("Use "+r.Name+" and finish the cutover", "Use this VM", append(AdoptText(r.Name, lo), cfmWait+wait),
		"I understand the VM "+r.Name+" the cutover made becomes the new VM and the steps after a cutover run now", body)
}

// leftoverFix is the main button of the leftover's box, for its row
// ([data-lo-adopt] and [data-lo-clean] of dpFixFind).
func (j *Jobs) leftoverFix(r JobRow, down bool) (string, func()) {
	lo := r.Leftover
	if lo == nil || lo.Step != "" || down && lo.saidByDown(r.Down) {
		return "", nil
	}
	if lo.Adoptable {
		return "Use this VM…", func() { j.askAdopt(r) } // short: the box names the whole step
	}
	if lo.CanClean {
		return "Clean up and cut over again", func() { j.askCleanup(r) }
	}
	return "", nil
}

// loResumes is mpLoResumes: a paused VM whose clean-up runs goes on by itself.
func loResumes(v *PlanVMMore) bool {
	return v != nil && v.Leftover != nil && v.Leftover.Step != "" && v.Leftover.Resumes
}

const loResumesWhy = "It carries on by itself for the cutover after the clean-up."

// leftoverNext is the Next step of a VM left over from a cutover: it is
// settled first, since a normal cutover would only stop at it again (rule 681).
func (j *Jobs) leftoverNext(r JobRow, v *PlanVMMore) *ui.Task {
	r.Leftover = v.Leftover
	switch {
	case v.Leftover.Step != "":
		return nil
	case v.Leftover.Adoptable:
		return &ui.Task{Text: "Use this VM…", Icon: "cutover", OnClick: func() { j.askAdopt(r) }}
	case v.Leftover.CanClean:
		return &ui.Task{Text: "Clean up and cut over…", Icon: "cutover", OnClick: func() { j.askCleanup(r) }}
	case v.isDown():
		return nil
	}
	return &ui.Task{Text: "Check the host again", Icon: "refresh", OnClick: func() { j.checkLeftover(r) }}
}

// checkLeftover is mpLoCheck: the host read again, nothing changed.
func (j *Jobs) checkLeftover(r JobRow) {
	api := j.api
	j.note = "Checking the Hyper-V host…"
	j.showPane()
	j.relayout()
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var out struct {
			Leftover *Leftover `json:"leftover"`
		}
		err := api.Post(ctx, "/api/plans", map[string]any{"action": "checkLeftover", "id": r.Plan, "vmIds": []string{r.VM}}, &out)
		j.onUI(func() {
			switch {
			case err != nil:
				j.note = "The Hyper-V host could not be read: " + err.Error()
			case out.Leftover != nil:
				j.note = "Checked: the VM is still there."
			default:
				j.note = "Checked: no VM of that name is there now, so it can be cut over."
			}
		})
		j.load()
	}()
}
