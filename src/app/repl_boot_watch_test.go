package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func bootWatchFixture(t *testing.T, original bool) (rvRecord, replAgentRecord, replJobView) {
	t.Helper()
	_, r, _ := isolationFixture()
	p, spec, now := bootExample(t)
	g := p.Grant
	ac := r.Access
	ac.Choice.Restore, ac.Choice.Background = true, true
	ac.State, ac.Profile, ac.JobRevision, ac.Dispatched = accessClosed, &p.Profile, g.Revision, g.Issued
	ac.record("forward-request", "private-ticket")
	if original {
		base, forward, initial, _ := returnFixture(t)
		r = rvClone(base)
		d := r.Disks[0]
		var err error
		spec, err = r.rvGuidedSpec(forward, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint}, []vmReceiverDisk{{Name: d.Target, Device: d.Device, Identity: d.Identity, Size: d.Size, Overwrite: true}})
		returnOK(t, err)
		spec.ID = "return-job"
		r.Access, r.State, r.ReverseJob = ac, rvStateProtecting, spec.ID
		g.Operation, g.Original, g.From, g.To, g.Adapter, g.Receiver, g.Revision = r.ID, true, g.To, g.From, g.Receiver, g.Adapter, rvRevision(spec)
		f := r.Return
		f.Step, f.FrozenAt, f.ReverseRevision = rvCopying, g.Issued, g.Revision
		q := returnReview(t, base, initial)
		f.Initial, err = rvApproved(base, q.Evidence, q.Reviewed, q.Confirm, "", g.Issued.Add(-time.Hour))
		returnOK(t, err)
	}
	r.Sealed = []byte("private-sealed")
	r.Media = "private-media"
	ac.Startup = &bootAttempt{Grant: g, State: bootWaiting, At: g.Issued}
	pair := replAgentRecord{ID: r.Agent, Address: "192.0.2.10:44390", Thumbprint: returnPin("A"), key: "private-pair"}
	view := returnView(spec, now.Add(-10*time.Second), true)
	view.Status.BootReceipt = g.receipt()
	return r, pair, view
}

