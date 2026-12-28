//go:build windows

package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Traces only the in-memory VM bridge. No real machines, registry, NICs or
// services are changed by these tests.
type bootWire struct {
	t                   *testing.T
	host                *isolatedPair
	store               *rvStore
	id                  string
	ready, answer, note string
	read, sent, removed int
	lost, disabled      bool
}

func (w *bootWire) call(_ context.Context, q bootExchange) (bootReply, error) {
	w.t.Helper()
	if nativeHash(q.Pair) != nativeHash(w.host.actual) {
		w.t.Fatal("host changed")
	}
	if w.disabled {
		return bootReply{}, errBootExchange
	}
	if q.Action == "probe" {
		return bootReply{OK: true}, nil
	}
	current, ok := (&rvStore{path: w.store.path}).Get(w.id)
	if !ok || !current.bootBound(w.host.actual) || !current.Access.exact(w.host.actual, current.ID, accessClosed) {
		w.t.Fatal("no durable closed pair")
	}
	b := current.Access.Startup
	if q.Tag != b.Grant.Tag || q.Role != b.Grant.role() || q.Action != "retire" && !q.Pair.permits(q.Role) {
		w.t.Fatal("wrong guest")
	}
	switch q.Action {
	case "read":
		w.read++
	case "answer":
		if b.State != bootChallenge || b.Permit != q.Answer || w.answer != "" || w.ready != q.Ready || !b.Grant.permits(q.Ready, q.Answer, time.Now()) {
			w.t.Fatal("answer without matching durable intent")
		}
		w.sent++
		w.answer = q.Answer
		if w.lost {
			return bootReply{}, errors.New("lost reply")
		}
	case "retire":
		if q.Answer == "" || q.Answer != w.answer || b.Permit != q.Answer {
			w.t.Fatal("retired foreign value")
		}
		w.removed++
		w.answer = ""
	default:
		w.t.Fatal(q.Action)
	}
	return bootReply{OK: true, Ready: w.ready, Answer: w.answer, Note: w.note}, nil
}

func bootConsolePlan(t *testing.T) (*application, *replConsole, *accessFixture, *bootWire, rvRecord) {
	t.Helper()
	host, r, peer := isolationFixture()
	profile := sampleBootNetwork()
	peer.Profile = &profile
	_, spec, _, _ := returnFixture(t)
	spec.Disks[0].Target = "disk-2"
	spec.Disks[0].TargetDevice = peer.Target
	x := &accessFixture{host: r.Server, peer: peer}
	x.jobs = []replJobView{returnView(spec, time.Now().Add(-time.Hour), false)}
	a, c, s := isolationApp(t, host, x)
	w := &bootWire{t: t, host: host, store: s, disabled: true}
	a.reverse.boot = w.call
	choice := r.Access.Choice
	choice.Restore = true
	q := map[string]any{"action": "access-preview", "agent": r.Agent, "job": r.Job, "access": choice}
	accessPost(t, a, q, 409)
	w.disabled = false
	x.peer.Profile = nil
	accessPost(t, a, q, 409)
	x.peer = peer
	preview := accessPost(t, a, q, 200)
	if host.writes != 0 || len(s.List()) != 0 || !strings.Contains(returnJSON(preview), "2001:db8:7::10") {
		t.Fatal("invalid review")
	}
	q["action"], q["sole"], q["services"], q["confirm"], q["reference"], q["reviewed"] = "access-enable", true, true, "Orders", "case-89", preview["reviewed"]
	altered := profile.clone()
	altered.Addresses[0].Prefix = 25
	x.peer.Profile = &altered
	accessPost(t, a, q, 409)
	x.peer = peer
	accessPost(t, a, q, 200)
	r, ok := s.accessFor(r.Agent, r.Job)
	if !ok || host.writes != 1 || r.Access.Startup != nil || r.Access.Profile == nil {
		t.Fatal("no reviewed profile")
	}
	x.peer.Profile = &altered
	returnRefuse(t, a.accessForward(context.Background(), c, x, r, x.jobs[0]))
	if host.writes != 1 || x.approvals != 0 {
		t.Fatal("interrupted clients despite changed settings")
	}
	x.peer = peer
	returnOK(t, a.accessForward(context.Background(), c, x, r, x.jobs[0]))
	r, _ = s.Get(r.ID)
	w.id = r.ID
	if x.approvals != 1 || !r.bootBound(host.actual) || !r.Access.exact(host.actual, r.ID, accessClosed) {
		t.Fatal("no startup plan")
	}
	earlier := time.Now().UTC().Add(-time.Minute)
	r.Access.Dispatched = earlier
	r.Access.Startup.Grant.Issued = earlier
	returnOK(t, s.Put(r))
	return a, c, x, w, r
}

