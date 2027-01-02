package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

func taskNames(r *Replicate) (list []string, del *ui.Task) {
	for _, g := range r.tasks.Groups {
		for _, t := range g.Tasks {
			list = append(list, t.Text)
		}
	}
	for _, t := range r.tasks.Danger {
		if t.Text == "Delete job" {
			del = t
		}
	}
	return
}

// Cancel cutover stands near the top, and Delete job keeps its place and is
// off while a cutover is prepared or runs (rule 746).
func TestNoTaskMovesUnderThePointer(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	if _, del := taskNames(r); del == nil || del.Disabled {
		t.Fatal("no Delete job at rest")
	}
	j.Status.State = "cutting-over"
	r.showPane()
	list, del := taskNames(r)
	if len(list) == 0 || list[0] != "Cancel cutover" {
		t.Errorf("tasks %q", list)
	}
	if del == nil || !del.Disabled || del.Tooltip != "The job is cutting over. Cancel the cutover first." {
		t.Errorf("Delete job: %+v", del)
	}
}

func TestTooLateToCancel(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	j.Spec.ShutdownAfterCutover = false
	if s := r.cancelLateText("a1", "j1", "no cutover is scheduled", false); s != "" {
		t.Errorf("nothing ran: %q", s)
	}
	if s := r.cancelLateText("a1", "j1", "The agent does not answer.", true); s != "" {
		t.Errorf("another error: %q", s)
	}
	if s := r.cancelLateText("a1", "j1", "no cutover is scheduled", true); s != "Too late to cancel: the last copy is done. To go back to it, choose Roll back the move." {
		t.Error(s)
	}
	j.Spec.ShutdownAfterCutover = true
	s := r.cancelLateText("a1", "j1", "Too late to cancel.", true)
	if !strings.Contains(s, "done and the old server is going off. To go back") {
		t.Error(s)
	}
	// The line goes once the job is rolled back, and not before.
	r.note, r.cancelLate = s, &cutSaid{agent: "a1", job: "j1", text: s}
	j.Status.State = "cut-over"
	if r.showPane(); r.note != s {
		t.Error("gone while cut over")
	}
	j.Status.State = "paused"
	if r.showPane(); r.note != "" || r.cancelLate != nil {
		t.Errorf("still says %q", r.note)
	}
}

// A new VM on a Hyper-V host has no Windows of its own to go back to.
func TestRollBackKeepsTheNewVMOff(t *testing.T) {
	w, _, _ := openRb(t, &rbkAPI{state: rbkOff})
	_, j, _ := w.r.job(w.agent, w.job)
	tg := rpTargetForJob(w.r.state, j)
	if tg == nil {
		t.Skip("the fixture has no target")
	}
	if w.r.net.livePlanFor(w.agent, j) != nil {
		t.Fatal("a drive plan")
	}
	tg.Live.Info = &RpTargetInfo{IsHyperV: true}
	w.draw()
	if !strings.HasPrefix(w.startWarn.Text, "Keep the new VM turned off: it starts") {
		t.Error(w.startWarn.Text)
	}
}
