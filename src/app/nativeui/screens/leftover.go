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
	paras = []string{first,
		"Its checkpoint files are discarded, not merged, so the copies stay as the plan made them. If it used the copies directly they are checked, so only what differs is copied.",
		"Then " + name + " is cut over at once: its guest is shut down, its last changes are copied and verified, and the new VM is created."}
	left := " an earlier cutover left"
	if lo.FromCutover {
		left = " the last cutover made"
	}
	understand = "I understand the unfinished VM " + name + left + " is removed and " + name + " is shut down and cut over now"
	return
}

// AdoptText is mpLoAdopt's paragraphs.
func AdoptText(name string, lo Leftover) []string {
	host := ""
	if lo.Host != "" {
		host = " on " + lo.Host
	}
	return []string{"The last cutover made the Hyper-V VM " + name + host + " and stopped before finishing it. The Hyper-V host (and its cluster) is read again first; the VM is used only if it still has the same ID, on this host or another node.",
		"Check that the old VM is powered off first: the cutover shut it down, and it must stay off. Then " + name + " counts as cut over, and the steps after every cutover run: the old VM's network adapters are set to not connect and it is renamed as migrated (unless the plan says otherwise), Roll back is recorded, the VM is made highly available when the plan asks, and the fix-up runs if the VM is running. Start the VM first if it is off."}
}

// progressBar is .mp-bar: a thin bar filled to Pct, or the busy look at 0.
type progressBar struct {
	ui.Node
	Pct int
	// Tone colors the fill (good, warning, danger); the accent otherwise.
	Tone string
	// Known says the share done is known, so 0 is an empty bar.
	Known bool
}

func (b *progressBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 6} }
func (b *progressBar) Layout(_ *ui.Ctx, r ui.Rect)              { b.Bounds = r }
func (b *progressBar) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (b *progressBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, 3, x.Theme.Themed(ui.Hex("#e8edf4"), ui.TwinFill))
	w, at := r.W*float64(b.Pct)/100, r.X
	if b.Pct <= 0 && !b.Known {
		w, at = r.W*0.35, r.X+r.W*0.3
	}
	if w > 0 {
		col := x.Theme.Accent
		if t, ok := toneBar[b.Tone]; ok {
			col = t
		}
		c.FillRoundRect(ui.Rect{X: at, Y: r.Y, W: w, H: r.H}, 3, col)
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

// leftoverBox is loBox for a Jobs row.
func (j *Jobs) leftoverBox(r JobRow) ui.Widget {
	lo := *r.Leftover
	title := ui.Text(LeftoverTitle(lo), 12.5, ui.WeightSemibold, ui.ToneText)
	title.Wrap = true
	title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
	box := ui.VBox(6, title)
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
		box.Children = append(box.Children, ui.Text(txt, 12, ui.WeightNormal, ui.ToneText), &progressBar{Pct: pct})
	} else if lo.Why != "" {
		w := ui.Text(lo.Why, 12, ui.WeightNormal, ui.ToneText)
		w.Wrap = true
		box.Children = append(box.Children, w)
	}
	bad := func(s string) {
		l := ui.Text(s, 12, ui.WeightNormal, ui.ToneBad)
		l.Wrap = true
		box.Children = append(box.Children, l)
	}
	if lo.CreateError != "" && !busy {
		bad(lo.CreateError)
	}
	if lo.Error != "" && !busy {
		bad("Clean-up stopped: " + lo.Error)
	}
	if lo.Detail != "" {
		detail := lo.Detail
		box.Children = append(box.Children, ui.HBox(0, ui.NewLinkButton("Details", func() { openDetails(j.ctx, "Details: "+r.Name, detail) })))
	}
	if !busy {
		row := ui.HBox(8)
		row.Wrap, row.RowGap = true, 8
		if lo.Adoptable {
			a := ui.PrimaryButton("Use this VM and finish the cutover", func() { j.askAdopt(r) })
			a.Tooltip = "Reads the Hyper-V host again and, if it is the same VM, records it as " + r.Name + "'s new VM and runs the steps after a cutover. Nothing on the VM is changed."
			row.Children = append(row.Children, a)
		}
		if lo.CanClean {
			var c *ui.Button
			if lo.Adoptable {
				c = ui.SecondaryButton("Clean up and cut over again", "", func() { j.askCleanup(r) })
			} else {
				c = ui.PrimaryButton("Clean up and cut over again", func() { j.askCleanup(r) })
			}
			c.Tooltip = "Removes the VM an earlier cutover left (off, this application's own, on " + r.Name + "'s copies) and cuts " + r.Name + " over"
			row.Children = append(row.Children, c)
		}
		k := ui.SecondaryButton("Check again", "", func() { j.checkLeftover(r) })
		k.Tooltip = "Reads the Hyper-V host again; nothing is changed"
		row.Children = append(row.Children, k)
		box.Children = append(box.Children, row)
	}
	return &NoteBox{Node: ui.Node{Children: []ui.Widget{box}}, Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}}
}

