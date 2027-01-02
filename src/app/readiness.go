package main

// Shared cutover readiness (migration plan priority 2, AGENTS rule 260).
//
// One decision for a replication job, used by the job's row and details,
// the cutover dialog, a scheduled cutover and bulk Cut over. It keeps two
// answers apart:
//
//   - copy health: how the copy is doing (in sync, copying, behind, failing).
//     An initial copy that finished is "In sync", never "Ready to cut over".
//   - the cutover decision: ready, review, blocked or done, from ten checks.
//     Each check has a status, where its evidence came from, when it was
//     observed, when it goes stale and what to do about it.
//
// Required checks that fail, have no evidence or went stale block the
// cutover on the console (handleReplJob) for an immediate, scheduled and
// bulk cutover alike. Advisory checks with no evidence ask for review: the
// cutover is allowed after the typed confirmation, which is recorded with
// the revision it approved. An approved exception (owner, reason, expiry)
// closes an advisory check for one revision only. A changed target, drive
// map, network plan or service plan changes the revision, so earlier
// approvals and exceptions stop counting and the page must be reviewed
// again. Nothing here changes a job, an agent or a server.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Check outcomes.
const (
	rdyPass      = "pass"
	rdyWarn      = "warn"
	rdyFail      = "fail"
	rdyUnknown   = "unknown"
	rdyStale     = "stale"
	rdyNA        = "na"
	rdyException = "exception"
	rdyPending   = "pending"
)

// Decisions.
const (
	rdyReady   = "ready"
	rdyReview  = "review"
	rdyBlocked = "blocked"
	rdyDone    = "done"
)

// rdyFreshFor is how long evidence read from an agent counts as current. The
// console reads agents every few seconds, so older evidence means the agent
// stopped answering.
const rdyFreshFor = 5 * time.Minute

// rdyExceptionMax is the longest an exception may run.
const rdyExceptionMax = 7 * 24 * time.Hour

// rdyExceptionKeep is how long an expired or withdrawn exception stays in
// the record, so a closeout written later still shows what was accepted.
const rdyExceptionKeep = 180 * 24 * time.Hour

// rdyCheck is one of the ten checks.
type rdyCheck struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Required   bool      `json:"required"`
	Status     string    `json:"status"`
	Detail     string    `json:"detail"`
	Source     string    `json:"source,omitempty"`
	ObservedAt time.Time `json:"observedAt,omitempty"`
	ExpiresAt  time.Time `json:"expiresAt,omitempty"`
	Fix        string    `json:"fix,omitempty"`
	// Shares are the shared folders on drives that stay behind (rule 750).
	Shares []string `json:"shares,omitempty"`
	// Action names the one fix button the page shows for the check
	// (handleReplReadiness runs it): swapcheck, swapdrivers.
	Action string `json:"action,omitempty"`
	// Exception is the approved exception that closes this check.
	Exception *rdyExcept `json:"exception,omitempty"`
}

// rdyCopy is the copy's health, separate from the cutover decision.
type rdyCopy struct {
	State string `json:"state"` // in-sync, copying, behind, failing, not-seeded, paused, held, cutting-over, cut-over, unknown
	Text  string `json:"text"`
}

// rdyResult is the whole decision for one job.
type rdyResult struct {
	Agent     string    `json:"agent"`
	Job       string    `json:"job"`
	Name      string    `json:"name"`
	Revision  string    `json:"revision"`
	Evaluated time.Time `json:"evaluated"`
	Copy      rdyCopy   `json:"copy"`
	Decision  string    `json:"decision"`
	Summary   string    `json:"summary"`
	// Blockers and Open count the required checks that stop the cutover
	// and the advisory checks still to review.
	Blockers int        `json:"blockers"`
	Open     int        `json:"open"`
	Checks   []rdyCheck `json:"checks"`
	// Approval is the last typed authorization the console recorded for
	// this job; Current says whether it was for this revision.
	Approval *rdyApproval `json:"approval,omitempty"`
	// Ahead lists the checks made ahead of the cutover and the expected
	// downtime with what would make it long (rule 306).
	Ahead *ahView `json:"ahead,omitempty"`
	// Tested says that a test VM of this job was made and ended, for the
	// Tested step of its row.
	Tested bool `json:"tested,omitempty"`
}

// rdyExcept closes one advisory check for one revision.
type rdyExcept struct {
	Agent    string    `json:"agent"`
	Job      string    `json:"job"`
	Check    string    `json:"check"`
	Revision string    `json:"revision"`
	Owner    string    `json:"owner"`
	Reason   string    `json:"reason"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires"`
	// Withdrawn is when it was removed or replaced. Withdrawn and expired
	// exceptions are kept for the closeout record (rule 266).
	Withdrawn time.Time `json:"withdrawn,omitempty"`
}

// rdyApproval is an operator's typed authorization of one revision.
type rdyApproval struct {
	Agent    string    `json:"agent"`
	Job      string    `json:"job"`
	Revision string    `json:"revision"`
	Action   string    `json:"action"` // cutover, schedule
	Decision string    `json:"decision"`
	Open     []string  `json:"open,omitempty"`
	At       time.Time `json:"at"`
	Current  bool      `json:"current"`
	// Forecast is the cutover estimate frozen at approval, so the closeout
	// compares the actual outage with what was approved (rule 266).
	Forecast *rdyForecast `json:"forecast,omitempty"`
}

// rdyForecast is a cutover outage estimate in seconds.
type rdyForecast struct {
	Seconds    int64  `json:"seconds"`
	MinSeconds int64  `json:"minSeconds"`
	MaxSeconds int64  `json:"maxSeconds"`
	Confidence string `json:"confidence,omitempty"`
}

