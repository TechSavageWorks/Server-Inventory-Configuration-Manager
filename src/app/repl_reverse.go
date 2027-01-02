package main

// Protect in reverse and fail back (AGENTS.md rule 224). After an agent job
// is cut over, the new machine runs the same agent (it travelled on the
// copied disks). Protecting in reverse replicates the new machine back onto
// the original server's own disks, sending only what differs, and failing
// back is that reverse job's ordinary cutover. The original server receives
// by booting failback media: receiver media with an identity this console
// made, which writes only to disks whose partition table identity matches a
// disk the forward job copied. Nothing here changes a job, an agent or a
// receiver except through their own APIs.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Reverse protection states.
const (
	rvStateMedia      = "media"      // failback media written, waiting for the original to boot it
	rvStateProtecting = "protecting" // the reverse job runs
	rvStateDone       = "done"       // failed back and finished
	rvStateCancelled  = "cancelled"
)

// rvDisk is one disk of the forward job, as the new machine shows it now.
type rvDisk struct {
	Device   string `json:"device,omitempty"`
	Source   string `json:"source"` // the new machine's disk ID
	Size     int64  `json:"size"`
	Identity string `json:"identity"` // partition table identity
	System   bool   `json:"system,omitempty"`
	Target   string `json:"target,omitempty"` // the original's disk-N once matched
	Label    string `json:"label,omitempty"`
}

// rvRecord is one reverse protection, saved in Replication\reverse.json
// without its secret in plain text.
type rvRecord struct {
	Access       *clientAccess `json:"access,omitempty"`
	ManualReview string        `json:"manualReview,omitempty"`
	Return       *rvReturn     `json:"guided,omitempty"`
	ID           string        `json:"id"`
	Agent        string        `json:"agent"` // the agent, now on the new machine
	Job          string        `json:"job"`   // the forward job
	Name         string        `json:"name"`  // the forward job's name
	Server       string        `json:"server"`
	State        string        `json:"state"`
	CreatedAt    time.Time     `json:"createdAt"`
	UpdatedAt    time.Time     `json:"updatedAt"`
	Disks        []rvDisk      `json:"disks"`
	Thumbprint   string        `json:"thumbprint"`
	// Identity is the receiver identity file as the media holds it; Sealed
	// is the same file sealed for this Windows user, so the code reaches
	// neither the page nor the store in plain text.
	Sealed       []byte `json:"sealed,omitempty"`
	Media        string `json:"media,omitempty"`
	PartialMedia bool   `json:"partialMedia,omitempty"`
	Receiver     string `json:"receiver,omitempty"`
	ReverseJob   string `json:"reverseJob,omitempty"`
	Message      string `json:"message,omitempty"`
	// ReceiverGone is set when Finish could not reach the failback media's
	// receiver: the page then offers Finish with the operator's confirmation
	// that the original already started from its own disks.
	ReceiverGone bool `json:"receiverGone,omitempty"`
}

// rvView is what the page sees: no secret.
type rvView struct {
	Application  *applicationProof `json:"application,omitempty"`
	RecoveryHold string            `json:"recoveryHold,omitempty"`
	rvRecord
	Sealed      bool   `json:"sealed"`
	ReverseName string `json:"reverseName"`
}

func (r rvRecord) view() rvView {
	v := rvView{rvRecord: rvClone(r), Sealed: len(r.Sealed) > 0, ReverseName: rvReverseName(r.Name)}
	v.rvRecord.Sealed = nil
	if a := v.Access; a != nil && a.Startup != nil {
		if (a.at(accessClosed) || a.at(accessTestReplacement) || a.at(accessTestOriginal)) && a.Startup.State == bootConfirmed &&
			a.Startup.Grant.Original == (r.Return != nil) && a.expiredApproval(time.Now()) {
			v.RecoveryHold = errBootExpired.Error()
		}
		a.Startup.Permit, a.Startup.Grant.Tag = "", ""
		if e := a.Startup.Evidence; e != nil {
			e.Tag = ""
		}
	}
	return v
}

// rvStore keeps reverse protections. Seal and unseal are DPAPI on Windows.
type rvStore struct {
	mu      sync.Mutex
	path    string
	records []*rvRecord
	loaded  bool
	problem error
}