func TestBootHandoffPriorityReadSurvivesRestart(t *testing.T) {
	a, c, x, w, r := bootConsolePlan(t)
	c.path = filepath.Join(t.TempDir(), "agents.json")
	c.live = map[string]*replAgentLive{}
	if list := w.store.bootOperations(); len(list) != 1 || !list[0].needsBootReceipt(c) {
		t.Fatal("missing priority observation")
	}
	// A normal refresh can be waiting for an unrelated server. Observing
	// the single approved job must not depend on that refresh finishing.
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.refreshBootSource(r.Agent)
	if !r.needsBootReceipt(c) || r.bootBoundary(c) {
		t.Fatal("ordinary round treated as final")
	}
	pin := c.agents[0].Thumbprint
	c.agents[0].Thumbprint = returnPin("F")
	if r.needsBootReceipt(c) {
		t.Fatal("priority observation followed a changed pairing")
	}
	c.agents[0].Thumbprint = pin
	x.jobs[0] = returnView(x.jobs[0].Spec, time.Now().UTC().Add(-5*time.Second), true)
	c.refreshBootSource(r.Agent)
	reopened := &replConsole{path: c.path}
	reopened.loadSeen()
	if r.needsBootReceipt(c) || !r.bootBoundary(reopened) || w.sent != 0 || x.approvals != 1 {
		t.Fatal("verified copy was lost or the action repeated")
	}
	c.seenDirty = true
	if !r.needsBootReceipt(c) || r.bootBoundary(c) {
		t.Fatal("unwritten copy receipt")
	}
	c.refreshBootSource(r.Agent)
	if r.needsBootReceipt(c) || !r.bootBoundary(c) {
		t.Fatal("save was not recovered")
	}
	// The copy boots with the same agent name and an inherited, paused
	// source job. Later observations must preserve the original boundary.
	x.jobs[0] = returnView(x.jobs[0].Spec, time.Now().UTC(), false)
	x.jobs[0].Status.State, x.jobs[0].Status.Message = replStatePaused, replOnDestination
	c.refreshBootSource(r.Agent)
	if !r.bootBoundary(c) || !r.bootStarted(c, time.Now().UTC().Add(-time.Second)) {
		t.Fatal("startup lost the saved final copy")
	}
	returnOK(t, w.store.bootNote(&r, bootAttention, bootHelp))
	if len(a.rvStoreGet().bootOperations()) != 0 {
		t.Fatal("still checking after explicit stop")
	}
}

func TestBootHandoffRetiresPendingReplyAfterShutdown(t *testing.T) {
	a, c, x, w, r := bootConsolePlan(t)
	start := time.Now().UTC().Add(-time.Second).Truncate(time.Millisecond)
	w.ready = r.Access.Startup.Grant.request(start, nativeHash("shutdown"))
	w.host.actual.Original.Power = "Off"
	replNoteSeenHost(c.seen, r.Agent, r.Server, []replJobView{returnView(x.jobs[0].Spec, start.Add(-5*time.Second), true)})
	a.bootTick(c)
	if w.sent != 1 || w.answer == "" {
		t.Fatal("expected one in-flight approval")
	}
	w.host.actual.Replacement.Power = "Off"
	pending, _ := w.store.Get(r.ID)
	if _, err := hyperVBootExchange(context.Background(), bootRequest(w.host.actual, "answer", pending.Access.Startup, w.ready)); err != errAccessPower {
		t.Fatal("accepted an answer for a stopped machine")
	}
	a.bootTick(c)
	a.bootTick(c)
	current, _ := w.store.Get(r.ID)
	if w.removed != 1 || w.answer != "" || w.sent != 1 || w.read != 1 || current.Access.bootBlocked() || current.Access.Startup.State != bootAttention {
		t.Fatal("left the response on the stopped machine or retried it")
	}
	if !current.Access.at(accessClosed) || current.canOpenAccess(accessTestReplacement) || current.Access.Startup.Evidence != nil || x.approvals != 1 {
		t.Fatal("power off treated as a successful startup")
	}
}

