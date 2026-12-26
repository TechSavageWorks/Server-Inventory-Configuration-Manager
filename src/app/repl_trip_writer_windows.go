//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A synthetic client may authenticate on the admitted writer while SIMM
// prepares the next, isolated receiver. No client can grant access through
// these notices. The normal test/open decisions have already completed.
func (t *tripRun) clientOverlap() bool {
	return t.plan.ClientDrain && t.plan.delta() &&
		t.confirmation == nil && t.plan.ConfirmedReturn == ""
}

// Both sides are read-only. The first owns the proof handles. The second
// reads only the replacement. A later admission must still see fresh data.
func tripJoinWriterChecks(ctx context.Context, parallel bool, proof, live func() error) error {
	var readAt time.Time
	err := tripJoinChecks(ctx, parallel, proof, func() error {
		e := live()
		if e == nil {
			readAt = time.Now()
		}
		return e
	})
	if err != nil {
		return err
	}
	if parallel && (readAt.IsZero() || time.Since(readAt) > 90*time.Second) {
		return errAccessDrift
	}
	return ctx.Err()
}

type tripWriterNotice struct {
	Operation, Job, Agent, Writer, Access, Recovery, Binding, Store, Image string
	Version, Revision                                                      int
}

func tripWriterBinding(r rvRecord) string {
	// Only SIMM's sealed return image and the store's save time may
	// differ between the two notices. Bind the entire remaining record.
	r.Media, r.Thumbprint, r.Sealed, r.UpdatedAt = "", "", nil, time.Time{}
	return nativeHash(r)
}

func (t *tripRun) writerNotice(r rvRecord, digest string, now time.Time) (tripWriterNotice, error) {
	var n tripWriterNotice
	f, a, v := r.Return, r.Access, t.review
	if !t.clientOverlap() || t.early != nil || t.warm != nil || !recoveryDigest(t.moveSum) || !recoveryDigest(digest) ||
		v.At.After(now) || now.Sub(v.At) > 6*time.Hour || len(v.ID) != 32 || !trialTag.MatchString(v.ID) ||
		v.Plan != nativeHash(t.plan) || v.Server != t.server || v.Service != t.svc || v.Hardware != t.hardware ||
		nativeHash(v.Decisions) != nativeHash(tripDecisions) || v.Original == "" || v.Replacement == "" || strings.EqualFold(v.Original, v.Replacement) ||
		r.State != rvStateMedia || r.Agent != t.plan.Agent || r.Name != t.plan.Name || r.Server != t.server || r.ID == "" || r.Job == "" ||
		r.ReverseJob != "" || r.Receiver != "" || r.PartialMedia || r.ManualReview != "" || r.CreatedAt.Before(v.At) ||
		r.UpdatedAt.Before(r.CreatedAt) || r.UpdatedAt.After(now) || now.Sub(r.UpdatedAt) > 45*time.Second ||
		!a.at(accessReplacement) || a.Choice != t.choice() || a.Version < 1 || a.Hardware != t.initial.Pair.pin() ||
		f == nil || f.Writer != accessReplacement || f.Step != rvReview || f.Version != 2 || len(f.Events) != 2 ||
		f.Hold != "" || f.Initial != nil || f.ReviewOnInterrupt || f.Recovered != nil || f.Retried || f.Final != nil ||
		!f.FrozenAt.IsZero() || f.Reverse != nil || f.Protected != nil || f.Takeover == nil {
		return n, errAccessDrift
	}
	b, k, event := f.Boundary, f.Takeover, f.Events[1]
	if k.Report != v.ID+"-takeover" || k.Owner != "Isolated administrator" || k.OriginalID != v.Original || k.ReplacementID != v.Replacement ||
		k.Rollback != t.moveSum || !recoveryDigest(k.Common) || b.Job != r.Job || !strings.EqualFold(b.Host, t.server) || b.Operation != "" ||
		b.Source != a.Source || b.Revision != a.JobRevision || !recoveryDigest(b.Revision) || b.Revision != t.jobs[b.Job] ||
		b.Completed.Before(v.At) || b.Completed.After(event.At) || event.At.After(r.UpdatedAt) || event.Reference != k.Report ||
		event.Writer != f.Writer || event.Step != f.Step {
		return n, errAccessDrift
	}
	n = tripWriterNotice{Operation: r.ID, Job: r.Job, Agent: r.Agent, Writer: f.Writer, Access: nativeHash(a), Version: a.Version, Revision: f.Version, Recovery: k.Rollback, Binding: tripWriterBinding(r), Store: digest}
	return n, nil
}

func (n tripWriterNotice) sealedFrom(prev tripWriterNotice) bool {
	if !recoveryDigest(n.Image) || prev.Image != "" || !recoveryDigest(prev.Store) || prev.Store == n.Store {
		return false
	}
	n.Store, n.Image = prev.Store, ""
	return n == prev
}