// rdyInput is what the console knows of one job.
type rdyInput struct {
	Agent string
	View  replJobView
	// Reachable and Checked describe the agent's last answer.
	Reachable bool
	Checked   time.Time
	// Plan is the live target plan bound to the job, if any.
	Plan *vsPlan
	// TargetChecked and TargetProblem describe a paired file destination.
	// A successful agent round alone says nothing about its file drives.
	TargetChecked time.Time
	TargetProblem string
	// DNS is the job's DNS change, if one is set up, and NetPlan the
	// cutover plan's network decision saved with it.
	DNS     *jdSettings
	NetPlan *cutoverPlan
	// Tests are test failovers of this job that are running now.
	Tests             []replTargetTest
	TestError         bool
	Verification      vrRecord
	VerificationError bool
	Exceptions        []rdyExcept
	Approval          *rdyApproval
	Now               time.Time
	// SwapCheck is the last Windows swap check of the computer that holds
	// a files-method stage (rule 292); SwapSupported says that computer
	// makes one, SwapRemote that it is a paired target.
	SwapCheck     *sfCheck
	SwapSupported bool
	SwapRemote    bool
	// Roles is the source server's role reading and what this console
	// added to the stop list for them (rule 298); nil adds no role checks.
	Roles *lrInput
	// Ahead is what was checked ahead of the cutover for a live-target job
	// (rule 306); nil shows no expected downtime.
	Ahead *ahInput
}

