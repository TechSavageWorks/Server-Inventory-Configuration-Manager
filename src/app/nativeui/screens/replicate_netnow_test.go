package screens

import (
	"strconv"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// netUseJSON answers GET /api/netuse with fictional readings: this
// computer, all targets or one target.
func netUseJSON(path string) string {
	hist := func(in, out float64) string {
		var b strings.Builder
		b.WriteString("[")
		for i := 0; i < 40; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			f := float64(i) / 39
			b.WriteString(`{"at":"2026-12-21T16:0` + "0" + `:00Z","inBits":` + strconv.Itoa(int(in*f)) + `,"outBits":` + strconv.Itoa(int(out*f)) + `}`)
		}
		b.WriteString("]")
		return b.String()
	}
	switch {
	case strings.Contains(path, "scope=targets"):
		return `{"scope":"targets","inBits":603000000,"outBits":7100000,"linkBits":10000000000,"history":` + hist(603e6, 7.1e6) + `,
 "targets":[{"id":"t1","name":"HV01","address":"192.0.2.20:44380","linkBits":10000000000,"inBits":603000000,"outBits":7100000,"percent":6,"reachable":true},
            {"id":"t2","name":"NEWFS01","address":"192.0.2.21:44380","reachable":false,"error":"The target service did not answer."}]}`
	case strings.Contains(path, "target=t1"):
		return `{"scope":"target","targetId":"t1","targetName":"HV01","inBits":603000000,"outBits":7100000,"linkBits":10000000000,"history":` + hist(603e6, 7.1e6) + `,
 "adapters":[{"name":"Ethernet 2","linkBits":10000000000,"inBits":600000000,"outBits":7000000,"percent":6},{"name":"Ethernet","linkBits":1000000000,"inBits":3000000,"outBits":100000,"percent":0}]}`
	}
	return `{"scope":"local","inBits":2100000,"outBits":612000000,"linkBits":1000000000,"history":` + hist(2.1e6, 612e6) + `,
 "adapters":[{"name":"Ethernet0","linkBits":1000000000,"inBits":2000000,"outBits":610000000,"percent":61},{"name":"Ethernet1","linkBits":1000000000,"inBits":100000,"outBits":2000000,"percent":0}]}`
}

