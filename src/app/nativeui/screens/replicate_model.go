package screens

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The Replicate servers screen (#tabReplication) reads GET /api/repl/state:
// every source agent with its jobs, the paired target services and the
// summary counts. These are the fields the page reads.

// RpFull is /api/repl/state.
type RpFull struct {
	Pushing         bool            `json:"pushing"`
	PushLog         []string        `json:"pushLog"`
	PushResults     []RpPushResult  `json:"pushResults"`
	Serial          int             `json:"serial"`
	IsAdministrator bool            `json:"isAdministrator"`
	Error           string          `json:"error"`
	DefaultPort     int             `json:"defaultPort"`
	Computer        string          `json:"computer"`
	ConsoleVersion  string          `json:"consoleVersion"`
	Agents          []RpAgentRow    `json:"agents"`
	Summary         RpSummary       `json:"summary"`
	Targets         []RpTargetRow   `json:"targets"`
	AgentUpdates    RpAgentUpdates  `json:"agentUpdates"`
	Isolation       []RvRecord      `json:"isolation"`
	Local           json.RawMessage `json:"local"`
	// Here is this computer's own agent service (replAgentHere).
	Here struct {
		Installed bool `json:"installed"`
		Running   bool `json:"running"`
		Port      int  `json:"port"`
	} `json:"here"`
	Seed      json.RawMessage      `json:"seed"`
	Readiness map[string]RdyResult `json:"readiness"`
	// Monitors is each job's failover monitoring ("agent|job", rmView).
	Monitors map[string]RmView `json:"monitors"`
	// Uninstall is the agent removal in progress or just ended.
	Uninstall *RpUninstall `json:"uninstall"`
	Now       string       `json:"now"`
	// HeldAccount, DriveAccount and RememberedAccounts name the domain
	// accounts Pair again and Update agent can use (names only).
	HeldAccount        *RpAccount  `json:"heldAccount"`
	DriveAccount       *RpAccount  `json:"driveAccount"`
	RememberedAccounts []RpAccount `json:"rememberedAccounts"`
}

// RpAccount is a held or remembered account: its agent, user and server.
type RpAccount struct {
	Agent  string `json:"agent"`
	User   string `json:"user"`
	Source string `json:"source"`
}

// RpPushResult is one server an agent install reached.
type RpPushResult struct {
	Host  string `json:"host"`
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	// Waiting: a copy round runs there, so the agent is updated by itself
	// in the next pause between two rounds (rule 375).
	Waiting bool `json:"waiting"`
	// HostKey is a Linux server's SSH key waiting to be trusted; Changed
	// says it differs from the one trusted before.
	HostKey any  `json:"hostKey,omitempty"`
	Changed bool `json:"changed"`
}

// RpAgentUpdates is the agent update the console is running or holding.
type RpAgentUpdates struct {
	Running string                         `json:"running"`
	Waiting map[string]struct{ At string } `json:"waiting"`
	Errors  map[string]string              `json:"errors"`
}

// RpSummary is replSummary.
type RpSummary struct {
	Agents      int `json:"agents"`
	Unreachable int `json:"unreachable"`
	Jobs        int `json:"jobs"`
	Healthy     int `json:"healthy"`
	Behind      int `json:"behind"`
	Failing     int `json:"failing"`
	Paused      int `json:"paused"`
	CutOver     int `json:"cutOver"`
	Alerts      int `json:"alerts"`
}

// RpAgentRow is replAgentRow: one source server's agent.
type RpAgentRow struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Address      string `json:"address"`
	Thumbprint   string `json:"thumbprint"`
	OS           string `json:"os"`
	Pushed       bool   `json:"pushed"`
	DirectUpdate bool   `json:"directUpdate"`
	Live         RpLive `json:"live"`
	// Features are the settings this agent supports (mcFeature).
	Features []RpFeature `json:"features"`

	// flow is what this computer's receiver takes in from it (attachFlows).
	flow *rpFlow
	// cutRuns: a cutover of one of its jobs runs, which shuts it down itself,
	// so no answer is no fault then (attachFlows, rule 671), nor while the
	// new server waits for its restart: starting the old one ends that.
	cutRuns bool
}

// RpFeature is mcFeature: a setting, the version that first had it and
// whether this agent or target supports it (yes, no or unknown).
type RpFeature struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Minimum string `json:"minimum"`
	Support string `json:"support"`
}

// RpLive is replAgentLive.
type RpLive struct {
	LastContact string `json:"lastContact"`
	Reachable   bool   `json:"reachable"`
	// Pending: not asked yet since the application started, so nothing says
	// that it does not answer (rule 381).
	Pending      bool      `json:"pending"`
	Error        string    `json:"error"`
	Hint         string    `json:"hint"`
	LastStop     string    `json:"lastStop"`
	Version      string    `json:"version"`
	Computer     string    `json:"computer"`
	Platform     string    `json:"platform"`
	DirectUpdate bool      `json:"directUpdate"`
	Jobs         []RpJob   `json:"jobs"`
	Alerts       []RpAlert `json:"alerts"`
	// TellsMoved: the agent says which moves the server came from; MovedFor
	// lists them, so an empty one is the old server itself (rule 446).
	TellsMoved bool     `json:"tellsMoved"`
	MovedFor   []string `json:"movedFor"`
	// Observed is when this console last heard the agent's status.
	Observed string `json:"observed"`
}