func (s *rvStore) loadLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return
	}
	var saved struct {
		Records  []*rvRecord `json:"records"`
		Checksum string      `json:"checksum"`
	}
	bad := errors.New("the saved reverse protections could not be verified. Keep both servers isolated and recover the original records")
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Records == nil || (saved.Checksum != "" && saved.Checksum != nativeHash(saved.Records)) {
		s.problem = bad
		return
	}
	ids := map[string]bool{}
	for _, r := range saved.Records {
		if r == nil || r.ID == "" || ids[r.ID] || (r.Access != nil || r.Return != nil) && saved.Checksum == "" ||
			r.State == rvStateAccess && r.Access == nil {
			s.problem = bad
			return
		}
		ids[r.ID] = true
	}
	s.records = saved.Records
}

func (s *rvStore) health() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	return s.problem
}

// The pointed-to receipts contain only values. Keep readers and uncommitted
// edits from changing the evidence held in the store.
func rvCopyReceipt[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func rvClone(r rvRecord) rvRecord {
	if r.Access != nil {
		a := *r.Access
		a.Resources = append([]string(nil), a.Resources...)
		a.Events = append([]accessEvent(nil), a.Events...)
		if a.Profile != nil {
			profile := a.Profile.clone()
			a.Profile = &profile
		}
		a.Startup = rvCopyReceipt(a.Startup)
		if a.Startup != nil {
			a.Startup.Evidence = rvCopyReceipt(a.Startup.Evidence)
		}
		r.Access = &a
	}
	r.Disks = append([]rvDisk(nil), r.Disks...)
	r.Sealed = append([]byte(nil), r.Sealed...)
	if r.Return != nil {
		f := *r.Return
		f.Takeover = rvCopyReceipt(f.Takeover)
		f.Initial, f.Final = rvCopyReceipt(f.Initial), rvCopyReceipt(f.Final)
		f.Recovered = rvCopyReceipt(f.Recovered)
		f.Reverse, f.Protected = rvCopyReceipt(f.Reverse), rvCopyReceipt(f.Protected)
		f.Events = append([]rvEvent(nil), f.Events...)
		r.Return = &f
	}
	return r
}

func (s *rvStore) List() []rvView {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	out := []rvView{}
	for _, r := range s.records {
		out = append(out, r.view())
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (s *rvStore) Get(id string) (rvRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	return s.getLocked(id)
}

func (s *rvStore) getLocked(id string) (rvRecord, bool) {
	for _, r := range s.records {
		if r.ID == id {
			return rvClone(*r), true
		}
	}
	return rvRecord{}, false
}

// Open finds the open (not done or cancelled) protection of a forward job.
func (s *rvStore) Open(agent, job string) (rvRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	for _, r := range s.records {
		if r.Agent == agent && r.Job == job && r.State != rvStateDone && r.State != rvStateCancelled && r.State != rvStateAccess {
			return rvClone(*r), true
		}
	}
	return rvRecord{}, false
}

func (s *rvStore) Put(record rvRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	return s.putLocked(record)
}

func (s *rvStore) putLocked(record rvRecord) error {
	if s.problem != nil {
		return s.problem
	}
	if record.ID == "" {
		return errors.New("missing return operation")
	}
	record = rvClone(record)
	record.UpdatedAt = time.Now().UTC()
	next := append([]*rvRecord(nil), s.records...)
	found := false
	for i, r := range next {
		if r.ID == record.ID {
			next[i] = &record
			found = true
			break
		}
	}
	if !found {
		next = append(next, &record)
	}
	if err := recoverySave(s.path, struct {
		Records  []*rvRecord `json:"records"`
		Checksum string      `json:"checksum"`
	}{next, nativeHash(next)}); err != nil {
		return err
	}
	s.records = next
	return nil
}

// replSeenJob is what this console saw of a job on its own agent before a
// failover (rule 224): the disk identities its rounds read and when it
// finished its cutover. The new machine's agent cannot say either, because
// its copied jobs.json was saved before the final round ended, so this
// console's own record is what reverse protection trusts.
type replSeenJob struct {
	PendingSave bool              `json:"-"`
	Boundary    *rvBoundary       `json:"boundary,omitempty"`
	Name        string            `json:"name"`
	Identities  map[string]string `json:"identities"` // source disk ID to identity
	CutoverAt   time.Time         `json:"cutoverAt,omitempty"`
	// Late is what the old server said was changed after its last round
	// (rule 734). The new server's copy of the job doesn't know it.
	Late *replLate `json:"late,omitempty"`
}

// replSeenPath keeps replSeenJob records beside agents.json; no key or code.
func replSeenPath(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + "-seen.json"
}

// replNoteSeen adds what one poll shows to the seen records and says whether
// anything changed. A cutover once seen is never forgotten, and identities
// are only added or replaced by a newer reading, never cleared.
func replNoteSeen(seen map[string]*replSeenJob, agent string, jobs []replJobView) bool {
	return replNoteSeenHost(seen, agent, "", jobs)
}

func replNoteSeenHost(seen map[string]*replSeenJob, agent, host string, jobs []replJobView) bool {
	changed := false
	for _, job := range jobs {
		key := agent + "|" + job.Spec.ID
		record := seen[key]
		identities := map[string]string{}
		for _, d := range job.Status.Disks {
			if d.Identity != "" {
				identities[d.Source] = d.Identity
			}
		}
		if record == nil {
			if len(identities) == 0 && job.Status.CutoverAt.IsZero() {
				continue
			}
			record = &replSeenJob{Identities: map[string]string{}}
			seen[key] = record
			changed = true
		}
		if record.Name != job.Spec.Name {
			record.Name, changed = job.Spec.Name, true
		}
		if record.Identities == nil {
			record.Identities = map[string]string{}
		}
		// Once the cutover is recorded the forward job's disks are frozen:
		// the copied jobs.json on the new machine keeps running rounds whose
		// disk numbers name the new machine's disks, never the original's.
		frozen := !record.CutoverAt.IsZero()
		for source, id := range identities {
			if frozen {
				break
			}
			if record.Identities[source] != id {
				record.Identities[source], changed = id, true
			}
		}
		if record.CutoverAt.IsZero() && !job.Status.CutoverAt.IsZero() {
			record.Boundary = rvVerifiedBoundary(job, host, true)
			record.CutoverAt, changed = job.Status.CutoverAt, true
		}
		if l, old := job.Status.Late, record.Late; l != nil && job.Status.State == replStateCutDone && (old == nil || !old.Since.Equal(l.Since) || old.Count != l.Count || old.Why != l.Why) {
			record.Late, changed = l, true
		}
	}
	return changed
}

// rvEligibleWhy says why a forward job cannot be protected in reverse, or "".
// seen is this console's record of the job from before the failover.
// rvReverseDone says whether the reverse job finished its cutover, from the
// new machine's agent or the console's own record of it.
func rvReverseDone(live replJobView, seen replSeenJob) bool {
	return !live.Status.CutoverAt.IsZero() || !seen.CutoverAt.IsZero()
}

// rvFinishRefusal says why Finish may not restart the original yet: the
// reverse cutover must be done, the new machine must no longer answer (its
// shutdown follows the cutover by 30 seconds and can fail), and the operator
// must confirm it is off, so two copies of the server never run together.
func rvFinishRefusal(done, newAnswers bool, confirm, server string) string {
	if !done {
		return "Fail back first: cut over the reverse job in its row."
	}
	if newAnswers {
		return server + " still answers. It shuts down about 30 seconds after the reverse cutover; if it does not, shut it down, then choose Finish again."
	}
	if !strings.EqualFold(strings.TrimSpace(confirm), strings.TrimSpace(server)) {
		return "Confirm that " + server + " is shut down."
	}
	return ""
}

func rvEligibleWhy(platform string, view replJobView, seen replSeenJob) string {
	if view.Spec.ReturnID != "" {
		return "Continue this return from Protect in reverse on the original forward job."
	}
	if seen.PendingSave {
		return "Wait for the console to save its cutover record before continuing."
	}
	if !strings.Contains(strings.ToLower(platform), "windows") {
		return "Protect in reverse works for Windows servers for now; this server runs " + platform + "."
	}
	if view.Status.CutoverAt.IsZero() && seen.CutoverAt.IsZero() {
		return "Protect in reverse is offered once this job is cut over and its server runs on the new machine."
	}
	if len(view.Spec.Disks) == 0 {
		return "This job copies no disks."
	}
	return ""
}

// rvCopiedIdentities lists the identities of the disks the forward job
// copied, in the job's disk order, from this console's record or the job's
// own status. A copied disk whose identity was never read stops the plan:
// failback must never guess which disks of the original to write.
func rvCopiedIdentities(spec replJobSpec, status replJobStatus, seen replSeenJob) ([]string, error) {
	known := map[string]string{}
	for _, d := range status.Disks {
		if d.Identity != "" {
			known[d.Source] = d.Identity
		}
	}
	for source, id := range seen.Identities {
		if id != "" {
			known[source] = id
		}
	}
	out := []string{}
	missing := []string{}
	for _, d := range spec.Disks {
		id, ok := vmCleanDiskIdentity(known[d.Source])
		if !ok {
			missing = append(missing, d.Source)
			continue
		}
		out = append(out, id)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the identity of disk %s this job copied was never recorded (its rounds ran on an agent older than this version), so failback cannot tell which disk of the original to write", strings.Join(missing, ", "))
	}
	return out, nil
}

// rvDisksFor lists the forward job's copied disks as the new machine shows
// them now. Only disks whose identity the forward job copied are planned:
// any other disk of the new machine, even one whose identity the original
// also has, is never part of failback.
func rvDisksFor(copied []string, now []replDiskInfo) ([]rvDisk, error) {
	if len(copied) == 0 {
		return nil, errors.New("this job copied no disk whose identity is known")
	}
	if len(now) == 0 {
		return nil, errors.New("the new machine listed no disks; check its agent answers")
	}
	byIdentity := map[string][]replDiskInfo{}
	for _, d := range now {
		if d.Identity != "" {
			byIdentity[d.Identity] = append(byIdentity[d.Identity], d)
		}
	}
	out := []rvDisk{}
	used := map[string]bool{}
	for _, id := range copied {
		if used[id] {
			return nil, fmt.Errorf("two disks this job copied share one identity (%s), so the original disk for each cannot be told apart", id)
		}
		used[id] = true
		list := byIdentity[id]
		if len(list) == 0 {
			return nil, fmt.Errorf("no disk of the new machine has the identity %s of a disk this job copied; it may have been reinitialized since the failover", id)
		}
		if len(list) > 1 {
			return nil, fmt.Errorf("disks %s of the new machine share one identity (%s), so the original disk for each cannot be told apart", rvJoinIDs(list), id)
		}
		d := list[0]
		out = append(out, rvDisk{Source: d.ID, Size: d.Size, Identity: d.Identity, System: d.System})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].System && !out[j].System })
	return out, nil
}

// rvResolveAgain finds the recorded disks on the new machine by identity as
// it lists them now, so a disk number that changed after a restart never
// sends another disk back. A missing or shared identity stops it.
func rvResolveAgain(recorded []rvDisk, now []replDiskInfo) ([]rvDisk, error) {
	ids := []string{}
	for _, d := range recorded {
		if d.Identity == "" {
			return nil, errors.New("a disk of this protection has no identity; plan it again")
		}
		ids = append(ids, d.Identity)
	}
	return rvDisksFor(ids, now)
}

// rvMediaFailed records a failed media build. The output is named for this
// protection only, so whatever the build left is removed; when Windows keeps
// it, its path stays on the record so Delete the failback media can retry.
func rvMediaFailed(record *rvRecord, output string, err error, remove func(string) error) {
	record.Media, record.Sealed, record.PartialMedia = "", nil, false
	record.Message = "The failback media was not written: " + err.Error()
	if output == "" || !rvIsOurMedia(output, record.ID) {
		return
	}
	if rmErr := remove(output); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		record.Media, record.PartialMedia = output, true
		record.Message += " Its partly written file " + output + " could not be deleted (" + rmErr.Error() + "); delete the failback media to try again."
	}
}

