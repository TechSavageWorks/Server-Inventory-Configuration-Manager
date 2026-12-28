package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Export these inventories from read-only copies. Names are for the local
// preview only. Stable IDs, never equal hashes alone, identify renames.
type rvObject struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"sha256"`
	Access  string `json:"accessSHA256"`
}

type rvInventory struct {
	Objects []rvObject      `json:"objects"`
	Writes  []recoveryWrite `json:"writes"`
}

// A new return starts with the owner's protected copy at takeover. Only the
// normalized inventory digest is retained. A later comparison cannot choose
// a different baseline, machine pair or rollback copy.
type rvTakeover struct {
	Owner         string `json:"owner"`
	Report        string `json:"report"`
	Rollback      string `json:"rollback"`
	OriginalID    string `json:"originalID"`
	ReplacementID string `json:"replacementID"`
	Common        string `json:"common,omitempty"`
}

func (r *rvRecord) rvTake(t rvTakeover, q rvConfirmation, now time.Time) error {
	f := r.Return
	if f == nil || f.Takeover != nil || f.Step != rvReview || f.Initial != nil || !q.Sole || !q.Protected ||
		!strings.EqualFold(strings.TrimSpace(q.Confirm), r.Server) || strings.EqualFold(t.OriginalID, t.ReplacementID) {
		return errors.New("confirm that only the replacement serves clients, the original is isolated and the fallback is protected")
	}
	for _, s := range []string{t.Owner, t.Report, t.Rollback, t.OriginalID, t.ReplacementID} {
		if !trialText(s) || strings.TrimSpace(s) != s {
			return errors.New("identify both machines and enter the owner, takeover ticket and protected fallback reference")
		}
	}
	var common rvInventory
	if err := recoveryDecode([]byte(q.Evidence), &common); err != nil {
		return err
	}
	if err := common.normalize(); err != nil {
		return err
	}
	if _, err := recoveryLedger(common.Writes, nil, common.Writes); err != nil {
		return err
	}
	t.Common = nativeHash(common)
	f.Takeover = &t
	f.advance(rvReview, "replacement", t.Report, now)
	return nil
}

type rvEvidence struct {
	Operation     string          `json:"operation"`
	Boundary      string          `json:"boundary"`
	Stage         string          `json:"stage"`
	Owner         string          `json:"owner"`
	Report        string          `json:"report"`
	Rollback      string          `json:"rollback"`
	OriginalID    string          `json:"originalID"`
	ReplacementID string          `json:"replacementID"`
	Protected     bool            `json:"rollbackProtected"`
	Complete      bool            `json:"completeHistory"`
	Isolated      bool            `json:"originalIsolated"`
	Frozen        bool            `json:"writesFrozen"`
	Common        rvInventory     `json:"common"`
	Original      rvInventory     `json:"original"`
	Replacement   rvInventory     `json:"replacement"`
	Acknowledged  []recoveryWrite `json:"acknowledged"`
}

type rvChanges struct {
	New         int `json:"new"`
	Changed     int `json:"changed"`
	Deleted     int `json:"deleted"`
	Renamed     int `json:"renamed"`
	Permissions int `json:"permissions"`
	Shares      int `json:"shares"`
	Writes      int `json:"writes"`
}
type rvReviewResult struct {
	At            time.Time    `json:"at"`
	Owner         string       `json:"owner"`
	Report        string       `json:"report"`
	Rollback      string       `json:"rollback"`
	OriginalID    string       `json:"originalID"`
	ReplacementID string       `json:"replacementID"`
	Common        string       `json:"common"`
	Ledger        string       `json:"ledger"`
	LastCommit    string       `json:"lastCommit,omitempty"`
	Loss          recoveryLoss `json:"loss"`
	Changes       rvChanges    `json:"changes"`
	Digest        string       `json:"digest"`
}
type rvPreview struct {
	rvReviewResult
	Details  []string `json:"details,omitempty"`
	Problems []string `json:"problems,omitempty"`
}

func (v *rvInventory) normalize() error {
	if len(v.Objects) == 0 || len(v.Objects) > 20000 || v.Writes == nil || len(v.Writes) > recoveryMaxWrites {
		return errors.New("include a complete file and share inventory and the list of committed writes for each copy")
	}
	paths, ids := map[string]bool{}, map[string]bool{}
	for i := range v.Objects {
		d := &v.Objects[i]
		if (d.Kind != "file" && d.Kind != "folder" && d.Kind != "share") || !trialTag.MatchString(d.ID) || !trialText(d.Name) || strings.TrimSpace(d.Name) != d.Name ||
			!recoveryDigest(d.Content) || !recoveryDigest(d.Access) {
			return errors.New("each file or share needs a stable ID, display name, content checksum and access checksum")
		}
		d.Content, d.Access = strings.ToLower(d.Content), strings.ToLower(d.Access)
		d.Name = strings.ReplaceAll(d.Name, "\\", "/")
		// A share can have the same display name as its folder. Two file
		// system objects cannot occupy one path in the same inventory.
		name := strings.ToLower(d.Name)
		if d.Kind == "share" {
			name = "share|" + name
		} else {
			name = "path|" + name
		}
		key := d.Kind + "|" + d.ID
		if paths[name] || ids[key] {
			return errors.New("two files or shares use the same name or stable ID")
		}
		paths[name], ids[key] = true, true
	}
	for i := range v.Writes {
		v.Writes[i].SHA = strings.ToLower(v.Writes[i].SHA)
	}
	sort.Slice(v.Objects, func(i, j int) bool { a, b := v.Objects[i], v.Objects[j]; return a.Kind+"|"+a.ID < b.Kind+"|"+b.ID })
	sort.Slice(v.Writes, func(i, j int) bool { return v.Writes[i].ID < v.Writes[j].ID })
	return nil
}

func (p *rvPreview) note(s string) {
	if len(p.Details) < 200 {
		p.Details = append(p.Details, s)
	} else if len(p.Details) == 200 {
		p.Details = append(p.Details, "More changes are included in the totals. Check the original inventories.")
	}
}

func (p *rvPreview) compare(from, to rvInventory) {
	old := map[string]rvObject{}
	for _, d := range from.Objects {
		old[d.Kind+"|"+d.ID] = d
	}
	for _, d := range to.Objects {
		key := d.Kind + "|" + d.ID
		b, existed := old[key]
		delete(old, key)
		if b == d {
			continue
		}
		if d.Kind == "share" {
			p.Changes.Shares++
		}
		if !existed {
			p.Changes.New++
			p.note("New " + d.Kind + " · " + d.Name)
			continue
		}
		if d.Name != b.Name {
			p.Changes.Renamed++
			p.note("Renamed " + d.Kind + " · " + b.Name + " → " + d.Name)
		}
		if d.Content != b.Content {
			p.Changes.Changed++
			p.note("Changed " + d.Kind + " · " + d.Name)
		}
		if d.Access != b.Access {
			p.Changes.Permissions++
			p.note("Access changed · " + d.Name)
		}
	}
	for _, d := range from.Objects {
		if _, ok := old[d.Kind+"|"+d.ID]; ok {
			p.Changes.Deleted++
			if d.Kind == "share" {
				p.Changes.Shares++
			}
			p.note("Deleted " + d.Kind + " · " + d.Name)
		}
	}
}

// Inventory rows may be unordered. The observer, however, must put every
// common write before any new write. Keep individual IDs in the read-only
// preview only, never in the persisted summary.
func (p *rvPreview) transactions(e rvEvidence) {
	common := make(map[string]bool, len(e.Common.Writes))
	for _, w := range e.Common.Writes {
		common[w.ID] = true
	}
	observed := make(map[string]string, len(e.Replacement.Writes))
	for _, w := range e.Replacement.Writes {
		if observed[w.ID] != "" {
			p.note("Repeated transaction · " + w.ID)
		}
		observed[w.ID] = w.SHA
	}
	early := false
	for i, w := range e.Acknowledged {
		if !common[w.ID] {
			early = early || i < len(common)
			p.note("New acknowledgement · " + w.ID)
		}
		if got := observed[w.ID]; got == "" {
			p.note("Missing on replacement · " + w.ID)
		} else if got != w.SHA {
			p.note("Changed transaction · " + w.ID)
		}
		delete(observed, w.ID)
	}
	for _, w := range e.Replacement.Writes {
		if _, ok := observed[w.ID]; ok {
			p.note("Unexpected transaction · " + w.ID)
			delete(observed, w.ID)
		}
	}
	if early {
		p.Problems = append(p.Problems, "The observer places a new transaction before the shared history ends. Reconcile the commit order before continuing.")
	}
}

func (f *rvReturn) reportScope() string {
	if f.Step == rvCopying {
		if f.Reverse == nil || f.FrozenAt.IsZero() {
			return ""
		}
		return nativeHash([]any{f.Token, f.Version, f.FrozenAt, f.Reverse})
	}
	return f.Token
}

func rvEvidenceTemplate(r rvRecord) rvEvidence {
	empty := rvInventory{Objects: []rvObject{}, Writes: []recoveryWrite{}}
	f := r.Return
	e := rvEvidence{Operation: r.ID, Boundary: f.reportScope(), Stage: f.Step, Common: empty, Original: empty, Replacement: empty, Acknowledged: []recoveryWrite{}}
	if t := f.Takeover; t != nil {
		e.Owner, e.Rollback, e.OriginalID, e.ReplacementID = t.Owner, t.Rollback, t.OriginalID, t.ReplacementID
	}
	if f.Initial != nil {
		e.Rollback, e.OriginalID, e.ReplacementID = f.Initial.Rollback, f.Initial.OriginalID, f.Initial.ReplacementID
	}
	return e
}

func rvCompare(r rvRecord, raw string) (rvPreview, error) {
	var p rvPreview
	f := r.Return
	if f == nil || (f.Step != rvReview && f.Step != rvCopying) {
		return p, errors.New("reopen the current return step")
	}
	var e rvEvidence
	if err := recoveryDecode([]byte(raw), &e); err != nil {
		return p, err
	}
	if e.Operation != r.ID || e.Boundary != f.reportScope() || e.Stage != f.Step || e.Operation == "" || e.Boundary == "" {
		return p, errors.New("use the template for this operation, common point and step")
	}
	p.Owner, p.Report, p.Rollback, p.OriginalID, p.ReplacementID = e.Owner, e.Report, e.Rollback, e.OriginalID, e.ReplacementID
	for _, ref := range []string{p.Owner, p.Report, p.Rollback, p.OriginalID, p.ReplacementID} {
		if !trialText(ref) || strings.TrimSpace(ref) != ref {
			return p, errors.New("supply the owner, report, protected fallback reference and both machine IDs")
		}
	}
	for _, copy := range []*rvInventory{&e.Common, &e.Original, &e.Replacement} {
		if err := copy.normalize(); err != nil {
			return p, err
		}
	}
	for i := range e.Acknowledged {
		e.Acknowledged[i].SHA = strings.ToLower(e.Acknowledged[i].SHA)
	}
	p.Common, p.Ledger = nativeHash(e.Common), nativeHash(e.Acknowledged)
	if n := len(e.Acknowledged); n > 0 {
		p.LastCommit = nativeHash(e.Acknowledged[n-1].ID)
	}
	p.Digest = nativeHash([]any{f.Version, e})
	p.compare(e.Common, e.Replacement)
	problem := func(msg string) { p.Problems = append(p.Problems, msg) }
	if t := f.Takeover; t == nil || t.Common != p.Common || t.OriginalID != p.OriginalID || t.ReplacementID != p.ReplacementID || t.Rollback != p.Rollback {
		problem("The protected baseline, machine identities or fallback do not match the saved takeover. Preserve the copies and reconcile the history.")
	}
	if strings.EqualFold(p.OriginalID, p.ReplacementID) || !e.Complete || !e.Isolated || !e.Protected {
		problem("Confirm distinct machine identities, complete history, isolation of the original and a separately protected fallback.")
	}
	base, err := recoveryLedger(e.Common.Writes, nil, e.Acknowledged)
	if err != nil {
		return p, err
	}
	if base.Missing+base.Duplicate+base.Altered > 0 {
		problem("The independent ledger is missing or changed a write from the common point.")
	}
	p.Loss, err = recoveryLedger(e.Acknowledged, nil, e.Replacement.Writes)
	if err != nil {
		return p, err
	}
	p.Changes.Writes = base.Unexpected
	p.transactions(e)
	if !p.Loss.clean() {
		problem(fmt.Sprintf("Replacement transactions need review. %d missing, %d altered, %d repeated and %d unexpected.", p.Loss.Missing, p.Loss.Altered, p.Loss.Duplicate, p.Loss.Unexpected))
	}
	if f.Step == rvCopying || f.Retried {
		prior := f.Initial
		if prior == nil || p.OriginalID != prior.OriginalID || p.ReplacementID != prior.ReplacementID || p.Rollback != prior.Rollback || p.Common != prior.Common ||
			p.Report == prior.Report || prior.Loss.Expected < 0 || len(e.Acknowledged) < prior.Loss.Expected || nativeHash(e.Acknowledged[:prior.Loss.Expected]) != prior.Ledger {
			problem("Use a fresh report with the approved machines, common point, fallback and every earlier acknowledged write in order.")
		}
		if f.Recovered != nil && !f.Recovered.continues(e.Acknowledged, p.Report) {
			problem("The final report must retain every acknowledgement from the last recovery review in order. Use a new report reference.")
		}
	}
	if f.Step == rvReview {
		if nativeHash(e.Original) != p.Common {
			problem("The original changed after the common point. Preserve both copies and reconcile the divergence before seeding.")
			var divergent rvPreview
			divergent.compare(e.Common, e.Original)
			for _, s := range divergent.Details {
				p.note("Original · " + s)
			}
			if nativeHash(e.Original.Writes) != nativeHash(e.Common.Writes) {
				p.note("Original · The transaction ledger changed.")
			}
		}
	} else {
		if !e.Frozen {
			problem("Drain clients and freeze writes before the final comparison.")
		}
		if nativeHash(e.Original) != nativeHash(e.Replacement) {
			problem("The staged original still differs from the frozen replacement. Compare file contents, permissions, shares and transactions.")
		}
	}
	return p, nil
}

// Preview has no side effects. The changing operation recomputes it from the
// supplied inputs. A held return always needs a new resolution reference.
func rvApproved(r rvRecord, raw, reviewed, confirm, resolution string, now time.Time) (*rvReviewResult, error) {
	p, err := rvCompare(r, raw)
	if err != nil {
		return nil, err
	}
	if len(p.Problems) > 0 || reviewed == "" || reviewed != p.Digest || r.Server == "" || !strings.EqualFold(strings.TrimSpace(confirm), r.Server) {
		return nil, errors.New("resolve the findings, review the current comparison and type the replacement server name")
	}
	if r.Return.Hold != "" && (!trialText(resolution) || resolution == r.Return.Hold) {
		return nil, errors.New("record the separate reconciliation report before continuing")
	}
	p.At = now.UTC()
	return &p.rvReviewResult, nil
}