// RpAlert is replAlert.
type RpAlert struct {
	ID      int    `json:"id"`
	Time    string `json:"time"`
	Job     string `json:"job"`
	JobName string `json:"jobName"`
	Level   string `json:"level"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Cleared bool   `json:"cleared"`
}

// RpJob is replJobView.
type RpJob struct {
	Spec         RpSpec      `json:"spec"`
	Status       RpStatus    `json:"status"`
	RPOSeconds   int64       `json:"rpoSeconds"`
	IdleSeconds  int64       `json:"idleSeconds"`
	Recovery     *RpRecovery `json:"recovery"`
	FailedOverAt string      `json:"failedOverAt"`
	// TimedCutover is the time a live move's target keeps (rule 386).
	TimedCutover *RpTimed `json:"timedCutover"`
	// RecoveryTracking is set when the job can verify its primary copy.
	RecoveryTracking bool `json:"recoveryTracking"`
	CutoverOwner     *struct {
		Console      string `json:"console"`
		You          bool   `json:"you"`
		Stale        bool   `json:"stale"`
		QuietSeconds int64  `json:"quietSeconds"`
	} `json:"cutoverOwner"`

	// files and mixed are the drive plan's summary (attachDrives).
	files, mixed *rpDrives
	// flow is what arrives from its server now (attachFlows).
	flow *rpFlow
	// away: the job waits for an agent that does not answer (rpAway).
	// awayText says so in words (rpAwayText), whatever the job's state is.
	away     bool
	awayText string
	// offline: its agent was asked and does not answer, whatever the job does.
	offline bool
	// calledOff: its failover ended as the old server came back (rule 710).
	calledOff bool
	// cutPart is rpCutPart: the old server's part of the move is done and the
	// new server's is not: "running", "stopped" or "" (rule 749).
	cutPart string
	// cutRuns: a cutover runs, which resumes a paused job itself, so nothing
	// offers Resume meanwhile (rpCutRunsJob, rule 675).
	cutRuns bool
}

// RpSpec is replJobSpec.
type RpSpec struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	ReturnID             string            `json:"returnID"`
	FirstRoundAt         string            `json:"firstRoundAt"`
	ReviewOnInterrupt    bool              `json:"reviewOnInterrupt"`
	Disks                []RpDiskMap       `json:"disks"`
	Receiver             RpReceiver        `json:"receiver"`
	Also                 []json.RawMessage `json:"also"`
	IntervalMinutes      int               `json:"intervalMinutes"`
	Throttle             RpThrottle        `json:"throttle"`
	Compress             bool              `json:"compress"`
	CompressLevel        string            `json:"compressLevel"`
	AllowLive            bool              `json:"allowLive"`
	FixedDisks           bool              `json:"fixedDisks"`
	RPOMinutes           int               `json:"rpoMinutes"`
	NoStopFor            string            `json:"noStopFor"`
	StopServices         []string          `json:"stopServices"`
	ShutdownAfterCutover bool              `json:"shutdownAfterCutover"`
	KeepSharesWritable   bool              `json:"keepSharesWritable"`
	FullReadAtCutover    bool              `json:"fullReadAtCutover"`
	RescanFirst          bool              `json:"rescanFirst"`
	KeepJournalSize      bool              `json:"keepJournalSize"`
	CutoverAt            string            `json:"cutoverAt"`
	FilesOnly            bool              `json:"filesOnly"`
	Local                bool              `json:"local"`
	Space                *RpSpace          `json:"space"`
}

// RpDiskMap is replDiskMap.
type RpDiskMap struct {
	Source       string `json:"source"`
	Target       string `json:"target"`
	TargetDevice string `json:"targetDevice,omitempty"`
	Size         int64  `json:"size,omitempty"`
	Serial       string `json:"serial,omitempty"`
}

// RpReceiver is replReceiverLink.
type RpReceiver struct {
	Address    string      `json:"address"`
	Thumbprint string      `json:"thumbprint"`
	Alternates []string    `json:"alternates,omitempty"`
	Then       *RpReceiver `json:"then,omitempty"`
}

// RpThrottle is vmThrottleSchedule.
type RpThrottle struct {
	LimitMbps     int `json:"limitMbps"`
	BusinessMbps  int `json:"businessMbps"`
	BusinessStart int `json:"businessStart"`
	BusinessEnd   int `json:"businessEnd"`
}

// RpSpace is replSpace.
type RpSpace struct {
	ReservePercent int `json:"reservePercent"`
	ReserveGB      int `json:"reserveGB"`
}

// RpStatus is replJobStatus: the pane's JobStatus and what the list adds.
type RpStatus struct {
	JobStatus
	Message         string `json:"message"`
	LastStart       string `json:"lastStart"`
	LastEnd         string `json:"lastEnd"`
	NextRun         string `json:"nextRun"`
	PauseAfterRound bool   `json:"pauseAfterRound"`
	CutoverDone     string `json:"cutoverDone"`
	// StopReceipt is the moved server's own proof that the old one stopped.
	StopReceipt *struct {
		Mark string `json:"mark"`
	} `json:"stopReceipt"`
	Phase             string   `json:"phase"`
	StallAfterSeconds int64    `json:"stallAfterSeconds"`
	CutoverAttempt    int      `json:"cutoverAttempt"`
	Notes             []string `json:"notes"`
	Native            any      `json:"native"`
	// Also is each more target's state (replTargetStatus).
	Also []RpAlsoStatus `json:"also"`
	// Hold is the source agent's own cutover that waits (cutPause).
	Hold              json.RawMessage `json:"hold"`
	LogFolder         string          `json:"logFolder"`
	Rehearsing        bool            `json:"rehearsing"`
	RestoringServices bool            `json:"restoringServices"`
	// Shutdown is the old server's planned shutdown after its cutover;
	// StillOn is when it was found on although it was due (rule 686).
	Shutdown *struct {
		StillOn string `json:"stillOn"`
		Back    string `json:"back"` // it was turned on again (rule 698)
	} `json:"shutdown"`
	// The guided return's reverse copy (rvComparePanel).
	Consistent   bool   `json:"consistent"`
	RescanNext   bool   `json:"rescanNext"`
	ReturnReview string `json:"returnReview"`
	ReturnPause  any    `json:"returnPause"`
	MoveFinish   *struct {
		Running bool   `json:"running"`
		Result  string `json:"result"`
	} `json:"moveFinish"`
}

// RpRecovery is replRecovery: the recovery point this console measured.
type RpRecovery struct {
	AgeSeconds         int64  `json:"ageSeconds"`
	VerifiedAgeSeconds int64  `json:"verifiedAgeSeconds"`
	VerifiedCurrent    bool   `json:"verifiedCurrent"`
	LimitMinutes       int    `json:"limitMinutes"`
	Overdue            bool   `json:"overdue"`
	Stale              bool   `json:"stale"`
	ClockError         bool   `json:"clockError"`
	Files              bool   `json:"files"`
	Summary            string `json:"summary"`
	CopyAt             string `json:"copyAt"`
	CompletedAt        string `json:"completedAt"`
	VerifiedAt         string `json:"verifiedAt"`
	ObservedAt         string `json:"observedAt"`
	QueueBytes         *int64 `json:"queueBytes"`
	Rate               *int64 `json:"rate"`
	// Half names what a later, unfinished copy left half written.
	Half string `json:"half"`
	// Hold is why no recovery point counts now.
	Hold string `json:"hold"`
}

// RpTargetInfo is what a Target Service says about itself.
type RpTargetInfo struct {
	Computer       string `json:"computer"`
	Version        string `json:"version"`
	IsHyperV       bool   `json:"isHyperV"`
	Folder         string `json:"folder"`
	VolSyncRunning bool   `json:"volSyncRunning"`
	LiveCutRunning bool   `json:"liveCutRunning"`
	// LiveCut and VolSyncPlan are the target's live cutover and
	// drive plan (lcView, vsPlan).
	LiveCut     *LcView `json:"liveCut"`
	VolSyncPlan *VSPlan `json:"volSyncPlan"`
	// VolSyncHasCreds: the target holds the plan's password (rule 377).
	VolSyncHasCreds bool `json:"volSyncHasCreds"`
	// Capabilities are what this Target Service can do.
	Capabilities []string `json:"capabilities"`
}

// RpTargetRow is replTargetRow: a paired Target Service.
type RpTargetRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Thumb   string `json:"thumbprint"`
	Folder  string `json:"folder"`
	Pushed  bool   `json:"pushed"`
	IsLocal bool   `json:"-"`
	// Features are the settings this Target Service supports.
	Features []RpFeature `json:"features"`
	Live     struct {
		// NeedsKey: it takes only its own key, which this console does not
		// have; starting its service once from here fixes it (rule 372).
		NeedsKey    bool          `json:"needsKey"`
		LastContact string        `json:"lastContact"`
		Reachable   bool          `json:"reachable"`
		Error       string        `json:"error"`
		Info        *RpTargetInfo `json:"info"`
	} `json:"live"`
}

// rpStateLabels is the page's rpStateLabels.
var rpStateLabels = map[string]string{"new": "Waiting for the first round", "idle": "Up to date", "syncing": "Sending changes", "paused": "Paused", "error": "Failing, will retry", "held": "Paused for a test failover", "cutting-over": "Cutting over", "cut-over": "Cut over"}

func (j RpJob) rpoLimit() int64 {
	m := j.Spec.RPOMinutes
	if m <= 0 {
		m = 15
	}
	return int64(m) * 60
}

// rpSeeded is rpSeeded: the receiver holds a whole copy from the first
// finished round on, and every drive copied as files has a clean copy.
func rpSeeded(j RpJob) bool {
	st := j.Status
	if j.files != nil {
		return j.files.seeded
	}
	if j.mixed != nil && !j.mixed.seeded {
		return false
	}
	return rpTime(st.InitialCopyAt) != "" || (st.Rounds > 0 && rpTime(st.RecoveryPoint) != "")
}

// rpBehind is rpBehind.
func rpBehind(j RpJob) bool {
	switch j.Status.State {
	case "cut-over", "paused", "held":
		return false
	}
	return rpCopyOld(j)
}

// rpCopyOld is rpBehind whatever the job's state.
func rpCopyOld(j RpJob) bool {
	if r := j.Recovery; r != nil {
		return r.AgeSeconds < 0 || r.Overdue || r.Stale
	}
	if d := j.drives(); d != nil {
		if !d.seeded || d.oldestSec >= 0 && d.oldestSec > j.rpoLimit() {
			return true
		}
		if j.files != nil {
			return false
		}
	}
	return rpTime(j.Status.RecoveryPoint) == "" || j.RPOSeconds > j.rpoLimit()
}

// rpJobBucket is rpJobBucket: which summary tile a job counts in. A job whose
// agent gives no answer copies nothing, so it never counts as up to date
// (rules 523, 548).
func rpJobBucket(j RpJob) string {
	b := rpJobBucketOf(j)
	if b == "healthy" && j.away {
		return "behind"
	}
	return b
}

func rpJobBucketOf(j RpJob) string {
	st := j.Status
	switch st.State {
	case "cut-over":
		return "cutover"
	case "paused", "held":
		return "paused"
	}
	if d := j.files; d != nil {
		switch {
		case d.state == "error":
			return "failing"
		case d.state == "syncing" && d.seeded:
			return "syncing"
		case d.state == "syncing":
			return "seeding"
		case !d.seeded || rpBehind(j):
			return "behind"
		}
		return "healthy"
	}
	if st.State == "error" {
		return "failing"
	}
	if d := j.mixed; d != nil {
		switch {
		case d.state == "error":
			return "failing"
		case d.state == "syncing" && d.seeded:
			return "syncing"
		case d.state == "syncing", !d.seeded && st.State == "syncing":
			return "seeding"
		case !d.seeded:
			return "behind"
		}
	}
	if st.State == "syncing" && rpTime(st.RecoveryPoint) == "" {
		return "seeding"
	}
	if rpTime(st.RecoveryPoint) == "" || j.RPOSeconds > j.rpoLimit() || j.mixed != nil && rpBehind(j) {
		return "behind"
	}
	return "healthy"
}

// rpStateText is rpStateText.
func rpStateText(j RpJob) string {
	switch j.cutPart {
	case "running":
		return "Cutting over"
	case "stopped":
		return "Cutover stopped"
	}
	st := j.Status
	if rpCutAsked(j) {
		return "Preparing the cutover"
	}
	if label, _ := rpFileHold(j); label != "" {
		return label
	}
	if st.State == "error" {
		return "Failed"
	}
	if st.State == "cut-over" && st.MoveFinish != nil {
		if st.MoveFinish.Running {
			return "Finishing the move"
		}
		if st.MoveFinish.Result == "pass" {
			return "Move finished"
		}
	}
	if r := j.Recovery; r != nil && st.State == "idle" && (r.Stale || r.ClockError) {
		if r.ClockError {
			return "Check clocks"
		}
		return "Last known"
	}
	if s := filesStateText(j); s != "" {
		return s
	}
	label := rpStateLabels[st.State]
	if label == "" {
		label = st.State
	}
	if label == "" {
		label = "Unknown"
	}
	if st.State == "held" && st.Message != "" && !strings.Contains(st.Message, "test failover") {
		label = "Held on the target"
	}
	if st.State == "idle" && rpBehind(j) {
		label = "Behind"
	}
	if st.PauseAfterRound && st.State != "paused" {
		label += ", pauses after this round"
	}
	return label
}

// rpJobAdvice is rpJobAdvice: what to do next, in plain words. password is
// the account whose password the drive copies wait for, or "".
// ended says that the drives had their last copy (rule 377).
func rpJobAdvice(a RpAgentRow, j RpJob, password string, ended bool, now time.Time) string {
	st, b := j.Status, rpJobBucket(j)
	name := agentName(a)
	if st.Native != nil {
		return "Open Native copy status to check the provider before resuming this job."
	}
	if s := rpCutSays(j, now, "Everything is compared while the server works. Its services stop after that, and the cutover starts by itself."); s != "" {
		return s
	}
	if rpStillOn(a, j) {
		if rpStillOnText(j) == backOnText {
			return "The old server was turned on again after its cutover. Shut it down, or roll the move back."
		}
		return "The old server is still on after its cutover. Shut it down, or roll the move back."
	}
	if j.files != nil && b != "paused" && b != "cutover" {
		return filesAdvice(j, b, password, ended)
	}
	if d := j.mixed; d != nil && d.state == "error" {
		s := ""
		if d.firstError != "" {
			s = "Error: " + sentence(d.firstError) + " "
		}
		return s + "One or more drives copied as files did not finish cleanly. Open the job to inspect the drives."
	}
	switch {
	case b == "failing":
		s := ""
		if st.LastError != "" {
			s = "Error: " + st.LastError
			if !strings.HasSuffix(st.LastError, ".") {
				s += "."
			}
			s += " "
		}
		return s + "It retries on its own. Check that the receiver is running and reachable from " + name + ", then Open the job and Sync now."
	case (b == "behind" || b == "seeding") && !a.Live.Reachable:
		return "The agent is not answering, so no rounds run. Check that " + name + " is on and the agent service is running."
	case b == "seeding":
		return "The initial copy is still running. It is not ready to cut over until it completes."
	case b == "behind":
		filesOnly := j.Spec.FilesOnly && len(j.Spec.Disks) == 0
		if ended {
			return rpEndedWhy(j)
		}
		if password != "" && filesOnly {
			return "The drive copies wait for the password of " + password + ". Open the job and type it."
		}
		if rpTime(st.RecoveryPoint) == "" {
			return "No round has finished yet. Open the job and Sync now."
		}
		if password != "" {
			// A recovery point counts the oldest drive (rule 380).
			return "The oldest copied drive is " + rpAge(float64(j.RPOSeconds)) + " old, because the drive copies wait for the password of " + password + ". Open the job and type it."
		}
		if j.mixed != nil && !j.mixed.seeded {
			return "The drives copied as files have not finished a clean first copy yet."
		}
		lim := j.Spec.RPOMinutes
		if lim <= 0 {
			lim = 15
		}
		s := fmt.Sprintf("The recovery point is %s old, over the job's %d-minute recovery point limit. ", rpAge(float64(j.RPOSeconds)), lim)
		if st.State == "syncing" {
			return s + "A copy round is running now; it catches up and the alert clears when it finishes."
		}
		return s + "Rounds may be too slow for the changes: raise the bandwidth limit, or Open the job and Sync now."
	case b == "paused":
		if st.State == "held" {
			return "Held while a test failover uses the copies. End the test to resume."
		}
		return "Paused. Open the job and Resume to carry on."
	}
	return ""
}

func agentName(a RpAgentRow) string {
	if a.Name != "" {
		return a.Name
	}
	return a.Address
}

// noStopsNote is what "No services need to stop" doesn't change (rule 748).
const noStopsNote = "The cutover still stops SQL Server, Exchange, DHCP and similar roles that run, so their data arrives whole."

// Track step states, as statusTrack draws them.
const (
	trkTodo    = "todo"
	trkDone    = "done"
	trkCurrent = "current"
	trkFailed  = "failed"
	trkWarn    = "warn"
	trkSkip    = "skip"
)

// TrackStages is trackStages.
var TrackStages = []string{"Copy", "In sync", "Tested", "Cut over", "Fixed up"}

// rpJobTrack is rpJobTrack: the five steps and the line after them.
func rpJobTrack(j RpJob, stale bool) (states []string, next string) {
	st := j.Status
	seeded, cut, cutting := rpSeeded(j), st.State == "cut-over", st.State == "cutting-over"
	ds := j.drives()
	err := st.State == "error" || ds != nil && ds.state == "error"
	copying := st.State == "syncing" || ds != nil && ds.state == "syncing"
	half := ds.half() != ""
	// Files in use only wait for the final copy: a warning, not a failure.
	bad, badNext := trkFailed, "Drive copy failed"
	if st.State != "error" && ds != nil && ds.failed == 0 {
		bad, badNext = trkWarn, "Files in use on old server"
	} else if st.State != "error" && ds.roomOnly() {
		bad, badNext = trkWarn, "Free up or add room"
	}
	s0 := trkCurrent
	if seeded {
		s0 = trkDone
	} else if err {
		s0 = bad
	}
	s1 := trkTodo
	switch {
	case !seeded:
	case cut || cutting:
		s1 = trkDone
	case err:
		s1 = bad
	case copying:
		s1 = trkCurrent
	case half || rpJobBucket(j) == "behind" || st.State == "paused" && rpCopyOld(j):
		// Pausing doesn't make an old copy a good one (live 3.6.168).
		s1 = trkWarn
	default:
		s1 = trkDone
	}
	s2, s3 := trkTodo, trkTodo
	if cut || cutting {
		s2 = trkSkip
	}
	if cut {
		s3 = trkDone
	} else if cutting {
		s3 = trkCurrent
	}
	switch j.cutPart {
	case "running":
		s3 = trkCurrent
	case "stopped":
		s3 = trkFailed
	}
	switch {
	case stale:
		next = "Waiting for the agent to answer"
	case j.cutPart == "running":
		next = "Cutting over now"
	case j.cutPart == "stopped":
		next = "Cutover stopped"
	case cut:
		next = "Cut over"
	case cutting:
		next = "Cutting over now"
	case rpCutAsked(j):
		next = "Preparing the cutover"
	case err:
		next = badNext
	case half:
		next = "Finish the copy"
	case copying && seeded:
		next = "Copying changes"
	case copying:
		next = "Finishing the first copy"
	case seeded && j.files != nil:
		next = "Cut over"
	case seeded:
		next = "Test failover or cut over"
	default:
		next = "Finishing the first copy"
	}
	return []string{s0, s1, s2, s3, trkTodo}, next
}

// rpProgress is rpProgressCell's short form: the bar's tone and percent,
// the few words and what follows them, and the full line for the tooltip.
type rpProgress struct {
	Tone  string
	Pct   int
	Word  string
	Keep  []string
	Line  string
	Empty bool
	// Hide leaves the bar out: nothing says how far it is.
	Hide bool
	// Fix is the row's own button after Word, and Run its press; no Run
	// while it is off (rule 702).
	Fix string
	Run func()
	// Side, when set, draws the cell stacked (dpStack): Word over the bar
	// over Keep, with Side beside them. A live cutover's row.
	Side string
}

// rpAway says that a job waits for an agent that does not answer: nothing is
// copied, so nothing about it may look up to date or ready (rule 523).
func rpAway(a RpAgentRow, state string) bool {
	return state == "idle" && !a.Live.Reachable && !a.Live.Pending
}

// rpAwayText is why nothing is copied while the source agent gives no answer,
// and who starts it (rule 528); "" while it answers.
func rpAwayText(a RpAgentRow) string {
	if a.Live.Reachable || a.Live.Pending {
		return ""
	}
	name := a.Name
	if name == "" {
		name = a.Address
	}
	if a.cutRuns {
		return name + " is being cut over, which shuts it down, so it does not answer."
	}
	head := "The agent on " + name
	if len(a.Live.Jobs) > 0 {
		head = "Nothing is copied now: the agent on " + name
	}
	switch {
	case rpKeyWrong(a):
		return head + " no longer takes this console's key. Pair again fixes it."
	case !rpCanStart(a):
		return head + " is not answering. Turn the server on, or start the agent service on it."
	case rpAgentStopped(a):
		return head + " is not running. The app starts it by itself after a few minutes, and Start agent does it now."
	}
	return head + " is not answering. If the server is on, the app starts the agent by itself after a few minutes, and Start agent does it now. Else turn the server on."
}

// rpSettleAway is rpSettleAway: an agent that stopped in the middle of a round
// leaves "syncing" as its last word. After a minute without an answer the
// round is over, unless its data still arrives here (rule 528).
func rpSettleAway(a *RpAgentRow, now time.Time) {
	if a.Live.Reachable || a.Live.Pending || a.flow != nil {
		return
	}
	if at, ok := lcParse(rpTime(a.Live.LastContact)); ok && now.Sub(at) < time.Minute {
		return
	}
	for i := range a.Live.Jobs {
		st := &a.Live.Jobs[i].Status
		if st.State != "syncing" {
			continue
		}
		st.State, st.Message = "idle", ""
		for k := range st.Disks {
			st.Disks[k].Transfer = nil
		}
	}
}

func rpProgressOf(j RpJob, meter *RateMeter, now time.Time) rpProgress {
	if p, ok := filesProgress(j); ok {
		return p
	}
	st := j.Status
	var chunks, done int
	var read, sent, size, wt, wd float64
	for _, d := range st.Disks {
		chunks += d.Chunks
		done += d.Done
		read += float64(d.Read)
		sent += float64(d.Sent)
		size += float64(d.Size)
		if cv := diskCover(d); cv >= 0 {
			wt += float64(d.DiskSize)
			wd += cv * float64(d.DiskSize)
		} else {
			wt += float64(d.WorkTotal)
			wd += float64(d.WorkDone)
		}
	}
	running := st.State == "syncing" || st.State == "cutting-over"
	first := rpTime(st.RecoveryPoint) == ""
	tone := map[string]string{"error": "danger", "paused": "", "held": "", "cut-over": "good"}
	t, ok := tone[st.State]
	if !ok {
		switch {
		case running:
			t = "active"
		case rpJobBucket(j) == "behind":
			t = "warning"
		default:
			t = "good"
		}
	}
	if j.away {
		t = ""
	}
	byData := running && wt > 0
	pct := 0
	switch {
	case byData:
		pct = int(wd * 100 / wt)
		if pct > 100 {
			pct = 100
		}
	case chunks > 0:
		pct = done * 100 / chunks
	case running:
	case st.Rounds > 0:
		pct = 100
	}
	// What the agent itself measures in the disk it copies now goes first, as
	// on the disk's card: two meters would say two different times left.
	var own *DiskMeter
	ownName := ""
	if running {
		for _, d := range st.Disks {
			if d.Transfer != nil && d.Error == "" && !d.Transfer.Complete {
				own, ownName = diskMeter(d, st.JobStatus, j.offline, now), "Disk "+d.Source
				break
			}
		}
	}
	if own != nil && own.Pct >= 0 {
		pct = own.Pct
	}
	speed, left := "measuring speed", ""
	if own != nil {
		left = own.Eta
		if own.Rate != "" {
			speed = own.Rate
		}
	} else if meter != nil {
		if byData {
			speed, left = meter.Measure(j.Spec.ID, wd, wd, wt, now)
		} else {
			speed, left = meter.Measure(j.Spec.ID, read, float64(done), float64(chunks), now)
		}
	}
	p := rpProgress{Tone: t, Pct: pct}
	round := "Round " + strconv.Itoa(st.Rounds+1)
	if st.State == "cutting-over" {
		round = "Final round"
	}
	switch {
	case running && byData:
		lead := round + ": "
		if first {
			lead = "Initial copy: "
		}
		p.Line = fmt.Sprintf("%s%d%%, %s of %s in use copied (%s sent after compression), %s", lead, pct, BytesShort(wd), BytesShort(wt), BytesShort(sent), speed)
		if left != "" {
			p.Line += ", about " + left + " left"
		}
	case running && first:
		p.Line = fmt.Sprintf("Initial copy: %d%%, %s", pct, BytesShort(read))
		if size > 0 {
			p.Line += " of " + BytesShort(size)
		}
		p.Line += " copied (" + BytesShort(sent) + " sent after compression and skipping empty space), " + speed
		if left != "" {
			p.Line += ", " + left + " left"
		}
	case running:
		p.Line = fmt.Sprintf("%s: %d%% compared, %s", round, pct, BytesShort(read))
		if size > 0 {
			p.Line += " of " + BytesShort(size)
		}
		p.Line += " checked for changes, " + BytesShort(sent) + " of changes sent, " + speed
		if left != "" {
			p.Line += ", " + left + " left"
		}
	case st.State == "error":
		p.Line = "Failed"
		if st.LastError != "" {
			p.Line += ": " + st.LastError
		}
		p.Line += ". Retries on its own."
	case st.State == "paused" && j.cutRuns:
		p.Line = "The cutover runs."
	case st.State == "paused" || st.State == "held":
		p.Line = "Paused"
		if st.Rounds > 0 {
			p.Line += " after " + plural(st.Rounds, "round")
		}
		p.Line += "."
	case j.away:
		p.Line = "Nothing is copied until the agent answers."
		if st.Rounds > 0 {
			p.Line += " The copy is from the recovery point."
		}
	case st.Rounds > 0:
		p.Line = "Last round sent " + BytesShort(float64(st.LastSent)) + " of changes"
		if st.LastDuration > 0 {
			p.Line += " in " + rpAge(st.LastDuration)
		}
		p.Line += ". The copy matches the source as of the recovery point."
	case rpFirstWaits(st):
		p.Line = st.LastError
	default:
		p.Line = "Waiting for the first round."
	}
	if own != nil {
		bits := []string{ownName, own.Phase}
		if own.Pct >= 0 {
			bits = append(bits, strconv.Itoa(own.Pct)+"%")
		}
		bits = append(bits, own.Left+" "+strings.ToLower(own.LeftLabel))
		if own.Rate != "" {
			bits = append(bits, own.Rate+" read")
		}
		if own.Wire != "" {
			bits = append(bits, own.Wire+" sent")
		}
		if own.Eta != "" {
			bits = append(bits, own.Eta+" left")
		}
		p.Line = strings.Join(bits, " · ")
	}
	switch {
	case own != nil:
		p.Word = ownName + " · " + own.Phase
	case running && first:
		p.Word = "Initial copy"
	case running:
		p.Word = round
	case st.State == "error":
		p.Word = "Failed, retries on its own"
	case st.State == "held":
		p.Word = "Held on the target"
	case st.State == "paused" && j.cutRuns:
		p.Word = "Cutting over"
	case st.State == "paused":
		p.Word = "Paused"
	case st.State == "cut-over":
		p.Word = "Cut over"
	case j.away:
		p.Word = "Not copying"
	case j.calledOff:
		p.Word = "Copies stopped"
	case j.mixed.half() != "":
		p.Word = halfWord
	case rpSeeded(j) && j.Recovery != nil && j.Recovery.AgeSeconds < 0:
		p.Word = "Recovery point unknown" // rule 700
	case rpSeeded(j):
		p.Word = "Ready to cut over"
	case st.Rounds > 0:
		p.Word = "Last round " + BytesShort(float64(st.LastSent))
	case rpFirstWaits(st):
		p.Word = "Waiting for space"
	default:
		p.Word = "Waiting for the first round"
	}
	if running {
		if own == nil || own.Pct >= 0 {
			p.Keep = append(p.Keep, strconv.Itoa(pct)+"%")
		}
		if byData && own == nil {
			p.Keep = append(p.Keep, BytesShort(wd)+" of "+BytesShort(wt))
		}
		if speed != "measuring speed" && speed != "" {
			p.Keep = append(p.Keep, speed)
		} else if own == nil && j.flow != nil && j.flow.bps >= 1024 {
			p.Keep = append(p.Keep, BytesShort(j.flow.bps)+"/s at the receiver")
		}
		if left != "" {
			p.Keep = append(p.Keep, left+" left")
		}
		if s := rpStallText(j); s != "" {
			if st.Phase == "finishing" {
				p.Word += ", verifying"
			} else if strings.HasPrefix(s, "No progress") {
				p.Word += ", not moving"
			}
			p.Line += " " + s
		}
	}
	return p
}

var rpFullRe = regexp.MustCompile(`(?i)almost full|waiting for space`)

// rpFirstWaits is rpFirstWaits: the first copy waits for space, here or on
// the target (rule 711).
func rpFirstWaits(st RpStatus) bool {
	return st.State == "idle" && st.Rounds == 0 && rpFullRe.MatchString(st.LastError)
}

// rpStallText is rpStallText: what a running round does while not moving.
func rpStallText(j RpJob) string {
	st := j.Status
	if st.State != "syncing" && st.State != "cutting-over" || j.flow != nil {
		return ""
	}
	attempt := ""
	if st.CutoverAttempt > 1 {
		attempt = fmt.Sprintf(" (attempt %d)", st.CutoverAttempt)
	}
	if st.Phase == "finishing" {
		return "The receiver is verifying the copy" + attempt + ": it reads the whole disk back, which can take a while for a large disk."
	}
	idle, limit := j.IdleSeconds, st.StallAfterSeconds
	if limit <= 0 {
		limit = 300
	}
	if idle < 60 {
		if attempt != "" {
			return "Final round" + attempt + "."
		}
		return ""
	}
	if st.Phase == "opening" && idle < limit {
		return "Taking the snapshots and working out what changed (" + rpAge(float64(idle)) + " so far" + attempt + "). On a large or busy disk this takes a while; the copy starts right after."
	}
	s := "No progress for " + rpAge(float64(idle)) + attempt + ". "
	if idle < limit {
		s += "If nothing moves for " + rpAge(float64(limit)) + ", the agent stops this round and tries again, carrying on from where it stopped."
	} else {
		s += "The agent is stopping this round to try again."
	}
	return s + " Show log has the details."
}

// rpRecoveryCell is the Recovery point column: the age and the small hint
// under it.
func rpRecoveryCell(j RpJob) (text, hint string, warn bool) {
	if r := j.Recovery; r != nil {
		text = "Unknown"
		if r.AgeSeconds >= 0 {
			text = rpAge(float64(r.AgeSeconds)) + " old"
		}
		switch {
		case r.ClockError:
			hint, warn = "Check clocks", true
		case r.Stale:
			hint, warn = "Last known", true
		case r.VerifiedAgeSeconds >= 0 && r.VerifiedCurrent:
			hint = "Verified " + rpAge(float64(r.VerifiedAgeSeconds)) + " ago"
		case r.VerifiedAgeSeconds >= 0:
			hint = "Last verified " + rpAge(float64(r.VerifiedAgeSeconds)) + " ago"
		}
		return
	}
	if d := j.files; d != nil {
		if d.seeded && d.oldestPass != "" && d.oldestSec >= 0 {
			return rpAge(float64(d.oldestSec)) + " old", "", false
		}
		return "None yet", "", false
	}
	if j.RPOSeconds >= 0 && rpTime(j.Status.RecoveryPoint) != "" {
		return rpAge(float64(j.RPOSeconds)) + " old", "", false
	}
	return "None yet", "", false
}

// rpNextRound is the Next round column.
func rpNextRound(j RpJob, stale bool, now time.Time) string {
	st := j.Status
	switch {
	case stale:
		return "When the agent answers"
	case st.State == "cut-over":
		return "None"
	case rpCutAt(j) != "" && st.State != "cutting-over":
		return "Cutover " + FmtWhen(rpCutAt(j), now, false)
	case st.State == "paused" && j.cutRuns:
		return "Now"
	case st.State == "paused":
		return "On resume"
	case j.files != nil:
		switch pl := j.files.plan; {
		case pl != nil && (pl.Paused || pl.JobUnavailable):
			return "On hold"
		case j.calledOff:
			return "None"
		case j.files.state == "syncing":
			return "Now"
		case pl != nil && pl.Every > 0:
			return "Every " + strconv.Itoa(pl.Every) + " min"
		case pl != nil && pl.Agent != "" && pl.Job != "" && (pl.Watch || !pl.WatchOff):
			return rpFilesNext(pl, now)
		}
		return "When you choose"
	case st.State == "syncing":
		return "Now"
	}
	if w := rpTime(st.NextRun); w != "" {
		return FmtWhen(w, now, false)
	}
	return "Soon"
}

// rpFilesSlow is rpFilesSlow: when a job that copies changes as they happen
// copies next, and why. The drive that waits longest decides. The pauses are
// those of volwatch.go (rule 684).
func rpFilesSlow(pl *VSPlan, now time.Time) (due time.Time, why string) {
	if pl == nil {
		return
	}
	for _, p := range pl.Pairs {
		// A drive whose last try failed has its own time for the next one.
		if at, ok := vsParse(p.RetryAt); ok && p.Dest != "" && !p.FinalOK && p.State == "failed" && at.After(now) {
			if at.After(due) {
				due, why = at, p.Letter+": the last copy failed and is tried again then."
			}
			continue
		}
		last, err := time.Parse(time.RFC3339, p.LastPass)
		if p.Dest == "" || p.FinalOK || p.State != "done" || err != nil || rpTime(p.LastPass) == "" {
			continue
		}
		wait, say := time.Duration(0), ""
		switch {
		case p.NoJournal != "":
			wait, say = 15*time.Minute, "is compared in full every 15 minutes, because its change journal can’t be used."
		case p.FileSystem != "" && !strings.EqualFold(p.FileSystem, "NTFS"):
			wait, say = 15*time.Minute, "is compared in full every 15 minutes, because it has no change journal."
		case p.Failed != 0 || p.SnapMissed:
			wait, say = 15*time.Minute, "left files behind and copies them again 15 minutes later."
			if p.Silenced {
				wait, say = time.Minute, "left files behind and copies them again a minute later."
			}
		case p.WatchStatus != nil && p.WatchStatus.Mode == "deferred":
			wait, say = 2*time.Minute, "has changes that need a full pass, which starts a few minutes after the last one."
		default:
			continue
		}
		if d := last.Add(wait); due.IsZero() || d.After(due) {
			due, why = d, p.Letter+": "+say
		}
	}
	return
}

// rpFilesNext is rpFilesNext.
func rpFilesNext(pl *VSPlan, now time.Time) string {
	due, _ := rpFilesSlow(pl, now)
	switch {
	case due.IsZero():
		return "Within seconds"
	case due.After(now):
		return FmtWhen(due.UTC().Format(time.RFC3339), now, false)
	}
	return "Soon"
}

// rpNextWhy is the Next round cell's tooltip: why a job that copies changes
// as they happen waits.
func rpNextWhy(j RpJob, stale bool) string {
	st := j.Status.State
	if stale || j.files == nil || j.files.plan == nil || j.files.plan.Every > 0 || j.files.state == "syncing" ||
		j.files.plan.Paused || j.files.plan.JobUnavailable || j.files.plan.Agent == "" || j.files.plan.Job == "" || j.files.plan.WatchOff && !j.files.plan.Watch ||
		st == "paused" || st == "cut-over" || rpCutAt(j) != "" {
		return ""
	}
	_, why := rpFilesSlow(j.files.plan, j.files.at)
	return why
}

// rpHeldByTest is rpHeldByTest: a VM started from the copy holds it. The
// moved server's own hold is another case (rule 344).
func rpHeldByTest(st RpStatus) bool {
	return st.State == "held" && !strings.Contains(st.Message, "as the moved server")
}

// rpOpenCut says that a cutover of this server is not finished, or ""
// (rule 684).
func (r *Replicate) rpOpenCut(agent string) string {
	a, ok := r.agent(agent)
	if !ok {
		return ""
	}
	for _, j := range a.Live.Jobs {
		st := j.Status.State
		if st != "cut-over" && st != "cutting-over" {
			continue
		}
		cv := r.rpLiveCutoverFor(agent, j.Spec.ID)
		mine := cv != nil && cv.Job == j.Spec.ID && rpTime(cv.RolledBack) == ""
		if st == "cutting-over" || mine && (cv.Running || !cv.Done && (cv.Error != "" || cv.Paused != nil) || r.lcRestartOf(agent, cv) != "") {
			say := "The cutover of " + j.Spec.Name + " is not finished. "
			if n := j.Spec.StopServices; len(n) > 0 {
				return say + "Its services on the old server are stopped (" + strings.Join(n, ", ") + ") and stay stopped."
			}
			return say + "The old server is out of service until it is finished or rolled back."
		}
	}
	return ""
}

// Agent state chips (agentState in renderRpAgents).
type rpAgentChip struct {
	Text, Tone string
	Pair       bool
	Start      bool
	// Maybe: it doesn't answer, so its agent is perhaps stopped.
	Maybe bool
	// Flow: its data arrives here while its status does not answer.
	Flow bool
}

var reRefused = regexp.MustCompile(`(?i)actively refused|connection refused`)
var reAgentKey = regexp.MustCompile(`(?i)agent key|console is not enrolled`)

func rpIsLinux(a RpAgentRow) bool {
	return strings.Contains(strings.ToLower(a.Live.Platform+" "+a.OS), "linux")
}

// rpAgentStopped is rpAgentStopped: a Windows agent whose port refuses.
func rpAgentStopped(a RpAgentRow) bool {
	return !a.Live.Reachable && !rpIsLinux(a) && reRefused.MatchString(a.Live.Error)
}

// rpKeyWrong is rpKeyWrong: the agent refuses this console's key.
func rpKeyWrong(a RpAgentRow) bool {
	return !a.Live.Reachable && reAgentKey.MatchString(a.Live.Error)
}

// rpCanStart is rpCanStart: a Windows agent without an answer, which the
// details and the row offer to start.
func rpCanStart(a RpAgentRow) bool {
	return !a.cutRuns && !a.Live.Reachable && !a.Live.Pending && !rpKeyWrong(a) && !rpIsLinux(a)
}

func rpAgentState(a RpAgentRow) rpAgentChip {
	switch {
	case a.Live.Reachable:
		return rpAgentChip{Text: "Agent OK", Tone: "good"}
	case a.flow != nil:
		return rpAgentChip{Text: "Sending data", Tone: "good", Flow: true}
	case a.Live.Pending:
		return rpAgentChip{Text: "Checking…"}
	case a.cutRuns:
		return rpAgentChip{Text: "In its cutover"}
	case reAgentKey.MatchString(a.Live.Error):
		return rpAgentChip{Text: "Needs pairing", Tone: "warning", Pair: true}
	case rpAgentStopped(a):
		return rpAgentChip{Text: "Agent stopped", Tone: "warning", Start: true}
	}
	return rpAgentChip{Text: "Not answering", Tone: "warning", Start: rpCanStart(a), Maybe: true}
}

var (
	rpVersionRe  = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:-test\.(\d+))?`)
	rpHostPortRe = regexp.MustCompile(`^(.*):(\d+)$`)
)

