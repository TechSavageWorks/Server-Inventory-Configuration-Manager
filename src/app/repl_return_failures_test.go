package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Start each fault with a fresh console, agents, receiver pair and
// independent observer. Do not disconnect a host interface or power off
// a real guest. All agent and receiver traffic stays on loopback.
func TestGuidedReturnFailureTrials(t *testing.T) {
	for _, fault := range []string{"network-loss", "partial-copy", "replacement-shutdown", "partial-verification"} {
		t.Run(fault, func(t *testing.T) {
			pair, _, _ := isolationFixture()
			runServerRoundTrip(t, false, &returnFailureTrial{fault: fault, pair: pair})
		})
	}
}

type returnFailureTrial struct {
	fault string
	pair  *isolatedPair
	grant bootGrant

	checkpoint string
	point      time.Time
	written    int64
}

// Interpret each simulated adapter's highest matching rule independently
// of clientAccess.exact. Live traffic needs separate lab validation.
func (x *returnFailureTrial) checkClients(t *testing.T, testIP, tester, ordinary string) {
	t.Helper()
	for client, want := range map[string]string{testIP: tester, "192.0.2.31": ordinary} {
		for _, port := range []string{"445", "1433"} {
			for role, node := range map[string]accessNode{accessOriginal: x.pair.actual.Original, accessReplacement: x.pair.actual.Replacement} {
				allow, weight := true, 0
				for _, rule := range node.Rules {
					f := strings.Split(rule, "|")
					if len(f) != 5 {
						t.Fatal("invalid rule", rule)
					}
					n, err := strconv.Atoi(f[0])
					returnOK(t, err)
					if f[2] == "TCP" && f[3] == port && (f[4] == "ANY" || f[4] == client+"/32") && n > weight {
						allow, weight = f[1] == "Allow", n
					}
				}
				if allow != (role == want) {
					t.Fatalf("client %s to %s on %s, permitted %v, expected owner %q", client, role, port, allow, want)
				}
			}
		}
	}
}

// Exercise every normal request attempt on the interrupted disk, with
// shorter waits between them so the failure fits the test budget.
func (x *returnFailureTrial) sink(ctx context.Context, link replReceiverLink, target string) (replSink, error) {
	sink, err := newVMRemoteSink(ctx, link.Address, link.Thumbprint, link.Code, target)
	if err != nil {
		return nil, err
	}
	sink.delay = 10 * time.Millisecond
	return sink, nil
}

func (x *returnFailureTrial) bind(g *bootGrant) {
	p := x.pair.actual
	g.Adapter, g.Receiver = accessMAC(p.Original.MAC), accessMAC(p.Replacement.MAC)
	if g.Original {
		g.Adapter, g.Receiver = g.Receiver, g.Adapter
	}
	x.grant = *g
}

func (x *returnFailureTrial) takeover(t *testing.T, r *rvRecord, a, b *tripDisk) {
	t.Helper()
	_, plan, _ := isolationFixture()
	g := x.grant
	n := sampleBootNetwork()
	ac := plan.Access
	ac.Choice.Restore, ac.Choice.Applications, ac.Choice.TCP = true, true, "445,1433"
	ac.Profile, ac.JobRevision, ac.Source = &n, g.Revision, g.Source
	ac.OriginalDisk, ac.ReplacementDisk = nativeHash(a.id), nativeHash(b.id)
	x.pair.actual.Original.Size, x.pair.actual.Replacement.Size = a.Size(), b.Size()
	ac.Hardware = x.pair.actual.pin()
	ac.State, ac.Dispatched = accessReplacement, g.Issued
	ac.record(accessReplacement, "first client check")
	ac.Startup = &bootAttempt{Grant: g, State: bootConfirmed, At: time.Now().UTC(), Evidence: &bootEvidence{Tag: g.Tag, Result: bootIntact, Profile: g.Profile, Started: time.Now().UTC().Add(-time.Millisecond)}}
	r.ID, r.Access = g.Operation, ac
	x.pair.actual = ac.desired(x.pair.actual, r.ID, accessReplacement)
	if !ac.startupOK(accessReplacement) || !ac.exact(x.pair.actual, r.ID, accessReplacement) {
		t.Fatal("invalid starting owner")
	}
	x.checkClients(t, ac.Choice.TestIP, accessReplacement, accessReplacement)
}

func (x *returnFailureTrial) recordCheckpoint(t *testing.T, job replJobView, a, b *tripDisk) {
	t.Helper()
	v := job.Status
	if v.RoundSeq != 2 || !v.returnReady("") || rvVerifiedBoundary(job, "test", false) == nil || !a.sameImages(b) {
		t.Fatal("expected matching disks and a verified reverse checkpoint")
	}
	x.checkpoint, x.point, x.written = nativeHash(v.Checkpoint), v.RecoveryPoint, a.written
}

