package screens

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Cut over window of a migration plan's VMs (#mpCutForm): what is about
// to stop, the VMs, the four-phase estimate, an optional time and the
// confirmation. A plan VM's own Cut over… and Plan settings' Cut over wave
// open it; several servers ticked in Jobs use openCutover.

// safetyBanner is .safety-banner.safety-warn: what stops, in bold over how.
func safetyBanner(title, text string) ui.Widget {
	icon := &ui.Fixed{Node: ui.Node{FixedW: 18, FixedH: 20}, PaintFn: func(x *ui.Ctx, c ui.Canvas, r ui.Rect) {
		ui.Icon(c, "safetyWarn", ui.Rect{X: r.X, Y: r.Y + 2, W: 18, H: 18}, x.Theme.Themed(ui.Hex("#d08a14"), ui.TwinText))
	}}
	row := ui.HBox(10, icon, grow(ui.VBox(2, bodyMin(title, 15, 13.5, ui.WeightSemibold, "#8a5610"), bodyMin(text, 12.5, 11, ui.WeightNormal, "#74551f"))))
	row.Align = ui.AlignStart
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fff9ea"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#f0cf8a"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	}
	return row
}

// planCutWin is an open mpCutForm.
type planCutWin struct {
	j      *Jobs
	keys   []string
	who    *ui.Label
	est    *ui.Box
	at     *ui.TextField
	tick   *ui.ConfirmTick
	why    *ui.Label
	status *ui.Label
	now    *ui.Button
	sched  *ui.Button
	// off says which VMs won't be on a network after the cutover, and which
	// won't get their IP settings back.
	off    []string
	busy   bool
	closed bool
	close  func()
}

// rows are the window's VMs as the list has them now.
func (w *planCutWin) rows() []JobRow {
	var out []JobRow
	for _, k := range w.keys {
		if r, ok := w.j.byKey[k]; ok {
			out = append(out, r)
		}
	}
	return out
}

// planCutWho is mpCutWhoText.
func planCutWho(rows []JobRow) string {
	if len(rows) == 0 {
		return ""
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.Name)
	}
	more := ""
	if len(names) > 12 {
		more = fmt.Sprintf(" and %d more", len(names)-12)
		names = names[:12]
	}
	return plural(len(rows), "VM") + ": " + strings.Join(names, ", ") + more
}

// blocked is the first part of mpCutWhy: why one of the VMs cannot be cut
// over now.
func (w *planCutWin) blocked(rows []JobRow) string {
	if len(rows) == 0 {
		return "Select the VMs to cut over in the list."
	}
	for _, r := range rows {
		_, v := w.j.planVM(r)
		if v == nil {
			continue
		}
		switch {
		case v.isRolledBack():
			return v.Name + ": " + v.RolledBack.cutWhy() + "."
		case v.State == "done":
			return v.Name + " is already cut over."
		case v.State == "testing":
			return v.Name + " has a test VM running: end the test first."
		case !v.Seeded && v.Method != "offline":
			return v.Name + " has not finished its first copy yet."
		case v.State == "cutting":
			return v.Name + " is being cut over."
		}
	}
	return ""
}

// plans are the plans of the rows with their VMs, in the list's order.
func (j *Jobs) planCutGroups(rows []JobRow) (ids []string, vms map[string][]string, names map[string]string) {
	vms, names = map[string][]string{}, map[string]string{}
	for _, r := range rows {
		if vms[r.Plan] == nil {
			ids = append(ids, r.Plan)
			names[r.Plan] = j.planNameOf(r)
		}
		vms[r.Plan] = append(vms[r.Plan], r.VM)
	}
	return ids, vms, names
}

// planNameOf is the name of a row's plan. The program sends planName only
// with a VM that found no host, so the plan itself comes first.
func (j *Jobs) planNameOf(r JobRow) string {
	if p, _ := j.planVM(r); p != nil && p.Name != "" {
		return p.Name
	}
	if r.PlanName != "" || r.Group != r.Plan {
		return r.PlanName
	}
	return r.GroupName
}

