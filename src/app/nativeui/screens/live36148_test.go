package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A roll back cut short by closing the application says the server may be
// down (rule 650).
func TestRollBackCutShort(t *testing.T) {
	r := RBRecord{State: "failed", Message: "The application closed while this roll back ran, so this server may be down. What the hosts show now is being read; choose Roll back again to finish it."}
	if !rbUnsure(&r) {
		t.Error("not red")
	}
	r.State = "partial"
	if rbUnsure(&r) {
		t.Error("red though the new VM was read as off")
	}
}

// The window of a second try says that the new VM is off already, and follows
// the record while it is open.
func TestRollBackWindowFollowsTheRecord(t *testing.T) {
	r := RBRecord{ID: "r1", Name: "APP01", State: "partial"}
	r.Source.Name, r.Source.Kind, r.New.Name, r.New.Kind, r.New.Host = "APP01", "hyperv", "APP01", "hyperv", "HV02"
	steps := RBPlannedSteps(r, RBOptions{TurnOff: true, Start: true})
	if steps[0] != "Check that the new VM APP01 is still off on HV02, disconnected and not set to start with the host. It is not deleted." {
		t.Error(steps[0])
	}
	r.New.Kind, r.New.PlatformHost = "platform", "pve01"
	if s := RBPlannedSteps(r, RBOptions{})[0]; s != "Check that the new VM APP01 is still off on pve01." {
		t.Error(s)
	}
	r.New.Kind = "hyperv"
	a := &AfterCutover{}
	other := RBRecord{ID: "r2", Name: "APP02", State: "running"}
	was := r
	was.State = "failed"
	a.Rollback.Records = []RBRecord{was, other}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	w := openRBWindow(rbHost{ctx: &u.Ctx, api: &fakeAPI{}, after: func() *AfterCutover { return a }, confirmStyle: "tick", onUI: func(f func()) { f() }, relayout: func() {}, reload: func() {}, done: func(string) {}}, was)
	if !strings.Contains(w.tick.Text, "APP01 is turned off and the original starts again") {
		t.Error(w.tick.Text)
	}
	w.err.Text = "Another roll back runs."
	now := &AfterCutover{}
	now.Rollback.Records = []RBRecord{r}
	w.news(now)
	if w.err.Text != "" || !strings.Contains(w.tick.Text, "APP01 stays off and the original starts again") {
		t.Errorf("%q %q", w.err.Text, w.tick.Text)
	}
}
