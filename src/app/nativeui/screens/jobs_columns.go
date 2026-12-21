package screens

import (
	ui "serverinventory/src/app/nativeui"
)

// JobsCols is colTables.as: the Jobs columns a person can hide or show,
// with whether each shows by default.
var JobsCols = []struct {
	ID, Label string
	On        bool
}{{"method", "How it moves", true}, {"stage", "Stage", true}, {"last", "Last copy", true}, {"wave", "Wave / plan", true}, {"next", "Next sync", false}, {"cutover", "Cutover", false}}

// colShown is colShown: the person's choice, else the column's default.
func colShown(chosen map[string]bool, id string) bool {
	if v, ok := chosen[id]; ok {
		return v
	}
	for _, c := range JobsCols {
		if c.ID == id {
			return c.On
		}
	}
	return true
}

// applyCols is colsApply: hide the columns chosen off.
func (j *Jobs) applyCols() {
	chosen := map[string]bool{}
	if j.Places != nil {
		chosen = j.Places.Cols("as")
	}
	for _, c := range j.list.Columns {
		switch c.Key {
		case "server", "now":
			continue
		}
		c.Hidden = !colShown(chosen, c.Key)
	}
	j.relayout()
}

// setCol is colsSet: a choice equal to the default is not kept.
func (j *Jobs) setCol(id string, on bool) {
	chosen := map[string]bool{}
	if j.Places != nil {
		chosen = j.Places.Cols("as")
	}
	if colShown(map[string]bool{}, id) == on {
		delete(chosen, id)
	} else {
		chosen[id] = on
	}
	if j.Places != nil {
		j.Places.SetCols("as", chosen)
	}
	j.colChoice = chosen
	j.applyCols()
}

// openColumns is #colsDialog: a tick box per column, Show the usual
// columns, Done.
func (j *Jobs) openColumns() *ui.Dialog {
	if j.ctx == nil {
		return nil
	}
	chosen := map[string]bool{}
	if j.Places != nil {
		chosen = j.Places.Cols("as")
	}
	var boxes []*ui.Checkbox
	list := ui.VBox(6)
	for _, c := range JobsCols {
		c := c
		cb := ui.NewCheckbox(c.Label, colShown(chosen, c.ID), func(on bool) { j.setCol(c.ID, on) })
		boxes = append(boxes, cb)
		list.Children = append(list.Children, cb)
	}
	reset := ui.SecondaryButton("Show the usual columns", "", nil)
	done := ui.PrimaryButton("Done", nil)
	d := ui.NewDialog("Columns of Jobs", ui.VBox(10, formHelp("Server, State and the selection box always show. Your choice is kept for this Windows account."), list), reset, done)
	reset.OnClick = func() {
		if j.Places != nil {
			j.Places.SetCols("as", nil)
		}
		for i, c := range JobsCols {
			boxes[i].Checked = c.On
		}
		j.applyCols()
	}
	done.OnClick = d.Close
	d.Show(j.ctx)
	return d
}
