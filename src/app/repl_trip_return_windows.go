//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// The foreground operator owns the decision. The Target Service remains
// an observer of the final receipt, boot grant and application proof.
// syncBootWatch validates the starting record and advances a returned
// original to the client check. Only an actual restart can use bootStarted.
// After that transition verify the durable proof in its new phase instead.
func tripClientBoundary(r rvRecord, seen replSeenJob, started, now time.Time) bool {
	f, a, b := r.Return, r.Access, seen.Boundary
	if r.State != rvStateProtecting || r.ReverseJob == "" || f == nil || f.Step != rvClient || f.Writer != "unconfirmed" || f.Hold != "" || f.Reverse == nil || f.Final == nil ||
		a == nil || !a.at(accessClosed) || a.Startup == nil || !a.Startup.Grant.Original || b == nil || seen.PendingSave {
		return false
	}
	g := a.Startup.Grant
	return !started.IsZero() && !started.After(now) && started.After(f.Final.At) && started.After(b.Completed) && !f.Final.At.Before(b.Completed) &&
		*b == *f.Reverse && b.Operation == r.ID && b.Job == r.ReverseJob && b.Source == g.Source && b.Revision == g.Revision && b.Revision == f.ReverseRevision &&
		b.Source == f.Boundary.Source && b.Disks == f.Boundary.Disks && b.Destinations == rvDestinations(r.Disks) && !b.Point.Before(g.Issued) && b.Completed.Equal(seen.CutoverAt)
}

func (t *tripRun) confirmedOwner(r rvRecord, back bool) error {
	if r.Access == nil || !r.Access.at(accessClosed) {
		return errAccessUnknown
	}
	b := r.Access.Startup
	now := time.Now()
	if b == nil || b.State != bootConfirmed || b.Permit != "" || b.Grant.Original != back || !b.Grant.fresh(now) || b.At.After(now) || !b.verifies(b.Evidence, now) || !r.Access.startupOK(b.Grant.role()) {
		return errBootChanged
	}
	if !back {
		if !r.bootStarted(t.c, b.Evidence.Started) {
			return errBootReceipt
		}
		return nil
	}
	if !tripClientBoundary(r, t.c.Seen(r.Agent, r.ReverseJob), b.Evidence.Started, now) {
		return errBootReceipt
	}
	// Compare the saved service proof independently. One new access event
	// (the confirmation) must be the only policy revision since handoff.
	path := bootWatchPath(t.app.bootWatchDir(), b.Grant)
	w, e := openBootWatch(path)
	if e != nil || !w.validPlan() || w.checkClaim(path) != nil || w.Pair != t.svc || !w.validReceipt(now) || w.Review == nil || nativeHash(w.Startup) != nativeHash(b) {
		return errBootWatch
	}
	p := bootWatchPlan(r)
	events := r.Access.Events
	if len(events) == 0 || events[len(events)-1].State != "startup-"+bootConfirmed || p.Access.Version != w.Plan.Access.Version+1 {
		return errBootWatch
	}
	// Compare two value copies without updating either journal.
	p.Access.Version = w.Plan.Access.Version
	if nativeHash(p) != nativeHash(w.Plan) {
		return errBootWatch
	}
	proof, e := w.savedReview(path, now)
	if e != nil || proof != *w.Review || proof.Report != nativeHash(r.Return.Final) || proof.Boundary != nativeHash(r.Return.Reverse) || !proof.At.Equal(r.Return.Final.At) {
		return errBootIntent
	}
	return nil
}

func (t *tripRun) observerStartAllowed(h tripHost, r rvRecord, back bool, tag string) bool {
	role, leg := accessReplacement, "move"
	if back {
		role, leg = accessOriginal, "return"
	}
	return tag == leg && r.ID != "" && t.hardware != "" && h.key() == t.hardware && h.Observer.State == "Off" && h.Observer.ID != "" && h.Pair.permits(role) && r.Access.at(accessClosed) && r.Access.exact(h.Pair, r.ID, accessClosed)
}

