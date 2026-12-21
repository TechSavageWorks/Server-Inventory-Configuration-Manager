package screens

import (
	"context"
	"sort"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A plan VM's Replica check box in the Jobs details (mpRckBox, rule 216):
// the check running now, the last one with its checks, or that none ran
// yet, with Run replica check now and the last report.

var rckCheckText = map[string]string{"pass": "Passed", "warn": "Look at this", "fail": "Failed", "skip": "Not run"}
var rckCheckInk = map[string]string{"pass": "#1d6b3a", "warn": "#7a5410", "fail": "#9b2c22", "skip": "#7a5410"}

// rckFor is rckActiveFor, rckRunsFor's first and rckQueuedFor.
func rckFor(rc *ReplicaChecks, planID, vmID string) (act, last *ReplicaCheckRun, queued bool) {
	if rc == nil {
		return nil, nil, false
	}
	if a := rc.Active; a != nil && a.VMID == vmID && (planID == "" || a.PlanID == planID) && a.State == "running" {
		act = a
	}
	for i := range rc.Runs {
		if r := &rc.Runs[i]; r.VMID == vmID && (planID == "" || r.PlanID == planID) {
			last = r
			break
		}
	}
	for _, q := range rc.Queued {
		if q.VMID == vmID {
			queued = true
		}
	}
	return
}

// RckLine is the box's sentence after "Replica check: ".
func RckLine(act, last *ReplicaCheckRun, queued bool, now time.Time) string {
	switch {
	case act != nil:
		t := act.StepText
		if t == "" {
			t = "Checking the copy as a test VM"
		}
		if act.TestVM != "" {
			t += " (" + act.TestVM + ")"
		}
		return t + "."
	case last != nil:
		st := RckStateText[last.State]
		if st == "" {
			st = last.State
		}
		at := last.Finished
		if !when(at) {
			at = last.Started
		}
		return st + ", " + FmtWhen(at, now, true, false) + ". " + last.Message
	case queued:
		return "waiting for the check before it to finish."
	}
	return "not checked yet. A check starts the copy as an isolated test VM, checks it and removes it."
}

// rckBox is mpRckBox for a plan row, or nil when there is nothing to say.
func (j *Jobs) rckBox(r JobRow) ui.Widget {
	p, v := j.planVM(r)
	if p == nil || v == nil || j.plansMore == nil {
		return nil
	}
	act, last, queued := rckFor(&j.plansMore.ReplicaChecks, p.ID, v.ID)
	can := v.Seeded && v.State != "done"
	if act == nil && last == nil && !queued && !can {
		return nil
	}
	run := act
	if run == nil {
		run = last
	}
	bad := run != nil && (run.State == "failed" || run.State == "warning")
	head := ui.Text("Replica check: ", 12.5, ui.WeightSemibold, ui.ToneText)
	line := ui.Text(RckLine(act, last, queued, j.Now()), 12.5, ui.WeightNormal, ui.ToneText)
	line.Wrap = true
	top := ui.HBox(0, head, grow(line))
	top.Align = ui.AlignStart
	box := ui.VBox(6, top)
	if run != nil && act == nil && len(run.Checks) > 0 {
		box.Children = append(box.Children, rckTable(run))
	}
	row := ui.HBox(8)
	row.Wrap, row.RowGap = true, 6
	if act == nil && !queued && can {
		label := "Run replica check now"
		if last != nil {
			label = "Run the replica check again"
		}
		planID, vmID := p.ID, v.ID
		var b *ui.Button
		click := func() {
			b.Disabled, b.Text = true, "Queuing…"
			j.relayout()
			j.rckRun(planID, vmID)
		}
		if bad {
			b = ui.PrimaryButton(label, click)
		} else {
			b = ui.SecondaryButton(label, "", click)
		}
		b.Tooltip = "Starts " + v.Name + "'s copy as an isolated test VM, checks it and removes it. Changes nothing on the old server or the copies."
		row.Children = append(row.Children, b)
	}
	if run != nil && act == nil && run.Report != "" {
		id := run.ID
		for _, f := range [][3]string{{"", "Open report", "The interactive web page"}, {"docx", "Word", ""}, {"pdf", "PDF", ""}} {
			kind := "replicacheck" + f[0] + ":" + id
			b := ui.SecondaryButton(f[1], "", func() { j.postThen("/api/open", map[string]any{"kind": kind}) })
			b.Tooltip = f[2]
			row.Children = append(row.Children, b)
		}
	}
	if len(row.Children) > 0 {
		box.Children = append(box.Children, row)
	}
	fill, edge := ui.Hex("#fff9ea"), ui.Hex("#f0cf8a")
	if run != nil && run.State == "failed" {
		fill, edge = ui.Hex("#fdf0ee"), ui.Hex("#f0b8ae")
	}
	return &NoteBox{Node: ui.Node{Children: []ui.Widget{box}}, Fill: fill, Line: edge, Pad: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}}
}

// rckTable is rckChecksTable: failures first.
func rckTable(run *ReplicaCheckRun) ui.Widget {
	order := map[string]int{"fail": 0, "warn": 1, "skip": 2, "pass": 3}
	checks := append(run.Checks[:0:0], run.Checks...)
	sort.SliceStable(checks, func(a, b int) bool { return order[checks[a].State] < order[checks[b].State] })
	cell := func(s string, w float64, wrap bool) *ui.Label {
		l := ui.Text(s, 12, ui.WeightNormal, ui.ToneText)
		l.Wrap = wrap
		if w > 0 {
			l.Base().FixedW = w
		} else {
			l.Base().Grow = 1
		}
		return l
	}
	hd := func(s string, w float64) *ui.Label {
		l := cell(s, w, false)
		l.Weight, l.Tone = ui.WeightSemibold, ui.ToneMuted
		return l
	}
	rows := []ui.Widget{ui.HBox(10, hd("Check", 180), hd("Result", 90), hd("Expected", 150), hd("Found", 0))}
	for _, k := range checks {
		res := cell(rckCheckText[k.State], 90, false)
		if res.Text == "" {
			res.Text = k.State
		}
		if ink, ok := rckCheckInk[k.State]; ok {
			c := ui.Hex(ink)
			res.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
			res.Weight = ui.WeightSemibold
		}
		found := cell(k.Found, 0, true)
		col := ui.VBox(2, found)
		col.Grow = 1
		if k.Evidence != "" {
			ev := ui.Text(k.Evidence, 11.5, ui.WeightNormal, ui.ToneMuted)
			ev.Wrap = true
			col.Children = append(col.Children, ev)
		}
		ln := ui.HBox(10, cell(k.Name, 180, true), res, cell(k.Expected, 150, true), col)
		ln.Align = ui.AlignStart
		ln.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Top: 3, Bottom: 3}, Border: x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(true, false, false, false)}
		}
		rows = append(rows, ln)
	}
	return ui.VBox(0, rows...)
}

// rckRun is rckRunNow for one VM: the answer goes to the list's note.
func (j *Jobs) rckRun(planID, vmID string) {
	api := j.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var out struct {
			Queued  []any             `json:"queued"`
			Skipped map[string]string `json:"skipped"`
		}
		err := api.Post(ctx, "/api/replicachecks", map[string]any{"action": "run", "plan": planID, "vmIds": []string{vmID}, "only": true}, &out)
		j.onUI(func() {
			if err != nil {
				j.note = err.Error()
			} else {
				j.note, _ = RckQueuedText(len(out.Queued), out.Skipped)
			}
			j.refresh()
		})
		j.load()
	}()
}
