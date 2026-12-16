package main

import (
	"errors"
	"strings"
	"time"
)

// The destination can contain parts of two images. Reconcile the surviving
// writer with the observer first. The full final report still checks both
// images, file permissions and the original protected baseline.
type rvRecoveryEvidence struct {
	Operation     string          `json:"operation"`
	Boundary      string          `json:"boundary"`
	Observed      time.Time       `json:"observedAt"`
	Owner         string          `json:"owner"`
	Report        string          `json:"report"`
	Rollback      string          `json:"rollback"`
	OriginalID    string          `json:"originalID"`
	ReplacementID string          `json:"replacementID"`
	Protected     bool            `json:"rollbackProtected"`
	Complete      bool            `json:"completeHistory"`
	Isolated      bool            `json:"originalIsolated"`
	Frozen        bool            `json:"writesFrozen"`
	Acknowledged  []recoveryWrite `json:"acknowledged"`
	Recovered     []recoveryWrite `json:"recovered"`
	Unconfirmed   []recoveryWrite `json:"unconfirmed"`
}

func rvRecoverySupported(h replAgentHello) bool {
	for _, feature := range h.Capabilities {
		if feature == "return-recovery" {
			return true
		}
	}
	return false
}

func (p *rvReviewResult) continues(ack []recoveryWrite, report string) bool {
	n := p.Loss.Expected
	return p.Loss.clean() && p.Report != report && n >= 0 && n <= len(ack) && nativeHash(ack[:n]) == p.Ledger
}

func (r rvRecord) recoveryReview() bool {
	f := r.Return
	return f != nil && f.Step == rvCopying && f.ReviewOnInterrupt && f.Hold != ""
}

func (r rvRecord) recoveryTemplate(pause string) (rvRecoveryEvidence, error) {
	f, a := r.Return, r.Access
	if !r.recoveryReview() || r.State != rvStateProtecting || f.Initial == nil || f.Takeover == nil ||
		r.ReverseJob == "" || !recoveryDigest(f.ReverseRevision) || !recoveryDigest(pause) ||
		a == nil || !a.Choice.Applications || !a.at(accessClosed) || len(f.Events) == 0 || len(a.Events) == 0 {
		return rvRecoveryEvidence{}, errReturnPaused
	}
	if a.Startup != nil && a.Startup.Grant.Original {
		return rvRecoveryEvidence{}, errors.New("a return startup was already requested. Keep clients blocked and investigate the final copy and startup before proceeding")
	}
	t := f.Takeover
	return rvRecoveryEvidence{
		Operation: r.ID, Boundary: nativeHash([]any{f.Token, f.Version, r.ReverseJob, f.ReverseRevision, a.Hardware, a.Version, pause}),
		Owner: t.Owner, Rollback: t.Rollback, OriginalID: t.OriginalID, ReplacementID: t.ReplacementID,
		Acknowledged: []recoveryWrite{}, Recovered: []recoveryWrite{}, Unconfirmed: []recoveryWrite{},
	}, nil
}

