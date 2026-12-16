package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A closed pair, a paused reverse copy and two ledgers from independent
// sources. The ordinary inventory rows need not be in commit order.
func returnRecoveryFixture(t *testing.T) (*rvStore, rvRecord, *isolatedPair, replJobView, rvRecoveryEvidence, rvEvidence) {
	t.Helper()
	r, forward, initial, _ := returnFixture(t)
	pair, plan, _ := isolationFixture()
	r.Access = plan.Access
	a := r.Access
	a.Choice.Restore, a.Choice.Applications, a.Choice.TCP = true, true, "445,1433"
	a.State = accessReplacement
	a.JobRevision = rvRevision(forward)
	d := r.Disks[0]
	spec, err := r.rvGuidedSpec(forward, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint}, []vmReceiverDisk{{Name: d.Target, Device: d.Device, Identity: d.Identity, Size: d.Size, Overwrite: true}})
	returnOK(t, err)
	spec.ID = "reverse"
	job := replJobView{Spec: spec, Status: replJobStatus{State: replStatePaused, ReturnPause: nativeHash("pause")}}
	store := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	now := time.Now().UTC()
	returnOK(t, store.rvSeed(&r, returnReview(t, r, initial), now, func() (replJobView, error) { return job, nil }))
	if !spec.ReviewOnInterrupt || !r.Return.ReviewOnInterrupt {
		t.Fatal("application checks missing interruption review")
	}
	legacy := spec
	legacy.ReviewOnInterrupt = false
	if rvMatchesJob(r, legacy) {
		t.Fatal("accepted an agent without interruption review")
	}
	returnOK(t, store.rvRecordDecision(&r, "hold", rvConfirmation{Revision: r.Return.Version, Reference: "incident"}, now))
	pair.actual = a.desired(pair.actual, r.ID, accessReplacement)
	returnOK(t, store.accessChange(context.Background(), pair.apply, &r, pair.actual, accessClosed, "block"))
	e, err := r.recoveryTemplate(job.Status.ReturnPause)
	returnOK(t, err)
	e.Observed = time.Now().UTC()
	e.Report = "reconciliation"
	e.Complete, e.Protected, e.Frozen, e.Isolated = true, true, true, true
	e.Acknowledged = append(initial.Acknowledged, returnWrite("order-3"))
	e.Recovered = append([]recoveryWrite(nil), e.Acknowledged...)
	return store, r, pair, job, e, initial
}