func TestBootHandoffConsoleRecoversLostAnswer(t *testing.T) {
	a, c, x, w, r := bootConsolePlan(t)
	g := r.Access.Startup.Grant
	w.lost = true
	start := time.Now().UTC().Add(-time.Second).Truncate(time.Millisecond)
	w.ready = g.request(start, nativeHash("fresh"))
	w.host.actual.Original.Power = "Off"
	a.bootTick(c)
	if w.read != 0 {
		t.Fatal("no copy receipt")
	}
	replNoteSeenHost(c.seen, r.Agent, r.Server, []replJobView{returnView(x.jobs[0].Spec, start.Add(-5*time.Second), true)})
	c.seenDirty = true
	a.bootTick(c)
	c.seenDirty = false
	w.host.actual.Original.Power = "Running"
	a.bootTick(c)
	w.host.actual.Original.Power = "Off"
	w.host.actual.Replacement.Rules = append(w.host.actual.Replacement.Rules, "other")
	a.bootTick(c)
	w.host.actual.Replacement.Rules = r.Access.rules(r.ID, accessReplacement, accessClosed)
	a.serviceMode = true
	a.bootTick(c)
	a.serviceMode = false
	if w.read != 0 {
		t.Fatal("unverified access or authority")
	}
	a.bootTick(c)
	if w.sent != 1 || w.answer == "" || w.removed != 0 {
		t.Fatal("missing answer")
	}
	s := &rvStore{path: w.store.path}
	a.reverse.store = s
	r, _ = s.Get(r.ID)
	if r.Access.Startup.Permit == "" || r.Access.Startup.State != bootChallenge {
		t.Fatal("outstanding answer forgotten")
	}
	for _, v := range []any{r.view(), s.List(), s.accessIndex()} {
		body := returnJSON(v)
		if strings.Contains(body, g.Tag) || strings.Contains(body, w.answer) {
			t.Fatal("private challenge in console view")
		}
	}
	q := map[string]any{"id": r.ID, "action": "access-test", "accessVersion": r.Access.Version, "sole": true, "services": true, "confirm": r.Name, "reference": "case-89"}
	accessPost(t, a, q, 409)
	q["action"] = "access-manual"
	accessPost(t, a, q, 409)
	q["action"] = "access-test"
	x.peer = accessPeer{Adapter: g.Receiver, Boot: g.To, Started: &bootEvidence{Tag: g.Tag, Started: start.Add(-10 * time.Second), Result: bootApplied, Profile: g.Profile}}
	a.bootTick(c)
	if w.removed != 0 || w.sent != 1 {
		t.Fatal("accepted boot before final receipt or repeated answer")
	}
	x.peer.Started.Started = start.Add(-time.Second)
	a.bootTick(c)
	if w.removed != 0 || w.sent != 1 {
		t.Fatal("another boot used the same network approval")
	}
	x.peer.Started.Started = start
	a.bootTick(c)
	a.bootTick(c)
	r, _ = s.Get(r.ID)
	if w.sent != 1 || w.removed != 1 || w.answer != "" || w.host.writes != 2 || !r.Access.at(accessClosed) || !r.Access.startupOK(accessReplacement) {
		t.Fatal("no unique confirmation or traffic changed")
	}
	if strings.Contains(returnJSON(r.view()), g.Tag) {
		t.Fatal("private confirmation in view")
	}
	if r.view().canOpenAccess(accessTestReplacement) {
		t.Fatal("a public view cannot authorize traffic")
	}
	unsafe := rvClone(r)
	unsafe.Access.Startup.Permit = "not retired"
	if unsafe.canOpenAccess(accessTestReplacement) {
		t.Fatal("pending answer cannot authorize traffic")
	}
	q["accessVersion"] = r.Access.Version
	x.peer.Started.Profile = nativeHash("new profile")
	accessPost(t, a, q, 409)
	x.peer.Started.Profile = g.Profile
	x.peer.Started.Started = start.Add(time.Millisecond)
	accessPost(t, a, q, 409)
	x.peer.Started.Started = start
	accessPost(t, a, q, 200)
	r, _ = s.Get(r.ID)
	if !r.Access.at(accessTestReplacement) || w.host.writes != 3 {
		t.Fatal("no test isolation")
	}
	q["action"], q["accessVersion"] = "access-open", r.Access.Version
	accessPost(t, a, q, 409)
	q["expected"], q["read"], q["write"], q["readBack"] = "one", "one", "two", "two"
	x.peer.Boot = g.From
	accessPost(t, a, q, 409)
	x.peer.Boot = g.To
	accessPost(t, a, q, 200)
}