func rvJoinIDs(list []replDiskInfo) string {
	ids := []string{}
	for _, d := range list {
		ids = append(ids, d.ID)
	}
	return strings.Join(ids, ", ")
}

// rvMatchArgument is the receiver's --disks value for the failback media.
func rvMatchArgument(disks []rvDisk) string {
	ids := []string{}
	for _, d := range disks {
		ids = append(ids, d.Identity)
	}
	return "match:" + strings.Join(ids, ",")
}

// vmMatchCandidate is one disk a failback receiver may write.
type vmMatchCandidate struct {
	Number    int
	Identity  string
	Protected string
}

// vmMatchDisksByIdentity returns, for each identity, the one disk that has
// it, and the identities no disk has (a disk the new machine gained after
// the cutover). It refuses when no identity matches, an identity two disks
// have, and a protected disk.
func vmMatchDisksByIdentity(candidates []vmMatchCandidate, identities []string) ([]int, []string, error) {
	numbers := []int{}
	missing := []string{}
	for _, id := range identities {
		clean, ok := vmCleanDiskIdentity(id)
		if !ok {
			return nil, nil, fmt.Errorf("%q is not a disk identity", id)
		}
		found := []vmMatchCandidate{}
		for _, c := range candidates {
			if c.Identity == clean {
				found = append(found, c)
			}
		}
		switch {
		case len(found) == 0:
			missing = append(missing, clean)
			continue
		case len(found) > 1:
			return nil, nil, fmt.Errorf("disks %d and %d both have the identity %s, so the right one cannot be told apart", found[0].Number, found[1].Number, clean)
		case found[0].Protected != "":
			return nil, nil, fmt.Errorf("disk %d has the identity %s but cannot be a copy target because %s", found[0].Number, clean, found[0].Protected)
		}
		numbers = append(numbers, found[0].Number)
	}
	if len(numbers) == 0 {
		return nil, missing, errors.New("no disk of this computer has the identity of a disk the server was copied from; this is not the original server, or its disks were changed since")
	}
	return numbers, missing, nil
}

