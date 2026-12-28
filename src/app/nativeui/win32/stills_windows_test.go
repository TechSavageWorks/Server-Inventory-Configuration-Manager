//go:build windows

package win32

import (
	"math/rand"
	"testing"
	"time"

	"serverinventory/src/app/nativeui"
)

type stillHost struct{ measure nativeui.Canvas }

func (h stillHost) Invalidate()                        {}
func (h stillHost) SetCursor(nativeui.Cursor)          {}
func (h stillHost) ClipboardText() (string, bool)      { return "", false }
func (h stillHost) SetClipboardText(string) bool       { return false }
func (h stillHost) After(time.Duration, func()) func() { return func() {} }
func (h stillHost) Measurer() nativeui.Canvas          { return h.measure }
func (h stillHost) Close()                             {}

// A drawer opening over text, on the window's own canvas: the first frame is
// near the page, later ones come nearer the finished picture, which is the
// one a window without animations draws.
func TestAnOpeningDrawerOnTheRealCanvas(t *testing.T) {
	saved := nativeui.Motion
	defer func() { nativeui.Motion = saved }()
	b, err := NewBitmap(400, 200, 1.25)
	if err != nil {
		t.Skip(err)
	}
	defer b.Close()
	frame := func(u *nativeui.UI) []uint32 {
		var out []uint32
		b.Paint(func(c nativeui.Canvas) {
			u.Frame(c, true)
			pix, _, _, _ := c.(nativeui.Pixeled).Pixels()
			out = append(out, pix...)
		})
		return out
	}
	far := func(a, b []uint32) (n int) {
		for i := range a {
			for k := 0; k < 24; k += 8 {
				d := int(a[i]>>k&255) - int(b[i]>>k&255)
				if d < 0 {
					d = -d
				}
				n += d
			}
		}
		return n
	}
	show := func(setting string) (*nativeui.UI, []uint32) {
		nativeui.Motion = &nativeui.MotionPolicy{Setting: setting}
		u := nativeui.NewUI(nativeui.Light, stillHost{b.Canvas()}, nativeui.Text("The page under the drawer", 14, nativeui.WeightNormal, nativeui.ToneText))
		u.Resize(nativeui.Size{W: 400, H: 200})
		page := frame(u)
		u.Open(&nativeui.Overlay{Widget: nativeui.Text("Plan settings", 14, nativeui.WeightBold, nativeui.ToneText), Modal: true, Motion: nativeui.MotionDrawer,
			Place: func(*nativeui.Ctx, nativeui.Rect) nativeui.Rect { return nativeui.Rect{X: 200, W: 200, H: 200} }})
		return u, page
	}
	still, page := show("off")
	want := frame(still)
	moving, _ := show("on")
	first := frame(moving)
	if far(page, want) == 0 {
		t.Fatal("the drawer draws nothing")
	}
	if far(first, page) > far(want, page)*3/4 {
		t.Fatal("the first frame is not near the page")
	}
	time.Sleep(40 * time.Millisecond)
	later := far(frame(moving), want)
	time.Sleep(160 * time.Millisecond)
	if end := far(frame(moving), want); end > later || end > len(want)/50 {
		t.Fatalf("the last frame is %d from the finished picture (%d before)", end, later)
	}
}

type marksWidget struct {
	nativeui.Node
	paint func(nativeui.Canvas)
}

func (m *marksWidget) Measure(*nativeui.Ctx, nativeui.Size) nativeui.Size { return nativeui.Size{} }
func (m *marksWidget) Event(*nativeui.Ctx, *nativeui.Event) bool          { return false }
func (m *marksWidget) Layout(_ *nativeui.Ctx, r nativeui.Rect)            { m.Bounds = r }
func (m *marksWidget) Paint(_ *nativeui.Ctx, c nativeui.Canvas)           { m.paint(c) }

// Drawing only what changed gives the picture a full drawing gives, in GDI and
// GDI+ too: rounded boxes, lines and letters that reach over an edge.
func TestPartsOfTheRealCanvasMatchAFullDrawing(t *testing.T) {
	saved := nativeui.Motion
	defer func() { nativeui.Motion = saved }()
	nativeui.Motion = &nativeui.MotionPolicy{Setting: "off"}
	for _, scale := range []float64{1, 1.25, 1.5, 1.75} {
		r := rand.New(rand.NewSource(int64(scale * 100)))
		kept, err := NewBitmap(int(300*scale), int(200*scale), scale)
		if err != nil {
			t.Skip(err)
		}
		defer kept.Close()
		random := func() func(nativeui.Canvas) {
			at := nativeui.Rect{X: r.Float64() * 250, Y: r.Float64() * 170, W: 4 + r.Float64()*80, H: 4 + r.Float64()*40}
			col := nativeui.Color{R: uint8(r.Intn(256)), G: uint8(r.Intn(256)), B: uint8(r.Intn(256)), A: 255}
			if r.Intn(3) == 0 {
				col.A = 120
			}
			var draw func(nativeui.Canvas)
			switch r.Intn(6) {
			case 0:
				draw = func(c nativeui.Canvas) { c.FillRect(at, col) }
			case 1:
				draw = func(c nativeui.Canvas) { c.FillRoundRect(at, 6, col) }
			case 2:
				draw = func(c nativeui.Canvas) { c.StrokeRoundRect(at, 6, 1, col) }
			case 3:
				draw = func(c nativeui.Canvas) {
					c.Line(nativeui.Point{X: at.X, Y: at.Y}, nativeui.Point{X: at.Right(), Y: at.Bottom()}, 1.5, col)
				}
			default:
				f := nativeui.Font{Size: 13, Weight: 400, Italic: r.Intn(2) == 0}
				draw = func(c nativeui.Canvas) { c.Text(f, col, at.X, at.Y, "SAMPLE-APP1 fjord") }
			}
			if r.Intn(3) == 0 {
				in := draw
				draw = func(c nativeui.Canvas) { c.PushClip(at); in(c); c.PopClip() }
			}
			return draw
		}
		var parts []func(nativeui.Canvas)
		for i := 0; i < 30; i++ {
			parts = append(parts, random())
		}
		page := &marksWidget{paint: func(c nativeui.Canvas) {
			for _, f := range parts {
				f(c)
			}
		}}
		frame := func(b *Bitmap, u *nativeui.UI) (out []uint32) {
			b.Paint(func(c nativeui.Canvas) {
				u.Frame(c, true)
				pix, _, _, _ := c.(nativeui.Pixeled).Pixels()
				out = append(out, pix...)
			})
			return out
		}
		u := nativeui.NewUI(nativeui.Light, stillHost{kept.Canvas()}, page)
		u.Resize(nativeui.Size{W: 300, H: 200})
		for n := 0; n < 40; n++ {
			got := frame(kept, u)
			u.Forget()
			want := frame(kept, u)
			for i := range want {
				if got[i]&0xffffff != want[i]&0xffffff {
					w := int(300 * scale)
					t.Fatalf("scale %v, frame %d: %d,%d is %06x, in full %06x", scale, n, i%w, i/w, got[i]&0xffffff, want[i]&0xffffff)
				}
			}
			parts[r.Intn(len(parts))] = random()
		}
	}
}
