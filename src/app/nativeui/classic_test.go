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

// The ring is drawn after the layer, so a clipping box cannot cut it.
func TestFocusRingIsDrawnLast(t *testing.T) {
	link := NewLinkButton("Options", nil)
	link.Fold = true
	u, _ := newTestUI(VBox(0, link, NewLinkButton("After", nil)))
	u.Resize(Size{300, 100})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
	c := &rec{}
	u.Paint(c)
	if u.Focus() != Widget(link) || len(c.ops) == 0 || c.ops[len(c.ops)-1][:6] != "stroke" {
		t.Fatalf("focus %T, last drawn %v", u.Focus(), c.ops[len(c.ops)-1])
	}
}

// A text field's and a list box's ring is whole in a box that ends at the
// field's edge.
func TestFieldRingIsNotCutOff(t *testing.T) {
	for _, w := range []Widget{NewTextField("", nil), NewSelect(nil, "", nil)} {
		u, _ := newTestUI(VBox(0, w, NewLinkButton("After", nil)))
		u.Resize(Size{300, 100})
		u.SetFocus(w)
		c := &rec{}
		u.Paint(c)
		if len(c.ops) == 0 || c.ops[len(c.ops)-1][:6] != "stroke" {
			t.Fatalf("%T: last drawn %v", w, c.ops)
		}
	}
}

// Escape that closes a menu opened with the mouse leaves focus invisible,
// as in the page; a dialog's Escape counts as the keyboard.
func TestEscapeOnAMenuShowsNoRing(t *testing.T) {
	for _, modal := range []bool{false, true} {
		l := NewLinkButton("Row", nil)
		u, _ := newTestUI(VBox(0, l))
		u.Resize(Size{300, 100})
		u.SetFocus(l)
		u.keyboard = false
		o := &Overlay{Widget: NewLinkButton("Menu", nil), Modal: modal}
		o.Dismiss = func() { u.CloseOverlay(o) }
		u.Open(o)
		u.Dispatch(&Event{Kind: KeyDown, Key: KeyEscape})
		if len(u.overlays) != 0 || u.keyboard != modal {
			t.Fatal("modal", modal, "open", len(u.overlays), "keyboard", u.keyboard)
		}
	}
}