// The inventory reader permits unordered rows. Here both inputs are ordered
// commit logs. A matching set alone would conceal a replay in another order.
func (r rvRecord) recoveryPreview(pause, raw string, now time.Time) (rvPreview, error) {
	var p rvPreview
	want, err := r.recoveryTemplate(pause)
	if err != nil {
		return p, err
	}
	var e rvRecoveryEvidence
	if err := recoveryDecode([]byte(raw), &e); err != nil {
		return p, err
	}
	if e.Operation != want.Operation || e.Boundary != want.Boundary || e.Rollback != want.Rollback ||
		e.OriginalID != want.OriginalID || e.ReplacementID != want.ReplacementID {
		return p, errors.New("use a new recovery template for this pause, machine pair and protected fallback")
	}
	f, a := r.Return, r.Access
	hold, block := f.Events[len(f.Events)-1], a.Events[len(a.Events)-1]
	if hold.Reference != f.Hold || block.State != accessClosed || hold.At.IsZero() || block.At.IsZero() ||
		e.Observed.Before(hold.At) || e.Observed.Before(block.At) || e.Observed.After(now) || now.Sub(e.Observed) > applicationWindow {
		return p, errors.New("collect fresh evidence after recording the hold and blocking both machines. Check the UTC time")
	}
	if !trialText(e.Owner) || strings.TrimSpace(e.Owner) != e.Owner || !trialText(e.Report) || strings.TrimSpace(e.Report) != e.Report || e.Report == f.Hold {
		return p, errors.New("enter the owner and a separate recovery report reference")
	}
	for _, writes := range [][]recoveryWrite{e.Acknowledged, e.Recovered, e.Unconfirmed} {
		for i := range writes {
			writes[i].SHA = strings.ToLower(writes[i].SHA)
		}
	}
	p.Loss, err = recoveryLedger(e.Acknowledged, e.Unconfirmed, e.Recovered)
	if err != nil {
		return p, err
	}
	p.Owner, p.Report, p.Rollback = e.Owner, e.Report, e.Rollback
	p.OriginalID, p.ReplacementID = e.OriginalID, e.ReplacementID
	p.Ledger, p.Digest = nativeHash(e.Acknowledged), nativeHash(e)
	if !e.Protected || !e.Frozen || !e.Complete || !e.Isolated {
		p.Problems = append(p.Problems, "Protect the fallback, verify isolation and freeze every writer before comparing complete histories.")
	}
	if e.Unconfirmed == nil || len(e.Unconfirmed) > 0 {
		p.Problems = append(p.Problems, "Account for every uncertain outcome independently. Do not repeat a write. Supply an empty unconfirmed list only when all outcomes are known.")
	}
	if !f.Initial.continues(e.Acknowledged, e.Report) || f.Recovered != nil && !f.Recovered.continues(e.Acknowledged, e.Report) {
		p.Problems = append(p.Problems, "Use a new report and retain every previously reviewed acknowledgement in commit order.")
	}
	if !p.Loss.clean() || p.Ledger != nativeHash(e.Recovered) {
		p.Problems = append(p.Problems, "The replacement must contain each acknowledged write exactly once, in order, with the same checksum. Investigate every difference.")
	}
	return p, nil
}

// Save the reviewed prefix before issuing the one-use approval. A lost
// reply cannot reuse the review. A fresh freeze and final cutover are
// separate decisions. No application, network or restart command is sent.
func (s *rvStore) rvResume(r *rvRecord, q rvConfirmation, pause string, now time.Time, send func(rvResumeApproval) error) error {
	if err := r.rvCurrent(q); err != nil {
		return err
	}
	p, err := r.recoveryPreview(pause, q.Evidence, now)
	if err != nil {
		return err
	}
	if len(p.Problems) > 0 || q.Reviewed == "" || q.Reviewed != p.Digest || !q.Sole || !q.Services ||
		r.Server == "" || !strings.EqualFold(strings.TrimSpace(q.Confirm), r.Server) {
		return errors.New("review every acknowledgement and confirm the isolated replacement and frozen writers before resuming")
	}
	next := rvClone(*r)
	f := next.Return
	p.At = now.UTC()
	f.Recovered = &p.rvReviewResult
	f.Hold, f.FrozenAt = "", time.Time{}
	f.advance(rvCopying, "frozen", p.Report, now)
	if err := s.Put(next); err != nil {
		return err
	}
	*r = next
	if err := send(rvResumeApproval{Job: r.ReverseJob, Operation: r.ID, Revision: f.ReverseRevision, Pause: pause, Review: p.Digest, Approved: now.UTC()}); err != nil {
		return errors.New("the resume reply is unconfirmed. Keep clients blocked and check this reverse job. If still paused, record a new hold and review fresh evidence")
	}
	return nil
}