// rpVerParts is rpVerParts: a test build sorts before its release.
func rpVerParts(v string) []int {
	m := rpVersionRe.FindStringSubmatch(v)
	if m == nil {
		return nil
	}
	out := make([]int, 4)
	for i := 0; i < 3; i++ {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	out[3] = 1000000000
	if m[4] != "" {
		out[3], _ = strconv.Atoi(m[4])
	}
	return out
}

// rpOlder is rpOlder: v is older than the console's version.
func rpOlder(v, console string) bool {
	a, b := rpVerParts(v), rpVerParts(console)
	if a == nil || b == nil {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// rpNeedsUpdate is rpNeedsUpdate. Not during its cutover: an update restarts
// the agent, which would end the final copy (rule 676).
func rpNeedsUpdate(a RpAgentRow, console string) bool {
	return a.Live.Reachable && !a.cutRuns && rpOlder(a.Live.Version, console) && !rpIsLinux(a)
}

// rpCanDirectUpdate is rpCanDirectUpdate.
func rpCanDirectUpdate(a RpAgentRow) bool {
	return !rpIsLinux(a) && (a.DirectUpdate || a.Live.DirectUpdate)
}

// rpHostPort splits an agent's address into its host and port.
func rpHostPort(addr string) (host, port string) {
	if m := rpHostPortRe.FindStringSubmatch(addr); m != nil && !strings.Contains(m[1], ":") {
		return m[1], m[2]
	}
	return addr, ""
}

// rpTargetStatus is a target's state chip (renderRpAgents' targets view).
func rpTargetStatus(t RpTargetRow) (text, tone string) {
	reach := t.Live.Reachable || t.IsLocal
	info := t.Live.Info
	switch {
	case !reach:
		return "Not answering", "danger"
	case t.Live.NeedsKey:
		return "Set up again", "warning"
	case info != nil && info.LiveCutRunning:
		return "Cutting over", "info"
	case info != nil && info.VolSyncRunning:
		return "Copying drives", "info"
	}
	return "Ready", "good"
}

func rpTargetType(t RpTargetRow) string {
	switch {
	case t.Live.Info != nil && t.Live.Info.IsHyperV:
		return "Hyper-V host"
	case t.IsLocal || t.Live.Reachable:
		return "Windows target"
	}
	return "Paired target"
}

func rpTargetHost(addr string) string {
	h, _ := rpHostPort(strings.Trim(strings.TrimSpace(addr), "[]"))
	return strings.ToLower(h)
}

// localReceiver is rpLocalInfo.
func (st *RpFull) localReceiver() LocalReceiver {
	var l LocalReceiver
	if st != nil && len(st.Local) > 0 {
		_ = readJSON(st.Local, &l)
	}
	return l
}

// isLocal is rpIsLocalAddress: the address or name is this computer's own.
func (st *RpFull) isLocal(addr string) bool {
	h := strings.ToLower(strings.TrimSpace(addr))
	if i := strings.LastIndex(h, ":"); i >= 0 && i+1 < len(h) && strings.Trim(h[i+1:], "0123456789") == "" {
		h = h[:i]
	}
	h = strings.Trim(h, "[]")
	if st == nil || h == "" {
		return false
	}
	l := st.localReceiver()
	short := strings.Split(h, ".")[0]
	for _, n := range append([]string{l.Computer}, l.Addresses...) {
		if n = strings.ToLower(n); n != "" && (n == h || n == short) {
			return true
		}
	}
	return false
}

// rpPlanMatchesJob is rpPlanMatchesJob: a drive plan that names the job, or
// that names none known and copies from the job's server, its only job.
func rpPlanMatchesJob(st *RpFull, pl *VSPlan, a RpAgentRow, jobID string) bool {
	if pl == nil || jobID == "" {
		return false
	}
	if pl.Job == jobID {
		return true
	}
	if len(pl.Pairs) == 0 {
		return false
	}
	if pl.Agent != "" && pl.Job != "" {
		for _, x := range st.Agents {
			for _, j := range x.Live.Jobs {
				if x.ID == pl.Agent && j.Spec.ID == pl.Job {
					return false
				}
			}
		}
	}
	src := strings.TrimSpace(pl.Source)
	for _, n := range []string{a.Name, strings.Split(a.Address, ":")[0], a.Live.Computer} {
		if src != "" && n != "" && ffSameServer(src, n) {
			return len(a.Live.Jobs) == 1
		}
	}
	return false
}

// rpTargetForJob is rpTargetForJob: the paired target the job's receiver
// names, otherwise the one that holds its drive plan. A job that copies to
// this computer has none.
func rpTargetForJob(st *RpFull, j RpJob) *RpTargetRow {
	if st == nil || j.Spec.Local || st.isLocal(j.Spec.Receiver.Address) {
		return nil
	}
	if t := rpTargetByReceiver(st.Targets, j.Spec.Receiver); t != nil {
		return t
	}
	for _, a := range st.Agents {
		for _, x := range a.Live.Jobs {
			if x.Spec.ID != j.Spec.ID {
				continue
			}
			for i := range st.Targets {
				if in := st.Targets[i].Live.Info; in != nil && rpPlanMatchesJob(st, in.VolSyncPlan, a, j.Spec.ID) {
					return &st.Targets[i]
				}
			}
		}
	}
	return nil
}

// rpTargetByReceiver is rpTargetByReceiver, by the receiver's thumbprint,
// address or host name.
func rpTargetByReceiver(targets []RpTargetRow, rc RpReceiver) *RpTargetRow {
	if rc.Address == "" && rc.Thumbprint == "" {
		return nil
	}
	tp := thumbHex(rc.Thumbprint)
	for i := range targets {
		if tp != "" && thumbHex(targets[i].Thumb) == tp {
			return &targets[i]
		}
	}
	addr := strings.ToLower(strings.TrimSpace(rc.Address))
	for i := range targets {
		if addr != "" && strings.ToLower(strings.TrimSpace(targets[i].Address)) == addr {
			return &targets[i]
		}
	}
	host := rpTargetHost(rc.Address)
	for i := range targets {
		if host != "" && (rpTargetHost(targets[i].Address) == host || rpTargetHost(targets[i].Name) == host) {
			return &targets[i]
		}
	}
	return nil
}

// rpTargetJobsCount is how many jobs send to t.
func rpTargetJobsCount(st *RpFull, t RpTargetRow) int { return len(rpTargetJobs(st, t)) }

// rpTargetJobs is rpTargetJobs: the jobs whose copies go to t.
func rpTargetJobs(st *RpFull, t RpTargetRow) []RpJob {
	if st == nil {
		return nil
	}
	var out []RpJob
	for _, a := range st.Agents {
		for _, j := range a.Live.Jobs {
			if t.IsLocal {
				if j.Spec.Local || st.isLocal(j.Spec.Receiver.Address) {
					out = append(out, j)
				}
			} else if x := rpTargetForJob(st, j); x != nil && x.ID == t.ID {
				out = append(out, j)
			}
		}
	}
	return out
}
