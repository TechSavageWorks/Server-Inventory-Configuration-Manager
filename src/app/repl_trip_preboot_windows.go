//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This is evidence for a separate review of an already cancelled
// rehearsal. It cannot cancel a watch, remove isolation, reissue an
// approval or boot a guest. The preserved history must end before the
// first boot-order intent, even if its receiver finished normally.
const tripPreBootOrder = "authorized approve-setup-intent initial-inventory initial-jobs prior-read-intent prior-disk " +
	"setup-shutdown-intent setup-shutdown-issued setup-stop-power setup-retire-intent setup-retire-checked " +
	"setup-restart-intent setup-restart-issued setup-standard-client setup-serving approve-move-copy-intent " +
	"move-image-intent move-media move-receiver-intent move-receiver-issued move-receiver-ready move-detach-intent " +
	"move-detach-issued move-save-intent move-saved move-round-1 fallback-indexed move-client-drain-intent " +
	"move-client-drain-checked move-isolate-intent move-isolated move-drained move-readiness move-cutover-intent " +
	"move-sent move-receipt move-readback move-drained-owner-power move-leave-intent move-off-power held"

type tripPreBootEvent struct {
	Run, Scope, Event string
	UTC               time.Time
	Evidence          json.RawMessage
}

type tripPreBootTrace map[string]tripPreBootEvent

func (h tripPreBootTrace) read(name string, value any) bool {
	entry, ok := h[name]
	return ok && recoveryDecode(entry.Evidence, value) == nil
}

// Re-read each small file once under a deny-write, deny-replacement
// handle. Parse and hash the same bytes. Reject links and partial reads.
func tripPreBootFile(path string, limit int64, readonly bool, dst any) (string, bool) {
	file, err := tripReadDisk(path, readonly)
	if err != nil {
		return "", false
	}
	defer file.file.Close()
	if file.size > limit {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(file.file, limit+1))
	if err != nil || int64(len(raw)) != file.size || file.valid() != nil || recoveryDecode(raw, dst) != nil {
		return "", false
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:]), true
}

func tripPreBootEvents(dir string, v tripReview, hashes map[string]string) (tripPreBootTrace, bool) {
	keys := strings.Fields(tripPreBootOrder)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != len(keys)+2 || v.At.IsZero() || v.ID == "" {
		return nil, false
	}
	want := nativeHash(v)
	trace := make(tripPreBootTrace, len(keys))
	last := v.At
	for _, key := range keys {
		name := key + ".json"
		var item tripPreBootEvent
		sum, ok := tripPreBootFile(filepath.Join(dir, name), 2<<20, false, &item)
		if !ok || item.Run != v.ID || item.Scope != want || item.Event != key || item.UTC.Before(last) ||
			item.UTC.Sub(v.At) > 6*time.Hour || len(item.Evidence) == 0 || string(item.Evidence) == "null" {
			return nil, false
		}
		hashes[name], trace[key], last = sum, item, item.UTC
	}
	var held struct{ Last, Reason string }
	var saved tripReview
	if !trace.read("authorized", &saved) || nativeHash(saved) != want || !trace.read("held", &held) ||
		held.Last != "move-boot-order" || held.Reason != errBootService.Error() {
		return nil, false
	}
	return trace, true
}

// Waiting without a permit is insufficient. Require the
// paired service's terminal expiry, its handback in the original console
// and an independent retirement with both machines off.
func tripPreBootExpiry(r rvRecord, v tripReview, at time.Time, w bootWatch) bool {
	a := r.Access
	if r.State != rvStateCancelled || r.Return != nil || a == nil || a.Startup == nil || !a.at(accessRemoved) ||
		a.ForwardProbe != "" || !a.Choice.Applications || !a.Choice.Background || !a.Choice.Restore ||
		w.Pair != v.Service || w.Review != nil || !w.validPlan() || !w.validReceipt(at) || !r.accessReceipt(*w.Receipt) {
		return false
	}
	g := a.Startup.Grant
	binding := tripDispatch{Review: nativeHash(v), Operation: r.ID, Revision: a.JobRevision, At: v.At}
	if g.Original || g.Rehearsal != nativeHash(binding) || g != w.Startup.Grant || g.Issued.Before(v.At) ||
		g.Issued.Sub(v.At) >= 6*time.Hour || g.fresh(at) || w.Startup.At.After(a.Startup.At) {
		return false
	}
	for _, b := range []*bootAttempt{a.Startup, &w.Startup} {
		if b.State != bootAttention || b.Message != bootHelp || b.RequestedBootMS != 0 || b.Permit != "" ||
			b.Evidence != nil || b.At.Before(g.Issued.Add(bootWindow)) || b.At.After(at) {
			return false
		}
	}
	order := []string{"pending-original", accessOriginal, "pending-blocked", accessClosed, "startup-waiting", "forward-request", "startup-attention", "pending-removed", accessRemoved}
	if len(a.Events) != len(order) || a.Version != len(order) || len(v.ID) != 32 || !trialTag.MatchString(v.ID) {
		return false
	}
	ref := a.Events[7].Reference
	id := strings.TrimSuffix(ref, "-retire-held")
	if ref == id || len(id) != 32 || !trialTag.MatchString(id) || strings.EqualFold(id, v.ID) {
		return false
	}
	last := v.At
	for i, event := range a.Events {
		expected := ""
		if i < 2 {
			expected = v.ID + "-isolate"
		}
		if i >= 7 {
			expected = ref
		}
		if event.State != order[i] || event.Reference != expected || event.At.Before(last) || event.At.After(at) {
			return false
		}
		last = event.At
	}
	if a.Dispatched.Before(a.Events[3].At) || a.Dispatched.After(g.Issued) || g.Issued.After(a.Events[4].At) ||
		a.Events[5].At.After(w.Receipt.Boundary.Point) || a.Events[6].At.Before(w.Startup.At) ||
		a.Events[6].At.After(a.Startup.At) || a.Startup.At.After(a.Events[7].At) || r.UpdatedAt.Before(last) || r.UpdatedAt.After(at) {
		return false
	}
	// Reconstruct the original watch request only for comparison.
	closed := rvClone(r)
	closed.State, closed.Access.State, closed.Access.Version = rvStateAccess, accessClosed, 6
	return nativeHash(bootWatchPlan(closed)) == nativeHash(w.Plan)
}

