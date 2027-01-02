package main

// All servers (Migration and replication): one list of every server and VM
// this console knows about, whatever moves it: agent replication jobs,
// Migration plans, Move VMs copies, agents with no job yet and VMs of the
// open inventory that nothing moves. Each row gets one state from a fixed
// set so the tiles and filters mean the same thing for every method, and
// says which bulk actions it accepts. Bulk actions run one server after
// another through each method's own rules (asRunner); nothing here changes
// a source or target by itself.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Row states, the same for every method.
// asArrivingRate is the slowest speed that counts as files arriving while the
// agent gives no answer. The speed is how fast the new server's drive fills,
// and Windows alone adds a few hundred bytes a second to it (rule 558).
const asArrivingRate = 16 << 10

const (
	asNotConfigured = "notconfigured" // in the inventory, nothing moves it
	asAgent         = "agent"         // agent installed, no job yet
	asUnreachable   = "unreachable"   // the agent does not answer
	asChecking      = "checking"      // the agent was not asked yet since the application started
	asSeeding       = "seeding"       // the first full copy is not finished
	asAtCutover     = "atcutover"     // copied only at its cutover, while shut down
	asInSync        = "insync"        // a whole copy exists and is current
	asSyncing       = "syncing"       // a whole copy exists and a round is bringing it up to date
	asBehind        = "behind"        // a whole copy exists but is older than its limit
	asPaused        = "paused"
	asTesting       = "testing" // a test VM runs from the copies
	asCuttingOver   = "cuttingover"
	asCutOver       = "cutover"
	asRolledBack    = "rolledback" // the cutover was rolled back; the old machine runs again
	asFailed        = "failed"
	asRunning       = "running"  // a one-off task (conversion, restore, file shares) runs
	asFinished      = "finished" // a one-off task finished
)

// Methods.
const (
	asKindJob   = "job"   // agent replication job (Replicate servers)
	asKindAgent = "agent" // agent with no job
	asKindPlan  = "plan"  // VM in a Migration plan
	asKindMove  = "move"  // VM copied by Move VMs
	asKindVM    = "vm"    // inventory VM nothing moves yet
	asKindTask  = "task"  // a one-off task of this computer (conversion, restore, file shares)
)

// Bulk actions.
const (
	asActInstall   = "install"
	asActCreateJob = "createjob"
	asActSync      = "sync"
	asActPause     = "pause"
	asActResume    = "resume"
	asActTest      = "test"
	asActEndTest   = "endtest"
	asActWave      = "wave"
	asActCutover   = "cutover"
	asActCancelCut = "cancelcutover"
	// asActResumeCut resumes one plan VM whose scheduled cutover is overdue
	// (paused) so it cuts over now; the rest of its plan stays as it is.
	asActResumeCut = "resumecutover"
	// asActOldVM disconnects and renames the old VM of a live server job cut
	// over before the update, as its plan says (rule 409).
	asActOldVM = "oldvm"
)

var asStateText = map[string]string{
	asNotConfigured: "Not configured",
	asAgent:         "Agent installed, no job",
	asUnreachable:   "Agent not answering",
	asChecking:      "Checking the agent",
	asSeeding:       "Initial copy",
	asAtCutover:     "Copies at cutover",
	asInSync:        "In sync",
	asSyncing:       "Syncing",
	asBehind:        "Behind",
	asPaused:        "Paused",
	asTesting:       "Testing",
	asCuttingOver:   "Cutting over",
	asCutOver:       "Cut over",
	asRolledBack:    "Rolled back",
	asFailed:        "Failed",
	asRunning:       "Running",
	asFinished:      "Finished",
}

var asMethodText = map[string]string{
	asKindJob:   "Agent replication",
	asKindAgent: "Agent replication",
	asKindPlan:  "Migration plan",
	asKindMove:  "Move VMs",
	asKindVM:    "Not configured",
}

type asRow struct {
	// NoResult marks a row of a run that has only looked so far. It never
	// replaces what a plan kept (rule 555).
	NoResult      bool             `json:"-"`
	SourceSupport *mcSourceSupport `json:"sourceSupport,omitempty"`
	Key           string           `json:"key"`
	Kind          string           `json:"kind"`
	Method        string           `json:"method"`
	Name          string           `json:"name"`
	Detail        string           `json:"detail,omitempty"`
	// DiskPick is what New migration chose for a disk conversion that has
	// not run yet; the Convert page fills its fields from it.
	DiskPick *planDiskPick `json:"diskPick,omitempty"`
	// Roles are the server's SQL Server and domain controller roles
	// (rcRolesFor: set by hand, found by the SQL Server and DC check, else
	// its name), shown beside its name; RoleWhy says how they were found.
	Roles   []string `json:"roles,omitempty"`
	RoleWhy string   `json:"roleWhy,omitempty"`
	// Found are the server roles shown beside the name (vmRoleBadges).
	Found []vmRoleHit `json:"found,omitempty"`
	// Source is a plan VM's platform (mbVM.Source; empty is VMware).
	Source    string `json:"source,omitempty"`
	State     string `json:"state"`
	StateText string `json:"stateText"`
	// Reason says why the row is in its state and what to do next.
	Reason string `json:"reason,omitempty"`
	// Leftover is a VM an earlier cutover left under a plan VM's new name
	// (movebatch_leftover.go); the row offers Clean up and cut over again.
	Leftover *mbLeftover `json:"leftover,omitempty"`
	// Down is a stopped cutover that may have left the server off.
	Down *mbDown `json:"down,omitempty"`
	// History is the key of a one-off task's record in History, when it has
	// one: the row's own key is the same for every run (rule 548).
	History string `json:"history,omitempty"`
	// Check says in a few words what a finished task left to check.
	Check string `json:"check,omitempty"`
	// Placement is a plan VM's last reading of where it can start, sent
	// when a cutover stopped because no Hyper-V host had room
	// (movebatch_place.go); the row offers Start on <node> instead.
	Placement *mbPlacement `json:"placement,omitempty"`
	// Rebalance is a Make room run on that VM (movebatch_rebalance.go).
	Rebalance *mbRebalanceRun `json:"rebalance,omitempty"`
	// Plan name, for the Start on confirmation.
	PlanName string `json:"planName,omitempty"`
	// Failover is an agent job's failover monitoring when it needs to be
	// seen (rmView.Short: server down, failing over, failed over), with
	// FailoverWhy the whole sentence.
	Failover    string `json:"failover,omitempty"`
	FailoverWhy string `json:"failoverWhy,omitempty"`
	// Live is a plan VM's running round with its phase (shutdown,
	// snapshot, copy, verify, create), and Seeded whether a whole copy
	// exists, so the row says the same step as the plan's own row.
	Live *mbLiveView `json:"live,omitempty"`
	// DiagStep is Diagnose start problem's running step (movebatch_diagnose.go),
	// shown in the row like any other running step.
	DiagStep string `json:"diagStep,omitempty"`
	Seeded   bool   `json:"seeded,omitempty"`
	// RolledBack is a plan VM's rollback while it is held (rule 128): what
	// was rolled back and the step running now (deleting the new VM,
	// checking the copies) with its progress.
	RolledBack *mbRollback `json:"rolledBack,omitempty"`
	// Percent is the running copy's progress, -1 when nothing runs.
	Percent int `json:"percent"`
	// BytesRead lets the page measure speed when BytesPerSecond is 0.
	BytesRead      int64 `json:"bytesRead,omitempty"`
	BytesPerSecond int64 `json:"bytesPerSecond,omitempty"`
	SecondsLeft    int64 `json:"secondsLeft,omitempty"`
	// Phase is "verify" while the progress shown is a read-back of the new
	// copies (a cutover's verify, or Verify copy), not a copy; BytesTotal
	// is then the size being checked.
	Phase      string `json:"phase,omitempty"`
	BytesTotal int64  `json:"bytesTotal,omitempty"`
	// JobStatus is a replication job's own status (rounds, recovery point,
	// each disk's progress and error), so the details pane shows the same
	// figures as the job's own view in Replicate servers. It never holds a
	// pairing code: the code is in the job's spec, which is not sent here.
	JobStatus *replJobStatus `json:"jobStatus,omitempty"`
	JobIdle   int64          `json:"jobIdle,omitempty"`
	LastSync  time.Time      `json:"lastSync,omitempty"`
	NextSync  time.Time      `json:"nextSync,omitempty"`
	// LastRound says how a plan VM's last round read its disks (the
	// method, what change tracking reported, and why it read more).
	LastRound *asLastRound `json:"lastRound,omitempty"`
	// LagSeconds is the age of the newest whole copy (-1 when none).
	LagSeconds int64         `json:"lagSeconds"`
	Recovery   *replRecovery `json:"recovery,omitempty"`
	LimitMins  int           `json:"limitMinutes,omitempty"`
	Overdue    bool          `json:"overdue,omitempty"` // the last whole copy is older than its limit
	Paused     bool          `json:"paused,omitempty"`  // a plan's VM: it or its plan is paused
	Wave       int           `json:"wave"`
	CutoverAt  time.Time     `json:"cutoverAt,omitempty"`
	Readiness  *asReadiness  `json:"readiness,omitempty"`
	// CutOver is when a plan VM was cut over (zero until then), shown in
	// the Cutover column as Migration plans shows it.
	CutOver time.Time `json:"cutOver,omitempty"`
	// CutoverBlocked says why a cutover whose time has passed has not
	// started (a paused plan or VM, a lost connection).
	CutoverBlocked string `json:"cutoverBlocked,omitempty"`
	// CutoverMissed says why a scheduled cutover was not started, or
	// stopped (rules 399 and 408).
	CutoverMissed string `json:"cutoverMissed,omitempty"`
	// RestartReady: its cutover prepared the target server and left the
	// restart to a person (rule 478).
	RestartReady bool `json:"restartReady,omitempty"`
	// StillOn: the old server should have shut down after its cutover and
	// did not (rule 686).
	StillOn bool `json:"stillOn,omitempty"`
	// BackOn: it had gone off and was turned on again (rule 698).
	BackOn bool `json:"backOn,omitempty"`
	// OldVM is the old VMware VM that waits for a person, and OldVMFix what
	// the press does (rule 409).
	OldVM    string `json:"oldVM,omitempty"`
	OldVMFix string `json:"oldVMFix,omitempty"`
	// Attention is what a plan VM's last copy round left on its source VM
	// to clean up (mbVM.Attention).
	Attention string `json:"attention,omitempty"`
	// PasswordFor is the account whose password a job's drive copies need
	// again after a restart (rule 377). It never holds the password.
	PasswordFor string `json:"passwordFor,omitempty"`
	// CopiesEnded: the job replicates, but its drives had their last copy
	// and nothing copies them until a person starts them again (rule 377).
	CopiesEnded bool `json:"copiesEnded,omitempty"`
	// Host is the name or address an agent would be installed on.
	Host    string   `json:"host,omitempty"`
	OS      string   `json:"os,omitempty"`
	Agent   string   `json:"agent,omitempty"`
	Job     string   `json:"job,omitempty"`
	Plan    string   `json:"plan,omitempty"`
	VM      string   `json:"vm,omitempty"`
	Actions []string `json:"actions"`
	// Tested is true once a test VM of this VM or job was ended.
	Tested bool `json:"tested,omitempty"`
	// Consoles are the VMs of this row whose console can be opened in the
	// application (rule 68): the source VM, and the new or test Hyper-V VM.
	Consoles []asConsole `json:"consoles,omitempty"`
	// Customer is the row's customer or site (customers.go): its plan's,
	// its agent's or its Discovery server's label. CustomerTag names the
	// owner that label belongs to, so the page can change it.
	Customer    string `json:"customer,omitempty"`
	CustomerTag string `json:"customerTag,omitempty"`
	// UsableAt is the newest whole, consistent copy that a test or cutover
	// can start from; EarlierPoints counts the older points kept beside it.
	UsableAt      time.Time `json:"usableAt,omitempty"`
	EarlierPoints int       `json:"earlierPoints,omitempty"`
	// NoWholeCopy: a sync stopped after it had written into the copies and
	// no earlier point is left, so nothing can start from them now.
	NoWholeCopy bool `json:"noWholeCopy,omitempty"`
	// Group is the plan the row belongs to (a migration plan's VMs, or an
	// agent job added to a migration or replication plan, plangroups.go);
	// GroupName is its name. Empty for rows in no plan.
	Group     string `json:"group,omitempty"`
	GroupName string `json:"groupName,omitempty"`
	// JobName is the job's own name when its server has several jobs, so
	// their rows can be told apart (rule 684).
	JobName string `json:"jobName,omitempty"`
}