// rdyRevision fingerprints what a cutover approval rests on: the target,
// the drives and disks, the services, the network plan and DNS. Copy
// progress is not part of it.
func rdyRevision(in rdyInput) string {
	spec := in.View.Spec
	type disk struct {
		S, T, Serial string
		Size         int64
	}
	type pair struct{ L, D, M string }
	fp := struct {
		Receiver   string
		Thumb      string
		Also       []string
		Disks      []disk
		Stop       []string
		FilesOnly  bool
		Shutdown   bool
		FullRead   bool
		Pairs      []pair
		Network    []string
		PlanStop   bool
		PlanReboot bool
		DNS        string
		NetPlan    string
		Additional []string `json:",omitempty"`
	}{Receiver: strings.ToLower(spec.Receiver.Address), Thumb: strings.ToLower(spec.Receiver.Thumbprint), FilesOnly: spec.FilesOnly, Shutdown: spec.ShutdownAfterCutover, FullRead: spec.FullReadAtCutover}
	for _, extra := range spec.Also {
		fp.Also = append(fp.Also, strings.ToLower(extra.Receiver.Address))
		fp.Additional = append(fp.Additional, strings.ToLower(extra.Receiver.Address+"|"+extra.Receiver.Thumbprint))
	}
	sort.Strings(fp.Also)
	if next := spec.Receiver.Then; next != nil {
		fp.Additional = append(fp.Additional, "next:"+strings.ToLower(next.Address+"|"+next.Thumbprint))
	}
	if spec.AllowLive {
		fp.Additional = append(fp.Additional, "allow-live")
	}
	if v := in.Verification; v.AppEpoch != 0 || len(v.Apps) > 0 || v.RTO > 0 {
		fp.Additional = append(fp.Additional, "apps:"+vrHash([]any{v.Apps, v.AppEpoch, v.RTO}))
	}
	if p := in.Verification.ServicePlan; p != nil {
		fp.Additional = append(fp.Additional, "destination:"+vrHash(p))
	}
	sort.Strings(fp.Additional)
	for _, d := range spec.Disks {
		fp.Disks = append(fp.Disks, disk{d.Source, d.Target, d.Serial, d.Size})
		if d.TargetDevice != "" {
			fp.Additional = append(fp.Additional, "device:"+d.Source+"|"+d.TargetDevice)
		}
	}
	sort.Strings(fp.Additional)
	sort.Slice(fp.Disks, func(i, j int) bool { return fp.Disks[i].S < fp.Disks[j].S })
	for _, s := range replServiceNames(spec.StopServices) {
		fp.Stop = append(fp.Stop, strings.ToLower(s))
	}
	sort.Strings(fp.Stop)
	if spec.NoStopFor != "" && len(fp.Stop) == 0 {
		fp.Additional = append(fp.Additional, "no-stops:"+spec.NoStopFor)
	}
	if p := in.Plan; p != nil {
		for _, pr := range p.Pairs {
			fp.Pairs = append(fp.Pairs, pair{strings.ToUpper(pr.Letter), strings.ToLower(pr.Dest), p.SystemMethod})
		}
		sort.Slice(fp.Pairs, func(i, j int) bool { return fp.Pairs[i].L < fp.Pairs[j].L })
		for _, n := range p.Network {
			raw, _ := json.Marshal(n)
			fp.Network = append(fp.Network, string(raw))
		}
		sort.Strings(fp.Network)
		fp.PlanStop, fp.PlanReboot = p.Shutdown, p.Restart
	}
	if d := in.DNS; d != nil && d.Enabled {
		fp.DNS = strings.ToLower(strings.Join([]string{d.Server, d.Zone, d.HostName, d.OldAddress, d.NewAddress}, "|"))
	}
	if n := in.NetPlan; n != nil {
		fp.NetPlan = n.Network + "|" + strings.ToLower(n.Address) + "|" + strings.ToLower(n.Target)
	}
	raw, _ := json.Marshal(fp)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

// replServiceNames trims the job's services and drops empty names.
func replServiceNames(list []string) []string {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func rdyZero(t time.Time) bool { return t.IsZero() || t.Year() < 2000 }

// useTarget reads only an already paired target's last observation.
// Never substitute another plan on this console when the destination is
// unreachable, its identity changed or it lost the saved job.
func (in *rdyInput) useTarget(row replTargetRow) {
	live := row.Live
	in.Plan = nil
	in.TargetChecked = live.Checked
	expected := vmNormalizeThumbprint(in.View.Spec.Receiver.Thumbprint)
	switch {
	case expected == "" || vmNormalizeThumbprint(row.Thumbprint) != expected:
		in.TargetProblem = "The paired destination no longer matches the receiver saved in the job."
	case !live.Reachable || live.Info == nil || rdyZero(live.Checked) || in.Now.Sub(live.Checked) > rdyFreshFor || live.Checked.After(in.Now):
		in.TargetProblem = "A current drive plan from the paired target is unavailable."
	case live.Info.VolSyncPlan == nil || live.Info.VolSyncPlan.Job != in.View.Spec.ID || live.Info.VolSyncPlan.Agent != in.Agent:
		in.TargetProblem = "The paired target could not confirm the drive plan for this job."
	default:
		in.Plan = live.Info.VolSyncPlan
		mapped := false
		for _, pair := range in.Plan.Pairs {
			if strings.TrimSpace(pair.Dest) != "" || rdyPlanDiskCarries(in.Plan, pair, in.View.Spec) {
				mapped = true
				break
			}
		}
		if !mapped || in.Plan.JobUnavailable {
			in.TargetProblem = "The paired target has no confirmed drives for this job."
		}
	}
}

// rdyEvaluate builds the decision. It reads nothing and changes nothing.
func rdyEvaluate(in rdyInput) rdyResult {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	spec, st := in.View.Spec, in.View.Status
	out := rdyResult{Agent: in.Agent, Job: spec.ID, Name: spec.Name, Revision: rdyRevision(in), Evaluated: now, Tested: !in.VerificationError && vrEverTested(in.Verification)}
	observed := in.Checked.UTC()
	fresh := in.Reachable && !rdyZero(observed) && now.Sub(observed) <= rdyFreshFor
	expires := time.Time{}
	if !rdyZero(observed) {
		expires = observed.Add(rdyFreshFor)
	}
	agentSource := "The source agent's job report"
	add := func(c rdyCheck) {
		if c.Required && c.Source == agentSource && !fresh && c.Status != rdyNA {
			c.Status = rdyStale
			if !in.Reachable {
				c.Detail = "The source agent is not answering, so this was last seen at the time shown. " + c.Detail
			} else {
				c.Detail = "This was read more than five minutes ago. " + c.Detail
			}
			c.Fix = "Check that the source agent answers, then refresh."
		}
		out.Checks = append(out.Checks, c)
	}

	// Copy health.
	seeded, drivesTotal, drivesSeeded, driveErrors := rdySeeded(in)
	rpoLimit := time.Duration(spec.RPOMinutes) * time.Minute
	if rpoLimit <= 0 {
		rpoLimit = 15 * time.Minute
	}
	row := replAgentRow{ID: in.Agent, Live: replAgentLive{Reachable: in.Reachable, Checked: observed}}
	if p := st.Checkpoint; p != nil {
		row.Thumbprint = p.Source // the paired agent has already checked its own identity
	}
	recovery := recoveryForJob(row, in.View, in.Plan, now)
	if in.View.Recovery != nil {
		recovery = *in.View.Recovery
	}
	age := time.Duration(recovery.AgeSeconds) * time.Second
	native := st.Native != nil || in.Plan != nil && in.Plan.Native != nil
	failing := st.Failures > 0 || st.State == replStateError || driveErrors > 0 || rdyDiskErrors(st) > 0
	switch {
	case st.State == replStateCutDone:
		out.Copy = rdyCopy{replStateCutDone, "Cut over."}
	case st.State == replStateCutover:
		out.Copy = rdyCopy{replStateCutover, "Cutting over now."}
	case !in.Reachable && !rdyZero(observed):
		out.Copy = rdyCopy{"unknown", "The source agent is not answering; the copy's state is not known now."}
	case native:
		out.Copy = rdyCopy{replStatePaused, "File copies are paused for native replication."}
	case in.TargetProblem != "":
		out.Copy = rdyCopy{"unknown", in.TargetProblem}
	case st.State == replStatePaused:
		out.Copy = rdyCopy{replStatePaused, "Paused."}
	case st.State == replStateHeld:
		out.Copy = rdyCopy{replStateHeld, "Held while a VM runs from the copy."}
	case failing:
		out.Copy = rdyCopy{"failing", "The latest copy failed; the copy is not current."}
	case !seeded:
		out.Copy = rdyCopy{"not-seeded", "The initial copy has not finished."}
	case age < 0 || !fresh:
		out.Copy = rdyCopy{"unknown", "The age of the last complete copy cannot be confirmed."}
	case recovery.Half != "" && st.State != replStateSyncing:
		out.Copy = rdyCopy{"behind", "Behind: the last file copy did not finish."}
	case st.State == replStateSyncing:
		out.Copy = rdyCopy{"copying", "In sync; a round is copying changes now."}
	case age >= 0 && age > rpoLimit:
		out.Copy = rdyCopy{"behind", "Behind: the recovery point is older than the job allows."}
	default:
		out.Copy = rdyCopy{"in-sync", "In sync."}
	}

	// 1. Initial copy (required).
	c := rdyCheck{ID: "initial-copy", Title: "Initial copy", Required: true, Source: agentSource, ObservedAt: observed, ExpiresAt: expires}
	if !rdyZero(in.TargetChecked) {
		c.Source = "The paired target's drive plan"
		c.ObservedAt = in.TargetChecked.UTC()
		c.ExpiresAt = c.ObservedAt.Add(rdyFreshFor)
	}
	switch {
	case in.TargetProblem != "":
		c.Status, c.Detail, c.Fix = rdyUnknown, in.TargetProblem, "Refresh the paired target and confirm this job's drives."
	case seeded:
		c.Status, c.Detail = rdyPass, "Every included disk and drive has a usable recovery point."
		if drivesTotal > 0 {
			c.Detail = "All " + rdyCount(drivesTotal, "drive") + " finished a clean copy."
		}
	case drivesTotal > 0:
		c.Status, c.Detail, c.Fix = rdyFail, rdyCount(drivesSeeded, "drive")+" of "+rdyItoa(drivesTotal)+" finished a clean copy.", "Let every drive finish its first copy."
	default:
		c.Status, c.Detail, c.Fix = rdyFail, "The first full copy has not finished.", "Let the first round finish."
	}
	add(c)

	// 2. Latest sync (required): a failed latest attempt stays visible.
	c = rdyCheck{ID: "latest-sync", Title: "Latest sync", Required: true, Source: agentSource, ObservedAt: observed, ExpiresAt: expires}
	if !rdyZero(st.LastEnd) {
		c.ObservedAt = st.LastEnd.UTC()
	}
	switch {
	case st.State == replStateHeld:
		// Held on purpose, not an error of a disk (rule 711).
		c.Status, c.Detail, c.Fix = rdyFail, rdyHeldText(st), rdyHeldFix(st)
	case st.Failures > 0 || st.State == replStateError:
		c.Status, c.Detail, c.Fix = rdyFail, "The latest round failed: "+rdyOr(st.LastError, "no reason was given")+".", "Fix the cause, then Sync now and let a round finish."
	case rdyDiskErrors(st) == 0 && in.Plan != nil && driveErrors > 0 && len(vsRefusedDrives(in.Plan)) == driveErrors:
		c.Status, c.Detail, c.Fix = rdyFail, in.Plan.Source+" refused the account or password of the drive copies, "+rdyOr(in.Plan.User, "the current sign-in")+".", "Type the password in the job's details. The drives then copy again by themselves."
	case rdyDiskErrors(st) > 0 || driveErrors > 0:
		c.Status, c.Detail, c.Fix = rdyFail, rdyDrivesText(rdyDiskErrors(st)+driveErrors)+" reported an error in the latest copy.", "Open the job's drives, fix the error and copy again."
	case rdyPartRound(in.View) && seeded && st.State == replStatePaused && in.Plan != nil && !native && st.LastError == "":
		// A live cutover resumes the job and runs a whole round before it
		// stops anything (lcCatchUp, rule 414).
		c.Status, c.Detail = rdyPass, "The job was paused in the middle of a round. The cutover finishes that round first, while the old server still works."
	case rdyPartRound(in.View) && seeded && st.State != replStateSyncing && st.State != replStateCutover && st.State != replStateCutDone:
		c.Status, c.Detail, c.Fix = rdyUnknown, "The primary disks may contain a partial round.", "Resume or sync the job and wait for a full round before reviewing cutover."
	case rdyZero(st.LastEnd) && !seeded:
		c.Status, c.Detail, c.Fix = rdyUnknown, "No round has finished yet.", "Let the first round finish."
	default:
		c.Status, c.Detail = rdyPass, "The latest round finished without errors."
	}
	add(c)

	// 3. Outstanding replication (required): age against the job's limit.
	oldest := ""
	if recovery.Oldest != "" {
		oldest = " of " + recovery.Oldest + ":"
	}
	c = rdyCheck{ID: "outstanding", Title: "Outstanding replication", Required: true, Source: agentSource, ObservedAt: observed, ExpiresAt: expires}
	switch {
	case recovery.ClockError || in.TargetChecked.After(now) || observed.After(now):
		c.Status, c.Detail, c.Fix = rdyFail, "The copy or observation times disagree with the current time.", "Check the server clocks, then sync and refresh."
	case age < 0:
		c.Status, c.Detail, c.Fix = rdyUnknown, "There is no recovery point yet, so how much is outstanding is not known.", "Let the first round finish."
	case recovery.Half != "":
		c.Status, c.Detail, c.Fix = rdyWarn, recovery.Half+" The cutover finishes the copy before the new server starts.", "Resume or Sync now and let the copy finish."
	case age > rpoLimit && !(recovery.Current && !recovery.Overdue):
		c.Status, c.Detail, c.Fix = rdyWarn, "The last complete copy"+oldest+" is "+replAge(age)+" old, more than the "+rdyItoa(int(rpoLimit/time.Minute))+" minutes allowed. The final copy at cutover sends what changed, so it will take longer.", "Sync now before the cutover to shorten the outage."
	case age > rpoLimit:
		c.Status, c.Detail = rdyPass, "Quick copies have kept the drives current: the last check found nothing left to copy. Changes since then are copied in the final round."
	default:
		c.Status, c.Detail = rdyPass, "The last complete copy"+oldest+" is "+replAge(age)+" old, within the "+rdyItoa(int(rpoLimit/time.Minute))+" minutes allowed. Changes since then are copied in the final round."
	}
	add(c)

	// 4. Destination storage (required).
	c = rdyCheck{ID: "destination", Title: "Destination storage", Required: true, Source: agentSource, ObservedAt: observed, ExpiresAt: expires}
	if !rdyZero(in.TargetChecked) {
		c.Source = "The paired target's drive plan"
		c.ObservedAt = in.TargetChecked.UTC()
		c.ExpiresAt = c.ObservedAt.Add(rdyFreshFor)
	}
	switch {
	case native:
		c.Source = "The saved native replication pause"
		c.Status, c.Detail, c.Fix = rdyFail, "The file job is reserved for native replication.", "Open Native copy status, complete the handoff and check the file copy before cutover."
	case in.TargetProblem != "":
		c.Status, c.Detail, c.Fix = rdyUnknown, in.TargetProblem, "Refresh the paired target and confirm this job's drives."
	case strings.TrimSpace(spec.Receiver.Address) == "" && !spec.FilesOnly:
		c.Status, c.Detail, c.Fix = rdyFail, "The job has no target.", "Edit the job and choose its target."
	case rdyTargetError(st) != "":
		c.Status, c.Detail, c.Fix = rdyFail, "The target reported: "+rdyTargetError(st)+".", "Free space on the target or choose another destination, then copy again."
	case in.Plan != nil && rdyPlanMissingDest(in.Plan) > 0:
		c.Status, c.Detail, c.Fix = rdyFail, rdyCount(rdyPlanMissingDest(in.Plan), "drive")+" has no destination volume.", "Choose a destination for every drive."
	case rdyDestProblem(in.Plan) != "":
		// The cutover's first step refuses the same drive (rule 476).
		c.Status, c.Detail, c.Fix = rdyFail, "The receiving drive cannot be used: "+rdyDestProblem(in.Plan)+".", "Bring the disk online in Disk Management on the target, or choose another destination for the drive, then refresh."
	case !seeded:
		c.Status, c.Detail, c.Fix = rdyUnknown, "The target has not taken a full copy yet.", "Let the first round finish."
	default:
		c.Status, c.Detail = rdyPass, "The target took the latest round; its disks and space were checked by that round."
	}
	add(c)

	// 4b. The Windows swap at the restart (required, files method only):
	// checked before the old server is stopped or shut down (rule 292).
	if sc, ok := rdySwapCheck(in, now); ok {
		add(sc)
	}
	// 4b2. Windows Recovery must see the boot disk for the swap (rule 306).
	injects := in.Ahead != nil && in.Ahead.Rehearsal != nil && in.Ahead.Rehearsal.InjectsStorage
	if wc, ok := rdyWinreStorageCheck(in, injects); ok {
		add(wc)
	}

	// 4c. Server roles (rule 298): what each detected role needs before
	// the cutover; the failures that would damage it are required.
	if r := in.Roles; r != nil && st.State != replStateCutDone {
		ri := *r
		ri.Spec, ri.Plan, ri.Now = spec, in.Plan, now
		for _, rc := range lrReadiness(ri) {
			add(rc)
		}
	}

	// 5. Network mapping (advisory).
	c = rdyCheck{ID: "network", Title: "Network mapping", Source: "This console's cutover settings", ObservedAt: rdyPlanUpdated(in.Plan)}
	switch {
	case in.NetPlan != nil && in.NetPlan.Network == "keep":
		c.Status, c.Detail = rdyPass, "The cutover plan keeps the server's addresses."
	case in.NetPlan != nil && in.NetPlan.Network == "change" && strings.TrimSpace(in.NetPlan.Address) != "":
		c.Status, c.Detail = rdyPass, "The cutover plan gives the new server "+in.NetPlan.Address+"."
	case in.NetPlan != nil && in.NetPlan.Network == "later":
		c.Status, c.Detail, c.Fix = rdyWarn, "The cutover plan leaves the network change for later, so clients may not reach the new server straight away.", "Decide the new server's addresses now, or record an exception with who changes them and when."
	case in.Plan != nil && len(in.Plan.Network) > 0:
		c.Status, c.Detail = rdyPass, rdyCount(len(in.Plan.Network), "adapter setting")+" saved for the cutover."
		if in.DNS != nil && in.DNS.Enabled {
			c.Detail += " DNS changes are set up."
		}
	case in.DNS != nil && in.DNS.Enabled:
		c.Status, c.Detail = rdyPass, "DNS changes are set up for the cutover."
	default:
		c.Status, c.Detail, c.Fix = rdyUnknown, "No address or DNS plan is saved for this job, so the new server's network was not reviewed here.", "Set the new server's addresses and DNS in the cutover settings, or record an exception if the network does not change."
	}
	add(c)

	// A drive that stays behind is the person's choice, never a silent one.
	if text := rdyLeftOutText(in.Plan, spec); text != "" && len(rdyLeftOut(in.Plan, spec)) < len(in.Plan.Pairs) {
		behind := rdyCheck{ID: "left-out", Title: "Drives that stay behind", Source: "The paired target's drive plan", ObservedAt: observed, Status: rdyWarn, Detail: text, Fix: "If they should move, choose where they go under Change."}
		if in.Roles != nil {
			behind.Shares = lrShareNames(lrSharesLeft(in.Roles.Facts, lrLeftOut(in.Plan, spec)))
		}
		add(behind)
	}

	// 6. Service plan (advisory). An empty list is not a reviewed decision.
	c = rdyCheck{ID: "services", Title: "Service plan", Source: "The saved job", ObservedAt: observed}
	if names := replServiceNames(spec.StopServices); len(names) > 0 {
		c.Status, c.Detail = rdyPass, "Stops "+strings.Join(names, ", ")+" before the final copy."
	} else if spec.NoStopFor != "" && spec.NoStopFor == in.Agent {
		c.Status, c.Detail = rdyPass, "Reviewed for this source. No services need to stop, except SQL Server, Exchange, DHCP and similar roles that run: the cutover stops those itself."
	} else {
		c.Status, c.Detail, c.Fix = rdyUnknown, "No stop decision is recorded for this source.", "Open Change to choose services or confirm that none need to stop."
	}
	if p := in.Verification.ServicePlan; p != nil {
		if p.Scope != vrStartupScope(spec) {
			c.Status, c.Detail, c.Fix = rdyStale, "The reviewed destination startup plan belongs to different job settings.", "Review Services in Verification for the current job."
		} else {
			c.Detail += " Destination " + map[string]string{"verify": "checks only", "start": "startup and checks"}[p.Mode] + " · " + rdyItoa(len(p.Names)) + " affected, " + rdyItoa(len(p.Skipped)) + " already stopped."
		}
	}
	add(c)

	// 7. Test failover (advisory).
	in.Now = now
	add(vrTestCheck(in, out.Revision))

	// 8. Application validation (advisory).
	add(vrAppCheck(in, out.Revision))

	// 9. Rollback plan (advisory).
	c = rdyCheck{ID: "rollback", Title: "Rollback plan", Source: agentSource, ObservedAt: observed}
	switch {
	case !seeded:
		c.Status, c.Detail, c.Fix = rdyUnknown, "There is no usable recovery point yet.", "Let the first round finish."
	case spec.FilesOnly || (in.Plan != nil && in.Plan.Restart):
		c.Status, c.Detail, c.Fix = rdyWarn, "This server moves onto the target computer itself. Rolling back means starting the old server again, and anything written on the new server after the cutover has to be copied back by hand.", "Record who may decide to roll back and how new writes are handled, as an exception."
	default:
		c.Status, c.Detail, c.Fix = rdyWarn, "The old server's disks are not changed by the cutover, so it can be started again. Anything written on the new server after the cutover is not copied back by itself.", "Record who may decide to roll back and how new writes are handled, as an exception."
	}
	add(c)

	// 10. Operator authorization: given by typing the job's name.
	c = rdyCheck{ID: "authorization", Title: "Operator authorization", Status: rdyPending, Source: "The cutover confirmation", Detail: "Given when you confirm the cutover. It counts only for the settings shown here."}
	if a := in.Approval; a != nil {
		c.ObservedAt = a.At
		if a.Revision == out.Revision {
			c.Status, c.Detail = rdyPass, "Approved for these settings ("+a.Action+")."
		} else {
			c.Detail = "An earlier approval was for different settings and no longer counts. " + c.Detail
		}
		copied := *a
		copied.Current = a.Revision == out.Revision
		out.Approval = &copied
	}
	add(c)

	// Exceptions close advisory checks for this revision only.
	for i := range out.Checks {
		ch := &out.Checks[i]
		if ch.Required || ch.Status == rdyPass || ch.Status == rdyNA || ch.ID == "authorization" {
			continue
		}
		for _, e := range in.Exceptions {
			if e.Agent == in.Agent && e.Job == spec.ID && e.Check == ch.ID && e.Revision == out.Revision && now.Before(e.Expires) {
				copied := e
				ch.Status, ch.Exception, ch.Fix = rdyException, &copied, ""
				ch.ExpiresAt = e.Expires
				break
			}
		}
	}

	for _, ch := range out.Checks {
		if ch.ID == "authorization" {
			continue
		}
		if ch.Required {
			if ch.Status == rdyFail || ch.Status == rdyUnknown || ch.Status == rdyStale {
				out.Blockers++
			}
		} else if ch.Status == rdyUnknown || ch.Status == rdyWarn || ch.Status == rdyStale || ch.Status == rdyFail {
			out.Open++
		}
	}
	switch {
	case st.State == replStateCutDone:
		out.Decision, out.Summary = rdyDone, "This job is cut over."
	case out.Blockers > 0:
		out.Decision, out.Summary = rdyBlocked, "Not ready to cut over: "+rdyCount(out.Blockers, "required check")+" not passed."
	case out.Open > 0:
		out.Decision, out.Summary = rdyReview, "Copy checks passed; "+rdyCount(out.Open, "item")+" to review before the cutover."
		if recovery.Half != "" {
			out.Summary = "The last copy stopped half way; " + rdyCount(out.Open, "item") + " to review before the cutover."
		}
	default:
		out.Decision, out.Summary = rdyReady, "Ready to cut over."
	}
	if st.State != replStateCutDone && st.State != replStateCutover {
		out.Ahead = ahEvaluate(in, now)
	}
	return out
}

// rdySeeded reads the initial-copy milestone: block disks from the job,
// drives from the bound live target plan (every chosen drive must have
// finished a clean copy).
func rdySeeded(in rdyInput) (bool, int, int, int) {
	st := in.View.Status
	base := !rdyZero(st.InitialCopyAt) || (st.Rounds > 0 && !rdyZero(st.RecoveryPoint))
	if in.Plan == nil {
		return base, 0, 0, 0
	}
	total, done, errs := 0, 0, 0
	for _, p := range in.Plan.Pairs {
		if strings.TrimSpace(p.Dest) == "" {
			continue
		}
		total++
		if !rdyZero(p.LastOK) {
			done++
		}
		if p.State == "failed" || strings.TrimSpace(p.Error) != "" {
			errs++
		}
	}
	if total == 0 {
		return base, 0, 0, errs
	}
	drives := done == total
	if in.View.Spec.FilesOnly {
		return drives, total, done, errs
	}
	return base && drives, total, done, errs
}

func rdyDrivesText(n int) string {
	if n == 1 {
		return "1 disk or drive"
	}
	return rdyItoa(n) + " disks or drives"
}

func rdyDiskErrors(st replJobStatus) int {
	n := 0
	for _, d := range st.Disks {
		if strings.TrimSpace(d.Error) != "" {
			n++
		}
	}
	return n
}

// rdyTargetError is a disk error that points at the target's storage.
func rdyTargetError(st replJobStatus) string {
	texts := []string{st.LastError}
	for _, d := range st.Disks {
		texts = append(texts, d.Error)
	}
	for _, t := range texts {
		low := strings.ToLower(t)
		if strings.Contains(low, "almost full") || strings.Contains(low, "not enough space") || strings.Contains(low, "too small") || strings.Contains(low, "different disk") {
			return strings.TrimSuffix(strings.TrimSpace(t), ".")
		}
	}
	return ""
}

// rdyPlanDiskCarries is true for the system drive of a plan whose Windows
// drive comes over as a virtual disk ("vhdx"): it has no file destination,
// the job's block copy of its disk carries it, and the job's own disk
// status proves that copy. A server with only that drive (a domain
// controller, NEWDC1 in the 2026-12-21 lab) has no other pair to confirm.
func rdyPlanDiskCarries(p *vsPlan, pair vsPair, spec replJobSpec) bool {
	return p != nil && pair.System && p.SystemMethod == "vhdx" && !spec.FilesOnly && len(spec.Disks) > 0
}

// rdyLeftOut are the drives set to "Not copied": nothing of them reaches the
// new server, and choosing it clears what was copied before (rule 741).
func rdyLeftOut(p *vsPlan, spec replJobSpec) []string {
	if p == nil {
		return nil
	}
	var out []string
	for _, pr := range p.Pairs {
		if strings.TrimSpace(pr.Dest) != "" || rdyPlanDiskCarries(p, pr, spec) {
			continue
		}
		// A job with disks may send this drive's whole disk.
		if spec.FilesOnly || len(spec.Disks) == 0 || pr.LeftOut {
			out = append(out, strings.ToUpper(strings.TrimSuffix(pr.Letter, ":"))+":")
		}
	}
	return out
}

// rdyLeftOutText says what that means, or "" when every drive goes somewhere.
func rdyLeftOutText(p *vsPlan, spec replJobSpec) string {
	out := rdyLeftOut(p, spec)
	if len(out) == 0 {
		return ""
	}
	is, its := "is", "its"
	if len(out) > 1 {
		is, its = "are", "their"
	}
	text := strings.Join(out, ", ") + " " + is + " set to Not copied, so " + its + " files stay on the old server."
	if !spec.FilesOnly && len(spec.Disks) > 0 {
		text = strings.TrimSuffix(text, ".") + ", unless this job sends " + its + " whole disk."
	}
	return text
}

func rdyPlanMissingDest(p *vsPlan) int {
	if p == nil {
		return 0
	}
	n := 0
	for _, pr := range p.Pairs {
		if strings.TrimSpace(pr.Dest) == "" && pr.State != "" {
			n++
		}
	}
	return n
}

func rdyPlanUpdated(p *vsPlan) time.Time {
	if p == nil {
		return time.Time{}
	}
	return p.Updated.UTC()
}

func rdyOr(s, d string) string {
	if s = strings.TrimSuffix(strings.TrimSpace(s), "."); s != "" {
		return s
	}
	return d
}

func rdyItoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

func rdyCount(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return rdyItoa(n) + " " + word + "s"
}

// rdyPartRound reports a job whose last disk round did not finish, so its
// disks hold parts of two rounds.
func rdyPartRound(v replJobView) bool {
	return v.RecoveryTracking && !v.Spec.FilesOnly && !v.Status.Consistent
}

// rdyGate is the console's cutover gate: a blocked decision, or approval of
// a revision the page no longer shows, refuses the cutover.
func rdyGate(res rdyResult, reviewed string) error {
	if res.Decision == rdyDone {
		return errors.New("the job has been cut over")
	}
	if res.Decision == rdyBlocked {
		names := []string{}
		for _, c := range res.Checks {
			if c.ID == "latest-sync" && c.Status == rdyFail && strings.HasPrefix(c.Fix, "End the test") {
				return errors.New("a test VM runs from the copies. End the test, wait for the next round, then cut over")
			}
			if c.Required && (c.Status == rdyFail || c.Status == rdyUnknown || c.Status == rdyStale) {
				names = append(names, strings.ToLower(c.Title)+" ("+strings.TrimSuffix(c.Detail, ".")+")")
			}
		}
		return errors.New("the cutover is blocked until the required checks pass: " + strings.Join(names, "; ") + ". Open the job's readiness to see what to do")
	}
	if reviewed != "" && reviewed != res.Revision {
		return errors.New("the job's target, drives, services or network changed since you reviewed it; review its readiness again, then confirm")
	}
	return nil
}

// rdyStore keeps exceptions and approvals in Replication\readiness.json
// under the application's data folder. It holds names, reasons and times
// only: no password, key or customer data.
type rdyStore struct {
	mu   sync.Mutex
	path string
	// seen and order are the revisions the page was shown (rule 292).
	seen  map[string]map[string]string
	order []string
}

type rdyFile struct {
	Exceptions []rdyExcept   `json:"exceptions"`
	Approvals  []rdyApproval `json:"approvals"`
}

func (s *rdyStore) load() rdyFile {
	var f rdyFile
	if s == nil || s.path == "" {
		return f
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return f
	}
	_ = json.Unmarshal(raw, &f)
	return f
}

func (s *rdyStore) save(f rdyFile) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// For returns the job's unexpired exceptions and its last approval.
func (s *rdyStore) For(agent, job string, now time.Time) ([]rdyExcept, *rdyApproval) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.load()
	out := []rdyExcept{}
	for _, e := range f.Exceptions {
		if e.Agent == agent && e.Job == job && now.Before(e.Expires) && rdyZero(e.Withdrawn) {
			out = append(out, e)
		}
	}
	var last *rdyApproval
	for i := range f.Approvals {
		a := f.Approvals[i]
		if a.Agent == agent && a.Job == job && (last == nil || a.At.After(last.At)) {
			copied := a
			last = &copied
		}
	}
	return out, last
}

// History returns every exception, expired ones included, and every
// approval recorded for the job, for its closeout report.
func (s *rdyStore) History(agent, job string) ([]rdyExcept, []rdyApproval) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.load()
	ex, ap := []rdyExcept{}, []rdyApproval{}
	for _, e := range f.Exceptions {
		if e.Agent == agent && e.Job == job {
			ex = append(ex, e)
		}
	}
	for _, a := range f.Approvals {
		if a.Agent == agent && a.Job == job {
			ap = append(ap, a)
		}
	}
	return ex, ap
}

