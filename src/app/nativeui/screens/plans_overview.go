package screens

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Plan settings explains itself (rule 364, mpRenderOverview): a state chip,
// a progress bar with the last and next activity, a card for each setting
// that opens Change settings, and the actions grouped as Run, Cutover and
// Plan.

// fixedText is a label that keeps its size on every window.
func fixedText(s string, size float64, weight int, tone ui.Tone) *ui.Label {
	l := ui.Text(s, size, weight, tone)
	l.FzMin = -1
	return l
}

func pageInk(x *ui.Ctx) ui.Color { return x.Theme.BodyInk() }

// planHead is .mp-sec-head.
func planHead(text string) ui.Widget {
	h := quiet2(fixedText(text, 11, ui.WeightSemibold, ui.ToneMuted))
	h.Upper, h.Spacing = true, .44
	b := ui.VBox(0, h)
	b.Style.Padding.Top = 6
	return b
}

// planGroup is .mp-actgroup: a title, a line on what it is for, and its
// actions stacked across the card.
func planGroup(title, note string, acts ...ui.Widget) ui.Widget {
	h := fixedText(title, 12.5, ui.WeightSemibold, ui.ToneText)
	h.ColorFn = pageInk
	n := quiet2(fixedText(note, 11.5, ui.WeightNormal, ui.ToneMuted))
	n.Wrap, n.LineHeight = true, 1.4
	for _, a := range acts {
		if b, ok := a.(*ui.Button); ok {
			b.Left, b.PadX, b.FontSize, b.Weight = true, 10, 12, ui.WeightMedium
			b.Height = 30
		}
	}
	b := ui.VBox(6, append([]ui.Widget{h, n}, acts...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Page().Surface, Border: x.Theme.Page().LineToken, BorderW: 1, Radius: 8,
			Padding: ui.Insets{Top: 11, Right: 13, Bottom: 11, Left: 13}}
	}
	return b
}

// planSeg is one state's share of the progress bar.
type planSeg struct {
	n    int
	tone string
	what string
}

// planProgress is #mpProgress: the share cut over, the bar split by state
// and the one line to know.
type planProgress struct {
	ui.Node
	big, of, line *ui.Label
	segs          []planSeg
	total         int
}

func newPlanProgress() *planProgress {
	p := &planProgress{
		big:  fixedText("", 20, ui.WeightBold, ui.ToneText),
		of:   quiet2(fixedText("", 12.5, ui.WeightNormal, ui.ToneMuted)),
		line: quiet2(fixedText("", 12, ui.WeightNormal, ui.ToneMuted)),
	}
	p.big.ColorFn = pageInk
	p.line.Wrap, p.line.LineHeight = true, 1.4
	p.Children = []ui.Widget{p.big, p.of, p.line}
	p.Label = "Plan progress"
	return p
}

func (p *planProgress) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 13 + 23.1 + 8 + 8 + 13.0
	if !p.line.Hidden {
		h += 8 + p.line.Measure(x, ui.Size{W: avail.W - 30, H: math.Inf(1)}).H
	}
	return ui.Size{W: avail.W, H: h}
}

func (p *planProgress) bar() ui.Rect {
	b := p.Bounds
	return ui.Rect{X: b.X + 15, Y: b.Y + 13 + 23.1 + 8, W: b.W - 30, H: 8}
}

func (p *planProgress) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	inf := ui.Size{W: math.Inf(1), H: math.Inf(1)}
	bs, os := p.big.Measure(x, inf), p.of.Measure(x, inf)
	p.big.Layout(x, ui.Rect{X: r.X + 15, Y: r.Y + 13 + (22-bs.H)/2, W: bs.W, H: bs.H})
	p.of.Layout(x, ui.Rect{X: r.X + 15 + bs.W + 8, Y: r.Y + 18, W: os.W, H: os.H})
	bar := p.bar()
	p.line.Layout(x, ui.Rect{X: bar.X, Y: bar.Bottom() + 8, W: bar.W, H: r.Bottom() - 13 - bar.Bottom() - 8})
}