func (x *returnFailureTrial) checkFailure(t *testing.T, job replJobView, a, b *tripDisk) {
	t.Helper()
	v := job.Status
	if !job.Spec.ReviewOnInterrupt || v.State != replStatePaused || v.LastError == "" || v.Consistent || !v.NextRun.IsZero() || !v.RescanNext ||
		!recoveryDigest(v.ReturnPause) || rvVerifiedBoundary(job, "test", false) != nil || bytes.Equal(a.data, b.data) {
		t.Fatalf("failure produced a usable copy or scheduled retry: %s / %s", v.Message, v.LastError)
	}
	if x.fault == "partial-verification" {
		if v.RoundSeq != 3 || v.Checkpoint == nil || nativeHash(v.Checkpoint) != x.checkpoint || !x.point.Equal(v.RecoveryPoint) ||
			a.writes != a.armWrites+1 || a.written <= x.written || v.returnReady("") {
			t.Fatal("expected one partial write and the unchanged, ineligible previous checkpoint")
		}
		t.Logf("Interrupted verification after %d more bytes. Checkpoint 2 retained, return blocked.", a.written-x.written)
		return
	}
	if v.Checkpoint != nil || !v.RecoveryPoint.IsZero() || (a.written > 0) != (x.fault == "partial-copy") {
		t.Fatalf("unexpected bytes before interruption %d", a.written)
	}
	t.Logf("%s: %d bytes reached the original, no usable recovery point", x.fault, a.written)
}

func (x *returnFailureTrial) checkNewPoint(t *testing.T, job replJobView, r rvRecord) {
	t.Helper()
	v := job.Status
	if v.RoundSeq != 4 || v.Checkpoint == nil || v.Checkpoint.Sequence != v.RoundSeq || !v.RecoveryPoint.Equal(v.Checkpoint.Point) ||
		!v.RecoveryPoint.After(x.point) || r.Return.Recovered == nil || !v.returnReady(r.Return.recoveryDigest()) || v.returnReady("") {
		t.Fatal("the rescan did not establish a new recovery point bound to the approved review")
	}
}

func (x *returnFailureTrial) powerOff(t *testing.T, b *tripDisk, id string) {
	t.Helper()
	x.pair.actual.Replacement.Power = "Off"
	var saved replSaved
	returnOK(t, json.Unmarshal(bytes.TrimRight(b.data[6<<20:7<<20], "\x00"), &saved))
	for _, job := range saved.Jobs {
		if job.Spec.ID == id && job.Status.State == replStateSyncing && !job.Status.Consistent {
			return
		}
	}
	t.Fatal("missing crash-time journal")
}