func TestBootWatchReopensOnlyReviewedReceipt(t *testing.T) {
	for _, original := range []bool{false, true} {
		t.Run(map[bool]string{false: "move", true: "return"}[original], func(t *testing.T) {
			dir := t.TempDir()
			r, pair, v := bootWatchFixture(t, original)
			returnOK(t, queueBootWatch(dir, r, pair))
			returnRefuse(t, queueBootWatch(dir, r, pair))
			path := bootWatchPath(dir, r.Access.Startup.Grant)
			raw, err := os.ReadFile(path)
			returnOK(t, err)
			if strings.Contains(string(raw), "private-") || strings.Contains(returnJSON(r.view()), r.Access.Startup.Grant.Tag) {
				t.Fatal("private fields escaped")
			}
			w, err := openBootWatch(path)
			returnOK(t, err)
			if !w.matches(r, pair) {
				t.Fatal("lost scope")
			}
			for _, mutate := range []func(*rvRecord){
				func(q *rvRecord) { q.Agent = "different" },
				func(q *rvRecord) { q.Access.Choice.TestIP = "192.0.2.31" },
				func(q *rvRecord) { q.Access.Hardware = nativeHash("changed") },
				func(q *rvRecord) { q.Access.Pending = accessRemoved },
				func(q *rvRecord) { q.Access.Startup.Grant.Tag = nativeHash("changed") },
			} {
				q := rvClone(r)
				mutate(&q)
				if w.matches(q, pair) {
					t.Fatal("accepted changed plan")
				}
			}
			returnOK(t, w.observe(r.Server, []replJobView{v}, time.Now()))
			returnRefuse(t, w.observe(r.Server, []replJobView{v}, time.Now()))
			returnOK(t, recoverySave(path, w.file()))
			w, err = openBootWatch(path)
			returnOK(t, err)
			other := &replSeenJob{Name: "unrelated"}
			c := &replConsole{path: filepath.Join(dir, "agents.json"), agents: []*replAgentRecord{&pair}, seen: map[string]*replSeenJob{"other|job": other}}
			c.seenDirty = true
			returnRefuse(t, c.acceptBootReceipt(w))
			c.seenDirty = false
			pair.Address = "192.0.2.20:44390"
			returnRefuse(t, c.acceptBootReceipt(w))
			pair.Address = "192.0.2.10:44390"
			c.seen[r.Agent+"|"+w.job()] = &replSeenJob{Identities: map[string]string{"0": "conflicting disk"}}
			returnRefuse(t, c.acceptBootReceipt(w))
			delete(c.seen, r.Agent+"|"+w.job())
			returnOK(t, c.acceptBootReceipt(w))
			returnOK(t, c.acceptBootReceipt(w))
			fresh := &replConsole{path: c.path}
			fresh.loadSeen()
			if fresh.Seen("other", "job").Name != other.Name || nativeHash(fresh.Seen(r.Agent, w.job())) != nativeHash(w.Receipt) {
				t.Fatal("incorrect receipt handback")
			}
			c.seen[r.Agent+"|"+w.job()].Boundary.Revision = nativeHash("conflict")
			returnRefuse(t, c.acceptBootReceipt(w))
			if original {
				_, err = w.approval(r, time.Now())
				returnRefuse(t, err)
				r.Return.Reverse = w.Receipt.Boundary
				r.Return.Step = rvStarting
				r.Return.Final = &rvReviewResult{At: time.Now().UTC(), Report: "reviewed"}
				review, err := w.approval(r, time.Now())
				returnOK(t, err)
				if !w.validReview(review, time.Now()) {
					t.Fatal("missing restart approval")
				}
				review.Watch = nativeHash("old")
				if w.validReview(review, time.Now()) {
					t.Fatal("wrong startup attempt")
				}
			}
			returnOK(t, os.WriteFile(path, raw[:len(raw)/2], 0600))
			_, err = openBootWatch(path)
			returnRefuse(t, err)
			returnRefuse(t, queueBootWatch(dir, r, pair))
		})
	}
}

func TestBootWatchRejectsStaleAndAmbiguousCopy(t *testing.T) {
	r, pair, v := bootWatchFixture(t, false)
	w := bootWatch{Plan: bootWatchPlan(r), Pair: bootPairID(pair), Startup: *r.Access.Startup}
	now := time.Now()
	for _, bad := range []struct {
		host string
		jobs []replJobView
		now  time.Time
	}{
		{r.Server, nil, now}, {r.Server, []replJobView{v, v}, now}, {"other", []replJobView{v}, now}, {r.Server, []replJobView{v}, now.Add(bootWindow)},
	} {
		returnRefuse(t, w.observe(bad.host, bad.jobs, bad.now))
	}
	for _, mutate := range []func(*replJobView){
		func(v *replJobView) { v.Status.Consistent = false },
		func(v *replJobView) { v.Spec.Name = "changed" },
		func(v *replJobView) { v.Status.BootReceipt = nativeHash("another grant") },
		func(v *replJobView) { v.Status.CutoverAt = time.Now().Add(time.Hour) },
		func(v *replJobView) { v.Status.Checkpoint = nil },
		func(v *replJobView) { v.Status.CutoverAt = time.Time{} },
	} {
		bad := v
		mutate(&bad)
		returnRefuse(t, w.observe(r.Server, []replJobView{bad}, now))
	}
	if w.Receipt != nil {
		t.Fatal("unverified copy escaped")
	}
	returnOK(t, w.observe(r.Server, []replJobView{v}, now))
	dir := t.TempDir()
	c := &replConsole{path: filepath.Join(dir, "agents.json"), agents: []*replAgentRecord{&pair}}
	returnOK(t, os.Mkdir(replSeenPath(c.path), 0700))
	returnRefuse(t, c.acceptBootReceipt(w))
	if c.Seen(r.Agent, r.Job).Boundary != nil {
		t.Fatal("failed save granted authority")
	}
	ac := r.Access
	ac.Choice.Restore = false
	returnRefuse(t, ac.Choice.normalize())
	ac.Choice.Restore = true
	ac.Startup.State = bootManual
	if ac.startupOK(accessReplacement) {
		t.Fatal("manual override of the service")
	}
}

