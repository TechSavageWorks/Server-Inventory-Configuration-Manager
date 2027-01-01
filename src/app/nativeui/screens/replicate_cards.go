package screens

import (
	"math"
	"strconv"

	ui "serverinventory/src/app/nativeui"
)

// DriveCards is .rp-cards with buildDriveCard's cards: one card a drive,
// up to three a row, each with its name, how it is copied, its badge, where
// it goes, the bar and percent, the amount, and the last copy with a cue.
type DriveCards struct {
	ui.Node
	Items []DriveItem
	// OnPick opens the drive's details (the Drive Inspector).
	OnPick func(key string)
	// Pane is the details pane the cards stand in, if any.
	Pane *ui.DetailsPane
	// Inspecting is the key of the drive the Drive Inspector is open on.
	Inspecting func() string
	hover      int
	rects      []ui.Rect
	// notes are where the notes on data that stays behind were drawn.
	notes map[int]ui.Rect
	// sents are where the texts that explain themselves on a hover were drawn.
	sents map[int]ui.Rect
	// halves are the amounts that stand for files missing or half written.
	halves map[int]ui.Rect
}

const (
	cardGap   = 8.0
	cardPadX  = 12.0
	cardPadY  = 11.0
	cardBaseH = 137.0
	// amountH is how high the amount's line is, which cardBaseH counts in.
	amountH = 16.0
)

// cardText is one text of a card's figures, from the figures' top left.
type cardText struct {
	at   ui.Rect
	font ui.Font
	ink  ui.Color
	text string
	tip  bool
}

// cardFigures is .rp-card-metrics in w: the amount with the speed at the
// right, and under them the time left with what was sent. A pair that does
// not fit on one line takes two, as the page's do.
func cardFigures(x *ui.Ctx, it DriveItem, w float64) (out []cardText, h float64) {
	t := x.Theme
	strong, rate := t.SansFont(11.5, ui.WeightSemibold), t.SansFont(11.5, ui.WeightSemibold)
	rateInk := ui.Hex("#1d4ed8")
	if it.RateMuted {
		rate, rateInk = t.SansFont(11.5, ui.WeightMedium), ui.Hex("#52647c")
	}
	small := t.SansFont(11, ui.WeightNormal)
	pair := func(lineH float64, a, b cardText) {
		if a.text == "" {
			a, b = b, cardText{}
		}
		aw := x.Measure(a.font, a.text).W
		a.at = ui.Rect{Y: h, W: math.Min(w, aw), H: lineH}
		if b.text == "" {
			out, h = append(out, a), h+lineH
			return
		}
		bw := math.Min(w, x.Measure(b.font, b.text).W)
		if aw+10+bw > w {
			h += lineH + 2
			b.at = ui.Rect{Y: h, W: bw, H: lineH}
		} else {
			b.at = ui.Rect{X: w - bw, Y: h, W: bw, H: lineH}
		}
		out, h = append(out, a, b), h+lineH
	}
	pair(amountH, cardText{font: strong, ink: ui.Hex("#101828"), text: it.Amount}, cardText{font: rate, ink: rateInk, text: it.Rate})
	if it.Eta != "" || it.Ctx != "" {
		h += 3
		pair(15, cardText{font: small, ink: ui.Hex("#344054"), text: it.Eta}, cardText{font: small, ink: ui.Hex("#52647c"), text: it.Ctx, tip: true})
	}
	return out, h
}

var cueInk = map[string]ui.Color{"danger": ui.Hex("#9b2c22"), "warn": ui.Hex("#74551f"), "good": ui.Hex("#1d6b43"), "muted": ui.Hex("#52647c"), "active": ui.Hex("#1d4ed8")}

// driveCue is the card's foot cue: Healthy, or Details in the badge's tone.
func driveCue(it DriveItem) (text, tone string) {
	switch {
	case it.Tone == "danger":
		return "Details ▸", "danger"
	case it.Tone == "warning" || it.Waiting > 0 || it.TechError != "" || it.Review:
		return "Details ▸", "warn"
	case it.Tone != "good":
		return "Details ▸", "muted"
	}
	return "Healthy", "good"
}

func driveHow(it DriveItem) string {
	if it.Pair != nil {
		return "Files"
	}
	return "Block copy"
}