func (t *tripRun) startOwner(tag string, r rvRecord, back bool, q rvConfirmation) (rvRecord, error) {
	h, err := t.machine()
	if err != nil {
		return r, err
	}
	if !h.Pair.permits(accessRemoved) || h.Observer.State != "Off" || !r.Access.exact(h.Pair, r.ID, accessClosed) ||
		!r.bootBound(h.Pair) || !r.Access.Startup.Grant.fresh(time.Now()) || r.Access.Startup.Grant.Original != back {
		return r, errBootChanged
	}
	s := t.app.rvStoreGet()
	if err = t.authorize(tag+"-restart", r); err != nil {
		return r, err
	}
	start := func() error {
		if !r.bootBoundary(t.c) {
			return errBootReceipt
		}
		if back {
			if e := t.app.reviewBackgroundRestart(t.c, r, true); e != nil {
				return errors.Join(errBootIntent, e)
			}
		}
		target, _ := t.owner(!back)
		if e := t.device(tag+"-start", "start", target.Name, "", "", h); e != nil {
			return errors.Join(errBootIntent, e)
		}
		return nil
	}
	if back {
		if err = t.app.reviewBackgroundRestart(t.c, r, false); err != nil {
			return r, err
		}
		if err = s.rvSwitch(&r, q, t.c.Seen(r.Agent, r.ReverseJob), time.Now().UTC(), start); err != nil {
			return r, err
		}
	} else if err = start(); err != nil {
		return r, err
	}
	a, b := "Off", "Running"
	if back {
		a, b = b, a
	}
	h, err = t.waitPower(tag+"-windows", a, b, "Off")
	if err != nil {
		return r, err
	}
	// Start the independent ordinary client once, during the owner's boot.
	// Both sides must still deny client traffic. No admission is spent here.
	if !t.observerStartAllowed(h, r, back, tag) || !r.bootBound(h.Pair) || !r.Access.Startup.Grant.fresh(time.Now()) || r.Access.Startup.Grant.Original != back {
		return r, errAccessDrift
	}
	if !back && !t.plan.ClientDrain {
		if err = t.beginReturnCheck(h.SourcePath); err != nil {
			return r, err
		}
	}
	if err = t.device(tag+"-observer", "start", h.Observer.Name, "", "", h); err != nil {
		return r, err
	}
	err = t.await(tag+"-startup", 25*time.Minute, 2*time.Second, func() (bool, error) {
		_, w, e := t.app.matchedWatch(t.c, r)
		if e != nil {
			return false, e
		}
		if !w.validReceipt(time.Now()) || !w.Startup.Grant.fresh(time.Now()) {
			return false, errBootReceipt
		}
		switch w.Startup.State {
		case bootWaiting, bootChallenge, bootVerifying:
			return false, nil
		case bootConfirmed:
			return true, nil
		default:
			return false, fmt.Errorf("startup needs attention: %s", w.Startup.Message)
		}
	})
	if err != nil {
		return r, err
	}
	if err = t.app.syncBootWatch(s, t.c, &r); err != nil {
		return r, err
	}
	r, err = t.current(r.ID, accessClosed)
	if err != nil {
		return r, err
	}
	if err = t.confirmedOwner(r, back); err != nil {
		return r, err
	}
	current := r.Access.Startup
	if err = t.agentOwner(!back); err != nil {
		return r, err
	}
	if _, err = t.list(""); err != nil {
		return r, err
	}
	if err = t.mark(tag+"-confirmed", map[string]any{"grant": nativeHash(current.Grant), "startup": current.Evidence, "confirmed": current.At}); err != nil {
		return r, err
	}
	// Keep the disk locks until the independent client has proved
	// isolation. Starting the second full read here can delay its first
	// PowerShell Direct session on a storage-constrained host.
	if !back && t.plan.ClientDrain {
		if t.warm == nil || t.early != nil {
			return r, errTripDelta
		}
		return r, t.pinStatus()
	}
	return r, nil
}

// Scope a preview to the same freshly verified, frozen reverse boundary
// that rvSwitch independently rechecks before committing restart intent.
// Never write preview-only state to the recovery journal.
func tripFinalPreview(r rvRecord, seen replSeenJob, now time.Time) (rvRecord, error) {
	if r.Return == nil || r.Return.Hold != "" || r.Return.Reverse != nil {
		return rvRecord{}, errBootChanged
	}
	proof, err := r.rvReverseProof(seen, now)
	if err != nil {
		return rvRecord{}, err
	}
	next := rvClone(r)
	next.Return.Reverse = rvCopyReceipt(proof)
	if next.Return.reportScope() == "" {
		return rvRecord{}, errBootReceipt
	}
	return next, nil
}

