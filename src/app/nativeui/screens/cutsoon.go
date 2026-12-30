package screens

import (
	"fmt"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// What could stop a cutover at a set time (rule 572): the plan or the VM is
// paused, or the application is closed.

// rolledBackIn is vmCutOverBy for a VM whose cutover was rolled back.
func rolledBackIn(plan string, half bool) string {
	if half {
		return "Partly rolled back in the migration plan " + plan + ": both VMs are off. Choose Roll back again on its row in Jobs."
	}
	return "Rolled back in the migration plan " + plan + ". Choose Migrate again on its row in Jobs."
}

// CutSoon is mpCutSoon: what closing the window now would stop, or "".
func (j *Jobs) CutSoon(now time.Time) string {
	type cut struct {
		name, at string
		t        time.Time
	}
	var soon []cut
	var plans []PlanMore
	if j.plansMore != nil {
		plans = j.plansMore.Plans
	}
	for _, p := range plans {
		for _, v := range p.VMs {
			if p.Paused || v.Paused || v.State == "done" || v.State == "cutting" || !when(v.CutoverAt) {
				continue
			}
			t, err := time.Parse(time.RFC3339Nano, v.CutoverAt)
			if err != nil || t.Before(now) || t.Sub(now) > time.Hour {
				continue
			}
			soon = append(soon, cut{v.Name, v.CutoverAt, t})
		}
	}
	// The set time of a server job is kept by this application, too.
	if j.rp != nil {
		for _, a := range j.rp.Agents {
			for _, job := range a.Live.Jobs {
				c, s := job.TimedCutover, job.Status.State
				if c == nil || c.Started || rpTime(c.Missed) != "" || s == "cut-over" || s == "cutting-over" {
					continue
				}
				if t, ok := lcParse(rpTime(c.At)); ok && !t.Before(now) && t.Sub(now) <= time.Hour {
					soon = append(soon, cut{job.Spec.Name, c.At, t})
				}
			}
		}
	}
	if len(soon) == 0 {
		return ""
	}
	sort.SliceStable(soon, func(a, b int) bool { return soon[a].t.Before(soon[b].t) })
	more := ""
	if len(soon) > 1 {
		more = fmt.Sprintf(" and %d more", len(soon)-1)
	}
	return "The cutover of " + soon[0].name + more + " is set for " + FmtWhen(soon[0].at, now, false) + ". It starts only while this application is open."
}

// cutPausedText is mpCutPausedText: a set time does not start a VM that is
// paused, alone or with its plan.
func (j *Jobs) cutPausedText(rows []JobRow) string {
	var all, vms []string
	said := map[string]bool{}
	for _, r := range rows {
		p, v := j.planVM(r)
		switch {
		case v == nil:
		case p.Paused:
			if !said[p.ID] {
				said[p.ID] = true
				all = append(all, "the plan "+p.Name)
			}
		case v.Paused:
			vms = append(vms, v.Name)
		}
	}
	if all = append(all, vms...); len(all) == 0 {
		return ""
	}
	return "Paused: " + strings.Join(all, ", ") + ". Cut over now resumes " + themOrIt(len(all)) + " by itself. A cutover at a set time does not start until you press Resume."
}

// setMainButton makes b the window's blue button, or a plain one again
// (cutTimed).
func setMainButton(b *ui.Button, main bool) {
	like := ui.SecondaryButton(b.Text, "", nil)
	if main {
		like = ui.PrimaryButton(b.Text, nil)
	}
	b.Kind, b.PadX, b.Weight, b.PageLook, b.BodyInk = like.Kind, like.PadX, like.Weight, like.PageLook, like.BodyInk
}
