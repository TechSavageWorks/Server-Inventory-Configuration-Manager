package win32

import (
	"testing"

	"serverinventory/src/app/nativeui"
)

func TestMakeCursor(t *testing.T) {
	img := &nativeui.CursorImage{W: 3, H: 2, HotX: 1, HotY: 1, Pix: make([]byte, 24)}
	for i := 3; i < 24; i += 4 {
		img.Pix[i] = 255
	}
	for _, scale := range []float64{1, 1.5} {
		h := makeCursor(img, scale)
		if h == 0 {
			t.Fatalf("no pointer made at scale %v", scale)
		}
		call(pDestroyCursor, h)
	}
	if makeCursor(&nativeui.CursorImage{W: 3, H: 2}, 1) != 0 {
		t.Fatal("a picture without pixels made a pointer")
	}
}
