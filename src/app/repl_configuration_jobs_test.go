package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// One console and service directory manage both pairs. Simulate the
// observed final job rows, switches, Windows boot and application data.
// The watches, receipt imports, write claims and access journals are real.
type configurationJob struct {
	pair      *isolatedPair
	record    rvRecord
	agent     replAgentRecord
	forward   replJobSpec
	final     replJobView
	inventory rvInventory
	evidence  rvEvidence
	restarts  int
}

func newConfigurationJob(t *testing.T, s *rvStore, second bool) *configurationJob {
	t.Helper()
	x, r := configurationPair(second)
	pin, receiver, media := "A", "B", "E"
	if second {
		pin, receiver, media = "C", "D", "F"
	}
	agent := replAgentRecord{ID: r.Agent, Address: r.Access.Profile.Addresses[0].IP + ":44390", Thumbprint: returnPin(pin), key: "synthetic"}
	spec := replJobSpec{ID: r.Job, Name: r.Name, Receiver: replReceiverLink{Address: r.Agent + "-standby", Thumbprint: returnPin(receiver)}, Disks: []replDiskMap{{Source: "0", Target: "disk-2", TargetDevice: r.Access.ReplacementDisk, Size: 4096}}}
	r.Access.JobRevision = rvRevision(spec)
	r.Thumbprint, r.Receiver = returnPin(media), r.Agent+"-original"
	returnOK(t, r.Access.Choice.normalize())
	returnOK(t, r.Access.Profile.normalize())
	returnOK(t, s.accessChange(context.Background(), x.apply, &r, x.actual, accessOriginal, "enroll"))
	inv := rvInventory{Objects: []rvObject{{"file", "seed", "orders/known", nativeHash(r.Agent), nativeHash("reader-" + r.Agent)}, {"share", "share", "Orders", nativeHash("share"), nativeHash("acl-" + r.Agent)}}, Writes: []recoveryWrite{returnWrite("initial-" + r.Agent)}}
	return &configurationJob{pair: x, record: r, agent: agent, forward: spec, inventory: inv}
}

func (j *configurationJob) reverse(t *testing.T, s *rvStore, c *replConsole, now time.Time) replJobSpec {
	t.Helper()
	r := &j.record
	// The original boots the paired receiver, never a second writer.
	j.pair.actual.Original.Power = "Running"
	d := rvDisk{Source: "4", Target: "disk-1", Size: 4096, Identity: "mbr:00000ABC", Device: r.Access.OriginalDisk, System: true}
	r.Disks, r.State = []rvDisk{d}, rvStateMedia
	var err error
	r.Return, err = rvStartReturn(*r, c.Seen(r.Agent, r.Job), j.forward, j.agent.Thumbprint, now)
	returnOK(t, err)
	e := j.evidence
	take := rvTakeover{Owner: "test owner", Report: "move-" + r.ID, Rollback: "rollback-" + r.ID, OriginalID: j.pair.actual.Original.VM, ReplacementID: j.pair.actual.Replacement.VM}
	returnOK(t, r.rvTake(take, rvConfirmation{Confirm: r.Server, Sole: true, Protected: true, Evidence: returnJSON(e.Common)}, now))
	e.Owner, e.Rollback, e.OriginalID, e.ReplacementID = take.Owner, take.Rollback, take.OriginalID, take.ReplacementID
	e.Operation, e.Stage, e.Boundary, e.Report = r.ID, rvReview, r.Return.reportScope(), "seed-"+r.ID
	e.Isolated, e.Protected, e.Complete = true, true, true
	e.Original, e.Replacement, e.Acknowledged = e.Common, j.inventory, j.inventory.Writes
	j.evidence = e
	spec, err := r.rvGuidedSpec(j.forward, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint}, []vmReceiverDisk{{Name: d.Target, Device: d.Device, Identity: d.Identity, Size: d.Size, Overwrite: true}})
	returnOK(t, err)
	spec.ID = "return-job"
	returnOK(t, s.rvSeed(r, returnReview(t, *r, e), now, func() (replJobView, error) { return replJobView{Spec: spec}, nil }))
	return spec
}

