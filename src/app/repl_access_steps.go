package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *rvStore) accessFor(agent, job string) (rvRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	for _, v := range s.records {
		if v.Agent == agent && v.Access.active() && (job == "" || v.Job == job || v.ReverseJob == job || v.Return != nil && v.Return.Protected != nil && v.Return.Protected.Job == job) {
			return rvClone(*v), true
		}
	}
	return rvRecord{}, false
}

// A different job or a second pairing can still point at the same raw
// receiver. Only the two jobs in this operation may request its handoff.
func (s *rvStore) accessCutover(agent string, spec replJobSpec, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	if s.problem != nil {
		return s.problem
	}
	for _, r := range s.records {
		if !r.Access.active() {
			continue
		}
		if agent == r.Agent {
			// Another job could shut down this same writer even when
			// none of its destination disks are part of the pair.
			if spec.ID == "" || r.Job != spec.ID && r.ReverseJob != spec.ID || !s.accessAvailableLocked(*r) {
				return errAccessReserved
			}
			if action != "cutover" {
				return errors.New("open the isolated job and use Cut over now so both adapters can be checked")
			}
			continue
		}
		for _, d := range spec.Disks {
			if d.TargetDevice != "" && (d.TargetDevice == r.Access.OriginalDisk || d.TargetDevice == r.Access.ReplacementDisk) {
				return errors.New("this disk belongs to another client isolation plan. Review Isolated jobs before cutover")
			}
		}
	}
	return nil
}

var errAccessReserved = errors.New("another isolation plan uses this server, disk, adapter or address. Check Isolated jobs and confirm ownership before continuing")

// A job ID is local to its agent. Names and a hash of the whole pair
// alone cannot detect a single disk or adapter shared by two jobs.
func (s *rvStore) accessAvailable(r rvRecord) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	return s.accessAvailableLocked(r)
}

func (s *rvStore) accessAvailableLocked(r rvRecord) bool {
	if s.problem != nil || r.Access == nil {
		return false
	}
	for _, item := range s.records {
		if item.ID == r.ID {
			if item.Agent != r.Agent || item.Job != r.Job || r.Access.Version == 0 && item.Access.active() {
				return false
			}
			continue
		}
		if !item.Access.active() {
			continue
		}
		if item.Agent == r.Agent || r.Access.overlaps(item.Access) {
			return false
		}
	}
	return true
}

func (a *clientAccess) overlaps(b *clientAccess) bool {
	if a.Source == b.Source || a.Hardware == b.Hardware {
		return true
	}
	for _, disk := range []string{a.OriginalDisk, a.ReplacementDisk} {
		if disk != "" && (disk == b.OriginalDisk || disk == b.ReplacementDisk) {
			return true
		}
	}
	for _, id := range a.Resources {
		for _, other := range b.Resources {
			if id == other {
				return true
			}
		}
	}
	if !strings.EqualFold(a.Host, b.Host) {
		return false
	}
	for _, name := range []string{a.Choice.Original, a.Choice.Replacement} {
		if strings.EqualFold(name, b.Choice.Original) || strings.EqualFold(name, b.Choice.Replacement) {
			return true
		}
	}
	if !strings.EqualFold(a.Network, b.Network) {
		return false
	}
	// The same test client can check several servers. Its exception
	// must never admit one of those servers as the test client.
	if a.Profile != nil {
		for _, addr := range a.Profile.Addresses {
			if addr.IP == b.Choice.TestIP || b.Profile != nil && b.Profile.contains(addr.IP) {
				return true
			}
		}
	}
	return b.Profile != nil && b.Profile.contains(a.Choice.TestIP)
}

func (r rvRecord) accessCurrent(version int) error {
	if !r.Access.active() || version != r.Access.Version {
		return errors.New("client access changed. Reopen this operation before continuing")
	}
	return nil
}

func (a *clientAccess) record(state, reference string) {
	a.Version++
	a.Events = append(a.Events, accessEvent{At: time.Now().UTC(), State: state, Reference: reference})
}

func (a *clientAccess) bound(agent replAgentRecord, job replJobSpec) bool {
	return a != nil && a.Source == nativeHash(vmNormalizeThumbprint(agent.Thumbprint)) && a.JobRevision == rvRevision(job) && accessJob(job)
}