func (x *returnFailureTrial) recover(t *testing.T, ctx context.Context, s *rvStore, r *rvRecord, agent *replAgent, client *replAgentClient, clock *replTestClock, a, b *tripDisk, receipts []recoveryWrite) {
	t.Helper()
	// Advance past the ordinary retry timer before asking the console to
	// proceed. An agent restart or a restored socket is not a resolution.
	before := a.written
	agent.now = func() time.Time { return clock.Now().Add(time.Hour) }
	agent.Tick()
	v := replWaitIdle(t, agent, r.ReverseJob)
	agent.now = clock.Now
	if v.Status.State != replStatePaused || v.Status.Consistent || a.written != before || v.Status.ReturnPause == "" {
		t.Fatal("copy retried automatically")
	}
	// An ordinary live cutover can change its shutdown setting, request
	// cutover and then resume a paused job. None of those steps may take
	// a guided return out of the recovery review.
	edited := v.Spec
	edited.ShutdownAfterCutover = false
	if _, err := client.SaveJob(ctx, edited); err == nil || !strings.Contains(err.Error(), "Protect in reverse") {
		t.Fatalf("editing the paused return did not direct the operator to recovery: %v", err)
	}
	returnRefuse(t, client.Action(ctx, r.ReverseJob, "cutover"))
	if _, err := client.beginLiveCutover(ctx, r.ReverseJob); err == nil {
		t.Fatal("live cutover accepted a paused return")
	}
	returnRefuse(t, client.Action(ctx, r.ReverseJob, "resume"))
	returnRefuse(t, client.Action(ctx, r.ReverseJob, "sync"))
	clock.Add(time.Since(clock.Now()))
	returnOK(t, s.rvRecordDecision(r, "hold", rvConfirmation{Revision: r.Return.Version, Reference: x.fault}, clock.Now()))
	previous := x.pair.writes
	returnOK(t, s.accessChange(ctx, x.pair.apply, r, x.pair.actual, accessClosed, "isolate both"))
	if x.pair.writes != previous {
		t.Fatal("repeated an existing block")
	}
	x.checkClients(t, r.Access.Choice.TestIP, "", "")
	for _, role := range []string{accessTestOriginal, accessOriginal, accessTestReplacement, accessReplacement} {
		returnRefuse(t, s.accessChange(ctx, x.pair.apply, r, x.pair.actual, role, "premature"))
	}
	jobs, err := client.Jobs(ctx)
	returnOK(t, err)
	var pause string
	for _, job := range jobs.Jobs {
		if job.Spec.ID == r.ReverseJob && job.Status.State == replStatePaused && rvMatchesJob(*r, job.Spec) && rvRevision(job.Spec) == r.Return.ReverseRevision {
			pause = job.Status.ReturnPause
		}
	}
	if pause != v.Status.ReturnPause {
		t.Fatal("ordinary job commands changed the pending recovery")
	}
	_, offered, err := vmReceiverDescribe(ctx, v.Spec.Receiver.Address, v.Spec.Receiver.Thumbprint, agent.jobs[r.ReverseJob].spec.Receiver.Code)
	returnOK(t, err)
	returnOK(t, pfMatchDevices(v.Spec, offered))
	p, err := r.Access.inspect(ctx, x.pair.apply, r.ID)
	returnOK(t, err)
	peer := accessPeer{Adapter: accessMAC(p.Replacement.MAC), Receiver: accessMAC(p.Original.MAC), Boot: agent.bootDevice, Target: offered[0].Device}
	if !r.Access.owner(p, accessReplacement, peer, true) || r.Access.owner(p, accessOriginal, peer, true) || !r.Access.at(accessClosed) {
		t.Fatal("the original is not exclusively a receiver")
	}
	// The observer and replacement are separate. A missing middle entry,
	// an uncertain result or an unexplained extra write keeps the hold.
	e, err := r.recoveryTemplate(pause)
	returnOK(t, err)
	e.Observed, e.Report = time.Now().UTC(), "reconnected"
	e.Isolated, e.Complete, e.Protected, e.Frozen = true, true, true, true
	e.Acknowledged, e.Recovered = receipts, b.read(t).Writes
	clock.Add(time.Since(clock.Now()) + time.Millisecond)
	confirm := rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Sole: true, Services: true}
	for _, fault := range []string{"gap", "uncertain", "other-writer"} {
		bad := e
		switch fault {
		case "gap":
			bad.Recovered = append([]recoveryWrite{e.Recovered[0]}, e.Recovered[2:]...)
		case "uncertain":
			bad.Unconfirmed = []recoveryWrite{returnWrite("unknown")}
		case "other-writer":
			bad.Recovered = append(bad.Recovered, returnWrite("original-only"))
		}
		p, err := r.recoveryPreview(pause, returnJSON(bad), clock.Now())
		returnOK(t, err)
		if len(p.Problems) == 0 {
			t.Fatalf("accepted %s", fault)
		}
		confirm.Evidence, confirm.Reviewed = returnJSON(bad), p.Digest
		returnRefuse(t, s.rvResume(r, confirm, pause, clock.Now(), func(rvResumeApproval) error { t.Fatal("sent unreviewed resume"); return nil }))
	}
	confirm.Evidence = returnJSON(e)
	preview, err := r.recoveryPreview(pause, confirm.Evidence, clock.Now())
	returnOK(t, err)
	confirm.Reviewed = preview.Digest
	var sent rvResumeApproval
	writes := x.pair.writes
	returnOK(t, s.rvResume(r, confirm, pause, clock.Now(), func(q rvResumeApproval) error {
		sent = q
		return client.resumeReturn(ctx, q)
	}))
	returnRefuse(t, client.resumeReturn(ctx, sent))
	if x.pair.writes != writes || !r.Access.at(accessClosed) || a.written != before {
		t.Fatal("resume changed access or started a second copy")
	}
}

func (x *returnFailureTrial) checkResumed(t *testing.T, r rvRecord, a, b *tripDisk, receipts []recoveryWrite) {
	t.Helper()
	if r.Return.Recovered == nil || r.Return.Recovered.Ledger != nativeHash(receipts) || r.Return.Recovered.Loss.Contiguous != len(receipts) ||
		nativeHash(a.read(t).Writes) != nativeHash(receipts) || nativeHash(b.read(t).Writes) != nativeHash(receipts) || !r.Access.exact(x.pair.actual, r.ID, accessClosed) {
		t.Fatal("copy resumed without a complete ordered history or closed pair")
	}
	t.Logf("%d acknowledgements reconciled before resuming, both images checked after rescan", len(receipts))
}

