package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func sampleBootNetwork() bootNetwork {
	n := bootNetwork{Addresses: []bootAddress{{"192.0.2.10", 24, false}, {"2001:db8:7::10", 64, false}, {"192.0.2.11", 24, true}}, Routes: []bootRoute{{"192.0.2.1", 20}}, DNS: []string{"192.0.2.53", "2001:db8:7::53"}}
	_ = n.normalize()
	return n
}

func bootExample(t *testing.T) (bootParcel, replJobSpec, time.Time) {
	t.Helper()
	_, r, peer := isolationFixture()
	_, spec, _, _ := returnFixture(t)
	spec.Disks[0].Target = "disk-2"
	spec.Disks[0].TargetDevice = peer.Target
	now := time.Now().UTC().Truncate(time.Second)
	n := sampleBootNetwork()
	tag, err := bootNonce()
	returnOK(t, err)
	g := bootGrant{Tag: tag, Operation: r.ID, Source: r.Access.Source, Revision: rvRevision(spec), From: peer.Boot, To: peer.Target, Adapter: peer.Adapter, Receiver: peer.Receiver, Profile: nativeHash(n), Issued: now.Add(-time.Minute)}
	if !g.matches(spec) {
		t.Fatal("bad fixture")
	}
	return bootParcel{Grant: g, Profile: n, State: bootReady}, spec, now
}

func TestBootHandoffAddresses(t *testing.T) {
	n := sampleBootNetwork()
	returnOK(t, n.normalize())
	if !n.contains("192.0.2.10") || n.contains("192.0.2.1") {
		t.Fatal("address lookup")
	}
	diff, err := n.missing(n)
	returnOK(t, err)
	if !diff.empty() {
		t.Fatal("existing settings would change")
	}
	diff, err = n.missing(bootNetwork{})
	returnOK(t, err)
	if nativeHash(diff) != nativeHash(n) {
		t.Fatal("incomplete dual-stack restoration")
	}
	partial := n.clone()
	partial.Addresses = partial.Addresses[:2]
	partial.Routes = nil
	diff, err = n.missing(partial)
	returnOK(t, err)
	if len(diff.Addresses) != 1 || diff.Addresses[0].IP != "2001:db8:7::10" || len(diff.DNS) != 0 || len(diff.Routes) != 1 {
		t.Fatal(diff)
	}
	for _, bad := range []string{"", "0.0.0.0", "127.0.0.1", "169.254.3.4", "255.255.255.255", "192.0.2.255", "192.0.2.0", "224.0.0.1", "192.0.2.11", "::1", "fe80::1", "2001:db8::11%4", "::ffff:192.0.2.88", "dns-name"} {
		c := n.clone()
		c.Addresses[0].IP = bad
		returnRefuse(t, c.normalize())
	}
	for _, mutate := range []func(*bootNetwork){
		func(v *bootNetwork) { v.Addresses[0].Prefix = 33 },
		func(v *bootNetwork) { v.Addresses[0].Prefix = 0 },
		func(v *bootNetwork) { v.Routes[0].Gateway = "198.51.100.1" },
		func(v *bootNetwork) { v.Routes[0].Gateway = "192.0.2.0" },
		func(v *bootNetwork) { v.Routes[0].Gateway = "192.0.2.255" },
		func(v *bootNetwork) { v.Routes[0].Metric = -1 },
		func(v *bootNetwork) { v.Routes = append(v.Routes, v.Routes[0]) },
		func(v *bootNetwork) { v.DNS = append(v.DNS, v.DNS[0]) },
		func(v *bootNetwork) { v.DNS[0] = "bad" },
		func(v *bootNetwork) { v.Addresses = nil },
		func(v *bootNetwork) {
			for i := range v.Addresses {
				v.Addresses[i].Skip = true
			}
		},
	} {
		c := n.clone()
		mutate(&c)
		returnRefuse(t, c.normalize())
	}
	for _, mutate := range []func(*bootNetwork){
		func(v *bootNetwork) { v.Addresses[0].Prefix = 25 },
		func(v *bootNetwork) { v.Addresses[0].Skip = true },
		func(v *bootNetwork) { v.Addresses[0].IP = "192.0.2.40" },
		func(v *bootNetwork) { v.Routes[0].Gateway = "192.0.2.3" },
		func(v *bootNetwork) { v.Routes[0].Metric++ },
		func(v *bootNetwork) { v.DNS[0] = "192.0.2.55" },
	} {
		c := n.clone()
		mutate(&c)
		_, err = n.missing(c)
		returnRefuse(t, err)
	}
}

