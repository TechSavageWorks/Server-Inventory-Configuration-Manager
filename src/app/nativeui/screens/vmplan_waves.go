package screens

import (
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The waves of Plan and runbook: the board of wave cards (renderVmWaveBoard),
// the selected VMs' actions (renderVmBulkInto 'plan'), the table of every VM
// and the rolling stages (renderVmStages). Every change edits the plan in
// place and waits for Save plan, as on the page.

func (p *VmPlan) planVMs() []jv { return p.m.plan.a("vms") }

func (p *VmPlan) waveList() []jv {
	if _, ok := p.m.plan["waves"].([]any); !ok {
		p.m.plan["waves"] = []any{}
	}
	return p.m.plan.a("waves")
}

func (p *VmPlan) setWaves(list []jv) {
	out := make([]any, 0, len(list))
	for _, w := range list {
		out = append(out, map[string]any(w))
	}
	p.m.plan["waves"] = out
}

func (p *VmPlan) waveInfo(n int) jv {
	for _, w := range p.waveList() {
		if w.i("wave") == n {
			return w
		}
	}
	return nil
}

// waveEnsure is vmWaveEnsure.
func (p *VmPlan) waveEnsure(n int) jv {
	if w := p.waveInfo(n); w != nil {
		return w
	}
	w := jv{"wave": float64(n), "title": "Wave " + strconv.Itoa(n), "reason": "", "edited": true}
	list := append(p.waveList(), w)
	sort.SliceStable(list, func(i, j int) bool { return list[i].i("wave") < list[j].i("wave") })
	p.setWaves(list)
	return w
}

// waveTitle is vmWaveTitle.
func (p *VmPlan) waveTitle(n int) string {
	t := "Wave " + strconv.Itoa(n)
	if w := p.waveInfo(n); w != nil && w.s("title") != "" && strings.ToLower(w.s("title")) != strings.ToLower(t) {
		t += ": " + w.s("title")
	}
	return t
}

// waveNumbers is vmWaveNumbers: every wave described or used, in order.
func (p *VmPlan) waveNumbers() []int {
	set := map[int]bool{}
	for _, w := range p.waveList() {
		set[w.i("wave")] = true
	}
	for _, v := range p.planVMs() {
		if n := v.i("wave"); n > 0 && !v.b("hold") && !v.b("exclude") {
			set[n] = true
		}
	}
	var out []int
	for n := range set {
		if n > 0 {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// laneOf is vmLaneOf.
func vpLaneOf(v jv) string {
	switch {
	case v.b("exclude"):
		return "exclude"
	case v.b("hold"):
		return "hold"
	case v.i("wave") > 0:
		return strconv.Itoa(v.i("wave"))
	}
	return "none"
}

func vpHand(v jv) { v["manual"], v["why"] = true, "" }

func vpWhyText(v jv) string {
	if v.b("manual") {
		return "Placed by you."
	}
	return v.s("why")
}

// placeVms is vmPlaceVms: where is a wave number, "new", "none", "hold",
// "exclude" or "include".
func (p *VmPlan) placeVms(ids []string, where string) string {
	if where == "new" {
		nums := p.waveNumbers()
		n := 1
		if len(nums) > 0 {
			n = nums[len(nums)-1] + 1
		}
		if n > 99 {
			return "There are already 99 waves."
		}
		where = strconv.Itoa(n)
	}
	for _, id := range ids {
		v := p.m.planEntry(id)
		if v == nil {
			continue
		}
		switch where {
		case "hold":
			v["hold"], v["exclude"] = true, false
		case "exclude":
			v["exclude"], v["hold"] = true, false
		case "include":
			v["exclude"], v["hold"] = false, false
		case "none":
			v["wave"], v["hold"], v["exclude"] = float64(0), false, false
		default:
			n, _ := strconv.Atoi(where)
			v["wave"], v["hold"], v["exclude"] = float64(n), false, false
			p.waveEnsure(n)
		}
		vpHand(v)
	}
	return ""
}

// renumber is vmWaveRenumber.
func (p *VmPlan) renumber(m map[int]int) {
	for _, v := range p.planVMs() {
		if n := v.i("wave"); n > 0 {
			if to, ok := m[n]; ok && to != n {
				v["wave"] = float64(to)
				vpHand(v)
			}
		}
	}
	list := p.waveList()
	for _, w := range list {
		n := w.i("wave")
		if to, ok := m[n]; ok && to != n {
			if w.s("title") == "" || strings.ToLower(w.s("title")) == "wave "+strconv.Itoa(n) {
				w["title"] = "Wave " + strconv.Itoa(to)
			}
			w["wave"], w["edited"] = float64(to), true
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].i("wave") < list[j].i("wave") })
	p.setWaves(list)
}

// compact is vmWaveCompact.
func (p *VmPlan) compact() {
	m := map[int]int{}
	for i, n := range p.waveNumbers() {
		m[n] = i + 1
	}
	p.renumber(m)
}

func (p *VmPlan) waveChanged(msg string, bad bool) {
	p.bulkMsg, p.bulkBad = msg, bad
	p.dirty = true
	p.renderWaves()
	p.markDirty()
}

func (p *VmPlan) mergeWave(n int) {
	nums := p.waveNumbers()
	i := indexInt(nums, n)
	if i < 1 {
		return
	}
	into := nums[i-1]
	from, to := p.waveInfo(n), p.waveEnsure(into)
	for _, v := range p.planVMs() {
		if v.i("wave") == n {
			v["wave"] = float64(into)
			vpHand(v)
		}
	}
	if from != nil && from.s("notes") != "" {
		t := strings.TrimSpace(to.s("notes") + " " + from.s("notes"))
		if len(t) > 500 {
			t = t[:500]
		}
		to["notes"] = t
	}
	to["edited"] = true
	p.dropWave(n)
	p.compact()
	p.waveChanged("Merged wave "+strconv.Itoa(n)+" into wave "+strconv.Itoa(into)+".", false)
}

func indexInt(l []int, n int) int {
	for i, v := range l {
		if v == n {
			return i
		}
	}
	return -1
}

func (p *VmPlan) dropWave(n int) {
	var keep []jv
	for _, w := range p.waveList() {
		if w.i("wave") != n {
			keep = append(keep, w)
		}
	}
	p.setWaves(keep)
}

func (p *VmPlan) pickedIDs() []string {
	var out []string
	for _, vm := range p.m.vms() {
		if p.m.picked[vm.s("id")] {
			out = append(out, vm.s("id"))
		}
	}
	return out
}

// splitWave is vmWaveSplit.
func (p *VmPlan) splitWave(n int) {
	var ids []string
	for _, id := range p.pickedIDs() {
		if v := p.m.planEntry(id); v != nil && vpLaneOf(v) == strconv.Itoa(n) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		p.waveChanged("Tick the VMs of wave "+strconv.Itoa(n)+" that should move in a wave of their own, then choose Split.", true)
		return
	}
	if len(p.waveNumbers()) >= 99 {
		p.waveChanged("There are already 99 waves.", true)
		return
	}
	m := map[int]int{}
	for _, k := range p.waveNumbers() {
		if k > n {
			m[k] = k + 1
		}
	}
	p.renumber(m)
	w, old := p.waveEnsure(n+1), p.waveInfo(n)
	w["title"] = "Wave " + strconv.Itoa(n+1)
	if old != nil && old.s("title") != "" && strings.ToLower(old.s("title")) != "wave "+strconv.Itoa(n) {
		w["title"] = old.s("title") + " (part 2)"
	}
	if old != nil {
		w["reason"] = old.s("reason")
	}
	w["edited"] = true
	p.placeVms(ids, strconv.Itoa(n+1))
	p.waveChanged("Split "+vmPlural(len(ids), "VM")+" into wave "+strconv.Itoa(n+1)+".", false)
}

func (p *VmPlan) newWave() {
	if p.m.plan == nil {
		return
	}
	nums := p.waveNumbers()
	n := 1
	if len(nums) > 0 {
		n = nums[len(nums)-1] + 1
	}
	if n > 99 {
		p.waveChanged("There are already 99 waves.", true)
		return
	}
	p.waveEnsure(n)
	p.waveChanged("Added wave "+strconv.Itoa(n)+". Drag VMs into it, or tick VMs and choose Put in wave.", false)
}

// suggestWaves is #vmSuggest.
func (p *VmPlan) suggestWaves() {
	size, err := strconv.Atoi(strings.TrimSpace(p.waveSize.Value))
	if err != nil || size < 1 {
		size = 0
	}
	if size > 200 {
		size = 200
	}
	reset := p.waveReset.Checked
	p.save(map[string]any{"suggest": true, "waveSize": size, "resetManual": reset}, "", func(err error) {
		if err != nil {
			return
		}
		text := "Suggested " + vmPlural(len(p.waveList()), "wave")
		if size == 0 {
			text += " of up to " + strconv.Itoa(p.m.plan.i("waveSize")) + " VMs (Auto)"
		}
		text += " and saved the plan."
		if !reset {
			text += " VMs you placed by hand were kept."
		}
		p.say(text+" Change anything before writing the runbook.", false)
		p.waveReset.Checked = false
		p.relayout()
	})
}

func (p *VmPlan) waveStats(list []jv) string {
	cpu, mem, used := 0.0, 0.0, 0.0
	for _, v := range list {
		if vm := p.m.find(v.s("id")); vm != nil {
			cpu += vm.n("cpus")
			mem += vm.n("memoryMb")
			used += vm.n("usedBytes")
		}
	}
	t := vmPlural(len(list), "VM")
	if len(list) > 0 {
		t += " · " + strconv.Itoa(int(cpu)) + " vCPU · " + formatBytesShort(mem*1048576) + " memory · " + formatBytesShort(used) + " used"
	}
	return t
}

// renderWaves is renderVmWaves: the board, the summary and the bulk row.
func (p *VmPlan) renderWaves() {
	if p.m.plan == nil {
		return
	}
	p.renderBoard()
	p.renderWaveSummary()
	p.renderBulk()
}

func (p *VmPlan) renderWaveSummary() {
	waves := map[int]int{}
	hold, excluded, none := 0, 0, 0
	for _, v := range p.planVMs() {
		switch {
		case v.b("exclude"):
			excluded++
		case v.b("hold"):
			hold++
		case v.i("wave") > 0:
			waves[v.i("wave")]++
		default:
			none++
		}
	}
	var keys []int
	for k := range waves {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, "wave "+strconv.Itoa(k)+": "+strconv.Itoa(waves[k]))
	}
	if none > 0 {
		parts = append(parts, strconv.Itoa(none)+" not in a wave")
	}
	if hold > 0 {
		parts = append(parts, strconv.Itoa(hold)+" on hold")
	}
	if excluded > 0 {
		parts = append(parts, strconv.Itoa(excluded)+" excluded")
	}
	p.waveSum.Text = strings.Join(parts, ", ")
}

// vpCard is .vm-wave-card: a bordered card; a drag over it shows the drop.
type vpCard struct {
	ui.Box
	lane string
	drop bool
	gray bool
}

func newVpCard(lane string, gray bool, kids ...ui.Widget) *vpCard {
	c := &vpCard{lane: lane, gray: gray}
	c.Axis, c.Gap = ui.AxisColumn, 4.2
	c.Children = kids
	c.StyleFn = func(x *ui.Ctx) ui.Style {
		bg, line := ui.Hex("#ffffff"), ui.Hex("#d5dfec")
		if c.gray {
			bg = ui.Hex("#f7f9fc")
		}
		if c.drop {
			bg, line = ui.Hex("#f5f9ff"), ui.Hex("#2563eb")
		}
		return ui.Style{Background: x.Theme.Themed(bg, ui.TwinFill), Border: x.Theme.Themed(line, ui.TwinFill), BorderW: 1, Radius: 10, Padding: ui.Uniform(1 + 10*x.Sp())}
	}
	return c
}

// vpChip is .vm-wave-vm: a VM in a wave card. Dragging it onto another
// card puts it (and the other ticked VMs) there.
type vpChip struct {
	ui.Box
	p        *VmPlan
	id       string
	press    bool
	dragging bool
	start    ui.Point
	over     *vpCard
}

func (c *vpChip) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		if e.Button == ui.ButtonLeft {
			c.press, c.start = true, e.Pos
			x.Capture(c)
			return true
		}
	case ui.MouseMove:
		if !c.press {
			return false
		}
		if !c.dragging && (abs(e.Pos.X-c.start.X) > 4 || abs(e.Pos.Y-c.start.Y) > 4) {
			c.dragging = true
		}
		if c.dragging {
			over := c.p.cardAt(e.Pos)
			if over != c.over {
				if c.over != nil {
					c.over.drop = false
				}
				if over != nil {
					over.drop = true
				}
				c.over = over
				x.Invalidate()
			}
		}
		return true
	case ui.MouseUp:
		if !c.press {
			return false
		}
		c.press = false
		if c.over != nil {
			c.over.drop = false
		}
		if c.dragging && c.over != nil {
			c.p.dropOn(c.id, c.over.lane)
		}
		c.dragging, c.over = false, nil
		x.Invalidate()
		return true
	}
	return false
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func (p *VmPlan) cardAt(pt ui.Point) *vpCard {
	for _, w := range p.board.Children {
		if c, ok := w.(*vpCard); ok && c.Bounds.Contains(pt) {
			return c
		}
	}
	return nil
}

// dropOn is the board's drop: the dragged VM, and the ticked ones with it.
func (p *VmPlan) dropOn(id, lane string) {
	ids := []string{id}
	if p.m.picked[id] {
		ids = p.pickedIDs()
	}
	if v := p.m.planEntry(id); len(ids) == 1 && v != nil && vpLaneOf(v) == lane {
		return
	}
	p.placeVms(ids, lane)
	where := map[string]string{"none": "no wave", "hold": "on hold", "exclude": "not moving"}[lane]
	if where == "" {
		where = "wave " + lane
	}
	p.waveChanged(vmPlural(len(ids), "VM")+" moved to "+where+".", false)
}

func (p *VmPlan) pickBox(id, name string) *ui.Checkbox {
	cb := ui.NewCheckbox("", p.m.picked[id], func(on bool) {
		if on {
			p.m.picked[id] = true
		} else {
			delete(p.m.picked, id)
		}
		p.renderWaves()
		p.relayout()
	})
	cb.Label = "Select " + name
	return cb
}

// renderBoard is renderVmWaveBoard.
func (p *VmPlan) renderBoard() {
	query := strings.ToLower(strings.TrimSpace(p.waveSearch.Value))
	lanes := map[string][]jv{}
	for _, v := range p.planVMs() {
		k := vpLaneOf(v)
		lanes[k] = append(lanes[k], v)
	}
	nums := p.waveNumbers()
	var order []string
	for _, n := range nums {
		order = append(order, strconv.Itoa(n))
	}
	order = append(order, "none", "hold", "exclude")
	p.board.Children = nil
	p.waveHandle, p.waveCards = nil, nil
	for _, key := range order {
		list := lanes[key]
		n, isWave := 0, false
		if k, err := strconv.Atoi(key); err == nil {
			n, isWave = k, true
		}
		if !isWave && len(list) == 0 {
			continue
		}
		card := newVpCard(key, !isWave)
		head := ui.HBox(4.2)
		head.Align, head.Wrap = ui.AlignCenter, true
		var w jv
		if isWave {
			w = p.waveEnsure(n)
			idx := len(p.waveHandle)
			h := ui.NewReorderHandle("wave "+key, func() int { return idx }, p.waveRects, p.moveWave)
			p.waveHandle = append(p.waveHandle, h)
			p.waveCards = append(p.waveCards, card)
			title := ""
			if t := w.s("title"); t != "" && strings.ToLower(t) != "wave "+key {
				title = t
			}
			wt := vpField(title, "Name of wave "+key, 0, func(v string) { w["title"], w["edited"] = v, true; p.markDirty() })
			wt.Placeholder = "Name this wave"
			// Kept as an input type=datetime-local keeps it: 2026-12-22T18:00.
			shown := w.s("window")
			if t, ok := parseLocal(shown, time.Local); ok {
				shown = whenOf(t, false)
			}
			when := asWhen(vpField(shown, "Planned window for wave "+key, 160, func(v string) {
				at := ""
				if t, ok := parseLocal(v, time.Local); ok {
					at = t.Format("2006-01-02T15:04")
				}
				w["window"], w["edited"] = at, true
				p.markDirty()
			}))
			head.Children = append(head.Children, h, inked(vmText("Wave "+key, 13, ui.WeightBold, ui.ToneText), "#1b2942"), grow(wt), vmText("Planned", 11.5, ui.WeightNormal, ui.ToneMuted), when)
		} else {
			head.Children = append(head.Children, inked(vmText(map[string]string{"none": "Not in a wave", "hold": "On hold", "exclude": "Not moving"}[key], 13, ui.WeightBold, ui.ToneText), "#1b2942"))
		}
		card.Children = append(card.Children, head, vmText(p.waveStats(list), 11.5, ui.WeightNormal, ui.ToneMuted))
		reason := ""
		switch {
		case isWave:
			reason = w.s("reason")
		case key == "hold":
			reason = "Held until what their readiness lists is fixed. Drag one into a wave once it is."
		case key == "exclude":
			reason = "Templates, VMware system VMs and anything you excluded. Drag one into a wave to move it after all."
		}
		if reason != "" {
			card.Children = append(card.Children, vpReason(reason))
		}
		chips := ui.VBox(5)
		for _, v := range list {
			if query != "" && !strings.Contains(strings.ToLower(v.s("name")), query) {
				continue
			}
			chips.Children = append(chips.Children, p.chip(v))
		}
		if len(chips.Children) == 0 {
			t := "Empty. Drag VMs here, or tick VMs and choose Put in wave."
			if len(list) > 0 {
				t = "No VMs match the search."
			}
			chips.Children = append(chips.Children, vmText(t, 12, ui.WeightNormal, ui.ToneMuted))
		}
		sc := ui.NewScroll(chips)
		sc.MaxH = 260
		card.Children = append(card.Children, sc)
		if isWave {
			notes := vpField(w.s("notes"), "Notes for wave "+key, 0, func(v string) { w["notes"], w["edited"] = v, true; p.markDirty() })
			notes.Placeholder = "Notes for this wave (change ticket, contacts)"
			pos := indexInt(nums, n)
			mergeText := "Merge into wave "
			if pos > 0 {
				mergeText += strconv.Itoa(nums[pos-1])
			}
			merge := vpSmall(mergeText, func() { p.mergeWave(n) })
			merge.Disabled, merge.Tooltip = pos < 1, "Move every VM of this wave into the wave before it"
			split := vpSmall("Split ticked VMs out", func() { p.splitWave(n) })
			split.Tooltip = "Move the ticked VMs of this wave into a new wave right after it"
			all := vpSmall("Select all", func() {
				for _, v := range list {
					p.m.picked[v.s("id")] = true
				}
				p.renderWaves()
				p.relayout()
			})
			all.Disabled = len(list) == 0
			acts := ui.HBox(2.8, merge, split, all)
			acts.Wrap = true
			if len(list) == 0 {
				acts.Children = append(acts.Children, vpSmall("Remove wave", func() {
					p.dropWave(n)
					p.compact()
					p.waveChanged("Removed the empty wave.", false)
				}))
			}
			card.Children = append(card.Children, notes, acts)
		}
		p.board.Children = append(p.board.Children, card)
	}
}

func vpReason(t string) ui.Widget {
	l := inked(vmText(t, 11.5, ui.WeightNormal, ui.ToneText), "#334156")
	l.Wrap = true
	b := ui.VBox(0, l)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f2f6fb"), ui.TwinFill), Radius: 6, Padding: ui.Insets{Top: 5 * x.Sp(), Right: 7 * x.Sp(), Bottom: 5 * x.Sp(), Left: 7 * x.Sp()}}
	}
	return b
}

