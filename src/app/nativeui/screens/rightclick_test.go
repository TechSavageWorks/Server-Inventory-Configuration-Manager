package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func pressWith(u *ui.UI, b int, p ui.Point) {
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Button: b, Clicks: 1, Pos: p})
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Button: b, Clicks: 1, Pos: p})
}

// TestRightClickOnlyOpensMenus: the right button never presses a link, a
// tick box or a button; in a table it opens the row's menu, in a text box
// Cut, Copy and Paste.
func TestRightClickOnlyOpensMenus(t *testing.T) {
	nativeuitest.LoadIcons(t)
	pressed := 0
	link := ui.NewLinkButton("Open plan", func() { pressed++ })
	row := vmTable([]string{"Name", "Plan"}, [][]any{{"DC1", link}})
	alone := ui.NewLinkButton("Alone", func() { pressed++ })
	field := ui.NewTextField("", nil)
	field.SetValue("192.0.2.10")
	box := ui.VBox(8, row, alone, field)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), box)
	u.Resize(ui.Size{W: 600, H: 200})
	u.Layout()
	middle := func(w ui.Widget) ui.Point {
		b := w.Base().Bounds
		return ui.Point{X: b.X + 6, Y: b.Y + b.H/2}
	}

	pressWith(u, ui.ButtonRight, middle(alone))
	pressWith(u, ui.ButtonMiddle, middle(alone))
	if pressed != 0 || len(u.Overlays()) != 0 {
		t.Fatalf("pressed %d, %d overlays", pressed, len(u.Overlays()))
	}
	pressWith(u, ui.ButtonRight, middle(link))
	_, got := openedMenu(t, u)
	if pressed != 0 || got != "Open plan|-|Copy row" {
		t.Fatalf("pressed %d, menu %q", pressed, got)
	}
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEscape})
	pressWith(u, ui.ButtonLeft, middle(alone))
	if pressed != 1 {
		t.Fatalf("left button pressed %d", pressed)
	}

	pressWith(u, ui.ButtonLeft, middle(field))
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyA, Mods: ui.ModCtrl})
	pressWith(u, ui.ButtonRight, middle(field))
	menu, got := openedMenu(t, u)
	if !strings.HasPrefix(got, "!Undo|!Redo|-|Cut|Copy|") || !strings.HasSuffix(got, "|-|Select all") {
		t.Fatalf("menu %q", got)
	}
	for _, it := range menu.Items {
		if it.Text == "Cut" {
			it.Action()
		}
	}
	if s, _ := u.Ctx.Host.ClipboardText(); field.Value != "" || s != "192.0.2.10" {
		t.Fatalf("cut left %q, clipboard %q", field.Value, s)
	}
}