type asSummary struct {
	Total     int            `json:"total"`
	States    map[string]int `json:"states"`
	Scheduled int            `json:"scheduled"`
	Methods   map[string]int `json:"methods"`
	// Customers is each customer's count and worst state (none when no row
	// has a customer).
	Customers []asCustomerSummary `json:"customers,omitempty"`
	// Plans is every plan with its rows' count and worst state, in the
	// order the Plans list groups them.
	Plans []asPlanGroup `json:"plans"`
}

// asInput is everything the list is built from.
type asInput struct {
	// Cuts are the cutover records of this computer and the paired targets.
	Cuts      []*lcView
	Agents    []replAgentRow
	Plans     []mbPlanView
	Transfers []vmTransfer
	Inventory *vmInventory
	// Waves are the console's waves for agent jobs (agent|job) and the
	// inventory plan's waves for VMs (VM ID).
	JobWaves map[string]int
	VMWaves  map[string]int
	// Testing lists replication job IDs with a test VM running here.
	Testing map[string]bool
	// Tasks are this computer's one-off tasks, already as rows (kind task,
	// with Method set).
	Tasks []asRow
	// Customers are the customer and site labels (customers.go).
	Customers customerTags
	// Groups is which plan each agent job joined (plangroups.go).
	Groups planGroupFile
	// Monitors are the jobs' failover monitoring (repl_monitor.go), keyed
	// agent|job.
	Monitors map[string]rmView
	// VolSync is this computer's local drive-copy plan (volsync.go), so
	// FilesOnly and hybrid live-target jobs reflect each drive's real copy
	// state rather than the agent's 0-disk heartbeat.
	VolSync  *vsPlan
	VolSyncs []*vsPlan
	// Readiness is each agent job's shared cutover readiness
	// (readiness.go), keyed agent/job.
	Readiness map[string]rdyResult
	// Moved are the inventory VMs with a cutover on record that was not
	// rolled back, by asMovedKey (rule 611).
	Moved map[string]rbRecord
	Now   time.Time
}

// asReadiness is the part of a job's shared readiness its row shows, so
// the list, the job's page and bulk Cut over say the same (rule 260).
type asReadiness struct {
	Decision string `json:"decision"`
	Summary  string `json:"summary"`
	Fix      string `json:"fix,omitempty"`
	Blockers int    `json:"blockers"`
	Open     int    `json:"open"`
}

// asTaskRow is a one-off task of this computer: running, or finished or
// failed within the last 12 hours (older ones are left out).
func asTaskRow(key, method, name, detail string, running, failed, stopped bool, message string, percent int, bytesRead int64, ended, now time.Time) (asRow, bool) {
	if !running && (ended.IsZero() || now.Sub(ended) > 12*time.Hour) {
		return asRow{}, false
	}
	row := asRow{Key: asKey(asKindTask, key), Kind: asKindTask, Method: method, Name: name, Detail: detail, Reason: message, Percent: -1, LagSeconds: -1, Actions: []string{}, LastSync: ended}
	switch {
	case running:
		row.State, row.Percent, row.BytesRead = asRunning, percent, bytesRead
		if row.Percent < 0 {
			row.Percent = 0
		}
	case failed:
		row.State = asFailed
	case stopped:
		// Someone pressed Stop, so there is nothing to fix.
		row.State = asPaused
	default:
		row.State = asFinished
	}
	row.StateText = asStateText[row.State]
	if stopped && !running && !failed {
		row.StateText = "Stopped"
	}
	return row, true
}

// asMoveRestore is how the restore of a live server move ended.
type asMoveRestore struct {
	Status  string
	Message string
	Ended   time.Time
}

// asServerMoveRow is the row of a live server move. The restore on the new
// server is the last part of the move, so it shows here and never as a row of
// its own, which took over the plan that used Restore last (rule 545). A
// package that was only read and copied isn't finished yet.
func asServerMoveRow(name, to string, busy, failed bool, message string, readAt time.Time, restoring bool, restored asMoveRestore, now time.Time) (asRow, bool) {
	ended := readAt
	if ended.IsZero() && !busy {
		ended = now
	}
	done, stopped := false, false
	switch {
	case busy || failed:
	case restoring:
		busy, message = true, restored.Message
	case !restored.Ended.IsZero():
		ended, message, done = restored.Ended, restored.Message, true
		failed, stopped = restored.Status == "failed", restored.Status == "canceled"
	}
	row, ok := asTaskRow("servermove", "Move a server live", name, "To "+to, busy, failed, stopped, message, -1, 0, ended, now)
	if ok && !busy && !failed && !done {
		row.State, row.StateText = asPaused, "Ready to restore"
	}
	return row, ok
}

func asKey(kind string, parts ...string) string { return kind + ":" + strings.Join(parts, "|") }

func asSeeded(status replJobStatus) bool {
	return !status.InitialCopyAt.IsZero() || (status.Rounds > 0 && !status.RecoveryPoint.IsZero())
}

