package nativeui

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.6 }

func TestScaleVarsMatchThePage(t *testing.T) {
	for _, c := range []struct{ w, h, fz, sp float64 }{
		{1366, 768, 0.82, 0.7}, {1024, 768, 0.82, 0.7}, {800, 600, 0.82, 0.7},
		{1920, 1080, 0.82, 0.7}, {2560, 1440, 1, 1},
	} {
		if f, s := Fz(c.w, c.h), Sp(c.w, c.h); !near(f*100, c.fz*100) || !near(s*100, c.sp*100) {
			t.Errorf("%vx%v: fz %v sp %v, want %v %v", c.w, c.h, f, s, c.fz, c.sp)
		}
	}
}

// New migration at 1366x768: choice grids 1285.4 wide with 5.6 gaps; three
// cards share the row at 424.7 each, seven wrap six to a row at 209.6.
func TestChoiceGridColumnsMatchThePage(t *testing.T) {
	three := NewChoiceGrid(&Choice{Title: "Full Windows server"}, &Choice{Title: "Files and folders"}, &Choice{Title: "Start from a restored copy"})
	var seven []*Choice
	for i := 0; i < 7; i++ {
		seven = append(seven, &Choice{Title: "Kind", Desc: "Select VMs from VMware, Hyper-V or KVM platforms. No agent required."})
	}
	g7 := NewChoiceGrid(seven...)
	root := VBox(0, three, g7)
	u, _ := newTestUI(root)
	u.Resize(Size{1285.4, 700})
	if r := three.rects; len(r) != 3 || !near(r[0].W, 424.7) || !near(r[2].X, 860.7) {
		t.Fatalf("three cards %v", r)
	}
	if r := g7.rects; !near(r[0].W, 209.6) || r[6].Y <= r[0].Y || r[6].X != r[0].X {
		t.Fatalf("seven cards %v", r)
	}
	// Nothing is picked at first; a click picks, and Tab goes to the
	// next card, which Enter picks.
	var picked []int
	g7.OnPick = func(i int) { picked = append(picked, i) }
	if g7.Selected != -1 {
		t.Fatal("a card was picked before the user chose")
	}
	p := Point{g7.rects[3].X + 10, g7.rects[3].Y + 10}
	u.Dispatch(&Event{Kind: MouseMove, Pos: p})
	u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft})
	u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnter})
	if g7.Selected != 4 || len(picked) != 2 || picked[0] != 3 {
		t.Fatalf("selected %d picked %v", g7.Selected, picked)
	}
	g7.Choices[5].Disabled = true
	g7.Pick(5)
	if g7.Selected != 4 {
		t.Fatal("a disabled card was picked")
	}
}

func TestStepperStatesAndSizes(t *testing.T) {
	s := NewStepper("What", "Where", "How", "When", "Review", "Status")
	var went []int
	s.OnPick = func(i int) { went = append(went, i) }
	u, _ := newTestUI(VBox(0, s))
	u.Resize(Size{1288.2, 600})
	if r := s.rects[0]; !near(r.H, 32.8) || r.X != 0 {
		t.Fatalf("first pill %v", r)
	}
	if gap := s.rects[1].X - s.rects[0].Right(); !near(gap, 4.2) {
		t.Fatalf("gap %v", gap)
	}
	click := func(i int) {
		p := Point{s.rects[i].X + 5, s.rects[i].Y + 5}
		u.Dispatch(&Event{Kind: MouseMove, Pos: p})
		u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft})
		u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	}
	click(2)
	if len(went) != 0 {
		t.Fatal("a step not reached yet was opened")
	}
	s.Go(2)
	if s.Steps[0].State != StepDone || s.Steps[1].State != StepDone || s.Steps[2].State != StepCurrent || s.Steps[3].State != StepTodo {
		t.Fatalf("states after Go(2): %v %v %v %v", s.Steps[0].State, s.Steps[1].State, s.Steps[2].State, s.Steps[3].State)
	}
	click(0)
	if len(went) != 1 || went[0] != 0 {
		t.Fatalf("went %v", went)
	}
	s.Go(0)
	if s.Steps[1].State != StepOpen || s.Steps[2].State != StepOpen {
		t.Fatal("going back keeps later reached steps reachable")
	}
	// The summary line keeps the pill the same height (owner 2026-12-01).
	s.Steps[0].Sum = "Virtual machines"
	u.Layout()
	if !near(s.rects[0].H, 32.8) {
		t.Fatalf("pill with summary %v", s.rects[0])
	}
}

func TestWizardFooterAndPrimaryButton(t *testing.T) {
	next := PrimaryButton("Next", nil)
	next.Disabled = true
	f := NewWizardFooter(next)
	f.Why.Text = "Choose what you are moving."
	root := VBox(0, Spacer(), f)
	root.Children[0].Base().Grow = 1
	u, _ := newTestUI(root)
	u.Resize(Size{1288.2, 692 + 36 - 88.8})
	if b := next.Bounds; b.H != 28 || !near(b.Right(), 1288.2) {
		t.Fatalf("Next %v", b)
	}
	if !near(f.Bounds.H, 36) {
		t.Fatalf("footer %v high, page 36", f.Bounds.H)
	}
}
