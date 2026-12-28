//go:build windows

package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

type pickerLiveAgent struct {
	asFakeAgent
	at time.Time
}

func (f *pickerLiveAgent) beginLiveCutover(context.Context, string) (string, error) {
	return "target-attempt", nil
}

func (f *pickerLiveAgent) recoverLiveCutover(_ context.Context, id, attempt string, at time.Time) error {
	if !at.Equal(f.at) || attempt != "target-attempt" {
		return errors.New("wrong cutover")
	}
	f.calls = append(f.calls, "recover "+id)
	return nil
}

func TestCutoverServicesLiveCopyFailure(t *testing.T) {
	at := time.Now().UTC()
	client := &pickerLiveAgent{at: at}
	o := lcWindowsOps{job: "test-job", client: client}
	failure := errors.New("copy failed")
	if o.recoverFinalPass(failure) != failure || len(client.calls) > 0 {
		t.Fatal("resumed an unrelated attempt")
	}
	o.sourceCutover, o.liveAttempt = at.Add(-time.Minute), "target-attempt"
	if err := o.recoverFinalPass(failure); !strings.Contains(err.Error(), "Could not confirm") || len(client.calls) > 0 {
		t.Fatal("restarted a different cutover")
	}
	o.sourceCutover, o.liveAttempt = at, "target-attempt"
	if err := o.recoverFinalPass(failure); !errors.Is(err, failure) || !strings.Contains(err.Error(), "recovery requested") {
		t.Fatal(err)
	}
	o.recoverFinalPass(failure)
	if len(client.calls) != 1 || client.calls[0] != "recover test-job" {
		t.Fatal(client.calls)
	}
}

func TestCutoverServicesLegacySourceNeedsManualRecovery(t *testing.T) {
	client := &asFakeAgent{}
	o := lcWindowsOps{job: "test-job", client: client, sourceCutover: time.Now()}
	err := o.recoverFinalPass(errors.New("file verification failed"))
	if !strings.Contains(err.Error(), "manually") || len(client.calls) > 0 {
		t.Fatal(err, client.calls)
	}
}

// The helper is part of the Windows test executable only. It has no
// application logic, network listener or access to migration data.
type pickerFixtureService struct{}

func (pickerFixtureService) Execute(_ []string, req <-chan svc.ChangeRequest, out chan<- svc.Status) (bool, uint32) {
	out <- svc.Status{State: svc.StartPending}
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	out <- running
	deadline := time.NewTimer(3 * time.Minute)
	defer deadline.Stop()
	for {
		select {
		case r, ok := <-req:
			if !ok || r.Cmd == svc.Stop {
				out <- svc.Status{State: svc.StopPending}
				return false, 0
			}
			if r.Cmd == svc.Interrogate {
				out <- running
			}
		case <-deadline.C:
			return false, 0
		}
	}
}

func TestPickerFixtureService(t *testing.T) {
	if flag.NArg() != 1 || !strings.HasPrefix(flag.Arg(0), "SIMMFixture") {
		return
	}
	if err := svc.Run(flag.Arg(0), pickerFixtureService{}); err != nil {
		t.Fatal(err)
	}
}

// Use only disposable GitHub-hosted Windows machines. Never change a real
// service on a developer workstation or an organization's own runner.
func TestCutoverServicesDisposableSCM(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires a disposable hosted Windows runner")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manager, err := mgr.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Disconnect() })
	prefix := "SIMMFixture" + replNewID()
	create := func(suffix string, deps ...string) *mgr.Service {
		name := prefix + suffix
		service, err := manager.CreateService(name, exe, mgr.Config{
			DisplayName: name, Dependencies: deps, StartType: mgr.StartManual,
			ServiceStartName: `NT AUTHORITY\LocalService`,
		}, "-test.run=^TestPickerFixtureService$", "--", name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if state, e := service.Query(); e == nil && state.State != svc.Stopped {
				service.Control(svc.Stop)
				if e := replServiceWait(service, svc.Stopped, 15*time.Second); e != nil {
					t.Error(e)
				}
			}
			if err := service.Delete(); err != nil {
				t.Error(err)
			}
			service.Close()
		})
		return service
	}
	parent := create("$Instance")
	child := create("Worker", parent.Name)
	inactive := create("Idle")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := replServiceWait(child, svc.Running, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	platform := replWindowsPlatform{}
	a, err := newReplAgent(t.TempDir(), platform)
	if err != nil {
		t.Fatal(err)
	}
	job := &replJob{spec: replJobSpec{ID: "fixture", StopServices: []string{parent.Name, inactive.Name}}, recovery: a.newServiceRecovery()}
	job.status.State = replStateCutover
	a.jobs[job.spec.ID] = job
	if err := a.stopForCutover(context.Background(), job, job.spec.StopServices, func(line string) { t.Log(line) }); err != nil {
		t.Fatal(err)
	}
	// Rule 291: a listed service that is not running when the cutover
	// starts counts as stopped by someone, goes first in the restore list
	// and is started again on a rollback.
	if got := strings.Join(job.restoreNames(), ","); got != inactive.Name+","+child.Name+","+parent.Name {
		t.Fatal(got)
	}
	for _, s := range []*mgr.Service{child, parent, inactive} {
		state, err := s.Query()
		if err != nil || state.State != svc.Stopped {
			t.Fatal(s.Name, state, err)
		}
	}
	// Simulate the agent restarting before the last pass completes.
	restarted, err := newReplAgent(a.dir, platform)
	if err != nil {
		t.Fatal(err)
	}
	restarted.restartInterruptedServices()
	for _, s := range []*mgr.Service{parent, child, inactive} {
		if err := replServiceWait(s, svc.Running, 20*time.Second); err != nil {
			t.Fatal(s.Name, err)
		}
		state, err := s.Query()
		if err != nil || state.State != svc.Running {
			t.Fatal(s.Name, state, err)
		}
	}
}
