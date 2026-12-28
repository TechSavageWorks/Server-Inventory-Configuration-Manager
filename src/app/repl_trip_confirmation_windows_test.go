//go:build windows

package main

import (
	"testing"
	"time"
)

func TestTripReturnChecksPostConfirmation(t *testing.T) {
	r, _, _, now := returnFixture(t)
	b := r.Return.Boundary
	b.Operation, b.Job, b.Revision = r.ID, "rev-job", "rev"
	b.Destinations = rvDestinations(r.Disks)
	b.Point, b.Completed = now.Add(-8*time.Minute), now.Add(-7*time.Minute)
	r.ReverseJob, r.State = b.Job, rvStateProtecting
	r.Access = &clientAccess{State: accessClosed, Startup: &bootAttempt{Grant: bootGrant{Original: true, Issued: now.Add(-10 * time.Minute), Operation: r.ID, Source: b.Source, Revision: b.Revision}}}
	f := r.Return
	f.Step, f.Writer, f.Reverse, f.ReverseRevision = rvClient, "unconfirmed", &b, b.Revision
	f.Final = &rvReviewResult{At: now.Add(-4 * time.Minute)}
	seen := replSeenJob{Boundary: rvCopyReceipt(&b), CutoverAt: b.Completed}
	start := now.Add(-time.Minute)
	if !tripClientBoundary(r, seen, start, now) {
		t.Fatal("genuine return confirmation rejected")
	}
	for _, stale := range []time.Time{{}, b.Completed, f.Final.At, now.Add(time.Second)} {
		if tripClientBoundary(r, seen, stale, now) {
			t.Fatal("wrong boot time")
		}
	}
	changed := seen
	changed.PendingSave = true
	if tripClientBoundary(r, changed, start, now) {
		t.Fatal("uncommitted receipt")
	}
	changed = seen
	changed.Boundary = rvCopyReceipt(&b)
	changed.Boundary.Job = r.Job
	if tripClientBoundary(r, changed, start, now) {
		t.Fatal("another job")
	}
	changed = seen
	changed.CutoverAt = now
	if tripClientBoundary(r, changed, start, now) {
		t.Fatal("receipt time")
	}
	for _, change := range []func(){
		func() { f.Step = rvStarting }, func() { f.Hold = "review" }, func() { f.Writer = "original" }, func() { r.Access.Pending = "open" },
		func() { b.Operation = "different" }, func() { b.Revision = "different" }, func() { b.Destinations = nativeHash("different") },
		func() { r.Access.Startup.Grant.Original = false }, func() { r.Access.Startup.Grant.Issued = start },
	} {
		before, acc, startup, ret, point := r, *r.Access, *r.Access.Startup, *f, b
		change()
		if tripClientBoundary(r, seen, start, now) {
			t.Fatal("wrong return stage or identity")
		}
		r = before
		*r.Access = acc
		*r.Access.Startup = startup
		*f = ret
		b = point
	}
}

func TestTripFinishFlagsAndPair(t *testing.T) {
	flags := []string{"--approve-return-test", "--approve-return-open", "--approve-new-protection-pair", "--approve-protect"}
	if !tripFinishFlags(flags) {
		t.Fatal("approvals lost")
	}
	for i := range flags {
		skip := append(append([]string{}, flags[:i]...), flags[i+1:]...)
		if tripFinishFlags(skip) || tripFinishFlags(append(skip, "--approve-return-restart")) {
			t.Fatal("missing or unrelated approval")
		}
	}
	pin := returnPin("D")
	c := &tripConfirmation{OldReceiver: nativeHash(returnPin("A")), NewReceiver: nativeHash(pin), Hardware: "pair", Operation: "requested", Record: "record", Original: "from", Replacement: "to", TargetDisk: "device"}
	run := tripRun{confirmation: c, hardware: c.Hardware, svc: "paired", plan: tripPlan{Prior: c.Operation}}
	run.review = tripReview{At: time.Now().UTC(), Media: nativeHash(run.media), Service: run.svc, Hardware: c.Hardware, Original: c.Original, Replacement: c.Replacement, Prior: c.Record, Decisions: append([]string{}, tripFinishChoices...), Plan: nativeHash([]any{run.plan, c})}
	if !run.approvedReplacement(pin) || run.approvedReplacement(returnPin("B")) {
		t.Fatal("unexpected receiver decision")
	}
	for _, change := range []func(){func() { c.TargetDisk = "different" }, func() { c.Operation = "old" }, func() { c.OldReceiver = c.NewReceiver },
		func() { run.plan.Prior = "old" }, func() { run.hardware = "different" }, func() { run.review.At = run.review.At.Add(-7 * time.Hour) },
		func() { run.review.At = run.review.At.Add(time.Hour) }, func() { run.review.Decisions = tripDecisions }, func() { run.svc = "different" },
	} {
		a, b := run, *c
		change()
		if run.approvedReplacement(pin) {
			t.Fatal("changed enrollment accepted")
		}
		run = a
		*c = b
	}
	run.confirmation = nil
	if run.approvedReplacement(pin) {
		t.Fatal("ordinary return accepted replacement")
	}
}

func TestTripPriorEventBoundToReview(t *testing.T) {
	run := tripRun{dir: t.TempDir(), review: tripReview{At: time.Now().UTC(), ID: "review-id"}}
	returnOK(t, run.mark("return-start-issued", "original"))
	var owner string
	returnOK(t, tripReadEvent(run.dir, run.review, "return-start-issued", &owner))
	if owner != "original" {
		t.Fatal("owner changed")
	}
	changed := run.review
	changed.Hardware = "different"
	returnRefuse(t, tripReadEvent(run.dir, changed, "return-start-issued", &owner))
	returnRefuse(t, tripReadEvent(run.dir, run.review, "return-saved", &owner))
	returnRefuse(t, run.mark("return-start-issued", "second"))
}
