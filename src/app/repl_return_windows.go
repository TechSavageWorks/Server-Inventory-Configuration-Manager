//go:build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

func rvAgentMatches(hello replAgentHello, server string) bool {
	if hello.Version != appVersion || server == "" || !strings.EqualFold(hello.Computer, server) {
		return false
	}
	for _, c := range hello.Capabilities {
		if c == "guided-return" {
			return true
		}
	}
	return false
}

func rvPlanReturn(c *replConsole, r rvRecord, h replAgentHello, spec replJobSpec) (*rvReturn, error) {
	source, ok := c.Record(r.Agent)
	if !ok || !rvAgentMatches(h, r.Server) {
		return nil, errors.New("use a matching Windows console and an agent with guided return support")
	}
	return rvStartReturn(r, c.Seen(r.Agent, r.Job), spec, source.Thumbprint, time.Now().UTC())
}

func (r rvRecord) rvCanCutover(agent string, v replJobView, action string) bool {
	f := r.Return
	return action == "cutover" && agent == r.Agent && f != nil && r.State == rvStateProtecting && f.Step == rvCopying && r.requireAccess(accessClosed) == nil &&
		f.Hold == "" && !f.FrozenAt.IsZero() && v.Spec.ID == r.ReverseJob && rvMatchesJob(r, v.Spec) && rvRevision(v.Spec) == f.ReverseRevision &&
		(!f.ReviewOnInterrupt || v.Status.returnReady(f.recoveryDigest()))
}

// Caller holds the same operation lock as hold, freeze and restart. The
// normal typed-name and readiness checks have already passed. Do not
// dispatch this job through live target, DNS or automatic cutover routes.
func (a *application) rvReviewedCutover(ctx context.Context, client replAgentAPI, agent string, v replJobView) error {
	r, ok := a.rvStoreGet().Get(v.Spec.ReturnID)
	if !ok || !r.rvCanCutover(agent, v, "cutover") {
		return errors.New("reopen this return and verify the write freeze")
	}
	c, ok := client.(interface {
		returnCutover(context.Context, string, rvCutoverApproval) error
	})
	if !ok {
		return errors.New("use a matching Windows agent for the approved return")
	}
	h, err := client.Hello(ctx)
	if err != nil || !rvAgentMatches(h, r.Server) {
		return errors.New("verify the replacement’s identity and agent version before cutover")
	}
	if r.Access != nil {
		if r.Access.Choice.Background && !bootSupports(h) {
			return errBootService
		}
		if _, err := r.accessCopy(ctx, a.accessDriver(), client, v.Spec, accessReplacement); err != nil {
			return err
		}
	}
	approval := rvCutoverApproval{Operation: r.ID, Revision: r.Return.ReverseRevision, Frozen: r.Return.FrozenAt, Recovery: r.Return.recoveryDigest()}
	if err = a.stageBoot(ctx, client, &r, v, accessReplacement, &approval); err != nil {
		return err
	}
	if approval.Startup != nil {
		if err = a.rvStoreGet().Put(r); err != nil {
			return err
		}
		if r.Access.Choice.Background {
			if err = a.handoffBoot(a.rvStoreGet(), a.replConsole(), &r); err != nil {
				return err
			}
		}
	}
	return c.returnCutover(ctx, v.Spec.ID, approval)
}

