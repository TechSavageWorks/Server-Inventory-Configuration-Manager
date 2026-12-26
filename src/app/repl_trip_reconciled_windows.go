//go:build windows

package main

import (
	"errors"
	"os"
	"sort"
	"strings"
	"time"
)

// In a private rehearsal a test-only hold can leave one additional
// paused job. A separate, explicit review can start from the unchanged
// original only after the held policy has been retired with both VMs
// off. It never consumes a previous approval or sends a previous request.
func (p tripPlan) reconciledShape() bool {
	if !p.closedHistoryShape() {
		return false
	}
	if p.ReconciledOperation == "" && p.ReconciledDigest == "" {
		return true
	}
	return p.ClientDrain && p.delta() && recoveryDigest(p.Retirement) && recoveryDigest(p.ReconciledDigest) &&
		p.ReconciledOperation != p.Prior && strings.HasPrefix(p.ReconciledOperation, "rv") && len(p.ReconciledOperation) == 16 && trialTag.MatchString(p.ReconciledOperation)
}

// Verify both sets, including IDs as well as all revisions. Exactly the
// cancelled operation can be additional. Neither set is modified.
func tripPausedSets(jobs map[string]string, added, revision, old, current string) bool {
	if len(jobs) < 2 || added == "" || !recoveryDigest(revision) || jobs[added] != revision {
		return false
	}
	var all, prior []string
	covered := map[string]string{}
	for id, rev := range jobs {
		if id == "" || !recoveryDigest(rev) {
			return false
		}
		all = append(all, id)
		if id != added {
			covered[id] = rev
			prior = append(prior, id)
		}
	}
	sort.Strings(all)
	sort.Strings(prior)
	return nativeHash([]any{all, jobs}) == current && nativeHash([]any{prior, covered}) == old
}

func tripHeldEvents(a *clientAccess, used string, start, end time.Time, removed bool) bool {
	if a == nil || a.Pending != "" || a.ForwardProbe != "" || used == "" || start.IsZero() || !end.After(start) {
		return false
	}
	order := []string{"pending-original", accessOriginal, "pending-blocked", accessClosed, "startup-waiting", "forward-request", "startup-confirmed", "pending-test-replacement", accessTestReplacement}
	if removed {
		order = append(order, "pending-removed", accessRemoved)
	}
	if len(a.Events) != len(order) || a.Version != len(order) || !a.at(order[len(order)-1]) {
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
			if e.Reference != used+"-move-test-only" {
				return false
			}
		case 9, 10:
			if e.Reference != a.Events[9].Reference || !trialText(e.Reference) || !strings.HasSuffix(e.Reference, "-retire-held") || strings.HasPrefix(e.Reference, used) {
				return false
			}
		}
		last = e.At
	}
	return true
}

// The failed check remains a failure. Require the original claim and a
// conclusive, unsuccessful result for the exact test admission. Relate the
// on-disk job to the approved test state before cancellation.
func tripHeldApplication(r rvRecord, now time.Time) bool {
	a := r.Access
	if a == nil || a.Startup == nil || a.Startup.Grant.Original || a.Startup.State != bootConfirmed || a.Startup.Evidence == nil || len(a.Events) < 9 || a.ForwardProbe != "" || !a.Choice.Applications {
		return false
	}
	path := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	claim, e := os.ReadFile(path + ".claim")
	if e != nil || string(claim) != "claimed" {
		return false
	}
	var saved applicationJob
	b, e := os.ReadFile(path + ".job")
	if e != nil || recoveryDecode(b, &saved) != nil || saved.Checksum != nativeHash(saved.Plan) || saved.Plan.Access == nil || !saved.Plan.Access.at(accessTestReplacement) || saved.Plan.Access.Version != 9 || !applicationUnchanged(path, saved.Plan) {
		return false
	}
	if r.ID != saved.Plan.ID || r.Job != saved.Plan.Job || r.Agent != saved.Plan.Agent || r.Server != saved.Plan.Server || saved.Plan.Return != nil || saved.Plan.ReverseJob != "" {
		return false
	}
	// Compare the immutable application request directly with the retained
	// test event. Nothing is saved back into the journal.
	atTest := rvClone(r)
	atTest.Access.Events = atTest.Access.Events[:9]
	atTest.Access.Version = 9
	atTest.Access.State = accessTestReplacement
	if nativeHash(applicationRequest(atTest)) != saved.Checksum {
		return false
	}
	proof := readApplication(path)
	return !proof.Passed && proof.Scope == appScopeServer && proof.Binding == saved.Checksum &&
		proof.verdictFor() == "fail" && !proof.At.Before(a.Events[8].At) && !proof.At.After(now) && (len(a.Events) == 9 || len(a.Events) == 11 && !proof.At.After(a.Events[9].At))
}

func (t *tripRun) verifyReconciled(original tripReview, used string) error {
	bad := errors.New("verify the retired operation, the exact hold evidence, both job sets, disks, recovery point and original data before a new review")
	p := t.plan
	if !p.reconciledShape() || p.ReconciledOperation == "" || p.Retirement != nativeHash(original) || t.prior.ID != p.Prior || t.prior.Access == nil || !tripMatchRetired(original, t.review, used, t.prior.Access) {
		return bad
	}
	r, ok := t.app.rvStoreGet().Get(p.ReconciledOperation)
	a := r.Access
	if !ok || r.ID != p.ReconciledOperation || nativeHash(r) != p.ReconciledDigest || r.State != rvStateCancelled || r.Agent != p.Agent || r.Server != t.server || r.Return != nil || r.ManualReview != "" || r.ReceiverGone || r.Receiver != "" || r.PartialMedia || r.ReverseJob != "" || r.Media != "" || len(r.Sealed) != 0 || a == nil || a.Choice != t.choice() || a.bootBlocked() || a.Source != t.prior.Access.Source || a.OriginalDisk != t.prior.Access.OriginalDisk || a.ReplacementDisk != t.prior.Access.ReplacementDisk || !a.exact(t.initial.Pair, r.ID, accessRemoved) {
		return bad
	}
	if !p.closedProofFor(r, original, used, t.review.At) || !r.accessReceipt(t.c.Seen(r.Agent, r.Job)) || !tripPausedSets(t.jobs, r.Job, a.JobRevision, original.Jobs, t.review.Jobs) {
		return bad
	}
	return nil
}