func TestBootHandoffOfferHasOneScopeAndDeadline(t *testing.T) {
	p, spec, now := bootExample(t)
	g := p.Grant
	nonce := nativeHash("challenge")
	key := g.request(now.Add(-10*time.Second), nonce)
	answer := g.answer(key, now)
	if !g.permits(key, answer, now) || !bootDeadline(answer).Equal(now.Add(bootLease)) {
		t.Fatal("release missing")
	}
	for _, bad := range []string{"", answer + "/x", "broken/" + nativeHash("test"), g.answer(key, now.Add(time.Second)), g.answer(key, now.Add(-bootLease)), g.answer("other", now)} {
		if g.permits(key, bad, now) {
			t.Fatal("stale or foreign approval")
		}
	}
	for _, mutate := range []func(*bootGrant){
		func(h *bootGrant) { h.Tag = nativeHash("earlier") },
		func(h *bootGrant) { h.To = nativeHash("other") },
		func(h *bootGrant) { h.Receiver = h.Adapter },
		func(h *bootGrant) { h.Profile = nativeHash("stale") },
		func(h *bootGrant) { h.Original = true },
		func(h *bootGrant) { h.Issued = now.Add(-bootWindow) },
	} {
		b := g
		mutate(&b)
		if b.challenge(key) || b.permits(key, answer, now) {
			t.Fatal("grant crossed copies")
		}
	}
	fake := rvCutoverApproval{Forward: true, Operation: g.Operation, Revision: g.Revision, Frozen: now, Startup: &g}
	if fake.checkedBoot(spec, g.From, returnPin("A"), now) {
		t.Fatal("accepted a caller-only plan")
	}
	fake.parcel = &p
	if !fake.checkedBoot(spec, g.From, returnPin("A"), now) || fake.checkedBoot(spec, g.To, returnPin("A"), now) || fake.checkedBoot(spec, g.From, returnPin("B"), now) {
		t.Fatal("wrong source binding")
	}
}

func TestBootHandoffOnlyFromFinalSnapshot(t *testing.T) {
	p, spec, now := bootExample(t)
	j := &replJob{spec: spec, boot: &p}
	if j.savedBoot() != nil {
		t.Fatal("ordinary copies cannot arm")
	}
	item := replSavedJob{Spec: spec, Boot: &p}
	for _, state := range []string{replStateIdle, replStateSyncing, replStateCutover, replStateCutDone, replStatePaused} {
		item.Status.State = state
		if inheritBoot(item, p.Grant.To) != nil {
			t.Fatal("not the final snapshot")
		}
	}
	item.Status.State = replStateCutover
	item.Status.CutoverAttempt = 1
	if inheritBoot(item, p.Grant.To) == nil || inheritBoot(item, p.Grant.From) != nil {
		t.Fatal("wrong system disk")
	}
	item.Spec.Name = "edited"
	if inheritBoot(item, p.Grant.To) != nil {
		t.Fatal("changed job")
	}
	item.Spec = spec
	p.Started = now
	p.State = bootApplying
	if inheritBoot(item, p.Grant.To) != nil {
		t.Fatal("rearmed")
	}
	item.Status.State = replStatePaused
	item.Status.Message = replOnDestination
	if b := inheritBoot(item, p.Grant.To); b == nil || b.State != bootApplying {
		t.Fatal("lost outstanding decision")
	}
	if strings.Contains(returnJSON(replJobView{Spec: spec, Status: item.Status}), p.Grant.Tag) {
		t.Fatal("private handoff in poll")
	}
}

