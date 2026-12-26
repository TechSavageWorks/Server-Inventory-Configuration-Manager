//go:build windows

package main

import (
	"context"
	"errors"
	"time"
)

type tripDispatchKey struct{}

type tripDispatch struct {
	Review, Operation, Revision string
	Back                        bool
	At                          time.Time
}

func (b tripDispatch) bind(g *bootGrant, ac *clientAccess, now time.Time) error {
	if g == nil || !g.valid() || g.Rehearsal != "" || b.Back != g.Original || b.Revision != g.Revision ||
		!recoveryDigest(b.Review) || b.Operation != g.Operation || now.Before(b.At) || now.Sub(b.At) >= 6*time.Hour ||
		g.Issued.Before(b.At) || !g.fresh(now) || ac == nil || !ac.at(accessClosed) ||
		!ac.Choice.Background || !ac.Choice.Applications || !ac.Choice.Restore {
		return errBootChanged
	}
	g.Rehearsal = nativeHash(b)
	return nil
}

// Only the current console and a reviewed, isolated cutover can issue a
// grant. The source machine must still report exactly the reviewed settings.
func (a *application) stageBoot(ctx context.Context, c replAgentAPI, r *rvRecord, v replJobView, role string, approval *rvCutoverApproval) error {
	ac := r.Access
	if ac == nil || !ac.Choice.Restore {
		return nil
	}
	if ac.Profile == nil || !ac.at(accessClosed) || ac.bootBlocked() || !accessJob(v.Spec) || v.Status.State == replStateCutDone || v.Status.State == replStateCutover {
		return errBootChanged
	}
	if b := ac.Startup; b != nil && !ac.startupOK(role) {
		// A completed forward startup can hand off to a new reverse copy.
		// A missing answer is never permission to replay a cutover.
		return errors.New("a startup check is already pending. Review the copy before requesting another cutover")
	}
	info, err := accessReadPeer(ctx, c, accessQuery{Job: v.Spec.ID, Revision: approval.Revision, Profile: true})
	if err != nil || info.Profile == nil || info.Profile.normalize() != nil || nativeHash(info.Profile) != nativeHash(ac.Profile) {
		return errBootChanged
	}
	p, err := ac.inspect(ctx, a.accessDriver(), r.ID)
	if err != nil {
		return err
	}
	if !ac.owner(p, role, info, true) {
		return errAccessPeer
	}
	if check, e := a.bootBridge()(ctx, bootRequest(p, "probe", nil, "")); e != nil || !check.OK {
		return errBootExchange
	}
	tag, err := bootNonce()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	g := bootGrant{Tag: tag, Operation: r.ID, Issued: now, Original: role == accessReplacement, Source: ac.Source, From: info.Boot, To: info.Target, Adapter: info.Adapter, Receiver: info.Receiver, Revision: approval.Revision, Profile: nativeHash(ac.Profile)}
	if b, ok := ctx.Value(tripDispatchKey{}).(tripDispatch); ok {
		if err = b.bind(&g, ac, now); err != nil {
			return err
		}
	}
	if !g.matches(v.Spec) {
		return errBootChanged
	}
	// Preserve only the synthetic fixture ID from the verified move.
	// A plan first enabled on return has no earlier application values.
	if g.Original && ac.Choice.Applications && !ac.Dispatched.IsZero() {
		if ac.Startup == nil || ac.Startup.State != bootConfirmed || !ac.startupOK(accessReplacement) {
			return errBootChanged
		}
		ac.ForwardProbe = nativeHash(ac.Startup.Grant)
	}
	ac.Startup = &bootAttempt{Grant: g, State: bootWaiting, At: now}
	ac.record("startup-waiting", "")
	approval.Startup = &g
	return nil
}

