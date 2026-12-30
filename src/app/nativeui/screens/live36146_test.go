package screens

import (
	"testing"
	"time"
)

// A row says what the old VM does after its roll back (rule 645).
func TestRolledBackRowSaysHowTheOldVMIs(t *testing.T) {
	head := "APP01 is rolled back: the new VM is off and disconnected, and "
	for m, want := range map[string][2]string{
		"the old one is starting. Whether its system answers is being checked.": {"Rolled back, old VM is starting", "warn"},
		"the old one was started, but its system has not answered yet.":         {"Rolled back, old VM doesn't answer", "bad"},
		"the old one was started, but it is off now.":                           {"Rolled back, old VM is off", "bad"},
		"the old one is back: its system answers.":                              {"Rolled back", "warn"},
	} {
		rb := &PlanRollback{At: "2026-12-30T06:00:00Z", Message: head + m}
		text, tone := RowHint(JobRow{Kind: "plan", State: "rolledback", StateText: "Rolled back", RolledBack: rb})
		if text != want[0] || tone != want[1] {
			t.Errorf("%s: %q %q", m, text, tone)
		}
		v := PlanVMMore{Name: "APP01", State: "done", RolledBack: rb}
		if text, tone, _ := PlanRowHint(v, &PlanMore{}, nil, time.Now()); text != want[0] || tone != want[1] {
			t.Errorf("plan row, %s: %q %q", m, text, tone)
		}
	}
	if s := rbOldNow(head + "the old one was started; its heartbeat service is off."); s != "the old VM was started; its heartbeat service is off, so its system can't be checked" {
		t.Error(s)
	}
}