type bootGuestFixture struct {
	replPlatform
	before                 bootReading
	after                  bootNetwork
	tick                   time.Time
	offers, changes, reads int
	fail, drift, expired   bool
	notes                  []string
	readErr                string
}

func (w *bootGuestFixture) bootNote(ctx context.Context, g bootGrant, reason string) error {
	w.notes = append(w.notes, g.note(reason))
	return nil
}

func (w *bootGuestFixture) bootRead(ctx context.Context, mac string) (bootReading, error) {
	w.reads++
	if w.readErr != "" {
		return bootReading{Refused: w.readErr}, errBootNetwork
	}
	if w.drift && w.reads == 2 {
		w.before.Started = w.tick.Add(-time.Second)
	}
	return w.before, nil
}
func (w *bootGuestFixture) bootOffer(ctx context.Context, g bootGrant, ready string) (time.Time, error) {
	w.offers++
	if w.fail || !g.challenge(ready) {
		return time.Time{}, errBootPending
	}
	if w.expired {
		return w.tick, nil
	}
	return w.tick.Add(bootLease), nil
}
func (w *bootGuestFixture) bootApply(ctx context.Context, mac string, old bootReading, add bootNetwork, until time.Time) error {
	if old.Guard != "initial" || add.empty() || w.offers != 1 {
		return errors.New("missing guard")
	}
	w.changes++
	w.before.Profile = w.after.clone()
	w.before.Leases = nil
	return nil
}

func TestBootHandoffGuestWaitsAndVerifies(t *testing.T) {
	for _, tc := range []struct {
		name           string
		offers, writes int
		last           string
	}{
		{"restore", 1, 1, bootApplied}, {"correct", 0, 0, bootIntact}, {"old-boot", 0, 0, bootRefused}, {"conflict", 0, 0, bootRefused}, {"changed-boot", 1, 0, bootRefused},
		{"lost-host", 1, 0, bootRefused}, {"expired", 1, 0, bootRefused}, {"no-journal", 1, 0, bootApplying}, {"wrong-result", 1, 1, bootRefused}, {"wrong-disk", 0, 0, ""}, {"already-sent", 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, spec, now := bootExample(t)
			a := &replAgent{sourcePin: returnPin("A"), bootDevice: p.Grant.To, now: func() time.Time { return now }}
			w := &bootGuestFixture{before: bootReading{Started: now.Add(-10 * time.Second), Guard: "initial"}, after: p.Profile.clone(), tick: now}
			a.platform = w
			switch tc.name {
			case "correct":
				w.before.Profile = p.Profile.clone()
			case "old-boot":
				w.before.Started = p.Grant.Issued
			case "conflict":
				w.before.Profile = p.Profile.clone()
				w.before.Profile.DNS[0] = "192.0.2.7"
			case "changed-boot":
				w.drift = true
			case "lost-host":
				w.fail = true
			case "expired":
				w.expired = true
			case "wrong-result":
				w.after.DNS = nil
			case "wrong-disk":
				a.bootDevice = p.Grant.From
			case "already-sent":
				p.State = bootApplying
			}
			var last string
			a.runCopiedBoot(context.Background(), w, p, func(state string, at time.Time) bool {
				if state == bootApplying && w.changes != 0 {
					t.Fatal("changed the adapter before persistence")
				}
				last = state
				p.State = state
				p.Started = at
				return tc.name != "no-journal"
			})
			if w.offers != tc.offers || w.changes != tc.writes || last != tc.last {
				t.Fatalf("offers=%d writes=%d result=%s", w.offers, w.changes, last)
			}
			if last == bootApplied || last == bootIntact {
				j := &replJob{spec: spec, boot: &p, status: replJobStatus{State: replStatePaused, Message: replOnDestination}}
				a.jobs = map[string]*replJob{spec.ID: j}
				info, e := a.accessPeer(context.Background(), accessQuery{Startup: p.Grant.Tag}, p.Grant.Receiver)
				returnOK(t, e)
				if !p.Grant.accepts(info.Started, now) {
					t.Fatal("no live proof")
				}
				w.before.Profile.DNS = nil
				_, e = a.bootProof(context.Background(), p.Grant.Tag, p.Grant.Receiver)
				returnRefuse(t, e)
				_, e = a.bootProof(context.Background(), p.Grant.Tag, p.Grant.Adapter)
				returnRefuse(t, e)
			}
		})
	}
}

