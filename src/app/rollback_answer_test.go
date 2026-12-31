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
		rbWatch(began, func() (string, error) { return read(now.Sub(began).Minutes()) }, func(d time.Duration) { now = now.Add(d) },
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
		"heartbeat service off": {func(m float64) (string, error) {
			return map[bool]string{true: rbAnswerYes, false: rbAnswerMute}[m >= 5], nil
		}, "mute,yes"},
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
		{"poweredOn", "disabled", rbAnswerMute}, {"poweredOn", "", rbAnswerUnknown}, {"poweredOff", "", rbAnswerOff},
	} {
		if got := rbAnswerOf(c.power, c.heartbeat); got != c.want {
			t.Errorf("%s %q: %q", c.power, c.heartbeat, got)
		}
	}
	base := "app01 is rolled back: the new VM is off and disconnected, and " + rbOldStarted + " More."
	for answer, want := range map[string]string{
		rbAnswerStarting: "the old VM is starting", rbAnswerYes: "the old VM runs again", rbAnswerNo: "the old VM was started, but its system has not answered yet",
		rbAnswerOff: "the old VM was started, but it is off now", rbAnswerUnknown: "the old VM was started",
		rbAnswerMute: "the old VM was started, but the application can't tell whether its system answers",
	} {
		message := rbAnswerMessage(rbAnswerMessage(base, rbAnswerStarting), answer)
		if got := rbOldVMNow(message); got != want || !strings.HasSuffix(message, " More.") {
			t.Errorf("%q: %q from %q", answer, got, message)
		}
	}
	// The time counts from the old VM's start, not from the end.
	up := time.Date(2026, 12, 30, 3, 50, 0, 0, time.UTC)
	if got := rbAnswerSince(rbRecord{Finished: up.Add(time.Hour), Steps: []rbStep{{Key: "start", State: rbStepOK, At: up}}}); !got.Equal(up) {
		t.Error(got)
	}
	// A roll back that was run again keeps its own words.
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
	if open := store.RecoverInterrupted(); len(open) != 1 || open[0].ID != "r1" {
		t.Errorf("after a restart the check must go on: %+v", open)
	}
	if _, err := store.Update("r1", func(r *rbRecord) error { return rbSetAnswer(r, &rec, rbAnswerNo) }); err != nil {
		t.Fatal(err)
	}
	// An old VM that did not answer is read again after a start, for two weeks
	// and only for the last cutover of that VM (rule 661).
	open := func(now time.Time, records ...rbRecord) int {
		t.Helper()
		for i := range records {
			records[i].Finished = now
		}
		if err := store.save(records); err != nil {
			t.Fatal(err)
		}
		return len(store.RecoverInterrupted())
	}
	silent, good := rec, rec
	silent.Message, good.Message = rbAnswerMessage(rec.Message, rbAnswerNo), rbAnswerMessage(rec.Message, rbAnswerYes)
	off := rec
	off.Message = rbAnswerMessage(rec.Message, rbAnswerOff)
	again := rbRecord{ID: "r2", State: rbStateReady, Source: rec.Source}
	if n := open(time.Now(), silent); n != 1 {
		t.Error("an old VM that did not answer is not read again")
	}
	if n := open(time.Now(), off); n != 1 {
		t.Error("an old VM that was off is not read again")
	}
	if open(time.Now(), good) != 0 || open(time.Now().Add(-rbAnswerAgain-time.Hour), silent) != 0 || open(time.Now(), again, silent) != 0 {
		t.Error("read again without need")
	}
}

// Lab fault 273: the application was closed 2.5 minutes after the old VM was
// started, and said "is starting" for good.
func TestRollBackCheckGoesOnAfterARestart(t *testing.T) {
	run := func(ago time.Duration, read func(minute float64) (string, error)) (string, float64) {
		began := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
		now, said := began, []string{}
		rbWatch(began.Add(-ago), func() (string, error) { return read(now.Sub(began).Minutes()) }, func(d time.Duration) { now = now.Add(d) },
			func() time.Time { return now }, func(a string) bool { said = append(said, a); return true })
		return strings.Join(said, ","), now.Sub(began).Minutes()
	}
	silent := func(float64) (string, error) { return rbAnswerNo, nil }
	if said, took := run(20*time.Minute, silent); said != "no" || took != 40 {
		t.Errorf("20 minutes later: %q after %v", said, took)
	}
	if said, took := run(9*time.Hour, silent); said != "no" || took != 0 {
		t.Errorf("the next morning: %q after %v", said, took)
	}
	if said, _ := run(9*time.Hour, func(m float64) (string, error) {
		if m < 1 {
			return "", errors.New("not signed in yet")
		}
		return rbAnswerYes, nil
	}); said != "yes" {
		t.Errorf("a host that answers a minute later: %q", said)
	}
	if said, took := run(9*time.Hour, func(float64) (string, error) { return "", errors.New("no answer") }); said != rbAnswerUnknown || took != 2 {
		t.Errorf("a host that can't be read: %q after %v", said, took)
	}
	// What 3.6.143 left in a plan is put right.
	r := &mbRunner{path: filepath.Join(t.TempDir(), "plans.json"), now: time.Now}
	vm := &mbVM{Name: "app01", RolledBack: &mbRollback{NewID: "ID-1", Message: rbOldStarting}}
	r.plans = []*mbPlan{{Name: "Wave 1", VMs: []*mbVM{vm}}}
	rec := rbRecord{Name: "app01", Plan: "wave 1", State: rbStateDone, Message: rbOldStarting, Method: rbMethodMove, New: rbNew{ID: "id-1"}}
	r.CatchUpRollbacks([]rbRecord{rec})
	if vm.RolledBack.Message != rbOldStarting {
		t.Error("a check that still runs was ended")
	}
	rec.Message = rbOldStarted
	r.CatchUpRollbacks([]rbRecord{rec})
	if vm.RolledBack.Message != rbOldStarted {
		t.Error(vm.RolledBack.Message)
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

// Migration lab, fault 347: an old VM that didn't answer was going off. One
// reading in between knew nothing, and for half a minute the roll back said
// only that the VM was started, without its advice and Check now.
func TestAReadingThatKnowsNothingKeepsWhatWasFound(t *testing.T) {
	at := time.Date(2026, 12, 31, 3, 40, 0, 0, time.UTC)
	rec := rbRecord{State: rbStateDone, Finished: at, Source: rbSource{Kind: "hyperv", Name: "APP01"}, Message: "APP01 is rolled back: the new VM is off and disconnected, and " + rbOldStarting}
	watched := rec
	for _, step := range []struct{ answer, want string }{
		{rbAnswerNo, rbOldSilent}, {rbAnswerUnknown, rbOldSilent}, {rbAnswerOff, rbOldOffNow}, {rbAnswerUnknown, rbOldOffNow}, {rbAnswerYes, rbOldBack},
	} {
		if err := rbSetAnswer(&rec, &watched, step.answer); err != nil || !strings.Contains(rec.Message, step.want) {
			t.Fatalf("%s: %q (%v), want %q", step.answer, rec.Message, err, step.want)
		}
	}
	// A roll back whose old VM was never read still ends with what is known.
	fresh := watched
	if err := rbSetAnswer(&fresh, &watched, rbAnswerUnknown); err != nil || !strings.Contains(fresh.Message, rbOldStarted) {
		t.Fatalf("%q %v", fresh.Message, err)
	}
}
