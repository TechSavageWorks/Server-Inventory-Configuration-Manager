package win32

import (
	"unsafe"

	"serverinventory/src/app/nativeui"
)

// cursorPic is the pointer picture shown now, made once per picture.
type cursorPic struct {
	from   *nativeui.CursorImage
	scale  float64
	handle uintptr
}

func (p *cursorPic) drop() {
	if p.handle != 0 {
		call(pDestroyCursor, p.handle)
	}
	*p = cursorPic{}
}

// SetCursorImage shows a picture as the pointer (a VM's own pointer over
// its console); false when Windows would not take it.
func (w *Window) SetCursorImage(img *nativeui.CursorImage) bool {
	if w.pic.handle == 0 || w.pic.from != img || w.pic.scale != w.scale {
		h := makeCursor(img, w.scale)
		if h == 0 {
			return false
		}
		old := w.pic
		w.pic = cursorPic{from: img, scale: w.scale, handle: h}
		call(pSetCursor, h)
		old.drop()
		return true
	}
	call(pSetCursor, w.pic.handle)
	return true
}

type iconInfo struct {
	Icon        int32
	HotX, HotY  uint32
	Mask, Color uintptr
}

// makeCursor turns img into a pointer, as large as the rest of the window
// is drawn.
func makeCursor(img *nativeui.CursorImage, scale float64) uintptr {
	if img == nil || img.W < 1 || img.H < 1 || img.W > 256 || img.H > 256 || len(img.Pix) < img.W*img.H*4 {
		return 0
	}
	if scale < 1 {
		scale = 1
	}
	pw, ph := int(float64(img.W)*scale+0.5), int(float64(img.H)*scale+0.5)
	bi := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(pw), Height: -int32(ph), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	color := call(pCreateDIBSection, 0, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 || bits == nil {
		return 0
	}
	defer call(pDeleteObject, color)
	out := unsafe.Slice((*byte)(bits), pw*ph*4)
	for y := 0; y < ph; y++ {
		sy := y * img.H / ph
		for x := 0; x < pw; x++ {
			copy(out[(y*pw+x)*4:], img.Pix[(sy*img.W+x*img.W/pw)*4:][:4])
		}
	}
	// The alpha says what shows; the mask only has to be there. A mask row
	// is a whole number of 16-bit words.
	mask := make([]byte, (pw+15)/16*2*ph)
	m := call(pCreateBitmap, uintptr(pw), uintptr(ph), 1, 1, uintptr(unsafe.Pointer(&mask[0])))
	if m == 0 {
		return 0
	}
	defer call(pDeleteObject, m)
	ii := iconInfo{HotX: uint32(float64(img.HotX) * scale), HotY: uint32(float64(img.HotY) * scale), Mask: m, Color: color}
	return call(pCreateIconIndirect, uintptr(unsafe.Pointer(&ii)))
}
