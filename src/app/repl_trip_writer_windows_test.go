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

func tripSyntheticWriter(now time.Time) (*tripRun, rvRecord) {
	p := tripPlan{Name: "Drain", Agent: "one", Work: "U:\\lab", MediaDir: "C:\\test", ClientDrain: true, FallbackBase: "U:\\base.vhdx", Original: "Old", Replacement: "New", TestIP: "192.168.1.1"}
	id := strings.Repeat("A", 32)
	source, job := nativeHash("source"), nativeHash("job")
	t := &tripRun{plan: p, server: "S1", moveSum: nativeHash("fallback"), hardware: "host", svc: "service", jobs: map[string]string{"job": job}}
	v := tripReview{At: now.Add(-time.Minute), Plan: nativeHash(p), ID: id, Original: "first", Replacement: "second", Decisions: append([]string(nil), tripDecisions...), Hardware: t.hardware, Service: t.svc, Server: t.server}
	t.review = v
	a := &clientAccess{State: accessReplacement, Choice: t.choice(), Version: 11, JobRevision: job, Hardware: t.initial.Pair.pin(), Source: source}
	k := &rvTakeover{OriginalID: v.Original, ReplacementID: v.Replacement, Owner: "Isolated administrator", Report: id + "-takeover", Rollback: t.moveSum, Common: nativeHash("common")}
	f := &rvReturn{Takeover: k, Boundary: rvBoundary{Job: "job", Host: t.server, Completed: now.Add(-2 * time.Second), Revision: job, Source: source}}
	f.advance(rvReview, "unconfirmed", "", now.Add(-time.Second))
	f.advance(rvReview, "replacement", k.Report, now)
	return t, rvRecord{ID: "operation", Agent: p.Agent, Name: p.Name, Job: "job", Server: t.server, State: rvStateMedia, Access: a, Return: f, CreatedAt: v.At, UpdatedAt: now}
}

