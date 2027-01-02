package screens

import "testing"

// "Cut over" waits for the new server's part of the move (rule 749).
func TestCutOverOnlyWhenAllOfItIsDone(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	j.Status.State = "cut-over"
	tg := rpTargetForJob(r.state, *j)
	cv := &LcView{Agent: "a1", Job: "j1", Running: true, Steps: []LcStep{{ID: "drives", State: "done"}, {ID: "prepare", State: "running"}}}
	if tg != nil {
		tg.Live.Info = &RpTargetInfo{LiveCut: cv}
	} else {
		r.vs.Cutover = cv
	}
	finish := func() bool {
		list, _ := taskNames(r)
		for _, t := range list {
			if t == "Finish the move…" {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		part, state, tone, step, next string
		finish, delOff                bool
	}{
		{"running", "Cutting over", "active", trkCurrent, "Cutting over now", false, true},
		{"stopped", "Cutover stopped", "danger", trkFailed, "Cutover stopped", true, false},
		{"", "Cut over", "good", trkDone, "Cut over", true, false},
	} {
		switch c.part {
		case "stopped":
			cv.Running, cv.Error = false, "Windows did not accept the setting."
		case "":
			cv.Done, cv.Error = true, ""
		}
		r.attachDrives()
		r.showPane()
		s, next := rpJobTrack(*j, false)
		if j.cutPart != c.part || rpStateText(*j) != c.state || rpTone(*j) != c.tone || s[3] != c.step || next != c.next {
			t.Errorf("%q: %q %q %q %q %q", c.part, j.cutPart, rpStateText(*j), rpTone(*j), s[3], next)
		}
		if _, del := taskNames(r); finish() != c.finish || del == nil || del.Disabled != c.delOff {
			t.Errorf("%q: finish %v, delete %+v", c.part, finish(), del)
		}
	}
}
