package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A moved VM that is in no plan any more says how its roll back ended, with
// Roll back again (rule 652).
func TestMovedVMWithoutPlanRollBack(t *testing.T) {
	rec := RBRecord{ID: "r7", Name: "DESK07", State: "failed", Finished: "2026-12-30T09:00:00Z", Message: "The application closed while this roll back ran, so this server may be down."}
	rec.New.ID, rec.New.Name, rec.New.Host = "id-7", "DESK07", "HV02"
	show := func(state, message, rowState, text string) (*Jobs, JobRow, string) {
		j := NewJobs(&fakeAPI{})
		rec.State, rec.Message = state, message
		j.after = &AfterCutover{}
		j.after.Rollback.Records = []RBRecord{rec}
		r := JobRow{Key: "vm:r7", Kind: "vm", Name: "DESK07", State: rowState, StateText: text, boxActs: true}
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		j.SetState(&JobsState{Rows: []JobRow{r}})
		r = j.byKey[r.Key]
		r.boxActs = true
		return j, r, hbTexts(ui.VBox(0, j.reasonLines(r)...))
	}
	j, r, said := show("failed", rec.Message, "cutover", "Cut over")
	hint, tone := RowHint(r)
	fix, run := j.rowFix(r)
	if hint != "Server may be down" || tone != "bad" || fix != againText || run == nil || HowText(r) != "Already moved" || !strings.Contains(said, "This server may be down") {
		t.Fatal(hint, tone, fix, HowText(r), said)
	}
	if l := j.withWaiting(r, nil); len(l) != 1 || l[0].Text != againText || !l[0].strong {
		t.Fatal(l)
	}
	labels := func() string {
		var out []string
		for _, p := range j.vmTasks(r) {
			out = append(out, p.Text)
		}
		return strings.Join(out, "|")
	}
	if got := labels(); !strings.Contains(got, "New VM console|Log|"+againText) {
		t.Fatal(got)
	}
	// A plan VM's row has the button too.
	r.Kind = "plan"
	if fix, run = j.acFix(r); fix != againText || run == nil {
		t.Fatal(fix)
	}
	j, r, said = show("partial", "The new VM is off, but the old VM was not started.", "rolledback", halfBackText)
	fix, _ = j.rowFix(r)
	if hint, _ = RowHint(r); hint != bothOffText || fix != againText || HowText(r) != "Already moved" || !strings.Contains(said, "Partly rolled back") || !strings.Contains(said, "on HV02. Nothing is lost.") {
		t.Fatal(hint, fix, HowText(r), said)
	}
	j, r, said = show("failed", "Nothing was rolled back: the new VM runs.", "cutover", "Cut over")
	fix, _ = j.rowFix(r)
	if hint, _ = RowHint(r); hint == "Server may be down" || fix != "" || !strings.Contains(said, ": Nothing was rolled back: the new VM runs.") {
		t.Fatal(hint, fix, said)
	}
	// Nothing to turn off when the new VM is off already.
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	for state, want := range map[string]bool{"partial": false, "ready": true} {
		rec.State = state
		w := openRBWindow(rbHost{ctx: &u.Ctx, api: &fakeAPI{}, after: func() *AfterCutover { return &AfterCutover{} }, confirmStyle: "tick", onUI: func(f func()) { f() }, relayout: func() {}, reload: func() {}, done: func(string) {}}, rec)
		if got := !w.turnOff.Hidden; got != want {
			t.Error(state, got)
		}
		// It follows what is read while the window is open.
		now := rec
		now.State = map[string]string{"partial": "ready", "ready": "partial"}[state]
		var a AfterCutover
		a.Rollback.Records = []RBRecord{now}
		w.news(&a)
		if head := "will be shut down"; w.turnOff.Hidden != want || strings.Contains(w.head.Text, head) == want || strings.HasPrefix(w.about.Text, "Checks that the new VM is still off") != want {
			t.Error(state, "to", now.State, w.head.Text, w.about.Text)
		}
	}
}

// A failed step's error runs on, without the blank lines PowerShell left in it.
func TestRollBackStepRunsOn(t *testing.T) {
	v := NewRollback(&fakeAPI{})
	r := RBRecord{ID: "r1", Name: "APP01", State: "failed", Message: "Stopped.\r\n\r\nTry again.", Steps: []RBStep{{Title: "Start.", State: "failed", Message: "HV01 refused.\r\n\r\nAccess denied."}}}
	v.byID = map[string]RBRecord{"r1": r}
	v.pick("r1", false)
	said := hbTexts(ui.VBox(0, v.body.Children...))
	if !strings.Contains(said, "Start: HV01 refused. Access denied.") || !strings.Contains(said, "Stopped. Try again.") {
		t.Fatal(said)
	}
}
