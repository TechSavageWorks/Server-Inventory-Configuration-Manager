// Package screens builds the native window's screens from the same /api/
// answers the page reads (docs/NATIVE_UI.md). Each screen keeps the page's
// own rules, ported function by function and named after them.
package screens

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// JobRow is one row of GET /api/servers (allservers.go asRow): the fields
// the Jobs list, its stage tiles and its details pane read.
type JobRow struct {
	Key       string    `json:"key"`
	Kind      string    `json:"kind"`
	Method    string    `json:"method"`
	Name      string    `json:"name"`
	Detail    string    `json:"detail"`
	Roles     []string  `json:"roles"`
	RoleWhy   string    `json:"roleWhy"`
	Found     []RoleHit `json:"found"`
	State     string    `json:"state"`
	StateText string    `json:"stateText"`
	Reason    string    `json:"reason"`
	// History is the key of a one-off task's record in History, and Check
	// says in a few words what it left to check (rule 548).
	History        string `json:"history"`
	Check          string `json:"check"`
	Percent        int    `json:"percent"`
	BytesRead      int64  `json:"bytesRead"`
	BytesPerSecond int64  `json:"bytesPerSecond"`
	// Measured is the speed worked out from successive reads of the list
	// when the method reports none (asMeasure).
	Measured      float64        `json:"-"`
	SecondsLeft   int64          `json:"secondsLeft"`
	Phase         string         `json:"phase"`
	Seeded        bool           `json:"seeded"`
	Live          any            `json:"live"`
	SourceSupport *SourceSupport `json:"sourceSupport"`
	// Source is a plan VM's platform; empty is VMware.
	Source   string `json:"source"`
	LastSync string `json:"lastSync"`
	// Failover is an agent job's failover monitoring when it needs to be
	// seen (Network check, Server unreachable), FailoverWhy the sentence.
	Failover       string `json:"failover"`
	FailoverWhy    string `json:"failoverWhy"`
	NextSync       string `json:"nextSync"`
	Wave           int    `json:"wave"`
	CutoverAt      string `json:"cutoverAt"`
	CutOver        string `json:"cutOver"`
	CutoverBlocked string `json:"cutoverBlocked"`
	Attention      string `json:"attention"`
	// PasswordFor is the account whose password the drive copies need again;
	// CopiesEnded says the drives had their last copy (rule 377).
	PasswordFor string `json:"passwordFor"`
	CopiesEnded bool   `json:"copiesEnded"`
	// RestartReady: its cutover prepared the target and left the restart to
	// a person (rule 478).
	RestartReady bool `json:"restartReady"`
	// StillOn: the old server should have shut down after its cutover and
	// did not (rule 686).
	StillOn bool `json:"stillOn"`
	// BackOn: it went off and was turned on again (rule 698).
	BackOn bool `json:"backOn"`
	// JobName is the job's own name when its server has several jobs, and
	// DiskPick what New migration chose for a conversion that has not run
	// (rule 684).
	JobName  string    `json:"jobName"`
	DiskPick *DiskPick `json:"diskPick"`
	// CutoverMissed says why a set cutover did not happen (rule 399).
	CutoverMissed string `json:"cutoverMissed"`
	// OldVM is the powered-off old VMware VM that waits for a person, and
	// OldVMFix what the press does (rule 409).
	OldVM    string `json:"oldVM"`
	OldVMFix string `json:"oldVMFix"`
	Host     string `json:"host"`
	OS       string `json:"os"`
	Agent    string `json:"agent"`
	Job      string `json:"job"`
	Plan     string `json:"plan"`
	VM       string `json:"vm"`
	// UsableAt is the newest whole copy a test or cutover can start
	// from; EarlierPoints counts the older recovery points (usableBadge).
	UsableAt      string `json:"usableAt"`
	EarlierPoints int    `json:"earlierPoints"`
	// NoWholeCopy: a sync stopped after it had written into the copies, so
	// nothing can start from them now.
	NoWholeCopy bool `json:"noWholeCopy"`
	// Leftover is a VM of the plan VM's new name already on the host.
	Leftover *Leftover `json:"leftover"`
	// RolledBack is a plan VM's rollback while it is held.
	RolledBack *PlanRollback `json:"rolledBack"`
	// Down is a stopped cutover that may have left the server off.
	Down *PlanDown `json:"down"`
	// Placement is where a plan VM can start when no host had room;
	// Rebalance is a Make room run on it.
	Placement *Placement `json:"placement"`
	// Paused: its plan or the row itself is paused (rule 682).
	Paused    bool          `json:"paused"`
	Rebalance *RebalanceRun `json:"rebalance"`
	// Work, PlanHint, PlanTone and PlanTitle are a plan VM's own running
	// work and few words (rowWork, mpRowHint), filled from /api/plans.
	Work      *Step  `json:"-"`
	PlanHint  string `json:"-"`
	PlanTone  string `json:"-"`
	PlanTitle string `json:"-"`
	rollsNow  bool
	// mayBeDown is asBackOpen: cut over, but its roll back did not finish.
	mayBeDown bool
	// boxActs keeps the rolled-back box's buttons in it, where there are no Tasks.
	boxActs    bool
	Actions    []string    `json:"actions"`
	Customer   string      `json:"customer"`
	Group      string      `json:"group"`
	GroupName  string      `json:"groupName"`
	PlanName   string      `json:"planName"`
	Recovery   *RpRecovery `json:"recovery"`
	BytesTotal int64       `json:"bytesTotal"`
	LagSeconds int64       `json:"lagSeconds"`
	Tested     bool        `json:"tested"`
	Readiness  *struct {
		Decision string `json:"decision"`
		Summary  string `json:"summary"`
		Fix      string `json:"fix"`
	} `json:"readiness"`
	JobStatus *JobStatus `json:"jobStatus"`
	LastRound *readRound `json:"lastRound"`
	// LimitMinutes is how old a copy may get (the sync interval).
	LimitMinutes int `json:"limitMinutes"`
	// Consoles are the row's consoles as the server found them
	// (asConsolesFor): the source, the new VM and the test VM.
	Consoles []struct {
		Label    string        `json:"label"`
		Target   ConsoleTarget `json:"target"`
		FindPlan string        `json:"findPlan"`
		FindVM   string        `json:"findVm"`
	} `json:"consoles"`
}

