package screens

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The parts of Jobs' details pane (asPaneRender, mpVmBody and
// dpTasksPhase4): the step track with its next step, the usable copy
// badge, a running step's bar, the facts beside them, and the Tasks
// column's order.

// paneInk is a label in one of the page's own colors, sized as its CSS
// max(10.5px, size*fz).
func paneInk(s string, size float64, weight int, ink string) *ui.Label {
	return bodyText(s, size, weight, ink)
}

// trackLine is .vm-track in the details: the five steps and the Next line.
type trackLine struct {
	ui.Node
	States []string
	Next   string
	tips   tipSpots
}

// two says whether the Next line needs a line of its own (flex-wrap).
func (t *trackLine) two(x *ui.Ctx, w float64) bool {
	if t.Next == "" {
		return false
	}
	at := 0.0
	for i, name := range TrackStages {
		f := x.Theme.SansFont(10.5, ui.WeightNormal)
		if i < len(t.States) && (t.States[i] == trkCurrent || t.States[i] == trkFailed || t.States[i] == trkWarn) {
			f = x.Theme.SansFont(10.5, ui.WeightSemibold)
		}
		at += x.Measure(f, name).W + 16*x.Sp() + 2
	}
	return at+4+x.Measure(x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal), t.Next).W > w
}

// lines is the Next line on lines of its own: a long one wraps.
func (t *trackLine) lines(x *ui.Ctx, w float64) []string {
	return ui.WrapText(x, x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal), t.Next, w-4)
}

func (t *trackLine) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if t.two(x, avail.W) {
		return ui.Size{W: avail.W, H: 17.8 + 2 + 15.2*float64(len(t.lines(x, avail.W)))}
	}
	return ui.Size{W: avail.W, H: 17.8}
}
func (t *trackLine) Layout(_ *ui.Ctx, r ui.Rect)   { t.Bounds = r }
func (t *trackLine) Event(*ui.Ctx, *ui.Event) bool { return false }
func (t *trackLine) Paint(x *ui.Ctx, c ui.Canvas) {
	line := t.Bounds
	line.H = math.Min(line.H, 17.8)
	t.tips = tipSpots{}
	at := paintTrack(x, c, t.States, t.Bounds.X, line, func(at ui.Rect, s string) { t.tips.add("", at, s) })
	if t.Next == "" {
		return
	}
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	at += 4
	if t.Bounds.H > 30 {
		line = ui.Rect{X: t.Bounds.X, Y: line.Bottom() + 2, W: t.Bounds.W, H: 15.2}
		for _, s := range t.lines(x, t.Bounds.W) {
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#334156"), ui.TwinText), line.X+4, line, s)
			line.Y += line.H
		}
		return
	}
	ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#334156"), ui.TwinText), at, line, ui.TextFits(c, f, t.Next, t.Bounds.Right()-at))
}

// TipAt says what the step under p means (statusTrack's titles).
func (t *trackLine) TipAt(p ui.Point) string { return t.tips.under("", p) }

// usablePill is .usable-badge; without OnClick it only informs.
type usablePill struct {
	ui.Node
	Text, Small string
	OnClick     func()
}

func (b *usablePill) font(x *ui.Ctx) ui.Font {
	return x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
}