func (j *configurationJob) queue(t *testing.T, s *rvStore, c *replConsole, dir string, original bool) {
	t.Helper()
	r, p := &j.record, j.pair
	ac := r.Access
	spec := j.forward
	issued := time.Now().UTC().Add(-4 * time.Minute)
	if original {
		issued = issued.Add(2 * time.Minute)
		spec = j.reverse(t, s, c, issued.Add(-time.Minute))
	} else {
		j.evidence.Common = j.inventory
	}
	returnOK(t, s.accessChange(context.Background(), p.apply, r, p.actual, accessClosed, "isolate"))
	if original {
		ac.ForwardProbe = nativeHash(ac.Startup.Grant)
		returnOK(t, s.rvRecordDecision(r, "freeze", rvConfirmation{Revision: r.Return.Version, Reference: "freeze", Sole: true, Services: true, Confirm: r.Server}, issued))
	} else {
		ac.Dispatched = issued
	}
	tag, err := bootNonce()
	returnOK(t, err)
	g := bootGrant{Tag: tag, Operation: r.ID, Original: original, Revision: rvRevision(spec), Source: ac.Source, Profile: nativeHash(ac.Profile), Issued: issued,
		From: ac.OriginalDisk, To: ac.ReplacementDisk, Adapter: accessMAC(p.actual.Original.MAC), Receiver: accessMAC(p.actual.Replacement.MAC)}
	if original {
		g.From, g.To, g.Adapter, g.Receiver = g.To, g.From, g.Receiver, g.Adapter
	}
	ac.Startup = &bootAttempt{Grant: g, State: bootWaiting, At: issued}
	returnOK(t, s.Put(*r))
	returnOK(t, queueBootWatch(dir, *r, j.agent))
	j.final = returnView(spec, issued.Add(time.Second), true)
	j.final.Status.Checkpoint.Source = j.agent.Thumbprint
	j.final.Status.BootReceipt = g.receipt()
}

func (j *configurationJob) receive(t *testing.T, s *rvStore, c *replConsole, dir string, other *configurationJob) {
	t.Helper()
	r := &j.record
	ac := r.Access
	g := ac.Startup.Grant
	path := bootWatchPath(dir, g)
	watch, err := openBootWatch(path)
	returnOK(t, err)
	if watch.matches(other.record, other.agent) {
		t.Fatal("other job matched this watch")
	}
	returnRefuse(t, watch.observe(r.Server, []replJobView{other.final}, time.Now()))
	returnOK(t, watch.observe(r.Server, []replJobView{j.final}, time.Now()))
	returnOK(t, recoverySave(path, watch.file()))
	returnOK(t, c.acceptBootReceipt(watch))
	if g.Original {
		saved := rvClone(*r)
		saved.Return.Reverse = watch.Receipt.Boundary
		e := j.evidence
		e.Original, e.Frozen, e.Report, e.Stage, e.Boundary = e.Replacement, true, "verified-"+r.ID, rvCopying, saved.Return.reportScope()
		q := returnReview(t, saved, e)
		ask := func() error { j.restarts++; return watch.recordReview(path, *r) }
		returnOK(t, s.rvSwitch(r, q, *watch.Receipt, time.Now(), ask))
		returnRefuse(t, s.rvSwitch(r, q, *watch.Receipt, time.Now(), ask))
		returnOK(t, watch.readReview(path, time.Now()))
		if j.restarts != 1 {
			t.Fatal("repeated restart")
		}
	} else if !r.accessReceipt(c.Seen(r.Agent, r.Job)) {
		t.Fatal("missing forward receipt")
	}
}

