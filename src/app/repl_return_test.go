package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func returnOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func returnRefuse(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("unverified transition accepted")
	}
}
func returnJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func returnPin(c string) string           { return vmNormalizeThumbprint(strings.Repeat(c, 64)) }
func returnWrite(id string) recoveryWrite { return recoveryWrite{id, nativeHash("result-" + id)} }

func returnView(spec replJobSpec, pt time.Time, final bool) replJobView {
	p := replDiskCheckpoint{Job: spec.ID, Source: returnPin("A"), Identity: replCopyIdentity(spec), Members: 1, Point: pt, Finished: pt.Add(time.Second), Verified: pt, Sequence: 7, Applied: 7, Durable: 7, Received: 7, VerifiedSequence: 7}
	m := spec.Disks[0]
	d := replDiskStatus{Source: m.Source, Target: m.Target, Size: m.Size, Verified: true, Identity: "mbr:00000ABC", StartedAt: p.Point, FinishedAt: p.Finished}
	s := replJobStatus{State: replStateIdle, Consistent: true, LastStart: pt, LastEnd: p.Finished, RecoveryPoint: pt, Checkpoint: &p, RoundSeq: 7, Disks: []replDiskStatus{d}}
	if final {
		s.State, s.CutoverAt = replStateCutDone, pt.Add(2*time.Second)
	}
	s.RecentRounds = []replRoundRecord{{Seq: 7, Final: final, Status: "ok", FinishedAt: s.LastEnd, RecoveryPoint: p.Point}}
	return replJobView{Spec: spec, Status: s, RecoveryTracking: true}
}

func returnFixture(t *testing.T) (rvRecord, replJobSpec, rvEvidence, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	spec := replJobSpec{ID: "job-1", Name: "Orders", Disks: []replDiskMap{{Source: "0", Target: "orders.vhdx", Size: 4096}}, Receiver: replReceiverLink{Address: "secondary", Thumbprint: returnPin("B")}}
	v := returnView(spec, now.Add(-time.Hour), true)
	seen := map[string]*replSeenJob{}
	replNoteSeenHost(seen, "agent", "OAK", []replJobView{v})
	disk := rvDisk{Source: "4", Target: "disk-1", Size: 4096, Identity: "mbr:00000ABC", Device: nativeHash("disk-1")}
	r := rvRecord{ID: "rv123", Agent: "agent", Job: spec.ID, Name: spec.Name, State: rvStateMedia, Server: "BIRCH", Receiver: "original", Thumbprint: returnPin("C"), Disks: []rvDisk{disk}, Media: "fixture.iso", Sealed: []byte("sealed")}
	var err error
	r.Return, err = rvStartReturn(r, *seen["agent|job-1"], spec, returnPin("A"), now)
	returnOK(t, err)
	e := rvEvidenceTemplate(r)
	e.Owner, e.Report, e.Rollback = "test owner", "report-1", "snapshot-1"
	e.OriginalID, e.ReplacementID = "physical-one", "physical-two"
	e.Protected, e.Complete, e.Isolated = true, true, true
	old := rvObject{"file", "f1", "orders/a.txt", nativeHash("before"), nativeHash("acl1")}
	removed := rvObject{"file", "f2", "orders/gone.txt", nativeHash("gone"), nativeHash("acl1")}
	share := rvObject{"share", "s1", "Orders", nativeHash("share"), nativeHash("acl1")}
	e.Common = rvInventory{[]rvObject{old, removed, share}, []recoveryWrite{returnWrite("order-1")}}
	e.Original = e.Common
	old.Name, old.Content, old.Access = "orders/b.txt", nativeHash("after"), nativeHash("acl2")
	share.Access = nativeHash("acl2")
	extra := rvObject{"file", "f3", "orders/c.txt", old.Content, old.Access}
	e.Acknowledged = []recoveryWrite{returnWrite("order-1"), returnWrite("order-2")}
	e.Replacement = rvInventory{[]rvObject{old, extra, share}, e.Acknowledged}
	take := rvTakeover{Owner: e.Owner, Report: "takeover-1", Rollback: e.Rollback, OriginalID: e.OriginalID, ReplacementID: e.ReplacementID}
	returnOK(t, r.rvTake(take, rvConfirmation{Sole: true, Protected: true, Confirm: r.Server, Evidence: returnJSON(e.Common)}, now))
	return r, spec, e, now
}