func asHostOf(address string) string {
	host := strings.TrimSpace(address)
	if index := strings.LastIndex(host, ":"); index > 0 && !strings.HasSuffix(host, "]") {
		host = host[:index]
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

func asShortName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if net.ParseIP(name) != nil {
		// An address has no short name: "10.0.0.5" is not "10".
		return name
	}
	if index := strings.Index(name, "."); index > 0 {
		name = name[:index]
	}
	return name
}

type asDriveSummary struct {
	half             string // what a stopped copy left half written (rule 669)
	halfRunning      bool
	count            int
	used             int64
	copied           int64
	rate             int64
	pct              int
	runningCount     int
	waitingCount     int
	failedCount      int
	inUseDriveCount  int
	issueCount       int
	fullCount        int
	snapMissedCount  int
	snapRunningCount int
	snapRunningFile  int
	snapRunningFiles int
	snapRunningName  string
	finalRunning     bool
	failedFilesTotal int64
	seeded           bool
	oldestPass       time.Time
	latestPass       time.Time
	firstError       string
}

func asVolSyncForJobList(local *vsPlan, remote []*vsPlan, agent replAgentRow, job replJobView, allAgents []replAgentRow) *vsPlan {
	if matched := asVolSyncForJob(local, agent, job, allAgents); matched != nil {
		return matched
	}
	for _, p := range remote {
		if matched := asVolSyncForJob(p, agent, job, allAgents); matched != nil {
			return matched
		}
	}
	return nil
}

func asVolSyncForJob(plan *vsPlan, agent replAgentRow, job replJobView, allAgents []replAgentRow) *vsPlan {
	if plan == nil || agent.ID == "" || job.Spec.ID == "" {
		return nil
	}
	if plan.Job != "" && plan.Job == job.Spec.ID && (plan.Agent == "" || plan.Agent == agent.ID) {
		return plan
	}
	if len(plan.Pairs) == 0 {
		return nil
	}
	if plan.Agent != "" && plan.Job != "" {
		for _, a := range allAgents {
			if a.ID != plan.Agent {
				continue
			}
			for _, j := range a.Live.Jobs {
				if j.Spec.ID == plan.Job {
					return nil
				}
			}
		}
	}
	src := strings.TrimSpace(plan.Source)
	if src == "" {
		return nil
	}
	matched := false
	for _, candidate := range []string{agent.Name, asHostOf(agent.Address), agent.Live.Computer} {
		if candidate != "" && ffSameServer(src, candidate) {
			matched = true
			break
		}
	}
	if !matched {
		return nil
	}
	if plan.Job != job.Spec.ID && len(agent.Live.Jobs) != 1 {
		return nil
	}
	return plan
}

func asPairFileErrorAllInUse(p vsPair) bool {
	if len(p.FailedDetails) > 0 {
		for _, d := range p.FailedDetails {
			code := strings.TrimSpace(d.Code)
			if code != "32" && code != "33" {
				return false
			}
		}
		return true
	}
	if len(p.FailedFiles) > 0 {
		for _, f := range p.FailedFiles {
			low := strings.ToLower(strings.TrimSpace(f))
			if !strings.HasSuffix(low, "(error 32)") && !strings.HasSuffix(low, "(error 33)") {
				return false
			}
		}
		return true
	}
	return false
}

func asVolSyncSummary(plan *vsPlan, now time.Time) asDriveSummary {
	var out asDriveSummary
	if plan == nil {
		return out
	}
	allClean := true
	for _, p := range plan.Pairs {
		if strings.TrimSpace(p.Dest) == "" {
			continue
		}
		out.count++
		u := p.SourceBytes
		if u <= 0 {
			u = p.UsedBytes
		}
		if u < 0 {
			u = 0
		}
		there := p.DestUsed
		if there < 0 {
			there = 0
		}
		if u > 0 && there > u {
			there = u
		}
		live := p.State == "running" || (p.State != "failed" && p.Rate > 1<<20 && !p.SampledAt.IsZero() && now.Sub(p.SampledAt) < 2*time.Minute)
		failNum := p.Failed
		if int64(len(p.FailedDetails)) > failNum {
			failNum = int64(len(p.FailedDetails))
		}
		if int64(len(p.FailedFiles)) > failNum {
			failNum = int64(len(p.FailedFiles))
		}
		inUseOnly := failNum > 0 && asPairFileErrorAllInUse(p) && !p.SnapMissed && !p.Full && p.Error == "" && p.SnapError == "" && p.State != "failed"
		isFull := !live && p.State == "waiting" && p.Full
		isHardFailed := !live && (p.State == "failed" || isFull || p.SnapMissed || (failNum > 0 && !inUseOnly))
		isInUsePending := !live && !isHardFailed && failNum > 0
		cleanDone := p.FinalOK || (p.State == "done" && !isHardFailed && !isInUsePending)
		okAt := p.LastOK
		if okAt.IsZero() && cleanDone {
			okAt = p.LastPass
		}
		hasClean := cleanDone || (live && !p.LastOK.IsZero() && failNum == 0 && !p.SnapMissed)
		hasVerified := !isHardFailed && !isInUsePending && (cleanDone || !p.LastOK.IsZero())
		out.used += u
		if hasVerified {
			verified := p.SyncedBytes
			if verified <= 0 {
				verified = u
			}
			if u > 0 && verified > u {
				verified = u
			}
			out.copied += verified
		} else {
			out.copied += there
		}
		if !p.LastPass.IsZero() && p.LastPass.After(out.latestPass) {
			out.latestPass = p.LastPass
		}
		if !okAt.IsZero() && okAt.After(out.latestPass) {
			out.latestPass = okAt
		}
		if live {
			out.runningCount++
			if p.State == "running" && p.Half != nil && p.Half.At.Before(p.StartedAt) {
				out.halfRunning = true
			}
			if p.Rate > 0 {
				out.rate += p.Rate
			}
			if p.Step == "final copy" {
				out.finalRunning = true
			}
			if p.SnapNow != nil && p.SnapNow.Files > 0 {
				out.snapRunningCount++
				if out.snapRunningName == "" && p.SnapNow.Name != "" {
					out.snapRunningFile = p.SnapNow.File
					out.snapRunningFiles = p.SnapNow.Files
					out.snapRunningName = p.SnapNow.Name
				}
			}
		} else if p.State == "waiting" && !p.Full {
			out.waitingCount++
		}
		if isHardFailed {
			out.failedCount++
			out.issueCount++
			out.failedFilesTotal += failNum
			if isFull {
				out.fullCount++
			}
			if p.SnapMissed {
				out.snapMissedCount++
			}
			if out.firstError == "" {
				switch {
				case p.Error != "":
					out.firstError = p.Letter + ": " + p.Error
				case p.SnapError != "":
					out.firstError = p.Letter + ": " + p.SnapError
				case isFull:
					out.firstError = firstNonEmpty(p.Note, "Destination drive for "+p.Letter+": is almost full.")
				case p.SnapMissed:
					out.firstError = p.Letter + ": shadow copy could not read open files or Windows links."
				case failNum > 0:
					out.firstError = fmt.Sprintf("%s: %s not copied.", p.Letter+":", vmPlural(int(failNum), "file", "files"))
				default:
					out.firstError = p.Letter + ": drive copy failed."
				}
			}
		} else if isInUsePending {
			out.inUseDriveCount++
			out.issueCount++
			out.failedFilesTotal += failNum
			if out.firstError == "" {
				out.firstError = fmt.Sprintf("%s: %s held open on the old server.", p.Letter+":", vmPlural(int(failNum), "file", "files"))
			}
		}
		if !hasClean {
			allClean = false
		} else if !okAt.IsZero() && (out.oldestPass.IsZero() || okAt.Before(out.oldestPass)) {
			out.oldestPass = okAt
		}
	}
	out.half = vsPlanHalf(plan, false)
	out.seeded = out.count > 0 && allClean && out.issueCount == 0
	if out.used > 0 {
		pct := int(out.copied * 100 / out.used)
		if out.seeded {
			if pct > 100 {
				pct = 100
			}
		} else if pct > 99 {
			pct = 99
		}
		out.pct = pct
	} else if out.seeded {
		out.pct = 100
	}
	return out
}

func asDriveSyncingReason(vs asDriveSummary) string {
	if vs.half != "" {
		return vs.half
	}
	if vs.halfRunning && !vs.finalRunning {
		return "Copying again after a copy that stopped half way. Files on the new server may be half written until this one finishes."
	}
	switch {
	case vs.snapRunningCount > 0:
		if vs.snapRunningCount == 1 && vs.snapRunningFile > 0 && vs.snapRunningFiles > 0 && vs.snapRunningName != "" {
			base := vs.snapRunningName
			if idx := strings.LastIndexAny(base, `\/`); idx >= 0 && idx+1 < len(base) {
				base = base[idx+1:]
			}
			return fmt.Sprintf("Copying open files from a shadow copy (file %d of %d: %s). A whole copy already exists.", vs.snapRunningFile, vs.snapRunningFiles, base)
		}
		return "Copying open files from a shadow copy to bring the copies up to date. A whole copy already exists."
	case vs.finalRunning:
		return "Running the final copy of drives as files."
	case vs.rate > 0:
		return "Copying changes to keep the drive copies up to date. A whole copy already exists."
	default:
		return "Checking drives for changes to keep the copies up to date. A whole copy already exists."
	}
}

func asDriveIssueReason(vs asDriveSummary) string {
	base := strings.TrimSpace(vs.firstError)
	if base == "" {
		if vs.fullCount > 0 {
			base = "A destination drive is almost full."
		} else if vs.snapMissedCount > 0 {
			base = "Shadow copy could not read open files or Windows links on one or more drives."
		} else if vs.failedFilesTotal > 0 {
			base = fmt.Sprintf("%s not copied across %s.", vmPlural(int(vs.failedFilesTotal), "file", "files"), vmPlural(vs.issueCount, "drive", "drives"))
		} else {
			base = "One or more drives did not finish copying."
		}
	}
	base = strings.TrimSuffix(base, ".") + "."
	if vs.runningCount > 0 {
		return base + " " + vmPlural(vs.runningCount, "other drive is", "other drives are") + " still copying."
	}
	return base + " Open the job to inspect the drives."
}

func asRemoveAction(actions []string, target string) []string {
	out := actions[:0]
	for _, a := range actions {
		if a != target {
			out = append(out, a)
		}
	}
	return out
}

// asJobRow is one agent replication job.
func asJobRow(agent replAgentRow, job replJobView, in asInput) asRow {
	name := agent.Name
	if name == "" {
		name = agent.Address
	}
	st := job.Status
	filesOnly := job.Spec.FilesOnly && len(job.Spec.Disks) == 0
	vsPlan := asVolSyncForJobList(in.VolSync, in.VolSyncs, agent, job, in.Agents)
	vs := asVolSyncSummary(vsPlan, in.Now)
	hasDrives := filesOnly || vs.count > 0
	recovery := recoveryForJob(agent, job, vsPlan, in.Now)
	if job.Recovery != nil {
		recovery = *job.Recovery // already resolved against the paired target
	}

	row := asRow{Key: asKey(asKindJob, agent.ID, job.Spec.ID), Kind: asKindJob, Name: name, Detail: "Job " + job.Spec.Name + " on " + agent.Address,
		Agent: agent.ID, Job: job.Spec.ID, Host: asHostOf(agent.Address), OS: agent.Live.Platform, Percent: -1, LagSeconds: -1,
		LimitMins: recovery.LimitMinutes, Wave: in.JobWaves[agent.ID+"|"+job.Spec.ID], NextSync: st.NextRun,
		Recovery: &recovery, LastSync: recovery.CopyAt, UsableAt: recovery.CopyAt}
	row.LagSeconds, row.Overdue = recovery.AgeSeconds, recovery.Overdue
	if job.Spec.CutoverAt != nil {
		row.CutoverAt = *job.Spec.CutoverAt
	} else if job.TimedCutover.Waiting() {
		row.CutoverAt = job.TimedCutover.At
	} else if st.State != replStateCutDone {
		row.CutoverMissed = job.TimedCutover.MissedText()
	}
	seeded := asSeeded(st)
	if filesOnly {
		seeded = vs.seeded
		if !vs.seeded || vs.issueCount > 0 || st.State == replStateCutDone {
			row.UsableAt = time.Time{}
		}
		if vs.runningCount > 0 {
			row.Percent = vs.pct
			row.BytesRead = vs.copied
			row.BytesTotal = vs.used
			row.BytesPerSecond = vs.rate
		}
	} else {
		if st.State == replStateCutDone {
			row.UsableAt = time.Time{}
		}
		if st.State == replStateSyncing || st.State == replStateCutover {
			chunks, done := 0, 0
			for _, d := range st.Disks {
				chunks += d.Chunks
				done += d.Done
				row.BytesRead += d.Read
				row.BytesTotal += d.Size
			}
			row.Percent = 0
			if chunks > 0 {
				row.Percent = done * 100 / chunks
			}
		}
	}
	status := st
	row.JobStatus, row.JobIdle = &status, job.IdleSeconds
	limit := recovery.LimitMinutes
	switch {
	case st.State == replStateCutDone:
		row.State, row.Reason = asCutOver, "The final round finished. The new machine can take over; nothing more runs for this job."
	case st.State == replStateCutover:
		row.State, row.Reason = asCuttingOver, "Services are stopped and the final round is running."
	case agent.Live.Pending:
		row.State, row.Reason = asChecking, "The application just started and is asking the agent on "+name+". What is shown is from before."
	case !agent.Live.Reachable:
		row.State, row.Reason = asUnreachable, "The agent on "+name+" does not answer, so no rounds run. "+agent.Live.Hint
		// What it last said would look like a running copy. Only files that
		// still arrive without it keep their bar.
		if !filesOnly || vs.rate < asArrivingRate {
			row.Percent, row.BytesRead, row.BytesTotal, row.BytesPerSecond = -1, 0, 0, 0
		}
	case in.Testing[job.Spec.ID] || st.State == replStateHeld:
		row.State, row.Reason = asTesting, "A test VM runs from the copies, so rounds are held. End the test to carry on replicating."
	case st.State == replStatePaused && strings.HasPrefix(st.Message, "Rolled back"):
		// Roll back (rollback.go) paused the job; Resume is Migrate again:
		// its first round rescans the copies, so only what differs is sent.
		row.State, row.Reason, row.UsableAt = asRolledBack, st.Message, time.Time{}
	case st.State == replStatePaused:
		row.State, row.Reason = asPaused, "Paused by an operator. Resume to carry on."
		if vsPlan != nil && !vsPlan.Paused {
			row.Reason = "Source paused. Waiting for the target to confirm that file copies have stopped."
		} else if vs.runningCount > 0 {
			row.Reason = "Source paused. File copies are stopping on the target."
		}
	case st.State == replStateError:
		row.State, row.UsableAt = asFailed, time.Time{}
		row.Reason = "The last round failed"
		if st.LastError != "" {
			row.Reason += ": " + st.LastError
		}
		row.Reason += ". It retries on its own; check that the receiver is running and reachable from " + name + "."
	case filesOnly && vs.issueCount > 0:
		row.State, row.UsableAt, row.Reason = asFailed, time.Time{}, asDriveIssueReason(vs)
	case filesOnly && (vs.runningCount > 0 || vs.waitingCount > 0):
		if !seeded {
			row.State, row.Reason = asSeeding, "Drives are copying as files. It cannot be cut over until every drive finishes a clean first copy."
		} else {
			row.State, row.Reason = asSyncing, asDriveSyncingReason(vs)
			if recovery.Overdue {
				row.Overdue = true
			}
		}
	case filesOnly && !seeded:
		row.State, row.Reason = asSeeding, "Waiting for the first file copy of the drives to finish."
	case filesOnly && recovery.Overdue:
		row.State, row.Reason, row.Overdue = asBehind, fmt.Sprintf("The oldest copied drive is older than the %d-minute recovery point limit. Sync now to bring it up to date.", limit), true
	case filesOnly:
		row.State, row.Reason = asInSync, "Every mapped drive finished a clean file pass."
	case !seeded:
		row.State, row.Reason = asSeeding, "The first full copy is running. It cannot be tested or cut over until it finishes."
		if st.State == replStateNeverRun || (st.State == replStateIdle && st.Rounds == 0) {
			row.Reason = "Waiting for the first round to start."
			if st.LastError != "" {
				// Waiting for space, here or on the target (rule 711).
				row.Reason = st.LastError
			}
		}
	case st.State == replStateSyncing:
		row.State, row.Reason = asSyncing, "A round is copying changes since the last complete copy."
		if recovery.Overdue {
			row.Overdue = true
			row.Reason += fmt.Sprintf(" The recovery point is older than the %d-minute recovery point limit; this round brings it up to date.", limit)
		}
	case recovery.Overdue:
		row.State, row.Reason, row.Overdue = asBehind, fmt.Sprintf("The newest copy is older than the %d-minute recovery point limit. Rounds may be too slow for the changes: raise the bandwidth limit or Sync now.", limit), true
	default:
		row.State, row.Reason = asInSync, "The last complete copy is within the configured age limit."
	}
	if !filesOnly && hasDrives {
		switch row.State {
		case asCutOver, asCuttingOver, asUnreachable, asChecking, asTesting, asRolledBack, asPaused:
		default:
			switch {
			case vs.issueCount > 0:
				row.State, row.UsableAt, row.Reason = asFailed, time.Time{}, asDriveIssueReason(vs)
			case !vs.seeded:
				if row.State != asFailed {
					row.State, row.UsableAt, row.Reason = asSeeding, time.Time{}, "Drives are copying as files. It cannot be cut over until every drive finishes a clean first copy."
					if vs.runningCount > 0 && row.Percent < 0 {
						row.Percent, row.BytesRead, row.BytesTotal, row.BytesPerSecond = vs.pct, vs.copied, vs.used, vs.rate
					}
				}
			case vs.runningCount > 0 || vs.waitingCount > 0:
				if row.State == asInSync || row.State == asBehind {
					row.State, row.Reason = asSyncing, asDriveSyncingReason(vs)
					if row.Percent < 0 {
						row.Percent, row.BytesRead, row.BytesTotal, row.BytesPerSecond = vs.pct, vs.copied, vs.used, vs.rate
					}
				}
			}
		}
	}
	if recovery.ClockError || recovery.AgeSeconds < 0 || recovery.Stale && !recovery.ObservedAt.IsZero() {
		row.UsableAt = time.Time{}
		if row.State == asInSync || row.State == asBehind {
			row.State, row.Reason = asFailed, recovery.Hold
		}
	}
	if job.RecoveryTracking && !st.Consistent && !filesOnly {
		row.UsableAt = time.Time{}
	}
	if vs.half != "" {
		switch row.State {
		case asCutOver, asCuttingOver, asRolledBack:
		default:
			// Rule 669: no whole copy at the moment, and never a green row.
			row.UsableAt = time.Time{}
			if row.State == asInSync || row.State == asBehind {
				row.State, row.Reason = asBehind, vs.half
			} else if !strings.Contains(row.Reason, vs.half) {
				row.Reason = strings.TrimSpace(row.Reason + " " + vs.half)
			}
		}
	}
	if row.CutoverMissed != "" {
		row.Reason = strings.TrimSpace(row.CutoverMissed + " " + row.Reason)
	}
	if row.State == asCutOver && agent.Live.Reachable && st.Shutdown != nil && !st.Shutdown.StillOn.IsZero() {
		row.StillOn, row.BackOn, row.Reason = true, !st.Shutdown.Back.IsZero(), st.Message
	}
	row.StateText = asStateText[row.State]
	acts := []string{}
	switch row.State {
	case asCutOver, asCuttingOver:
	case asRolledBack:
		acts = append(acts, asActResume)
	case asUnreachable, asChecking:
		acts = append(acts, asActWave)
	default:
		if row.State != asTesting && row.State != asAtCutover && st.State != replStatePaused {
			acts = append(acts, asActSync)
		}
		if st.State == replStatePaused {
			acts = append(acts, asActResume)
		} else if row.State != asTesting {
			acts = append(acts, asActPause)
		}
		if seeded && row.State != asTesting && !recovery.ClockError {
			if !filesOnly {
				acts = append(acts, asActTest)
			}
			if !hasDrives || (vs.seeded && vs.issueCount == 0 && row.State != asFailed) {
				acts = append(acts, asActCutover)
			}
		}
		if in.Testing[job.Spec.ID] {
			acts = append(acts, asActEndTest)
		}
		acts = append(acts, asActWave)
	}
	if hasDrives && (vs.issueCount > 0 || !vs.seeded) {
		acts = asRemoveAction(acts, asActCutover)
	}
	if !st.CutoverAsked.IsZero() && st.State != replStateCutDone {
		acts = append(asRemoveAction(acts, asActCutover), asActCancelCut)
		if row.State != asUnreachable && row.State != asChecking {
			row.Reason = "Preparing the cutover: everything is compared while the server works. No service is stopped yet."
		}
	} else if !row.CutoverAt.IsZero() && row.State != asCutOver {
		acts = append(acts, asActCancelCut)
	}
	row.Actions = acts
	if res, ok := in.Readiness[agent.ID+"/"+job.Spec.ID]; ok {
		row.Tested = res.Tested
		row.Readiness = &asReadiness{Decision: res.Decision, Summary: res.Summary, Blockers: res.Blockers, Open: res.Open}
		failed := false
		for _, c := range res.Checks {
			if c.Status == rdyPass || c.Status == rdyNA || c.Status == rdyPending || c.Status == rdyException {
				continue
			}
			if row.Readiness.Fix == "" && c.Fix != "" && (c.Required || res.Decision != rdyBlocked) {
				row.Readiness.Fix = c.Fix
			}
			if c.Required && c.Status == rdyFail {
				failed = true
			}
		}
		// A required check that failed takes Cut over off the row; one that
		// is only stale or unknown leaves it, because bulk Cut over reads
		// the agent again and refuses it then.
		if failed {
			row.Actions = asRemoveAction(row.Actions, asActCutover)
		}
	}
	if m, ok := in.Monitors[rmKey(agent.ID, job.Spec.ID)]; ok && m.Short != "" {
		row.Failover, row.FailoverWhy = m.Short, m.Summary
		if m.Status.State == rmDown || m.Status.State == rmFailFailed {
			row.Reason = m.Summary
		}
	}
	return row
}

// asLastRound is mbVM's last-round fields, under the same JSON names.
type asLastRound struct {
	Mode    string `json:"lastMode"`
	Via     string `json:"lastVia,omitempty"`
	Tracked int64  `json:"lastTracked,omitempty"`
	Read    int64  `json:"lastRead"`
	Written int64  `json:"lastWritten"`
	Seconds int64  `json:"lastSeconds"`
	Why     string `json:"lastWhy,omitempty"`
}

// asPlanRow is one VM of a Migration plan.
func asPlanRow(plan mbPlanView, vm mbVMView, now time.Time) asRow {
	row := asRow{Key: asKey(asKindPlan, plan.ID, vm.ID), Kind: asKindPlan, Name: vm.Name, Detail: "Plan " + plan.Name, Plan: plan.ID, VM: vm.ID, Tested: !vm.TestedAt.IsZero(),
		Percent: -1, LagSeconds: -1, Wave: vm.Wave, CutoverAt: vm.CutoverAt, CutOver: vm.CutOver, NextSync: vm.NextSync, LastSync: vm.LastSync, LimitMins: mbSettingsFor(plan.Settings, &vm.mbVM).SyncMinutes, Paused: plan.Paused || vm.Paused}
	row.Roles, row.RoleWhy, row.Found = vm.Roles, vm.RoleWhy, vm.Found
	row.Source = vm.Source
	if row.Source == "" && vmHyperVIDPattern.MatchString(vm.ID) {
		row.Source = vmSourceHyperV // a plan made before 3.6.74 (rule 501)
	}
	row.UsableAt = vm.UsableAt
	if len(vm.Points) > 1 {
		row.EarlierPoints = len(vm.Points) - 1
	}
	if row.UsableAt.IsZero() && vm.Seeded && vm.State != mbFailed && vm.State != mbDone && !mbOffline(&vm.mbVM) && !vm.LastEnded.After(vm.LastSync) {
		// A target that keeps no points: the last finished round.
		row.UsableAt = vm.LastSync
	}
	if vm.State == mbDone {
		row.UsableAt, row.EarlierPoints = time.Time{}, 0
	}
	row.NoWholeCopy = vm.Seeded && vm.State != mbDone && row.UsableAt.IsZero() && vm.CBTUntrusted == rcUntrustedAfterFailure
	if vm.LastMode != "" {
		row.LastRound = &asLastRound{Mode: vm.LastMode, Via: vm.LastVia, Tracked: vm.LastTracked, Read: vm.LastRead, Written: vm.LastWritten, Seconds: vm.LastSeconds, Why: vm.LastWhy}
	}
	if vm.Seeded && !vm.LastSync.IsZero() {
		row.LagSeconds = int64(now.Sub(vm.LastSync).Seconds())
	}
	row.Live, row.Seeded = vm.Live, vm.Seeded
	if mbDiagBusy(&vm.mbVM) {
		row.DiagStep = vm.Diag.Step
	}
	if vm.Live != nil {
		row.Percent, row.BytesRead, row.BytesPerSecond, row.SecondsLeft = vm.Live.Percent, vm.Live.BytesRead, vm.Live.BytesPerSecond, vm.Live.SecondsLeft
		if vm.Live.Phase == "verify" {
			row.Phase, row.Percent, row.BytesRead, row.BytesTotal = "verify", vm.Live.VerifyPercent, vm.Live.VerifyBytes, vm.Live.VerifyTotalBytes
			row.BytesPerSecond, row.SecondsLeft = vm.Live.VerifyBytesPerSecond, vm.Live.VerifySecondsLeft
		}
	} else if f := vm.Verify; f != nil && f.Running {
		row.Phase, row.Percent, row.BytesRead, row.BytesTotal = "verify", f.Percent, f.Bytes, f.TotalBytes
		row.BytesPerSecond, row.SecondsLeft = f.BytesPerSecond, f.SecondsLeft
	}
	behind := mbSyncLate(plan.Settings, &vm.mbVM, now)
	switch {
	case mbRolledBackHeld(&vm.mbVM):
		row.State, row.Reason, row.UsableAt, row.EarlierPoints = asRolledBack, mbRollbackText(vm.RolledBack), time.Time{}, 0
		rb := *vm.RolledBack
		row.RolledBack = &rb
		if rb.Step != "" {
			// Deleting the new VM or checking the copies: the progress
			// column shows the step (a moving bar until it reports how far).
			row.Percent = rb.Percent
		}
	case vm.State == mbDone:
		row.State, row.Reason = asCutOver, "Cut over: the Hyper-V VM was created from the final copy."
	case vm.State == mbCutting:
		row.State, row.Reason = asCuttingOver, asCutoverReason(vm.Live)
	case vm.State == mbTesting || vm.Test != nil:
		row.State, row.Reason = asTesting, "A test VM runs on differencing disks; syncs wait until the test ends."
		if vm.Test != nil && vm.Test.NotStarted {
			row.Reason = "The test VM did not start; syncs wait until the test ends."
		}
		if vm.Test != nil && vm.Test.Ending {
			row.Reason = "Removing the test VM and its test disks. Syncs resume by themselves afterwards."
		}
	case mbLeftoverBusy(&vm.mbVM):
		row.State, row.Reason, row.Leftover = asCuttingOver, mbLeftoverText(vm.Leftover), vm.Leftover
		if vm.Leftover.Step == mbLOStepCopies {
			row.Percent = vm.Leftover.Percent
		}
	case mbDownShown(&vm.mbVM):
		row.State, row.Reason, row.Down, row.Leftover = asFailed, mbDownText(&vm.mbVM), vm.Down, vm.Leftover
		row.PlanName = plan.Name
		if !vm.Down.Interrupted && !vm.Down.Restarted && vm.Error != "" && vm.Down.New != mbNewRuns && vm.Down.New != mbNewUnknown {
			row.Reason = "The cutover failed after the old VM was shut down: " + vm.Error
		}
	case vm.Leftover != nil:
		row.State, row.Reason, row.Leftover = asFailed, mbLeftoverText(vm.Leftover), vm.Leftover
	case vm.State == mbFailed && vm.Placement != nil && vm.Placement.Chosen == "" && vm.Placement.Why != "":
		row.State, row.Reason, row.Placement, row.PlanName = asFailed, vm.Placement.Why, vm.Placement, plan.Name
		row.Rebalance = vm.Rebalance
	case plan.Paused:
		row.State, row.Reason = asPaused, "Paused with the whole plan "+plan.Name+" (every VM in it). Resume carries on with this VM only."
	case vm.Paused:
		row.State, row.Reason = asPaused, "This VM is paused by itself; the rest of the plan "+plan.Name+" carries on. Resume to carry on."
	case vm.State == mbFailed && (!vm.CutoverFailed.IsZero() || mbNameTakenError(vm.Error)):
		row.State = asFailed
		row.Reason = "The cutover failed"
		if vm.Error != "" {
			row.Reason += ": " + strings.TrimSuffix(vm.Error, ".")
		}
		if mbCutoverNotStarted(vm.Error) {
			// It says itself that nothing was changed.
			row.Reason = vmUpperFirst(strings.TrimSuffix(strings.TrimPrefix(vm.Error, errMBNoRoom.Error()+": "), "."))
		}
		row.Reason += ". It is not tried again by itself; syncs carry on until you cut over again."
	case vm.State == mbFailed:
		row.State = asFailed
		row.Reason = "The last round failed"
		if vm.Error != "" {
			row.Reason += ": " + strings.TrimSuffix(vm.Error, ".")
		}
		if strings.Contains(vm.Error, "cut over again") {
			row.Reason += ". Its copies carry on by themselves; its cutover does not."
		} else {
			row.Reason += ". It is retried on its own."
		}
	case !vm.Seeded && mbOffline(&vm.mbVM):
		row.State, row.Reason = asAtCutover, "Copied at its cutover, while shut down: vSphere cannot read it while it runs. Schedule or start the cutover when downtime suits."
	case !vm.Seeded:
		row.State, row.Reason = asSeeding, "The first full copy has not finished yet."
		if plan.Blocked != "" {
			row.Reason += " " + plan.Blocked
		}
	case vm.State == mbCopying:
		row.State, row.Reason = asSyncing, "A sync is copying the changes since the last one. A whole copy exists, so it can be cut over."
		if behind {
			row.Overdue = true
			row.Reason += " The last sync is older than twice the plan's interval; this one brings it up to date."
		}
	case behind:
		row.State, row.Reason, row.Overdue = asBehind, "The last sync is older than twice the plan's interval.", true
		if plan.Blocked != "" {
			row.Reason += " " + plan.Blocked
		}
	case mbAwaitsSync(&vm.mbVM):
		row.State, row.Reason = asBehind, mbAwaitsText+" Test it after that."
		if plan.Blocked != "" {
			row.Reason += " " + plan.Blocked
		}
	case plan.Blocked != "":
		// A plan that can't copy is not kept in sync (rule 501). The first
		// minutes after a start are left for the hosts to be read again.
		row.State, row.Reason = asInSync, "Not copying now: "+plan.Blocked
		if asSyncMissed(plan, vm, now) {
			row.State, row.Overdue = asBehind, true
		}
	default:
		row.State, row.Reason = asInSync, "Seeded and kept in sync. Test it, then cut over."
	}
	row.StateText = asStateText[row.State]
	if row.State == asFailed && mbCutoverNotStarted(row.Reason) {
		row.StateText = "Cutover did not start"
	} else if row.State == asFailed && mbCutoverStopped(&vm.mbVM) {
		row.StateText = asCutoverStopped
	}
	if row.State == asRolledBack && rbHalfDone(vm.RolledBack.Partial, vm.RolledBack.Message) {
		row.StateText = asHalfBack
	}
	if row.State == asBehind && mbAwaitsSync(&vm.mbVM) {
		row.StateText = "Waits for its sync"
	}
	if row.State == asBehind && plan.Blocked != "" {
		row.StateText = "Not copying"
	}
	if row.State == asTesting && vm.Test != nil && vm.Test.Ending {
		row.StateText = "Removing the test VM"
	}
	acts := []string{}
	if row.State != asCutOver && row.State != asCuttingOver && row.State != asRolledBack {
		if row.State != asTesting && row.State != asAtCutover && mbCopiesInUse(&vm.mbVM) == "" {
			acts = append(acts, asActSync)
		}
		if plan.Paused || vm.Paused {
			acts = append(acts, asActResume)
		} else {
			acts = append(acts, asActPause)
		}
		if vm.Test == nil && vm.State == mbReady && mbCopiesInUse(&vm.mbVM) == "" && !mbAwaitsSync(&vm.mbVM) {
			acts = append(acts, asActTest)
		}
		if vm.Test != nil && !vm.Test.Ending {
			acts = append(acts, asActEndTest)
		}
		if mbCanCutOver(&vm.mbVM) == "" {
			acts = append(acts, asActCutover)
		}
		acts = append(acts, asActWave)
	}
	if !vm.CutoverAt.IsZero() && vm.State != mbDone && vm.State != mbCutting {
		acts = append(acts, asActCancelCut)
	}
	if !vm.CutoverMissed.IsZero() && vm.CutoverAt.IsZero() && row.State != asCutOver && row.State != asCuttingOver && row.State != asRolledBack {
		row.CutoverMissed = cutoverStoppedText(vm.CutoverMissed, vm.CutoverWhy)
		if row.State != asFailed {
			row.Reason = row.CutoverMissed + " " + row.Reason
		}
		if mbCanCutOver(&vm.mbVM) == "" {
			acts = append(acts, asActResumeCut)
		}
		acts = append(acts, asActCancelCut)
	}
	if vm.CutoverBlocked != "" {
		row.CutoverBlocked = vm.CutoverBlocked
		if row.State != asFailed {
			row.Reason = vm.CutoverBlocked + " " + row.Reason
		}
		if plan.Paused || vm.Paused {
			acts = append(acts, asActResumeCut)
		}
	}
	if vm.Attention != "" && vm.State != mbDone {
		row.Attention = vm.Attention
		if row.State != asFailed {
			row.Reason = strings.TrimSpace("Needs attention: " + vm.Attention + " " + row.Reason)
		}
	}
	if text := hypervOldVMWarning(&vm.mbVM); text != "" && row.State == asCutOver {
		row.Attention, row.Reason = text, text
	}
	row.Actions = acts
	return row
}

// asVMSkipped is a VM no method moves (templates and system VMs).
func asVMSkipped(vm vmMachine) bool {
	if vm.Template {
		return true
	}
	for _, r := range vm.Readiness {
		if r.Status == vmStatusSkip {
			return true
		}
	}
	return false
}

// asKnownAddress reports whether any of the VM's guest addresses is already
// listed. VMware Tools' primary address is only one of them: an agent added
// by a server's second adapter (a backup or storage network) left the VM
// listed again as Not configured.
func asKnownAddress(known map[string]bool, vm vmMachine) bool {
	addresses := []string{vm.IPAddress}
	for _, nic := range vm.NICs {
		addresses = append(addresses, nic.IPAddresses...)
	}
	for _, address := range addresses {
		address = strings.ToLower(strings.TrimSpace(address))
		if slash := strings.Index(address, "/"); slash > 0 {
			address = address[:slash]
		}
		if address != "" && known[address] {
			return true
		}
	}
	return false
}

// asCutoverStopped names a cutover that stopped before the old server was
// shut down: nothing was lost, and a sync is all it needs (rules 605, 611).
const asCutoverStopped = "Cutover stopped"

// asMovedKey names a VM on its server. IDs such as vm-101 exist on every
// vCenter; a Hyper-V or KVM ID is unique, whichever node it was read from.
func asMovedKey(server, id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) == 36 && strings.Count(id, "-") == 4 {
		return id
	}
	return strings.ToLower(strings.TrimSpace(server)) + "|" + id
}

