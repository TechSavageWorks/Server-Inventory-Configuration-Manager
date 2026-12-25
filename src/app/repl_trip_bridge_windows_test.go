//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestP7BridgeScope(t *testing.T) {
	prev := tripPlan{ClientDrain: true, Name: "A", Prior: "previous", Agent: "agent", ProtectionIP: "old", Work: "fixed", FallbackBase: "base",
		Retirement: strings.Repeat("a", 64), ReconciledDigest: strings.Repeat("f", 64), ReconciledOperation: "rv123456789abcde"}
	old := tripReview{ID: "old", Plan: nativeHash(prev)}
	p := prev
	p.Prior, p.Name, p.ProtectionIP, p.MediaDir = "current", "B", "new", "next"
	p.Retirement, p.ReconciledOperation, p.ReconciledDigest = "", "", ""
	p.ConfirmedReturn = nativeHash(old)
	if !p.returnMapping(prev, old) {
		t.Fatal("valid closed review")
	}
	for i := 0; i < 13; i++ {
		q, v, o := p, prev, old
		switch i {
		case 0:
			q.Work = "other"
		case 1:
			q.ClientDrain = false
		case 2:
			q.ProtectionIP = v.ProtectionIP
		case 3:
			q.Prior = v.Prior
		case 4:
			q.Name = v.Name
		case 5:
			q.Agent = "alternate"
		case 6:
			q.Retirement = v.Retirement
		case 7:
			q.FallbackBase = ""
		case 8:
			q.ReconciledOperation = v.ReconciledOperation
		case 9:
			v.ConfirmedReturn = p.ConfirmedReturn
		case 10:
			v.ReconciledDigest = ""
		case 11:
			o.ID = "other"
		case 12:
			q.MoveIP = "different"
		}
		if q.returnMapping(v, o) {
			t.Fatalf("accepted changed scope %d", i)
		}
	}
}

func TestP7BridgeDenyReplays(t *testing.T) {
	for _, file := range []string{"return-confirmed.json", "RETURN-OBSERVER-INTENT.json", "return-observer-issued.json"} {
		if tripUnexpectedReturnFile(file, true) || !tripUnexpectedReturnFile(file, false) {
			t.Fatal(file)
		}
	}
	for _, file := range []string{"complete.json", "Move.iso", "return-observer-2", "return-confirmed.json.bak", "return-before-probe.json", "approve-return-test-intent.json", "return-test-ports.json", "return-confirm-client-intent.json", "return-ordinary-intent.json", "approve-return-open-intent.json", "approve-protect-intent.json", "protect-issued.json", "return-open-ports.json", "return-application.json", "return-after-probe.json", "return-serving-power.json"} {
		if !tripUnexpectedReturnFile(file, true) {
			t.Fatal("overlooked", file)
		}
	}
	if tripUnexpectedReturnFile("return-windows-power.json", true) {
		t.Fatal("initial start")
	}
	if (&tripRun{plan: tripPlan{ConfirmedReturn: strings.Repeat("e", 64)}}).checkObserverStart("move", rvRecord{}, tripHost{}) == nil {
		t.Fatal("unexpected move")
	}
}

func TestP7BridgeReceipt(t *testing.T) {
	now := time.Now().UTC()
	start := tripHost{Observer: tripObserver{Name: "client", ID: "observer", State: "Off"}}
	h := start
	h.Observer.State = "Running"
	old := tripReview{At: now.Add(-time.Second), ID: "case", Hardware: h.key(), Observer: h.Observer.ID}
	p := tripPlan{ClientDrain: true, Observer: h.Observer.Name, FallbackBase: "base", ConfirmedReturn: nativeHash(old)}
	b := bootAttempt{Grant: bootGrant{Original: true}, State: bootConfirmed, Evidence: &bootEvidence{}, At: now}
	for i := 0; i < 11; i++ {
		r := tripRun{dir: t.TempDir(), review: old}
		live, q, proof := h, p, b
		action, who := "start", h.Observer.Name
		switch i {
		case 1:
			live.Observer.State = "Off"
		case 2:
			live.Observer.ID = "other"
		case 3:
			action = "stop"
		case 4:
			who = "wrong"
		case 5:
			proof.Grant.Original = false
		case 6:
			proof.Evidence = nil
		case 7:
			proof.At = now.Add(time.Second)
		case 8:
			q.ConfirmedReturn = strings.Repeat("d", 64)
		case 9:
			live.TargetPath = "other"
		}
		events := map[string]any{
			"return-windows-power":   start,
			"return-observer-intent": map[string]string{"action": action, "vm": h.Observer.Name, "disc": "", "before": nativeHash(start)},
			"return-observer-issued": who,
			"return-confirmed":       map[string]any{"grant": nativeHash(b.Grant), "confirmed": b.At, "startup": b.Evidence},
		}
		if i == 10 {
			delete(events, "return-confirmed")
		}
		for key, v := range events {
			if err := r.mark(key, v); err != nil {
				t.Fatal(err)
			}
		}
		if err := tripObserverHistory(r.dir, old, q, live, &proof); (err == nil) != (i == 0) {
			t.Fatalf("receipt %d: %v", i, err)
		}
	}
}

func TestP7BridgeFlush(t *testing.T) {
	for i, want := range []string{"rfr", "r", "rf", "rfr", "", "r", "rf", "rfr"} {
		ctx, cancel := context.WithCancel(context.Background())
		var seq string
		step := func(ch string) error {
			seq += ch
			if i == len(seq) {
				return errors.New("failed")
			}
			if i == 4+len(seq) {
				cancel()
			}
			return nil
		}
		if i == 4 {
			cancel()
		}
		err := tripCommitSettings(ctx, func() error { return step("r") }, func() error { return step("f") })
		cancel()
		if seq != want || (err == nil) != (i == 0) {
			t.Fatalf("commit %d: %q %v", i, seq, err)
		}
	}
}
