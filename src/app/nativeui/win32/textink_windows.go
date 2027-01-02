//go:build windows

package win32

import (
	"math"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

// Edge thickens light text (white on a blue button, everything in the dark
// look); GDI doesn't, so the same words looked thinner here. After GDI drew a
// light text, thicken raises how much of its color each pixel holds. Dark
// text is as thick in both. Measured on Windows by TestTextInkAgainstEdge.

// inkCurve is the power that turns GDI's share of a text color into Edge's,
// by the color's luminance. 1 leaves the text as it is.
func inkCurve(col nativeui.Color) float64 {
	lin := func(v uint8) float64 { return math.Pow(float64(v)/255, 2.2) }
	y := 0.2126*lin(col.R) + 0.7152*lin(col.G) + 0.0722*lin(col.B)
	at := [][2]float64{{0, 1}, {0.2, 1}, {0.38, 0.87}, {0.45, 0.66}, {0.83, 0.6}, {1, 0.56}}
	for i := 1; i < len(at); i++ {
		if a, b := at[i-1], at[i]; y <= b[0] {
			return a[1] + (b[1]-a[1])*(y-a[0])/(b[0]-a[0])
		}
	}
	return at[len(at)-1][1]
}

// inkTable is inkCurve for col as a table of 256 shares, nil when the text
// stays as it is.
func (c *canvas) inkTable(col nativeui.Color) *[256]uint8 {
	col.A = 255
	if t, ok := c.inks[col]; ok {
		return t
	}
	var t *[256]uint8
	if g := inkCurve(col); g < 0.97 {
		t = new([256]uint8)
		for i := range t {
			t[i] = uint8(math.Round(255 * math.Pow(float64(i)/255, g)))
		}
	}
	if c.inks == nil || len(c.inks) > 500 {
		c.inks = map[nativeui.Color]*[256]uint8{}
	}
	c.inks[col] = t
	return t
}

// behind keeps the pixels of r before a text is drawn over them.
func (c *canvas) behind(r rect) rect {
	r.Left, r.Top, r.Right, r.Bottom = max(r.Left, 0), max(r.Top, 0), min(r.Right, c.w), min(r.Bottom, c.h)
	if n := len(c.clips); n > 0 {
		k := c.clips[n-1]
		r.Left, r.Top, r.Right, r.Bottom = max(r.Left, k.Left), max(r.Top, k.Top), min(r.Right, k.Right), min(r.Bottom, k.Bottom)
	}
	if c.bits == nil || r.Right <= r.Left || r.Bottom <= r.Top {
		return rect{}
	}
	call(pGdiFlush)
	all := unsafe.Slice((*uint32)(c.bits), int(c.w)*int(c.h))
	c.under = c.under[:0]
	for y := r.Top; y < r.Bottom; y++ {
		o := int(y) * int(c.w)
		c.under = append(c.under, all[o+int(r.Left):o+int(r.Right)]...)
	}
	return r
}

// thicken applies t to the text of color col drawn in r since behind.
func (c *canvas) thicken(r rect, col nativeui.Color, t *[256]uint8) {
	if r.Right <= r.Left {
		return
	}
	call(pGdiFlush)
	all := unsafe.Slice((*uint32)(c.bits), int(c.w)*int(c.h))
	w := int(r.Right - r.Left)
	for y := r.Top; y < r.Bottom; y++ {
		o := int(y)*int(c.w) + int(r.Left)
		now, was := all[o:o+w], c.under[int(y-r.Top)*w:][:w]
		for i, v := range now {
			if (v^was[i])&0xffffff != 0 {
				now[i] = thickPixel(was[i], v, col, t)
			}
		}
	}
}

// thickPixel is one pixel of it. ClearType gives each channel its own share;
// a channel in which text and background are nearly equal can't tell its
// share, so it takes the others' mean.
func thickPixel(was, now uint32, col nativeui.Color, t *[256]uint8) uint32 {
	fg := [3]int32{int32(col.B), int32(col.G), int32(col.R)}
	var bg, share [3]int32
	sum, n := int32(0), int32(0)
	for k := range fg {
		b := int32(was >> (8 * k) & 255)
		bg[k], share[k] = b, -1
		if d := fg[k] - b; d > 31 || d < -31 {
			s := 255 * (int32(now>>(8*k)&255) - b) / d
			share[k] = max(0, min(255, s))
			sum += share[k]
			n++
		}
	}
	if n == 0 {
		return now
	}
	out := now & 0xff000000
	for k := range fg {
		s := share[k]
		if s < 0 {
			s = sum / n
		}
		out |= uint32(bg[k]+(fg[k]-bg[k])*int32(t[s])/255) << (8 * k)
	}
	return out
}
