package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

func TestTypedConfirmHelpers(t *testing.T) {
	if bodyExpected(map[string]any{"confirm": "1"}) != "" || bodyExpected(map[string]any{"confirm": true}) != "" {
		t.Fatal("non-name confirm treated as a name")
	}
	if bodyExpected(map[string]any{"typed": "Job A"}) != "Job A" || bodyExpected(map[string]any{"confirm": "Plan B"}) != "Plan B" {
		t.Fatal("name not found")
	}
	if countLabel(3, "servers") != "Type 3 (the number of servers) to confirm" {
		t.Fatal(countLabel(3, "servers"))
	}
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	noteConfirmStyle("typed")
	tk := typedAs(ui.NewConfirmTick("I understand", nil), "Plan B", "")
	if !tk.Typed() {
		t.Fatal("typed style not followed")
	}
	noteConfirmStyle("weird")
	if ui.ConfirmStyle != "tick" || tk.Typed() {
		t.Fatal("unknown style is not tick")
	}
}
