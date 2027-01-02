package nativeui

import (
	"math"
	"strings"
)

// Tone picks one of the theme's text colors.
type Tone int

const (
	ToneText Tone = iota
	ToneMuted
	ToneFaint
	ToneAccent
	ToneGood
	ToneWarn
	ToneBad
)

// Color returns the tone's color in t.
func (tone Tone) Color(t Theme) Color {
	switch tone {
	case ToneMuted:
		// The page's quiet text (.migrate-help, .vm-check, .dp-hint and the
		// like); var(--muted) itself is Theme.Muted.
		return t.Themed(Hex("#52647c"), TwinText)
	case ToneFaint:
		return t.Faint
	case ToneAccent:
		return t.Accent
	case ToneGood:
		return t.Good
	case ToneWarn:
		return t.Warn
	case ToneBad:
		// The page's messages (.migrate-inline-status.error and the like).
		return t.Themed(Hex("#a33b3b"), TwinText)
	}
	return t.Text
}

// LocalText is what the page's el() does with every text it shows: the
// screens set it to write UTC times in messages as local ones.
var LocalText = func(s string) string { return s }

// Label is text. With Wrap it breaks at spaces to its width (pre-wrap keeps
// line breaks); otherwise it is one line cut with an ellipsis.
type Label struct {
	Node
	Text   string
	Size   float64
	Weight int
	Mono   bool
	Tone   Tone
	// ColorFn overrides Tone.
	ColorFn func(x *Ctx) Color
	Wrap    bool
	// LineHeight is the CSS line-height factor (1.5 by default).
	LineHeight float64
	// Upper draws in capitals (text-transform:uppercase) with Spacing letter-spacing.
	Upper   bool
	Spacing float64
	// FzMin scales Size with the window as the page's
	// max(FzMin px, calc(Size*var(--fz))) does; 0 keeps Size fixed.
	FzMin float64
	// Center centers each wrapped line in the label's width (text-align:center).
	Center bool
	// Right ends each wrapped line at the label's right edge.
	Right bool
	// MinLines keeps room for that many wrapped lines (CSS min-height).
	MinLines int
	lines    []string
	laid     string // the words lines hold
}

// Text makes a label of size px in the muted/normal tone.
func Text(s string, size float64, weight int, tone Tone) *Label {
	return &Label{Text: s, Size: size, Weight: weight, Tone: tone}
}

func (l *Label) font(x *Ctx) Font {
	size := l.Size
	if size == 0 {
		size = 13
	}
	if l.FzMin > 0 {
		size = x.FzSize(size, l.FzMin)
	}
	w := l.Weight
	if w == 0 {
		w = WeightNormal
	}
	if l.Mono {
		return x.Theme.MonoFont(size, w)
	}
	return x.Theme.SansFont(size, w)
}

func (l *Label) lh(f Font) float64 {
	if l.LineHeight > 0 {
		return f.Size * l.LineHeight
	}
	return LineHeight(f)
}

func (l *Label) shown() string {
	s := LocalText(l.Text)
	if l.Upper {
		return strings.ToUpper(s)
	}
	return s
}

func (l *Label) Measure(x *Ctx, avail Size) Size {
	f := l.font(x)
	if !l.Wrap {
		return Size{x.Measure(f, l.shown()).W + l.spacing(l.shown()), l.lh(f)}
	}
	w := avail.W
	if math.IsInf(w, 1) || w <= 0 {
		w = 100000
	}
	lines := wrapText(x, f, l.shown(), w)
	widest := 0.0
	for _, s := range lines {
		widest = math.Max(widest, x.Measure(f, s).W)
	}
	return Size{widest, l.lh(f) * math.Max(float64(len(lines)), float64(l.MinLines))}
}

