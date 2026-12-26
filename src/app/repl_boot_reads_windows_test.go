//go:build windows

package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestP7BootReads(t *testing.T) {
	now := time.Now()
	entered := make(chan struct{})
	gate := make(chan struct{})
	good := &bootEvidence{Result: bootIntact}
	r, p, e := bootJoinReads(context.Background(), true, func() (bootReply, error) {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("no overlap")
		}
		close(gate)
		return bootReply{OK: true}, nil
	}, func() (*bootEvidence, error) { close(entered); <-gate; return good, nil })
	if !r.OK || e != nil || p.at.Before(now) {
		t.Fatal("incomplete pair")
	}
	a := &bootAttempt{State: bootWaiting}
	valid := func(v *bootEvidence) bool { return v == good }
	when := p.at
	if v, e, ok := p.take(when, a, valid); !ok || e != nil || v != good {
		t.Fatal("valid read")
	}
	if _, _, ok := p.take(when, a, valid); ok {
		t.Fatal("reused")
	}
	for _, bus := range []bootReply{{}, {OK: true, Ready: "challenge"}, {OK: true, Note: "notice"}, {OK: true, Answer: "answer"}} {
		_, x, _ := bootJoinReads(context.Background(), true, func() (bootReply, error) { return bus, nil }, func() (*bootEvidence, error) { return good, nil })
		if !x.at.IsZero() {
			t.Fatal("challenge or refusal")
		}
	}
	for _, age := range []time.Duration{-time.Second, 6 * time.Second} {
		x := bootFreshRead{good, nil, when}
		if got, _, _ := x.take(when.Add(age), a, valid); got != nil {
			t.Fatal("freshness")
		}
	}
	for _, b := range []*bootAttempt{nil, {State: bootWaiting, Permit: "permit"}, {State: bootVerifying}, {State: bootWaiting, RequestedBootMS: 1}} {
		x := bootFreshRead{good, nil, when}
		if v, _, _ := x.take(when, b, valid); v != nil {
			t.Fatal("wrong scope")
		}
	}
	for _, x := range []bootFreshRead{{nil, nil, when}, {good, errors.New("pending"), when}, {&bootEvidence{Result: bootApplied}, nil, when}, {good, nil, when}} {
		if v, e, ok := x.take(when, a, func(*bootEvidence) bool { return false }); v != nil || e == nil || !ok {
			t.Fatal("accepted failure")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, x, err := bootJoinReads(ctx, true, func() (bootReply, error) { cancel(); return bootReply{OK: true}, nil }, func() (*bootEvidence, error) { return good, nil })
	if err == nil || x.evidence != nil {
		t.Fatal("cancelled")
	}
	_, x, err = bootJoinReads(context.Background(), false, func() (bootReply, error) { return bootReply{OK: true}, nil }, func() (*bootEvidence, error) { t.Fatal("public branch used lab path"); return nil, nil })
	if err != nil || !x.at.IsZero() {
		t.Fatal("serial path")
	}
}