// asStartedAgain reports an old VM that runs in a read after its cutover:
// somebody went back to it by hand, so it can be moved again.
func asStartedAgain(rec rbRecord, vm vmMachine, read time.Time) bool {
	return read.After(rec.CutoverAt) && strings.EqualFold(vm.PowerState, "poweredOn")
}

// asMovedVMs are the source VMs of the cutovers on record that weren't
// rolled back, or whose old VM did not start again. The newest record of a VM
// decides.
func asMovedVMs(records []rbRecord) map[string]rbRecord {
	newest := map[string]rbRecord{}
	for _, rec := range records {
		if rec.Source.VMID == "" || rec.Source.Kind == "agent" {
			continue
		}
		id := asMovedKey(rec.Source.Server, rec.Source.VMID)
		if old, ok := newest[id]; !ok || rec.CutoverAt.After(old.CutoverAt) {
			newest[id] = rec
		}
	}
	for id, rec := range newest {
		if rec.State == rbStateDone || rec.State == rbStatePartial && !rbHalfDone(true, rec.Message) {
			delete(newest, id)
		}
	}
	return newest
}

// asHalfBack is the state of a VM whose roll back did not start the old VM:
// both are off (rule 621). The page shows it in red by this text.
const asHalfBack = "Partly rolled back"