// Compare the active agent's actual connection and system disk with
// Hyper-V. The receiver is required for setup, freeze and cutover, but
// must be OFF when admitting either a tester or ordinary clients.
func (a *clientAccess) owner(p accessPair, role string, info accessPeer, receiver bool) bool {
	if !a.matches(p) {
		return false
	}
	x, y := p.Original, p.Replacement
	boot, other := a.OriginalDisk, a.ReplacementDisk
	if role == accessReplacement {
		x, y = y, x
		boot, other = other, boot
	} else if role != accessOriginal {
		return false
	}
	if x.Power != "Running" || info.Adapter != accessMAC(x.MAC) || info.Boot != boot || !recoveryDigest(boot) || !recoveryDigest(other) || boot == other {
		return false
	}
	if receiver {
		return y.Power == "Running" && info.Receiver == accessMAC(y.MAC) && info.Target == other
	}
	return y.Power == "Off"
}

func (r rvRecord) canOpenAccess(state string) bool {
	a, f := r.Access, r.Return
	if !a.active() || a.Pending != "" {
		return false
	}
	if a.expiredApproval(time.Now()) || !a.startupOK(strings.TrimPrefix(state, "test-")) {
		return false
	}
	switch state {
	case accessTestReplacement:
		return a.State == accessClosed && f == nil && r.State == rvStateAccess
	case accessReplacement:
		return a.State == accessTestReplacement && f == nil && r.State == rvStateAccess
	case accessTestOriginal:
		return a.State == accessClosed && f != nil && f.Hold == "" && f.Step == rvClient && f.Final != nil && f.Reverse != nil
	case accessOriginal:
		return a.State == accessTestOriginal && f != nil && f.Hold == "" && f.Step == rvProtect && f.Writer == "original" && !f.ClientAt.IsZero()
	}
	return false
}

// Rule 319: when admitting traffic is refused, say which condition holds
// and what to do. Only the words change; canOpenAccess still decides. A
// check that already ran is never queued again for the same startup.
func (r rvRecord) accessRefusal(next string, q rvConfirmation, check func(rvRecord) applicationProof, now time.Time) error {
	a := r.Access
	if r.Return != nil {
		if err := r.rvCurrent(q); err != nil {
			return err
		}
	}
	if !a.active() {
		return errors.New("client isolation is not active for this server. Reopen it to see its current state")
	}
	if a.Pending != "" {
		return errors.New("the last isolation change is still being confirmed. Choose Check now; clients stay blocked until it is saved")
	}
	role := strings.TrimPrefix(next, "test-")
	name := "replacement"
	if role == accessOriginal {
		name = "original server"
	}
	if a.State == next && next == "test-"+role {
		if a.Choice.Applications && check != nil {
			p := check(r)
			switch {
			case p.Passed:
				return errors.New("the test client is already admitted and the application check passed. Choose Open access to admit ordinary clients")
			case !p.At.IsZero():
				return fmt.Errorf("the application check already ran for this startup and did not pass: %s It runs only once per startup, so it and its test writes are never repeated. Keep ordinary clients blocked, fix what it names and remove any test values it wrote, then choose Block to close the test client again", strings.TrimSpace(p.Message))
			}
			return errors.New("the test client is already admitted and the application check runs only once for this startup. Wait for its result with Check now; it will not be started a second time")
		}
		return fmt.Errorf("the test client is already admitted to the %s. Finish the client test and choose Open access, or choose Block to close it again", name)
	}
	if a.State == role {
		return fmt.Errorf("ordinary clients already reach the %s. There is nothing more to admit", name)
	}
	if next == role && a.State == accessClosed {
		return errors.New("allow the test client and complete its check before opening access to ordinary clients")
	}
	if a.expiredApproval(now) {
		return errBootExpired
	}
	if !a.startupOK(role) {
		if a.Startup != nil && a.Startup.State == bootAttention && a.Startup.Message != "" {
			return errors.New("Windows startup on the " + name + " needs attention: " + a.Startup.Message)
		}
		return fmt.Errorf("Windows startup on the %s is not confirmed yet. Wait for the startup check with Check now; clients stay blocked", name)
	}
	if r.Return != nil {
		return errors.New("the guided return is at a different step. Follow the step it shows; clients stay blocked")
	}
	return errors.New("traffic cannot be admitted from this state. Choose Check now to reload the record; clients stay blocked")
}

func (s *rvStore) accessPublish(r *rvRecord, next, ref string) error {
	a := r.Access
	copy := rvClone(*r)
	copy.Access.Pending = ""
	copy.Access.State = next
	copy.Access.record(next, ref)
	if next == accessRemoved && copy.State == rvStateAccess {
		copy.State = rvStateCancelled
	}
	if next == accessClosed && copy.Return != nil && copy.Return.Step == rvProtect {
		copy.Return.ClientAt = time.Time{}
		copy.Return.advance(rvClient, "unconfirmed", ref, time.Now().UTC())
	}
	if err := s.Put(copy); err != nil {
		return errors.New("the isolation result could not be saved. Keep both clients and the old server isolated")
	}
	*a = *copy.Access
	if r.Return != nil {
		*r.Return = *copy.Return
	}
	r.State = copy.State
	return nil
}