// AddException records an exception for an advisory check of the current
// revision. Required checks cannot be excepted.
func (s *rdyStore) AddException(res rdyResult, check, owner, reason string, days int, now time.Time) (rdyExcept, error) {
	owner, reason = strings.TrimSpace(owner), strings.TrimSpace(reason)
	var target *rdyCheck
	for i := range res.Checks {
		if res.Checks[i].ID == check {
			target = &res.Checks[i]
		}
	}
	switch {
	case target == nil:
		return rdyExcept{}, errors.New("there is no such check")
	case target.Required:
		return rdyExcept{}, errors.New("a required check cannot be excepted; fix it instead")
	case target.ID == "authorization":
		return rdyExcept{}, errors.New("the authorization is given by the cutover confirmation")
	case owner == "" || len(owner) > 120:
		return rdyExcept{}, errors.New("give the name of the person who owns this exception")
	case len(reason) < 8 || len(reason) > 1000:
		return rdyExcept{}, errors.New("give a reason of 8 to 1000 characters")
	case days < 1 || time.Duration(days)*24*time.Hour > rdyExceptionMax:
		return rdyExcept{}, errors.New("an exception lasts 1 to 7 days")
	}
	e := rdyExcept{Agent: res.Agent, Job: res.Job, Check: check, Revision: res.Revision, Owner: owner, Reason: reason, Created: now.UTC(), Expires: now.UTC().Add(time.Duration(days) * 24 * time.Hour)}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.load()
	kept := []rdyExcept{}
	for _, old := range f.Exceptions {
		if now.Sub(old.Expires) > rdyExceptionKeep {
			continue
		}
		if old.Agent == e.Agent && old.Job == e.Job && old.Check == e.Check && rdyZero(old.Withdrawn) && now.Before(old.Expires) {
			old.Withdrawn = now.UTC()
		}
		kept = append(kept, old)
	}
	f.Exceptions = append(kept, e)
	if len(f.Exceptions) > 500 {
		f.Exceptions = f.Exceptions[len(f.Exceptions)-500:]
	}
	return e, s.save(f)
}