func (t *tripRun) compare(r rvRecord, final bool, prior, newer tripData, write recoveryWrite) (rvConfirmation, error) {
	var none rvConfirmation
	if _, e := newer.addition(prior, write.ID); e != nil {
		return none, e
	}
	stage := "initial"
	e := rvEvidenceTemplate(r)
	e.Common = prior.Inventory
	e.Original = prior.Inventory
	e.Replacement = newer.Inventory
	e.Acknowledged = append(append([]recoveryWrite(nil), prior.Inventory.Writes...), write)
	if final {
		stage = "final"
		e.Original = newer.Inventory
		e.Frozen = true
	}
	e.Isolated, e.Complete, e.Protected = true, true, true
	e.Report = t.review.ID + "-" + stage
	raw, err := json.Marshal(e)
	if err != nil {
		return none, err
	}
	preview, err := rvCompare(r, string(raw))
	if err != nil {
		return none, err
	}
	if err = t.mark("return-"+stage+"-comparison", preview); err != nil {
		return none, err
	}
	if len(preview.Problems) != 0 || !preview.Loss.clean() || preview.Changes != (rvChanges{New: 1, Writes: 1}) {
		return none, errors.New("return comparison found unexpected changes. Inspect the report")
	}
	q := t.decision(r, stage)
	q.Protected = true
	q.Reviewed = preview.Digest
	q.Evidence = string(raw)
	return q, nil
}

