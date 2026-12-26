package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestAppMenu(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	jobs := NewJobs(&fakeAPI{})
	area, went := "migration", ""
	m := &AppMenu{
		Area:   func() string { return area },
		Screen: func() ui.Widget { return jobs },
		Go:     func(a, tool string) { area, went = a, a+"/"+tool },
	}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	groups := m.Groups(&u.Ctx)
	if len(groups) != 4 || groups[0].Title != "File" || groups[3].Title != "Help" {
		t.Fatal(groups)
	}
	find := func(id string) AppMenuItem {
		for _, g := range m.Groups(&u.Ctx) {
			for _, it := range g.Items {
				if it.ID == id {
					return it
				}
			}
		}
		t.Fatal("no", id)
		return AppMenuItem{}
	}
	if it := find("mbViewMigration"); !it.Checked || it.Kbd != "Alt+2" {
		t.Fatal(it)
	}
	// Jobs refreshes; no console is open; Settings is not native yet.
	if it := find("mbRefresh"); it.Disabled {
		t.Fatal("refresh off on Jobs")
	}
	if it := find("mbConsoles"); !it.Disabled || it.Why == "" {
		t.Fatal(it)
	}
	if it := find("helpSettings"); !it.Disabled || it.Why != notNativeYet {
		t.Fatal(it)
	}
	find("mbNewMigration").Action()
	if went != "migration/wizard" {
		t.Fatal(went)
	}
	// Alt+3 shows Reports.
	if !m.Shortcut(&u.Ctx, &ui.Event{Kind: ui.KeyDown, Key: ui.Key('3'), Mods: ui.ModAlt}) || area != "report" {
		t.Fatal(area)
	}
	area = "discovery"
	closeMenu := m.Open(&u.Ctx, ui.Rect{X: 1289, Y: 7, W: 65, H: 26})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "app-menu")
	closeMenu()
	u.Resize(ui.Size{W: 800, H: 600})
	m.Open(&u.Ctx, ui.Rect{X: 723, Y: 7, W: 65, H: 26})
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "app-menu-800")
}

func TestThisRole(t *testing.T) {
	var in roleInputs
	in.Computer = "HV01"
	if text, _, _ := ThisRole(in, false); text != "" {
		t.Fatal("nothing set up shows no chip off Replicate", text)
	}
	if text, title, tone := ThisRole(in, true); text != "HV01 · This computer" || tone != "idle" || title == "" {
		t.Fatal(text, tone)
	}
	in.Manages = true
	if text, _, tone := ThisRole(in, false); text != "HV01 · Admin console" || tone != "console" {
		t.Fatal(text, tone)
	}
	in.Here.Installed = true
	text, title, tone := ThisRole(in, false)
	if text != "HV01 · Source agent" || tone != "warn" || title != "Source agent: this server is being moved and sends its disks to a paired Target service. The agent service is not running. Click to change or set up this computer’s role." {
		t.Fatal(text, tone, title)
	}
	in.Here.Running, in.LocalRunning = true, true
	if text, _, tone := ThisRole(in, false); text != "HV01 · Source & target" || tone != "both" {
		t.Fatal(text, tone)
	}
}