func (r rvRecord) bootBound(p accessPair) bool {
	a := r.Access
	if a == nil || !a.Choice.Restore || a.Startup == nil || a.Profile == nil || !a.matches(p) {
		return false
	}
	g := a.Startup.Grant
	if !g.valid() || g.Operation != r.ID || g.Source != a.Source || g.Profile != nativeHash(a.Profile) {
		return false
	}
	if g.Original {
		return r.Return != nil && g.Revision == r.Return.ReverseRevision && g.From == a.ReplacementDisk && g.To == a.OriginalDisk && g.Adapter == accessMAC(p.Replacement.MAC) && g.Receiver == accessMAC(p.Original.MAC)
	}
	return g.Revision == a.JobRevision && g.From == a.OriginalDisk && g.To == a.ReplacementDisk && g.Adapter == accessMAC(p.Original.MAC) && g.Receiver == accessMAC(p.Replacement.MAC)
}

// The agent's start message can never substitute for the saved final
// round. For a return also require the reviewed report and restart intent.
func (r rvRecord) bootBoundary(c *replConsole) bool {
	a := r.Access
	if a == nil || a.Startup == nil || !a.Choice.Restore || !a.at(accessClosed) {
		return false
	}
	g, f := a.Startup.Grant, r.Return
	if !g.Original {
		seen := c.Seen(r.Agent, r.Job)
		return f == nil && r.State == rvStateAccess && r.accessReceipt(seen) && !seen.Boundary.Point.Before(g.Issued)
	}
	if f == nil || f.Hold != "" || f.Step != rvStarting || f.Reverse == nil || f.Final == nil || r.State != rvStateProtecting || r.ReverseJob == "" {
		return false
	}
	seen := c.Seen(r.Agent, r.ReverseJob)
	b := seen.Boundary
	return b != nil && *b == *f.Reverse && b.Operation == r.ID && b.Job == r.ReverseJob && b.Revision == g.Revision && b.Source == g.Source &&
		!b.Point.Before(g.Issued) && b.Completed.Equal(seen.CutoverAt) && !b.Completed.After(time.Now())
}

// A running Windows instance from before the final copy (or, on the
// way back, before the approved restart) is never the requested boot.
func (r rvRecord) bootStarted(c *replConsole, at time.Time) bool {
	if at.IsZero() || at.After(time.Now()) || !r.bootBoundary(c) {
		return false
	}
	if f := r.Return; f != nil {
		return at.After(f.Reverse.Completed) && at.After(f.Final.At)
	}
	b := c.Seen(r.Agent, r.Job).Boundary
	return b != nil && at.After(b.Completed)
}

// Both observers use the same state machine. Each has its own durable
// writer. A service watch never writes the signed-in user's return store.
type bootSave func(rvRecord) error

func (s *rvStore) bootNote(r *rvRecord, state, message string) error {
	return bootSave(s.Put).note(r, state, message)
}

func (save bootSave) note(r *rvRecord, state, message string) error {
	b := r.Access.Startup
	if b.State == state && b.Message == message {
		return nil
	}
	if state != b.State {
		r.Access.record("startup-"+state, "")
	}
	b.State, b.Message, b.At = state, message, time.Now().UTC()
	return save(*r)
}

func (r rvRecord) bootProof(ctx context.Context, c *replConsole, p accessPair) (*bootEvidence, error) {
	a := r.Access
	if !r.bootBound(p) {
		return nil, errAccessDrift
	}
	g := a.Startup.Grant
	rec, ok := c.Record(r.Agent)
	if !ok || nativeHash(vmNormalizeThumbprint(rec.Thumbprint)) != g.Source {
		return nil, errAccessPeer
	}
	client, err := c.Client(r.Agent)
	if err != nil {
		return nil, errAccessPeer
	}
	host := r.Server
	if g.Original {
		host = r.Return.Boundary.Host
	}
	probe, cancel := context.WithTimeout(ctx, 6*time.Second)
	h, err := client.Hello(probe)
	cancel()
	if err != nil || !rvAgentMatches(h, host) {
		return nil, errBootPending
	}
	info, err := accessReadPeer(ctx, client, accessQuery{Startup: g.Tag})
	if err != nil || !a.owner(p, g.role(), info, false) || !a.Startup.verifies(info.Started, time.Now().UTC()) || !r.bootStarted(c, info.Started.Started) {
		return nil, errBootPending
	}
	return info.Started, nil
}