// rects are the bar's parts, 2 px apart and at least 4 px wide.
func (p *planProgress) rects() []ui.Rect {
	b := p.bar()
	free, sum := b.W-2*float64(len(p.segs)-1), 0.0
	ws := make([]float64, len(p.segs))
	for i, s := range p.segs {
		ws[i] = math.Max(4, float64(s.n)/float64(p.total)*b.W)
		sum += ws[i]
	}
	// The gaps, and any part held at 4 px, come out of the others.
	k := 1.0
	if sum > free {
		k = free / sum
	}
	out, at := make([]ui.Rect, len(ws)), b.X
	for i := range ws {
		out[i] = ui.Rect{X: at, Y: b.Y, W: math.Max(4, ws[i]*k), H: b.H}
		at += out[i].W + 2
	}
	return out
}

func (p *planProgress) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	c.FillRoundRect(p.Bounds, 8, t.Page().Surface)
	c.StrokeRoundRect(p.Bounds, 8, 1, t.Page().LineToken)
	ui.PaintChildren(x, c, &p.Node)
	b := p.bar()
	c.FillRoundRect(b, 4, t.Page().Surface3)
	rs := p.rects()
	for i, r := range rs {
		r.W = math.Min(r.W, b.Right()-r.X)
		col := map[string]ui.Color{"good": t.Success, "insync": t.Primary, "active": t.Themed(ui.Hex("#60A5FA"), ui.TwinFill), "warn": t.Warning, "bad": t.Danger, "wait": t.Page().LineStrong}[p.segs[i].tone]
		// Only the bar's own ends are round.
		first, last := i == 0, i == len(rs)-1
		if !first && !last || r.W < 8 {
			c.FillRect(r, col)
			continue
		}
		c.FillRoundRect(r, 4, col)
		if !first {
			c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: 4, H: r.H}, col)
		}
		if !last {
			c.FillRect(ui.Rect{X: r.Right() - 4, Y: r.Y, W: 4, H: r.H}, col)
		}
	}
}

func (p *planProgress) Event(_ *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.MouseMove {
		p.Tooltip = ""
		for i, r := range p.rects() {
			if r.Contains(e.Pos) {
				p.Tooltip = plural(p.segs[i].n, "VM") + " " + p.segs[i].what
			}
		}
	}
	return false
}

// planSegs splits the plan's VMs by state; one with its cutover scheduled
// is in sync too and counts once.
func planSegs(sm PlanSummary) []planSeg {
	ready := sm.Ready - sm.Scheduled
	var out []planSeg
	for _, s := range []planSeg{{sm.Done, "good", "cut over"}, {sm.Rolling, "warn", "rolling back"}, {sm.Unsure, "bad", "with a roll back that did not finish"}, {sm.RolledBack, "warn", "rolled back"}, {ready, "insync", "in sync"}, {sm.Testing, "warn", "testing"},
		{sm.Scheduled, "warn", "cutover scheduled"}, {sm.Copying, "active", "copying"}, {sm.Failed, "bad", strings.ToLower(sm.failedWord())},
		{sm.Waiting, "wait", "waiting for the first copy"}} {
		if s.n > 0 {
			out = append(out, s)
		}
	}
	return out
}

