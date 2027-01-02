package main

// Replication jobs. A job keeps a server's disks copied to a receiver while
// the server keeps running: every round takes new snapshots (shadow copies
// on Windows, LVM snapshots on Linux), sends only chunks that changed, and
// records when the snapshot was taken. The recovery point is the snapshot
// time of the last round that finished, so the recovery point objective
// (RPO) a job meets is how long ago that was.
//
// Jobs run inside the replication agent (the same executable running as a
// service on the source server), so they keep going when the console is
// closed. The agent saves each job, its status and its log in its own data
// folder and raises alerts when a job falls behind or keeps failing.
//
// Cutover stops the listed services, runs a last round from snapshots taken
// after they stopped, verifies every disk against its hashes and, when asked,
// shuts the source down. If any step fails, the services are started again
// and the job goes back to replicating (rollback): nothing on the source is
// left changed.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	replDataVersion     = 1
	replMaxJobs         = 64
	replMaxLogLines     = 400
	replLogFileLimit    = 4 << 20
	replDefaultRPO      = 15
	replTickInterval    = 5 * time.Second
	replFailuresToAlert = 3
	replMaxRecentRounds = 50
)

// The stall watchdog: a round that makes no progress for replStallAfter
// (no chunk read and sent) is stopped and tried again; a read or write that
// does not return within replStallGrace after that is abandoned, so a hung
// disk or network never holds a job (or a cutover) for good. A cutover's
// final round is tried replCutoverAttempts times before it is rolled back.
var (
	replStallAfter = 5 * time.Minute
	// replStallOpening is the limit while a round takes its shadow copies
	// and works out what changed (VSS on a busy SQL Server and the MFT scan
	// of a large volume take minutes, with nothing to report; 2026-12-08 a
	// 2.2 TB system disk was stopped every round before it read a byte).
	replStallOpening    = 30 * time.Minute
	replStallGrace      = 2 * time.Minute
	replStallCheck      = 15 * time.Second
	replCutoverAttempts = 3
	replCutoverRetry    = 30 * time.Second
)

// errReplStalled fails a round the watchdog stopped.
var errReplStalled = errors.New("the round made no progress")

// Job states.
const (
	replStateIdle     = "idle"    // waiting for the next round
	replStateSyncing  = "syncing" // a round is running
	replStatePaused   = "paused"  // the operator paused it
	replStateError    = "error"   // the last round failed; it retries
	replStateHeld     = "held"    // the target is held for a VM started from the copy
	replStateCutover  = "cutting-over"
	replStateCutDone  = "cut-over" // final round done; nothing more runs
	replStateNeverRun = "new"
)

var replJobIDPattern = regexp.MustCompile(`^[a-f0-9]{16}$`)

// replReceiverLink is the receiver a job sends to. The pairing code is a
// secret: it is kept in the agent's protected data folder and never shown
// in a status answer.
type replReceiverLink struct {
	Address    string `json:"address"`
	Thumbprint string `json:"thumbprint"`
	Code       string `json:"code,omitempty"`
	// Alternates are the receiver computer's other addresses (from Copy all
	// or a find answer). When Address does not answer, a round tries them
	// in order with the same pinned thumbprint and code, and the first that
	// answers becomes Address.
	Alternates []string `json:"alternates,omitempty"`
	// Then is the receiver this one passes its finished copies on to
	// (cascading, rule 221); nil keeps them here only.
	Then *replReceiverLink `json:"then,omitempty"`
}

// replMaxAlternates limits how many other addresses a job keeps.
const replMaxAlternates = 8

// replCleanAlternates checks each address, drops duplicates and the primary
// address, and keeps at most replMaxAlternates.
func replCleanAlternates(primary string, list []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{strings.ToLower(primary): true}
	for _, text := range list {
		if strings.TrimSpace(text) == "" {
			continue
		}
		address, err := vmReceiverAddress(text)
		if err != nil {
			return nil, fmt.Errorf("the receiver's other address %q was not accepted: %w", text, err)
		}
		if seen[strings.ToLower(address)] {
			continue
		}
		seen[strings.ToLower(address)] = true
		out = append(out, address)
		if len(out) == replMaxAlternates {
			break
		}
	}
	return out, nil
}

// replDiskMap sends one source disk ("0" or "/dev/sda") to a receiver
// target (a .vhdx name or disk-N).
type replDiskMap struct {
	ReturnIdentity string `json:"returnIdentity,omitempty"`
	TargetDevice   string `json:"targetDevice,omitempty"`
	Source         string `json:"source"`
	Target         string `json:"target"`
	// Size and Serial are the disk the job was saved with (filled by the
	// agent from its own list). A round leaves a disk out when the number
	// or name now belongs to a different disk (replDiskPresence).
	Size   int64  `json:"size,omitempty"`
	Serial string `json:"serial,omitempty"`
}

type replJobSpec struct {
	// ReturnID binds a guided reverse job to one approved console operation.
	ReturnID          string           `json:"returnID,omitempty"`
	ReviewOnInterrupt bool             `json:"reviewOnInterrupt,omitempty"`
	ID                string           `json:"id"`
	Name              string           `json:"name"`
	Disks             []replDiskMap    `json:"disks"`
	Receiver          replReceiverLink `json:"receiver"`
	// Also are other receivers each round sends the same disks to (one to
	// many, rule 221, repl_fanout.go). Cut over and test failover use
	// Receiver; the others keep copies of the same recovery point.
	Also []replExtraTarget `json:"also,omitempty"`
	// IntervalMinutes is the time from the start of one round to the
	// start of the next; 0 starts the next round a minute after one ends
	// (continuous).
	IntervalMinutes int                `json:"intervalMinutes"`
	Throttle        vmThrottleSchedule `json:"throttle"`
	Compress        bool               `json:"compress"`
	// CompressLevel is fast (""), normal or best; older agents ignore it
	// and compress fast.
	CompressLevel string `json:"compressLevel,omitempty"`
	// AllowLive copies a volume that cannot be snapshotted as it is.
	AllowLive bool `json:"allowLive"`
	// FixedDisks makes the receiver create new disk files as fixed-size VHDX
	// (every block allocated at once) instead of dynamic ones that grow as
	// data is written (rule 277). Disks already on the receiver keep their
	// type. Off by default: a fixed disk takes its whole size on the target.
	FixedDisks bool `json:"fixedDisks,omitempty"`
	// RPOMinutes raises an alert when the recovery point is older.
	RPOMinutes int `json:"rpoMinutes"`
	// Cutover settings.
	NoStopFor            string   `json:"noStopFor,omitempty"` // Explicit decision for one console source ID. Empty on legacy jobs.
	StopServices         []string `json:"stopServices,omitempty"`
	ShutdownAfterCutover bool     `json:"shutdownAfterCutover"`
	// KeepSharesWritable turns off making the source's file shares
	// read-only for clients during the final copy (rule 338; on by default).
	KeepSharesWritable bool `json:"keepSharesWritable,omitempty"`
	// KeepJournalSize turns off that the agent makes a small change journal
	// larger by itself (rule 436; on by default).
	KeepJournalSize bool `json:"keepJournalSize,omitempty"`
	// FullReadAtCutover reads every used block in the final round instead
	// of only what change tracking reports.
	FullReadAtCutover bool `json:"fullReadAtCutover"`
	// RescanFirst makes a new job's first round compare the receiver's
	// disks with the source (a failback onto disks holding an older copy).
	RescanFirst bool       `json:"rescanFirst,omitempty"`
	CutoverAt   *time.Time `json:"cutoverAt,omitempty"`
	// FilesOnly is a live target move (rule 215) whose every drive, the
	// system drive included, is copied as files by the console: the job
	// sends no disk blocks and its rounds only keep the schedule, the
	// cutover and the old server's shutdown. Older agents refuse it.
	FilesOnly bool `json:"filesOnly,omitempty"`
	// Space keeps free space on the server's own volumes: a round waits
	// rather than take its shadow copies (or LVM snapshots) when a volume it
	// reads would keep less (prodguard.go). nil uses replDefaultSpace;
	// both values 0 turn the check off.
	Space *replSpace `json:"space,omitempty"`
	// LiveCapture streams writes between rounds through the live capture
	// driver when it is loaded (repl_livecap.go, rules 342-343). An
	// additional method: rounds stay. No control sets it until the driver
	// is Microsoft-signed; older agents ignore it.
	LiveCapture bool `json:"liveCapture,omitempty"`
	// FirstRoundAt holds a job that has never run until then (rule 371):
	// its migration plan's start time, or a hold the console keeps while
	// the plan's other servers fill its "copied at once". It never stops or
	// delays a job that has run; older agents ignore it and start at once.
	FirstRoundAt *time.Time `json:"firstRoundAt,omitempty"`
}

// replSpace is the free space a replication job keeps on its source volumes.
type replSpace struct {
	ReservePercent int `json:"reservePercent"`
	ReserveGB      int `json:"reserveGB"`
}

// replDefaultSpace is what jobs without their own setting keep free. A
// shadow copy grows only by what is written during the round, so the
// estimate is small: 2 GB per volume.
var replDefaultSpace = replSpace{ReservePercent: 10, ReserveGB: 20}

func (s *replSpace) validate() error {
	if s == nil {
		return nil
	}
	if s.ReservePercent < 0 || s.ReservePercent > 50 || s.ReserveGB < 0 || s.ReserveGB > 100000 {
		return errors.New("keep 0 to 50% and 0 to 100000 GB free on the server's volumes")
	}
	return nil
}

func (s *replSpace) settings() (pgSettings, bool) {
	space := replDefaultSpace
	if s != nil {
		space = *s
	}
	if space.ReservePercent == 0 && space.ReserveGB == 0 {
		return pgSettings{}, false
	}
	settings := defaultPGSettings()
	settings.ReservePercent, settings.ReserveGB = space.ReservePercent, space.ReserveGB
	settings.GrowthPercent, settings.GrowthMinGB = 0, 2
	return settings, true
}

// checkSpace reads the free space of the volumes on the job's disks and
// holds the round when one would keep less than the job's reserve. A volume
// whose space cannot be read is not checked; the round goes on.
func (a *replAgent) checkSpace(spec replJobSpec, sources []string) error {
	settings, on := spec.Space.settings()
	if !on || a.spaceFree == nil {
		return nil
	}
	disks, err := a.platform.ListDisks()
	if err != nil {
		return nil
	}
	want := map[string]bool{}
	for _, source := range sources {
		want[source] = true
	}
	volumes := []pgVolume{}
	for _, disk := range disks {
		if !want[disk.ID] {
			continue
		}
		for _, volume := range disk.Volumes {
			if len(volume.Mounts) == 0 {
				continue
			}
			free, total, ok := a.spaceFree(volume.Mounts[0])
			if !ok || total == 0 {
				continue
			}
			volumes = append(volumes, pgVolume{Key: volume.Name, Label: volume.Mounts[0], Free: int64(free), Capacity: int64(total), VMBytes: volume.Length})
		}
	}
	if err := pgCheckFree(settings, volumes); err != nil {
		text := strings.Replace(err.Error(), "Waiting for space on datastore", "Waiting for space on volume", 1)
		text = strings.Replace(text, "this VM's snapshot may grow by", "the shadow copy may grow by", 1)
		text = strings.Replace(text, "kept free for production (Help > Settings)", "kept free for this server (the job's settings)", 1)
		return &pgHoldError{Reason: text}
	}
	return nil
}

type replReviewedReadKey struct{}

type replDiskStatus struct {
	RawRead  *vmFinalMeasure    `json:"rawRead,omitempty"`
	Transfer *replTransferStats `json:"transfer,omitempty"`
	Source   string             `json:"source"`
	Target   string             `json:"target"`
	Size     int64              `json:"size"`
	Passes   int                `json:"passes"`
	Verified bool               `json:"verified"`
	Chunks   int                `json:"chunks"`
	Done     int                `json:"done"`
	Read     int64              `json:"read"`
	Sent     int64              `json:"sent"`
	Changed  int                `json:"changed"`
	// WorkTotal and WorkDone are the round's bytes of data in use and how
	// many of them are done (vmCopyProgress), for an honest bar and ETA.
	WorkTotal int64  `json:"workTotal,omitempty"`
	WorkDone  int64  `json:"workDone,omitempty"`
	Error     string `json:"error,omitempty"`
	// Identity is the source disk's partition table identity as the last
	// round read it (rule 224): the console keeps it so failback writes
	// only the disks this job copied.
	Identity string `json:"identity,omitempty"`
	// Forward is how the receiver last passed this copy on (cascading).
	Forward *vmForwardStatus `json:"forward,omitempty"`
	// ResumedAt is where this round resumed an interrupted full pass (rule
	// 213), and DiskSize the source disk's size, so the bar shows the
	// whole disk's progress after an update or a save, never 0%.
	ResumedAt       int64     `json:"resumedAt,omitempty"`
	DiskSize        int64     `json:"diskSize,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	FinishedAt      time.Time `json:"finishedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds,omitempty"`
	VerifySeconds   float64   `json:"verifySeconds,omitempty"`
}

// replRoundDiskRecord captures one disk's outcome and timings for a finished round.
type replRoundDiskRecord struct {
	Source          string    `json:"source"`
	Target          string    `json:"target"`
	Size            int64     `json:"size,omitempty"`
	Read            int64     `json:"read,omitempty"`
	Sent            int64     `json:"sent,omitempty"`
	Changed         int       `json:"changed,omitempty"`
	Verified        bool      `json:"verified,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	FinishedAt      time.Time `json:"finishedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds,omitempty"`
	VerifySeconds   float64   `json:"verifySeconds,omitempty"`
	Error           string    `json:"error,omitempty"`
}

// replRoundRecord is one completed or failed replication round retained on the
// agent (bounded to replMaxRecentRounds) for console history ingestion.
type replRoundRecord struct {
	Bytes               *trendBytes           `json:"bytes,omitempty"`
	Seq                 int                   `json:"seq"`
	Round               int                   `json:"round,omitempty"`
	Kind                string                `json:"kind"`   // initial, sync, cutover
	Status              string                `json:"status"` // ok, warning, failed, canceled
	StartedAt           time.Time             `json:"startedAt"`
	FinishedAt          time.Time             `json:"finishedAt"`
	DurationSeconds     float64               `json:"durationSeconds"`
	RecoveryPoint       time.Time             `json:"recoveryPoint,omitempty"`
	Read                int64                 `json:"read,omitempty"`
	Sent                int64                 `json:"sent,omitempty"`
	Final               bool                  `json:"final,omitempty"`
	CutoverAttempt      int                   `json:"cutoverAttempt,omitempty"`
	StopServicesSeconds float64               `json:"stopServicesSeconds,omitempty"`
	Error               string                `json:"error,omitempty"`
	Disks               []replRoundDiskRecord `json:"disks,omitempty"`
	// FinalCopyByTarget: this cutover round sent nothing; the target makes
	// the final copy of the drives (rule 289).
	FinalCopyByTarget bool `json:"finalCopyByTarget,omitempty"`
}

type replJobStatus struct {
	// Hold is the cutover waiting for a person after its final round
	// failed (rule 299): the services stay stopped until Retry this part
	// or Roll back. Kept in memory only: an agent restart rolls back as
	// before.
	Hold *cutPause `json:"hold,omitempty"`
	// Identifies this pause only. A reviewed resume cannot cross an agent restart.
	ReturnPause  string         `json:"returnPause,omitempty"`
	ReturnReview string         `json:"returnReview,omitempty"`
	StopReceipt  *vrStopReceipt `json:"stopReceipt,omitempty"`
	Startup      *vrStartupRun  `json:"startup,omitempty"`
	LeavingMoved bool           `json:"leavingMoved,omitempty"`
	// MoveFinish is Finish the move on the moved server (rule 310).
	MoveFinish *fmStatus `json:"moveFinish,omitempty"`
	// ShareLocks are the file shares a cutover made read-only for clients,
	// with their permissions from before (rule 338). Kept until they are
	// given back: on cancel, rollback, or the moved server's first start.
	ShareLocks []replShareLock `json:"shareLocks,omitempty"`
	// Late is what changed on this server since the last round of its
	// cutover began (rule 734).
	Late *replLate `json:"late,omitempty"`
	// Monitor records only ownership of alerting. It never authorizes a takeover.
	Monitor *rmOwner `json:"monitor,omitempty"`
	// Checkpoint is the last complete primary disk set. Unlike RecoveryPoint,
	// a round that omitted a disk never advances it.
	Checkpoint        *replDiskCheckpoint `json:"checkpoint,omitempty"`
	Native            *nativePlan         `json:"native,omitempty"`
	Rehearsing        bool                `json:"rehearsing,omitempty"`
	RestoringServices bool                `json:"restoringServices,omitempty"`
	RehearsedAt       time.Time           `json:"rehearsedAt,omitempty"`
	State             string              `json:"state"`
	Message           string              `json:"message"`
	Rounds            int                 `json:"rounds"`
	// RecoveryPoint is the snapshot time of the last finished round.
	RecoveryPoint time.Time `json:"recoveryPoint"`
	// InitialCopyAt is when the first full copy finished: from then on the
	// receiver holds a whole copy and the job can be tested or cut over.
	InitialCopyAt time.Time        `json:"initialCopyAt"`
	LastStart     time.Time        `json:"lastStart"`
	LastEnd       time.Time        `json:"lastEnd"`
	NextRun       time.Time        `json:"nextRun"`
	LastDuration  float64          `json:"lastDurationSeconds"`
	LastRead      int64            `json:"lastRead"`
	LastSent      int64            `json:"lastSent"`
	TotalSent     int64            `json:"totalSent"`
	Failures      int              `json:"failures"`
	LastError     string           `json:"lastError,omitempty"`
	Disks         []replDiskStatus `json:"disks"`
	// RescanNext makes the next round rebuild the receiver's records from
	// the targets first (after a test failover booted them).
	RescanNext bool `json:"rescanNext"`
	// RescanBegun: a round of that rescan already started, so the next one
	// resumes at its checkpoint instead of comparing from 0 (rule 406).
	RescanBegun bool `json:"rescanBegun,omitempty"`
	// RescanID names the rescan asked for, so the receiver reads the copy for
	// it once (rule 683). Set when its first round starts.
	RescanID string `json:"rescanId,omitempty"`
	// KnownRounds: the round change tracking counts from and every try since
	// (rule 412). Saved before a round writes anything.
	KnownRounds []string `json:"knownRounds,omitempty"`
	// Consistent is true while the receiver's disks hold exactly the last
	// recovery point: after a finished round and until the next one starts.
	Consistent bool `json:"consistent"`
	// LiveAt is the marker the live capture stream last sent (rule 343);
	// zero when the job is not streaming.
	LiveAt time.Time `json:"liveAt,omitempty"`
	// PauseAfterRound pauses the job when the running (or next) round
	// finishes, so the receiver's disks stay at one recovery point (a test
	// failover on a platform clones them).
	PauseAfterRound bool      `json:"pauseAfterRound,omitempty"`
	CutoverAt       time.Time `json:"cutoverDone,omitempty"`
	// FinalCopyByTarget: the cutover stopped this server's services but
	// sent no disk data, because the target copies the drives as files and
	// makes their final copy after it (a files-method live target move,
	// rule 289). Cut over then means "services stopped", never "every disk
	// verified".
	FinalCopyByTarget bool `json:"finalCopyByTarget,omitempty"`
	// Shutdown is the planned shutdown of this server after its cutover
	// (rule 686): saved until it went off, and red when it stayed on.
	Shutdown *replShutdownPlan `json:"shutdown,omitempty"`
	// SourceWas is the computer that was to go off after its cutover, so the
	// same one is known when it is turned on again (rule 698).
	SourceWas *replSourceWas `json:"sourceWas,omitempty"`
	// Public digest, never the private grant carried on the copied disk.
	BootReceipt string `json:"bootReceipt,omitempty"`
	// CutoverAsked is when a cutover was asked for that first compares
	// everything while the services run (rule 424), until they are stopped.
	CutoverAsked time.Time `json:"cutoverAsked,omitempty"`
	// CutoverSetAt is when the scheduled cutover was set. A round that
	// fails after it holds the schedule (AGENTS rule 260): the cutover is
	// not started on a copy whose latest attempt failed.
	CutoverSetAt time.Time `json:"cutoverSetAt,omitempty"`
	Notes        []string  `json:"notes,omitempty"`
	// ShortJournals are the drives the last round read whole because their
	// change journal is too short (rule 425).
	ShortJournals []replShortJournal `json:"shortJournals,omitempty"`
	// LastProgress is when the running round last read or sent a chunk,
	// and Phase what it was doing (copying, finishing); the console warns
	// when it stops moving.
	LastProgress time.Time `json:"lastProgress,omitempty"`
	Phase        string    `json:"phase,omitempty"`
	// StallAfterSeconds is how long the watchdog waits before it stops a
	// round that is not moving and tries again.
	StallAfterSeconds int64 `json:"stallAfterSeconds,omitempty"`
	// ServiceStop is the cutover's stop of the job's services, one by one
	// (rule 303): the console shows which runs now and how many stopped.
	// Replaced, never changed in place, so a view copied under the lock
	// stays as it was.
	ServiceStop *replSvcProgress `json:"serviceStop,omitempty"`
	// CutoverAttempt is the attempt of the final round while cutting over.
	CutoverAttempt int `json:"cutoverAttempt,omitempty"`
	// LogFolder is where the agent keeps this job's log on its computer.
	LogFolder string `json:"logFolder,omitempty"`
	// Also is how each other target is doing (repl_fanout.go).
	Also         []replTargetStatus `json:"also,omitempty"`
	RoundSeq     int                `json:"roundSeq,omitempty"`
	RecentRounds []replRoundRecord  `json:"recentRounds,omitempty"`
}