// asSayMoved makes a VM's row that of a moved VM without a plan.
func asSayMoved(row *asRow, rec rbRecord) {
	row.State, row.StateText, row.CutoverAt = asCutOver, asStateText[asCutOver], rec.CutoverAt
	row.CutOver = rec.CutoverAt
	row.Reason = "This VM is already moved"
	if rec.Plan != "" {
		row.Reason += " by the migration plan " + rec.Plan
	}
	if rec.New.Host != "" {
		row.Reason += ". The new VM was created on " + rec.New.Host
	}
	row.Reason += ". It isn't in a plan now."
	row.Method = "Already moved"
	if rec.State == rbStatePartial {
		// Its cutover is over, not scheduled for a time that has passed.
		row.State, row.StateText, row.CutoverAt = asRolledBack, asHalfBack, time.Time{}
		row.Reason = "Partly rolled back: " + rbHalfText
	}
	if rec.State == rbStateRunning {
		row.StateText = "Rolling back"
		row.Reason = "This VM is being rolled back: the old VM takes over again."
		if n := len(rec.Steps); n > 0 && rec.Steps[n-1].Key == rbStepCleanUp {
			row.Reason = rec.Steps[n-1].Title + "."
		}
	}
}

// asMovedShown is how long Jobs lists a moved VM that is in no plan and that
// its own server's list doesn't show; the Roll back page keeps it after that.
const asMovedShown = 30 * 24 * time.Hour

// asMovedRows lists the moved VMs that nothing else lists: taken out of their
// plan, with the old VM renamed MIGRATED or its server not the one read last.
// They vanished from Jobs, and their Roll back with them (rule 618).
func asMovedRows(in asInput, listed, known map[string]bool) []asRow {
	planned := map[string]bool{}
	for _, plan := range in.Plans {
		for _, vm := range plan.VMs {
			planned[asMovedKey(plan.Server, vm.ID)] = true
		}
	}
	here := map[string]vmMachine{}
	if in.Inventory != nil {
		for _, vm := range in.Inventory.VMs {
			here[asMovedKey(in.Inventory.Server, vm.ID)] = vm
		}
	}
	rows := []asRow{}
	for id, rec := range in.Moved {
		if planned[id] || listed[id] || rec.State != rbStateRunning && in.Now.Sub(rec.CutoverAt) > asMovedShown {
			continue
		}
		name := vmNonEmpty(rec.Name, rec.Source.Name)
		if name == "" || known[strings.ToLower(name)] || known[asShortName(name)] {
			continue
		}
		vm, read := here[id]
		if read && !vmAlreadyMoved(vm) {
			// Its server's list decided: the old VM runs again, or is listed
			// under the name in its guest.
			continue
		}
		row := asRow{Key: asKey(asKindVM, "moved-"+rec.ID), Kind: asKindVM, Name: name, Detail: rec.Source.Server, Percent: -1, LagSeconds: -1, Actions: []string{}}
		if read {
			row.VM = rec.Source.VMID
		}
		row.Customer, row.CustomerTag = in.Customers.ForServer(rec.Source.Server), customerTagKey(customerKindServer, rec.Source.Server)
		asSayMoved(&row, rec)
		if read && asStartedAgain(rec, vm, in.Inventory.CollectedAt) {
			row.Reason += " The old VM was started again since."
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key })
	return rows
}

