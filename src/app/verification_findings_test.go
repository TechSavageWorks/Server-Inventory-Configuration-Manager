package main

import (
	"testing"
	"time"
)

func vrCloseFixture(t *testing.T) (*rdyStore, vrRecord, vrScope, time.Time) {
	store, in, _ := vrFixture(t)
	v := vrRecord{Agent: in.Agent, Job: in.View.Spec.ID, Apps: []vrApp{{Kind: "workflow", Target: "Private workspace"}}, AppEpoch: 1, RTO: 60}
	in.View.Status.State = replStateCutDone
	in.View.Status.CutoverAt = in.Now.Add(-30 * time.Minute)
	in.Verification = v
	v.snapshot(in)
	s := *v.LastScope
	v.AppResults = []vrAppResult{{vrObservation: vrObservation{Status: rdyPass, Owner: "Private owner", At: in.Now.Add(-10 * time.Minute), Note: "Private transaction"}, Check: v.Apps[0], Phase: "moved", Endpoint: "Private host", Origin: "Application owner", Revision: s.Revision, Cutover: s.Cutover}}
	return store, v, s, in.Now
}

func TestVerificationFindingHistoryAfterRestart(t *testing.T) {
	store, v, s, now := vrCloseFixture(t)
	row := v.AppResults[0]
	row.Status = rdyFail
	row.At = row.At.Add(-time.Minute)
	v.AppResults = append([]vrAppResult{row}, v.AppResults...)
	links := vrLinks(v)
	if len(links) != 1 || links[0].Category != "application" {
		t.Fatal(links)
	}
	if err := store.vrChange(v.Agent, v.Job, nil, func(record *vrRecord) error { *record = v; return nil }); err != nil {
		t.Fatal(err)
	}
	event := func(id, kind, key string, confirm, ok bool) {
		t.Helper()
		prev, err := store.verification(v.Agent, v.Job)
		if err != nil {
			t.Fatal(err)
		}
		e := vrObservation{Status: kind, Owner: "Pat", Note: "Exact result", At: now}
		err = store.vrChange(v.Agent, v.Job, &prev.Sequence, func(r *vrRecord) error { return r.finding(s, id, "application", "Billing record", key, e, confirm) })
		if (err == nil) != ok {
			t.Fatalf("%s wanted %v got %v", kind, ok, err)
		}
		if ok && store.vrChange(v.Agent, v.Job, &prev.Sequence, func(*vrRecord) error { return nil }) == nil {
			t.Fatal("stale update allowed")
		}
		now = now.Add(time.Second)
	}
	event("", "assign", "invented", false, false)
	event("", "assign", links[0].Key, false, true)
	event("F001", "pass", "", true, false)
	event("F001", "resolve", "", true, false)
	event("F001", "correct", "", false, true)
	event("F001", "fail", "", true, true)
	event("F001", "pass", "", true, false)
	event("F001", "correct", "", false, true)
	event("F001", "pass", "", false, false)
	event("F001", "pass", "", true, true)
	event("F001", "resolve", "", false, false)
	event("F001", "resolve", "", true, true)
	read, err := (&rdyStore{path: store.path}).verification(v.Agent, v.Job)
	if err != nil || vrAssess(read, s, now).Resolved != 1 || len(read.Findings[0].Events) != 6 || read.Findings[0].Evidence.Key != links[0].Key {
		t.Fatal(read, err)
	}
	s.Revision = "edited"
	if vrAssess(read, s, now).Open != 1 {
		t.Fatal("historical sign-off applied to new revision")
	}
	event("F001", "exception", "", true, false)
	event("F001", "reopen", "", false, true)
	event("F001", "exception", "", false, false)
	event("F001", "exception", "", true, true)
	read, err = store.verification(v.Agent, v.Job)
	if err != nil || vrAssess(read, s, now).Exceptions != 1 || vrAssess(read, s, now).Accepted {
		t.Fatal(read, err)
	}
}

func TestVerificationBusinessAcceptanceOnlyForReviewedMove(t *testing.T) {
	_, v, s, now := vrCloseFixture(t)
	e := vrObservation{Status: "accept", Owner: "Pat", Note: "Signed on behalf of finance", At: now}
	if vrAssess(v, s, now).Accepted || v.decision(s, e, false, "Private host") == nil || v.decision(s, e, true, "another host") == nil {
		t.Fatal("implicit or wrong computer")
	}
	for name, change := range map[string]func(*vrRecord){
		"service plan outstanding": func(r *vrRecord) { r.ServicePlan = &vrStartupPlan{Names: []string{"Example"}} },
		"no owner":                 func(r *vrRecord) { r.AppResults[0].Owner = "" },
		"rehearsal":                func(r *vrRecord) { r.AppResults[0].Phase = "rehearsal" },
		"late":                     func(r *vrRecord) { r.AppResults[0].At = now.Add(time.Hour) },
		"old move":                 func(r *vrRecord) { r.AppResults[0].Cutover = s.Cutover.Add(-time.Hour) },
		"failed":                   func(r *vrRecord) { r.AppResults[0].Status = rdyFail },
		"incomplete cleanup":       func(r *vrRecord) { r.Tests = []vrTest{{Cleanup: "incomplete"}} },
		"finding":                  func(r *vrRecord) { r.Findings = []vrFinding{{ID: "F001"}} },
	} {
		t.Run(name, func(t *testing.T) {
			r := v
			r.AppResults = append([]vrAppResult(nil), v.AppResults...)
			change(&r)
			if r.decision(s, e, true, "Private host") == nil {
				t.Fatal("accepted")
			}
		})
	}
	if err := v.decision(s, e, true, "Private host"); err != nil {
		t.Fatal(err)
	}
	v.Sequence++
	if !vrAssess(v, s, now).Accepted || v.decision(s, e, true, "Private host") == nil {
		t.Fatal("decision lost or replayed")
	}
	copy := v
	copy.Sequence++
	if vrAssess(copy, s, now).Accepted {
		t.Fatal("later change kept old acceptance")
	}
	e.Status = "withdraw"
	if err := v.decision(s, e, true, ""); err != nil {
		t.Fatal(err)
	}
	v.Sequence++
	if vrAssess(v, s, now).Accepted || len(v.Acceptance) != 2 {
		t.Fatal("withdrawal did not supersede the original")
	}
}
