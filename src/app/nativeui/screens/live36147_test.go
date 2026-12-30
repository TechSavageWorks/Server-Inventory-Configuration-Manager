package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A roll back that could not read the new VM is red, offers Roll back again
// and a read of its host, and keeps saying that it reads (rule 648).
func TestRollBackThatDoesNotKnow(t *testing.T) {
	r := RBRecord{ID: "r1", Name: "APP01", State: "failed", Message: "It isn't known whether the new VM is off, because HV02 could not be read. The old VM was not started, so this server may be down.",
		Steps: []RBStep{{State: "failed", Message: "HV02 did not answer."}}}
	r.Source.Name = "APP01"
	if !rbUnsure(&r) || rbUnsure(nil) || rbUnsure(&RBRecord{State: "failed", Message: "Nothing was rolled back"}) {
		t.Fatal("unsure")
	}
	opened, checked := 0, 0
	box := rbUnsureBox(r, false, func() { opened++ }, func() { checked++ })
	findButton(box, againText).OnClick()
	findButton(box, "Check now").OnClick()
	if opened != 1 || checked != 1 || !strings.Contains(hbTexts(box), "This server may be down: the roll back did not finish") || !strings.Contains(hbTexts(box), "HV02 did not answer.") {
		t.Error(opened, checked, hbTexts(box))
	}
	if b := findButton(rbUnsureBox(r, true, nil, nil), "Checking the new VM…"); b == nil || !b.Disabled {
		t.Error("does not say that it reads")
	}
	if tone, head, short := acHead(nil, "Hyper-V", nil, &r); tone != "danger" || short != "Server may be down" || head != "The roll back did not finish: this server may be down." {
		t.Error(tone, head, short)
	}
}

// Going back to the checkpoint of a rolled back VM would delete what was
// written on it, so it isn't offered (rule 649).
func TestCheckpointOfARolledBackVM(t *testing.T) {
	now := time.Now()
	c := Checkpoint{ID: "c1", VM: "APP01", State: "kept", Name: "SIMM before first start", Hold: "Kept with the rolled back VM, together with everything written on it. Migrate again or Delete the new VM removes both."}
	j := &Jobs{Now: time.Now}
	if w := j.tcSlot([]Checkpoint{c}, "APP01", now); w == nil || findButton(w, "Go back to it…") != nil || strings.Contains(hbTexts(w), "Remove now") {
		t.Error("offers to go back", hbTexts(w))
	}
	c.Hold = "Kept until the fix-up passes."
	if w := j.tcSlot([]Checkpoint{c}, "APP01", now); findButton(w, "Go back to it…") == nil {
		t.Error("an ordinary one keeps its button")
	}
}

// Clean up of a new VM that ran names what is lost and asks with a tick even
// when Settings says not to ask (rule 647).
func TestCleanUpOfAVMThatRanAlwaysAsks(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	ui.ConfirmStyle = "none"
	api := &fakeAPI{}
	j := NewJobs(api)
	j.Post = make(uiThread, 64).post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	j.askCleanup(JobRow{Name: "APP01", Plan: "p1", VM: "v1", Leftover: &Leftover{Ours: true, FromCutover: true, CanClean: true, Ran: true, Host: "HV02"}})
	c := j.planConfirmLast
	if len(api.posted()) != 0 || c == nil || c.tick.Hidden || !c.run.Disabled || len(u.Overlays()) == 0 {
		t.Fatalf("cleaned up without asking: posted %v, %+v, hidden %v disabled %v, overlays %d", api.posted(), c, c.tick.Hidden, c.run.Disabled, len(u.Overlays()))
	}
	if !strings.Contains(c.tick.Text, "everything written in the new VM APP01 since it started is lost") {
		t.Error(c.tick.Text)
	}
}
