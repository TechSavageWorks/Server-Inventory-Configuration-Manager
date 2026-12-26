//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Never edit, resume or remove an existing plan. A new job is admitted
// only while all other jobs retain exactly their reviewed settings.
func (t *tripRun) list(active string) (map[string]replJobView, error) {
	c, cancel := context.WithTimeout(t.ctx, time.Minute)
	defer cancel()
	jobs, e := t.agent.Jobs(c)
	if e != nil {
		return nil, errors.New("paired job list unavailable")
	}
	if len(jobs.Jobs) != len(t.jobs) {
		return nil, errors.New("the reviewed job set changed")
	}
	result := map[string]replJobView{}
	for _, v := range jobs.Jobs {
		key, s := v.Spec.ID, v.Status
		if key == "" || result[key].Spec.ID != "" || t.jobs[key] != rvRevision(v.Spec) || v.Spec.CutoverAt != nil {
			return nil, errors.New("a reviewed job changed")
		}
		if key != active && s.State != replStatePaused {
			return nil, errors.New("another plan is no longer paused")
		}
		result[key] = v
	}
	return result, nil
}

func (t *tripRun) checkSpec(d *tripDisc, spec replJobSpec) error {
	if len(spec.Disks) != 1 || spec.CutoverAt != nil || spec.FilesOnly || spec.AllowLive || len(spec.Also) != 0 || spec.Receiver.Then != nil || len(spec.Receiver.Alternates) != 0 ||
		spec.Receiver.Address != d.link.Address || vmNormalizeThumbprint(spec.Receiver.Thumbprint) != vmNormalizeThumbprint(d.link.Thumbprint) || len(spec.StopServices) != 1 || !strings.EqualFold(spec.StopServices[0], "MSSQLSERVER") ||
		spec.FixedDisks || spec.KeepSharesWritable || !spec.ShutdownAfterCutover || !spec.FullReadAtCutover || !spec.RescanFirst || spec.IntervalMinutes != 1440 || spec.NoStopFor != "" {
		return errors.New("job no longer matches the approved single-disk operation")
	}
	m := spec.Disks[0]
	if m.TargetDevice != d.device || m.Source != "0" || m.Target != "disk-0" || m.Size != d.node.Size ||
		(d.tag == "return") != (spec.ReturnID != "") || spec.ReviewOnInterrupt != (d.tag == "return") {
		return errAccessDrift
	}
	return pfMatchDevices(spec, d.receiver.Disks)
}

