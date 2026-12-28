//go:build windows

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

// Exercise the controller's actual reservation and heartbeat checks with
// private temporary journals. No provider or Windows service is started.
func tripGuardFixture(t *testing.T) (*tripRun, bootServiceStatus) {
	t.Helper()
	agent := &replAgentRecord{ID: "test", Address: "192.0.2.76:44390", Thumbprint: returnPin("A"), key: "fixture"}
	app := &application{}
	app.reverse.watchDir = t.TempDir()
	now := time.Now().UTC()
	pair := bootPairID(*agent)
	run := &tripRun{
		app: app, c: &replConsole{agents: []*replAgentRecord{agent}},
		ctx: context.Background(), dir: t.TempDir(), svc: pair,
		plan:   tripPlan{Agent: agent.ID},
		review: tripReview{At: now, ID: "fixture", Service: pair, Decisions: append([]string{}, tripDecisions...)},
	}
	return run, bootServiceStatus{At: now, Version: appVersion, Pairs: []string{pair}}
}

func TestTripHoldsBeforeReservingAnAction(t *testing.T) {
	for _, tc := range []string{"expired", "future", "stale-service", "different-pair", "wrong-version", "cancelled", "unapproved"} {
		t.Run(tc, func(t *testing.T) {
			run, status := tripGuardFixture(t)
			switch tc {
			case "expired":
				run.review.At = run.review.At.Add(-7 * time.Hour)
			case "future":
				run.review.At = run.review.At.Add(time.Minute)
			case "stale-service":
				status.At = status.At.Add(-time.Minute)
			case "different-pair":
				status.Pairs[0] = nativeHash("other")
			case "wrong-version":
				status.Version = "different"
			case "cancelled":
				ctx, cancel := context.WithCancel(run.ctx)
				cancel()
				run.ctx = ctx
			case "unapproved":
				run.review.Decisions = []string{"move-test", "return-test", "return-open"}
			}
			returnOK(t, recoverySave(filepath.Join(run.app.bootWatchDir(), "ready.json"), status))
			returnRefuse(t, run.authorize("move-open", rvRecord{}))
			entries, err := os.ReadDir(run.dir)
			if err != nil || len(entries) != 0 {
				t.Fatal("a refused decision must leave the action journal untouched")
			}
		})
	}
}

func TestTripOneClaimAcrossReopen(t *testing.T) {
	run, status := tripGuardFixture(t)
	returnOK(t, recoverySave(filepath.Join(run.app.bootWatchDir(), "ready.json"), status))
	for _, action := range []string{"move-restart", "move-test", "move-open", "return-restart", "return-test", "return-open"} {
		record := rvRecord{ID: "operation", Job: "reviewed"}
		returnOK(t, run.authorize(action, record))
		original := filepath.Join(run.dir, "approve-"+action+"-intent.json")
		before, err := os.ReadFile(original)
		returnOK(t, err)
		if !strings.Contains(string(before), nativeHash(record)) {
			t.Fatalf("claim for %s lost its record binding", action)
		}
		reopened := *run
		reopened.step = ""
		record.Job = "other"
		returnRefuse(t, reopened.authorize(action, record))
		after, err := os.ReadFile(original)
		returnOK(t, err)
		if string(before) != string(after) {
			t.Fatalf("second attempt overwrote %s", action)
		}
	}
}

func TestTripStopsPollingOnAmbiguousEvidence(t *testing.T) {
	run, status := tripGuardFixture(t)
	returnOK(t, recoverySave(filepath.Join(run.app.bootWatchDir(), "ready.json"), status))
	calls := 0
	err := run.await("ownership", time.Second, time.Millisecond, func() (bool, error) {
		calls++
		return true, errAccessUnknown
	})
	if calls != 1 || !errors.Is(err, errAccessUnknown) {
		t.Fatalf("ambiguous ownership must stop immediately, got %d reads and %v", calls, err)
	}
}

