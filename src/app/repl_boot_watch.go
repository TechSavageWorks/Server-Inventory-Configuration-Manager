package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The administrator's console creates one watch after saving the cutover
// intent. Only the local Target Service updates it. The console never uses
// the service's credentials or opens the service's general job history.
type bootWatch struct {
	Plan      rvRecord       `json:"plan"`
	Pair      string         `json:"pair"`
	Startup   bootAttempt    `json:"startup"`
	Receipt   *replSeenJob   `json:"receipt,omitempty"`
	Review    *bootReview    `json:"review,omitempty"`
	FinalDisk *vmFinalTiming `json:"finalDisk,omitempty"`
}

// A return can be watched during final copy, but no network response can
// be issued until a separate, saved restart decision matches that receipt.
type bootReview struct {
	Watch    string    `json:"watch"`
	Boundary string    `json:"boundary"`
	Report   string    `json:"report"`
	At       time.Time `json:"at"`
}

var (
	errBootFinal   = errors.New("the paired source reported an unsuccessful final copy. Keep both servers isolated and review the cutover")
	errBootIntent  = errors.New("the saved restart decision could not be verified. Keep clients blocked and inspect both servers. Do not repeat the restart")
	errBootWatch   = errors.New("the Target Service record is missing, damaged or does not match this approval. Keep clients blocked and reconcile both servers")
	errBootReceipt = errors.New("the verified final copy does not match this handoff. Check the paired job and keep clients blocked")
	errBootExpired = errors.New("the startup approval expired or the clock changed. Keep clients blocked and reconcile both servers before a new handoff")
	errBootService = errors.New("check the matching local Target Service and its agent pairing. Keep clients blocked. No restart or network change will be repeated")
)

func bootPairID(agent replAgentRecord) string {
	return nativeHash([]string{agent.ID, agent.Address, vmNormalizeThumbprint(agent.Thumbprint)})
}

// Reject duplicate records as well as missing keys. A read by ID and a
// connection by ID must always resolve to the same paired endpoint.
func (c *replConsole) bootPairs() map[string]replAgentRecord {
	pairs := map[string]replAgentRecord{}
	seen := map[string]bool{}
	for _, p := range c.Records() {
		if seen[p.ID] {
			delete(pairs, p.ID)
			continue
		}
		seen[p.ID] = true
		if p.ID != "" && p.key != "" && p.Address != "" && rmValidPin(vmNormalizeThumbprint(p.Thumbprint)) {
			pairs[p.ID] = p
		}
	}
	return pairs
}

func bootWatchPath(dir string, g bootGrant) string {
	return filepath.Join(dir, g.receipt()+".watch")
}

// Deliberately omit media, user references, credentials, raw inventories,
// and all return decisions after the freeze. All paths come from the host.
func bootWatchPlan(r rvRecord) rvRecord {
	ac := *r.Access
	ac.Events, ac.Startup = nil, nil
	plan := rvRecord{ID: r.ID, State: r.State, Agent: r.Agent, Job: r.Job, Server: r.Server, Access: &ac}
	if f := r.Return; f != nil {
		plan.ReverseJob, plan.Thumbprint = r.ReverseJob, r.Thumbprint
		plan.Return = &rvReturn{Step: rvCopying, Boundary: f.Boundary, ReverseRevision: f.ReverseRevision, FrozenAt: f.FrozenAt}
		if f.Initial != nil {
			plan.Return.Initial = &rvReviewResult{At: f.Initial.At}
		}
	}
	return plan
}

func (w bootWatch) job() string {
	if w.Startup.Grant.Original {
		return w.Plan.ReverseJob
	}
	return w.Plan.Job
}