func (j *configurationJob) admit(t *testing.T, s *rvStore, dir string, other *configurationJob) {
	t.Helper()
	r, p := &j.record, j.pair
	a, b := r.Access, r.Access.Startup
	g := b.Grant
	path := bootWatchPath(dir, g)
	w, err := openBootWatch(path)
	returnOK(t, err)
	if !w.matches(*r, j.agent) {
		t.Fatal("job no longer matches its own receipt")
	}
	if g.Original {
		p.actual.Replacement.Power = "Off"
	} else {
		p.actual.Original.Power = "Off"
	}
	peer := accessPeer{Adapter: g.Receiver, Boot: g.To}
	if !a.owner(p.actual, g.role(), peer, false) || a.owner(other.pair.actual, g.role(), peer, false) {
		t.Fatal("ambiguous server ownership")
	}
	if _, err := a.Profile.missing(*other.record.Access.Profile); err == nil {
		t.Fatal("accepted the other server's addresses")
	}
	restore, err := a.Profile.missing(bootNetwork{})
	returnOK(t, err)
	repeat, err := a.Profile.missing(restore)
	returnOK(t, err)
	if nativeHash(restore) != g.Profile || !repeat.empty() {
		t.Fatal("restored a different address or requested a second change")
	}
	// The network intent must survive reopening even before a reply.
	stale := w
	start := time.Now().UTC().Add(-time.Second)
	b.State, b.Permit, b.RequestedBootMS = bootChallenge, "pending", start.UnixMilli()
	returnOK(t, w.saveStartup(path, *r))
	returnRefuse(t, stale.saveStartup(path, *r))
	w, err = openBootWatch(path)
	returnOK(t, err)
	returnOK(t, w.checkClaim(path))
	b.Permit, b.State, b.At = "", bootConfirmed, time.Now().UTC()
	b.Evidence = &bootEvidence{Tag: g.Tag, Started: start, Result: bootApplied, Profile: g.Profile}
	returnOK(t, w.saveStartup(path, *r))
	returnOK(t, s.Put(*r))
	if g.Original {
		returnOK(t, s.rvRecordDecision(r, "reconcile", rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Sole: true, Services: true, Reference: "verified"}, time.Now()))
	}
	ctx := context.Background()
	returnRefuse(t, s.accessChange(ctx, p.apply, r, p.actual, g.role(), "premature"))
	returnOK(t, s.accessChange(ctx, p.apply, r, p.actual, "test-"+g.role(), "tester"))
	(&returnFailureTrial{pair: p}).checkClients(t, a.Choice.TestIP, g.role(), "")
	returnOK(t, queueApplication(dir, *r))
}

func (j *configurationJob) check(t *testing.T, path string, plan rvRecord) {
	t.Helper()
	a := plan.Access
	g := a.Startup.Grant
	verify := func() error {
		if !a.validPriorProbe() || !a.startupOK(g.role()) || !a.exact(j.pair.actual, plan.ID, "test-"+g.role()) || !applicationUnchanged(path, j.record) {
			return errAccessDrift
		}
		return applicationServices([]replServiceInfo{{Name: "LanmanServer", State: "Running"}, {Name: "MSSQLSERVER", State: "Running"}})
	}
	value := func(grant, step string) recoveryWrite { return returnWrite(nativeHash([]string{grant, step})) }
	probe := func(step string) error {
		data := &j.inventory
		if step == appReadShare {
			file, share := data.Objects[0], data.Objects[1]
			if file.Content != nativeHash(plan.Agent) || file.Access != nativeHash("reader-"+plan.Agent) || share.Access != nativeHash("acl-"+plan.Agent) {
				return errors.New("known file or permission changed")
			}
		}
		if step == appReadDatabase && data.Writes[0] != returnWrite("initial-"+plan.Agent) {
			return errors.New("known row changed")
		}
		if g.Original && (len(data.Writes) < 3 || data.Writes[1] != value(a.ForwardProbe, appWriteShare) || data.Writes[2] != value(a.ForwardProbe, appWriteDatabase)) {
			return errors.New("missing or incorrect forward writes")
		}
		if step == appWriteShare || step == appWriteDatabase {
			data.Writes = append(data.Writes, value(nativeHash(g), step))
		}
		return nil
	}
	returnOK(t, runApplication(path, nativeHash(plan), "", verify, probe))
}

