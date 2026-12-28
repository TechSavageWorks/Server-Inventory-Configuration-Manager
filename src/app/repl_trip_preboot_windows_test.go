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

type tripPreBootFixture struct {
	run   *tripRun
	old   tripReview
	r     rvRecord
	watch bootWatch
	dir   string
	path  string
}

func newTripPreBootFixture(t *testing.T) tripPreBootFixture {
	t.Helper()
	root := tripBlockTempDir(t)
	parent := filepath.Join(root, "earlier")
	now := time.Now().UTC().Truncate(time.Second)
	first := now.Add(-13 * time.Hour)
	at := func(s int) time.Time { return first.Add(time.Duration(s) * time.Second) }
	original := tripPlan{Original: "oak", Replacement: "birch", TestIP: "192.0.2.30", Observer: "witness",
		MoveIP: "192.0.2.41", ReturnIP: "192.0.2.42", ProtectionIP: "192.0.2.43",
		Name: "Old", Work: filepath.Join(parent, "run"), MediaDir: filepath.Join(parent, "media"),
		Prior: "rv11111111111111", Agent: "agent", ClientDrain: true, FallbackBase: filepath.Join(root, "base.vhdx"),
		FallbackBaseSHA: nativeHash("base"), FallbackZIPMiB: 40}
	data := tripSynthetic("")
	returnOK(t, data.validate())
	prior := map[string]string{"manual": nativeHash("paused")}
	x, _, _ := isolationFixture()
	r, pair, _ := bootWatchFixture(t, false)
	r.ID, r.Name, r.Sealed, r.Media = "rv22222222222222", original.Name, nil, ""
	a := r.Access
	a.Choice.Applications, a.Choice.TCP, a.Choice.UDP = true, "445,1433", ""
	host := tripHost{Pair: a.desired(x.actual, r.ID, accessClosed), Observer: tripObserver{ID: "third", State: "Off"},
		SourcePath: "one.vhdx", TargetPath: "two.vhdx"}
	host.Pair.Original.Power = "Off"
	v := tripReview{At: first, ID: strings.Repeat("A", 32), Plan: nativeHash(original), Jobs: stoppedIDs(prior),
		Live: nativeHash(data), Service: bootPairID(pair), Hardware: host.key(), Original: "one", Replacement: "two",
		Observer: "third", Server: r.Server, Decisions: tripDecisions}
	dir := filepath.Join(original.Work, v.ID)
	returnOK(t, os.MkdirAll(dir, 0700))
	g := a.Startup.Grant
	g.Operation, g.Issued = r.ID, at(342)
	g.Rehearsal = nativeHash(tripDispatch{Review: nativeHash(v), Operation: r.ID, Revision: a.JobRevision, At: first})
	a.Dispatched, a.Version = at(341), 6
	a.Startup = &bootAttempt{Grant: g, State: bootWaiting, At: g.Issued}
	dead := g.Issued.Add(bootWindow)
	end := &bootAttempt{Grant: g, State: bootAttention, At: dead.Add(time.Second), Message: bootHelp}
	b := rvBoundary{Host: r.Server, Job: r.Job, Source: a.Source, Revision: a.JobRevision, Round: 2,
		Target: nativeHash("receiver"), Disks: nativeHash("volume"), Destinations: nativeHash("disk"),
		Point: at(353), Completed: at(359)}
	seen := &replSeenJob{Boundary: &b, CutoverAt: b.Completed, Identities: map[string]string{"0": "disk"}}
	timing := vmFinalTiming{Read: host.Pair.Original.Size, Changed: 1, Measure: vmFinalMeasure{Checked: 1, Rechecked: 1,
		Concurrent: true, Source: &vmSweepStats{Read: 1}, Target: &vmSweepStats{Read: 1}}}
	w := bootWatch{Pair: v.Service, Plan: bootWatchPlan(r), Startup: *end, Receipt: seen, FinalDisk: &timing}
	ref := strings.Repeat("C", 32) + "-retire-held"
	a.Events = []accessEvent{
		{At: at(301), State: "pending-original", Reference: v.ID + "-isolate"},
		{At: at(302), State: accessOriginal, Reference: v.ID + "-isolate"},
		{At: at(338), State: "pending-blocked"}, {At: at(340), State: accessClosed},
		{At: at(343), State: "startup-waiting"}, {At: at(344), State: "forward-request"},
		{At: dead.Add(2 * time.Second), State: "startup-attention"},
		{At: dead.Add(4 * time.Second), State: "pending-removed", Reference: ref},
		{At: dead.Add(5 * time.Second), State: accessRemoved, Reference: ref},
	}
	r.State, a.State, a.Version, a.Startup = rvStateCancelled, accessRemoved, 9, end
	a.Startup.At, r.UpdatedAt = dead.Add(3*time.Second), dead.Add(6*time.Second)
	p := original
	p.Name, p.Work, p.MediaDir = "Next", filepath.Join(root, "next", "run"), filepath.Join(root, "newmedia")
	p.MoveIP, p.ReturnIP, p.ProtectionIP = "192.0.2.51", "192.0.2.52", "192.0.2.53"
	p.Retirement, p.ReconciledOperation, p.ReconciledDigest = nativeHash(v), r.ID, nativeHash(r)
	p.ClosedHistory = "earlier"
	app := &application{}
	app.reverse.watchDir = t.TempDir()
	c := &replConsole{seen: map[string]*replSeenJob{r.Agent + "|" + r.Job: seen}}
	path := bootWatchPath(app.bootWatchDir(), g)
	hashes := map[string]string{}
	write := func(name, path string, input any) {
		raw, err := json.Marshal(input)
		returnOK(t, err)
		tripBlockFile(t, path, raw)
		hashes[name] = tripBlockHash(raw)
	}
	write("watch", path, w.file())
	write("plan.json", filepath.Join(parent, "plan.json"), original)
	iso := []byte("isolated image")
	tripBlockFile(t, filepath.Join(dir, "move.iso"), iso)
	hashes["move.iso"] = tripBlockHash(iso)
	off := host
	off.Pair.Replacement.Power = "Off"
	entries := map[string]any{
		"authorized": v, "initial-jobs": prior, "initial-inventory": data,
		"move-media":               map[string]string{"sha256": hashes["move.iso"], "identity": nativeHash("media"), "address": original.MoveIP},
		"move-saved":               map[string]string{"job": r.Job, "revision": g.Revision},
		"move-client-drain-intent": map[string]string{"owner": original.Original, "job": r.Job, "revision": g.Revision, "lockedMedia": hashes["move.iso"]},
		"move-isolated":            map[string]any{"job": r.Job, "operation": r.ID, "version": 2},
		"move-readiness":           rdyResult{Agent: r.Agent, Job: r.Job, Revision: nativeHash("review")[:16], Decision: rdyReady, Evaluated: at(329)},
		"move-cutover-intent":      map[string]string{"id": r.Job, "operation": r.ID, "revision": nativeHash("review")[:16]},
		"move-drained":             data, "move-sent": map[string]any{"job": r.Job, "issued": g.Issued, "grant": nativeHash(g)},
		"move-receipt": b, "move-readback": timing, "move-drained-owner-power": host, "move-off-power": off,
		"held": map[string]string{"last": "move-boot-order", "reason": errBootService.Error()},
	}
	for i, key := range strings.Fields(tripPreBootOrder) {
		e, ok := entries[key]
		if !ok {
			e = "retained"
		}
		when := at(10 * (i + 1))
		if key == "move-client-drain-checked" {
			e = tripDrainReceipt{Run: v.ID, Scope: nativeHash(v), Tag: "move", Owner: original.Original, Job: r.Job,
				Count: 3, Stable: 3, Closed: true, NoHandles: true, NoPending: true, NoErrors: true,
				LastAck: at(279), At: at(285), Request: hashes["move-client-drain-intent.json"]}
			file := filepath.Join(dir, "move-client-drain.receipt")
			write(filepath.Base(file), file, e)
			returnOK(t, os.Chmod(file, 0400))
			t.Cleanup(func() { _ = os.Chmod(file, 0600) })
		}
		raw, err := json.Marshal(e)
		returnOK(t, err)
		name := key + ".json"
		write(name, filepath.Join(dir, name), tripPreBootEvent{Run: v.ID, Scope: nativeHash(v), Event: key, UTC: when, Evidence: raw})
	}
	p.PreBootProof = nativeHash(hashes)
	run := &tripRun{ctx: context.Background(), app: app, c: c, plan: p, review: tripReview{At: now}}
	return tripPreBootFixture{run: run, old: v, r: r, watch: w, dir: dir, path: path}
}

