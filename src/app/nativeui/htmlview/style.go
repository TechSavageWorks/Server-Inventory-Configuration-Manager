package htmlview

import (
	"math"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// userAgentCSS is what a browser gives a page before its own style sheet.
const userAgentCSS = `
html{overflow:auto}
html,body,address,article,aside,blockquote,details,div,dl,dt,dd,fieldset,figure,figcaption,footer,form,h1,h2,h3,h4,h5,h6,header,hr,main,nav,ol,p,pre,section,summary,ul{display:block}
head,script,style,title,template,datalist,symbol,defs,[hidden]{display:none}
body{margin:8px}
li{display:list-item}
table{display:table;border-spacing:2px;border-collapse:separate;box-sizing:border-box}
thead{display:table-header-group;vertical-align:middle}tbody{display:table-row-group;vertical-align:middle}tfoot{display:table-footer-group;vertical-align:middle}
tr{display:table-row;vertical-align:inherit}
td,th{display:table-cell;vertical-align:inherit;padding:1px}
th{font-weight:700;text-align:-internal-center}
caption{display:block;text-align:center}
colgroup,col{display:none}
h1{font-size:2em;margin:.67em 0;font-weight:700}h2{font-size:1.5em;margin:.83em 0;font-weight:700}h3{font-size:1.17em;margin:1em 0;font-weight:700}h4{margin:1.33em 0;font-weight:700}h5{font-size:.83em;margin:1.67em 0;font-weight:700}h6{font-size:.67em;margin:2.33em 0;font-weight:700}
p,dl{margin:1em 0}blockquote,figure{margin:1em 40px}dd{margin-left:40px}
ul,ol{margin:1em 0;padding-left:40px}ul{list-style-type:disc}ol{list-style-type:decimal}ul ul{list-style-type:circle;margin:0}
b,strong{font-weight:700}i,em,cite,var,address{font-style:italic}u,ins{text-decoration:underline}s,del{text-decoration:line-through}small{font-size:.8333em}
pre,code,kbd,samp,tt{font-family:monospace;font-size:13px}pre{white-space:pre;margin:1em 0}
hr{border:1px inset #808080;margin:.5em 0}
a[href]{color:#0000ee;text-decoration:underline;cursor:pointer}
mark{background:#ff0;color:#000}
button,input,select,textarea{display:inline-block;box-sizing:border-box;font-family:Arial;font-size:13.333px;font-weight:400;line-height:normal;letter-spacing:0;text-transform:none;color:#000}
input,select{white-space:nowrap}
button{padding:1px 6px;border:2px solid #767676;background:#efefef;text-align:center;cursor:default}
input,textarea{padding:1px 2px;border:2px solid #767676;background:#fff;cursor:text}
input[type=search]{padding:1px}
input[type=checkbox],input[type=radio]{width:13px;height:13px;margin:3px 3px 3px 4px;padding:0;border:0;background:none;cursor:default}
input[type=hidden]{display:none}
select{padding:0 2px;border:1px solid #767676;border-radius:0;background:#fff;cursor:default}
summary{display:list-item;list-style-type:disclosure-closed;cursor:default}
details>:not(summary:first-child){display:none}
details[open]>:not(summary:first-child){display:revert}
svg{display:inline-block;overflow:hidden}
img{display:inline-block}
`

// Len is a CSS length once em and the window's units are known: px plus a
// share of the space it is measured against, or a keyword.
type Len struct {
	Px, Pct float64
	Kind    byte
	Fn      *lenFn
}

const (
	lenSet byte = iota
	lenAuto
	lenMin // min-content
	lenMax // max-content
	lenFit // fit-content
	lenFr  // a grid track's share, in Px
)

// lenFn is min(), max() or clamp() over lengths with a share in them.
type lenFn struct {
	name string
	args []Len
}

var auto = Len{Kind: lenAuto}

func px(v float64) Len { return Len{Px: v} }

func (l Len) isAuto() bool { return l.Kind != lenSet }

// of is the length against base; a share of an unknown base is nothing.
func (l Len) of(base float64) float64 {
	if l.Fn != nil {
		v := l.Fn.args[0].of(base)
		switch l.Fn.name {
		case "min":
			for _, a := range l.Fn.args[1:] {
				v = math.Min(v, a.of(base))
			}
		case "max":
			for _, a := range l.Fn.args[1:] {
				v = math.Max(v, a.of(base))
			}
		case "clamp":
			v = math.Max(v, math.Min(l.Fn.args[1].of(base), l.Fn.args[2].of(base)))
		}
		return v
	}
	if l.Pct == 0 {
		return l.Px
	}
	if unknown(base) {
		return l.Px
	}
	return l.Px + l.Pct*base/100
}

func (l Len) hasPct() bool {
	if l.Fn != nil {
		for _, a := range l.Fn.args {
			if a.hasPct() {
				return true
			}
		}
		return false
	}
	return l.Pct != 0
}

// none is a size that is not known.
var none = math.Inf(1)

func unknown(v float64) bool { return math.IsInf(v, 1) || math.IsNaN(v) }

type edges struct{ T, R, B, L float64 }

func (e edges) w() float64 { return e.L + e.R }
func (e edges) h() float64 { return e.T + e.B }

type sides struct{ T, R, B, L Len }

// Style is an element's computed style. It holds only comparable values, so
// two can be compared to see whether a change moves anything.
type Style struct {
	paint
	Display, Position, Float       string
	Top, Right, Bottom, Left       Len
	W, H, MinW, MinH, MaxW, MaxH   Len
	Margin, Pad                    sides
	Border                         edges
	BorderBox                      bool
	OverX, OverY                   string
	Font                           ui.Font
	LineH                          float64 // times the font size; below 0, px
	Spacing                        float64
	Transform                      string // text-transform
	Align, VAlign                  string
	VShift                         float64
	Space                          string // white-space
	Wrap                           string // overflow-wrap
	Break                          string // word-break
	Ellipsis                       bool
	ListStyle                      string
	FlexDir, FlexWrap              string
	Grow, Shrink                   float64
	Basis                          Len
	RowGap, ColGap                 Len
	AlignItems, AlignSelf, Justify string
	JustifyItems                   string
	Order                          int
	Cols, Rows, AutoFlow, AutoRows string
	GridCol, GridRow               string
	ColumnW                        Len
	Collapse                       bool
	BSpace                         float64
	Content                        string
	Container                      bool
	Vars                           *vars
	ScrollMargin                   float64
	TableFixed                     bool
}

// paint is the part of a style that moves nothing.
type paint struct {
	Color, Bg     ui.Color
	BgImage       string
	BC            [4]ui.Color
	BS            [4]string
	Radius        [4]Len
	Shadow        string
	Outline       float64
	OutlineOff    float64
	OutlineColor  ui.Color
	Opacity       float64
	Cursor        string
	Visible       bool
	Z             int
	ZSet          bool
	Turn          string // transform
	Under, Strike bool
	Fill, Stroke  ui.Color
	StrokeW       float64
	Bright        float64
	Select        bool
}

// vars are a page's --names, with the ones above them.
type vars struct {
	up  *vars
	own map[string]string
}

func (v *vars) get(k string) (string, bool) {
	for ; v != nil; v = v.up {
		if s, ok := v.own[k]; ok {
			return s, true
		}
	}
	return "", false
}

// styleKey names a style made from the same rules under the same parent, so
// a table's many cells share one.
type styleKey struct {
	parent *Style
	rules  string
	inline string
	tag    string
}

// styleOf is e's style; its parent's is worked out first.
func (d *Doc) styleOf(e *Elem) *Style {
	if e.Tag == "" {
		return d.styleOf(e.Parent)
	}
	if e.style != nil {
		return e.style
	}
	var parent *Style
	if e.Parent != nil {
		parent = d.styleOf(e.Parent)
	}
	e.style = d.sheet.compute(e, parent, "")
	return e.style
}

func (s *sheet) compute(e *Elem, parent *Style, pseudo string) *Style {
	rules := s.match(e, pseudo)
	if pseudo != "" && len(rules) == 0 {
		return nil
	}
	key := styleKey{parent: parent, tag: e.Tag + pseudo}
	var b strings.Builder
	for _, r := range rules {
		b.WriteString(strconv.Itoa(r.order))
		b.WriteByte(' ')
	}
	key.rules = b.String()
	if pseudo == "" {
		key.inline = e.Attr["style"]
		if e.inSVG() {
			for _, k := range svgPaint {
				if v, ok := e.Attr[k]; ok {
					key.inline = k + ":" + v + ";" + key.inline
				}
			}
		}
	}
	if st := s.shared[key]; st != nil {
		return st
	}
	st := s.make(e, parent, rules, key.inline)
	s.shared[key] = st
	return st
}

var svgPaint = []string{"fill", "stroke", "stroke-width"}

func (e *Elem) inSVG() bool {
	for ; e != nil; e = e.Parent {
		if e.Tag == "svg" {
			return true
		}
	}
	return false
}

func (s *sheet) make(e *Elem, parent *Style, rules []*rule, inline string) *Style {
	st := &Style{Display: "inline", Position: "static", W: auto, H: auto, Top: auto, Right: auto, Bottom: auto, Left: auto,
		MaxW: Len{Kind: lenAuto}, MaxH: Len{Kind: lenAuto}, MinW: auto, MinH: auto, OverX: "visible", OverY: "visible",
		FlexDir: "row", FlexWrap: "nowrap", Shrink: 1, Basis: auto, AlignItems: "normal", AlignSelf: "auto", Justify: "normal", JustifyItems: "normal",
		VAlign: "baseline", ColumnW: auto, AutoFlow: "row"}
	st.Opacity, st.Bright = 1, 1
	if parent != nil {
		p := parent
		st.Color, st.Font, st.LineH, st.Spacing, st.Transform, st.Align = p.Color, p.Font, p.LineH, p.Spacing, p.Transform, p.Align
		st.Space, st.Wrap, st.Break, st.ListStyle, st.Collapse, st.BSpace = p.Space, p.Wrap, p.Break, p.ListStyle, p.Collapse, p.BSpace
		st.Cursor, st.Visible, st.Fill, st.Stroke, st.StrokeW, st.Select = p.Cursor, p.Visible, p.Fill, p.Stroke, p.StrokeW, p.Select
		st.Under, st.Strike = p.Under && p.Display != "inline-block", p.Strike
		st.Vars = p.Vars
	} else {
		st.Color, st.Font = ui.Hex("#000"), ui.Font{Family: "Times New Roman", Size: 16, Weight: 400}
		st.Align, st.Space, st.Wrap, st.Break, st.Transform = "start", "normal", "normal", "normal", "none"
		st.Visible, st.Fill, st.StrokeW, st.Select = true, ui.Hex("#000"), 1, true
	}
	var ds []decl
	var imp []decl
	for _, r := range rules {
		for _, d := range r.decls {
			if d.important {
				imp = append(imp, d)
			} else {
				ds = append(ds, d)
			}
		}
	}
	if inline != "" {
		ds = append(ds, parseDecls(inline)...)
	}
	ds = append(ds, imp...)
	var own map[string]string
	for _, d := range ds {
		if strings.HasPrefix(d.prop, "--") {
			if own == nil {
				own = map[string]string{}
			}
			own[d.prop] = d.val
		}
	}
	if own != nil {
		v := &vars{up: st.Vars, own: own}
		for k, val := range own {
			own[k] = subst(val, v.up2(k), 0)
		}
		st.Vars = v
	}
	a := applier{s: s, st: st, parent: parent}
	// The font comes first: other lengths are measured in it, and color
	// next, for currentColor.
	for _, d := range ds {
		if fontProp(d.prop) {
			a.set(d.prop, a.val(d.val))
		}
	}
	for _, d := range ds {
		if d.prop == "color" {
			a.set(d.prop, a.val(d.val))
		}
	}
	for i := range st.BC {
		st.BC[i] = st.Color
	}
	st.OutlineColor = st.Color
	for _, d := range ds {
		if !strings.HasPrefix(d.prop, "--") && d.prop != "color" && !fontProp(d.prop) {
			a.set(d.prop, a.val(d.val))
		}
	}
	for i, k := range [4]*float64{&st.Border.T, &st.Border.R, &st.Border.B, &st.Border.L} {
		if st.BS[i] == "" || st.BS[i] == "none" || st.BS[i] == "hidden" {
			*k = 0
		}
	}
	if st.OverX != "visible" && st.OverY == "visible" {
		st.OverY = "auto"
	}
	if st.OverY != "visible" && st.OverX == "visible" {
		st.OverX = "auto"
	}
	if st.Position == "absolute" || st.Position == "fixed" {
		st.Display = blockOf(st.Display)
	}
	if e.Parent == nil {
		st.Display = "block"
	}
	return st
}

// fontProp is set before the rest: font sets the line height too, and other
// lengths go by the font.
func fontProp(p string) bool { return strings.HasPrefix(p, "font") || p == "line-height" }

// up2 is v itself: a --name may use the others set beside it.
func (v *vars) up2(string) *vars { return v }

func blockOf(d string) string {
	switch d {
	case "inline", "inline-block", "table-cell", "table-row", "table-row-group", "table-header-group", "table-footer-group", "list-item":
		return "block"
	case "inline-flex":
		return "flex"
	case "inline-grid":
		return "grid"
	}
	return d
}

// subst puts the page's --names into a value.
func subst(val string, v *vars, depth int) string {
	for depth < 12 {
		i := strings.Index(val, "var(")
		if i < 0 {
			return val
		}
		end := scanTo(val[i+4:], ")")
		if end < 0 {
			return val
		}
		in := val[i+4 : i+4+end]
		name, other := strings.TrimSpace(in), ""
		if j := scanTo(in, ","); j >= 0 {
			name, other = strings.TrimSpace(in[:j]), strings.TrimSpace(in[j+1:])
		}
		got, ok := v.get(name)
		if !ok {
			got = other
		}
		val = val[:i] + got + val[i+4+end+1:]
		depth++
	}
	for i := 0; i < 200 && strings.Contains(val, "var("); i++ {
		val = subst(val, v, 11)
	}
	return val
}

type applier struct {
	s      *sheet
	st     *Style
	parent *Style
}

func (a *applier) val(v string) string {
	if strings.Contains(v, "var(") {
		return subst(v, a.st.Vars, 0)
	}
	return v
}

func (a *applier) color(v string) (ui.Color, bool) { return parseColor(v, a.st.Color) }

func parseColor(v string, current ui.Color) (ui.Color, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "transparent":
		return ui.Transparent, true
	case "currentcolor":
		return current, true
	case "none", "inherit", "":
		return ui.Transparent, false
	}
	if n, ok := colorNames[v]; ok {
		return ui.Hex(n), true
	}
	if v[0] == '#' {
		c, err := ui.ParseHex(v)
		return c, err == nil
	}
	if i := strings.IndexByte(v, '('); i > 0 && strings.HasPrefix(v, "rgb") {
		f := strings.FieldsFunc(strings.Trim(v[i:], "()"), func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
		if len(f) < 3 {
			return ui.Transparent, false
		}
		var n [4]float64
		n[3] = 1
		for i := 0; i < len(f) && i < 4; i++ {
			pct := strings.HasSuffix(f[i], "%")
			n[i], _ = strconv.ParseFloat(strings.TrimSuffix(f[i], "%"), 64)
			if pct && i < 3 {
				n[i] *= 2.55
			} else if pct {
				n[i] /= 100
			}
		}
		b := func(f float64) uint8 { return uint8(math.Max(0, math.Min(255, math.Round(f)))) }
		return ui.Color{R: b(n[0]), G: b(n[1]), B: b(n[2]), A: b(n[3] * 255)}, true
	}
	return ui.Transparent, false
}

var colorNames = map[string]string{"white": "#fff", "black": "#000", "red": "#f00", "green": "#008000", "blue": "#00f", "gray": "#808080", "grey": "#808080", "silver": "#c0c0c0", "yellow": "#ff0", "orange": "#ffa500", "navy": "#000080", "maroon": "#800000", "teal": "#008080", "purple": "#800080", "lightgray": "#d3d3d3", "lightgrey": "#d3d3d3", "darkgray": "#a9a9a9", "whitesmoke": "#f5f5f5", "gainsboro": "#dcdcdc", "darkred": "#8b0000", "darkgreen": "#006400", "lightyellow": "#ffffe0", "pink": "#ffc0cb", "lightblue": "#add8e6", "lightgreen": "#90ee90", "olive": "#808000", "brown": "#a52a2a", "gold": "#ffd700", "crimson": "#dc143c", "tomato": "#ff6347", "steelblue": "#4682b4", "dimgray": "#696969", "aliceblue": "#f0f8ff", "lime": "#0f0", "aqua": "#0ff"}

func (a *applier) em() float64 { return a.st.Font.Size }

// length reads one length.
func (a *applier) length(v string) (Len, bool) { return a.lengthEm(v, a.em()) }

func (a *applier) lengthEm(v string, em float64) (Len, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "auto", "none", "normal":
		return auto, true
	case "min-content":
		return Len{Kind: lenMin}, true
	case "max-content":
		return Len{Kind: lenMax}, true
	case "fit-content":
		return Len{Kind: lenFit}, true
	case "":
		return Len{}, false
	}
	if i := strings.IndexByte(v, '('); i >= 0 && strings.HasSuffix(v, ")") {
		in := v[i+1 : len(v)-1]
		switch name := v[:i]; name {
		case "calc", "":
			return a.sum(in, em)
		case "min", "max", "clamp":
			fn := &lenFn{name: name}
			for _, one := range splitTop(in, ',') {
				l, ok := a.sum(one, em)
				if !ok {
					return Len{}, false
				}
				fn.args = append(fn.args, l)
			}
			if len(fn.args) == 0 || name == "clamp" && len(fn.args) != 3 {
				return Len{}, false
			}
			l := Len{Fn: fn}
			if !l.hasPct() {
				return px(l.of(0)), true
			}
			return l, true
		}
		return Len{}, false
	}
	n := 0
	for n < len(v) && (v[n] >= '0' && v[n] <= '9' || v[n] == '.' || v[n] == '-' || v[n] == '+') {
		n++
	}
	f, err := strconv.ParseFloat(v[:n], 64)
	if err != nil {
		return Len{}, false
	}
	switch v[n:] {
	case "", "px":
		return px(f), true
	case "%":
		return Len{Pct: f}, true
	case "em":
		return px(f * em), true
	case "rem":
		return px(f * 16), true
	case "ch":
		return px(f * em * .54), true
	case "ex":
		return px(f * em * .5), true
	case "pt":
		return px(f * 4 / 3), true
	case "vw", "cqw", "cqi":
		return px(f * a.s.w / 100), true
	case "vh", "dvh", "svh":
		return px(f * a.s.h / 100), true
	case "in":
		return px(f * 96), true
	case "fr":
		return Len{Px: f, Kind: lenFr}, true
	}
	return Len{}, false
}

