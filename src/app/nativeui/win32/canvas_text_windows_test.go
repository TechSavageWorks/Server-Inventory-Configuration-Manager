//go:build windows

package win32

import (
	"math"
	"testing"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

// Chrome's font matching for "Segoe UI" (DirectWrite lists its weights as
// one family; GDI names Semibold and Black as families of their own).
func TestGDIFaceMatchesChrome(t *testing.T) {
	for _, c := range []struct {
		weight int
		face   string
		gdi    int
	}{
		{0, "Segoe UI", 400}, {400, "Segoe UI", 400}, {450, "Segoe UI", 400}, {500, "Segoe UI Semibold", 600}, {550, "Segoe UI Semibold", 600},
		{600, "Segoe UI Semibold", 600}, {650, "Segoe UI", 700}, {700, "Segoe UI", 700}, {800, "Segoe UI Black", 900},
	} {
		face, w := gdiFace("Segoe UI", c.weight)
		if face != c.face || w != c.gdi {
			t.Errorf("weight %d: %s %d, want %s %d", c.weight, face, w, c.face, c.gdi)
		}
	}
	if face, w := gdiFace("Consolas", 650); face != "Consolas" || w != 700 {
		t.Errorf("Consolas 650: %s %d", face, w)
	}
	if face, w := gdiFace("Consolas", 500); face != "Consolas" || w != 400 {
		t.Errorf("Consolas 500: %s %d", face, w)
	}
}

func testCanvas(t *testing.T, scale float64, w, h int32) *canvas {
	t.Helper()
	if err := startGDIPlus(); err != nil {
		t.Skip(err)
	}
	c := newCanvas(scale)
	c.dc = call(pCreateCompatibleDC, 0)
	bi := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: w, Height: -h, Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp := call(pCreateDIBSection, c.dc, ptr(&bi), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	old := call(pSelectObject, c.dc, bmp)
	c.bits, c.w, c.h = bits, w, h
	t.Cleanup(func() {
		c.dropFonts()
		call(pSelectObject, c.dc, old)
		call(pDeleteObject, bmp)
		call(pDeleteDC, c.dc)
	})
	return c
}

// Text is measured at the fonts' natural widths (as Chrome lays it out),
// additively, and Semibold sits between Regular and Bold.
func TestTextUsesNaturalWidths(t *testing.T) {
	c := testCanvas(t, 1, 400, 60)
	f := func(w int) nativeui.Font { return nativeui.Font{Family: "Segoe UI", Size: 12, Weight: w} }
	s := "Check for updates"
	regular, semi, bold := c.MeasureText(f(400), s).W, c.MeasureText(f(600), s).W, c.MeasureText(f(700), s).W
	if !(regular < semi && semi < bold) {
		t.Fatalf("widths regular %.2f semibold %.2f bold %.2f", regular, semi, bold)
	}
	// Segoe UI 12 px "Check for updates": about 92 px regular in Chrome.
	if regular < 80 || regular > 104 {
		t.Fatalf("regular width %.2f", regular)
	}
	parts := c.MeasureText(f(600), "Check for ").W + c.MeasureText(f(600), "updates").W
	if math.Abs(parts-semi) > 0.01 {
		t.Fatalf("widths are not additive: %.3f + parts %.3f", semi, parts)
	}
	// Consolas keeps its natural 0.5498 em cell (xterm.js measures 6.6 px at 12 px).
	cell := c.MeasureText(nativeui.Font{Family: "Consolas", Size: 12}, "WWWWWWWWWW").W / 10
	if math.Abs(cell-6.6) > 0.05 {
		t.Fatalf("Consolas cell %.3f", cell)
	}
	// Doubling the scale doubles the device width but not the DIP width.
	c2 := testCanvas(t, 2, 800, 120)
	if w := c2.MeasureText(f(600), s).W; math.Abs(w-semi) > 0.6 {
		t.Fatalf("200%% width %.2f, 100%% %.2f", w, semi)
	}
}

// Drawn text lands where it is measured and draws pixels.
func TestTextDrawsWithinItsWidth(t *testing.T) {
	c := testCanvas(t, 1, 400, 40)
	c.begin()
	c.FillRect(nativeui.Rect{W: 400, H: 40}, nativeui.Color{A: 255})
	f := nativeui.Font{Family: "Segoe UI", Size: 12, Weight: 600}
	s := "Apply for next launch"
	c.Text(f, nativeui.Color{R: 255, G: 255, B: 255, A: 255}, 10, 10, s)
	c.end()
	w := c.MeasureText(f, s).W
	minX, maxX := int32(-1), int32(-1)
	for y := int32(0); y < c.h; y++ {
		for x := int32(0); x < c.w; x++ {
			if p := c.pixel(x, y); p.R > 60 || p.G > 60 || p.B > 60 {
				if minX < 0 || x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
			}
		}
	}
	if minX < 0 {
		t.Fatal("no text drawn")
	}
	if minX < 9 || float64(maxX) > 10+w+2 || float64(maxX) < 10+w-8 {
		t.Fatalf("ink %d..%d, measured 10..%.1f", minX, maxX, 10+w)
	}
}
