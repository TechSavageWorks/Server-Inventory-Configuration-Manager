package nativeui

// Theme holds the page's Stage design tokens (rule 323): the :root and
// :root[data-theme="dark"] custom properties of the "Stage design" block in
// src/app/index.html, also listed in docs/design/stage-design-system.md.
// TestThemeMatchesTheCSSTokens reads index.html and fails when they drift.
//
// The first group of fields are the token names themselves. The second group
// are the role names the shared controls (copied from Network Toolkit's
// toolkit) draw with; each is set from a Stage token so there is one source.
type Theme struct {
	Name string

	// Stage tokens (--bg, --surface, …).
	BgToken, Surface, Surface2, Surface3 Color
	Ink, Ink2                            Color
	LineToken, LineStrong                Color
	Primary, PrimaryHover, OnPrimary     Color
	PrimarySoft, OnPrimarySoft           Color
	RowSelected                          Color
	Success, SuccessInk, SuccessSoft     Color
	Warning, WarningSoft, WarningInk     Color
	Danger, DangerSoft, DangerInk        Color

	// Control roles.
	Bg, Side, Panel, Panel2, Input, Hover Color
	Border, Line                          Color
	Text, Muted, Faint                    Color
	// Placeholder is the browser's own color for an empty field's hint,
	// the same in both looks.
	Placeholder               Color
	Accent, Accent2, AccentBg Color
	Good, Warn, Bad           Color
	// FieldInk and FieldLine are a field's text and edge; its fill is Input.
	FieldInk, FieldLine Color
	// ButtonInk is a secondary button's text.
	ButtonInk Color
	// PrimaryText is a primary button's text color (--on-primary).
	PrimaryText Color
	// Backdrop is the dim layer behind dialogs and drawers.
	Backdrop Color
	Radius   float64
	Sans     string
	Mono     string
}

// stageTheme builds a theme from the Stage tokens and fills the control roles.
func stageTheme(name string, tok map[string]string) Theme {
	c := func(k string) Color { return Hex(tok[k]) }
	t := Theme{
		Name:    name,
		BgToken: c("bg"), Surface: c("surface"), Surface2: c("surface-2"), Surface3: c("surface-3"),
		Ink: c("ink"), Ink2: c("ink-2"),
		LineToken: c("line"), LineStrong: c("line-strong"),
		Primary: c("primary"), PrimaryHover: c("primary-hover"), OnPrimary: c("on-primary"),
		PrimarySoft: c("primary-soft"), OnPrimarySoft: c("on-primary-soft"),
		RowSelected: c("row-selected"),
		Success:     c("success"), SuccessInk: c("success-ink"), SuccessSoft: c("success-soft"),
		Warning: c("warning"), WarningSoft: c("warning-soft"), WarningInk: c("warning-ink"),
		Danger: c("danger"), DangerSoft: c("danger-soft"), DangerInk: c("danger-ink"),
		Backdrop: Hex("#0f172a73"),
		Radius:   6, Sans: "Segoe UI", Mono: "Consolas",
	}
	t.Bg, t.Side, t.Input = t.BgToken, t.Surface, t.Surface
	t.FieldInk, t.FieldLine = t.Ink, t.LineStrong
	t.roles()
	return t
}

// roles sets the control roles that follow the Stage tokens on every screen.
func (t *Theme) roles() {
	t.Panel, t.Panel2, t.Hover = t.Surface, t.Surface2, t.Surface3
	t.Border, t.Line = t.LineStrong, t.LineToken
	t.Placeholder = Hex("#757575")
	t.Text, t.Muted, t.Faint = t.Ink, t.Ink2, t.Ink2
	t.Accent, t.Accent2, t.AccentBg = t.Primary, t.PrimaryHover, t.PrimarySoft
	t.Good, t.Warn, t.Bad = t.Success, t.Warning, t.Danger
	t.PrimaryText, t.ButtonInk = t.OnPrimary, t.Ink
}

// Classic is the theme for every screen but Jobs, and for windows and
// drawers. Their style rules on the page name light colors, which its dark
// theme turns over (themeMap); only Jobs, the window's bars and the fields
// use the dark Stage tokens. In light the two are the same.
func (t Theme) Classic() Theme {
	if !t.IsDark() {
		return t
	}
	l := Light
	fill := func(c Color) Color { return DarkTwin(c, TwinFill) }
	text := func(c Color) Color { return DarkTwin(c, TwinText) }
	t.Surface, t.Surface2, t.Surface3 = fill(l.Surface), fill(l.Surface2), fill(l.Surface3)
	t.Ink, t.Ink2 = text(Hex("#1b2333")), text(l.Ink2)
	t.LineToken, t.LineStrong = fill(l.LineToken), fill(Hex("#d4dbe6"))
	t.PrimarySoft, t.RowSelected = fill(l.PrimarySoft), fill(l.RowSelected)
	t.roles()
	t.ButtonInk = text(Hex("#283247"))
	return t
}

// BodyInk is var(--ink), and QuietInk var(--ink-2), of the page's :root in
// t's look, also where t is not the Stage look itself.
func (t Theme) BodyInk() Color {
	if t.IsDark() {
		return Dark.Ink
	}
	return t.Ink
}