func (t *tripRun) save(d *tripDisc, spec replJobSpec) (replJobView, error) {
	var empty replJobView
	if _, err := t.list(""); err != nil {
		return empty, err
	}
	if err := tripCapacity(t.ctx, t.agent, len(t.jobs), tripRemaining(d.tag)); err != nil {
		return empty, err
	}
	if spec.ID != "" || spec.Receiver.Code == "" || spec.Receiver.Code != d.link.Code {
		return empty, errAccessPeer
	}
	if err := t.agentOwner(d.tag == "return"); err != nil {
		return empty, err
	}
	if err := d.read(t.ctx, t.table); err != nil {
		return empty, err
	}
	if err := t.checkSpec(d, spec); err != nil {
		return empty, err
	}
	if err := mcBeforeSave(t.ctx, t.agent, spec); err != nil {
		return empty, err
	}
	if err := t.intent(d.tag+"-save", map[string]string{"name": spec.Name, "revision": rvRevision(spec), "device": d.device}); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(t.ctx, 3*time.Minute)
	defer cancel()
	v, err := t.agent.SaveJob(ctx, spec)
	if err != nil {
		return empty, fmt.Errorf("new job request did not complete. Inspect the saved jobs before any further action: %w", err)
	}
	key := v.Spec.ID
	if key == "" || t.jobs[key] != "" || v.Spec.Name != spec.Name || v.Spec.ReturnID != spec.ReturnID || !v.HasCode || t.checkSpec(d, v.Spec) != nil {
		return empty, errors.New("unexpected job receipt")
	}
	t.jobs[key] = rvRevision(v.Spec)
	return v, t.mark(d.tag+"-saved", map[string]string{"job": key, "revision": t.jobs[key]})
}
func (t *tripRun) forward(d *tripDisc) (replJobView, error) {
	name := t.plan.Name
	if d.tag == "protect" {
		name += "-Protected"
	}
	spec := replJobSpec{Name: name, Receiver: d.link, Disks: []replDiskMap{{Source: "0", Target: "disk-0", TargetDevice: d.device, Size: d.node.Size}},
		IntervalMinutes: 1440, RPOMinutes: 1440, StopServices: []string{"MSSQLSERVER"}, Compress: true, ShutdownAfterCutover: true, FullReadAtCutover: true, RescanFirst: true}
	return t.save(d, spec)
}
func (t *tripRun) idle(d *tripDisc, id string, seq int) (replJobView, error) {
	var job replJobView
	tag := fmt.Sprintf("%s-round-%d", d.tag, seq)
	err := t.await(tag, 80*time.Minute, 12*time.Second, func() (bool, error) {
		all, e := t.list(id)
		if e != nil {
			return false, e
		}
		job = all[id]
		s := job.Status
		if e = t.checkSpec(d, job.Spec); e != nil {
			return false, e
		}
		if s.Hold != nil || s.LastError != "" || s.Failures != 0 || s.PauseAfterRound || s.RoundSeq > seq || s.State != replStateNeverRun && s.State != replStateIdle && s.State != replStateSyncing {
			return false, errors.New("a copy failed, paused or no longer matches this run")
		}
		if s.State != replStateIdle || s.RoundSeq < seq {
			return false, nil
		}
		p := s.Checkpoint
		if p == nil || !s.Consistent || !job.RecoveryTracking || p.Sequence != seq || !p.Point.Equal(s.RecoveryPoint) || p.Point.Before(t.review.At) || p.Finished.After(time.Now()) ||
			len(s.Disks) != 1 || s.Disks[0].Chunks <= 0 || s.Disks[0].Done != s.Disks[0].Chunks || s.Disks[0].Error != "" ||
			s.Disks[0].Size != d.node.Size || !strings.EqualFold(s.Disks[0].Identity, t.table) || seq == 2 && rvVerifiedBoundary(job, t.server, false) == nil {
			return false, errors.New("incomplete disk set or unverified point")
		}
		return true, nil
	})
	if err != nil {
		return job, err
	}
	s := job.Status
	return job, t.mark(tag, map[string]any{"job": id, "point": s.RecoveryPoint, "finished": s.LastEnd, "round": s.RoundSeq, "disk": s.Disks[0], "checked": s.Disks[0].Verified})
}
func (t *tripRun) decision(r rvRecord, tag string) rvConfirmation {
	q := rvConfirmation{Confirm: r.Server, Sole: true, Services: true, Reference: t.review.ID + "-" + tag}
	if r.Return != nil {
		q.Revision = r.Return.Version
	}
	return q
}
func (t *tripRun) current(id, state string) (rvRecord, error) {
	return t.currentPortState(id, state, nil)
}
func (t *tripRun) currentPortState(id, state string, checked *tripPortInspection) (rvRecord, error) {
	s := t.app.rvStoreGet()
	r, ok := s.Get(id)
	if !ok || r.Agent != t.plan.Agent || r.Server != t.server || r.Access == nil || r.Access.Pending != "" || r.Access.State != state || r.Access.Choice != t.choice() ||
		r.Access.OriginalDisk != t.prior.Access.OriginalDisk || r.Access.ReplacementDisk != t.prior.Access.ReplacementDisk || r.Access.Source != t.prior.Access.Source ||
		r.Return != nil && r.Return.Hold != "" {
		return r, errAccessDrift
	}
	h, err := t.machine()
	if err != nil {
		return r, err
	}
	if !r.Access.exact(h.Pair, id, state) {
		return r, errAccessDrift
	}
	if checked != nil {
		*checked = tripPortInspection{host: h, at: time.Now(), run: t.review.ID, record: nativeHash(r), seen: nativeHash(h)}
	}
	return r, nil
}
func (t *tripRun) access(tag string, r rvRecord, action, state string) (rvRecord, error) {
	return t.accessPortState(tag, r, action, state, nil)
}
func (t *tripRun) accessPortState(tag string, r rvRecord, action, state string, checked *tripPortInspection) (rvRecord, error) {
	q := t.decision(r, tag)
	q.Confirm = r.Name
	if err := t.intent(tag, map[string]any{"version": r.Access.Version, "operation": r.ID, "action": action, "next": state}); err != nil {
		return r, err
	}
	_, err := t.app.rvManageAccess(t.ctx, t.app.rvStoreGet(), t.c, r.Agent, r.Job, r.ID, action, accessInput{Version: r.Access.Version}, q)
	if err != nil {
		return r, err
	}
	next, err := t.currentPortState(r.ID, state, checked)
	if err != nil {
		return r, err
	}
	return next, t.mark(tag+"-checked", map[string]any{"state": state, "version": next.Access.Version})
}
func (t *tripRun) isolate(v replJobView) (rvRecord, error) {
	var r rvRecord
	s, p := t.app.rvStoreGet(), t.plan
	choice := t.choice()
	input := accessInput{Choice: &choice}
	id := v.Spec.ID
	q := rvConfirmation{Sole: true, Services: true, Reference: t.review.ID + "-isolate", Confirm: p.Name}
	out, err := t.app.rvManageAccess(t.ctx, s, t.c, p.Agent, id, "", "access-preview", input, q)
	if err != nil {
		return r, err
	}
	q.Reviewed, _ = out["reviewed"].(string)
	a, ok := out["access"].(*clientAccess)
	if !ok || a.Hardware != t.initial.Pair.pin() || a.OriginalDisk != t.prior.Access.OriginalDisk || a.ReplacementDisk != t.prior.Access.ReplacementDisk ||
		a.Choice != choice || a.JobRevision != t.jobs[id] || !recoveryDigest(q.Reviewed) || out["serving"] != accessOriginal {
		return r, errAccessDrift
	}
	if err = t.intent("move-isolate", q.Reviewed); err != nil {
		return r, err
	}
	if _, err = t.app.rvManageAccess(t.ctx, s, t.c, p.Agent, id, "", "access-enable", input, q); err != nil {
		return r, err
	}
	r, ok = s.accessFor(p.Agent, id)
	if !ok {
		return r, errAccessDrift
	}
	r, err = t.current(r.ID, accessOriginal)
	if err != nil {
		return r, err
	}
	return r, t.mark("move-isolated", map[string]any{"operation": r.ID, "job": id, "version": r.Access.Version})
}

