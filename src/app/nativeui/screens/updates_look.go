package screens

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The updater's look (rule 393): the bar, the update window and Settings,
// Updates share one design. An icon tile for the state, a title and one
// sentence, [installed] → [new] [size] tags, the What's new card, a striped
// download bar that turns green while the file is checked, and the plain
// promises of what installing does.

// updIcons are the page's UPD_ICONS, drawn in a 24-unit view box.
var updIcons = map[string]struct {
	path   string
	stroke float64
}{
	"download": {"M12 4v11 M7 10.5 12 15.5 17 10.5 M5 20h14", 2.2},
	"check":    {"M5 12.5 10 17.5 19 7", 2.4},
	"refresh":  {"M20 11a8 8 0 1 0-2.3 5.7 M20 4v7h-7", 2.2},
	"alert":    {"M12 6v8 M12 18.5v.01", 2.4},
}

// drawUpdIcon strokes one of updIcons into r, turned by turn radians.
func drawUpdIcon(c ui.Canvas, name string, r ui.Rect, col ui.Color, turn float64) {
	ic, ok := updIcons[name]
	if !ok {
		return
	}
	lines, err := ui.ParsePath(ic.path)
	if err != nil {
		return
	}
	s, sin, cos := r.W/24, math.Sin(turn), math.Cos(turn)
	out := make([][]ui.Point, len(lines))
	for i, l := range lines {
		for _, p := range l {
			dx, dy := (p.X-12)*s, (p.Y-12)*s
			out[i] = append(out[i], ui.Point{X: r.X + r.W/2 + dx*cos - dy*sin, Y: r.Y + r.H/2 + dx*sin + dy*cos})
		}
	}
	c.StrokePath(out, ic.stroke*s, col)
}

// updPhase is where a repeating animation of this length is now, 0 to 1,
// and asks for the next frame. It rests at 0 while animations are off or
// skipped on a slow computer (rule 357).
var updFrame struct {
	pending bool
	start   time.Time
}

func updPhase(x *ui.Ctx, every time.Duration) float64 {
	if x.Host == nil || !ui.Motion.Allowed() {
		return 0
	}
	if updFrame.start.IsZero() {
		updFrame.start = time.Now()
	}
	if !updFrame.pending {
		updFrame.pending = true
		h := x.Host
		h.After(50*time.Millisecond, func() {
			updFrame.pending = false
			h.Invalidate()
		})
	}
	return math.Mod(float64(time.Since(updFrame.start))/float64(every), 1)
}

// kind is updKind: the update's state in one word.
func (s *UpdateState) kind() string {
	switch {
	case s == nil:
		return "idle"
	case s.TestBuild:
		return "testbuild"
	case s.Status == "installing":
		return "installing"
	case s.InstallFailed && s.exists():
		return "failed"
	case s.Downloading && s.Phase == "verifying":
		return "verifying"
	case s.Downloading:
		return "downloading"
	case s.CanInstall:
		return "ready"
	case s.Checking:
		return "checking"
	case s.Status == "error" && s.Available:
		return "error"
	case s.Available:
		return "available"
	case s.Status == "error" || s.Status == "offline":
		return "checkerror"
	case s.Status == "current" || s.Status == "up-to-date" || s.Status == "uptodate":
		return "uptodate"
	}
	return "idle"
}

func updBad(kind string) bool {
	return kind == "failed" || kind == "error" || kind == "checkerror"
}

func updGood(kind string) bool { return kind == "ready" || kind == "uptodate" }

// what is updWhat with the page's Stable version.
func (s *UpdateState) what() string {
	switch {
	case s.ToStable:
		return "Stable version "
	case updTestBuild.MatchString(s.LatestVersion):
		return "Test build "
	}
	return "Version "
}

// titleFor is updTitle.
func (s *UpdateState) titleFor(kind string) string {
	v := ""
	if s != nil {
		v = s.LatestVersion
	}
	switch kind {
	case "testbuild":
		return s.Title
	case "checking":
		return "Checking for updates"
	case "uptodate":
		return "You are up to date"
	case "available":
		return s.what() + v + " is available"
	case "downloading":
		return "Downloading " + v
	case "verifying":
		return "Checking " + v
	case "ready":
		return "Ready to install " + v
	case "installing":
		return "Installing " + v
	case "failed":
		return "Update not installed"
	case "error":
		return "Update needs attention"
	case "checkerror":
		return "Update check needs attention"
	}
	return "App updates"
}

