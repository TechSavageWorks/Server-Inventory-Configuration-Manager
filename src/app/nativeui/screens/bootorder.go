package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Boot order (rule 220): a plan's VMs cut over, or start as test VMs, in
// groups, one group after another. The window (#boDialog) edits the
// groups; the strip under the plan's title (mpRenderBoot) shows a run and
// its Retry, Continue and Stop.

// BootGroup is one group of a boot order.
type BootGroup struct {
	Name           string   `json:"name"`
	VMs            []string `json:"vms"`
	Wait           string   `json:"wait"`
	DelayMinutes   int      `json:"delayMinutes"`
	TimeoutMinutes int      `json:"timeoutMinutes"`
}

// BootRun is one run of a plan's boot order (mpState.bootRuns).
type BootRun struct {
	PlanID  string `json:"planId"`
	Mode    string `json:"mode"`
	State   string `json:"state"`
	Group   int    `json:"group"`
	Message string `json:"message"`
	Started string `json:"started"`
	Ended   string `json:"ended"`
	Groups  []struct {
		Name  string `json:"name"`
		State string `json:"state"`
		VMs   []struct {
			ID    string `json:"id"`
			State string `json:"state"`
			Why   string `json:"why"`
			Asked bool   `json:"asked"`
		} `json:"vms"`
	} `json:"groups"`
}

// BootWaits is boWaits.
var BootWaits = [][2]string{{"checks", "Fixed up and checked"}, {"fixedup", "Fixed up"}, {"started", "Started"}}

// BootStateText is boStateText.
var BootStateText = map[string]string{"pending": "Not started", "starting": "Starting", "waiting": "Waiting", "delay": "Ready, waiting the delay", "ready": "Ready", "done": "Done", "failed": "Failed", "skipped": "Left as it was"}

func bootCopy(p *Plan) []BootGroup {
	var out []BootGroup
	if p.Settings.BootOrder == nil {
		return out
	}
	for _, g := range p.Settings.BootOrder.Groups {
		w := g.Wait
		if w == "" {
			w = "checks"
		}
		out = append(out, BootGroup{Name: g.Name, VMs: append([]string(nil), g.VMs...), Wait: w, DelayMinutes: g.DelayMinutes, TimeoutMinutes: g.TimeoutMinutes})
	}
	return out
}

// BootRunOf is boRunOf.
func BootRunOf(st *PlansState, id string) *BootRun {
	if st == nil {
		return nil
	}
	for i := range st.BootRuns {
		if st.BootRuns[i].PlanID == id {
			return &st.BootRuns[i]
		}
	}
	return nil
}

// actDialog is .shortcuts-dialog.act-dialog: a 760 px window with the
// title and a text Close in its head and no footer.
func actDialog(x *ui.Ctx, title string, body ui.Widget) *ui.Dialog {
	d := ui.NewDialog(title, body)
	d.Width, d.HeadH, d.TitleSize, d.PadX = 760, 48.6, 13.12, 12.6
	d.SetPadding(ui.Insets{Top: 9.8, Right: 12.6, Bottom: 12.6, Left: 12.6}, ui.Insets{})
	headClose(d)
	d.BodyMaxH = func(h float64) float64 { return h - 120 }
	return d
}

// BootOrder is the window.
type BootOrder struct {
	s      *PlanSettings
	id     string
	groups []BootGroup
	dirty  bool
	note   string
	busy   bool
	closed bool
	sig    string

	dlg     *ui.Dialog
	list    *ui.Box
	cards   []*ui.Box
	handles []*ui.ReorderHandle
	status  *ui.Label
	tick    *ui.ConfirmTick
	test    *ui.Button
	run     *ui.Button
	why     *ui.Label
}

