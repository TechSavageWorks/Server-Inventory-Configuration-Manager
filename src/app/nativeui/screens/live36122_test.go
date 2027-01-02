package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A cutover that stopped before the shutdown says so everywhere, and does
// not promise that it copies again by itself (rule 611).
func TestAStoppedCutoverIsNamedEverywhere(t *testing.T) {
	why := "The cutover did not go on: a disk of the old VM is larger now."
	v := PlanVMMore{Name: "WEB01", State: "failed", Seeded: true, Error: why, CutoverWhy: why}
	short, next := planTrackWords(v, nil, time.Now())
	if short != "Cutover stopped" || next != "Next: see the reason below, sync now, then cut over again." {
		t.Fatal(short, next)
	}
	if text, tone := RowHint(JobRow{Kind: "plan", State: "failed", StateText: "Cutover stopped", Reason: why}); text != "Cutover stopped" || tone != "bad" {
		t.Fatal(text, tone)
	}
	v.Error = "The copy failed."
	if short, _ = planTrackWords(v, nil, time.Now()); short != "Retrying" {
		t.Fatal("another failure since", short)
	}
	if short, next := planTrackWords(v, &PlanMore{Paused: true}, time.Now()); short != "Paused" || !strings.HasSuffix(next, "Nothing is copied while the plan is paused.") {
		t.Fatal("a paused plan", short, next)
	}
}

// Taking a moved VM out says that the plan forgets its cutover (rule 611).
func TestTakeOutAsks(t *testing.T) {
	withStyle(t, "tick")
	for state, want := range map[string]string{
		"done":  "WEB01 is moved to Hyper-V. Nothing changes on the old or the new VM, but the plan forgets the cutover",
		"ready": "The app stops copying WEB01. The disks copied so far stay where they are",
	} {
		api := &fakeAPI{rows: sampleRows()}
		j := NewJobs(api)
		q := make(uiThread, 32)
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		u.Layout()
		j.takeOut(&PlanMore{ID: "p1", Name: "Wave 1"}, &PlanVMMore{ID: "v1", Name: "WEB01", State: state})
		u.Layout()
		if len(u.Overlays()) == 0 {
			t.Fatal("no question")
		}
		text := ""
		ui.Walk(u.Overlays()[0].Widget, func(w ui.Widget) bool {
			if l, ok := w.(*ui.Label); ok {
				text += l.Text + "\n"
			}
			return true
		})
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "takeout-"+state)
	}
}

// In an 800x600 window the parts don't fit under each other: the page scrolls
// to the end of the details and the count line. A 1366x768 one shows six
// alerts whole, a 1024x768 one shows one line.
func TestReplicateInSmallWindows(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.net.w.Hidden = false
	r.state.Agents[2].Live.Alerts = nil
	for i := 0; i < 6; i++ {
		r.state.Agents[2].Live.Alerts = append(r.state.Agents[2].Live.Alerts, RpAlert{ID: i, Time: "2026-12-21T15:40:00Z", Level: "error", Text: "5 copy rounds in a row failed. The target has no room."})
	}
	r.refresh()
	small := ui.Size{W: 758, H: 466} // the screen's room with a title bar and a taskbar
	u.Resize(small)
	u.Layout()
	if !r.alertBox.low || r.list.Bounds.H < 80 || r.count.Bounds.Bottom() < small.H {
		t.Fatal(r.alertBox.Bounds, r.list.Bounds, r.count.Bounds)
	}
	nativeuitest.Render(t, u, small, "rp-800-top")
	top := r.count.Bounds.Y
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: r.views.Bounds.X + 5, Y: r.views.Bounds.Y + 5}, Wheel: -20})
	if b := r.count.Bounds; b.Y >= top || b.Bottom() > small.H-8 {
		t.Fatal("the end of the page can't be reached", b)
	}
	nativeuitest.Render(t, u, small, "rp-800-end")
	// Opening a job from its alert scrolls the list to its row.
	last := []string{}
	for _, k := range r.keys {
		if p := strings.Split(k, "|"); p[0] == "j" {
			last = p
		}
	}
	r.OpenJob(last[1], last[2])
	if r.list.ScrollTop() == 0 {
		t.Fatal("the opened job's row is not in view")
	}
	for _, w := range []struct {
		s   ui.Size
		low bool
	}{{ui.Size{W: 982, H: 634}, true}, {ui.Size{W: 1324, H: 634}, false}} {
		u.Resize(w.s)
		u.Layout()
		if r.alertBox.low != w.low || r.list.Bounds.H < 90 || r.count.Bounds.Bottom() > w.s.H {
			t.Fatal(w.s, r.alertBox.low, r.list.Bounds, r.pane.Bounds, r.count.Bounds)
		}
		nativeuitest.Render(t, u, w.s, "rp-alerts-"+itoa(int(w.s.W)))
	}
}

// A VM that was cut over and taken out of its plan can't be chosen for
// another move until it is rolled back (rule 611).
func TestAMovedVMCantBeChosenAgain(t *testing.T) {
	const at = "2026-12-29T08:00:00Z"
	rec := func(id, state, when string) (r RBRecord) {
		r.State, r.Plan, r.CutoverAt = state, "Wave 1", when
		r.Source.Kind, r.Source.Server, r.Source.VMID = "vmware", "VC01.example.com", id
		return r
	}
	guid := "0A1B2C3D-0000-1111-2222-333344445555"
	records := []RBRecord{rec("VM-1", "ready", at), rec("vm-2", "done", at),
		rec("vm-3", "done", at), rec("vm-3", "failed", "2026-12-29T09:00:00Z"), rec(guid, "ready", at)}
	const why = "Already cut over by the migration plan Wave 1. To move it again, choose Roll back first."
	for _, x := range []struct{ server, read, id, power, want string }{
		{"vc01.example.com", "2026-12-29T10:00:00Z", "vm-1", "poweredOff", why},
		{"vc01.example.com", "2026-12-29T07:00:00Z", "vm-1", "poweredOn", why},
		{"vc01.example.com", "2026-12-29T10:00:00Z", "vm-1", "poweredOn", ""},
		{"vc02.example.com", "2026-12-29T10:00:00Z", "vm-1", "poweredOff", ""},
		{"hv09.example.com", "2026-12-29T10:00:00Z", guid, "poweredOff", why},
		{"vc01.example.com", "2026-12-29T10:00:00Z", "vm-2", "poweredOff", ""},
		{"vc01.example.com", "2026-12-29T10:00:00Z", "vm-3", "poweredOff", why},
	} {
		if got := movedOnRecord(records, x.server, x.read, x.id, x.power); got != x.want {
			t.Errorf("%+v: %q", x, got)
		}
	}
	m := &vmModel{inv: jv{"server": "vc01.example.com", "collectedAt": "2026-12-29T10:00:00Z"},
		state: jv{"rollback": map[string]any{"records": []any{map[string]any{"state": "ready", "plan": "Wave 1", "cutoverAt": at, "source": map[string]any{"kind": "vmware", "server": "vc01.example.com", "vmId": "vm-1"}}}}}}
	if got := m.movedReason(jv{"id": "vm-1", "powerState": "poweredOff"}); got != why {
		t.Error("Discovery:", got)
	}
	if s := HowText(JobRow{Kind: "vm", State: "cutover"}); s != "Already moved" {
		t.Error(s)
	}
}
