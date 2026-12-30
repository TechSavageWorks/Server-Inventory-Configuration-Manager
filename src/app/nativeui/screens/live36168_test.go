package screens

import "testing"

// Pausing a job that is behind leaves its In sync step amber; a test failover
// and a fresh copy keep theirs green (live 3.6.168, fault 332).
func TestPausedJobKeepsItsAmberStep(t *testing.T) {
	for _, c := range []struct {
		state string
		age   int64
		want  string
	}{{"idle", 1380, trkWarn}, {"paused", 1380, trkWarn}, {"paused", 60, trkDone}, {"held", 1380, trkDone}} {
		j := RpJob{Spec: RpSpec{ID: "j1", RPOMinutes: 15}, RPOSeconds: c.age}
		j.Status.State, j.Status.Rounds, j.Status.RecoveryPoint = c.state, 3, "2026-12-30T17:00:00Z"
		if s, _ := rpJobTrack(j, false); s[1] != c.want {
			t.Errorf("%s, %d s old: %s", c.state, c.age, s[1])
		}
		if c.state == "paused" && (rpBehind(j) || rpTone(j) != "") {
			t.Errorf("the chip of a paused job: %q", rpTone(j))
		}
	}
}
