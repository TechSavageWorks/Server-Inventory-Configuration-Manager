//go:build windows

package main

// Standalone, operator-requested sign-off after a confirmed return.
// No boot, copy, address or access request is retried. Only a closed
// pair at the first client check with no follow-on intent is eligible.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type tripConfirmation struct {
	Directory, Runtime, From, OldReceiver, NewReceiver, Operation          string
	Record, ReverseISO, Fallback, Grant, Hardware, Destination, TargetDisk string
	Original, Replacement                                                  string
}
type tripRenewal struct {
	Review         tripReview
	Issuer, Target string
	Identity       []byte
}

var tripFinishChoices = []string{"return-test", "return-open", "new-protection-pair", "protect"}

func (t *tripRun) priorDirectory() string {
	if t.confirmation != nil {
		return t.confirmation.Directory
	}
	return t.dir
}
func (t *tripRun) serverProgram() string {
	if t.confirmation != nil {
		return t.confirmation.Runtime
	}
	return t.media.Program
}

func tripReadEvent(dir string, original tripReview, name string, evidence any) error {
	bad := fmt.Errorf("unverified return event %s", name)
	path := filepath.Join(dir, name+".json")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return bad
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return bad
	}
	var j struct {
		Run, Scope, Event string
		UTC               time.Time
		Evidence          json.RawMessage
	}
	if recoveryDecode(raw, &j) != nil || j.Run != original.ID || j.Scope != nativeHash(original) || j.Event != name || j.UTC.Before(original.At) || j.UTC.After(time.Now()) || recoveryDecode(j.Evidence, evidence) != nil {
		return bad
	}
	return nil
}

func tripFinishFlags(flags []string) bool {
	if len(flags) != len(tripFinishChoices) {
		return false
	}
	for i, v := range tripFinishChoices {
		if flags[i] != "--approve-"+v {
			return false
		}
	}
	return true
}
func tripOriginalReview(folder, path, ref string, p tripPlan) (tripReview, tripMedia, error) {
	var old tripReview
	var m tripMedia
	bad := errors.New("open the original consumed review for this isolated pair")
	if !recoveryDigest(ref) {
		return old, m, bad
	}
	used, e := os.ReadFile(filepath.Join(folder, ref+".used"))
	if e != nil || len(used) != 32 {
		return old, m, bad
	}
	data, e := os.ReadFile(filepath.Join(folder, ref+".review"))
	if e != nil {
		return old, m, bad
	}
	raw, e := replUnseal(data)
	if e != nil || recoveryDecode(raw, &old) != nil || nativeHash(old) != ref || old.ID != string(used) || !trialTag.MatchString(old.ID) ||
		old.At.After(time.Now()) || time.Since(old.At) > 6*time.Hour || nativeHash(old.Decisions) != nativeHash(tripDecisions) {
		return old, m, bad
	}
	var prev tripPlan
	data, e = os.ReadFile(path)
	if e != nil || len(data) > 8192 || recoveryDecode(data, &prev) != nil || nativeHash(prev) != old.Plan || prev.validate() != nil {
		return old, m, bad
	}
	data, e = os.ReadFile(filepath.Join(prev.MediaDir, "media.json"))
	if e != nil || recoveryDecode(data, &m) != nil || nativeHash(m) != old.Media || m.Version != appVersion || !recoveryDigest(m.Program) {
		return old, m, bad
	}
	if prev.Prior == p.Prior || p.Retirement != "" || p.Name == prev.Name || p.ProtectionIP == prev.ProtectionIP {
		return old, m, bad
	}
	prev.Prior, prev.Retirement, prev.Name, prev.ProtectionIP, prev.MediaDir = p.Prior, p.Retirement, p.Name, p.ProtectionIP, p.MediaDir
	if prev != p {
		return old, m, bad
	}
	return old, m, nil
}

