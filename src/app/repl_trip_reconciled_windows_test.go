//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestP7AdmissionGatesReadOnProbe(t *testing.T) {
	for _, mode := range []string{"good", "missing", "failed", "stale", "different", "unconfirmed", "staleBinding", "swapped", "ordinary", "tag", "changed", "closed", "open", "expiry", "partial"} {
		t.Run(mode, func(t *testing.T) {
			a, r, closed := pulseSample(t)
			ports := append([]tripObservation(nil), closed...)
			ports[0].SMB, ports[0].SQL = "open", "open"
			now := time.Now().UTC()
			binding := strings.Repeat("b", 64)
			proof := applicationProof{Binding: binding, At: now, Passed: true, Scope: appScopeServer, Message: appPassedLocal, Verdict: "review"}
			switch mode {
			case "failed":
				proof.Passed = false
			case "unconfirmed":
				proof.Verdict = "pass"
			case "stale":
				proof.At = r.review.At.Add(-time.Second)
			case "different":
				proof.Message = "not a complete result"
			case "swapped":
				ports[0], ports[1] = ports[1], ports[0]
			case "ordinary":
				ports[1].SQL = "open"
			case "closed":
				closed[0].SQL = "open"
			case "open":
				ports[0].SMB = "timeout"
			case "partial":
				ports = ports[:1]
			}
			if err := r.mark("move-closed-ports", closed); err != nil {
				t.Fatal(err)
			}
			if mode != "missing" {
				if err := r.mark("move-application", proof); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.mark("move-test-ports", ports); err != nil {
				t.Fatal(err)
			}
			tag := "move"
			switch mode {
			case "tag":
				tag = "return"
			case "changed":
				proof.At = proof.At.Add(-time.Microsecond)
			case "expiry":
				now = now.Add(applicationWindow + time.Second)
			case "staleBinding":
				binding = strings.Repeat("c", 64)
			}
			err := r.startAfterTest(tag, a.src, binding, proof, now)
			if mode != "good" {
				if err == nil || r.early != nil || r.warm == nil {
					t.Fatal("started I/O without the current passing check")
				}
				tripFixtureLocks(t, a)
				return
			}
			if err != nil || r.early == nil || r.warm != nil {
				t.Fatal("valid check did not initiate proof", err)
			}
			tripFixtureLocks(t, a)
			if r.startAfterTest(tag, a.src, binding, proof, now) == nil || r.takeProof(a.src, a.out, a.sum) != nil || r.takeProof(a.src, a.out, a.sum) == nil {
				t.Fatal("single use")
			}
		})
	}
}

func TestP7AdmissionIndependentWindows(t *testing.T) {
	if applicationCheckTimeout(false) != 2*time.Minute || applicationCheckTimeout(true) != 4*time.Minute || isolatedApplicationBudget >= applicationWindow {
		t.Fatal("operation budgets")
	}
	dial := func(context.Context, string, string, int) string { return "open" }
	slow := func(ctx context.Context) (tripObservation, error) { <-ctx.Done(); return tripObservation{}, nil }
	fast := func(ctx context.Context) (tripObservation, error) { return tripObservation{IP: "observer"}, nil }
	ctx := context.Background()
	if _, _, e := tripObserveWithin(ctx, tripPlan{}, dial, slow, func() error { return nil }, 15*time.Millisecond); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("observer missed deadline", e)
	}
	// The readers finish before their budget. A busy application service can
	// report later without requesting a second set of probes.
	x, o, e := tripObserveWithin(ctx, tripPlan{}, dial, fast, func() error { time.Sleep(620 * time.Millisecond); return nil }, 450*time.Millisecond)
	if e != nil || x.SQL != "open" || x.SMB != "open" || o.IP != "observer" {
		t.Fatal("late verdict lost successful reads", e)
	}
	stop, cancel := context.WithCancel(ctx)
	if _, _, e = tripObserveWithin(stop, tripPlan{}, dial, fast, func() error { cancel(); return nil }, time.Second); !errors.Is(e, context.Canceled) {
		t.Fatal("parent cancellation", e)
	}
	fail := errors.New("negative probe")
	if _, _, e = tripObserveWithin(ctx, tripPlan{}, dial, slow, func() error { return fail }, time.Second); !errors.Is(e, fail) {
		t.Fatal("lost failure", e)
	}
}

