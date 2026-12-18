package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type appLocalFixture struct {
	*bootGuestFixture
	runs []applicationLocalQuery
	fail bool
}

func (f *appLocalFixture) applicationLocal(_ context.Context, q applicationLocalQuery) error {
	f.runs = append(f.runs, q)
	if f.fail {
		return errors.New("unconfirmed")
	}
	return nil
}

// Rule 321: the agent runs one fixed step only for its own confirmed
// startup, on the adapter the startup was confirmed on, and never twice.
func TestApplicationLocalRunsOnlyForThisStartupAndOnce(t *testing.T) {
	p, spec, now := bootExample(t)
	newAgent := func() (*replAgent, *appLocalFixture) {
		w := &bootGuestFixture{before: bootReading{Started: now.Add(-10 * time.Second), Guard: "initial", Profile: p.Profile.clone()}, tick: now}
		f := &appLocalFixture{bootGuestFixture: w}
		b := p
		b.State, b.Started = bootIntact, w.before.Started
		a := &replAgent{sourcePin: returnPin("A"), bootDevice: p.Grant.To, now: func() time.Time { return now }, dir: t.TempDir(), platform: f}
		a.jobs = map[string]*replJob{spec.ID: {spec: spec, boot: &b, status: replJobStatus{State: replStatePaused, Message: replOnDestination}}}
		return a, f
	}
	ctx := context.Background()
	id := nativeHash(p.Grant)
	q := applicationLocalQuery{ID: id, Previous: nativeHash("forward"), Step: appWriteShare}

	a, f := newAgent()
	returnOK(t, a.applicationLocal(ctx, q, p.Grant.Receiver))
	if err := a.applicationLocal(ctx, q, p.Grant.Receiver); err != errApplicationLocalOnce {
		t.Fatalf("a repeated step ran or was not explained: %v", err)
	}
	if len(f.runs) != 1 || f.runs[0] != q {
		t.Fatalf("runs %v", f.runs)
	}
	// Another step of the same startup still runs once.
	returnOK(t, a.applicationLocal(ctx, applicationLocalQuery{ID: id, Step: appReadDatabase}, p.Grant.Receiver))

	// A failed step is claimed too: it is never tried again.
	a, f = newAgent()
	f.fail = true
	returnRefuse(t, a.applicationLocal(ctx, q, p.Grant.Receiver))
	f.fail = false
	if err := a.applicationLocal(ctx, q, p.Grant.Receiver); err != errApplicationLocalOnce || len(f.runs) != 1 {
		t.Fatalf("a failed step was repeated: %v", err)
	}

	for name, change := range map[string]func(*replAgent, *appLocalFixture, *applicationLocalQuery, *string){
		"other startup": func(_ *replAgent, _ *appLocalFixture, q *applicationLocalQuery, _ *string) {
			q.ID = nativeHash("other")
		},
		"free step": func(_ *replAgent, _ *appLocalFixture, q *applicationLocalQuery, _ *string) {
			q.Step = "DELETE FROM dbo.Probes"
		},
		"ownership step": func(_ *replAgent, _ *appLocalFixture, q *applicationLocalQuery, _ *string) { q.Step = appOwnership },
		"previous is id": func(_ *replAgent, _ *appLocalFixture, q *applicationLocalQuery, _ *string) { q.Previous = q.ID },
		"bad previous":   func(_ *replAgent, _ *appLocalFixture, q *applicationLocalQuery, _ *string) { q.Previous = `..\known` },
		"other adapter": func(_ *replAgent, _ *appLocalFixture, _ *applicationLocalQuery, local *string) {
			*local = p.Grant.Adapter
		},
		"unconfirmed boot": func(a *replAgent, _ *appLocalFixture, _ *applicationLocalQuery, _ *string) {
			a.jobs[spec.ID].boot.State = bootReady
		},
		"restarted windows": func(_ *replAgent, f *appLocalFixture, _ *applicationLocalQuery, _ *string) {
			f.before.Started = now.Add(-time.Second)
		},
		"changed address": func(_ *replAgent, f *appLocalFixture, _ *applicationLocalQuery, _ *string) {
			f.before.Profile.DNS = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, f := newAgent()
			q := applicationLocalQuery{ID: id, Step: appReadShare}
			local := p.Grant.Receiver
			change(a, f, &q, &local)
			if err := a.applicationLocal(ctx, q, local); err == nil || len(f.runs) != 0 {
				t.Fatalf("ran: %v %v", err, f.runs)
			}
		})
	}
}

// Rule 321: the passing words, the scope and the verdict belong together,
// and a saved checksum from before this rule still reads the same.
func TestApplicationLocalResultWordsAndVerdict(t *testing.T) {
	dir := t.TempDir()
	save := func(p applicationProof) applicationProof {
		path := filepath.Join(dir, nativeHash(p))
		returnOK(t, recoverySave(path+".result", applicationResultFile{p, nativeHash(p)}))
		return readApplication(path)
	}
	at := time.Now().UTC()
	if p := save(applicationProof{Binding: nativeHash("b"), At: at, Message: appPassedLocal, Passed: true, Scope: appScopeServer}); !p.Passed || p.verdictFor() != "review" {
		t.Fatal("server check not accepted as Review")
	}
	if p := save(applicationProof{Binding: nativeHash("b"), At: at, Message: appPassed, Passed: true}); !p.Passed || p.verdictFor() != "pass" {
		t.Fatal("network check changed")
	}
	if save(applicationProof{Binding: nativeHash("b"), At: at, Message: appPassedLocal, Passed: true}).Passed ||
		save(applicationProof{Binding: nativeHash("b"), At: at, Message: appPassed, Passed: true, Scope: appScopeServer}).Passed ||
		save(applicationProof{Binding: nativeHash("b"), At: at, Message: appPassed, Passed: true, Scope: "network"}).Passed {
		t.Fatal("words and scope do not have to match")
	}
	if (applicationProof{At: at, Message: appReach + " pending. If interrupted, reconcile writes before proceeding."}).verdictFor() != "" ||
		(applicationProof{At: at, Message: "x failed or unconfirmed. Keep clients blocked and reconcile any writes."}).verdictFor() != "fail" {
		t.Fatal("pending or failed verdict")
	}
	if !strings.Contains(appPassedLocal, "Checked on the server itself; network sign-in not tested") {
		t.Fatal("label")
	}
	steps, _ := applicationPlan(appScopeServer)
	if steps[0] != appReach || steps[len(steps)-1] != appOwnership {
		t.Fatal("ports are not checked first")
	}
	old := applicationProof{Binding: nativeHash("b"), At: at, Message: appPassed, Passed: true}
	if nativeHash(old) != nativeHash(struct {
		Binding string    `json:"binding"`
		At      time.Time `json:"at"`
		Message string    `json:"message"`
		Passed  bool      `json:"passed"`
	}{old.Binding, old.At, old.Message, old.Passed}) {
		t.Fatal("saved network results would no longer verify")
	}
}