func vpSmall(text string, fn func()) *ui.Button {
	b := ui.SecondaryButton(text, "", fn)
	b.Small = true
	return b
}

func (p *VmPlan) chip(v jv) ui.Widget {
	id := v.s("id")
	vm := p.m.find(id)
	sub := vpWhyText(v)
	if sub == "" && vm != nil {
		sub = vmPower(vm)
	}
	name := vmText(v.s("name"), 12, ui.WeightBold, ui.ToneText)
	name.Wrap = true
	subL := inked(vmText(sub, 11, ui.WeightNormal, ui.ToneMuted), "#1b2333")
	subL.Shrink = true
	c := &vpChip{p: p, id: id}
	c.Axis, c.Gap, c.Align = ui.AxisRow, 4.9, ui.AlignCenter
	c.Children = []ui.Widget{p.pickBox(id, v.s("name")), grow(ui.VBox(1, name, subL))}
	if vm != nil {
		st := vmChip(p.m.status(vm))
		st.minW = 0 // .vm-wave-vm
		c.Children = append(c.Children, st)
	}
	c.Tooltip, c.Cursor = vpWhyText(v), ui.CursorHand
	picked := p.m.picked[id]
	c.StyleFn = func(x *ui.Ctx) ui.Style {
		bg, line := ui.Hex("#ffffff"), ui.Hex("#e0e6ee")
		if picked {
			bg, line = ui.Hex("#eef4ff"), ui.Hex("#8fb0ec")
		}
		return ui.Style{Background: x.Theme.Themed(bg, ui.TwinFill), Border: x.Theme.Themed(line, ui.TwinFill), BorderW: 1, Radius: 7, Padding: ui.Insets{Top: 1 + 4*x.Sp(), Right: 1 + 6*x.Sp(), Bottom: 1 + 4*x.Sp(), Left: 1 + 6*x.Sp()}}
	}
	return c
}

