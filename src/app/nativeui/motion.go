package nativeui

import (
	"math"
	"time"
)

// Opening animations, the same as the web interface's (rule 356, PR 1197):
// drawers slide 24 px from the right and fade in over 180 ms, windows fade
// and settle 6 px over 160 ms, menus fade and drop 3 px over 120 ms, and a
// tab's content fades in over 140 ms, all on cubic-bezier(0.16, 1, 0.3, 1)
// (the tab fade on ease-out). Only opening animates; closing is instant, so
// nothing waits on an animation, and a control works from its first frame.
// Only opacity and position move, so nothing else on the window shifts.

// MotionKind says how an overlay or panel enters.
type MotionKind int

const (
	MotionNone   MotionKind = iota
	MotionDrawer            // right-side drawers
	MotionWindow            // dialogs and windows inside the main window
	MotionMenu              // menus and right-click menus
	MotionTab               // a tab's or tool's content
)

// Duration is the kind's opening time.
func (k MotionKind) Duration() time.Duration {
	switch k {
	case MotionDrawer:
		return 180 * time.Millisecond
	case MotionWindow:
		return 160 * time.Millisecond
	case MotionMenu:
		return 120 * time.Millisecond
	case MotionTab:
		return 140 * time.Millisecond
	}
	return 0
}

// offset is where the kind starts relative to its place, at progress 0.
func (k MotionKind) offset() Point {
	switch k {
	case MotionDrawer:
		return Point{X: 24}
	case MotionWindow:
		return Point{Y: 6}
	case MotionMenu:
		return Point{Y: -3}
	}
	return Point{}
}

// MotionPolicy decides whether opening animations run, the way the page's
// Help > Settings > Animations does: Automatic (the default) stays still
// when the backend says this computer should (Windows set not to show
// animations, Remote Desktop, Server Core, two or fewer processors, under
// 4 GB; the state's motionHost) or after animations stuttered here; On and
// Off are the person's own choice.
type MotionPolicy struct {
	// Setting is "auto", "on" or "off" (interface.json motion).
	Setting string
	// HostReason is the backend's reason to stay still, "" when none.
	HostReason string
	// Slow is set for the session once animations stuttered.
	Slow string
	runs []bool
}

// Motion is the window's policy. The app fills it at start and when Settings change.
var Motion = &MotionPolicy{Setting: "auto"}

// Allowed reports whether opening animations run now.
func (m *MotionPolicy) Allowed() bool {
	switch m.Setting {
	case "on":
		return true
	case "off":
		return false
	}
	return m.HostReason == "" && m.Slow == ""
}

// Reason says why Automatic is still here now, "" when it animates.
func (m *MotionPolicy) Reason() string {
	if m.HostReason != "" {
		return m.HostReason
	}
	return m.Slow
}

// record notes one finished opening animation; three of the last six with a
// frame gap over 70 ms (after the first frame) turn Automatic off for the
// session, as the page does.
func (m *MotionPolicy) record(stuttered bool) {
	m.runs = append(m.runs, stuttered)
	if len(m.runs) > 6 {
		m.runs = m.runs[1:]
	}
	n := 0
	for _, s := range m.runs {
		if s {
			n++
		}
	}
	if n >= 3 && m.Slow == "" {
		m.Slow = "Animations stuttered on this computer."
	}
}

// Transition is one opening animation in progress.
type Transition struct {
	Kind  MotionKind
	start time.Time
	last  time.Time
	frame int
	worst time.Duration
	stop  func()
	done  bool
	begun bool // shown ran
	now   func() time.Time
	// held draws the panel left out or in its place while Frame takes its
	// two pictures.
	held int
}

const (
	heldNo = iota
	heldOut
	heldIn
)

// shown starts the clock when the first picture is ready, as a browser
// does: the time the panel took to make is no part of the animation.
func (t *Transition) shown() {
	if !t.begun {
		t.begun = true
		t.last = t.now()
		// The first frame is a step already, so the click shows at once.
		t.start = t.last.Add(-firstStep)
		t.frame, t.worst = 0, 0
	}
}

// frameInterval is how often a running transition asks for a repaint. Windows
// timers fire on the 15.6 ms system tick, at the first tick after the wait, so
// asking for 16 ms gave 31 ms frames (32 a second on Server 2025). 10 ms lands
// on the next tick: about 64 frames a second.
const frameInterval = 10 * time.Millisecond

// firstStep is how far in the first frame shows an animation.
const firstStep = 8 * time.Millisecond

// longestStep is how far one frame moves an animation on at most.
const longestStep = 32 * time.Millisecond

