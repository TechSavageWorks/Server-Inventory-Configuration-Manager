//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tripFixturePin(t *testing.T) (tripBlockFixture, *tripRun) {
	t.Helper()
	a := newTripBlockFixture(t, 89)
	a.p.ClientDrain = true
	ctx := context.Background()
	x, err := a.p.buildIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev := tripReview{ID: "isolated", At: time.Now().UTC()}
	hold := &tripBootPin{run: rev.ID, scope: nativeHash(rev), plan: a.p}
	run := &tripRun{ctx: ctx, review: rev, plan: a.p, dir: filepath.Dir(a.out), warm: hold}
	t.Cleanup(run.closeEarly)
	sum, err := a.p.saveForBoot(ctx, a.src, a.out, x, hold)
	if err != nil || sum != a.sum {
		t.Fatal(sum, err)
	}
	run.moveSum = sum
	if run.pinStatus() != nil || run.early != nil {
		t.Fatal("disk verification started before boot")
	}
	return a, run
}

func tripFixtureLocks(t *testing.T, a tripBlockFixture) {
	t.Helper()
	// Each name must stay fixed, even when the destination does not exist.
	for _, path := range []string{a.src, a.out, a.base} {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			f.Close()
			t.Fatal("write not denied")
		}
		if err := os.Rename(path, path+".moved"); err == nil {
			t.Fatal("rename not denied")
		}
	}
}

