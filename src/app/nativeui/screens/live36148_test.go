package screens

import (
	"errors"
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
	w.err.Show(errors.New("Another roll back runs."))
	now := &AfterCutover{}
	now.Rollback.Records = []RBRecord{r}
	w.news(now)
	if !w.err.Hidden || !strings.Contains(w.tick.Text, "APP01 stays off and the original starts again") {
		t.Errorf("%v %q", hbTexts(w.err), w.tick.Text)
	}
}

// A refused sign-in stands in the notice in plain words with its fix, not as
// the whole Windows error.
func TestNoticeExplainsARefusedSignIn(t *testing.T) {
	long := "The new VM still can't be read: [192.0.2.9] Connecting to remote server 192.0.2.9 failed with the following error message : The WinRM client cannot process the request. If the authentication scheme is different from Kerberos, or if the client computer is not joined to a domain, then HTTPS transport must be used or the destination machine must be added to the TrustedHosts configuration setting."
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 800, H: 560})
	tt := NewToaster(func() *ui.Ctx { return &u.Ctx })
	tt.API, tt.Post = &fakeAPI{}, func(f func()) { f() }
	tt.Notice(long, true)
	got := hbTexts(tt.card)
	if !strings.Contains(got, "This computer cannot sign in to 192.0.2.9 yet.") || strings.Contains(got, "Kerberos") || findButton(tt.card, "Allow the sign-in to 192.0.2.9…") == nil {
		t.Error(got)
	}
	if b := findButton(tt.card, "Allow the sign-in to 192.0.2.9…"); b != nil && b.Bounds.Right() > tt.card.Bounds.Right() {
		t.Error("the button passes the notice's edge", b.Bounds, tt.card.Bounds)
	}
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 560}, "toastfix")
	u.Resize(ui.Size{W: 1366, H: 560})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 560}, "toastfixwide")
	tt.Notice("Pick a server first.", true)
	if got := hbTexts(tt.card); !strings.Contains(got, "Pick a server first.") {
		t.Error("a short one stands as it is:", got)
	}
}

// Roll back's tasks for a roll back that did not finish.
func TestUnfinishedRollBackTasks(t *testing.T) {
	v := NewRollback(&fakeAPI{})
	r := RBRecord{ID: "r1", Name: "APP01", State: "failed", Message: "It isn't known whether the new VM is off, because HV02 could not be read. The old VM was not started, so this server may be down."}
	v.after = &AfterCutover{}
	v.after.Rollback.Records = []RBRecord{r}
	v.byID = map[string]RBRecord{"r1": r}
	v.pick("r1", false)
	if findButton(v.pane, againText) == nil || findButton(v.pane, "Roll back…") != nil {
		t.Error("the main task")
	}
	if text, _ := v.rbHint(r); text != "It isn't known whether the new VM is off, because HV02 could not be read." {
		t.Error(text)
	}
}
