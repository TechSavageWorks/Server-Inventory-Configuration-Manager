package screens

import "testing"

// Started is not back: the roll back's own words say what the old VM does,
// and one that does not run says what to do (rule 643).
func TestOldVMAfterRollBack(t *testing.T) {
	head := "APP01 is rolled back: the new VM is off and disconnected, and "
	for m, want := range map[string]string{
		"the old one was started.": "the old VM was started",
		"the old one is starting. Whether its system answers is being checked.": "the old VM is starting",
		"the old one is back: its system answers.":                              "the old VM runs again",
		"the old one was started, but its system has not answered yet. Open its console on its host and see what it shows: it may still start, or stand at a repair screen.": "the old VM was started, but its system has not answered yet",
		"the old one was started, but it is off now. Start it on its host, and look at its console.":                                                                         "the old VM was started, but it is off now",
	} {
		if got := rbOldNow(head + m); got != want {
			t.Errorf("%s: %q", m, got)
		}
	}
	silent := head + "the old one was started, but its system has not answered yet."
	if rbOldBad(silent) == "" || rbOldBad(head+"the old one was started, but it is off now.") == "" || rbOldBad(head+"the old one was started.") != "" {
		t.Error(rbOldBad(silent))
	}
}
