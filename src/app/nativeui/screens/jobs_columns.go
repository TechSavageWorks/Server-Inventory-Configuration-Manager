package screens

import (
	"math"
	"sort"
	"strconv"
	"strings"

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
	list := &tickGrid{}
	for _, c := range JobsCols {
		c := c
		cb := ui.NewCheckbox(c.Label, colShown(chosen, c.ID), func(on bool) { j.setCol(c.ID, on) })
		boxes = append(boxes, cb)
		list.Children = append(list.Children, cb)
	}
	reset := ui.SecondaryButton("Show the usual columns", "", nil)
	done := ui.PrimaryButton("Done", nil)
	d := ui.NewDialog("Columns of Jobs", ui.VBox(10, inked(formHelp("Server, State and the selection box always show. Your choice is kept for this Windows account."), "#23334b"), list, j.selectRows()), reset, done)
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
	d.Width, d.HeadH, d.TitleSize, d.PadX, d.NoClose = 640, 40, 13, 13, true
	d.SetPadding(ui.Sym(12, 13), ui.Sym(7, 13))
	d.Show(j.ctx)
	return d
}

// selectRows is the dialog's Select rows (#asSelectBy): tick every row in a
// state or a wave at once.
func (j *Jobs) selectRows() ui.Widget {
	opts := []ui.Option{{Value: "", Text: "Select…"}, {Value: "shown", Text: "Everything shown"}, {Value: "insync", Text: "In sync: ready to test or cut over"}, {Value: "notconfigured", Text: "Not configured"}, {Value: "agent", Text: "Agent installed, no job"}, {Value: "failed", Text: "Failed"}}
	seen := map[int]bool{}
	var waves []int
	if j.state != nil {
		for _, r := range j.state.Rows {
			if r.Wave > 0 && !seen[r.Wave] {
				seen[r.Wave] = true
				waves = append(waves, r.Wave)
			}
		}
	}
	sort.Ints(waves)
	for _, w := range waves {
		opts = append(opts, ui.Option{Value: "wave" + strconv.Itoa(w), Text: "Wave " + strconv.Itoa(w)})
	}
	opts = append(opts, ui.Option{Value: "none", Text: "Nothing (clear)"})
	sel := ui.NewSelect(opts, "", nil)
	sel.Height, sel.FontSize, sel.Pad, sel.FixedW, sel.Label = 28, 12, 5, 206, "Select rows by"
	sel.OnChange = func(v string) {
		sel.Value = ""
		j.selectBy(v)
	}
	head := quiet2(fixedText("SELECT ROWS", 11, ui.WeightSemibold, ui.ToneMuted))
	row := ui.HBox(0, sel, ui.Spacer())
	return ui.VBox(10, &ruleLine{}, ui.VBox(6, head, row))
}

// selectBy ticks the rows v names and unticks the rest.
func (j *Jobs) selectBy(v string) {
	if v == "" || j.state == nil {
		return
	}
	shown := map[string]bool{}
	for _, k := range j.keys {
		shown[k] = true
	}
	j.list.Checked = map[string]bool{}
	for _, r := range j.state.Rows {
		on := r.State == v
		switch {
		case v == "none":
			on = false
		case v == "shown":
			on = shown[r.Key]
		case strings.HasPrefix(v, "wave"):
			on = strconv.Itoa(r.Wave) == v[4:]
		}
		if on {
			j.list.Checked[r.Key] = true
		}
	}
	j.showPane()
	j.relayout()
}

// ruleLine is a 1 px line across.
type ruleLine struct{ ui.Node }

func (l *ruleLine) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: 1} }
func (l *ruleLine) Layout(_ *ui.Ctx, r ui.Rect)          { l.Bounds = r }
func (l *ruleLine) Paint(x *ui.Ctx, c ui.Canvas)         { c.FillRect(l.Bounds, x.Theme.LineToken) }
func (l *ruleLine) Event(*ui.Ctx, *ui.Event) bool        { return false }

// tickGrid is .cols-list: tick boxes in columns of at least 190 px.
type tickGrid struct{ ui.Node }

func (g *tickGrid) cell(x *ui.Ctx, w float64) (cols int, cw, rh float64) {
	cols = int(math.Max(1, math.Floor((w+14)/(190+14))))
	for _, c := range g.Children {
		rh = math.Max(rh, ui.MeasureOf(x, c, ui.Size{W: math.Inf(1), H: math.Inf(1)}).H)
	}
	return cols, (w - 14*float64(cols-1)) / float64(cols), rh
}
func (g *tickGrid) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	cols, _, rh := g.cell(x, a.W)
	rows := float64((len(g.Children) + cols - 1) / cols)
	return ui.Size{W: a.W, H: rows*rh + (rows-1)*6}
}
func (g *tickGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	cols, cw, rh := g.cell(x, r.W)
	for i, c := range g.Children {
		c.Layout(x, ui.Rect{X: r.X + float64(i%cols)*(cw+14), Y: r.Y + float64(i/cols)*(rh+6), W: cw, H: rh})
	}
}
func (g *tickGrid) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *tickGrid) Event(*ui.Ctx, *ui.Event) bool { return false }
