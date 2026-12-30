package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An old VM that was started is only called back when its system answers
// (rule 643; lab fault 264, 2026-12-29).
func TestRollBackSaysWhetherTheOldVMAnswers(t *testing.T) {
	run := func(read func(minute float64) (string, error)) []string {
		now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
		began := now
		var said []string
		rbWatch(func() (string, error) { return read(now.Sub(began).Minutes()) }, func(d time.Duration) { now = now.Add(d) },
			func() time.Time { return now }, func(a string) bool { said = append(said, a); return true })
		return said
	}
	for name, c := range map[string]struct {
		read func(float64) (string, error)
		want string
	}{
		"answers": {func(m float64) (string, error) {
			return map[bool]string{true: rbAnswerYes, false: rbAnswerNo}[m >= 2], nil
		}, "yes"},
		"never": {func(float64) (string, error) { return rbAnswerNo, nil }, "no"},
		"late": {func(m float64) (string, error) {
			return map[bool]string{true: rbAnswerYes, false: rbAnswerNo}[m >= 25], nil
		}, "no,yes"},
		"off":         {func(float64) (string, error) { return rbAnswerOff, nil }, "off"},
		"can't tell":  {func(float64) (string, error) { return rbAnswerUnknown, nil }, ""},
		"unreachable": {func(float64) (string, error) { return "", errors.New("no answer") }, ""},
		"off at first": {func(m float64) (string, error) {
			return map[bool]string{true: rbAnswerYes, false: rbAnswerOff}[m >= 1], nil
		}, "yes"},
	} {
		got := run(c.read)
		if strings.Join(got, ",") != c.want || (c.want == "" && len(got) != 1) {
			t.Errorf("%s: said %q", name, got)
		}
	}
	for _, c := range []struct{ power, heartbeat, want string }{
		{"poweredOn", "ok", rbAnswerYes}, {"poweredOn", "degraded", rbAnswerYes}, {"poweredOn", "noContact", rbAnswerNo}, {"poweredOn", "lostCommunication", rbAnswerNo},
		{"poweredOn", "disabled", rbAnswerUnknown}, {"poweredOn", "", rbAnswerUnknown}, {"poweredOff", "", rbAnswerOff},
	} {
		if got := rbAnswerOf(c.power, c.heartbeat); got != c.want {
			t.Errorf("%s %q: %q", c.power, c.heartbeat, got)
		}
	}
	base := "app01 is rolled back: the new VM is off and disconnected, and " + rbOldStarted + " More."
	for answer, want := range map[string]string{
		rbAnswerStarting: "the old VM is starting", rbAnswerYes: "the old VM runs again", rbAnswerNo: "the old VM was started, but its system has not answered yet",
		rbAnswerOff: "the old VM was started, but it is off now", rbAnswerUnknown: "the old VM was started",
	} {
		message := rbAnswerMessage(rbAnswerMessage(base, rbAnswerStarting), answer)
		if got := rbOldVMNow(message); got != want || !strings.HasSuffix(message, " More.") {
			t.Errorf("%q: %q from %q", answer, got, message)
		}
	}
	// A roll back that was run again keeps its own words, and closing the
	// application during the check leaves no "is being checked" behind.
	finished := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	rec := rbRecord{ID: "r1", State: rbStateDone, Finished: finished, Message: rbAnswerMessage(base, rbAnswerStarting), Source: rbSource{Kind: "hyperv", Name: "app01"}}
	newer := rec
	newer.Finished = finished.Add(time.Hour)
	if rbSetAnswer(&newer, &rec, rbAnswerNo) == nil || newer.Message != rec.Message {
		t.Error("an older check changed a newer roll back")
	}
	store := &rbStore{path: filepath.Join(t.TempDir(), "rollbacks.json")}
	if err := store.save([]rbRecord{rec}); err != nil {
		t.Fatal(err)
	}
	store.RecoverInterrupted()
	list, _ := store.List()
	if len(list) != 1 || list[0].State != rbStateDone || !strings.Contains(list[0].Message, rbOldStarted) {
		t.Errorf("after a restart: %+v", list)
	}
}

// The plan's row takes the newer words.
func TestRollBackAnswerReachesThePlan(t *testing.T) {
	r := &mbRunner{path: filepath.Join(t.TempDir(), "plans.json"), now: time.Now}
	vm := &mbVM{Name: "app01", RolledBack: &mbRollback{NewID: "ID-1", Message: rbOldStarting}}
	r.plans = []*mbPlan{{Name: "Wave 1", VMs: []*mbVM{vm}}}
	r.SetRollbackMessage("wave 1", "id-1", rbOldSilent)
	if !strings.Contains(mbRollbackText(vm.RolledBack), "has not answered yet") {
		t.Error(mbRollbackText(vm.RolledBack))
	}
}

// A repair log from before the cutover is the old server's (lab fault 265).
func TestOldRepairLogIsNotTheCause(t *testing.T) {
	cut := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	for at, want := range map[string]string{"2026-12-01T03:20:00Z": "srt-old", "2026-12-02T03:20:00Z": "srt-cause", "2026-12-02T02:58:00Z": "srt-cause"} {
		d := &mbDiag{Facts: &mbDiagFacts{Found: true, State: "Off", Disk: &mbDiagDisk{Windows: true, SrtTrail: &mbDiagFile{Time: at}, SrtCauses: []string{"A file is corrupt."}}}}
		mbDiagJudge(&mbPlan{}, &mbVM{Name: "app01", State: mbDone, CutOver: cut}, d)
		f := mbDiagFinds(d, want)
		if f == nil || (want == "srt-old" && (f.Level != "info" || mbDiagFinds(d, "srt-cause") != nil || !strings.Contains(f.Evidence, "A file is corrupt."))) {
			t.Errorf("%s: %+v", at, d.Findings)
		}
	}
	if !strings.HasPrefix(guestOfflineLogWhen("2026-12-01T03:20:00.0000000Z"), "of ") || guestOfflineLogWhen("") != "(its date is not known)" {
		t.Error("the date of the log is not said")
	}
}