// LastLine is where the label's last line ends when it wraps at w, how many
// lines it takes and how high one is: what follows the last word needs it.
func (l *Label) LastLine(x *Ctx, w float64) (end float64, lines int, lineH float64) {
	f := l.font(x)
	if !l.Wrap {
		return math.Min(w, x.Measure(f, l.shown()).W), 1, l.lh(f)
	}
	if math.IsInf(w, 1) || w <= 0 {
		w = 100000
	}
	ls := wrapText(x, f, l.shown(), w)
	if len(ls) == 0 {
		return 0, 0, l.lh(f)
	}
	return x.Measure(f, ls[len(ls)-1]).W, len(ls), l.lh(f)
}

func (l *Label) spacing(s string) float64 { return l.Spacing * float64(len([]rune(s))) }

func (l *Label) Layout(x *Ctx, r Rect) {
	l.Bounds = r
	if l.Wrap {
		l.laid = l.shown()
		l.lines = wrapText(x, l.font(x), l.laid, r.W)
	}
}

func (l *Label) Paint(x *Ctx, c Canvas) {
	f := l.font(x)
	col := l.Tone.Color(x.Theme)
	if l.ColorFn != nil {
		col = l.ColorFn(x)
	}
	if l.Disabled {
		col = col.WithAlpha(0.45)
	}
	lh := l.lh(f)
	pad := (lh - c.MeasureText(f, "Ag").H) / 2
	if !l.Wrap {
		s := l.shown()
		if l.Spacing != 0 {
			TextSpaced(c, f, col, l.Bounds.X, l.Bounds.Y+(l.Bounds.H-lh)/2+pad, s, l.Spacing)
			return
		}
		c.Text(f, col, l.Bounds.X, l.Bounds.Y+(l.Bounds.H-lh)/2+pad, TextFits(c, f, s, l.Bounds.W+0.5))
		return
	}
	if s := l.shown(); s != l.laid { // set since the last layout: never the old words
		l.laid = s
		l.lines = wrapText(x, f, s, l.Bounds.W)
	}
	y := l.Bounds.Y
	for _, s := range l.lines {
		lx := l.Bounds.X
		if l.Center {
			lx += math.Max(0, (l.Bounds.W-c.MeasureText(f, s).W)/2)
		}
		if l.Right {
			lx += math.Max(0, l.Bounds.W-c.MeasureText(f, s).W)
		}
		c.Text(f, col, lx, y+pad, s)
		y += lh
	}
}

func (l *Label) Event(*Ctx, *Event) bool { return false }

// wrapText breaks s into lines no wider than w (overflow-wrap:anywhere for long words).
// WrapText breaks s into lines no wider than w, as a wrapping label does.
func WrapText(x *Ctx, f Font, s string, w float64) []string { return wrapText(x, f, s, w) }

func wrapText(x *Ctx, f Font, s string, w float64) []string {
	var out []string
	for _, para := range strings.Split(LocalText(s), "\n") {
		words := strings.Split(para, " ")
		line := ""
		for _, word := range words {
			try := word
			if line != "" {
				try = line + " " + word
			}
			if x.Measure(f, try).W <= w || line == "" && x.Measure(f, word).W <= w {
				line = try
				continue
			}
			for n := hyphenBreak(word, len(word)); n > 0; n = hyphenBreak(word, n) {
				part := word[:n]
				if line != "" {
					part = line + " " + part
				}
				if x.Measure(f, part).W <= w {
					line, word = part, word[n:]
					break
				}
			}
			if line != "" {
				out = append(out, line)
			}
			line = ""
			for x.Measure(f, word).W > w && len([]rune(word)) > 1 {
				r := []rune(word)
				n := len(r) - 1
				for n > 1 && x.Measure(f, string(r[:n])).W > w {
					n--
				}
				out = append(out, string(r[:n]))
				word = string(r[n:])
			}
			line = word
		}
		out = append(out, line)
	}
	return out
}

