package nativeui

import "testing"

type ringClips struct {
	strokes
	clip, ring Rect
}

func (s *ringClips) PushClip(r Rect) { s.clip = r }
func (s *ringClips) StrokeRoundRect(r Rect, rad, w float64, c Color) {
	if w == 2 {
		s.ring = s.clip
	}
}

// The ring of a task that is scrolled out of the Tasks column doesn't stay
// over what stands above the column.
func TestTheRingOfATaskEndsAtItsColumn(t *testing.T) {
	l := &TaskList{Head: "Tasks"}
	for i := 0; i < 30; i++ {
		l.Groups = append(l.Groups, TaskGroup{Tasks: []*Task{{Text: "Task", OnClick: func() {}}}})
	}
	u := NewUI(Light, nil, VBox(0, l))
	u.Resize(Size{W: 300, H: 400})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
	if u.Focus() != Widget(l) {
		t.Fatal(u.Focus())
	}
	l.Layout(&u.Ctx, Rect{0, 200, 245, 200})
	l.offset = 150
	l.clamp()
	s := &ringClips{strokes: strokes{noInk: noInk{&u.Ctx}}}
	u.paintLayer(&u.Ctx, s, u.Root)
	if task := l.KeyParts()[0]; task.Bottom() > l.Bounds.Y || s.ring.Empty() || s.ring.Y < l.Bounds.Y {
		t.Errorf("task %v, ring shows in %v, column %v", task, s.ring, l.Bounds)
	}
}