func (f tripPreBootFixture) verifies() bool {
	return f.run.closedProofFor(f.r, f.old, f.old.ID, f.run.review.At)
}

func TestP7PreBootNeedsTerminalExpiry(t *testing.T) {
	f := newTripPreBootFixture(t)
	ok := func(r rvRecord, w bootWatch) bool { return tripPreBootExpiry(r, f.old, f.run.review.At, w) }
	if !ok(f.r, f.watch) || !f.verifies() {
		t.Fatal("fully retired, expired history refused")
	}
	for i, change := range []func(*bootAttempt){
		func(b *bootAttempt) { b.State = bootWaiting },
		func(b *bootAttempt) { b.State = bootConfirmed },
		func(b *bootAttempt) { b.State = bootChallenge },
		func(b *bootAttempt) { b.Permit = "outstanding" },
		func(b *bootAttempt) { b.RequestedBootMS = 1 },
		func(b *bootAttempt) { b.Evidence = &bootEvidence{Result: bootIntact} },
		func(b *bootAttempt) { b.At = b.Grant.Issued.Add(bootWindow - time.Nanosecond) },
		func(b *bootAttempt) { b.Message = errBootService.Error() },
		func(b *bootAttempt) { b.Grant.Original = true },
		func(b *bootAttempt) { b.Grant.Rehearsal = nativeHash("other") },
	} {
		q, w := rvClone(f.r), f.watch
		change(q.Access.Startup)
		change(&w.Startup)
		if ok(q, f.watch) || ok(f.r, w) || ok(q, w) {
			t.Fatal("trusted pending, mismatched or consumed startup", i)
		}
	}
	for i := range f.r.Access.Events {
		q := rvClone(f.r)
		q.Access.Events[i].State = "different"
		if ok(q, f.watch) {
			t.Fatal("changed access sequence", i)
		}
	}
	q := rvClone(f.r)
	q.Access.Events[7].Reference, q.Access.Events[8].Reference = f.old.ID+"-retire-held", f.old.ID+"-retire-held"
	if ok(q, f.watch) {
		t.Fatal("used the original authority for retirement")
	}
}

