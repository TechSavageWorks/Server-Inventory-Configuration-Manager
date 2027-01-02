package screens

import (
	"strings"
	"testing"
)

// A question whose cutover changed closes and says why; it never turns into
// another one (rule 690, fault 393).
func TestQuestionsCloseWhenTheCutoverChanged(t *testing.T) {
	rpMotionOff(t)
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	var said []string
	u.Notice = func(text string, _ bool) { said = append(said, text) }
	last := func() string {
		if len(said) == 0 {
			return ""
		}
		return said[len(said)-1]
	}
	ready := func() *LcView {
		r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
		return &LcView{Done: true, Armed: true, Started: "2026-12-21T15:38:00Z", DownSince: "2026-12-21T15:40:00Z", Finished: "2026-12-21T15:50:00Z",
			Steps: []LcStep{{ID: "shutdown", State: "done"}, {ID: "prepare", State: "done"}}}
	}
	open := func() *LcView {
		t.Helper()
		said = nil
		cv := ready()
		cutOnTarget(t, r, cv, "restart-prepared")
		u.Layout()
		findButtonUI(u, "Restart "+lcInText(r.lcRestartOf("a1", cv))+"…").OnClick()
		if r.lcQuestion == nil || len(u.Overlays()) != 1 {
			t.Fatal("no question")
		}
		return cv
	}
	stop := func(cv *LcView) {
		cv.Done, cv.Error, cv.StartedAgain, cv.CameBack = false, "The old server answers again.", "2026-12-21T16:00:00Z", "2026-12-21T16:00:00Z"
		cv.Steps = append(cv.Steps, LcStep{ID: "restart", State: "failed"})
	}

	// Cancel closes it without a word.
	open()
	findButtonUI(u, "Cancel").OnClick()
	r.refresh()
	if r.lcQuestion != nil || last() != "" {
		t.Fatal("after Cancel:", last())
	}
	// A target that only does not answer keeps its question.
	cv := open()
	tg := rpTargetForJob(r.state, r.state.Agents[0].Live.Jobs[0])
	tg.Live.Reachable = false
	r.refresh()
	if r.lcQuestion == nil || len(u.Overlays()) != 1 || last() != "" {
		t.Fatal("closed for a target that is away:", last())
	}
	tg.Live.Reachable = true
	stop(cv)
	r.refresh()
	if r.lcQuestion != nil || len(u.Overlays()) != 0 || last() != "The old server is on again, so the cutover stopped and the question about the restart was closed. Nothing was restarted." {
		t.Fatal(len(u.Overlays()), last())
	}
	if s := r.lcDownNote(cv, "a1", false, false); !strings.HasPrefix(s, "The old server's services were stopped at ") || !strings.HasSuffix(s, ", so they may run again.") {
		t.Error(s)
	}
	cv.StartedAgain, cv.CameBack = "", ""
	if s := r.lcDownNote(cv, "a1", false, false); !strings.Contains(s, "are still stopped, since ") {
		t.Error(s)
	}
	// Restarted from another console.
	cv = open()
	cv.Running, cv.Done = true, false
	r.refresh()
	if len(u.Overlays()) != 0 || !strings.HasPrefix(last(), "The cutover changed meanwhile,") {
		t.Fatal(len(u.Overlays()), last())
	}

	// The last copy that was cut off names what it took away (rule 689).
	now := r.Now()
	for want, h := range map[string]VSHalf{
		"The copy of D: is not finished. It took 3 files off the new server: a, b, c. A finished copy puts that right.":                                                                      {Gone: []string{"a", "b", "c"}},
		"The copy of D: is not finished. More files may be missing there. A finished copy puts that right.":                                                                                  {GoneMore: true},
		"The copy of D: is not finished, so 1 file on the new server may be half written: x. It took 6 files off the new server: a, b, c, d, e and 1 more. A finished copy puts that right.": {Files: []string{"x"}, Gone: []string{"a", "b", "c", "d", "e", "f"}},
	} {
		h := h
		if got := halfText(VSPair{Letter: "D", Half: &h}, now); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for want, h := range map[string]VSHalf{"3 files missing": {Gone: []string{"a", "b", "c"}}, "1 file may be half written, 3 files missing": {Files: []string{"x"}, Gone: []string{"a", "b", "c"}}, "Files may be half written": {GoneMore: true}} {
		if got := h.amount(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}

	// Continue: the old server answers again while the question is open.
	said = nil
	cv = ready()
	stop(cv)
	tg = cutOnTarget(t, r, cv, "restart-prepared")
	tg.Live.Info.VolSyncPlan = &VSPlan{Agent: "a1", Job: "j1", Source: "SQL01", Pairs: []VSPair{{Letter: "C", Dest: "C:", State: "ok"}}}
	r.state.Agents[0].Live.Reachable = false
	r.refresh()
	r.openCutForm("a1", "j1")
	if r.cut == nil || !r.cut.carries {
		t.Fatal("no question about continuing")
	}
	r.cut.sync()
	if r.cut == nil || last() != "" {
		t.Fatal("closed too early:", last())
	}
	r.state.Agents[0].Live.Reachable = true
	r.cut.sync()
	if r.cut != nil || last() != "The old server is on again, so the question about continuing the cutover was closed. Nothing was changed." {
		t.Fatal(r.cut != nil, last())
	}
}