// hyphenBreak is the last place before n where a line may end inside word:
// after a hyphen with something on both sides, as browsers do.
func hyphenBreak(word string, n int) int {
	for i := n - 1; i > 1; i-- {
		c := word[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if word[i-1] == '-' && letter {
			return i
		}
	}
	return 0
}

// ButtonKind is the .btn variant.
type ButtonKind int

const (
	BtnDefault ButtonKind = iota
	BtnPrimary
	BtnGhost
	BtnDanger
	// BtnInverse is the color picker's Apply: text-colored background
	// with panel-colored text and no hover change.
	BtnInverse
	// BtnSecondary is the page's .secondary-button: surface fill,
	// line-strong edge, ink text; surface-2 on hover.
	BtnSecondary
)

// Button is .btn (with .small, .primary, .ghost, .danger and .selected).
type Button struct {
	Node
	// PageFill gives a secondary button the :root surface and strong line,
	// also where the screen is not in the Stage look (the Log buttons).
	PageFill bool
	// BodyInk draws a secondary button's words in the body color (Browse and
	// the log summaries); it shows only in the dark look.
	BodyInk bool
	// Ink, when set, is a secondary button's own text color.
	Ink   Color
	Text  string
	Icon  string
	Kind  ButtonKind
	Small bool
	// Data is what the button acts on when a menu offers more ways to do
	// it (a console's VM).
	Data any
	// Selected is the toggle's open look (.btn.selected, aria-pressed).
	Selected bool
	// Pressed, when set, is a secondary button's own look while Selected
	// (.preset-button and the Extend window's sizes).
	Pressed *ChipColors
	// Face, when set, is a primary button's own look, FaceHover its fill
	// under the mouse, and Radius its corners (#dsCopy).
	Face      *ChipColors
	FaceHover Color
	Radius    float64
	// Active is the chosen one of a row of secondary buttons
	// (.ri-set-button.active): a blue edge and tint, the text as it was.
	Active bool
	// IconOnly draws only the icon (the editor's icon toolbar).
	IconOnly bool
	// PreserveTextWidth keeps the existing text target width when the button
	// changes to an icon face (for example, the collapsed navigation rail).
	PreserveTextWidth bool
	OnClick           func()
	// Height overrides min-height (the target bar's 40 px buttons).
	Height float64
	// ExactHeight makes Height the height, as a CSS height does.
	ExactHeight bool
	// PageLook draws a disabled primary button as the page does (solid
	// surface-3 with ink-2 text) instead of faded.
	PageLook bool
	// Compact is the Text Editor toolbar's button (editorToolButton): 28 px
	// high with 4 px 8 px padding, a 16 px icon, 11 px text and a 6 px
	// radius; IconOnly makes it 34 px wide.
	Compact bool
	// Chevron adds the small ▾ after the text (.dp-task-more).
	Chevron bool
	// MutedText draws an idle ghost button's text muted (the editor's More).
	MutedText bool
	// Dim is the opacity a disabled button is drawn with on top of its
	// disabled colors (the drive window's 0.58).
	Dim float64
	// FontSize overrides the text size (the sidebar's 12 px Search).
	FontSize float64
	// PadX overrides the horizontal padding (.packet-start-big's 18 px).
	PadX float64
	// Weight overrides the text weight (.ux-command-close's 400).
	Weight int
	// IconSize and Gap override the icon's size and its gap to the text
	// (.table-width-reset: 11 px, 4 px).
	IconSize, Gap float64
	// Pull draws the icon that far left of its place (margin-left:-2px).
	Pull float64
	// IconFn draws the icon in place of a named one (the updater's own).
	IconFn func(c Canvas, r Rect, col Color)
	// IconEnd puts the icon after the text (Review changes' arrow).
	IconEnd bool
	// ClassicLook draws the button in the look outside Jobs, in Jobs too.
	ClassicLook bool
	// DangerFill is a primary button's .danger-primary look (#c2412d,
	// #a63523 on hover) for steps that shut a server down.
	DangerFill bool
	// Left is a button in a stacked action list: its text starts at the
	// left and wraps when it is too long for the button.
	Left  bool
	lines []string
}

// NewButton makes a default button.
func NewButton(text, icon string, kind ButtonKind, onClick func()) *Button {
	b := &Button{Text: text, Icon: icon, Kind: kind, OnClick: onClick}
	b.Focusable, b.Cursor, b.Label = true, CursorHand, text
	return b
}

// WordIcon gives b the icon its words call for, if there is one, placed as
// the page's buttons have it (.btn-ico).
func (b *Button) WordIcon() *Button {
	if ic := IconFor(b.Text); HasIcon(ic) {
		b.Icon, b.IconSize, b.Gap, b.Pull = ic, 14, 3.5, 2
	}
	return b
}

func (b *Button) font(x *Ctx) Font {
	if b.FontSize > 0 {
		w := WeightSemibold
		if b.Weight > 0 {
			w = b.Weight
		}
		return x.Theme.SansFont(b.FontSize, w)
	}
	if b.Small || b.Compact {
		return x.Theme.SansFont(11, WeightSemibold)
	}
	return x.Theme.SansFont(12, WeightSemibold)
}

func (b *Button) metrics() (padV, padH, minH, gap, icon float64) {
	padV, padH, minH, gap, icon = b.baseMetrics()
	if b.IconSize > 0 {
		icon = b.IconSize
	}
	if b.Gap > 0 {
		gap = b.Gap
	}
	return
}

func (b *Button) baseMetrics() (padV, padH, minH, gap, icon float64) {
	if b.Compact {
		return 4, 8, 28, 6, 16
	}
	if b.Small {
		h := 29.0
		if b.Height > 0 {
			h = b.Height
		}
		if b.PadX > 0 {
			return 5, b.PadX, h, 7, 15
		}
		return 5, 9, h, 7, 15
	}
	h := 36.0
	if b.Height > 0 {
		h = b.Height
	}
	if b.PadX > 0 {
		return 8, b.PadX, h, 7, 18
	}
	return 8, 12, h, 7, 18
}

func (b *Button) hasIcon() bool { return b.IconFn != nil || HasIcon(b.Icon) }

func (b *Button) Measure(x *Ctx, avail Size) Size {
	padV, padH, minH, gap, icon := b.metrics()
	w := 2*padH + 2
	if b.IconOnly && b.PreserveTextWidth {
		w += x.Measure(b.font(x), b.Text).W
	} else {
		if b.hasIcon() {
			w += icon - b.Pull
		}
		if b.Text != "" && !b.IconOnly {
			if b.hasIcon() {
				w += gap
			}
			w += x.Measure(b.font(x), b.Text).W
		}
	}
	if b.Chevron {
		w += x.Measure(b.caretFont(x), caretMark).W
	}
	h := math.Max(minH, LineHeight(b.font(x))+2*padV+2)
	if b.ExactHeight && b.Height > 0 {
		h = b.Height
	}
	if b.Compact {
		h = minH
		if b.IconOnly {
			w = 34
		}
	}
	if b.IconOnly {
		w = math.Max(w, h)
	}
	if b.Left && !math.IsInf(avail.W, 1) {
		h = math.Max(h, float64(len(b.wrap(x, avail.W)))*b.lineH()+2)
	}
	return Size{math.Ceil(w), h}
}

func (b *Button) lineH() float64 { return 1.2 * b.FontSize }

// wrap is a Left button's text in the lines a button w wide needs.
func (b *Button) wrap(x *Ctx, w float64) []string {
	_, padH, _, _, _ := b.metrics()
	return wrapText(x, b.font(x), b.Text, w-2*padH-2)
}

func (b *Button) Layout(x *Ctx, r Rect) {
	b.Bounds = r
	if b.Left {
		b.lines = b.wrap(x, r.W)
	}
}

func (b *Button) colors(x *Ctx) (bg, border, fg Color) {
	t := x.Theme
	if b.ClassicLook {
		t = t.Classic()
	}
	hover := x.Hovered(b) && !b.Disabled
	bg, border, fg = t.Panel2, t.Border, t.Text
	switch b.Kind {
	case BtnPrimary:
		bg, border, fg = t.Accent, t.Accent, t.PrimaryText
		if b.DangerFill {
			bg, border = Hex("#c2412d"), Hex("#c2412d")
			if hover {
				bg, border = Hex("#a63523"), Hex("#a63523")
			}
			return
		}
		if b.Face != nil {
			bg, border, fg = b.Face.Fill, b.Face.Border, b.Face.Ink
			if hover {
				bg = b.FaceHover
			}
			return
		}
		if hover {
			bg, border = t.PrimaryHover, t.PrimaryHover
		}
		return
	case BtnInverse:
		return t.Text, t.Text, t.Panel
	case BtnSecondary, BtnDanger:
		// The page's "secondary-button danger-button" looks like any other
		// secondary button; only its place and words set it apart. In the
		// dark look it is reddish, but not in Jobs.
		bg, border, fg = t.Surface, t.LineStrong, t.ButtonInk
		if b.Kind == BtnDanger && t.IsDark() && !t.IsStage() {
			bg = DarkTwin(Hex("#fffafa"), TwinFill)
		}
		if b.PageFill {
			bg, border = t.Page().Surface, t.Page().LineStrong
		}
		if b.BodyInk {
			fg = t.BodyInk()
		}
		if b.Ink.A > 0 {
			fg = t.Themed(b.Ink, TwinText)
		}
		if b.Selected {
			bg, border, fg = t.PrimarySoft, t.Primary, t.Primary
			if b.Pressed != nil {
				cc := b.Pressed.Themed(t)
				return cc.Fill, cc.Border, cc.Ink
			}
		}
		if b.Active {
			return t.Themed(Hex("#eaf2fb"), TwinFill), t.Themed(Hex("#2f6fb2"), TwinText), fg
		}
		if hover {
			bg = t.Surface2
		}
		return
	case BtnGhost:
		bg = Transparent
		if b.MutedText {
			fg = t.Muted
		}
	}
	if b.Selected {
		bg, border, fg = t.AccentBg, t.Accent, t.Accent
	}
	if hover {
		bg, border = t.Hover, t.Faint
	}
	return
}

func (b *Button) Paint(x *Ctx, c Canvas) {
	if b.Disabled && b.Dim > 0 {
		WithOpacity(c, b.Dim, func() { b.paint(x, c) })
		return
	}
	b.paint(x, c)
}

func (b *Button) paint(x *Ctx, c Canvas) {
	bg, border, fg := b.colors(x)
	if b.Disabled && b.Kind == BtnPrimary && b.PageLook {
		// html body .primary-button:disabled, and its dark twins.
		t := x.Theme
		bg, border, fg = t.Surface3, t.Page().LineStrong, t.Ink2
		if t.IsDark() {
			bg, fg = DarkTwin(Hex("#c3cbd8"), TwinFill), DarkTwin(Hex("#ffffff"), TwinText)
		}
	} else if b.Disabled {
		// opacity:.5 on the whole button: the text fades into what is
		// behind the button (a panel), not into the button's own fill.
		bg, border, fg = bg.WithAlpha(0.5), border.WithAlpha(0.5), Mix(fg, 0.5, x.Theme.Panel)
	}
	r := b.Bounds
	rad := 7.0
	if b.Compact || b.ExactHeight || b.Left {
		rad = 6
	}
	if b.Radius > 0 {
		rad = b.Radius
	}
	c.FillRoundRect(r, rad, bg)
	c.StrokeRoundRect(r, rad, 1, border)
	_, _, _, gap, icon := b.metrics()
	f := b.font(x)
	content, caret := 0.0, 0.0
	if b.hasIcon() {
		content += icon - b.Pull
	}
	tw := 0.0
	if b.Text != "" && !b.IconOnly {
		tw = c.MeasureText(f, b.Text).W
		if b.hasIcon() {
			content += gap
		}
		content += tw
	}
	if b.Chevron {
		caret = c.MeasureText(b.caretFont(x), caretMark).W
		content += caret
	}
	px := r.X + math.Max(1, (r.W-content)/2)
	if b.Left {
		_, padH, _, _, _ := b.metrics()
		lh := b.lineH()
		y := r.Y + (r.H-lh*float64(len(b.lines)))/2
		for i, l := range b.lines {
			TextCentered(c, f, fg, r.X+1+padH, Rect{r.X, y + float64(i)*lh, r.W, lh}, l)
		}
		tw = 0
	}
	if b.hasIcon() && b.IconEnd {
		b.drawIcon(c, Rect{px + tw + gap, r.Y + (r.H-icon)/2, icon, icon}, fg)
	} else if b.hasIcon() {
		px -= b.Pull
		ir := Rect{px, r.Y + (r.H-icon)/2, icon, icon}
		b.drawIcon(c, ir, fg)
		px += icon + gap
	}
	if tw > 0 {
		avail := r.Right() - px - 1
		if b.Chevron {
			avail -= caret
		}
		TextCentered(c, f, fg, px, r, TextFits(c, f, b.Text, avail))
		px += math.Min(tw, avail)
	}
	if b.Chevron {
		TextCentered(c, b.caretFont(x), fg, px, r, caretMark)
	}
	if x.FocusVisible(b) {
		focusRing(c, x, r, rad)
	}
}

const caretMark = " ▾"

func (b *Button) caretFont(x *Ctx) Font {
	f := b.font(x)
	f.Size *= 0.85
	return f
}

func (b *Button) drawIcon(c Canvas, r Rect, col Color) {
	if b.IconFn != nil {
		b.IconFn(c, r, col)
		return
	}
	Icon(c, b.Icon, r, col)
}

func focusRing(c Canvas, x *Ctx, r Rect, rad float64) {
	putRing(c, x, focusMark{Rect{r.X - 3, r.Y - 3, r.W + 6, r.H + 6}, rad + 3, x.Theme.Accent})
}

func (b *Button) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseDown:
		return e.Button == ButtonLeft
	case MouseUp:
		if e.Button == ButtonLeft && b.Bounds.Contains(e.Pos) && b.OnClick != nil {
			b.OnClick()
		}
		return true
	case KeyDown:
		// A modified Space chord is a shortcut, not a button press. In
		// particular it must not confirm a dialog that suppresses shortcuts.
		if (e.Key == KeyEnter || (e.Key == KeySpace && e.Mods == 0)) && b.OnClick != nil {
			b.OnClick()
			return true
		}
	}
	return false
}

