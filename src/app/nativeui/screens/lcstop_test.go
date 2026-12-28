package screens

import (
	"testing"
	"time"
)

// TestAStoppedCutoverSaysStopped: the step a person's Stop the cutover ended
// is amber and Stopped; any other failure stays Failed (rule 493).
func TestAStoppedCutoverSaysStopped(t *testing.T) {
	for _, c := range []struct{ detail, text, look string }{
		{"it was stopped as asked, before this computer restarted as the moved server.", "Stopped", "needs-you"},
		{"The copy of C: failed.", "Failed", "failed"},
	} {
		st := LcStep{ID: "lastcopy", Title: "Last copy", State: "failed", Detail: c.detail}
		if got := lcStateText(st, false); got != c.text {
			t.Errorf("%q says %q", c.detail, got)
		}
		if p := lcStepPill(1, st, false, false, time.Now()).(*lcPill); p.look != lcPillLooks[c.look] || p.num != "!" {
			t.Errorf("%q looks like %+v", c.detail, p.look)
		}
	}
}
