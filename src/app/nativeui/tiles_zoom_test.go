package nativeui_test

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// textSpy notes where each text is drawn.
type textSpy struct {
	ui.Canvas
	at []ui.Rect
}

func (s *textSpy) Text(f ui.Font, c ui.Color, x, y float64, t string) {
	if t != "" {
		m := s.MeasureText(f, t)
		s.at = append(s.at, ui.Rect{X: x, Y: y, W: m.W, H: m.H})
	}
	s.Canvas.Text(f, c, x, y, t)
}

// At the largest zoom on a small screen a tile is about 25 px wide: the
// counts stay inside their own tile and off each other.
func TestStageTilesNeverOverlap(t *testing.T) {
	for _, w := range []float64{205, 260, 341, 480, 700, 1000} {
		tiles := ui.NewStageTiles(
			&ui.StageTile{Key: "all", Value: "165", Label: "All", Sub: "Everything"},
			&ui.StageTile{Key: "new", Value: "13", Label: "New", Sub: "Not copied"},
			&ui.StageTile{Key: "copy", Value: "0", Label: "Copying", Sub: "Now", Zero: true, Need: "43 need you"},
			&ui.StageTile{Key: "sync", Value: "44", Label: "In sync", Sub: "Kept up", Need: "2 need you"},
			&ui.StageTile{Key: "test", Value: "4", Label: "Tested", Sub: "Ready"},
			&ui.StageTile{Key: "cut", Value: "4", Label: "Cut over", Sub: "Done"},
			&ui.StageTile{Key: "attention", Value: "45", Label: "Needs you", Sub: "Look", Alert: true})
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), tiles)
		u.Resize(ui.Size{W: w, H: 100})
		tiles.Layout(&u.Ctx, ui.Rect{W: w, H: 74})
		spy := &textSpy{Canvas: u.Ctx.Host.Measurer()}
		tiles.Paint(&u.Ctx, spy)
		if len(spy.at) == 0 {
			t.Fatal("nothing drawn")
		}
		gap := 6.0
		one := (w - 6*gap) / 7
		for i, r := range spy.at {
			n := int(r.X / (one + gap))
			if end := float64(n)*(one+gap) + one; w <= 1000 && r.Right() > end+0.5 {
				t.Errorf("%v px: text %d at %v passes its tile's end %v", w, i, r, end)
			}
			for _, o := range spy.at[:i] {
				if r.X < o.Right()-0.5 && o.X < r.Right()-0.5 && r.Y < o.Bottom()-6 && o.Y < r.Bottom()-6 {
					t.Errorf("%v px: %v lies on %v", w, r, o)
				}
			}
		}
	}
}