func (t *tripRun) takeover(r rvRecord, before, serving tripData, write recoveryWrite, sum string) (rvRecord, *tripDisc, replJobView, error) {
	var empty replJobView
	if r.Return != nil || r.State != rvStateAccess || !r.Access.at(accessReplacement) || !r.accessReceipt(t.c.Seen(r.Agent, r.Job)) {
		return r, nil, empty, errAccessDrift
	}
	if err := t.authorize("return-copy", r); err != nil {
		return r, nil, empty, err
	}
	// The live inventory reads the replacement. The other branch verifies
	// the original and the locked recovery copy. No intent can intervene.
	err := tripJoinWriterChecks(t.ctx, t.clientOverlap(), func() error {
		return t.fallbackReady(sum, true)
	}, func() error {
		live, err := t.data(true, true, false)
		if err != nil {
			return err
		}
		if nativeHash(serving) != nativeHash(live) {
			return errors.New("new writer changed before takeover")
		}
		return nil
	})
	if err != nil {
		return r, nil, empty, err
	}
	if _, err = r.accessServing(t.ctx, t.c, t.app.accessDriver(), accessReplacement, accessReplacement); err != nil {
		return r, nil, empty, err
	}
	hello, err := t.agent.Hello(t.ctx)
	if err != nil || !rvRecoverySupported(hello) {
		return r, nil, empty, errAccessPeer
	}
	all, err := t.list("")
	if err != nil {
		return r, nil, empty, err
	}
	job := all[r.Job]
	seen := t.c.Seen(r.Agent, r.Job)
	if why := rvEligibleWhy(hello.Platform+" "+hello.OS, job, seen); why != "" {
		return r, nil, empty, errors.New(why)
	}
	ids, err := rvCopiedIdentities(job.Spec, job.Status, seen)
	if err != nil {
		return r, nil, empty, err
	}
	list, err := t.agent.Disks(t.ctx)
	if err != nil {
		return r, nil, empty, err
	}
	r.Disks, err = rvDisksFor(ids, list)
	if err != nil {
		return r, nil, empty, err
	}
	r.State = rvStateMedia
	plan, err := rvPlanReturn(t.c, r, hello, job.Spec)
	if err != nil {
		return r, nil, empty, err
	}
	if plan.Boundary.Job != job.Spec.ID || plan.Boundary.Revision != t.jobs[r.Job] || plan.Boundary.Completed.Before(t.review.At) {
		return r, nil, empty, errBootReceipt
	}
	s := t.app.rvStoreGet()
	if _, exists := s.Open(r.Agent, r.Job); exists {
		return r, nil, empty, errors.New("a return is already open")
	}
	r.Return = plan
	takeover := rvTakeover{Owner: "Isolated administrator", Report: t.review.ID + "-takeover", Rollback: sum, OriginalID: t.initial.Pair.Original.VM, ReplacementID: t.initial.Pair.Replacement.VM}
	common, err := json.Marshal(before.Inventory)
	if err != nil {
		return r, nil, empty, err
	}
	q := t.decision(r, "takeover")
	q.Evidence = string(common)
	q.Protected = true
	q.Reviewed = nativeHash([]any{"preview", r.Agent, r.Job, r.Server, plan.Boundary})
	if err = t.intent("return-takeover", q.Reviewed); err != nil {
		return r, nil, empty, err
	}
	if err = r.rvTake(takeover, q, time.Now().UTC()); err != nil {
		return r, nil, empty, err
	}
	if err = s.Put(r); err != nil {
		return r, nil, empty, err
	}
	if err = t.announceWriter(r, nil); err != nil {
		return r, nil, empty, err
	}
	identity, err := vmNewReceiverIdentity(t.plan.Original)
	if err != nil {
		return r, nil, empty, err
	}
	d, err := t.mediaFor("return", r.ID, identity)
	if err != nil {
		return r, nil, empty, err
	}
	raw, err := vmEncodeReceiverIdentity(identity.forDiskTransfer(), tripRaw)
	if err != nil {
		return r, nil, empty, err
	}
	r.Sealed, err = replSeal(raw)
	for i := range raw {
		raw[i] = 0
	}
	if err != nil {
		return r, nil, empty, err
	}
	r.Thumbprint, r.Media = identity.Thumbprint, d.file
	if err = s.Put(r); err != nil {
		return r, nil, empty, err
	}
	if err = t.announceWriter(r, d); err != nil {
		return r, nil, empty, err
	}
	if err = t.bootDisc(d, r); err != nil {
		return r, nil, empty, err
	}
	hello, err = t.agent.Hello(t.ctx)
	if err != nil || !rvRecoverySupported(hello) {
		return r, nil, empty, errAccessPeer
	}
	current, err := t.agent.Disks(t.ctx)
	if err != nil {
		return r, nil, empty, err
	}
	resolved, err := rvResolveAgain(r.Disks, current)
	if err != nil {
		return r, nil, empty, err
	}
	matched, notes, err := rvMatchReceiver(resolved, d.receiver.Disks, len(job.Spec.Disks))
	if err != nil || len(notes) > 0 || len(matched) != 1 {
		return r, nil, empty, errAccessDrift
	}
	r.Disks, r.Receiver = matched, d.link.Address
	check, err := rvPlanReturn(t.c, r, hello, job.Spec)
	if err != nil || check.Token != plan.Token {
		return r, nil, empty, errBootReceipt
	}
	spec, err := r.rvGuidedSpec(job.Spec, d.link, d.receiver.Disks)
	if err != nil {
		return r, nil, empty, err
	}
	jobs, err := t.agent.Jobs(t.ctx)
	if err != nil {
		return r, nil, empty, err
	}
	if err = r.rvCheckReceiverJobs(jobs.Jobs, nil); err != nil {
		return r, nil, empty, err
	}
	if err = r.accessSeed(t.ctx, t.app.accessDriver(), t.agent, d.link, spec); err != nil {
		return r, nil, empty, err
	}
	if _, err = rvRestartCheck(t.ctx, r); err != nil {
		return r, nil, empty, err
	}
	q, err = t.compare(r, false, before, serving, write)
	if err != nil {
		return r, nil, empty, err
	}
	if err = t.intent("return-seed", q.Reviewed); err != nil {
		return r, nil, empty, err
	}
	var saved replJobView
	err = s.rvSeed(&r, q, time.Now().UTC(), func() (replJobView, error) {
		var e error
		saved, e = t.save(d, spec)
		return saved, e
	})
	if err != nil {
		return r, nil, empty, err
	}
	if saved.Spec.ID != r.ReverseJob || r.State != rvStateProtecting || r.Return.Step != rvCopying {
		return r, nil, empty, errAccessDrift
	}
	return r, d, saved, nil
}

