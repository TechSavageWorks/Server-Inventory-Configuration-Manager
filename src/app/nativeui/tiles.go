package nativeui

import (
	"math"
	"strings"
)

// StageTile is one tile of the stage strip (.kpi-tile.stage-tile): a big
// count, the stage's name, a short line under it, and optionally a "needs
// you" pill beside the count or, for the Needs you tile, the alert look
// with its warning dot.
type StageTile struct {
	Key   string
	Value string
	Label string
	Sub   string
	// Tip is the tile's tooltip.
	Tip string
	// Need is the small pill beside the count ("1 needs you").
	Need string
	// Alert is .tone-bad: warning-soft fill and a warning dot.
	Alert bool
	// Zero draws the count in ink-2 (.is-zero).
	Zero bool
	// Dim is .tone-muted: Needs you with nothing in it, gray and faded.
	Dim bool
}

// StageTiles is the strip of stage tiles above a list: equal tiles 8 px
// apart; one is selected and filters the list.
type StageTiles struct {
	Node
	Tiles    []*StageTile
	Selected string
	OnPick   func(key string)
	rects    []Rect
	hover    int
	press    int
}

// NewStageTiles makes the strip with the first tile selected.
func NewStageTiles(tiles ...*StageTile) *StageTiles {
	s := &StageTiles{Tiles: tiles, hover: -1, press: -1}
	if len(tiles) > 0 {
		s.Selected = tiles[0].Key
	}
	s.Focusable = true
	return s
}

// StageTileH is a tile's height on the page (8+22+2+15.6+2+14.3+8 and its
// border).
const StageTileH = 73.9

// stageNarrowH is a tile in a window up to 960 px wide, where the page draws
// a smaller count (8+18.7+2+15.6+2+14.3+8 and its border).
const stageNarrowH = 70.6

func stageNarrow(x *Ctx) bool {
	return x != nil && x.UI != nil && x.UI.size.W > 0 && x.UI.size.W <= 960
}

func stageTileH(x *Ctx) float64 {
	if stageNarrow(x) {
		return stageNarrowH
	}
	return StageTileH
}

func (s *StageTiles) Measure(x *Ctx, avail Size) Size { return Size{avail.W, stageTileH(x)} }

func (s *StageTiles) Layout(x *Ctx, r Rect) {
	s.Bounds = r
	s.rects = s.rects[:0]
	n := len(s.Tiles)
	if n == 0 {
		return
	}
	gap := 8.0
	if x != nil && x.UI != nil && x.UI.size.W > 0 && x.UI.size.W <= 1024 {
		gap = 6
	}
	w := (r.W - float64(n-1)*gap) / float64(n)
	for i := range s.Tiles {
		s.rects = append(s.rects, Rect{r.X + float64(i)*(w+gap), r.Y, w, stageTileH(x)})
	}
}