// planActivity is the progress card's line: the last thing that happened
// and what comes next.
func planActivity(p Plan, now time.Time) string {
	var last, next time.Time
	what := ""
	at := func(s string) (time.Time, bool) {
		t, err := time.Parse(time.RFC3339Nano, s)
		return t, err == nil && t.Year() > 2000
	}
	for _, v := range p.VMs {
		if t, ok := at(v.CutOver); ok && t.After(last) {
			last, what = t, "cut over "+v.Name
		}
		if t, ok := at(v.LastSync); ok && t.After(last) {
			last, what = t, "synced "+v.Name
		}
		if t, ok := at(v.NextSync); ok && v.State != "done" && !v.Paused && v.Leftover == nil && v.Down == nil && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	when := func(t time.Time) string { return FmtWhen(t.Format(time.RFC3339Nano), now, false) }
	total := p.Summary.Total
	if total == 0 {
		total = len(p.VMs)
	}
	var bits []string
	if what != "" {
		bits = append(bits, "Last activity: "+what+", "+when(last))
	} else if p.Summary.Done == 0 {
		bits = append(bits, "No copy has run yet.")
	}
	switch {
	case p.Paused:
		bits = append(bits, "Paused: nothing copies until you resume it.")
	case total > 0 && p.Summary.Done == total:
		bits = append(bits, "Every VM is cut over; nothing more copies.")
	case !next.IsZero():
		bits = append(bits, "Next sync: "+when(next))
	}
	return strings.Join(bits, " · ")
}

// PlanSetting is one setting card: its name, value and a line about it.
type PlanSetting struct{ Label, Value, Sub string }

var bizHours = regexp.MustCompile(`(?i)business`)

// PlanSettingCards are the cards of a plan's settings; nets are its
// networks (Networks shows with them).
func PlanSettingCards(p Plan, now time.Time, nets []NetMap) []PlanSetting {
	s := p.Settings
	pick := func(on bool, a, b string) string {
		if on {
			return a
		}
		return b
	}
	from := p.Server
	if from == "" {
		from = "the source"
	}
	target, sub := "This Hyper-V host", "From "+from
	if s.RemoteHost != "" {
		target = "Hyper-V host " + pick(s.Node != "", s.Node, s.RemoteHost)
		if s.Node != "" && !strings.EqualFold(s.Node, s.RemoteHost) {
			sub += ", in " + s.RemoteHost
		}
		sub += ", run from this computer"
	}
	var old []string
	if s.DisconnectSource {
		old = append(old, "network disconnected")
	}
	if !s.KeepSourceName {
		r := "renamed MIGRATED"
		if s.RenameAfterHours > 0 {
			r += " after " + renameWindow(s.RenameAfterHours)
		}
		old = append(old, r)
	}
	oldText := "Left as it is"
	if len(old) > 0 {
		oldText = capFirst(strings.Join(old, ", "))
	}
	own := 0
	for _, v := range p.VMs {
		for _, val := range v.Overrides {
			if val != nil {
				own++
				break
			}
		}
	}
	ownText := "Others wait their turn"
	if own > 0 {
		ownText = plural(own, "VM") + " with settings of " + pick(own == 1, "its", "their") + " own"
	}
	thr := p.Throttle
	if thr == "" {
		thr = "no limit"
	}
	every, first := "Not on a schedule", "Each VM, until its cutover"
	if s.SyncMinutes > 0 {
		every = "Every " + mpDuration(float64(s.SyncMinutes*60))
	}
	if t := rpTime(s.StartAt); t != "" {
		first = "First copies start " + FmtWhen(t, now, false)
	}
	atOnce := s.Concurrency
	if atOnce == 0 {
		atOnce = 1
	}
	out := []PlanSetting{
		{"Moves to", target, sub},
		{"Keeps in sync", every, first},
		{"VMs copied at once", formatCount(atOnce), ownText},
		{"Bandwidth", capFirst(thr), pick(bizHours.MatchString(thr), "Business hours are Monday to Friday", "Copies may use the full network")},
		{"High availability", pick(s.Cluster, "Yes, clustered", "No"), pick(s.Cluster, "New VMs join the failover cluster", "New VMs run on one host")},
		{"Old VM after cutover", oldText, pick(s.EjectMedia, "CD/DVD images are ejected before copying", "Shut down and kept for roll back")},
		{"New VMs", pick(!s.FixUp, "Fixed up by hand", pick(s.FixUpOffline, "Fixed up automatically", "Need a guest account")), pick(!s.FixUp, "Use Prepare and fix up on each VM", pick(s.FixUpOffline, "IP settings, VMware Tools, drivers and activation", "Without one they are not fixed up"))},
		{"After cutover", pick(s.StartVMs, "New VMs start", "New VMs stay off"), pick(s.KeepMAC, "Each adapter keeps its MAC address", "Adapters get new MAC addresses")},
	}
	if c := planNetCard(nets); c != nil {
		out = append(out, *c)
	}
	return append(out, PlanSetting{"Test VMs", pick(s.TestSwitch != "", "On "+s.TestSwitch, "Disconnected"), pick(s.TestSwitch != "", "Test VMs join this switch", "Production is never touched by a test")})
}

// planSetCard is .mp-setcard, with Change at its top right.
type planSetCard struct {
	ui.Node
	label, value, sub *ui.Label
	change            *ui.LinkButton
}

func newPlanSetCard(change func()) *planSetCard {
	k := &planSetCard{
		label:  quiet2(fixedText("", 11, ui.WeightSemibold, ui.ToneMuted)),
		value:  fixedText("", 13, ui.WeightSemibold, ui.ToneText),
		sub:    quiet2(fixedText("", 11.5, ui.WeightNormal, ui.ToneMuted)),
		change: ui.NewLinkButton("Change", change),
	}
	k.value.ColorFn = pageInk
	k.change.Size = 11.5
	k.Children = []ui.Widget{k.label, k.value, k.sub, k.change}
	return k
}

func (k *planSetCard) set(s PlanSetting) {
	k.label.Text, k.value.Text, k.sub.Text = s.Label, s.Value, s.Sub
	k.value.Tooltip, k.sub.Tooltip = s.Value, s.Sub
	k.change.Tooltip = "Change " + strings.ToLower(s.Label) + " in this plan’s settings"
}

func (k *planSetCard) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 77.5} }