func TestP7WriterAdmission(t *testing.T) {
	now := time.Now().UTC()
	ctrl, r := tripSyntheticWriter(now)
	original := nativeHash("first")
	n, e := ctrl.writerNotice(r, original, now)
	if e != nil || n.Writer != accessReplacement || n.Operation != r.ID || n.Store != original {
		t.Fatal("valid sole writer rejected", e)
	}
	for _, tc := range []struct {
		name   string
		change func(*tripRun, *rvRecord)
	}{
		{"closed", func(_ *tripRun, r *rvRecord) { r.Access.State = accessClosed }},
		{"pending", func(_ *tripRun, r *rvRecord) { r.Access.Pending = "stop" }},
		{"old", func(_ *tripRun, r *rvRecord) { r.UpdatedAt = now.Add(-46 * time.Second) }},
		{"future", func(_ *tripRun, r *rvRecord) { r.UpdatedAt = now.Add(time.Second) }},
		{"approval", func(c *tripRun, r *rvRecord) { c.review.Decisions = c.review.Decisions[:2] }},
		{"plan", func(c *tripRun, r *rvRecord) { c.plan.Name = "other" }},
		{"wrong-boundary", func(_ *tripRun, r *rvRecord) { r.Return.Boundary.Revision = nativeHash("changed") }},
		{"fallback", func(c *tripRun, r *rvRecord) { c.moveSum = nativeHash("different") }},
		{"proof-open", func(c *tripRun, r *rvRecord) { c.early = &tripEarlyProof{} }},
		{"missing", func(_ *tripRun, r *rvRecord) { r.Access = nil }},
		{"writer", func(_ *tripRun, r *rvRecord) { r.Return.Writer = "original" }},
		{"held", func(_ *tripRun, r *rvRecord) { r.Return.Hold = "review" }},
		{"repeated", func(_ *tripRun, r *rvRecord) { r.Return.advance(rvReview, "replacement", "extra", now) }},
		{"other-guest", func(_ *tripRun, r *rvRecord) { r.Return.Takeover.ReplacementID = "different" }},
		{"other-review", func(_ *tripRun, r *rvRecord) { r.Return.Takeover.Report = "another" }},
		{"manual", func(c *tripRun, r *rvRecord) { c.plan.ClientDrain = false; c.review.Plan = nativeHash(c.plan) }},
		{"supplement", func(c *tripRun, r *rvRecord) { c.confirmation = &tripConfirmation{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := tripSyntheticWriter(now)
			tc.change(c, &r)
			if _, e := c.writerNotice(r, original, now); e == nil {
				t.Fatal("changed ownership or evidence accepted")
			}
		})
	}
	r.Media = "return.iso"
	r.Sealed = []byte("fixture")
	r.Thumbprint = "fixture"
	ready, err := ctrl.writerNotice(r, nativeHash("second"), now)
	ready.Image = nativeHash("image")
	if err != nil || !ready.sealedFrom(n) || ready.sealedFrom(ready) || n.sealedFrom(ready) {
		t.Fatal("wrong sealed transition", err)
	}
	prev := n
	prev.Store = ready.Store
	if ready.sealedFrom(prev) {
		t.Fatal("unchanged store accepted")
	}
	r.Access.Version++
	if tripWriterBinding(r) == n.Binding {
		t.Fatal("changed access accepted")
	}
	ready.Binding = tripWriterBinding(r)
	if ready.sealedFrom(n) {
		t.Fatal("unrelated save accepted")
	}
}

func TestP7WriterSnapshot(t *testing.T) {
	now := time.Now().UTC()
	_, r := tripSyntheticWriter(now)
	s := rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	if _, _, e := tripWriterSnapshot(s.path, r); e == nil {
		t.Fatal("absent proof accepted")
	}
	if e := s.Put(r); e != nil {
		t.Fatal(e)
	}
	if got, h, e := tripWriterSnapshot(s.path, r); e != nil || !recoveryDigest(h) || got.ID != r.ID {
		t.Fatal("saved proof rejected", e)
	}
	other := rvClone(r)
	other.Return.Hold = "hold"
	if _, _, e := tripWriterSnapshot(s.path, other); e == nil {
		t.Fatal("changed return accepted")
	}
	if err := os.WriteFile(s.path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, e := tripWriterSnapshot(s.path, r); e == nil {
		t.Fatal("corrupt proof accepted")
	}
}

func TestP7WriterCheckJoin(t *testing.T) {
	a, b := errors.New("proof"), errors.New("inventory")
	left, right := make(chan struct{}), make(chan struct{})
	err := tripJoinWriterChecks(context.Background(), true, func() error {
		close(left)
		select {
		case <-right:
			return a
		case <-time.After(3 * time.Second):
			return errAccessDrift
		}
	}, func() error {
		close(right)
		select {
		case <-left:
			return b
		case <-time.After(3 * time.Second):
			return errAccessDrift
		}
	})
	if !errors.Is(err, a) || !errors.Is(err, b) {
		t.Fatal("lost or serialized check", err)
	}
	err = tripJoinWriterChecks(context.Background(), false, func() error { return a }, func() error { t.Fatal("serial check after error"); return nil })
	if !errors.Is(err, a) {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	unused := func() error { t.Fatal("continued after cancel"); return nil }
	if !errors.Is(tripJoinWriterChecks(ctx, true, unused, unused), context.Canceled) {
		t.Fatal("cancellation lost")
	}
	if e := tripJoinWriterChecks(context.Background(), true, func() error { return nil }, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
}

func TestP7WriterDiscScope(t *testing.T) {
	ctrl, _ := tripSyntheticWriter(time.Now().UTC())
	ctrl.dir = filepath.Join(ctrl.plan.Work, ctrl.review.ID)
	if _, err := ctrl.disposablePath("return", false); err == nil {
		t.Fatal("return is not disposable")
	}
	for _, tag := range []string{"move", "protect"} {
		if p, e := ctrl.disposablePath(tag, false); e != nil || p != filepath.Join(ctrl.dir, tag+".iso") {
			t.Fatal("original placement changed")
		}
	}
	ctrl.plan.ProtectOnMediaVolume = true
	if !ctrl.plan.validProtectionVolume() {
		t.Fatal("private capacity option")
	}
	if _, e := ctrl.disposablePath("protect", false); e == nil {
		t.Fatal("unreviewed location")
	}
	ctrl.plan.MediaDir = ctrl.plan.Work
	if ctrl.plan.validProtectionVolume() {
		t.Fatal("same volume")
	}
	ctrl.plan.MediaDir = "C:\\test"
	ctrl.plan.ClientDrain = false
	if ctrl.plan.validProtectionVolume() {
		t.Fatal("ordinary plan")
	}
}
