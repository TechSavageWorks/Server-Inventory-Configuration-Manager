//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// An inventory hold before test admission has no application check.
// Validate it independently. Never substitute a failed or missing result
// for the separate path that requires an actual test-only admission.
func tripStartupHoldSequence(a *clientAccess, used string, start, end time.Time, removed bool) bool {
	if a == nil || a.Pending != "" || a.ForwardProbe != "" || used == "" || start.IsZero() || !end.After(start) {
		return false
	}
	order := []string{"pending-original", accessOriginal, "pending-blocked", accessClosed, "startup-waiting", "forward-request", "startup-confirmed"}
	if removed {
		order = append(order, "pending-removed", accessRemoved)
	}
	state := accessClosed
	if removed {
		state = accessRemoved
	}
	if len(a.Events) != len(order) || a.Version != len(order) || !a.at(state) {
		return false
	}
	last := start
	for i, e := range a.Events {
		if e.State != order[i] || e.At.Before(last) || e.At.After(end) {
			return false
		}
		switch i {
		case 0, 1:
			if e.Reference != used+"-isolate" {
				return false
			}
		case 7, 8:
			if e.Reference != a.Events[7].Reference || !trialText(e.Reference) || !strings.HasSuffix(e.Reference, "-retire-held") || strings.HasPrefix(e.Reference, used) {
				return false
			}
		}
		last = e.At
	}
	return true
}

func tripNoFile(p string) bool { _, err := os.Lstat(p); return os.IsNotExist(err) }

func tripClosedProof(r rvRecord, v tripReview, dir string, now time.Time, removed bool) bool {
	a := r.Access
	if !trialTag.MatchString(v.ID) || len(v.ID) != 32 || !tripStartupHoldSequence(a, v.ID, v.At, now, removed) ||
		a.Startup == nil || a.Startup.State != bootConfirmed || a.Startup.Grant.Original || a.Startup.Grant.Operation != r.ID || a.Startup.Grant.Revision != a.JobRevision ||
		a.Startup.Permit != "" || !a.Startup.verifies(a.Startup.Evidence, now) || !a.Startup.Grant.fresh(now) ||
		a.Startup.At.Before(v.At) || a.Startup.At.After(now) || !a.Choice.Background || !a.Choice.Applications || (removed && r.State != rvStateCancelled) || (!removed && r.State != rvStateAccess) {
		return false
	}
	var h struct{ Last, Reason string }
	var checked struct {
		Grant     string
		Confirmed time.Time
		Startup   *bootEvidence
	}
	var baseline, drained tripData
	var fallback string
	if tripReadEvent(dir, v, "held", &h) != nil || h.Last != "move-startup" || h.Reason != "live data at startup does not match the outgoing server" ||
		tripReadEvent(dir, v, "move-confirmed", &checked) != nil || checked.Grant != nativeHash(a.Startup.Grant) || !checked.Confirmed.Equal(a.Startup.At) ||
		nativeHash(checked.Startup) != nativeHash(a.Startup.Evidence) ||
		tripReadEvent(dir, v, "initial-inventory", &baseline) != nil || baseline.validate() != nil || nativeHash(baseline) != v.Live ||
		tripReadEvent(dir, v, "move-drained", &drained) != nil || nativeHash(drained) != v.Live ||
		tripReadEvent(dir, v, "fallback-verified", &fallback) != nil || !recoveryDigest(fallback) {
		return false
	}
	for _, n := range []string{"move-before-probe", "approve-move-test-intent", "move-test-only-intent", "move-after-probe", "approve-move-open-intent", "move-ordinary-intent", "return-start-issued", "complete"} {
		if !tripNoFile(filepath.Join(dir, n+".json")) {
			return false
		}
	}
	p := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	for _, ext := range []string{".job", ".claim", ".result"} {
		if !tripNoFile(p + ext) {
			return false
		}
	}
	return true
}
func (p tripPlan) closedHistoryShape() bool {
	k := p.ClosedHistory
	if p.PreBootProof != "" && (k == "" || !recoveryDigest(p.PreBootProof) || p.ConfirmedReturn != "" || p.StoppedHistory != "" || p.StoppedProof != "") {
		return false
	}
	if k == "" {
		return true
	}
	if p.ReconciledOperation == "" || !trialTag.MatchString(k) || len(k) > 48 || len(k) < 2 || strings.Trim(k, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || !filepath.IsAbs(p.Work) || filepath.Clean(p.Work) != p.Work || filepath.Base(p.Work) != "run" || strings.EqualFold(k, filepath.Base(filepath.Dir(p.Work))) {
		return false
	}
	return true
}
func (t *tripRun) closedProofFor(r rvRecord, v tripReview, used string, now time.Time) bool {
	p := t.plan
	if !p.closedHistoryShape() {
		return false
	}
	if p.ClosedHistory == "" {
		return tripHeldEvents(r.Access, used, v.At, now, true) && tripHeldApplication(r, now)
	}
	if v.ID != used || len(used) != 32 || !trialTag.MatchString(used) || p.Retirement != nativeHash(v) {
		return false
	}
	base := filepath.Dir(filepath.Dir(p.Work))
	dir := filepath.Join(base, p.ClosedHistory, "run", used)
	for i := dir; i != base; i = filepath.Dir(i) {
		fi, e := os.Lstat(i)
		if e != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || filepath.Dir(i) == i {
			return false
		}
	}
	if p.PreBootProof != "" {
		return t.preBootHistory(r, v, dir)
	}
	return tripClosedProof(r, v, dir, now, true)
}