func (w bootWatch) validPlan() bool {
	r, g := w.Plan, w.Startup.Grant
	a := r.Access
	if !a.at(accessClosed) || !a.Choice.Background || !a.Choice.Restore || a.Startup != nil || a.Profile == nil ||
		!g.valid() || g.Operation != r.ID || g.Source != a.Source || g.Profile != nativeHash(a.Profile) ||
		r.Agent == "" || r.Job == "" || r.Server == "" || !recoveryDigest(a.Hardware) || !recoveryDigest(w.Pair) {
		return false
	}
	choice := a.Choice
	if choice.normalize() != nil || choice != a.Choice {
		return false
	}
	if g.Original {
		f := r.Return
		return r.State == rvStateProtecting && r.ReverseJob != "" && r.ReverseJob != r.Job && f != nil && f.Step == rvCopying && f.Initial != nil &&
			!f.FrozenAt.IsZero() && !f.FrozenAt.After(g.Issued) && f.Boundary.Source == g.Source && f.ReverseRevision == g.Revision &&
			g.From == a.ReplacementDisk && g.To == a.OriginalDisk && rmValidPin(r.Thumbprint)
	}
	return r.State == rvStateAccess && r.Return == nil && !a.Dispatched.IsZero() && !a.Dispatched.After(g.Issued) &&
		a.JobRevision == g.Revision && g.From == a.OriginalDisk && g.To == a.ReplacementDisk
}

func (w bootWatch) matches(r rvRecord, pair replAgentRecord) bool {
	return r.Access != nil && r.Access.Startup != nil && r.Access.Startup.Grant == w.Startup.Grant &&
		bootPairID(pair) == w.Pair && nativeHash(bootWatchPlan(r)) == nativeHash(w.Plan)
}

func (w bootWatch) validReceipt(now time.Time) bool {
	s := w.Receipt
	if s == nil || s.PendingSave || s.Boundary == nil || len(s.Identities) != 1 ||
		s.Boundary.Point.Before(w.Startup.Grant.Issued) || s.Boundary.Completed.Before(s.Boundary.Point) ||
		!w.Startup.Grant.fresh(s.Boundary.Completed) {
		return false
	}
	if w.Startup.Grant.Original {
		_, err := w.Plan.rvReverseReceipt(*s, now)
		return err == nil
	}
	return !s.CutoverAt.After(now) && w.Plan.accessReceipt(*s)
}

// Only a live response for this grant can supply the final receipt. A
// stopped source, a cached row or a later clone with the same ID cannot.
func (w *bootWatch) observe(host string, jobs []replJobView, now time.Time) error {
	if w.Receipt != nil || !w.validPlan() || !w.Startup.Grant.fresh(now) || !strings.EqualFold(host, w.Plan.Server) {
		return errBootReceipt
	}
	var found *replJobView
	for i := range jobs {
		if jobs[i].Spec.ID == w.job() {
			if found != nil {
				return errBootReceipt
			}
			found = &jobs[i]
		}
	}
	g := w.Startup.Grant
	if found == nil || !g.matches(found.Spec) {
		return errBootReceipt
	}
	if found.Status.CutoverAt.IsZero() {
		// A transient round failure during an active cutover is not a
		// final decision. Only a finished failure for this handoff counts.
		rounds := found.Status.RecentRounds
		if found.Status.State != replStateCutover && len(rounds) != 0 {
			last := rounds[len(rounds)-1]
			if (last.Final || last.Kind == "cutover") && (last.Status == "failed" || last.Status == "canceled") &&
				!last.StartedAt.Before(g.Issued) && !last.FinishedAt.Before(last.StartedAt) && !last.FinishedAt.After(now) {
				return errBootFinal
			}
		}
		return errBootPending
	}
	if found.Status.BootReceipt != g.receipt() {
		return errBootReceipt
	}
	seen := map[string]*replSeenJob{}
	replNoteSeenHost(seen, w.Plan.Agent, host, []replJobView{*found})
	candidate := *w
	candidate.Receipt = seen[w.Plan.Agent+"|"+w.job()]
	if !candidate.validReceipt(now) {
		return errBootReceipt
	}
	w.Receipt = candidate.Receipt
	if g.Rehearsal != "" && len(found.Status.Disks) == 1 {
		d := found.Status.Disks[0]
		if d.RawRead != nil && d.Verified && d.RawRead.Checked == d.Chunks && d.Chunks > 0 {
			w.FinalDisk = &vmFinalTiming{Measure: *d.RawRead, Read: d.Read, Sent: d.Sent, Changed: d.Changed, CopySeconds: d.DurationSeconds, VerifySeconds: d.VerifySeconds}
		}
	}
	return nil
}

