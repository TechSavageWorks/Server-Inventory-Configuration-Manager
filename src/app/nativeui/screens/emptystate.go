package screens

import ui "serverinventory/src/app/nativeui"

// emptyAction is one button of an empty state.
type emptyAction struct {
	Label   string
	Primary bool
	Run     func()
}

// emptyModern is the page's emptyState (emptyStatePhase4, .empty-modern):
// a centered card, at most 460 px wide, with the empty-box icon tile, the
// title, one line of help and the actions. The first action is primary when
// none is marked.
func emptyModern(title, text string, actions ...emptyAction) ui.Widget {
	t := ui.Text(title, 15.5, ui.WeightSemibold, ui.ToneText)
	d := ui.Text(text, 13, ui.WeightNormal, ui.ToneMuted)
	d.Wrap, d.Center = true, true
	kids := []ui.Widget{centered(&repIcon{name: "emptyBox"}), centered(t), d}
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
		bs = append(bs, b)
	}
	if len(bs) > 0 {
		row := ui.HBox(8, bs...)
		row.Wrap, row.RowGap, row.Justify = true, 8, ui.AlignCenter
		row.Style.Padding.Top = 6
		kids = append(kids, row)
	}
	card := ui.VBox(10, kids...)
	card.FixedW = 460
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, Radius: 12, Padding: ui.Insets{Top: 26, Right: 24, Bottom: 26, Left: 24}}
	}
	return centered(card)
}
