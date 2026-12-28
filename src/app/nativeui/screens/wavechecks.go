package screens

import (
	ui "serverinventory/src/app/nativeui"
)

// Ready to cut over? Wave by wave (#mpGoDialog, renderMpGoNoGo): each wave
// still to cut over with its checks, its verdict and Cut over wave.

var goMark = map[string]string{"ok": "ok", "block": "fail", "warn": "warn", "info": "info"}

// openGo opens the wave checks; the wave's card comes first in view.
func (s *PlanSettings) openGo(wave int) {
	if s.ctx == nil {
		return
	}
	if s.goDlg == nil {
		s.goRows = ui.VBox(12)
		help := formHelp("Each wave still to cut over is checked: every VM copied and in sync, nothing failed or under test, tested once, and no SQL Server or domain controller problem found by the optional checks. Cut over wave selects that wave's VMs for the cutover.")
		s.goDlg = actDialog(s.ctx, "Ready to cut over? Wave by wave", ui.VBox(12, help, s.goRows))
		s.goDlg.OnClose = func() { s.goDlg = nil }
		s.goDlg.Show(s.ctx)
	}
	s.goFirst = wave
	s.goRefresh()
}

// goRefresh draws the cards again from the plan as last read.
func (s *PlanSettings) goRefresh() {
	if s.goDlg == nil || s.goRows == nil {
		return
	}
	p := s.plan()
	waves := s.gobar.Waves
	if p == nil || len(waves) == 0 {
		s.goDlg.Close()
		return
	}
	// The wave clicked shows first; the rest keep their order.
	var order []WaveVerdict
	for _, w := range waves {
		if w.Wave == s.goFirst {
			order = append(order, w)
		}
	}
	for _, w := range waves {
		if w.Wave != s.goFirst {
			order = append(order, w)
		}
	}
	var cards []ui.Widget
	for _, w := range order {
		cards = append(cards, s.goCard(*p, w))
	}
	s.goRows.Children = cards
	s.relayout()
}

func (s *PlanSettings) goCard(p Plan, w WaveVerdict) ui.Widget {
	block := w.Verdict == "Not yet"
	need := 0
	for _, c := range w.Checks {
		if c.Kind == "block" || c.Kind == "warn" {
			need++
		}
	}
	tone := map[string]ui.ChipTone{"good": ui.ChipGood, "warning": ui.ChipWarning, "danger": ui.ChipDanger}[w.Tone]
	needText := "Every check passed"
	switch {
	case need == 1:
		needText = "1 check needs you"
	case need > 1:
		needText = formatCount(need) + " checks need you"
	}
	label := "Cut over these VMs…"
	if w.Wave != 0 {
		label = "Cut over wave " + itoa(w.Wave) + "…"
	}
	keys := map[string]bool{}
	for _, v := range w.VMs {
		keys["plan:"+p.ID+"|"+v.ID] = true
	}
	go1 := func() {
		if s.goDlg != nil {
			s.goDlg.Close()
		}
		if s.CutOver != nil {
			s.CutOver(keys)
		}
	}
	var b *ui.Button
	if block {
		b = ui.SecondaryButton(label, "", go1)
		b.Tooltip = "Fix the items marked with a cross first."
	} else {
		b = ui.PrimaryButton(label, go1)
		b.Tooltip = "Selects the " + plural(len(w.VMs), "VM") + " of this wave for the cutover"
	}
	b.Disabled = block || s.busy || s.CutOver == nil
	head := ui.HBox(10, ui.Text(waveName(w.Wave)+" · "+plural(len(w.VMs), "VM"), 13, ui.WeightSemibold, ui.ToneText), ui.NewChip(w.Verdict, tone),
		ui.Text(needText, 12, ui.WeightNormal, ui.ToneMuted), ui.Spacer(), b)
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head}
	for _, c := range w.Checks {
		t := ui.Text(c.Text, 12.5, ui.WeightNormal, ui.ToneText)
		t.Wrap = true
		col := ui.VBox(2, t)
		if len(c.Untested) > 0 {
			ids := c.Untested
			what := "it"
			if len(ids) > 1 {
				what = "these"
			}
			mk := ui.NewLinkButton("I tested "+what, func() {
				s.do(map[string]any{"action": "markTested", "id": p.ID, "vmIds": ids}, "Recording the test…", nil)
			})
			mk.Tooltip = "Records a test you ran another way (ended by an older or stable version, or outside this plan). It changes nothing else."
			col.Children = append(col.Children, ui.HBox(0, mk))
		}
		for _, it := range c.Items {
			txt := ui.Text(it.Text, 12, ui.WeightNormal, ui.ToneText)
			txt.Wrap = true
			row := ui.VBox(2, txt)
			if it.Detail != "" {
				title, detail := it.Text, it.Detail
				row.Children = append(row.Children, ui.HBox(0, ui.NewLinkButton("Details", func() { openDetails(s.ctx, "Details: "+title, detail) })))
			}
			ind := ui.HBox(0, row)
			ind.StyleFn = func(*ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Left: 12}} }
			col.Children = append(col.Children, ind)
		}
		line := ui.HBox(6, &acStateDot{State: goMark[c.Kind]}, grow(col))
		line.Align = ui.AlignStart
		kids = append(kids, line)
	}
	card := ui.VBox(8, kids...)
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}, Radius: 8, BorderW: 1, Border: x.Theme.Themed(ui.Hex("#d6e0ee"), ui.TwinFill)}
	}
	return card
}