func TestP7AdmissionReconciledDefinitions(t *testing.T) {
	x, y, z := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	jobs := map[string]string{"first": x, "second": y, "new": z}
	prior := nativeHash([]any{[]string{"first", "second"}, map[string]string{"first": x, "second": y}})
	full := nativeHash([]any{[]string{"first", "new", "second"}, jobs})
	if !tripPausedSets(jobs, "new", z, prior, full) {
		t.Fatal("expected exactly one new definition")
	}
	if tripPausedSets(jobs, "new", y, prior, full) || tripPausedSets(jobs, "first", x, prior, full) || tripPausedSets(jobs, "new", z, full, full) || tripPausedSets(jobs, "new", z, prior, prior) {
		t.Fatal("wrong plan")
	}
	jobs["first"] = y
	edited := nativeHash([]any{[]string{"first", "new", "second"}, jobs})
	if tripPausedSets(jobs, "new", z, prior, edited) {
		t.Fatal("changed earlier definition")
	}
}

func TestP7AdmissionFullHeldHistory(t *testing.T) {
	base := time.Now().UTC().Add(-time.Minute)
	end := base.Add(time.Minute)
	used := strings.Repeat("A", 32)
	a := &clientAccess{State: accessTestReplacement, Version: 9}
	for i, s := range []string{"pending-original", "original", "pending-blocked", "blocked", "startup-waiting", "forward-request", "startup-confirmed", "pending-test-replacement", "test-replacement", "pending-removed", "removed"} {
		e := accessEvent{State: s, At: base.Add(time.Duration(i+1) * time.Second)}
		if i < 2 {
			e.Reference = used + "-isolate"
		}
		if i == 7 || i == 8 {
			e.Reference = used + "-move-test-only"
		}
		if i > 8 {
			e.Reference = strings.Repeat("D", 32) + "-retire-held"
		}
		a.Events = append(a.Events, e)
		if i == 8 && (!tripHeldEvents(a, used, base, end, false) || tripHeldEvents(a, used, base, end, true)) {
			t.Fatal("wrong stage")
		}
	}
	a.State = accessRemoved
	a.Version = 11
	if !tripHeldEvents(a, used, base, end, true) || tripHeldEvents(a, used, base, end, false) {
		t.Fatal("retirement not proven")
	}
	for i := range a.Events {
		orig := a.Events[i]
		a.Events[i].State = "other"
		if tripHeldEvents(a, used, base, end, true) {
			t.Fatal("missing step", i)
		}
		a.Events[i] = orig
	}
	a.Events[9].Reference = used + "-retire-held"
	a.Events[10].Reference = a.Events[9].Reference
	if tripHeldEvents(a, used, base, end, true) {
		t.Fatal("consumed approval")
	}
}

func TestP7AdmissionNoImplicitReentry(t *testing.T) {
	a := newTripBlockFixture(t, 31)
	p := a.p
	p.ClientDrain = true
	p.Retirement = strings.Repeat("e", 64)
	p.ReconciledOperation = "rv12345678901234"
	p.ReconciledDigest = strings.Repeat("d", 64)
	if !p.reconciledShape() {
		t.Fatal("expected explicit reconciliation")
	}
	for _, change := range []func(*tripPlan){
		func(p *tripPlan) { p.ClientDrain = false },
		func(p *tripPlan) { p.ReconciledOperation = "" },
		func(p *tripPlan) { p.ReconciledDigest = "" },
		func(p *tripPlan) { p.Prior = p.ReconciledOperation },
		func(p *tripPlan) { p.Retirement = "" },
	} {
		q := p
		change(&q)
		if q.reconciledShape() {
			t.Fatal("missing separate evidence")
		}
	}
}