// sum reads a calc(): lengths added and taken away, and times or divided by
// numbers.
func (a *applier) sum(v string, em float64) (Len, bool) {
	out := Len{}
	sign := 1.0
	want := true
	for _, f := range fieldsTop(v) {
		switch f {
		case "+":
			sign, want = 1, true
			continue
		case "-":
			sign, want = -1, true
			continue
		}
		if !want {
			return out, false
		}
		k := 1.0
		parts := splitTop(f, '*')
		var l Len
		found := false
		for _, p := range parts {
			d := splitTop(p, '/')
			for i, q := range d {
				if n, err := strconv.ParseFloat(q, 64); err == nil && (len(parts) > 1 || len(d) > 1) {
					if i > 0 && n != 0 {
						k /= n
					} else {
						k *= n
					}
					continue
				}
				var ok bool
				if l, ok = a.lengthEm(q, em); !ok {
					return out, false
				}
				found = true
			}
		}
		if !found {
			return out, false
		}
		if l.Fn != nil {
			if out == (Len{}) && k == 1 && sign == 1 {
				out = l
				want = false
				continue
			}
			return out, false
		}
		out.Px += sign * k * l.Px
		out.Pct += sign * k * l.Pct
		want = false
	}
	return out, true
}

func (a *applier) set(prop, v string) {
	st := a.st
	low := strings.ToLower(v)
	if low == "inherit" && a.parent != nil {
		a.inherit(prop)
		return
	}
	if low == "revert" || low == "initial" || low == "unset" {
		if prop == "display" {
			st.Display = "block"
		}
		return
	}
	one := func(to *Len) {
		if l, ok := a.length(v); ok {
			*to = l
		}
	}
	num := func(to *float64) {
		if l, ok := a.length(v); ok {
			*to = l.Px
		}
	}
	col := func(to *ui.Color) {
		if c, ok := a.color(v); ok {
			*to = c
		}
	}
	switch prop {
	case "display":
		st.Display = low
	case "position":
		st.Position = low
	case "float":
		st.Float = low
	case "top":
		one(&st.Top)
	case "right":
		one(&st.Right)
	case "bottom":
		one(&st.Bottom)
	case "left":
		one(&st.Left)
	case "inset":
		var s sides
		a.four(v, &s)
		st.Top, st.Right, st.Bottom, st.Left = s.T, s.R, s.B, s.L
	case "width":
		one(&st.W)
	case "height":
		one(&st.H)
	case "min-width":
		one(&st.MinW)
	case "min-height":
		one(&st.MinH)
	case "max-width":
		one(&st.MaxW)
	case "max-height":
		one(&st.MaxH)
	case "margin":
		a.four(v, &st.Margin)
	case "margin-top":
		one(&st.Margin.T)
	case "margin-right":
		one(&st.Margin.R)
	case "margin-bottom":
		one(&st.Margin.B)
	case "margin-left":
		one(&st.Margin.L)
	case "padding":
		a.four(v, &st.Pad)
	case "padding-top":
		one(&st.Pad.T)
	case "padding-right":
		one(&st.Pad.R)
	case "padding-bottom":
		one(&st.Pad.B)
	case "padding-left":
		one(&st.Pad.L)
	case "border":
		for i := 0; i < 4; i++ {
			a.borderSide(i, v, true)
		}
	case "border-top":
		a.borderSide(0, v, true)
	case "border-right":
		a.borderSide(1, v, true)
	case "border-bottom":
		a.borderSide(2, v, true)
	case "border-left":
		a.borderSide(3, v, true)
	case "border-width":
		var s sides
		if a.four(v, &s) {
			st.Border = edges{s.T.Px, s.R.Px, s.B.Px, s.L.Px}
		}
	case "border-style":
		f := cssFour(fieldsTop(low))
		copy(st.BS[:], f)
	case "border-color":
		for i, f := range cssFour(fieldsTop(v)) {
			if c, ok := a.color(f); ok {
				st.BC[i] = c
			}
		}
	case "border-top-color", "border-right-color", "border-bottom-color", "border-left-color":
		col(&st.BC[sideNamed(prop)])
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width":
		num([]*float64{&st.Border.T, &st.Border.R, &st.Border.B, &st.Border.L}[sideNamed(prop)])
	case "border-top-style", "border-right-style", "border-bottom-style", "border-left-style":
		st.BS[sideNamed(prop)] = low
	case "border-radius":
		if i := strings.IndexByte(v, '/'); i >= 0 {
			v = v[:i]
		}
		var s sides
		if a.four(v, &s) {
			st.Radius = [4]Len{s.T, s.R, s.B, s.L}
		}
	case "box-sizing":
		st.BorderBox = low == "border-box"
	case "overflow":
		f := fieldsTop(low)
		st.OverX, st.OverY = f[0], f[len(f)-1]
	case "overflow-x":
		st.OverX = low
	case "overflow-y":
		st.OverY = low
	case "background", "background-color", "background-image":
		if c, ok := a.color(v); ok {
			st.Bg = c
			if prop == "background" {
				st.BgImage = ""
			}
		} else if low == "none" {
			st.BgImage = ""
			if prop == "background" {
				st.Bg = ui.Transparent
			}
		} else if strings.Contains(low, "gradient(") {
			st.BgImage = v
		}
	case "color":
		col(&st.Color)
	case "opacity":
		if f, err := strconv.ParseFloat(low, 64); err == nil {
			st.Opacity = f
		}
	case "font":
		a.font(v)
	case "font-size":
		em := 16.0
		if a.parent != nil {
			em = a.parent.Font.Size
		}
		switch low {
		case "small":
			st.Font.Size = 13
		case "medium":
			st.Font.Size = 16
		case "large":
			st.Font.Size = 18
		case "smaller":
			st.Font.Size = em / 1.2
		case "larger":
			st.Font.Size = em * 1.2
		default:
			if l, ok := a.lengthEm(v, em); ok && !l.isAuto() {
				st.Font.Size = l.of(em)
			}
		}
	case "font-weight":
		st.Font.Weight = weight(low, st.Font.Weight)
	case "font-style":
		st.Font.Italic = low == "italic" || low == "oblique"
	case "font-family":
		st.Font.Family = family(v)
	case "line-height":
		a.lineHeight(low)
	case "letter-spacing":
		if low == "normal" {
			st.Spacing = 0
		} else {
			num(&st.Spacing)
		}
	case "text-transform":
		st.Transform = low
	case "text-align":
		if low == "-internal-center" {
			// A header cell is centered only where no text-align came down to it.
			if low = st.Align; low == "" || low == "start" {
				low = "center"
			}
		}
		st.Align = low
	case "white-space":
		st.Space = low
	case "overflow-wrap", "word-wrap":
		st.Wrap = low
	case "word-break":
		st.Break = low
	case "text-overflow":
		st.Ellipsis = low == "ellipsis"
	case "vertical-align":
		st.VAlign, st.VShift = low, 0
		if l, ok := a.length(v); ok && !l.isAuto() {
			st.VAlign, st.VShift = "baseline", l.Px
		}
	case "list-style", "list-style-type":
		st.ListStyle = fieldsTop(low)[0]
	case "text-decoration", "text-decoration-line":
		st.Under, st.Strike = strings.Contains(low, "underline"), strings.Contains(low, "line-through")
	case "flex":
		a.flex(low)
	case "flex-grow":
		num(&st.Grow)
	case "flex-shrink":
		num(&st.Shrink)
	case "flex-basis":
		one(&st.Basis)
	case "flex-direction":
		st.FlexDir = low
	case "flex-wrap":
		st.FlexWrap = low
	case "flex-flow":
		for _, f := range fieldsTop(low) {
			if strings.Contains(f, "wrap") {
				st.FlexWrap = f
			} else {
				st.FlexDir = f
			}
		}
	case "gap", "grid-gap":
		f := fieldsTop(v)
		if l, ok := a.length(f[0]); ok {
			st.RowGap, st.ColGap = l, l
		}
		if len(f) > 1 {
			if l, ok := a.length(f[1]); ok {
				st.ColGap = l
			}
		}
	case "row-gap":
		one(&st.RowGap)
	case "column-gap":
		one(&st.ColGap)
	case "column-width":
		one(&st.ColumnW)
	case "align-items":
		st.AlignItems = low
	case "align-self":
		st.AlignSelf = low
	case "justify-content":
		st.Justify = low
	case "justify-items":
		st.JustifyItems = low
	case "place-items":
		f := fieldsTop(low)
		st.AlignItems, st.JustifyItems = f[0], f[len(f)-1]
	case "order":
		st.Order, _ = strconv.Atoi(low)
	case "grid-template-columns":
		st.Cols = low
	case "grid-template-rows":
		st.Rows = low
	case "grid-auto-flow":
		st.AutoFlow = low
	case "grid-auto-rows":
		st.AutoRows = low
	case "grid-column":
		st.GridCol = low
	case "grid-row":
		st.GridRow = low
	case "border-collapse":
		st.Collapse = low == "collapse"
	case "border-spacing":
		num(&st.BSpace)
	case "table-layout":
		st.TableFixed = low == "fixed"
	case "content":
		st.Content = v
	case "box-shadow":
		st.Shadow = v
		if low == "none" {
			st.Shadow = ""
		}
	case "outline":
		st.Outline = 0
		for _, f := range fieldsTop(v) {
			if l, ok := a.length(f); ok && !l.isAuto() {
				st.Outline = l.Px
			} else if c, ok := a.color(f); ok {
				st.OutlineColor = c
			}
		}
	case "outline-offset":
		num(&st.OutlineOff)
	case "cursor":
		st.Cursor = low
	case "visibility":
		st.Visible = low == "visible"
	case "z-index":
		n, err := strconv.Atoi(low)
		st.Z, st.ZSet = n, err == nil
	case "transform":
		st.Turn = low
		if low == "none" {
			st.Turn = ""
		}
	case "fill":
		st.Fill = ui.Transparent
		col(&st.Fill)
	case "stroke":
		st.Stroke = ui.Transparent
		col(&st.Stroke)
	case "stroke-width":
		num(&st.StrokeW)
	case "filter":
		if strings.HasPrefix(low, "brightness(") {
			if f, err := strconv.ParseFloat(strings.Trim(low[10:], "()"), 64); err == nil {
				st.Bright = f
			}
		}
	case "user-select":
		st.Select = low != "none"
	case "scroll-margin-top":
		num(&st.ScrollMargin)
	case "container-type":
		st.Container = low == "inline-size"
	}
}