func (s *StageTiles) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	narrow := stageNarrow(x)
	val, topH := t.SansFont(20, 700), 22.0
	if narrow {
		val, topH = t.SansFont(17, 700), 18.7
	}
	lbl := t.SansFont(12, WeightSemibold)
	sub := t.SansFont(11, WeightNormal)
	need := t.SansFont(11, WeightSemibold)
	for i, tile := range s.Tiles {
		if i >= len(s.rects) {
			break
		}
		r := s.rects[i]
		fade := 1.0
		if tile.Dim {
			fade = 0.65
		}
		WithOpacity(c, fade, func() {
			bg, edge, ink, ink2 := t.Surface, t.LineToken, t.Ink, t.Ink2
			switch {
			case tile.Dim:
				bg = t.Surface2
			case tile.Key == s.Selected:
				bg, edge, ink = t.PrimarySoft, t.Primary, t.OnPrimarySoft
			case tile.Alert:
				bg, edge = t.WarningSoft, t.LineStrong
			case i == s.hover:
				bg = t.Surface2
			}
			c.FillRoundRect(r, 8, bg)
			c.StrokeRoundRect(r, 8, 1, edge)
			// A window zoomed in as far as it goes leaves a tile about 25 px:
			// the padding goes first, then the count is drawn smaller.
			side := 11.0
			if vw := c.MeasureText(val, tile.Value).W; vw > r.W-2*side {
				side = math.Max(3, math.Floor((r.W-vw)/2))
			}
			in := r.Inset(Insets{Top: 9, Right: side, Bottom: 9, Left: side})
			val := fontFor(c, val, tile.Value, in.W)
			label := tile.Label
			vc := ink
			if tile.Zero && tile.Key != s.Selected {
				vc = ink2
			}
			top := Rect{in.X, in.Y, in.W, topH}
			TextCentered(c, val, vc, in.X, top, tile.Value)
			if tile.Need != "" {
				// The page keeps only the number in a narrow window; the pill
				// never covers the count.
				text := tile.Need
				room := in.W - c.MeasureText(val, tile.Value).W - 4
				if n, _, ok := strings.Cut(text, " "); ok && (narrow || c.MeasureText(need, text).W+14 > room) {
					text = n
				}
				w := math.Ceil(c.MeasureText(need, text).W) + 12 + 2
				p := Rect{in.Right() - w, top.Y + (topH-17.4)/2, w, 17.4}
				need := need
				if w > room {
					// No room beside the count: it stands below it, in place
					// of the label (the tooltip has both).
					label = ""
					p.W = math.Min(w, in.W)
					p.X, p.Y = in.X, top.Bottom()+1
					need = fontFor(c, need, text, p.W-4)
				}
				c.FillRoundRect(p, p.H/2, t.WarningSoft)
				c.StrokeRoundRect(p, p.H/2, 1, t.LineStrong)
				TextCentered(c, need, t.WarningInk, p.X+(p.W-c.MeasureText(need, text).W)/2, p, text)
			}
			if tile.Alert && c.MeasureText(val, tile.Value).W+4+7 <= in.W {
				c.FillRoundRect(Rect{in.Right() - 7, top.Y + (topH-7)/2, 7, 7}, 3.5, t.Warning)
			}
			c.Text(lbl, ink, in.X, in.Y+topH+2+(15.6-c.MeasureText(lbl, "Ag").H)/2, TextFits(c, lbl, label, in.W))
			c.Text(sub, ink2, in.X, in.Y+topH+2+15.6+2+(14.3-c.MeasureText(sub, "Ag").H)/2, TextFits(c, sub, tile.Sub, in.W))
			if tile.Key == s.Selected && x.FocusVisible(s) {
				focusRing(c, x, r, 8)
			}
		})
	}
}

// fontFor is f, smaller when text is wider than w.
func fontFor(c Canvas, f Font, text string, w float64) Font {
	for f.Size > 7 && c.MeasureText(f, text).W > w {
		f.Size--
	}
	return f
}

func (s *StageTiles) at(p Point) int {
	for i, r := range s.rects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

// TipAt is the tooltip of the tile under p.
func (s *StageTiles) TipAt(p Point) string {
	if i := s.at(p); i >= 0 && i < len(s.Tiles) {
		return s.Tiles[i].Tip
	}
	return ""
}

func (s *StageTiles) pick(i int) {
	if i < 0 || i >= len(s.Tiles) {
		return
	}
	s.Selected = s.Tiles[i].Key
	if s.OnPick != nil {
		s.OnPick(s.Selected)
	}
}

func (s *StageTiles) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		if h := s.at(e.Pos); h != s.hover {
			s.hover = h
			x.Invalidate()
		}
		if s.hover >= 0 {
			s.Cursor = CursorHand
		} else {
			s.Cursor = CursorArrow
		}
	case MouseLeave:
		s.hover = -1
		x.Invalidate()
	case MouseDown:
		if e.Button == ButtonLeft {
			s.press = s.at(e.Pos)
			return s.press >= 0
		}
	case MouseUp:
		p := s.press
		s.press = -1
		if p >= 0 && p == s.at(e.Pos) {
			s.pick(p)
			x.Invalidate()
			return true
		}
	case KeyDown:
		cur := -1
		for i, t := range s.Tiles {
			if t.Key == s.Selected {
				cur = i
			}
		}
		switch e.Key {
		case KeyArrowRight:
			s.pick(min(cur+1, len(s.Tiles)-1))
		case KeyArrowLeft:
			s.pick(max(cur-1, 0))
		default:
			return false
		}
		x.Invalidate()
		return true
	}
	return false
}
