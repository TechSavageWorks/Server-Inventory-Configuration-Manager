package screens

// Fixes is sdFixesRender's list for the "Needs you" drawer: every row of
// Build & Move > Jobs that needs a person, with its stage, why and its own
// fix (or Open details…, which picks it in the list).
func (j *Jobs) Fixes() []AlertFix {
	if j.state == nil {
		return nil
	}
	var out []AlertFix
	for _, r := range j.state.Rows {
		if !NeedsYou(r) {
			continue
		}
		r := r
		text := r.Reason
		if text == "" {
			text = r.CutoverBlocked
		}
		if text == "" {
			text, _ = RowHint(r)
		}
		if text == "" {
			text = r.StateText
		}
		f := AlertFix{Key: r.Key, Name: r.Name, Stage: StageLabel[StageOf(r)], Text: text}
		// The drawer's fix is the job's own (asDetailMain), not the plan's
		// one that the list row can show.
		own := r
		own.PlanHint = ""
		if _, v := j.planVM(r); v != nil && v.isRolledBack() {
			f.FixText, f.Fix = j.planFix(r)
		} else {
			f.FixText, f.Fix = j.rowFix(own)
		}
		f.Show = func() {
			if j.list != nil {
				j.list.Select(r.Key)
				j.refresh()
				j.relayout()
			}
		}
		f.Open = f.Show
		f.Check = func() { go j.load() }
		out = append(out, f)
	}
	return out
}
