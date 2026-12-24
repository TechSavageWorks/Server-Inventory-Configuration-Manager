package nativeui

import (
	"testing"
)

type feedbackProbe struct {
	Box
	allow bool
	drops int
}

func (w *feedbackProbe) FileDropInterest() (bool, bool) { return true, w.allow }
func (w *feedbackProbe) Event(_ *Ctx, e *Event) bool {
	if e.Kind != FileDrop {
		return false
	}
	w.drops++
	return true
}

func TestExplorerFileDropPreviewPaintAndGuards(t *testing.T) {
	pane := &feedbackProbe{allow: true}
	back := &feedbackProbe{allow: true}
	back.Children = []Widget{pane}
	u, h := newTestUI(back)
	point := Point{20, 20}
	// Set explicit bounds for transparent nesting; the child's refusal must
	// not send the file to its accepting ancestor.
	pane.Bounds = Rect{10, 10, 180, 90}
	if !u.PreviewFileDrop(point) || u.FileDropTarget() != pane || pane.drops != 0 {
		t.Fatal("no side-effect-free preview")
	}
	u.Paint(h.c)
	if !containsString(h.c.ops, "line") || h.c.clips != 0 {
		t.Fatal("no clipped dashed cue")
	}
	u.ClearFileDropPreview()
	if u.FileDropTarget() != nil {
		t.Fatal("drag leave retained preview")
	}
	if !u.PreviewFileDrop(point) {
		t.Fatal("valid re-entry should preview again")
	}
	pane.allow = false
	if u.FileDropTarget() != nil || u.CommitFileDrop(point, []string{"fixture"}) || back.drops != 0 || pane.drops != 0 {
		t.Fatal("blocked pane redirected a file to its parent")
	}
	pane.allow = true
	back.Disabled = true
	if u.PreviewFileDrop(point) {
		t.Fatal("disabled ancestor must block preview")
	}
	back.Disabled = false
	if !u.PreviewFileDrop(point) || !u.CommitFileDrop(point, []string{"fixture"}) || pane.drops != 1 || back.drops != 0 || u.FileDropTarget() != nil {
		t.Fatal("accepted drop must deliver exactly once and clear preview")
	}
}
