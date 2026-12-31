package screens

import (
	"strings"
	"testing"
	"time"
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
