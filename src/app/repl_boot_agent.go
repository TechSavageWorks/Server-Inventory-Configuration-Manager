package main

import (
	"context"
	"time"
)

// Bind the private final-copy settings on the agent itself. The address
// list is never taken from an action body or an arbitrary adapter name.
func (a *replAgent) bootCapture(ctx context.Context, local string) (bootNetwork, error) {
	w, ok := a.platform.(bootPlatform)
	if !ok || !recoveryDigest(local) {
		return bootNetwork{}, errBootNetwork
	}
	snap, err := w.bootRead(ctx, local)
	if err != nil || len(snap.Leases) != 0 || snap.Profile.normalize() != nil || snap.Started.IsZero() {
		return bootNetwork{}, errBootNetwork
	}
	return snap.Profile, nil
}

func (a *replAgent) prepareBoot(ctx context.Context, id, local string, p *rvCutoverApproval) error {
	g := p.Startup
	if g == nil || !g.valid() || g.Original == p.Forward || g.Operation != p.Operation || g.Revision != p.Revision ||
		g.Adapter != local || g.From != a.bootDevice || g.Source != nativeHash(a.sourcePin) || !g.fresh(a.now()) || a.now().Sub(g.Issued) > 5*time.Minute {
		return errBootChanged
	}
	info, err := a.accessPeer(ctx, accessQuery{Job: id, Revision: p.Revision, Profile: true}, local)
	if err != nil || info.Target != g.To || info.Receiver != g.Receiver || info.Profile == nil || nativeHash(info.Profile) != g.Profile {
		return errBootChanged
	}
	p.parcel = &bootParcel{Grant: *g, Profile: info.Profile.clone(), State: bootReady}
	return nil
}

func (p *rvCutoverApproval) checkedBoot(spec replJobSpec, from, source string, now time.Time) bool {
	g := p.Startup
	return g != nil && p.parcel.valid() && p.parcel.Grant == *g && p.parcel.State == bootReady && g.matches(spec) && g.From == from && g.Source == nativeHash(source) &&
		g.Operation == p.Operation && p.Forward != g.Original && g.fresh(now) && now.Sub(g.Issued) < 5*time.Minute
}

// A normal round, a restarted source and a live target cannot arm the
// destination. Only the snapshot of a reviewed *final* round carries it.
func (j *replJob) savedBoot() *bootParcel {
	if j.boot != nil && j.boot.Grant.matches(j.spec) && (j.status.State == replStateCutover && j.status.CutoverAttempt > 0 ||
		j.status.State == replStatePaused && j.status.Message == replOnDestination) {
		return j.boot
	}
	return nil
}

func inheritBoot(item replSavedJob, device string) *bootParcel {
	p := item.Boot
	if !p.valid() || p.Grant.To != device || !p.Grant.matches(item.Spec) {
		return nil
	}
	initial := item.Status.State == replStateCutover && item.Status.CutoverAttempt > 0 && p.State == bootReady && p.Started.IsZero()
	resumed := item.Status.State == replStatePaused && item.Status.Message == replOnDestination
	if !initial && !resumed {
		return nil
	}
	return p
}

func (a *replAgent) bootJob(j *replJob) bool {
	return j != nil && j.boot.valid() && j.pending == nil && j.status.State == replStatePaused && j.status.Message == replOnDestination &&
		!a.moved[j.spec.ID] && j.boot.Grant.To == a.bootDevice && j.boot.Grant.Source == nativeHash(a.sourcePin) && j.boot.Grant.matches(j.spec)
}

// This only runs on the Windows service's normal startup. A service
// restart may check a result, but can never repeat a network change.
func (a *replAgent) watchCopiedBoot(ctx context.Context) {
	w, ok := a.platform.(bootPlatform)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var candidate *replJob
	for _, j := range a.jobs {
		if !a.bootJob(j) || j.boot.State != bootReady || !j.boot.Grant.fresh(a.now()) {
			continue
		}
		if candidate != nil {
			return
		}
		candidate = j
	}
	if candidate == nil || a.stopping {
		return
	}
	parcel := *candidate.boot
	if parcel.Grant.Rehearsal != "" && (!parcel.reviewedFinal(candidate.spec, a.now()) || !parcel.matchesShares(candidate.status.ShareLocks)) {
		return
	}
	id := candidate.spec.ID
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runCopiedBoot(ctx, w, parcel, func(state string, at time.Time) bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			j := a.jobs[id]
			if j != candidate || !a.bootJob(j) || j.boot.Grant != parcel.Grant || a.stopping {
				return false
			}
			if j.boot.State != bootReady && !(j.boot.State == bootApplying && (state == bootApplied || state == bootRefused)) {
				return false
			}

			// Only the destination with this original, still-current grant may
			// restore the captured set. A service restart cannot replay it.
			if parcel.Grant.Rehearsal != "" && (state == bootApplied || state == bootIntact) {
				saved := j.status.ShareLocks
				finish, ok := a.platform.(interface {
					restoreCopiedShares(context.Context, string, bootParcel, []replShareLock) error
				})
				if !ok || !parcel.matchesShares(saved) || j.boot.ShareSeal != parcel.ShareSeal || j.spec.KeepSharesWritable || ctx.Err() != nil || !parcel.Grant.fresh(a.now()) ||
					!at.After(parcel.Grant.Issued) || at.After(a.now()) ||
					finish.restoreCopiedShares(ctx, a.dir, parcel, saved) != nil || !parcel.Grant.fresh(a.now()) {
					j.boot.State, j.boot.Started = bootRefused, at
					a.logLocked(j, "Startup held. Inspect the saved share permissions and the read-only copy before admitting clients. Do not repeat a change.")
					_ = a.saveLocked()
					return false
				}
				j.status.ShareLocks = nil
				j.boot.State, j.boot.Started = state, at
				if a.saveLocked() != nil {
					j.status.ShareLocks = saved
					j.boot.State = bootRefused
					return false
				}
				a.logLocked(j, "Restored and verified this copy's file shares before confirming Windows startup.")
				return true
			}
			j.boot.State, j.boot.Started = state, at
			if a.saveLocked() != nil {
				j.boot.State = bootRefused
				return false
			}
			return true
		})
	}()
}