func orText(s, other string) string {
	if s = strings.TrimSpace(s); s == "" {
		return other
	}
	return s
}

// sentence is updSentence.
func (s *UpdateState) sentence(kind string) string {
	switch kind {
	case "testbuild":
		return s.Message
	case "checking":
		return "Looking for a newer version on GitHub."
	case "uptodate":
		return "Version " + s.InstalledVersion + " is the latest."
	case "available":
		if s.ToStable {
			return s.Message
		}
		return "Download it now. Nothing changes until you choose to install."
	case "downloading":
		return "The app keeps working while the update downloads."
	case "verifying":
		return "Checking the download’s SHA-256 and publisher signature."
	case "ready":
		return "Review the update, then the app restarts to finish."
	case "installing":
		return "The app closes and opens again on the new version."
	case "failed":
		return orText(s.Message+" "+s.Notice, "The update did not install. Your current version is still running.")
	case "error":
		return orText(s.Message, "The download did not finish.") + " Retry download to try again."
	case "checkerror":
		return orText(s.Message, "The update feed could not be read. Check for updates to try again.")
	}
	if s == nil || s.AutoCheck {
		return "The app checks for updates shortly after it starts and every few minutes."
	}
	return "Automatic checks are off. Use Check for updates."
}

// downloadWords is the label of every Download update button.
func (s *UpdateState) downloadWords() string {
	switch {
	case s.Downloading && s.Phase == "verifying":
		return "Checking…"
	case s.Downloading:
		return "Downloading…"
	case s.kind() == "error":
		return "Retry download"
	}
	return "Download update"
}

// updSize is the offered download's size, 0 while it is not known.
func (s *UpdateState) updSize() int64 {
	if s.Size > 0 {
		return s.Size
	}
	return s.Total
}

// --- widgets ---

// updTile is .upd-tile: the state at a glance.
type updTile struct {
	ui.Node
	kind   string
	size   float64
	radius float64
}

func (t *updTile) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: t.size, H: t.size} }
func (t *updTile) Layout(_ *ui.Ctx, r ui.Rect)      { t.Bounds = r }
func (t *updTile) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (t *updTile) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	bg, fg, icon := th.PrimarySoft, updQuiet(x), "refresh"
	switch {
	case updBad(t.kind):
		bg, fg, icon = th.DangerSoft, th.Danger, "alert"
	case updGood(t.kind):
		bg, fg, icon = th.SuccessSoft, th.Success, "check"
	case t.kind == "available" || t.kind == "downloading":
		icon = "download"
	}
	turn := 0.0
	if t.kind == "checking" || t.kind == "verifying" || t.kind == "installing" {
		turn = 2 * math.Pi * updPhase(x, 1800*time.Millisecond)
	}
	r := t.Bounds
	c.FillRoundRect(r, t.radius, bg)
	in := t.size * 0.42 / 2
	drawUpdIcon(c, icon, r.Inset(ui.Uniform(in)), fg, turn)
}

// updQuiet is .upd-quiet: the primary blue, lighter in the dark theme.
func updQuiet(x *ui.Ctx) ui.Color {
	if x.Theme.IsDark() {
		return ui.Hex("#93C5FD")
	}
	return x.Theme.Primary
}

// updLink is a .link-button.upd-quiet.
func updLink(text string, fn func()) *ui.LinkButton {
	b := ui.NewLinkButton(text, fn)
	b.Fold, b.Quiet = false, updQuiet
	return b
}

// updButton is .upd-icon-btn: a button with one of updIcons before its words.
func updButton(text, icon string, primary bool, fn func()) *ui.Button {
	b := setButton(text, primary, fn)
	b.PageLook = true
	b.IconSize, b.Gap = 15, 7
	b.IconFn = func(c ui.Canvas, r ui.Rect, col ui.Color) { drawUpdIcon(c, icon, r, col, 0) }
	return b
}