func TestGuidedReturnRecoveryEvidence(t *testing.T) {
	s, r, _, v, e, _ := returnRecoveryFixture(t)
	pause := v.Status.ReturnPause
	now := e.Observed
	raw := returnJSON(e)
	p, err := r.recoveryPreview(pause, raw, now)
	returnOK(t, err)
	if len(p.Problems) > 0 || p.Loss.Contiguous != 3 {
		t.Fatalf("recovery preview %+v", p)
	}
	q := rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Sole: true, Services: true, Reference: "different", Evidence: raw, Reviewed: p.Digest}
	returnRefuse(t, s.rvRecordDecision(&r, "resolve", q, now))
	never := func(rvResumeApproval) error { t.Fatal("sent an unsafe resume"); return nil }
	for name, edit := range map[string]func(*rvRecoveryEvidence){
		"other-hold":        func(x *rvRecoveryEvidence) { x.Boundary = nativeHash("previous") },
		"wrong-owner":       func(x *rvRecoveryEvidence) { x.ReplacementID = x.OriginalID },
		"no-fallback":       func(x *rvRecoveryEvidence) { x.Protected = false },
		"other-job":         func(x *rvRecoveryEvidence) { x.Operation = "other" },
		"two-writers":       func(x *rvRecoveryEvidence) { x.Isolated = false },
		"not-frozen":        func(x *rvRecoveryEvidence) { x.Frozen = false },
		"unresolved":        func(x *rvRecoveryEvidence) { x.Unconfirmed = []recoveryWrite{returnWrite("no-reply")} },
		"no-observer":       func(x *rvRecoveryEvidence) { x.Unconfirmed = nil },
		"missing-middle":    func(x *rvRecoveryEvidence) { x.Recovered = append(x.Recovered[:1], x.Recovered[2]) },
		"changed":           func(x *rvRecoveryEvidence) { x.Recovered[1].SHA = nativeHash("changed") },
		"unexpected":        func(x *rvRecoveryEvidence) { x.Recovered = append(x.Recovered, returnWrite("other")) },
		"repeated":          func(x *rvRecoveryEvidence) { x.Recovered = append(x.Recovered, x.Recovered[1]) },
		"duplicate-receipt": func(x *rvRecoveryEvidence) { x.Acknowledged[1] = x.Acknowledged[0] },
		"reordered":         func(x *rvRecoveryEvidence) { x.Recovered[0], x.Recovered[1] = x.Recovered[1], x.Recovered[0] },
		"lost-on-both":      func(x *rvRecoveryEvidence) { x.Recovered = x.Recovered[:1]; x.Acknowledged = x.Acknowledged[:1] },
		"reused-ticket":     func(x *rvRecoveryEvidence) { x.Report = r.Return.Initial.Report },
		"before-hold":       func(x *rvRecoveryEvidence) { x.Observed = now.Add(-time.Minute) },
		"future":            func(x *rvRecoveryEvidence) { x.Observed = now.Add(time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			var bad rvRecoveryEvidence
			returnOK(t, recoveryDecode([]byte(raw), &bad))
			edit(&bad)
			change := q
			change.Evidence = returnJSON(bad)
			p, err := r.recoveryPreview(pause, change.Evidence, now)
			if err == nil && len(p.Problems) == 0 {
				t.Fatal("accepted invalid history")
			}
			change.Reviewed = p.Digest
			returnRefuse(t, s.rvResume(&r, change, pause, now, never))
		})
	}
	for _, edit := range []func(*rvConfirmation){
		func(x *rvConfirmation) { x.Sole = false },
		func(x *rvConfirmation) { x.Services = false },
		func(x *rvConfirmation) { x.Reviewed = "" },
		func(x *rvConfirmation) { x.Revision-- },
		func(x *rvConfirmation) { x.Confirm = "OAK" },
		func(x *rvConfirmation) { x.Evidence = strings.Replace(raw, "reconciliation", "modified", 1) },
	} {
		change := q
		edit(&change)
		returnRefuse(t, s.rvResume(&r, change, pause, now, never))
	}
	returnRefuse(t, s.rvResume(&r, q, pause, now.Add(applicationWindow+time.Second), never))
	returnRefuse(t, s.rvResume(&r, q, nativeHash("new pause"), now, never))
	failed := &rvStore{path: s.path, problem: errors.New("no storage"), loaded: true}
	returnRefuse(t, failed.rvResume(&r, q, pause, now, never))
	if saved, ok := s.Get(r.ID); !ok || !saved.recoveryReview() || saved.Return.Recovered != nil {
		t.Fatal("lost hold")
	}
}

func TestGuidedReturnRecoveryPersists(t *testing.T) {
	s, r, _, v, e, initial := returnRecoveryFixture(t)
	pause := v.Status.ReturnPause
	now := e.Observed
	p, err := r.recoveryPreview(pause, returnJSON(e), now)
	returnOK(t, err)
	q := rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Sole: true, Services: true, Evidence: returnJSON(e), Reviewed: p.Digest}
	calls := 0
	dispatch := func(approval rvResumeApproval) error {
		calls++
		reopened, ok := (&rvStore{path: s.path}).Get(r.ID)
		if !ok || reopened.Return.Recovered == nil || reopened.Return.Recovered.Ledger != p.Ledger || !reopened.Access.at(accessClosed) || !reopened.Return.FrozenAt.IsZero() || approval.Pause != pause {
			t.Fatal("approval missing before dispatch")
		}
		return errors.New("reply lost")
	}
	returnRefuse(t, s.rvResume(&r, q, pause, now, dispatch))
	s = &rvStore{path: s.path}
	r, _ = s.Get(r.ID)
	returnRefuse(t, s.rvResume(&r, q, pause, now, dispatch))
	data, err := os.ReadFile(s.path)
	returnOK(t, err)
	if calls != 1 || strings.Contains(string(data), "order-3") || strings.Contains(string(data), pause) {
		t.Fatal("approval replay or private history in console journal")
	}
	// A final report cannot drop a receipt added during recovery, even
	// when both images and the observer now omit the same write.
	r.Return.FrozenAt = now
	r.Return.Reverse = &rvBoundary{Job: v.Spec.ID}
	initial.Boundary, initial.Stage = r.Return.reportScope(), rvCopying
	initial.Frozen, initial.Report = true, "final"
	initial.Original = initial.Replacement
	result, err := rvCompare(r, returnJSON(initial))
	returnOK(t, err)
	if len(result.Problems) == 0 {
		t.Fatal("lost previously reconciled receipt")
	}
	initial.Acknowledged = e.Acknowledged
	initial.Original.Writes, initial.Replacement.Writes = e.Recovered, e.Recovered
	returnReview(t, r, initial)
}