func tripWriterSnapshot(path string, r rvRecord) (rvRecord, string, error) {
	bad := func() (rvRecord, string, error) { return rvRecord{}, "", errAccessDrift }
	start, err := tripDigest(path)
	if err != nil {
		return bad()
	}
	s := &rvStore{path: path}
	latest, ok := s.Get(r.ID)
	if !ok || s.health() != nil {
		return bad()
	}
	r.UpdatedAt = latest.UpdatedAt
	if nativeHash(r) != nativeHash(latest) {
		return bad()
	}
	end, err := tripDigest(path)
	if err != nil || end != start {
		return bad()
	}
	return latest, end, nil
}

func (t *tripRun) announceWriter(r rvRecord, d *tripDisc) error {
	if !t.clientOverlap() {
		return nil
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if err := t.service(); err != nil {
		return err
	}
	path := t.app.rvStoreGet().path
	latest, sum, err := tripWriterSnapshot(path, r)
	if err != nil {
		return err
	}
	n, err := t.writerNotice(latest, sum, time.Now().UTC())
	if err != nil {
		return err
	}
	if !r.accessReceipt(t.c.Seen(r.Agent, r.Job)) {
		return errBootReceipt
	}
	var ports []tripObservation
	var approval struct{ Operation, Job, State, Record string }
	var checked struct {
		Hash              string
		Started, Finished time.Time
	}
	var admitted struct {
		State   string
		Version int
	}
	if tripReadEvent(t.dir, t.review, "approve-return-copy-intent", &approval) != nil || approval.Operation != r.ID || approval.Job != r.Job || approval.State != rvStateAccess || !recoveryDigest(approval.Record) ||
		tripReadEvent(t.dir, t.review, "move-ordinary-checked", &admitted) != nil || admitted.State != accessReplacement || admitted.Version != n.Version ||
		tripReadEvent(t.dir, t.review, "move-open-ports", &ports) != nil || len(ports) != 2 || !tripPorts(ports[0], ports[1], t.plan, "open") ||
		tripReadEvent(t.dir, t.review, "return-check-verified", &checked) != nil || checked.Hash != n.Recovery ||
		checked.Started.Before(t.review.At) || checked.Finished.Before(checked.Started) || checked.Finished.After(latest.UpdatedAt) {
		return errAccessDrift
	}
	event := "return-client-prepare"
	if d == nil {
		if t.step != "return-takeover" || r.Media != "" || len(r.Sealed) != 0 || r.Thumbprint != "" {
			return errAccessDrift
		}
	} else {
		var prev tripWriterNotice
		var media struct{ Address, Identity, SHA256 string }
		n.Image = d.digest
		if t.step != "return-image" || d.tag != "return" || d.file != filepath.Join(t.dir, rvMediaName(r.ID)) ||
			r.Media != d.file || len(r.Sealed) == 0 || r.Thumbprint == "" || r.Thumbprint != d.link.Thumbprint ||
			tripReadEvent(t.dir, t.review, event, &prev) != nil || !n.sealedFrom(prev) ||
			tripReadEvent(t.dir, t.review, "return-media", &media) != nil || media.Address != t.plan.ReturnIP || media.SHA256 != d.digest ||
			media.Identity != nativeHash(r.Thumbprint) {
			return errAccessDrift
		}
		event = "return-client-ready"
	}
	if current, e := tripDigest(path); e != nil || current != n.Store || t.ctx.Err() != nil {
		return errAccessDrift
	}
	return t.mark(event, n)
}

// The last protection image can overlap a still-reserved return image.
// Only an explicitly reviewed lab plan may use the other private volume.
// Return media always stays in the original, operation-bound directory.
func (p tripPlan) validProtectionVolume() bool {
	return !p.ProtectOnMediaVolume || p.ClientDrain && p.delta() && p.ConfirmedReturn == "" &&
		len(filepath.VolumeName(p.Work)) == 2 && len(filepath.VolumeName(p.MediaDir)) == 2 &&
		!strings.EqualFold(filepath.VolumeName(p.Work), filepath.VolumeName(p.MediaDir))
}

func (t *tripRun) disposablePath(tag string, create bool) (string, error) {
	if tag != "move" && tag != "protect" {
		return "", errAccessDrift
	}
	if tag != "protect" || !t.plan.ProtectOnMediaVolume {
		return filepath.Join(t.dir, tag+".iso"), nil
	}
	if !t.plan.validProtectionVolume() || !t.clientOverlap() || t.review.Plan != nativeHash(t.plan) ||
		len(t.review.ID) != 32 || !trialTag.MatchString(t.review.ID) || t.dir != filepath.Join(t.plan.Work, t.review.ID) ||
		rvSnapshotVolume(t.plan.MediaDir) != nil {
		return "", errAccessDrift
	}
	dir := filepath.Join(t.plan.MediaDir, "Protection-"+t.review.ID)
	if create {
		if err := os.Mkdir(dir, 0700); err != nil {
			return "", err
		}
		if err := replProtectFolder(dir); err != nil {
			return "", err
		}
	}
	if rvSnapshotVolume(dir) != nil {
		return "", errAccessDrift
	}
	return filepath.Join(dir, "protect.iso"), nil
}