// updTag is .upd-tag.
func updTag(text, kind, tip string) ui.Widget {
	l := ui.Text(text, 12, ui.WeightNormal, ui.ToneText)
	l.FzMin, l.LineHeight = 10.5, 1.5
	l.ColorFn = func(x *ui.Ctx) ui.Color {
		switch kind {
		case "fresh":
			return x.Theme.OnPrimarySoft
		case "muted":
			return x.Theme.Ink2
		}
		return x.Theme.Ink
	}
	b := ui.HBox(0, l)
	b.Tooltip = tip
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		// The padding takes in the 1 px border.
		st := ui.Style{Radius: 5, Padding: ui.Insets{Top: 2, Right: 8, Bottom: 3, Left: 8}}
		if kind == "fresh" {
			st.Background = x.Theme.PrimarySoft
		} else {
			st.Border, st.BorderW = x.Theme.LineStrong, 1
		}
		return st
	}
	return b
}

// updTags is updRenderTags: [installed] → [new] [size], or Installed X.
type updTags struct{ *ui.Box }

func newUpdTags() *updTags {
	t := &updTags{ui.HBox(6)}
	t.Align = ui.AlignCenter
	return t
}

func (t *updTags) set(s *UpdateState) {
	t.Children = nil
	if s == nil {
		return
	}
	if s.LatestVersion != "" && s.exists() {
		if s.InstalledVersion != "" && s.InstalledVersion != s.LatestVersion {
			arrow := ui.Text("→", 14, ui.WeightNormal, ui.ToneText)
			arrow.FzMin = 10.5
			arrow.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink2 }
			t.Children = append(t.Children, updTag(s.InstalledVersion, "", "Installed version"), arrow)
		}
		t.Children = append(t.Children, updTag(s.LatestVersion, "fresh", "New version"))
		if n := s.updSize(); n > 0 {
			t.Children = append(t.Children, updTag(updBytes(n), "muted", "Download size"))
		}
	} else if s.InstalledVersion != "" {
		t.Children = append(t.Children, updTag("Installed "+s.InstalledVersion, "muted", ""))
	}
	t.Hidden = len(t.Children) == 0
}

// texts lists the tags' words, for tests.
func (t *updTags) texts() []string {
	var out []string
	for _, w := range t.Children {
		if b, ok := w.(*ui.Box); ok {
			out = append(out, b.Children[0].(*ui.Label).Text)
		}
	}
	return out
}

// updInline is updInline: a note's words, where only **bold** and `code`
// are styled.
type updInline struct {
	ui.Node
	words []updWord
	lines [][]updWord
}

type updWord struct {
	text  string
	style byte // 0, 'b' or 'c'
	space bool // a space comes before it
	x, w  float64
}

var updInlineParts = regexp.MustCompile("\\*\\*[^*]+\\*\\*|`[^`]+`")

func newUpdInline(text string) *updInline {
	n := &updInline{}
	space := false
	add := func(s string, style byte) {
		for i, f := range strings.Split(s, " ") {
			if i > 0 {
				space = true
			}
			if f == "" {
				continue
			}
			n.words = append(n.words, updWord{text: f, style: style, space: space})
			space = false
		}
	}
	at := 0
	for _, m := range updInlineParts.FindAllStringIndex(text, -1) {
		add(text[at:m[0]], 0)
		if p := text[m[0]:m[1]]; p[0] == '`' {
			add(p[1:len(p)-1], 'c')
		} else {
			add(p[2:len(p)-2], 'b')
		}
		at = m[1]
	}
	add(text[at:], 0)
	return n
}

// plainNote is a note without its ** and ` marks.
func plainNote(s string) string { return strings.NewReplacer("**", "", "`", "").Replace(s) }

func (n *updInline) font(x *ui.Ctx, style byte) ui.Font {
	size := x.FzSize(12.5, 10.5)
	switch style {
	case 'b':
		return x.Theme.SansFont(size, ui.WeightBold)
	case 'c':
		return x.Theme.MonoFont(size*0.92, ui.WeightNormal)
	}
	return x.Theme.SansFont(size, ui.WeightNormal)
}

func (n *updInline) lh(x *ui.Ctx) float64 { return x.FzSize(12.5, 10.5) * 1.5 }