func (a *applier) inherit(prop string) {
	st, p := a.st, a.parent
	switch prop {
	case "font":
		st.Font, st.LineH = p.Font, p.LineH
	case "font-size":
		st.Font.Size = p.Font.Size
	case "font-weight":
		st.Font.Weight = p.Font.Weight
	case "font-family":
		st.Font.Family = p.Font.Family
	case "line-height":
		st.LineH = p.LineH
	case "color":
		st.Color = p.Color
	case "vertical-align":
		st.VAlign = p.VAlign
	case "white-space":
		st.Space = p.Space
	case "text-align":
		st.Align = p.Align
	case "letter-spacing":
		st.Spacing = p.Spacing
	case "background", "background-color":
		st.Bg = p.Bg
	}
}

func sideNamed(prop string) int {
	for i, s := range []string{"-top-", "-right-", "-bottom-", "-left-"} {
		if strings.Contains(prop, s) {
			return i
		}
	}
	return 0
}

func cssFour(f []string) []string {
	switch len(f) {
	case 0:
		return nil
	case 1:
		return []string{f[0], f[0], f[0], f[0]}
	case 2:
		return []string{f[0], f[1], f[0], f[1]}
	case 3:
		return []string{f[0], f[1], f[2], f[1]}
	}
	return f[:4]
}

