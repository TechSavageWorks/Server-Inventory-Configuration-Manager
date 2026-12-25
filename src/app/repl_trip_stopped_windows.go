//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A failed client exercise never becomes a successful rehearsal. This is
// proof for a NEW review, not permission to continue the consumed plan.
type tripStoppedCopy struct {
	Used, Claim, Prior, State, Raw, Ledger, Job, Revision, Checkpoint, Jobs, Journal, Disk string
	At                                                                                     time.Time
}

func stoppedIDs(now map[string]string) string {
	var ids []string
	for k := range now {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	return nativeHash([]any{ids, now})
}
func stoppedOK(v replJobView, revision, state, table string, at time.Time) bool {
	s := v.Status
	p := s.Checkpoint
	if len(v.Spec.Disks) != 1 || v.Spec.ID == "" || v.Spec.CutoverAt != nil || !v.HasCode || rvRevision(v.Spec) != revision || s.State != state || !s.Consistent || !s.CutoverAt.IsZero() || s.CutoverAttempt != 0 || s.RoundSeq != 1 || s.Hold != nil || s.Native != nil || s.Rehearsing || s.RestoringServices || s.LastError != "" || s.PauseAfterRound || s.Failures != 0 || !v.RecoveryTracking || len(s.Disks) != 1 || p == nil || p.Sequence != 1 || !p.Point.Equal(s.RecoveryPoint) || p.Point.Before(at) || p.Finished.Before(p.Point) || !p.Finished.Equal(s.LastEnd) || p.Finished.After(time.Now()) {
		return false
	}
	if len(s.RecentRounds) != 1 {
		return false
	}
	last := s.RecentRounds[0]
	d := s.Disks[0]
	return !last.Final && last.Seq == 1 && last.Status == "ok" && last.FinishedAt.Equal(p.Finished) && last.RecoveryPoint.Equal(p.Point) && d.Chunks > 0 && d.Chunks == d.Done && d.Error == "" && d.Source == "0" && d.Target == "disk-0" && d.Size == v.Spec.Disks[0].Size && strings.EqualFold(d.Identity, table)
}
func stoppedJournal(dir string, r tripReview, job, revision string) (string, bool) {
	var hold struct{ Last, Reason string }
	var a tripReview
	var init map[string]string
	var live string
	var saved struct{ Job, Revision string }
	if tripReadEvent(dir, r, "authorized", &a) != nil || nativeHash(a) != nativeHash(r) || tripReadEvent(dir, r, "move-saved", &saved) != nil || saved.Job != job || saved.Revision != revision || tripReadEvent(dir, r, "initial-jobs", &init) != nil || stoppedIDs(init) != r.Jobs || init[job] != "" || tripReadEvent(dir, r, "setup-serving", &live) != nil || live != r.Live || tripReadEvent(dir, r, "held", &hold) != nil || (hold.Last != "move-round-1" && hold.Last != "move-client-drain") || hold.Reason != hold.Last+": evidence deadline expired. Check the single request" {
		return "", false
	}
	keys := strings.Fields("approve-move-copy-intent approve-setup-intent authorized initial-inventory initial-jobs move-detach-intent move-detach-issued move-image-intent move-media move-receiver-intent move-receiver-issued move-receiver-ready move-save-intent move-saved prior-disk prior-read-intent setup-restart-intent setup-restart-issued setup-retire-checked setup-retire-intent setup-serving setup-shutdown-intent setup-shutdown-issued setup-standard-client setup-stop-power held")
	if hold.Last == "move-client-drain" {
		keys = append(keys, "move-round-1", "fallback-indexed", "move-client-drain-intent")
		var drain struct{ Owner, Job, Revision string }
		if tripReadEvent(dir, r, "move-client-drain-intent", &drain) != nil || drain.Job != job || drain.Revision != revision {
			return "", false
		}
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != len(keys)+1 {
		return "", false
	}
	hashes := map[string]string{}
	var end, first time.Time
	times := make(map[string]time.Time)
	for _, k := range keys {
		path := filepath.Join(dir, k+".json")
		d, e := os.Lstat(path)
		if e != nil || !d.Mode().IsRegular() || d.Size() > 2<<20 {
			return "", false
		}
		raw, err := os.ReadFile(path)
		var v struct {
			Run, Scope, Event string
			UTC               time.Time
			Evidence          json.RawMessage
		}
		if err != nil || recoveryDecode(raw, &v) != nil || v.Run != r.ID || v.Event != k || v.Scope != nativeHash(r) || v.UTC.Before(r.At) || v.UTC.After(time.Now()) || len(v.Evidence) == 0 {
			return "", false
		}
		times[k] = v.UTC
		hashes[k] = nativeHash(raw)
	}
	first, end = times["authorized"], times["held"]
	for _, x := range times {
		if x.Before(first) || x.After(end) {
			return "", false
		}
	}
	order := strings.Fields("authorized approve-setup-intent initial-inventory initial-jobs prior-read-intent prior-disk setup-shutdown-intent setup-shutdown-issued setup-stop-power setup-retire-intent setup-retire-checked setup-restart-intent setup-restart-issued setup-standard-client setup-serving approve-move-copy-intent move-image-intent move-media move-receiver-intent move-receiver-issued move-receiver-ready move-detach-intent move-detach-issued move-save-intent move-saved")
	if hold.Last == "move-client-drain" {
		order = append(order, "move-round-1", "fallback-indexed", "move-client-drain-intent")
	}
	for i := 1; i < len(order); i++ {
		if times[order[i]].Before(times[order[i-1]]) {
			return "", false
		}
	}
	if hold.Last == "move-client-drain" && end.Sub(times["move-client-drain-intent"]) < 3*time.Minute {
		return "", false
	}
	if hold.Last == "move-round-1" && end.Sub(times["move-saved"]) < 80*time.Minute {
		return "", false
	}
	var media struct{ SHA256, Address, Identity string }
	f, e := os.Lstat(filepath.Join(dir, "move.iso"))
	if tripReadEvent(dir, r, "move-media", &media) != nil || !recoveryDigest(media.SHA256) || e != nil || !f.Mode().IsRegular() || f.Size() < 1 {
		return "", false
	}
	hashes["iso"] = media.SHA256
	return nativeHash(hashes), true
}

func (p tripPlan) stoppedShape() bool {
	k := p.StoppedHistory
	if k == "" && p.StoppedProof == "" {
		return true
	}
	return p.ClientDrain && p.delta() && recoveryDigest(p.Retirement) && recoveryDigest(p.StoppedProof) && p.StoppedProof != p.Retirement &&
		p.ReconciledOperation == "" && p.ReconciledDigest == "" && p.ClosedHistory == "" && p.ConfirmedReturn == "" && trialTag.MatchString(k) && len(k) >= 2 && len(k) <= 48 && strings.Trim(k, "abcdefghijklmnopqrstuvwxyz0123456789-") == "" && filepath.IsAbs(p.Work) && filepath.Clean(p.Work) == p.Work && filepath.Base(p.Work) == "run" && !strings.EqualFold(k, filepath.Base(filepath.Dir(p.Work)))
}
func stoppedPair(prev, p tripPlan) bool {
	if !prev.ClientDrain || !prev.delta() || prev.Retirement != "" || prev.ReconciledOperation != "" || prev.ReconciledDigest != "" || prev.ClosedHistory != "" || prev.ConfirmedReturn != "" || prev.StoppedProof != "" || prev.StoppedHistory != "" || !p.stoppedShape() || p.StoppedHistory == "" || strings.EqualFold(prev.Name, p.Name) || strings.EqualFold(prev.Work, p.Work) {
		return false
	}
	for _, ip := range []string{p.MoveIP, p.ReturnIP, p.ProtectionIP} {
		if ip == prev.MoveIP || ip == prev.ReturnIP || ip == prev.ProtectionIP {
			return false
		}
	}
	prev.Name, prev.Work, prev.MediaDir = p.Name, p.Work, p.MediaDir
	prev.MoveIP, prev.ReturnIP, prev.ProtectionIP = p.MoveIP, p.ReturnIP, p.ProtectionIP
	prev.StoppedProof, prev.StoppedHistory, prev.Retirement = p.StoppedProof, p.StoppedHistory, p.Retirement
	return prev == p
}
func stoppedShapeProof(s tripStoppedCopy, old tripReview, p tripPlan, r tripReview, prior, device string) bool {
	return s.Used == old.ID && s.Claim == nativeHash(old) && p.Retirement == s.Claim && s.Prior == p.Prior && s.State == prior && s.State == r.Prior && s.Jobs == r.Jobs && s.Disk == device && s.Job != "" &&
		recoveryDigest(strings.ToLower(s.Raw)) && recoveryDigest(strings.ToLower(s.Ledger)) && recoveryDigest(s.State) && recoveryDigest(s.Revision) && recoveryDigest(s.Checkpoint) && recoveryDigest(s.Jobs) && recoveryDigest(s.Journal) && recoveryDigest(s.Disk) &&
		s.At.After(old.At) && s.At.Before(r.At) && r.At.Sub(s.At) <= 6*time.Hour && p.StoppedProof == nativeHash(s)
}
func (t *tripRun) verifyStopped(old tripReview, used string) error {
	bad := errors.New("check the consumed review, stopped copy, checkpoint, workload and isolated receiver shutdown before a new review")
	p := t.plan
	if !p.stoppedShape() || p.StoppedHistory == "" || !trialTag.MatchString(used) || len(used) != 32 || !tripMatchRetired(old, t.review, used, t.prior.Access) || t.prior.ID != p.Prior || !t.initial.Pair.permits(accessOriginal) {
		return bad
	}
	current := filepath.Dir(p.Work)
	parent := filepath.Dir(current)
	prev := filepath.Join(parent, p.StoppedHistory)
	dir := filepath.Join(prev, "run", used)
	for _, name := range []string{parent, current, filepath.Join(current, "before"), prev, filepath.Join(prev, "run"), dir} {
		info, e := os.Lstat(name)
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return bad
		}
	}
	read := func(path string) []byte {
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil || int64(len(b)) != info.Size() {
			return nil
		}
		return b
	}
	var prior tripPlan
	if recoveryDecode(read(filepath.Join(prev, "plan.json")), &prior) != nil || nativeHash(prior) != old.Plan || !stoppedPair(prior, p) || prior.Work != filepath.Dir(dir) {
		return bad
	}
	key := read(filepath.Join(current, "before", "stopped.sealed"))
	if len(key) == 0 {
		return bad
	}
	raw, e := replUnseal(key)
	var stop tripStoppedCopy
	if e != nil || recoveryDecode(raw, &stop) != nil || !stoppedShapeProof(stop, old, p, t.review, nativeHash(t.prior), t.prior.Access.ReplacementDisk) || !tripPausedSets(t.jobs, stop.Job, stop.Revision, old.Jobs, t.review.Jobs) {
		return bad
	}
	journal, ok := stoppedJournal(dir, old, stop.Job, stop.Revision)
	if !ok || journal != stop.Journal {
		return bad
	}
	var setup struct {
		State   string
		Version int
	}
	var receiver accessReceiver
	if tripReadEvent(dir, old, "setup-retire-checked", &setup) != nil || setup.State != accessRemoved || setup.Version != t.prior.Access.Version || tripReadEvent(dir, old, "move-receiver-ready", &receiver) != nil || receiver.Adapter != accessMAC(t.initial.Pair.Replacement.MAC) {
		return bad
	}
	all, e := t.list("")
	v := all[stop.Job]
	if e != nil || !stoppedOK(v, stop.Revision, replStatePaused, t.table, old.At) || nativeHash(v.Status.Checkpoint) != stop.Checkpoint || v.Status.LastEnd.After(stop.At) || v.Spec.Name != prior.Name || v.Spec.Receiver.Address != net.JoinHostPort(prior.MoveIP, fmt.Sprint(prior.Port)) {
		return bad
	}
	d := &tripDisc{link: v.Spec.Receiver, node: t.initial.Pair.Replacement, device: stop.Disk, tag: "move", receiver: receiver}
	if t.checkSpec(d, v.Spec) != nil {
		return bad
	}
	return nil
}
