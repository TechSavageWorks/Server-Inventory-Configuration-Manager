//go:build windows

package nativeuitest

import (
	"os"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/win32"
)

// With NATIVE_PREVIEW_GDI set, previews are measured and drawn by the window's
// own GDI+/GDI code into PNG files: what the native window shows, pixel for
// pixel, for comparing with the Classic page.
func init() {
	if os.Getenv("NATIVE_PREVIEW_GDI") == "" {
		return
	}
	m, err := win32.NewBitmap(1, 1, 1)
	if err != nil {
		return
	}
	realMeasurer = func() ui.Canvas { return m.Canvas() }
	realRender = func(u *ui.UI, size ui.Size) ([]byte, error) {
		b, err := win32.NewBitmap(int(size.W), int(size.H), 1)
		if err != nil {
			return nil, err
		}
		defer b.Close()
		b.Paint(func(c ui.Canvas) { u.Paint(c) })
		return b.PNG()
	}
}