// StartTransition starts kind's opening animation, repainting through h until
// it ends. It returns nil when animations are off, so callers draw the final
// state straight away.
func StartTransition(h Host, kind MotionKind) *Transition {
	if h == nil || kind == MotionNone || !Motion.Allowed() {
		return nil
	}
	t := &Transition{Kind: kind, now: time.Now}
	t.start = t.now()
	t.last = t.start
	after := h.After
	if f, ok := h.(frameHost); ok {
		after = f.AfterFrame
	}
	var tick func()
	tick = func() {
		now := t.now()
		// A slow computer shows every part of the way too: one frame never
		// takes more than a fifth or so of the animation.
		if late := now.Sub(t.last) - longestStep; late > 0 {
			t.start = t.start.Add(late)
		}
		t.frame++
		if t.frame > 1 && now.Sub(t.last) > t.worst {
			t.worst = now.Sub(t.last)
		}
		t.last = now
		if f, ok := h.(frameHost); ok {
			f.InvalidateFrame()
		} else {
			h.Invalidate()
		}
		if now.Sub(t.start) >= kind.Duration() {
			t.finish()
			return
		}
		t.stop = after(frameInterval, tick)
	}
	t.stop = after(frameInterval, tick)
	return t
}

func (t *Transition) finish() {
	if t.done {
		return
	}
	t.done = true
	if t.frame > 1 {
		Motion.record(t.worst > 70*time.Millisecond)
	}
}

// Cancel ends the animation at once (the overlay closed).
func (t *Transition) Cancel() {
	if t == nil || t.done {
		return
	}
	t.done = true
	if t.stop != nil {
		t.stop()
	}
}

// Progress is the eased progress from 0 to 1 (1 once finished or for nil).
func (t *Transition) Progress() float64 {
	if t == nil || t.done || t.held == heldIn {
		return 1
	}
	if t.held == heldOut {
		return 0
	}
	p := float64(t.now().Sub(t.start)) / float64(t.Kind.Duration())
	if p >= 1 {
		return 1
	}
	if p <= 0 {
		return 0
	}
	if t.Kind == MotionTab {
		return easeOut(p)
	}
	return uiEase(p)
}

// Offset is how far from its place the element is drawn now.
func (t *Transition) Offset() Point {
	if t == nil || t.held != heldNo {
		return Point{}
	}
	o, k := t.Kind.offset(), 1-t.Progress()
	return Point{X: o.X * k, Y: o.Y * k}
}

// Opacity is the element's opacity now.
func (t *Transition) Opacity() float64 { return t.Progress() }

// easeOut is CSS ease-out, cubic-bezier(0, 0, 0.58, 1).
func easeOut(p float64) float64 { return cubicBezier(0, 0, 0.58, 1, p) }

// uiEase is the page's --ui-ease, cubic-bezier(0.16, 1, 0.3, 1).
func uiEase(p float64) float64 { return cubicBezier(0.16, 1, 0.3, 1, p) }

// cubicBezier evaluates a CSS timing function at time p (Newton's method on x, then y).
func cubicBezier(x1, y1, x2, y2, p float64) float64 {
	bez := func(a, b, t float64) float64 {
		u := 1 - t
		return 3*u*u*t*a + 3*u*t*t*b + t*t*t
	}
	d := func(a, b, t float64) float64 {
		u := 1 - t
		return 3*u*u*a + 6*u*t*(b-a) + 3*t*t*(1-b)
	}
	t := p
	for i := 0; i < 8; i++ {
		x := bez(x1, x2, t) - p
		dx := d(x1, x2, t)
		if math.Abs(x) < 1e-6 || dx == 0 {
			break
		}
		t -= x / dx
		t = math.Max(0, math.Min(1, t))
	}
	return bez(y1, y2, t)
}

// Enter wraps a panel whose content fades in when it is shown again
// (a tab's or a tool's content). Call Show after switching what it holds.
type Enter struct {
	Node
	Child Widget
	t     *Transition
}

// NewEnter wraps child.
func NewEnter(child Widget) *Enter {
	e := &Enter{Child: child}
	e.Children = []Widget{child}
	return e
}

// Show starts the tab fade (or nothing when animations are off).
func (e *Enter) Show(x *Ctx) {
	e.t.Cancel()
	e.t = StartTransition(x.Host, MotionTab)
	if x.UI != nil {
		x.UI.started(e.t)
	}
	x.Invalidate()
}

// SetChild replaces what the panel holds and fades it in.
func (e *Enter) SetChild(x *Ctx, child Widget) {
	e.Child = child
	e.Children = []Widget{child}
	e.Show(x)
}

func (e *Enter) Measure(x *Ctx, avail Size) Size { return MeasureOf(x, e.Child, avail) }
func (e *Enter) Layout(x *Ctx, r Rect) {
	e.Bounds = r
	if e.Child != nil {
		e.Child.Layout(x, r)
	}
}
func (e *Enter) Paint(x *Ctx, c Canvas) {
	if e.Child == nil || e.t != nil && e.t.held == heldOut {
		return
	}
	WithOpacity(c, e.t.Opacity(), func() { e.Child.Paint(x, c) })
}
func (e *Enter) Event(*Ctx, *Event) bool { return false }