func TestTripPausedPointIsForPreflightOnly(t *testing.T) {
	r, forward, _, now := returnFixture(t)
	forward.ID = "next-copy"
	current := returnView(forward, now.Add(time.Minute), false)
	paused := current
	paused.Status.State = replStatePaused
	before := rvVerifiedBoundary(current, "OAK", false)
	seen := rvBoundaryInState(paused, "OAK", false, replStatePaused)
	if seen == nil || before == nil || *seen != *before {
		t.Fatal("paused verified point should match the prior job receipt")
	}
	if rvVerifiedBoundary(paused, "OAK", false) != nil || rvBoundaryInState(paused, "OAK", true, replStatePaused) != nil {
		t.Fatal("paused checkpoint was accepted as an idle or final copy")
	}
	r.Return.Step, r.Return.ClientAt = rvProtect, now
	original := nativeHash(r)
	later := now.Add(2 * time.Minute)
	returnRefuse(t, r.rvReprotected(paused, "OAK", later, false))
	returnRefuse(t, r.rvReprotected(paused, "OAK", later, true))
	forward.Receiver.Thumbprint = returnPin("D")
	foreign := returnView(forward, now.Add(time.Minute), false)
	if rvVerifiedBoundary(foreign, "OAK", false) == nil {
		t.Fatal("test needs a valid point on a different receiver")
	}
	returnRefuse(t, r.rvReprotected(foreign, "OAK", later, false))
	if nativeHash(r) != original {
		t.Fatal("invalid protection changed the manual return")
	}
	returnOK(t, r.rvReprotected(current, "OAK", later, false))
}

// Run both directions under each application scope. A server-local proof
// alone, or a change to any independent observation, must never open access.
func TestTripOpenRequiresIndependentReadback(t *testing.T) {
	for _, tag := range []string{"move", "return"} {
		for _, scope := range []string{"", appScopeServer} {
			for _, fault := range []string{"ok", "no-reader", "writable", "untrusted", "admin", "wrong-count", "wrong-leg", "wrong-review", "both-open", "stale", "changed", "unknown-scope", "wrong-verdict"} {
				t.Run(tag+"/"+scope+"/"+fault, func(t *testing.T) {
					run, _ := tripGuardFixture(t)
					run.plan.TestIP, run.plan.ObserverIP = "10.77.8.20", "10.77.8.21"
					now := time.Now().UTC()
					binding := nativeHash(tag)
					data := tripSynthetic(binding)
					_, words := applicationPlan(scope)
					proof := applicationProof{At: now, Binding: binding, Passed: true, Scope: scope, Message: words}
					proof.Verdict = proof.verdictFor()
					reader := tripReaderResult{Standard: true, Trusted: true, Denied: 2, Files: data.files(), Rows: len(data.Inventory.Writes)}
					ports := []tripObservation{{run.plan.TestIP, "open", "open"}, {run.plan.ObserverIP, "timeout", "timeout"}}
					readerTag := tag
					switch fault {
					case "writable":
						reader.Denied--
					case "untrusted":
						reader.Trusted = false
					case "admin":
						reader.Standard = false
					case "wrong-count":
						reader.Rows--
					case "wrong-leg":
						readerTag = "other"
					case "both-open":
						ports[1].SQL = "open"
					case "unknown-scope":
						proof.Scope = "other"
					case "wrong-verdict":
						proof.Verdict = "fail"
					}
					returnOK(t, run.mark(tag+"-application", proof))
					returnOK(t, run.mark(tag+"-test-ports", ports))
					if fault != "no-reader" {
						returnOK(t, run.mark(readerTag+"-standard-client", reader))
					}
					switch fault {
					case "wrong-review":
						run.review.ID = "another-review"
					case "stale":
						now = now.Add(applicationWindow + time.Second)
					case "changed":
						now = now.Add(time.Second)
						proof.At = now
					}
					err := run.openEvidence(tag, binding, proof, data, now)
					if (err == nil) != (fault == "ok") {
						t.Fatalf("unexpected access decision: %v", err)
					}
				})
			}
		}
	}
}