func (b *usablePill) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	f := b.font(x)
	w := x.Measure(f, b.Text).W + 2 + 16*x.Sp()
	if b.Small != "" {
		w += 6*x.Sp() + x.Measure(f, b.Small).W
	}
	return ui.Size{W: math.Ceil(w), H: math.Ceil(x.Measure(f, "Ag").H) + 4}
}
func (b *usablePill) Layout(_ *ui.Ctx, r ui.Rect) { b.Bounds = r }
func (b *usablePill) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r, f := x.Theme, b.Bounds, b.font(x)
	fill, line, ink := "#f2fbf5", "#a7d8b8", "#1f6a3a"
	if b.OnClick == nil {
		fill, line, ink = "#f5f8fd", "#d6e0ee", "#52647c"
	} else if x.Hovered(b) {
		line = "#1d8a52"
	}
	c.FillRoundRect(r, math.Min(10, r.H/2), t.Themed(ui.Hex(fill), ui.TwinFill))
	c.StrokeRoundRect(r, math.Min(10, r.H/2), 1, t.Themed(ui.Hex(line), ui.TwinFill))
	at := r.X + 1 + 8*x.Sp()
	ui.TextCentered(c, f, t.Themed(ui.Hex(ink), ui.TwinText), at, r, b.Text)
	if b.Small != "" {
		at += x.Measure(f, b.Text).W + 6*x.Sp()
		ui.TextCentered(c, f, t.Themed(ui.Hex("#3c5a48"), ui.TwinText).WithAlpha(0.85), at, r, b.Small)
	}
	if x.FocusVisible(b) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 12, 2, t.Accent.WithAlpha(0.5))
	}
}
func (b *usablePill) Event(x *ui.Ctx, e *ui.Event) bool {
	if b.OnClick == nil {
		return false
	}
	return (&ui.Button{OnClick: b.OnClick, Node: b.Node}).Event(x, e)
}

// stepBox is .mp-progress or .as-progress: what runs, its bar and its
// figures. max is the widest it gets (520 px beside the facts).
func stepBox(text string, pct int, busy bool, tone string, bits []string, max float64) ui.Widget {
	bar := &bulkBar{Pct: pct, Tone: tone, Busy: busy}
	kids := []ui.Widget{}
	if text != "" {
		kids = append(kids, paneInk(text, 11.5, ui.WeightNormal, "#1b2942"))
	}
	kids = append(kids, bar)
	if len(bits) > 0 {
		kids = append(kids, paneInk(strings.Join(bits, " · "), 11.5, ui.WeightNormal, "#52647c"))
	}
	b := ui.VBox(3, kids...)
	if max <= 0 {
		return b
	}
	return &capWidth{Node: ui.Node{Children: []ui.Widget{b}}, max: max}
}

// capWidth is max-width for one child.
type capWidth struct {
	ui.Node
	max float64
}

func (b *capWidth) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	s := ui.MeasureOf(x, b.Children[0], ui.Size{W: math.Min(avail.W, b.max), H: avail.H})
	return ui.Size{W: math.Min(avail.W, b.max), H: s.H}
}
func (b *capWidth) Layout(x *ui.Ctx, r ui.Rect) {
	b.Bounds = r
	r.W = math.Min(r.W, b.max)
	b.Children[0].Layout(x, r)
}
func (b *capWidth) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &b.Node) }
func (b *capWidth) Event(*ui.Ctx, *ui.Event) bool { return false }

// fact is one of dpFacts' pairs whose value is more than words.
type fact struct {
	Name  string
	Value ui.Widget
}