// openBootOrder is boOpen.
func (s *PlanSettings) openBootOrder() *BootOrder {
	p := s.plan()
	if p == nil || s.ctx == nil {
		return nil
	}
	b := &BootOrder{s: s, id: p.ID, groups: bootCopy(p), sig: bootSig(p)}
	s.boot = b
	b.list = ui.VBox(8)
	b.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	b.status.Wrap, b.status.Grow, b.status.Shrink = true, 1, true
	add := ui.SecondaryButton("Add group", "", func() {
		b.groups = append(b.groups, BootGroup{Name: fmt.Sprintf("Group %d", len(b.groups)+1), Wait: "checks"})
		b.markDirty()
		b.render()
	})
	suggest := ui.SecondaryButton("Suggest from roles and waves", "", b.suggest)
	suggest.Tooltip = "Domain controllers first, then SQL Server, then one group per wave. Replaces the groups shown; nothing is saved until Save."
	save := ui.PrimaryButton("Save boot order", b.save)
	head := ui.Text("Run it", 14, ui.WeightBold, ui.ToneText)
	b.tick = ui.NewConfirmTick("", func(bool) { b.render() })
	b.test = ui.SecondaryButton("Test in this order", "", func() { b.start("test") })
	b.run = ui.PrimaryButton("Cut over in this order", func() { b.start("cutover") })
	b.why = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	b.why.Wrap, b.why.Grow, b.why.Shrink = true, 1, true
	row := func(ws ...ui.Widget) *ui.Box { r := ui.HBox(8, ws...); r.Align = ui.AlignCenter; return r }
	body := ui.VBox(8, b.list, row(add, suggest, save, b.status), head, b.tick, row(b.test, b.run, b.why))
	b.dlg = actDialog(s.ctx, "Boot order: "+p.Name, body)
	b.dlg.OnClose = func() { b.closed = true }
	b.render()
	b.dlg.Show(s.ctx)
	return b
}

func bootSig(p *Plan) string {
	raw, _ := json.Marshal(p.Settings.BootOrder)
	return string(raw)
}

// reload is boLoad and boPollRender: a poll redraws the open window when
// the saved order or a run changed, never over unsaved edits, and never
// while the person is typing in one of its fields.
func (b *BootOrder) reload(p *Plan) {
	if sig := bootSig(p); sig != b.sig {
		b.sig, b.groups = sig, bootCopy(p)
	}
	if x := b.s.ctx; x != nil && x.UI != nil {
		if f := x.UI.Focus(); f != nil {
			if _, typing := f.(*ui.TextField); typing {
				return
			}
		}
	}
	b.render()
}

func (b *BootOrder) plan() *Plan {
	if b.s.state == nil {
		return nil
	}
	for i := range b.s.state.Plans {
		if b.s.state.Plans[i].ID == b.id {
			return &b.s.state.Plans[i]
		}
	}
	return nil
}

func (b *BootOrder) relayout() { b.s.relayout() }

func vmName(p *Plan, id string) string {
	for _, v := range p.VMs {
		if v.ID == id {
			return v.Name
		}
	}
	return id
}

// render is boRender.
func (b *BootOrder) render() {
	p := b.plan()
	if p == nil {
		return
	}
	run := BootRunOf(b.s.state, p.ID)
	var live *BootRun
	if run != nil && (run.State == "running" || run.State == "hold") {
		live = run
	}
	used := map[string]bool{}
	for _, g := range b.groups {
		for _, id := range g.VMs {
			used[id] = true
		}
	}
	var free []PlanVM
	for _, v := range p.VMs {
		if !used[v.ID] && v.State != "done" && !v.isRolledBack() {
			free = append(free, v)
		}
	}
	b.list.Children, b.cards, b.handles = nil, nil, nil
	if len(b.groups) == 0 {
		b.list.Children = append(b.list.Children, formHelp("No groups yet. Suggest from roles and waves, or add a group."))
	}
	for i := range b.groups {
		b.list.Children = append(b.list.Children, b.card(p, i, live, free))
	}
	left := len(free)
	switch {
	case b.dirty:
		b.status.Text = "Not saved yet."
	case b.note != "":
		b.status.Text = b.note
	case left > 0:
		it := "them"
		if left == 1 {
			it = "it"
		}
		b.status.Text = plural(left, "VM") + " in no group: the boot order does not start " + it + "."
	default:
		b.status.Text = ""
	}
	b.status.Tone = ui.ToneMuted
	b.tick.Text = "I understand the groups of " + p.Name + " start one after another now"
	typedAs(b.tick, p.Name, "Plan's name, to confirm")
	b.tick.Label = b.tick.Text
	why := ""
	switch {
	case p.Settings.BootOrder == nil || len(p.Settings.BootOrder.Groups) == 0:
		why = "Save a boot order first."
	case b.dirty:
		why = "Save your changes first."
	case live != nil:
		why = "A run of this boot order is already going; stop it first."
	case !b.tick.Checked:
		why = "Confirm with the plan's name."
	}
	b.why.Text, b.why.Tone = why, ui.ToneMuted
	for _, btn := range []*ui.Button{b.test, b.run} {
		btn.Disabled, btn.Tooltip = why != "" || b.busy || b.s.busy, why
	}
	b.relayout()
}