func (a *applier) four(v string, to *sides) bool {
	f := cssFour(fieldsTop(v))
	if f == nil {
		return false
	}
	var l [4]Len
	for i := range f {
		var ok bool
		if l[i], ok = a.length(f[i]); !ok {
			return false
		}
	}
	*to = sides{l[0], l[1], l[2], l[3]}
	return true
}

func (a *applier) borderSide(i int, v string, reset bool) {
	st := a.st
	w := []*float64{&st.Border.T, &st.Border.R, &st.Border.B, &st.Border.L}[i]
	if reset {
		*w, st.BS[i], st.BC[i] = 3, "none", st.Color
	}
	for _, f := range fieldsTop(v) {
		switch low := strings.ToLower(f); low {
		case "none", "solid", "dashed", "dotted", "double", "inset", "outset", "hidden", "groove", "ridge":
			st.BS[i] = low
			continue
		}
		if l, ok := a.length(f); ok && !l.isAuto() {
			*w = l.Px
		} else if c, ok := a.color(f); ok {
			st.BC[i] = c
		}
	}
}

func weight(v string, was int) int {
	switch v {
	case "normal":
		return 400
	case "bold", "bolder":
		return 700
	}
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return was
}

// family picks the first font the app draws with.
func family(v string) string {
	for _, f := range splitTop(v, ',') {
		f = strings.Trim(f, `"'`)
		switch strings.ToLower(f) {
		case "segoe ui", "system-ui", "sans-serif", "-apple-system", "segoe ui variable":
			return "Segoe UI"
		case "monospace", "consolas", "cascadia code", "cascadia mono":
			return "Consolas"
		case "arial", "helvetica":
			return "Arial"
		case "calibri", "verdana", "tahoma", "georgia", "cambria", "times new roman", "courier new", "lucida console":
			return f
		}
	}
	return "Segoe UI"
}

