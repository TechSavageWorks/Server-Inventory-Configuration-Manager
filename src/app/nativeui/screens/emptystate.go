package screens

import ui "serverinventory/src/app/nativeui"

// emptyAction is one button of an empty state.
type emptyAction struct {
	Label   string
	Primary bool
	Run     func()
}

// dashedNote is the page's .vm-empty: a dashed box as wide as the screen
// that stands in for a list with nothing in it, with a line of help or an
// empty card.
func dashedNote(w ui.Widget) *ui.Box {
	b := ui.VBox(0, w)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#cfd8e4"), ui.TwinFill), BorderW: 1, Radius: 9, Dashed: true,
			Padding: ui.Uniform(1 + 12*x.Sp())}
	}
	return b
}

// dashedText is the line of help in a dashedNote.
func dashedText(text string) *ui.Label { return bodyText(text, 12, ui.WeightNormal, "#596b80") }

// emptyCell is emptyModern inside a list's empty body (td > .empty-modern):
// less padding and the row's small buttons.
func emptyCell(title, text string, actions ...emptyAction) ui.Widget {
	return emptyOf(true, title, text, actions)
}

// emptyModern is the page's emptyState (emptyStatePhase4, .empty-modern):
// a centered card, at most 420 px wide, with the empty-box icon tile, the
// title, one line of help and the actions. The first action is primary when
// none is marked.
func emptyModern(title, text string, actions ...emptyAction) ui.Widget {
	return emptyOf(false, title, text, actions)
}

func emptyOf(cell bool, title, text string, actions []emptyAction) ui.Widget {
	t := ui.Text(title, 14, ui.WeightSemibold, ui.ToneText)
	t.FzMin = -1 // 14 px at every window size
	d := bodyText(text, 12.5, ui.WeightNormal, "#475467")
	d.Center, d.LineHeight, d.FzMin = true, 1.5, -1
	dw := ui.VBox(0, d)
	dw.MaxW, dw.FixedW = 340, 340
	kids := []ui.Widget{centered(&repIcon{name: "emptyBox"}), centered(t), centered(dw)}
	any := false
	for _, a := range actions {
		any = any || a.Primary
	}
	var bs []ui.Widget
	for i, a := range actions {
		var b *ui.Button
		if a.Primary || (!any && i == 0) {
			b = ui.PrimaryButton(a.Label, a.Run)
		} else {
			b = ui.SecondaryButton(a.Label, "", a.Run)
		}
		if cell {
			b.Height, b.ExactHeight, b.FontSize, b.PadX = 22, true, 11.5, 8
		}
		bs = append(bs, b)
	}
	if len(bs) > 0 {
		row := ui.HBox(8, bs...)
		row.Wrap, row.RowGap, row.Justify = true, 8, ui.AlignCenter
		row.Style.Padding.Top = 6
		kids = append(kids, row)
	}
	card := ui.VBox(8, kids...)
	card.FixedW = 420
	pad := ui.Insets{Top: 17, Right: 21, Bottom: 17, Left: 21}
	if cell {
		pad = ui.Insets{Top: 15, Right: 19, Bottom: 15, Left: 19}
	}
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, Radius: 8, Padding: pad}
	}
	return centered(card)
}
