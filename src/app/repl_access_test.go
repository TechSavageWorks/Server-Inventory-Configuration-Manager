package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test provider has no connection to Hyper-V or the network.
type isolatedPair struct {
	actual  accessPair
	writes  int
	lost    bool
	badRead bool
}

func isolationFixture() (*isolatedPair, rvRecord, accessPeer) {
	p := accessPair{Host: "lab", Original: accessNode{Name: "oak", VM: "one", Adapter: "1", Switch: "s", Network: "internal", MAC: "00155D000001", Disk: "first", Power: "Running", Size: 4096},
		Replacement: accessNode{Name: "birch", VM: "two", Adapter: "2", Switch: "s", Network: "internal", MAC: "00155D000002", Disk: "second", Power: "Running", Size: 4096}}
	peer := accessPeer{Adapter: accessMAC(p.Original.MAC), Receiver: accessMAC(p.Replacement.MAC), Boot: nativeHash("disk-1"), Target: nativeHash("disk-2")}
	r := rvRecord{ID: "rvaccess", Agent: "agent", Job: "job-1", Name: "Orders", Server: "OAK", State: rvStateAccess}
	r.Access = &clientAccess{Choice: accessChoice{Original: "oak", Replacement: "birch", TCP: "443,8443", UDP: "443", TestIP: "192.0.2.30"},
		Host: p.Host, Network: p.Original.Network, Hardware: p.pin(), State: accessRemoved, Source: nativeHash(returnPin("A")), OriginalDisk: peer.Boot, ReplacementDisk: peer.Target}
	return &isolatedPair{actual: p}, r, peer
}

func (x *isolatedPair) apply(_ context.Context, q accessRequest) (accessPair, error) {
	if q.Before != nil {
		if q.After == nil || nativeHash(*q.Before) != nativeHash(x.actual) {
			return accessPair{}, errAccessDrift
		}
		x.writes++
		x.actual = *q.After
		if x.lost {
			x.lost = false
			return accessPair{}, errors.New("reply lost")
		}
		if x.badRead {
			x.badRead = false
			return *q.Before, nil
		}
	}
	return x.actual, nil
}

func TestClientIsolationScope(t *testing.T) {
	x, r, info := isolationFixture()
	a := r.Access
	valid := a.Choice
	valid.TCP = "8443, 443"
	returnOK(t, valid.normalize())
	if valid != a.Choice || !a.owner(x.actual, accessOriginal, info, true) {
		t.Fatal("unrecognized verified pair")
	}
	for _, set := range []func(*accessChoice){
		func(c *accessChoice) { c.UDP = "44379" },
		func(c *accessChoice) { c.Original = "oak*" }, func(c *accessChoice) { c.Replacement = "OAK" }, func(c *accessChoice) { c.Original = "oak\nvm" },
		func(c *accessChoice) { c.TestIP = "127.0.0.1" }, func(c *accessChoice) { c.TestIP = "::ffff:192.0.2.5" }, func(c *accessChoice) { c.TestIP = "192.0.2.5/24" },
		func(c *accessChoice) { c.TestIP = "255.255.255.255" }, func(c *accessChoice) { c.TestIP = "0.0.0.0" },
		func(c *accessChoice) { c.UDP = "67" }, func(c *accessChoice) { c.TCP = "0" }, func(c *accessChoice) { c.TCP = "44380" }, func(c *accessChoice) { c.TCP = "44390" }, func(c *accessChoice) { c.TCP = "1172" },
		func(c *accessChoice) { c.UDP = "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16" }, func(c *accessChoice) { c.TCP, c.UDP = "", "" },
		func(c *accessChoice) { c.TCP = "65536" }, func(c *accessChoice) { c.TCP = "22,22" }, func(c *accessChoice) { c.TCP = "1-65000" }, func(c *accessChoice) { c.TCP = "*" },
	} {
		c := valid
		set(&c)
		if c.normalize("agent.lab:1172") == nil {
			t.Errorf("accepted unsafe scope %+v", c)
		}
	}
	for _, change := range []func(*accessPair){
		func(p *accessPair) { p.Original.Adapter = p.Replacement.Adapter }, func(p *accessPair) { p.Original.VM = p.Replacement.VM },
		func(p *accessPair) { p.Original.Disk = "replacement vhdx" }, func(p *accessPair) { p.Host = "other" },
		func(p *accessPair) { p.Original.Switch = "production" }, func(p *accessPair) { p.Replacement.MAC = p.Original.MAC },
		func(p *accessPair) { p.Replacement.Power = "Saved" },
	} {
		p := x.actual
		change(&p)
		if a.owner(p, accessOriginal, info, true) {
			t.Fatal("accepted changed pair")
		}
	}
	if a.owner(x.actual, accessReplacement, info, true) || a.owner(x.actual, accessOriginal, info, false) {
		t.Fatal("accepted wrong owner")
	}
	checks := a.rules(r.ID, accessOriginal, accessTestOriginal)
	if len(checks) != 6 || !strings.HasSuffix(checks[1], "|Allow|TCP|443|192.0.2.30/32") || !strings.HasSuffix(checks[4], "|Deny|UDP|443|ANY") {
		t.Fatal(checks)
	}
	if accessLocalMAC(context.Background()) != "" || accessLocalMAC(context.WithValue(context.Background(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})) != "" {
		t.Fatal("accepted an unidentifiable adapter")
	}
}

