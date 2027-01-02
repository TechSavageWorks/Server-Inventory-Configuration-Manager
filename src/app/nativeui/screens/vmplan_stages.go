package screens

import (
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The rolling stages of Plan and runbook (renderVmStages): one card per
// stage, the hosts being reused and what happens to their storage.

func (p *VmPlan) stages() []jv {
	r := p.ensureRolling()
	if _, ok := r["stages"].([]any); !ok {
		r["stages"] = []any{}
	}
	return r.a("stages")
}

func (p *VmPlan) setStages(list []jv) {
	out := make([]any, 0, len(list))
	for _, s := range list {
		out = append(out, map[string]any(s))
	}
	p.ensureRolling()["stages"] = out
}

// stageReport is vmStageReport: the server's check of a stage, until an
// edit makes it stale.
func (p *VmPlan) stageReport(i int) jv {
	if p.rolling == nil || p.dirty {
		return nil
	}
	l := p.rolling.a("stages")
	if i < len(l) {
		return l[i]
	}
	return nil
}

func vpStatusChip(status string) ui.Widget {
	cls := map[string]string{"ok": "run-ready", "tight": "run-attention", "over": "run-failed"}[status]
	text := map[string]string{"ok": "Fits", "tight": "Tight", "over": "Does not fit"}[status]
	if text == "" {
		text = "Not checked"
	}
	return runChip(text, cls)
}

// sideBox is vmSideBox.
func vpSideBox(title string, check jv) ui.Widget {
	head := ui.HBox(6, vmText(title, 12, ui.WeightBold, ui.ToneText))
	head.Align, head.Wrap = ui.AlignCenter, true
	b := ui.VBox(3, head)
	if check != nil {
		head.Children = append(head.Children, vpStatusChip(check.s("status")))
		hosts := strings.Join(check.sa("hosts"), ", ")
		if hosts == "" {
			hosts = "no hosts"
		}
		t := hosts + " · " + vmPlural(check.i("vms"), "VM")
		if check.n("memoryBytes") > 0 {
			t += ", " + formatBytesShort(check.n("memoryBytes")) + " running memory"
		}
		l := vmText(t, 12, ui.WeightNormal, ui.ToneMuted)
		l.Wrap = true
		b.Children = append(b.Children, l)
		for _, n := range check.sa("notes") {
			b.Children = append(b.Children, vmBullet(n, ""))
		}
	} else {
		b.Children = append(b.Children, vmText("Save the plan to check this stage.", 12, ui.WeightNormal, ui.ToneMuted))
	}
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f6f8fb"), ui.TwinFill), Radius: 6, Padding: ui.Insets{Top: 6, Right: 8, Bottom: 6, Left: 8}}
	}
	return b
}

func (p *VmPlan) addStage() {
	if p.m.plan == nil || p.rollingPlan() == nil {
		return
	}
	st := p.stages()
	wave := 0
	for _, s := range st {
		if s.i("wave") > wave {
			wave = s.i("wave")
		}
	}
	p.setStages(append(st, jv{"host": "", "wave": float64(wave + 1), "moveFirst": true, "notes": ""}))
	p.dirty = true
	p.renderStages()
	p.markDirty()
}

func (p *VmPlan) stageRects() []ui.Rect {
	var out []ui.Rect
	for _, c := range p.stageCards {
		out = append(out, c.Base().Bounds)
	}
	return out
}

func (p *VmPlan) moveStage(from, to int) {
	st := p.stages()
	if from < 0 || from >= len(st) || to < 0 || to >= len(st) {
		return
	}
	s := st[from]
	st = append(st[:from], st[from+1:]...)
	st = append(st[:to], append([]jv{s}, st[to:]...)...)
	p.setStages(st)
	p.dirty = true
	p.renderStages()
	p.markDirty()
	if to < len(p.stageHandle) && p.ctx != nil {
		p.ctx.Focus(p.stageHandle[to])
	}
}

