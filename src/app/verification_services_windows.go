//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Never change a service's configuration and never ask Windows to start
// an unreviewed stopped dependency. An unavailable dependency needs review.
func (replWindowsPlatform) checkDestinationService(name string, start bool, timeout time.Duration) (string, string) {
	if replServiceBlock(name) != "" || !replServiceNamePattern.MatchString(name) {
		return rdyFail, "This is a Windows core service or one of this application's own, so the application does not start or check it."
	}
	m, err := mgr.Connect()
	if err != nil {
		return rdyUnknown, "Windows service control is unavailable."
	}
	defer m.Disconnect()
	open := func(n string, access uint32) (*mgr.Service, error) {
		text, err := windows.UTF16PtrFromString(n)
		if err != nil {
			return nil, err
		}
		h, err := windows.OpenService(m.Handle, text, access)
		if err != nil {
			return nil, err
		}
		return &mgr.Service{Name: n, Handle: h}, nil
	}
	access := uint32(windows.SERVICE_QUERY_STATUS)
	if start {
		access |= windows.SERVICE_QUERY_CONFIG | windows.SERVICE_START
	}
	service, err := open(name, access)
	if err != nil {
		return rdyUnknown, "The service is missing or access was denied."
	}
	defer service.Close()
	state, err := service.Query()
	if err != nil {
		return rdyUnknown, "Windows could not confirm service state."
	}
	if state.State == svc.Running {
		return rdyPass, "Already running. No start requested."
	}
	requested := false
	if start && state.State == svc.Stopped {
		cfg, err := service.Config()
		if err != nil || cfg.StartType == mgr.StartDisabled || cfg.ServiceType&(windows.SERVICE_WIN32_OWN_PROCESS|windows.SERVICE_WIN32_SHARE_PROCESS) == 0 {
			return rdyFail, "The service is disabled or its configuration cannot be verified."
		}
		for _, dep := range cfg.Dependencies {
			d, err := open(dep, windows.SERVICE_QUERY_STATUS)
			if err != nil {
				return rdyFail, "A required service could not be checked. No start requested."
			}
			st, err := d.Query()
			d.Close()
			if err != nil || st.State != svc.Running {
				return rdyFail, "A required service is not confirmed running. No start requested."
			}
		}
		if err := service.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return rdyFail, "Windows refused the service start."
		}
		requested = true
	} else if state.State != svc.StartPending && state.State != svc.Stopped {
		return rdyFail, "Service paused or stopping. No start requested."
	}
	if err := replServiceWait(service, svc.Running, timeout); err != nil {
		return rdyFail, "Windows did not confirm Running within the selected time."
	}
	if requested {
		return rdyPass, "Start requested and Running verified."
	}
	return rdyPass, "Windows confirmed Running."
}

func (a *application) vrServiceAction(parent context.Context, client replAgentAPI, in rdyInput, q vrRequest) error {
	s := a.readiness()
	spec := in.View.Spec
	ctx, cancel := context.WithTimeout(parent, 40*time.Second)
	defer cancel()
	h, err := client.Hello(ctx)
	if err != nil || !vrLiveJob(in) || strings.Contains(strings.ToLower(h.Platform+h.OS), "linux") {
		return errors.New("a paired Windows file job is required")
	}
	if q.Action == "service-plan" {
		if err := vrAppRole(in, h, "source"); err != nil {
			return err
		}
		if spec.CutoverAt != nil || in.View.Status.State == replStateCutover {
			return errors.New("clear the scheduled cutover before changing the startup plan")
		}
		var plan *vrStartupPlan
		if q.Mode != "remove" {
			lister, ok := client.(interface {
				CutoverServices(context.Context) ([]replServiceInfo, error)
			})
			if !ok {
				return errors.New("update the source agent to read service dependencies")
			}
			rows, err := lister.CutoverServices(ctx)
			if err != nil {
				return errors.New("the source service inventory could not be read")
			}
			plan, err = vrBuildStartup(spec, rows, q.Mode, q.Timeout, in.Now)
			if err != nil {
				return err
			}
		}
		return s.vrChange(in.Agent, spec.ID, &q.Sequence, func(v *vrRecord) error { v.ServicePlan = plan; v.snapshot(in); return nil })
	}
	p := in.Verification.ServicePlan
	runner, ok := client.(vrStartClient)
	if !ok || p == nil {
		return errors.New("a reviewed startup plan and a current agent are required")
	}
	if err := vrAppRole(in, h, "moved"); err != nil {
		return err
	}
	if err := p.matches(in.View); err != nil {
		return err
	}
	if !q.Confirmed || !strings.EqualFold(strings.TrimSpace(q.Computer), h.Computer) || q.Review != vrStartupReview(in.View, *p) {
		return errors.New("check the moved server name, the original server's isolation and the current plan")
	}
	run, err := runner.runDestination(ctx, vrStartRequest{ID: spec.ID, Plan: *p, Review: q.Review})
	if err != nil {
		return errors.New("the destination could not confirm this request. Refresh to check its last recorded outcome before retrying. " + err.Error())
	}
	if run.Job != spec.ID || run.ID == "" || !run.Cutover.Equal(in.View.Status.CutoverAt) || vrHash(run.Plan) != vrHash(*p) {
		return errors.New("the returned service record did not match the reviewed move. Check the destination")
	}
	return s.vrChange(in.Agent, spec.ID, nil, func(v *vrRecord) error { v.snapshot(in); return vrRememberStartup(v, run) })
}

// Import completed records from the paired agent after a lost response or
// console restart. Leave an interrupted run visible for the operator.
func (a *application) vrImportStartup(in *rdyInput) {
	run := in.View.Status.Startup
	if run == nil || run.Job != in.View.Spec.ID || run.ID == "" || in.VerificationError || !run.Cutover.Equal(in.View.Status.CutoverAt) || in.View.Status.StopReceipt == nil || rdyZero(in.View.Status.StopReceipt.Mark) || run.Plan.Scope != vrStartupScope(in.View.Spec) {
		return
	}
	v := &in.Verification
	for _, old := range v.ServiceRuns {
		if old.ID == run.ID && (old.State != "running" || old.State == run.State && len(old.Outcomes) >= len(run.Outcomes)) {
			return
		}
	}
	s := a.readiness()
	err := s.vrChange(in.Agent, run.Job, &v.Sequence, func(record *vrRecord) error { record.snapshot(*in); return vrRememberStartup(record, *run) })
	if err != nil {
		in.VerificationError = true
		return
	}
	*v, err = s.verification(in.Agent, run.Job)
	in.VerificationError = err != nil
}

func vrServiceReview(ctx context.Context, client replAgentAPI, in rdyInput) (review, computer, why string) {
	p := in.Verification.ServicePlan
	if p == nil || in.View.Status.State != replStateCutDone {
		return
	}
	if err := p.matches(in.View); err != nil {
		return "", "", err.Error()
	}
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	h, err := client.Hello(c)
	if err != nil || vrAppRole(in, h, "moved") != nil {
		return "", "", "The paired agent cannot confirm the moved server for this job."
	}
	return vrStartupReview(in.View, *p), h.Computer, ""
}