func TestGuidedReturnTakeoverBindsOriginal(t *testing.T) {
	r, _, e, now := returnFixture(t)
	take := *r.Return.Takeover
	q := rvConfirmation{Sole: true, Protected: true, Confirm: r.Server, Evidence: returnJSON(e.Common)}
	returnRefuse(t, r.rvTake(take, q, now))
	for _, change := range []func(*rvEvidence){
		func(e *rvEvidence) { e.Rollback = "other" },
		func(e *rvEvidence) { e.OriginalID = "different" },
		func(e *rvEvidence) {
			e.Common.Objects[0].Content = nativeHash("replace both baselines")
			e.Original = e.Common
		},
	} {
		var alt rvEvidence
		returnOK(t, recoveryDecode([]byte(returnJSON(e)), &alt))
		change(&alt)
		p, err := rvCompare(r, returnJSON(alt))
		returnOK(t, err)
		if len(p.Problems) == 0 {
			t.Fatal("takeover identity or common point could be replaced")
		}
	}
	r.Return.Takeover = nil
	q.Protected = false
	returnRefuse(t, r.rvTake(take, q, now))
	q.Protected = true
	e.Common.Writes = append(e.Common.Writes, e.Common.Writes[0])
	q.Evidence = returnJSON(e.Common)
	returnRefuse(t, r.rvTake(take, q, now))
}

func returnReview(t *testing.T, r rvRecord, e rvEvidence) rvConfirmation {
	t.Helper()
	q := rvConfirmation{Revision: r.Return.Version, Evidence: returnJSON(e), Confirm: r.Server, Sole: true}
	p, err := rvCompare(r, q.Evidence)
	returnOK(t, err)
	if len(p.Problems) > 0 {
		t.Fatal(p.Problems)
	}
	q.Reviewed = p.Digest
	return q
}

func TestGuidedReturnComparison(t *testing.T) {
	r, _, e, now := returnFixture(t)
	before := returnJSON(r)
	p, err := rvCompare(r, returnJSON(e))
	returnOK(t, err)
	if len(p.Problems) != 0 || p.Changes != (rvChanges{New: 1, Deleted: 1, Renamed: 1, Changed: 1, Permissions: 2, Shares: 1, Writes: 1}) || p.Loss.Contiguous != 2 || returnJSON(r) != before {
		t.Fatalf("non-writing preview %+v", p)
	}
	if !strings.Contains(strings.Join(p.Details, " "), "order-2") || strings.Contains(returnJSON(p.rvReviewResult), "order-2") {
		t.Fatal("transaction ID missing from preview or retained in the summary")
	}
	q := returnReview(t, r, e)
	for name, edit := range map[string]func(*rvEvidence){
		"original-write":       func(e *rvEvidence) { e.Original.Writes = append(e.Original.Writes, returnWrite("original-only")) },
		"dual-writer":          func(e *rvEvidence) { e.Isolated = false },
		"same-machine":         func(e *rvEvidence) { e.OriginalID = e.ReplacementID },
		"incomplete":           func(e *rvEvidence) { e.Complete = false },
		"missing-original":     func(e *rvEvidence) { e.Original.Objects = nil },
		"missing-write":        func(e *rvEvidence) { e.Replacement.Writes = e.Replacement.Writes[1:] },
		"changed-write":        func(e *rvEvidence) { e.Replacement.Writes[0].SHA = nativeHash("changed") },
		"duplicate":            func(e *rvEvidence) { e.Replacement.Writes = append(e.Replacement.Writes, e.Replacement.Writes[0]) },
		"original-ACL":         func(e *rvEvidence) { e.Original.Objects[0].Access = nativeHash("different") },
		"omitted-common-write": func(e *rvEvidence) { e.Acknowledged = e.Acknowledged[1:]; e.Replacement.Writes = e.Acknowledged },
		"new-before-shared":    func(e *rvEvidence) { e.Acknowledged[0], e.Acknowledged[1] = e.Acknowledged[1], e.Acknowledged[0] },
		"folder-file-alias": func(e *rvEvidence) {
			e.Replacement.Objects[0].Kind = "folder"
			e.Replacement.Objects[0].Name = "ORDERS\\C.txt"
		},
		"alias":       func(e *rvEvidence) { e.Replacement.Objects[0].Name = "Orders/C.TXT" },
		"no-backup":   func(e *rvEvidence) { e.Protected = false },
		"wrong-job":   func(e *rvEvidence) { e.Operation = "other" },
		"wrong-point": func(e *rvEvidence) { e.Boundary = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			var copy rvEvidence
			returnOK(t, json.Unmarshal([]byte(q.Evidence), &copy))
			edit(&copy)
			preview, err := rvCompare(r, returnJSON(copy))
			if err == nil && len(preview.Problems) == 0 {
				t.Fatal("accepted bad inventory")
			}
			_, err = rvApproved(r, returnJSON(copy), preview.Digest, r.Server, "", now)
			returnRefuse(t, err)
		})
	}
	e.Report = "edited"
	_, err = rvApproved(r, returnJSON(e), q.Reviewed, q.Confirm, "", now)
	returnRefuse(t, err)
	_, err = rvApproved(r, q.Evidence, q.Reviewed, "", "", now)
	returnRefuse(t, err)
	for _, bad := range []string{q.Evidence + "{}", strings.Replace(q.Evidence, "{", "{\"Owner\":\"other\",", 1), strings.Replace(q.Evidence, "{", "{\"code\":\"x\",", 1)} {
		_, err := rvCompare(r, bad)
		returnRefuse(t, err)
	}
}

