package nativeui

import "math"

// ChipTone picks a chip's colors (.as-chip and .mp-chip with .good,
// .warning, .danger and .active). These are the page's light colors; the
// dark theme uses their dark twins (darktwin.go), as the page does.
type ChipTone int

const (
	ChipNeutral ChipTone = iota
	ChipGood
	ChipWarning
	ChipDanger
	ChipActive
)

// ChipColors is a chip's text, fill and border.
type ChipColors struct{ Ink, Fill, Border Color }

var chipTones = map[ChipTone]ChipColors{
	ChipNeutral: {Hex("#334156"), Hex("#f5f8fd"), Hex("#d6e0ee")},
	ChipGood:    {Hex("#1f6a3a"), Hex("#f2fbf5"), Hex("#a7d8b8")},
	ChipWarning: {Hex("#74551f"), Hex("#fff9ea"), Hex("#f0cf8a")},
	ChipDanger:  {Hex("#9b2c22"), Hex("#fff4f3"), Hex("#f1b3ad")},
	ChipActive:  {Hex("#1f4fa8"), Hex("#f5f8ff"), Hex("#b9cdf2")},
}

// roleColors are .role-badge.role-* (the detected server roles).
var roleColors = map[string]ChipColors{
	"sql":       {Hex("#5b21b6"), Hex("#f3effe"), Hex("#cdbcf7")},
	"dc":        {Hex("#0f5f59"), Hex("#e7f6f3"), Hex("#a9dcd3")},
	"exchange":  {Hex("#1e4f9c"), Hex("#eaf1fd"), Hex("#b5cdf3")},
	"dns":       {Hex("#2f5d1e"), Hex("#eef7e8"), Hex("#bfdcae")},
	"dhcp":      {Hex("#7a4a05"), Hex("#fdf3e3"), Hex("#ecd09f")},
	"ca":        {Hex("#8a1f3d"), Hex("#fcecf1"), Hex("#efb8c8")},
	"adfs":      {Hex("#1d4e89"), Hex("#e9f0fa"), Hex("#b3c8e6")},
	"entrasync": {Hex("#0e5a7a"), Hex("#e6f3f8"), Hex("#a7d0e1")},
	"wap":       {Hex("#544a12"), Hex("#f7f3df"), Hex("#ddd096")},
	"iis":       {Hex("#0b5c84"), Hex("#e7f4fb"), Hex("#a8d4ea")},
	"rds":       {Hex("#4b3f8f"), Hex("#efedfa"), Hex("#c9c3ee")},
	"hyperv":    {Hex("#0d4f73"), Hex("#e6f1f7"), Hex("#a6cbe0")},
	"file":      {Hex("#6b5205"), Hex("#fbf5dc"), Hex("#e3d18e")},
	"print":     {Hex("#4a4f57"), Hex("#f1f2f4"), Hex("#c8ccd3")},
	"guess":     {Hex("#5a606b"), Transparent, Hex("#9aa1ad")},
}

// Chip is a small rounded label: a status chip (.as-chip) or, with Role, a
// detected-role badge (.role-badge) with its 12 px icon.
type Chip struct {
	Node
	Text   string
	Icon   string
	Colors ChipColors
	// Role draws the badge look: 600 weight, 16 px line, 9 px radius.
	Role bool
	// PadX and PadY override the padding (the details pane's badges use 7 and 1).
	PadX, PadY float64
	// Dashed is the unconfirmed role's dashed border (.role-badge.guess).
	Dashed bool
	// Strong draws a chip's words semibold.
	Strong bool
	// Weight and Radius, when set, replace the chip's own.
	Weight int
	Radius float64
}

// NewChip makes a status chip.
func NewChip(text string, tone ChipTone) *Chip {
	return &Chip{Text: text, Colors: chipTones[tone]}
}

// RoleKind is a detected server role as the page names it (roleKinds).
type RoleKind struct{ Word, Name, Icon string }

// RoleKinds mirrors the page's roleKinds table (checked by a test).
var RoleKinds = map[string]RoleKind{
	"sql":       {"SQL", "SQL Server", "roleSql"},
	"dc":        {"DC", "Domain controller", "roleDc"},
	"exchange":  {"Exchange", "Exchange Server", "roleExchange"},
	"dns":       {"DNS", "DNS server", "roleDns"},
	"dhcp":      {"DHCP", "DHCP server", "roleDhcp"},
	"ca":        {"CA", "Certificate authority", "roleCa"},
	"adfs":      {"AD FS", "AD FS server", "roleAdfs"},
	"entrasync": {"Sync", "Entra Connect sync", "roleSync"},
	"wap":       {"Proxy", "Web Application Proxy", "roleWap"},
	"iis":       {"IIS", "Web server (IIS)", "roleIis"},
	"rds":       {"RDS", "Remote Desktop server", "roleRds"},
	"hyperv":    {"Hyper-V", "Hyper-V host", "roleHyperv"},
	"file":      {"Files", "File server", "roleFile"},
	"print":     {"Print", "Print server", "rolePrint"},
}