func (a *applier) font(v string) {
	st := a.st
	st.Font.Weight, st.Font.Italic, st.LineH = 400, false, 0
	f := fieldsTop(v)
	for i, s := range f {
		low := strings.ToLower(s)
		size, lh := low, ""
		if j := strings.IndexByte(low, '/'); j > 0 {
			size, lh = low[:j], low[j+1:]
		}
		if n, err := strconv.Atoi(low); err == nil && n >= 100 {
			st.Font.Weight = n
			continue
		}
		switch low {
		case "bold", "normal":
			st.Font.Weight = weight(low, 400)
			continue
		case "italic":
			st.Font.Italic = true
			continue
		}
		em := 16.0
		if a.parent != nil {
			em = a.parent.Font.Size
		}
		if l, ok := a.lengthEm(size, em); ok && !l.isAuto() {
			st.Font.Size = l.of(em)
			if lh != "" {
				a.lineHeight(lh)
			}
			st.Font.Family = family(strings.Join(f[i+1:], " "))
			return
		}
	}
}

func (a *applier) lineHeight(low string) {
	if low == "normal" {
		a.st.LineH = 0
		return
	}
	if n, err := strconv.ParseFloat(low, 64); err == nil {
		a.st.LineH = n
		if n == 0 {
			a.st.LineH = -0.001
		}
		return
	}
	if l, ok := a.length(low); ok {
		a.st.LineH = -l.of(a.em())
	}
}