func (a *application) bootRetire(ctx context.Context, save bootSave, r *rvRecord, p accessPair) error {
	b := r.Access.Startup
	if b.Permit == "" {
		return nil
	}
	out, err := a.bootBridge()(ctx, bootRequest(p, "retire", b, ""))
	if err != nil || !out.OK || out.Answer != "" {
		return errBootExchange
	}
	b.Permit = ""
	return save(*r)
}

const bootHelp = "Keep both servers isolated. Check the Windows startup and adapter settings. No restart or network change will be repeated."
const bootListening = "The previous server is off. Waiting for Windows and its paired agent on the copied disk."
const bootDelayed = "No startup confirmation yet. Check the copied disk, Hyper-V Data Exchange and the Windows agent. Keep clients blocked while checks continue."

// This is also the crash recovery path. No call here issues a restart,
// grants test access, or admits ordinary clients. Only verified boot and
// network evidence can advance a pending automatic return to client testing.
func (a *application) checkBoot(ctx context.Context, save bootSave, c *replConsole, r *rvRecord) error {
	ac := r.Access
	if !ac.active() || ac.Startup == nil || !ac.Choice.Restore || ac.Choice.Background != a.serviceMode {
		return errBootPending
	}
	b := ac.Startup
	if b.State != bootWaiting && b.State != bootChallenge && b.State != bootVerifying {
		return nil
	}
	g := b.Grant
	if !r.bootBoundary(c) {
		return errBootPending
	}
	p, err := ac.inspect(ctx, a.accessDriver(), r.ID)
	if err != nil || !r.bootBound(p) {
		return errAccessDrift
	}
	if !p.permits(g.role()) || !g.fresh(time.Now().UTC()) {
		if b.Permit != "" {
			if err = a.bootRetire(ctx, save, r, p); err != nil {
				return err
			}
			return save.note(r, bootAttention, bootHelp)
		}
		if !g.fresh(time.Now().UTC()) {
			return save.note(r, bootAttention, bootHelp)
		}
		return errAccessPower
	}
	// First look for a challenge. A VM whose addresses already match can
	// answer directly over the paired connection without an address write.
	var early bootFreshRead
	if b.State == bootWaiting {
		parallel := g.Rehearsal != "" && a.serviceMode && a.reverse.boot == nil && a.reverse.access == nil && ac.at(accessClosed) && b.RequestedBootMS == 0 && b.Permit == ""
		bus, proof, err := bootJoinReads(ctx, parallel,
			func() (bootReply, error) { return a.bootBridge()(ctx, bootRequest(p, "read", b, "")) },
			func() (*bootEvidence, error) { return r.bootProof(ctx, c, p) })
		early = proof
		if err != nil || !bus.OK {
			return errBootExchange
		}
		if bus.Answer != "" {
			return save.note(r, bootAttention, bootHelp)
		}
		// Rule 318: the copied system stopped and said why. Show it in plain
		// words; the agent will not try again, so nothing here is repeated.
		if reason := g.noteReason(bus.Note); bus.Ready == "" && reason != "" && b.Permit == "" {
			return save.note(r, bootAttention, bootNoteMessage(reason, ac.Profile, ac.Choice.Background))
		}
		if bus.Ready != "" {
			started := g.requestStart(bus.Ready)
			if !r.bootStarted(c, started) || b.RequestedBootMS != 0 || b.Permit != "" {
				return save.note(r, bootAttention, bootHelp)
			}
			b.RequestedBootMS = started.UnixMilli()
			b.Permit = g.answer(bus.Ready, time.Now().UTC())
			if err = save.note(r, bootChallenge, "Waiting for the copied Windows system to verify its network settings."); err != nil {
				return err
			}
			// Even when the reply is lost the saved state forbids replay.
			if _, err = a.bootBridge()(ctx, bootRequest(p, "answer", b, bus.Ready)); err != nil {
				return errBootPending
			}
			return nil
		}
		if b.Message != bootListening && b.Message != bootDelayed {
			if err = save.note(r, bootWaiting, bootListening); err != nil {
				return err
			}
		} else if b.Message == bootListening && time.Since(b.At) > 5*time.Minute {
			if err = save.note(r, bootWaiting, bootDelayed); err != nil {
				return err
			}
		}
	}
	if b.State == bootChallenge && time.Now().After(bootDeadline(b.Permit)) {
		if err = a.bootRetire(ctx, save, r, p); err != nil {
			return err
		}
		if err = save.note(r, bootVerifying, "Checking the paired Windows agent after startup."); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	evidence, err, consumed := early.take(now, b, func(v *bootEvidence) bool {
		return ctx.Err() == nil && r.bootBound(p) && ac.exact(p, r.ID, accessClosed) && p.permits(g.role()) && b.verifies(v, now) && r.bootStarted(c, v.Started)
	})
	if !consumed {
		evidence, err = r.bootProof(ctx, c, p)
	}
	if err != nil {
		if b.State == bootVerifying && time.Since(b.At) > 3*time.Minute {
			return save.note(r, bootAttention, bootHelp)
		}
		return err
	}
	if err = a.bootRetire(ctx, save, r, p); err != nil {
		return err
	}
	p, err = ac.inspect(ctx, a.accessDriver(), r.ID)
	if err != nil || !p.permits(g.role()) || !r.bootBound(p) || !r.bootStarted(c, evidence.Started) {
		return errAccessDrift
	}
	b.Evidence = rvCopyReceipt(evidence)
	if g.Original {
		r.Return.advance(rvClient, "unconfirmed", "", time.Now().UTC())
	}
	return save.note(r, bootConfirmed, "")
}

// If integration services are unavailable, a human can have Windows
// repaired independently. Still require a verified final copy, the
// matching live agent on the intended disk and adapter, and the old VM
// off. The normal client transaction and release approvals remain separate.
func (a *application) bootManualCheck(ctx context.Context, s *rvStore, c *replConsole, r *rvRecord, q rvConfirmation) error {
	ac := r.Access
	if ac == nil || ac.Startup == nil || ac.Choice.Background || ac.Choice.Applications || !ac.Choice.Restore || !accessConfirm(q, r.Name) || !r.bootBoundary(c) {
		return errBootPending
	}
	b := ac.Startup
	if b.State == bootManual || b.State == bootConfirmed || b.Permit != "" && time.Now().Before(bootDeadline(b.Permit)) {
		return errBootPending
	}
	if b.Grant.Original && r.rvCurrent(q) != nil {
		return errBootPending
	}
	p, err := r.accessServing(ctx, c, a.accessDriver(), b.Grant.role(), accessClosed)
	if err != nil {
		return err
	}
	if !r.bootBound(p) {
		return errAccessDrift
	}
	if err = a.bootRetire(ctx, s.Put, r, p); err != nil {
		return err
	}
	if b.Grant.Original {
		if !q.Sole || !q.Services || r.Return.Step != rvStarting {
			return errBootPending
		}
		r.Return.advance(rvClient, "original", q.Reference, time.Now().UTC())
	}
	ac.record("manual-boot-review", q.Reference)
	return s.bootNote(r, bootManual, "Startup and network settings checked by the operator.")
}

// A source can shut down shortly after its last verified round. The normal
// refresh also waits for unrelated servers, receiver media and updates. Give
// just the approved source its own read of the final receipt during that
// window. Nothing here starts a copy or resends an uncertain request.
func (s *rvStore) bootOperations() []rvRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	if s.problem != nil {
		return nil
	}
	var out []rvRecord
	for _, r := range s.records {
		a := r.Access
		if !a.at(accessClosed) || !a.Choice.Restore || a.Startup == nil {
			continue
		}
		switch a.Startup.State {
		case bootWaiting, bootChallenge, bootVerifying:
			out = append(out, rvClone(*r))
		}
	}
	return out
}