// cols is how many cards stand in a row: three, two in a window up to
// 1280 wide, and one in a small window or a pane docked right.
func (d *DriveCards) cols(x *ui.Ctx) int {
	most := 3
	switch {
	case d.Pane != nil && d.Pane.DockedRight(x) || x.ViewW() <= 860:
		most = 1
	case x.ViewW() <= 1280:
		most = 2
	}
	n := len(d.Items)
	if n > most {
		n = most
	}
	if n < 1 {
		n = 1
	}
	return n
}

// rowH is how high the row starting at item from is, of n cards w wide.
func (d *DriveCards) rowH(x *ui.Ctx, from, n int, w float64) float64 {
	most := cardBaseH
	for i := from; i < from+n && i < len(d.Items); i++ {
		_, fh := cardFigures(x, d.Items[i], w-2*cardPadX)
		h := cardBaseH - amountH + fh
		if d.Items[i].Excluded != "" {
			h += 25
		}
		most = math.Max(most, h)
	}
	return most
}

func (d *DriveCards) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	n, h := d.cols(x), 0.0
	w := (avail.W - float64(n-1)*cardGap) / float64(n)
	for i := 0; i < len(d.Items); i += n {
		if i > 0 {
			h += cardGap
		}
		h += d.rowH(x, i, n, w)
	}
	return ui.Size{W: avail.W, H: h}
}

func (d *DriveCards) Layout(x *ui.Ctx, r ui.Rect) {
	d.Bounds = r
	n, y, h := d.cols(x), r.Y, 0.0
	w := (r.W - float64(n-1)*cardGap) / float64(n)
	d.rects = d.rects[:0]
	for i := range d.Items {
		if i%n == 0 {
			if i > 0 {
				y += h + cardGap
			}
			h = d.rowH(x, i, n, w)
		}
		d.rects = append(d.rects, ui.Rect{X: r.X + float64(i%n)*(w+cardGap), Y: y, W: w, H: h})
	}
}

var badgeColors = map[string]ui.ChipColors{
	"danger":  {Ink: ui.Hex("#9b2c22"), Fill: ui.Hex("#fff4f3"), Border: ui.Hex("#f1b3ad")},
	"warning": {Ink: ui.Hex("#74551f"), Fill: ui.Hex("#fff9ea"), Border: ui.Hex("#f0cf8a")},
	"good":    {Ink: ui.Hex("#1d6b43"), Fill: ui.Hex("#e9f6ee"), Border: ui.Hex("#a7d8b8")},
	"active":  {Ink: ui.Hex("#1d4ed8"), Fill: ui.Hex("#eff6ff"), Border: ui.Hex("#bfdbfe")},
	"muted":   {Ink: ui.Hex("#52647c"), Fill: ui.Hex("#f8f9fb"), Border: ui.Hex("#e4e8ef")},
}

// cardBadge is a card's badge: a muted one has a clearer edge than the pill
// that says how the drive is copied.
func cardBadge(tone string) ui.ChipColors {
	c := badgeColors[tone]
	if tone == "muted" {
		c.Fill, c.Border = ui.Hex("#f6f8fc"), ui.Hex("#d6dce5")
	}
	return c
}

// TipCard shows what of a drive stays behind, from the line under its name
// and from its note.
func (d *DriveCards) TipCard(p ui.Point) (ui.Widget, ui.Rect) {
	for i, r := range d.rects {
		if i >= len(d.Items) || !r.Contains(p) || d.Items[i].Ex == nil {
			continue
		}
		parts := []ui.Rect{{X: r.X + cardPadX, Y: r.Y + cardPadY + 26, W: r.W - 2*cardPadX, H: 15}}
		if n := d.notes[i]; n.W > 0 {
			parts = append(parts, n)
		}
		for _, at := range parts {
			if at.Contains(p) {
				return driveTipCard(d.Items[i]), at
			}
		}
	}
	return nil, ui.Rect{}
}

