package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// An open "Goes to" list of the job editor outlives the disks box being drawn
// again under it, and its choice counts (rule 735).
func TestAnOpenListOutlivesADrawing(t *testing.T) {
	rpMotionOff(t)
	r, _, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	r.state.Local = json.RawMessage(`{"computer":"TGT01","addresses":["10.47.0.20"]}`)
	_, j, _ := r.job("a1", "j1")
	j.Spec.Receiver = RpReceiver{Address: "10.47.0.20:44380"}
	j.Spec.Disks = nil
	e := r.openEditor("a1", &j)
	q.drain(func() bool { return e.disks != nil })
	e.fv.at[""] = &VSState{Plan: &VSPlan{Job: "j1", Agent: "a1", Source: "SQL01"}}
	e.renderDisks()
	var how *ui.Select
	ui.Walk(e.disksBox, func(w ui.Widget) bool {
		if s, ok := w.(*ui.Select); ok && s.Label == "How disk 1 goes to "+e.targetName() {
			how = s
		}
		return true
	})
	if how == nil || how.Value != "files" {
		t.Fatalf("the list: %+v", how)
	}
	how.Event(&u.Ctx, &ui.Event{Kind: ui.KeyDown, Key: ui.KeyF4})
	n := len(u.Overlays())
	m, ok := u.Overlays()[n-1].Widget.(*ui.Menu)
	if !ok {
		t.Fatal("no open list")
	}
	e.renderDisks()
	e.fv.render()
	if len(u.Overlays()) != n || u.Overlays()[n-1].Widget != ui.Widget(m) {
		t.Fatal("the drawing closed the list")
	}
	for _, it := range m.Items {
		if strings.HasPrefix(it.Text, "A copy of the disk") {
			it.Action()
		}
	}
	if e.picks["1"].How != "vhdx" {
		t.Errorf("the choice is lost: %q", e.picks["1"].How)
	}
}