// Reserve the complete pair and save intent under one journal lock.
// A competing job must see the pending operation before either provider
// can change an adapter. Never hold this lock during a provider call.
func (s *rvStore) stageAccess(r *rvRecord, p accessPair, next, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	a := r.Access
	if a == nil || !a.matches(p) {
		return errAccessDrift
	}
	first := a.Version == 0 && a.State == accessRemoved && a.Pending == ""
	if first {
		if next != accessOriginal && next != accessReplacement || p.Original.Power != "Running" || p.Replacement.Power != "Running" || !a.exact(p, r.ID, accessRemoved) {
			return errors.New("use two unreserved Hyper-V adapters without existing network rules")
		}
		if !s.accessAvailableLocked(*r) {
			return errAccessReserved
		}
	} else {
		current, ok := s.getLocked(r.ID)
		if !ok || current.Agent != r.Agent || current.Job != r.Job || current.accessCurrent(a.Version) != nil || nativeHash(current.Access) != nativeHash(a) {
			return errAccessDrift
		}
		if next == accessClosed || next == accessRemoved {
			if !a.known(p, r.ID) {
				return errAccessDrift
			}
		} else if !r.canOpenAccess(next) || !a.exact(p, r.ID, a.State) {
			return errAccessDrift
		} else if !s.accessAvailableLocked(*r) {
			return errAccessReserved
		}
		if !p.permits(next) {
			return errAccessPower
		}
	}
	if next == accessClosed && a.at(next) && a.exact(p, r.ID, next) {
		return nil
	}
	before := rvClone(*r)
	// A restrictive recovery may follow a lost reply to a test request.
	// Remember the possible exception until its removal is confirmed.
	if a.Pending == accessTestOriginal || a.Pending == accessTestReplacement {
		a.State = a.Pending
	}
	a.Pending = next
	a.record("pending-"+next, ref)
	if err := s.putLocked(*r); err != nil {
		*r = before
		return errors.New("client isolation could not be recorded. Hyper-V was not changed")
	}
	return nil
}

// The console operation lock still covers the provider call and the
// related agent action. Recheck both adapters and powers at the host.
func (s *rvStore) accessChange(ctx context.Context, driver accessProvider, r *rvRecord, p accessPair, next, ref string) error {
	if err := s.stageAccess(r, p, next, ref); err != nil {
		return err
	}
	a := r.Access
	if a.Pending == "" {
		return nil
	} // Both adapters were already blocked.
	first := a.Version == 1 && a.State == accessRemoved // Only enrollment starts at version zero.
	target := a.desired(p, r.ID, next)
	q := a.request()
	q.Before, q.After = &p, &target
	got, err := driver(ctx, q)
	if err == nil && a.exact(got, r.ID, next) && got.Original.Power == p.Original.Power && got.Replacement.Power == p.Replacement.Power {
		if err = s.accessPublish(r, next, ref); err == nil {
			return nil
		}
	}
	// Never retry a relaxation. Try to close BOTH sides after any uncertain
	// change, even if the user has closed the window. A late answer can only
	// confirm a hold, never decide who owns the workload.
	if !first && next != accessClosed && next != accessRemoved {
		timeout, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		if now, e := driver(timeout, a.request()); e == nil && a.known(now, r.ID) {
			if e = s.accessChange(timeout, driver, r, now, accessClosed, ""); e == nil {
				return errors.New("the access change was not confirmed. Both machines were blocked again. Recheck ownership")
			}
		}
	}
	return errAccessUnknown
}

func (r rvRecord) requireAccess(state string) error {
	if r.Access != nil && !r.Access.at(state) {
		return errors.New("open Client isolation and check the current access step before continuing")
	}
	return nil
}

func (r rvRecord) accessReceipt(seen replSeenJob) bool {
	a, b := r.Access, seen.Boundary
	return a != nil && !a.Dispatched.IsZero() && b != nil && b.Operation == "" && b.Job == r.Job &&
		b.Source == a.Source && b.Revision == a.JobRevision && strings.EqualFold(b.Host, r.Server) &&
		!b.Completed.Before(a.Dispatched) && !b.Completed.After(time.Now().UTC()) && b.Completed.Equal(seen.CutoverAt) &&
		b.Disks != "" && b.Destinations != ""
}
