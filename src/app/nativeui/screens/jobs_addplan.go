package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Add to plan… (asPlanOpen, #asFormPlan): the selected servers, jobs and
// tasks join a replication or migration plan, a new replication plan, or
// leave their plan. Nothing changes on the servers or receivers.

// planJobs is asPlanJobs: the selected rows a plan can take (a plan's own
// VMs stay in their plan).
func planJobs(sel []JobRow) []JobRow {
	var out []JobRow
	for _, r := range sel {
		if r.Kind != "plan" {
			out = append(out, r)
		}
	}
	return out
}

// addPlanTask is the Add to plan… button for sel.
func (j *Jobs) addPlanTask(sel []JobRow) *ui.Task {
	jobs := planJobs(sel)
	t := &ui.Task{Text: "Add to plan…", Disabled: len(jobs) == 0 || j.busy}
	switch {
	case j.busy:
		t.Tooltip = "A bulk action is running."
	case len(jobs) == 0:
		t.Tooltip = "Select one or more servers, jobs or tasks. VMs of a migration plan stay in their own plan."
	}
	t.OnClick = func() { j.openAddPlan(jobs) }
	return t
}

func (j *Jobs) openAddPlan(jobs []JobRow) {
	if j.ctx == nil || len(jobs) == 0 {
		return
	}
	var names []string
	for i, r := range jobs {
		if i < 8 {
			names = append(names, r.Name)
		}
	}
	what := plural(len(jobs), "server or job") + " selected: " + strings.Join(names, ", ")
	if len(jobs) > 8 {
		what += " and " + formatCount(len(jobs)-8) + " more"
	}
	what += ". Joining a plan changes nothing on the servers or the receivers; they are grouped and managed together in the plan."
	var plans []struct{ ID, Name, Kind string }
	if j.state != nil {
		for _, p := range j.state.Summary.Plans {
			plans = append(plans, struct{ ID, Name, Kind string }{p.ID, p.Name, p.Kind})
		}
	}
	opts := []ui.Option{{Value: "new", Text: "A new replication plan…"}}
	for _, p := range plans {
		k := " (migration plan)"
		if p.Kind == "replication" {
			k = " (replication plan)"
		}
		opts = append(opts, ui.Option{Value: p.ID, Text: p.Name + k})
	}
	anyGroup, same := false, jobs[0].Group != ""
	for _, r := range jobs {
		if r.Group != "" {
			anyGroup = true
		}
		if r.Group != jobs[0].Group {
			same = false
		}
	}
	if anyGroup {
		opts = append(opts, ui.Option{Value: "", Text: "Take them out of their plan"})
	}
	pickV := "new"
	if len(plans) > 0 && !same {
		pickV = plans[len(plans)-1].ID
	}
	why := ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	why.Wrap = true
	name := formInput("", 0)
	nameBox := formField("Name of the new plan", name)
	busy := false
	var run *ui.Button
	var pick *ui.Select
	sync := func() {
		v := pick.Value
		isNew := v == "new"
		nm := strings.TrimSpace(name.Value)
		dup := false
		if isNew && nm != "" {
			for _, p := range plans {
				if strings.EqualFold(p.Name, nm) {
					dup = true
				}
			}
		}
		nameBox.Base().Hidden = !isNew
		switch {
		case isNew:
			run.Text = "Make the plan"
		case v == "":
			run.Text = "Take out of the plan"
		default:
			run.Text = "Add to plan"
		}
		w := ""
		switch {
		case isNew && nm == "":
			w = "Type a name for the new plan."
		case dup:
			w = "A plan named " + nm + " already exists."
		}
		run.Disabled, run.Tooltip = w != "" || busy, w
		if dup && !busy {
			why.Text = w
		} else if !busy && strings.Contains(why.Text, "already exists") {
			why.Text = ""
		}
		j.relayout()
	}
	pick = fvSelect(opts, pickV, func(string) { sync() })
	name.OnChange = func(string) { sync() }
	var close func()
	keys := keysOf(jobs)
	run = ui.PrimaryButton("Add to plan", func() {
		v := pick.Value
		body := map[string]any{"action": "joinplan", "keys": keys, "plan": v}
		if v == "new" {
			body = map[string]any{"action": "newplan", "keys": keys, "name": strings.TrimSpace(name.Value)}
		}
		busy = true
		sync()
		why.Text = "Saving…"
		api := j.api
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := api.Post(ctx, "/api/servers", body, nil)
			j.onUI(func() {
				busy = false
				if err != nil {
					why.Text = err.Error()
					sync()
					return
				}
				if close != nil {
					close()
				}
				go j.load()
			})
		}()
	})
	cancel := ui.SecondaryButton("Cancel", "", func() {
		if close != nil {
			close()
		}
	})
	d := ui.NewDrawer("Add the selected servers or jobs to a plan", ui.VBox(12, formHelp(what), formField("Plan", pick), nameBox), cancel, run)
	d.Width = 520
	d.SetFootLead(grow(why), nil)
	sync()
	close = d.Open(j.ctx)
}
