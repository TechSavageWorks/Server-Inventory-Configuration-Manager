package shell

import "testing"

// TestThemeTip is #statusTheme's title.
func TestThemeTip(t *testing.T) {
	for _, c := range []struct {
		dark bool
		set  string
		want string
	}{
		{false, "", "Switch to dark mode (now light, as Windows is set)"},
		{true, "dark", "Switch to light mode"},
	} {
		if got := themeTip(c.dark, c.set); got != c.want {
			t.Fatalf("%v %q: %q", c.dark, c.set, got)
		}
	}
	for _, g := range Rails {
		for _, tg := range g {
			for _, tl := range tg.Tools {
				if tl.Tip == "" {
					t.Fatalf("%s has no tooltip", tl.ID)
				}
			}
		}
	}
}

// TestRailTipBeside keeps a left-bar entry's tooltip beside the bar.
func TestRailTipBeside(t *testing.T) {
	s := newSpot("x", "X", nil, nil)
	if p := s.TipPoint(); p.X >= 0 {
		t.Fatal("plain spot placed", p)
	}
	s.tipRight, s.tipX = true, 44
	s.Bounds.Y = 100
	if p := s.TipPoint(); p.X != 52 || p.Y != 104 {
		t.Fatal("rail tip at", p)
	}
}
