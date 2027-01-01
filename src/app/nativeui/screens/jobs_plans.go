package screens

import (
	"fmt"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The Jobs list's plans (rule 207, the page's asDrawGrouped and asPlanHead):
// migration plans first, then replication plans by name, then the rows in no
// plan, each group under a heading with the plan's progress and its buttons.

// planHeadRow is one drawn heading and what it was drawn from.
type planHeadRow struct {
	sig string
	box *ui.Box
}

func (j *Jobs) plan(id string) *JobsPlan {
	if j.state == nil || id == "" {
		return nil
	}
	for i := range j.state.Summary.Plans {
		if p := &j.state.Summary.Plans[i]; p.ID == id {
			return p
		}
	}
	return nil
}

// planOf is the group of row k: its plan, or "" for none that is listed.
func (j *Jobs) planOf(k string) string {
	if p := j.plan(j.byKey[k].Group); p != nil {
		return p.ID
	}
	return ""
}

// planRows is the shown rows of a group.
func (j *Jobs) planRows(id string) []JobRow {
	var out []JobRow
	for _, k := range j.keys {
		if j.planOf(k) == id {
			out = append(out, j.byKey[k])
		}
	}
	return out
}

// planNames is the groups to show: a plan without rows only when nothing is
// filtered and it is a replication plan, which has no other home.
func (j *Jobs) planNames() []string {
	if j.state == nil || len(j.state.Summary.Plans) == 0 {
		return nil
	}
	n := map[string]int{}
	for _, k := range j.keys {
		n[j.planOf(k)]++
	}
	var out []string
	for _, p := range j.state.Summary.Plans {
		if n[p.ID] > 0 || p.Kind == "replication" && j.fbar.Hidden {
			out = append(out, p.ID)
		}
	}
	if n[""] > 0 {
		out = append(out, "")
	}
	return out
}

func (j *Jobs) attachPlans() {
	j.list.GroupOf, j.list.GroupNames = j.planOf, j.planNames
	j.list.GroupHead = func(id string) ui.Widget { return j.planHead(id) }
	j.list.OnGroupContext = j.planMenu
}

// planDoneWord is what a plan's rows did that are done: one-off tasks finish,
// servers are cut over (rule 684).
func planDoneWord(mine []JobRow) string {
	only, some := len(mine) > 0, false
	for _, r := range mine {
		only = only && r.Kind == "task" && r.State != "cutover"
		some = some || r.Kind == "task" && r.State == "finished"
	}
	switch {
	case only:
		return " finished"
	case some:
		return " done"
	}
	return " cut over"
}