func (a *applier) flex(v string) {
	st := a.st
	switch v {
	case "none":
		st.Grow, st.Shrink, st.Basis = 0, 0, auto
		return
	case "auto":
		st.Grow, st.Shrink, st.Basis = 1, 1, auto
		return
	}
	st.Grow, st.Shrink, st.Basis = 1, 1, px(0)
	n := 0
	for _, f := range fieldsTop(v) {
		if x, err := strconv.ParseFloat(f, 64); err == nil && n < 2 {
			if n == 0 {
				st.Grow = x
			} else {
				st.Shrink = x
			}
			n++
			continue
		}
		if l, ok := a.length(f); ok {
			st.Basis = l
		}
	}
}

// lineHeight is the height of a line of st's text.
func (st *Style) lineHeight() float64 {
	switch {
	case st.LineH < 0:
		return -st.LineH
	case st.LineH == 0:
		return normalLine(st.Font)
	}
	return st.LineH * st.Font.Size
}

// normalLine is line-height:normal: the font's own.
func normalLine(f ui.Font) float64 {
	up, down := metrics(f)
	return up + down
}

// moves reports whether changing a style to b moves anything.
func (st *Style) moves(b *Style) bool {
	x, y := *st, *b
	x.paint, y.paint = paint{}, paint{}
	x.Vars, y.Vars = nil, nil
	return x != y
}