func (x *returnFailureTrial) prepareStart(t *testing.T, s *rvStore, r *rvRecord) {
	t.Helper()
	x.pair.actual.Replacement.Power = "Off"
	r.Access.ForwardProbe = nativeHash(r.Access.Startup.Grant)
	r.Access.Startup = &bootAttempt{Grant: x.grant, State: bootWaiting, At: x.grant.Issued}
	returnOK(t, s.Put(*r))
}

func (x *returnFailureTrial) admitTest(t *testing.T, s *rvStore, r *rvRecord, clock *replTestClock) {
	t.Helper()
	p := x.pair.actual
	ac := r.Access
	peer := accessPeer{Adapter: accessMAC(p.Original.MAC), Boot: ac.OriginalDisk}
	if r.Return.Step != rvStarting || !ac.owner(p, accessOriginal, peer, false) || ac.owner(p, accessReplacement, peer, false) || !ac.exact(p, r.ID, accessClosed) {
		t.Fatal("return does not have a single isolated owner")
	}
	// Even a matching boot disk is insufficient if the old owner may run.
	p.Replacement.Power = "Running"
	if ac.owner(p, accessOriginal, peer, false) {
		t.Fatal("second running server accepted")
	}
	g := x.grant
	now := time.Now().UTC()
	ac.Startup.State, ac.Startup.At = bootConfirmed, now
	ac.Startup.Evidence = &bootEvidence{Tag: g.Tag, Result: bootIntact, Profile: g.Profile, Started: now}
	if !ac.startupOK(accessOriginal) {
		t.Fatal("missing simulated startup")
	}
	returnOK(t, s.rvRecordDecision(r, "reconcile", rvConfirmation{Revision: r.Return.Version, Sole: true, Services: true, Confirm: r.Return.Boundary.Host, Reference: "confirmed boot"}, clock.Now()))
	returnRefuse(t, s.accessChange(context.Background(), x.pair.apply, r, x.pair.actual, accessOriginal, "premature"))
	returnOK(t, s.accessChange(context.Background(), x.pair.apply, r, x.pair.actual, accessTestOriginal, "test client"))
	x.checkClients(t, ac.Choice.TestIP, accessOriginal, "")
}

func (x *returnFailureTrial) applicationCheck(t *testing.T, r rvRecord, d *tripDisk, ledger *[]recoveryWrite) *applicationProof {
	t.Helper()
	path := filepath.Join(t.TempDir(), "check")
	verify := func() error {
		p := x.pair.actual
		if !r.Access.exact(p, r.ID, accessTestOriginal) || p.Replacement.Power != "Off" || p.Original.Power != "Running" || d.id != r.Return.Takeover.OriginalID {
			return errors.New("uncertain owner")
		}
		for _, rule := range p.Replacement.Rules {
			if strings.Contains(rule, "|Allow|") {
				return errors.New("standby allowed a writer")
			}
		}
		return nil
	}
	probe := func(step string) error {
		if nativeHash(d.read(t).Writes) != nativeHash(*ledger) {
			return errors.New("transaction history changed")
		}
		switch step {
		case appWriteShare:
			d.commit(t, d.read(t), ledger, "share-005")
		case appWriteDatabase:
			d.commit(t, d.read(t), ledger, "database-006")
		}
		return nil
	}
	binding := nativeHash(applicationRequest(r))
	returnOK(t, runApplication(path, binding, "", verify, probe))
	returnRefuse(t, runApplication(path, binding, "", verify, probe))
	proof := readApplication(path)
	if !proof.Passed || len(*ledger) != 6 {
		t.Fatal("test writes missing or repeated", proof.Message)
	}
	return &proof
}

func (x *returnFailureTrial) release(t *testing.T, s *rvStore, r *rvRecord) {
	t.Helper()
	if !r.Access.at(accessTestOriginal) {
		t.Fatal("application check opened ordinary access")
	}
	returnOK(t, s.accessChange(context.Background(), x.pair.apply, r, x.pair.actual, accessOriginal, "separate release"))
	x.checkClients(t, r.Access.Choice.TestIP, accessOriginal, accessOriginal)
	if !r.Access.exact(x.pair.actual, r.ID, accessOriginal) || len(x.pair.actual.Replacement.Rules) == 0 {
		t.Fatal("second writer exposed after release")
	}
}