// asBuild makes the list and its summary.
func asBuild(in asInput) ([]asRow, asSummary) {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	rows := []asRow{}
	known := map[string]bool{} // lower-case names and addresses already listed
	note := func(names ...string) {
		for _, n := range names {
			if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
				known[n] = true
				known[asShortName(n)] = true
			}
		}
	}
	for _, agent := range in.Agents {
		note(agent.Name, agent.Live.Computer, asHostOf(agent.Address))
		name := agent.Name
		if name == "" {
			name = agent.Address
		}
		if len(agent.Live.Jobs) == 0 {
			row := asRow{Key: asKey(asKindAgent, agent.ID), Kind: asKindAgent, Name: name, Detail: agent.Address, Agent: agent.ID, Host: asHostOf(agent.Address), OS: agent.Live.Platform, Percent: -1, LagSeconds: -1, Actions: []string{}}
			row.SourceSupport = &mcSourceSupport{Version: agent.Live.Version, LastContact: agent.Live.LastContact, Reachable: agent.Live.Reachable, Features: agent.Features}
			if agent.Live.Reachable {
				row.State, row.Reason, row.Actions = asAgent, "The agent answers. Create a replication job to start copying.", []string{asActCreateJob}
			} else if agent.Live.Pending {
				row.State, row.Reason = asChecking, "The application just started and is asking the agent."
			} else {
				row.State, row.Reason = asUnreachable, "The agent does not answer. "+agent.Live.Hint
			}
			row.StateText = asStateText[row.State]
			row.Customer, row.CustomerTag = in.Customers.ForAgent(agent.ID), customerTagKey(customerKindAgent, agent.ID)
			rows = append(rows, row)
			continue
		}
		for _, job := range agent.Live.Jobs {
			row := asJobRow(agent, job, in)
			if len(agent.Live.Jobs) > 1 {
				row.JobName = job.Spec.Name
			}
			row.Customer, row.CustomerTag = in.Customers.ForAgent(agent.ID), customerTagKey(customerKindAgent, agent.ID)
			rows = append(rows, row)
		}
	}
	inPlan := map[string]bool{}
	for _, plan := range in.Plans {
		for _, vm := range plan.VMs {
			inPlan[vm.ID] = true
			note(vm.Name)
			row := asPlanRow(plan, vm, in.Now)
			if row.Source == "" && in.Inventory != nil && strings.EqualFold(in.Inventory.Server, plan.Server) {
				// A plan made before the source was kept on its VMs.
				for _, m := range in.Inventory.VMs {
					if m.ID == vm.ID {
						row.Source = m.Source
					}
				}
			}
			row.Customer, row.CustomerTag = in.Customers.ForPlan(plan.ID, plan.Server), customerTagKey(customerKindPlan, plan.ID)
			rows = append(rows, row)
		}
	}
	// Move VMs copies, one row per VM (a transfer per disk).
	type moveAgg struct {
		row            asRow
		chunks, done   int
		running, fails int
	}
	moves := map[string]*moveAgg{}
	order := []string{}
	for _, t := range in.Transfers {
		// A plan's rounds are listed under the plan; once the plan is
		// deleted they must not bring the VM back as a Move VMs copy.
		if t.Kind != "move" || !strings.HasPrefix(t.ID, "move-") || t.Plan != "" {
			continue
		}
		id := strings.TrimPrefix(t.ID, "move-")
		if bar := strings.Index(id, "|"); bar >= 0 {
			id = id[:bar]
		}
		if inPlan[id] {
			continue
		}
		name := t.Source
		if paren := strings.LastIndex(name, " ("); paren > 0 {
			name = name[:paren]
		}
		agg := moves[id]
		if agg == nil {
			agg = &moveAgg{row: asRow{Key: asKey(asKindMove, id), Kind: asKindMove, Name: name, Detail: "To " + t.Target, VM: id, Percent: -1, LagSeconds: -1, Actions: []string{}}}
			moves[id] = agg
			order = append(order, id)
		}
		agg.chunks += t.Chunks
		agg.done += t.Done
		agg.row.BytesRead += t.BytesRead
		agg.row.BytesPerSecond += int64(t.Rate)
		if t.ETASeconds > agg.row.SecondsLeft {
			agg.row.SecondsLeft = t.ETASeconds
		}
		switch t.State {
		case "running":
			agg.running++
		case "failed":
			agg.fails++
			if agg.row.Reason == "" && t.Error != "" {
				agg.row.Reason = t.Error
			}
		}
		if t.Finished.After(agg.row.LastSync) {
			agg.row.LastSync = t.Finished
		}
	}
	for _, id := range order {
		agg := moves[id]
		row := agg.row
		note(row.Name)
		if in.Inventory != nil {
			row.Customer, row.CustomerTag = in.Customers.ForServer(in.Inventory.Server), customerTagKey(customerKindServer, in.Inventory.Server)
		}
		switch {
		case agg.running > 0:
			row.State, row.StateText = asSeeding, "Copying"
			row.Percent = 0
			if agg.chunks > 0 {
				row.Percent = agg.done * 100 / agg.chunks
			}
			row.Reason = "Move VMs is copying this VM. Open it in Move VMs to cut over when the copy finishes."
		case agg.fails > 0:
			row.State, row.StateText = asFailed, asStateText[asFailed]
			row.Reason = "The last Move VMs copy failed: " + strings.TrimSuffix(row.Reason, ".") + ". Open it in Move VMs and copy again."
		default:
			row.State, row.StateText = asInSync, "Copied"
			row.Reason = "The last Move VMs copy finished. Copy again for a delta, or cut over in Move VMs."
			if !row.LastSync.IsZero() {
				row.LagSeconds = int64(in.Now.Sub(row.LastSync).Seconds())
			}
		}
		rows = append(rows, row)
	}
	listed := map[string]bool{} // moved VMs, by asMovedKey
	if in.Inventory != nil {
		for _, vm := range in.Inventory.VMs {
			// A VM whose name says it was already migrated or retired
			// ("ACMEHQ-Print - MIGRATED! Do not power on", or this
			// application's own MIGRATED marker) needs nothing: listing it
			// as Not configured asked to move it a second time.
			if inPlan[vm.ID] || moves[vm.ID] != nil || asVMSkipped(vm) || vmAlreadyMoved(vm) {
				continue
			}
			if known[strings.ToLower(vm.Name)] || known[asShortName(vm.Name)] || (vm.GuestHostName != "" && (known[strings.ToLower(vm.GuestHostName)] || known[asShortName(vm.GuestHostName)])) || asKnownAddress(known, vm) {
				continue
			}
			host := vm.GuestHostName
			if host == "" {
				host = vm.IPAddress
			}
			row := asRow{Key: asKey(asKindVM, vm.ID), Kind: asKindVM, Name: vm.Name, Detail: in.Inventory.Server, VM: vm.ID, Host: host, OS: vm.GuestOS,
				State: asNotConfigured, StateText: asStateText[asNotConfigured], Percent: -1, LagSeconds: -1, Wave: in.VMWaves[vm.ID], Actions: []string{}}
			row.Customer, row.CustomerTag = in.Customers.ForServer(in.Inventory.Server), customerTagKey(customerKindServer, in.Inventory.Server)
			if !lxIsLinux(vm) {
				row.Roles, row.RoleWhy = rcRolesFor(vm, "")
				row.Found = vmRoleBadges(vm, "")
			}
			row.Reason = "Nothing moves this VM yet. Add it to a Migration plan (nothing installed in it), or install the agent to replicate it."
			if rec, ok := in.Moved[asMovedKey(in.Inventory.Server, vm.ID)]; ok && !asStartedAgain(rec, vm, in.Inventory.CollectedAt) {
				// Taken out of its plan after the cutover, or the plan was
				// deleted: it is still moved (rule 611).
				asSayMoved(&row, rec)
				listed[asMovedKey(in.Inventory.Server, vm.ID)] = true
			} else if host != "" && strings.EqualFold(vm.PowerState, "poweredOn") {
				row.Actions = append(row.Actions, asActInstall)
			} else if host == "" {
				row.Reason += " Its name in the guest is unknown (VMware Tools not running), so type it when installing the agent."
			}
			rows = append(rows, row)
		}
	}
	rows = append(rows, asMovedRows(in, listed, known)...)
	for i := range rows {
		// Once cut over, nothing syncs again: the last copy's age is not
		// a warning (it showed "8 h 44 min old (limit 5 min)").
		if rows[i].State == asCutOver || rows[i].State == asRolledBack {
			rows[i].LagSeconds, rows[i].LimitMins, rows[i].Overdue = -1, 0, false
		}
		if rows[i].Method == "" {
			rows[i].Method = asMethodText[rows[i].Kind]
		}
		rows[i].Consoles = asConsolesFor(rows[i], in)
	}
	asNoteCutOpen(rows, in.Cuts)
	rows = append(rows, planTaskRows(in.Tasks, in.Groups)...)
	rows = append(rows, asPlannedTaskStubs(rows, in.Groups)...)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Wave != rows[j].Wave {
			if rows[i].Wave == 0 || rows[j].Wave == 0 {
				return rows[j].Wave == 0
			}
			return rows[i].Wave < rows[j].Wave
		}
		return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
	})
	summary := asSummary{States: map[string]int{}, Methods: map[string]int{}}
	for state := range asStateText {
		summary.States[state] = 0
	}
	for _, row := range rows {
		summary.Total++
		summary.States[row.State]++
		summary.Methods[row.Kind]++
		if !row.CutoverAt.IsZero() && row.State != asCutOver {
			summary.Scheduled++
		}
	}
	summary.Customers = asCustomerSummaries(rows)
	summary.Plans = asApplyGroups(rows, in.Plans, in.Groups)
	return rows, summary
}

// asWaveStore keeps the console's waves for agent replication jobs (plan
// VMs keep theirs in the plan).
type asWaveStore struct {
	mu    sync.Mutex
	path  string
	waves map[string]int
}

func newASWaveStore(path string) *asWaveStore {
	s := &asWaveStore{path: path, waves: map[string]int{}}
	if raw, err := os.ReadFile(path); err == nil {
		json.Unmarshal(raw, &s.waves)
	}
	if s.waves == nil {
		s.waves = map[string]int{}
	}
	return s
}

func (s *asWaveStore) All() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for k, v := range s.waves {
		out[k] = v
	}
	return out
}

func (s *asWaveStore) Set(keys []string, wave int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		if wave == 0 {
			delete(s.waves, k)
		} else {
			s.waves[k] = wave
		}
	}
	raw, err := json.MarshalIndent(s.waves, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return replWriteFileAtomic(s.path, raw)
}

// asJobTemplate is what every job made by Create replication jobs shares.
type asJobTemplate struct {
	// Local sends every job to this computer's receiver (started and
	// paired here, in Folder); otherwise to Receiver.
	Local    bool             `json:"local"`
	Folder   string           `json:"folder"`
	Receiver replReceiverLink `json:"receiver"`
	// Target is a paired target of this console: its kept thumbprint and
	// pairing code are used, so the page never holds them (rule 684).
	Target               string              `json:"target,omitempty"`
	IntervalMinutes      int                 `json:"intervalMinutes"`
	RPOMinutes           int                 `json:"rpoMinutes"`
	Throttle             vmThrottleSchedule  `json:"throttle"`
	Compress             bool                `json:"compress"`
	CompressLevel        string              `json:"compressLevel,omitempty"`
	AllowLive            bool                `json:"allowLive"`
	StopServices         []string            `json:"stopServices"`
	NoStopsByAgent       map[string]bool     `json:"noStopsByAgent,omitempty"`
	ServicesByAgent      map[string][]string `json:"servicesByAgent,omitempty"`
	ShutdownAfterCutover bool                `json:"shutdownAfterCutover"`
	FullReadAtCutover    bool                `json:"fullReadAtCutover"`
}

// useTarget fills the receiver from the paired target the template names.
// An address the check found (another network of the same host) is kept.
func (t *asJobTemplate) useTarget(record func(string) (replTargetRecord, bool)) error {
	id := strings.TrimSpace(t.Target)
	if t.Local || id == "" {
		return nil
	}
	rec, ok := record(id)
	if !ok {
		return errors.New("That host is no longer in the list of targets. Choose it again in Where.")
	}
	if rec.code == "" {
		return errors.New("The pairing with " + rec.Name + " could not be read. Set the host up again in Where.")
	}
	if strings.TrimSpace(t.Receiver.Address) == "" {
		t.Receiver.Address = rec.Address
	}
	t.Receiver.Thumbprint, t.Receiver.Code = rec.Thumbprint, rec.code
	return nil
}

type asBulkRequest struct {
	Action         string        `json:"action"`
	Keys           []string      `json:"keys"`
	At             time.Time     `json:"at"`
	StaggerMinutes int           `json:"staggerMinutes"`
	Wave           int           `json:"wave"`
	Template       asJobTemplate `json:"template"`
	TestSwitch     string        `json:"testSwitch"`
	Confirm        string        `json:"confirm"`
	// Plan and Name are for the plan actions (joinplan, newplan,
	// deleteplan): the plan's ID, and a new replication plan's name.
	Plan string `json:"plan"`
	Name string `json:"name"`
	// Fresh comes from New migration: a one-off task in Keys starts anew in
	// this plan, and its last run stays with the plan that had it (rule 512).
	Fresh bool `json:"fresh"`
	// Disk is the disk image chosen in New migration, for task:convert.
	Disk *planDiskPick `json:"disk,omitempty"`
}

type asBulkResult struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Text string `json:"text"`
	// Scheduled is a cutover that only got its time and has not started.
	Scheduled bool `json:"scheduled,omitempty"`
}

// asSyncMissed is true when the VM's next sync should have started minutes ago.
func asSyncMissed(plan mbPlanView, vm mbVMView, now time.Time) bool {
	last := vm.LastAttempt
	if last.IsZero() {
		last = vm.LastSync
	}
	return vm.SyncNow || now.Sub(last) > time.Duration(plan.Settings.SyncMinutes)*time.Minute+3*time.Minute
}

// mbSyncLate says whether a VM's newest whole copy is older than twice its
// sync interval, and ten minutes.
func mbSyncLate(settings mbSettings, vm *mbVM, now time.Time) bool {
	minutes := mbSettingsFor(settings, vm).SyncMinutes
	return minutes > 0 && vm.Seeded && !vm.LastSync.IsZero() && int64(now.Sub(vm.LastSync).Seconds()) > int64(minutes)*60*2+600
}

// asSyncText words a plan's answer to Sync now for one row.
func asSyncText(answer mbSyncAnswer) string {
	switch {
	case answer.Queued == 0 && len(answer.Skipped) > 0:
		return "Not synced: " + answer.Skipped[0] + "."
	case answer.Paused:
		return "Syncs once its plan is resumed."
	case answer.Waiting != "":
		return "Asked to sync, but it waits: " + answer.Waiting
	}
	return "Syncs at the plan's next check, within a minute."
}

// asPlans is what bulk actions call on Migration plans (mbRunner).
type asPlans interface {
	SetPaused(id string, paused bool) error
	SetVMPaused(id string, ids []string, paused bool) ([]string, error)
	ResumeCutover(id, vmID string) error
	SyncRequest(id string, ids []string) (mbSyncAnswer, error)
	ScheduleCutover(id string, ids []string, at time.Time) error
	StartTest(ctx context.Context, id, vmID string) error
	EndTest(ctx context.Context, id, vmID string) error
	SetWave(id string, ids []string, wave int) error
}

// asJobs is what bulk actions call on the replication console.
type asJobs interface {
	Client(id string) (replAgentAPI, error)
}

