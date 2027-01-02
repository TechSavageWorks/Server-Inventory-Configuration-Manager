package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// What confirms a cutover stays over its buttons however little room there is
// (rule 639, 3.6.139).
func TestConfirmationStaysInView(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	j := NewJobs(&fakeAPI{rows: sampleRows()})
	q := make(uiThread, 16)
	j.Post = q.post
	size := ui.Size{W: 800, H: 420}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(size)
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	var rows []JobRow
	for _, k := range j.keys {
		if r := j.row(k); r.Kind == "plan" {
			rows = append(rows, r)
		}
	}
	w := j.openPlanCutover(&u.Ctx, rows)
	w.status.Text = "The cutover did not start."
	u.Layout()
	nativeuitest.Render(t, u, size, "cutfoot-plan")
	win := u.Overlays()[0].Widget.Base().Bounds
	last := 0.0
	for i, part := range []ui.Widget{w.tick, w.why, w.status, w.now} {
		b := part.Base().Bounds
		if b.H <= 0 || b.Y < last || b.Bottom() > win.Bottom() {
			t.Errorf("part %d at %v in %v", i, b, win)
		}
		last = b.Bottom()
	}
	w.close()
	j.openCutover(&u.Ctx, rows)
	u.Layout()
	nativeuitest.Render(t, u, size, "cutfoot-jobs")
}