func TestBootWatchSingleNetworkAnswer(t *testing.T) {
	dir := t.TempDir()
	r, pair, job := bootWatchFixture(t, false)
	returnOK(t, queueBootWatch(dir, r, pair))
	b := r.Access.Startup
	path := bootWatchPath(dir, b.Grant)
	w, err := openBootWatch(path)
	returnOK(t, err)
	returnOK(t, w.observe(r.Server, []replJobView{job}, time.Now()))
	waiting := w
	b.State, b.Permit, b.RequestedBootMS = bootChallenge, "pending", time.Now().UTC().UnixMilli()
	returnOK(t, w.saveStartup(path, r))
	returnRefuse(t, waiting.saveStartup(path, r))
	returnRefuse(t, waiting.checkClaim(path))
	reloaded, err := openBootWatch(path)
	returnOK(t, err)
	returnOK(t, reloaded.checkClaim(path))
	b.RequestedBootMS++
	returnRefuse(t, reloaded.saveStartup(path, r))
	b.RequestedBootMS--
	b.Permit, b.State = "", bootVerifying
	returnOK(t, reloaded.saveStartup(path, r))
	returnOK(t, os.WriteFile(path+".network", []byte("damaged"), 0600))
	returnRefuse(t, reloaded.checkClaim(path))
}

func TestBootWatchRestartReviewOnce(t *testing.T) {
	dir := t.TempDir()
	r, pair, job := bootWatchFixture(t, true)
	returnOK(t, queueBootWatch(dir, r, pair))
	path := bootWatchPath(dir, r.Access.Startup.Grant)
	w, err := openBootWatch(path)
	returnOK(t, err)
	returnOK(t, w.observe(r.Server, []replJobView{job}, time.Now()))
	returnRefuse(t, w.recordReview(path, r))
	if w.readReview(path, time.Now()) != errBootPending {
		t.Fatal("copy alone authorized restart")
	}
	q := watchRestartReview(t, r, *w.Receipt)
	s := &rvStore{path: filepath.Join(dir, "reverse.json")}
	calls := 0
	restart := func() error {
		saved, _ := (&rvStore{path: s.path}).Get(r.ID)
		returnOK(t, w.recordReview(path, saved))
		calls++
		return errBootPending // outcome unknown
	}
	returnOK(t, s.rvSwitch(&r, q, *w.Receipt, time.Now(), restart))
	returnRefuse(t, s.rvSwitch(&r, q, *w.Receipt, time.Now(), restart))
	returnRefuse(t, w.recordReview(path, r))
	returnOK(t, w.readReview(path, time.Now()))
	reopened, err := openBootWatch(path)
	returnOK(t, err)
	returnOK(t, reopened.readReview(path, time.Now()))
	if calls != 1 || reopened.Review == nil || !reopened.matches(r, pair) {
		t.Fatal("incorrect return review or restart count")
	}
	returnOK(t, os.WriteFile(path+".restart", []byte("{}"), 0600))
	returnRefuse(t, reopened.readReview(path, time.Now()))
}

func watchRestartReview(t *testing.T, r rvRecord, receipt replSeenJob) rvConfirmation {
	t.Helper()
	_, _, e, _ := returnFixture(t)
	review := rvClone(r)
	review.Return.Reverse = receipt.Boundary
	e.Stage, e.Report, e.Frozen = rvCopying, "private-final", true
	e.Original = e.Replacement
	e.Boundary = rvEvidenceTemplate(review).Boundary
	return returnReview(t, review, e)
}