// NewRoleBadge makes the badge for a detected role (sql, dc, dns, file...):
// its short word in list rows, its full name (full) in the details pane.
func NewRoleBadge(role string, full bool) *Chip {
	col, ok := roleColors[role]
	if !ok {
		col = roleColors["guess"]
	}
	k := RoleKinds[role]
	c := &Chip{Text: k.Word, Icon: k.Icon, Colors: col, Role: true}
	if full {
		c.Text, c.PadX, c.PadY = k.Name, 7, 1
	}
	return c
}

// NewRoleGuess is the dashed badge for a role only the name suggests.
func NewRoleGuess(role string) *Chip {
	return &Chip{Text: RoleKinds[role].Name + "?", Colors: roleColors["guess"], Role: true, Dashed: true, PadX: 7, PadY: 1}
}

func (c *Chip) font() Font {
	if c.Weight > 0 {
		return Font{Family: "Segoe UI", Size: 10.5, Weight: c.Weight}
	}
	if c.Dashed {
		return Font{Family: "Segoe UI", Size: 10.5, Weight: 500}
	}
	if c.Role || c.Strong {
		return Font{Family: "Segoe UI", Size: 10.5, Weight: WeightSemibold}
	}
	return Font{Family: "Segoe UI", Size: 10.5, Weight: WeightNormal}
}

func (c *Chip) pad() (float64, float64) {
	px, py := 5.6, 2.0
	if c.Role {
		px, py = 5, 0
	}
	if c.PadX > 0 {
		px = c.PadX
	}
	if c.PadY > 0 {
		py = c.PadY
	}
	return px, py
}

func (c *Chip) lineH(x *Ctx) float64 {
	if c.Role {
		return 16
	}
	return math.Round(x.Measure(c.font(), "Ag").H)
}

func (c *Chip) Measure(x *Ctx, _ Size) Size {
	px, py := c.pad()
	w := x.Measure(c.font(), c.Text).W + 2*px + 2
	if HasIcon(c.Icon) {
		w += 12 + 3
	}
	return Size{math.Ceil(w), c.lineH(x) + 2*py + 2}
}

func (c *Chip) Layout(_ *Ctx, r Rect) { c.Bounds = r }

func (c *Chip) Paint(x *Ctx, cv Canvas) {
	r := c.Bounds
	col := c.Colors.Themed(x.Theme)
	rad := 10.0
	if c.Role {
		rad = 9
	}
	if c.Radius > 0 {
		rad = c.Radius
	}
	rad = math.Min(rad, r.H/2)
	if col.Fill.A > 0 {
		cv.FillRoundRect(r, rad, col.Fill)
	}
	if c.Dashed {
		strokeDashedRound(cv, r, rad, col.Border)
	} else {
		cv.StrokeRoundRect(r, rad, 1, col.Border)
	}
	px, _ := c.pad()
	tx := r.X + 1 + px
	if HasIcon(c.Icon) {
		DrawIcon(cv, Icons[c.Icon], Rect{X: tx, Y: r.Y + (r.H-12)/2, W: 12, H: 12}, col.Ink, IconStroke)
		tx += 12 + 3
	}
	TextCentered(cv, c.font(), col.Ink, tx, r, TextFits(cv, c.font(), c.Text, r.Right()-1-px-tx+0.5))
}

func (c *Chip) Event(*Ctx, *Event) bool { return false }

// strokeDashedRound draws a 1 px dashed rounded border (3 on, 3 off along
// the straight edges, solid corners), as Chromium draws border-style:dashed.
func strokeDashedRound(c Canvas, r Rect, rad float64, col Color) {
	in := r.Inset(Uniform(0.5))
	dash := func(a, b Point) {
		dx, dy := b.X-a.X, b.Y-a.Y
		n := math.Hypot(dx, dy)
		for d := 0.0; d < n; d += 6 {
			e := math.Min(d+3, n)
			c.Line(Point{a.X + dx*d/n, a.Y + dy*d/n}, Point{a.X + dx*e/n, a.Y + dy*e/n}, 1, col)
		}
	}
	dash(Point{in.X + rad, in.Y}, Point{in.Right() - rad, in.Y})
	dash(Point{in.X + rad, in.Bottom()}, Point{in.Right() - rad, in.Bottom()})
	dash(Point{in.X, in.Y + rad}, Point{in.X, in.Bottom() - rad})
	dash(Point{in.Right(), in.Y + rad}, Point{in.Right(), in.Bottom() - rad})
	// Only the four corners: a clip as tall as the box would draw its sides
	// solid.
	k := math.Min(rad+1, math.Min(r.W, r.H)/2)
	for _, y := range []float64{r.Y, r.Bottom() - k} {
		for _, x := range []float64{r.X, r.Right() - k} {
			c.PushClip(Rect{x, y, k, k})
			c.StrokeRoundRect(r, rad, 1, col)
			c.PopClip()
		}
	}
}