func (a *application) rvContinue(ctx context.Context, store *rvStore, c *replConsole, r *rvRecord, action string, q rvConfirmation) error {
	if err := r.rvCurrent(q); err != nil {
		return err
	}
	now := time.Now().UTC()
	f := r.Return
	switch action {
	case "hold":
		if err := store.rvRecordDecision(r, action, q, now); err != nil {
			return err
		}
		if f.Step != rvCopying {
			return nil
		}
		// The hold stays in force even if the agent is offline. Never send
		// a pause by a job name, a reused address or an unmatched pairing.
		client, job, err := rvActiveCopy(ctx, c, *r)
		if err != nil || job.Status.State == replStateCutover || job.Status.State == replStateCutDone {
			return errors.New("the hold was saved. Check both servers directly because the copy could not be confirmed paused")
		}
		if job.Status.State != replStatePaused || f.ReviewOnInterrupt && job.Status.ReturnPause == "" {
			if err = client.Action(ctx, r.ReverseJob, "pause"); err != nil {
				return errors.New("the hold was saved. Verify whether the reverse copy paused before proceeding")
			}
		}
		return nil
	case "resume-return":
		client, pause, err := a.rvPausedCopy(ctx, c, *r)
		if err != nil {
			return err
		}
		return store.rvResume(r, q, pause, time.Now().UTC(), func(approval rvResumeApproval) error {
			return client.resumeReturn(ctx, approval)
		})
	case "freeze":
		client, job, err := rvActiveCopy(ctx, c, *r)
		if err != nil || job.Status.State != replStateIdle || !job.Status.Consistent || job.Status.Failures != 0 || job.Status.RecoveryPoint.IsZero() ||
			f.ReviewOnInterrupt && !job.Status.returnReady(f.recoveryDigest()) {
			return errors.New("wait for this reverse job to finish a consistent copy and confirm the replacement before recording a freeze")
		}
		if r.Access != nil {
			if !r.rvFreezeConfirmed(q) || !r.Access.at(accessReplacement) && !r.Access.at(accessClosed) {
				return errors.New("confirm the current replacement, stop application writes and check Client isolation")
			}
			if r.Access.Choice.Background {
				if _, err = a.backgroundPair(c, *r); err != nil {
					return err
				}
			}
			driver := a.accessDriver()
			p, err := r.accessCopy(ctx, driver, client, job.Spec, accessReplacement)
			if err != nil {
				return err
			}
			if err = store.accessChange(ctx, driver, r, p, accessClosed, q.Reference); err != nil {
				return err
			}
		}
		return store.rvRecordDecision(r, action, q, time.Now().UTC())
	case "resolve", "reconcile", "client":
		if r.Access != nil && action != "resolve" {
			if r.Access.Choice.Restore && !r.Access.startupOK(accessOriginal) {
				return errBootPending
			}
			state := accessTestOriginal
			if action == "reconcile" {
				state = accessClosed
			}
			if _, err := r.accessServing(ctx, c, a.accessDriver(), accessOriginal, state); err != nil {
				return err
			}
			if action == "client" && r.Access.Choice.Applications {
				proof := applicationResult(*r)
				if !proof.Passed {
					return errors.New(proof.Message)
				}
				q.application = &proof
				now = time.Now().UTC()
			}
		}
		return store.rvRecordDecision(r, action, q, now)
	case "find-seed", "retry-review", "protect":
		link, ok := c.Record(r.Agent)
		if !ok || nativeHash(vmNormalizeThumbprint(link.Thumbprint)) != f.Boundary.Source {
			return errors.New("restore the original agent pairing")
		}
		client, err := c.Client(r.Agent)
		if err != nil {
			return err
		}
		host := r.Server
		if action == "protect" {
			host = f.Boundary.Host
		}
		h, err := client.Hello(ctx)
		if err != nil || !rvAgentMatches(h, host) {
			return errors.New("check the host role, agent version and identity before continuing")
		}
		jobs, err := client.Jobs(ctx)
		if err != nil {
			return errors.New("the agent could not confirm the saved jobs")
		}
		if action == "find-seed" {
			return store.rvFindSeed(r, q, jobs.Jobs, now)
		}
		if action == "retry-review" {
			return store.rvRetryReview(r, q, jobs.Jobs, now, func() error {
				if !r.accessReceipt(c.Seen(r.Agent, r.Job)) {
					return errAccessPeer
				}
				_, err := r.accessServing(ctx, c, a.accessDriver(), accessReplacement, accessReplacement)
				if err != nil {
					return errors.New("the paused forward job reserved that address. Verify no reverse job exists, the original is off and the replacement alone serves clients before reopening review")
				}
				return nil
			})
		}
		for _, v := range jobs.Jobs {
			if v.Spec.ID != q.Forward {
				continue
			}
			if !q.Sole || !strings.EqualFold(strings.TrimSpace(q.Confirm), host) {
				return errors.New("confirm the original alone still owns client writes")
			}
			destination := false
			if r.Access != nil {
				if err := r.requireAccess(accessOriginal); err != nil {
					return err
				}
				if _, err := r.accessCopy(ctx, a.accessDriver(), client, v.Spec, accessOriginal); err != nil {
					return err
				}
				// Rule 320: Hyper-V confirmed the receiver's adapter and disk.
				destination = true
			}
			if err := r.rvReprotected(v, h.Computer, time.Now().UTC(), destination); err != nil {
				return err
			}
			return a.rvCloseGuided(store, r)
		}
		return errors.New("select the new forward job that protects the returned server")
	}
	return errors.New("this step is unavailable")
}

