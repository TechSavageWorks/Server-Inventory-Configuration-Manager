package nativeui

import (
	"testing"
	"time"
)

type motionHost struct {
	host
	queued []func()
}

func (h *motionHost) After(_ time.Duration, fn func()) func() {
	h.queued = append(h.queued, fn)
	return func() {}
}

func TestTimingFunctionsMatchCSS(t *testing.T) {
	if v := uiEase(0); v != 0 {
		t.Fatalf("uiEase(0) = %v", v)
	}
	if v := uiEase(1); v < 0.999 {
		t.Fatalf("uiEase(1) = %v", v)
	}
	// cubic-bezier(0.16, 1, 0.3, 1) is most of the way there by a third.
	if v := uiEase(1.0 / 3); v < 0.85 || v > 0.97 {
		t.Fatalf("uiEase(1/3) = %v", v)
	}
	// CSS ease-out at half time is 0.6847.
	if v := easeOut(0.5); v < 0.68 || v > 0.69 {
		t.Fatalf("easeOut(0.5) = %v", v)
	}
}

func TestMotionPolicyFollowsTheSettingAndHost(t *testing.T) {
	m := &MotionPolicy{Setting: "auto"}
	if !m.Allowed() {
		t.Fatal("automatic should animate on a capable computer")
	}
	m.HostReason = "This is a Remote Desktop session."
	if m.Allowed() || m.Reason() == "" {
		t.Fatal("automatic should stay still over Remote Desktop")
	}
	m.Setting = "on"
	if !m.Allowed() {
		t.Fatal("On animates everywhere")
	}
	m = &MotionPolicy{Setting: "auto"}
	for i := 0; i < 2; i++ {
		m.record(true)
	}
	m.record(false)
	if !m.Allowed() {
		t.Fatal("two stutters of three should not turn animations off")
	}
	m.record(true)
	if m.Allowed() || m.Slow == "" {
		t.Fatal("three stutters of the last six turn Automatic off for the session")
	}
}

func TestOverlayOpensAnimatedAndClosesAtOnce(t *testing.T) {
	saved := Motion
	defer func() { Motion = saved }()
	Motion = &MotionPolicy{Setting: "on"}
	h := &motionHost{host: host{c: &rec{}}}
	u := NewUI(Light, h, &Fixed{Node: Node{FixedW: 10, FixedH: 10}})
	u.Resize(Size{800, 600})
	panel := &Fixed{Node: Node{FixedW: 200, FixedH: 100}}
	close := u.Open(&Overlay{Widget: panel, Motion: MotionDrawer, Place: func(*Ctx, Rect) Rect { return Rect{600, 0, 200, 600} }})
	o := u.Overlays()[0]
	start := o.enter.start
	o.enter.now = func() time.Time { return start }
	u.Paint(&rec{})
	if panel.Bounds.X != 624 {
		t.Fatalf("a drawer starts 24 px to the right, got x=%v", panel.Bounds.X)
	}
	o.enter.now = func() time.Time { return start.Add(time.Second) }
	u.Paint(&rec{})
	if panel.Bounds.X != 600 {
		t.Fatalf("a finished drawer sits in its place, got x=%v", panel.Bounds.X)
	}
	close()
	if len(u.Overlays()) != 0 {
		t.Fatal("closing is instant")
	}

	Motion = &MotionPolicy{Setting: "off"}
	u.Open(&Overlay{Widget: panel, Motion: MotionDrawer, Place: func(*Ctx, Rect) Rect { return Rect{600, 0, 200, 600} }})
	u.Paint(&rec{})
	if u.Overlays()[0].enter != nil || panel.Bounds.X != 600 {
		t.Fatalf("with animations off the drawer appears in place at once, x=%v", panel.Bounds.X)
	}
}