func TestGuidedReturnMissingJobReviewOnce(t *testing.T) {
	r, _, e, now := returnFixture(t)
	s := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	q := returnReview(t, r, e)
	fail := func() (replJobView, error) { return replJobView{}, errors.New("stopped before reaching agent") }
	returnRefuse(t, s.rvSeed(&r, q, now, fail))
	q.Revision = r.Return.Version
	q.Reference = "investigation-1"
	returnRefuse(t, s.rvRetryReview(&r, q, []replJobView{{Spec: replJobSpec{ReturnID: r.ID}}}, now, nil))
	returnRefuse(t, s.rvRetryReview(&r, q, []replJobView{{Spec: replJobSpec{Receiver: replReceiverLink{Address: r.Receiver}}}}, now, nil))
	returnOK(t, s.rvRetryReview(&r, q, nil, now, nil))
	if r.Return.Step != rvReview || !r.Return.Retried {
		t.Fatal("did not reopen review")
	}
	retained, err := rvCompare(r, q.Evidence)
	if err != nil || len(retained.Problems) == 0 {
		t.Fatal("accepted pre-retry approval")
	}
	e.Report = "report-2"
	q = returnReview(t, r, e)
	returnRefuse(t, s.rvSeed(&r, q, now, fail))
	q.Revision = r.Return.Version
	q.Reference = "investigation-2"
	returnRefuse(t, s.rvRetryReview(&r, q, nil, now, nil))
}

func TestGuidedReturnBindReceiver(t *testing.T) {
	r, forward, _, _ := returnFixture(t)
	link := replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint}
	d := r.Disks[0]
	receiver := vmReceiverDisk{Name: d.Target, Device: d.Device, Identity: d.Identity, Size: d.Size, Overwrite: true}
	bind := func(r rvRecord, plan replJobSpec, link replReceiverLink, offered vmReceiverDisk) error {
		_, err := r.rvGuidedSpec(plan, link, []vmReceiverDisk{offered})
		return err
	}
	returnOK(t, bind(r, forward, link, receiver))
	bad := link
	bad.Thumbprint = returnPin("D")
	returnRefuse(t, bind(r, forward, bad, receiver))
	bad = link
	bad.Address = "another-receiver"
	returnRefuse(t, bind(r, forward, bad, receiver))
	other := receiver
	other.Device = nativeHash("other hardware")
	returnRefuse(t, bind(r, forward, link, other))
	changed := rvClone(r)
	changed.Disks[0].Identity = "mbr:12345678"
	returnRefuse(t, bind(changed, forward, link, receiver))
	changed = rvClone(r)
	changed.Disks[0].Device = ""
	returnRefuse(t, bind(changed, forward, link, receiver))
	forward.StopServices = []string{"changed"}
	returnRefuse(t, bind(r, forward, link, receiver))
}

