//go:build windows

package win32

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

// Bitmap is an offscreen canvas of the window's own drawing code (GDI+
// shapes, GDI text). Checks and previews paint a page into it to see
// exactly what the window would show, without a window.
type Bitmap struct {
	c        *canvas
	bmp, old uintptr
}

// NewBitmap makes a w×h DIP bitmap at the given scale.
func NewBitmap(w, h int, scale float64) (*Bitmap, error) {
	if err := startGDIPlus(); err != nil {
		return nil, err
	}
	pw, ph := int32(float64(w)*scale+0.5), int32(float64(h)*scale+0.5)
	c := newCanvas(scale)
	c.dc = call(pCreateCompatibleDC, 0)
	if c.dc == 0 {
		return nil, errors.New("CreateCompatibleDC failed")
	}
	bi := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: pw, Height: -ph, Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp := call(pCreateDIBSection, c.dc, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		call(pDeleteDC, c.dc)
		return nil, errors.New("CreateDIBSection failed")
	}
	b := &Bitmap{c: c, bmp: bmp}
	b.old = call(pSelectObject, c.dc, bmp)
	c.bits, c.w, c.h = bits, pw, ph
	return b, nil
}

// Canvas measures text (and draws while Paint runs).
func (b *Bitmap) Canvas() nativeui.Canvas { return b.c }

// Paint runs fn with drawing started on the bitmap.
func (b *Bitmap) Paint(fn func(nativeui.Canvas)) {
	b.c.begin()
	fn(b.c)
	b.c.end()
}

// PNG encodes the bitmap.
func (b *Bitmap) PNG() ([]byte, error) {
	img := image.NewNRGBA(image.Rect(0, 0, int(b.c.w), int(b.c.h)))
	for y := int32(0); y < b.c.h; y++ {
		for x := int32(0); x < b.c.w; x++ {
			p := b.c.pixel(x, y)
			i := img.PixOffset(int(x), int(y))
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = p.R, p.G, p.B, 255
		}
	}
	var out bytes.Buffer
	err := png.Encode(&out, img)
	return out.Bytes(), err
}

// Close frees the bitmap and its fonts.
func (b *Bitmap) Close() {
	if b.c.dc == 0 {
		return
	}
	b.c.dropFonts()
	call(pSelectObject, b.c.dc, b.old)
	call(pDeleteObject, b.bmp)
	call(pDeleteDC, b.c.dc)
	b.c.dc, b.c.bits = 0, nil
}