// planConfirm is openMigrateDialog for /api/plans from a Jobs row, with the
// tick-box confirmation (rule 55).
func (j *Jobs) planConfirm(title, button string, paras []string, understand string, body map[string]any) {
	j.confirmTo("/api/plans", title, button, paras, understand, body)
}

// cfmAlert starts a confirmTo paragraph shown as the warning box.
const cfmAlert = "\x00alert:"

// confirmTo is planConfirm for another route (the role checks' own
// confirmations post /api/rolecheck).
func (j *Jobs) confirmTo(path, title, button string, paras []string, understand string, body map[string]any) {
	if j.ctx == nil {
		return
	}
	var kids []ui.Widget
	for _, p := range paras {
		if w, ok := strings.CutPrefix(p, cfmAlert); ok {
			// openMigrateDialog's alert: the warning box above the text.
			kids = append(kids, warnAlert(w))
			continue
		}
		kids = append(kids, formHelp(p))
	}
	tick := typedAs(ui.NewConfirmTick(understand, nil), bodyExpected(body), "")
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	kids = append(kids, tick, status)
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, kids...), run, cancel).Confirm(640)
	var closeFn, failed func()
	tick.OnChange = func(on bool) { run.Disabled = !on; j.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		run.Disabled = true
		d.SetStatus("Working…")
		api := j.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, path, body, nil)
			j.onUI(func() {
				d.SetStatus("")
				if err != nil {
					status.Text = err.Error()
					run.Disabled = false
					failed()
					j.relayout()
					return
				}
				closeFn()
			})
			j.load()
		}()
	}
	startConfirm(d, j.ctx, tick, run, understand == "", &closeFn, &failed)
	j.planConfirmLast = &planConfirmUI{tick: tick, run: run}
}

// planAsk is cfmAsk before a post: it asks only when Settings' style is a
// question in a dialog, else the button is enough. A failure shows as the
// list's error.
func (j *Jobs) planAsk(path, title, button, text string, body map[string]any) {
	cfmAsk(j.ctx, title, []string{text}, button, func() {
		api := j.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, path, body, nil)
			j.onUI(func() {
				if err != nil {
					j.actErr = err.Error()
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

func (j *Jobs) askCleanup(r JobRow) {
	var lo Leftover
	if r.Leftover != nil {
		lo = *r.Leftover
	}
	paras, understand := CleanupText(r.Name, lo)
	body := map[string]any{"action": "cleanupCutover", "id": r.Plan, "vmIds": []string{r.VM}, "confirm": r.Name}
	j.planConfirm("Clean up and cut over "+r.Name+" again", "Clean up and cut over again", paras, understand, body)
}

func (j *Jobs) askAdopt(r JobRow) {
	var lo Leftover
	if r.Leftover != nil {
		lo = *r.Leftover
	}
	body := map[string]any{"action": "adoptLeftover", "id": r.Plan, "vmIds": []string{r.VM}, "confirm": r.Name}
	j.planConfirm("Use "+r.Name+" and finish the cutover", "Use this VM", AdoptText(r.Name, lo),
		"I understand the VM "+r.Name+" the cutover made becomes the new VM and the steps after a cutover run now", body)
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