// Merge a single receipt. Never replace a conflicting observed cutover,
// discard a pending local write or import other service jobs. A failed
// save cannot confer permission to continue in this process.
func (c *replConsole) acceptBootReceipt(w bootWatch) error {
	if !w.validPlan() || !w.validReceipt(time.Now()) {
		return errBootReceipt
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	matches := 0
	for _, p := range c.agents {
		if p.ID == w.Plan.Agent {
			if bootPairID(*p) != w.Pair || nativeHash(vmNormalizeThumbprint(p.Thumbprint)) != w.Plan.Access.Source {
				return errAccessPeer
			}
			matches++
		}
	}
	if matches != 1 || c.seenDirty {
		return errBootReceipt
	}
	key := w.Plan.Agent + "|" + w.job()
	if old := c.seen[key]; old != nil {
		if old.PendingSave || len(old.Identities) != 0 && nativeHash(old.Identities) != nativeHash(w.Receipt.Identities) {
			return errBootReceipt
		}
		if !old.CutoverAt.IsZero() || old.Boundary != nil {
			if nativeHash(old) != nativeHash(w.Receipt) {
				return errBootReceipt
			}
			return nil
		}
	}
	next := make(map[string]*replSeenJob, len(c.seen)+1)
	for k, v := range c.seen {
		next[k] = v
	}
	copy := *w.Receipt
	copy.Boundary = rvCopyReceipt(copy.Boundary)
	copy.Identities = map[string]string{}
	for id, v := range w.Receipt.Identities {
		copy.Identities[id] = v
	}
	next[key] = &copy
	if err := recoverySave(replSeenPath(c.path), next); err != nil {
		return errBootReceipt
	}
	c.seen = next
	return nil
}

func (w bootWatch) approval(r rvRecord, now time.Time) (bootReview, error) {
	f := r.Return
	if !w.Startup.Grant.Original || !w.validReceipt(now) || f == nil || f.Step != rvStarting || f.Final == nil || f.Hold != "" ||
		f.Final.At.Before(w.Receipt.CutoverAt) || f.Final.At.After(now) || nativeHash(f.Reverse) != nativeHash(w.Receipt.Boundary) {
		return bootReview{}, errBootReceipt
	}
	return bootReview{Watch: w.Startup.Grant.receipt(), Boundary: nativeHash(f.Reverse), Report: nativeHash(f.Final), At: f.Final.At}, nil
}

func (w bootWatch) validReview(v bootReview, now time.Time) bool {
	return w.Startup.Grant.Original && w.validReceipt(now) && v.Watch == w.Startup.Grant.receipt() &&
		v.Boundary == nativeHash(w.Receipt.Boundary) && recoveryDigest(v.Report) && !v.At.Before(w.Receipt.CutoverAt) &&
		!v.At.After(now) && w.Startup.Grant.fresh(v.At)
}

type bootWatchFile struct {
	Watch    bootWatch `json:"watch"`
	Checksum string    `json:"checksum"`
}

func (w bootWatch) file() bootWatchFile { return bootWatchFile{w, nativeHash(w)} }

func openBootWatch(path string) (bootWatch, error) {
	data, err := os.ReadFile(path)
	var file bootWatchFile
	if err != nil || json.Unmarshal(data, &file) != nil || file.Checksum != nativeHash(file.Watch) ||
		!file.Watch.validPlan() || path != bootWatchPath(filepath.Dir(path), file.Watch.Startup.Grant) {
		return bootWatch{}, errBootWatch
	}
	return file.Watch, nil
}

func queueBootWatch(dir string, r rvRecord, pair replAgentRecord) error {
	if r.Access == nil || r.Access.Startup == nil || r.Access.Startup.State != bootWaiting || r.Access.Startup.Permit != "" ||
		r.Access.Startup.RequestedBootMS != 0 || r.Access.Startup.Evidence != nil || pair.ID != r.Agent ||
		nativeHash(vmNormalizeThumbprint(pair.Thumbprint)) != r.Access.Source ||
		r.Return != nil && (r.Return.Hold != "" || r.Return.Step != rvCopying) {
		return errBootWatch
	}
	w := bootWatch{Plan: bootWatchPlan(r), Pair: bootPairID(pair), Startup: *r.Access.Startup}
	if !w.validPlan() || !w.Startup.Grant.fresh(time.Now()) {
		return errBootWatch
	}
	path := bootWatchPath(dir, w.Startup.Grant)
	if err := recoveryCreate(path, w.file()); err != nil {
		return errBootWatch
	}
	return nil
}

// Never truncate a previous request, including an incomplete one. The
// service ignores partial files. Its subsequent updates use recoverySave.
func recoveryCreate(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Each attempt has a write-once network marker in addition to the
// replaceable progress record. Rolling the latter back to "waiting" must
// not make a second answer possible.
func (w bootWatch) networkClaim() string {
	return nativeHash([]any{w.Startup.Grant.receipt(), w.Startup.RequestedBootMS})
}

func (w bootWatch) checkClaim(path string) error {
	data, err := os.ReadFile(path + ".network")
	if w.Startup.RequestedBootMS == 0 {
		if os.IsNotExist(err) && w.Startup.Permit == "" {
			return nil
		}
		return errBootWatch
	}
	var id string
	if err != nil || json.Unmarshal(data, &id) != nil || id != w.networkClaim() {
		return errBootWatch
	}
	return nil
}

func (w *bootWatch) saveStartup(path string, r rvRecord) error {
	b := r.Access.Startup
	if b == nil || b.Grant != w.Startup.Grant || w.Receipt == nil {
		return errBootWatch
	}
	next := *w
	next.Startup = *b
	if w.Startup.RequestedBootMS == 0 && b.RequestedBootMS != 0 {
		if b.State != bootChallenge || b.Permit == "" || recoveryCreate(path+".network", next.networkClaim()) != nil {
			return errBootWatch
		}
	} else if b.RequestedBootMS != w.Startup.RequestedBootMS {
		return errBootWatch
	}
	if next.checkClaim(path) != nil || recoverySave(path, next.file()) != nil {
		return errBootWatch
	}
	*w = next
	return nil
}

func (w *bootWatch) message(path, state, message string) error {
	if w.Startup.Message == message && w.Startup.State == state {
		return nil
	}
	w.Startup.State, w.Startup.Message, w.Startup.At = state, message, time.Now().UTC()
	return recoverySave(path, w.file())
}

// Only the console creates this file, after saving the reviewed restart
// intent. It does not contain the pairing media or any restart command.
type bootReviewFile struct {
	Review   bootReview `json:"review"`
	Checksum string     `json:"checksum"`
}

func (w bootWatch) recordReview(path string, r rvRecord) error {
	review, err := w.approval(r, time.Now())
	if err != nil || !w.validReview(review, time.Now()) || recoveryCreate(path+".restart", bootReviewFile{review, nativeHash(review)}) != nil {
		return errBootWatch
	}
	return nil
}

func (w bootWatch) savedReview(path string, now time.Time) (bootReview, error) {
	data, err := os.ReadFile(path + ".restart")
	if os.IsNotExist(err) && w.Review == nil {
		return bootReview{}, errBootPending
	}
	var file bootReviewFile
	if err != nil || json.Unmarshal(data, &file) != nil || file.Checksum != nativeHash(file.Review) ||
		!w.validReview(file.Review, now) || w.Review != nil && *w.Review != file.Review {
		return bootReview{}, errBootIntent
	}
	return file.Review, nil
}

func (w *bootWatch) readReview(path string, now time.Time) error {
	v, err := w.savedReview(path, now)
	if err != nil {
		return err
	}
	if w.Review == nil {
		w.Review = &v
		if recoverySave(path, w.file()) != nil {
			return errBootWatch
		}
	}
	return nil
}
