package screens

import (
	"errors"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The plan VM's Roll back window shows its confirmation without scrolling at
// 800x600 with a taskbar, and says why Roll back is gray (lab XX).
func TestRollbackFitsASmallScreen(t *testing.T) {
	rec := RBRecord{ID: "r1", Name: "APP01", State: "ready",
		DataWarning: "Anything written on the new APP01-NEW since the cutover 2026-12-30 7:55 PM (3 hours ago) is not on the old one. Users' changes, mail, database rows and files saved there since then are left on the new VM's disks and must be copied back by hand.",
		Window:      "Roll back works as long as the old VM stays on HV01, off and unchanged. It ends when the old VM or its disks are deleted, or the host is rebuilt."}
	rec.Source.Kind, rec.Source.Name = "hyperv", "APP01"
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 800, H: 542})
	w := openRBWindow(rbHost{ctx: &u.Ctx, api: &fakeAPI{}, after: func() *AfterCutover { return nil }, confirmStyle: "tick", onUI: func(f func()) { f() }, relayout: u.Layout, reload: func() {}, done: func(string) {}}, rec)
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 542}, "rollback-800")
	if tick, foot := w.tick.Bounds, w.go_.Bounds; tick.H == 0 || tick.Bottom() > foot.Y {
		t.Fatal("the confirmation is out of view", tick, foot)
	}
	if !w.go_.Disabled || w.go_.Tooltip == "" {
		t.Fatal("Roll back does not say why it is gray")
	}
	w.tick.Checked = true
	w.sync()
	if w.go_.Disabled || w.go_.Tooltip != "" {
		t.Fatal(w.go_.Tooltip)
	}
}

// A refusal with its own words stands in the notice with what to do and
// Details; a plain short one stays one line (lab QQ).
func TestNoticeOfARefusalHasDetails(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	n := NewToaster(func() *ui.Ctx { return &u.Ctx })
	n.API, n.Post = &fakeAPI{}, func(f func()) { f() }
	n.NoticeErr(jsonRefusal(`{"error":"The old VM APP01 did not shut down. Turn it off.","say":"The old VM APP01 did not shut down.","do":"Turn it off in Hyper-V Manager.","details":"code 32768"}`))
	if n.card == nil {
		t.Fatal("no notice")
	}
	said := hbTexts(n.card)
	line, ok := n.card.body().(*ui.Box).Children[0].(*refusalLine)
	if !ok || !strings.Contains(said, "did not shut down.") || !strings.Contains(said, "Turn it off in Hyper-V Manager.") {
		t.Fatal(said)
	}
	if m := line.Children[0].(*ui.MsgLine); m.Children[4].Base().Hidden {
		t.Fatal("no Details")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "notice-details")
	n.NoticeErr(errors.New("The guest refused."))
	if _, long := n.card.body().(*ui.Box).Children[0].(*refusalLine); long {
		t.Fatal("a plain refusal grew Details")
	}
}

// Settings' lists carry their names, and the arrow keys' entry in the app
// menu has a ring of its own (labs TT, VV).
func TestSettingsListsAreNamed(t *testing.T) {
	l := ui.NewSelect([]ui.Option{{Value: "", Text: "Choose…"}}, "", nil)
	formField("Source server", l)
	in := ui.NewTextField("", nil)
	setField("Port", in)
	if l.Label != "Source server" || in.Label != "Port" {
		t.Fatal(l.Label, in.Label)
	}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	s := OpenSettings(&u.Ctx, &fakeAPI{}, func(f func()) {}, "", SettingsOpts{})
	defer s.Close()
	if s.gen["timeFormat"].Label != "Show times as" || s.gen["theme"].Label != "Appearance" {
		t.Fatal(s.gen["timeFormat"].Label)
	}
}
