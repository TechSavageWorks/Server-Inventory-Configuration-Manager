package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func cutTick(w ui.Widget) *ui.ConfirmTick {
	var tick *ui.ConfirmTick
	var find func(ui.Widget)
	find = func(w ui.Widget) {
		if c, ok := w.(*ui.ConfirmTick); ok && tick == nil {
			tick = c
		}
		for _, k := range w.Base().Children {
			find(k)
		}
	}
	find(w)
	return tick
}

func TestReplicateCutForm(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	for i := range r.state.Agents {
		for k := range r.state.Agents[i].Live.Jobs {
			if j := &r.state.Agents[i].Live.Jobs[k]; j.Spec.ID == "j1" {
				j.Spec.StopServices = []string{"MSSQLSERVER", "SQLSERVERAGENT"}
				j.Spec.ShutdownAfterCutover = true
			}
		}
	}
	r.list.Selected = "j|a1|j1"
	r.showPane()
	if r.tasks.Primary == nil || r.tasks.Primary.Text != "Cut over…" {
		t.Fatalf("primary %+v", r.tasks.Primary)
	}
	r.tasks.Primary.OnClick()
	w := r.cut
	if w == nil || !w.live.Hidden || w.sched.Base().Hidden {
		t.Fatalf("window %+v", w)
	}
	if !w.cut.Disabled || !w.byHand.Disabled {
		t.Fatal("Cut over is on before the tick box")
	}
	q.drain(func() bool { return w.reviewNote.Text == "" && len(w.reviewRows.Children) > 10 })
	w.tick.Checked = true
	w.sync()
	if w.cut.Disabled || !w.sched.Disabled {
		t.Fatalf("buttons cut %v sched %v", w.cut.Disabled, w.sched.Disabled)
	}
	w.at.SetValue("2026-12-22 6:00 PM")
	w.sync()
	if w.sched.Disabled {
		t.Fatal("Schedule stays off with a time")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cut-over")
	w.sched.OnClick()
	u.Layout()
	o := u.Overlays()[len(u.Overlays())-1]
	findButton(o.Widget, "Schedule cutover").OnClick()
	q.drain(func() bool { return lastAction(api.posted(), "schedule") != nil })
	p := api.posted()
	if last := lastAction(p, "schedule"); last["typed"] != "SQL01 to HV01" || last["at"] != "2026-12-22T18:00:00Z" || last["id"] != "j1" {
		t.Fatalf("schedule %v", last)
	}
	q.drain(func() bool { return r.cut == nil })

	// A live job: shutdown and restart choices, the final check and the
	// options post before the cutover.
	for i := range r.state.Agents {
		for k := range r.state.Agents[i].Live.Jobs {
			if j := &r.state.Agents[i].Live.Jobs[k]; j.Spec.ID == "j1" {
				j.Spec.Receiver.Address, j.Spec.Receiver.Thumbprint = "", ""
			}
		}
	}
	r.vs = &VSState{Plan: &VSPlan{Job: "j1", Agent: "a1", Source: "SQL01", Pairs: []VSPair{{Dest: "D:"}, {Dest: "E:"}}, Restart: true}}
	r.openCutForm("a1", "j1")
	w = r.cut
	if w.live.Hidden || w.sched.Base().Hidden || !w.shutdown.Checked || !w.restart.Checked {
		t.Fatalf("live window live %v sched %v down %v restart %v", w.live.Hidden, w.sched.Base().Hidden, w.shutdown.Checked, w.restart.Checked)
	}
	if want := "The final copy of 2 drives must finish before target preparation starts."; len(w.liveText.Text) < len(want) || w.liveText.Text[len(w.liveText.Text)-len(want):] != want {
		t.Fatalf("live text %q", w.liveText.Text)
	}
	// Rehearsal options open in a right drawer and turn Cut over into
	// Rehearse recovery.
	w.openRehearsal()
	u.Layout()
	o = u.Overlays()[len(u.Overlays())-1]
	var cb *ui.Checkbox
	var find func(ui.Widget)
	find = func(x ui.Widget) {
		if c, ok := x.(*ui.Checkbox); ok {
			cb = c
		}
		for _, k := range x.Base().Children {
			find(k)
		}
	}
	find(o.Widget)
	cb.Checked = true
	findButton(o.Widget, "Use these options").OnClick()
	if !w.rehearse || w.cut.Text != "Rehearse recovery" || !w.shutdown.Disabled {
		t.Fatalf("rehearsal %v %q", w.rehearse, w.cut.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cut-over-rehearsal")
	w.rehearse = false
	w.sync()
	w.verifyOpts[3].OnPick()
	w.shutdown.Checked = false
	w.sync()
	if w.self.Hidden {
		t.Fatal("the shut-down-myself box is hidden")
	}
	w.tick.Checked = true
	w.sync()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cut-over-live")
	// The window's own background reads post too, so only a cutover, its
	// options or a confirmation counts.
	open := len(u.Overlays())
	w.cut.OnClick()
	if p := api.posted(); len(u.Overlays()) != open || lastAction(p, "cutover") != nil || w.status.Text == "" {
		t.Fatal("cut over went ahead without a shutdown choice")
	}
	w.self.Checked = true
	w.cut.OnClick()
	u.Layout()
	o = u.Overlays()[len(u.Overlays())-1]
	findButton(o.Widget, "Cut over now").OnClick()
	q.drain(func() bool { return lastAction(api.posted(), "cutover") != nil })
	p = api.posted()
	var opt map[string]any
	for _, x := range p {
		if x["action"] == "options" {
			opt = x
		}
	}
	cut := lastAction(p, "cutover")
	if opt["action"] != "options" || opt["shutdown"] != false || opt["restart"] != true {
		t.Fatalf("options %v", opt)
	}
	if c, ok := cut["chosen"].(map[string]any); !ok || c["shutdown"] != false || c["restart"] != true {
		t.Fatalf("the confirmed choice does not go with the cutover: %v", cut)
	}
	if cut["finalVerify"] != "downtime" || cut["typed"] != "SQL01 to HV01" {
		t.Fatalf("cutover %v", cut)
	}
	q.drain(func() bool { return r.cut == nil })

}

// lastAction is the last post of action: a background read (the Shadow
// Copy inspect) may post after it.
func lastAction(posts []map[string]any, action string) map[string]any {
	for i := len(posts) - 1; i >= 0; i-- {
		if posts[i]["action"] == action {
			return posts[i]
		}
	}
	return nil
}