func (t *tripRun) dispatch(d *tripDisc, r rvRecord, v replJobView, pre tripData) (rvRecord, error) {
	back := d.tag == "return"
	if err := t.agentOwner(back); err != nil {
		return r, err
	}
	if err := d.read(t.ctx, t.table); err != nil {
		return r, err
	}
	if err := t.discover(v.Spec.ID); err != nil {
		return r, err
	}
	live, err := t.data(back, true, false)
	if err != nil {
		return r, err
	}
	if nativeHash(live) != nativeHash(pre) {
		return r, errors.New("the serving inventory changed before shutdown")
	}
	if err = t.mark(d.tag+"-drained", live); err != nil {
		return r, err
	}
	t.c.RefreshOne(t.ctx, r.Agent)
	jobs, err := t.list(v.Spec.ID)
	if err != nil {
		return r, err
	}
	job := jobs[v.Spec.ID]
	if job.Status.State != replStateIdle || !job.Status.Consistent || !v.Status.RecoveryPoint.Equal(job.Status.RecoveryPoint) || job.Status.LastError != "" || job.Status.Hold != nil || job.Status.Failures != 0 || t.checkSpec(d, job.Spec) != nil {
		return r, errors.New("the reviewed copy changed before cutover")
	}
	now := time.Now().UTC()
	ready := rdyEvaluate(t.app.rdyInputFor(r.Agent, job, true, now, now))
	if err = t.mark(d.tag+"-readiness", ready); err != nil {
		return r, err
	}
	if err = rdyGate(ready, ready.Revision); err != nil {
		return r, err
	}
	if back {
		if err = t.intent("return-freeze", r.Return.Version); err != nil {
			return r, err
		}
		if err = t.app.rvContinue(t.ctx, t.app.rvStoreGet(), t.c, &r, "freeze", t.decision(r, "freeze")); err != nil {
			return r, err
		}
		if _, err = t.current(r.ID, accessClosed); err != nil {
			return r, err
		}
	}
	if err = t.app.rdyGateCutover(r.Agent, job, "cutover", ready.Revision, nil); err != nil {
		return r, err
	}
	if err = t.intent(d.tag+"-cutover", map[string]string{"id": job.Spec.ID, "revision": ready.Revision, "operation": r.ID}); err != nil {
		return r, err
	}
	// The reviewed dispatcher is the only source of this binding. Ordinary
	// plans and saved job settings cannot opt into it.
	binding := tripDispatch{Review: nativeHash(t.review), Operation: r.ID, Revision: rvRevision(job.Spec), Back: back, At: t.review.At}
	dispatch := context.WithValue(t.ctx, tripDispatchKey{}, binding)
	if back {
		err = t.app.rvReviewedCutover(dispatch, t.agent, r.Agent, job)
	} else {
		err = t.app.accessForward(dispatch, t.c, t.agent, r, job)
	}
	if err != nil {
		return r, err
	}
	r, err = t.current(r.ID, accessClosed)
	if err != nil {
		return r, err
	}
	if r.Access.Startup == nil || r.Access.Startup.Grant.Original != back || r.Access.Startup.State != bootWaiting {
		return r, errBootWatch
	}
	if err = t.mark(d.tag+"-sent", map[string]any{"job": job.Spec.ID, "grant": nativeHash(r.Access.Startup.Grant), "issued": r.Access.Startup.Grant.Issued}); err != nil {
		return r, err
	}
	var w bootWatch
	err = t.await(d.tag+"-verified", 80*time.Minute, 10*time.Second, func() (bool, error) {
		_, current, e := t.app.matchedWatch(t.c, r)
		if e != nil {
			return false, e
		}
		w = current
		if w.Startup.State != bootWaiting || !w.Startup.Grant.fresh(time.Now()) || w.Startup.Permit != "" {
			return false, errBootWatch
		}
		if w.Receipt == nil {
			return false, nil
		}
		if !w.validReceipt(time.Now()) || w.Receipt.Boundary.Job != job.Spec.ID || w.Receipt.Boundary.Round != 2 {
			return false, errBootReceipt
		}
		return true, nil
	})
	if err != nil {
		return r, err
	}
	if err = t.c.acceptBootReceipt(w); err != nil {
		return r, err
	}
	if err = t.mark(d.tag+"-receipt", w.Receipt.Boundary); err != nil {
		return r, err
	}
	if w.FinalDisk != nil {
		if err = t.mark(d.tag+"-readback", *w.FinalDisk); err != nil {
			return r, err
		}
	}
	a, b := "Off", "Running"
	if back {
		a, b = b, a
	}
	h, err := t.waitPower(d.tag+"-drained-owner", a, b, "Off")
	if err != nil {
		return r, err
	}
	if !r.Access.exact(h.Pair, r.ID, accessClosed) || !r.bootBound(h.Pair) {
		return r, errAccessDrift
	}
	return r, nil
}