// renderStages is renderVmStages.
func (p *VmPlan) renderStages() {
	on := p.isRolling()
	p.stagesSec.Hidden = !on
	if !on {
		return
	}
	stages := p.stages()
	var hosts []string
	if p.rolling != nil {
		for _, h := range p.rolling.a("hosts") {
			hosts = append(hosts, h.s("name"))
		}
	}
	src := "VMware"
	if p.rolling != nil && p.rolling.s("source") == "Hyper-V" {
		src = "Hyper-V"
	}
	p.stagesBox.Children = nil
	p.stageHandle, p.stageCards = nil, nil
	for i, st := range stages {
		i, st := i, st
		rep := p.stageReport(i)
		h := ui.NewReorderHandle("stage "+strconv.Itoa(i+1), func() int { return i }, p.stageRects, p.moveStage)
		p.stageHandle = append(p.stageHandle, h)
		head := ui.HBox(10, h, vmText("Stage "+strconv.Itoa(i+1), 12.5, ui.WeightBold, ui.ToneText))
		head.Align, head.Wrap = ui.AlignEnd, true
		if rep != nil {
			head.Children = append(head.Children, vpStatusChip(rep.s("status")))
		}
		opts := []ui.Option{{Value: "", Text: "None (only move VMs)"}}
		list := hosts
		if st.s("host") != "" && indexStr(hosts, st.s("host")) < 0 {
			list = append(append([]string{}, hosts...), st.s("host"))
		}
		for _, hn := range list {
			opts = append(opts, ui.Option{Value: hn, Text: hn})
		}
		hs := ui.NewSelect(opts, st.s("host"), func(v string) {
			st["host"] = v
			if v == "" {
				st["moveFirst"] = true
			}
			p.dirty = true
			p.renderStages()
			p.markDirty()
		})
		hs.Height, hs.FixedW = 28, 200
		wave := ""
		if st.i("wave") > 0 {
			wave = strconv.Itoa(st.i("wave"))
		}
		wi := vpField(wave, "Wave moved by stage "+strconv.Itoa(i+1), 70, func(v string) {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			if n < 0 {
				n = 0
			}
			if n > 99 {
				n = 99
			}
			st["wave"] = float64(n)
			p.markDirty()
		})
		first := ui.NewCheckbox("Move the wave before the host is emptied", st.b("moveFirst") || st.s("host") == "", func(on bool) { st["moveFirst"] = on; p.markDirty() })
		first.Disabled = st.s("host") == ""
		first.Tooltip = "Needed for the last host: no " + src + " host is left to take its VMs."
		notes := vpField(st.s("notes"), "Notes for stage "+strconv.Itoa(i+1), 0, func(v string) { st["notes"] = v; p.markDirty() })
		rm := ui.SecondaryButton("Remove", "", func() {
			l := p.stages()
			if i < len(l) {
				p.setStages(append(l[:i], l[i+1:]...))
			}
			p.dirty = true
			p.renderStages()
			p.markDirty()
		})
		rm.Label = "Remove stage " + strconv.Itoa(i+1)
		head.Children = append(head.Children, vpLabeled("Host to rebuild", hs), vpLabeled("Wave moved", wi), first, grow(vpLabeled("Notes", notes)), rm)
		card := ui.VBox(6, head)
		if rep != nil {
			t := "Moves no wave."
			if rep.i("wave") > 0 {
				vms := strings.Join(rep.sa("waveVms"), ", ")
				if vms == "" {
					vms = "no VMs left on these hosts"
				}
				t = "Wave " + strconv.Itoa(rep.i("wave")) + ": " + vms
			}
			card.Children = append(card.Children, vpHelp(t))
			left := src + " hosts left"
			if st.s("host") != "" {
				left += " once " + st.s("host") + " is empty"
			}
			var srcCheck jv
			if st.s("host") != "" || rep.o("source") != nil {
				srcCheck = rep.o("source")
			}
			sides := newEqualCols(2, 8)
			sides.Top = true
			sides.Children = []ui.Widget{vpSideBox(left, srcCheck), vpSideBox(vmTargetName(p.tgt())+" nodes after the wave", rep.o("target"))}
			card.Children = append(card.Children, sides)
			for _, n := range rep.sa("notes") {
				card.Children = append(card.Children, vpHelp(n))
			}
			steps := rep.sa("steps")
			title := "Stage " + strconv.Itoa(i+1)
			card.Children = append(card.Children, ui.NewLinkButton("Steps ("+strconv.Itoa(len(steps))+")…", func() { p.openSteps(title, steps) }))
		} else {
			card.Children = append(card.Children, vpHelp("Save the plan to check this stage on both sides."))
		}
		card.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		}
		p.stageCards = append(p.stageCards, card)
		p.stagesBox.Children = append(p.stagesBox.Children, card)
	}
	if len(stages) == 0 {
		p.stagesBox.Children = append(p.stagesBox.Children, vpHelp("No stages yet. Suggest stages drafts one per host, or Add stage to build them yourself."))
	}
	p.stagesSum.Text = ""
	if p.dirty {
		p.stagesSum.Text = "Save the plan to check the stages again."
	} else if p.rolling != nil {
		p.stagesSum.Text = map[string]string{"ok": "Every stage fits.", "tight": "Some stages are tight: read their notes.", "over": "Some stages do not fit: change the order, the waves or the stages."}[p.rolling.s("status")]
	}
	p.renderRollingFacts()
}