// IconButton is .iconbtn: a 34 px square with an icon.
type IconButton struct {
	Node
	Icon     string
	Size     float64
	Plain    bool // no border/background until hovered (rail and footer buttons)
	Selected bool
	// Glyph draws text in place of the icon (the sidebar's ? help button).
	Glyph string
	// Path draws this SVG path (24-unit box, 1.8 stroke) in place of a named
	// icon (panel-controls.js's chevrons).
	Path string
	// Radius overrides the 7 px corner (.app-utility-actions .iconbtn: 6).
	Radius float64
	// IconSize overrides the icon's size (18 px, less in a small button).
	IconSize float64
	OnClick  func()
}

// NewIconButton makes an icon button with a tooltip and accessible name.
func NewIconButton(icon, label string, onClick func()) *IconButton {
	b := &IconButton{Icon: icon, OnClick: onClick}
	b.Focusable, b.Cursor, b.Label, b.Tooltip = true, CursorHand, label, label
	return b
}

func (b *IconButton) side() float64 {
	if b.Size > 0 {
		return b.Size
	}
	return 34
}
func (b *IconButton) Measure(*Ctx, Size) Size { return Size{b.side(), b.side()} }
func (b *IconButton) Layout(_ *Ctx, r Rect)   { b.Bounds = r }
func (b *IconButton) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := b.Bounds
	rad := b.Radius
	if rad <= 0 {
		rad = 7
	}
	fg := t.Muted
	hover := x.Hovered(b) && !b.Disabled
	switch {
	case b.Selected:
		c.FillRoundRect(r, rad, t.AccentBg)
		fg = t.Accent
	case hover:
		c.FillRoundRect(r, rad, t.Hover)
		fg = t.Text
		if !b.Plain {
			c.StrokeRoundRect(r, rad, 1, t.Border)
		}
	case !b.Plain:
		c.FillRoundRect(r, rad, t.Panel)
		c.StrokeRoundRect(r, rad, 1, t.Border)
	}
	if b.Disabled {
		fg = fg.WithAlpha(0.45)
	}
	is := math.Min(18, r.W-14)
	if b.IconSize > 0 {
		is = b.IconSize
	}
	if b.Glyph != "" {
		f := t.SansFont(13, WeightSemibold)
		w := c.MeasureText(f, b.Glyph).W
		c.Text(f, fg, r.X+(r.W-w)/2, r.Y+(r.H-LineHeight(f))/2, b.Glyph)
	} else if b.Path != "" {
		DrawIcon(c, b.Path, Rect{r.X + (r.W-is)/2, r.Y + (r.H-is)/2, is, is}, fg, 1.8)
	} else {
		Icon(c, b.Icon, Rect{r.X + (r.W-is)/2, r.Y + (r.H-is)/2, is, is}, fg)
	}
	if x.FocusVisible(b) {
		focusRing(c, x, r, rad)
	}
}
func (b *IconButton) Event(x *Ctx, e *Event) bool {
	return (&Button{OnClick: b.OnClick, Node: b.Node}).Event(x, e) || e.Kind == MouseDown
}

