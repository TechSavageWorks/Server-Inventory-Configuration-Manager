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