func (t Theme) QuietInk() Color {
	if t.IsDark() {
		return Dark.Ink2
	}
	return t.Ink2
}

// Page is the tokens of the page's :root in t's look (var(--surface),
// var(--line) and the rest), also where t is not the Stage look itself.
func (t Theme) Page() Theme {
	if t.IsDark() {
		return Dark
	}
	return t
}

// IsStage reports the Stage tokens as they are, which Jobs is drawn in.
func (t Theme) IsStage() bool { return !t.IsDark() || t.Surface == Dark.Surface }

// FieldLook is a window's own colors for its fields, named as the page's
// style rule names them in light. Most of those rules only show in the dark
// look, where the page turns them over; Light uses them in light too.
type FieldLook struct {
	Line, Ink string
	Light     bool
}

// RowFields are the fields of .migrate-row and .vm-field in a window.
var RowFields = &FieldLook{Line: "#bcc9d9", Ink: "#1b2942"}

// WithFields is a Ctx for painting fields in l, or x where l is nil.
func (x *Ctx) WithFields(l *FieldLook) *Ctx {
	if l == nil || !l.Light && !x.Theme.IsDark() {
		return x
	}
	y := *x
	t := &y.Theme
	t.Input = x.Theme.Themed(Hex("#ffffff"), TwinFill)
	t.FieldLine = x.Theme.Themed(Hex(l.Line), TwinFill)
	t.FieldInk = x.Theme.Themed(Hex(l.Ink), TwinText)
	return &y
}

// Classic is a Ctx for painting with the Classic theme.
func (x *Ctx) Classic() *Ctx {
	y := *x
	y.Theme = x.Theme.Classic()
	return &y
}

// StageLightTokens and StageDarkTokens are the page's :root values.
var StageLightTokens = map[string]string{
	"bg": "#F3F5F9", "surface": "#FFFFFF", "surface-2": "#F8F9FB", "surface-3": "#F1F4F9",
	"ink": "#101828", "ink-2": "#475467",
	"line": "#E4E8EF", "line-strong": "#D0D7E2",
	"primary": "#2563EB", "primary-hover": "#1D4ED8", "on-primary": "#FFFFFF",
	"primary-soft": "#E3EBFB", "on-primary-soft": "#1E2229",
	"row-selected": "#E8F0FE",
	"success":      "#1C8751", "success-ink": "#14532D", "success-soft": "#DCFCE7",
	"warning": "#A26B10", "warning-soft": "#FFF9EA", "warning-ink": "#78350F",
	"danger": "#DC2626", "danger-soft": "#FEE2E2", "danger-ink": "#991B1B",
}

var StageDarkTokens = map[string]string{
	"bg": "#0F172A", "surface": "#111827", "surface-2": "#1E293B", "surface-3": "#283247",
	"ink": "#F1F5F9", "ink-2": "#CBD5E1",
	"line": "#283247", "line-strong": "#3B4963",
	"primary": "#2563EB", "primary-hover": "#3B82F6", "on-primary": "#FFFFFF",
	"primary-soft": "#1E3A8A", "on-primary-soft": "#EFF6FF",
	"row-selected": "#1E293B",
	"success":      "#22C55E", "success-ink": "#86EFAC", "success-soft": "#052E16",
	"warning": "#F59E0B", "warning-soft": "#451A03", "warning-ink": "#FEF3C7",
	"danger": "#EF4444", "danger-soft": "#450A0A", "danger-ink": "#FECACA",
}

// Light is the page's default theme; Dark is :root[data-theme="dark"].
var (
	Light = stageTheme("light", StageLightTokens)
	Dark  = stageTheme("dark", StageDarkTokens)
)

// ThemeNamed returns Dark for "dark" and Light otherwise, as the page does.
func ThemeNamed(name string) Theme {
	if name == "dark" {
		return Dark
	}
	return Light
}

// Font sizes and weights the stylesheet uses (body is 13px Segoe UI, 1.5 line height).
const (
	WeightNormal   = 400
	WeightMedium   = 550
	WeightSemibold = 600
	WeightBold     = 650
	WeightHeavy    = 700
)

// Font describes a font the canvas draws with.
type Font struct {
	Family string
	Size   float64 // CSS pixels
	Weight int
	Italic bool
	// Stretch scales the glyphs horizontally (0 or 1 is normal): the
	// Document Map squeezes its 3-4 px text to about 0.55.
	Stretch float64
}

// WidthScale is Stretch with 0 read as 1.
func (f Font) WidthScale() float64 {
	if f.Stretch <= 0 {
		return 1
	}
	return f.Stretch
}

// Sans returns the theme's interface font at size and weight.
func (t Theme) SansFont(size float64, weight int) Font {
	return Font{Family: t.Sans, Size: size, Weight: weight}
}

// MonoFont returns the theme's monospace font.
func (t Theme) MonoFont(size float64, weight int) Font {
	return Font{Family: t.Mono, Size: size, Weight: weight}
}

// LineHeight is the CSS line box for a font at line-height 1.5.
func LineHeight(f Font) float64 { return f.Size * 1.5 }