func (b *BootOrder) itemRects() []ui.Rect {
	out := make([]ui.Rect, len(b.cards))
	for i, c := range b.cards {
		out[i] = c.Bounds
	}
	return out
}

func boNumField(value int, placeholder string, set func(int)) *ui.TextField {
	f := ui.NewTextField(placeholder, nil)
	if value > 0 {
		f.SetValue(strconv.Itoa(value))
	}
	f.Height, f.FixedW = 28, 84
	f.OnChange = func(v string) {
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		if n < 0 {
			n = 0
		}
		set(n)
	}
	return f
}

func (b *BootOrder) card(p *Plan, i int, live *BootRun, free []PlanVM) ui.Widget {
	g := &b.groups[i]
	idx := i
	gname := g.Name
	if gname == "" {
		gname = "group"
	}
	h := ui.NewReorderHandle(gname, func() int { return idx }, b.itemRects, func(from, to int) {
		gg := b.groups[from]
		b.groups = append(b.groups[:from], b.groups[from+1:]...)
		b.groups = append(b.groups[:to], append([]BootGroup{gg}, b.groups[to:]...)...)
		b.markDirty()
		b.render()
		if to < len(b.handles) && b.s.ctx != nil {
			b.s.ctx.Focus(b.handles[to])
		}
	})
	b.handles = append(b.handles, h)
	num := ui.Text(strconv.Itoa(i+1), 12.5, ui.WeightSemibold, ui.ToneText)
	name := ui.NewTextField("", nil)
	name.SetValue(g.Name)
	name.Height, name.Label = 28, fmt.Sprintf("Group %d name", i+1)
	name.OnChange = func(v string) {
		if len([]rune(v)) > 64 {
			v = string([]rune(v)[:64])
		}
		b.groups[idx].Name = v
		b.markDirty()
	}
	var wopts []ui.Option
	for _, w := range BootWaits {
		wopts = append(wopts, ui.Option{Value: w[0], Text: w[1]})
	}
	wait := pageSelect(wopts, g.Wait)
	wait.OnChange = func(v string) { b.groups[idx].Wait = v; b.markDirty() }
	wait.Tooltip = "Started: the new VM is made and on. Fixed up: its fix-up finished. Fixed up and checked: also its SQL Server or domain controller checks passed."
	delay := boNumField(g.DelayMinutes, "0", func(n int) { b.groups[idx].DelayMinutes = minInt(n, 120); b.markDirty() })
	limit := boNumField(g.TimeoutMinutes, "60", func(n int) { b.groups[idx].TimeoutMinutes = minInt(n, 1440); b.markDirty() })
	rm := ui.SecondaryButton("Remove", "", func() {
		b.groups = append(b.groups[:idx], b.groups[idx+1:]...)
		b.markDirty()
		b.render()
	})
	rm.Tooltip = "Remove this group; its VMs are not started by the boot order"
	nf := formField("Group", name)
	nf.Base().Grow = 1
	head := ui.HBox(8, h, num, nf, formField("Next group waits until", wait), formField("Then wait (min)", delay), formField("Time limit (min)", limit), rm)
	head.Align = ui.AlignEnd
	if len(b.groups) < 2 {
		h.Hidden = true
	}
	var rg *struct {
		Name  string `json:"name"`
		State string `json:"state"`
		VMs   []struct {
			ID    string `json:"id"`
			State string `json:"state"`
			Why   string `json:"why"`
			Asked bool   `json:"asked"`
		} `json:"vms"`
	}
	if live != nil && i < len(live.Groups) && live.Groups[i].Name == g.Name {
		rg = &live.Groups[i]
	}
	vms := ui.HBox(8)
	vms.Wrap, vms.RowGap, vms.Align = true, 8, ui.AlignCenter
	for j, id := range g.VMs {
		var v PlanVM
		v.ID, v.Name = id, id
		for _, x := range p.VMs {
			if x.ID == id {
				v = x
			}
		}
		chip := ui.HBox(4, ui.Text(v.Name, 12, ui.WeightNormal, ui.ToneText))
		chip.Align = ui.AlignCenter
		chip.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#d5dde8"), ui.TwinFill), BorderW: 1, Radius: 12, Padding: ui.Insets{Top: 2, Right: 8, Bottom: 2, Left: 8}}
		}
		for _, r := range v.Roles {
			r = strings.ToLower(r)
			if _, ok := ui.RoleKinds[r]; ok {
				chip.Children = append(chip.Children, ui.NewRoleBadge(r, false))
			}
		}
		if rg != nil {
			for _, st := range rg.VMs {
				if st.ID == id {
					tone := ui.ChipNeutral
					switch st.State {
					case "ready":
						tone = ui.ChipGood
					case "failed":
						tone = ui.ChipDanger
					}
					text := BootStateText[st.State]
					if text == "" {
						text = st.State
					}
					c := ui.NewChip(text, tone)
					c.Tooltip = st.Why
					chip.Children = append(chip.Children, c)
				}
			}
		}
		jj := j
		out := ui.NewLinkButton("Take out", func() {
			b.groups[idx].VMs = append(b.groups[idx].VMs[:jj], b.groups[idx].VMs[jj+1:]...)
			b.markDirty()
			b.render()
		})
		out.Label = "Take " + v.Name + " out of " + gname
		chip.Children = append(chip.Children, out)
		vms.Children = append(vms.Children, chip)
	}
	if len(free) > 0 {
		opts := []ui.Option{{Value: "", Text: "Add a VM…"}}
		for _, v := range free {
			opts = append(opts, ui.Option{Value: v.ID, Text: v.Name})
		}
		add := pageSelect(opts, "")
		add.Label, add.FixedW = "Add a VM to "+gname, 140
		add.OnChange = func(v string) {
			if v != "" {
				b.groups[idx].VMs = append(b.groups[idx].VMs, v)
				b.markDirty()
				b.render()
			}
		}
		vms.Children = append(vms.Children, add)
	} else if len(g.VMs) == 0 {
		vms.Children = append(vms.Children, formHelp("Every VM is in a group."))
	}
	card := ui.VBox(8, head, vms)
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		st := ui.Style{Border: x.Theme.Themed(ui.Hex("#d5dde8"), ui.TwinFill), BorderW: 1, Radius: 6, Padding: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		// The page's blue line where a dragged group would land
		// (.ro-before, .ro-after).
		for _, h := range b.handles {
			if h.Drop == idx {
				st.Border, st.BorderW, st.BorderSides = ui.Hex("#2563eb"), 3, ui.Sides(!h.After, false, h.After, false)
			}
		}
		return st
	}
	b.cards = append(b.cards, card)
	return card
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// markDirty is boDirty: unsaved edits turn the run buttons off at once.
func (b *BootOrder) markDirty() {
	b.dirty = true
	b.status.Text, b.status.Tone = "Not saved yet.", ui.ToneMuted
	b.why.Text = "Save your changes first."
	for _, btn := range []*ui.Button{b.test, b.run} {
		btn.Disabled, btn.Tooltip = true, b.why.Text
	}
	b.relayout()
}