type replAlert struct {
	ID      int       `json:"id"`
	Time    time.Time `json:"time"`
	Job     string    `json:"job"`
	JobName string    `json:"jobName"`
	Level   string    `json:"level"` // warning or error
	Kind    string    `json:"kind"`  // rpo, failing, cutover, stopped, missed
	Text    string    `json:"text"`
	Cleared bool      `json:"cleared"`
}

// replJobView is what the agent shows the console: the spec without the
// pairing code, and the status.
type replJobView struct {
	MonitorVersion int `json:"monitorVersion,omitempty"`
	// Recovery is calculated on the observing console, never accepted from the agent.
	Recovery         *replRecovery `json:"recovery,omitempty"`
	RecoveryTracking bool          `json:"recoveryTracking,omitempty"`
	Spec             replJobSpec   `json:"spec"`
	Status           replJobStatus `json:"status"`
	RPOSecond        int64         `json:"rpoSeconds"`
	HasCode          bool          `json:"hasCode"`
	// IdleSeconds is how long the running round has gone without reading
	// or sending anything, measured on the agent's clock.
	IdleSeconds int64 `json:"idleSeconds,omitempty"`
	// StopAgeMs is how long ago the stop of the services began, measured on
	// the agent's clock (rule 441).
	StopAgeMs int64 `json:"stopAgeMs,omitempty"`
	// AwakeMs is how long the agent's Windows runs since it started: a
	// cutover sees by it that the old server was started again (rule 441).
	AwakeMs int64 `json:"awakeMs,omitempty"`
	// FailedOverAt is when this console saw the job finish its cutover,
	// shown when the new machine's agent cannot report it (rule 224).
	FailedOverAt time.Time `json:"failedOverAt,omitempty"`
	// TimedCutover is the live move's cutover at a set time, read from the
	// computer that keeps it (rule 386). The agent never learns of it.
	TimedCutover *lcTimed `json:"timedCutover,omitempty"`
	// CutoverOwner is the console driving this job's cutover (rule 289).
	CutoverOwner *replCutoverOwnerView `json:"cutoverOwner,omitempty"`
}

// replOpenedDisks are the snapshots of one round.
type replOpenedDisks struct {
	Sources  map[string]vmCopySource
	Snapshot time.Time
	Notes    []string
	Short    []replShortJournal
	// Ranges optionally limits a disk's round to changed areas, and Used
	// to the areas in use (both nil: read everything).
	Ranges map[string][]vmCopyRange
	Used   map[string][]vmCopyRange
	// Commit is called after every disk of the round was sent, with each
	// disk's result, so change tracking can move its marker forward. It
	// may be nil.
	Commit func(results map[string]*vmCopyResult) error
	// A checkpoint belongs only to the receiver that confirmed it.
	Passes      map[string]*replPassWriter
	ResumeDisks map[string]bool
	// Rescanned: the round compared the receiver's own disks because they
	// may have changed there (a rollback). What differed is then no proof
	// that change tracking missed something (rule 411). Set before Commit.
	Rescanned bool
	Close     func()
}

// startsOver reports disks this round reads whole without a base to resume
// from, because change tracking is off or not available for them.
func (o *replOpenedDisks) startsOver() bool {
	for source := range o.Sources {
		if ranges, known := o.Ranges[source]; known && ranges == nil && o.Passes != nil && o.Passes[source] == nil {
			return true
		}
	}
	return false
}

// replDiskErrorText is what a disk's row says when its copy ends with an error.
// A round that was stopped is no fault of the disk; the job says why it stopped.
func replDiskErrorText(ctx context.Context, err error) string {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return ""
	}
	return err.Error()
}

func replStoppedText(startsOver bool) string {
	if startsOver {
		return "The round was stopped. The next one compares the disk from the start, because change tracking is off or cannot be used. Only what differs is sent."
	}
	return "The round was stopped; the next one resumes where it stopped."
}

// releaseTrackingLocked lets the platform drop what it keeps between rounds
// (the Linux agent's tracking snapshots) once a job is cut over and no round
// follows. It runs in the background, outside the lock.
func (a *replAgent) releaseTrackingLocked(job *replJob) {
	if releaser, ok := a.platform.(interface{ ReleaseTracking(job string) }); ok {
		id := job.spec.ID
		go releaser.ReleaseTracking(id)
	}
}

// replPlatform is what the agent needs from the operating system.
type replPlatform interface {
	Name() string
	ListDisks() ([]replDiskInfo, error)
	// OpenDisks snapshots the disks and opens each for reading.
	OpenDisks(ctx context.Context, job string, sources []string, allowLive bool, log func(string)) (*replOpenedDisks, error)
	StopServices(names []string, log func(string)) error
	StartServices(names []string, log func(string)) error
	Shutdown(log func(string)) error
}

type replDiskInfo struct {
	ID     string `json:"id"`
	Size   int64  `json:"size"`
	Model  string `json:"model,omitempty"`
	Serial string `json:"serial,omitempty"`
	System bool   `json:"system"`
	// Removable is a USB, FireWire, SD or other removable disk; Bus names
	// how it is attached (USB, SATA, SAS, NVMe, iSCSI, ...), when known.
	Removable bool             `json:"removable,omitempty"`
	Bus       string           `json:"bus,omitempty"`
	Volumes   []replVolumeInfo `json:"volumes"`
	// Identity is the disk's partition table identity (vmReadDiskIdentity),
	// which failback matches to the original disks (rule 215).
	Identity string `json:"identity,omitempty"`
}

type replVolumeInfo struct {
	Name       string   `json:"name"`
	Mounts     []string `json:"mounts"`
	FileSystem string   `json:"fileSystem"`
	Length     int64    `json:"length"`
	Kind       string   `json:"kind,omitempty"` // simple, spanned, striped, mirrored, lvm
	// Used is the data the mounted volume holds (its size less its free
	// space), for the job's estimate (rule 223); 0 when not known.
	Used int64 `json:"used,omitempty"`
	// ShadowStorageBytes is the disk space allocated on this volume for
	// Windows Volume Shadow Copies (System Volume Information), when known.
	ShadowStorageBytes int64 `json:"shadowStorageBytes,omitempty"`
}

// replNoteUsed fills each mounted volume's used data from its free space.
func replNoteUsed(disks []replDiskInfo, free func(string) (uint64, uint64, bool)) {
	if free == nil {
		return
	}
	for i := range disks {
		for j := range disks[i].Volumes {
			v := &disks[i].Volumes[j]
			if v.Used > 0 || len(v.Mounts) == 0 {
				continue
			}
			if left, total, ok := free(v.Mounts[0]); ok && total > 0 && left <= total {
				v.Used = int64(total - left)
			}
		}
	}
}

// replNoteShadowStorage fills each volume's allocated shadow-copy storage
// bytes when the platform reports them (Windows VSS diff areas).
func replNoteShadowStorage(disks []replDiskInfo, query func([]string) map[string]int64) {
	if query == nil {
		return
	}
	var keys []string
	seen := map[string]bool{}
	addKey := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		keys = append(keys, k)
	}
	for i := range disks {
		for j := range disks[i].Volumes {
			v := &disks[i].Volumes[j]
			if v.ShadowStorageBytes > 0 {
				continue
			}
			if len(v.Mounts) > 0 {
				addKey(v.Mounts[0])
			} else if v.Name != "" {
				addKey(v.Name)
			}
		}
	}
	if len(keys) == 0 {
		return
	}
	got := query(keys)
	if len(got) == 0 {
		return
	}
	for i := range disks {
		for j := range disks[i].Volumes {
			v := &disks[i].Volumes[j]
			if v.ShadowStorageBytes > 0 {
				continue
			}
			if len(v.Mounts) > 0 {
				if n := got[strings.TrimSpace(v.Mounts[0])]; n > 0 {
					v.ShadowStorageBytes = n
					continue
				}
			}
			if v.Name != "" {
				if n := got[strings.TrimSpace(v.Name)]; n > 0 {
					v.ShadowStorageBytes = n
				}
			}
		}
	}
}

type replJob struct {
	boot     *bootParcel
	spec     replJobSpec
	status   replJobStatus
	running  bool
	deleting bool // Delete was asked for: no round starts, and the job goes when the one that runs has ended
	cancel   context.CancelFunc
	throttle *vmThrottle
	logs     []string
	cutover  bool // a cutover was asked for
	// pending is a change saved while a round ran: the round is stopped and
	// the change applied the moment it ends (applyPendingLocked).
	pending *replJobSpec
	// interrupted: the agent's previous run ended during this job's round.
	interrupted bool
	// cutUndone: that round was a cutover, which is rolled back now.
	cutUndone bool
	// restartServices: the agent's previous run ended during a cutover
	// that had stopped services; they are started again (rollback).
	restartServices bool
	recovery        *replServiceRecovery
	// Scoped to one live target request. A restart, shutdown or different
	// attempt invalidates automatic recovery. Never return this in Jobs.
	liveAttempt       string
	recovering        bool
	backSeen          time.Time // when this run found the old server on again (rule 698)
	shutdownRequested bool      // one request for this cutover; the saved plan is in status.Shutdown
	// lookDrives and lookSince are where the journals stood before the last
	// round of a finished cutover began (rules 734 and 735).
	lookDrives []replLookDrive
	lookSince  time.Time
	// generation counts rounds, so a round the watchdog abandoned never
	// writes into a later round's status.
	generation int
	// lastErr is the error of the last round (nil when it succeeded).
	lastErr error
	// cancelCutover: the operator cancelled the running cutover;
	// stopCutover stops it, including between attempts.
	cancelCutover bool
	// rescanID is the rescan the running round does (rule 683).
	rescanID    string
	stopCutover context.CancelFunc
	// holdAnswer receives the person's answer to a held cutover (rule
	// 299): true retries the final round, false rolls back.
	holdAnswer chan bool
	// parkedAt is when a cutover was asked for while the job was paused,
	// on this agent's own clock (rule 289). A Resume more than
	// replParkedCutover later drops it: the console that asked has stopped
	// driving it, and a cutover must never start unattended.
	parkedAt time.Time
	// pauseAfterRollback: Pause anyway stopped a running cutover; the job
	// is paused, not resumed, once the services are started again.
	pauseAfterRollback bool
	// verifyAhead: the round that starts reads its copy back too, so that a
	// cutover's last round reads back only what was written since (rule 400).
	verifyAhead bool
	// aheadFor is the scheduled cutover that such a round was started for.
	aheadFor time.Time
	// ahead is the comparison before a cutover (repl_ahead.go, rule 424).
	ahead replAhead
	// stoppedAt is the cutover time a repeated last round keeps (rule 728).
	stoppedAt time.Time
	// cutoverBy is the console that drives this job's cutover (a key id,
	// replConsoleID); only it may act on the job while its lease is fresh.
	cutoverBy string
	// Live capture (repl_livecap.go): liveReady says the last round began
	// capture; liveCancel stops the stream, which closes liveDone.
	liveReady  bool
	startsOver bool // a stopped round cannot be resumed (replOpenedDisks.startsOver)
	liveCancel context.CancelFunc
	liveDone   chan struct{}
	// liveNames is each disk's source name as the receiver recorded it.
	liveNames map[string]string
}

// replParkedCutover is how long a cutover asked for on a paused job waits
// for the Resume of the console that asked (1045 resumes at once).
var replParkedCutover = 2 * time.Minute

// replCutoverLease is how long a console that drives a cutover keeps it
// after it was last heard from (every console polls every 10 seconds).
// After it, another console may press Take over.
var replCutoverLease = 10 * time.Minute

// replAgent runs jobs and keeps their records.
type replAgent struct {
	shutdownDelay time.Duration
	// jobsRead is when a console last read the jobs (rule 734).
	jobsRead time.Time
	// askedShutdownDelay is the delay of a shutdown that a live cutover asks
	// for: that cutover waits for this server to be off, so the delay only
	// lets the answer go out (rule 441).
	askedShutdownDelay time.Duration
	// resumeShutdownDelay is the shortest wait before a saved shutdown is
	// carried out by a started agent; bootedAt, for tests, when this server
	// started (repl_shutdown.go).
	resumeShutdownDelay time.Duration
	bootedAt            func() time.Time
	sourcePin           string
	bootDevice          string // local Windows hardware pin, independent of the copied installation
	// fromCopy are the jobs that came with the copy this server was first
	// started from, at this start only.
	fromCopy []string
	// bootDisk is bootDevice without the size (rule 692).
	bootDisk string
	// machine identifies this computer, whatever disk it runs from (rule 687).
	machine string
	// shareLook, for tests, is the wait between two looks at the shares.
	shareLook time.Duration
	// diskWait is the time between tries to bring a disk online.
	diskWait time.Duration
	jobsNote string // rule 334: the job records came from an earlier copy or were lost
	mu       sync.Mutex
	dir      string
	platform replPlatform
	jobs     map[string]*replJob
	alerts   []replAlert
	alertID  int
	now      func() time.Time
	newSink  func(ctx context.Context, link replReceiverLink, target string) (replSink, error)
	// probeReceiver asks a receiver for its disks with the job's pin and
	// code; reachReceiver uses it to choose between the receiver's addresses.
	probeReceiver func(ctx context.Context, address, thumbprint, code string) (bool, []vmReceiverDisk, error)
	// heldCopies asks a receiver which disks it holds for a VM, before a
	// cutover stops anything (rule 707). Receivers before 3.6.182 don't say.
	heldCopies func(ctx context.Context, link replReceiverLink) (map[string]string, error)
	// spaceFree reads a mounted volume's free and total bytes for the
	// space check; nil skips it.
	spaceFree func(mount string) (free, total uint64, ok bool)
	// shadowStorage reads allocated VSS shadow-copy storage bytes per volume;
	// nil skips it (non-Windows or tests).
	shadowStorage func(volumes []string) map[string]int64
	notify        func(replAlert)
	wg            sync.WaitGroup
	stopping      bool
	// updateHold: an update is arriving, so no new round starts before this
	// time (rule 375). It always ends by itself.
	updateHold time.Time
	// lastStop says how the agent's previous run ended when that was not
	// a clean stop (see replCheckPreviousStop); empty otherwise.
	lastStop   string
	lastStopAt time.Time
	// moved lists the jobs cut over to the computer this agent runs in: it
	// is the old server's agent, copied into the moved server (rule 258).
	moved map[string]bool
	// consoles is when each console (replConsoleID) was last heard from,
	// on this agent's clock, and its computer name (rule 289).
	consoles map[string]replConsoleSeen
}

// replMovedLeaver is the platform part of switching a moved server back to
// the computer's own Windows (rule 259); Windows only.
type replMovedLeaver interface {
	LeaveMovedServer(log func(string)) error
}