func (p *VmPlan) waveRects() []ui.Rect {
	var out []ui.Rect
	for _, c := range p.waveCards {
		out = append(out, c.Base().Bounds)
	}
	return out
}

// moveWave is the wave cards' reorder: the waves are renumbered.
func (p *VmPlan) moveWave(from, to int) {
	cur := p.waveNumbers()
	if from < 0 || from >= len(cur) || to < 0 || to >= len(cur) {
		return
	}
	order := append([]int{}, cur...)
	moved := order[from]
	order = append(order[:from], order[from+1:]...)
	order = append(order[:to], append([]int{moved}, order[to:]...)...)
	m := map[int]int{}
	for i, n := range order {
		if n != cur[i] {
			m[n] = cur[i]
		}
	}
	p.renumber(m)
	p.waveChanged("Moved wave "+strconv.Itoa(moved)+" to wave "+strconv.Itoa(cur[to])+".", false)
	if to < len(p.waveHandle) && p.ctx != nil {
		p.ctx.Focus(p.waveHandle[to])
	}
}

// renderBulk is renderVmBulkInto(box, 'plan').
func (p *VmPlan) renderBulk() {
	p.bulkBox.Children = nil
	if p.m.inv == nil {
		return
	}
	ids := p.pickedIDs()
	n := len(ids)
	count := "No VMs selected"
	if n > 0 {
		count = vmPlural(n, "VM") + " selected"
	}
	by := ui.NewSelect(p.pickByOptions(), "", func(v string) {
		if v != "" {
			p.pickBy(v)
		}
	})
	by.Height, by.FixedW = 28, 192
	by.Label = "Select VMs by host, cluster, folder, wave, readiness or power"
	clear := ui.SecondaryButton("Clear selection", "", func() {
		p.m.picked = map[string]bool{}
		p.renderWaves()
		p.relayout()
	})
	clear.Disabled = n == 0
	row := ui.HBox(8, inked(vmText(count, 12, ui.WeightBold, ui.ToneText), "#1b2942"), by, clear)
	row.Align, row.Wrap = ui.AlignCenter, true
	p.bulkBox.Children = append(p.bulkBox.Children, row)
	var moved []string
	for _, id := range ids {
		if vm := p.m.find(id); vm != nil && p.m.movedReason(vm) != "" {
			moved = append(moved, id)
		}
	}
	if len(moved) > 0 {
		var parts []string
		for _, id := range moved {
			vm := p.m.find(id)
			parts = append(parts, vm.s("name")+" ("+strings.TrimSuffix(p.m.movedReason(vm), ".")+")")
		}
		drop := ui.SecondaryButton("Unselect them", "", func() {
			for _, id := range moved {
				delete(p.m.picked, id)
			}
			p.renderWaves()
			p.relayout()
		})
		l := ui.Text(vmPlural(len(moved), "selected VM")+" may already be moved: "+strings.Join(parts, "; ")+".", 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		nb.Children = []ui.Widget{ui.VBox(6, l, ui.HBox(0, drop, ui.Spacer()))}
		p.bulkBox.Children = append(p.bulkBox.Children, nb)
	}
	var opts []ui.Option
	for _, k := range p.waveNumbers() {
		opts = append(opts, ui.Option{Value: strconv.Itoa(k), Text: p.waveTitle(k)})
	}
	opts = append(opts, ui.Option{Value: "new", Text: "A new wave"}, ui.Option{Value: "none", Text: "No wave"})
	sel := ui.NewSelect(opts, opts[0].Value, nil)
	sel.Height, sel.Disabled = 28, n == 0
	sel.Label = "Wave for the selected VMs"
	apply := func(where, label string) {
		if err := p.placeVms(ids, where); err != "" {
			p.waveChanged(err, true)
			return
		}
		p.waveChanged(label, false)
	}
	btn := func(label string, fn func(), tip string) *ui.Button {
		b := ui.SecondaryButton(label, "", fn)
		b.Disabled, b.Tooltip = n == 0, tip
		return b
	}
	put := btn("Put in wave", func() {
		t := sel.Value
		what := "wave " + t
		if t == "new" {
			what = "a new wave"
		} else if t == "none" {
			what = "no wave"
		}
		apply(t, vmPlural(n, "VM")+" put in "+what+".")
	}, "")
	hold := btn("Hold", func() { apply("hold", vmPlural(n, "VM")+" on hold.") }, "Keep them out of every wave until they are ready")
	excl := btn("Exclude", func() { apply("exclude", vmPlural(n, "VM")+" will not move.") }, "They will not move")
	incl := btn("Include", func() { apply("include", vmPlural(n, "VM")+" included again.") }, "Take them off hold or out of the excluded list")
	move := btn("Prepare or move these VMs", func() {
		if p.MoveVMs != nil {
			p.MoveVMs(ids)
		} else if p.OpenTool != nil {
			p.OpenTool("movevms")
		}
	}, "Open Move VMs with these VMs selected")
	plans := btn("Add to a migration plan", func() { p.toPlans(ids) }, "Copy, sync and cut over these VMs together on a Hyper-V host")
	act := ui.HBox(8, sel, put, hold, excl, incl, move, plans)
	act.Align, act.Wrap = ui.AlignCenter, true
	p.bulkBox.Children = append(p.bulkBox.Children, act)
	if p.bulkMsg != "" {
		l := vmText(p.bulkMsg, 12, ui.WeightNormal, ui.ToneMuted)
		if p.bulkBad {
			l.Tone = ui.ToneBad
		}
		l.Wrap = true
		p.bulkBox.Children = append(p.bulkBox.Children, l)
	}
}

// toPlans is vmBulkToPlans: one wave's VMs take its name.
func (p *VmPlan) toPlans(ids []string) {
	waves := map[int]bool{}
	for _, id := range ids {
		if v := p.m.planEntry(id); v != nil && v.i("wave") > 0 && !v.b("hold") && !v.b("exclude") {
			waves[v.i("wave")] = true
		}
	}
	name := ""
	if len(waves) == 1 {
		for k := range waves {
			name = p.waveTitle(k)
		}
		if len(name) > 100 {
			name = name[:100]
		}
	}
	if p.AddToPlan != nil {
		p.AddToPlan(ids, name)
	} else if p.OpenTool != nil {
		p.OpenTool("plans")
	}
}

// pickByOptions is vmPickByOptions (groups flattened into labeled entries).
func (p *VmPlan) pickByOptions() []ui.Option {
	opts := []ui.Option{{Value: "", Text: "Select by…"}}
	vms := p.m.vms()
	for _, g := range [][2]string{{"Host", "host"}, {"Cluster", "cluster"}, {"Folder", "folder"}} {
		counts := map[string]int{}
		for _, vm := range vms {
			if k := vm.s(g[1]); k != "" {
				counts[k]++
			}
		}
		var keys []string
		for k := range counts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 200 {
			keys = keys[:200]
		}
		for _, k := range keys {
			opts = append(opts, ui.Option{Value: g[1] + "\x00" + k, Text: g[0] + ": " + k + " (" + strconv.Itoa(counts[k]) + ")"})
		}
	}
	for _, n := range p.waveNumbers() {
		opts = append(opts, ui.Option{Value: "wave\x00" + strconv.Itoa(n), Text: p.waveTitle(n)})
	}
	for _, k := range [][2]string{{"hold", "On hold"}, {"exclude", "Not moving"}, {"none", "Not in a wave"}} {
		opts = append(opts, ui.Option{Value: "lane\x00" + k[0], Text: "Wave: " + k[1]})
	}
	for _, r := range [][2]string{{"ready", "Ready"}, {"review", "Review first"}, {"blocked", "Blocked"}} {
		c := 0
		for _, vm := range vms {
			if p.m.status(vm) == r[0] {
				c++
			}
		}
		opts = append(opts, ui.Option{Value: "ready\x00" + r[0], Text: "Readiness: " + r[1] + " (" + strconv.Itoa(c) + ")"})
	}
	opts = append(opts, ui.Option{Value: "power\x00poweredOn", Text: "Power: Running"}, ui.Option{Value: "power\x00poweredOff", Text: "Power: Powered off"})
	return opts
}

// pickBy is vmPickBy.
func (p *VmPlan) pickBy(value string) {
	parts := strings.SplitN(value, "\x00", 2)
	if len(parts) != 2 {
		return
	}
	kind, key := parts[0], parts[1]
	var ids []string
	for _, vm := range p.m.vms() {
		v := p.m.planEntry(vm.s("id"))
		hit := false
		switch kind {
		case "host", "cluster", "folder":
			hit = vm.s(kind) == key
		case "wave", "lane":
			hit = v != nil && vpLaneOf(v) == key
		case "ready":
			hit = p.m.status(vm) == key
		case "power":
			hit = (vm.s("powerState") == "poweredOn") == (key == "poweredOn")
		}
		if hit {
			ids = append(ids, vm.s("id"))
		}
	}
	for _, id := range p.m.groupPick(ids) {
		p.m.picked[id] = true
	}
	p.renderWaves()
	p.relayout()
}

// openTable is the page's "All VMs in a table" fold, opened as a drawer
// (rule 330): hold, exclude, wave and notes for every VM.
func (p *VmPlan) openTable() {
	if p.ctx == nil || p.m.plan == nil {
		return
	}
	var rows [][]any
	for i, v := range p.planVMs() {
		if i >= 500 {
			break
		}
		v := v
		vm := p.m.find(v.s("id"))
		name := ui.VBox(1, vmText(v.s("name"), 12, ui.WeightBold, ui.ToneText))
		var status ui.Widget = vmLine("")
		if vm != nil {
			name.Children = append(name.Children, vmText(vmPower(vm)+", "+formatBytesShort(vm.n("provisionedBytes")), 11, ui.WeightNormal, ui.ToneMuted))
			status = vmChip(p.m.status(vm))
		}
		wave := ""
		if v.i("wave") > 0 {
			wave = strconv.Itoa(v.i("wave"))
		}
		wf := vpField(wave, "Wave for "+v.s("name"), 56, func(s string) {
			n, _ := strconv.Atoi(strings.TrimSpace(s))
			if n < 0 {
				n = 0
			}
			if n > 99 {
				n = 99
			}
			v["wave"] = float64(n)
			vpHand(v)
			if n > 0 {
				p.waveEnsure(n)
			}
			p.renderWaves()
			p.markDirty()
		})
		hold := ui.NewCheckbox("", v.b("hold"), func(on bool) { v["hold"] = on; vpHand(v); p.renderWaves(); p.markDirty() })
		hold.Label = "Hold " + v.s("name")
		excl := ui.NewCheckbox("", v.b("exclude"), func(on bool) { v["exclude"] = on; vpHand(v); p.renderWaves(); p.markDirty() })
		excl.Label = "Exclude " + v.s("name")
		notes := vpField(v.s("notes"), "Notes for "+v.s("name"), 0, func(s string) { v["notes"] = s; p.markDirty() })
		rows = append(rows, []any{p.pickBox(v.s("id"), v.s("name")), name, status, wf, hold, excl, vpWhyText(v), notes})
	}
	t := vmTable([]string{"", "VM", "Readiness", "Wave", "Hold", "Exclude", "Why", "Notes"}, rows)
	t.Cols.Key = "vmWaveBody"
	dr := ui.NewDrawer("All VMs in the plan", t)
	dr.Kind = ui.DrawerFold
	dr.Open(p.ctx)
}

// OpenVM is "Set its wave" from a VM's page: the board searched for the
// VM and the VM ticked, so Put in wave, Hold or Exclude act on it. Before
// the plan is read it waits for it.
func (p *VmPlan) OpenVM(id string) {
	p.pendingVM = id
	p.applyPendingVM()
}

func (p *VmPlan) applyPendingVM() {
	id := p.pendingVM
	if id == "" || p.m.plan == nil {
		return
	}
	p.pendingVM = ""
	v := p.m.planEntry(id)
	if v == nil {
		p.say("This VM is not in the plan. Read the inventory again to add it.", true)
		p.relayout()
		return
	}
	p.m.picked = map[string]bool{id: true}
	p.waveSearch.SetValue(v.s("name"))
	p.renderWaves()
	p.relayout()
}
