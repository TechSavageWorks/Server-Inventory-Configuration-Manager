package nativeui

import "math"

// FillGradient fills r, its corners rounded by tl, tr, br and bl, with CSS
// linear-gradient(deg, from, to). It draws bands one color step apart, so
// the soft panel tints of the page come out the same on every canvas.
func FillGradient(c Canvas, r Rect, tl, tr, br, bl, deg float64, from, to Color) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	poly := roundedPoly(r, tl, tr, br, bl)
	c.FillPath([][]Point{poly}, from)
	diff := func(a, b uint8) float64 { return math.Abs(float64(a) - float64(b)) }
	n := math.Min(32, math.Max(diff(from.R, to.R), math.Max(diff(from.G, to.G), diff(from.B, to.B))))
	sin, cos := math.Sincos(deg * math.Pi / 180)
	dx, dy := sin, -cos
	length := math.Abs(r.W*sin) + math.Abs(r.H*cos)
	mx, my := r.X+r.W/2, r.Y+r.H/2
	// Each band reaches to the far end and the next one covers it, so no
	// seam shows between two of them.
	for i := 1.0; i <= n; i++ {
		poly = cutPoly(poly, func(p Point) float64 {
			return ((p.X-mx)*dx+(p.Y-my)*dy)/length + 0.5 - (i-0.5)/n
		})
		if len(poly) < 3 {
			return
		}
		c.FillPath([][]Point{poly}, Mix(to, i/n, from))
	}
}

// GradientStop is a color at a share (0..1) of a gradient's way.
type GradientStop struct {
	At    float64
	Color Color
}

// FillStops is FillGradient with any number of stops, as CSS gives them.
func FillStops(c Canvas, r Rect, tl, tr, br, bl, deg float64, stops []GradientStop) {
	if r.W <= 0 || r.H <= 0 || len(stops) == 0 {
		return
	}
	poly := roundedPoly(r, tl, tr, br, bl)
	c.FillPath([][]Point{poly}, stops[0].Color)
	sin, cos := math.Sincos(deg * math.Pi / 180)
	length := math.Abs(r.W*sin) + math.Abs(r.H*cos)
	mx, my := r.X+r.W/2, r.Y+r.H/2
	diff := func(a, b uint8) float64 { return math.Abs(float64(a) - float64(b)) }
	for k := 1; k < len(stops); k++ {
		a, b := stops[k-1], stops[k]
		n := math.Min(32, math.Max(1, math.Max(diff(a.Color.R, b.Color.R), math.Max(diff(a.Color.G, b.Color.G), diff(a.Color.B, b.Color.B)))))
		for i := 1.0; i <= n; i++ {
			at := a.At + (b.At-a.At)*(i-0.5)/n
			poly = cutPoly(poly, func(p Point) float64 {
				return ((p.X-mx)*sin-(p.Y-my)*cos)/length + 0.5 - at
			})
			if len(poly) < 3 {
				return
			}
			c.FillPath([][]Point{poly}, Mix(b.Color, i/n, a.Color))
		}
	}
}

func roundedPoly(r Rect, tl, tr, br, bl float64) []Point {
	var out []Point
	corner := func(cx, cy, rad, start float64) {
		if rad <= 0 {
			out = append(out, Point{cx, cy})
			return
		}
		for i := 0.0; i <= 8; i++ {
			s, c := math.Sincos(start + i*math.Pi/16)
			out = append(out, Point{cx + rad*c, cy + rad*s})
		}
	}
	corner(r.X+tl, r.Y+tl, tl, math.Pi)
	corner(r.Right()-tr, r.Y+tr, tr, 1.5*math.Pi)
	corner(r.Right()-br, r.Bottom()-br, br, 0)
	corner(r.X+bl, r.Bottom()-bl, bl, math.Pi/2)
	return out
}

// cutPoly keeps the part of a convex polygon where side is not negative.
func cutPoly(p []Point, side func(Point) float64) []Point {
	var out []Point
	for i, a := range p {
		b := p[(i+1)%len(p)]
		sa, sb := side(a), side(b)
		if sa >= 0 {
			out = append(out, a)
		}
		if (sa < 0) != (sb < 0) {
			t := sa / (sa - sb)
			out = append(out, Point{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t})
		}
	}
	return out
}
