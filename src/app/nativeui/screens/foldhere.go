package screens

import ui "serverinventory/src/app/nativeui"

// foldHere is a fold inside a side drawer: the page opens it in place, under
// its own line (sdInDrawer), where a fold on the page itself slides in as a
// drawer.
type foldHere struct {
	// box holds the line and, once open, what it opens.
	box  *ui.Box
	link *ui.LinkButton
	body *ui.Box
	// fill gives the body its content on each opening; nil keeps what is
	// there. gone runs when the fold closes.
	fill     func()
	gone     func()
	relayout func()
}

// newFoldHere makes a closed fold. gap is the space between its line and
// the parts under it.
func newFoldHere(text string, size float64, strong bool, ink string, gap float64, relayout func(), kids ...ui.Widget) *foldHere {
	f := &foldHere{relayout: relayout, body: ui.VBox(gap, kids...)}
	f.link = foldText(text, size, strong, ink, func() { f.set(!f.open()) })
	f.body.Hidden = true
	f.box = ui.VBox(gap, ui.HBox(0, f.link, ui.Spacer()), f.body)
	return f
}

// bold sets the fold's line in 650, as the page does for some.
func (f *foldHere) bold() *foldHere {
	f.link.InkWeight = ui.WeightBold
	return f
}

func (f *foldHere) open() bool { return !f.body.Hidden }

// set opens or closes the fold.
func (f *foldHere) set(on bool) {
	if on == f.open() {
		return
	}
	f.body.Hidden, f.link.Opened = !on, on
	switch {
	case on && f.fill != nil:
		f.fill()
	case !on && f.gone != nil:
		f.gone()
	}
	if f.relayout != nil {
		f.relayout()
	}
}
