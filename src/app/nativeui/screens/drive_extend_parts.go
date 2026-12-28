package screens

// The small shared parts drive_extend.go uses, taken unchanged from the
// native interface branch (rule 440). When that branch is merged, its own
// files declare them and this one goes.

import (
	"context"
	"fmt"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

type API interface {
	Get(ctx context.Context, path string, out any) error
	Post(ctx context.Context, path string, body, out any) error
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func pageSelect(opts []ui.Option, value string) *ui.Select {
	s := ui.NewSelect(opts, value, nil)
	s.PageLook = true
	return s
}

func endRow(kids ...ui.Widget) *ui.Box {
	b := ui.HBox(12, kids...)
	b.Align = ui.AlignEnd
	return b
}

func grow(w ui.Widget) ui.Widget { w.Base().Grow = 1; return w }

func formHelp(s string) *ui.Label {
	l := ui.Text(s, 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	return l
}

func formField(label string, w ui.Widget) ui.Widget {
	l := ui.Text(label, 12, ui.WeightSemibold, ui.ToneText)
	l.Wrap = true
	return ui.VBox(4, l, w)
}

func formInput(placeholder string, w float64) *ui.TextField {
	f := ui.NewTextField(placeholder, nil)
	f.Search, f.Height = false, 28
	if w > 0 {
		f.FixedW = w
	}
	return f
}

func formatCount(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return s
	}
	var out []string
	for len(s) > 3 {
		out = append([]string{s[len(s)-3:]}, out...)
		s = s[:len(s)-3]
	}
	return strings.Join(append([]string{s}, out...), ",")
}

type progressBar struct {
	ui.Node
	Pct int
	// Tone colors the fill (good, warning, danger); the accent otherwise.
	Tone string
}

func (b *progressBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 6} }
func (b *progressBar) Layout(_ *ui.Ctx, r ui.Rect)              { b.Bounds = r }
func (b *progressBar) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (b *progressBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, 3, x.Theme.Themed(ui.Hex("#e8edf4"), ui.TwinFill))
	w, at := r.W*float64(b.Pct)/100, r.X
	if b.Pct <= 0 {
		w, at = r.W*0.35, r.X+r.W*0.3
	}
	if w > 0 {
		col := x.Theme.Accent
		if t, ok := toneBar[b.Tone]; ok {
			col = t
		}
		c.FillRoundRect(ui.Rect{X: at, Y: r.Y, W: w, H: r.H}, 3, col)
	}
}

type ceDot struct {
	ui.Node
	col ui.Color
}

func (d *ceDot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 8, H: 8} }
func (d *ceDot) Layout(_ *ui.Ctx, r ui.Rect)      { d.Bounds = r }
func (d *ceDot) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (d *ceDot) Paint(_ *ui.Ctx, c ui.Canvas)     { c.FillRoundRect(d.Bounds, 2, d.col) }

var toneBar = map[string]ui.Color{"danger": ui.Hex("#c2413a"), "warning": ui.Hex("#d08a14"), "active": ui.Hex("#2563eb"), "good": ui.Hex("#1d8a52"), "muted": ui.Hex("#94a3b8")}
