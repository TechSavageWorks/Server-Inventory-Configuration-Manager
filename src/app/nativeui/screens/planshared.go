package screens

import (
	"context"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A live server job in a migration plan follows the plan's shared settings
// (rule 371, moveshared.go): the plan form says which settings its live
// server jobs use, and the job editor shows the plan's values, locked, with
// the way to change them.

// PlanSharedSetting is one row of GET /api/plans' shared table.
type PlanSharedSetting struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Live  bool   `json:"live"`
	Why   string `json:"why"`
}

// sharedTag is .ms-tag.ms-live beside a setting's label.
func sharedTag(why string) *ui.Chip {
	c := ui.NewChip("Also live servers", ui.ChipGood)
	c.Tooltip = why
	c.FixedH = 16
	return c
}

// markShared is mpSharedMark: the note over the form, and the tag on every
// setting a live server job follows. A plan without live server jobs looks
// as it always did.
func (f *PlanForm) markShared() {
	f.sharedNote = ui.VBox(2)
	f.sharedNote.Hidden = true
	if f.edit == nil || len(f.state.LiveJobs[f.edit.ID]) == 0 {
		return
	}
	jobs := f.state.LiveJobs[f.edit.ID]
	f.sharedNote.Hidden = false
	f.sharedNote.Children = []ui.Widget{
		formHelp("Also used by " + vmPlural(len(jobs), "live server job") + " in this plan (" + strings.Join(jobs, ", ") + "). Only the settings marked Also live servers change them."),
		ui.HBox(0, ui.NewLinkButton("Which settings change them", f.openShared), ui.Spacer()),
	}
	for _, s := range f.state.Shared {
		if s.Live {
			f.sharedWhy[s.Key] = s.Why
		}
	}
}

// sharedField is formField with the tag on the label's own line, so the
// field below it never moves.
func (f *PlanForm) sharedField(key, label string, w ui.Widget) ui.Widget {
	why, ok := f.sharedWhy[key]
	if !ok {
		return formField(label, w)
	}
	l := ui.Text(label, 12, ui.WeightSemibold, ui.ToneText)
	l.Shrink = true
	row := ui.HBox(6, l, sharedTag(why))
	row.Align = ui.AlignCenter
	row.FixedH = 16
	return ui.VBox(4, row, w)
}

// sharedCheck puts the tag after a tick box's text.
func (f *PlanForm) sharedCheck(key string, c *ui.Checkbox) ui.Widget {
	why, ok := f.sharedWhy[key]
	if !ok {
		return c
	}
	return ui.HBox(8, grow(c), sharedTag(why))
}

// openShared lists every plan setting and what it means for a live server
// job, in a drawer (rule 330).
func (f *PlanForm) openShared() {
	if f.s.ctx == nil {
		return
	}
	var rows [][]ui.Widget
	for _, s := range f.state.Shared {
		use := ui.Text("VMs only", 12, ui.WeightSemibold, ui.ToneMuted)
		if s.Live {
			use.Text, use.Tone = "Follow it", ui.ToneText
		}
		n, w := ui.Text(s.Label, 12, ui.WeightNormal, ui.ToneText), ui.Text(s.Why, 12, ui.WeightNormal, ui.ToneMuted)
		n.Wrap, w.Wrap = true, true
		rows = append(rows, []ui.Widget{n, use, w})
	}
	d := ui.NewDrawer("Which settings change them", simpleTable([]string{"Setting", "Live server jobs", "Why"}, []float64{200, 110, 0}, rows))
	d.Kind = ui.DrawerFold
	d.Open(f.s.ctx)
}

// syncText is an interval the job editor's list doesn't have.
func syncText(m int) string {
	switch {
	case m == 60:
		return "Every hour"
	case m%60 == 0:
		return "Every " + strconv.Itoa(m/60) + " hours"
	}
	return "Every " + strconv.Itoa(m) + " minutes"
}