func TestGuidedReturnLostRepliesAndSingleSwitch(t *testing.T) {
	for _, lost := range []bool{true, false} {
		t.Run(map[bool]string{true: "lost", false: "received"}[lost], func(t *testing.T) {
			r, forward, e, now := returnFixture(t)
			s := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
			returnOK(t, s.Put(r))
			reopen := func() {
				s = &rvStore{path: s.path}
				var ok bool
				r, ok = s.Get("rv123")
				if !ok {
					t.Fatal(s.health())
				}
			}
			q := returnReview(t, r, e)
			d := r.Disks[0]
			reverse, bindErr := r.rvGuidedSpec(forward, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint},
				[]vmReceiverDisk{{Name: d.Target, Device: d.Device, Identity: d.Identity, Size: d.Size, Overwrite: true}})
			returnOK(t, bindErr)
			reverse.ID = "reverse"
			job := replJobView{Spec: reverse}
			calls := 0
			save := func() (replJobView, error) {
				calls++
				if saved, _ := (&rvStore{path: s.path}).Get(r.ID); saved.Return.Step != rvSeeding {
					t.Fatal("agent called before intent")
				}
				if lost {
					return job, errors.New("lost")
				}
				return job, nil
			}
			err := s.rvSeed(&r, q, now, save)
			if lost {
				returnRefuse(t, err)
				reopen()
				q.Revision = r.Return.Version
				returnRefuse(t, s.rvFindSeed(&r, q, nil, now))
				returnRefuse(t, s.rvFindSeed(&r, q, []replJobView{job, job}, now))
				returnOK(t, s.rvFindSeed(&r, q, []replJobView{job}, now))
			} else {
				returnOK(t, err)
			}
			reopen()
			returnRefuse(t, s.rvSeed(&r, q, now, save))
			if calls != 1 || r.Return.Step != rvCopying || r.Return.Writer != "replacement" {
				t.Fatal("replayed reverse job")
			}
			freeze := rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Reference: "drained", Sole: true, Services: true}
			returnOK(t, s.rvRecordDecision(&r, "freeze", freeze, now.Add(time.Minute)))
			returnRefuse(t, s.rvRecordDecision(&r, "freeze", freeze, now.Add(time.Minute)))
			reopen()
			seen := map[string]*replSeenJob{}
			final := returnView(reverse, now.Add(2*time.Minute), true)
			replNoteSeenHost(seen, r.Agent, r.Server, []replJobView{final})
			proof := *seen["agent|reverse"]
			now = now.Add(3 * time.Minute)
			e.Stage, e.Report, e.Frozen = rvCopying, "final-report", true
			e.Acknowledged = append(e.Acknowledged, returnWrite("last-ack"))
			e.Replacement.Writes = e.Acknowledged
			e.Original = e.Replacement
			review := rvClone(r)
			review.Return.Reverse = proof.Boundary
			if _, err := rvCompare(review, returnJSON(e)); err == nil {
				t.Fatal("stale pre-final report accepted")
			}
			e.Boundary = rvEvidenceTemplate(review).Boundary
			q = returnReview(t, review, e)
			restartCount := 0
			restart := func() error {
				restartCount++
				if saved, _ := (&rvStore{path: s.path}).Get(r.ID); saved.Return.Step != rvStarting || saved.Return.Writer != "unknown" {
					t.Fatal("restart before durable intent")
				}
				if lost {
					return errors.New("reply lost")
				}
				return nil
			}
			returnRefuse(t, s.rvSwitch(&r, q, replSeenJob{}, now, restart))
			bad := q
			bad.Evidence = strings.Replace(q.Evidence, "last-ack", "other", 1)
			returnRefuse(t, s.rvSwitch(&r, bad, proof, now, restart))
			err = s.rvSwitch(&r, q, proof, now, restart)
			if lost {
				returnRefuse(t, err)
			} else {
				returnOK(t, err)
			}
			reopen()
			returnRefuse(t, s.rvSwitch(&r, q, proof, now, restart))
			if restartCount != 1 {
				t.Fatal("repeated activation")
			}
			confirm := rvConfirmation{Revision: r.Return.Version, Confirm: "OAK", Sole: true, Services: true, Reference: "sole-original", Read: "last-ack", Write: "client-write", ReadBack: "client-write"}
			confirm.Expected = confirm.Read
			if lost {
				returnRefuse(t, s.rvRecordDecision(&r, "client", confirm, now))
				returnOK(t, s.rvRecordDecision(&r, "reconcile", confirm, now))
				reopen()
				confirm.Revision = r.Return.Version
			}
			confirm.Reference = "client-check"
			bad = confirm
			bad.ReadBack = "wrong"
			returnRefuse(t, s.rvRecordDecision(&r, "client", bad, now))
			bad = confirm
			bad.Read, bad.Expected = "old", "old"
			returnRefuse(t, s.rvRecordDecision(&r, "client", bad, now))
			returnOK(t, s.rvRecordDecision(&r, "client", confirm, now))
			reopen()
			if r.Return.Writer != "original" || r.State != rvStateProtecting || r.Media == "" {
				t.Fatal("released fallback early")
			}
			forward.ID = "new-forward"
			returnRefuse(t, r.rvReprotected(returnView(forward, now.Add(-time.Minute), false), "OAK", now, false))
			current := returnView(forward, now.Add(time.Minute), false)
			moved := current
			moved.Spec.Disks = append([]replDiskMap(nil), current.Spec.Disks...)
			moved.Status.Disks = append([]replDiskStatus(nil), current.Status.Disks...)
			moved.Spec.Disks[0].Target, moved.Status.Disks[0].Target = "another.vhdx", "another.vhdx"
			returnRefuse(t, r.rvReprotected(moved, "OAK", now.Add(2*time.Minute), false))
			paused := current
			paused.Status.State = replStatePaused
			returnRefuse(t, r.rvReprotected(paused, "OAK", now.Add(2*time.Minute), false))
			returnRefuse(t, r.rvReprotected(current, "BIRCH", now.Add(2*time.Minute), false))
			newPin := forward
			newPin.Receiver.Thumbprint = returnPin("E")
			rebooted := returnView(newPin, now.Add(time.Minute), false)
			if err := r.rvReprotected(rebooted, "OAK", now.Add(2*time.Minute), false); err == nil || !strings.Contains(err.Error(), "different identity") {
				t.Fatalf("a receiver with a new identity closed the return or was not named: %v", err)
			}
			// Rule 320: with Hyper-V's proof of the same destination VM and the
			// same destination disks, the new receiver identity is accepted.
			// The proof never excuses another disk, host or a paused job.
			for _, other := range []replJobView{moved, paused} {
				returnRefuse(t, r.rvReprotected(other, "OAK", now.Add(2*time.Minute), true))
			}
			returnRefuse(t, r.rvReprotected(rebooted, "BIRCH", now.Add(2*time.Minute), true))
			if err := r.rvReprotected(rebooted, "OAK", now.Add(2*time.Minute), false); err == nil || !strings.Contains(err.Error(), "Hyper-V") {
				t.Fatalf("refusal does not say what proof is missing: %v", err)
			}
			if lost {
				returnOK(t, r.rvReprotected(current, "OAK", now.Add(2*time.Minute), false))
			} else {
				returnOK(t, r.rvReprotected(rebooted, "OAK", now.Add(2*time.Minute), true))
			}
			returnOK(t, s.Put(r))
			reopen()
			if r.State != rvStateDone || r.Return.Step != rvComplete || r.Return.Protected.Job != forward.ID {
				t.Fatal("missing completed stages")
			}
			// Holding a record from Get must not permit changes to durable
			// receipts through a pointer while a save is pending or rejected.
			edit, _ := s.Get(r.ID)
			edit.Return.Takeover.Owner, edit.Return.Initial.Report, edit.Return.Final.Report = "", "", ""
			edit.Return.Reverse.Job, edit.Return.Protected.Job = "", ""
			still, _ := s.Get(r.ID)
			if still.Return.Takeover.Owner == "" || still.Return.Initial.Report == "" || still.Return.Final.Report == "" ||
				still.Return.Reverse.Job == "" || still.Return.Protected.Job == "" {
				t.Fatal("uncommitted edits changed the retained proof")
			}
			raw, err := os.ReadFile(s.path)
			returnOK(t, err)
			for _, value := range []string{"last-ack", "orders/a.txt", "client-write", "order-1"} {
				if bytes.Contains(raw, []byte(value)) {
					t.Fatal("saved raw evidence", value)
				}
			}
			returnOK(t, os.WriteFile(s.path, bytes.Replace(raw, []byte("final-report"), []byte("other-report"), 1), 0600))
			badStore := &rvStore{path: s.path}
			returnRefuse(t, badStore.Put(r))
		})
	}
}