// Only a new name, work area, media and three unused receiver addresses
// can change. A recovery review cannot in turn authorize this path.
func (p tripPlan) preBootPair(prev tripPlan, v tripReview, parent string) bool {
	if nativeHash(prev) != v.Plan || !prev.ClientDrain || !prev.delta() || prev.Retirement != "" ||
		prev.ReconciledOperation != "" || prev.ReconciledDigest != "" || prev.ClosedHistory != "" ||
		prev.PreBootProof != "" || prev.StoppedHistory != "" || prev.StoppedProof != "" || prev.ConfirmedReturn != "" ||
		prev.Work != filepath.Join(parent, "run") || strings.EqualFold(prev.Name, p.Name) ||
		strings.EqualFold(prev.Work, p.Work) || strings.EqualFold(prev.MediaDir, p.MediaDir) {
		return false
	}
	for _, ip := range []string{p.MoveIP, p.ReturnIP, p.ProtectionIP} {
		if ip == prev.MoveIP || ip == prev.ReturnIP || ip == prev.ProtectionIP {
			return false
		}
	}
	prev.Name, prev.Work, prev.MediaDir = p.Name, p.Work, p.MediaDir
	prev.MoveIP, prev.ReturnIP, prev.ProtectionIP = p.MoveIP, p.ReturnIP, p.ProtectionIP
	prev.Retirement, prev.ReconciledOperation, prev.ReconciledDigest = p.Retirement, p.ReconciledOperation, p.ReconciledDigest
	prev.ClosedHistory, prev.PreBootProof = p.ClosedHistory, p.PreBootProof
	return prev == p
}

func (h tripPreBootTrace) copyMatches(r rvRecord, v tripReview, w bootWatch) bool {
	var priorJobs map[string]string
	var saved struct{ Job, Revision string }
	var isolated struct {
		Job, Operation string
		Version        int
	}
	var live, drained tripData
	var sent struct {
		Job, Grant string
		Issued     time.Time
	}
	var receipt rvBoundary
	var timing vmFinalTiming
	var running, off tripHost
	a, g := r.Access, w.Startup.Grant
	var dispatch struct{ ID, Operation, Revision string }
	var ready rdyResult
	if !h.read("move-cutover-intent", &dispatch) || dispatch.ID != r.Job || dispatch.Operation != r.ID ||
		len(dispatch.Revision) != 16 || strings.Trim(dispatch.Revision, "0123456789abcdef") != "" ||
		!h.read("move-readiness", &ready) || ready.Job != r.Job || ready.Agent != r.Agent ||
		(ready.Decision != rdyReady && ready.Decision != rdyReview) || ready.Blockers != 0 ||
		ready.Evaluated.Before(h["move-drained"].UTC) || ready.Evaluated.After(h["move-readiness"].UTC) || rdyGate(ready, dispatch.Revision) != nil ||
		!h.read("initial-jobs", &priorJobs) || priorJobs[r.Job] != "" || stoppedIDs(priorJobs) != v.Jobs ||
		!h.read("move-saved", &saved) || saved.Job != r.Job || saved.Revision != a.JobRevision ||
		!h.read("move-isolated", &isolated) || isolated.Job != r.Job || isolated.Operation != r.ID || isolated.Version != 2 ||
		!h.read("initial-inventory", &live) || live.validate() != nil || nativeHash(live) != v.Live ||
		!h.read("move-drained", &drained) || nativeHash(drained) != v.Live ||
		!h.read("move-sent", &sent) || sent.Job != r.Job || sent.Grant != nativeHash(g) || !sent.Issued.Equal(g.Issued) ||
		g.Issued.Before(h["move-cutover-intent"].UTC) || g.Issued.After(h["move-sent"].UTC) || !g.fresh(h["held"].UTC) ||
		!h.read("move-receipt", &receipt) || receipt.Round != 2 || nativeHash(receipt) != nativeHash(w.Receipt.Boundary) ||
		receipt.Completed.After(h["move-receipt"].UTC) || !h.read("move-readback", &timing) || nativeHash(timing) != nativeHash(w.FinalDisk) {
		return false
	}
	if !h.read("move-drained-owner-power", &running) || running.Pair.Replacement.Power != "Running" ||
		!h.read("move-off-power", &off) || off.Pair.Replacement.Power != "Off" {
		return false
	}
	for _, node := range []tripHost{running, off} {
		if node.key() != v.Hardware || node.Pair.Original.Power != "Off" || node.Observer.State != "Off" ||
			!r.bootBound(node.Pair) || !a.exact(node.Pair, r.ID, accessClosed) {
			return false
		}
	}
	// The service receipt above establishes the copy. These measurements
	// can reject incomplete evidence, never replace the receipt.
	size := off.Pair.Original.Size
	m := timing.Measure
	return size > 0 && size == off.Pair.Replacement.Size && timing.Read == size && m.Concurrent &&
		m.Checked > 0 && int64(m.Checked) == (size-1)/vmCopyChunkSize+1 && m.Rechecked == timing.Changed &&
		m.Rechecked >= 0 && m.Rechecked <= m.Checked && m.Source != nil && m.Target != nil &&
		m.Target.Read == m.Checked && m.Target.Free == 0 && m.Source.Free >= 0 && m.Source.Free <= m.Checked && m.Source.Read == m.Checked-m.Source.Free
}