func (t *tripRun) reviewClientReturn(old tripReview, agentProgram, pin string) (tripData, error) {
	var original, live tripData
	bad := errors.New("inspect the protected return, the paired device, matching job receipts and the original fallback")
	p, h := t.plan, t.initial
	if old.Hardware != t.hardware || old.Service != t.svc || h.Observer.ID != old.Observer || h.Observer.State != "Off" ||
		old.Original != h.Pair.Original.VM || old.Replacement != h.Pair.Replacement.VM || !h.Pair.permits(accessOriginal) {
		return live, bad
	}
	r, ok := t.app.rvStoreGet().Get(p.Prior)
	if !ok || r.Server != old.Server || r.Agent != p.Agent || r.ID != p.Prior || r.Return == nil || r.Access == nil || r.Access.Choice != t.choice() ||
		!r.Access.at(accessClosed) || !r.Access.exact(h.Pair, r.ID, accessClosed) || !r.bootBound(h.Pair) || !r.Access.startupOK(accessOriginal) || !r.Access.Choice.Applications ||
		r.Return.Takeover == nil || r.Return.Takeover.OriginalID != old.Original || r.Return.Takeover.ReplacementID != old.Replacement || r.Return.Protected != nil || !r.Return.ClientAt.IsZero() ||
		len(r.Disks) != 1 || r.Disks[0].Size != h.Pair.Original.Size || r.Disks[0].Size != h.Pair.Replacement.Size || len(r.Sealed) == 0 || r.Return.Writer != "unconfirmed" {
		return live, bad
	}
	t.server, t.prior = r.Server, r
	t.table, ok = vmCleanDiskIdentity(r.Disks[0].Identity)
	if !ok || !strings.HasPrefix(t.table, "gpt:") || !t.newPE(h.Pair.Replacement, r.Access.ReplacementDisk, p.ProtectionIP).valid(time.Now()) {
		return live, errAccessDrift
	}
	if e := t.confirmedOwner(r, true); e != nil {
		return live, fmt.Errorf("confirmed startup: %w", e)
	}
	if _, e := r.accessServing(t.ctx, t.c, t.app.accessDriver(), accessOriginal, accessClosed); e != nil {
		return live, e
	}
	if e := t.agentOwner(false); e != nil {
		return live, e
	}
	dir := filepath.Join(p.Work, old.ID)
	if info, e := os.Lstat(dir); e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return live, bad
	}
	files, e := os.ReadDir(dir)
	if e != nil {
		return live, e
	}
	for _, v := range files {
		s := strings.ToLower(v.Name())
		if strings.HasPrefix(s, "return-observer") || strings.HasPrefix(s, "return-confirmed") || strings.HasPrefix(s, "return-before-probe") ||
			strings.HasPrefix(s, "approve-return-test") || strings.HasPrefix(s, "return-test") || strings.HasPrefix(s, "return-confirm-client") || strings.HasPrefix(s, "return-ordinary") ||
			strings.HasPrefix(s, "approve-return-open") || strings.HasPrefix(s, "approve-protect") || strings.HasPrefix(s, "protect-") || s == "complete.json" || s == "move.iso" {
			return live, errors.New("an earlier client or protection request needs reconciliation")
		}
	}
	var held struct{ Last, Reason string }
	var start, backup string
	var move, back struct{ Address, Identity, SHA256 string }
	var movePoint, backPoint rvBoundary
	var first, second struct{ Job, Revision string }
	var base map[string]string
	for _, item := range []struct {
		name string
		dest any
	}{
		{"held", &held}, {"return-start-issued", &start}, {"initial-inventory", &original}, {"move-after-probe", &live},
		{"initial-jobs", &base}, {"move-saved", &first}, {"return-saved", &second},
		{"move-media", &move}, {"return-media", &back}, {"move-receipt", &movePoint}, {"return-receipt", &backPoint}, {"fallback-verified", &backup},
	} {
		if e := tripReadEvent(dir, old, item.name, item.dest); e != nil {
			return live, e
		}
	}
	if held.Last != "return-startup" || held.Reason != errBootChanged.Error() || start != p.Original || r.Media != filepath.Join(dir, rvMediaName(r.ID)) ||
		!recoveryDigest(backup) || backup != r.Return.Takeover.Rollback || !recoveryDigest(pin) || pin == move.Identity || pin == back.Identity ||
		move.Address != p.MoveIP || back.Address != p.ReturnIP || move.Identity != r.Return.Boundary.Target || back.Identity != r.Return.Reverse.Target ||
		first.Job != r.Job || second.Job != r.ReverseJob || first.Revision != r.Return.Boundary.Revision || second.Revision != r.Return.ReverseRevision ||
		movePoint != r.Return.Boundary || backPoint != *r.Return.Reverse || first.Job == second.Job || base[first.Job] != "" || base[second.Job] != "" ||
		original.validate() != nil || live.validate() != nil || nativeHash(original) != old.Live || nativeHash(r.Access.ForwardProbe) != r.Return.Final.LastCommit {
		return live, bad
	}
	if _, e = live.addition(original, r.Access.ForwardProbe); e != nil {
		return live, e
	}
	if digest, e := tripDigest(r.Media); e != nil || digest != back.SHA256 {
		return live, errors.New("return media changed")
	}
	ids := make([]string, 0, len(base))
	for id := range base {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(base) == 0 || nativeHash([]any{ids, base}) != old.Jobs {
		return live, errors.New("the original job set changed")
	}
	base[first.Job], base[second.Job] = first.Revision, second.Revision
	t.jobs = base
	jobs, e := t.list("")
	if e != nil {
		return live, e
	}
	for _, v := range jobs {
		if v.Spec.Name == p.Name+"-Protected" || replLinkHasAddress(v.Spec.Receiver, net.JoinHostPort(p.ProtectionIP, strconv.Itoa(p.Port))) || nativeHash(vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint)) == pin {
			return live, errors.New("choose an unused endpoint and a distinct protection job")
		}
	}
	t.baseline = original
	t.confirmation = &tripConfirmation{Directory: dir, Runtime: agentProgram, From: nativeHash(old), OldReceiver: move.Identity, NewReceiver: pin, Operation: r.ID, Record: nativeHash(r),
		ReverseISO: back.SHA256, Fallback: backup, Grant: nativeHash(r.Access.Startup.Grant), Hardware: t.hardware, Destination: r.Return.Boundary.Destinations, TargetDisk: r.Access.ReplacementDisk, Original: old.Original, Replacement: old.Replacement}
	if e = t.fallbackReady(backup, false); e != nil {
		return live, e
	}
	actual, e := t.data(false, true, true)
	if e != nil {
		return live, e
	}
	if nativeHash(actual) != nativeHash(live) {
		return live, errors.New("the returned shares or SQL rows differ from the reviewed writer")
	}
	if now, ok := t.app.rvStoreGet().Get(r.ID); !ok || nativeHash(now) != nativeHash(r) {
		return live, errAccessDrift
	}
	if _, e := r.accessServing(t.ctx, t.c, t.app.accessDriver(), accessOriginal, accessClosed); e != nil {
		return live, e
	}
	t.review = tripReview{At: time.Now().UTC(), Plan: nativeHash([]any{p, t.confirmation}), Media: nativeHash(t.media), Hardware: t.hardware, Service: t.svc, Prior: nativeHash(r), Jobs: nativeHash(base), Live: nativeHash(live),
		Original: old.Original, Replacement: old.Replacement, Observer: old.Observer, Server: old.Server, PriorPoint: r.Return.Reverse.Point, Decisions: append([]string(nil), tripFinishChoices...)}
	return live, t.service()
}

