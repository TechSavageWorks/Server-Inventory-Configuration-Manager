package screens

import (
	"context"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The open job's drive plan is read from the computer that copies its drives
// (vsLoad's status poll); when that fails, the details say why
// (#rpPlanReadStatus).

// rpPlanEvery is how often the plan of the job in view is read.
const rpPlanEvery = 8 * time.Second

type rpPlanRead struct {
	asking bool
	at     time.Time
	err    string
}

// pollPlan reads the shown job's plan when it is due.
func (r *Replicate) pollPlan() {
	if r.stop == nil {
		return
	}
	kind, a, id := rpKeyParts(r.list.Selected)
	if kind != "j" {
		return
	}
	if _, j, ok := r.job(a, id); ok {
		r.readPlan(r.cutTargetID(j))
	}
}

func (r *Replicate) readPlan(tid string) {
	if r.planReads == nil {
		r.planReads = map[string]*rpPlanRead{}
	}
	s := r.planReads[tid]
	if s == nil {
		s = &rpPlanRead{}
		r.planReads[tid] = s
	}
	if s.asking || time.Since(s.at) < rpPlanEvery {
		return
	}
	s.asking = true
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var v VSState
		err := api.Get(ctx, vsURL(tid, ""), &v)
		r.onUI(func() {
			s.asking, s.at = false, time.Now()
			said := ""
			if err != nil {
				said = err.Error()
			}
			if said != s.err {
				s.err = said
				r.showPane()
				r.relayout()
			}
		})
	}()
}

// planReadLine is why the shown job's plan could not be read. A target whose
// cutover is done runs as the moved server now: nothing answers as that target
// again, and nothing is wrong.
func (r *Replicate) planReadLine(agent, id string, j RpJob) []ui.Widget {
	s := r.planReads[r.cutTargetID(j)]
	if s == nil || s.err == "" {
		return nil
	}
	if cv := r.rpLiveCutoverFor(agent, id); cv != nil && cv.Done && !cv.Running && !when(cv.RolledBack) {
		return nil
	}
	return []ui.Widget{r.sayIn(&r.planReadW, s.err, true)}
}
