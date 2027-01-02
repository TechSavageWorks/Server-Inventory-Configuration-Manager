package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// "The cutover was asked for" ends with the cutover, a later line stays, and
// Tasks keeps no empty place on a job that is cut over (rule 509).
func TestAskedForLineEndsWithTheCutover(t *testing.T) {
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	st := &r.state.Agents[0].Live.Jobs[0].Status
	r.list.Selected = "j|a1|j1"
	ask := func(note string) {
		r.note = note
		r.cutSaid = &cutSaid{agent: "a1", job: "j1", text: "The cutover was asked for."}
	}
	show := func(state string) string {
		st.State = state
		r.showPane()
		return r.note
	}
	ask("The cutover was asked for.")
	if show("idle") == "" || r.tasks.Flow {
		t.Fatal("the line went away before the cutover began")
	}
	if show("cutting-over") == "" {
		t.Fatal("the line went away while the cutover runs")
	}
	if got := show("cut-over"); got != "" || !r.tasks.Flow {
		t.Fatalf("after the cutover: %q, no empty place %v", got, r.tasks.Flow)
	}
	// A cutover that failed or was canceled ends the line too.
	ask("The cutover was asked for.")
	show("cutting-over")
	if got := show("error"); got != "" {
		t.Fatal(got)
	}
	ask("Alerts cleared.")
	if got := show("cut-over"); got != "Alerts cleared." {
		t.Fatalf("a later line went away: %q", got)
	}
}

func TestRollbackStepThreeNeedsEveryServiceRunning(t *testing.T) {
	st := &LmState{Services: []string{"Writer", "Spooler"}, ServiceStates: map[string]string{"Writer": "running", "Spooler": "stopped"}}
	if lmAllRunning(st) {
		t.Fatal("a stopped service counts as done")
	}
	st.ServiceStates["Spooler"] = "Running"
	if !lmAllRunning(st) || !lmAllRunning(&LmState{}) {
		t.Fatal("services that all run must be done")
	}
	delete(st.ServiceStates, "Spooler")
	if lmAllRunning(st) {
		t.Fatal("an unknown service counts as done")
	}
}