// replMovedSpec is how the moved server answers hello: the job IDs it was
// moved for, so a console never mistakes it for the old server.
func (a *replAgent) movedJobs() []string {
	var out []string
	for id := range a.moved {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// replCrashLog receives the Go runtime's own output when the agent process
// crashes (standard error is pointed at it); replErrorLog receives internal
// errors the agent caught, which failed one round but not the agent.
const (
	replCrashLog = "agent-crash.log"
	replErrorLog = "agent-errors.log"
)

// recordPanic turns a recovered panic into an error and saves its stack to
// the agent's crash log, so the details survive.
func (a *replAgent) recordPanic(job *replJob, r interface{}) error {
	stack := debug.Stack()
	err := fmt.Errorf("internal error in the agent: %v", r)
	path := filepath.Join(a.dir, "Logs", replErrorLog)
	if file, openErr := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); openErr == nil {
		fmt.Fprintf(file, "%s  job %s: %v (recovered; the round failed)\n%s\n", a.now().UTC().Format(time.RFC3339), job.spec.ID, r, stack)
		file.Close()
	}
	a.mu.Lock()
	a.logLocked(job, "%s. Details are in %s.", err.Error(), path)
	a.mu.Unlock()
	return err
}

// replSink is a vmCopySink the agent can tune per round.
type replSink interface {
	vmCopySink
	Configure(compress bool, throttle *vmThrottle, rescan bool)
}

// replNewRescanID names one rescan somebody asked for.
func replNewRescanID() string {
	id := make([]byte, 8)
	rand.Read(id)
	return hex.EncodeToString(id)
}

func (s *vmRemoteSink) Configure(compress bool, throttle *vmThrottle, rescan bool) {
	s.Compress, s.Throttle, s.Rescan = compress, throttle, rescan
}

type replSaved struct {
	Version int            `json:"version"`
	Jobs    []replSavedJob `json:"jobs"`
	Alerts  []replAlert    `json:"alerts"`
	AlertID int            `json:"alertId"`
}

type replSavedJob struct {
	Boot     *bootParcel          `json:"boot,omitempty"`
	Recovery *replServiceRecovery `json:"serviceRecovery,omitempty"`
	Spec     replJobSpec          `json:"spec"`
	Status   replJobStatus        `json:"status"`
}

const replOnDestination = "This job targets the disk running Windows here. Keep the old job paused. Confirm which server owns the workload before setting up protection."

func (a *replAgent) targetsBootDevice(spec replJobSpec) bool {
	if a.bootDevice == "" {
		return false
	}
	for _, disk := range spec.Disks {
		if strings.EqualFold(disk.TargetDevice, a.bootDevice) && vmReceiverDiskName.MatchString(strings.TrimSpace(disk.Target)) {
			return true
		}
	}
	return false
}

func newReplAgent(dir string, platform replPlatform) (*replAgent, error) {
	if err := os.MkdirAll(filepath.Join(dir, "Logs"), 0700); err != nil {
		return nil, err
	}
	a := &replAgent{dir: dir, platform: platform, jobs: map[string]*replJob{}, now: time.Now, shutdownDelay: 30 * time.Second, askedShutdownDelay: 2 * time.Second, resumeShutdownDelay: replShutdownResume}
	a.newSink = func(ctx context.Context, link replReceiverLink, target string) (replSink, error) {
		return newVMRemoteSink(ctx, link.Address, link.Thumbprint, link.Code, target)
	}
	a.probeReceiver = vmReceiverDescribe
	a.heldCopies = vmReceiverHolds
	if local, ok := platform.(interface{ bootDeviceID() string }); ok {
		if id := local.bootDeviceID(); recoveryDigest(id) {
			a.bootDevice = id
		}
	}
	if local, ok := platform.(interface{ bootDiskID() string }); ok {
		if id := local.bootDiskID(); recoveryDigest(id) {
			a.bootDisk = id
		}
	}
	if local, ok := platform.(interface{ machineID() string }); ok {
		if id := local.machineID(); recoveryDigest(id) {
			a.machine = id
		}
	}
	// A Windows shadow copy grows inside the volume it copies, so the
	// volume's free space decides whether a round may start. A Linux LVM
	// snapshot takes its space from the volume group, and lvcreate refuses
	// a snapshot the group cannot hold, so the file system is not checked.
	if runtime.GOOS == "windows" {
		a.spaceFree = pgMountFree
		a.shadowStorage = replShadowStorageAllocated
	}
	raw, note, err := replReadJobs(dir, a.now())
	if err != nil {
		return nil, err
	}
	a.jobsNote = note
	switch {
	case raw != nil:
		var saved replSaved
		if err := json.Unmarshal(raw, &saved); err != nil {
			return nil, fmt.Errorf("the job records in %s are damaged: %w", dir, err)
		}
		copied := replReadCopied(dir, a.bootDevice, a.machine, a.bootDisk)
		var found, paused []string // rule 687
		if copied.Sure {
			known, at := replMovedServerJobs(dir)
			for _, id := range a.replFinalCopyJobs(saved.Jobs) {
				if !known[id] {
					found = append(found, id)
				}
			}
			if len(found) > 0 {
				if len(known) == 0 {
					at = a.now().UTC().Truncate(time.Second)
				}
				for id := range known {
					found = append(found, id)
				}
				sort.Strings(found)
				if err := replWriteMoved(dir, found, at, len(known) == 0); err != nil {
					return nil, fmt.Errorf("this new server could not record that it was cut over, so its copied jobs were not started: %w", err)
				}
			}
		}
		moved, movedAt := replMovedServerJobs(dir)
		if len(moved) > 0 {
			vsSweepMovedAt.Store(movedAt)
		}
		a.moved = moved
		for _, item := range saved.Jobs {
			job := &replJob{spec: item.Spec, status: item.Status, recovery: item.Recovery, throttle: newVMThrottle(item.Spec.Throttle)}
			if moved[item.Spec.ID] {
				// Capture only the durable stop record of this completed live cutover,
				// never a rehearsal, an inferred selection or a pending rollback.
				if job.status.StopReceipt == nil && !job.status.Rehearsing && job.recovery != nil && !job.recovery.RestartPending &&
					(job.status.State == replStateCutDone && !rdyZero(job.status.CutoverAt) || job.status.State == replStateCutover && job.status.CutoverAttempt > 0) {
					job.status.StopReceipt = &vrStopReceipt{Mark: movedAt, Names: append([]string(nil), job.recovery.Names...)}
				}
				job.recovery = nil
				if run := job.status.Startup; run != nil && run.State == "running" {
					run.State = "interrupted"
					run.Ended = a.now().UTC()
				}
			}
			if moved[item.Spec.ID] && job.status.State != replStateCutDone {
				// This agent runs in the moved server: the live target
				// cutover copied it in the middle of its cutover and marked
				// the job (rule 258). It is cut over; never replicate again
				// or restart the services, which run here already.
				job.status.State = replStateCutDone
				if job.status.CutoverAt.IsZero() {
					job.status.CutoverAt = movedAt
				}
				job.status.CutoverAttempt, job.status.Phase, job.status.NextRun = 0, "", time.Time{}
				job.status.LastError = ""
				job.status.Message = replMovedText
				job.recovery = nil
				if copied.Sure {
					// What was open when the disk was copied is the old server's.
					for i := range saved.Alerts {
						if saved.Alerts[i].Job == item.Spec.ID {
							saved.Alerts[i].Cleared = true
						}
					}
				}
			}
			// A raw system image includes jobs.json from inside the final
			// snapshot. On the actual destination this is not a source crash.
			// Keep the reviewed mapping for return, but never infer success,
			// restart source services or retry the inherited job here.
			if job.status.State != replStateCutDone && a.targetsBootDevice(job.spec) {
				job.boot = inheritBoot(item, a.bootDevice)
				job.status.State, job.status.Message = replStatePaused, replOnDestination
				job.status.Consistent, job.status.Rehearsing = false, false
				job.status.CutoverAttempt, job.status.Phase = 0, ""
				job.status.NextRun, job.status.LastError = time.Time{}, ""
				job.recovery = nil
			}
			if copied.Sure && !moved[item.Spec.ID] && job.status.State != replStateCutDone && item.Spec.ReturnID == "" && !a.targetsBootDevice(job.spec) {
				job.pauseOnCopy()
				paused = append(paused, item.Spec.ID)
			}
			// Versions up to 3.6.53 left a stopped round's own error on its disk.
			for i := range job.status.Disks {
				if d := &job.status.Disks[i]; strings.HasSuffix(d.Error, context.Canceled.Error()) {
					d.Error = ""
				}
			}
			// A held cutover (rule 299) does not survive an agent restart:
			// it rolls back below like any interrupted cutover.
			job.status.Hold = nil
			if job.status.State == replStateSyncing || job.status.State == replStateCutover {
				job.status.Consistent = false
				// The agent stopped during a round: run it again.
				if job.status.State == replStateCutover && (len(job.spec.StopServices) > 0 || job.holdsSource()) {
					job.restartServices = true
				}
				if job.status.State == replStateCutover {
					job.cutUndone = !job.status.Rehearsing
					job.status.Message = "The agent restarted during the cutover, so it was rolled back; replication carries on. Cut over again when ready."
				} else {
					job.status.Message = "The agent restarted during a round; it runs again now."
				}
				job.status.State = replStateIdle
				job.status.CutoverAttempt, job.status.Phase = 0, ""
				job.interrupted = true
				job.status.NextRun = time.Time{}
			}
			if job.status.Rehearsing {
				job.status.Rehearsing = false
				if !moved[item.Spec.ID] {
					job.status.State = replStatePaused
					job.status.Message = "The rehearsal was interrupted. Check the source services before resuming."
				}
			}
			if job.status.State == replStatePaused && job.recovery != nil && job.recovery.RestartPending {
				job.restartServices = true
			}
			// Even an idle source can lose acknowledgements on a power
			// failure between rounds. Never elect it from the saved state.
			if job.spec.ReviewOnInterrupt && job.status.State != replStateCutDone && !a.targetsBootDevice(job.spec) {
				job.pauseReturn("The replacement agent restarted.")
			}
			job.status.Also = replTargetStatuses(job.spec, job.status.Also)
			job.logs = replTailFile(a.logPath(item.Spec.ID), 100)
			a.jobs[item.Spec.ID] = job
		}
		a.alerts, a.alertID = saved.Alerts, saved.AlertID
		a.dropAskedLocked()
		a.diskWait = 2 * time.Second
		a.fromCopy = append(append([]string(nil), found...), paused...)
		if len(found)+len(paused) > 0 {
			for _, id := range found {
				if job := a.jobs[id]; job != nil {
					a.logLocked(job, "This server was started from the cutover's copy. %s", replMovedText)
				}
			}
			for _, id := range paused {
				if job := a.jobs[id]; job != nil {
					a.logLocked(job, "%s", replOnCopy)
				}
			}
			// Before the running marker names this computer.
			if err := a.saveLocked(); err != nil {
				return nil, fmt.Errorf("this copied server could not save that its jobs are stopped, so they were not started: %w", err)
			}
		}
	}
	return a, nil
}

func (a *replAgent) logPath(id string) string {
	return filepath.Join(a.dir, "Logs", id+".log")
}

// Caller holds a.mu.
func (a *replAgent) saveLocked() error {
	saved := replSaved{Version: replDataVersion, AlertID: a.alertID, Alerts: a.alerts}
	for _, job := range a.jobs {
		// The editor acknowledges a pending edit before the cancelled pass
		// returns. Persist the accepted settings on every intervening write,
		// including a stop or crash before applyPendingLocked.
		if job.pending != nil && job.status.State != replStateCutDone {
			job = replStagedJob(job, *job.pending)
		}
		saved.Jobs = append(saved.Jobs, replSavedJob{Spec: job.spec, Status: job.status, Recovery: job.recovery, Boot: job.savedBoot()})
	}
	sort.Slice(saved.Jobs, func(i, j int) bool { return saved.Jobs[i].Spec.Name < saved.Jobs[j].Spec.Name })
	raw, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	return replWriteJobs(a.dir, raw)
}

// Caller holds a.mu.
func (a *replAgent) logLocked(job *replJob, format string, args ...interface{}) {
	line := uiLogStamp(a.now()) + "  " + fmt.Sprintf(format, args...)
	job.logs = append(job.logs, line)
	if len(job.logs) > replMaxLogLines {
		job.logs = job.logs[len(job.logs)-replMaxLogLines:]
	}
	path := a.logPath(job.spec.ID)
	if info, err := os.Stat(path); err == nil && info.Size() > replLogFileLimit {
		os.Rename(path, path+".old")
	}
	if file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
		file.WriteString(line + "\n")
		file.Close()
	}
}

func replTailFile(path string, lines int) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	all := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return all
}

// Caller holds a.mu.
func (a *replAgent) alertLocked(job *replJob, level, kind, text string) {
	for i := range a.alerts {
		if a.alerts[i].Job == job.spec.ID && a.alerts[i].Kind == kind && !a.alerts[i].Cleared {
			return // already raised and not yet cleared
		}
	}
	a.alertID++
	alert := replAlert{ID: a.alertID, Time: a.now().UTC(), Job: job.spec.ID, JobName: job.spec.Name, Level: level, Kind: kind, Text: text}
	a.alerts = append(a.alerts, alert)
	if len(a.alerts) > 200 {
		a.alerts = a.alerts[len(a.alerts)-200:]
	}
	a.logLocked(job, "ALERT: %s", text)
	if a.notify != nil {
		go a.notify(alert)
	}
}

// noteLocked records a milestone (an information alert that needs no
// action, so it is stored already cleared and never counts as open) and
// passes it to the event log. Caller holds a.mu.
func (a *replAgent) noteLocked(job *replJob, kind, text string) {
	a.alertID++
	alert := replAlert{ID: a.alertID, Time: a.now().UTC(), Job: job.spec.ID, JobName: job.spec.Name, Level: "info", Kind: kind, Text: text, Cleared: true}
	a.alerts = append(a.alerts, alert)
	if len(a.alerts) > 200 {
		a.alerts = a.alerts[len(a.alerts)-200:]
	}
	a.logLocked(job, "%s", text)
	if a.notify != nil {
		go a.notify(alert)
	}
}

// Caller holds a.mu.
func (a *replAgent) clearAlertsLocked(job *replJob, kind string) {
	for i := range a.alerts {
		if a.alerts[i].Job == job.spec.ID && a.alerts[i].Kind == kind && !a.alerts[i].Cleared {
			a.alerts[i].Cleared = true
			a.logLocked(job, "Cleared: %s", a.alerts[i].Text)
		}
	}
}

// isMovedServer reports whether this agent runs in the server a live move
// switched to (moved-server.json, rule 258).
func (a *replAgent) isMovedServer() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.moved) > 0
}

// replMovedServerJobs reads moved-server.json, which a live target
// cutover's Prepare writes into the copy's agent folder (rule 258): the jobs
// that were cut over to the computer this agent now runs in.
func replMovedServerJobs(dir string) (map[string]bool, time.Time) {
	raw, err := os.ReadFile(filepath.Join(dir, "moved-server.json"))
	if err != nil {
		return nil, time.Time{}
	}
	var mark struct {
		Jobs []string  `json:"jobs"`
		At   time.Time `json:"at"`
	}
	if json.Unmarshal(raw, &mark) != nil {
		return nil, time.Time{}
	}
	out := map[string]bool{}
	for _, id := range mark.Jobs {
		out[id] = true
	}
	if mark.At.IsZero() {
		mark.At = time.Now().UTC()
	}
	return out, mark.At
}

func replNewID() string {
	raw := make([]byte, 8)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

var replServiceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.@:-][A-Za-z0-9 _.$@:-]{0,79}$`)

// validateReplSpec checks a job and fills defaults. existing is the job's
// current spec when it is being changed.
func validateReplSpec(spec *replJobSpec, existing *replJobSpec) error {
	if spec.ReviewOnInterrupt && spec.ReturnID == "" {
		return errors.New("interruption review requires a guided reverse job")
	}
	spec.Name = strings.TrimSpace(spec.Name)
	level, err := vmCleanCompressLevel(spec.CompressLevel)
	if err != nil {
		return err
	}
	spec.CompressLevel = level
	if spec.Name == "" || len(spec.Name) > 80 {
		return errors.New("give the job a name of up to 80 characters")
	}
	if len(spec.Disks) > 32 || (len(spec.Disks) == 0 && !spec.FilesOnly) {
		return errors.New("choose from 1 to 32 disks to replicate")
	}
	sources, targets := map[string]bool{}, map[string]bool{}
	for i, disk := range spec.Disks {
		disk.Source, disk.Target = strings.TrimSpace(disk.Source), strings.TrimSpace(disk.Target)
		if disk.Source == "" || len(disk.Source) > 64 || strings.ContainsAny(disk.Source, "\r\n\"'`$;|&<>") {
			return fmt.Errorf("disk %d has no valid source", i+1)
		}
		if !vmReceiverName.MatchString(disk.Target) && !vmReceiverDiskName.MatchString(disk.Target) {
			return fmt.Errorf("choose where disk %s goes on the receiver (a .vhdx name or disk-N)", disk.Source)
		}
		if disk.TargetDevice != "" {
			if _, err := hex.DecodeString(disk.TargetDevice); err != nil || len(disk.TargetDevice) != 64 || !vmReceiverDiskName.MatchString(disk.Target) {
				return errors.New("invalid destination hardware reference. Check the receiver again")
			}
		}
		if sources[disk.Source] {
			return fmt.Errorf("disk %s is listed twice", disk.Source)
		}
		if targets[strings.ToLower(disk.Target)] {
			return fmt.Errorf("two disks go to %s; choose a different target for each", disk.Target)
		}
		sources[disk.Source], targets[strings.ToLower(disk.Target)] = true, true
		spec.Disks[i] = disk
	}
	address, err := vmReceiverAddress(spec.Receiver.Address)
	if err != nil {
		return err
	}
	spec.Receiver.Address = address
	if spec.Receiver.Alternates, err = replCleanAlternates(address, spec.Receiver.Alternates); err != nil {
		return err
	}
	spec.Receiver.Thumbprint = vmNormalizeThumbprint(spec.Receiver.Thumbprint)
	if spec.Receiver.Thumbprint == "" {
		return errors.New("enter the receiver's certificate thumbprint (64 characters)")
	}
	if existing != nil && existing.Receiver.Thumbprint == spec.Receiver.Thumbprint {
		for i, d := range spec.Disks {
			for _, old := range existing.Disks {
				if old.TargetDevice == "" || !strings.EqualFold(old.Target, d.Target) {
					continue
				}
				if d.TargetDevice != "" && d.TargetDevice != old.TargetDevice {
					return errors.New("a reviewed destination disk changed. Select a different target before saving")
				}
				spec.Disks[i].TargetDevice = old.TargetDevice
			}
		}
	}
	if spec.Receiver.Code == "" && existing != nil && existing.Receiver.Thumbprint == spec.Receiver.Thumbprint && replLinkHasAddress(existing.Receiver, spec.Receiver.Address) {
		spec.Receiver.Code = existing.Receiver.Code // unchanged receiver: keep its code
	}
	if len(vmNormalizePairingCode(spec.Receiver.Code)) != 20 {
		return errors.New("enter the receiver's 20-character pairing code")
	}
	if err := replCleanFanout(spec, existing); err != nil {
		return err
	}
	if spec.IntervalMinutes < 0 || spec.IntervalMinutes > 24*60 {
		return errors.New("the interval must be from 0 (continuous) to 1440 minutes")
	}
	if spec.RPOMinutes == 0 {
		spec.RPOMinutes = replDefaultRPO
	}
	if spec.RPOMinutes < 1 || spec.RPOMinutes > 7*24*60 {
		return errors.New("the recovery point alert must be from 1 minute to 7 days")
	}
	if err := spec.Space.validate(); err != nil {
		return err
	}
	if err := spec.Throttle.Validate(); err != nil {
		return err
	}
	if len(spec.StopServices) > 0 {
		spec.NoStopFor = ""
	}
	if spec.NoStopFor != "" && !vrValidText(spec.NoStopFor, 1, 128) {
		return errors.New("the service decision does not identify a valid source")
	}
	return checkCutoverServices(spec.StopServices)
}

// Validate manual input in the console as well as on the source, including older peers.
func checkCutoverServices(names []string) error {
	if len(names) > 50 {
		return errors.New("list at most 50 services to stop at cutover")
	}
	for i, name := range names {
		name = strings.TrimSpace(name)
		if !replServiceNamePattern.MatchString(name) {
			return fmt.Errorf("%q is not a service name", name)
		}
		if why := replCutoverBlock(name); why != "" {
			return fmt.Errorf("%s: %s", name, why)
		}
		names[i] = name
	}
	return nil
}

// Jobs lists every job, without pairing codes.
func (a *replAgent) Jobs() []replJobView {
	a.mu.Lock()
	defer a.mu.Unlock()
	views := []replJobView{}
	now := a.now()
	for _, job := range a.jobs {
		views = append(views, a.viewLocked(job, now))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Spec.Name < views[j].Spec.Name })
	return views
}

// Caller holds a.mu.
func (a *replAgent) viewLocked(job *replJob, now time.Time) replJobView {
	// A change saved while a round runs is applied when the round ends;
	// until then the editor shows it, so reopening Change never shows the
	// old settings (2026-12-08: services and an untick seemed lost).
	spec := job.spec
	if job.pending != nil {
		spec = *job.pending
	}
	view := replJobView{Spec: spec, Status: job.status, HasCode: spec.Receiver.Code != "", RecoveryTracking: true, MonitorVersion: rmProtocol}
	if p := view.Status.Checkpoint; p != nil && p.Source != a.sourcePin || job.pending != nil && replCopyIdentity(job.spec) != replCopyIdentity(spec) {
		view.Status.clearCopyMilestones()
	}
	view.Status.RestoringServices = job.recovering || job.restartServices
	replHideCodes(&view.Spec)
	view.Status.Also = append([]replTargetStatus(nil), job.status.Also...)
	view.Spec.StopServices = append([]string(nil), spec.StopServices...)
	view.Spec.Disks = append([]replDiskMap(nil), spec.Disks...)
	view.Status.Disks = append([]replDiskStatus(nil), job.status.Disks...)
	if len(job.status.RecentRounds) > 0 {
		rounds := make([]replRoundRecord, len(job.status.RecentRounds))
		for i, rr := range job.status.RecentRounds {
			if len(rr.Disks) > 0 {
				rr.Disks = append([]replRoundDiskRecord(nil), rr.Disks...)
			}
			rounds[i] = rr
		}
		view.Status.RecentRounds = rounds
	}
	view.RPOSecond = recoveryAge(now, replDiskCopyAt(view))
	if job.status.Phase == "opening" {
		view.Status.StallAfterSeconds = int64(replStallOpening / time.Second)
	}
	if job.running && !job.status.LastProgress.IsZero() {
		view.IdleSeconds = int64(now.Sub(job.status.LastProgress) / time.Second)
	}
	if p := job.status.ServiceStop; p != nil && !p.StartedAt.IsZero() && now.After(p.StartedAt) {
		view.StopAgeMs = int64(now.Sub(p.StartedAt) / time.Millisecond)
	}
	if p, ok := a.platform.(interface{ Uptime() time.Duration }); ok {
		view.AwakeMs = int64(p.Uptime() / time.Millisecond)
	}
	return view
}

// Alerts lists recent alerts, newest first.
func (a *replAgent) Alerts() []replAlert {
	a.mu.Lock()
	defer a.mu.Unlock()
	list := append([]replAlert(nil), a.alerts...)
	sort.Slice(list, func(i, j int) bool { return list[i].ID > list[j].ID })
	return list
}

// Log returns the last lines of a job's log.
func (a *replAgent) Log(id string) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	job := a.jobs[id]
	if job == nil {
		return nil, errors.New("there is no such job")
	}
	return append([]string(nil), job.logs...), nil
}