func TestClientIsolationLostRepliesAndDrift(t *testing.T) {
	ctx := context.Background()
	x, r, _ := isolationFixture()
	path := filepath.Join(t.TempDir(), "reverse.json")
	s := &rvStore{path: path}
	change := func(state string) error { return s.accessChange(ctx, x.apply, &r, x.actual, state, "ops-1") }
	x.lost = true
	returnRefuse(t, change(accessOriginal))
	if x.writes != 1 || r.Access.Pending != accessOriginal {
		t.Fatal("initial reply guessed")
	}
	s = &rvStore{path: path}
	r, ok := s.accessFor("agent", "job-1")
	if !ok || !r.Access.active() {
		t.Fatal("restart lost the pending operation")
	}
	if _, err := r.Access.inspect(ctx, x.apply, r.ID); err == nil {
		t.Fatal("approved a lost response")
	}
	returnRefuse(t, change(accessReplacement))
	returnOK(t, change(accessClosed))
	if len(x.actual.Original.Rules) != 3 || len(x.actual.Replacement.Rules) != 3 {
		t.Fatal("both adapters required")
	}
	prev := rvClone(r)
	returnRefuse(t, change(accessRemoved))
	returnRefuse(t, change(accessTestReplacement))
	x.actual.Original.Power = "Off"
	x.lost = true
	returnRefuse(t, change(accessTestReplacement))
	if !r.Access.at(accessClosed) || !r.Access.exact(x.actual, r.ID, accessClosed) {
		t.Fatal("test exception persisted through lost response")
	}
	returnOK(t, change(accessTestReplacement))
	returnRefuse(t, s.accessChange(ctx, x.apply, &prev, x.actual, accessClosed, "stale"))
	x.badRead = true
	returnRefuse(t, change(accessReplacement))
	if !r.Access.at(accessClosed) || !r.Access.exact(x.actual, r.ID, accessClosed) {
		t.Fatal("readback mismatch must close both")
	}
	foreign := x.actual
	foreign.Original.Rules = []string{"123|Deny|TCP|777|ANY"}
	original := x.actual
	x.actual = foreign
	old := x.writes
	returnRefuse(t, change(accessClosed))
	returnRefuse(t, change(accessRemoved))
	if x.writes != old {
		t.Fatal("a foreign rule was modified")
	}
	x.actual = original
	x.actual.Replacement.Power = "Off"
	returnOK(t, change(accessRemoved))
	if r.Access.active() || r.State != rvStateCancelled || len(x.actual.Original.Rules)+len(x.actual.Replacement.Rules) != 0 {
		t.Fatal("incorrect retirement")
	}
	if _, ok = s.accessFor(r.Agent, r.Job); ok {
		t.Fatal("retired policy still active")
	}
	// Untrusted records, including one with the checksum stripped, cannot
	// be mistaken for a new/unmanaged operation on launch.
	returnOK(t, os.WriteFile(path, []byte(returnJSON(map[string]any{"records": []rvRecord{r}})), 0600))
	returnRefuse(t, (&rvStore{path: path}).health())
}