func TestBootHandoffConsoleConflictOrStale(t *testing.T) {
	for _, mode := range []string{"foreign", "stale", "wrong", "expired", "unrequested change", "already correct", "manual"} {
		t.Run(mode, func(t *testing.T) {
			a, c, x, w, r := bootConsolePlan(t)
			s := w.store
			g := r.Access.Startup.Grant
			now := time.Now().UTC()
			replNoteSeenHost(c.seen, r.Agent, r.Server, []replJobView{returnView(x.jobs[0].Spec, now.Add(-10*time.Second), true)})
			w.host.actual.Original.Power = "Off"
			x.peer = accessPeer{Adapter: g.Receiver, Boot: g.To}
			expected := bootAttention
			switch mode {
			case "foreign":
				w.answer = "unknown answer"
			case "stale":
				w.ready = g.request(now.Add(-20*time.Second), nativeHash("stale"))
			case "wrong":
				w.ready = "unrelated"
			case "expired":
				r.Access.Startup.Grant.Issued = now.Add(-bootWindow)
				returnOK(t, s.Put(r))
			case "unrequested change":
				expected = bootWaiting
				x.peer.Started = &bootEvidence{Tag: g.Tag, Started: now.Add(-time.Second), Result: bootApplied, Profile: g.Profile}
			case "already correct":
				expected = bootConfirmed
				x.peer.Started = &bootEvidence{Tag: g.Tag, Started: now.Add(-time.Second), Result: bootIntact, Profile: g.Profile}
			case "manual":
				expected = bootManual
				q := map[string]any{"id": r.ID, "action": "access-manual", "accessVersion": r.Access.Version, "sole": true, "services": true, "confirm": r.Name, "reference": "case-89"}
				w.host.actual.Original.Power = "Running"
				accessPost(t, a, q, 409)
				w.host.actual.Original.Power = "Off"
				accessPost(t, a, q, 200)
			}
			a.bootTick(c)
			r, _ = s.Get(r.ID)
			if w.sent != 0 || w.removed != 0 || !r.Access.at(accessClosed) || w.host.writes != 2 || r.Access.Startup.State != expected {
				t.Fatalf("state %s, expected %s", r.Access.Startup.State, expected)
			}
		})
	}
}

func TestBootHandoffReturnWaitsForNewBoot(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "lost"}[lost], func(t *testing.T) {
			r, forward, e, old := returnFixture(t)
			host, base, peer := isolationFixture()
			n := sampleBootNetwork()
			x := &accessFixture{host: r.Server, peer: accessPeer{Boot: peer.Target, Target: peer.Boot, Adapter: peer.Receiver, Receiver: peer.Adapter, Profile: &n}}
			a, c, s := isolationApp(t, host, x)
			w := &bootWire{t: t, host: host, store: s, id: r.ID}
			a.reverse.boot = w.call
			d := r.Disks[0]
			reverse, err := r.rvGuidedSpec(forward, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint}, []vmReceiverDisk{{Name: d.Target, Device: d.Device, Identity: d.Identity, Size: d.Size, Overwrite: true}})
			returnOK(t, err)
			reverse.ID = "reverse"
			job := returnView(reverse, old.Add(time.Minute), false)
			x.jobs = []replJobView{job}
			q := returnReview(t, r, e)
			returnOK(t, s.rvSeed(&r, q, old, func() (replJobView, error) { return job, nil }))
			r.Access = base.Access
			r.Access.Choice.Restore = true
			r.Access.Profile = &n
			r.Access.State = accessClosed
			host.actual = r.Access.desired(host.actual, r.ID, accessClosed)
			now := time.Now().UTC().Add(-time.Minute)
			freeze := rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Reference: "freeze", Sole: true, Services: true}
			returnOK(t, s.rvRecordDecision(&r, "freeze", freeze, now))
			returnOK(t, a.rvReviewedCutover(context.Background(), x, r.Agent, job))
			r, _ = s.Get(r.ID)
			if r.Access.Startup == nil || !r.bootBound(host.actual) || !r.Access.Startup.Grant.Original || x.approvals != 1 {
				t.Fatal("no reverse handoff")
			}
			returnRefuse(t, a.rvReviewedCutover(context.Background(), x, r.Agent, job))
			r.Access.Startup.Grant.Issued = now.Add(time.Second)
			returnOK(t, s.Put(r))
			g := r.Access.Startup.Grant
			final := returnView(reverse, now.Add(10*time.Second), true)
			c.path = filepath.Join(t.TempDir(), "agents.json")
			c.live = map[string]*replAgentLive{}
			if !r.needsBootReceipt(c) {
				t.Fatal("missed the return copy")
			}
			x.jobs[0] = final
			c.refreshBootSource(r.Agent)
			if r.needsBootReceipt(c) {
				t.Fatal("still requesting the same return receipt")
			}
			proof := c.Seen(r.Agent, r.ReverseJob)
			e.Stage, e.Report, e.Frozen = rvCopying, "final-report", true
			e.Original = e.Replacement
			review := rvClone(r)
			review.Return.Reverse = proof.Boundary
			e.Boundary = rvEvidenceTemplate(review).Boundary
			q = returnReview(t, review, e)
			host.actual.Replacement.Power = "Off"
			w.ready = g.request(now.Add(40*time.Second), nativeHash("original"))
			a.bootTick(c)
			if w.read != 0 {
				t.Fatal("network action before restart")
			}
			restarts := 0
			restart := func() error {
				restarts++
				prior, _ := (&rvStore{path: s.path}).Get(r.ID)
				if prior.Return.Step != rvStarting || prior.Return.Writer != "unknown" {
					t.Fatal("restart not saved")
				}
				if lost {
					return errors.New("connection closed")
				}
				return nil
			}
			when := now.Add(30 * time.Second)
			broken := rvClone(r)
			broken.Access.Startup = nil
			returnRefuse(t, s.rvSwitch(&broken, q, proof, when, restart))
			returnOK(t, s.rvSwitch(&r, q, proof, when, restart))
			reopen := func() {
				s = &rvStore{path: s.path}
				a.reverse.store = s
				r, _ = s.Get(r.ID)
			}
			reopen()
			returnRefuse(t, s.rvSwitch(&r, q, proof, when, restart))
			if restarts != 1 || r.Return.Step != rvStarting || r.Return.Writer != "unknown" || !r.bootBoundary(c) || r.bootStarted(c, when) {
				t.Fatal("premature ownership or stale startup")
			}
			a.bootTick(c)
			reopen()
			if w.sent != 1 || r.Return.Step != rvStarting {
				t.Fatal("access advanced before verification")
			}
			x.host = r.Return.Boundary.Host
			x.peer = accessPeer{Adapter: g.Receiver, Boot: g.To, Started: &bootEvidence{Tag: g.Tag, Result: bootApplied, Profile: g.Profile, Started: now.Add(40 * time.Second)}}
			a.bootTick(c)
			reopen()
			if restarts != 1 || w.sent != 1 || w.removed != 1 || host.writes != 0 || !r.Access.at(accessClosed) || !r.Access.startupOK(accessOriginal) || r.Return.Step != rvClient || r.Return.Writer != "unconfirmed" {
				t.Fatal("return did not stop for the client test")
			}
			accessPost(t, a, map[string]any{"id": r.ID, "action": "access-test", "accessVersion": r.Access.Version, "revision": r.Return.Version, "sole": true, "services": true, "confirm": r.Name, "reference": "test"}, 200)
			if host.writes != 1 {
				t.Fatal("tester not admitted")
			}
		})
	}
}