// RemoveException withdraws the job's exception for one check.
func (s *rdyStore) RemoveException(agent, job, check string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.load()
	now := time.Now().UTC()
	for i, old := range f.Exceptions {
		if old.Agent == agent && old.Job == job && old.Check == check && rdyZero(old.Withdrawn) && now.Before(old.Expires) {
			f.Exceptions[i].Withdrawn = now
		}
	}
	return s.save(f)
}

// Approve records the operator's typed authorization of a revision. Only
// the last 200 approvals are kept.
func (s *rdyStore) Approve(res rdyResult, action string, now time.Time, forecast ...rdyForecast) error {
	if s == nil {
		return nil
	}
	open := []string{}
	for _, c := range res.Checks {
		if !c.Required && (c.Status == rdyUnknown || c.Status == rdyWarn || c.Status == rdyStale) {
			open = append(open, c.ID)
		}
	}
	a := rdyApproval{Agent: res.Agent, Job: res.Job, Revision: res.Revision, Action: action, Decision: res.Decision, Open: open, At: now.UTC()}
	if len(forecast) > 0 && forecast[0].Seconds > 0 {
		f := forecast[0]
		a.Forecast = &f
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.load()
	f.Approvals = append(f.Approvals, a)
	if len(f.Approvals) > 200 {
		f.Approvals = f.Approvals[len(f.Approvals)-200:]
	}
	return s.save(f)
}

// rdyRevisionParts fingerprints each group of what the revision rests on,
// so a refused cutover can say what changed since the page was read (rule
// 292). It is only compared with itself, never with rdyRevision.
func rdyRevisionParts(in rdyInput) map[string]string {
	spec := in.View.Spec
	h := func(v ...any) string { return vrHash(v) }
	parts := map[string]string{}
	var also []string
	for _, e := range spec.Also {
		also = append(also, strings.ToLower(e.Receiver.Address+"|"+e.Receiver.Thumbprint))
	}
	sort.Strings(also)
	next := ""
	if spec.Receiver.Then != nil {
		next = strings.ToLower(spec.Receiver.Then.Address + "|" + spec.Receiver.Then.Thumbprint)
	}
	parts["target"] = h(strings.ToLower(spec.Receiver.Address), strings.ToLower(spec.Receiver.Thumbprint), also, next, spec.AllowLive, spec.FilesOnly)
	var disks []string
	for _, d := range spec.Disks {
		disks = append(disks, d.Source+"|"+d.Target+"|"+d.Serial+"|"+d.TargetDevice+"|"+rdyItoa(int(d.Size>>20)))
	}
	sort.Strings(disks)
	parts["disks"] = h(disks)
	var stops []string
	for _, s := range replServiceNames(spec.StopServices) {
		stops = append(stops, strings.ToLower(s))
	}
	sort.Strings(stops)
	parts["services"] = h(stops, spec.NoStopFor, in.Verification.ServicePlan)
	parts["options"] = h(spec.ShutdownAfterCutover, spec.FullReadAtCutover)
	if v := in.Verification; v.AppEpoch != 0 || len(v.Apps) > 0 || v.RTO > 0 {
		parts["apps"] = h(v.Apps, v.AppEpoch, v.RTO)
	}
	if p := in.Plan; p != nil {
		var pairs []string
		for _, pr := range p.Pairs {
			pairs = append(pairs, strings.ToUpper(pr.Letter)+"|"+strings.ToLower(pr.Dest))
		}
		sort.Strings(pairs)
		parts["drives"] = h(pairs, p.SystemMethod)
		parts["network"] = h(p.Network)
		parts["options"] = h(spec.ShutdownAfterCutover, spec.FullReadAtCutover, p.Shutdown, p.Restart)
	}
	if n := in.NetPlan; n != nil {
		parts["network"] = h(parts["network"], n.Network, strings.ToLower(n.Address), strings.ToLower(n.Target))
	}
	if d := in.DNS; d != nil && d.Enabled {
		parts["dns"] = h(strings.ToLower(strings.Join([]string{d.Server, d.Zone, d.HostName, d.OldAddress, d.NewAddress}, "|")))
	}
	return parts
}

// rdyPartNames are the plain names of rdyRevisionParts, in the order they
// are listed.
var rdyPartNames = []struct{ Key, Name string }{
	{"target", "the target"}, {"disks", "the disks"}, {"drives", "the drives"},
	{"services", "the services to stop"}, {"network", "the network plan"},
	{"dns", "the DNS change"}, {"options", "the shutdown and restart choices"},
	{"apps", "the application checks"},
}

// rdyChanged names what differs between two sets of parts; nil when the
// earlier set is unknown.
func rdyChanged(before, after map[string]string) []string {
	if before == nil {
		return nil
	}
	var out []string
	for _, p := range rdyPartNames {
		if before[p.Key] != after[p.Key] {
			out = append(out, p.Name)
		}
	}
	return out
}

// rdyChosen is the shutdown and restart choice a person confirmed together
// with the cutover (rule 488). The page saves it on the target right before
// it asks for the cutover, so the readiness it had shown is older.
type rdyChosen struct {
	Shutdown bool `json:"shutdown"`
	Restart  bool `json:"restart"`
}

// rdyOnlyChosen: nothing but that choice changed since the review, and the
// plan holds what was confirmed.
func rdyOnlyChosen(before, after map[string]string, plan *vsPlan, chosen *rdyChosen) bool {
	if before == nil || plan == nil || chosen == nil || plan.Shutdown != chosen.Shutdown || plan.Restart != chosen.Restart {
		return false
	}
	for key := range before {
		if key != "options" && before[key] != after[key] {
			return false
		}
	}
	for key := range after {
		if key != "options" && before[key] != after[key] {
			return false
		}
	}
	return before["options"] != after["options"]
}

// rdyGateError is a refused cutover with the readiness read again just now
// (rule 292), so the page shows the current checks instead of a bare
// refusal.
type rdyGateError struct {
	Message string
	Result  rdyResult
	Changed []string
}

func (e *rdyGateError) Error() string { return e.Message }

// rdyRereadWorth: a blocked decision that a fresh read may clear (evidence
// that is stale or unknown, a swap check that may have been fixed, or a
// failed copy that may run or have finished since).
func rdyRereadWorth(res rdyResult) bool {
	for _, c := range res.Checks {
		if !c.Required || c.ID == "authorization" {
			continue
		}
		if c.Status == rdyStale || c.Status == rdyUnknown || (c.ID == "swap" || c.ID == "latest-sync" || c.ID == "destination") && c.Status == rdyFail {
			return true
		}
	}
	return false
}

// rdySentence makes a reason a sentence of its own.
func rdySentence(text string) string {
	text = strings.TrimSuffix(strings.TrimSpace(text), ".")
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// rdyRefusal words a refusal after the readiness was read again.
func rdyRefusal(err error, res rdyResult, reviewed string, changed []string) *rdyGateError {
	e := &rdyGateError{Result: res, Changed: changed}
	switch {
	case res.Decision != rdyBlocked && reviewed != "" && reviewed != res.Revision:
		what := "the job's settings"
		if len(changed) > 0 {
			what = rdyJoin(changed)
		}
		e.Message = "the readiness was read again just now: " + what + " changed since you reviewed it. Check the readiness shown now, then choose Cut over again"
	default:
		e.Message = strings.TrimSuffix(err.Error(), ".") + " (read again just now)"
	}
	return e
}

func rdyJoin(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}

// remember keeps the parts of revisions the page was shown (in memory,
// the newest 256), so a refusal can name what changed.
func (s *rdyStore) remember(revision string, parts map[string]string) {
	if s == nil || revision == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]map[string]string{}
	}
	if _, ok := s.seen[revision]; !ok {
		s.order = append(s.order, revision)
	}
	s.seen[revision] = parts
	for len(s.order) > 256 {
		delete(s.seen, s.order[0])
		s.order = s.order[1:]
	}
}

func (s *rdyStore) partsOf(revision string) map[string]string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[revision]
}

// rdyHeldText says why the target keeps the copies as they are.
func rdyHeldText(st replJobStatus) string {
	return replHeldMessage(errors.New(st.LastError))
}

// rdyHeldFix names what releases the copies; the message of a move that was
// prepared or made already says it.
func rdyHeldFix(st replJobStatus) string {
	if strings.Contains(st.LastError, bhHoldReason) || strings.Contains(st.LastError, "the production VM ") {
		return "Roll back the move, then wait for the next round."
	}
	return "End the test, then wait for the next round."
}