// RoleHit is a detected server role (vmroles.go vmRoleHit).
type RoleHit struct {
	Role     string `json:"role"`
	Evidence string `json:"evidence"`
}

// JobsState is the whole GET /api/servers answer the Jobs screen uses.
type JobsState struct {
	OK    bool     `json:"ok"`
	Rows  []JobRow `json:"rows"`
	Error string   `json:"error"`
	// Local is this computer as a replication target (replLocalState).
	Local *LocalReceiver `json:"local"`
	// HyperVHere, IsAdministrator and Bulk are what New migration's
	// servers flow reads (nwAs).
	HyperVHere      bool      `json:"hyperVHere"`
	IsAdministrator *bool     `json:"isAdministrator"`
	Bulk            *JobsBulk `json:"bulk"`
	Summary         struct {
		Total int `json:"total"`
		// States counts the rows by state (asBadge).
		States map[string]int `json:"states"`
		// Plans are the groups of the list (rule 207).
		Plans []JobsPlan `json:"plans"`
	} `json:"summary"`
}

// JobsPlan is one plan of the list (asPlanGroup): migration plans come
// first, then replication plans by name.
type JobsPlan struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is replication or migration (asPlanOpen).
	Kind  string `json:"kind"`
	Count int    `json:"count"`
	Done  int    `json:"done"`
	// Worst is the state of the plan's row that needs attention first.
	Worst string `json:"worst"`
	// WorstText names it when its own name would say too much: every failed
	// row is a cutover that did not start (rule 596).
	WorstText string `json:"worstText"`
}

// Stage is one tile of the stage strip (AS_STAGES).
type Stage struct{ ID, Filter, Label, Sub, Title string }

// Stages mirrors the page's AS_STAGES (checked by a test).
var Stages = []Stage{
	{"all", "all", "All", "Every server in queue", "Show every server, VM and job"},
	{"discover", "stage:discover", "Discover", "Inventory & checks", "Read in Discovery or with an agent installed, and nothing moves it yet"},
	{"plan", "stage:plan", "Plan", "Target & disk map", "In a plan or job whose first copy has not started"},
	{"replicate", "stage:replicate", "Replicate", "Initial & delta copy", "Initial copy, syncing, in sync, behind or paused"},
	{"cutover", "stage:cutover", "Cut over", "Switch to target", "Testing, cutover scheduled, cutting over or rolled back"},
	{"verify", "stage:verify", "Verify", "Boot & service check", "Cut over or finished: checks and fix-up after the move"},
	{"attention", "bucket:attention", "Needs you", "Nothing needs you", "Failed, not answering, behind, rolled back, paused or blocked"},
}

