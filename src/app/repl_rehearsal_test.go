package main

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The real paired protocol, temporary agent state, in-memory disks and a
// simulated service manager. No machine services are touched in this test.
func TestRehearseServicesThroughPairedAgent(t *testing.T) {
	a, p, _, recv, _ := replTestSetup(t)
	picker := replPickerExample(p)
	a.platform = picker
	spec := replTestSpec(recv)
	spec.ShutdownAfterCutover = true
	spec.StopServices = []string{"Spooler", "MSSQL$REPORTS"}
	v, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v = replWaitIdle(t, a, v.Spec.ID)
	dir := t.TempDir()
	key := replNewAgentKey()
	cert, thumb, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	server, err := startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, thumb, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	c, err := newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), thumb, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	read, err := c.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	req := replRehearsalRequest(read.Jobs[0])
	p.openFail = errors.New("a rehearsal must not open disks")
	if err = c.rehearseServices(ctx, req); err != nil {
		t.Fatal(err)
	}
	a.wg.Wait()
	got := a.Jobs()[0]
	if got.Status.State != replStatePaused || got.Status.Rehearsing || got.Status.Rounds != v.Status.Rounds || !got.Status.RecoveryPoint.Equal(v.Status.RecoveryPoint) || !got.Status.CutoverAt.IsZero() || !reflect.DeepEqual(got.Spec, v.Spec) {
		t.Fatalf("unexpected state after service rehearsal: %s", got.Status.Message)
	}
	if p.shutdown != 0 || strings.Join(p.stopped, ",") != "Writer,SQLAgent$REPORTS,MSSQL$REPORTS" || strings.Join(p.started, ",") != "MSSQL$REPORTS,SQLAgent$REPORTS,Writer" {
		t.Fatal(p.stopped, p.started, p.shutdown)
	}
	if err = c.rehearseServices(ctx, req); err == nil {
		t.Fatal("replayed request")
	}
	a.Tick()
	restored, err := newReplAgent(a.dir, picker)
	if err != nil {
		t.Fatal(err)
	}
	restored.restartInterruptedServices()
	if len(p.started) != 3 || restored.Jobs()[0].Status.State != replStatePaused {
		t.Fatal("reboot lost pause or replayed completed recovery")
	}
	picker.startErr = errors.New("temporary start failure")
	if err := a.rehearseServices(replRehearsalRequest(got)); err != nil {
		t.Fatal(err)
	}
	a.wg.Wait()
	if got := a.Jobs()[0]; got.Status.State != replStatePaused || !strings.Contains(got.Status.Message, "incomplete") || p.shutdown != 0 {
		t.Fatal(got.Status.Message)
	}
}

func TestRehearsalRefusesUnreviewedOrBusySource(t *testing.T) {
	a, p, _, recv, _ := replTestSetup(t)
	a.platform = replPickerExample(p)
	s := replTestSpec(recv)
	s.StopServices = []string{"Writer"}
	v, err := a.SaveJob(s)
	if err != nil {
		t.Fatal(err)
	}
	job := a.jobs[v.Spec.ID]
	if a.rehearseServices(replRehearsalRequest(v)) == nil {
		t.Fatal("no completed round")
	}
	job.status.Consistent = true
	job.status.Rounds = 1
	job.status.RecoveryPoint = a.now()
	initial := *job
	req := replRehearsalRequest(a.Jobs()[0])
	when := a.now().Add(time.Hour)
	for i, change := range []func(){
		func() { job.spec.StopServices = nil },
		func() { job.spec.CutoverAt = &when },
		func() { job.status.State = replStateCutDone },
		func() { job.running = true },
		func() { job.status.State = replStateCutover },
		func() { job.cutover = true },
		func() { job.recovering = true },
		func() { job.status.Consistent = false },
		func() { job.pending = &s },
	} {
		*job = initial
		change()
		if a.rehearseServices(replRehearsalRequest(a.Jobs()[0])) == nil {
			t.Fatalf("allowed case %d", i)
		}
	}
	*job = initial
	job.spec.StopServices = []string{"MSSQL$REPORTS"}
	if a.rehearseServices(req) == nil {
		t.Fatal("services changed")
	}
	if p.shutdown != 0 || len(p.stopped) > 0 {
		t.Fatal("performed a change")
	}
}

func TestRehearsalNeverSendsALiveTargetRequest(t *testing.T) {
	c := &replTargetClient{}
	if _, _, err := c.StartLiveCutover(context.Background(), targetLiveCutRequest{Job: "j", Rehearse: true}); err == nil {
		t.Fatal("sent a cutover request")
	}
}