// TipAt is where a drive goes, in full, on the line under its name.
func (d *DriveCards) TipAt(p ui.Point) string {
	for i, r := range d.rects {
		at := ui.Rect{X: r.X + cardPadX, Y: r.Y + cardPadY + 26, W: r.W - 2*cardPadX, H: 15}
		if i < len(d.Items) && d.Items[i].Ex == nil && at.Contains(p) {
			return d.Items[i].Where
		}
		if n := d.sents[i]; i < len(d.Items) && n.W > 0 && n.Contains(p) {
			return d.Items[i].CtxTip
		}
		if h := d.halves[i]; i < len(d.Items) && h.W > 0 && h.Contains(p) {
			return d.Items[i].Half
		}
	}
	return ""
}

// pill draws a rounded label at x in row and returns its width.
func pill(x *ui.Ctx, c ui.Canvas, f ui.Font, text string, cc ui.ChipColors, at float64, row ui.Rect, padX float64) float64 {
	t := x.Theme
	w := c.MeasureText(f, text).W + 2*padX + 2
	b := ui.Rect{X: at, Y: row.Y, W: w, H: row.H}
	c.FillRoundRect(b, b.H/2, t.Themed(cc.Fill, ui.TwinFill))
	c.StrokeRoundRect(b, b.H/2, 1, t.Themed(cc.Border, ui.TwinFill))
	ui.TextCentered(c, f, t.Themed(cc.Ink, ui.TwinText), at+padX+1, b, text)
	return w
}

