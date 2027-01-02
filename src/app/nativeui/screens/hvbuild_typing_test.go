package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The field being typed in keeps the focus, the cursor and the text when the
// form is drawn anew and when a save answers (rule 716).
func TestHvBuildTypingKept(t *testing.T) {
	h, api, u, q := newHbTest(t, `"serial":2,"revision":"r1","plan":`+hbPlanJSON+`,`+hbFactsJSON+`,"user":""`)
	h.page = 1
	h.renderEditor()
	u.Layout()
	find := func(val string) *ui.TextField {
		var got *ui.TextField
		ui.Walk(h.editor, func(w ui.Widget) bool {
			if f, ok := w.(*ui.TextField); ok && f.Value == val && got == nil {
				got = f
			}
			return true
		})
		return got
	}
	typeIn := func(s string) {
		for _, r := range s {
			u.Dispatch(&ui.Event{Kind: ui.Char, Rune: r})
		}
	}
	f := find("HV02.example.com")
	if f == nil {
		t.Fatal("no name field")
	}
	u.SetFocus(f)
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyHome})
	typeIn("AB")
	h.renderEditor()
	u.Layout()
	n := find("ABHV02.example.com")
	if n == nil || n == f || u.Focus() != ui.Widget(n) {
		t.Fatalf("focus lost on a redraw: %T", u.Focus())
	}
	typeIn("C")
	if n.Value != "ABCHV02.example.com" {
		t.Fatalf("cursor lost: %q", n.Value)
	}
	// A save answers after more was typed: the newer text stays, unsaved.
	api.reply["/api/hvbuild/save"] = `{"ok":true,"plan":` + hbPlanJSON + `}`
	h.doSave(nil)
	typeIn("D")
	q.drain(func() bool { return !h.busy })
	u.Layout()
	if got := hbStr(hbMaps(h.plan, "nodes")[1], "name"); got != "ABCDHV02.example.com" || !h.dirty {
		t.Fatalf("typed text lost when the save answered: %q dirty %v", got, h.dirty)
	}
	typeIn("E")
	if got := hbStr(hbMaps(h.plan, "nodes")[1], "name"); got != "ABCDEHV02.example.com" {
		t.Fatalf("cursor lost when the save answered: %q", got)
	}
	// Nothing typed during the save: the saved plan is taken, without a
	// waiting change turning it into an unsaved one.
	raw, _ := json.Marshal(h.plan)
	api.reply["/api/hvbuild/save"] = `{"ok":true,"plan":` + strings.Replace(string(raw), "ABCDEHV02", "HV02", 1) + `}`
	h.doSave(nil)
	q.drain(func() bool { return !h.busy })
	u.Layout()
	if h.dirty || hbStr(hbMaps(h.plan, "nodes")[1], "name") != "HV02.example.com" {
		t.Fatalf("saved plan not taken, dirty %v", h.dirty)
	}
	if _, ok := u.Focus().(*ui.TextField); !ok {
		t.Fatal("focus lost after the save")
	}
}