// SaveJob creates a job or changes one. Changing a job that is running a
// round stops that round and applies the change the moment it ends, then a
// new round starts with the new settings (unless the job is paused), so the
// operator never has to pause first or save twice.
func (a *replAgent) SaveJob(spec replJobSpec) (replJobView, error) {
	// The disk list is read before the lock (it reads the disks); a list
	// that cannot be read leaves the disks as given.
	// A file-only job has no block mappings to identify. Saving its
	// schedule must not wait for a second physical inventory.
	var listed []replDiskInfo
	var listErr error
	if !spec.FilesOnly || len(spec.Disks) != 0 {
		listed, listErr = a.platform.ListDisks()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var existing *replJob
	if spec.ID != "" {
		if existing = a.jobs[spec.ID]; existing == nil {
			return replJobView{}, errors.New("there is no such job")
		}
		if a.targetsBootDevice(existing.spec) {
			return replJobView{}, errors.New(replOnDestination)
		}
		if existing.spec.ReviewOnInterrupt {
			if existing.status.State == replStatePaused {
				return replJobView{}, errReturnPaused
			}
			return replJobView{}, errors.New("this job keeps its approved settings. Open Protect in reverse on the forward job")
		}
		if existing.spec.ReturnID != "" || spec.ReturnID != "" {
			return replJobView{}, errors.New("a guided reverse job keeps its approved settings. Use Pause or Resume in the job instead")
		}
		if existing.status.Native != nil {
			return replJobView{}, errors.New(nativeHeld)
		}
		if existing.recovering || existing.restartServices {
			return replJobView{}, errors.New("wait for source service recovery to finish")
		}
		if existing.status.State == replStateCutover || existing.cutover {
			return replJobView{}, errors.New("the job is cutting over; wait for the cutover to finish")
		}
		if existing.status.State == replStateCutDone {
			return replJobView{}, errors.New("the job has been cut over; create a new job to replicate again")
		}
	} else {
		if spec.ReturnID != "" {
			if !strings.HasPrefix(spec.ReturnID, "rv") || !trialTag.MatchString(spec.ReturnID) || spec.CutoverAt != nil || spec.FilesOnly || len(spec.Also) > 0 || spec.Receiver.Then != nil || spec.AllowLive || !spec.FullReadAtCutover || !spec.ShutdownAfterCutover || !spec.RescanFirst || listErr != nil {
				return replJobView{}, errors.New("the guided reverse job needs a fresh disk list, a full final comparison and a manual switch")
			}
			for _, job := range a.jobs {
				if job.spec.ReturnID == spec.ReturnID {
					return replJobView{}, errors.New("this return already has a reverse job. Reopen its protection to reconcile it")
				}
			}
		}
		if len(a.jobs) >= replMaxJobs {
			return replJobView{}, fmt.Errorf("an agent runs at most %d jobs", replMaxJobs)
		}
		spec.ID = replNewID()
	}
	if spec.CutoverAt != nil && a.nativeHeldLocked() {
		return replJobView{}, errors.New(nativeHeld)
	}
	var previous *replJobSpec
	if existing != nil {
		previous = &existing.spec
		if existing.pending != nil {
			previous = existing.pending
		}
	}
	if err := validateReplSpec(&spec, previous); err != nil {
		return replJobView{}, err
	}
	if a.targetsBootDevice(spec) {
		return replJobView{}, errors.New(replOnDestination)
	}
	if err := rvCheckSource(spec, listed); err != nil {
		return replJobView{}, err
	}
	if existing != nil && existing.status.Monitor != nil && vmNormalizeThumbprint(existing.spec.Receiver.Thumbprint) != spec.Receiver.Thumbprint && existing.status.Monitor.Active {
		return replJobView{}, errors.New("stop background alerts on the current Target Service before changing the receiver")
	}
	if listErr == nil {
		if err := replFillDiskIdentity(&spec, previous, listed); err != nil {
			return replJobView{}, err
		}
	}
	for id, other := range a.jobs {
		if id == spec.ID || other.status.State == replStateCutDone {
			continue
		}
		for _, occupied := range []*replJobSpec{&other.spec, other.pending} {
			if occupied == nil || !strings.EqualFold(occupied.Receiver.Address, spec.Receiver.Address) {
				continue
			}
			for _, mine := range spec.Disks {
				for _, theirs := range occupied.Disks {
					if strings.EqualFold(mine.Target, theirs.Target) {
						return replJobView{}, fmt.Errorf("the job %s already sends to %s on that receiver", occupied.Name, mine.Target)
					}
				}
			}
		}
	}
	if existing != nil && existing.running && existing.pending == nil && !replSpecChangesCopy(existing.spec, spec) {
		// Nothing the running round copies changed (schedule, alerts,
		// cutover settings): keep the round and apply the rest now. The disks
		// keep their saved order, because the running round writes each
		// disk's progress by its place in that list; a save that only lists
		// the same disks in another order must not swap their results.
		spec.Disks = append([]replDiskMap(nil), existing.spec.Disks...)
	} else if existing != nil && existing.running {
		before := existing.pending
		pending := spec
		existing.pending = &pending
		if err := a.saveLocked(); err != nil {
			existing.pending = before
			return replJobView{}, err
		}
		if existing.cancel != nil {
			existing.cancel()
		}
		existing.status.Message = "Stopping the current round to apply your change. A new round starts with the new settings; it resumes where this one stopped."
		a.logLocked(existing, "A change was saved during a round; the round is being stopped so the change can be applied.")
		return a.viewLocked(existing, a.now()), nil
	}
	// Stage the edit under the agent lock. A rejected write must leave
	// the running pass, scheduler, job list and change log untouched.
	candidate := replStagedJob(existing, spec)
	a.jobs[spec.ID] = candidate
	if err := a.saveLocked(); err != nil {
		if existing == nil {
			delete(a.jobs, spec.ID)
		} else {
			a.jobs[spec.ID] = existing
		}
		return replJobView{}, err
	}
	if existing != nil {
		// A running round holds the original job pointer.
		*existing = *candidate
		a.jobs[spec.ID] = existing
		a.logLocked(existing, "Job changed: %s.", replDescribeSpec(spec))
	} else {
		a.logLocked(candidate, "Job created: %s.", replDescribeSpec(spec))
	}
	return a.viewLocked(a.jobs[spec.ID], a.now()), nil
}

// replSpecChangesCopy says whether a change touches what a running round
// copies or how it sends it, so the round must stop to apply it. Schedule,
// RPO, cutover and service settings apply without stopping the round.
func replSpecChangesCopy(old, next replJobSpec) bool {
	if !replSameDisks(old.Disks, next.Disks) || !replSameReceiver(old.Receiver, next.Receiver) ||
		!replSameExtraTargets(old.Also, next.Also) ||
		old.Compress != next.Compress || old.CompressLevel != next.CompressLevel ||
		old.FixedDisks != next.FixedDisks || old.FilesOnly != next.FilesOnly ||
		old.AllowLive != next.AllowLive || old.RescanFirst != next.RescanFirst ||
		!reflect.DeepEqual(old.Throttle, next.Throttle) {
		return true
	}
	return !reflect.DeepEqual(replSpaceOrDefault(old.Space), replSpaceOrDefault(next.Space))
}

// replSpaceOrDefault is the space setting a round actually uses.
func replSpaceOrDefault(s *replSpace) replSpace {
	if s == nil {
		return replDefaultSpace
	}
	return *s
}

// replSameDisks says whether two disk lists copy the same disks to the same
// targets, whatever their order or letter case. The page sends the disks in
// the order it draws them, which a Change save may differ in (3.5.43: a save
// of C: alone stopped its round at 89%).
func replSameDisks(a, b []replDiskMap) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(d replDiskMap) string {
		return strings.ToLower(strings.TrimSpace(d.Source)) + "\x00" + strings.ToLower(strings.TrimSpace(d.Target)) + "\x00" + d.TargetDevice
	}
	seen := make(map[string]int, len(a))
	for _, d := range a {
		seen[key(d)]++
	}
	for _, d := range b {
		k := key(d)
		if seen[k] == 0 {
			return false
		}
		seen[k]--
	}
	return true
}

// replSameReceiver says whether two links name the same receiver. A Change
// save of a job to this computer fills the receiver again (its addresses
// and alternates may come back in another order), and a page that does not
// show the pairing code sends it empty, so the link is the same receiver
// when the thumbprint matches, the code matches or the new one is empty,
// and the two share an address.
func replSameReceiver(a, b replReceiverLink) bool {
	if replThumbHex(a.Thumbprint) != replThumbHex(b.Thumbprint) {
		return false
	}
	if b.Code != "" && a.Code != b.Code {
		return false
	}
	shared := false
	for _, addr := range append([]string{b.Address}, b.Alternates...) {
		if addr != "" && replLinkHasAddress(a, addr) {
			shared = true
			break
		}
	}
	if !shared && !(a.Address == "" && b.Address == "") {
		return false
	}
	if (a.Then == nil) != (b.Then == nil) {
		return false
	}
	if a.Then != nil {
		return replSameReceiver(*a.Then, *b.Then)
	}
	return true
}

// replThumbHex is a thumbprint's hex digits in upper case.
func replThumbHex(t string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(t) {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'F') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// replSameExtraTargets compares other targets by ID, in any order.
func replSameExtraTargets(a, b []replExtraTarget) bool {
	if len(a) != len(b) {
		return false
	}
	byID := make(map[string]replExtraTarget, len(a))
	for _, t := range a {
		byID[t.ID] = t
	}
	for _, t := range b {
		o, ok := byID[t.ID]
		if !ok || !replSameReceiver(o.Receiver, t.Receiver) {
			return false
		}
	}
	return true
}

// Copy times are specific to the mapped disks. Returning to an earlier
// mapping must not revive a rehearsal of a copy that was replaced. Keep
// the round log and totals as historical evidence.
func (s *replJobStatus) clearCopyMilestones() {
	s.InitialCopyAt = time.Time{}
	s.RecoveryPoint = time.Time{}
	s.Checkpoint = nil
	s.Consistent = false
}

// replStagedJob makes the settings and derived status to persist, without
// mutating the current pass or writing a success message before commit.
// replDiskStatuses and replTargetStatuses each allocate a new slice.
func replStagedJob(existing *replJob, spec replJobSpec) *replJob {
	var job replJob
	if existing == nil {
		job.status = replJobStatus{State: replStateNeverRun, Message: "Waiting for its first round.", RescanNext: spec.RescanFirst}
	} else {
		job = *existing
		if job.status.Rounds == 0 && job.spec.RescanFirst != spec.RescanFirst {
			job.status.RescanNext, job.status.RescanBegun, job.status.RescanID = spec.RescanFirst, false, ""
		}
		if replCopyIdentity(existing.spec) != replCopyIdentity(spec) {
			job.status.clearCopyMilestones()
			if job.status.State == replStateIdle {
				// The last round's words are about the old choice ("this
				// server has nothing to send").
				job.status.Message = "What is copied has changed. The next round copies what is missing."
				if len(spec.Disks) == 0 {
					job.status.Message = "What is copied has changed. The target copies this server's drives as files."
				}
			}
		}
	}
	job.spec, job.pending = spec, nil
	job.throttle = newVMThrottle(spec.Throttle)
	job.status.Disks = replDiskStatuses(spec, job.status.Disks)
	job.status.Also = replTargetStatuses(spec, job.status.Also)
	if job.status.State == replStateError {
		job.status.NextRun = time.Time{}
	}
	return &job
}

// applyPendingLocked applies a change saved during the round that just
// ended and starts the next round now with it, unless the job is paused.
// Caller holds a.mu.
func (a *replAgent) applyPendingLocked(job *replJob) {
	if job.pending == nil {
		return
	}
	spec := *job.pending
	job.pending = nil
	if job.status.State == replStateCutDone {
		return
	}
	*job = *replStagedJob(job, spec)
	a.logLocked(job, "Job changed: %s.", replDescribeSpec(spec))
	if job.status.State != replStatePaused {
		job.status.State, job.status.NextRun = replStateIdle, time.Time{}
		job.status.Message = "Changed. A new round starts with the new settings."
	} else {
		job.status.Message = "Changed. Resume to replicate with the new settings."
	}
}

func replDescribeSpec(spec replJobSpec) string {
	parts := []string{}
	for _, disk := range spec.Disks {
		parts = append(parts, disk.Source+" to "+disk.Target)
	}
	every := "continuously"
	if spec.IntervalMinutes > 0 {
		every = fmt.Sprintf("every %d minutes", spec.IntervalMinutes)
	}
	return fmt.Sprintf("%s on %s, %s, recovery point alert after %d minutes, bandwidth %s, compression %s", strings.Join(parts, ", "), spec.Receiver.Address, every, spec.RPOMinutes, spec.Throttle.Describe(), replCompressText(spec))
}

func replDiskStatuses(spec replJobSpec, previous []replDiskStatus) []replDiskStatus {
	list := []replDiskStatus{}
	for _, disk := range spec.Disks {
		item := replDiskStatus{Source: disk.Source, Target: disk.Target}
		for _, old := range previous {
			if old.Source == disk.Source && old.Target == disk.Target {
				item = old
			}
		}
		list = append(list, item)
	}
	return list
}

// Action runs an operator action on a job: pause, resume, sync (now),
// rescan (rebuild the receiver records on the next round), cutover,
// cancel-cutover (a scheduled one), delete and clear (alerts).
func (a *replAgent) Action(id, action string) error {
	return a.actionForAttempt(id, action, "", time.Time{})
}

// Validate and consume the target's request under the same lock as the
// transition. An earlier Jobs read cannot safely authorize a later rollback.
func (a *replAgent) actionForAttempt(id, action, attempt string, finished time.Time) error {
	return a.reviewedAction(id, action, attempt, finished, nil)
}

func (a *replAgent) reviewedAction(id, action, attempt string, finished time.Time, approval *rvCutoverApproval) error {
	return a.actionAs("", id, action, attempt, finished, approval)
}

// actionAs runs an action for the console caller (replConsoleID of its key;
// empty for the agent's own callers). While one console drives a cutover,
// another console's actions on the job are refused (rule 289).
func (a *replAgent) actionAs(caller, id, action, attempt string, finished time.Time, approval *rvCutoverApproval) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	job := a.jobs[id]
	if job == nil {
		return errors.New("there is no such job")
	}
	compareFirst := action == replActCutoverAhead
	if compareFirst {
		action = "cutover"
	}
	if err := a.cutoverOwnerCheckLocked(job, caller, action); err != nil {
		return err
	}
	if job.deleting && action != "delete" {
		return errReplDeleting
	}
	if action == "take-over-cutover" {
		return a.takeOverCutoverLocked(job, caller)
	}
	if a.targetsBootDevice(job.spec) && !a.moved[id] && action != "clear" && action != "delete" {
		return errors.New(replOnDestination)
	}
	if approval != nil && (action != "cutover" || attempt != "" || job.pending != nil || !approval.matches(job.spec, a.now())) ||
		job.spec.ReturnID != "" && (action == "cutover" && approval == nil || action == "finish-by-hand" || action == "delete" && job.status.State != replStateCutDone) {
		return errors.New("open Protect in reverse on the forward job and review the current return before switching")
	}
	if a.stopping {
		return errors.New("the source agent is stopping")
	}
	if job.recovering || job.restartServices {
		return errors.New("wait for source service recovery to finish")
	}
	if job.spec.ReviewOnInterrupt {
		if job.status.State == replStatePaused && action != "clear" && action != "pause" {
			return errReturnPaused
		}
		if action == "cutover" && (job.running || approval == nil || !job.status.returnReady(approval.Recovery)) {
			return errors.New("wait for a complete reverse copy and review cutover after the latest interruption")
		}
		if action == "shutdown" || action == "rollback" {
			return errors.New("use Protect in reverse to verify ownership. The reviewed final copy handles its own shutdown")
		}
	}
	if job.status.Native != nil {
		if action == "pause" {
			return nil
		}
		return errors.New(nativeHeld)
	}
	if a.nativeHeldLocked() && (action == "cutover" || action == "shutdown" || action == "rollback" || action == "finish-by-hand" || action == "leave-moved-server") {
		return errors.New(nativeHeld)
	}
	done := job.status.State == replStateCutDone
	service := ""
	if strings.HasPrefix(action, replStopServicePrefix) {
		// Stop the service and retry (rule 299): one more service the
		// paused cutover's findings name.
		action, service = "stop-service", strings.TrimSpace(strings.TrimPrefix(action, replStopServicePrefix))
	}
	if a.rehearsingLocked() && (action == "cutover" || action == "shutdown" || action == "rollback" || action == "leave-moved-server" || action == "finish-by-hand") {
		return errors.New("wait for service rehearsal on this server to finish")
	}
	if action == fmActFinish || strings.HasPrefix(action, fmActAfterPref) {
		return a.finishActionLocked(job, action)
	}
	switch action {
	case "pause", "pause-anyway":
		// Pause anyway is the confirmed form (rule 289): a plain Pause never
		// stops a cutover that was asked for or is running.
		force := action == "pause-anyway"
		if done {
			return errors.New("the job has been cut over, so there is nothing to pause")
		}
		if job.status.State == replStateCutover {
			if !force || job.stopCutover == nil {
				return errors.New(replPauseDuringCutover)
			}
			job.cancelCutover, job.pauseAfterRollback = true, true
			job.cutover, job.liveAttempt, job.parkedAt = false, "", time.Time{}
			job.spec.CutoverAt = nil
			job.stopCutover()
			a.logLocked(job, "Paused by the operator during the cutover: stopping the final round and starting the stopped services again.")
			break
		}
		if job.cutover {
			if !force {
				return errors.New(replPauseQueuedCutover)
			}
			job.cutover, job.liveAttempt, job.parkedAt = false, "", time.Time{}
			a.logLocked(job, "The cutover that was asked for was cancelled by Pause before any service stopped.")
		}
		if job.cancel != nil {
			job.cancel()
		}
		job.status.State, job.status.Message = replStatePaused, "Paused. Resume to replicate again."
		job.status.PauseAfterRound = false
		if at := job.spec.CutoverAt; at != nil && !a.now().Before(*at) {
			// Its time has come: a job paused only now is not resumed for it.
			job.spec.CutoverAt, job.status.CutoverSetAt = nil, time.Time{}
			a.logLocked(job, "The scheduled cutover was canceled by Pause before any service stopped.")
		}
		a.logLocked(job, "Paused by the operator.")
	case "pause-consistent":
		// Pause with the receiver's disks at one whole recovery point:
		// never stop a round half way.
		if done || job.status.State == replStateCutover {
			return errors.New("the job is " + job.status.State)
		}
		if job.cutover {
			return errors.New(replPauseQueuedCutover)
		}
		if job.status.State == replStatePaused && job.status.Consistent {
			return nil
		}
		if !job.running && job.status.Consistent {
			job.status.State, job.status.PauseAfterRound = replStatePaused, false
			job.status.Message = fmt.Sprintf("Paused at the recovery point of %s UTC. Resume to replicate again.", job.status.RecoveryPoint.Format("2006-01-02 15:04:05"))
			a.logLocked(job, "Paused at a whole recovery point.")
			break
		}
		job.status.PauseAfterRound = true
		if !job.running {
			if job.status.State == replStatePaused {
				job.status.State = replStateIdle
			}
			job.status.NextRun = time.Time{}
		}
		a.logLocked(job, "The job pauses when the next round finishes, so the receiver's disks hold one whole recovery point.")
	case "resume":
		if job.status.State != replStatePaused && !job.status.PauseAfterRound {
			return errors.New("the job is not paused")
		}
		job.status.PauseAfterRound = false
		if job.running && job.status.State != replStatePaused {
			a.logLocked(job, "The pause after this round was cancelled.")
			break
		}
		job.status.State, job.status.Message, job.status.NextRun = replStateIdle, "Resumed.", time.Time{}
		a.logLocked(job, "Resumed by the operator.")
		if job.cutover && !job.parkedAt.IsZero() && replSince(a.now(), job.parkedAt) > replParkedCutover {
			// A cutover asked for while paused (2026-12-16: a colleague's
			// Pause made Cut over fail, and a later Resume cut the job over
			// with nobody driving it). Only the asking console's own
			// Resume, right after its request, starts it.
			job.cutover, job.liveAttempt, job.parkedAt = false, "", time.Time{}
			job.status.Message = "Resumed. The cutover asked for while the job was paused was not started. Press Cut over again when you are ready."
			a.logLocked(job, "The cutover asked for while the job was paused was not started, because it was not resumed at once. Cut over again to start it.")
		}
		job.parkedAt = time.Time{}
	case "sync":
		if done || job.status.State == replStatePaused || job.status.State == replStateCutover {
			return errors.New("the job is " + job.status.State)
		}
		job.status.NextRun = time.Time{}
		a.logLocked(job, "A round was asked for now.")
	case "verify-copy":
		if job.spec.FilesOnly || len(job.spec.Disks) == 0 || job.spec.AllowLive {
			return errors.New("verification needs a disk job that requires snapshots")
		}
		if job.running || job.cutover || job.spec.CutoverAt != nil || job.status.State != replStateIdle || job.status.InitialCopyAt.IsZero() || job.status.PauseAfterRound || a.nativeHeldLocked() || a.rehearsingLocked() {
			return errors.New("wait for an idle, fully copied disk job without a scheduled cutover")
		}
		a.logLocked(job, "The operator requested a full comparison and verification of the primary disks.")
		return a.startLocked(job, false, true)
	case "verify-ahead":
		// A round before a cutover, with the services running (rule 400).
		if job.spec.FilesOnly || len(job.spec.Disks) == 0 {
			return errors.New("this job copies no disks")
		}
		if job.running || job.cutover || job.recovering || job.restartServices || job.status.Native != nil || job.status.RecoveryPoint.IsZero() || job.status.PauseAfterRound || a.nativeHeldLocked() || a.rehearsingLocked() ||
			job.status.State != replStateIdle && job.status.State != replStateError {
			return errors.New("wait for an idle, fully copied disk job")
		}
		a.logLocked(job, "A round before the cutover sends what changed and reads the copy back, while the services run.")
		job.verifyAhead = true
		return a.startLocked(job, false, false)
	case "rescan":
		if done {
			return errors.New("the job has been cut over")
		}
		job.status.RescanNext, job.status.RescanBegun, job.status.RescanID = true, false, ""
		for i := range job.status.Also {
			job.status.Also[i].RescanID = replNewRescanID()
		}
		a.logLocked(job, "The next round rescans the receiver's disks first, so only what differs is sent.")
	case "cutover":
		if job.cutover {
			return errors.New("a cutover has already been requested")
		}
		if attempt != "" && (len(attempt) != 16 || job.spec.ShutdownAfterCutover) {
			return errors.New("review the live target and source shutdown settings before starting cutover")
		}
		if done || job.status.State == replStateCutover {
			return errors.New("the job is " + job.status.State)
		}
		if job.status.Rounds == 0 || job.status.RecoveryPoint.IsZero() {
			return errors.New("the job has not finished a round yet; let the first copy finish before cutting over")
		}
		var startup *bootParcel
		if approval != nil && approval.Startup != nil {
			if !approval.checkedBoot(job.spec, a.bootDevice, a.sourcePin, a.now()) {
				return errBootChanged
			}
			startup = approval.parcel
		}
		compareFirst = compareFirst && attempt == "" && approval == nil && job.wantsAhead(a.now())
		if job.cancel != nil && !(compareFirst && job.running && job.ahead.running) {
			job.cancel()
		}
		job.boot = startup
		job.status.BootReceipt = ""
		a.dropShutdownLocked(job)
		job.cutover = true
		job.liveAttempt = attempt
		job.parkedAt = time.Time{}
		if job.status.State == replStatePaused {
			job.parkedAt = a.now()
		}
		if caller != "" {
			job.cutoverBy = caller
		}
		a.logLocked(job, "Cutover was asked for%s.", a.consoleWordsLocked(caller))
		if compareFirst {
			a.askAheadLocked(job)
		}
	case replActLastRound:
		if err := a.lastRoundAgainLocked(job); err != nil {
			return err
		}
	case "finish-by-hand":
		// The operator finished the cutover themselves (the source is shut
		// down and the new VM was started from the copies): the job stops
		// replicating and shows cut over. Nothing on this server changes.
		if done || job.status.State == replStateCutover {
			return errors.New("the job is " + job.status.State)
		}
		if job.status.Rounds == 0 || job.status.RecoveryPoint.IsZero() {
			return errors.New("the job has not finished a round yet, so there is no copy to cut over to")
		}
		if job.running {
			return errors.New("a round is running; pause the job first, then finish the cutover by hand")
		}
		job.cutover, job.spec.CutoverAt = false, nil
		job.status.State, job.status.CutoverAt, job.status.NextRun = replStateCutDone, a.now().UTC(), time.Time{}
		job.liveAttempt = ""
		job.recovery = a.newServiceRecovery() // no services stopped by the agent in a manual finish
		job.status.Message = "Cutover finished by hand: replication stopped at the recovery point of " + job.status.RecoveryPoint.UTC().Format("2006-01-02 15:04:05") + " UTC. Changes made on the source server after it are not on the copy."
		for _, kind := range []string{"rpo", "cutover", "failing"} {
			a.clearAlertsLocked(job, kind)
		}
		a.logLocked(job, "The operator marked the cutover as finished by hand; replication stopped. Nothing on the source server was changed.")
		a.releaseTrackingLocked(job)
	case "shutdown":
		if a.moved[id] {
			return errors.New("the moved server cannot shut down as the old source")
		}
		// The console that runs a live target move (livecut_windows.go) has
		// made its last copy of the other drives after this job's cutover and
		// shuts this server down. Only after a finished cutover.
		if !done {
			return errors.New("the job is not cut over, so this server is not shut down")
		}
		if !a.provenSourceLocked(job) {
			return errors.New("nothing was shut down: this computer could not prove that it is the old server of " + job.spec.Name + ". The new server can have the same name and address. Shut the old server down by hand")
		}
		if job.shutdownRequested {
			return nil
		}
		previous, previousAttempt, previousPlan := job.status.Message, job.liveAttempt, job.status.Shutdown
		job.liveAttempt = ""
		a.planShutdownLocked(job, a.askedShutdownDelay)
		job.status.Message = replShutdownNotice(job.spec.ReturnID != "", a.askedShutdownDelay)
		if err := a.saveLocked(); err != nil {
			job.status.Message, job.liveAttempt, job.status.Shutdown = previous, previousAttempt, previousPlan
			return err
		}
		a.clearAlertsLocked(job, replShutdownAlert)
		a.logLocked(job, "The console asked to shut the source server down after its cutover.")
		a.queueOwnShutdownLocked(job, job.lookDrives, job.lookSince, job.status.Message+" ", a.askedShutdownDelay)
		return nil
	case "stop-service":
		return a.stopOneServiceLocked(job, service)
	case cfActRetry, cfActRollBack:
		return a.answerHoldLocked(job, action == cfActRetry)
	case "leave-moved-server":
		// Roll back a live target move (rule 259): this agent runs in the
		// moved server. Set the computer's own Windows to start again and
		// restart into it; the moved server's copy is kept, untouched.
		if !a.moved[id] {
			return errors.New("this computer is not the moved server of this job")
		}
		leaver, ok := a.platform.(replMovedLeaver)
		if !ok {
			return errors.New("switching back is not supported on this computer")
		}
		var lines []string
		err := leaver.LeaveMovedServer(func(text string) { lines = append(lines, text) })
		for _, line := range lines {
			a.logLocked(job, "%s", line)
		}
		if err != nil {
			return err
		}
		job.status.LeavingMoved = true
		job.status.Message = "Switching back: the new server restarts into its own Windows. The moved server's copy is kept."
		a.logLocked(job, "Rolling the move back: the new server restarts into its own Windows.")
	case "recover-final-pass":
		if !done || attempt == "" || job.liveAttempt != attempt || finished.IsZero() ||
			!job.status.CutoverAt.Equal(finished) || job.spec.ShutdownAfterCutover || job.recovery == nil {
			return errors.New("cannot confirm this live cutover is still waiting for the final file copy. Check the source manually")
		}
		fallthrough
	case "rollback":
		if a.moved[id] {
			return errors.New("the moved server cannot resume the old source job")
		}
		// Roll back a finished cutover (rollback.go): the console has turned
		// the new VM off. Start the services the cutover stopped and pause
		// the job; the next round after Resume rescans the receiver's disks,
		// because the new VM wrote to them. Nothing else here changes.
		if !done {
			return errors.New("the job is not cut over, so there is nothing to roll back")
		}
		oldStatus, oldRecovery, oldCut, oldAt, oldAttempt := job.status, job.recovery, job.cutover, job.spec.CutoverAt, job.liveAttempt
		services := job.restoreNames()
		job.recovery = &replServiceRecovery{Names: services, RestartPending: len(services) > 0 || len(job.status.ShareLocks) > 0}
		job.cutover, job.spec.CutoverAt = false, nil
		job.liveAttempt = ""
		// A shutdown asked for by the rolled-back cutover must not make the
		// next cutover's request a no-op (rule 291).
		oldShutdown := job.shutdownRequested
		job.shutdownRequested = false
		job.status.State, job.status.NextRun, job.status.RescanNext = replStatePaused, time.Time{}, true
		job.status.RescanBegun, job.status.RescanID = false, "" // its checkpoints are from before the moved server ran
		job.status.FinalCopyByTarget = false
		job.status.Shutdown, job.status.Late = nil, nil
		job.status.Message = "Rolled back. The job is paused. Verify the source services and make sure that the replacement does not run as the moved server. Resume to compare the copies before replicating again."
		if err := a.saveLocked(); err != nil {
			job.status, job.recovery, job.cutover, job.spec.CutoverAt, job.liveAttempt = oldStatus, oldRecovery, oldCut, oldAt, oldAttempt
			job.shutdownRequested = oldShutdown
			return fmt.Errorf("could not save the rollback plan. No services were started: %w", err)
		}
		a.clearAlertsLocked(job, replShutdownAlert)
		a.clearAlertsLocked(job, replLateAlert)
		a.logLocked(job, "Rolled back after cutover. The job is paused and the next round rescans the receiver's disks.")
		if len(services) > 0 || len(job.status.ShareLocks) > 0 {
			job.recovering = true
			log := a.jobLog(job)
			a.wg.Add(1)
			go func() {
				defer a.wg.Done()
				if len(services) > 0 {
					log("Starting " + strings.Join(services, ", ") + " again (rollback).")
				}
				a.recoverJobServices(job, services, log)
			}()
		}
		return nil
	case "cancel-cutover":
		if job.status.State == replStateCutover && job.stopCutover != nil {
			// A running cutover: stop the final round and roll back
			// (the stopped services start again), then carry on
			// replicating. The source has not been shut down: that only
			// happens after the final round is verified.
			job.cancelCutover = true
			job.cutover = false
			job.spec.CutoverAt = nil
			job.stopCutover()
			a.logLocked(job, "The cutover was cancelled by the operator; stopping the final round and rolling back.")
			break
		}
		if job.cutover {
			job.cutover, job.liveAttempt, job.spec.CutoverAt, job.parkedAt = false, "", nil, time.Time{}
			a.logLocked(job, "Cancelled the queued cutover before any services stopped.")
			break
		}
		if job.spec.CutoverAt == nil && job.status.State == replStateCutDone {
			return errors.New("it is too late to cancel: the last copy is done. Roll back the move to go back to this server")
		}
		if job.spec.CutoverAt == nil {
			return errors.New("no cutover is scheduled")
		}
		job.spec.CutoverAt = nil
		a.logLocked(job, "The scheduled cutover was cancelled.")
	case "delete":
		if job.status.Monitor != nil && job.status.Monitor.Active {
			return errors.New("stop background alerts before deleting the job")
		}
		if job.status.State == replStateCutover {
			return errors.New("the job is cutting over; cancel the cutover first")
		}
		if job.cutover {
			return errors.New("the cutover is being prepared; cancel it first")
		}
		if job.running {
			if job.cancel != nil {
				job.cancel()
			}
			// The next round used to start before the person could press
			// Delete again (rule 684).
			job.deleting = true
			job.status.Message = "Stopping its round. The job is deleted after that."
			for end := time.Now().Add(replDeleteWait); job.running && time.Now().Before(end); {
				a.mu.Unlock()
				time.Sleep(100 * time.Millisecond)
				a.mu.Lock()
				// A change saved during the round puts another record in its place.
				if job = a.jobs[id]; job == nil {
					return nil // Tick did it
				}
			}
			if job.running {
				return errors.New("the job is still stopping its round. It is deleted by itself as soon as the round has ended")
			}
		}
		a.deleteJobLocked(job)
	case "clear":
		if plan := job.status.Shutdown; plan != nil && !plan.StillOn.IsZero() {
			job.status.Shutdown, job.status.SourceWas = nil, nil // a person says that it may stay on
			job.status.Message = "Cut over. The old server was left on: a person cleared the warning about it."
		}
		for i := range a.alerts {
			if a.alerts[i].Job == id {
				a.alerts[i].Cleared = true
			}
		}
	default:
		return errors.New("unknown action")
	}
	if job.spec.ReviewOnInterrupt && job.status.State == replStatePaused && action != "clear" {
		job.pauseReturn("The reverse copy was paused.")
	}
	return a.saveLocked()
}