func TestP7PreBootSeparatePlan(t *testing.T) {
	f := newTripPreBootFixture(t)
	for i, change := range []func(*tripPlan){
		func(p *tripPlan) { p.PreBootProof = "" },
		func(p *tripPlan) { p.PreBootProof = nativeHash("changed") },
		func(p *tripPlan) { p.Retirement = nativeHash("changed") },
		func(p *tripPlan) { p.ReconciledOperation = "" },
		func(p *tripPlan) { p.ClosedHistory = "" },
		func(p *tripPlan) { p.ClosedHistory = ".." },
		func(p *tripPlan) { p.MoveIP = "192.0.2.43" },
		func(p *tripPlan) { p.Name = "OLD" },
		func(p *tripPlan) { p.MediaDir = filepath.Join(filepath.Dir(filepath.Dir(f.dir)), "media") },
		func(p *tripPlan) { p.Original, p.Replacement = p.Replacement, p.Original },
		func(p *tripPlan) { p.ClientDrain = false },
		func(p *tripPlan) { p.Agent = "different" },
		func(p *tripPlan) { p.FallbackBase = "another.vhdx" },
		func(p *tripPlan) { p.ConfirmedReturn = nativeHash("previous") },
	} {
		run := *f.run
		change(&run.plan)
		candidate := f
		candidate.run = &run
		if candidate.verifies() {
			t.Fatal("accepted changed or missing plan scope", i)
		}
	}
	if !f.verifies() {
		t.Fatal("unexpected change during read-only checks")
	}
}

func TestP7PreBootRejectsLaterIntent(t *testing.T) {
	f := newTripPreBootFixture(t)
	if !f.verifies() {
		t.Fatal("invalid starting evidence")
	}
	for _, name := range []string{"move-boot-order-intent", "approve-move-restart-intent", "move-start-issued", "move-test-only-intent", "complete"} {
		path := filepath.Join(f.dir, name+".json")
		tripBlockFile(t, path, []byte("{}"))
		if f.verifies() {
			t.Fatal("accepted a later event", name)
		}
		returnOK(t, os.Remove(path))
	}
	for _, ext := range []string{".network", ".restart"} {
		tripBlockFile(t, f.path+ext, []byte("{}"))
		if f.verifies() {
			t.Fatal("ignored a separate claim", ext)
		}
		returnOK(t, os.Remove(f.path+ext))
	}
	f.run.c.seenDirty = true
	if f.verifies() {
		t.Fatal("trusted uncommitted console receipt")
	}
	f.run.c.seenDirty = false
	if !f.verifies() {
		t.Fatal("unexpected change in sealed history")
	}
	ctx, stop := context.WithCancel(f.run.ctx)
	f.run.ctx = ctx
	stop()
	if f.verifies() {
		t.Fatal("accepted cancelled inspection")
	}
}

func TestP7PreBootBindsEveryRecord(t *testing.T) {
	f := newTripPreBootFixture(t)
	for _, name := range []string{"move.iso", "move-readback.json", "initial-jobs.json", "move-client-drain.receipt", "move-off-power.json", "held.json", "setup-standard-client.json"} {
		target := filepath.Join(f.dir, name)
		raw, e := os.ReadFile(target)
		returnOK(t, e)
		info, e := os.Stat(target)
		returnOK(t, e)
		returnOK(t, os.Chmod(target, 0600))
		tripBlockFile(t, target, append(raw, ' '))
		returnOK(t, os.Chmod(target, info.Mode()))
		if f.verifies() {
			t.Fatal("accepted changed bytes", name)
		}
		returnOK(t, os.Chmod(target, 0600))
		tripBlockFile(t, target, raw)
		returnOK(t, os.Chmod(target, info.Mode()))
	}
	if !f.verifies() {
		t.Fatal("expected original evidence")
	}
	returnOK(t, os.Remove(filepath.Join(f.dir, "move-leave-intent.json")))
	if f.verifies() {
		t.Fatal("accepted missing intent")
	}
}
