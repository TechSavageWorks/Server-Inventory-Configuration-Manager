package screens

import (
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// TestToolsLockWhileAnotherStepRuns: vmLocked and restoreLocked. Every step
// that works on VMs or on this computer waits for the others.
func TestToolsLockWhileAnotherStepRuns(t *testing.T) {
	for _, c := range []struct {
		name, state     string
		vmTools, restor bool
	}{
		{"nothing", `{}`, false, false},
		{"collection", `{"running":true}`, true, true},
		{"restore", `{"restore":{"status":"running"}}`, true, true},
		{"file move", `{"migrate":{"running":true}}`, true, true},
		{"disk conversion", `{"convert":{"running":true}}`, true, true},
		{"VMware step", `{"vmware":{"running":true}}`, true, true},
		{"plan copy", `{"vmware":{"planCopy":{"id":"p1"}}}`, true, true},
		{"no plan copy", `{"vmware":{"planCopy":null}}`, false, false},
	} {
		raw := json.RawMessage(c.state)
		d, r, m := &DiskCopy{}, &Restore{}, &NewMigration{}
		var dst DkState
		var rst RsState
		for _, v := range []any{&dst, &rst, &m.st} {
			if err := json.Unmarshal(raw, v); err != nil {
				t.Fatal(c.name, err)
			}
		}
		d.st, d.runs, r.state = &dst, readRuns(raw), &rst
		var out vcStateOut
		_ = json.Unmarshal(raw, &out)
		cmp := &VmCompare{v: jvParse(out.Vmware), runs: readRuns(raw)}
		var hs struct {
			VMware map[string]any `json:"vmware"`
		}
		_ = json.Unmarshal(raw, &hs)
		h := &HvBuild{vm: hs.VMware, runs: readRuns(raw)}
		for tool, got := range map[string]bool{"disk copy": d.locked(), "new migration": m.locked(), "compare": cmp.locked(), "build": h.locked()} {
			if got != c.vmTools {
				t.Errorf("%s runs: %s locked %v", c.name, tool, got)
			}
		}
		if r.locked() != c.restor {
			t.Errorf("%s runs: restore locked %v", c.name, r.locked())
		}
	}
}

// TestAFadedToolTakesNoClicks is .locked's pointer-events: none.
func TestAFadedToolTakesNoClicks(t *testing.T) {
	on := false
	b := ui.SecondaryButton("Browse", "", nil)
	f := &fadeBox{on: func() bool { return on }}
	f.Children = []ui.Widget{b}
	r := ui.Rect{W: 80, H: 30}
	f.Bounds, b.Base().Bounds = r, r
	p := ui.Point{X: 10, Y: 10}
	if ui.HitTest(f, p) != ui.Widget(b) {
		t.Fatal("an open tool takes the click")
	}
	if on = true; ui.HitTest(f, p) != ui.Widget(f) {
		t.Fatal("a faded tool takes no click")
	}
	if f.free = b; ui.HitTest(f, p) != ui.Widget(b) || ui.HitTest(f, ui.Point{X: 90, Y: 10}) != nil {
		t.Fatal("the log takes its click while the rest is faded")
	}
}
