package nativeui

import "testing"

// The dark colors measured on the page (Edge, dark theme) outside Jobs.
func TestClassicDarkMatchesThePage(t *testing.T) {
	d := Dark.Classic()
	for _, c := range []struct {
		what string
		got  Color
		want string
	}{
		{"card", d.Surface, "#212121"},
		{"card edge", d.LineToken, "#2b3039"},
		{"card text", d.Ink, "#b9c4da"},
		{"secondary button text", d.ButtonInk, "#aab6cf"},
		{"secondary button edge", d.LineStrong, "#343a43"},
		{"field", d.Input, "#111827"},
		{"field edge", d.FieldLine, "#3b4963"},
		{"field text", d.FieldInk, "#f1f5f9"},
	} {
		w := Hex(c.want)
		for i, v := range [3][2]uint8{{c.got.R, w.R}, {c.got.G, w.G}, {c.got.B, w.B}} {
			if df := int(v[0]) - int(v[1]); df < -2 || df > 2 {
				t.Errorf("%s: %s, the page %s (channel %d)", c.what, c.got, c.want, i)
				break
			}
		}
	}
	if Light.Classic() != Light {
		t.Error("the light theme changed")
	}
}