func (b *BootOrder) postPlans(body map[string]any, out any, done func(error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := b.s.api.Post(ctx, "/api/plans", body, out)
		b.s.post(func() { done(err) })
	}()
}

func (b *BootOrder) suggest() {
	b.status.Text = "Suggesting…"
	b.relayout()
	var out struct {
		BootOrder *struct {
			Groups []BootGroup `json:"groups"`
		} `json:"bootOrder"`
	}
	b.postPlans(map[string]any{"action": "bootSuggest", "id": b.id}, &out, func(err error) {
		if err != nil {
			b.status.Text, b.status.Tone = err.Error(), ui.ToneBad
			b.relayout()
			return
		}
		var p Plan
		if out.BootOrder != nil {
			raw, _ := json.Marshal(map[string]any{"settings": map[string]any{"bootOrder": out.BootOrder}})
			_ = readJSON(raw, &p)
		}
		b.groups = bootCopy(&p)
		b.markDirty()
		b.render()
		b.status.Text = "Suggested. Change anything, then Save."
		b.relayout()
	})
}

// save is boSave: groups without VMs are left out.
func (b *BootOrder) save() {
	groups := []BootGroup{}
	for _, g := range b.groups {
		if len(g.VMs) > 0 {
			groups = append(groups, g)
		}
	}
	b.status.Text, b.status.Tone = "Saving…", ui.ToneMuted
	b.relayout()
	b.postPlans(map[string]any{"action": "bootOrder", "id": b.id, "bootOrder": map[string]any{"groups": groups}}, nil, func(err error) {
		if err != nil {
			b.status.Text, b.status.Tone = err.Error(), ui.ToneBad
			b.relayout()
			return
		}
		b.dirty, b.note = false, "Saved."
		if p := b.plan(); p != nil {
			p.Settings.BootOrder = &struct {
				Groups []BootGroup `json:"groups"`
			}{groups}
		}
		b.render()
		b.s.Load()
	})
}

