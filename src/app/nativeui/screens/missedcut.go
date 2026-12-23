package screens

import (
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A scheduled cutover whose time passed while the application was closed, or
// its plan was paused, waits for a person (rule 408): one button cuts over
// now, one clears the time.

const sqMissedFix = "Cut over now…"

// missedCutText is missedCutText: what happened, in plain words.
func missedCutText(at string, now time.Time) string {
	return "The cutover scheduled for " + FmtWhen(at, now, false, false) + " was not started: the application was closed or it was paused at that time. Nothing was stopped."
}

// missed is mpMissed.
func (v PlanVMMore) missed() bool {
	return when(v.CutoverMissed) && !when(v.CutoverAt) && (v.RolledBack == nil || when(v.RolledBack.Again)) && v.State != "done" && v.State != "cutting"
}

// missed is sqMissed.
func (d SqDB) missed() bool {
	return rpTime(d.CutoverMissed) != "" && rpTime(d.CutoverAt) == "" && d.State != "done" && d.State != "cutting" && d.State != "rolled-back"
}

// canCut is sqCanCut.
func (d SqDB) canCut() bool {
	return d.Test == nil && (d.Method == "backup" || rpTime(d.Seeded) != "")
}

// missedBox is missedCutBox for a database: the text and its two buttons.
func (s *SqlMove) missedBox(p *SqPlan, d SqDB) ui.Widget {
	text := ui.Text(missedCutText(d.CutoverMissed, s.Now()), 12.5, ui.WeightNormal, ui.ToneText)
	text.Wrap = true
	row := ui.HBox(8)
	if d.canCut() {
		row.Children = append(row.Children, ui.PrimaryButton(sqMissedFix, func() { s.cutOne(p.ID, d.Name) }))
	}
	clearB := ui.SecondaryButton("Clear the missed time", "", func() { s.runAction(p, "unschedule", []string{d.Name}, "") })
	clearB.Tooltip = "Forgets the time. Copies carry on; cut over whenever you are ready."
	row.Children = append(row.Children, clearB, ui.Spacer())
	nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{ui.VBox(8, text, row)}
	return nb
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
	s.planPick[planID] = pick
	s.paneKey, s.plansSig = planID+"|"+name, ""
	s.renderPlans()
	s.openCut(planID, "cutover")
}
