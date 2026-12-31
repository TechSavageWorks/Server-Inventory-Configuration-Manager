package screens

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Late and paused copies are named (rule 682).
func TestLateAndPausedCopiesAreNamed(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	v := PlanVMMore{Name: "APP01", State: "ready", Seeded: true, Late: true, LastSync: "2026-12-31T09:00:00Z"}
	p := &PlanMore{}
	is := func(short, next string) {
		t.Helper()
		if s, n := planTrackWords(v, p, now); s != short || n != next {
			t.Fatalf("got %q, %q", s, n)
		}
	}
	old := "Its newest copy is " + mpDuration(3*3600) + " old. "
	is("Behind", old+"Next: sync now, then test it and cut over.")
	v.TestedAt = "2026-12-31T08:00:00Z"
	is("Behind", old+"Next: sync now, then cut over.")
	if st := planTrackStates(&v, p, nil); st[1] != trkWarn {
		t.Fatal(st)
	}
	p.Paused = true
	is("Behind", old+"Nothing is copied while the plan is paused. Next: Resume.")
	p.Paused, v.CutoverAt = false, "2027-01-01T09:00:00Z"
	if s, _ := planTrackWords(v, p, now); !strings.HasPrefix(s, "Cutover ") {
		t.Fatal(s)
	}
	if st := planTrackStates(&v, p, nil); st[1] != trkWarn {
		t.Fatal(st)
	}
	v = PlanVMMore{Name: "APP01", State: "failed", Seeded: true, Paused: true, Error: "The cutover did not start: no room."}
	if v.refused() {
		is("Cutover did not start", "Next: see the reason below, then cut over again. Nothing is copied while this VM is paused.")
	} else {
		t.Fatal("not a refused cutover")
	}
	v = PlanVMMore{State: "failed", Placement: &Placement{}}
	if h, _, _ := PlanRowHint(v, p, nil, now); h != "No host has room" {
		t.Fatal(h)
	}
	p.Paused = true
	if h, _, _ := PlanRowHint(v, p, nil, now); h != "No host has room, paused" {
		t.Fatal(h)
	}
	if h, tone := RowHint(JobRow{Kind: "plan", State: "failed", Placement: &Placement{}, Paused: true}); h != "No host has room, paused" || tone != "bad" {
		t.Fatal(h, tone)
	}
	if st := (&Jobs{}).rowTrackStates(JobRow{State: "behind"}); st[1] != trkWarn {
		t.Fatal(st)
	}
}

func TestReadyToCutOverNamesWhatIsPaused(t *testing.T) {
	vms := []PlanVM{{Name: "APP01", State: "ready", Paused: true}, {Name: "DB01", State: "ready"}, {Name: "WEB01", State: "done", Paused: true}}
	find := func(p Plan) string {
		for _, c := range GoChecks(p, vms, time.Now()) {
			if strings.Contains(c.Text, "until you press Resume") {
				return c.Kind + " " + c.Text
			}
		}
		return ""
	}
	if s := find(Plan{}); s != "warn 1 VM paused: APP01. Nothing is copied and no scheduled cutover starts until you press Resume." {
		t.Fatal(s)
	}
	if s := find(Plan{Paused: true}); s != "warn The plan is paused. Nothing is copied and no scheduled cutover starts until you press Resume." {
		t.Fatal(s)
	}
}

// After Remove no other target is picked, so a second click at the same
// place can't take the next one off too (lab, point 369).
func TestRemovingATargetPicksNoOther(t *testing.T) {
	r, _ := rpLocalScreen(t)
	r.setView("targets")
	two := r.state.Targets[0]
	two.ID, two.Name = "t2", "HV02"
	r.state.Targets = append(r.state.Targets, two)
	r.refresh()
	r.list.Selected = "t|t1"
	r.takenOff = "t1"
	r.refresh() // while the request runs the row is still there
	r.note = "The target was taken off the list."
	r.state.Targets = r.state.Targets[1:]
	r.refresh()
	r.refresh()
	if r.list.Selected != "" || len(r.tasks.Danger) != 0 {
		t.Fatalf("picked %q after the removal", r.list.Selected)
	}
	r.list.Selected = "t|t2"
	r.refresh()
	if r.takenOff != "" || len(r.tasks.Danger) != 1 {
		t.Fatal("a row the user picks shows as before")
	}
}

type testRefusingAPI struct{ fakeAPI }

const testRefused = "Test failovers from replication copies run on the Hyper-V host that receives them; this computer has no Hyper-V role or module. Run this on that host, or use Start VMs from copies there."

func (a *testRefusingAPI) Post(context.Context, string, any, any) error {
	return errors.New(testRefused)
}

// A form shows the whole reason for a refusal, also its end, which says what
// to do (migration lab).
func TestAFormShowsTheWholeRefusal(t *testing.T) {
	withStyle(t, "none")
	api := &testRefusingAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	j.openTest(&u.Ctx, "test", sampleRows()[:1])
	u.Layout()
	form := u.Overlays()[0].Widget
	findButton(form, "Start test VMs").OnClick()
	q.drain(func() bool { return strings.Contains(textOf(form), testRefused) })
	u.Layout()
	if svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}); !strings.Contains(svg, "copies there.") {
		t.Fatal("the end of the refusal is cut off")
	}
}