// start is boStart: the tick box is the confirmation (cfmAsk without
// force runs at once).
func (b *BootOrder) start(mode string) {
	p := b.plan()
	if p == nil || b.dirty || !b.tick.Checked {
		return
	}
	text, title, button := "Each group cuts over one group after another: its guests are shut down, their last changes copied and verified, and the Hyper-V VMs created. The next group waits until this one is ready. A failure holds the run until you choose Retry, Continue or Stop.", "Cut over ", "Cut over in this order"
	if mode == "test" {
		text, title, button = "Each group's test VMs start one group after another, isolated from the network as Test does for one VM. Your own VMs keep running.", "Test ", "Test in this order"
	}
	var names []string
	for _, g := range b.groups {
		for _, id := range g.VMs {
			name := id
			for _, v := range p.VMs {
				if v.ID == id {
					name = v.Name
				}
			}
			names = append(names, name)
		}
	}
	cfmAsk(b.s.ctx, title+p.Name+" in this order?", []string{text, cfmNames(names)}, button, func() {
		b.busy = true
		b.why.Text, b.why.Tone = "Starting…", ui.ToneMuted
		b.render()
		b.postPlans(map[string]any{"action": "bootRun", "id": p.ID, "mode": mode, "confirm": p.Name}, nil, func(err error) {
			b.busy = false
			if err != nil {
				b.render()
				b.why.Text, b.why.Tone = err.Error(), ui.ToneBad
				b.relayout()
				return
			}
			b.tick.Checked = false
			b.dlg.Close()
			if mode == "test" {
				b.s.say("Testing " + p.Name + " in its boot order.")
			} else {
				b.s.say("Cutting over " + p.Name + " in its boot order.")
			}
			b.s.Load()
		})
	})
}

// BootStrip is #mpBootStrip: a boot order run under the plan's title.
type BootStrip struct {
	*ui.Box
	s       *PlanSettings
	bar     *ui.Box
	head    *ui.Box
	msg     *ui.Label
	msgLine *ui.ErrLine
	acts    *ui.Box
	sig     string
	color   ui.Color
}

func newBootStrip(s *PlanSettings) *BootStrip {
	b := &BootStrip{s: s}
	b.bar = &ui.Box{}
	b.bar.FixedW = 4
	b.bar.StyleFn = func(*ui.Ctx) ui.Style { return ui.Style{Background: b.color} }
	b.head = ui.HBox(8)
	b.head.Align = ui.AlignCenter
	b.msg = ui.Text("", 12, ui.WeightNormal, ui.ToneText)
	b.msgLine = ui.NewErrText(b.msg)
	b.acts = ui.HBox(8)
	b.acts.Wrap, b.acts.RowGap = true, 8
	in := ui.VBox(4, b.head, b.msgLine, b.acts)
	in.Grow = 1
	in.Style.Padding = ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}
	b.Box = ui.HBox(0, b.bar, in)
	b.Box.Align = ui.AlignStretch
	b.Hidden = true
	return b
}

// bootBar is .bo-bar: 120x6, the share of groups done.
type bootBar struct {
	ui.Node
	done, all int
}

func (p *bootBar) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 120, H: 6} }
func (p *bootBar) Layout(_ *ui.Ctx, r ui.Rect)      { p.Bounds = r }
func (p *bootBar) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (p *bootBar) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(p.Bounds, 3, x.Theme.Themed(ui.Hex("#dde5ef"), ui.TwinFill))
	if p.all > 0 && p.done > 0 {
		r := p.Bounds
		r.W *= float64(p.done) / float64(p.all)
		c.FillRoundRect(r, 3, ui.Hex("#2f6fb5"))
	}
}