// factLabel is wrapping text of a fixed size (.dp-facts does not scale).
func factLabel(s string, size float64, ink func(ui.Theme) ui.Color) *ui.Label {
	l := ui.Text(s, size, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.FzMin = true, -1
	l.ColorFn = func(x *ui.Ctx) ui.Color { return ink(x.Theme) }
	return l
}

func factText(s string) ui.Widget {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return factLabel(s, 12.5, func(t ui.Theme) ui.Color { return t.Ink })
}

// factWidgets is dpFacts: a small name over each value that is set.
func factWidgets(list ...fact) ui.Widget {
	g := &factGrid{}
	for _, f := range list {
		if f.Value != nil {
			g.Children = append(g.Children, ui.VBox(2, factLabel(f.Name, 11, func(t ui.Theme) ui.Color { return t.Ink2 }), f.Value))
		}
	}
	return g
}

// readRound is how a round read its disks (lastMode and the rest).
type readRound struct {
	Mode    string `json:"lastMode"`
	Via     string `json:"lastVia"`
	Tracked int64  `json:"lastTracked"`
	Read    int64  `json:"lastRead"`
	Written int64  `json:"lastWritten"`
	Seconds int64  `json:"lastSeconds"`
	Why     string `json:"lastWhy"`
}

// readInfo is mpReadInfo.
func readInfo(v readRound) []ui.Widget {
	text, kind := ViaText(v.Via, v.Mode)
	if strings.Contains(v.Mode, "cutover") {
		text = "Cutover: " + text
	}
	ink := "#33445c"
	switch kind {
	case "good":
		ink, text = "#1f6a3a", "✓ "+text
	case "warning":
		ink, text = "#7a5410", "! "+text
	}
	how := paneInk(text, 12, ui.WeightSemibold, ink)
	how.Tooltip = v.Why
	if kind == "good" {
		how.Tooltip = "Change tracking worked: only the blocks it reported were read."
	}
	var bits []string
	if v.Tracked > 0 && !strings.Contains(v.Mode, "full") {
		word := " changed"
		if strings.Contains(v.Mode, "seed") {
			word = " in use"
		}
		bits = append(bits, BytesShort(float64(v.Tracked))+word)
	}
	bits = append(bits, BytesShort(float64(v.Read))+" read", BytesShort(float64(v.Written))+" written in "+mpDuration(float64(v.Seconds)))
	out := []ui.Widget{how, paneInk(strings.Join(bits, ", "), 12, ui.WeightNormal, "#52647c")}
	if v.Why != "" {
		out = append(out, ui.NewErrLine(paneInk("Why: "+v.Why, 11.5, ui.WeightNormal, "#7a5410")))
	}
	return out
}

// rowTrackStates is rowTrack's steps for a row other than a plan VM.
func (j *Jobs) rowTrackStates(r JobRow) []string {
	tested, first, failed := trkSkip, trkCurrent, []string{trkFailed, trkTodo}
	if r.Tested {
		tested = trkDone
	}
	if r.LagSeconds >= 0 {
		first, failed = trkDone, []string{trkDone, trkFailed}
	}
	var m []string
	switch r.State {
	case "seeding":
		m = []string{trkCurrent}
	case "behind":
		// Amber, as its chip (rule 682).
		m = []string{trkDone, trkWarn}
	case "insync", "syncing":
		m = []string{trkDone, trkCurrent}
	case "paused":
		m = []string{first}
	case "testing":
		m = []string{trkDone, trkDone, trkCurrent}
	case "cuttingover":
		m = []string{trkDone, trkDone, tested, trkCurrent}
	case "cutover":
		m = []string{trkDone, trkDone, tested, trkDone, fixupStage(j.after, r.Name, true, nil)}
		if j.after.backOpen(r.Name) {
			m[3], m[4] = trkFailed, trkTodo
		}
	case "rolledback":
		m = []string{trkDone, trkDone, tested, trkWarn}
		if halfRow(r) {
			m[3] = trkFailed
		}
	case "failed":
		m = failed
		if r.Kind == "job" && r.StateText == cutStoppedText || r.Kind == "plan" && (r.Seeded || r.LagSeconds >= 0) && (cutNotStarted(r.Reason) || r.StateText == cutStoppedText) {
			m = []string{trkDone, trkDone, trkTodo, trkFailed}
		}
	default:
		return nil
	}
	if r.Tested && len(m) >= 2 {
		for len(m) < 3 {
			m = append(m, trkTodo)
		}
		if m[2] != trkCurrent {
			m[2] = trkDone
		}
	}
	return m
}

// fixupStage is the page's fixupStage: the Fixed up step after a cutover.
func fixupStage(a *AfterCutover, name string, on bool, roles []string) string {
	fx := ""
	if f := a.fixup(name); f != nil {
		fx = f.State
	}
	st := map[string]string{"done": trkDone, "warning": trkWarn, "running": trkCurrent, "waiting": trkCurrent, "failed": trkFailed, "skipped": trkSkip}[fx]
	if st == "" {
		st = trkTodo
		if !on {
			st = trkSkip
		}
	}
	if st != trkDone && st != trkWarn {
		return st
	}
	switch a.roleCheck(name) {
	case "":
		if len(roles) > 0 {
			return trkCurrent
		}
	case "warning", "account", "unreached":
		return trkWarn
	case "failed":
		return trkFailed
	case "waiting", "running":
		return trkCurrent
	}
	return st
}

// planTrackStates is planTrack's five steps.
func planTrackStates(v *PlanVMMore, p *PlanMore, a *AfterCutover) []string {
	done, failed := v.State == "done", v.State == "failed"
	pick := func(cases ...any) string {
		for i := 0; i+1 < len(cases); i += 2 {
			if cases[i].(bool) {
				return cases[i+1].(string)
			}
		}
		return trkTodo
	}
	on := p == nil || p.Settings.FixUp == nil || *p.Settings.FixUp
	st := []string{
		pick(v.Seeded, trkDone, failed, trkFailed, v.State == "copying" || v.Live != nil, trkCurrent),
		pick(done || v.State == "cutting", trkDone, v.refused() || v.Seeded && v.stopped(), trkDone, v.Seeded && failed, trkFailed, v.Seeded, trkCurrent),
		pick(when(v.TestedAt), trkDone, v.testOff(), trkFailed, v.State == "testing", trkCurrent, done, trkSkip),
		pick(done, trkDone, v.State == "cutting", trkCurrent, v.refused() || v.Seeded && v.stopped(), trkFailed),
		trkTodo,
	}
	if done {
		st[4] = fixupStage(a, v.Name, on, v.Roles)
		if !v.isRolledBack() && a.backOpen(v.Name) {
			st[3], st[4] = trkFailed, trkTodo
		}
	}
	if v.State == "ready" && (v.Late || p != nil && p.Blocked != "" || when(v.CutoverAt) && (v.Paused || p != nil && p.Paused) || !when(v.CutoverAt) && v.awaitsSync()) {
		st[1] = trkWarn
	}
	if v.RolledBack != nil && !when(v.RolledBack.Again) {
		st[3], st[4] = trkWarn, trkTodo
		if v.RolledBack.half() {
			st[3] = trkFailed
			if a.runsNow(v.Name) {
				st[3] = trkCurrent
			}
		}
	} else if v.isDown() {
		if v.Seeded {
			st[1] = trkDone
		}
		st[3] = trkWarn
		if v.Down.off() && !v.Down.newRuns() && !v.Down.newMaybe() {
			st[3] = trkFailed
		}
	} else if v.inTheWay() {
		if v.Seeded {
			st[1] = trkWarn
		}
		st[3] = pick(failed && v.Seeded, trkFailed)
	}
	return st
}

// badgeRow puts the badge and the state chip on one line.
func badgeRow(ws ...ui.Widget) ui.Widget {
	b := ui.HBox(0, ws...)
	b.Align = ui.AlignCenter
	b.Wrap = true
	return b
}

// --- The Tasks column ---

// paneTask is one button of the pane as dpTasksPhase4 collects them: its
// group, its place (data-dp-order) and its look.
type paneTask struct {
	*ui.Task
	group string
	order int
	// strong is a primary-button; comes stands last (data-dp-comes).
	strong, comes bool
}

const nextStep = "Next step"

// withWaiting puts the step of r's details that waits for the user first, as
// the next step, unless a main action is there already; Log stood there
// instead (rule 550). The button stays in the details too.
func (j *Jobs) withWaiting(r JobRow, list []paneTask) []paneTask {
	for _, p := range list {
		if p.strong && !p.Disabled && !dpDestructive.MatchString(p.Text) && p.Text != "Roll back…" {
			return list
		}
	}
	var label string
	var run func()
	if _, v := j.planVM(r); v != nil {
		if label, run = j.planFix(r); v.State == "done" && !v.isRolledBack() {
			if rb := j.after.rbFor(v.Name); rbUnsure(rb) {
				id := rb.ID
				label, run = againText, func() { j.openRollback(id) }
			}
		}
	} else {
		r.PlanHint = ""
		label, run = j.rowFix(r)
	}
	if run == nil || label == "" || dpDestructive.MatchString(label) {
		return list
	}
	out := []paneTask{{Task: &ui.Task{Text: label, OnClick: run}, group: nextStep, order: -1, strong: true}}
	for _, p := range list {
		if !strings.EqualFold(p.Text, label) && (label != againText || p.Text != "Roll back…") {
			out = append(out, p)
		}
	}
	return out
}

// arrange is dpTasksPhase4: the next step on top, the groups, then what
// deletes, then what comes and goes.
func (j *Jobs) arrange(list []paneTask) {
	t := j.tasks
	t.Head, t.Primary, t.Groups, t.Danger, t.Also = nextStep, nil, nil, nil, nil
	t.Hidden = len(list) == 0 // no Tasks column without tasks
	sort.SliceStable(list, func(a, b int) bool { return list[a].order < list[b].order })
	danger := func(p paneTask) bool {
		return dpDestructive.MatchString(p.Text) || p.Text == "Roll back…" || p.Text == againText
	}
	for i := range list {
		if list[i].Icon == "" {
			if list[i].Icon = ui.IconFor(list[i].Text); list[i].Icon == "" {
				list[i].Icon = "go"
			}
		}
	}
	first := func(ok func(paneTask) bool) *ui.Task {
		for _, p := range list {
			if !dpDestructive.MatchString(p.Text) && ok(p) {
				return p.Task
			}
		}
		return nil
	}
	for _, ok := range []func(paneTask) bool{
		func(p paneTask) bool { return p.strong && !p.Disabled },
		func(p paneTask) bool { return p.group == nextStep && !p.Disabled },
		func(p paneTask) bool { return p.strong },
	} {
		if t.Primary = first(ok); t.Primary != nil {
			break
		}
	}
	var names []string
	by := map[string][]*ui.Task{}
	for _, p := range list {
		switch {
		case p.Task == t.Primary:
		case danger(p):
			t.Danger = append(t.Danger, p.Task)
		case !p.Sel && (p.strong || p.group == nextStep || p.comes):
			t.Also = append(t.Also, p.Task)
		default:
			if p.group == "More" { // both are headed "This server"
				p.group = "This VM"
			}
			if by[p.group] == nil {
				names = append(names, p.group)
			}
			by[p.group] = append(by[p.group], p.Task)
		}
	}
	rank := func(g string) int {
		switch {
		case forSelected.MatchString(g):
			return 0
		case g == "Actions":
			return 1
		case g == "This VM":
			return 2
		}
		return 3
	}
	sort.SliceStable(names, func(a, b int) bool { return rank(names[a]) < rank(names[b]) })
	for _, g := range names {
		head := g
		switch {
		case len(names) == 1 && !forSelected.MatchString(g) && !strings.HasPrefix(g, "For the selected: "):
			head = ""
		case g == "This VM":
			head = "This server"
		}
		t.Groups = append(t.Groups, ui.TaskGroup{Name: head, Tasks: by[g]})
	}
}

var forSelected = regexp.MustCompile(`^For the [\d,]+ selected$`)

// bulkRunning is asBulkRunning, or a press that has not come back yet.
func (j *Jobs) bulkRunning() bool {
	b := j.bulk()
	return j.busy || (b != nil && b.Running)
}

// bulkTasks are asBulkActs for the ticked rows: only what applies to at
// least one of them.
func (j *Jobs) bulkTasks(sel []JobRow, group string) []paneTask {
	var out []paneTask
	off := j.bulkRunning()
	for _, a := range bulkActs {
		act := a.act
		list := applies(act, sel)
		if len(list) == 0 {
			continue
		}
		t := &ui.Task{Text: a.text, Tooltip: a.tip, Disabled: off, Sel: true}
		if nativeForms[act] {
			t.Text += "…"
			t.OnClick = func() { j.openForm(act, list) }
			if act == "cutover" && len(sel) > 1 {
				// The form for several, also when one of them alone can cut over.
				t.OnClick = func() { j.openCutover(j.ctx, list) }
			}
		} else {
			keys := keysOf(list)
			t.OnClick = func() { j.runKeys(act, keys) }
		}
		out = append(out, paneTask{Task: t, group: group, order: 50, strong: act == "cutover"})
	}
	add := j.addPlanTask(sel)
	add.Sel = true
	if off {
		add.Disabled, add.Tooltip = true, "A bulk action is running."
	}
	return append(out, paneTask{Task: add, group: group, order: 50})
}

// bulkWhy is asWhy: why the ticked rows' actions are off or do not apply.
func (j *Jobs) bulkWhy(sel []JobRow) string {
	if b := j.bulk(); b != nil && b.Running {
		return "A bulk action is running; the buttons come back when it finishes."
	}
	var why, none []string
	seeding := false
	for _, r := range sel {
		if len(r.Actions) == 0 {
			none = append(none, r.Name)
		}
		seeding = seeding || r.State == "seeding"
	}
	if n := len(none); n > 0 {
		more := ""
		if n > 5 {
			more = fmt.Sprintf(" and %d more", n-5)
			none = none[:5]
		}
		own := "Its own steps are in its details."
		if n > 1 {
			own = "Their own steps are in the details of each."
		}
		why = append(why, strings.Join(none, ", ")+more+": no action for ticked servers fits now. "+own)
	}
	if seeding {
		why = append(why, "Servers still on their initial copy cannot be tested or cut over yet.")
	}
	return strings.Join(why, " ")
}

// rowTasks are a row's own buttons with the page's places
// (asAppendSingleRowActions, mpVmBody and vaInto).
func (j *Jobs) rowTasks(r JobRow, own bool) []paneTask {
	var out []paneTask
	add := func(group string, order int, t *ui.Task) *paneTask {
		if t == nil {
			return &paneTask{}
		}
		out = append(out, paneTask{Task: t, group: group, order: order})
		return &out[len(out)-1]
	}
	key, name := r.Key, r.Name
	p, v := j.planVM(r)
	group := "More"
	if v != nil {
		group = "Actions"
	}
	// lead: the row's Open and its log.
	if v == nil {
		if t := j.openTask(r); t != nil {
			g, o := nextStep, 50
			for _, a := range []string{"cutover", "install", "createjob", "test", "sync"} {
				if contains(r.Actions, a) {
					g, o = "More", 60
				}
			}
			add(g, o, t)
		}
	}
	if own {
		if v != nil && v.Leftover != nil && v.State != "done" && v.State != "cutting" {
			if t := j.leftoverNext(r, v); t != nil {
				t.Disabled = j.busy
				add(group, 10, t).strong = true
			}
		}
		for _, a := range formActions {
			can := contains(r.Actions, a.act)
			if v != nil {
				// A plan VM's own details offer Cut over… once it has a copy
				// (mpVmBody), also after a rollback.
				can = a.act == "cutover" && (v.Seeded || v.Method == "offline") && v.State != "done" && v.State != "cutting" && v.State != "testing" && v.Leftover == nil
			}
			if !can {
				continue
			}
			act := a.act
			t := &ui.Task{Text: a.text, Icon: a.icon, OnClick: func() { j.openForm(act, []JobRow{r}) }}
			t.Tooltip = map[string]string{"cutover": "Cuts " + name + " over now or at a time", "install": "Install the replication agent on " + name + " through PowerShell remoting (Windows) or SSH (Linux)", "createjob": "Create a replication job for " + name, "test": "Starts an isolated test VM from the copy of " + name, "endtest": "Removes the test VM of " + name, "wave": "Puts " + name + " in a cutover wave"}[act]
			g := group
			if v != nil && v.isDown() {
				// Finish the cutover is the next step, so Cut over… stands with
				// the server's other tools, as in the page (its button has no
				// group of its own).
				g = "More"
			}
			add(g, map[string]int{"cutover": 10, "install": 15, "createjob": 16, "test": 20, "endtest": 20, "wave": 46}[act], t).strong = act == "cutover" && !(v != nil && v.isDown()) || act == "install" || act == "createjob"
		}
		if v != nil {
			// A plan VM's test starts at once on the plan's test network.
			if v.State == "ready" && !when(v.CutoverAt) && !v.isRolledBack() && !v.copiesInUse() && !v.awaitsSync() {
				net := "disconnected"
				if p.Settings.TestSwitch != "" {
					net = "on " + p.Settings.TestSwitch
				}
				add(group, 20, &ui.Task{Text: "Test", Icon: "test", Tooltip: "Start " + name + "-TEST on differencing disks with its network " + net, OnClick: j.planAct("test", p.ID, v.ID, "Making the test VM...")})
			}
			if v.Test != nil && !v.Test.Ending {
				add(group, 20, &ui.Task{Text: "End test", Tooltip: "Removes the test VM of " + name, OnClick: j.planAct("endTest", p.ID, v.ID, "Removing the test VM...")})
			}
		}
		for _, a := range quickActions {
			order := map[string]int{"sync": 30, "pause": 40, "resume": 40, "cancelcutover": 48}[a.act]
			// Sync now keeps its place beside Pause and Resume, so no button moves
			// under the pointer when the job is paused or a round starts (rule 413).
			// A plan VM's own rounds start after its first copy, never while a
			// test VM runs or its copy waits for the cutover (mpStateCell).
			if a.act == "sync" && v != nil && (!v.Seeded || v.Method == "offline" || v.Test != nil || v.isRolledBack() || v.State == "done" || v.State == "cutting" || v.copiesInUse()) {
				continue
			}
			if a.act == "sync" && v != nil {
				held := v.Paused || p.Paused
				if held || v.State != "ready" && v.State != "failed" {
					add(group, order, &ui.Task{Text: a.text, Icon: a.icon, Disabled: true, Tooltip: syncOffWhy(held)})
					continue
				}
			}
			if a.act == "sync" && !contains(r.Actions, "sync") && (contains(r.Actions, "pause") || contains(r.Actions, "resume")) {
				add(group, order, &ui.Task{Text: a.text, Icon: a.icon, Disabled: true, Tooltip: syncOffWhy(contains(r.Actions, "resume"))})
				continue
			}
			if !contains(r.Actions, a.act) {
				continue
			}
			// A plan VM's own details hold these: Clear the missed time beside
			// its message, and no round while a VM stands in the way.
			if v != nil && (a.act == "cancelcutover" && (!when(v.CutoverAt) || v.State == "cutting") || a.act == "sync" && v.Leftover != nil) {
				continue
			}
			if a.act == "resume" && loResumes(v) {
				add(group, order, &ui.Task{Text: a.text, Icon: a.icon, Disabled: true, Tooltip: loResumesWhy})
				continue
			}
			a := a
			if a.act == "cancelcutover" && r.CutoverMissed != "" {
				a.text, a.tip = clearMissed, "Forgets the missed time of %s. Copies carry on."
				if strings.Contains(r.CutoverMissed, cutStoppedMark) {
					a.text, a.tip = clearStopped, "Takes the stopped cutover off the row of %s. Copies carry on."
				}
			}
			add(group, order, &ui.Task{Text: a.text, Icon: a.icon, Tooltip: fmt.Sprintf(a.tip, name), OnClick: func() { j.run(a.act, key) }})
		}
		for _, t := range j.comingTasks(r) {
			// Its state cell has the button beside the message.
			if v != nil && containsStr(r.Actions, "resumecutover") && t.Text == resumeCutLabel(r) {
				continue
			}
			add(group, 15, t).comes = true
		}
	}
	out = append(out, j.rollbackTasks(p, v)...)
	out = append(out, j.planVMTasks(r)...)
	add("More", 45, j.historyTask(r))
	return append(out, j.vmTasks(r)...)
}

// planAct posts one action of a plan VM and says what runs.
func (j *Jobs) planAct(action, plan, vm, say string) func() {
	return func() {
		j.note = say
		j.planPost(map[string]any{"action": action, "id": plan, "vmIds": []string{vm}})
		j.showPane()
		j.relayout()
	}
}

// whereLabel is .sd-pane-where: the row's wave and plan in the head.
func whereLabel(s string) ui.Widget {
	l := ui.Text(s, 12, ui.WeightNormal, ui.ToneMuted)
	l.Mono = true
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink2 }
	return l
}
