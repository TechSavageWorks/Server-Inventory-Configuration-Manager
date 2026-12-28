package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The return, isolation and native copy forms follow the confirmation
// style in Settings, as the page's cfmField does.
func TestRcNameTickFollowsTheStyle(t *testing.T) {
	old := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = old }()

	ui.ConfirmStyle = "tick"
	f := rcFields{}
	tick := rcNameTick(f, "APP01", "I understand this acts on APP01 now")
	if tick.Hidden || tick.Text != "I understand this acts on APP01 now" || f.str("confirm") != "" {
		t.Fatalf("tick style: hidden %v, text %q, confirm %q", tick.Hidden, tick.Text, f.str("confirm"))
	}
	tick.OnChange(true)
	if f.str("confirm") != "APP01" {
		t.Errorf("a tick sends %q", f.str("confirm"))
	}
	if !rcNameTick(f, "APP01", "x").Checked {
		t.Error("a redraw loses the tick")
	}
	tick.OnChange(false)
	if f.str("confirm") != "" {
		t.Error("a cleared tick still confirms")
	}

	ui.ConfirmStyle = "typed"
	if tick = rcNameTick(rcFields{}, "APP01", "x"); !tick.Typed() || tick.Hidden {
		t.Error("typed style shows no field")
	}
	for _, style := range []string{"prompt", "none"} {
		ui.ConfirmStyle = style
		f = rcFields{}
		if tick = rcNameTick(f, "APP01", "x"); !tick.Hidden || f.str("confirm") != "APP01" {
			t.Errorf("%s: hidden %v, confirm %q", style, tick.Hidden, f.str("confirm"))
		}
	}
}