// Checkbox is a 16 px input[type=checkbox] with a label beside it.
type Checkbox struct {
	Node
	Text     string
	Checked  bool
	OnChange func(bool)
	// Compact is a 14 px box with a 5 px gap and a 10 px muted label in a
	// 26 px row (the Text Editor's options row).
	Compact bool
	// FontSize overrides the label size; with Compact the label then uses
	// the text color (the Find window's 12 px options).
	FontSize float64
	// Side, Gap and Height override the box side, the gap before the label
	// and the row height of the ordinary look (0 keeps 16, 9 and 20).
	Side, Gap, Height float64
	// A label too long for its width breaks at spaces, the box beside its
	// first line, as the page's labels do; Wrap says so for one whose
	// height is not asked again.
	Wrap bool
	// Weight and ColorFn replace the label's weight and color, and FzMin
	// scales its size as Label.FzMin does (.vm-check labels).
	Weight  int
	ColorFn func(x *Ctx) Color
	FzMin   float64
	lines   []string
}

// NewCheckbox makes a checkbox.
func NewCheckbox(text string, checked bool, onChange func(bool)) *Checkbox {
	cb := &Checkbox{Text: text, Checked: checked, OnChange: onChange}
	cb.Focusable, cb.Cursor, cb.Label = true, CursorHand, text
	return cb
}