// openPlanCutover opens the window for plan VMs.
func (j *Jobs) openPlanCutover(x *ui.Ctx, rows []JobRow) *planCutWin {
	if x == nil || len(rows) == 0 {
		return nil
	}
	rows = append([]JobRow(nil), rows...)
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].Wave < rows[b].Wave })
	w := &planCutWin{j: j, keys: keysOf(rows)}
	w.who = bodyText(planCutWho(rows), 12.5, ui.WeightNormal, "#52647c")
	w.est = ui.VBox(0)
	w.at = whenInput(0)
	w.at.OnChange = func(string) { w.sync() }
	w.tick = ui.NewConfirmTick("I understand the selected VMs are shut down and cut over (now, or at the time chosen)", func(bool) { w.sync() })
	ids, _, names := j.planCutGroups(rows)
	if len(ids) > 1 {
		typedAs(w.tick, strconv.Itoa(len(rows)), "Type the number of selected VMs to confirm")
	} else {
		typedAs(w.tick, names[ids[0]], "Type the plan name to confirm")
	}
	w.why = formHelp("")
	w.why.Tone, w.why.MinLines = ui.ToneWarn, 1
	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	w.status.Wrap, w.status.Hidden = true, true
	w.now = ui.PrimaryButton("Cut over now", func() { w.ask(time.Time{}) })
	w.sched = ui.SecondaryButton("Schedule cutover", "", func() {
		if t, ok := parseLocal(w.at.Value, j.Now().Location()); ok {
			w.ask(t)
		}
	})
	cancel := ui.SecondaryButton("Cancel", "", func() { w.close() })
	body := ui.VBox(12,
		safetyBanner("Production cutover — selected VMs will shut down in wave order", "Shuts down each guest cleanly, copies and verifies final changes, and creates the Hyper-V VM. Source VMs are kept intact for rollback."),
		w.who,
		formHelp("Each VM's Windows or Linux is shut down cleanly, never by force, its last changes are copied and verified, and the Hyper-V VM is created on the copies. VMs cut over in wave order, each on its own: one failing never stops the others, and a VM whose final copy fails is never created. Test first: a test VM runs on differencing disks with its network disconnected, so production is untouched, and syncs for that VM wait until you end the test."),
		w.est, formField("At (this computer's time), only to schedule", w.at))
	d := ui.NewDrawer("Cut over the selected VMs", body, w.now, w.sched, cancel).Center(520).KeepConfirm(w.tick, w.why, w.status)
	d.OnClose = func() {
		w.closed = true
		if j.planCut == w {
			j.planCut = nil
		}
	}
	j.planCut = w
	w.sync()
	w.close = d.Open(x)
	w.estimate(rows)
	ids = nil
	for _, r := range rows {
		ids = append(ids, r.VM)
	}
	readCutNotes(j.api, j.onUI, ids, func() bool { return !w.closed }, func(t []string) {
		w.off = t
		w.sync()
	})
	return w
}

// sync is syncMpButtons' part for the window.
func (w *planCutWin) sync() {
	if w.closed {
		return
	}
	rows := w.rows()
	w.who.Text = planCutWho(rows)
	if more := strings.Join(cutParas(append(w.off[:len(w.off):len(w.off)], w.j.cutPausedText(rows))...), " "); more != "" {
		w.who.Text += ". " + more
	}
	if w.tick.Expected == "" {
		// The plan was not read yet when the window opened.
		if ids, _, names := w.j.planCutGroups(rows); len(ids) == 1 && names[ids[0]] != "" {
			on := w.tick.Checked
			typedAs(w.tick, names[ids[0]], "Type the plan name to confirm")
			w.tick.Checked = w.tick.Checked || on
		}
	}
	why := w.blocked(rows)
	if why == "" && !cfmOk(w.tick) {
		why = `Tick "I understand" to cut over the selected VMs.`
		if ui.ConfirmStyle == "typed" {
			why = "Type the plan name, " + w.tick.Expected + ", to confirm."
			if ids, _, _ := w.j.planCutGroups(rows); len(ids) > 1 {
				why = "Type the number of selected VMs, " + w.tick.Expected + ", to confirm."
			}
		}
	}
	_, okAt := parseLocal(w.at.Value, w.j.Now().Location())
	off := w.busy || why != ""
	if why == "" && !okAt && strings.TrimSpace(w.at.Value) != "" {
		why = "Type the date and time like 12/22/2026 6:00 PM."
	}
	w.why.Text = why
	w.now.Disabled = off
	w.sched.Disabled = off || !okAt
	timed := strings.TrimSpace(w.at.Value) != ""
	setMainButton(w.now, !timed)
	setMainButton(w.sched, timed)
	w.j.relayout()
}