var errReplDeleting = errors.New("the job is being deleted")

// replDeleteWait is how long Delete waits for the job's round to stop.
var replDeleteWait = 15 * time.Second

// deleteJobLocked removes a job that runs no round. Caller holds a.mu.
func (a *replAgent) deleteJobLocked(job *replJob) {
	id := job.spec.ID
	if job.liveCancel != nil {
		job.liveCancel() // the stream sees the job is gone and lets go of the driver
	}
	delete(a.jobs, id)
	if forgetter, ok := a.platform.(interface{ Forget(job string) }); ok {
		forgetter.Forget(id)
	}
	os.Remove(a.logPath(id))
	os.Remove(a.logPath(id) + ".old")
	for i := range a.alerts {
		if a.alerts[i].Job == id {
			a.alerts[i].Cleared = true
		}
	}
}

// Schedule sets or clears a job's scheduled cutover time.
func (a *replAgent) Schedule(id string, at *time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	job := a.jobs[id]
	if job == nil {
		return errors.New("there is no such job")
	}
	if at != nil && a.targetsBootDevice(job.spec) {
		return errors.New(replOnDestination)
	}
	if at != nil && job.spec.ReturnID != "" {
		return errors.New("a guided reverse job needs operator approval at the final switch")
	}
	if job.status.Native != nil || at != nil && a.nativeHeldLocked() {
		return errors.New(nativeHeld)
	}
	if job.recovering || job.restartServices || at != nil && a.rehearsingLocked() {
		return errors.New("wait for service recovery before scheduling a cutover")
	}
	if job.status.State == replStateCutDone {
		return errors.New("the job has been cut over")
	}
	if at != nil {
		if at.Before(a.now().Add(-time.Minute)) {
			return errors.New("choose a cutover time in the future")
		}
		utc := at.UTC()
		at = &utc
		a.logLocked(job, "Cutover scheduled for %s UTC.", utc.Format("2006-01-02 15:04"))
	} else {
		a.logLocked(job, "The scheduled cutover was cancelled.")
	}
	job.spec.CutoverAt = at
	if at != nil {
		job.status.CutoverSetAt = a.now().UTC()
	} else {
		job.status.CutoverSetAt = time.Time{}
	}
	return a.saveLocked()
}

// Tick starts rounds and cutovers that are due and raises RPO alerts. The
// agent calls it every few seconds.
func (a *replAgent) Tick() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping {
		return
	}
	now := a.now()
	changed := a.tickShutdownsLocked(now)
	for _, job := range a.jobs {
		if job.deleting {
			if !job.running {
				a.deleteJobLocked(job)
				changed = true
			}
			continue
		}
		state := job.status.State
		if state == replStateCutDone && a.moved[job.spec.ID] && a.tickFinishLocked(job, now) {
			changed = true
		}
		if state == replStateCutDone || a.targetsBootDevice(job.spec) {
			continue
		}
		if !job.cutover && !job.status.CutoverAsked.IsZero() {
			job.status.CutoverAsked = time.Time{} // canceled, or stopped by Pause
			changed = true
		}
		// Recovery point age.
		// The comparison before a cutover can take hours on purpose; its own
		// failure or a stalled round still raises an alert (rule 424).
		preparing := job.cutover && !job.status.CutoverAsked.IsZero()
		if point := replDiskCopyAt(replJobView{Spec: job.spec, Status: job.status, RecoveryTracking: true}); !preparing && !point.IsZero() && state != replStateHeld && !strings.HasPrefix(job.status.Message, "Rolled back") {
			age := now.Sub(point)
			limit := time.Duration(job.spec.RPOMinutes) * time.Minute
			if age > limit {
				a.alertLocked(job, "warning", "rpo", fmt.Sprintf("%s is behind: its recovery point is %s old, more than the %d minutes allowed.", job.spec.Name, replAge(age), job.spec.RPOMinutes))
				changed = true
			}
		}
		if job.liveCancel != nil && (state != replStateIdle || job.cutover || job.pending != nil || !replLiveWanted(job.spec) ||
			job.spec.CutoverAt != nil && !now.Before(*job.spec.CutoverAt) || !now.Before(job.status.NextRun)) {
			// A round, a pause, a cutover or a changed job takes over.
			job.liveCancel()
		}
		if state == replStatePaused && a.tickPausedCutoverLocked(job, now) {
			changed = true
			continue
		}
		if job.status.Native != nil || job.running || job.recovering || job.restartServices || state == replStatePaused || state == replStateCutover {
			continue
		}
		if (job.cutover || job.spec.CutoverAt != nil) && (a.rehearsingLocked() || a.nativeHeldLocked()) {
			continue
		}
		if job.spec.CutoverAt != nil && !now.Before(*job.spec.CutoverAt) && (job.status.RecoveryPoint.After(now) || job.status.LastEnd.After(now)) {
			job.spec.CutoverAt, job.status.CutoverSetAt = nil, time.Time{}
			job.status.Message = "The scheduled cutover was cancelled because a copy timestamp is in the future. Check the server clocks, sync and review readiness again."
			a.logLocked(job, "%s", job.status.Message)
			a.alertLocked(job, "error", "cutover", job.status.Message)
			changed = true
		}
		if job.spec.CutoverAt != nil && !now.Before(*job.spec.CutoverAt) && !job.status.RecoveryPoint.IsZero() && replScheduleHeld(job.status) {
			// The copy's latest attempt failed after the cutover was
			// scheduled: the approval was for a copy that is no longer
			// current, so the cutover is not started (AGENTS rule 260).
			job.spec.CutoverAt, job.status.CutoverSetAt = nil, time.Time{}
			text := job.spec.Name + "'s scheduled cutover was not started: the latest round failed after it was scheduled (" + strings.TrimSuffix(job.status.LastError, ".") + "). Let a round finish, review the job's readiness and schedule the cutover again."
			job.status.Message = text
			a.logLocked(job, "%s", text)
			a.alertLocked(job, "error", "cutover", text)
			changed = true
		}
		if job.spec.CutoverAt != nil && !now.Before(*job.spec.CutoverAt) && !job.status.RecoveryPoint.IsZero() {
			job.cutover = true
			job.spec.CutoverAt = nil
			a.logLocked(job, "The scheduled cutover time has come.")
			if job.wantsAhead(now) {
				a.askAheadLocked(job)
			}
			changed = true
		}
		if at := job.spec.CutoverAt; !job.cutover && at != nil && state == replStateIdle && replAheadDue(job.spec, job.status, *at, job.aheadFor, now) && !time.Now().Before(a.updateHold) {
			// The copy is read back before the time, so that the cutover
			// starts at its time and still is short (rule 400).
			job.aheadFor, job.verifyAhead = *at, true
			a.logLocked(job, "The cutover is scheduled for %s UTC. This round reads the copy back before that, while the services run.", at.UTC().Format("2006-01-02 15:04"))
			a.startLocked(job, false, false)
			changed = true
			continue
		}
		if job.cutover {
			if a.tickAheadLocked(job, now) {
				changed = true
				continue
			}
			a.startLocked(job, true, false)
			changed = true
			continue
		}
		if time.Now().Before(a.updateHold) {
			if job.liveCancel != nil {
				job.liveCancel()
			}
			continue // the round starts when the update is in, or was refused
		}
		if job.liveCancel == nil && job.liveReady && state == replStateIdle && job.status.Failures == 0 && replLiveWanted(job.spec) &&
			job.status.Consistent && now.Before(job.status.NextRun) {
			a.startLiveLocked(job)
			changed = true
			continue
		}
		if job.liveCancel != nil {
			continue // streaming; it ends itself when a round is due
		}
		if state == replStateNeverRun && job.spec.FirstRoundAt != nil && now.Before(*job.spec.FirstRoundAt) {
			if !job.status.NextRun.Equal(job.spec.FirstRoundAt.UTC()) {
				job.status.NextRun = job.spec.FirstRoundAt.UTC()
				job.status.Message = "Waiting for its migration plan: the first copy starts at " + job.status.NextRun.Format("15:04") + " UTC, or sooner when the plan has room for it."
				changed = true
			}
			continue
		}
		if state == replStateNeverRun && now.Before(job.status.NextRun) {
			// Its plan released it (or its hold was taken off): start now.
			job.status.NextRun = time.Time{}
		}
		if job.status.NextRun.IsZero() || !now.Before(job.status.NextRun) {
			a.startLocked(job, false, false)
			changed = true
		}
	}
	if changed {
		a.saveLocked()
	}
}