// Network now sits at the right end of the toolbar, reads every paired
// target by default, drills into one, and offers all jobs or this computer.
func TestReplicateNetworkNow(t *testing.T) {
	r, _, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	n := r.net
	if n.w.Hidden || n.effScope() != "targets" {
		t.Fatalf("hidden %v scope %q", n.w.Hidden, n.effScope())
	}
	// The ERP job sends 600 Mbit/s: two readings 2 s apart.
	now := r.Now()
	setSent := func(b int64) {
		for i := range r.state.Agents {
			for k := range r.state.Agents[i].Live.Jobs {
				if r.state.Agents[i].Live.Jobs[k].Spec.ID == "j2" {
					r.state.Agents[i].Live.Jobs[k].Status.Disks[0].Sent = b
				}
			}
		}
	}
	n.meters = bwMeters{}
	setSent(1e9)
	n.render()
	r.Now = func() time.Time { return now.Add(2 * time.Second) }
	setSent(1e9 + 150e6)
	go n.load()
	q.drain(func() bool { return n.rpView != nil })
	w := n.w
	if w.ScopeTag != "2 targets" || w.Total != "In 603 Mbit/s · Out 7.1 Mbit/s" || w.Link != "6% of 10.0 Gbit/s" {
		t.Fatalf("pill %q %q %q %s", w.ScopeTag, w.Total, w.Link, n.rpErr)
	}
	if len(w.Targets) != 2 || w.Targets[0].Value != "In 603 Mbit/s · Out 7.1 Mbit/s (6%)" || w.Targets[1].Value != "Not answering" || !w.Targets[1].Warn {
		t.Fatalf("targets %+v", w.Targets)
	}
	if len(w.Rows) != 1 || w.Rows[0].Name != "LEGACY-ERP to HV01 → HV01 · 0 to erp-disk0.vhdx" || w.Rows[0].Rate != "600 Mbit/s (6%)" {
		t.Fatalf("rows %+v", w.Rows)
	}
	if !strings.HasPrefix(w.Note, "Combined NIC throughput across 1 of 2 paired target servers.") || !strings.HasPrefix(w.Scale, "Graph top 800 Mbit/s") {
		t.Fatalf("note %q scale %q", w.Note, w.Scale)
	}
	if got := len(w.Scopes); got != 5 || w.Scopes[0].Text != "All targets (2)" || w.Scopes[3].Group != "Paired target services" {
		t.Fatalf("scopes %+v", w.Scopes)
	}
	u.Layout()
	if w.Bounds.W == 0 || w.Bounds.Right() < r.list.Bounds.Right()-40 {
		t.Fatalf("pill %v list %v", w.Bounds, r.list.Bounds)
	}
	w.Toggle(&u.Ctx)
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-network-now")
	// A target button drills into that target.
	w.OnTarget("t1")
	q.drain(func() bool { return n.rpView != nil && n.rpView.Scope == "target" })
	if w.ScopeTag != "HV01" || !strings.HasPrefix(w.Note, "Adding up 2 network adapters on HV01; the busiest is Ethernet 2.") || len(w.Targets) != 0 {
		t.Fatalf("target %q %q %d", w.ScopeTag, w.Note, len(w.Targets))
	}
	// All active jobs: one series, the active total.
	w.OnScope("jobs")
	q.drain(func() bool { return n.rpKey == "jobs" })
	if w.ScopeTag != "All jobs" || !w.Single || !strings.HasPrefix(w.Total, "Active ") || w.Link != "1 transfer active" {
		t.Fatalf("jobs %q %v %q %q", w.ScopeTag, w.Single, w.Total, w.Link)
	}
	// This computer: its adapters.
	w.OnScope("local")
	q.drain(func() bool { return n.view != nil })
	if w.ScopeTag != "This PC" || w.Total != "In 2.1 Mbit/s · Out 612 Mbit/s" || w.Link != "61% of 1.0 Gbit/s" || w.Note != "Adding up 2 network adapters; the busiest is Ethernet0." {
		t.Fatalf("local %q %q %q %q", w.ScopeTag, w.Total, w.Link, w.Note)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-network-now-local")
	u.Overlays()[0].Dismiss()
	r.Stop()
}

func TestBwFormat(t *testing.T) {
	for _, c := range []struct {
		n    float64
		want string
	}{{0, "0 bit/s"}, {999, "999 bit/s"}, {54600, "54.6 Kbit/s"}, {603e6, "603 Mbit/s"}, {1e10, "10.0 Gbit/s"}} {
		if got := bwBits(c.n); got != c.want {
			t.Errorf("bwBits(%v) = %q", c.n, got)
		}
	}
	for _, c := range [][2]float64{{0.4, 1}, {1.2, 1.5}, {603, 800}, {612, 800}, {2.6, 3}, {9.1, 10}} {
		if got := bwNiceTop(c[0]); got != c[1] {
			t.Errorf("bwNiceTop(%v) = %v", c[0], got)
		}
	}
}

func findCards(w ui.Widget) *DriveCards {
	if c, ok := w.(*DriveCards); ok {
		return c
	}
	for _, k := range w.Base().Children {
		if c := findCards(k); c != nil {
			return c
		}
	}
	return nil
}

// A drive card opens the Drive Inspector on that drive; Sync disk now runs
// a round of the job, and the inspector takes each new read.
func TestReplicateDriveInspector(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.list.Selected = "j|a1|j1"
	r.showPane()
	u.Layout()
	cards := findCards(r.body)
	if cards == nil || cards.OnPick == nil || len(cards.Items) != 1 {
		t.Fatalf("cards %+v", cards)
	}
	cards.OnPick(cards.Items[0].Key)
	n := r.insp
	if n == nil || !strings.Contains(n.d.Title, "Drive Inspector") || n.server != "SQL01" {
		t.Fatalf("inspector %+v", n)
	}
	if n.primary.Text != "List services to stop…" || n.retry.Disabled {
		t.Fatalf("buttons %q %v", n.primary.Text, n.retry.Disabled)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-drive-inspector")
	n.retry.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted(); len(p) == 0 || p[len(p)-1]["action"] != "sync" || p[len(p)-1]["id"] != "j1" {
		t.Fatalf("posted %v", p)
	}
	q.drain(func() bool { return !r.busy })
	if r.insp != n {
		t.Fatal("a read closed the inspector")
	}
	u.Overlays()[0].Dismiss()
	if r.insp != nil {
		t.Fatal("still open")
	}
}

// Application recovery tests: the history, Record starting state, the
// owner's report a group a step, the comparison and the save.
func TestReplicateRecoveryTrial(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	for i := range r.state.Agents {
		for k := range r.state.Agents[i].Live.Jobs {
			if j := &r.state.Agents[i].Live.Jobs[k]; j.Spec.ID == "j3" {
				j.Spec.FilesOnly = true
			}
		}
	}
	r.list.Selected = "j|a3|j3"
	r.showPane()
	var task *ui.Task
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			if tk.Text == "Application recovery tests…" {
				task = tk
			}
		}
	}
	if task == nil {
		t.Fatal("no Application recovery tests task")
	}
	v := r.openTrial("a3", "j3")
	q.drain(func() bool { return v.history != nil })
	if v.target != "t1" || v.history.Pending != nil || len(v.buttons) != 1 || v.buttons[0].Text != "Record starting state" {
		t.Fatalf("start %q %+v", v.target, v.buttons)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-recovery-test")
	v.buttons[0].OnClick()
	q.drain(func() bool { return v.history.Pending != nil })
	if len(v.groups) != 2 || v.buttons[len(v.buttons)-1].Text != "Next" {
		t.Fatalf("groups %d buttons %+v", len(v.groups), v.buttons)
	}
	// Next needs the owner and the reference.
	v.buttons[len(v.buttons)-1].OnClick()
	if v.step != 0 || v.note.Tone != ui.ToneBad {
		t.Fatalf("step %d note %q", v.step, v.note.Text)
	}
	v.values["owner"], v.values["reference"], v.dirty = "App owner", "CHG-1002", true
	v.buttons[len(v.buttons)-1].OnClick()
	if v.step != 1 || v.buttons[len(v.buttons)-1].Text != "Compare report" {
		t.Fatalf("step %d", v.step)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-recovery-test-report")
	v.values["coord"] = "writer"
	v.buttons[len(v.buttons)-1].OnClick()
	q.drain(func() bool { return v.preview != nil })
	if v.buttons[len(v.buttons)-1].Text != "Save for review" {
		t.Fatalf("review %+v", v.buttons)
	}
	p := api.posted()
	last := p[len(p)-1]
	vals, _ := last["values"].(map[string]any)
	if last["action"] != "preview" || last["id"] != "r1" || vals["coord"] != "writer" || last["sequence"] != float64(4) {
		t.Fatalf("preview body %v", last)
	}
	// Closing with unsaved fields asks first.
	v.d.OnClose()
	if v.closed {
		t.Fatal("closed with unsaved fields")
	}
	v.buttons[len(v.buttons)-1].OnClick()
	q.drain(func() bool { return v.history.Pending == nil })
	if p := api.posted(); p[len(p)-1]["action"] != "finish" || p[len(p)-1]["digest"] != "d1" || v.note.Text != "Result saved in this console’s job history." {
		t.Fatalf("finish %v %q", p[len(p)-1], v.note.Text)
	}
}

// Test failover on the target platform: the job's running test in the
// pane with End test…, and the window that starts one.
func TestReplicateTargetTest(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	for i := range r.state.Agents {
		for k := range r.state.Agents[i].Live.Jobs {
			if j := &r.state.Agents[i].Live.Jobs[k]; j.Spec.ID == "j1" {
				j.Spec.Disks[0].Target = "disk-0"
			}
		}
	}
	r.list.Selected = "j|a1|j1"
	r.showPane()
	q.drain(func() bool { return r.tt != nil })
	end := findButton(r.body, "End test…")
	if end == nil {
		t.Fatal("no End test… in the pane")
	}
	var task *ui.Task
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			if tk.Text == "Test failover…" {
				task = tk
			}
		}
	}
	if task == nil {
		t.Fatal("no Test failover task")
	}
	task.OnClick()
	w := r.ttWin
	if w == nil || !w.connBox.Hidden || w.name.Value != "SQL01 to HV01-TEST" || !w.start.Disabled {
		t.Fatalf("window %+v", w)
	}
	w.tick.Checked = true
	w.sync()
	if w.start.Disabled {
		t.Fatal("Start stays off after the tick box")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-target-test")
	w.start.OnClick()
	u.Layout()
	var ok *ui.Button
	for _, o := range u.Overlays() {
		if b := findButton(o.Widget, "Start test"); b != nil {
			ok = b
		}
	}
	ok.OnClick()
	q.drain(func() bool {
		p := api.posted()
		return len(p) > 0 && p[len(p)-1]["action"] == "start"
	})
	p := api.posted()
	if last := p[len(p)-1]; last["confirm"] != "SQL01 to HV01-TEST" || last["sourceVM"] != "SQL01 to HV01" || last["agent"] != "a1" {
		t.Fatalf("start %v", last)
	}
	q.drain(func() bool { return r.ttWin == nil })
	// End test: the tick box sends the name and the reviewed identity.
	r.ttEnd(r.tt.Tests[0])
	u.Layout()
	o := u.Overlays()[len(u.Overlays())-1]
	run := findButton(o.Widget, "End test")
	var tick *ui.ConfirmTick
	var find func(ui.Widget)
	find = func(w ui.Widget) {
		if c, ok := w.(*ui.ConfirmTick); ok {
			tick = c
		}
		for _, k := range w.Base().Children {
			find(k)
		}
	}
	find(o.Widget)
	tick.Checked = true
	tick.OnChange(true)
	run.OnClick()
	q.drain(func() bool {
		p := api.posted()
		return len(p) > 0 && p[len(p)-1]["action"] == "end"
	})
	p = api.posted()
	last := p[len(p)-1]
	rev, _ := last["reviewed"].(map[string]any)
	if last["confirm"] != "SQL01-TEST" || last["id"] != "tt1" || rev["vmID"] != "vm-200" {
		t.Fatalf("end %v", last)
	}
}