// readPlan is rpFromPlanSync's read: the plan this job, or a new job of an
// agent already in a plan, belongs to.
func (e *rpEditor) readPlan() {
	keys := []string{"agent:" + e.agent}
	if e.job != nil {
		keys = []string{"job:" + e.agent + "|" + e.job.Spec.ID, "agent:" + e.agent}
	}
	r := e.r
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var rows JobsState
		if r.api.Get(ctx, "/api/servers", &rows) != nil {
			return
		}
		group := ""
		for _, row := range rows.Rows {
			if row.Group != "" && contains(keys, row.Key) {
				group = row.Group
				break
			}
		}
		if group == "" {
			return
		}
		var st PlanFormState
		if r.api.Get(ctx, "/api/plans", &st) != nil {
			return
		}
		for i := range st.Plans {
			if st.Plans[i].ID == group {
				r.onUI(func() {
					if !e.closed {
						e.fromPlan(&st.Plans[i])
						r.relayout()
					}
				})
				return
			}
		}
	}()
}

// planStart is rpPlanStart: a job in a migration plan keeps the start its
// plan gave it. A new one waits at least a minute, so the console can give
// it a seat in the plan's "copied at once" before its first copy begins.
func (e *rpEditor) planStart(spec map[string]any) {
	if e.job != nil && e.job.Spec.FirstRoundAt != "" {
		spec["firstRoundAt"] = e.job.Spec.FirstRoundAt
	}
	if e.plan == nil || e.job != nil {
		return
	}
	at := e.r.Now().Add(time.Minute)
	if t, err := time.Parse(time.RFC3339Nano, e.plan.Settings.StartAt); err == nil && t.After(at) {
		at = t
	}
	spec["firstRoundAt"] = at.UTC().Format(time.RFC3339)
}

// planSays is the editor's sentence about its plan.
func planSays(p *PlanFormPlan, now time.Time) string {
	n := p.Settings.Concurrency
	if n <= 0 {
		n = 2
	}
	text := "This server is in the plan " + p.Name + ", so it syncs, uses bandwidth and takes its turn (" + strconv.Itoa(n) + " first copies at once) as the plan says."
	if t, err := time.Parse(time.RFC3339Nano, p.Settings.StartAt); err == nil && t.After(now) {
		text += " Its first copy starts at " + FmtWhen(p.Settings.StartAt, now, false, false) + "."
	}
	return text
}

// fromPlan shows the plan's sync interval, bandwidth limits and business
// hours in the editor, locked. Saving sends these same values.
func (e *rpEditor) fromPlan(p *PlanFormPlan) {
	e.plan = p
	why := "Set by the plan " + p.Name + ". Change it in Plan settings."
	m := p.Settings.SyncMinutes
	if m <= 0 {
		m = 60
	}
	v := strconv.Itoa(m)
	if optionMissing(e.interval, v) {
		e.interval.Options = append(e.interval.Options, ui.Option{Value: v, Text: syncText(m)})
	}
	e.interval.Value = v
	e.interval.Disabled, e.interval.Tooltip = true, why
	t := p.Settings.Throttle
	for _, x := range []struct {
		f *ui.TextField
		v int
	}{{e.limit, t.LimitMbps}, {e.bizLimit, t.BusinessMbps}, {e.bizStart, t.BusinessStart}, {e.bizEnd, t.BusinessEnd}} {
		x.f.SetValue(strconv.Itoa(x.v))
		x.f.Disabled, x.f.Tooltip = true, why
	}
	id := p.ID
	e.planNote.Children = []ui.Widget{
		formHelp(planSays(p, e.r.Now())),
		ui.HBox(0, ui.NewLinkButton("Change in Plan settings", func() {
			if e.close != nil {
				e.close()
			}
			if e.r.OpenPlan != nil {
				e.r.OpenPlan(id)
			}
		}), ui.Spacer()),
	}
	e.planNote.Hidden = false
}