func (k *planSetCard) Layout(x *ui.Ctx, r ui.Rect) {
	k.Bounds = r
	in := ui.Rect{X: r.X + 13, W: r.W - 26}
	line := func(l *ui.Label, y, w, h float64) { l.Layout(x, ui.Rect{X: in.X, Y: r.Y + y, W: w, H: h}) }
	line(k.label, 11, in.W-52, 16)
	line(k.value, 29, in.W, 18.8)
	line(k.sub, 49.8, in.W, 16.7)
	c := k.change.Measure(x, ui.Size{W: in.W, H: r.H})
	k.change.Layout(x, ui.Rect{X: r.Right() - 11 - c.W, Y: r.Y + 9, W: c.W, H: 16.7})
}

func (k *planSetCard) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(k.Bounds, 8, x.Theme.Page().Surface2)
	c.StrokeRoundRect(k.Bounds, 8, 1, x.Theme.Page().LineToken)
	ui.PaintChildren(x, c, &k.Node)
}

func (k *planSetCard) Event(*ui.Ctx, *ui.Event) bool { return false }

// overview fills the chip, the progress card and the setting cards.
func (s *PlanSettings) overview(p Plan, now time.Time) {
	sm := p.Summary
	total := sm.Total
	if total == 0 {
		total = len(p.VMs)
	}
	st, tone := PlanState(sm, p.Paused)
	if st == "" {
		st = "No VMs"
		if total > 0 {
			st = "In progress"
		}
	}
	ct := map[string]ui.ChipTone{"done": ui.ChipGood, "failed": ui.ChipDanger, "paused": ui.ChipWarning, "rolledback": ui.ChipWarning}[tone]
	s.chip.Text, s.chip.Colors = st, ui.NewChip("", ct).Colors
	pr := s.progress
	pct := 0
	if total > 0 {
		pct = int(math.Floor(float64(sm.Done)*100/float64(total) + .5))
	}
	pr.big.Text = fmt.Sprintf("%d%%", pct)
	pr.of.Text = plural(sm.Done, "VM") + " of " + formatCount(total) + " cut over"
	pr.segs, pr.total = nil, total
	if total > 0 {
		pr.segs = planSegs(sm)
	}
	pr.line.Text = planActivity(p, now)
	pr.line.Hidden = pr.line.Text == ""
	cards := PlanSettingCards(p, now, p.networks(s.inv))
	// The cards stay between readings, so the focused Change keeps focus.
	for len(s.cards.Children) < len(cards) {
		s.cards.Children = append(s.cards.Children, newPlanSetCard(func() { s.openForm(true) }))
	}
	s.cards.Children = s.cards.Children[:len(cards)]
	for i, c := range cards {
		s.cards.Children[i].(*planSetCard).set(c)
	}
}