// rvMatchReceiver pairs each disk with the failback receiver's disk of the
// same identity, which must be at least as large. A disk of the new machine
// the original never had is left out with a note; fewer matches than the
// forward job copied (want) stops it.
func rvMatchReceiver(disks []rvDisk, receiver []vmReceiverDisk, want int) ([]rvDisk, []string, error) {
	out := []rvDisk{}
	notes := []string{}
	for _, d := range disks {
		var hit *vmReceiverDisk
		for j := range receiver {
			if receiver[j].Identity == d.Identity {
				if hit != nil {
					return nil, nil, fmt.Errorf("the original server offers two disks with the identity %s", d.Identity)
				}
				hit = &receiver[j]
			}
		}
		if hit == nil {
			notes = append(notes, fmt.Sprintf("Disk %s of the new machine (%s) is not on the original server, so it is not sent back.", d.Source, vmFormatBytes(d.Size)))
			continue
		}
		if hit.Size < d.Size {
			return nil, nil, fmt.Errorf("the original's %s (%s) is smaller than the new machine's disk %s (%s)", hit.Name, vmFormatBytes(hit.Size), d.Source, vmFormatBytes(d.Size))
		}
		d.Target = hit.Name
		d.Device = hit.Device
		d.Label = hit.Label
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, notes, errors.New("the original server offers none of the disks the server was copied from; boot it from this failback's media")
	}
	if len(out) < want {
		return nil, notes, fmt.Errorf("the original server offers %d of the %d disks the server was copied from", len(out), want)
	}
	return out, notes, nil
}