// planHead is asPlanHead. It is kept until something it shows or acts on
// changes, so a poll never takes a button away under the pointer.
func (j *Jobs) planHead(id string) *ui.Box {
	p, rows := j.plan(id), j.planRows(id)
	bulk := j.bulk()
	running := j.busy || bulk != nil && bulk.Running
	var sig strings.Builder
	if p != nil {
		fmt.Fprintf(&sig, "%+v", *p)
	}
	fmt.Fprint(&sig, running)
	for _, r := range rows {
		fmt.Fprintf(&sig, "|%s %v", r.Key, r.Actions)
	}
	// A VM whose roll back runs isn't cut over any more (rule 621).
	rolling, less, open, worstLeft, halfLeft := 0, 0, 0, false, false
	var mine []JobRow // every row of the plan, also those a filter hides
	if j.state != nil {
		for _, r := range j.state.Rows {
			if r.Group != id {
				continue
			}
			mine = append(mine, r)
			fmt.Fprintf(&sig, "|%s %v", r.Key, r.Actions)
			if r.mayBeDown {
				open++
			}
			if (r.State == "cutover" || halfRow(r)) && j.after.runsNow(r.Name) {
				rolling++
				if r.State == "cutover" {
					less++
				}
			} else {
				worstLeft = worstLeft || p != nil && r.State == p.Worst
				halfLeft = halfLeft || halfRow(r)
			}
		}
	}
	fmt.Fprint(&sig, "|", rolling, less, open, worstLeft, halfLeft)
	if h := j.planHeads[id]; h != nil && h.sig == sig.String() {
		return h.box
	}

	name, note := "Not in a plan", "Jobs and servers no plan holds yet. Select servers, jobs or tasks and use Add to plan…"
	if p != nil {
		name, note = p.Name, "Migration plan"
		if p.Kind == "replication" {
			note = "Replication plan"
		}
	}
	title := ui.Text(name, 12.5, 650, ui.ToneText)
	sub := ui.Text(note, 10.5, ui.WeightNormal, ui.ToneMuted)
	title.Shrink, sub.Shrink = p != nil, p == nil
	line := ui.HBox(8, title, sub)
	line.Align = ui.AlignCenter
	if p != nil {
		tone, cut := ui.ChipNeutral, p.Done-less-open
		if cut < 0 {
			cut = 0
		}
		if p.Count > 0 && cut == p.Count {
			tone = ui.ChipGood
		}
		done := "Empty"
		if p.Count > 0 {
			done = formatCount(cut) + " of " + formatCount(p.Count) + planDoneWord(mine)
		}
		line.Children = append(line.Children, ui.NewChip(done, tone))
		if rolling > 0 {
			line.Children = append(line.Children, ui.NewChip("Rolling back", ui.ChipWarning))
		}
		if open > 0 {
			line.Children = append(line.Children, ui.NewChip(backOpenText, ui.ChipDanger))
		} else if p.Worst != "" && p.Count > 0 && (rolling == 0 || worstLeft) {
			text := p.WorstText
			if text == "" || text == halfBackText && rolling > 0 && !halfLeft {
				text = optionText(stateOptions, p.Worst)
			}
			tone := stateTone[p.Worst]
			if text == halfBackText {
				tone = ui.ChipDanger
			}
			w := ui.NewChip(text, tone)
			w.Tooltip = "The state of the plan’s row that needs attention first"
			line.Children = append(line.Children, w)
		}
	}
	line.Children = append(line.Children, ui.Spacer())
	acts := ui.HBox(4)
	acts.Align = ui.AlignCenter
	add := func(text, tip string, run func()) *ui.Button {
		b := ui.SecondaryButton(text, "", run)
		b.Small, b.Height, b.ExactHeight, b.PadX, b.FontSize, b.Weight, b.Tooltip = true, 22, true, 9, 11.5, 500, tip
		// Its own name, so that a heading made anew never hands the keyboard
		// to another plan's button (rule 641).
		b.ClassicLook, b.ID = true, "plan:"+id+":"+text
		acts.Children = append(acts.Children, b)
		return b
	}
	if len(rows) > 0 {
		of := "this group"
		if p != nil {
			of = p.Name
		}
		add("Select", "Select every row of "+of+" shown, for the actions below (Cut over in waves, Test failover and the rest)", func() {
			for _, r := range j.planRows(id) {
				j.list.Checked[r.Key] = true
			}
			j.showPane()
			j.relayout()
		})
	}
	if p != nil {
		for _, a := range []struct{ act, text, tip, off string }{
			{"sync", "Sync plan", "Start a round for every server of " + name + " that can copy now", "sync"},
			{"pause", "Pause plan", "Pause every job and VM of " + name + " (a running cutover is never stopped)", "be paused"},
			{"resume", "Resume plan", "Resume every job and VM of " + name, ""},
		} {
			a, keys := a, keysOf(applies(a.act, mine))
			if len(keys) == 0 && (a.act == "resume" || a.act == "pause" && len(applies("resume", mine)) > 0) {
				continue
			}
			b := add(a.text, a.tip, func() { j.runKeys(a.act, keys) })
			if running {
				b.Disabled, b.Tooltip = true, "A bulk action is running."
			} else if len(keys) == 0 {
				b.Disabled, b.Tooltip = true, "No server of this plan can "+a.off+" now."
			}
		}
		if p.Kind == "replication" {
			plan := *p
			add("Delete plan…", "Delete the plan. Its members keep running and show under Not in a plan.", func() { j.deletePlan(plan) })
		} else if p.Kind == "migration" {
			add("Open plan", "Open "+name+"’s settings, waves and cutover actions", func() { j.OpenPlanAt(id) })
		}
	}
	line.Children = append(line.Children, acts)
	if j.planHeads == nil {
		j.planHeads = map[string]*planHeadRow{}
	}
	j.planHeads[id] = &planHeadRow{sig.String(), line}
	return line
}

func (j *Jobs) deletePlan(p JobsPlan) {
	if j.ctx == nil {
		return
	}
	openMigrateDialog(j.ctx, j.api, j.onUI, j.relayout, migrateDialog{
		Title:      "Delete the plan " + p.Name + "?",
		Paras:      []string{"Only the plan is deleted. Its " + plural(p.Count, "member") + " keep running as they are and show under Not in a plan."},
		Understand: "I understand the plan " + p.Name + " is deleted",
		Label:      "Type the plan’s name", Expected: p.Name, Button: "Delete plan",
		Path: "/api/servers", Field: "confirm", Body: map[string]any{"action": "deleteplan", "plan": p.ID},
		After: func() { go j.load() },
		Failed: func(why string) {
			j.answer("Delete plan did not run: "+why, true)
			j.showPane()
			j.relayout()
		},
	})
}

// planMenu is a right-click on a heading (ctxPlainRow): its buttons, then
// Copy row.
func (j *Jobs) planMenu(id string, at ui.Point) {
	if j.ctx == nil {
		return
	}
	plainRowMenu(j.ctx, at, j.planHead(id))
}