func vpLabeled(label string, w ui.Widget) ui.Widget {
	return ui.VBox(3, mutedVar(vmText(label, 11, ui.WeightNormal, ui.ToneMuted)), w)
}

// openSteps is a stage's Steps fold, opened as a drawer (rule 330).
func (p *VmPlan) openSteps(title string, steps []string) {
	if p.ctx == nil {
		return
	}
	b := ui.VBox(6)
	for i, s := range steps {
		l := vmText(strconv.Itoa(i+1)+". "+s, 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		b.Children = append(b.Children, l)
	}
	dr := ui.NewDrawer(title+": steps", b)
	dr.Kind = ui.DrawerFold
	dr.Open(p.ctx)
}

// renderRollingFacts: the hosts being reused, their storage, the notes
// and the next steps.
func (p *VmPlan) renderRollingFacts() {
	var hostRows, storeRows [][]any
	if p.rolling != nil {
		for _, h := range p.rolling.a("hosts") {
			name := h.s("name")
			if h.s("managementIp") != "" {
				name += " (" + h.s("managementIp") + ")"
			}
			q := func(k string) string {
				if h.n(k) == 0 {
					return "?"
				}
				return h.s(k)
			}
			mem := "?"
			if h.n("memoryBytes") > 0 {
				mem = formatBytesShort(h.n("memoryBytes"))
			}
			hostRows = append(hostRows, []any{name, q("cores"), mem, q("nics"), h.s("vms") + " (" + formatBytesShort(h.n("vmMemoryBytes")) + ")"})
		}
		for _, d := range p.rolling.a("storage") {
			d := d
			typ := d.s("type")
			if typ == "" {
				typ = "?"
			}
			var reuse any = "No"
			if d.b("reusable") {
				cb := ui.NewCheckbox("", d.b("reuse"), func(on bool) {
					for _, m := range p.m.plan.a("storage") {
						if m.s("source") == d.s("datastore") {
							m["reuse"] = on
						}
					}
					d["reuse"] = on
					p.markDirty()
				})
				cb.Label = "Reuse " + d.s("datastore")
				reuse = cb
			}
			storeRows = append(storeRows, []any{d.s("datastore") + " (" + typ + ", " + formatBytesShort(d.n("capacityBytes")) + ")", reuse, d.s("advice")})
		}
	}
	reused := vmTable([]string{"Host", "Cores", "Memory", "Adapters", "VMs (running memory)"}, hostRows).tall()
	storage := vmTable([]string{"Datastore", "Reuse", "What happens"}, storeRows).tall()
	reused.Cols.Key, storage.Cols.Key = "vmRollingHosts", "vmRollingStorage"
	two := newEqualCols(2, 7)
	two.Top = true
	two.Children = []ui.Widget{
		ui.VBox(6, vmText("Hosts being reused", 12.5, ui.WeightBold, ui.ToneText), reused),
		ui.VBox(6, vmText("Storage when the hosts are rebuilt", 12.5, ui.WeightBold, ui.ToneText), storage),
	}
	kids := []ui.Widget{two}
	if p.rolling != nil {
		for _, n := range p.rolling.sa("notes") {
			kids = append(kids, vmBullet(n, ""))
		}
	}
	next := ui.HBox(8)
	if p.tgt() == "hyperv" {
		b := ui.SecondaryButton("Build Hyper-V hosts from these stages", "", func() {
			if p.BuildFromStages != nil {
				p.BuildFromStages(p.ensureRolling().s("sourceCluster"))
			}
		})
		b.Tooltip = "Drafts Build Hyper-V hosts with one node per host in stage order, named after the host, with its vMotion address and its adapters matched by MAC"
		next.Children = append(next.Children, b)
	}
	pl := ui.SecondaryButton("Migration plan for a stage", "", func() {
		if p.OpenTool != nil {
			p.OpenTool("plans")
		}
	})
	pl.Tooltip = "Opens Migration plans with a stage's wave selected"
	next.Children = append(next.Children, pl)
	kids = append(kids, next)
	p.rollingBox.Children = kids
}
