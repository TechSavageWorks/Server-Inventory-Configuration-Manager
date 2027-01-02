package screens

import (
	"testing"
)

// Rule 544: every list of hours follows the clock chosen in Settings, also
// one that is open already.
func TestHoursFollowTheClock(t *testing.T) {
	was, h24 := Clock24, false
	Clock24 = func() bool { return h24 }
	defer func() { Clock24 = was }()
	s := hourSelect(24, 18)
	for _, c := range []struct {
		h24          bool
		start, close string
	}{{false, "12:00 AM", "Midnight"}, {true, "00:00", "24:00"}, {false, "12:00 AM", "Midnight"}} {
		h24 = c.h24
		if a, b := s.TextOf("0"), s.TextOf("24"); a != c.start || b != c.close {
			t.Fatal(c, a, b)
		}
		want := map[bool]string{false: "from 8:00 AM to 6:00 PM", true: "from 08:00 to 18:00"}[h24]
		if got := PlanThrottleText(&PlanThrottle{BusinessMbps: 100, BusinessStart: 8, BusinessEnd: 18}); got != "100 Mbps "+want+" on business days, no limit otherwise" {
			t.Fatal(got)
		}
	}
	if len(s.Options) != 25 || s.Value != "18" {
		t.Fatal(len(s.Options), s.Value)
	}
}

// Rule 544: the Plan box names the plan that is being written.
func TestThePlanBoxNamesThePlanBeingWritten(t *testing.T) {
	s := &PlanSettings{pick: &PlanPick{Name: "Wave 1", State: "Copying", Badge: "1/4"}}
	s.nameWritten()
	if s.pick.Name != "Wave 1" || s.pick.Badge != "1/4" {
		t.Fatal(s.pick)
	}
	s.form = &PlanForm{edit: &PlanFormPlan{Name: "Wave 2"}}
	s.nameWritten()
	if s.pick.Name != "Wave 2" || s.pick.State != "" || s.pick.Badge != "" {
		t.Fatal(s.pick)
	}
	s.form = &PlanForm{}
	if s.nameWritten(); s.pick.Name != "New plan" {
		t.Fatal(s.pick)
	}
}