// tickPausedCutoverLocked looks at a paused job whose cutover time has come
// (rule 399). The job is resumed and one round sends what changed since the
// pause while the services still run; the cutover starts after it, or not at
// all when that round fails (rule 260). A time that passed longer ago is
// dropped: a later Resume must not cut the server over by surprise. It says
// whether it changed the job. Caller holds a.mu.
func (a *replAgent) tickPausedCutoverLocked(job *replJob, now time.Time) bool {
	at := job.spec.CutoverAt
	if at == nil || now.Before(*at) {
		return false
	}
	why := ""
	switch {
	case now.Sub(*at) > lcTimeGrace:
		why = "the job was paused and could not be resumed at that time"
	case job.status.RecoveryPoint.IsZero():
		why = "the job is paused and its first copy has not finished"
	case job.running || job.recovering || job.restartServices || job.status.Native != nil || a.rehearsingLocked() || a.nativeHeldLocked() || time.Now().Before(a.updateHold):
		return false
	}
	if why != "" {
		job.spec.CutoverAt, job.status.CutoverSetAt = nil, time.Time{}
		text := job.spec.Name + "'s scheduled cutover was not started: " + why + ". Resume it, let a round finish, then cut over or schedule it again."
		job.status.Message = text
		a.logLocked(job, "%s", text)
		a.alertLocked(job, "error", "cutover", text)
		return true
	}
	a.logLocked(job, "The scheduled cutover time has come and the job is paused. It is resumed, and one round sends what changed before any service stops.")
	job.status.PauseAfterRound, job.verifyAhead = false, true
	if err := a.startLocked(job, false, false); err != nil {
		a.logLocked(job, "The round before the scheduled cutover could not start: %v", err)
	}
	return true
}

// replAheadLead is how long before a scheduled cutover the copy is read back:
// its size at 100 MB a second, and ten minutes more.
func replAheadLead(st replJobStatus) time.Duration {
	var size int64
	for _, d := range st.Disks {
		size += d.Size
	}
	lead := 10*time.Minute + time.Duration(size/(50<<20))*time.Second // the source is read whole too (rule 417)
	if lead > vmProofFor/2 {
		lead = vmProofFor / 2
	}
	return lead
}

// replAheadDue says whether the round that reads the copy back before the
// cutover at that time starts now. It runs once for each time.
func replAheadDue(spec replJobSpec, st replJobStatus, at, done, now time.Time) bool {
	return len(spec.Disks) > 0 && !st.RecoveryPoint.IsZero() && !done.Equal(at) && now.Before(at) && !now.Before(at.Add(-replAheadLead(st)))
}

// replVerifiedWords says for a round's log what was read back (rule 400).
func replVerifiedWords(state *vmCopyState) string {
	switch {
	case !state.Verified:
		return ""
	case state.Proof != nil && state.Proof.Checked < len(state.Hashes):
		return fmt.Sprintf(", verified: the whole copy was read back at %s UTC, and now the %d chunks written since", state.Proof.Whole.UTC().Format("2006-01-02 15:04"), state.Proof.Checked)
	}
	return ", verified: the whole copy was read back"
}

// replCutoverNow asks an agent to cut a job over now. A paused job never
// starts the cutover it was asked for, so it is resumed right after (rules
// 289 and 399).
func replCutoverNow(ctx context.Context, c interface {
	Action(ctx context.Context, id, action string) error
}, id string, st *replJobStatus) error {
	err := c.Action(ctx, id, replActCutoverAhead)
	if err != nil && strings.Contains(err.Error(), "unknown action") {
		err = c.Action(ctx, id, "cutover") // an agent from before rule 424
	}
	if err != nil {
		return err
	}
	if st == nil || st.State != replStatePaused {
		return nil
	}
	if err := c.Action(ctx, id, "resume"); err != nil {
		return fmt.Errorf("the job is paused and could not be resumed, so its cutover did not start (%w). Resume it, then cut over again", err)
	}
	return nil
}

// replScheduleHeld: a round failed after the cutover was scheduled.
func replScheduleHeld(st replJobStatus) bool {
	return st.Failures > 0 && !st.CutoverSetAt.IsZero() && st.LastEnd.After(st.CutoverSetAt)
}

func replAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return vmPlural(int(d.Seconds()), "second", "seconds")
	case d < 2*time.Hour:
		return vmPlural(int(d.Minutes()), "minute", "minutes")
	case d < 48*time.Hour:
		return fmt.Sprintf("%.1f hours", d.Hours())
	}
	return fmt.Sprintf("%.1f days", d.Hours()/24)
}

// Caller holds a.mu.
func (a *replAgent) startLocked(job *replJob, cutover, verifyCopy bool) error {
	if a.targetsBootDevice(job.spec) {
		return errors.New(replOnDestination)
	}
	if job.deleting {
		return errReplDeleting
	}
	liveDone := job.liveDone
	if job.liveCancel != nil {
		job.liveCancel()
	}
	job.liveReady = false
	ahead := job.verifyAhead && !cutover
	job.verifyAhead = false
	job.ahead.running = ahead
	ctx, cancel := context.WithCancel(context.Background())
	job.running, job.cancel = true, cancel
	job.status.LastStart = a.now().UTC()
	job.stopCutover, job.cancelCutover, job.pauseAfterRollback = nil, false, false
	if cutover {
		job.stopCutover = cancel
		job.parkedAt = time.Time{}
		job.status.CutoverAsked = time.Time{}
		job.status.FinalCopyByTarget = false
		job.recovery = a.newServiceRecovery()
		job.status.State, job.status.Message = replStateCutover, replCuttingOverText("stopping", len(job.spec.Disks))
	} else if job.status.State == replStateHeld {
		job.status.Message = "Checking whether the target has released the copy."
	} else {
		job.status.State, job.status.Message = replStateSyncing, "Taking snapshots."
	}
	spec := job.spec
	spec.Disks = append([]replDiskMap(nil), job.spec.Disks...)
	spec.StopServices = append([]string(nil), job.spec.StopServices...)
	rescan := job.status.RescanNext
	job.rescanID = ""
	if rescan {
		if job.status.RescanID == "" {
			job.status.RescanID = replNewRescanID()
		}
		job.rescanID = job.status.RescanID
	}
	// From here the receiver's disks may hold parts of two recovery points.
	job.status.Consistent = false
	// A crash after the first write must never reload a "current" receipt
	// from the preceding round. Do this before letting a worker run.
	if job.status.Checkpoint != nil || verifyCopy || job.spec.ReviewOnInterrupt {
		if err := a.saveLocked(); err != nil {
			cancel()
			job.running, job.cancel, job.stopCutover, job.cutover = false, nil, nil, false
			job.status.State = replStateError
			job.status.LastError = "The agent could not save its job state. No new disk copy was started."
			job.status.Message = job.status.LastError
			job.status.NextRun = a.now().UTC().Add(time.Minute)
			job.pauseReturn("The agent could not save the reverse job.")
			a.logLocked(job, "%s %v", job.status.LastError, err)
			return errors.New(job.status.LastError)
		}
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				err := a.recordPanic(job, r)
				if cutover {
					a.mu.Lock()
					names := job.restoreNames()
					active := job.status.State == replStateCutover
					job.cutover = false
					a.mu.Unlock()
					if active && (len(names) != 0 || len(job.status.ShareLocks) > 0) {
						a.recoverJobServices(job, names, a.jobLog(job))
					}
				}
				a.mu.Lock()
				job.running, job.cancel = false, nil
				job.status.Failures++
				job.status.LastError = err.Error()
				if job.status.State != replStatePaused {
					job.status.State = replStateError
					job.status.NextRun = a.now().Add(5 * time.Minute).UTC()
					job.status.Message = "The agent hit an internal error; it tries again at " + job.status.NextRun.Format("15:04") + " UTC."
				}
				endAt := a.now().UTC()
				startAt := job.status.LastStart.UTC()
				if startAt.IsZero() {
					startAt = endAt
				}
				dur := endAt.Sub(startAt).Seconds()
				if dur < 0 {
					dur = 0
				}
				recKind := "sync"
				if cutover {
					recKind = "cutover"
				}
				a.appendRecentRoundLocked(job, replRoundRecord{
					Kind:            recKind,
					Status:          "failed",
					StartedAt:       startAt,
					FinishedAt:      endAt,
					DurationSeconds: dur,
					Final:           cutover,
					Error:           err.Error(),
				})
				job.pauseReturn("The agent stopped the reverse copy after an internal error.")
				a.applyPendingLocked(job)
				a.saveLocked()
				a.mu.Unlock()
			}
		}()
		if liveDone != nil {
			<-liveDone // the stream lets go of the driver first
		}
		if cutover {
			a.runCutover(ctx, job, spec, rescan)
		} else {
			a.runRound(ctx, job, spec, rescan || verifyCopy, false, verifyCopy, ahead)
		}
	}()
	return nil
}

// appendRecentRoundLocked records a finished or failed round on job. Caller holds a.mu.
func (a *replAgent) appendRecentRoundLocked(job *replJob, rec replRoundRecord) {
	job.status.RoundSeq++
	rec.Seq = job.status.RoundSeq
	rec.Bytes = trendRoundBytes(rec, job.status.Disks)
	job.status.RecentRounds = append(job.status.RecentRounds, rec)
	if len(job.status.RecentRounds) > replMaxRecentRounds {
		job.status.RecentRounds = append([]replRoundRecord(nil), job.status.RecentRounds[len(job.status.RecentRounds)-replMaxRecentRounds:]...)
	}
}

func (a *replAgent) jobLog(job *replJob) func(string) {
	return func(text string) {
		a.mu.Lock()
		a.logLocked(job, "%s", text)
		a.mu.Unlock()
	}
}

