package nativeui

import (
	"math"
	"testing"
)

// The page's msgLine in the details pane: say at 514.2, do at 534.8, the
// fix button at 555.5 (28 high), Details at 592.8; Details opens a fold
// drawer at 766,40 600x704 that Close and Escape shut.
func TestMsgLineMatchesThePage(t *testing.T) {
	m := NewMsgLine(UserMsg{Say: "The fix-up could not reach DC01.", Do: "Connect the Hyper-V host that runs it, then try again.", Fix: "Connect HV02", Details: "WinRM cannot complete the operation. 0x80338012"})
	var ran int
	m.OnFix = func(done func(string)) { ran++; done("HV02 did not answer.") }
	root := VBox(0, m)
	root.Style.Padding = Insets{Top: 514.2, Left: 64}
	root.Align = AlignStart
	u, _ := newTestUI(root)
	u.Resize(Size{1366, 768})
	y0 := m.say.Bounds.Y
	if !near(y0, 514.2) || math.Abs(m.do.Bounds.Y-534.8) > 1.5 || math.Abs(m.fix.Bounds.Y-555.5) > 2 || m.fix.Bounds.H != 28 {
		t.Fatalf("say %v do %v fix %v", m.say.Bounds, m.do.Bounds, m.fix.Bounds)
	}
	click := func(p Point) {
		u.Dispatch(&Event{Kind: MouseMove, Pos: p})
		u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft})
		u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	}
	click(Point{m.fix.Bounds.X + 5, m.fix.Bounds.Y + 5})
	u.Layout()
	if ran != 1 || m.result.Hidden || m.result.Text != "HV02 did not answer." || m.fix.Disabled {
		t.Fatalf("fix ran %d, result %q hidden %v", ran, m.result.Text, m.result.Hidden)
	}
	was := Motion
	Motion = &MotionPolicy{Setting: "off"}
	defer func() { Motion = was }()
	link := m.Children[4]
	click(Point{link.Base().Bounds.X + 3, link.Base().Bounds.Y + 3})
	if len(u.overlays) != 1 {
		t.Fatal("Details did not open a drawer")
	}
	d := u.overlays[0].Widget.(*Drawer)
	if d.Bounds != (Rect{766, 40, 600, 704}) || u.overlays[0].Modal {
		t.Fatalf("fold drawer %v modal %v", d.Bounds, u.overlays[0].Modal)
	}
	click(Point{d.close.Bounds.X + 3, d.close.Bounds.Y + 3})
	if len(u.overlays) != 0 {
		t.Fatal("Close did not close the drawer")
	}
}

func TestConfirmTickAndCheckNow(t *testing.T) {
	go1 := PrimaryButton("Cut over", nil)
	go1.Disabled = true
	tick := NewConfirmTick("I understand what this changes", func(on bool) { go1.Disabled = !on })
	cn := CheckNowButton(nil)
	u, _ := newTestUI(VBox(8, tick, go1, cn))
	u.Resize(Size{600, 300})
	p := Point{tick.Bounds.X + 4, tick.Bounds.Y + 6}
	u.Dispatch(&Event{Kind: MouseMove, Pos: p})
	u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft})
	u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	if !tick.Checked || go1.Disabled {
		t.Fatal("ticking did not enable the action")
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeySpace})
	if tick.Checked || !go1.Disabled {
		t.Fatal("Space did not untick")
	}
	if cn.Text != "Check now" || cn.Tooltip == "" {
		t.Fatal("Check now button")
	}
}

func TestConfirmTickTyped(t *testing.T) {
	was := ConfirmStyle
	defer func() { ConfirmStyle = was }()
	got := false
	tk := NewConfirmTick("I understand APP01 is deleted", func(on bool) { got = on })
	tk.Expected, tk.TypedLabel = "APP01", "Type the plan name to confirm"
	ConfirmStyle = "typed"
	tk.syncTyped()
	if !tk.Typed() || tk.Checked || len(tk.Children) != 1 {
		t.Fatal("typed field not shown")
	}
	tk.field.OnChange("APP01")
	tk.field.Value = "APP01"
	if !tk.Checked || !got || tk.Value() != "APP01" {
		t.Fatal("typing the name does not confirm")
	}
	// The screen takes the tick away after the action: the field clears.
	tk.Checked = false
	tk.syncTyped()
	if tk.TypedValue() != "" || tk.Checked {
		t.Fatal("field kept after the action")
	}
	ConfirmStyle = "tick"
	tk.syncTyped()
	if tk.Typed() || len(tk.Children) != 0 || !tk.Focusable {
		t.Fatal("tick style still typed")
	}
}

func TestConfirmTickTypedRebuilt(t *testing.T) {
	was := ConfirmStyle
	defer func() { ConfirmStyle = was }()
	ConfirmStyle = "typed"
	// A screen that rebuilds a confirmed tick keeps it confirmed.
	tk := NewConfirmTick("I understand", nil)
	tk.Expected, tk.Checked = "Wave 1", true
	tk.syncTyped()
	if !tk.Checked || tk.TypedValue() != "Wave 1" {
		t.Fatal("rebuilt confirmation lost")
	}
	// cfmSame: trimmed and case-insensitive.
	tk2 := NewConfirmTick("I understand", nil)
	tk2.Expected = "APP01"
	tk2.syncTyped()
	tk2.field.SetValue(" app01 ")
	tk2.field.OnChange(" app01 ")
	if !tk2.Checked {
		t.Fatal("case or spaces refused")
	}
}