func rvActiveCopy(ctx context.Context, c *replConsole, r rvRecord) (replAgentAPI, replJobView, error) {
	var empty replJobView
	missing := errors.New("cannot confirm the current reverse copy")
	f := r.Return
	source, ok := c.Record(r.Agent)
	if !ok || f == nil || f.Step != rvCopying || nativeHash(vmNormalizeThumbprint(source.Thumbprint)) != f.Boundary.Source {
		return nil, empty, missing
	}
	client, err := c.Client(r.Agent)
	if err != nil {
		return nil, empty, err
	}
	h, err := client.Hello(ctx)
	if err != nil || !rvAgentMatches(h, r.Server) || f.ReviewOnInterrupt && !rvRecoverySupported(h) {
		return nil, empty, missing
	}
	jobs, err := client.Jobs(ctx)
	if err != nil {
		return nil, empty, err
	}
	var match *replJobView
	for i := range jobs.Jobs {
		job := &jobs.Jobs[i]
		if job.Spec.ID != r.ReverseJob && job.Spec.ReturnID != r.ID {
			continue
		}
		if match != nil || job.Spec.ID != r.ReverseJob || !rvMatchesJob(r, job.Spec) || rvRevision(job.Spec) != f.ReverseRevision {
			return nil, empty, missing
		}
		match = job
	}
	if match == nil {
		return nil, empty, missing
	}
	return client, *match, nil
}

type rvResumer interface {
	resumeReturn(context.Context, rvResumeApproval) error
}

// Repeat the live check at template, preview and submit. Both VMs must
// be running in their distinct roles. The original is the paired media
// receiver, never another booted application server.
func (a *application) rvPausedCopy(ctx context.Context, c *replConsole, r rvRecord) (rvResumer, string, error) {
	if !r.recoveryReview() || r.Access == nil || !r.Access.at(accessClosed) || r.Access.Source != r.Return.Boundary.Source {
		return nil, "", errReturnPaused
	}
	client, job, err := rvActiveCopy(ctx, c, r)
	if err != nil {
		return nil, "", err
	}
	resumer, ok := client.(rvResumer)
	if !ok || job.Status.State != replStatePaused || job.Status.RestoringServices || job.Status.Rehearsing || !recoveryDigest(job.Status.ReturnPause) {
		return nil, "", errors.New("confirm the matching reverse copy is paused on the replacement. Keep both machines blocked")
	}
	if _, err := r.accessCopy(ctx, a.accessDriver(), client, job.Spec, accessReplacement); err != nil {
		return nil, "", err
	}
	return resumer, job.Status.ReturnPause, nil
}

func (a *application) rvCloseGuided(store *rvStore, r *rvRecord) error {
	// Keep the owner's fallback separate. Only the disposable pairing media
	// is cleaned up here, after the complete state is durable.
	r.Sealed = nil
	if err := store.Put(*r); err != nil {
		return err
	}
	r.Message = a.rvDeleteMedia(r)
	return store.Put(*r)
}

func (a *application) rvSaved(w http.ResponseWriter, r rvRecord, err error) {
	if err != nil {
		a.replFail(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "record": r.view()})
}

// Revalidate the original's hardware immediately before the one permitted
// restart. An unreachable receiver cannot be taken as proof of ownership.
func rvRestartCheck(ctx context.Context, r rvRecord) (func() error, error) {
	if len(r.Sealed) == 0 || r.Receiver == "" {
		return nil, errors.New("the return media identity is missing")
	}
	plain, err := replUnseal(r.Sealed)
	if err != nil {
		return nil, errors.New("the return media identity could not be opened")
	}
	identity, err := vmParseReceiverIdentity(plain, func(b []byte) ([]byte, error) { return b, nil })
	if err != nil || identity.Thumbprint != r.Thumbprint {
		return nil, errors.New("the return media identity does not match")
	}
	_, offered, err := vmReceiverDescribe(ctx, r.Receiver, r.Thumbprint, identity.Code)
	if err != nil {
		return nil, errors.New("verify the original is still isolated on the approved failback media. No restart was requested")
	}
	var spec replJobSpec
	for _, d := range r.Disks {
		if !recoveryDigest(d.Device) {
			return nil, errors.New("the original disk’s hardware identity is missing")
		}
		spec.Disks = append(spec.Disks, replDiskMap{Source: d.Source, Target: d.Target, Size: d.Size, TargetDevice: d.Device})
	}
	if err = pfMatchDevices(spec, offered); err != nil {
		return nil, err
	}
	return func() error { return vmReceiverRestart(ctx, r.Receiver, identity.Thumbprint, identity.Code) }, nil
}