// runRound runs one round and records its outcome. final rounds verify
// every disk, and so do the ones run ahead of a cutover (rule 400). It
// returns whether the round succeeded.
func (a *replAgent) runRound(ctx context.Context, job *replJob, spec replJobSpec, rescan, final, verifyCopy, ahead bool) bool {
	log := a.jobLog(job)
	// Disks no longer attached, or whose number now belongs to another
	// disk, are left out of this round (rule 196); a cutover copies every
	// disk or fails.
	absent := map[string]string{}
	if listed, err := a.platform.ListDisks(); err == nil {
		a.mu.Lock()
		copied := map[string]int64{}
		for _, d := range job.status.Disks {
			copied[d.Source] = d.Size
		}
		a.mu.Unlock()
		for _, miss := range replDiskPresence(listed, spec.Disks, copied) {
			absent[miss.Source] = miss.Reason
		}
	}
	sources := []string{}
	leftOut := []string{}
	for _, disk := range spec.Disks {
		if reason, gone := absent[disk.Source]; gone {
			leftOut = append(leftOut, reason)
			continue
		}
		sources = append(sources, disk.Source)
	}
	started := a.now()
	roundCtx, stopRound := context.WithCancel(ctx)
	defer stopRound()
	a.mu.Lock()
	job.generation++
	generation := job.generation
	singleFinal := final && job.boot != nil && job.boot.Grant.Rehearsal != ""
	var lockedShares []replShareLock
	if singleFinal && job.boot.reviewedFinal(spec, a.now()) && job.boot.matchesShares(job.status.ShareLocks) {
		lockedShares = append([]replShareLock(nil), job.status.ShareLocks...)
	}
	job.status.LastProgress, job.status.Phase = a.now().UTC(), "opening"
	// A failure before opening the first disk must never inherit the
	// preceding pass's counters or verify result.
	for i := range job.status.Disks {
		d := &job.status.Disks[i]
		d.Done, d.Read, d.Sent, d.Changed, d.Error = 0, 0, 0, 0, ""
		d.RawRead = nil
		d.StartedAt, d.FinishedAt, d.DurationSeconds, d.VerifySeconds = time.Time{}, time.Time{}, 0, 0
		d.Verified, d.Transfer = false, nil
		d.WorkDone, d.WorkTotal = 0, 0
	}
	// The worker can return after an operator cancellation or a timeout.
	// Only the owning round may publish its point and totals.
	var candidate time.Time
	var candidateRead, candidateSent int64
	job.status.StallAfterSeconds = int64(replStallAfter / time.Second)
	job.status.LogFolder = filepath.Join(a.dir, "Logs")
	a.mu.Unlock()
	// live reports whether this round still owns the job's status (caller
	// holds a.mu). The parent stays cancelled even after an immediate Resume.
	live := func() bool { return job.generation == generation && (final || ctx.Err() == nil) }
	var activityMu sync.Mutex
	lastActivity, phase := a.now(), "opening"
	// lastShown is when the status last took the time: compared with it,
	// not with lastActivity, so chunks arriving faster than every 5 seconds
	// still move LastProgress (3.5.31 showed "No progress for 18 minutes"
	// while data flowed, because every chunk reset the 5 second window).
	lastShown := lastActivity
	activity := func(p string) {
		activityMu.Lock()
		now := a.now()
		changed := p != phase || now.Sub(lastShown) >= 5*time.Second
		lastActivity, phase = now, p
		if changed {
			lastShown = now
		}
		activityMu.Unlock()
		if changed {
			a.mu.Lock()
			if live() {
				job.status.LastProgress, job.status.Phase = now.UTC(), p
			}
			a.mu.Unlock()
		}
	}
	work := func() (err error) {
		// An internal error fails this round like any other failure (with
		// backoff) instead of ending the agent; the disks are closed first.
		defer func() {
			if r := recover(); r != nil {
				err = a.recordPanic(job, r)
			}
		}()
		if len(spec.Disks) == 0 {
			// Every drive goes as files (FilesOnly): nothing to send here.
			activity("copying")
			a.mu.Lock()
			if !live() {
				a.mu.Unlock()
				return errReplStalled
			}
			candidate = a.now().UTC()
			a.mu.Unlock()
			return nil
		}
		if len(leftOut) > 0 {
			if verifyCopy {
				return fmt.Errorf("verification requires every disk: %s", strings.Join(leftOut, " "))
			}
			if final {
				return fmt.Errorf("the cutover needs every disk of the job: %s", strings.Join(leftOut, " "))
			}
			if len(sources) == 0 {
				return &pgHoldError{Reason: "None of this job's disks is attached to this server now. " + strings.Join(leftOut, " ")}
			}
			for _, reason := range leftOut {
				log(reason)
			}
		}
		if !final {
			if err := a.checkSpace(spec, sources); err != nil {
				return err
			}
		}
		spec.Receiver = a.reachReceiver(roundCtx, job, spec.Receiver, log)
		if err := a.pfVerifyDevices(roundCtx, spec); err != nil {
			return err
		}
		listed, listErr := a.platform.ListDisks()
		if listErr != nil {
			listed = nil
		}
		if err := rvCheckSource(spec, listed); err != nil {
			return err
		}
		{
			identities := map[string]string{}
			for _, d := range listed {
				if d.Identity != "" {
					identities[d.ID] = d.Identity
				}
			}
			a.mu.Lock()
			for index := range job.status.Disks {
				// Do not carry an older reading into a new verified cutover.
				job.status.Disks[index].Identity = identities[job.status.Disks[index].Source]
			}
			a.mu.Unlock()
		}
		// Live capture starts before the snapshot (P0), so the stream that
		// follows this round misses nothing (repl_livecap.go). A cutover
		// copies by its final round alone.
		if final || len(leftOut) > 0 || verifyCopy {
			replLive.release(spec.ID)
		} else if replLive.beginRound(roundCtx, spec, log) {
			a.mu.Lock()
			if live() {
				job.liveReady = true
			}
			a.mu.Unlock()
		}
		// Rule 406: a rescan after a rollback drops every earlier base once.
		// Its own checkpoints then resume it, however often it is paused.
		rescanKeeps := false
		if starter, ok := a.platform.(replRescanStarter); ok && rescan && !final && !verifyCopy {
			a.mu.Lock()
			begun := job.status.RescanBegun
			a.mu.Unlock()
			if begun {
				rescanKeeps = true
			} else if err := starter.StartRescan(spec.ID); err != nil {
				log("This rescan starts again if it is interrupted: " + err.Error())
			} else {
				a.mu.Lock()
				if live() {
					job.status.RescanBegun, rescanKeeps = true, true
					a.saveLocked()
				}
				a.mu.Unlock()
			}
		}
		// Read the locked set again and flush its registry hive before VSS.
		// Never fall back to a different permission set or an unbound copy.
		if singleFinal {
			p, ok := a.platform.(interface {
				commitShareSettings(context.Context, []replShareLock) error
			})
			if !ok || len(lockedShares) == 0 {
				return errBootChanged
			}
			for i := range lockedShares {
				lockedShares[i].SDDL = replShareReadOnlySDDL(lockedShares[i].SDDL)
			}
			if err := p.commitShareSettings(roundCtx, lockedShares); err != nil {
				return fmt.Errorf("share settings before final snapshot: %w", err)
			}
			log("Verified and flushed the share definitions before the final snapshot.")
		}
		openCtx := replWithJournal(replWithRead(roundCtx, final, ahead), !spec.KeepJournalSize)
		if singleFinal {
			openCtx = context.WithValue(openCtx, replReviewedReadKey{}, true)
		}
		opened, err := a.platform.OpenDisks(openCtx, spec.ID, sources, spec.AllowLive, func(line string) {
			activity("opening")
			log(line)
		})
		if err != nil {
			return err
		}
		defer opened.Close()
		activity("copying")
		a.mu.Lock()
		if !live() {
			a.mu.Unlock()
			return errReplStalled
		}
		job.startsOver = opened.startsOver()
		knownRounds := job.status.KnownRounds
		thisRound := spec.ID + "@" + opened.Snapshot.UTC().Format(time.RFC3339)
		job.status.KnownRounds = replAddKnownRound(knownRounds, thisRound)
		// Unsaved, a restart only makes the next round compare everything.
		a.saveLocked()
		job.status.Notes = append(append([]string{}, opened.Notes...), leftOut...)
		job.status.ShortJournals = opened.Short
		// The job row's progress bar starts each round at zero; the last
		// round's numbers would show it already done.
		for index := range job.status.Disks {
			d := &job.status.Disks[index]
			if reason, gone := absent[d.Source]; gone {
				d.Error = reason
			}
			if size := opened.Sources[d.Source]; size != nil && d.Chunks == 0 {
				d.Chunks = int((size.Size() + vmCopyChunkSize - 1) / vmCopyChunkSize)
			}
		}
		if job.status.State == replStateSyncing {
			job.status.Message = "Sending what changed."
			if job.status.InitialCopyAt.IsZero() {
				job.status.Message = "Making the first copy."
			}
		}
		a.mu.Unlock()
		var read, sent int64
		results := map[string]*vmCopyResult{}
		for index, disk := range spec.Disks {
			if _, gone := absent[disk.Source]; gone {
				continue
			}
			diskStart := a.now().UTC()
			source := opened.Sources[disk.Source]
			if source == nil {
				diskEnd := a.now().UTC()
				openErr := fmt.Errorf("disk %s was not opened", disk.Source)
				a.mu.Lock()
				if live() && index < len(job.status.Disks) {
					d := &job.status.Disks[index]
					d.StartedAt, d.FinishedAt, d.Error = diskStart, diskEnd, replDiskErrorText(roundCtx, openErr)
					if dd := diskEnd.Sub(diskStart).Seconds(); dd > 0 {
						d.DurationSeconds = dd
					}
				}
				a.mu.Unlock()
				return openErr
			}
			sink, err := a.newSink(roundCtx, spec.Receiver, disk.Target)
			if err != nil {
				diskEnd := a.now().UTC()
				a.mu.Lock()
				if live() && index < len(job.status.Disks) {
					d := &job.status.Disks[index]
					d.StartedAt, d.FinishedAt, d.Error = diskStart, diskEnd, replDiskErrorText(roundCtx, err)
					if dd := diskEnd.Sub(diskStart).Seconds(); dd > 0 {
						d.DurationSeconds = dd
					}
				}
				a.mu.Unlock()
				return fmt.Errorf("disk %s: %w", disk.Source, err)
			}
			writer := opened.Passes[disk.Source]
			resuming := opened.ResumeDisks[disk.Source]
			if writer != nil {
				writer.identity = replResumeIdentity(spec, disk)
			}
			// Check the receiver record on resume. A receiver which can
			// prove its saved file is unchanged avoids reading it again.
			sink.Configure(spec.Compress, job.throttle, rescan || resuming)
			if remote, ok := sink.(*vmRemoteSink); ok {
				remote.Owner = spec.ID
				if rescan {
					remote.RescanID = job.rescanID
				}
				if singleFinal {
					remote.singleAttempt = true
					remote.retries = 1
					if !rescan && !resuming && !spec.FixedDisks {
						remote.finalDevice = disk.TargetDevice
					}
				}
				remote.Fixed = spec.FixedDisks
				// A rescan of a large disk takes minutes: its progress is
				// activity, so the stall watch never stops a working rescan.
				remote.RescanProgress = func(done, total int) { activity("rescanning") }
				remote.Level = vmCompressFlateLevel(spec.CompressLevel)
				remote.Forward = replForwardFor(spec.Receiver.Then)
				remote.Waiting = func(string) { activity("waiting for the receiver to pass the last copy on") }
			}
			if rescan && !(rescanKeeps && resuming) {
				log(fmt.Sprintf("Disk %s: rescanning %s on the receiver.", disk.Source, disk.Target))
			}
			ranges := opened.Ranges[disk.Source]
			switch {
			case rescan && !(rescanKeeps && writer.wholeCompare()) || resuming && writer == nil:
				writer = nil
				ranges = nil // compare the whole receiver disk
			case final && spec.FullReadAtCutover:
				writer = nil
				ranges = opened.Used[disk.Source]
			}
			machine := replMachineInfo()
			a.mu.Lock()
			if live() && index < len(job.status.Disks) {
				d := &job.status.Disks[index]
				d.StartedAt = diskStart
				d.ResumedAt, d.DiskSize = 0, source.Size()
				d.Transfer = nil
			}
			a.mu.Unlock()
			var meters replTransferMeter
			options := vmCopyOptions{resume: writer, keepFinished: len(spec.Disks) > 1 || len(spec.Also) > 0, Verify: final || verifyCopy || ahead, VerifyWritten: !verifyCopy, Ranges: ranges, Round: thisRound, KnownRounds: knownRounds, Machine: &machine, PointAt: opened.Snapshot.UTC(), Activity: activity, Progress: func(p vmCopyProgress) {
				a.mu.Lock()
				if live() && index < len(job.status.Disks) {
					d := &job.status.Disks[index]
					d.Chunks, d.Done, d.Read, d.Sent, d.Changed = p.Chunks, p.Done, p.BytesRead+p.ExtraRead, p.BytesSent, p.Changed
					d.WorkTotal, d.WorkDone = p.WorkTotal, p.WorkDone
					d.ResumedAt = p.ResumeAt
					d.Transfer = meters.sample(p, a.now().UTC(), false)
				}
				a.mu.Unlock()
			}}
			if !rescan {
				options.Work = opened.Used[disk.Source]
			}
			result, err := vmCopyTo(roundCtx, source, sink, options)
			if err == nil && (result == nil || !result.State.Complete || (options.Verify && !result.State.Verified)) {
				err = errors.New("the receiver did not confirm the requested disk completion or verification")
			}
			diskEnd := a.now().UTC()
			if remote, ok := sink.(*vmRemoteSink); ok && spec.Receiver.Then != nil && remote.ForwardIgnored {
				log("The receiver did not take the request to pass its copies on (its version is older); update it to pass copies on.")
			}
			a.mu.Lock()
			if live() && index < len(job.status.Disks) {
				d := &job.status.Disks[index]
				d.Forward = nil
				if remote, ok := sink.(*vmRemoteSink); ok {
					d.Forward = remote.ForwardStatus
				}
				d.StartedAt, d.FinishedAt = diskStart, diskEnd
				diskDur := diskEnd.Sub(diskStart).Seconds()
				if diskDur < 0 {
					diskDur = 0
				}
				if diskDur == 0 && result != nil && result.DurationSeconds > 0 {
					diskDur = result.DurationSeconds
				}
				d.DurationSeconds = diskDur
				d.Error = ""
				if err != nil {
					d.Error = replDiskErrorText(roundCtx, err)
				} else {
					d.Size, d.Passes, d.Verified = result.State.Size, result.State.Passes, result.State.Verified
					if job.liveNames == nil {
						job.liveNames = map[string]string{}
					}
					job.liveNames[disk.Source] = source.Describe()
					d.Chunks, d.Done, d.Read, d.Sent, d.Changed = result.Progress.Chunks, result.Progress.Done, result.Progress.BytesRead+result.Progress.ExtraRead, result.Progress.BytesSent, result.Progress.Changed
					d.WorkTotal, d.WorkDone = result.Progress.WorkTotal, result.Progress.WorkDone
					d.VerifySeconds = result.VerifySeconds
					if singleFinal {
						d.RawRead = result.State.RawRead
					}
					d.Transfer = meters.sample(result.Progress, diskEnd, true)
				}
			}
			a.mu.Unlock()
			if err != nil {
				return fmt.Errorf("disk %s: %w", disk.Source, err)
			}
			if result.Unfamiliar && writer == nil {
				log(fmt.Sprintf("Disk %s: %s. The whole disk was compared.", disk.Source, replUnfamiliarText))
			}
			results[disk.Source] = result
			read += result.Progress.BytesRead + result.Progress.ExtraRead
			sent += result.Progress.BytesSent
			log(fmt.Sprintf("Disk %s to %s: %s read, %s sent, %d chunks changed%s.", disk.Source, disk.Target, vmFormatBytes(result.Progress.BytesRead+result.Progress.ExtraRead), vmFormatBytes(result.Progress.BytesSent), result.Progress.Changed, replVerifiedWords(&result.State)))
		}
		a.mu.Lock()
		owned := live()
		a.mu.Unlock()
		if !owned {
			return errReplStalled
		}
		if len(spec.Also) > 0 {
			if err := a.sendToOtherTargets(roundCtx, job, spec, opened.Sources, opened.otherRanges(), opened.Used, opened.Snapshot, knownRounds, rescan, final, live, activity, log); err != nil {
				return err
			}
		}
		committed := true
		if opened.Commit != nil {
			opened.Rescanned = rescan && !verifyCopy
			if err := opened.Commit(results); err != nil {
				log("Change tracking could not record this round, so the next round reads every disk: " + err.Error())
				committed = false
			}
		}
		a.mu.Lock()
		if !live() {
			a.mu.Unlock()
			return errReplStalled
		}
		if committed {
			job.status.KnownRounds = []string{thisRound}
		}
		candidate = opened.Snapshot.UTC()
		candidateRead, candidateSent = read, sent
		a.mu.Unlock()
		return nil
	}
	err := a.watchRound(roundCtx, ctx, stopRound, job, spec, work, func() (time.Time, string) {
		activityMu.Lock()
		defer activityMu.Unlock()
		return lastActivity, phase
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	job.generation++ // an abandoned round can no longer write here
	// A late success or failure can race the operator's pause, particularly
	// for a files-only round which has no disk I/O to observe cancellation.
	if !final && (job.status.State == replStatePaused || ctx.Err() != nil) {
		err = context.Canceled
	}
	job.lastErr = err
	job.status.LastProgress, job.status.Phase = time.Time{}, ""
	// The final pass still owns the job until runCutover commits or recovers.
	if !final {
		job.running, job.cancel = false, nil
	}
	job.status.LastEnd = a.now().UTC()
	roundDur := a.now().Sub(started).Seconds()
	if roundDur < 0 {
		roundDur = 0
	}
	job.status.LastDuration = roundDur
	wasFirst := job.status.InitialCopyAt.IsZero()
	previousPoint := job.status.Checkpoint
	recKind := "sync"
	if final {
		recKind = "cutover"
	} else if wasFirst {
		recKind = "initial"
	}
	var diskSnaps []replRoundDiskRecord
	anyDiskActivity := false
	for _, d := range job.status.Disks {
		if d.StartedAt.IsZero() && d.Error == "" && d.Read == 0 && d.Sent == 0 && err != nil {
			continue
		}
		if !d.StartedAt.IsZero() || d.Read > 0 || d.Sent > 0 {
			anyDiskActivity = true
		}
		sz := d.Size
		if sz == 0 {
			sz = d.DiskSize
		}
		diskSnaps = append(diskSnaps, replRoundDiskRecord{
			Source:          d.Source,
			Target:          d.Target,
			Size:            sz,
			Read:            d.Read,
			Sent:            d.Sent,
			Changed:         d.Changed,
			Verified:        d.Verified && d.Error == "" && !d.FinishedAt.IsZero(),
			StartedAt:       d.StartedAt,
			FinishedAt:      d.FinishedAt,
			DurationSeconds: d.DurationSeconds,
			VerifySeconds:   d.VerifySeconds,
			Error:           d.Error,
		})
	}
	interval := time.Duration(spec.IntervalMinutes) * time.Minute
	if interval <= 0 {
		interval = time.Minute
	}
	// idle: a files-method job's ordinary round. The target copies every
	// drive as files, so the round sends nothing and only keeps the
	// schedule; it is not shown as a copy (rule 289).
	idle := len(spec.Disks) == 0 && !final
	switch {
	case err == nil:
		if len(leftOut) == 0 {
			job.status.RecoveryPoint = candidate
		}
		job.status.LastRead, job.status.LastSent = candidateRead, candidateSent
		job.status.TotalSent += candidateSent
		firstIdle := idle && job.status.Rounds == 0
		if !idle || firstIdle {
			job.status.Rounds++
		}
		job.status.Failures, job.status.LastError = 0, ""
		if len(leftOut) == 0 && (ahead || verifyCopy) {
			job.ahead.whole = a.now()
		}
		if job.status.InitialCopyAt.IsZero() && len(leftOut) == 0 {
			job.status.InitialCopyAt = a.now().UTC()
			if len(spec.Disks) == 0 {
				a.noteLocked(job, "seeded", fmt.Sprintf("%s is ready: the target copies its drives as files, so this server sends no disk data. Watch the drives' copies on the target.", job.spec.Name))
			} else {
				a.noteLocked(job, "seeded", fmt.Sprintf("Initial copy of %s is complete: the copy is whole and ready for a test failover or cutover. Changes keep replicating.", job.spec.Name))
			}
		}
		// One asked for while this round ran is still to come.
		if rescan && job.status.RescanID == job.rescanID {
			job.status.RescanNext, job.status.RescanBegun, job.status.RescanID = false, false, ""
		}
		a.clearAlertsLocked(job, "failing")
		a.clearAlertsLocked(job, "stopped")
		if len(leftOut) == 0 && !spec.FilesOnly && !job.status.RecoveryPoint.IsZero() && !job.status.RecoveryPoint.After(a.now()) && a.now().Sub(job.status.RecoveryPoint) <= time.Duration(spec.RPOMinutes)*time.Minute {
			a.clearAlertsLocked(job, "rpo")
		}
		// A disk left out still holds an older round, so the receiver's
		// disks are not one recovery point.
		job.status.Consistent = len(leftOut) == 0
		if !final && job.status.PauseAfterRound {
			job.status.State, job.status.PauseAfterRound = replStatePaused, false
			job.status.Message = fmt.Sprintf("Paused at the recovery point of %s UTC. Resume to replicate again.", job.status.RecoveryPoint.Format("2006-01-02 15:04:05"))
			a.logLocked(job, "Paused after the round, at a whole recovery point.")
		} else if !final {
			job.status.State = replStateIdle
			next := started.Add(interval)
			if spec.IntervalMinutes == 0 {
				next = a.now().Add(interval)
			}
			job.status.NextRun = next.UTC()
			job.status.Message = fmt.Sprintf("Up to date as of %s UTC. Next round at %s UTC.", job.status.RecoveryPoint.Format("15:04:05"), job.status.NextRun.Format("15:04"))
			if idle {
				job.status.Message = "The target copies this server's drives as files; this server has nothing to send. It stops the services when you cut over."
			}
			if len(leftOut) > 0 {
				job.status.Message = fmt.Sprintf("Left out: %d disk%s no longer attached or changed. Check the disks below. The recovery point did not advance.", len(leftOut), map[bool]string{true: "", false: "s"}[len(leftOut) == 1])
			}
		}
		statusWord := "ok"
		if len(leftOut) > 0 {
			statusWord = "warning"
		}
		if idle {
			// No round history, recovery point or log line every minute
			// for rounds that copy nothing ("finished in 0 seconds" every
			// 65 s for hours, 2026-12-16). Say it once.
			if firstIdle {
				a.logLocked(job, "Ready. The target copies this server's drives as files, so rounds here send nothing and are not listed.")
			}
			break
		}
		a.appendRecentRoundLocked(job, replRoundRecord{
			Round:           job.status.Rounds,
			Kind:            recKind,
			Status:          statusWord,
			StartedAt:       started.UTC(),
			FinishedAt:      job.status.LastEnd,
			DurationSeconds: roundDur,
			RecoveryPoint:   job.status.RecoveryPoint,
			Read:            job.status.LastRead,
			Sent:            job.status.LastSent,
			Final:           final,
			Disks:           diskSnaps,
		})
		replRecordCheckpoint(job, a.sourcePin)
		if len(leftOut) == 0 {
			a.logLocked(job, "Round %d finished in %s; recovery point %s UTC.", job.status.Rounds, replAge(a.now().Sub(started)), job.status.RecoveryPoint.Format("2006-01-02 15:04:05"))
		} else {
			a.logLocked(job, "Round %d left out %d disks. The recovery point did not advance.", job.status.Rounds, len(leftOut))
		}
	case errors.Is(err, errVMReceiverHeld) && !final:
		// A VM was started from the copy on the target (a test failover):
		// not a failure. The source keeps changing and the next round after
		// the test ends sends everything that changed.
		job.status.State = replStateHeld
		job.status.NextRun = a.now().Add(2 * time.Minute).UTC()
		job.status.Message = replHeldMessage(err)
		a.clearAlertsLocked(job, "rpo")
		if job.status.LastError != err.Error() {
			a.logLocked(job, "The receiver holds the copy for a VM started from it; rounds resume when it is released.")
		}
		job.status.LastError = err.Error()
	case replReceiverFull(err) && !final:
		// The receiving computer's drive is almost full: not a failure. The
		// receiver refused the write before the drive filled, and the round
		// resumes where it stopped once space is freed there (rule 226).
		job.status.State = replStateIdle
		job.status.NextRun = a.now().Add(5 * time.Minute).UTC()
		job.status.Message = err.Error() + " Next try at " + job.status.NextRun.Format("15:04") + " UTC."
		// What it copied before the drive was almost full counts: without a
		// record the history shows only the short rest (rule 711).
		if replDiskBytes(job.status.Disks) > 0 {
			a.appendRecentRoundLocked(job, replRoundRecord{
				Kind:            recKind,
				Status:          "stopped",
				StartedAt:       started.UTC(),
				FinishedAt:      job.status.LastEnd,
				DurationSeconds: roundDur,
				Read:            replDiskRead(job.status.Disks),
				Sent:            replDiskBytes(job.status.Disks),
				Error:           err.Error(),
				Disks:           diskSnaps,
			})
		}
		if job.status.LastError != err.Error() {
			a.logLocked(job, "%s", err.Error())
		}
		job.status.LastError = err.Error()
	case pgHeld(err) && !final:
		// Waiting for space on the server: not a failure, and nothing was
		// snapshotted. It asks again in a few minutes.
		job.status.State = replStateIdle
		job.status.NextRun = a.now().Add(5 * time.Minute).UTC()
		job.status.Message = err.Error() + " Next check at " + job.status.NextRun.Format("15:04") + " UTC."
		if job.status.LastError != err.Error() {
			a.logLocked(job, "%s", err.Error())
		}
		job.status.LastError = err.Error()
	case errors.Is(err, context.Canceled):
		if job.status.State == replStateSyncing {
			job.status.State, job.status.Message = replStateIdle, "The round was stopped."
		}
		if final || anyDiskActivity {
			a.appendRecentRoundLocked(job, replRoundRecord{
				Kind:            recKind,
				Status:          "canceled",
				StartedAt:       started.UTC(),
				FinishedAt:      job.status.LastEnd,
				DurationSeconds: roundDur,
				Final:           final,
				Disks:           diskSnaps,
			})
		}
		a.logLocked(job, "%s", replStoppedText(job.startsOver))
	default:
		job.status.Failures++
		job.status.LastError = err.Error()
		replForgetVerified(&job.status, err)
		if !final {
			backoff := []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute}
			waiting, reason := replReceiverWait(err, spec.Receiver.Address)
			if errors.Is(err, errReplStalled) {
				waiting = true
				text := err.Error()
				if i := strings.Index(text, "; it was stopped"); i > 0 {
					text = text[:i]
				}
				reason = strings.ToUpper(text[:1]) + text[1:] + ", so it was stopped."
			}
			if waiting {
				// A receiver that is restarting (its computer or the
				// application) comes back on its own: try again often.
				backoff = []time.Duration{time.Minute, time.Minute, 2 * time.Minute, 5 * time.Minute}
			}
			wait := backoff[len(backoff)-1]
			if job.status.Failures <= len(backoff) {
				wait = backoff[job.status.Failures-1]
			}
			job.status.State = replStateError
			job.status.NextRun = a.now().Add(wait).UTC()
			if reason != "" {
				job.status.Message = fmt.Sprintf("%s It tries again at %s UTC and carries on from the last good round.", reason, job.status.NextRun.Format("15:04"))
			} else {
				job.status.Message = fmt.Sprintf("The round failed; it tries again at %s UTC.", job.status.NextRun.Format("15:04"))
			}
		}
		a.appendRecentRoundLocked(job, replRoundRecord{
			Kind:            recKind,
			Status:          "failed",
			StartedAt:       started.UTC(),
			FinishedAt:      job.status.LastEnd,
			DurationSeconds: roundDur,
			Final:           final,
			Error:           err.Error(),
			Disks:           diskSnaps,
		})
		a.logLocked(job, "The round failed: %s", err.Error())
		if job.status.Failures >= replFailuresToAlert {
			a.alertLocked(job, "error", "failing", fmt.Sprintf("%s has failed %d rounds in a row: %s", spec.Name, job.status.Failures, err.Error()))
		}
	}
	if !final && (err != nil || len(leftOut) > 0 || job.status.State == replStatePaused) {
		job.pauseReturn("The reverse copy stopped.")
	}
	a.applyPendingLocked(job)
	if saveErr := a.saveLocked(); saveErr != nil {
		if previousPoint == nil || previousPoint.Identity == replCopyIdentity(job.spec) {
			job.status.Checkpoint = previousPoint
		} else {
			job.status.Checkpoint = nil
		}
		job.status.Consistent = false
		if spec.ReviewOnInterrupt {
			err = saveErr
			if !final {
				job.pauseReturn("The agent could not save the completed copy.")
			}
		}
		a.logLocked(job, "The completed round could not be saved. Recovery evidence has not advanced: %v", saveErr)
	}
	return err == nil
}

// watchRound runs a round's work and watches it. When nothing moves for
// replStallAfter (outside finishing, which has its own time limits) the
// round is stopped; when the work does not return within replStallGrace
// after a stop (a read or write that hangs in the disk or network), it is
// abandoned: its disks close when the call returns, and it never writes
// into the job's status again.
func (a *replAgent) watchRound(roundCtx, ctx context.Context, stopRound context.CancelFunc, job *replJob, spec replJobSpec, work func() error, last func() (time.Time, string)) error {
	done := make(chan error, 1)
	go func() { done <- work() }()
	ticker := time.NewTicker(replStallCheck)
	defer ticker.Stop()
	var stalled error
	var grace <-chan time.Time
	stopped := ctx.Done()
	for {
		select {
		case err := <-done:
			if stalled != nil && err != nil {
				return stalled
			}
			return err
		case <-stopped:
			stopped = nil
			if grace == nil {
				grace = time.After(replStallGrace)
			}
		case <-ticker.C:
			if stalled != nil {
				continue
			}
			at, phase := last()
			idle := a.now().Sub(at)
			limit := replStallAfter
			if phase == "opening" {
				limit = replStallOpening
			}
			if phase == "finishing" || idle < limit {
				continue
			}
			what := map[string]string{"opening": "taking the snapshots", "copying": "reading and sending the disks", "rescanning": "the receiver compared its copy"}[phase]
			if what == "" {
				what = phase
			}
			stalled = fmt.Errorf("%w for %s while %s (receiver %s); it was stopped and tried again, carrying on from where it stopped", errReplStalled, replAge(idle), what, spec.Receiver.Address)
			a.mu.Lock()
			a.logLocked(job, "No progress for %s while %s. Stopping this round; the next one carries on from where it stopped.", replAge(idle), what)
			a.mu.Unlock()
			stopRound()
			grace = time.After(replStallGrace)
		case <-grace:
			a.mu.Lock()
			a.logLocked(job, "A disk read or a request to the receiver did not return %s after the round was stopped; the round was abandoned.", replAge(replStallGrace))
			a.mu.Unlock()
			if stalled != nil {
				return stalled
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return roundCtx.Err()
		}
	}
}

// runCutover stops services, runs the verified last round and, when asked,
// shuts the source down. On failure it starts the services again.
func (a *replAgent) runCutover(ctx context.Context, job *replJob, spec replJobSpec, rescan bool) {
	log := a.jobLog(job)
	fail := func(text string) {
		a.mu.Lock()
		restore := job.restoreNames()
		a.mu.Unlock()
		a.unlockShares(job, log)
		var restoreErr error
		if len(restore) > 0 {
			log("Starting the stopped services again (rollback).")
			restoreErr = a.platform.StartServices(restore, log)
			if restoreErr != nil {
				log("Some services did not start again: " + restoreErr.Error())
			}
		}
		a.mu.Lock()
		job.cutover, job.stoppedAt = false, time.Time{}
		job.running, job.cancel, job.stopCutover = false, nil, nil
		job.status.CutoverAttempt = 0
		job.liveAttempt = ""
		if restoreErr != nil {
			job.pauseAfterRollback = false
			job.cancelCutover = false
			job.status.State, job.status.NextRun = replStatePaused, time.Time{}
			job.status.Message = "Cutover stopped. Service recovery is incomplete: " + restoreErr.Error() + ". Check the source before continuing. " + text
			a.alertLocked(job, "error", "service-recovery", job.status.Message)
		} else if job.cancelCutover && job.pauseAfterRollback {
			job.cancelCutover, job.pauseAfterRollback = false, false
			job.status.State, job.status.NextRun = replStatePaused, time.Time{}
			job.status.Message = "Paused during the cutover: the cutover was stopped and the stopped services were started again. Resume to replicate again, then cut over when ready."
			a.logLocked(job, "The cutover was stopped by Pause and rolled back; the job is paused.")
		} else if job.cancelCutover {
			job.cancelCutover = false
			job.status.State = replStateIdle
			job.status.Message = "The cutover was cancelled and rolled back; the source server keeps running and replication carries on. Cut over again when ready."
			job.status.NextRun = a.now().Add(time.Minute).UTC()
			a.logLocked(job, "The cutover was cancelled and rolled back.")
		} else {
			job.status.State, job.status.Message = replStateError, "Cutover failed and was rolled back: "+text
			job.status.NextRun = a.now().Add(time.Minute).UTC()
			a.alertLocked(job, "error", "cutover", fmt.Sprintf("Cutover of %s failed and was rolled back: %s", spec.Name, text))
		}
		job.pauseReturn("The final copy stopped. Check the replacement services.")
		a.saveLocked()
		a.mu.Unlock()
	}
	if why := a.cutoverHeld(ctx, spec); why != "" {
		fail(why)
		return
	}
	var stopDur float64
	if holds := a.holdsClients(job, spec); len(spec.StopServices) > 0 || holds {
		if len(spec.StopServices) > 0 {
			log("Stopping " + strings.Join(spec.StopServices, ", ") + ".")
		}
		stopStart := a.now().UTC()
		err := a.stopForCutover(ctx, job, spec.StopServices, log)
		if err == nil && holds {
			err = a.stopTakers(ctx, job, log)
		}
		if err != nil {
			stopEnd := a.now().UTC()
			stopDur = stopEnd.Sub(stopStart).Seconds()
			if stopDur < 0 {
				stopDur = 0
			}
			stopMsg := "the services could not be stopped: " + err.Error()
			a.mu.Lock()
			a.appendRecentRoundLocked(job, replRoundRecord{
				Kind:                "cutover",
				Status:              "failed",
				StartedAt:           stopStart,
				FinishedAt:          stopEnd,
				DurationSeconds:     stopDur,
				Final:               true,
				CutoverAttempt:      1,
				StopServicesSeconds: stopDur,
				Error:               stopMsg,
			})
			a.mu.Unlock()
			fail(stopMsg)
			return
		}
		stopDur = a.now().UTC().Sub(stopStart).Seconds()
		if stopDur < 0 {
			stopDur = 0
		}
	}
	// Rule 734: repeats of a last round that was whole.
	repeats, repeated := 0, time.Time{}
	repeatable, looks := replRepeatsLast(job, spec), replLooksLate(job, spec)
	var marks []replLookDrive
	var marked time.Time
	var late *replLate
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			fail("the cutover was stopped")
			return
		}
		if looks {
			marked = a.now()
			marks = a.lookMarks(spec)
		}
		a.mu.Lock()
		job.status.CutoverAttempt = attempt
		a.clearAlertsLocked(job, "cutover-undone")
		a.clearAlertsLocked(job, replLateAlert)
		job.status.Late = nil
		// Save the original descriptors and their grant binding together.
		// The destination only consumes this copy of the protected store.
		if p := job.boot; p != nil && p.Grant.Rehearsal != "" {
			if attempt != 1 || !p.reviewedFinal(spec, a.now()) || p.ShareSeal != "" || len(job.status.ShareLocks) == 0 {
				a.mu.Unlock()
				fail("the reviewed startup or saved file share permissions changed")
				return
			}
			p.ShareSeal = p.Grant.shareSeal(job.status.ShareLocks)
		}
		// The live disk-plus-files path copies Windows during this round.
		// Persist completion of the entire stop order before its snapshot.
		if job.boot != nil || attempt == 1 && job.liveAttempt != "" && job.recovery != nil && len(job.recovery.Names) > 0 && len(spec.Disks) > 0 {
			if err := a.saveLocked(); err != nil {
				a.mu.Unlock()
				fail("the source recovery settings could not be saved before the final copy: " + err.Error())
				return
			}
		}
		job.status.Message = replCuttingOverText("round", len(spec.Disks))
		if repeats > 0 {
			job.status.Message = "Cutting over: sending what was saved while the last changes were sent."
		}
		if attempt > 1 {
			job.status.Message += fmt.Sprintf(" Attempt %d of %d.", attempt, replCutoverAttempts)
		}
		job.running = true
		a.mu.Unlock()
		ok := a.runRound(ctx, job, spec, rescan, true, false, false)
		a.mu.Lock()
		if n := len(job.status.RecentRounds); n > 0 && job.status.RecentRounds[n-1].Final {
			job.status.RecentRounds[n-1].CutoverAttempt = attempt
			if (attempt == 1 || ok) && stopDur > 0 {
				job.status.RecentRounds[n-1].StopServicesSeconds = stopDur
			}
			a.saveLocked()
		}
		a.mu.Unlock()
		if ok && looks {
			late = a.lookLate(ctx, marks, marked, false)
		}
		if ok && repeatable {
			if repeats == 0 {
				repeated = a.now()
			}
			a.mu.Lock()
			again, tell := replRoundAgain(repeats, a.now().Sub(repeated), a.now().Sub(job.status.RecoveryPoint), replUsualRound(job.status), late)
			if again && !job.cancelCutover && ctx.Err() == nil {
				repeats++
				a.logLocked(job, "The last round is made once more before this server shuts down (repeat %d): what was saved since it began at %s is sent.", repeats, uiClock(marked))
				a.mu.Unlock()
				// Only what changed: everything was read and compared already.
				attempt, rescan, spec.FullReadAtCutover, stopDur = 0, false, false, 0
				continue
			}
			a.mu.Unlock()
			if tell != "" {
				if late == nil {
					late = &replLate{Since: marked.UTC()}
				}
				late.Why = tell
			}
		}
		if ok {
			break
		}
		a.mu.Lock()
		err, text, cancelled := job.lastErr, job.status.LastError, job.cancelCutover
		stopAfterAttempt := job.boot != nil && job.boot.Grant.Rehearsal != ""
		// Between attempts the job still counts as running, so no
		// ordinary round starts in the gap.
		job.running = true
		a.mu.Unlock()
		if text == "" {
			text = "the last round was stopped"
		}
		waiting, _ := replReceiverWait(err, spec.Receiver.Address)
		retry := !stopAfterAttempt && !spec.ReviewOnInterrupt && !cancelled && ctx.Err() == nil && attempt < replCutoverAttempts && (errors.Is(err, errReplStalled) || waiting)
		if !retry {
			if !stopAfterAttempt && !cancelled && ctx.Err() == nil && !spec.ReviewOnInterrupt && a.holdCutover(ctx, job, spec, text) {
				continue
			}
			fail(text)
			return
		}
		a.mu.Lock()
		job.status.Message = fmt.Sprintf("Cutting over: the final round did not finish (%s). Trying again in %s, attempt %d of %d; %s", text, replAge(replCutoverRetry), attempt+1, replCutoverAttempts, replCuttingOverText("retry", len(spec.Disks)))
		a.logLocked(job, "The final round did not finish: %s. Trying again in %s (attempt %d of %d).", text, replAge(replCutoverRetry), attempt+1, replCutoverAttempts)
		a.saveLocked()
		a.mu.Unlock()
		if vmSleep(ctx, replCutoverRetry) != nil {
			fail("the cutover was stopped")
			return
		}
	}
	a.mu.Lock()
	if job.cancelCutover || ctx.Err() != nil {
		a.mu.Unlock()
		fail("the cutover was stopped")
		return
	}
	job.cutover = false
	job.running, job.cancel, job.stopCutover = false, nil, nil
	job.status.CutoverAttempt = 0
	job.status.State = replStateCutDone
	job.status.CutoverAt = a.now().UTC()
	if !job.stoppedAt.IsZero() {
		job.status.CutoverAt, job.stoppedAt = job.stoppedAt, time.Time{}
	}
	if job.boot != nil && job.boot.Grant.matches(spec) {
		job.status.BootReceipt = job.boot.Grant.receipt()
	}
	job.status.NextRun = time.Time{}
	// A files-method job sends no disk data: its cutover round only stopped
	// the services. Never say a disk was verified (2026-12-16, rule 289).
	byTarget := len(spec.Disks) == 0
	job.status.FinalCopyByTarget = byTarget
	if n := len(job.status.RecentRounds); byTarget && n > 0 && job.status.RecentRounds[n-1].Final {
		job.status.RecentRounds[n-1].FinalCopyByTarget = true
	}
	live := job.liveAttempt != ""
	job.status.Message = replCutoverDoneMessage(byTarget, live, job.status.RecoveryPoint)
	job.status.Late, job.lookDrives, job.lookSince = late, marks, marked
	a.clearAlertsLocked(job, "rpo")
	a.clearAlertsLocked(job, "cutover")
	// The target makes the final copy of a files-method job after this
	// point, so this server is never shut down by itself before it.
	shutdown := spec.ShutdownAfterCutover && !byTarget
	var base string
	if shutdown {
		job.liveAttempt = ""
		job.status.Message += replShutdownNotice(spec.ReturnID != "", a.shutdownDelay)
		a.planShutdownLocked(job, a.shutdownDelay)
		base = job.status.Message + " "
		job.status.Late = nil // noted with its message and alert
		a.noteLateLocked(job, base, late)
	} else if byTarget {
		job.status.Message += "Leave this server running until the target has finished the final copy; the cutover on the target shuts it down."
	} else {
		job.status.Message += "Shut down or isolate the source server before starting its copy."
	}
	// Never hand off a source if a restart would still read "cutting over"
	// from disk and restart its services. Return to the recovery path first.
	if err := a.saveLocked(); err != nil {
		job.status.State, job.status.CutoverAt, job.status.BootReceipt = replStateCutover, time.Time{}, ""
		job.status.Shutdown, job.status.Late = nil, nil
		a.clearAlertsLocked(job, replLateAlert)
		job.status.Message = "Could not save the cutover. Restoring source services."
		job.running = true
		a.mu.Unlock()
		fail("could not save the completed cutover: " + err.Error())
		return
	}
	if byTarget {
		a.logLocked(job, "Services stopped for the cutover. This server sent no disk data: the target makes the final copy of the drives.")
	} else if live {
		// The target still has its own steps to do (rule 437).
		a.logLocked(job, "This server's part of the cutover is done: its last changes were sent and every disk was verified. The target makes the rest of the cutover.")
	} else {
		a.logLocked(job, "Cutover finished; every disk was verified.")
	}
	a.releaseTrackingLocked(job)
	if shutdown {
		a.queueOwnShutdownLocked(job, marks, marked, base, a.shutdownDelay)
	}
	a.mu.Unlock()
}

