// Package nativeuitest draws native pages without Windows: an SVG canvas
// (open the files in a browser to look at a page on Linux), a host with an
// in-memory clipboard, and the app's icons from web/index.html.
package nativeuitest

import (
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// SVGCanvas draws to SVG so a page can be looked at on Linux (rendered by a
// browser). Text widths are estimates; layout checks use them only roughly.
type SVGCanvas struct {
	b     strings.Builder
	clips []ui.Rect
	id    int
	heard *ui.Hearing
}

// Hearing is what Read listens with.
func (s *SVGCanvas) Hearing() *ui.Hearing { return s.heard }

// Read paints u and returns what a screen reader is told about it.
func Read(u *ui.UI) *ui.AccView {
	c := &SVGCanvas{heard: &ui.Hearing{}}
	u.Paint(c)
	return u.Access(c.heard)
}

func col(c ui.Color) string {
	return fmt.Sprintf("rgba(%d,%d,%d,%.3f)", c.R, c.G, c.B, float64(c.A)/255)
}

func (s *SVGCanvas) clipAttr() string {
	if len(s.clips) == 0 {
		return ""
	}
	return fmt.Sprintf(` clip-path="url(#c%d)"`, s.id)
}

func (s *SVGCanvas) FillRect(r ui.Rect, c ui.Color) {
	fmt.Fprintf(&s.b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"%s/>`, r.X, r.Y, r.W, r.H, col(c), s.clipAttr())
}
func (s *SVGCanvas) FillRoundRect(r ui.Rect, rad float64, c ui.Color) {
	fmt.Fprintf(&s.b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f" fill="%s"%s/>`, r.X, r.Y, r.W, r.H, rad, col(c), s.clipAttr())
}
func (s *SVGCanvas) StrokeRoundRect(r ui.Rect, rad, w float64, c ui.Color) {
	fmt.Fprintf(&s.b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f" fill="none" stroke="%s" stroke-width="%.2f"%s/>`, r.X+w/2, r.Y+w/2, r.W-w, r.H-w, math.Max(0, rad-w/2), col(c), w, s.clipAttr())
}
func (s *SVGCanvas) Line(a, b ui.Point, w float64, c ui.Color) {
	fmt.Fprintf(&s.b, `<line x1="%.2f" y1="%.2f" x2="%.2f" y2="%.2f" stroke="%s" stroke-width="%.2f"%s/>`, a.X, a.Y, b.X, b.Y, col(c), w, s.clipAttr())
}
func pathD(lines [][]ui.Point, close bool) string {
	var d strings.Builder
	for _, l := range lines {
		for i, p := range l {
			if i == 0 {
				fmt.Fprintf(&d, "M%.2f %.2f", p.X, p.Y)
			} else {
				fmt.Fprintf(&d, "L%.2f %.2f", p.X, p.Y)
			}
		}
		if close {
			d.WriteString("Z")
		}
	}
	return d.String()
}
func (s *SVGCanvas) StrokePath(l [][]ui.Point, w float64, c ui.Color) {
	fmt.Fprintf(&s.b, `<path d="%s" fill="none" stroke="%s" stroke-width="%.2f" stroke-linecap="round" stroke-linejoin="round"%s/>`, pathD(l, false), col(c), w, s.clipAttr())
}
func (s *SVGCanvas) FillPath(l [][]ui.Point, c ui.Color) {
	fmt.Fprintf(&s.b, `<path d="%s" fill="%s"%s/>`, pathD(l, true), col(c), s.clipAttr())
}
func family(f ui.Font) string {
	if f.Family == "Consolas" {
		return `Consolas,'Cascadia Code',monospace`
	}
	return `'Segoe UI',system-ui,sans-serif`
}
func (s *SVGCanvas) Text(f ui.Font, c ui.Color, x, y float64, t string) {
	if s.heard != nil {
		size := s.MeasureText(f, t)
		r := ui.Rect{X: x, Y: y, W: size.W, H: size.H}
		seen := r
		if n := len(s.clips); n > 0 {
			seen = r.Intersect(s.clips[n-1])
		}
		s.heard.Text(t, r, seen)
	}
	fmt.Fprintf(&s.b, `<text x="%.2f" y="%.2f" font-family="%s" font-size="%.1f" font-weight="%d" fill="%s" xml:space="preserve" dominant-baseline="central"%s%s>%s</text>`, x, y+ui.LineHeight(f)/2, family(f), f.Size, f.Weight, col(c), s.clipAttr(), stretchAttr(f, x), html.EscapeString(t))
}
func (s *SVGCanvas) MeasureText(f ui.Font, t string) ui.Size {
	per := 0.54
	if f.Family == "Consolas" {
		per = 0.602
	}
	if f.Weight >= 600 {
		per += 0.03
	}
	return ui.Size{W: float64(len([]rune(t))) * f.Size * per * f.WidthScale(), H: ui.LineHeight(f)}
}
func (s *SVGCanvas) PushClip(r ui.Rect) {
	if len(s.clips) > 0 {
		r = r.Intersect(s.clips[len(s.clips)-1])
	}
	s.clips = append(s.clips, r)
	s.id++
	fmt.Fprintf(&s.b, `<clipPath id="c%d"><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f"/></clipPath>`, s.id, r.X, r.Y, r.W, r.H)
}
func (s *SVGCanvas) PopClip() {
	s.clips = s.clips[:len(s.clips)-1]
	if len(s.clips) > 0 {
		r := s.clips[len(s.clips)-1]
		s.id++
		fmt.Fprintf(&s.b, `<clipPath id="c%d"><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f"/></clipPath>`, s.id, r.X, r.Y, r.W, r.H)
	}
}

// Host is a ui.Host for tests: no window, an in-memory clipboard, and timers
// that never fire unless Timers is set (then After queues them for Fire).
type Host struct {
	C *SVGCanvas
	// M measures text instead of C when set (the window's own GDI text on
	// Windows with NATIVE_PREVIEW_GDI, so layouts use real widths).
	M    ui.Canvas
	Clip string
	// Timers keeps After callbacks in Pending instead of dropping them.
	Timers  bool
	Pending []func()
}

// NewHost makes a host with its own SVG canvas for measuring.
func NewHost() *Host {
	h := &Host{C: &SVGCanvas{}}
	if realMeasurer != nil {
		h.M = realMeasurer()
	}
	return h
}

// realMeasurer and realRender are set by the platform when previews should
// use the window's own drawing code (nativeuitest_windows.go).
var (
	realMeasurer func() ui.Canvas
	realRender   func(u *ui.UI, size ui.Size) ([]byte, error)
)

// Fire runs the pending timers once.
func (h *Host) Fire() {
	p := h.Pending
	h.Pending = nil
	for _, f := range p {
		f()
	}
}

func (h *Host) Invalidate()                    {}
func (h *Host) SetCursor(ui.Cursor)            {}
func (h *Host) ClipboardText() (string, bool)  { return h.Clip, true }
func (h *Host) SetClipboardText(s string) bool { h.Clip = s; return true }
func (h *Host) After(_ time.Duration, f func()) func() {
	if !h.Timers {
		return func() {}
	}
	h.Pending = append(h.Pending, f)
	return func() {}
}
func (h *Host) Measurer() ui.Canvas {
	if h.M != nil {
		return h.M
	}
	return h.C
}
func (h *Host) Close() {}

// LoadIcons loads the icon paths of src/app/index.html, found from the test's
// folder upwards.
func LoadIcons(t testing.TB) {
	t.Helper()
	dir, _ := os.Getwd()
	var b []byte
	var err error
	for {
		b, err = os.ReadFile(filepath.Join(dir, "src", "app", "index.html"))
		if err == nil || filepath.Dir(dir) == dir {
			break
		}
		dir = filepath.Dir(dir)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := ui.LoadIcons(b); err != nil {
		t.Fatal(err)
	}
}

// Render paints u to <NATIVE_PREVIEW>/<name>.svg when NATIVE_PREVIEW names a folder
// (<name>.png drawn by the window's own code on Windows with NATIVE_PREVIEW_GDI).
func Render(t testing.TB, u *ui.UI, size ui.Size, name string) {
	dir := os.Getenv("NATIVE_PREVIEW")
	if os.Getenv("NATIVE_PREVIEW_THEME") == "dark" {
		u.SetTheme(ui.Dark)
		if s, ok := u.Root.(interface{ StageLook() bool }); !ok || !s.StageLook() {
			u.SetTheme(ui.Dark.Classic())
		}
	}
	if dir == "" {
		return
	}
	if realRender != nil {
		data, err := realRender(u, size)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), data, 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	svg := SVG(u, size)
	if err := os.WriteFile(filepath.Join(dir, name+".svg"), []byte(svg), 0644); err != nil {
		t.Fatal(err)
	}
}

// SVG paints u to an SVG document.
func SVG(u *ui.UI, size ui.Size) string {
	c := &SVGCanvas{}
	u.Paint(c)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%.0f" height="%.0f">%s</svg>`, size.W, size.H, c.b.String())
}

// String is what was drawn so far.
func (c *SVGCanvas) String() string { return c.b.String() }

// stretchAttr squeezes text about its start as the font's Stretch does.
func stretchAttr(f ui.Font, x float64) string {
	st := f.WidthScale()
	if st == 1 {
		return ""
	}
	return fmt.Sprintf(` transform="translate(%.2f 0) scale(%.3f 1) translate(%.2f 0)"`, x, st, -x)
}