func TestRecoveryConfigurationJobs(t *testing.T) {
	for _, failure := range []string{"none", "move", "return"} {
		t.Run("permission-failure-"+failure, func(t *testing.T) {
			dir := t.TempDir()
			s := &rvStore{path: filepath.Join(dir, "reverse.json")}
			one, two := newConfigurationJob(t, s, false), newConfigurationJob(t, s, true)
			c := &replConsole{path: filepath.Join(dir, "agents.json"), agents: []*replAgentRecord{&one.agent, &two.agent}}
			jobs := []*configurationJob{one, two}
			for _, stage := range []string{"move", "return"} {
				original := stage == "return"
				for _, j := range jobs {
					j.queue(t, s, c, dir, original)
				}
				// Opposite completion order, then reopen both journals before admission.
				two.receive(t, s, c, dir, one)
				one.receive(t, s, c, dir, two)
				c = &replConsole{path: c.path, agents: c.agents}
				c.loadSeen()
				s = &rvStore{path: s.path}
				for i, j := range jobs {
					var ok bool
					j.record, ok = s.accessFor(j.agent.ID, j.final.Spec.ID)
					seen := c.Seen(j.agent.ID, j.final.Spec.ID)
					if !ok || j.record.Agent != j.agent.ID || seen.Boundary == nil || seen.Boundary.Source != j.record.Access.Source || seen.Boundary.Revision != rvRevision(j.final.Spec) {
						t.Fatal("wrong operation after reopen")
					}
					j.admit(t, s, dir, jobs[1-i])
				}
				if stage == failure {
					one.inventory.Objects[0].Access = nativeHash("changed")
				}
				calls := 0
				scanApplications(context.Background(), dir, func(path string, r rvRecord) {
					calls++
					j := one
					if r.Agent == two.agent.ID {
						j = two
					}
					j.check(t, path, r)
				})
				if calls != 2 {
					t.Fatal("wrong number of admissions", calls)
				}
				scanApplications(context.Background(), dir, func(string, rvRecord) { t.Fatal("attempt was repeated") })
				for i, j := range jobs {
					r, p := &j.record, j.pair
					path := applicationPath(dir, *r)
					proof := savedApplication(path, *r)
					if savedApplication(path, jobs[1-i].record).Passed {
						t.Fatal("other job accepted this result")
					}
					role := r.Access.Startup.Grant.role()
					want := 3
					if original {
						want = 5
					}
					if j == one && stage == failure {
						if proof.Passed || proof.At.IsZero() || len(j.inventory.Writes) != want-2 {
							t.Fatal("permission failure missed")
						}
						(&returnFailureTrial{pair: p}).checkClients(t, r.Access.Choice.TestIP, role, "")
						continue
					}
					if !proof.Passed || len(j.inventory.Writes) != want {
						t.Fatal("independent job failed", proof.Message)
					}
					if original {
						id := j.evidence.Acknowledged[len(j.evidence.Acknowledged)-1].ID
						q := rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Reference: "client", Sole: true, Services: true, Read: id, Expected: id, application: &proof}
						returnOK(t, s.rvRecordDecision(r, "client", q, time.Now()))
					}
					returnOK(t, s.accessChange(context.Background(), p.apply, r, p.actual, role, "separate approval"))
					(&returnFailureTrial{pair: p}).checkClients(t, r.Access.Choice.TestIP, role, role)
				}
				if stage == failure {
					break
				}
			}
		})
	}
}
