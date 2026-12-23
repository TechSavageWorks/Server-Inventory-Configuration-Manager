//go:build windows

package win32

import (
	"math"
	"runtime"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

const (
	pixelFormat32bppRGB      = 0x00022009 // BGRX: the fourth byte is ignored
	interpolationNearest     = 5
	interpolationHighBilinar = 6
)

// DrawImage implements nativeui.ImageDrawer: GDI+ wraps the picture's own
// rows (no copy) for the one draw call, scaled into r in device pixels.
func (c *canvas) DrawImage(r nativeui.Rect, im *nativeui.Image, smooth bool) {
	if c.g == 0 || im == nil || im.W <= 0 || im.H <= 0 || len(im.Pix) < im.W*im.H*4 || r.Empty() {
		return
	}
	x0, y0 := math.Round(c.d(r.X)), math.Round(c.d(r.Y))
	x1, y1 := math.Round(c.d(r.Right())), math.Round(c.d(r.Bottom()))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	var bmp uintptr
	if call(pGdipCreateBitmapScan0, uintptr(im.W), uintptr(im.H), uintptr(im.W*4), pixelFormat32bppRGB,
		uintptr(unsafe.Pointer(&im.Pix[0])), uintptr(unsafe.Pointer(&bmp))) != 0 || bmp == 0 {
		return
	}
	mode := uintptr(interpolationNearest)
	if smooth && (int(x1-x0) != im.W || int(y1-y0) != im.H) {
		mode = interpolationHighBilinar
	}
	call(pGdipSetInterpolation, c.g, mode)
	c.smooth(false)
	call(pGdipDrawImageRectI, c.g, bmp, uintptr(int32(x0)), uintptr(int32(y0)), uintptr(int32(x1-x0)), uintptr(int32(y1-y0)))
	call(pGdipDisposeImage, bmp)
	runtime.KeepAlive(im)
}