func (t *tripRun) protect(r rvRecord, d *tripDisc, data tripData) (rvRecord, error) {
	if err := t.bootDisc(d, r); err != nil {
		return r, err
	}
	v, err := t.forward(d)
	if err != nil {
		return r, err
	}
	id := v.Spec.ID
	if _, err = t.idle(d, id, 1); err != nil {
		return r, err
	}
	if err = t.intent("protect-verify", id); err != nil {
		return r, err
	}
	if err = t.agent.Action(t.ctx, id, "verify-copy"); err != nil {
		return r, err
	}
	job, err := t.idle(d, id, 2)
	if err != nil {
		return r, err
	}
	if err = t.agentOwner(false); err != nil {
		return r, err
	}
	q := t.decision(r, "protect")
	q.Confirm = r.Return.Boundary.Host
	q.Forward = id
	if err = t.intent("protect-accept", id); err != nil {
		return r, err
	}
	if err = t.acceptProtection(&r, q, d, job); err != nil {
		return r, err
	}
	r, err = t.current(r.ID, accessOriginal)
	if err != nil {
		return r, err
	}
	if r.State != rvStateDone || r.Return.Step != rvComplete || r.Return.Writer != "original" || r.Media != "" || len(r.Sealed) != 0 || r.Return.Protected == nil || nativeHash(r.Return.Protected) != nativeHash(rvVerifiedBoundary(job, t.server, false)) {
		return r, errors.New("new forward protection was not durably confirmed")
	}
	if err = t.mark("protected-point", r.Return.Protected); err != nil {
		return r, err
	}
	if err = t.intent("protect-pause", id); err != nil {
		return r, err
	}
	if err = t.agent.Action(t.ctx, id, "pause"); err != nil {
		return r, err
	}
	jobs, err := t.list("")
	if err != nil {
		return r, err
	}
	if b := rvBoundaryInState(jobs[id], t.server, false, replStatePaused); b == nil || nativeHash(b) != nativeHash(r.Return.Protected) {
		return r, errors.New("point changed at pause")
	}
	if err = t.endDisc(d, r); err != nil {
		return r, err
	}
	if _, err = t.cold("protected", true, data); err != nil {
		return r, err
	}
	return r, nil
}

func (t *tripRun) reload(r rvRecord) error {
	store := &rvStore{path: t.app.rvStoreGet().path}
	latest, ok := store.Get(r.ID)
	if !ok || nativeHash(latest) != nativeHash(r) {
		return errors.New("saved operation does not match the finished return")
	}
	if latest.Media != "" || len(latest.Sealed) != 0 {
		return errors.New("disposable reverse media still present")
	}
	return nil
}
