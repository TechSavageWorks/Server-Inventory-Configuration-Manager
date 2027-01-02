package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// A finished step with more than one warning opens them all from beside the
// first (rule 732).
func TestShowAllWarningsOfAFinishedStep(t *testing.T) {
	r, _, u, _, _ := newCpTest(t, true)
	r.ctx = &u.Ctx
	rpMotionOff(t)
	cv := &LcView{Agent: "a1", Job: "j1", Running: true}
	set := func(s string) ui.Widget {
		cv.Steps = nil
		if err := readJSON([]byte(s), &cv.Steps); err != nil {
			t.Fatal(err)
		}
		return r.lcTimeline(cv, lcOpts{Agent: "a1", Job: "j1"})
	}
	link := func(w ui.Widget) (out *ui.LinkButton) {
		ui.Walk(w, func(c ui.Widget) bool {
			if l, ok := c.(*ui.LinkButton); ok && l.Text == "Show all" {
				out = l
			}
			return true
		})
		return out
	}
	if link(set(`[{"id":"drives","state":"done","warnings":{"count":1,"items":["D: one."]}},{"id":"shutdown","state":"running"}]`)) != nil {
		t.Error("offered for one warning")
	}
	l := link(set(`[{"id":"drives","state":"done","warnings":{"count":2,"items":["D: one.","E: two."]}},{"id":"shutdown","state":"running"}]`))
	if l == nil {
		t.Fatal("no Show all")
	}
	l.OnClick()
	s := ""
	for _, o := range u.Overlays() {
		s += hbTexts(o.Widget)
	}
	if !strings.Contains(s, "E: two.") || !strings.Contains(s, "2 warnings") {
		t.Error(s)
	}
}