func (n *updInline) wrap(x *ui.Ctx, w float64) [][]updWord {
	gap := x.Measure(n.font(x, 0), " ").W
	var lines [][]updWord
	var line []updWord
	at := 0.0
	put := func(q updWord) {
		q.w = x.Measure(n.font(x, q.style), q.text).W
		if q.style == 'c' {
			q.w += 6
		}
		if q.space && len(line) > 0 {
			at += gap
		}
		if len(line) > 0 && at+q.w > w && q.space {
			lines, line, at = append(lines, line), nil, 0
		}
		// Words of one style are drawn in one go, so they space as text does.
		if k := len(line) - 1; k >= 0 && q.space && line[k].style == q.style && q.style != 'c' {
			line[k].text += " " + q.text
			line[k].w = x.Measure(n.font(x, q.style), line[k].text).W
			at = line[k].x + line[k].w
			return
		}
		q.x = at
		at += q.w
		line = append(line, q)
	}
	for _, q := range n.words {
		// A word wider than the line breaks anywhere, as on the page.
		parts := ui.WrapText(x, n.font(x, q.style), q.text, math.Max(20, w-6))
		for i, p := range parts {
			put(updWord{text: p, style: q.style, space: q.space || i > 0})
		}
	}
	if len(line) > 0 {
		lines = append(lines, line)
	}
	return lines
}

func (n *updInline) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) || w <= 0 {
		w = 1e5
	}
	lines, wide := n.wrap(x, w), 0.0
	for _, l := range lines {
		q := l[len(l)-1]
		wide = math.Max(wide, q.x+q.w)
	}
	return ui.Size{W: math.Min(w, math.Ceil(wide)), H: n.lh(x) * float64(len(lines))}
}

func (n *updInline) Layout(x *ui.Ctx, r ui.Rect) {
	n.Bounds = r
	n.lines = n.wrap(x, r.W)
}

func (n *updInline) Event(*ui.Ctx, *ui.Event) bool { return false }

func (n *updInline) Paint(x *ui.Ctx, c ui.Canvas) {
	lh := n.lh(x)
	for i, l := range n.lines {
		row := ui.Rect{X: n.Bounds.X, Y: n.Bounds.Y + float64(i)*lh, W: n.Bounds.W, H: lh}
		for _, q := range l {
			f, at := n.font(x, q.style), row.X+q.x
			if q.style == 'c' {
				h := f.Size * 1.14
				c.FillRoundRect(ui.Rect{X: at, Y: row.Y + (lh-h)/2, W: q.w, H: h}, 3, x.Theme.Surface3)
				at += 3
			}
			ui.TextCentered(c, f, x.Theme.Ink, at, row, q.text)
		}
	}
}

// updNotes is updRenderNotes: the What's new card with its blue rail.
type updNotes struct {
	*ui.Box
	// max, when set, shows that many notes and an All release notes button
	// that calls all; 0 shows every note and scrolls past 300 px.
	max int
	all func()
}

func newUpdNotes(max int, all func()) *updNotes {
	n := &updNotes{Box: ui.VBox(0), max: max, all: all}
	n.StyleFn = func(x *ui.Ctx) ui.Style {
		sp := x.Sp()
		return ui.Style{Background: x.Theme.Surface2, Border: x.Theme.LineToken, BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 1 + 10*sp, Right: 1 + 14*sp, Bottom: 1 + 10*sp, Left: 1 + 16*sp}}
	}
	n.Hidden = true
	return n
}

func (n *updNotes) Paint(x *ui.Ctx, c ui.Canvas) {
	n.Box.Paint(x, c)
	r := n.Bounds
	// The rail follows the card's rounded left corners.
	c.PushClip(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H})
	c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: 18, H: r.H}, 9, updQuiet(x))
	c.PopClip()
}