func bootWhen(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// show is mpRenderBoot.
func (b *BootStrip) show(p *Plan, run *BootRun, now time.Time) {
	vis := run != nil && (run.State == "running" || run.State == "hold" || run.Mode == "test")
	if run != nil && !vis {
		at := bootWhen(run.Ended)
		if at.IsZero() {
			at = bootWhen(run.Started)
		}
		vis = !at.IsZero() && now.Sub(at) < 12*time.Hour
	}
	sig := ""
	if vis {
		raw, _ := json.Marshal(run)
		sig = p.ID + string(raw)
	}
	if sig == b.sig {
		return
	}
	b.sig = sig
	b.Hidden = !vis
	if !vis {
		return
	}
	fill, line := "#f5f8fc", "#2f6fb5"
	switch run.State {
	case "hold":
		fill, line = "#fdf4f2", "#c0392b"
	case "done":
		line = "#2e8b57"
	case "stopped":
		line = "#8a96a3"
	}
	b.color = ui.Hex(line)
	b.Box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#c9d6e8"), ui.TwinFill), BorderW: 1, Radius: 6}
	}
	done := 0
	for _, g := range run.Groups {
		if g.State == "done" || g.State == "skipped" {
			done++
		}
	}
	var cur string
	if run.Group >= 0 && run.Group < len(run.Groups) {
		cur = run.Groups[run.Group].Name
	}
	title := "Boot order cutover"
	if run.Mode == "test" {
		title = "Boot order test"
	}
	tone := ui.ChipNeutral
	switch run.State {
	case "hold":
		tone = ui.ChipDanger
	case "done":
		tone = ui.ChipGood
	}
	st := map[string]string{"running": "Running", "hold": "On hold", "done": "Finished", "stopped": "Stopped"}[run.State]
	if st == "" {
		st = run.State
	}
	step := fmt.Sprintf("%d of %d groups done", done, len(run.Groups))
	if cur != "" && (run.State == "running" || run.State == "hold") {
		step = fmt.Sprintf("Group %d of %d: %s", run.Group+1, len(run.Groups), cur)
	}
	stepL := ui.Text(step, 12, ui.WeightNormal, ui.ToneText)
	stepL.Grow, stepL.Shrink = 1, true
	b.head.Children = []ui.Widget{ui.Text(title, 12, ui.WeightBold, ui.ToneText), ui.NewChip(st, tone), stepL, &bootBar{done: done, all: len(run.Groups)}}
	b.msg.Text, b.msgLine.Hidden = run.Message, run.Message == ""
	id := p.ID
	post := func(action, ok string) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			err := b.s.api.Post(ctx, "/api/plans", map[string]any{"action": action, "id": id}, nil)
			b.s.post(func() {
				if err != nil {
					b.s.status.Text, b.s.status.Tone = err.Error(), ui.ToneBad
					b.s.relayout()
				} else if ok != "" {
					b.s.say(ok)
				}
			})
			b.s.Load()
		}()
	}
	group := cur
	if group == "" {
		group = "the group"
	}
	b.acts.Children = nil
	if run.State == "hold" {
		b.acts.Children = append(b.acts.Children,
			ui.PrimaryButton("Retry the group", func() { post("bootRetry", "Trying "+group+" again.") }),
			ui.SecondaryButton("Continue with the next group", "", func() {
				cfmAsk(b.s.ctx, "Continue with the next group?", []string{"The VMs of " + strings.Replace(group, "the group", "this group", 1) + " that are not ready are left as they are, and the next group starts."}, "Continue", func() { post("bootContinue", "") })
			}))
	}
	if run.State == "running" {
		chk := ui.SecondaryButton("Check now", "", nil)
		chk.Tooltip = "Asks again now instead of waiting for the next try. Changes nothing."
		chk.OnClick = func() { b.s.checkNow("bootorder", "", chk) }
		b.acts.Children = append(b.acts.Children, chk)
	}
	if run.State == "running" || run.State == "hold" {
		b.acts.Children = append(b.acts.Children, ui.SecondaryButton("Stop", "", func() {
			b.s.ask("Stop the boot order?", "No further group starts. Cutovers and test VMs already started carry on; nothing is undone.", "Stop", func() { post("bootStop", "The boot order was stopped.") })
		}))
	}
	asked := false
	for _, g := range run.Groups {
		for _, v := range g.VMs {
			asked = asked || v.Asked
		}
	}
	if run.Mode == "test" && run.State != "running" && run.State != "hold" && asked {
		b.acts.Children = append(b.acts.Children, ui.SecondaryButton("End the test VMs", "", func() {
			b.s.ask("End the test VMs?", "The test VMs of this run are turned off and removed, last group first. Your running VMs and the copies are not touched.", "End the test VMs", func() { post("bootEndTests", "Ending the test VMs, last group first.") })
		}))
	}
	b.acts.Children = append(b.acts.Children, ui.SecondaryButton("Show the groups", "", func() { b.s.openBootOrder() }))
}