// Keep all physical changes local to this copy. First inspect the adapter,
// wait for the host's one-time release, then read the adapter again. An
// already-correct adapter needs no release because nothing will be written.
func (a *replAgent) runCopiedBoot(ctx context.Context, w bootPlatform, p bootParcel, save func(string, time.Time) bool) {
	g := p.Grant
	if !p.valid() || g.To != a.bootDevice || g.Source != nativeHash(a.sourcePin) || p.State != bootReady || !g.fresh(a.now()) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, bootWindow-a.now().Sub(g.Issued))
	defer cancel()
	var start time.Time
	var until time.Time
	// Rule 318: leave the console one sealed reason before stopping.
	refuse := func(reason string) {
		if reason != "" && ctx.Err() == nil {
			_ = w.bootNote(ctx, g, reason)
		}
		save(bootRefused, start)
	}
	// Drivers and the exchange service can finish starting after our
	// service. Only retry the initial, read-only inventory.
	readyBy := a.now().Add(2 * time.Minute)
	for {
		reading, err := w.bootRead(ctx, g.Receiver)
		if err != nil && start.IsZero() && a.now().Before(readyBy) {
			if vmSleep(ctx, 3*time.Second) != nil {
				return
			}
			continue
		}
		if err != nil {
			refuse(bootReadReason(reading.Refused))
			return
		}
		if !reading.Started.After(g.Issued) || reading.Started.After(a.now()) || !start.IsZero() && !reading.Started.Equal(start) || !g.fresh(a.now()) {
			save(bootRefused, start)
			return
		}
		start = reading.Started
		// A new adapter that only holds a DHCP lease has nothing of its own
		// to keep. The same one-time permit releases the lease and writes the
		// reviewed addresses; any other dynamic setting is left alone.
		if len(reading.Leases) != 0 && !reading.Profile.empty() {
			refuse("lease")
			return
		}
		delta, err := p.Profile.missing(reading.Profile)
		if err != nil {
			refuse("settings")
			return
		}
		if delta.empty() {
			if len(reading.Leases) != 0 {
				refuse("lease")
				return
			}
			save(bootIntact, start)
			return
		}
		if until.IsZero() {
			nonce, err := bootNonce()
			if err != nil {
				save(bootRefused, start)
				return
			}
			until, err = w.bootOffer(ctx, g, g.request(start, nonce))
			if err != nil || until.IsZero() {
				if ctx.Err() == nil {
					refuse("host")
				}
				return
			}
			continue
		}
		if !a.now().Before(until) {
			refuse("host")
			return
		}
		if ctx.Err() != nil || !save(bootApplying, start) {
			return
		}
		if w.bootApply(ctx, g.Receiver, reading, delta, until) != nil {
			refuse("apply")
			return
		}
		after, err := w.bootRead(ctx, g.Receiver)
		if err != nil || len(after.Leases) != 0 || !after.Started.Equal(start) || after.Profile.normalize() != nil || nativeHash(after.Profile) != g.Profile {
			save(bootRefused, start)
			return
		}
		save(bootApplied, start)
		return
	}
}

// Only the read script's fixed reasons become notes.
func bootReadReason(raw string) string {
	switch raw {
	case "dynamic":
		return "lease"
	case "adapter":
		return "adapter"
	case "custom route", "gateway":
		return "route"
	case "exchange":
		return "exchange"
	}
	return ""
}

func (a *replAgent) bootProof(ctx context.Context, tag, local string) (*bootEvidence, error) {
	w, ok := a.platform.(bootPlatform)
	if !ok || !recoveryDigest(tag) {
		return nil, errBootPending
	}
	a.mu.Lock()
	var b bootParcel
	for _, j := range a.jobs {
		if a.bootJob(j) && j.boot.Grant.Tag == tag && j.boot.Grant.Receiver == local {
			b = *j.boot
			break
		}
	}
	a.mu.Unlock()
	if b.State != bootApplied && b.State != bootIntact {
		return nil, errBootPending
	}
	// Read the current addresses and start time again, independent of the
	// persisted result, including immediately before each access change.
	reading, err := w.bootRead(ctx, local)
	if err != nil || !reading.Started.Equal(b.Started) || reading.Profile.normalize() != nil {
		return nil, errBootPending
	}
	e := &bootEvidence{Tag: tag, Started: b.Started, Result: b.State, Profile: nativeHash(reading.Profile)}
	if !b.Grant.accepts(e, a.now()) {
		return nil, errBootPending
	}
	return e, nil
}
