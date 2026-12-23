//go:build windows

package win32

import (
	"bytes"
	"image/png"
	"testing"

	"serverinventory/src/app/nativeui"
)

func TestBitmapPaintsAPNG(t *testing.T) {
	b, err := NewBitmap(120, 40, 1)
	if err != nil {
		t.Skip(err)
	}
	defer b.Close()
	b.Paint(func(c nativeui.Canvas) {
		c.FillRect(nativeui.Rect{W: 120, H: 40}, nativeui.Color{R: 20, G: 30, B: 40, A: 255})
		c.Text(nativeui.Font{Family: "Segoe UI", Size: 12}, nativeui.Color{R: 255, G: 255, B: 255, A: 255}, 4, 10, "Settings")
	})
	data, err := b.PNG()
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != 120 || img.Bounds().Dy() != 40 {
		t.Fatalf("png %v %v", img.Bounds(), err)
	}
	if r, _, _, _ := img.At(0, 0).RGBA(); r>>8 != 20 {
		t.Fatalf("background %d", r>>8)
	}
}