// Rule 318: a new adapter that only holds a DHCP lease is restored under the
// same one-time permit; a lease beside the adapter's own settings, or any
// other refusal, leaves one sealed note the console turns into plain words.
func TestBootLeaseReleasedAndRefusalsExplained(t *testing.T) {
	for _, tc := range []struct {
		name           string
		offers, writes int
		last, note     string
	}{
		{"lease-only", 1, 1, bootApplied, ""},
		{"lease-and-static", 0, 0, bootRefused, "lease"},
		{"lease-and-match", 0, 0, bootRefused, "lease"},
		{"read-dynamic", 0, 0, bootRefused, "lease"},
		{"read-adapter", 0, 0, bootRefused, "adapter"},
		{"read-unknown", 0, 0, bootRefused, ""},
		{"conflict", 0, 0, bootRefused, "settings"},
		{"lost-host", 1, 0, bootRefused, "host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, now := bootExample(t)
			clock := now
			step := time.Duration(0)
			if strings.HasPrefix(tc.name, "read-") {
				step = 3 * time.Minute // past the start-up retry window
			}
			a := &replAgent{sourcePin: returnPin("A"), bootDevice: p.Grant.To, now: func() time.Time { clock = clock.Add(step); return clock }}
			w := &bootGuestFixture{before: bootReading{Started: now.Add(-10 * time.Second), Guard: "initial", Leases: []string{"IPv4"}}, after: p.Profile.clone(), tick: now}
			a.platform = w
			switch tc.name {
			case "lease-and-static":
				w.before.Profile = bootNetwork{Addresses: []bootAddress{{IP: "192.0.2.50", Prefix: 24}}}
			case "lease-and-match":
				w.before.Profile = p.Profile.clone()
			case "read-dynamic":
				w.readErr = "dynamic"
			case "read-adapter":
				w.readErr = "adapter"
			case "read-unknown":
				w.readErr = "something else"
			case "conflict":
				w.before.Leases = nil
				w.before.Profile = p.Profile.clone()
				w.before.Profile.DNS[0] = "192.0.2.7"
			case "lost-host":
				w.fail = true
			}
			var last string
			a.runCopiedBoot(context.Background(), w, p, func(state string, at time.Time) bool {
				last = state
				return true
			})
			if w.offers != tc.offers || w.changes != tc.writes || last != tc.last {
				t.Fatalf("offers=%d writes=%d result=%s", w.offers, w.changes, last)
			}
			if tc.note == "" {
				if len(w.notes) != 0 {
					t.Fatalf("unexpected note %v", w.notes)
				}
				return
			}
			if len(w.notes) != 1 || p.Grant.noteReason(w.notes[0]) != tc.note {
				t.Fatalf("notes %v", w.notes)
			}
			other := p.Grant
			other.Tag = returnPin("Z")
			if other.noteReason(w.notes[0]) != "" || p.Grant.noteReason(tc.note+"/"+returnPin("Y")) != "" || p.Grant.noteReason("open/"+p.Grant.noteSeal("open")) != "" {
				t.Fatal("note accepted without its seal")
			}
			msg := bootNoteMessage(tc.note, &p.Profile, true)
			if strings.Contains(msg, "No startup confirmation yet") || !strings.Contains(msg, "Keep clients blocked") || !strings.Contains(msg, "will be repeated") {
				t.Fatal(msg)
			}
			if tc.note == "lease" && !strings.Contains(msg, p.Profile.Addresses[0].IP) {
				t.Fatalf("fix does not name the reviewed address: %s", msg)
			}
			if !strings.Contains(bootNoteMessage(tc.note, &p.Profile, false), "Record a manual startup check") {
				t.Fatal("foreground fix missing")
			}
		})
	}
}
