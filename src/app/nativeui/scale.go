package nativeui

import "math"

// The page scales much of its type and spacing with the window (index.html
// :root): --fz for font sizes and --sp for spacing, both 0.82 and 0.7 up to
// about 1920x1080 and growing to 1 on larger windows. Widgets measured with
// calc(N*var(--fz)) or calc(N*var(--sp)) use Fz and Sp so they track the
// page at every window size.

// Fz is --fz for a window of w x h CSS pixels:
// clamp(0.82, min(0.28 + 0.028125vw, 0.2275 + 0.0564vh), 1).
func Fz(w, h float64) float64 {
	return clamp(math.Min(0.28+0.028125*w/100, 0.2275+0.0564*h/100), 0.82, 1)
}

// Sp is --sp: clamp(0.7, min(-0.2 + 0.046875vw, -0.287 + 0.094vh), 1).
func Sp(w, h float64) float64 {
	return clamp(math.Min(-0.2+0.046875*w/100, -0.287+0.094*h/100), 0.7, 1)
}

// Fz and Sp for this window (the page's values at 1366x768 when the
// window is not known yet).
func (x *Ctx) Fz() float64 {
	if x == nil || x.UI == nil || x.UI.size.W == 0 {
		return 0.82
	}
	return Fz(x.UI.size.W, x.UI.size.H)
}

func (x *Ctx) Sp() float64 {
	if x == nil || x.UI == nil || x.UI.size.W == 0 {
		return 0.7
	}
	return Sp(x.UI.size.W, x.UI.size.H)
}

// FzSize is max(min, n*fz), the page's usual font size rule.
func (x *Ctx) FzSize(n, min float64) float64 { return math.Max(min, n*x.Fz()) }

// ViewW is the window's width in CSS pixels (100vw); 1366 before it is known.
func (x *Ctx) ViewW() float64 {
	if x == nil || x.UI == nil || x.UI.size.W == 0 {
		return 1366
	}
	return x.UI.size.W
}

// ViewH is the window's height in CSS pixels (100vh); 768 before it is known.
func (x *Ctx) ViewH() float64 {
	if x == nil || x.UI == nil || x.UI.size.H == 0 {
		return 768
	}
	return x.UI.size.H
}

// ScaleText makes the text under w follow the window's scale, as the page's
// max(10.5px, calc(Npx*var(--fz))) does everywhere outside Jobs. A label
// that keeps its size there has a negative FzMin, and a size with odd
// hundredths (11.48) was measured in the page and is final.
func ScaleText(w Widget) {
	if w == nil {
		return
	}
	switch v := w.(type) {
	case *Label:
		if v.FzMin == 0 && v.Size*2 == math.Trunc(v.Size*2) {
			v.FzMin = 10.5
		}
	case *Checkbox:
		if v.FzMin == 0 {
			v.FzMin = 10.5
		}
		if v.Weight == 0 {
			v.Weight = WeightNormal
		}
	}
	for _, c := range w.Base().Children {
		ScaleText(c)
	}
}