type asRunner struct {
	copyAction func(context.Context, replAgentAPI, string, string, string) error
	// driveSync starts the drives a job copies as files and says whether
	// it has any; the agent's round leaves them out.
	driveSync func(ctx context.Context, agent, job string) (bool, error)
	jobs      asJobs
	plans     asPlans
	waves     *asWaveStore
	// checkReceiver answers whether the receiver saves VHDX files in a
	// folder (Create replication jobs needs one).
	checkReceiver func(ctx context.Context, link replReceiverLink) (bool, error)
	// testJob and endTestJob start and end a test VM from a job's copies
	// on this Hyper-V host.
	// localReceiver is this computer's receiver as the agent of row reaches
	// it, started in folder when none runs.
	localReceiver func(row asRow, folder string) (replReceiverLink, error)
	testJob       func(ctx context.Context, row asRow, testSwitch string) error
	endTestJob    func(ctx context.Context, row asRow) error
	now           func() time.Time
	// cutoverGate, when set, refuses a job's cutover whose readiness is
	// blocked (AGENTS rule 260): the same check Cut over and Schedule
	// cutover make on the job's own page.
	cutoverGate func(ctx context.Context, c replAgentAPI, row asRow) error
	// takeover, when set, runs a live server move's cutover where its drive
	// plan is (rule 384) and says whether it did; false leaves the job to its
	// agent. With now false it starts nothing and only refuses a job whose
	// agent must not cut over by itself at that time.
	takeover func(ctx context.Context, c replAgentAPI, row asRow, at time.Time) (bool, error)
	// dropTimed cancels a live server move's timed cutover where it is kept
	// (rule 386); false when the agent keeps the time.
	dropTimed func(ctx context.Context, agent, job string) (bool, error)
	// oldVM changes the old VM of a job (agent|job) now (rule 409).
	oldVM       func(key string) error
	cutoverLock *sync.RWMutex // Serialize adapter enrollment with each decision and dispatch.
}

// asActionLabels name each bulk action in results and refusals.
var asActionLabels = map[string]string{
	asActInstall: "Install agents", asActCreateJob: "Create replication jobs", asActSync: "Sync now", asActPause: "Pause", asActResume: "Resume",
	asActTest: "Test failover", asActEndTest: "End test", asActWave: "Set wave", asActCutover: "Cut over", asActCancelCut: "Cancel scheduled cutover",
	asActResumeCut: "Resume and cut over now", asActOldVM: "Disconnect and rename the old VM",
}

// asApplicable returns the rows of keys that accept action, in list order.
func asApplicable(rows []asRow, keys []string, action string) []asRow {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	out := []asRow{}
	for _, row := range rows {
		if !want[row.Key] {
			continue
		}
		for _, a := range row.Actions {
			if a == action {
				out = append(out, row)
				break
			}
		}
	}
	return out
}

var asTargetUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// asTargetName is the VHDX a job made in bulk writes for one disk; it
// matches the Replicate servers editor's default.
func asTargetName(server, disk string) string {
	safe := func(text, fallback string) string {
		text = strings.Trim(asTargetUnsafe.ReplaceAllString(text, "-"), "-.")
		if len(text) > 80 {
			text = text[:80]
		}
		if text == "" {
			return fallback
		}
		return text
	}
	return safe(server, "server") + "-disk" + strings.TrimPrefix(safe(disk, "server"), "dev-") + ".vhdx"
}

// asJobSpec is the job for one server: every disk, to the shared receiver.
func asJobSpec(name string, disks []replDiskInfo, t asJobTemplate) (replJobSpec, error) {
	if len(disks) == 0 {
		return replJobSpec{}, errors.New("the agent listed no disks")
	}
	spec := replJobSpec{Name: name, Receiver: t.Receiver, IntervalMinutes: t.IntervalMinutes, Throttle: t.Throttle, Compress: t.Compress, CompressLevel: t.CompressLevel, AllowLive: t.AllowLive,
		RPOMinutes: t.RPOMinutes, StopServices: t.StopServices, ShutdownAfterCutover: t.ShutdownAfterCutover, FullReadAtCutover: t.FullReadAtCutover}
	if spec.RPOMinutes <= 0 {
		spec.RPOMinutes = 15
	}
	ordered := append([]replDiskInfo(nil), disks...)
	// The system disk first, so a VM started from the copies boots from it.
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].System && !ordered[j].System })
	for _, d := range ordered {
		spec.Disks = append(spec.Disks, replDiskMap{Source: d.ID, Target: asTargetName(name, d.ID)})
	}
	return spec, nil
}

// asWaveTimes gives each row its cutover time: the earliest wave at base
// and each later wave staggerMinutes after the one before. Rows without a
// wave go with the first group.
func asWaveTimes(rows []asRow, base time.Time, staggerMinutes int) map[string]time.Time {
	waves := []int{}
	seen := map[int]bool{}
	for _, r := range rows {
		if !seen[r.Wave] {
			seen[r.Wave] = true
			waves = append(waves, r.Wave)
		}
	}
	sort.Ints(waves)
	index := map[int]int{}
	for i, w := range waves {
		index[w] = i
	}
	out := map[string]time.Time{}
	for _, r := range rows {
		out[r.Key] = base.Add(time.Duration(index[r.Wave]*staggerMinutes) * time.Minute)
	}
	return out
}