func (r rvRecord) needsBootReceipt(c *replConsole) bool {
	b := r.Access.Startup
	g := b.Grant
	if b.State != bootWaiting || !g.valid() || !g.fresh(time.Now()) || g.Operation != r.ID || g.Source != r.Access.Source {
		return false
	}
	job := r.Job
	if g.Original {
		f := r.Return
		if f == nil || r.State != rvStateProtecting || f.Step != rvCopying || g.Revision != f.ReverseRevision {
			return false
		}
		job = r.ReverseJob
	} else if r.Return != nil || r.State != rvStateAccess || r.Access.Dispatched.IsZero() || g.Revision != r.Access.JobRevision {
		return false
	}
	seen := c.Seen(r.Agent, job)
	rec, ok := c.Record(r.Agent)
	return ok && job != "" && (seen.CutoverAt.IsZero() || seen.PendingSave) && nativeHash(vmNormalizeThumbprint(rec.Thumbprint)) == g.Source
}

func (c *replConsole) refreshBootSource(agent string) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c.RefreshOne(ctx, agent)
}

func (a *application) watchBoots(c *replConsole) {
	ticker := time.NewTicker(replPollInterval)
	defer ticker.Stop()
	for {
		a.mu.Lock()
		done := a.closing || a.repl.console != c
		a.mu.Unlock()
		if done || a.serviceMode {
			return
		}
		pending := a.rvStoreGet().bootOperations()
		if len(pending) != 0 {
			go a.bootTick(c)
			// A slow agent must not consume another pair's shutdown window.
			seen := map[string]bool{}
			for _, r := range pending {
				if !r.Access.Choice.Background && !seen[r.Agent] && r.needsBootReceipt(c) {
					seen[r.Agent] = true
					go c.refreshBootSource(r.Agent)
				}
			}
		}
		<-ticker.C
	}
}