// StageOrder is AS_STAGE_ORDER, the six-step bar's first five steps.
var StageOrder = []string{"discover", "plan", "replicate", "cutover", "verify"}

// StageLabel is AS_STAGE_LABEL.
var StageLabel = map[string]string{"discover": "Discover", "plan": "Plan", "replicate": "Replicate", "cutover": "Cut over", "verify": "Verify"}

// buckets are AS_BUCKETS' states (asBucketFor).
var buckets = []struct {
	id     string
	states []string
}{
	{"active", []string{"seeding", "syncing", "cuttingover", "running"}},
	{"ready", []string{"insync", "atcutover"}},
	{"attention", []string{"failed", "unreachable", "behind", "rolledback", "paused"}},
	{"testing", []string{"testing", "scheduled"}},
	{"done", []string{"cutover", "finished"}},
}

var zeroTime = regexp.MustCompile(`^0001-`)

// rpTime is the page's rpTime: a time, or "" for none or Go's zero time.
func rpTime(t string) string {
	if t == "" || zeroTime.MatchString(t) {
		return ""
	}
	return t
}

// Scheduled is asScheduled: a cutover is set and has not happened.
func Scheduled(r JobRow) bool { return rpTime(r.CutoverAt) != "" && r.State != "cutover" }

// BucketFor is asBucketFor.
func BucketFor(state string) string {
	if state == "" || state == "all" {
		return "all"
	}
	for _, b := range buckets {
		for _, s := range b.states {
			if s == state {
				return b.id
			}
		}
	}
	return ""
}

// BucketMatches is asBucketMatchesRow.
func BucketMatches(id string, r JobRow) bool {
	if id == "" || id == "all" {
		return true
	}
	if id == "testing" {
		return r.State == "testing" || Scheduled(r)
	}
	// A task that someone stopped has nothing to fix.
	if id == "attention" && r.Kind == "task" && r.StateText == "Stopped" {
		return false
	}
	return BucketFor(r.State) == id
}

// StageOf is asStageOf: the stage a row is in.
func StageOf(r JobRow) string {
	s := r.State
	switch {
	case s == "notconfigured" || s == "agent":
		return "discover"
	case s == "unreachable":
		if r.Job != "" {
			return "replicate"
		}
		return "discover"
	case s == "cutover" || s == "finished":
		return "verify"
	case s == "testing" || s == "cuttingover" || s == "rolledback":
		return "cutover"
	case Scheduled(r):
		return "cutover"
	case s == "failed":
		if rpTime(r.CutOver) != "" {
			return "verify"
		}
		return "replicate"
	case s == "seeding" && !r.Seeded && r.Live == nil && r.BytesRead <= 0 && r.Percent <= 0:
		return "plan"
	}
	return "replicate"
}

// NeedsYou is asNeedsYou.
func NeedsYou(r JobRow) bool {
	return BucketMatches("attention", r) || r.CutoverBlocked != "" || r.CutoverMissed != "" || r.Attention != "" || r.PasswordFor != "" || r.CopiesEnded || r.RestartReady || r.StillOn
}

// TileMatch is asTileMatchV3 for a filter value.
func TileMatch(filter string, r JobRow) bool {
	switch {
	case filter == "" || filter == "all":
		return true
	case strings.HasPrefix(filter, "stage:"):
		return StageOf(r) == filter[6:]
	case filter == "bucket:attention":
		return NeedsYou(r)
	case strings.HasPrefix(filter, "bucket:"):
		return BucketMatches(filter[7:], r)
	case filter == "scheduled":
		return Scheduled(r)
	}
	return r.State == filter
}

// TextMatch is asMatches' text test.
func TextMatch(text string, r JobRow) bool {
	if text == "" {
		return true
	}
	hay := strings.ToLower(strings.Join([]string{r.Name, r.Detail, r.Host, r.Method, r.StateText, r.Customer, r.GroupName}, " "))
	return strings.Contains(hay, strings.ToLower(text))
}

