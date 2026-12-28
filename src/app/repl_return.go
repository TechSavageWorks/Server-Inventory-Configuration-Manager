package main

import (
	"errors"
	"sort"
	"strings"
	"time"
)

// A boundary is captured once from the last verified round. A cloned
// jobs.json or a later round on the replacement must never replace it.
type rvBoundary struct {
	Job          string    `json:"job"`
	Host         string    `json:"host"`
	Source       string    `json:"source"`
	Target       string    `json:"target"`
	Revision     string    `json:"revision"`
	Disks        string    `json:"diskSet"`
	Destinations string    `json:"destinations"`
	Point        time.Time `json:"point"`
	Completed    time.Time `json:"completed"`
	Round        int       `json:"round"`
	Operation    string    `json:"operation,omitempty"`
}

func rvRevision(spec replJobSpec) string {
	replHideCodes(&spec)
	// A consumed one-time schedule can be absent from the copied job.
	spec.CutoverAt = nil
	return nativeHash(spec)
}

func rvDiskSet(disks []rvDisk) string {
	var keys []string
	seen := map[string]bool{}
	for _, d := range disks {
		id, ok := vmCleanDiskIdentity(d.Identity)
		if !ok || seen[id] || d.Size <= 0 {
			return ""
		}
		seen[id] = true
		keys = append(keys, nativeHash([]any{id, d.Size}))
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	return nativeHash(keys)
}

// Bind the partition identity to a specific receiver disk. The set of
// identities alone cannot distinguish two equal-size disks interchanged.
func rvDestinations(disks []rvDisk) string {
	var targets []string
	for _, d := range disks {
		targets = append(targets, nativeHash([]string{d.Identity, d.Target, d.Device}))
	}
	sort.Strings(targets)
	return nativeHash(targets)
}

func rvVerifiedBoundary(v replJobView, host string, final bool) *rvBoundary {
	return rvBoundaryInState(v, host, final, replStateIdle)
}

// Only the preflight of an isolated rehearsal may inspect a paused copy.
// Completing a return still requires a freshly verified, idle forward job.
func rvBoundaryInState(v replJobView, host string, final bool, expected string) *rvBoundary {
	if expected != replStateIdle && (expected != replStatePaused || final) {
		return nil
	}
	s, spec := v.Status, v.Spec
	p := s.Checkpoint
	if !v.RecoveryTracking || !s.Consistent || p == nil || p.Point.IsZero() || !p.Point.Equal(replDiskCopyAt(v)) ||
		!p.Point.Equal(s.RecoveryPoint) || !p.Verified.Equal(p.Point) || p.VerifiedSequence != p.Sequence || p.Sequence != s.RoundSeq ||
		!p.Finished.Equal(s.LastEnd) || p.Finished.Before(s.LastStart) || !rmValidPin(p.Source) || spec.ID == "" || spec.AllowLive ||
		len(spec.Also) != 0 || spec.Receiver.Then != nil || s.Native != nil || s.RestoringServices || s.Rehearsing || len(s.Disks) != len(spec.Disks) {
		return nil
	}
	if len(s.RecentRounds) == 0 || p.Sequence < 1 || p.Finished.Before(p.Point) {
		return nil
	}
	last := s.RecentRounds[len(s.RecentRounds)-1]
	if last.Seq != p.Sequence || last.Final != final || last.Status != "ok" || !last.FinishedAt.Equal(p.Finished) || !last.RecoveryPoint.Equal(p.Point) {
		return nil
	}
	if final {
		if s.State != replStateCutDone || s.CutoverAt.Before(p.Finished) {
			return nil
		}
	} else if !s.CutoverAt.IsZero() || spec.CutoverAt != nil || s.LastError != "" || s.State != expected || s.PauseAfterRound {
		return nil
	}
	target := vmNormalizeThumbprint(spec.Receiver.Thumbprint)
	if !rmValidPin(target) || p.Source == target {
		return nil
	}
	var disks []rvDisk
	for i, d := range s.Disks {
		m := spec.Disks[i]
		if !d.Verified || d.Error != "" || d.Source != m.Source || d.Target == "" || d.Target != m.Target || d.Size <= 0 || d.Size != m.Size {
			return nil
		}
		if spec.ReturnID != "" && (m.ReturnIdentity != d.Identity || !recoveryDigest(m.TargetDevice)) {
			return nil
		}
		disks = append(disks, rvDisk{Identity: d.Identity, Size: d.Size, Target: m.Target, Device: m.TargetDevice})
	}
	key := rvDiskSet(disks)
	if key == "" {
		return nil
	}
	completed := p.Finished
	if final {
		completed = s.CutoverAt
	}
	return &rvBoundary{Job: spec.ID, Host: host, Source: nativeHash(p.Source), Target: nativeHash(target), Revision: rvRevision(spec), Disks: key, Destinations: rvDestinations(disks), Point: p.Point, Completed: completed, Round: p.Sequence, Operation: spec.ReturnID}
}

const (
	rvReview   = "review"
	rvSeeding  = "seeding"
	rvCopying  = "copying"
	rvStarting = "starting"
	rvClient   = "client"
	rvProtect  = "protection"
	rvComplete = "complete"
)

// Only the direct, reviewed console cutover may move a guided reverse job.
// Older bulk, scheduled, by-hand and generic job actions have no approval.
type rvCutoverApproval struct {
	Recovery  string     `json:"recovery,omitempty"`
	Forward   bool       `json:"forward,omitempty"`
	Operation string     `json:"operation"`
	Revision  string     `json:"revision"`
	Frozen    time.Time  `json:"frozen"`
	Startup   *bootGrant `json:"startup,omitempty"`
	parcel    *bootParcel
}

func (p *rvCutoverApproval) matches(spec replJobSpec, now time.Time) bool {
	if p == nil || p.Operation == "" || p.Revision != rvRevision(spec) || p.Frozen.IsZero() || p.Frozen.After(now) {
		return false
	}
	if p.Forward {
		return strings.HasPrefix(p.Operation, "rv") && spec.ReturnID == "" && accessJob(spec) && now.Sub(p.Frozen) < 5*time.Minute
	}
	return p.Operation == spec.ReturnID
}

type rvEvent struct {
	Step      string    `json:"step"`
	Writer    string    `json:"writer"`
	At        time.Time `json:"at"`
	Reference string    `json:"reference,omitempty"`
}

// Stored beside the existing media record. No manifest, paths, transaction
// IDs or clear pairing information enter the journal.
type rvReturn struct {
	Takeover          *rvTakeover     `json:"takeover,omitempty"`
	FrozenAt          time.Time       `json:"frozenAt,omitempty"`
	Boundary          rvBoundary      `json:"boundary"`
	Step              string          `json:"step"`
	Writer            string          `json:"writer"`
	Token             string          `json:"token"`
	Version           int             `json:"version"`
	Initial           *rvReviewResult `json:"initial,omitempty"`
	ReviewOnInterrupt bool            `json:"reviewOnInterrupt,omitempty"`
	Recovered         *rvReviewResult `json:"recovered,omitempty"`
	Retried           bool            `json:"retried,omitempty"`
	ServicePlan       string          `json:"servicePlan,omitempty"`
	Final             *rvReviewResult `json:"final,omitempty"`
	ReverseRevision   string          `json:"reverseRevision,omitempty"`
	Reverse           *rvBoundary     `json:"reverse,omitempty"`
	Protected         *rvBoundary     `json:"protected,omitempty"`
	ClientAt          time.Time       `json:"clientAt,omitempty"`
	Hold              string          `json:"hold,omitempty"`
	Events            []rvEvent       `json:"events"`
}

func (f *rvReturn) advance(step, writer, ref string, now time.Time) {
	f.Step, f.Writer = step, writer
	f.Version++
	f.Events = append(f.Events, rvEvent{Step: step, Writer: writer, Reference: ref, At: now.UTC()})
}

func (f *rvReturn) recoveryDigest() string {
	if f.Recovered == nil {
		return ""
	}
	return f.Recovered.Digest
}

func rvStartReturn(r rvRecord, seen replSeenJob, spec replJobSpec, pin string, now time.Time) (*rvReturn, error) {
	b := seen.Boundary
	if b == nil || b.Host == "" || r.ID == "" || r.Server == "" || b.Job != r.Job || b.Job != spec.ID || !b.Completed.Equal(seen.CutoverAt) || b.Completed.After(now) ||
		b.Source != nativeHash(vmNormalizeThumbprint(pin)) || b.Revision != rvRevision(spec) || b.Destinations == "" || b.Operation != "" || b.Disks == "" || b.Disks != rvDiskSet(r.Disks) {
		return nil, errors.New("a guided return needs the original verified cutover, the same plan, paired agent and complete disk identities")
	}
	noStop := ""
	if spec.NoStopFor == r.Agent {
		noStop = r.Agent
	}
	f := &rvReturn{Boundary: *b, Token: nativeHash([]any{r.ID, r.Agent, r.Job, r.Server, b}), ServicePlan: nativeHash([]any{spec.StopServices, noStop})}
	f.advance(rvReview, "unconfirmed", "", now)
	return f, nil
}

// Bind the reviewed disks to the current receiver before asking the agent
// to create a job. A table ID follows the copy. The hardware ID must not.
func (r rvRecord) rvGuidedSpec(forward replJobSpec, link replReceiverLink, offered []vmReceiverDisk) (replJobSpec, error) {
	if r.Return == nil || r.ID == "" || r.Job != forward.ID || rvRevision(forward) != r.Return.Boundary.Revision ||
		r.Receiver == "" || r.Receiver != link.Address || !rmValidPin(r.Thumbprint) || r.Thumbprint != vmNormalizeThumbprint(link.Thumbprint) ||
		r.Return.Boundary.Disks == "" || len(r.Disks) != len(forward.Disks) || rvDiskSet(r.Disks) != r.Return.Boundary.Disks {
		return replJobSpec{}, errors.New("the reviewed disks or failback receiver changed. Keep both copies")
	}
	spec := rvReverseSpec(forward, r.Disks, link)
	if r.Access != nil && (!r.Access.at(accessReplacement) || len(r.Disks) != 1 || r.Disks[0].Device != r.Access.OriginalDisk) {
		return replJobSpec{}, errAccessPeer
	}
	spec.ReturnID = r.ID
	spec.ReviewOnInterrupt = r.Access != nil && r.Access.Choice.Applications
	for i, d := range r.Disks {
		if !recoveryDigest(d.Device) {
			return replJobSpec{}, errors.New("a destination disk has no stable hardware identity. Keep both copies")
		}
		spec.Disks[i].Size, spec.Disks[i].TargetDevice = d.Size, d.Device
		spec.Disks[i].ReturnIdentity = d.Identity
	}
	if err := pfMatchDevices(spec, offered); err != nil {
		return replJobSpec{}, err
	}
	if forward.NoStopFor == r.Agent {
		spec.NoStopFor = r.Agent
	}
	return spec, nil
}

func rvCheckSource(spec replJobSpec, listed []replDiskInfo) error {
	if spec.ReturnID == "" {
		return nil
	}
	unique := map[string]int{}
	current := map[string]replDiskInfo{}
	for _, d := range listed {
		if _, exists := current[d.ID]; exists {
			return errors.New("the replacement reported a disk number twice. Keep both copies and check the return plan")
		}
		id, _ := vmCleanDiskIdentity(d.Identity)
		unique[id]++
		current[d.ID] = d
	}
	for _, m := range spec.Disks {
		d, ok := current[m.Source]
		id, valid := vmCleanDiskIdentity(m.ReturnIdentity)
		if !ok || !valid || id != d.Identity || unique[id] != 1 || d.Size != m.Size || !recoveryDigest(m.TargetDevice) {
			return errors.New("the replacement disk identity, size or destination changed. Keep both copies and check the return plan")
		}
	}
	return nil
}

// Match the exact reverse job, even after a lost save reply. The receiver
// certificate is minted solely for the recorded failback media.
func rvMatchesJob(r rvRecord, spec replJobSpec) bool {
	if r.Return == nil || spec.ReviewOnInterrupt != r.Return.ReviewOnInterrupt || spec.ID == "" || spec.ReturnID != r.ID || spec.Receiver.Address != r.Receiver || !rmValidPin(r.Thumbprint) ||
		vmNormalizeThumbprint(spec.Receiver.Thumbprint) != r.Thumbprint || spec.Receiver.Then != nil || !spec.ShutdownAfterCutover ||
		!spec.FullReadAtCutover || !spec.RescanFirst || spec.AllowLive || spec.FilesOnly || spec.CutoverAt != nil || len(spec.Also) > 0 ||
		nativeHash([]any{spec.StopServices, spec.NoStopFor}) != r.Return.ServicePlan ||
		len(spec.Disks) != len(r.Disks) || rvDiskSet(r.Disks) != r.Return.Boundary.Disks {
		return false
	}
	for i, d := range spec.Disks {
		x := r.Disks[i]
		if d.Source != x.Source || d.Size != x.Size || d.Target == "" || d.Target != x.Target || !recoveryDigest(x.Device) || d.TargetDevice != x.Device || d.ReturnIdentity != x.Identity {
			return false
		}
	}
	return true
}

func (r *rvRecord) rvAcceptJob(job replJobView, now time.Time) error {
	f := r.Return
	if f == nil || f.Step != rvSeeding || !rvMatchesJob(*r, job.Spec) {
		return errors.New("the saved reverse job does not match this return. Keep both copies and reconcile the job on the replacement")
	}
	r.ReverseJob, r.State = job.Spec.ID, rvStateProtecting
	f.ReverseRevision = rvRevision(job.Spec)
	f.advance(rvCopying, "replacement", r.ReverseJob, now)
	return nil
}

func (r rvRecord) rvReverseReceipt(seen replSeenJob, now time.Time) (*rvBoundary, error) {
	f, b := r.Return, seen.Boundary
	if f == nil || f.Step != rvCopying || f.Initial == nil || b == nil || b.Operation != r.ID || b.Job != r.ReverseJob || !strings.EqualFold(b.Host, r.Server) ||
		b.Source != f.Boundary.Source || b.Target != nativeHash(r.Thumbprint) || b.Revision != f.ReverseRevision || b.Disks != f.Boundary.Disks ||
		!b.Completed.Equal(seen.CutoverAt) || b.Completed.After(now) || !b.Point.After(f.Initial.At) || f.FrozenAt.IsZero() || b.Point.Before(f.FrozenAt) {
		return nil, errors.New("wait for this reverse job’s verified final copy and shutdown. A copy time or an unreachable server alone is insufficient")
	}
	return b, nil
}

// Only the console has the full disk plan. Recheck even an older saved
// receipt before the administrator can request the restart.
func (r rvRecord) rvReverseProof(seen replSeenJob, now time.Time) (*rvBoundary, error) {
	b, err := r.rvReverseReceipt(seen, now)
	if err != nil {
		return nil, err
	}
	if len(r.Disks) == 0 || rvDestinations(r.Disks) != b.Destinations {
		return nil, errors.New("the final copy does not match the reviewed return disks. Keep clients blocked and verify the disk mapping")
	}
	return b, nil
}

// destination is true only when the caller has just proven, through
// accessCopy, that the new job's receiver runs on the isolated destination
// VM Hyper-V reports (its adapter) and writes to that VM's recorded disk.
func (r *rvRecord) rvReprotected(v replJobView, host string, now time.Time, destination bool) error {
	if err := r.requireAccess(accessOriginal); err != nil {
		return err
	}
	f, b := r.Return, rvVerifiedBoundary(v, host, false)
	if f == nil || f.Step != rvProtect || b == nil || f.ClientAt.IsZero() || !b.Point.After(f.ClientAt) || b.Completed.After(now) || b.Operation != "" ||
		b.Job == r.Job || b.Job == r.ReverseJob || b.Source != f.Boundary.Source ||
		!strings.EqualFold(b.Host, f.Boundary.Host) || b.Disks != f.Boundary.Disks || b.Destinations != f.Boundary.Destinations {
		return errors.New("keep the fallback. Verify a new forward job on the original server and the same disks and destination after the client check")
	}
	// Generic receiver media create a new identity each boot (rule 317).
	// Rule 320: the destination is the same when the disk set, the target
	// disks' hardware IDs (Destinations) and the Hyper-V destination VM all
	// match. Without that host proof the receiver identity must still match.
	if b.Target != f.Boundary.Target && !destination {
		return errors.New("keep the fallback. The new job's receiver has a different identity from the protected destination, and Hyper-V could not confirm that it runs on the same destination VM. Start the destination from media that keeps its identity, such as the plan's pairing media, or keep client isolation on for the return, then run Verify copy again")
	}
	f.Protected = b
	f.advance(rvComplete, "original", b.Job, now)
	r.State = rvStateDone
	return nil
}