func (t *tripRun) finishProvenReturn(live tripData, id *vmReceiverIdentity) error {
	r, err := t.current(t.confirmation.Operation, accessClosed)
	if err != nil || nativeHash(r) != t.confirmation.Record || !t.approvedReplacement(id.Thumbprint) {
		return errAccessDrift
	}
	if err = t.confirmedOwner(r, true); err != nil {
		return err
	}
	if _, err = t.list(""); err != nil {
		return err
	}
	if err = t.mark("confirmed-origin", t.confirmation); err != nil {
		return err
	}
	if err = t.mark("initial-inventory", t.baseline); err != nil {
		return err
	}
	if err = t.mark("initial-jobs", t.jobs); err != nil {
		return err
	}
	if err = t.authorize("new-protection-pair", r); err != nil {
		return err
	}
	r, final, _, err := t.admit(r, true, live, r.Access.ForwardProbe)
	if err != nil {
		return err
	}
	if err = t.authorize("protect", r); err != nil {
		return err
	}
	d, err := t.mediaFor("protect", "", id)
	if err != nil {
		return err
	}
	r, err = t.protect(r, d, final)
	if err != nil {
		return err
	}
	if err = t.fallbackReady(t.confirmation.Fallback, false); err != nil {
		return err
	}
	return t.complete(r, t.confirmation.Fallback, final)
}

