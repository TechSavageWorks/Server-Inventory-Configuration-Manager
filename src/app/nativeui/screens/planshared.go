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
	f.sharedFold = newFoldHere("Which settings change them", 12, false, "#596b80", 4, f.s.relayout, f.sharedTable())
	f.sharedNote.Children = []ui.Widget{
		formHelp("Also used by " + vmPlural(len(jobs), "live server job") + " in this plan (" + strings.Join(jobs, ", ") + "). Only the settings marked Also live servers change them."),
		f.sharedFold.box,
	}
	for _, s := range f.state.Shared {
		if s.Live {
			f.sharedWhy[s.Key] = s.Why
		}
	}
}

// planField is a .vm-field of the plan form's card: a quiet name over its
// input, which stops at 520 px.
func planField(label string, w ui.Widget) ui.Widget {
	switch w.(type) {
	case *ui.TextField, *ui.Select:
		w = capWide(520, w)
	}
	return cardField(label, w)
}

// planGrid is .mp-three and .rp-two: n columns, one on a narrow window. Its
// fields bring 8 px over them, so a second row starts that much lower.
func planGrid(n int, row float64, fields ...ui.Widget) *dxGrid {
	g := newDxGrid(0, 0, 0, fields...)
	g.Bottom = true
	g.Cols = narrowOne(n)
	g.Gaps = func(sp float64) (float64, float64) { return 12 * sp, 8 + row*sp }
	return g
}

// narrowOne is n columns, one in a window of 900 px or less.
func narrowOne(n int) func(viewW float64) int {
	return func(viewW float64) int {
		if viewW <= 900 {
			return 1
		}
		return n
	}
}

// sharedField is planField with the tag after the label, on a line of its
// own where the label leaves no room for it.
func (f *PlanForm) sharedField(key, label string, w ui.Widget) ui.Widget {
	field := planField(label, w)
	why, ok := f.sharedWhy[key]
	if !ok {
		return field
	}
	box := field.(*ui.Box)
	row := ui.HBox(6, box.Children[0], sharedTag(why))
	row.Wrap, row.Align = true, ui.AlignCenter
	box.Children[0] = row
	return box
}

// sharedCheck puts the tag after a tick box's text.
func (f *PlanForm) sharedCheck(key string, c *ui.Checkbox) ui.Widget {
	why, ok := f.sharedWhy[key]
	if !ok {
		return c
	}
	return ui.HBox(8, grow(c), sharedTag(why))
}

// sharedTable lists every plan setting and what it means for a live server
// job. The form is in a drawer already, so its fold opens in place.
func (f *PlanForm) sharedTable() ui.Widget {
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
	return simpleTable([]string{"Setting", "Live server jobs", "Why"}, rows)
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
		text += " Its first copy starts at " + FmtWhen(p.Settings.StartAt, now, false) + "."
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