// replCutoverDoneMessage is what a finished cutover says. A files-method
// job (no disks) only stopped the services: the target copies the drives
// as files and makes their final copy afterwards. A live target job that
// also sends disks verified those disks only.
func replCutoverDoneMessage(byTarget, live bool, point time.Time) string {
	if byTarget {
		return "Services stopped for the cutover. This server sent no disk data: the target makes the final copy of the drives and checks it. "
	}
	text := "Every disk matches the source as of " + point.UTC().Format("2006-01-02 15:04:05") + " UTC. "
	if live {
		text += "The target makes the final copy of any drive it copies as files. "
	}
	return text
}

func replShutdownNotice(returning bool, delay time.Duration) string {
	next := "Confirm the source server is off before starting its copy."
	if returning {
		next = "Confirm the replacement is off, then review the final comparison before starting the original."
	}
	if delay < 10*time.Second {
		return "Shutdown requested. " + next
	}
	return fmt.Sprintf("Shutdown requested, within %d seconds. ", int(delay.Seconds())) + next
}

// The copy result is durable before the timer starts. A queued shutdown
// is not proof of isolation. Never transfer the timer to a different job.
// The plan saved with the job outlives the timer (repl_shutdown.go).
// Caller holds a.mu.
func (a *replAgent) queueShutdownLocked(job *replJob, delay time.Duration) {
	job.shutdownRequested = true
	id, at := job.spec.ID, job.status.CutoverAt
	time.AfterFunc(delay, func() { a.shutDownNow(job, id, at) })
}

// shutDownNow asks the operating system to shut down, if the cutover that
// wanted it still stands.
func (a *replAgent) shutDownNow(job *replJob, id string, at time.Time) {
	current := func() bool {
		return a.jobs[id] == job && !a.moved[id] && job.status.State == replStateCutDone && job.status.CutoverAt.Equal(at) && a.provenSourceLocked(job)
	}
	a.mu.Lock()
	ok := current() && !a.stopping
	a.mu.Unlock()
	if !ok {
		return
	}
	if err := a.platform.Shutdown(a.jobLog(job)); err != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		if !current() {
			return
		}
		job.shutdownRequested = false
		job.status.Shutdown = nil
		job.status.Message = "Shutdown failed after the final copy. Keep the copy offline until you confirm the source server is off."
		a.logLocked(job, "The source server could not be shut down: %s", err)
		if err := a.saveLocked(); err != nil {
			a.logLocked(job, "Could not save the shutdown failure: %s", err)
		}
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if plan := job.status.Shutdown; current() && plan != nil && plan.StillOn.IsZero() {
		asked := *plan
		asked.Asked = a.now().UTC()
		job.status.Shutdown = &asked
		if err := a.saveLocked(); err != nil {
			a.logLocked(job, "Could not save that the shutdown was asked for: %s", err)
		}
	}
}

// restartInterruptedServices starts the services a cutover stopped when
// the agent's previous run ended during that cutover (the rollback the
// cutover would have done).
func (a *replAgent) restartInterruptedServices() {
	a.mu.Lock()
	type pending struct {
		job      *replJob
		services []string
	}
	var list []pending
	// Rule 338: shares a cutover made read-only get their permissions back
	// on the moved server (its copy was taken after the lock), and after an
	// interrupted cutover that stopped no services.
	var shares []*replJob
	for _, job := range a.jobs {
		interrupted := job.restartServices
		if job.restartServices {
			job.restartServices = false
			if names := job.restoreNames(); len(names) > 0 {
				job.recovering = true
				list = append(list, pending{job, names})
				continue
			}
		}
		if len(job.status.ShareLocks) > 0 && (interrupted || a.moved[job.spec.ID] || job.status.Message == replOnCopy) {
			job.recovering = true
			shares = append(shares, job)
		}
	}
	a.mu.Unlock()
	for _, job := range shares {
		// A server that has just started can need minutes for its shares.
		job := job
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			a.unlockShares(job, a.jobLog(job))
			a.mu.Lock()
			job.recovering = false
			a.mu.Unlock()
		}()
	}
	for _, item := range list {
		log := a.jobLog(item.job)
		log("The agent restarted during a cutover; starting " + strings.Join(item.services, ", ") + " again (rollback).")
		a.recoverJobServices(item.job, item.services, log)
	}
}

// Run calls Tick until ctx ends, then stops every round.
func (a *replAgent) Run(ctx context.Context) {
	ticker := time.NewTicker(replTickInterval)
	defer ticker.Stop()
	a.restartInterruptedServices()
	a.mu.Lock()
	a.settleShutdownsLocked()
	a.mu.Unlock()
	go a.restoreMovedNetwork(ctx.Done())
	a.Tick()
	for {
		select {
		case <-ctx.Done():
			a.Stop()
			return
		case <-ticker.C:
			a.Tick()
		}
	}
}

// Stop cancels running rounds and waits for them.
func (a *replAgent) Stop() {
	a.mu.Lock()
	a.stopping = true
	for _, job := range a.jobs {
		if job.cancel != nil {
			job.cancel()
		}
		if job.liveCancel != nil {
			job.liveCancel()
		}
	}
	a.mu.Unlock()
	a.wg.Wait()
	a.mu.Lock()
	a.saveLocked()
	a.mu.Unlock()
}

// replReceiverWait explains a round that failed reaching the receiver.
// waiting is true when the receiver is most likely restarting or stopped
// (nothing answers), so the job retries often and needs nothing from the
// operator; a changed certificate or code needs the job's receiver details
// updated, which retrying cannot fix.
func replReceiverWait(err error, address string) (waiting bool, reason string) {
	if err == nil {
		return false, ""
	}
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "thumbprint is"):
		return false, "The receiver at " + address + " now has a different certificate: it was started with a new code and certificate. Change the job and enter the receiver's new thumbprint and pairing code."
	case strings.Contains(text, "pairing code is wrong"):
		return false, "The receiver at " + address + " has a different pairing code now. Change the job and enter the receiver's new pairing code."
	case strings.Contains(text, "connectex"), strings.Contains(text, "connection refused"), strings.Contains(text, "actively refused"),
		strings.Contains(text, "no route to host"), strings.Contains(text, "i/o timeout"), strings.Contains(text, "deadline exceeded"),
		strings.Contains(text, "connection reset"), strings.Contains(text, "network is unreachable"), strings.Contains(text, "eof"),
		strings.Contains(text, "did not answer within"):
		return true, "Waiting for the receiver at " + address + ": it does not answer (it may be restarting, or the application on it was closed)."
	case strings.Contains(text, "still being verified"):
		return true, "Waiting for the receiver at " + address + ": it is still verifying this disk from the previous round."
	case strings.Contains(text, "is already being received"):
		return true, "Waiting for the receiver at " + address + ": it still has this disk open from an earlier round (it releases it two minutes after that round stops)."
	}
	return false, ""
}

// replCompressText says how a job compresses, for its log.
func replCompressText(spec replJobSpec) string {
	if !spec.Compress {
		return "off"
	}
	return strings.ToLower(vmCompressLevelName(spec.CompressLevel))
}

// replCuttingOverText is the job's message while it cuts over: a job with
// no disks (files only, the target copies its drives) never says it sends
// or verifies disks.
func replCuttingOverText(phase string, disks int) string {
	switch phase {
	case "stopping":
		if disks == 0 {
			return "Cutting over: stopping services; the target then makes the final copy of the drives."
		}
		return "Cutting over: stopping services, then the last round."
	case "retry":
		if disks == 0 {
			return "the services stay stopped."
		}
		return "the services stay stopped and the copy carries on from where it stopped."
	}
	if disks == 0 {
		return "Cutting over: the services are stopped. The target makes the final copy of the drives."
	}
	return "Cutting over: sending the last changes and verifying every disk."
}
