package nativeui

import "testing"

// TestBuiltinIconsParse keeps the toolkit's own glyphs drawable: each path
// parses, so a checked tick box shows its tick and a clear button its cross.
func TestBuiltinIconsParse(t *testing.T) {
	for name, d := range builtinIcons {
		if l, err := iconLines(d); err != nil || len(l) == 0 {
			t.Fatalf("%s: %v %v", name, l, err)
		}
		if !HasIcon(name) {
			t.Fatalf("%s not known", name)
		}
	}
}