func TestP7PinnedRetainsOriginalThroughStartup(t *testing.T) {
	a, r := tripFixturePin(t)
	tripFixtureLocks(t, a)
	if r.beginReturnCheck(a.src) == nil {
		t.Fatal("legacy double start")
	}
	if err := r.beginAfterBoot(a.src); err != nil {
		t.Fatal(err)
	}
	if r.beginAfterBoot(a.src) == nil || r.warm != nil || r.early == nil {
		t.Fatal("accepted reuse")
	}
	<-r.early.done
	if err := r.early.status(); err != nil {
		t.Fatal(err)
	}
	tripFixtureLocks(t, a)
	if e := r.takeProof(a.src, a.out, a.sum); e != nil {
		t.Fatal(e)
	}
	if r.takeProof(a.src, a.out, a.sum) == nil {
		t.Fatal("ticket reused")
	}
	if err := a.p.requireFallback(r.ctx, a.out, a.sum, nil); err != nil {
		t.Fatal(err)
	}
	f, e := os.OpenFile(a.src, os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
}
func TestP7PinnedRefusesChangedInputs(t *testing.T) {
	a, r := tripFixturePin(t)
	if r.beginAfterBoot(a.base) == nil {
		t.Fatal("base cannot be the original")
	}
	if e := r.pinStatus(); e != nil {
		t.Fatal(e)
	}
	r.review.ID = "another"
	if r.beginAfterBoot(a.src) == nil {
		t.Fatal("wrong run")
	}
	r.review.ID = "isolated"
	r.review.Hardware = "other"
	if r.beginAfterBoot(a.src) == nil {
		t.Fatal("wrong review")
	}
	r.review.Hardware = ""
	r.plan.FallbackZIPMiB++
	if r.beginAfterBoot(a.src) == nil {
		t.Fatal("changed plan")
	}
	r.plan = a.p
	r.moveSum = strings.Repeat("b", 64)
	if r.beginAfterBoot(a.src) == nil {
		t.Fatal("changed checksum")
	}
	r.moveSum = a.sum
	r.warm.locked.base.file.Close()
	if r.pinStatus() == nil || r.beginAfterBoot(a.src) == nil {
		t.Fatal("lost read lock")
	}
}
func TestP7PinnedRejectsStoredMismatch(t *testing.T) {
	a, r := tripFixturePin(t)
	r.warm.packed = strings.Repeat("0", 64)
	if err := r.beginAfterBoot(a.src); err == nil || r.warm == nil || r.early != nil {
		t.Fatal("missing digest allowed")
	}
	r.warm.packed = strings.Repeat("9", 64)
	if err := r.beginAfterBoot(a.src); err != nil {
		t.Fatal(err)
	}
	if err := r.takeProof(a.src, a.out, a.sum); err == nil {
		t.Fatal("bad ZIP digest accepted")
	}
	if r.early != nil {
		t.Fatal("mismatched check retained")
	}
}
func TestP7PinnedRejectsOriginalMismatch(t *testing.T) {
	a, r := tripFixturePin(t)
	r.warm.sum = strings.Repeat("e", 64)
	r.moveSum = r.warm.sum
	if e := r.beginAfterBoot(a.src); e != nil {
		t.Fatal(e)
	}
	if r.takeProof(a.src, a.out, r.moveSum) == nil {
		t.Fatal("mismatched source accepted")
	}
}
func TestP7PinnedCancellationAndHold(t *testing.T) {
	a, r := tripFixturePin(t)
	ctx, cancel := context.WithCancel(r.ctx)
	r.ctx = ctx
	cancel()
	if r.beginAfterBoot(a.src) == nil || r.early != nil {
		t.Fatal("cancelled check started")
	}
	r.closeEarly()
	r.closeEarly()
	for _, name := range []string{a.src, a.out, a.base} {
		if err := os.Rename(name, name+".closed"); err != nil {
			t.Fatal(err)
		}
	}
}
func TestP7PinnedCannotBypassFullDecode(t *testing.T) {
	a := newTripBlockFixture(t, 81)
	a.p.ClientDrain = true
	a.save(t)
	src, e := tripReadDisk(a.src, false)
	if e != nil {
		t.Fatal(e)
	}
	defer src.file.Close()
	// Break an unchanged reference block before accepting custody.
	if err := os.Chmod(a.base, 0600); err != nil {
		t.Fatal(err)
	}
	a.ref[8] ^= 1
	tripBlockFile(t, a.base, a.ref)
	if err := os.Chmod(a.base, 0400); err != nil {
		t.Fatal(err)
	}
	p := tripBootPin{plan: a.p, run: "run", scope: strings.Repeat("b", 64)}
	if p.receive(context.Background(), a.p, src, a.out, a.sum) == nil || p.locked != nil || p.src != nil {
		t.Fatal("corrupt base accepted")
	}
}
func tripPinSample(now time.Time) tripDrainReceipt {
	return tripDrainReceipt{Run: "run", Tag: "move", Scope: strings.Repeat("a", 64), Owner: "A", Job: "job", Request: strings.Repeat("c", 64), Stable: 3, Count: 17, NoHandles: true, Closed: true, NoPending: true, NoErrors: true, LastAck: now.Add(-2 * time.Second), At: now}
}
func TestP7PinnedReceiptGuards(t *testing.T) {
	now := time.Now().UTC()
	start := now.Add(-time.Second)
	v := tripPinSample(now)
	if !v.matches(v, start, now) {
		t.Fatal("valid client handoff refused")
	}
	for i, edit := range []func(*tripDrainReceipt){
		func(p *tripDrainReceipt) { p.Run = "x" },
		func(p *tripDrainReceipt) { p.Scope = "x" },
		func(p *tripDrainReceipt) { p.Job = "x" },
		func(p *tripDrainReceipt) { p.Tag = "return" },
		func(p *tripDrainReceipt) { p.Owner = "B" },
		func(p *tripDrainReceipt) { p.Request = "x" },
		func(p *tripDrainReceipt) { p.NoPending = false },
		func(p *tripDrainReceipt) { p.NoHandles = false },
		func(p *tripDrainReceipt) { p.NoErrors = false },
		func(p *tripDrainReceipt) { p.Closed = false },
		func(p *tripDrainReceipt) { p.Count = 0 },
		func(p *tripDrainReceipt) { p.Stable = 2 },
		func(p *tripDrainReceipt) { p.LastAck = now.Add(time.Second) },
		func(p *tripDrainReceipt) { p.LastAck = now.Add(-2 * time.Minute) },
		func(p *tripDrainReceipt) { p.At = now.Add(time.Second) },
		func(p *tripDrainReceipt) { p.At = start.Add(-time.Millisecond) },
	} {
		x := v
		edit(&x)
		if x.matches(v, start, now) {
			t.Fatal("refusal missing", i)
		}
	}
	if v.matches(v, start, now.Add(31*time.Second)) || v.matches(v, start.Add(-3*time.Minute), now) {
		t.Fatal("stale receipt accepted")
	}
}
func TestP7PinnedFileBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "move-client-drain.receipt")
	d := tripPinSample(time.Now().UTC())
	start := d.At.Add(-time.Second)
	p, e := json.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	for i, b := range [][]byte{nil, []byte("not a receipt"), p[:7], append(append([]byte{}, p...), []byte("{}")...), make([]byte, 4097), p} {
		name := path + string(rune('a'+i))
		if err := os.WriteFile(name, b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, e := tripReadQuiet(name, d, start); e == nil {
			t.Fatal("writable receipt accepted")
		}
		if err := os.Chmod(name, 0400); err != nil {
			t.Fatal(err)
		}
		got, e := tripReadQuiet(name, d, start)
		if i < 5 && e == nil || i == 5 && (e != nil || got != d) {
			t.Fatal("validation", i, e)
		}
	}
}
func TestP7PinnedPlanBinding(t *testing.T) {
	old := tripPlan{}
	revised := old
	revised.ClientDrain = true
	if nativeHash(revised) == nativeHash(old) || revised.validate() == nil {
		t.Fatal("scope was not reviewed")
	}
	if err := (&tripRun{plan: old}).clientQuiet(nil, replJobView{}); err != nil {
		t.Fatal(err)
	}
	if err := (&tripRun{plan: revised}).clientQuiet(nil, replJobView{}); err == nil {
		t.Fatal("unreviewed checkpoint")
	}
}
