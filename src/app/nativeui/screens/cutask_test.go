package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A missed cutover's question gives the same notes as any other cutover, in
// the plan and in the row (rule 638).
func TestMissedCutoverSaysTheNotes(t *testing.T) {
	for i := 0; i < 2; i++ {
		j := NewJobs(&noFixAPI{})
		q := make(uiThread, 64)
		j.Post = q.post
		j.Now = func() time.Time { return time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC) }
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 900})
		j.ctx = &u.Ctx
		j.Relayout = u.Layout
		p := PlanMore{ID: "p1", Name: "Wave 1", VMs: []PlanVMMore{{ID: "a", Name: "APP01", State: "ready", CutoverMissed: "2026-12-28T08:00:00Z"}}}
		j.plansMore = &PlansMore{Plans: []PlanMore{p}}
		if i == 0 {
			j.askPlanCut(&p, &p.VMs[0])
		} else {
			j.askResumeCut(JobRow{Kind: "plan", Plan: "p1", VM: "a", Key: "a", Name: "APP01", CutoverMissed: "missed"})
		}
		said := func() bool {
			found := false
			o := u.Overlays()
			ui.Walk(o[len(o)-1].Widget, func(w ui.Widget) bool {
				if l, ok := w.(*ui.Label); ok && strings.HasPrefix(l.Text, "APP01 won't get its IP") {
					found = l.Bounds.H > 0
				}
				return true
			})
			return found
		}
		q.drain(said)
		if !said() {
			t.Errorf("question %d has no notes", i)
		}
	}
}