func TestBootWatchExpiredAccess(t *testing.T) {
	r, _, _ := bootWatchFixture(t, false)
	a := r.Access
	b := a.Startup
	b.State = bootConfirmed
	if a.expiredApproval(b.Grant.Issued) || !a.expiredApproval(b.Grant.Issued.Add(bootWindow)) || !a.expiredApproval(b.Grant.Issued.Add(-time.Second)) {
		t.Fatal("stale startup approval")
	}
	b.Grant.Issued = time.Now().Add(-2 * bootWindow)
	if r.view().RecoveryHold == "" {
		t.Fatal("no reason shown")
	}
	a.Choice.Background = false
	a.Choice.Applications = true
	if r.view().RecoveryHold == "" {
		t.Fatal("expired application approval")
	}
	a.Choice.Applications = false
	if r.view().RecoveryHold != "" {
		t.Fatal("manual plan was changed")
	}
}

func TestBootWatchReportsFailedFinalCopy(t *testing.T) {
	r, pair, job := bootWatchFixture(t, false)
	g := r.Access.Startup.Grant
	w := bootWatch{Plan: bootWatchPlan(r), Pair: bootPairID(pair), Startup: *r.Access.Startup}
	now := time.Now().UTC()
	job.Status.CutoverAt = time.Time{}
	job.Status.BootReceipt = ""
	observe := func() error { return w.observe(r.Server, []replJobView{job}, now) }
	for _, status := range []string{"failed", "canceled"} {
		job.Status.RecentRounds = []replRoundRecord{{Kind: "cutover", Final: true, StartedAt: g.Issued, FinishedAt: now, Status: status}}
		job.Status.State = replStateCutover
		if observe() != errBootPending {
			t.Fatal("treated active copy as failed")
		}
		job.Status.State = replStateError
		if observe() != errBootFinal || w.Receipt != nil {
			t.Fatal("did not report failed final copy")
		}
		job.Status.RecentRounds[0].StartedAt = g.Issued.Add(-time.Hour)
		if observe() != errBootPending {
			t.Fatal("used earlier failure")
		}
	}
}

func TestBootWatchMissingRestartDecision(t *testing.T) {
	r, pair, job := bootWatchFixture(t, true)
	dir := t.TempDir()
	path := bootWatchPath(dir, r.Access.Startup.Grant)
	returnOK(t, queueBootWatch(dir, r, pair))
	w, err := openBootWatch(path)
	returnOK(t, err)
	returnOK(t, w.observe(r.Server, []replJobView{job}, time.Now()))
	q := watchRestartReview(t, r, *w.Receipt)
	s := &rvStore{path: filepath.Join(dir, "reverse.json")}
	dead := func() error { return errBootIntent }
	if s.rvSwitch(&r, q, *w.Receipt, time.Now(), dead) != errBootIntent {
		t.Fatal("suppressed missing approval")
	}
	got, ok := (&rvStore{path: s.path}).Get(r.ID)
	if !ok || got.Return.Step != rvStarting {
		t.Fatal("missing saved restart intent")
	}
	returnRefuse(t, s.rvSwitch(&got, q, *w.Receipt, time.Now(), func() error { t.Fatal("repeated restart"); return nil }))
	if w.readReview(path, time.Now()) != errBootPending {
		t.Fatal("assumed restart approval")
	}
	review, err := w.approval(got, time.Now())
	returnOK(t, err)
	file := bootReviewFile{review, nativeHash(review)}
	file.Review.Report = nativeHash("altered")
	returnOK(t, recoveryCreate(path+".restart", file))
	if w.readReview(path, time.Now()) != errBootIntent || w.Review != nil {
		t.Fatal("damaged restart decision accepted")
	}
}
