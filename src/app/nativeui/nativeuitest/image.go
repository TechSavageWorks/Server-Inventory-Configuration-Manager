package nativeuitest

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"

	ui "serverinventory/src/app/nativeui"
)

// DrawImage implements ui.ImageDrawer: the picture goes into the SVG as a
// PNG, so previews show a console's screen as the window does.
func (s *SVGCanvas) DrawImage(r ui.Rect, im *ui.Image, smooth bool) {
	if im == nil || im.W == 0 || im.H == 0 || r.Empty() {
		return
	}
	img := image.NewNRGBA(image.Rect(0, 0, im.W, im.H))
	for i := 0; i+3 < len(im.Pix) && i+3 < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = im.Pix[i+2], im.Pix[i+1], im.Pix[i], 0xff
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return
	}
	rendering := "pixelated"
	if smooth {
		rendering = "auto"
	}
	fmt.Fprintf(&s.b, `<image x="%.2f" y="%.2f" width="%.2f" height="%.2f" preserveAspectRatio="none" style="image-rendering:%s" href="data:image/png;base64,%s"%s/>`,
		r.X, r.Y, r.W, r.H, rendering, base64.StdEncoding.EncodeToString(buf.Bytes()), s.clipAttr())
}
