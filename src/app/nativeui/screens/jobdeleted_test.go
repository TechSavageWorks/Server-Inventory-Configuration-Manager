package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// Delete job says it in a notice, so it never stands under the next job.
func TestDeleteJobSaysItInANotice(t *testing.T) {
	rpMotionOff(t)
	r, a, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	said := ""
	u.Notice = func(text string, bad bool) { said = text }
	r.askDelete("a1", "j1", "APP01")
	w := u.Overlays()[len(u.Overlays())-1].Widget
	ui.Walk(w, func(x ui.Widget) bool {
		if c, ok := x.(*ui.ConfirmTick); ok {
			c.Checked = true
			c.OnChange(true)
		}
		return true
	})
	findButton(w, "Delete job").OnClick()
	q.drain(func() bool { return len(a.posted()) > 0 && said != "" && !r.busy })
	if !strings.HasPrefix(said, "The job was deleted.") || r.note != "" {
		t.Errorf("notice %q, details %q", said, r.note)
	}
}
