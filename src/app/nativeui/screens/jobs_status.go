package screens

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// A plan VM's state cell on New migration's Status step (mpStateCell and the
// cutover cell of renderNwStatusBody). It is drawn from the same parts as the
// VM's Jobs row, so an action does the same thing in both places.

// statusButtons are the actions mpStateCell and mpConsoleButtons put under
// the state, in their order.
var statusButtons = []string{"Test", "End test", "Verify copy", "Start from a restored copy…", "Pause", "Resume", "Sync now",
	"Source console", "New VM console", "Test VM console", "Log", "Roll back…", "Open in Roll back", "Read this server", "Open in Discovery"}

// planRow is the Jobs row of a plan's VM.
func (j *Jobs) planRow(plan, vm string) (JobRow, bool) {
	r, ok := j.byKey["plan:"+plan+"|"+vm]
	if !ok {
		return r, false
	}
	_, v := j.planVM(r)
	return r, v != nil
}

// PlanVMState is the state cell and what stands under the cutover time, or
// nil when Jobs has not read the VM yet.
func (j *Jobs) PlanVMState(x *ui.Ctx, plan, vm string) (state ui.Widget, cut []ui.Widget) {
	j.useCtx(x)
	r, ok := j.planRow(plan, vm)
	if !ok {
		return nil, nil
	}
	p, v := j.planVM(r)
	// The reason a Jobs row gives is not the cell's, only a failure is.
	r.Reason = v.Error
	// There are no Tasks here, so the rolled-back box keeps its buttons.
	r.boxActs = true
	acts := j.statusActs(r)
	if v.State == "done" && v.Leftover == nil && !v.isRolledBack() {
		kids := []ui.Widget{&trackLine{States: planTrackStates(v, p, j.after)}}
		if b := j.unsureBox(v.Name); b != nil {
			kids = append(kids, b)
		}
		if c := j.acContext(r); c != nil {
			c.extra = acts
			kids = append(kids, j.acPanelOf(c))
		}
		if db := j.diagBox(r); db != nil {
			kids = append(kids, db)
		}
		state = ui.VBox(8, kids...)
	} else {
		kids := j.planMain(r)
		if acts != nil {
			kids = append(kids, acts)
		}
		state = ui.VBox(4, kids...)
	}
	if v.State == "done" {
		if rb := j.rbSlot(v.Name); rb != nil {
			cut = append(cut, mpRow(rb))
		}
		if j.after != nil {
			if tc := j.tcSlot(j.after.Checkpoints, v.Name, j.Now()); tc != nil {
				cut = append(cut, tc)
			}
		}
	}
	return state, cut
}

func (v *PlanVMMore) isRolledBack() bool {
	return v.RolledBack != nil && !when(v.RolledBack.Again)
}

// statusActs are the row's actions as buttons: what comes and goes with its
// state first, then statusButtons.
func (j *Jobs) statusActs(r JobRow) ui.Widget {
	type act struct {
		at int
		w  ui.Widget
	}
	var list []act
	_, v := j.planVM(r)
	for _, t := range j.rowTasks(r, true) {
		at := indexOf(statusButtons, t.Text)
		if t.Text == againText {
			at = indexOf(statusButtons, "Roll back…")
		}
		if t.comes || t.Text == clearMissed || t.Text == clearStopped {
			at = -1
		} else if at < 0 {
			continue
		}
		if t.Text == "Sync now" && !v.Seeded {
			continue
		}
		b := ui.SecondaryButton(t.Text, "", t.OnClick)
		b.Tooltip, b.Disabled = t.Tooltip, t.Disabled
		list = append(list, act{at, b})
	}
	if len(list) == 0 {
		return nil
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].at < list[b].at })
	row := ui.HBox(8)
	row.Wrap, row.RowGap, row.Align = true, 8, ui.AlignCenter
	for _, a := range list {
		row.Children = append(row.Children, a.w)
	}
	return mvTopPx(4, row)
}

// PlanSig says whether anything PlanVMState draws of a plan has changed.
func (j *Jobs) PlanSig(plan string) string {
	var b strings.Builder
	put := func(v any) {
		raw, _ := json.Marshal(v)
		b.Write(raw)
		b.WriteByte('|')
	}
	if j.state != nil {
		for _, r := range j.state.Rows {
			if r.Kind == "plan" && r.Plan == plan {
				put(r)
			}
		}
	}
	if j.plansMore != nil {
		for _, p := range j.plansMore.Plans {
			if p.ID == plan {
				put(p)
			}
		}
		put(j.plansMore.Cutovers)
	}
	put(j.after)
	if j.state != nil && j.CanReadServer != nil {
		for _, r := range j.state.Rows {
			if r.Plan == plan && r.VM != "" && j.CanReadServer(r.VM) {
				b.WriteString(r.VM)
			}
		}
	}
	fmt.Fprint(&b, j.acBusy, j.busy, j.roleBusy)
	return b.String()
}

// StatusSaid is the last action's answer, and whether it failed.
func (j *Jobs) StatusSaid() (text string, bad bool) {
	if j.actErr != "" {
		return j.actErr, true
	}
	return j.note, false
}