// look is the box side, the gap, the label font and color and the row height.
func (cb *Checkbox) look(x *Ctx) (side, gap float64, f Font, col Color, h float64) {
	if cb.Compact {
		if cb.FontSize > 0 {
			return 14, 5, x.Theme.SansFont(cb.FontSize, WeightNormal), x.Theme.Text, math.Max(20, cb.FontSize*1.6)
		}
		return 14, 5, x.Theme.SansFont(10, WeightNormal), x.Theme.Muted, 26
	}
	size := 12.0
	if cb.FontSize > 0 {
		size = cb.FontSize
	}
	side, gap, h = 16, 9, 20
	if cb.Side > 0 {
		side = cb.Side
	}
	if cb.Gap > 0 {
		gap = cb.Gap
	}
	if cb.Height > 0 {
		h = cb.Height
	}
	if cb.FzMin > 0 {
		size = x.FzSize(size, cb.FzMin)
	}
	weight := WeightNormal
	if cb.Weight > 0 {
		weight = cb.Weight
	}
	col = x.Theme.Themed(Hex("#1b2333"), TwinText)
	if cb.ColorFn != nil {
		col = cb.ColorFn(x)
	}
	return side, gap, x.Theme.SansFont(size, weight), col, h
}

func (cb *Checkbox) Measure(x *Ctx, avail Size) Size {
	side, gap, f, _, h := cb.look(x)
	if cb.Text != "" && avail.W > side+gap && !math.IsInf(avail.W, 1) && (cb.Wrap || side+gap+x.Measure(f, cb.Text).W > avail.W+0.5) {
		lines := wrapText(x, f, cb.Text, avail.W-side-gap)
		widest := 0.0
		for _, s := range lines {
			widest = math.Max(widest, x.Measure(f, s).W)
		}
		lh := cb.lineH(f)
		return Size{math.Ceil(side + gap + widest), math.Max(h, lh*float64(len(lines)))}
	}
	w := side
	if cb.Text != "" {
		w += gap + x.Measure(f, cb.Text).W
	}
	return Size{math.Ceil(w), h}
}
func (cb *Checkbox) lineH(f Font) float64 { return math.Ceil(LineHeight(f)) }

