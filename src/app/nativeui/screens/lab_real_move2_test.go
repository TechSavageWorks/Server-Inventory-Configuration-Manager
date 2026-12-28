package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Change… on a job that copies its drives as files ticks those drives, also
// when the drive plan arrives after the disk list; a change the person made
// is never undone by it.
func TestChangeTicksFileDrives(t *testing.T) {
	r, _, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	r.state.Local = json.RawMessage(`{"computer":"TGT01","addresses":["10.47.0.20"]}`)
	_, j, _ := r.job("a1", "j1")
	j.Spec.Receiver = RpReceiver{Address: "10.47.0.20:44380"}
	j.Spec.Disks = nil
	e := r.openEditor("a1", &j)
	if !e.useLocal {
		t.Fatal("a job to this computer opens as another server")
	}
	q.drain(func() bool { return e.disks != nil })
	e.fv.at[""] = &VSState{}
	e.renderDisks()
	if e.picks["1"].On {
		t.Fatal("ticked without a drive plan")
	}
	e.fv.at[""] = &VSState{Plan: &VSPlan{Job: "j1", Agent: "a1", Source: "SQL01"}}
	e.renderDisks()
	if p := e.picks["1"]; !p.On || p.How != "files" {
		t.Fatalf("the plan's drive: %+v", p)
	}
	e.picks["1"].On, e.touched = false, true
	e.renderDisks()
	if e.picks["1"].On {
		t.Fatal("the person's own change is undone")
	}
}

// The strip over a job's drives shows its texts whole, as the page does: on
// the right of the usable copy while they fit on one line, otherwise under it
// from the left, and a long one wraps.
func TestMetaStripWraps(t *testing.T) {
	long := "Legacy agent estimate age: 25.9 days. Over the 15-minute limit. Verified recovery age: unknown. Last known copy only. Refresh the source and target."
	badge := ui.Text("Usable copy from 2026-12-02 2:17 AM", 11, ui.WeightNormal, ui.ToneText)
	m := &MetaStrip{Left: badge, Pairs: [][2]string{{"Rounds", "50"}, {"Copy status", long}, {"Last round", "0 bytes"}, {"Readiness", "Cutover blocked"}}}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	for _, w := range []float64{2000, 1000, 720, 300} {
		left, pairs, h := m.place(&u.Ctx, w)
		said, below := "", 0.0
		for i, p := range pairs {
			if p.at.X < -0.01 || p.at.X+p.at.W > w+0.01 || p.at.Y+p.at.H > h {
				t.Errorf("%v: %+v is outside", w, p)
			}
			if i == 1 {
				said = strings.Join(p.lines, " ")
			}
			for _, line := range p.lines {
				if _, vf := m.fonts(&u.Ctx); u.Ctx.Measure(vf, line).W > w {
					t.Errorf("%v: %q is cut off", w, line)
				}
			}
			below = p.at.Y
		}
		if said != long {
			t.Errorf("%v: %q", w, said)
		}
		if one := w == 2000; one != (below < left.H) || one != (pairs[0].at.X > left.W) || !one && pairs[0].at.X != 0 {
			t.Errorf("%v: the texts stand at %+v beside %+v", w, pairs[0].at, left)
		}
		if w == 720 && len(pairs[1].lines) != 2 {
			t.Errorf("lines %q", pairs[1].lines)
		}
	}
}

// The Last copy cell says how far a copy was verified, as the page does.
func TestLastCopyHint(t *testing.T) {
	for want, rc := range map[string]*RpRecovery{
		"":                     nil,
		"Check clocks":         {ClockError: true, Stale: true},
		"Last known":           {Stale: true, VerifiedAgeSeconds: -1},
		"Verification unknown": {VerifiedAgeSeconds: -1},
	} {
		if got, _ := lastHint(JobRow{Recovery: rc}); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got, _ := lastHint(JobRow{Recovery: &RpRecovery{VerifiedAgeSeconds: 120, VerifiedCurrent: true}}); !strings.HasPrefix(got, "Verified ") {
		t.Error(got)
	}
	if got, _ := lastHint(JobRow{Recovery: &RpRecovery{VerifiedAgeSeconds: 120}}); !strings.HasPrefix(got, "Last verified ") {
		t.Error(got)
	}
	if got, _ := lastHint(JobRow{State: "cutover", Recovery: &RpRecovery{Stale: true}}); got != "" {
		t.Error(got)
	}
}

// Continuing a stopped cutover shows its steps in the Cut over window.
func TestStoppedStepsInCutForm(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	r.state.Agents[0].Live.Jobs[0].Spec.Receiver = RpReceiver{}
	r.vs = &VSState{Plan: &VSPlan{Job: "j1", Agent: "a1", Source: "SQL01"}}
	r.openCutForm("a1", "j1")
	if !r.cut.steps.Hidden {
		t.Fatal("steps show before any cutover")
	}
	r.cut.closeFn()
	r.vs.Cutover = &LcView{Job: "j1", Agent: "a1", Error: "The network dropped."}
	r.openCutForm("a1", "j1")
	if r.cut.steps.Hidden || len(r.cut.steps.Children) == 0 {
		t.Fatal("the stopped cutover's steps are missing")
	}
	r.cut.closeFn()
}

// Both answers to "Which computer is this?" show at every window size; at a
// large one the second card was cut off.
func TestDiskRoleCardsAtEverySize(t *testing.T) {
	d := NewDiskCopy(&rpAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	for _, s := range []ui.Size{{W: 800, H: 600}, {W: 1024, H: 768}, {W: 1366, H: 768}, {W: 1920, H: 1080}, {W: 2560, H: 1392}, {W: 3840, H: 2160}} {
		u.Resize(s)
		u.Layout()
		g := d.roleGrid
		if m := g.Measure(&u.Ctx, ui.Size{W: g.Bounds.W}); m.H > g.Bounds.H+1 {
			t.Errorf("%v: cards need %.0f, have %.0f", s, m.H, g.Bounds.H)
		}
	}
}