// Rule 318: a sealed refusal note from the copied system replaces the
// generic wait with what happened and the fix, and sends nothing to it.
func TestBootHandoffShowsTheCopiedSystemsReason(t *testing.T) {
	for _, tc := range []struct {
		name, note string
		shown      bool
	}{{"sealed", "lease", true}, {"forged", "lease/" + nativeHash("x"), false}, {"other-grant", "other", false}} {
		t.Run(tc.name, func(t *testing.T) {
			a, c, x, w, r := bootConsolePlan(t)
			g := r.Access.Startup.Grant
			switch tc.name {
			case "sealed":
				w.note = g.note(tc.note)
			case "other-grant":
				o := g
				o.Tag = returnPin("Q")
				w.note = o.note("lease")
			default:
				w.note = tc.note
			}
			start := time.Now().UTC().Add(-time.Second).Truncate(time.Millisecond)
			w.host.actual.Original.Power = "Off"
			replNoteSeenHost(c.seen, r.Agent, r.Server, []replJobView{returnView(x.jobs[0].Spec, start.Add(-5*time.Second), true)})
			a.bootTick(c)
			current, _ := w.store.Get(r.ID)
			b := current.Access.Startup
			if w.read != 1 || w.sent != 0 || x.approvals != 1 || !current.Access.at(accessClosed) || b.Evidence != nil || b.Permit != "" {
				t.Fatal("a note changed access or answered the guest")
			}
			if !tc.shown {
				if b.State == bootAttention || strings.Contains(b.Message, "DHCP") {
					t.Fatalf("unsealed note shown: %s %s", b.State, b.Message)
				}
				return
			}
			if b.State != bootAttention || !strings.Contains(b.Message, "DHCP") || !strings.Contains(b.Message, r.Access.Profile.Addresses[0].IP) || strings.Contains(b.Message, "No startup confirmation yet") {
				t.Fatalf("state %s message %q", b.State, b.Message)
			}
			if len(w.store.bootOperations()) != 0 {
				t.Fatal("still waiting on a system that stopped")
			}
		})
	}
}