func (cb *Checkbox) Layout(x *Ctx, r Rect) {
	cb.Bounds, cb.lines = r, nil
	cb.Focusable = true // also one made without NewCheckbox
	if side, gap, f, _, h := cb.look(x); cb.Text != "" && (cb.Wrap || r.H > h) {
		if l := wrapText(x, f, cb.Text, r.W-side-gap); len(l) > 1 {
			cb.lines = l
		}
	}
}
func (cb *Checkbox) Paint(x *Ctx, c Canvas) {
	side, gap, f, col, _ := cb.look(x)
	box := Rect{cb.Bounds.X, cb.Bounds.Y + (cb.Bounds.H-side)/2, side, side}
	if cb.lines != nil {
		box.Y = cb.Bounds.Y + 1 + (cb.lineH(f)-side)/2
	}
	PaintTickBox(x, c, box, cb.Checked, cb.Disabled)
	if cb.Text != "" {
		if cb.lines != nil {
			lh := cb.lineH(f)
			for i, s := range cb.lines {
				TextCentered(c, f, col, box.Right()+gap, Rect{cb.Bounds.X, cb.Bounds.Y + 1 + float64(i)*lh, cb.Bounds.W, lh}, s)
			}
		} else {
			TextCentered(c, f, col, box.Right()+gap, cb.Bounds, cb.Text)
		}
	}
	if x.FocusVisible(cb) {
		focusRing(c, x, box, 3)
	}
}
func (cb *Checkbox) Event(x *Ctx, e *Event) bool {
	toggle := func() {
		cb.Checked = !cb.Checked
		if cb.OnChange != nil {
			cb.OnChange(cb.Checked)
		}
	}
	switch e.Kind {
	case MouseDown:
		return true
	case MouseUp:
		if cb.Bounds.Contains(e.Pos) {
			toggle()
		}
		return true
	case KeyDown:
		if e.Key == KeySpace {
			toggle()
			return true
		}
	}
	return false
}

// Separator is a 1 px line (border-bottom/top: 1px solid var(--line)).
func Separator(vertical bool) *Fixed {
	f := &Fixed{PaintFn: func(x *Ctx, c Canvas, r Rect) { c.FillRect(r, x.Theme.Line) }}
	if vertical {
		f.FixedW = 1
	} else {
		f.FixedH = 1
	}
	return f
}