func (t *tripRun) returnHome(r rvRecord, before, serving tripData, write recoveryWrite, sum string) (rvRecord, error) {
	r, d, job, err := t.takeover(r, before, serving, write, sum)
	if err != nil {
		return r, err
	}
	var v replJobView
	online := t.clientOverlap()
	if online {
		err = t.verifyReturn(sum, func(ctx context.Context) error {
			monitor := *t
			monitor.ctx = ctx
			var e error
			v, e = monitor.idle(d, job.Spec.ID, 1)
			t.step = monitor.step
			return e
		})
		if err == nil {
			defer t.closeReturnProof()
		}
	} else {
		v, err = t.idle(d, job.Spec.ID, 1)
	}
	if err != nil {
		return r, err
	}
	if err = t.holdImage(d, r.ID); err != nil {
		return r, err
	}
	defer d.releaseImage()
	if err = t.clientQuiet(d, v); err != nil {
		return r, err
	}
	r, err = t.dispatch(d, r, v, serving)
	if err != nil {
		return r, err
	}
	if err = t.endDisc(d, r); err != nil {
		return r, err
	}
	// Both server disks must still be inspected cold, after final sync.
	if online {
		if t.returnProof == nil || t.returnProof.sum != sum {
			return r, errTripDelta
		}
		if err = t.returnStatus(); err == nil {
			_, err = t.coldPair("return", serving)
		}
		if err == nil {
			err = t.returnStatus()
		}
	} else {
		err = t.plan.requireFallback(t.ctx, filepath.Join(t.priorDirectory(), t.plan.fallbackName()), sum, func(_ context.Context) error {
			_, e := t.coldPair("return", serving)
			return e
		})
	}
	if err != nil {
		return r, err
	}
	review, err := tripFinalPreview(r, t.c.Seen(r.Agent, r.ReverseJob), time.Now().UTC())
	if err != nil {
		return r, err
	}
	q, err := t.compare(review, true, before, serving, write)
	if err != nil {
		return r, err
	}
	if d.file != filepath.Join(t.dir, rvMediaName(r.ID)) || r.Media != d.file {
		return r, errAccessDrift
	}
	digest, e := t.finalImageDigest(d)
	if e != nil || digest != d.digest {
		return r, errors.New("reserved return media changed")
	}
	r, err = t.startOwner("return", r, true, q)
	if err == nil && online {
		if t.returnProof == nil {
			return r, errTripDelta
		}
		err = t.returnStatus()
	}
	return r, err
}

func (t *tripRun) complete(r rvRecord, sum string, final tripData) error {
	if err := t.reload(r); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(t.priorDirectory(), rvMediaName(r.ID))); !os.IsNotExist(err) {
		return errors.New("return media cleanup unconfirmed")
	}
	if err := t.agentOwner(false); err != nil {
		return err
	}
	if _, err := t.list(""); err != nil {
		return err
	}
	if err := t.discover(""); err != nil {
		return err
	}
	live, err := t.data(false, true, true)
	if err != nil {
		return err
	}
	if nativeHash(live) != nativeHash(final) {
		return errors.New("final read-back changed")
	}
	if _, err = r.accessServing(t.ctx, t.c, t.app.accessDriver(), accessOriginal, accessOriginal); err != nil {
		return err
	}
	h, err := t.machine()
	if err != nil {
		return err
	}
	if !h.Pair.permits(accessOriginal) || h.Observer.State != "Off" || !r.Access.exact(h.Pair, r.ID, accessOriginal) {
		return errAccessDrift
	}
	if err = t.service(); err != nil {
		return err
	}
	if err = t.mark("final-inventory", live); err != nil {
		return err
	}
	if err = t.mark("complete", map[string]any{"operation": r.ID, "move": r.Return.Boundary, "return": r.Return.Reverse, "recovery": r.Return.Protected,
		"state": r.State, "writer": r.Return.Writer, "access": r.Access.State, "version": r.Access.Version, "initialFiles": t.baseline.files(), "finalFiles": live.files(),
		"initialRows": len(t.baseline.Inventory.Writes), "finalRows": len(live.Inventory.Writes), "dbcc": "clean", "preserved": sum, "paused": t.jobs, "owner": h.Pair.Original.Name}); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "Completed", r.ID, live.files(), "files", len(live.Inventory.Writes), "SQL rows")
	return nil
}