func TestClientIsolationRefusesUnrecordedOrReusedPolicy(t *testing.T) {
	ctx := context.Background()
	x, r, _ := isolationFixture()
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	returnOK(t, os.WriteFile(file, []byte("keep"), 0600))
	s := &rvStore{path: filepath.Join(file, "reverse.json")}
	returnRefuse(t, s.accessChange(ctx, x.apply, &r, x.actual, accessOriginal, "case"))
	if x.writes != 0 {
		t.Fatal("changed adapter before durable intent")
	}
	s = &rvStore{path: filepath.Join(dir, "reverse.json")}
	returnOK(t, s.accessChange(ctx, x.apply, &r, x.actual, accessOriginal, "case"))
	_, other, _ := isolationFixture()
	other.ID, other.Agent, other.Job = "rv2", "other", "job-2"
	if s.accessAvailable(other) {
		t.Fatal("second plan claimed shared adapter")
	}
	list := s.List()
	list[0].Access.Events[0].State = "altered"
	saved, _ := s.Get(r.ID)
	if saved.Access.Events[0].State == "altered" {
		t.Fatal("shared history")
	}
	if _, ok := s.Open(r.Agent, r.Job); ok {
		t.Fatal("isolation mistook a forward job for an open return")
	}
}

func TestClientIsolationForwardApproval(t *testing.T) {
	_, spec, _, _ := returnFixture(t)
	spec.Disks[0].Target, spec.Disks[0].TargetDevice = "disk-2", nativeHash("disk-2")
	now := time.Now()
	a := rvCutoverApproval{Forward: true, Operation: "rv123", Revision: rvRevision(spec), Frozen: now}
	if !a.matches(spec, now) || a.matches(spec, now.Add(6*time.Minute)) {
		t.Fatal("forward approval lifetime")
	}
	spec.CutoverAt = &now
	if a.matches(spec, now) {
		t.Fatal("accepted scheduled job")
	}
	spec.CutoverAt = nil
	spec.ReturnID = a.Operation
	a.Revision = rvRevision(spec)
	if a.matches(spec, now) {
		t.Fatal("forward approval reused for reverse")
	}
	a.Forward = false
	if !a.matches(spec, now) {
		t.Fatal("approved reverse refused")
	}
}

// Rule 319: a refused Allow test client or Open says why and what to do,
// and a failed check is never offered again for the same startup.
func TestAccessRefusalSaysWhyAndWhatToDo(t *testing.T) {
	_, base, _ := isolationFixture()
	now := time.Now()
	failed := func(rvRecord) applicationProof {
		return applicationProof{At: now, Message: "MSSQLSERVER must be running. Keep clients blocked and reconcile any writes."}
	}
	passed := func(rvRecord) applicationProof { return applicationProof{At: now, Passed: true} }
	waiting := func(rvRecord) applicationProof { return applicationProof{Message: "Waiting"} }
	for _, tc := range []struct {
		name, state, next, pending string
		apps                       bool
		check                      func(rvRecord) applicationProof
		want                       []string
	}{
		{"failed-check", accessTestReplacement, accessTestReplacement, "", true, failed, []string{"already ran", "MSSQLSERVER must be running", "never repeated", "Block"}},
		{"passed-check", accessTestReplacement, accessTestReplacement, "", true, passed, []string{"Open access"}},
		{"running-check", accessTestReplacement, accessTestReplacement, "", true, waiting, []string{"only once", "Check now"}},
		{"manual-test", accessTestReplacement, accessTestReplacement, "", false, nil, []string{"already admitted", "Open access"}},
		{"open-before-test", accessClosed, accessReplacement, "", true, failed, []string{"Allow the test client"}},
		{"already-open", accessReplacement, accessTestReplacement, "", false, nil, []string{"already reach"}},
		{"pending", accessClosed, accessTestReplacement, accessTestReplacement, false, nil, []string{"Check now"}},
		{"no-startup", accessClosed, accessTestReplacement, "", false, nil, []string{"not confirmed", "Check now"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rvClone(base)
			r.Access.State, r.Access.Pending, r.Access.Choice.Applications = tc.state, tc.pending, tc.apps
			r.Access.Choice.Restore = true
			err := r.accessRefusal(tc.next, rvConfirmation{}, tc.check, now)
			if err == nil {
				t.Fatal("no reason")
			}
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "check the current return step, client test and writer") {
				t.Fatal("generic refusal")
			}
			for _, w := range tc.want {
				if !strings.Contains(msg, strings.ToLower(w)) {
					t.Fatalf("%q missing %q", err, w)
				}
			}
		})
	}
	r := rvClone(base)
	r.Access.State = accessClosed
	r.Return = &rvReturn{Version: 3}
	if err := r.accessRefusal(accessTestOriginal, rvConfirmation{Revision: 2}, nil, now); err == nil || !strings.Contains(err.Error(), "Reopen") {
		t.Fatalf("stale return revision: %v", err)
	}
}
