package nativeui_test

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func accFind(v *ui.AccView, role ui.AccRole, name string) *ui.AccNode {
	for _, n := range v.By {
		if n.Role == role && n.Name == name {
			return n
		}
	}
	return nil
}

func TestAScreenReaderFindsNamesStatesAndActions(t *testing.T) {
	pressed := 0
	field := ui.NewTextField("", nil)
	secret := ui.NewTextField("Password", nil)
	secret.Password = true
	secret.SetValue("not to be read")
	off := ui.SecondaryButton("Stop", "", func() { t.Error("a button that is off ran") })
	off.Disabled = true
	tick := ui.NewCheckbox("Keep a copy", false, nil)
	list := ui.NewList([]*ui.ListColumn{
		{Key: "n", Title: "Server", Width: 200, Text: func(k string) string { return k }},
		{Key: "s", Title: "State", Width: 100, Text: func(string) string { return "Ready" }, Paint: func(x *ui.Ctx, c ui.Canvas, _ string, r ui.Rect) {
			c.Text(x.Theme.SansFont(11, 400), x.Theme.Text, r.X, r.Y, "Copy")
		}},
	}, func() []string { return []string{"APP01", "APP02"} })
	list.FixedH = 150
	root := ui.VBox(8, ui.Text("Server name", 12, 400, ui.ToneText), field, secret, ui.SecondaryButton("Read", "", func() { pressed++ }), off, tick, list)
	host := nativeuitest.NewHost()
	u := ui.NewUI(ui.ThemeNamed("light"), host, root)
	u.Resize(ui.Size{W: 500, H: 500})
	v := nativeuitest.Read(u)

	name := accFind(v, ui.AccEdit, "Server name")
	if name == nil {
		t.Fatal("the field is not named by the words over it")
	}
	name.Set("APP09")
	if field.Value != "APP09" {
		t.Errorf("filled in %q", field.Value)
	}
	for _, n := range v.By {
		if strings.Contains(n.Name+n.Value+n.Help, "not to be read") {
			t.Errorf("the password is read out: %+v", n)
		}
	}
	if n := accFind(v, ui.AccEdit, "Password"); n == nil || !n.Password {
		t.Errorf("password field: %+v", n)
	}
	accFind(v, ui.AccButton, "Read").Act()
	if pressed != 1 {
		t.Errorf("Read ran %d times", pressed)
	}
	if n := accFind(v, ui.AccButton, "Stop"); !n.Disabled {
		t.Error("Stop does not say it is off")
	}
	accFind(v, ui.AccCheck, "Keep a copy").Act()
	if !tick.Checked {
		t.Error("the box was not ticked")
	}
	row := accFind(v, ui.AccRow, "APP02, State: Ready")
	if row == nil {
		t.Fatalf("no row for APP02: %v", v.By)
	}
	row.Pick()
	v = nativeuitest.Read(u)
	if list.Selected != "APP02" || v.Focus == nil || v.Focus.Name != row.Name || v.Focus.Key != row.Key {
		t.Errorf("picked %q, focus %+v", list.Selected, v.Focus)
	}
	if n := accFind(v, ui.AccCheck, "Keep a copy"); n.Tick != ui.AccOn {
		t.Error("the tick is not read")
	}
}

// Under a window nothing of the page is read, and the window has its name.
func TestAScreenReaderStaysInTheOpenWindow(t *testing.T) {
	u := ui.NewUI(ui.ThemeNamed("light"), nativeuitest.NewHost(), ui.VBox(0, ui.SecondaryButton("Under", "", nil)))
	u.Resize(ui.Size{W: 900, H: 700})
	before := u.AccMark()
	ui.NewDialog("Sign in", ui.Text("Who are you?", 12, 400, ui.ToneText), ui.SecondaryButton("Next", "", nil)).Show(&u.Ctx)
	v := nativeuitest.Read(u)
	if u.AccMark() == before {
		t.Error("the window opened unnoticed")
	}
	if accFind(v, ui.AccButton, "Under") != nil || accFind(v, ui.AccWindow, "Sign in") == nil || accFind(v, ui.AccText, "Who are you?") == nil {
		t.Errorf("read %v", v.By)
	}
}

// Cards that are buttons are Tab stops of their own, read with their title
// and text, and an arrow key starts none of them (lab SS).
func TestCardsAreReadAndPressedOneByOne(t *testing.T) {
	picked := []int{}
	g := ui.NewChoiceGrid(&ui.Choice{Title: "Full Windows server", Desc: "Move Windows."}, &ui.Choice{Title: "Not here", Desc: "Off.", Disabled: true}, &ui.Choice{Title: "Files and folders", Desc: "Sync folders."})
	g.OnPick = func(i int) { picked = append(picked, i) }
	u := ui.NewUI(ui.ThemeNamed("light"), nativeuitest.NewHost(), ui.VBox(8, g, ui.SecondaryButton("Next", "", func() {})))
	u.Resize(ui.Size{W: 700, H: 400})
	key := func(k ui.Key) { u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: k}) }
	on := func(want string) {
		t.Helper()
		if v := nativeuitest.Read(u); v.Focus == nil || v.Focus.Name != want {
			t.Fatalf("read %+v, want %q", v.Focus, want)
		}
	}
	key(ui.KeyTab)
	on("Full Windows server. Move Windows.")
	key(ui.KeyArrowRight)
	on("Full Windows server. Move Windows.")
	if len(picked) != 0 {
		t.Fatal("an arrow key pressed a card", picked)
	}
	key(ui.KeyTab)
	on("Files and folders. Sync folders.")
	key(ui.KeyEnter)
	if len(picked) != 1 || picked[0] != 2 {
		t.Fatal(picked)
	}
	key(ui.KeyTab)
	on("Next")
	// Radio cards stay one stop whose arrows pick.
	g.Radio, g.Selected = true, -1
	u.SetFocus(g)
	on("Full Windows server. Move Windows.")
	key(ui.KeyArrowRight)
	if g.Selected != 2 {
		t.Fatal(g.Selected)
	}
}

// A list whose first entry asks to choose is named by the words over it
// (lab TT).
func TestAChooseListKeepsItsLabel(t *testing.T) {
	s := ui.NewSelect([]ui.Option{{Value: "", Text: "Choose…"}, {Value: "a", Text: "APP01"}}, "", nil)
	u := ui.NewUI(ui.ThemeNamed("light"), nativeuitest.NewHost(), ui.VBox(4, ui.Text("Source server", 12, 400, ui.ToneText), s))
	u.Resize(ui.Size{W: 400, H: 200})
	if accFind(nativeuitest.Read(u), ui.AccCombo, "Source server") == nil {
		t.Fatal("the list is not named by its label")
	}
}
