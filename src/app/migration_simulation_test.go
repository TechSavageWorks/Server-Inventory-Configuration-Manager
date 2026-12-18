package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise the production runner, progress and history callbacks without
// touching DNS, boot entries, services or power on the test computer.
type simulatedLiveMove struct {
	lcFake
	refuse string
	probes []string
	events []lcHistoryEvent
}

func (s *simulatedLiveMove) BeforeTakeover(step string) error {
	s.probes = append(s.probes, step)
	if step == s.refuse {
		return errors.New("source answers again")
	}
	return nil
}
func (s *simulatedLiveMove) DNS() (string, string) {
	_ = s.step("dns")
	return cxDone, "test address changed"
}
func (s *simulatedLiveMove) RecordLiveCutHistory(ev lcHistoryEvent) { s.events = append(s.events, ev) }

func TestMigrationSimulationRechecksIsolationBeforeEveryTakeoverStep(t *testing.T) {
	for _, tc := range []struct{ stop, calls string }{
		{"prepare", "cutover,drives,shutdown"},
		{"dns", "cutover,drives,shutdown,prepare"},
		{"restart", "cutover,drives,shutdown,prepare,dns"},
		{"", "cutover,drives,shutdown,prepare,dns,restart"},
	} {
		t.Run("before-"+tc.stop, func(t *testing.T) {
			p := lcTestPlan()
			p.SystemMethod, p.SystemSet, p.DNS = "files", true, true
			p.Pairs = append(p.Pairs, vsPair{Letter: "C", Dest: `C:\Stage`, System: true})
			s := &simulatedLiveMove{refuse: tc.stop}
			var r lcRunner
			if err := r.Begin(p.Agent, p.Job, p, time.Now()); err != nil {
				t.Fatal(err)
			}
			r.Run(s, func(string) {}, time.Now)
			if strings.Join(s.calls, ",") != tc.calls || r.View().Running || r.View().Done != (tc.stop == "") {
				t.Fatalf("ran %v: %+v", s.calls, r.View())
			}
			last := s.events[len(s.events)-1]
			if !last.Final || last.Mode != "files" || last.Source != p.Source {
				t.Fatalf("history: %+v", last)
			}
			if tc.stop != "" && (len(s.events) != 1 || !strings.Contains(last.View.Error, "answers again")) {
				t.Fatal(s.events)
			}
			if tc.stop == "" && (len(s.events) != 2 || s.events[0].Final || strings.Join(s.probes, ",") != "prepare,dns,restart") {
				t.Fatal(s.events)
			}
		})
	}
}
func TestMigrationSimulationRetryIsBoundToOriginalPlan(t *testing.T) {
	var r lcRunner
	p := lcTestPlan()
	if err := r.Begin(p.Agent, p.Job, p, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.Run(&simulatedLiveMove{refuse: "restart"}, func(string) {}, time.Now)
	for _, which := range []string{"mapping", "source", "method", "restart", "shutdown", "system"} {
		next := lcTestPlan()
		switch which {
		case "mapping":
			next.Pairs[0].Dest = `X:\`
		case "source":
			next.Source = "ANOTHER"
		case "method":
			next.SystemMethod = "files"
		case "restart":
			next.Restart = false
		case "shutdown":
			next.Shutdown = false
		case "system":
			next.Pairs[1].System = true
		}
		if r.Begin(p.Agent, p.Job, next, time.Now()) == nil {
			t.Fatalf("carried an obsolete %s", which)
		}
	}
	if err := r.Begin(p.Agent, p.Job, p, time.Now()); err != nil {
		t.Fatal(err)
	}
	retry := &simulatedLiveMove{}
	r.Run(retry, func(string) {}, time.Now)
	if !r.View().Done || strings.Join(retry.calls, ",") != "prepare,restart" || strings.Join(retry.probes, ",") != "prepare,restart" {
		t.Fatalf("skipped a new check or repeated a shutdown on retry: %+v", retry)
	}
}

func TestLiveRollbackRequiresObservedIdentityIsolationAndWrites(t *testing.T) {
	old := lmState{Answering: true, Computer: "FILE01", Version: "3.5.96", JobState: replStateCutDone, CutoverAt: time.Now()}
	moved, other := old, old
	moved.Moved, other.OtherMove = true, true
	for _, state := range []lmState{old, moved, other, {PowerReady: true}} {
		for _, action := range []string{"power", "rollback", "leave"} {
			if lmReview(action, "", true, state) == "" || lmReview(action, "maybe", true, state) == "" {
				t.Fatal("unreviewed writes")
			}
			if action != "leave" && lmReview(action, "saved", false, state) == "" {
				t.Fatal("isolation not confirmed")
			}
			if state.OtherMove && lmReview(action, "saved", true, state) == "" {
				t.Fatal("another moved job")
			}
		}
	}
	if lmReview("power", "none", true, lmState{}) == "" || lmReview("power", "none", true, lmState{PowerReady: true}) != "" {
		t.Fatal("power evidence")
	}
	if lmReview("leave", "saved", false, moved) != "" || lmReview("rollback", "none", true, old) != "" {
		t.Fatal("valid review rejected")
	}
	record := replAgentRecord{ID: "a", Name: "FILE01", Address: "file01:44390", Thumbprint: "01"}
	key := lmRevision(record, "j", old)
	later := old
	later.CutoverAt = later.CutoverAt.Add(time.Second)
	if key == lmRevision(record, "j", moved) || key == lmRevision(record, "j2", old) || key == lmRevision(record, "j", later) {
		t.Fatal("stale review")
	}
	record.Thumbprint = "02"
	if key == lmRevision(record, "j", old) {
		t.Fatal("changed agent")
	}
}

// Loopback receiver, real on-disk checkpoints and VHDX content. Only the
// Windows disk and service provider are simulated.
func TestMigrationSimulationRecoveryStartsAfterDurablePause(t *testing.T) {
	a, base, _, recv, folder := replTestSetup(t)
	a.platform = replPickerExample(base)
	spec := replTestSpec(recv)
	spec.StopServices = []string{"MSSQL$REPORTS", "Spooler"}
	spec.ShutdownAfterCutover = false
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	base.disks["0"][32768] ^= 1
	if err = a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	view = replWaitIdle(t, a, id)
	if view.Status.State != replStateCutDone || !view.Status.Disks[0].Verified {
		t.Fatal(view.Status)
	}
	if !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, "APP01-disk0.vhdx")), base.disks["0"]) {
		t.Fatal("stale receiver")
	}
	a.moved = map[string]bool{id: true}
	if a.Action(id, "rollback") == nil || a.Action(id, "shutdown") == nil {
		t.Fatal("acted on the moved server")
	}
	delete(a.moved, id)
	fail := filepath.Join(a.dir, "jobs.json.tmp")
	if err = os.Mkdir(fail, 0700); err != nil {
		t.Fatal(err)
	}
	if err = a.Action(id, "rollback"); err == nil {
		t.Fatal("rollback succeeded with no durable state")
	}
	a.wg.Wait()
	if a.jobs[id].status.State != replStateCutDone || len(base.started) > 0 {
		t.Fatal("restored services before the pause was saved")
	}
	if err = os.Remove(fail); err != nil {
		t.Fatal(err)
	}
	if err = a.Action(id, "rollback"); err != nil {
		t.Fatal(err)
	}
	a.wg.Wait()
	// Spooler, already stopped before the cutover, starts last (rule 291).
	if strings.Join(base.started, ",") != "MSSQL$REPORTS,SQLAgent$REPORTS,Writer,Spooler" || base.shutdown != 0 {
		t.Fatal(base.started)
	}
	again, err := newReplAgent(a.dir, a.platform)
	if err != nil {
		t.Fatal(err)
	}
	again.restartInterruptedServices()
	again.Tick()
	job := again.jobs[id]
	if job.status.State != replStatePaused || !job.status.RescanNext || job.recovery.RestartPending || len(base.started) != 4 {
		t.Fatalf("replayed services or forgot pause: %+v", job.status)
	}
}