// Run carries out a bulk action on the applicable rows of keys, one
// server after another, reporting each result as it comes. One server
// failing never stops the others; a cancelled ctx stops before the next.
func (r *asRunner) Run(ctx context.Context, req asBulkRequest, rows []asRow, report func(asBulkResult)) []asBulkResult {
	now := time.Now
	if r.now != nil {
		now = r.now
	}
	chosen := asApplicable(rows, req.Keys, req.Action)
	results := []asBulkResult{}
	var times map[string]time.Time
	add := func(row asRow, err error, ok string) {
		res := asBulkResult{Key: row.Key, Name: row.Name, OK: err == nil, Text: ok}
		res.Scheduled = res.OK && times[row.Key].After(now().Add(30*time.Second))
		if err != nil {
			res.Text = strings.TrimSuffix(err.Error(), ".") + "."
		}
		results = append(results, res)
		if report != nil {
			report(res)
		}
	}
	client := func(row asRow) (replAgentAPI, error) {
		if r.jobs == nil {
			return nil, errors.New("the replication console is not available")
		}
		return r.jobs.Client(row.Agent)
	}
	plans := func() error {
		if r.plans == nil {
			return errors.New("Migration plans are not available on this computer")
		}
		return nil
	}
	base := req.At
	if base.IsZero() || base.Before(now()) {
		base = time.Time{}
	}
	if req.Action == asActCutover {
		start := base
		if start.IsZero() {
			start = now()
		}
		times = asWaveTimes(chosen, start, req.StaggerMinutes)
	}
	if req.Action == asActCreateJob && len(chosen) > 0 && !req.Template.Local {
		folder := true
		var err error
		if r.checkReceiver != nil {
			folder, err = r.checkReceiver(ctx, req.Template.Receiver)
		}
		if err == nil && !folder {
			err = errors.New("this receiver writes the disks of one new machine (boot media), so it can take only one server: create that job in Replicate servers, and start a receiver that saves VHDX files (Receive on a Hyper-V host) for many servers")
		}
		if err != nil {
			for _, row := range chosen {
				add(row, err, "")
			}
			return results
		}
	}
	waveDone := false
	for _, row := range chosen {
		if ctx.Err() != nil {
			add(row, errors.New("stopped before this server"), "")
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		var err error
		text := ""
		switch req.Action {
		case asActSync, asActPause, asActResume:
			if row.Kind == asKindJob {
				var c replAgentAPI
				if c, err = client(row); err == nil {
					if r.copyAction != nil {
						err = r.copyAction(callCtx, c, row.Agent, row.Job, req.Action)
					} else {
						err = c.Action(callCtx, row.Job, req.Action)
					}
				}
				text = map[string]string{asActSync: "A round starts now.", asActPause: "Paused.", asActResume: "Resumed."}[req.Action]
				if err == nil && req.Action == asActSync && r.driveSync != nil {
					var drives bool
					if drives, err = r.driveSync(callCtx, row.Agent, row.Job); drives {
						text = "The copies start now."
					}
				}
			} else if err = plans(); err == nil {
				if req.Action == asActSync {
					var answer mbSyncAnswer
					answer, err = r.plans.SyncRequest(row.Plan, []string{row.VM})
					text = asSyncText(answer)
					if err == nil && answer.Waiting != "" && !answer.Paused && answer.Queued > 0 {
						err = errors.New(text) // nothing is copied yet, so it isn't done
					}
					if err == nil && answer.Queued == 0 && len(answer.Skipped) > 0 && !strings.HasSuffix(answer.Skipped[0], " is copying now") {
						err = errors.New(text) // it was left out, so it isn't started
					}
				} else {
					// This VM only; the rest of its plan is left as it is.
					var changed []string
					changed, err = r.plans.SetVMPaused(row.Plan, []string{row.VM}, req.Action == asActPause)
					switch {
					case len(changed) == 0:
						text = "It was already " + map[bool]string{true: "paused", false: "running"}[req.Action == asActPause] + "."
					case req.Action == asActPause:
						text = "Paused. The rest of its plan carries on."
					default:
						text = "Resumed. The rest of its plan is left as it was."
					}
				}
			}
		case asActCutover:
			at := times[row.Key]
			immediate := base.IsZero() && !at.After(now().Add(30*time.Second))
			if row.Kind == asKindJob {
				if r.cutoverLock != nil {
					r.cutoverLock.RLock()
				}
				var c replAgentAPI
				started := false
				if c, err = client(row); err == nil && r.cutoverGate != nil {
					err = r.cutoverGate(callCtx, c, row)
				}
				if err == nil && r.takeover != nil {
					// Starting it on another computer has its own time.
					cancel()
					callCtx, cancel = context.WithTimeout(ctx, time.Minute)
					when := at
					if immediate {
						when = time.Time{}
					}
					started, err = r.takeover(callCtx, c, row, when)
				}
				if err == nil {
					switch {
					case started && immediate:
						text = "Cutting over now, with the last copy of its drives."
					case started:
						text = "Cuts over at " + uiWhen(at) + ", with the last copy of its drives."
					case immediate:
						err, text = replCutoverNow(callCtx, c, row.Job, row.JobStatus), "Cutting over now."
					default:
						err, text = c.Schedule(callCtx, row.Job, &at), "Cuts over at "+uiWhen(at)+"."
					}
				}
				if r.cutoverLock != nil {
					r.cutoverLock.RUnlock()
				}
			} else if err = plans(); err == nil {
				if immediate {
					at = now()
					text = "Cutting over now."
				} else {
					text = "Cuts over at " + uiWhen(at) + "."
				}
				err = r.plans.ScheduleCutover(row.Plan, []string{row.VM}, at)
			}
			if row.Wave > 0 && err == nil {
				text = fmt.Sprintf("Wave %d: %s", row.Wave, text)
			}
		case asActResumeCut:
			if err = plans(); err == nil {
				err = r.plans.ResumeCutover(row.Plan, row.VM)
				text = "Resumed; it cuts over now."
			}
		case asActCancelCut:
			if row.Kind == asKindJob {
				var c replAgentAPI
				held := false
				if r.dropTimed != nil {
					held, err = r.dropTimed(callCtx, row.Agent, row.Job)
				}
				if !held && err == nil {
					if c, err = client(row); err == nil {
						err = c.Schedule(callCtx, row.Job, nil)
					}
				}
			} else if err = plans(); err == nil {
				err = r.plans.ScheduleCutover(row.Plan, []string{row.VM}, time.Time{})
			}
			text = "The scheduled cutover is cancelled."
		case asActOldVM:
			err = errors.New("this console cannot change VMware VMs")
			if r.oldVM != nil {
				err = r.oldVM(row.Agent + "|" + row.Job)
			}
			text = "The old VM " + row.OldVM + " is changed as its plan says, or as soon as vCenter is signed in."
		case asActWave:
			if row.Kind == asKindPlan {
				if err = plans(); err == nil {
					err = r.plans.SetWave(row.Plan, []string{row.VM}, req.Wave)
				}
			} else if !waveDone {
				keys := []string{}
				for _, other := range chosen {
					if other.Kind == asKindJob {
						keys = append(keys, other.Agent+"|"+other.Job)
					}
				}
				waveDone = true
				if r.waves == nil {
					err = errors.New("waves cannot be saved on this computer")
				} else {
					err = r.waves.Set(keys, req.Wave)
				}
			}
			text = "Wave " + fmt.Sprint(req.Wave) + "."
			if req.Wave == 0 {
				text = "No wave."
			}
		case asActTest, asActEndTest:
			cancel()
			callCtx, cancel = context.WithTimeout(ctx, 15*time.Minute)
			if row.Kind == asKindJob {
				if req.Action == asActTest {
					if r.testJob == nil {
						err = errors.New("test failovers from replication copies run on the Hyper-V host that receives them")
					} else {
						err, text = r.testJob(callCtx, row, req.TestSwitch), "The test VM "+row.Name+"-TEST is running from the copies, with "+map[bool]string{true: "its adapters disconnected.", false: "its adapters on " + req.TestSwitch + "."}[req.TestSwitch == ""]
					}
				} else if r.endTestJob == nil {
					err = errors.New("end the test on the Hyper-V host that runs it")
				} else {
					err, text = r.endTestJob(callCtx, row), "The test VM and its test disks are removed; replication carries on."
				}
			} else if err = plans(); err == nil {
				if req.Action == asActTest {
					err, text = r.plans.StartTest(callCtx, row.Plan, row.VM), "The test VM "+row.Name+"-TEST is running on differencing disks."
				} else {
					err, text = r.plans.EndTest(callCtx, row.Plan, row.VM), "The test VM is removed; syncs carry on."
				}
			}
		case asActCreateJob:
			var c replAgentAPI
			if c, err = client(row); err == nil {
				var disks []replDiskInfo
				if disks, err = c.Disks(callCtx); err == nil {
					var spec replJobSpec
					tmpl := req.Template
					if tmpl.ServicesByAgent != nil {
						services, present := tmpl.ServicesByAgent[row.Agent]
						if !present {
							err = errors.New("review service choices for this source before creating its job")
							break
						}
						tmpl.StopServices = append([]string(nil), services...)
					}
					if err = checkCutoverServices(tmpl.StopServices); err != nil {
						break
					}
					spec, err = asJobSpec(row.Name, disks, tmpl)
					if err == nil {
						if tmpl.NoStopsByAgent[row.Agent] && len(spec.StopServices) == 0 {
							spec.NoStopFor = row.Agent
						}
						err = mcBeforeSave(callCtx, c, spec)
					}
					if err == nil && req.Template.Local {
						if r.localReceiver == nil {
							err = errors.New("this computer cannot receive the copies")
						} else {
							spec.Receiver, err = r.localReceiver(row, req.Template.Folder)
						}
					}
					if err == nil {

						var kept replJobView
						if kept, err = c.SaveJob(callCtx, spec); err == nil {
							if dropped := replSettingsNotKept(spec, kept.Spec); len(dropped) > 0 {
								text = replNotKeptText(dropped, "")
								break
							}
							text = fmt.Sprintf("Job saved: %s to the receiver. The first round starts within a few seconds.", vmPlural(len(spec.Disks), "disk", "disks"))
						}
					}
				}
			}
		default:
			err = errors.New("unknown action")
		}
		cancel()
		add(row, err, text)
	}
	return results
}

// asCheckConfirm checks a changing bulk action's typed confirmation: the
// number of servers it applies to.
func asCheckConfirm(action, typed string, count int) error {
	switch action {
	case asActCutover, asActTest, asActEndTest, asActResumeCut:
	default:
		return nil
	}
	if strings.TrimSpace(typed) != fmt.Sprint(count) {
		return fmt.Errorf("type %d, the number of servers this %s applies to, to confirm", count, strings.ToLower(asActionLabels[action]))
	}
	return nil
}

// asFailoverRequest is the test VM for a replication job's copies: the
// job's disks in order (system disk first), the source machine's shape
// when it was recorded, adapters disconnected unless a test switch is set.
func asFailoverRequest(row asRow, job replJobView, copies []replCopyInfo, testSwitch string) (replFailoverRequest, error) {
	byName := map[string]replCopyInfo{}
	for _, c := range copies {
		byName[strings.ToLower(c.Name)] = c
	}
	r := replFailoverRequest{wholeJob: true, Mode: "test", Name: row.Name + "-TEST", Switch: testSwitch, Start: true, CPUs: 2, MemoryMB: 4096}
	chosen := []replCopyInfo{}
	for _, d := range job.Spec.Disks {
		c, ok := byName[strings.ToLower(d.Target)]
		if !ok {
			return r, fmt.Errorf("%s is not among the copies on this host; run the test on the Hyper-V host that receives this job", d.Target)
		}
		chosen = append(chosen, c)
		r.Copies = append(r.Copies, c.Name)
	}
	if err := replCheckCopies(chosen); err != nil {
		return r, err
	}
	r.Generation = chosen[0].Generation
	if r.Generation == 0 {
		return r, fmt.Errorf("%s is not a finished copy yet", chosen[0].Name)
	}
	if m := chosen[0].Machine; m != nil {
		if m.CPUs > 0 {
			r.CPUs = m.CPUs
		}
		if m.MemoryMB > 0 {
			r.MemoryMB = m.MemoryMB
		}
		r.Adapters = m.Adapters
	}
	if r.Generation == 2 {
		r.SecureBoot = "windows"
		if m := chosen[0].Machine; m != nil && strings.EqualFold(m.OS, "linux") {
			r.SecureBoot = "linux"
		}
	} else {
		r.SecureBoot = "off"
	}
	return r, nil
}

// asConsole is one console a row offers, labelled for its button.
type asConsole struct {
	Label  string        `json:"label"`
	Target consoleTarget `json:"target"`
	// FindPlan and FindVM mark a plan's test VM: the page reads it through
	// the plan first (its ID may not be recorded yet, or it may be off).
	FindPlan string `json:"findPlan,omitempty"`
	FindVM   string `json:"findVm,omitempty"`
	Error    string `json:"error,omitempty"`
}

// asConsolesFor lists the consoles of a row: the source VM from the open
// inventory (VMware, or Hyper-V on the inventory's host), then for a plan VM
// the Hyper-V VM made at cutover and a running test VM, on the plan's host.
func asConsolesFor(row asRow, in asInput) []asConsole {
	var list []asConsole
	if row.VM != "" && in.Inventory != nil {
		for _, vm := range in.Inventory.VMs {
			if vm.ID != row.VM {
				continue
			}
			target := consoleTarget{Platform: "vmware", ID: vm.ID, Name: vm.Name}
			if vm.Source == "hyperv" {
				target.Platform, target.Host = "hyperv", in.Inventory.Server
			}
			if row.State != asCutOver || vm.Source == "hyperv" {
				list = append(list, asConsole{Label: "Source", Target: target})
			}
			break
		}
	}
	if row.Kind == asKindPlan {
		for _, plan := range in.Plans {
			if plan.ID != row.Plan {
				continue
			}
			host := firstNonEmpty(plan.Settings.Node, plan.Settings.RemoteHost)
			for _, vm := range plan.VMs {
				if vm.ID != row.VM {
					continue
				}
				if vm.HyperVID != "" {
					list = append(list, asConsole{Label: "New VM", Target: consoleTarget{Platform: "hyperv", ID: vm.HyperVID, Name: vm.Name, Host: host}})
				}
				if vm.Test != nil {
					list = append(list, asConsole{Label: "Test VM", Target: consoleTarget{Platform: "hyperv", ID: vm.Test.VMID, Name: vm.Test.Name, Host: host},
						FindPlan: plan.ID, FindVM: vm.ID, Error: vm.Test.Error})
				}
			}
		}
	}
	return list
}

// asCutoverReason says which step a plan VM's cutover is on.
func asCutoverReason(live *mbLiveView) string {
	if live != nil {
		switch live.Phase {
		case "shutdown":
			return "The guest is being shut down before the final copy."
		case "verify":
			return fmt.Sprintf("The final copy is done; the new disks are being read back and checked (%d%%).", live.VerifyPercent)
		case "create":
			return "The final copy is verified; the new VM is being created."
		case "snapshot", "cleanup":
			what := "vSphere is taking the round's snapshot"
			if live.Phase == "cleanup" {
				what = "vSphere is removing the round's snapshot"
			}
			if live.StagePercent >= 0 {
				return fmt.Sprintf("%s (%d%%).", what, live.StagePercent)
			}
			return what + "."
		}
	}
	return "The guest is shut down and the final copy is running."
}

// asNoteCopiesEnded marks a job that replicates while nothing copies its
// drives, because they had their last copy.
func asNoteCopiesEnded(rows []asRow, plan *vsPlan, cut *lcView) {
	if !vsCopiesEnded(plan) || plan.Agent == "" || plan.Job == "" || cut != nil && cut.Job == plan.Job && (cut.Running || cut.Paused != nil) {
		return
	}
	for i := range rows {
		r := &rows[i]
		if r.Kind != asKindJob || r.Agent != plan.Agent || r.Job != plan.Job {
			continue
		}
		switch r.State {
		case asFinished, asCutOver, asCuttingOver, asPaused, asUnreachable, asChecking, asTesting, asRolledBack:
			continue
		}
		if r.StateText == asCutoverStopped {
			continue
		}
		r.CopiesEnded = true
		if cut.calledOff(r.Job) {
			r.Reason = "The old server came back before the failover finished, so nothing was taken over. Start drive copies in the job's details goes on copying from it."
		} else if r.Reason == "" {
			r.Reason = "The drives had their last copy, so nothing copies them now. Start them again in the job's details; Cut over also copies them again."
		}
	}
}

// asNoteCutOpen corrects the rows of jobs whose old server had its final round
// while the cutover on the target server is not finished: it still runs, or it
// stopped on the way. Neither is "Cut over" (rule 684). Job IDs are unique; the
// agent's record can be another one, on another computer or paired again.
func asNoteCutOpen(rows []asRow, cuts []*lcView) {
	for i := range rows {
		r := &rows[i]
		if r.Kind != asKindJob || r.State != asCutOver {
			continue
		}
		var cut *lcView
		for _, c := range cuts {
			if c != nil && c.Job != "" && c.Job == r.Job && (cut == nil || c.Started.After(cut.Started)) {
				cut = c
			}
		}
		if cut == nil || cut.Done || !cut.RolledBack.IsZero() {
			continue
		}
		if cut.Running {
			r.State, r.StateText = asCuttingOver, asStateText[asCuttingOver]
			r.Reason = "The old server sent its last changes. The target server still works on the cutover."
			continue
		}
		if cut.Error == "" && cut.Paused == nil {
			continue
		}
		at := ""
		for _, s := range cut.Steps {
			if s.State == "failed" {
				at = " at: " + s.Title
			}
		}
		r.State, r.StateText = asFailed, asCutoverStopped
		r.Reason = strings.TrimSpace("The cutover stopped" + at + ". The old server's services stay stopped until you continue the cutover or roll it back in the job's details. " + cut.Error)
	}
}

// asNoteRestart marks the job whose target server is prepared and waits for a
// person's restart: both servers are out of service until then (rule 478).
func asNoteRestart(rows []asRow, cut *lcView) {
	if cut == nil || !cut.Armed && !cut.Disarmed || !lcWaitsForRestart(cut) {
		return
	}
	for i := range rows {
		if r := &rows[i]; r.Kind == asKindJob && r.Job == cut.Job && (cut.Agent == "" || r.Agent == cut.Agent) {
			r.RestartReady = true
			r.Reason = "The target server is prepared to start as the old server and waits for its restart. The old server's services stay stopped until then. Open the job and choose Restart."
		}
	}
}

// asNotePassword marks the job whose drive copies wait for a password, so it
// is typed well before the cutover and not discovered at it (rule 377).
func asNotePassword(rows []asRow, plan *vsPlan, held bool) {
	if held || plan == nil || strings.TrimSpace(plan.User) == "" || vsDriveNames(plan) == "" || plan.Agent == "" || plan.Job == "" {
		return
	}
	for i := range rows {
		r := &rows[i]
		if r.Kind != asKindJob || r.Agent != plan.Agent || r.Job != plan.Job || r.State == asFinished || r.State == asCutOver || r.State == asCuttingOver || r.StateText == asCutoverStopped || r.CopiesEnded {
			continue
		}
		r.PasswordFor = strings.TrimSpace(plan.User)
		if r.Reason == "" {
			r.Reason = "The drive copies need the password of " + r.PasswordFor + " again: it is not held any more, or the old server refused it. Type it in the job's details."
		}
	}
}

// mbNotStartedPattern matches cutNotStarted in index.html: some reasons begin
// with it, others end "..., so the cutover did not start and nothing was
// changed".
var mbNotStartedPattern = regexp.MustCompile(`(?i)(^the|, so (the|this|its)) cutover did not start`)

// mbCutoverStopped is a cutover that stopped before the old VM was shut
// down, until the next sync (mpCutStopped in index.html, rule 611).
func mbCutoverStopped(vm *mbVM) bool {
	return vm.State == mbFailed && vm.CutoverWhy != "" && vm.CutoverWhy == vm.Error
}

// mbCutoverNotStarted is a cutover that was refused before it touched the
// old server, such as a host without the memory for the new VM.
func mbCutoverNotStarted(text string) bool {
	return mbNotStartedPattern.MatchString(text)
}