// MethodMatch is asMatches' "Moved by" test.
func MethodMatch(method string, r JobRow) bool {
	if method == "" {
		return true
	}
	if method == "job" {
		return r.Kind == "job" || r.Kind == "agent"
	}
	return r.Kind == method
}

var (
	reScale   = regexp.MustCompile(`(?i)scale`)
	reNutanix = regexp.MustCompile(`(?i)nutanix`)
	reProxmox = regexp.MustCompile(`(?i)proxmox`)
)

// DiskPick is what was chosen for a disk conversion before it runs.
type DiskPick struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Format   string `json:"format"`
	Verify   *bool  `json:"verify"`
	Platform string `json:"platform"`
}

// HowText is asHowText: the source side and the target.
func HowText(r JobRow) string {
	t := ""
	switch r.Kind {
	case "plan":
		from := map[string]string{"hyperv": "Hyper-V", "proxmox": "Proxmox", "kvm": "KVM", "nutanix": "Nutanix", "hypercore": "Scale"}[r.Source]
		if from == "" {
			from = "vCenter"
		}
		t = from + " → Hyper-V"
	case "job":
		target := "Hyper-V"
		switch {
		case reScale.MatchString(r.Detail):
			target = "Scale"
		case reNutanix.MatchString(r.Detail):
			target = "Nutanix"
		case reProxmox.MatchString(r.Detail):
			target = "Proxmox"
		}
		t = "Agent → " + target
	case "move":
		t = "Hyper-V → Hyper-V"
	case "vm":
		t = "Not set up"
		if r.State == "cutover" || r.State == "rolledback" {
			t = "Already moved"
		}
	default:
		t = r.Method
	}
	if t == "" {
		return r.Method
	}
	return t
}

// WaveText is asWaveText.
func WaveText(r JobRow, st *JobsState) string {
	var parts []string
	if r.Wave != 0 {
		parts = append(parts, fmt.Sprintf("Wave %d", r.Wave))
	}
	who := r.PlanName
	if who == "" && r.Group != "" && st != nil {
		for _, p := range st.Summary.Plans {
			if p.ID == r.Group {
				who = p.Name
				break
			}
		}
	}
	if who != "" && !strings.HasPrefix(who, "Wave ") {
		parts = append(parts, who)
	}
	return strings.Join(parts, " · ")
}

// FmtWhen is fmtWhen with {today:true} when today is set: local time, the date only when it is not today.
func FmtWhen(t string, now time.Time, today bool) string {
	when, err := time.Parse(time.RFC3339Nano, t)
	if err != nil || rpTime(t) == "" {
		return ""
	}
	when = when.In(now.Location())
	clock := clockOf(when, false)
	y1, m1, d1 := when.Date()
	y2, m2, d2 := now.Date()
	if today && y1 == y2 && m1 == m2 && d1 == d2 {
		return clock
	}
	return fmt.Sprintf("%04d-%02d-%02d %s", y1, int(m1), d1, clock)
}

// LastText is the Last copy column's words.
func LastText(r JobRow, now time.Time) string {
	if rpTime(r.LastSync) != "" {
		return FmtWhen(r.LastSync, now, true)
	}
	if r.Kind == "plan" || r.Kind == "job" {
		if r.Recovery != nil {
			return "Unknown"
		}
		return "Never"
	}
	return ""
}

// StageCounts is asRenderKpiSummary's counting: rows per stage, rows that
// need you per stage, and whether any row failed.
func StageCounts(rows []JobRow, total int) (counts, need map[string]int, failed bool) {
	counts, need = map[string]int{}, map[string]int{}
	for _, r := range rows {
		st := StageOf(r)
		counts["all"]++
		counts[st]++
		if NeedsYou(r) {
			counts["attention"]++
			need[st]++
		}
		if r.State == "failed" {
			failed = true
		}
	}
	if len(rows) == 0 && total > 0 {
		counts["all"] = total
	}
	return counts, need, failed
}

// LocalReceiver is replLocalState: the receiver on this computer.
type LocalReceiver struct {
	HyperV        bool   `json:"hyperV"`
	Computer      string `json:"computer"`
	Running       bool   `json:"running"`
	Port          int    `json:"port"`
	Folder        string `json:"folder"`
	DefaultFolder string `json:"defaultFolder"`
	// Addresses are this computer's own addresses (rpIsLocalAddress).
	Addresses []string `json:"addresses"`
}
