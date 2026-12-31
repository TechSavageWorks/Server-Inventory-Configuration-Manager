package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Role checks that need an account have its boxes under their step, and what
// is typed there stays while the pane is drawn again.
func TestRoleChecksTakeAnAccount(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v5", Kind: "plan", Plan: "p1", VM: "v5", Method: "Migration plan", Name: "SQL01", State: "cutover", StateText: "Cut over", Percent: -1, Roles: []string{"sql"}})
	api := &acAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	find := func() (g *GuestAutoPanel) {
		ui.Walk(j.body, func(w ui.Widget) bool {
			if x, ok := w.(*GuestAutoPanel); ok {
				g = x
			}
			return true
		})
		return g
	}
	j.list.Selected = "plan:p1|v5"
	j.showPane()
	if find() != nil {
		t.Fatal("asked although the checks ran")
	}
	j.after.GuestAuto = GuestAutoState{}
	j.after.RoleChecks[0].State = "account"
	j.after.RoleChecks[0].Message = "The role checks of SQL01 need an account that is an administrator in SQL01. Enter it here, then use Run the role checks."
	j.showPane()
	g := find()
	if g == nil {
		t.Fatal("no boxes for the account")
	}
	u.Layout()
	if g.pass.Base().Bounds.W < 100 || g.Bounds.H < 100 {
		t.Fatal(g.pass.Base().Bounds, g.Bounds)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "role-account")
	g.user.SetValue(`.\Administrator`)
	g.pass.SetValue("typed")
	j.showPane()
	if find() != g || g.pass.Value != "typed" {
		t.Fatal("what was typed is gone after the pane was drawn again")
	}
	g.use()
	q.drain(func() bool { return g.Held().HasPassword })
	if !j.after.GuestAuto.HasPassword || !strings.Contains(hbTexts(g), "Fix-ups and role checks sign in") {
		t.Error(j.after.GuestAuto, hbTexts(g))
	}
	// Forgotten elsewhere: the boxes come back empty.
	j.after.GuestAuto = GuestAutoState{User: "other"}
	j.showPane()
	if n := find(); n == g || n.pass == nil || n.pass.Value != "" {
		t.Error("the panel still shows an account that is gone")
	}
}

// Eject and copy again changes the whole plan, so it asks in every style
// and names the VM (rule 678).
func TestEjectAlwaysAsks(t *testing.T) {
	was := ui.ConfirmStyle
	ui.ConfirmStyle = "tick"
	defer func() { ui.ConfirmStyle = was }()
	j := NewJobs(&fakeAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	j.ejectAndRetry("p1", "v1", "SQL01", "Wave 1")
	o := u.Overlays()
	if len(o) == 0 {
		t.Fatal("no question")
	}
	if s := textOf(o[len(o)-1].Widget); !strings.Contains(s, "Every VM in plan Wave 1") || !strings.Contains(s, "This changes: SQL01.") {
		t.Error(s)
	}
}
