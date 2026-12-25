//go:build windows

package main

import (
	"context"
	"time"
)

// Run only the paired, read-only power-on proof alongside Data Exchange.
// Both calls must finish before deciding whether a challenge is present.
// This cannot issue, refresh or retire any network permit.
type bootFreshRead struct {
	evidence *bootEvidence
	err      error
	at       time.Time
}

func bootJoinReads(ctx context.Context, together bool, read func() (bootReply, error), proof func() (*bootEvidence, error)) (bootReply, bootFreshRead, error) {
	if e := ctx.Err(); e != nil {
		return bootReply{}, bootFreshRead{}, e
	}
	if !together {
		r, e := read()
		return r, bootFreshRead{}, e
	}
	got := make(chan bootFreshRead, 1)
	go func() { v, e := proof(); got <- bootFreshRead{v, e, time.Now()} }()
	r, e := read()
	x := <-got
	if ctx.Err() != nil {
		return bootReply{}, bootFreshRead{}, ctx.Err()
	}
	if e != nil || !r.OK || r.Ready != "" || r.Answer != "" || r.Note != "" {
		return r, bootFreshRead{}, e
	}
	return r, x, nil
}
func (x *bootFreshRead) take(now time.Time, attempt *bootAttempt, check func(*bootEvidence) bool) (*bootEvidence, error, bool) {
	v := *x
	*x = bootFreshRead{}
	if v.at.IsZero() {
		return nil, nil, false
	}
	if v.err != nil || v.evidence == nil || now.Before(v.at) || attempt == nil || attempt.State != bootWaiting || attempt.RequestedBootMS != 0 || attempt.Permit != "" || v.evidence.Result != bootIntact {
		return nil, errBootPending, true
	}
	// If Hyper-V or saving the listening state took longer, discard this
	// observation and use the normal, independent live query instead.
	if now.Sub(v.at) > 5*time.Second {
		return nil, nil, false
	}
	if !check(v.evidence) {
		return nil, errBootPending, true
	}
	return v.evidence, nil, true
}