// rvReverseSpec is the reverse job: the new machine's disks back onto the
// original's, comparing first so only differences travel, and shutting the
// new machine down at its cutover after a full read.
func rvReverseSpec(forward replJobSpec, disks []rvDisk, link replReceiverLink) replJobSpec {
	spec := replJobSpec{
		Name:                 rvReverseName(forward.Name),
		Receiver:             link,
		IntervalMinutes:      forward.IntervalMinutes,
		Throttle:             forward.Throttle,
		Compress:             true,
		CompressLevel:        forward.CompressLevel,
		RPOMinutes:           forward.RPOMinutes,
		StopServices:         forward.StopServices,
		ShutdownAfterCutover: true,
		FullReadAtCutover:    true,
		RescanFirst:          true,
	}
	if spec.IntervalMinutes <= 0 {
		spec.IntervalMinutes = 15
	}
	for _, d := range disks {
		spec.Disks = append(spec.Disks, replDiskMap{Source: d.Source, Target: d.Target})
	}
	return spec
}

func rvReverseName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Server"
	}
	return name + " back to original"
}

// rvMediaName is the failback media's file name, which Finish and Cancel
// accept as theirs to delete.
func rvMediaName(id string) string { return "Failback-" + id + ".iso" }

// rvIsOurMedia accepts only a file this protection named.
func rvIsOurMedia(path, id string) bool {
	if path == "" || id == "" {
		return false
	}
	base := path
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	return strings.EqualFold(base, rvMediaName(id))
}

// rvNewID names a protection.
func rvNewID() string {
	return "rv" + strconv.FormatInt(time.Now().UnixNano()%1e12, 36) + replNewID()[:6]
}

// rvMediaKeptText says the failback media is still on disk and what to do.
func rvMediaKeptText(path string, err error) string {
	return "The failback media " + path + " could not be deleted (" + err.Error() + "). It holds the receiver's key and pairing code: eject it from the server or VM that has it attached, then choose Delete the failback media."
}

// errRVReceiverGone is Finish finding no failback receiver on the original.
var errRVReceiverGone = errors.New("the failback media on the original does not answer, so it was not asked to restart.")

// rvUnreachedFinish decides Finish when the original's receiver does not
// answer: the protection is kept (its identity and media too) unless the
// operator confirmed that the original already started from its own disks,
// because a receiver that only lost its network would leave the original in
// Windows PE with no way to ask it again.
func rvUnreachedFinish(startedOwn bool) error {
	if startedOwn {
		return nil
	}
	return errRVReceiverGone
}

func rvReceiverGoneText(receiver string) string {
	return "The failback media at " + receiver + " does not answer, so the original was not asked to restart and nothing was closed. If the original is still on the failback media, check its network and choose Finish again. If it already started from its own disks, choose Finish: the original already started."
}