func (n *updNotes) set(s *UpdateState) {
	n.Hidden = s == nil || !s.Available || s.LatestVersion == ""
	n.Children = nil
	if n.Hidden {
		return
	}
	h := ui.Text("What's new", 13.5, 650, ui.ToneText)
	h.FzMin = 11
	h.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink }
	head := ui.HBox(8, h, ui.Spacer(), updTag(s.LatestVersion, "fresh", ""))
	head.Align = ui.AlignCenter
	list := func(items []string) ui.Widget {
		b := ui.VBox(3)
		for _, it := range items {
			dot := ui.Text("•", 12.5, ui.WeightBold, ui.ToneText)
			dot.FzMin, dot.LineHeight, dot.FixedW = 10.5, 1.5, 14
			dot.ColorFn = updQuiet
			t := newUpdInline(it)
			t.Grow, t.Shrink = 1, true
			row := ui.HBox(0, dot, t)
			row.Align = ui.AlignStart
			row.Style.Padding.Left = 2
			b.Children = append(b.Children, row)
		}
		return b
	}
	body := ui.VBox(0)
	total := len(s.Notes) + len(s.Details)
	switch {
	case total == 0:
		body.Children = []ui.Widget{setHelp("Fixes and improvements. Release notes shows the full page.")}
	case n.max > 0 && total > n.max:
		some := append(append([]string(nil), s.Notes...), s.Details...)[:n.max]
		more := updLink("All release notes ("+strconv.Itoa(total)+")", n.all)
		more.Flush = true
		row := ui.HBox(0, more, ui.Spacer())
		row.Style.Padding.Top = 8
		body.Children = []ui.Widget{list(some), row}
	default:
		if len(s.Notes) > 0 {
			body.Children = append(body.Children, list(s.Notes))
		}
		if len(s.Details) > 0 {
			k := updKicker("Also in this release")
			box := ui.VBox(0, k)
			box.Style.Padding = ui.Insets{Top: 6, Bottom: 3}
			body.Children = append(body.Children, box, list(s.Details))
		}
	}
	n.Children = []ui.Widget{ui.VBox(6, head, body)}
	if n.max == 0 {
		sc := ui.NewScroll(ui.VBox(6, head, body))
		sc.MaxH = 280
		n.Children = []ui.Widget{sc}
	}
}

// updKicker is .upd-kicker and .upd-notes-kicker: small capitals.
func updKicker(text string) *ui.Label {
	k := ui.Text(text, 11, 650, ui.ToneText)
	k.FzMin, k.Upper, k.Spacing = 10, true, 0.4
	k.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink2 }
	return k
}

// updBar is .upd-bar: 9 px, a blue gradient under moving stripes, green
// while the file is checked, or a running part while it installs.
type updBar struct {
	ui.Node
	pct  int
	done bool
}

func (b *updBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 9} }
func (b *updBar) Layout(_ *ui.Ctx, r ui.Rect)              { b.Bounds = r }
func (b *updBar) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (b *updBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, 5, x.Theme.Surface3)
	fill := r
	switch {
	case b.pct < 0:
		if !ui.Motion.Allowed() {
			c.FillRoundRect(r, 5, ui.Mix(x.Theme.Primary, 0.5, x.Theme.Surface3))
			return
		}
		fill.W = r.W * 0.35
		fill.X = r.X + fill.W*(-1+3.9*updPhase(x, 1300*time.Millisecond))
	default:
		fill.W = r.W * math.Min(100, float64(b.pct)) / 100
	}
	if fill.W <= 0 {
		return
	}
	c.PushClip(r)
	defer c.PopClip()
	if b.done {
		c.FillRoundRect(fill, 5, x.Theme.Success)
		return
	}
	// linear-gradient(90deg, primary, #60A5FA), in steps the eye can't see.
	light := ui.Hex("#60A5FA")
	const steps = 24
	c.FillRoundRect(fill, 5, x.Theme.Primary)
	if fill.W > 20 {
		c.FillRoundRect(ui.Rect{X: fill.Right() - 12, Y: fill.Y, W: 12, H: fill.H}, 5, light)
		in := ui.Rect{X: fill.X + 5, Y: fill.Y, W: fill.W - 10, H: fill.H}
		for i := 0; i < steps; i++ {
			x0, x1 := math.Round(in.X+in.W*float64(i)/steps), math.Round(in.X+in.W*float64(i+1)/steps)
			c.FillRect(ui.Rect{X: x0, Y: in.Y, W: x1 - x0, H: in.H}, ui.Mix(light, (float64(i)+0.5)/steps, x.Theme.Primary))
		}
	}
	if b.pct < 0 {
		return
	}
	c.PushClip(ui.Rect{X: fill.X + 1, Y: fill.Y, W: math.Max(0, fill.W-2), H: fill.H})
	white := ui.Color{R: 255, G: 255, B: 255, A: 46}
	for at := fill.X - 17 + 17*updPhase(x, 1600*time.Millisecond); at < fill.Right(); at += 17 {
		c.FillPath([][]ui.Point{{{X: at, Y: fill.Bottom()}, {X: at + 8.5, Y: fill.Bottom()}, {X: at + 8.5 + fill.H, Y: fill.Y}, {X: at + fill.H, Y: fill.Y}}}, white)
	}
	c.PopClip()
}

