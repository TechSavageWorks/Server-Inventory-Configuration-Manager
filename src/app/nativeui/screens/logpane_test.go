package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A log can be selected, copied whole and saved, and says so.
func TestLogPaneTools(t *testing.T) {
	api := &fakeAPI{}
	host := nativeuitest.NewHost()
	x := &ui.Ctx{Theme: ui.Light, Host: host}
	p := newLogPane("Move log", api, func() *ui.Ctx { return x }, func(fn func()) { fn() })
	u := ui.NewUI(ui.Light, host, p.box)
	p.set(nil)
	u.Resize(ui.Size{W: 500, H: 300})
	p.copyAll()
	if p.say.Text != "Nothing to copy yet." {
		t.Fatal(p.say.Text)
	}
	p.set([]string{"09:00 [OK] copied", "09:01 [WARN] slow", "09:02 [ERROR] stopped"})
	p.copyAll()
	if p.say.Text != "Copied 3 lines." || !strings.Contains(host.Clip, "[ERROR] stopped") {
		t.Fatal(p.say.Text)
	}
	if !p.text.Focusable {
		t.Fatal("the log can't be selected")
	}
	for line, want := range map[string]ui.Color{"[OK] a": logGoodInk, "[WARN] a": logWarnInk, "[error] a": logErrorInk, "a": {}} {
		if got := logLineInk(line); got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
}