func (t *tripRun) approvedReplacement(pin string) bool {
	c := t.confirmation
	return c != nil && rmValidPin(pin) && c.NewReceiver == nativeHash(vmNormalizeThumbprint(pin)) && c.OldReceiver != c.NewReceiver &&
		c.Operation == t.plan.Prior && t.review.Prior == c.Record && t.review.Hardware == c.Hardware && t.hardware == c.Hardware && c.Original == t.review.Original &&
		c.Replacement == t.review.Replacement && t.review.Plan == nativeHash([]any{t.plan, c}) && t.review.Service == t.svc && t.review.Media == nativeHash(t.media) &&
		nativeHash(t.review.Decisions) == nativeHash(tripFinishChoices) && time.Since(t.review.At) >= 0 && time.Since(t.review.At) < 6*time.Hour
}

// The uninterrupted rehearsal reuses the original receiver key. A separate
// sign-off also needs the new pin from its sealed review and the live
// Hyper-V proof required by rule 320. Never rewrite the original receipt.
func (t *tripRun) acceptProtection(r *rvRecord, q rvConfirmation, disc *tripDisc, job replJobView) error {
	store := t.app.rvStoreGet()
	if t.confirmation == nil {
		if r.Return == nil || disc == nil || disc.tag != "protect" || r.Return.Boundary.Target != nativeHash(vmNormalizeThumbprint(disc.link.Thumbprint)) ||
			vmNormalizeThumbprint(disc.link.Thumbprint) != vmNormalizeThumbprint(job.Spec.Receiver.Thumbprint) || job.Spec.ID != q.Forward {
			return errAccessDrift
		}
		return t.app.rvContinue(t.ctx, store, t.c, r, "protect", q)
	}
	c := t.confirmation
	if r.Return == nil || r.Access == nil || r.Access.Startup == nil || r.rvCurrent(q) != nil || !q.Sole || !q.Services || q.Confirm != r.Return.Boundary.Host ||
		r.Return.Hold != "" || r.Return.Step != rvProtect || r.Return.Writer != "original" || r.Return.Protected != nil || r.Return.ClientAt.Before(t.review.At) ||
		!r.Access.at(accessOriginal) || !r.Access.startupOK(accessOriginal) || r.Access.expiredApproval(time.Now()) || nativeHash(r.Access.Startup.Grant) != c.Grant ||
		c.OldReceiver != r.Return.Boundary.Target || c.Operation != r.ID || c.Destination != r.Return.Boundary.Destinations || r.Access.ReplacementDisk != c.TargetDisk ||
		disc.tag != "protect" || disc.node.VM != c.Replacement || disc.device != c.TargetDisk || !t.approvedReplacement(disc.link.Thumbprint) ||
		c.NewReceiver != nativeHash(vmNormalizeThumbprint(job.Spec.Receiver.Thumbprint)) || job.Spec.ID != q.Forward || t.checkSpec(disc, job.Spec) != nil {
		return errAccessDrift
	}
	if digest, e := tripDigest(r.Media); e != nil || digest != c.ReverseISO {
		return errBootChanged
	}
	if err := t.service(); err != nil {
		return err
	}
	if err := disc.read(t.ctx, t.table); err != nil {
		return err
	}
	jobs, e := t.list(q.Forward)
	if e != nil {
		return e
	}
	v := jobs[q.Forward]
	evidence := rvVerifiedBoundary(v, t.server, false)
	if evidence == nil || evidence.Target != c.NewReceiver || evidence.Destinations != c.Destination || evidence.Source != r.Access.Source ||
		nativeHash(evidence) != nativeHash(rvVerifiedBoundary(job, t.server, false)) {
		return errBootReceipt
	}
	if e := t.agentOwner(false); e != nil {
		return e
	}
	if _, e = r.accessCopy(t.ctx, t.app.accessDriver(), t.agent, v.Spec, accessOriginal); e != nil {
		return e
	}
	now, ok := store.Get(r.ID)
	if !ok || nativeHash(now) != nativeHash(*r) {
		return errAccessDrift
	}
	if e = t.mark("protection-pair-verified", map[string]string{"before": c.OldReceiver, "approved": c.NewReceiver, "destination": c.Destination, "device": c.TargetDisk, "review": nativeHash(t.review)}); e != nil {
		return e
	}
	// accessCopy above confirmed this exact job on the recorded VM and disk.
	if e = r.rvReprotected(v, t.server, time.Now().UTC(), true); e != nil {
		return e
	}
	return t.app.rvCloseGuided(store, r)
}

