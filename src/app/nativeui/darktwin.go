package nativeui

import "math"

// The page keeps its light colors as the one source and builds the dark
// theme at run time (themeBuild in index.html, rule 150): every color of
// its first stylesheet gets a dark twin with its lightness turned over.
// The Stage design tokens carry their own dark values and are left alone.
// Colors the native window takes from the page's light rules go through
// the same mapping, so both windows show the same dark colors.

// TwinKind is how a color is used: text keeps enough light to read.
type TwinKind int

const (
	TwinFill TwinKind = iota
	TwinText
)

// IsDark reports whether t is the dark theme.
func (t Theme) IsDark() bool { return t.Name == "dark" }

func hsl(c Color) (h, s, l float64) {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	l = (mx + mn) / 2
	d := mx - mn
	if d != 0 {
		if l > 0.5 {
			s = d / (2 - mx - mn)
		} else {
			s = d / (mx + mn)
		}
		switch mx {
		case r:
			h = (g - b) / d
			if g < b {
				h += 6
			}
		case g:
			h = (b-r)/d + 2
		default:
			h = (r-g)/d + 4
		}
		h /= 6
	}
	return
}

func fromHSL(h, s, l float64, a uint8) Color {
	if s == 0 {
		v := uint8(math.Round(l * 255))
		return Color{v, v, v, a}
	}
	q := l + s - l*s
	if l < 0.5 {
		q = l * (1 + s)
	}
	p := 2*l - q
	f := func(t float64) uint8 {
		t = math.Mod(t+1, 1)
		var v float64
		switch {
		case t < 1.0/6:
			v = p + (q-p)*6*t
		case t < 0.5:
			v = q
		case t < 2.0/3:
			v = p + (q-p)*(2.0/3-t)*6
		default:
			v = p
		}
		return uint8(math.Round(v * 255))
	}
	return Color{f(h + 1.0/3), f(h), f(h - 1.0/3), a}
}

// DarkTwin is the page's themeMap: the dark color for a light one. See-
// through dark colors (overlays) keep their value.
func DarkTwin(c Color, kind TwinKind) Color {
	h, s, l := hsl(c)
	if c.A < 255 && l < 0.5 {
		return c
	}
	nl := 0.13 + (1-l)*0.78
	if kind == TwinText {
		nl = math.Max(nl, 0.68)
	}
	if nl < 0.32 {
		s *= 0.55
	}
	return fromHSL(h, s, nl, c.A)
}

// Themed returns c in light themes and its dark twin in dark ones.
func (t Theme) Themed(c Color, kind TwinKind) Color {
	if !t.IsDark() || c.A == 0 {
		return c
	}
	return DarkTwin(c, kind)
}

// Themed applies the page's rule for one CSS rule's colors: a vibrant
// middle-lightness fill with white text keeps both; otherwise the fill and
// border are mapped as fills and the text as text.
func (cc ChipColors) Themed(t Theme) ChipColors {
	if !t.IsDark() {
		return cc
	}
	if cc.Fill.A > 127 {
		_, s, l := hsl(cc.Fill)
		if l < 0.25 {
			return cc // already dark in the light look
		}
		if l > 0.28 && l < 0.62 && s > 0.25 {
			if _, _, il := hsl(cc.Ink); il > 0.88 {
				return ChipColors{cc.Ink, cc.Fill, t.Themed(cc.Border, TwinFill)}
			}
			return ChipColors{t.Themed(cc.Ink, TwinText), cc.Fill, t.Themed(cc.Border, TwinFill)}
		}
	}
	return ChipColors{t.Themed(cc.Ink, TwinText), t.Themed(cc.Fill, TwinFill), t.Themed(cc.Border, TwinFill)}
}
