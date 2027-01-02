package screens

import (
	"strings"
	"testing"
	"time"
)

// "starts within a few seconds" goes once the round runs, or after a minute
// (rule 705).
func TestTheLineOfAStartingRoundGoes(t *testing.T) {
	rpMotionOff(t)
	r, _, _, _ := newRpTest(t)
	st := &r.state.Agents[0].Live.Jobs[0].Status
	r.list.Selected = "j|a1|j1"
	said := rpActionDone["sync"]
	show := func(state string) string {
		st.State = state
		r.showPane()
		return r.note
	}
	r.note = said
	if show("idle") != said || !strings.Contains(textOf(r.body), said) {
		t.Fatal("the line went before the round began")
	}
	if got := show("syncing"); got != "" || strings.Contains(textOf(r.body), said) {
		t.Fatal("the line stays while the round runs", got)
	}
	r.note = said
	if got := show("held"); got != "" {
		t.Fatal("the line stays while a test VM holds the copies", got) // rule 707
	}
	r.note = said
	show("idle")
	r.soonAt = r.soonAt.Add(-61 * time.Second)
	if got := show("idle"); got != "" {
		t.Fatal("the line stays after a minute", got)
	}
	r.note = "Alerts cleared."
	if show("syncing") != "Alerts cleared." {
		t.Fatal("another line went")
	}
}

func TestOneMinuteIsNotMinutes(t *testing.T) {
	for sec, want := range map[float64]string{1: "1 second", 0: "0 seconds", 91: "2 minutes", 60: "60 seconds", 180: "3 minutes"} {
		if got := rpAge(sec); got != want {
			t.Error(got, want)
		}
	}
}