func tripEndCommand(ctx context.Context, args []string, keys tripAccounts) error {
	check := args[0] == "review-confirmed-return"
	if check && len(args) != 4 || !check && (len(args) != 5+len(tripFinishChoices) || !recoveryDigest(args[4]) || !tripFinishFlags(args[5:])) {
		return errors.New("request a separate review of the closed return and a new protection pairing")
	}
	t, err := tripConnect(ctx, args[1])
	if err != nil {
		return err
	}
	t.keys = keys
	t.app.reverse.operation.Lock()
	defer t.app.reverse.operation.Unlock()
	dir := filepath.Join(t.app.update.appDataRoot, "Replication", "RoundTrips")
	old, m, err := tripOriginalReview(dir, args[2], args[3], t.plan)
	if err != nil {
		return err
	}
	lock := filepath.Join(dir, args[3]+".finalizing")
	if _, e := os.Lstat(lock); !os.IsNotExist(e) {
		return errors.New("a sign-off was already claimed. Review the journal")
	}
	var id *vmReceiverIdentity
	var ticket tripRenewal
	if check {
		id, err = vmNewReceiverIdentity(t.plan.Replacement)
		if err != nil {
			return err
		}
	} else {
		data, e := os.ReadFile(filepath.Join(dir, args[4]+".pair"))
		if e != nil {
			return e
		}
		buf, e := replUnseal(data)
		if e != nil || recoveryDecode(buf, &ticket) != nil || ticket.Issuer != args[3] || args[4] != nativeHash(ticket.Review) || ticket.Review.At.After(time.Now()) || time.Since(ticket.Review.At) > 30*time.Minute {
			return errBootExpired
		}
		id, e = vmParseReceiverIdentity(ticket.Identity, replUnseal)
		if e != nil || ticket.Target != nativeHash(id.Thumbprint) {
			return errAccessPeer
		}
	}
	live, err := t.reviewClientReturn(old, m.Program, nativeHash(id.Thumbprint))
	if err != nil {
		return err
	}
	if check {
		t.review.ID, err = randomHex(16)
		if err != nil {
			return err
		}
		encoded, e := vmEncodeReceiverIdentity(id, replSeal)
		if e != nil {
			return e
		}
		ticket = tripRenewal{Review: t.review, Issuer: args[3], Target: t.confirmation.NewReceiver, Identity: encoded}
		buf, e := json.Marshal(ticket)
		if e != nil {
			return e
		}
		sealed, e := replSeal(buf)
		if e != nil {
			return e
		}
		digest := nativeHash(t.review)
		if e = tripWrite(filepath.Join(dir, digest+".pair"), sealed); e != nil {
			return e
		}
		show, _ := json.Marshal(struct {
			Review                                                        tripReview
			Operation, PriorReceiver, NewReceiver, ApprovedDevice, Digest string
		}{t.review, t.confirmation.Operation, t.confirmation.OldReceiver, t.confirmation.NewReceiver, t.confirmation.TargetDisk, digest})
		fmt.Fprintln(os.Stdout, string(show))
		return nil
	}
	t.review.At, t.review.ID = ticket.Review.At, ticket.Review.ID
	if time.Since(t.review.At) > 30*time.Minute || !trialTag.MatchString(t.review.ID) || nativeHash(t.review) != args[4] || !t.approvedReplacement(id.Thumbprint) {
		return errors.New("the confirmed return or proposed receiver changed during review")
	}
	if err = tripWrite(lock, []byte(args[4])); err != nil {
		return err
	}
	t.dir = filepath.Join(t.plan.Work, t.review.ID)
	if err = os.Mkdir(t.dir, 0700); err != nil {
		return err
	}
	if err = replProtectFolder(t.dir); err != nil {
		return err
	}
	if err = t.mark("authorized", t.review); err != nil {
		return err
	}
	if err = t.finishProvenReturn(live, id); err != nil {
		_ = t.mark("held", map[string]string{"last": t.step, "reason": err.Error()})
		return fmt.Errorf("confirmed return held after %s. Inspect the single request: %w", t.step, err)
	}
	return os.Remove(filepath.Join(dir, args[4]+".pair"))
}
