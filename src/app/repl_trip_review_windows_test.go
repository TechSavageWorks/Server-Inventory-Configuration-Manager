//go:build windows

package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTripCommitUsesTheFrozenReviewOnce(t *testing.T) {
	r, forward, _, now := returnFixture(t)
	before := tripSynthetic("")
	id := nativeHash("forward application receipt")
	after := tripSynthetic(id)
	added, err := after.addition(before, id)
	returnOK(t, err)
	returnOK(t, before.validate())
	r.Return.Takeover.Common = nativeHash(before.Inventory)
	run := tripRun{dir: t.TempDir(), review: tripReview{At: now, ID: "test-operator"}}
	s := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	returnOK(t, s.Put(r))
	q, e := run.compare(r, false, before, after, added)
	returnOK(t, e)
	disk := r.Disks[0]
	reverse, err := r.rvGuidedSpec(forward, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint},
		[]vmReceiverDisk{{Name: disk.Target, Device: disk.Device, Identity: disk.Identity, Size: disk.Size, Overwrite: true}})
	returnOK(t, err)
	reverse.ID = "reviewed"
	saves, restarts := 0, 0
	returnOK(t, s.rvSeed(&r, q, now, func() (replJobView, error) { saves++; return replJobView{Spec: reverse}, nil }))
	returnOK(t, s.rvRecordDecision(&r, "freeze", run.decision(r, "freeze"), now.Add(time.Minute)))
	seen := map[string]*replSeenJob{}
	replNoteSeenHost(seen, r.Agent, r.Server, []replJobView{returnView(reverse, now.Add(2*time.Minute), true)})
	proof := *seen[r.Agent+"|"+r.ReverseJob]
	now = now.Add(3 * time.Minute)
	if _, e = tripFinalPreview(r, replSeenJob{}, now); e == nil {
		t.Fatal("missing receipt")
	}
	bad := proof
	bad.Boundary = rvCopyReceipt(proof.Boundary)
	bad.Boundary.Destinations = nativeHash("unreviewed device")
	if _, e = tripFinalPreview(r, bad, now); e == nil {
		t.Fatal("different destination")
	}
	stale := proof
	stale.Boundary = rvCopyReceipt(proof.Boundary)
	stale.Boundary.Point = r.Return.FrozenAt.Add(-time.Second)
	if _, e = tripFinalPreview(r, stale, now); e == nil {
		t.Fatal("old point")
	}
	review, e := tripFinalPreview(r, proof, now)
	returnOK(t, e)
	if r.Return.Reverse != nil || review.Return.Reverse == nil || review.Return.reportScope() == "" {
		t.Fatal("receipt must be confined to the preview")
	}
	q, e = run.compare(review, true, before, after, added)
	returnOK(t, e)
	restart := func() error { restarts++; return nil }
	returnRefuse(t, s.rvSwitch(&r, q, bad, now, restart))
	returnOK(t, s.rvSwitch(&r, q, proof, now, restart))
	returnRefuse(t, s.rvSwitch(&r, q, proof, now, restart))
	if saves != 1 || restarts != 1 || r.Return.Step != rvClient || r.Return.Final.LastCommit != nativeHash(id) {
		t.Fatal("unreviewed or duplicated operation")
	}
}
