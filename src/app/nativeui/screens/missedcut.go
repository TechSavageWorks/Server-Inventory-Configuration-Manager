package screens

import (
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A scheduled cutover whose time passed while the application was closed, or
// its plan was paused, waits for a person (rule 408): one button cuts over
// now, one clears the time.

const sqMissedFix = "Cut over now…"

// The button that takes a missed or a stopped cutover off the row.
const (
	clearMissed  = "Clear the missed time"
	clearStopped = "Clear this message"
)

// missedCutText is missedCutText: what happened, in plain words.
func missedCutText(at string, now time.Time) string {
	return "The cutover scheduled for " + FmtWhen(at, now, false) + " was not started: the application was closed, or the migration was paused or could not run at that time. Nothing was stopped."
}

// cutStoppedMark is in a row's reason when its cutover stopped by itself.
const cutStoppedMark = " stopped before the old server was shut down: "

// missedText is mpMissedText: a cutover that stopped by itself before the
// old server was shut down says why (rule 605).
func (v PlanVMMore) missedText(now time.Time) string {
	if v.CutoverWhy == "" {
		return missedCutText(v.CutoverMissed, now)
	}
	return "The cutover of " + FmtWhen(v.CutoverMissed, now, false) + cutStoppedMark + strings.TrimSuffix(v.CutoverWhy, ".") + ". Copies carry on."
}

// missed is mpMissed.
func (v PlanVMMore) missed() bool {
	return when(v.CutoverMissed) && !when(v.CutoverAt) && (v.RolledBack == nil || when(v.RolledBack.Again)) && v.State != "done" && v.State != "cutting"
}

// missed is sqMissed.
func (d SqDB) missed() bool {
	return rpTime(d.CutoverMissed) != "" && rpTime(d.CutoverAt) == "" && d.State != "done" && d.State != "cutting" && d.State != "rolledback"
}

// canCut is sqCanCut.
func (d SqDB) canCut() bool {
	return d.Test == nil && !d.Gap && (d.Method == "backup" || rpTime(d.Seeded) != "")
}

// missedBox is missedCutBox for a database: the text and its two buttons.
func (s *SqlMove) missedBox(p *SqPlan, d SqDB) ui.Widget {
	return missedCutBox(missedCutText(d.CutoverMissed, s.Now()), d.canCut(), false, func() { s.cutOne(p.ID, d.Name) }, func() { s.runAction(p, "unschedule", []string{d.Name}, "") })
}

// cutOne is sqCutOne: the cutover window for one database, or for its whole
// availability group.
func (s *SqlMove) cutOne(planID, name string) {
	p, one, ok := s.db(planID, name)
	if !ok {
		return
	}
	pick := map[string]bool{name: true}
	if one.Method == "dag" && one.Facts.AG != "" {
		for _, d := range p.Databases {
			if d.Method == "dag" && d.Facts.AG == one.Facts.AG && d.State != "done" {
				pick[d.Name] = true
			}
		}
	}
	s.borrowTicks()
	s.planPick[planID] = pick
	s.paneKey, s.plansSig = planID+"|"+name, ""
	s.renderPlans()
	s.openCut(planID, "cutover")
}