// updProgressView is updRenderProgress: bytes and percent over the bar, and
// the ✓ note under it.
type updProgressView struct {
	*ui.Box
	label, detail, note *ui.Label
	bar                 *updBar
}

func updSmall(text string, size float64, weight int) *ui.Label {
	l := ui.Text(text, size, weight, ui.ToneText)
	l.FzMin = 10.5
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink2 }
	return l
}

// updTick is one ✓ line.
func updTick(l *ui.Label) *ui.Box {
	tick := updSmall("✓", l.Size, ui.WeightBold)
	tick.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Success }
	l.Wrap, l.Grow, l.Shrink = true, 1, true
	row := ui.HBox(7, tick, l)
	row.Align = ui.AlignStart
	return row
}

func newUpdProgressView() *updProgressView {
	p := &updProgressView{label: updSmall("", 12, ui.WeightNormal), detail: updSmall("", 12, 650), note: updSmall("", 11.5, ui.WeightNormal), bar: &updBar{}}
	p.detail.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink }
	p.Box = ui.VBox(6, ui.VBox(5, ui.HBox(8, p.label, ui.Spacer(), p.detail), p.bar), updTick(p.note))
	p.Hidden = true
	return p
}

func (p *updProgressView) set(s *UpdateState) {
	pr := updProgressOf(s)
	p.Hidden = pr == nil
	if pr == nil {
		return
	}
	p.label.Text, p.detail.Text, p.bar.pct, p.bar.done = pr.label, pr.detail, pr.pct, pr.done
	p.note.Text = pr.note
	if pr.note == "" {
		p.note.Text = "Checked against the release’s SHA-256 and publisher signature before it can be installed."
	}
}

// updHead is updHeader: the tile, a small line above, the state's title and
// one sentence.
type updHead struct {
	*ui.Box
	tile                    *updTile
	kicker, title, sentence *ui.Label
}

func newUpdHead(kicker string) *updHead {
	h := &updHead{tile: &updTile{size: 40, radius: 10}, kicker: updKicker(kicker)}
	h.title = ui.Text("", 16, 650, ui.ToneText)
	h.title.FzMin, h.title.Wrap = 12, true
	h.title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink }
	h.sentence = updSmall("", 12.5, ui.WeightNormal)
	h.sentence.Wrap = true
	h.sentence.ColorFn = func(x *ui.Ctx) ui.Color {
		if updBad(h.tile.kind) {
			return x.Theme.DangerInk
		}
		return x.Theme.Ink2
	}
	text := ui.VBox(1.5, h.kicker, h.title, h.sentence)
	text.Grow, text.Shrink = 1, true
	h.Box = ui.HBox(8.4, h.tile, text)
	return h
}

func (h *updHead) set(s *UpdateState, kind string) {
	h.tile.kind = kind
	h.title.Text, h.sentence.Text = s.titleFor(kind), s.sentence(kind)
}

// updCard paints a rounded card with the state's color along its top edge.
func updCard(x *ui.Ctx, c ui.Canvas, r ui.Rect, top ui.Color) {
	c.FillRoundRect(r, 12, x.Theme.LineToken)
	c.PushClip(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 6})
	c.FillRoundRect(r, 12, top)
	c.PopClip()
	c.FillRoundRect(ui.Rect{X: r.X + 1, Y: r.Y + 3, W: r.W - 2, H: r.H - 4}, 11, x.Theme.Surface)
}

func updTopColor(x *ui.Ctx, kind string) ui.Color {
	switch {
	case updBad(kind):
		return x.Theme.Danger
	case updGood(kind):
		return x.Theme.Success
	}
	return x.Theme.Primary
}

// updCardBox is .upd-card on Settings, Updates.
type updCardBox struct {
	*ui.Box
	kind string
}

func (b *updCardBox) Paint(x *ui.Ctx, c ui.Canvas) {
	updCard(x, c, b.Bounds, updTopColor(x, b.kind))
	b.Box.Paint(x, c)
}