func (h tripPreBootTrace) drained(dir string, v tripReview, prev tripPlan, r rvRecord, hashes map[string]string) bool {
	var media struct{ SHA256, Identity, Address string }
	var intent struct{ Owner, Job, Revision, LockedMedia string }
	var quiet, stored tripDrainReceipt
	name := "move-client-drain.receipt"
	sum, ok := tripPreBootFile(filepath.Join(dir, name), 4096, true, &quiet)
	if !ok || !h.read("move-media", &media) || media.Address != prev.MoveIP || !recoveryDigest(media.Identity) ||
		!h.read("move-client-drain-intent", &intent) || intent.Job != r.Job || intent.Owner != prev.Original ||
		intent.Revision != r.Access.JobRevision || intent.LockedMedia != media.SHA256 || !recoveryDigest(media.SHA256) ||
		!h.read("move-client-drain-checked", &stored) || nativeHash(quiet) != nativeHash(stored) {
		return false
	}
	hashes[name], hashes["move.iso"] = sum, media.SHA256
	request := tripDrainReceipt{Run: v.ID, Scope: nativeHash(v), Tag: "move", Owner: prev.Original, Job: r.Job, Request: hashes["move-client-drain-intent.json"]}
	return quiet.matches(request, h["move-client-drain-intent"].UTC, h["move-client-drain-checked"].UTC)
}

// The raw digest is supplied as part of the new sealed plan. Refuse a
// missing artifact, a stale or changed receipt or any later intent.
func (t *tripRun) preBootHistory(r rvRecord, v tripReview, dir string) bool {
	p, at := t.plan, t.review.At
	if t.ctx == nil || t.ctx.Err() != nil || t.app == nil || t.c == nil || r.Access == nil || r.Access.Startup == nil ||
		!recoveryDigest(p.PreBootProof) || !p.reconciledShape() || p.ReconciledOperation != r.ID || p.ReconciledDigest != nativeHash(r) ||
		at.After(time.Now()) || at.Before(v.At) {
		return false
	}
	root := filepath.Dir(filepath.Dir(dir))
	hashes := map[string]string{}
	var prev tripPlan
	var ok bool
	if hashes["plan.json"], ok = tripPreBootFile(filepath.Join(root, "plan.json"), 8192, false, &prev); !ok || !p.preBootPair(prev, v, root) || prev.Name != r.Name {
		return false
	}
	path := bootWatchPath(t.app.bootWatchDir(), r.Access.Startup.Grant)
	var saved bootWatchFile
	if hashes["watch"], ok = tripPreBootFile(path, 2<<20, false, &saved); !ok {
		return false
	}
	w := saved.Watch
	if saved.Checksum != nativeHash(w) || !tripPreBootExpiry(r, v, at, w) || w.checkClaim(path) != nil ||
		!tripNoFile(path+".network") || !tripNoFile(path+".restart") || nativeHash(t.c.Seen(r.Agent, r.Job)) != nativeHash(w.Receipt) {
		return false
	}
	app := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	for _, ext := range []string{".job", ".claim", ".result"} {
		if !tripNoFile(app + ext) {
			return false
		}
	}
	trace, ok := tripPreBootEvents(dir, v, hashes)
	if !ok || !trace.copyMatches(r, v, w) || !trace.drained(dir, v, prev, r, hashes) {
		return false
	}
	image, err := tripReadDisk(filepath.Join(dir, "move.iso"), false)
	if err != nil {
		return false
	}
	defer image.file.Close()
	if image.size > 8<<30 {
		return false
	}
	sum, err := tripReread(t.ctx, image)
	return err == nil && sum == hashes["move.iso"] && nativeHash(hashes) == p.PreBootProof && t.ctx.Err() == nil
}
