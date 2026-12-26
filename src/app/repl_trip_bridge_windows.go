//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// An isolated sign-off may be requested for a return that already has
// a confirmed Windows start and a running observer, but no admission or
// write. Its only allowed hold is the initial share inventory check.
// The closed pair, data and recovery image are revalidated separately.
func (p tripPlan) observeConfirmedReturn() bool {
	return p.ClientDrain && p.delta() && recoveryDigest(p.ConfirmedReturn) &&
		p.Retirement == "" && p.ReconciledOperation == "" && p.ReconciledDigest == ""
}
func (p tripPlan) returnMapping(prev tripPlan, old tripReview) bool {
	if !p.observeConfirmedReturn() || p.ConfirmedReturn != nativeHash(old) || prev.ConfirmedReturn != "" ||
		nativeHash(prev) != old.Plan || !prev.ClientDrain || !prev.reconciledShape() || prev.Prior == p.Prior || prev.ProtectionIP == p.ProtectionIP ||
		prev.Name == p.Name || prev.Agent != p.Agent {
		return false
	}
	// The previous plan and any retirement are still bound to the consumed
	// review. They cannot be applied a second time in this separate scope.
	prev.ConfirmedReturn = p.ConfirmedReturn
	prev.ReconciledOperation, prev.ReconciledDigest = "", ""
	prev.Prior, prev.Retirement, prev.Name, prev.ProtectionIP, prev.MediaDir = p.Prior, "", p.Name, p.ProtectionIP, p.MediaDir
	return prev == p
}
func tripUnexpectedReturnFile(s string, observed bool) bool {
	s = strings.ToLower(s)
	switch s {
	case "return-observer-intent.json", "return-observer-issued.json", "return-confirmed.json":
		return !observed
	case "complete.json", "move.iso":
		return true
	}
	for _, prefix := range []string{"return-observer", "return-confirmed", "return-before-probe", "approve-return-test", "return-test", "return-confirm-client", "return-ordinary", "approve-return-open", "approve-protect", "protect-"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	if !observed {
		return false
	}
	// An after-probe, client or port receipt is also disqualifying even if
	// another event was lost.
	for _, prefix := range []string{"return-application", "return-after-probe", "return-closed-ports", "return-open-ports", "return-standard-client", "return-serving", "return-stop-observer"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func tripObserverHistory(dir string, old tripReview, p tripPlan, h tripHost, b *bootAttempt) error {
	if !p.observeConfirmedReturn() || nativeHash(old) != p.ConfirmedReturn || old.Hardware != h.key() ||
		h.Observer.ID != old.Observer || h.Observer.Name != p.Observer || h.Observer.State != "Running" ||
		b == nil || b.State != bootConfirmed || !b.Grant.Original || b.Evidence == nil {
		return errBootChanged
	}
	var before tripHost
	var intent map[string]string
	var issued string
	var saved struct {
		Confirmed time.Time     `json:"confirmed"`
		Grant     string        `json:"grant"`
		Startup   *bootEvidence `json:"startup"`
	}
	if tripReadEvent(dir, old, "return-windows-power", &before) != nil ||
		before.Observer.State != "Off" || before.key() != old.Hardware ||
		tripReadEvent(dir, old, "return-observer-intent", &intent) != nil || len(intent) != 4 ||
		intent["vm"] != p.Observer || intent["action"] != "start" || intent["disc"] != "" || intent["before"] != nativeHash(before) ||
		tripReadEvent(dir, old, "return-observer-issued", &issued) != nil || issued != p.Observer ||
		tripReadEvent(dir, old, "return-confirmed", &saved) != nil || !saved.Confirmed.Equal(b.At) ||
		saved.Grant != nativeHash(b.Grant) || saved.Startup == nil || nativeHash(saved.Startup) != nativeHash(b.Evidence) {
		return errBootChanged
	}
	before.Observer.State = "Running"
	if nativeHash(before) != nativeHash(h) {
		return errAccessDrift
	}
	return nil
}
func (t *tripRun) checkReturnedObserver(r rvRecord, old tripReview, dir string, h tripHost) error {
	if r.Access == nil || r.ID != t.plan.Prior || r.Access.Pending != "" || !r.Access.at(accessClosed) || r.Access.Startup == nil ||
		r.Return == nil || r.Return.Step != rvClient || r.Return.Writer != "unconfirmed" || r.Return.Hold != "" || !r.Return.ClientAt.IsZero() ||
		!r.Access.exact(h.Pair, r.ID, accessClosed) || !h.Pair.permits(accessOriginal) {
		return errAccessDrift
	}
	if err := tripObserverHistory(dir, old, t.plan, h, r.Access.Startup); err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if !f.Type().IsRegular() || tripUnexpectedReturnFile(f.Name(), true) {
			return errAccessDrift
		}
	}
	var held struct{ Last, Reason string }
	if tripReadEvent(dir, old, "held", &held) != nil || held.Last != "return-startup" || held.Reason != tripShareInventoryHold {
		return errAccessDrift
	}
	base := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	for _, suffix := range []string{".job", ".claim", ".result"} {
		if _, e := os.Lstat(base + suffix); !os.IsNotExist(e) {
			return errors.New("an earlier application request requires review")
		}
	}
	return nil
}

const tripShareInventoryHold = "Windows check failed at synthetic shares"

func (t *tripRun) checkObserverStart(tag string, r rvRecord, h tripHost) error {
	if t.plan.ConfirmedReturn != "" {
		if tag != "return" || t.confirmation == nil || t.observedReturn == nil ||
			t.confirmation.From != t.plan.ConfirmedReturn || t.confirmation.Operation != r.ID ||
			t.confirmation.Directory != filepath.Join(t.plan.Work, t.observedReturn.ID) ||
			t.review.Prior != nativeHash(r) || t.confirmation.Record != t.review.Prior ||
			t.review.Plan != nativeHash([]any{t.plan, t.confirmation}) {
			return errAccessDrift
		}
		return t.checkReturnedObserver(r, *t.observedReturn, t.confirmation.Directory, h)
	}
	var started string
	if tripReadEvent(t.dir, t.review, tag+"-observer-issued", &started) != nil || started != h.Observer.Name {
		return errAccessDrift
	}
	return nil
}