// The service owns background grants exclusively. The signed-in console
// imports their saved evidence but can never issue a second network reply.
// Refreshing the UI and reading a record are strictly read-only operations.
func (a *application) bootTick(c *replConsole) {
	if a.serviceMode {
		return
	}
	s := a.rvStoreGet()
	for _, v := range s.bootOperations() {
		if !v.Access.Choice.Background && !v.bootBoundary(c) {
			continue
		}
		if !a.reverse.operation.TryLock() {
			return
		}
		r, ok := s.Get(v.ID)
		if ok && r.Access != nil && r.Access.Choice.Background {
			if r.Access.at(accessClosed) && r.Access.Startup != nil && r.Access.Startup.State == bootWaiting {
				if err := a.syncBootWatch(s, c, &r); err != nil {
					// Keep polling for a recovered service, but never assume the console
					// can take over an unconfirmed network change.
					_ = s.bootNote(&r, bootWaiting, err.Error())
				}
			}
		} else if ok && r.bootBoundary(c) && a.beginCriticalOperation() {
			ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
			err := a.checkBoot(ctx, s.Put, c, &r)
			cancel()
			a.endCriticalOperation()
			if err == errAccessPower || err == errAccessDrift || err == errBootExchange {
				// Keep the reason visible without creating a new approval or updating
				// the record on every pass.
				if current, found := s.Get(r.ID); found && current.Access != nil && current.Access.Startup != nil {
					b := current.Access.Startup
					if b.State == bootWaiting && b.Message != err.Error() {
						_ = s.bootNote(&current, b.State, err.Error())
					}
				}
			}
		}
		a.reverse.operation.Unlock()
	}
}