func (d *DriveCards) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	line := t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill)
	d.notes, d.sents, d.halves = map[int]ui.Rect{}, map[int]ui.Rect{}, map[int]ui.Rect{}
	open := ""
	if d.Inspecting != nil {
		open = d.Inspecting()
	}
	for i, it := range d.Items {
		r, picked := d.rects[i], open != "" && open == it.Key
		c.FillRoundRect(r, 9, t.Themed(ui.Hex("#ffffff"), ui.TwinFill))
		border := t.Themed(ui.Hex("#dbe3ed"), ui.TwinFill)
		if d.OnPick != nil && x.Hovered(d) && d.hover == i {
			border = t.Themed(ui.Hex("#9db8e6"), ui.TwinFill)
		}
		if picked {
			// .rp-card.is-selected: the border and a 1 px ring inside it.
			c.StrokeRoundRect(r, 9, 2, t.Themed(ui.Hex("#2563eb"), ui.TwinFill))
		} else {
			c.StrokeRoundRect(r, 9, 1, border)
		}
		in := ui.Rect{X: r.X + cardPadX, Y: r.Y + cardPadY, W: r.W - 2*cardPadX, H: r.H - 2*cardPadY}
		// Head: name, how, and the badge at the right.
		head := ui.Rect{X: in.X, Y: in.Y, W: in.W, H: 19}
		bf := t.SansFont(10.5, ui.WeightSemibold)
		tone := it.Tone
		if tone == "" {
			tone = "muted"
		}
		bw := c.MeasureText(bf, it.Badge).W + 18
		bw = math.Min(bw, in.W*0.5)
		if it.Badge != "" {
			pill(x, c, bf, ui.TextFits(c, bf, it.Badge, bw-18), cardBadge(tone), in.Right()-bw, head, 8)
		}
		nf := t.SansFont(12.5, ui.WeightBold)
		name := ui.TextFits(c, nf, it.Name, math.Max(30, in.W-bw-60))
		ui.TextCentered(c, nf, t.Themed(ui.Hex("#101828"), ui.TwinText), in.X, head, name)
		hx := in.X + c.MeasureText(nf, name).W + 6
		hf := t.SansFont(10.5, ui.WeightMedium)
		if hx+40 < in.Right()-bw {
			pill(x, c, hf, driveHow(it), badgeColors["muted"], hx, head, 7)
		}
		// Where it goes.
		wf := t.SansFont(11, ui.WeightNormal)
		where := ui.Rect{X: in.X, Y: in.Y + 26, W: in.W, H: 15}
		ui.TextCentered(c, wf, t.Themed(ui.Hex("#52647c"), ui.TwinText), in.X, where, ui.TextFits(c, wf, it.Where, in.W))
		// The bar and its percent.
		barRow := ui.Rect{X: in.X, Y: in.Y + 47, W: in.W, H: 16}
		pf := t.MonoFont(11, ui.WeightSemibold)
		pct := ""
		if !it.NoPct {
			pct = strconv.Itoa(int(math.Max(0, math.Min(100, float64(it.Pct))))) + "%"
		}
		pw := 0.0
		if pct != "" {
			pw = c.MeasureText(pf, pct).W + 9
			col := ui.Hex("#101828")
			switch tone {
			case "good":
				col = ui.Hex("#1d6b43")
			case "danger":
				col = ui.Hex("#9b2c22")
			}
			ui.TextCentered(c, pf, t.Themed(col, ui.TwinText), barRow.Right()-pw+9, barRow, pct)
		}
		bar := ui.Rect{X: in.X, Y: barRow.Y + 4, W: in.W - pw, H: 8}
		c.FillRoundRect(bar, 4, t.Themed(barBack, ui.TwinFill))
		c.StrokeRoundRect(bar, 4, 1, line)
		if !it.NoPct && it.Pct > 0 {
			col, ok := toneBar[tone]
			if !ok {
				col = toneBar["muted"]
			}
			c.FillRoundRect(ui.Rect{X: bar.X + 1, Y: bar.Y + 1, W: (bar.W - 2) * math.Min(100, float64(it.Pct)) / 100, H: 6}, 3, col)
		}
		// The figures, and the note on data that stays behind.
		figs, figH := cardFigures(x, it, in.W)
		for k, f := range figs {
			at := f.at.Offset(in.X, in.Y+68)
			if k == 0 && it.Half != "" {
				d.halves[i] = at
			}
			ui.TextCentered(c, f.font, t.Themed(f.ink, ui.TwinText), at.X, at, ui.TextFits(c, f.font, f.text, in.Right()-at.X))
			if f.tip && it.CtxTip != "" {
				d.sents[i] = at
			}
		}
		if it.Excluded != "" {
			ef := t.SansFont(10.5, ui.WeightNormal)
			ex := ui.Rect{X: in.X, Y: in.Y + 68 + figH + 5, W: math.Min(in.W, c.MeasureText(ef, it.Excluded).W+31), H: 20}
			d.notes[i] = ex
			c.FillRoundRect(ex, 10, t.Themed(ui.Hex("#f6f8fc"), ui.TwinFill))
			c.StrokeRoundRect(ex, 10, 1, line)
			ink := t.Themed(ui.Hex("#52647c"), ui.TwinText)
			ui.InfoMark(c, ui.Rect{X: ex.X + 6, Y: ex.Y + 4, W: 12, H: 12}, ink)
			ui.TextCentered(c, ef, ink, ex.X+23, ex, ui.TextFits(c, ef, it.Excluded, ex.W-29))
		}
		// The foot: the last copy, and the cue.
		foot := ui.Rect{X: in.X, Y: in.Bottom() - 23, W: in.W, H: 23}
		c.FillRect(ui.Rect{X: foot.X, Y: foot.Y, W: foot.W, H: 1}, line)
		ff := t.SansFont(10.5, ui.WeightNormal)
		cf := t.SansFont(10.5, ui.WeightSemibold)
		text := foot
		text.Y, text.H = foot.Y+8, 15
		cue, ct := driveCue(it)
		if picked {
			cue, ct = "Inspecting ▸", "active"
		}
		cw := c.MeasureText(cf, cue).W
		ui.TextCentered(c, cf, t.Themed(cueInk[ct], ui.TwinText), in.Right()-cw, text, cue)
		ui.TextCentered(c, ff, t.Themed(ui.Hex("#52647c"), ui.TwinText), in.X, text, ui.TextFits(c, ff, it.Last, in.W-cw-12))
	}
}

func (d *DriveCards) Event(x *ui.Ctx, e *ui.Event) bool {
	at := -1
	for i, r := range d.rects {
		if r.Contains(e.Pos) {
			at = i
		}
	}
	if d.OnPick == nil {
		return false
	}
	switch e.Kind {
	case ui.MouseMove:
		if at != d.hover {
			d.hover = at
			x.Invalidate()
		}
		return at >= 0
	case ui.MouseDown:
		return at >= 0
	case ui.MouseUp:
		if at >= 0 {
			d.OnPick(d.Items[at].Key)
		}
		return at >= 0
	}
	return false
}

// KeyParts are the drives' cards.
func (d *DriveCards) KeyParts() []ui.Rect {
	if d.OnPick == nil {
		return nil
	}
	return d.rects
}
