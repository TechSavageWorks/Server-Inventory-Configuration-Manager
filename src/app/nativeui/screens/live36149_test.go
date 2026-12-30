package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The checkpoint of a VM whose roll back did not finish is left alone as soon
// as the roll back says so, not only once the next sweep wrote its reason.
func TestUnfinishedRollBackLeavesTheCheckpointAlone(t *testing.T) {
	cp := Checkpoint{ID: "c1", VM: "DESK07", State: "kept", Hold: "The fix-up failed"}
	unsure := halfRecord("failed")
	unsure.Rollback.Records[0].Message = "The application closed while this roll back ran, so this server may be down."
	for _, x := range []struct {
		a    *AfterCutover
		want bool
	}{{halfRecord("partial"), true}, {unsure, true}, {halfRecord("ready"), false}, {&AfterCutover{}, false}, {nil, false}} {
		if got := x.a.tcOfRolledBack(cp); got != x.want {
			t.Error(got, "want", x.want, x.a)
		}
		j := &Jobs{Now: time.Now, after: x.a}
		if back := findButton(j.tcSlot([]Checkpoint{cp}, "DESK07", time.Now()), "Go back to it…"); (back == nil) != x.want {
			t.Error("Go back offered:", back != nil)
		}
	}
	j := &Jobs{after: unsure}
	if findButton(j.rbSlot("DESK07"), againText) == nil {
		t.Error("Roll back again is not beside the time")
	}
}

// While the server may be down, Roll back again is the main task and nothing
// is offered on the new VM.
func TestServerMayBeDownHasOneMainTask(t *testing.T) {
	row := JobRow{Key: "plan:p1|v7", Kind: "plan", Plan: "p1", VM: "v7", Method: "Migration plan", Name: "DESK07", State: "cutover", Percent: -1, LagSeconds: -1}
	j := NewJobs(&halfAPI{fakeAPI{rows: append(sampleRows(), row)}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return j.plansMore != nil })
	if j.plansMore == nil {
		t.Fatal("no plans")
	}
	v := &j.plansMore.Plans[0].VMs[0]
	v.RolledBack, v.State = nil, "done"
	j.after = halfRecord("failed")
	j.after.Rollback.Records[0].Message = "It isn't known whether the new VM is off, because HV02 could not be read."
	r := j.byKey[row.Key]
	other := &ui.Task{Text: "Roll back…"}
	list := j.withWaiting(r, []paneTask{{Task: other, group: "More"}, {Task: &ui.Task{Text: "Log"}, group: "More"}})
	if len(list) != 2 || list[0].Text != againText || !list[0].strong {
		t.Errorf("%+v", list)
	}
	c := &acCtx{j: j, name: "DESK07"}
	if !c.offersNothing() {
		t.Error("the new VM still offers steps")
	}
}

func TestCleanUpNamesOnlyAWayThatIsThere(t *testing.T) {
	lo := Leftover{Ran: true, FromCutover: true}
	paras, _ := CleanupText("APP01", lo)
	if s := strings.Join(paras, " "); !strings.Contains(s, "If you need any of it, copy it out of the VM first.") || strings.Contains(s, "use this VM") {
		t.Error(s)
	}
	lo.Adoptable = true
	paras, _ = CleanupText("APP01", lo)
	if s := strings.Join(paras, " "); !strings.Contains(s, "To keep it, use this VM and finish the cutover instead.") {
		t.Error(s)
	}
}

// A finished step is green, one left out or done by hand amber.
func TestRollBackStepColors(t *testing.T) {
	v := NewRollback(&fakeAPI{})
	r := RBRecord{ID: "r1", Name: "APP01", State: "partial", Message: "Stopped.", Steps: []RBStep{{Title: "Turn off", State: "ok"}, {Title: "Start", State: "failed"}, {Title: "Rename", State: "skipped"}}}
	v.byID = map[string]RBRecord{"r1": r}
	v.pick("r1", false)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(6, v.body.Children...))
	u.Resize(ui.Size{W: 1366, H: 768})
	got := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
	for _, ink := range []string{"(29,107,67,", "(140,38,38,", "(122,90,18,"} {
		if !strings.Contains(got, ink) {
			t.Error("no", ink)
		}
	}
}