// estimate is mpCutLoadEstimate: the first VM's four phases.
func (w *planCutWin) estimate(rows []JobRow) {
	w.est.Children = []ui.Widget{formHelp("Calculating 4-phase cutover estimate…")}
	title := "Estimated cutover breakdown"
	if len(rows) > 1 {
		title = "Estimated per-VM cutover breakdown"
	}
	u := "/api/history/cutover-estimate?plan=" + url.QueryEscape(rows[0].Plan) + "&vm=" + url.QueryEscape(rows[0].VM)
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var out struct {
			Estimate *CeEstimate `json:"estimate"`
		}
		err := w.j.api.Get(ctx, u, &out)
		w.j.onUI(func() {
			if w.closed {
				return
			}
			w.est.Children = nil
			if err == nil {
				if b := CeBreakdown(out.Estimate, false, title); b != nil {
					w.est.Children = []ui.Widget{b}
				}
			}
			w.est.Hidden = len(w.est.Children) == 0
			w.j.relayout()
		})
	}()
}

// ask is mpCutAsk and then mpCutAll: one request for each plan, a zero time
// for now.
func (w *planCutWin) ask(at time.Time) {
	rows := w.rows()
	if w.busy || w.blocked(rows) != "" || !cfmOk(w.tick) {
		return
	}
	when, button, send, held := " now", "Cut over now", "now", ""
	if !at.IsZero() {
		held = w.j.cutPausedText(rows)
		send = at.UTC().Format(time.RFC3339)
		when, button = " at "+FmtWhen(send, w.j.Now(), false), "Schedule cutover"
	}
	cfmAsk(w.j.ctx, "Cut over "+plural(len(rows), "VM"), cutParas(append(append([]string{"Each chosen VM's guest is shut down" + when + ", its last changes are copied and the Hyper-V VM is created. The old VM is left off so you can roll back by starting it."}, w.off...), held)...), button, func() {
		if w.busy || w.closed {
			return
		}
		ids, vms, names := w.j.planCutGroups(rows)
		confirm := func(id string) string {
			if len(ids) == 1 {
				return cfmVal(w.tick)
			}
			return names[id]
		}
		w.busy = true
		w.status.Hidden = true
		w.sync()
		var bodies []map[string]any
		for _, id := range ids {
			bodies = append(bodies, map[string]any{"action": "cutover", "id": id, "vmIds": vms[id], "at": send, "confirm": confirm(id)})
		}
		go func() {
			var errs []string
			for _, b := range bodies {
				if err := discPost(w.j.api, "/api/plans", b, nil); err != nil {
					errs = append(errs, err.Error())
				}
			}
			w.j.onUI(func() {
				w.busy = false
				if len(errs) > 0 {
					w.status.Text, w.status.Hidden = strings.Join(errs, " "), false
					w.sync()
					return
				}
				w.close()
			})
			w.j.load()
		}()
	})
}

// planOnly reports rows that are all VMs of migration plans.
func planOnly(rows []JobRow) bool {
	for _, r := range rows {
		if r.Kind != "plan" || r.Plan == "" || r.VM == "" {
			return false
		}
	}
	return len(rows) > 0
}
