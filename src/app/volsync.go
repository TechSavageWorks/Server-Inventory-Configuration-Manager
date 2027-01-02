package main

// Data drives of a running target (AGENTS.md rule 195). The old server's
// system disk is replicated as a copy the target starts from; its other drives
// are copied as files with Windows' own robocopy into volumes of the target
// that only need room for the data in use, so a 10.9 TB drive with 3 TB used
// fits a 4 TB disk and the target never holds the data twice. At Prepare the
// copy is told to give each volume the old drive letter. This file holds the
// rules; volsync_windows.go runs them.

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	vsMinEvery = 15
	vsMaxEvery = 1440
	vsGiB      = int64(1) << 30
)

// vsPair is one drive of the old server and where its files go here.
type vsPair struct {
	PassBytes          *int64         `json:"passBytes,omitempty"` // Last completed pass only, not the cumulative file count.
	Receipt            *vsPassReceipt `json:"receipt,omitempty"`
	WatchStatus        *vsWatchStatus `json:"watchStatus,omitempty"`
	Journal            vsCursor       `json:"journal,omitempty"`
	Letter             string         `json:"letter"` // the old server's drive letter, "D"
	Label              string         `json:"label"`
	FileSystem         string         `json:"fileSystem"`
	Cluster            int64          `json:"cluster"`
	UsedBytes          int64          `json:"usedBytes"`
	TotalBytes         int64          `json:"totalBytes"`
	ShadowStorageBytes int64          `json:"shadowStorageBytes,omitempty"`
	Dest               string         `json:"dest"` // a volume of this computer: "X:\" or an access path folder
	// LeftOut: a person set the drive to "Not copied", so no volume is
	// suggested for it again and its disk stays unticked (rule 743).
	LeftOut bool `json:"leftOut,omitempty"`
	// DestProblem is why that destination cannot be used now (rule 476). It
	// is worked out for the readiness and never saved.
	DestProblem string    `json:"destProblem,omitempty"`
	DestUsed    int64     `json:"destUsed"`
	DestTotal   int64     `json:"destTotal"`
	State       string    `json:"state"` // "", running, done, failed
	Step        string    `json:"step,omitempty"`
	LastPass    time.Time `json:"lastPass,omitempty"`
	LastOK      time.Time `json:"lastOk,omitempty"`
	LastFinal   bool      `json:"lastFinal,omitempty"`
	FinalAt     time.Time `json:"finalAt,omitempty"`
	FinalOK     bool      `json:"finalOk,omitempty"`
	// FinalBegan is when that last copy started (rule 438).
	FinalBegan  time.Time `json:"finalBegan,omitempty"`
	Files       int64     `json:"files"`
	Dirs        int64     `json:"dirs,omitempty"` // last pass's folder count, for the permission check's estimate (rule 300)
	Copied      int64     `json:"copied"`
	Bytes       int64     `json:"bytes"`
	SourceBytes int64     `json:"sourceBytes,omitempty"`
	// Measured is what the old server's agent counted for the first copy, and
	// MeasuredAt when (rule 737). A whole pass's own listing is SourceBytes.
	Measured      int64          `json:"measured,omitempty"`
	MeasuredAt    time.Time      `json:"measuredAt,omitempty"`
	SyncedFiles   int64          `json:"syncedFiles,omitempty"`
	SyncedBytes   int64          `json:"syncedBytes,omitempty"`
	SkippedFiles  int64          `json:"skippedFiles,omitempty"`
	SkippedBytes  int64          `json:"skippedBytes,omitempty"`
	SnapBytes     int64          `json:"snapBytes,omitempty"`
	Failed        int64          `json:"failed"`
	FailedFiles   []string       `json:"failedFiles,omitempty"`
	FailedDetails []vsFailedFile `json:"failedDetails,omitempty"`
	SnapError     string         `json:"snapError,omitempty"`
	Error         string         `json:"error,omitempty"`
	Note          string         `json:"note,omitempty"`
	// NoAnswer is since when the old server has not answered during the pass
	// that runs now (rule 708).
	NoAnswer time.Time `json:"noAnswer,omitempty"`
	// Silenced: it did not answer for a while during the last pass. What that
	// pass left behind is copied again soon (rule 713).
	Silenced bool `json:"silenced,omitempty"`
	// SilentSeconds is how long that was: no time in which anything could be
	// copied, so no speed or time left is counted from it (rule 720).
	SilentSeconds float64   `json:"silentSeconds,omitempty"`
	SilentUntil   time.Time `json:"silentUntil,omitempty"`
	RootACL       bool      `json:"rootAcl,omitempty"`
	Resume        bool      `json:"resume,omitempty"`
	// Full says the last pass stopped, or did not start, because the drive
	// it copies into is almost full (rule 226). It copies again on its
	// schedule and goes on by itself once space is freed.
	Full bool `json:"full,omitempty"`
	// System is the old server's system drive copied as files into a
	// folder on this computer's own system drive (rule 215): Dest is that
	// folder, and the restart at the cutover swaps it into place.
	System bool `json:"system,omitempty"`
	// StageID identifies the directory on the destination volume, even if
	// the job temporarily switches to a virtual disk.
	StageID string `json:"stageId,omitempty"`
	// StagePending keeps the historical pass visible without calling a
	// reattached folder current until a new comparison succeeds.
	StagePending bool `json:"stagePending,omitempty"`
	// Base is how much this computer's system drive held when staging
	// began: a staging folder's volume is the whole system drive, so the
	// copied amount is what the drive holds now less Base.
	Base int64 `json:"base,omitempty"`
	// Slow: the last pass still hit error 1450 or 1130 after its retry, so
	// the next copies fewer files at once.
	Slow bool `json:"slow,omitempty"`
	// SnapFiles are files a program held open on the old server, copied
	// from a shadow copy there; every later pass copies them again (rule 208).
	SnapFiles []string  `json:"snapFiles,omitempty"`
	SnapAt    time.Time `json:"snapAt,omitempty"`
	// SnapMissed: files in use were left out because no shadow copy could
	// be used; SnapMissDown says the agent did not answer then, so they are
	// copied again as soon as it answers (a re-pair), not on the schedule.
	SnapMissed   bool `json:"snapMissed,omitempty"`
	SnapMissDown bool `json:"snapMissDown,omitempty"`
	// SnapMissAgent is the agent's version when that pass began: another one
	// since means an update ended the reading (rule 733).
	SnapMissAgent string `json:"snapMissAgent,omitempty"`
	// SnapNow is the shadow copy of in-use files running now: which file
	// of how many, and the bytes written since it began.
	SnapNow *vsSnapNow `json:"snapNow,omitempty"`
	// StartedAt is when the running copy began; SampledAt and Rate follow
	// how fast this computer's volume fills, so the row can show speed and
	// time left from what is really being written.
	StartedAt time.Time `json:"startedAt,omitempty"`
	SampledAt time.Time `json:"sampledAt,omitempty"`
	Rate      int64     `json:"rate,omitempty"` // bytes a second
	// Restored: Dest already held a restored copy of this drive when it was
	// chosen (rule 222), and Compare is what a list-only robocopy found there.
	Restored             bool           `json:"restored,omitempty"`
	Compare              *vsSeedCompare `json:"compare,omitempty"`
	LastDurationSeconds  float64        `json:"lastDurationSeconds,omitempty"`
	TotalDurationSeconds float64        `json:"totalDurationSeconds,omitempty"`
	PassCount            int            `json:"passCount,omitempty"`
	ErrorCount           int            `json:"errorCount,omitempty"`
	// RetryAt is when a failed drive is tried again by itself; Reconnects
	// counts the failed connections in a row (volretry.go).
	RetryAt    time.Time `json:"retryAt,omitempty"`
	Reconnects int       `json:"reconnects,omitempty"`
	// FinalFrom is the journal checkpoint sampled before the last complete
	// pass began; the live cutover's final copy reads changes from it
	// (rule 294). Quick copies never move it; a failed pass leaves it.
	FinalFrom vsCursor `json:"finalFrom,omitempty"`
	// WholeAt is when the last complete pass that compared every file began.
	// A copy from the journal never moves it, so it alone proves what is on
	// the drive (rule 383). Versions before 3.6.50 did not record it.
	WholeAt time.Time `json:"wholeAt,omitempty"`
	// Recompare says that the moved server used this drive and no pass has
	// compared every file since: a cutover does that before the old server
	// stops (rule 389). The page reads it.
	Recompare bool `json:"recompare,omitempty"`
	// TouchedFor is the run of the moved server whose changed files were
	// already picked out to be copied again (rule 397).
	TouchedFor time.Time `json:"touchedFor,omitempty"`
	// NoJournal is why the last complete pass could not read the old drive's
	// change journal, "" when it could (rule 396).
	NoJournal string `json:"noJournal,omitempty"`
	// JournalShort is the size of the old drive's change journal when it no
	// longer held everything since the last pass, 0 when it did (rule 425).
	JournalShort int64 `json:"journalShort,omitempty"`
	// FinalRun is what the last final copy did, or is doing.
	FinalRun *vsFinalRun `json:"finalRun,omitempty"`
	// SecSweep is the last comparison of every item's security made while
	// the old server runs (rule 301); the cutover checks only what the
	// journal names after it, every folder, and what it left different.
	SecSweep *vsSecSweep `json:"secSweep,omitempty"`
	// NoAudit: robocopy could not copy auditing lists (error 1314, the
	// privilege to manage auditing is missing); passes copy owner and
	// access only and the permission check writes auditing (rule 301).
	NoAudit bool `json:"noAudit,omitempty"`
	// Half: a copy wrote into this drive and did not finish (rule 669).
	Half *vsHalf `json:"half,omitempty"`
}

// vsFailedFile is one file robocopy could not copy, with its reason and size when known.
type vsFailedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason,omitempty"`
	Code   string `json:"code,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

// vsSnapNow is a running shadow copy of a drive's in-use files.
type vsSnapNow struct {
	Payload   int64     `json:"payload"`
	SampledAt time.Time `json:"sampledAt,omitempty"`
	ResumedAt int64     `json:"resumedAt,omitempty"`
	Journal   bool      `json:"journal,omitempty"`
	// Listing belongs to this pass only. It expires with SnapNow and is
	// never a verification result, a recovery point or a cutover check.
	Listing   *vsPassListing `json:"listing,omitempty"`
	File      int            `json:"file"`
	Files     int            `json:"files"`
	Name      string         `json:"name"`
	Sent      int64          `json:"sent"`
	FileDone  int64          `json:"fileDone,omitempty"`
	FileSize  int64          `json:"fileSize,omitempty"`
	Waiting   bool           `json:"waiting,omitempty"`
	StartedAt time.Time      `json:"startedAt"`
}

// vsSample notes the destination's used space and how fast it grows. The
// rate is smoothed over samples; a shrinking volume resets it.
func vsSample(q *vsPair, used, total int64, now time.Time) {
	if !q.SampledAt.IsZero() && now.After(q.SampledAt) && used >= q.DestUsed {
		secs := now.Sub(q.SampledAt).Seconds()
		if secs >= 1 {
			rate := float64(used-q.DestUsed) / secs
			if q.Rate > 0 && used > q.DestUsed {
				rate = 0.7*float64(q.Rate) + 0.3*rate
			}
			q.Rate = int64(rate)
		}
	} else if used < q.DestUsed {
		q.Rate = 0
	}
	q.DestUsed, q.DestTotal, q.SampledAt = used, total, now
}

// vsCopiedNow is how much of a first copy is there. robocopy makes each file
// full size before it fills it, so the space in use runs ahead of the copy:
// 99% of a drive of a few large files after seconds (rule 705).
func vsCopiedNow(start, written, used int64) int64 {
	if written > 0 && start+written < used {
		return start + written
	}
	return used
}

// vsPlan is the old server and its drives, saved without a password.
type vsPlan struct {
	Native         *nativeReservation `json:"native,omitempty"`
	Paused         bool               `json:"paused,omitempty"`         // last confirmed pause of the bound replication job
	JobUnavailable bool               `json:"jobUnavailable,omitempty"` // cannot verify the bound job before a new pass
	Network        []liveNICPair      `json:"network,omitempty"`
	Watch          bool               `json:"watch,omitempty"` // quick NTFS batches between the regular copies
	// WatchOff is the person's explicit Off. Without it a bound job with a
	// schedule follows the journal automatically (vsWatchOn, rule 270).
	WatchOff bool   `json:"watchOff,omitempty"`
	Source   string `json:"source"`
	// Agent and Job tie the plan to the replication job of the same server:
	// its Cut over makes the last copy of these drives too (livecut).
	Agent string `json:"agent,omitempty"`
	Job   string `json:"job,omitempty"`
	// Shutdown shuts the old server down once every drive's last copy is
	// done; Restart restarts this computer into the copy at the end.
	Shutdown bool     `json:"shutdown,omitempty"`
	Restart  bool     `json:"restart,omitempty"`
	User     string   `json:"user,omitempty"`
	Pairs    []vsPair `json:"pairs"`
	Every    int      `json:"every"` // minutes between passes, 0 off
	// SystemMethod is how the old server's system drive comes over:
	// "files" (copied into a staging folder and swapped in at the restart)
	// or "vhdx" (a block copy that starts as a virtual disk). SystemWhy
	// says why; SystemSet is true when the person chose it.
	SystemMethod string    `json:"systemMethod,omitempty"`
	SystemWhy    string    `json:"systemWhy,omitempty"`
	SystemSet    bool      `json:"systemSet,omitempty"`
	SystemShort  bool      `json:"systemShort,omitempty"` // existing stage kept while more space is needed
	ReadAt       time.Time `json:"readAt,omitempty"`
	Updated      time.Time `json:"updated,omitempty"`
	// DNS is set for the cutover when the job changes DNS records.
	DNS bool `json:"-"`
}

// vsDest is a volume of this computer a drive can go to.
type vsDest struct {
	Path       string `json:"path"`
	Label      string `json:"label"`
	FileSystem string `json:"fileSystem"`
	UsedBytes  int64  `json:"usedBytes"`
	TotalBytes int64  `json:"totalBytes"`
	Why        string `json:"why,omitempty"` // why it cannot take a drive
	// HasFiles: the volume already holds files (rule 222), so it is never
	// chosen by itself and is taken only as a drive's restored copy.
	HasFiles bool `json:"hasFiles,omitempty"`
}

var vsLetterPattern = regexp.MustCompile(`^[D-Zd-z]$`)
var vsHostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]{0,252}$`)

// vsMinBytes is the smallest volume that holds a drive's data: what it uses,
// a twentieth more for change and 1 GB.
func vsMinBytes(used int64) int64 { return used + used/20 + vsGiB }

// vsSuggestBytes is the size to give a new disk: a quarter more than in use,
// at least 20 GB more, in whole GB.
func vsSuggestBytes(used int64) int64 {
	size := used + used/4
	if size < used+20*vsGiB {
		size = used + 20*vsGiB
	}
	return (size + vsGiB - 1) / vsGiB * vsGiB
}

// vsSuggest pairs each drive that has no volume with the smallest free
// volume that holds it, largest drives first, never a volume twice.
func vsSuggest(pairs []vsPair, dests []vsDest) []vsPair {
	out := append([]vsPair(nil), pairs...)
	taken := map[string]bool{}
	for _, p := range out {
		if p.Dest != "" {
			taken[strings.ToLower(p.Dest)] = true
		}
	}
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return out[order[i]].UsedBytes > out[order[j]].UsedBytes })
	free := append([]vsDest(nil), dests...)
	sort.SliceStable(free, func(i, j int) bool { return free[i].TotalBytes < free[j].TotalBytes })
	for _, i := range order {
		if out[i].Dest != "" || out[i].System || out[i].LeftOut {
			continue
		}
		for _, d := range free {
			if d.Why != "" || d.HasFiles || taken[strings.ToLower(d.Path)] || d.TotalBytes < vsMinBytes(out[i].UsedBytes) {
				continue
			}
			out[i].Dest = d.Path
			taken[strings.ToLower(d.Path)] = true
			break
		}
	}
	return out
}

// vsDestProblem says why a volume cannot take a drive, or "".
func vsDestProblem(p vsPair, d vsDest, taken map[string]string) string {
	if d.Why != "" {
		return d.Why
	}
	if other := taken[strings.ToLower(d.Path)]; other != "" && !strings.EqualFold(other, p.Letter) {
		return d.Path + " already takes " + other + ":."
	}
	if !strings.EqualFold(d.FileSystem, "NTFS") {
		return d.Path + " is " + d.FileSystem + ". Format it NTFS."
	}
	if d.TotalBytes < vsMinBytes(p.UsedBytes) {
		return d.Path + " holds " + vsGB(d.TotalBytes) + "; " + p.Letter + ": uses " + vsGB(p.UsedBytes) + ", so it needs at least " + vsGB(vsMinBytes(p.UsedBytes)) + "."
	}
	return ""
}

func vsGB(b int64) string {
	if b >= 1024*vsGiB {
		return strconv.FormatFloat(float64(b)/float64(1024*vsGiB), 'f', 2, 64) + " TB"
	}
	return strconv.FormatFloat(float64(b)/float64(vsGiB), 'f', 1, 64) + " GB"
}

func vsCheckEvery(m int) error {
	if m != 0 && (m < vsMinEvery || m > vsMaxEvery) {
		return errors.New("copy every 15 to 1440 minutes, or turn it off")
	}
	return nil
}

// vsRobocopyArgs copies one drive: mirror with data, attributes, times and
// permissions (never the owner or auditing records: a target outside the old
// server's domain refuses its domain owners, and every such file then failed
// with code 8, 2026-12-08), back-up semantics, folder dates; never the drive's system folders or page
// files. A live pass tries a locked file once (the final pass, with the old
// server's applications stopped, tries harder). Links are copied as links
// when this robocopy can (/SJ /SL), else junctions are skipped.
// vsIsOurRobocopy says a robocopy's command line copies exactly this
// drive pair (source share and destination volume as this application
// passes them), so a copy left from before a restart is told apart from
// any other robocopy on the computer.
func vsIsOurRobocopy(args []string, source, dest string) bool {
	if len(args) < 3 {
		return false
	}
	exe := strings.ToLower(args[0])
	if i := strings.LastIndexAny(exe, `\/`); i >= 0 {
		exe = exe[i+1:]
	}
	if exe != "robocopy.exe" && exe != "robocopy" {
		return false
	}
	trim := func(v string) string { return strings.TrimRight(strings.TrimSpace(v), `\`) }
	return strings.EqualFold(trim(args[1]), trim(source)) && strings.EqualFold(trim(args[2]), trim(dest))
}

// vsThreads is how many files a drive copies at once. Drives copy one after
// another, so a pass is the only copy to that server; 3.5.35's 1450 came
// from a copy left running from before a restart beside a new one, which
// is now ended first. A drive whose last pass still hit 1450 or 1130 copies
// vsSlowThreads at a time (rule 210).
const (
	vsThreads     = 16
	vsSlowThreads = 8
)

// vsThreadsFor is how many files this drive's next pass copies at once.
func vsThreadsFor(p vsPair) int {
	if p.Slow {
		return vsSlowThreads
	}
	return vsThreads
}

// vsArgsThreads reads robocopy's /MT:n from a command line (8 when /MT has
// no number, 1 when it is not there), so a copy left from an older version
// is told apart by how many files it copies at once.
func vsArgsThreads(args []string) int {
	for _, a := range args {
		u := strings.ToUpper(a)
		if u == "/MT" {
			return 8
		}
		if strings.HasPrefix(u, "/MT:") {
			if n, err := strconv.Atoi(u[4:]); err == nil && n > 0 {
				return n
			}
		}
	}
	return 1
}

// vsUpgradeLeftover: a copy of this drive left running from before a
// restart copies fewer files at once than this version would, so it is
// ended and copied again (only what is missing is sent).
func vsUpgradeLeftover(p vsPair, leftoverThreads int) bool {
	return leftoverThreads > 0 && leftoverThreads < vsThreadsFor(p) && p.Dest != "" && !p.FinalOK
}

// vsSystemExcludeDirs are source-rooted system-drive folders that must not be
// copied during a live C: file-copy migration: OS temporary/download caches
// regenerated by Windows, and tamper-protected security/EDR/backup runtime
// caches and diagnostic stores whose kernel minifilters block reads (error 5)
// even from a shadow copy and must never be cloned onto another server. Only
// applied when copying a system drive.
var vsSystemExcludeDirs = []string{
	`Windows\Temp`,
	`Windows\SystemTemp`,
	`Windows\CbsTemp`, // servicing work files, in use while Windows installs updates
	`Windows\SoftwareDistribution\Download`,
	`Windows\CSC`,
	`ProgramData\Sentinel`,
	`Program Files\SentinelOne`,
	`ProgramData\CrowdStrike`,
	`ProgramData\Sophos`,
	`ProgramData\CarbonBlack`,
	`ProgramData\Bitdefender`,
	`ProgramData\ESET`,
	`ProgramData\Malwarebytes`,
	`ProgramData\Symantec`,
	`ProgramData\Trend Micro`,
	`ProgramData\McAfee`,
	`ProgramData\Microsoft\Windows Defender\Scans`,
	`ProgramData\Microsoft\Windows Defender\Support`,
	`ProgramData\Microsoft\Windows Defender\Quarantine`,
	`ProgramData\Microsoft\Windows Defender\LocalCopy`,
	`ProgramData\Microsoft\Windows Defender Advanced Threat Protection\Cache`,
	`ProgramData\Microsoft\Windows Defender Advanced Threat Protection\DataCollection`,
	`ProgramData\Acronis\ArchivePersistentCache`,
	`ProgramData\Acronis\ActiveProtection`,
}

// vsSystemExcludeFiles are machine-local kernel/crash dump files skipped on
// system-drive file copies.
var vsSystemExcludeFiles = []string{
	"DumpStack.log",
	"DumpStack.log.tmp",
	"MEMORY.DMP",
}

// vsIsSystemExcludedPath reports whether a drive-relative path falls inside
// vsSystemExcludeDirs or matches vsSystemExcludeFiles. Call only for system drives.
func vsIsSystemExcludedPath(rel string) bool {
	clean := strings.Trim(strings.ReplaceAll(strings.TrimSpace(rel), "/", `\`), `\`)
	if clean == "" {
		return false
	}
	low := strings.ToLower(clean)
	for _, dir := range vsSystemExcludeDirs {
		d := strings.ToLower(dir)
		if low == d || strings.HasPrefix(low, d+`\`) {
			return true
		}
	}
	base := low
	if i := strings.LastIndex(base, `\`); i >= 0 {
		base = base[i+1:]
	}
	for _, file := range vsSystemExcludeFiles {
		if base == strings.ToLower(file) {
			return true
		}
	}
	return false
}

// vsFilterSystemSnapPaths drops system-drive excluded paths from a shadow-copy
// path list so previously saved excluded files are never retried after upgrade.
func vsFilterSystemSnapPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	var out []string
	for _, p := range paths {
		if !vsIsSystemExcludedPath(p) {
			out = append(out, p)
		}
	}
	return out
}

func vsRobocopyArgs(source, dest string, final, links bool, threads int) []string {
	return vsRobocopyArgsFor(source, dest, final, links, threads, false)
}

func vsRobocopyArgsFor(source, dest string, final, links bool, threads int, system bool) []string {
	if threads < 1 || threads > 64 {
		threads = 16
	}
	args := []string{source, dest, "/MIR", "/B", "/COPY:DATSOU", "/DCOPY:DAT"}
	if links {
		args = append(args, "/SJ", "/SL")
	} else {
		args = append(args, "/XJ")
	}
	if final {
		args = append(args, "/R:3", "/W:5")
	} else {
		args = append(args, "/R:1", "/W:1")
	}
	args = append(args, "/MT:"+strconv.Itoa(threads), "/XD", "System Volume Information", "$RECYCLE.BIN")
	if system {
		root := strings.TrimRight(strings.TrimSpace(source), `\`)
		for _, rel := range vsSystemExcludeDirs {
			if root != "" {
				args = append(args, root+`\`+rel)
			} else {
				args = append(args, rel)
			}
		}
	}
	args = append(args, "/XF", "pagefile.sys", "hiberfil.sys", "swapfile.sys")
	if system {
		args = append(args, vsSystemExcludeFiles...)
	}
	args = append(args, "/NP", "/NDL", "/NFL", "/BYTES")
	return args
}

// vsRobocopySummary is robocopy's closing table, read by position because
// its labels are localized: rows Dirs, Files, Bytes; columns Total, Copied,
// Skipped, Mismatch, Failed, Extras.
type vsRobocopySummary struct {
	Dirs, Files, Bytes [6]int64
	Found              bool
}

type vsPassListing struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

// A journal pass covers only changes. Only a full walk can tell the
// operator how many files were listed before the open-file phase.
func vsLiveListing(summary vsRobocopySummary, incremental bool) *vsPassListing {
	if incremental || !summary.Found || summary.Files[0] < 0 || summary.Bytes[0] < 0 {
		return nil
	}
	return &vsPassListing{Files: summary.Files[0], Bytes: summary.Bytes[0]}
}

var vsSummaryRow = regexp.MustCompile(`^\s*[^:\d][^:]*:\s+(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\s*$`)

func vsParseSummary(text string) vsRobocopySummary {
	var rows [][6]int64
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := vsSummaryRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var row [6]int64
		for i := 0; i < 6; i++ {
			row[i], _ = strconv.ParseInt(m[i+1], 10, 64)
		}
		rows = append(rows, row)
	}
	var s vsRobocopySummary
	if len(rows) >= 3 {
		r := rows[len(rows)-3:]
		s.Dirs, s.Files, s.Bytes, s.Found = r[0], r[1], r[2], true
	}
	return s
}

// vsErrorLine finds robocopy's per-file errors ("ERROR 32 (0x00000020) ...").
// The line after it is Windows' own words for the error.
var vsErrorLine = regexp.MustCompile(`ERROR\s+(\d+)\s+\(0x[0-9A-Fa-f]{8}\)\s+(.*)$`)

// vsErrorMeanings says in plain words what the common errors mean.
var vsErrorMeanings = map[string]string{
	"32":   "in use by a program on the old server; it is copied by the final copy, once that program is stopped",
	"33":   "part of it is locked by a program on the old server; it is copied by the final copy, once that program is stopped",
	"5":    "access denied: the account cannot read it",
	"1307": "Windows here refused the old owner",
	"1314": "this account lacks a right Windows needs to copy it",
	"2":    "it was deleted on the old server while copying",
	"3":    "its folder was removed on the old server while copying",
	"64":   "the network connection to the old server dropped",
	"53":   "the old server could not be reached",
	"59":   "the network connection to the old server dropped",
	"67":   "the old server could not be reached",
	"121":  "the old server did not answer in time",
	"1231": "the old server could not be reached",
	"1232": "the old server could not be reached",
	"1236": "the network connection to the old server dropped",
	"112":  "the drive it goes to is full",
	"1920": "Windows could not open it (often a file held by security or backup software)",
	"1450": "Windows ran short of system resources for a moment while copying it over the network; it is copied again by itself",
	"1130": "the old server ran short of memory for file sharing for a moment; it is copied again by itself",
}

// vsTransientCodes are errors that pass when the file is tried again with
// fewer files at once and unbuffered copying (robocopy /J): 1450 and 1130
// come from the network file system running short of memory while many
// large files copy at once (field, DEPOTMAINNEW D: and E:, 2026-12-08).
var vsTransientCodes = map[string]bool{"1450": true, "1130": true}

// vsVanishedCodes are files or folders removed on a live source between
// directory enumeration and file open (temp files, rotated logs).
var vsVanishedCodes = map[string]bool{"2": true, "3": true}

// vsHasTransient: robocopy reported at least one error that a slower,
// unbuffered pass usually gets past.
func vsHasTransient(text string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if m := vsErrorLine.FindStringSubmatch(line); m != nil && vsTransientCodes[m[1]] {
			return true
		}
	}
	return false
}

// vsRetryArgs is the pass that follows one with transient errors: the same
// copy (it sends only what is still missing) with 4 files at once and
// unbuffered copying, which avoids the memory shortage behind 1450.
func vsRetryArgs(source, dest string, final, links bool) []string {
	return vsRetryArgsFor(source, dest, final, links, false)
}

func vsRetryArgsFor(source, dest string, final, links, system bool) []string {
	return append(vsRobocopyArgsFor(source, dest, final, links, 4, system), "/J")
}

// vsFormatFailedFile renders one vsFailedFile into the human-readable line form.
func vsFormatFailedFile(d vsFailedFile) string {
	if d.Code == "" {
		if d.Reason == "" {
			return d.Path
		}
		return d.Path + ": " + d.Reason
	}
	return d.Path + ": " + d.Reason + " (error " + d.Code + ")"
}

// vsFailedFileDetails parses robocopy failures into structured path, reason, and error code entries.
func vsFailedFileDetails(text string, limit int) []vsFailedFile {
	var out []vsFailedFile
	seen := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	for i, line := range lines {
		m := vsErrorLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		what := strings.TrimSpace(m[2])
		for _, verb := range []string{"Copying File ", "Copying NTFS Security to Destination File ", "Copying NTFS Security to Destination Directory ", "Scanning Source Directory ", "Scanning Destination Directory ", "Creating Destination Directory ", "Changing File Attributes ", "Time-Stamping Destination File ", "Time-Stamping Destination Directory ", "Accessing Destination Directory ", "Deleting Extra File ", "Deleting Extra Directory "} {
			if strings.HasPrefix(what, verb) {
				what = strings.TrimSpace(strings.TrimPrefix(what, verb))
				break
			}
		}
		key := strings.ToLower(what) + "|" + m[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		why := vsErrorMeanings[m[1]]
		if why == "" && i+1 < len(lines) {
			why = strings.TrimSuffix(strings.TrimSpace(lines[i+1]), ".")
		}
		if why == "" {
			why = "error " + m[1]
		}
		out = append(out, vsFailedFile{Path: what, Reason: why, Code: m[1]})
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// vsWithoutRoot drops the old drive itself from a list of files that could
// not be copied: with no connection there is no file to name.
func vsWithoutRoot(details []vsFailedFile) []vsFailedFile {
	var out []vsFailedFile
	for _, d := range details {
		if !strings.HasPrefix(d.Path, "Accessing Source Directory ") {
			out = append(out, d)
		}
	}
	return out
}

// vsFailedFiles lists the files robocopy could not copy, each with why.
func vsFailedFiles(text string, limit int) []string {
	details := vsFailedFileDetails(text, limit)
	if len(details) == 0 {
		return nil
	}
	out := make([]string, len(details))
	for i, d := range details {
		out[i] = vsFormatFailedFile(d)
	}
	return out
}

// vsIsLiveRetryableCode returns true for error codes expected during a live
// copy of a running Windows server (in-use locks, transient memory limits,
// or files deleted mid-pass).
func vsIsLiveRetryableCode(code string) bool {
	return code == "32" || code == "33" || vsTransientCodes[code] || vsVanishedCodes[code]
}

// vsFirstBlockingFailure returns the first non-in-use/non-transient failure so
// a failed drive surfaces what actually blocked it instead of an error 32 file.
func vsFirstBlockingFailure(details []vsFailedFile) (vsFailedFile, bool) {
	if len(details) == 0 {
		return vsFailedFile{}, false
	}
	for _, d := range details {
		if !vsIsLiveRetryableCode(d.Code) {
			return d, true
		}
	}
	return details[0], true
}

// vsIsRootShareAccessDenied reports whether Robocopy failed with ERROR 5 at
// the root source administrative share itself (0 files scanned) so callers do
// not run a secondary shadow-copy step whose error masks the share denial.
func vsIsRootShareAccessDenied(failedDetails []vsFailedFile, source string, summary vsRobocopySummary) bool {
	if summary.Files[0] != 0 {
		return false
	}
	wantRoot := strings.TrimSuffix(strings.TrimSpace(source), `\`)
	if wantRoot == "" {
		return false
	}
	for _, d := range failedDetails {
		if d.Code != "5" {
			continue
		}
		cleaned := strings.TrimSpace(d.Path)
		for _, prefix := range []string{"Accessing Source Directory ", "Scanning Source Directory "} {
			if len(cleaned) >= len(prefix) && strings.EqualFold(cleaned[:len(prefix)], prefix) {
				cleaned = strings.TrimSpace(cleaned[len(prefix):])
				break
			}
		}
		cleaned = strings.TrimSuffix(cleaned, `\`)
		if strings.EqualFold(cleaned, wantRoot) {
			return true
		}
	}
	return false
}

// vsFilterResolvedFailures removes files that the shadow copy subsequently
// copied or confirmed gone from the robocopy failure list and count.
func vsFilterResolvedFailures(source string, details []vsFailedFile, snap vsSnapResult, rawFailed int64) ([]vsFailedFile, int64) {
	if len(snap.Copied) == 0 && len(snap.Gone) == 0 {
		return details, rawFailed
	}
	resolved := map[string]bool{}
	for _, rel := range snap.Copied {
		resolved[strings.ToLower(strings.TrimLeft(rel, `\/`))] = true
	}
	for _, rel := range snap.Gone {
		resolved[strings.ToLower(strings.TrimLeft(rel, `\/`))] = true
	}
	root := strings.ToLower(strings.TrimRight(source, `\`)) + `\`
	remaining := make([]vsFailedFile, 0, len(details))
	dropped := int64(0)
	for _, d := range details {
		low := strings.ToLower(strings.TrimSpace(d.Path))
		if strings.HasPrefix(low, root) {
			rel := strings.TrimLeft(low[len(root):], `\/`)
			if resolved[rel] {
				dropped++
				continue
			}
		}
		remaining = append(remaining, d)
	}
	// Total resolved may exceed dropped when details were capped (e.g. 100 of 250).
	totalResolved := int64(len(resolved))
	if dropped > totalResolved {
		totalResolved = dropped
	}
	count := rawFailed - totalResolved
	if count < int64(len(remaining)) {
		count = int64(len(remaining))
	}
	return remaining, count
}

// vsOnlyRootFailed: every error robocopy reported is on the destination's
// top folder itself (setting the old drive root's owner or permissions,
// which Windows can refuse for a mounted volume's root, error 1307 on a
// workgroup computer) and no file failed. Everything inside was copied.
func vsOnlyRootFailed(text, dest string, s vsRobocopySummary) bool {
	if !s.Found || s.Files[4] != 0 {
		return false
	}
	root := strings.ToLower(strings.TrimRight(dest, `\`))
	seen := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := vsErrorLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen = true
		msg := strings.ToLower(strings.TrimRight(strings.TrimSpace(m[2]), `\`))
		if !strings.HasSuffix(msg, " "+root) {
			return false
		}
	}
	return seen
}

// vsOnlyInUse: every file robocopy could not copy was held open by a program
// on the old server (errors 32 and 33), vanished on a live source mid-copy
// (errors 2 and 3), or failed for a moment for lack of system resources even
// after the slower retry (vsTransientCodes), which the next pass tries again.
// During live copies that is expected: the shadow copy or final copy takes them.
func vsOnlyInUse(text string) bool {
	seen := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := vsErrorLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if !vsIsLiveRetryableCode(m[1]) {
			return false
		}
		seen = true
	}
	return seen
}

// vsOnlyVanished reports whether every robocopy error in text was a file or
// folder removed on the live source during copy (errors 2 and 3).
func vsOnlyVanished(text string) bool {
	seen := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := vsErrorLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if !vsVanishedCodes[m[1]] {
			return false
		}
		seen = true
	}
	return seen
}

func vsResolvedSet(snap vsSnapResult) map[string]bool {
	resolved := map[string]bool{}
	for _, rel := range snap.Copied {
		resolved[strings.ToLower(strings.TrimLeft(rel, `\/`))] = true
	}
	for _, rel := range snap.Gone {
		resolved[strings.ToLower(strings.TrimLeft(rel, `\/`))] = true
	}
	return resolved
}

func vsLineResolved(rest, root string, resolved map[string]bool) bool {
	what := strings.TrimSpace(rest)
	if !strings.HasPrefix(what, "Copying File ") {
		return false
	}
	what = strings.TrimSpace(strings.TrimPrefix(what, "Copying File "))
	if !strings.HasPrefix(strings.ToLower(what), root) {
		return false
	}
	rel, err := replSnapRelPath(what[len(root):])
	if err != nil {
		return false
	}
	return resolved[strings.ToLower(rel)]
}

// vsOnlyResolvedOrVanished reports whether every robocopy error in text was
// either copied/confirmed gone by the shadow copy (including error 5 files
// read as LocalSystem) or vanished mid-copy (errors 2 and 3), with no
// shadow-copy failures remaining.
func vsOnlyResolvedOrVanished(text, source string, snap vsSnapResult) bool {
	if snap.Err != nil || len(snap.Failed) > 0 {
		return false
	}
	resolved := vsResolvedSet(snap)
	root := strings.ToLower(strings.TrimRight(source, `\`)) + `\`
	seen := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := vsErrorLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen = true
		if vsVanishedCodes[m[1]] {
			continue
		}
		if !vsLineResolved(m[2], root, resolved) {
			return false
		}
	}
	return seen
}

// vsOnlyRemainingInUse reports whether every unresolved robocopy error in text
// (after excluding files copied or confirmed gone by the shadow copy) is a
// live-retryable code (32/33/1450/1130/2/3).
func vsOnlyRemainingInUse(text, source string, snap vsSnapResult) bool {
	resolved := vsResolvedSet(snap)
	root := strings.ToLower(strings.TrimRight(source, `\`)) + `\`
	seen := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := vsErrorLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen = true
		if snap.Err == nil && vsLineResolved(m[2], root, resolved) {
			continue
		}
		if !vsIsLiveRetryableCode(m[1]) {
			return false
		}
	}
	return seen
}

// vsSnapFailedOnlyAccessDenied reports whether every shadow-copy failure in
// snap.Failed corresponds to an error-5 file whose shadow-copy read was also
// refused with access denied (kernel/tamper protection).
func vsSnapFailedOnlyAccessDenied(details []vsFailedFile, snap vsSnapResult) bool {
	if snap.Err != nil || len(snap.Failed) == 0 {
		return false
	}
	codeByRel := map[string]string{}
	for _, d := range details {
		low := strings.ToLower(strings.TrimSpace(d.Path))
		if idx := strings.Index(low, `$\`); idx >= 0 {
			rel := strings.TrimLeft(low[idx+2:], `\/`)
			codeByRel[rel] = d.Code
		} else if len(low) >= 3 && low[1] == ':' && (low[2] == '\\' || low[2] == '/') {
			rel := strings.TrimLeft(low[3:], `\/`)
			codeByRel[rel] = d.Code
		}
	}
	for _, entry := range snap.Failed {
		sep := strings.Index(entry, ": ")
		if sep <= 0 {
			return false
		}
		rel := strings.ToLower(strings.TrimLeft(strings.TrimSpace(entry[:sep]), `\/`))
		why := strings.ToLower(entry[sep+2:])
		if codeByRel[rel] != "5" {
			return false
		}
		if !strings.Contains(why, "access is denied") && !strings.Contains(why, "access denied") && !strings.Contains(why, "permission denied") {
			return false
		}
	}
	return true
}

// vsFailureErrorMessage builds a plain-English error for a failed robocopy pass
// based on the remaining unresolved failures, never claiming access-denied
// files will be copied automatically once applications stop.
func vsFailureErrorMessage(code int, failed int64, details []vsFailedFile, final, snapTried bool, snapWhy string, snap vsSnapResult) string {
	msg := "Some files were not copied (robocopy code " + strconv.Itoa(code) + ")."
	if blk, ok := vsFirstBlockingFailure(details); ok {
		msg = strconv.FormatInt(vsMax64(failed, int64(len(details))), 10) + " file(s) not copied, for example " + vsFormatFailedFile(blk) + "."
	}
	hasInUse, hasAccessDenied, otherCount := false, false, 0
	for _, d := range details {
		switch d.Code {
		case "32", "33":
			hasInUse = true
		case "5":
			hasAccessDenied = true
		default:
			if !vsVanishedCodes[d.Code] && !vsTransientCodes[d.Code] {
				otherCount++
			}
		}
	}
	snapDenied := snapTried && snap.Err == nil && len(snap.Failed) > 0
	switch {
	case hasAccessDenied && !hasInUse && otherCount == 0:
		if snapDenied {
			if final {
				return msg + " Windows also denied access from the shadow copy on the old server; check permissions or security software protecting these files, then run the final copy again."
			}
			return msg + " Windows also denied access from the shadow copy on the old server; check permissions or security software protecting these files."
		}
		if snapWhy != "" {
			if final {
				return msg + " The shadow copy on the old server could not be used (" + strings.TrimSuffix(snapWhy, ".") + "). Check permissions or the agent on the old server, then run the final copy again."
			}
			return msg + " The shadow copy on the old server could not be used (" + strings.TrimSuffix(snapWhy, ".") + "). Check permissions or the agent on the old server."
		}
		if final {
			return msg + " Check permissions or security software protecting these files on the old server, then run the final copy again."
		}
		return msg + " Check permissions or security software protecting these files on the old server."
	case hasAccessDenied && hasInUse:
		if final {
			return msg + " Check permissions or security software for access-denied files, stop whatever still uses open files on the old server, and run the final copy again."
		}
		if snapDenied {
			return msg + " Windows also denied access from the shadow copy on the old server; check permissions or security software protecting those files. Files in use are copied by the final copy, once the old server's applications are stopped."
		}
		return msg + " Check permissions or security software protecting access-denied files. Files in use are copied by the final copy, once the old server's applications are stopped."
	case hasInUse:
		if final {
			return msg + " Stop whatever still uses them on the old server and run the final copy again."
		}
		return msg + " Files in use are copied by the final copy, once the old server's applications are stopped."
	default:
		if final {
			return msg + " Fix the cause of the error on the old server and run the final copy again."
		}
		return msg + " Fix the cause of the error and copy again; only what is missing is sent."
	}
}

type vsPassInput struct {
	Letter        string
	Source        string
	Dest          string
	Final         bool
	Code          int
	RunErr        error
	Canceled      bool
	Full          bool
	FullNote      string
	Judged        string
	Summary       vsRobocopySummary
	InUse         []string
	SnapTried     bool
	SnapWhy       string
	Snap          vsSnapResult
	LinksNeed     bool
	LinksOK       bool
	LinksErr      string
	FailedDetails []vsFailedFile
	RawFailed     int64
}

type vsPassResult struct {
	State         string
	Error         string
	Note          string
	Failed        int64
	FailedDetails []vsFailedFile
	SnapError     string
	Full          bool
	SnapMissed    bool
}

// vsJudgePass turns a drive pass's robocopy and shadow-copy results into the
// final pair status, error/note text, and remaining failure list.
func vsJudgePass(in vsPassInput) vsPassResult {
	covered := in.SnapTried && vsSnapCovered(in.InUse, in.Snap)
	allResolved := in.SnapTried && vsOnlyResolvedOrVanished(in.Judged, in.Source, in.Snap)
	onlyVanished := vsOnlyVanished(in.Judged)
	snapErr := ""
	if in.SnapWhy != "" {
		snapErr = in.SnapWhy
	} else if in.SnapTried && in.Snap.Err == nil && len(in.Snap.Failed) > 0 {
		snapErr = in.Snap.Failed[0]
	} else if in.LinksNeed && !in.LinksOK && in.LinksErr != "" {
		snapErr = in.LinksErr
	}
	onlySnapDenied := vsSnapFailedOnlyAccessDenied(in.FailedDetails, in.Snap)
	missed := false
	if !in.Canceled {
		if in.LinksNeed && !in.LinksOK {
			missed = true
		} else if len(in.InUse) > 0 && !covered && (!in.SnapTried || in.Snap.Err != nil || (len(in.Snap.Failed) > 0 && !onlySnapDenied)) {
			missed = true
		} else if in.SnapTried && (in.Snap.Err != nil || (len(in.Snap.Failed) > 0 && !onlySnapDenied)) {
			missed = true
		}
	}
	res := vsPassResult{
		Failed:        in.RawFailed,
		FailedDetails: in.FailedDetails,
		SnapError:     snapErr,
		SnapMissed:    missed,
	}
	switch {
	case in.Full:
		res.State, res.Error, res.Failed, res.FailedDetails, res.SnapError, res.Full, res.SnapMissed = "waiting", "", 0, nil, "", true, false
		res.Note = in.FullNote
	case in.Canceled:
		res.State, res.Error = "failed", "Stopped. Copy again: only what is missing is sent."
	case errors.Is(in.RunErr, errVSSilent):
		res.State, res.Error = "failed", errVSSilent.Error()+"."
	case in.RunErr != nil && in.Code < 0:
		res.State, res.Error = "failed", "Robocopy did not run: "+in.RunErr.Error()
	case !vsPassOK(in.Code) && vsOnlyRootFailed(in.Judged, in.Dest, in.Summary):
		res.State, res.Error, res.Failed, res.FailedDetails, res.SnapError, res.SnapMissed = "done", "", 0, nil, "", false
		res.Note = vsRootNote
	case !vsPassOK(in.Code) && covered && allResolved:
		res.State, res.Error, res.Failed, res.FailedDetails, res.SnapError, res.SnapMissed = "done", "", 0, nil, "", false
		res.Note = vsSnapNote(in.Snap)
	case !vsPassOK(in.Code) && onlyVanished && (!in.SnapTried || (in.Snap.Err == nil && len(in.Snap.Failed) == 0)):
		res.State, res.Error, res.Failed, res.FailedDetails, res.SnapError, res.SnapMissed = "done", "", 0, nil, "", false
		if in.SnapTried && len(in.Snap.Copied) > 0 {
			res.Note = vsSnapNote(in.Snap)
		} else {
			n := vsMax64(in.RawFailed, int64(len(in.FailedDetails)))
			if n < 1 {
				n = 1
			}
			res.Note = fmt.Sprintf("Copied. %d temporary file(s) were removed on the old server while copying.", n)
		}
	case vsPassOK(in.Code) && in.SnapTried && in.Snap.Err != nil:
		res.State = "failed"
		res.Error = fmt.Sprintf("The shadow copy on the old server could not be used: %s.", strings.TrimSuffix(in.Snap.Err.Error(), "."))
	case vsPassOK(in.Code) && in.SnapTried && in.Snap.Err == nil && len(in.Snap.Failed) > 0:
		res.State = "failed"
		res.Failed = vsMax64(in.RawFailed, int64(len(in.Snap.Failed)))
		res.Error = fmt.Sprintf("%d file(s) could not be copied from the shadow copy, for example %s.", len(in.Snap.Failed), in.Snap.Failed[0])
	case !vsPassOK(in.Code) && !in.Final && vsOnlyRemainingInUse(in.Judged, in.Source, in.Snap):
		if len(in.Snap.Failed) > 0 {
			res.Failed = vsMax64(res.Failed, int64(len(in.Snap.Failed)))
		}
		if in.SnapWhy != "" || in.Snap.Err != nil || len(in.Snap.Failed) > 0 {
			res.State = "failed"
			res.Error = vsSnapMissNote(res.Failed, in.InUse, in.SnapTried, in.SnapWhy, in.Snap, vsHasTransient(in.Judged))
		} else {
			res.State, res.Error = "done", ""
			res.Note = vsSnapMissNote(res.Failed, in.InUse, in.SnapTried, in.SnapWhy, in.Snap, vsHasTransient(in.Judged))
		}
	case !vsPassOK(in.Code):
		res.State = "failed"
		// Robocopy's own total can miss a file it names; the page shows
		// one number everywhere.
		if _, ok := vsFirstBlockingFailure(res.FailedDetails); ok {
			res.Failed = vsMax64(res.Failed, int64(len(res.FailedDetails)))
		}
		res.Error = vsFailureErrorMessage(in.Code, res.Failed, res.FailedDetails, in.Final, in.SnapTried, in.SnapWhy, in.Snap)
	default:
		res.State, res.Error, res.Failed, res.FailedDetails, res.SnapError = "done", "", 0, nil, ""
		if len(in.Snap.Copied) > 0 {
			res.Note = vsSnapNote(in.Snap)
		}
	}
	if in.LinksNeed && !in.LinksOK && !in.Canceled {
		res.SnapMissed = true
		if res.State == "done" {
			res.State = "failed"
			res.Error = fmt.Sprintf("Windows links on %s could not be copied from the shadow copy: %s.", in.Letter+":", strings.TrimSuffix(in.LinksErr, "."))
		}
	}
	return res
}

// vsSnapVerifiedBytes returns the total verified size of files copied from a
// shadow copy, preferring TotalBytes and falling back to Bytes when only
// Bytes was supplied.
func vsSnapVerifiedBytes(snap vsSnapResult) int64 {
	if snap.TotalBytes > 0 {
		return snap.TotalBytes
	}
	if len(snap.Copied) > 0 && snap.Bytes > 0 {
		return snap.Bytes
	}
	return 0
}

// vsApplyPassCounts updates a drive pair's copyable totals, skipped counts,
// shadow-copy verified bytes, and verified synced counts from a completed pass.
// When robocopy did not emit a closing summary (for example, stopped mid-pass),
// the previous pass's verified counts are preserved.
func vsApplyPassCounts(q *vsPair, summary vsRobocopySummary, snap vsSnapResult, outcome vsPassResult) {
	if q == nil || !summary.Found {
		return
	}
	q.Files = summary.Files[0]
	q.Dirs = summary.Dirs[0]
	q.Copied = summary.Files[1]
	q.Bytes = summary.Bytes[1]
	q.SourceBytes = summary.Bytes[0]
	q.SkippedFiles = summary.Files[2]
	q.SkippedBytes = summary.Bytes[2]
	snapBytes := vsSnapVerifiedBytes(snap)
	q.SnapBytes = snapBytes
	clean := outcome.State == "done" && outcome.Failed == 0 && !outcome.SnapMissed && !outcome.Full
	if clean {
		q.SyncedFiles = summary.Files[0]
		q.SyncedBytes = summary.Bytes[0]
		return
	}
	syncedFiles := summary.Files[1] + summary.Files[2] + int64(len(snap.Copied))
	if syncedFiles < 0 {
		syncedFiles = 0
	}
	if syncedFiles > summary.Files[0] {
		syncedFiles = summary.Files[0]
	}
	if outcome.Failed > 0 {
		maxFiles := summary.Files[0] - outcome.Failed
		if maxFiles < 0 {
			maxFiles = 0
		}
		if syncedFiles > maxFiles {
			syncedFiles = maxFiles
		}
	}
	syncedBytes := summary.Bytes[1] + summary.Bytes[2] + snapBytes
	if syncedBytes < 0 {
		syncedBytes = 0
	}
	if syncedBytes > summary.Bytes[0] {
		syncedBytes = summary.Bytes[0]
	}
	q.SyncedFiles = syncedFiles
	q.SyncedBytes = syncedBytes
}

// vsResetPairProgress clears a drive pair's copy history and verified counts
// when its destination volume changes or is newly created.
func vsResetPairProgress(q *vsPair, dest string) {
	if q == nil {
		return
	}
	q.Dest = dest
	q.LeftOut = false
	q.StageID, q.StagePending = "", false
	q.Receipt = nil
	q.Journal = vsCursor{}
	q.FinalFrom, q.FinalRun, q.WholeAt, q.Recompare, q.NoJournal, q.JournalShort, q.TouchedFor = vsCursor{}, nil, time.Time{}, false, "", 0, time.Time{}
	q.SecSweep, q.NoAudit, q.Half = nil, false, nil
	q.WatchStatus = nil
	q.DestUsed, q.DestTotal, q.Rate = 0, 0, 0
	q.State, q.Step, q.FinalOK, q.RootACL, q.Error, q.Note = "", "", false, false, "", ""
	q.RetryAt, q.Reconnects = time.Time{}, 0
	q.LastPass, q.LastOK, q.FinalAt, q.LastFinal, q.SnapAt = time.Time{}, time.Time{}, time.Time{}, false, time.Time{}
	q.FinalBegan = time.Time{}
	q.StartedAt, q.SampledAt, q.Resume, q.Full, q.Slow = time.Time{}, time.Time{}, false, false, false
	q.PassBytes = nil
	q.Files, q.Copied, q.Bytes = 0, 0, 0
	q.SourceBytes, q.SyncedFiles, q.SyncedBytes, q.SkippedFiles, q.SkippedBytes, q.SnapBytes = 0, 0, 0, 0, 0, 0
	q.Measured, q.MeasuredAt = 0, time.Time{}
	q.Failed, q.FailedFiles, q.FailedDetails, q.SnapError = 0, nil, nil, ""
	q.SnapMissed, q.SnapMissDown, q.SnapMissAgent, q.SnapFiles, q.SnapNow = false, false, "", nil, nil
	q.Restored, q.Compare = false, nil
	q.LastDurationSeconds = 0
}

// vsNormalizeLoadedPlan upgrades loaded pair state from older versions:
// backfills LastOK only for pairs that already completed cleanly, and marks
// passes interrupted by a restart as waiting to resume.
func vsNormalizeLoadedPlan(plan *vsPlan) {
	if plan == nil {
		return
	}
	for i := range plan.Pairs {
		p := &plan.Pairs[i]
		if p.LastOK.IsZero() {
			if p.FinalOK && !p.FinalAt.IsZero() {
				p.LastOK = p.FinalAt
			} else if p.State == "done" && p.Failed == 0 && !p.SnapMissed && !p.Full && !p.LastPass.IsZero() {
				p.LastOK = p.LastPass
			}
		}
		if p.State == "running" {
			vsHalfInterrupted(p, p.StartedAt)
			p.State, p.Error = "waiting", ""
			p.SnapNow = nil
			if plan.Paused {
				p.Rate = 0
			}
			p.Note, p.Resume = vsInterruptedNote, true
		}
		if s := p.WatchStatus; s != nil && s.Mode == "copying" {
			// The old journal cursor is still authoritative. Replay this
			// batch (or reconcile at the next pass if the journal expired).
			s.Mode, s.Detail = "pending", "The last quick copy was interrupted. Checking again."
			vsHalfInterrupted(p, s.CheckedAt)
		}
	}
}

// vsInUseNote explains a live pass whose only failures were files in use.
func vsInUseNote(n int64, transient bool) string {
	if transient {
		return fmt.Sprintf("Copied, except %d file(s) Windows could not copy for a moment (in use, or short of system resources). The next copy tries them again, and the final copy at Cut over takes any left.", n)
	}
	return fmt.Sprintf("Copied, except %d file(s) a program on the old server holds open (often SQL Server databases). The final copy at Cut over takes them once the old server's applications are stopped: list those services in the job.", n)
}

// vsRootNote explains a pass whose only failure was the top folder.
const vsRootNote = "Copied. Windows kept this computer's owner on the drive's top folder (it refused the old one); every file and folder inside has its own permissions."

// vsInterruptedNote says a copy the application stopped (an update or a
// restart) starts again by itself.
const vsInterruptedNote = "The application stopped during the last copy, so it starts again by itself; only what is missing is sent."

// vsPasswordNote replaces vsInterruptedNote while the copy cannot start
// again by itself: the old server's account was typed and its password,
// kept only in memory, went when the application restarted.
func vsPasswordNote(user string) string {
	return "Waiting for the password of " + user + ": the application restarted and keeps it only in memory. Choose Sync now and type it; with Remember sign-ins on in Help > Settings it is kept for next time."
}

// vsRememberKey is the drive copies' key in the remembered sign-ins.
func vsRememberKey(host string) string { return "volsync:" + strings.ToLower(strings.TrimSpace(host)) }

// vsDue: a drive whose last copy was interrupted copies again at once; others
// when their schedule says so.
// vsSyncJobMismatch refuses a job's Sync now (rule 336) when this computer's
// drive plan is not that job's: the request named a job, and the plan is
// missing, bound to no job, or bound to another. A request that names no
// job (this computer's own Data drives page) is not checked here.
func vsSyncJobMismatch(plan *vsPlan, agent, job string) *userMsg {
	job, agent = strings.TrimSpace(job), strings.TrimSpace(agent)
	if job == "" {
		return nil
	}
	if plan != nil && plan.Job == job && (agent == "" || plan.Agent == agent) {
		return nil
	}
	return &userMsg{
		Say: "This computer's drive copies do not belong to this job, so nothing was copied.",
		Do:  "Open the job again and choose Sync now; its drives are copied on its target server.",
	}
}

// vsServiceReadNeedsAccount is the refusal of a drive read on a Target
// Service with no account (rule 336): it runs as Local System, so the old
// server would see this computer's account and refuse its admin shares.
func vsServiceReadNeedsAccount(host string) *userMsg {
	return &userMsg{
		Say: "The target server reads " + host + "'s drives itself, as its Local System account, which " + host + " does not let in.",
		Do:  "Choose Read as: A different account, and type an administrator of " + host + ". The drive copies use the same account.",
	}
}

// vsFirstPassDue: a drive of a saved job that has never been copied is due
// at once (rule 336), whatever Full check every says. Live quick copies only
// follow a drive after a pass, and Full check every can be off, so without
// this the first copy waited for a Sync now nobody was told to press. A plan
// bound to no job (one left by reading drives) never starts by itself.
func vsFirstPassDue(plan *vsPlan, p vsPair, now time.Time) bool {
	if plan == nil || plan.Job == "" || plan.Paused || plan.JobUnavailable || plan.Native != nil {
		return false
	}
	if p.Dest == "" || p.FinalOK || p.LastFinal || p.State != "" || !p.LastPass.IsZero() {
		return false
	}
	return !vsStillFilling(p, now)
}

func vsDue(p vsPair, every int, now time.Time) bool {
	if p.Dest == "" || p.FinalOK {
		return false
	}
	// A copy left running when the application restarted still fills the
	// volume: wait for it rather than start a second one beside it.
	if vsStillFilling(p, now) || vsRetryHeld(p, now) {
		return false
	}
	if p.Resume && !p.Full { // a full drive waits for room: vsRoomDue
		return true
	}
	return every > 0 && now.Sub(p.LastPass) >= time.Duration(every)*time.Minute
}

// vsCopiesEnded says a drive had its last copy, after which nothing copies it
// by itself: the new server may be live on it. Only a cutover, a rollback or
// a person's Start drive copies ends that (rule 377).
func vsCopiesEnded(plan *vsPlan) bool {
	if plan == nil || plan.Native != nil {
		return false
	}
	for _, p := range plan.Pairs {
		if p.Dest != "" && p.State != "running" && (p.FinalOK || p.LastFinal && plan.Every == 0) {
			return true
		}
	}
	return false
}

// vsSnapRetryDue: a drive whose files in use were left out is copied
// again once its agent answers: at once when the agent did not answer at
// the miss (it was paired again), else after vsSnapRetryEvery.
func vsSnapRetryDue(p vsPair, answers bool, now time.Time) bool {
	if !p.SnapMissed || !answers || p.Dest == "" || p.FinalOK || p.State == "running" {
		return false
	}
	return p.SnapMissDown || now.Sub(p.LastPass) >= vsSnapRetryEvery
}

// vsSnapMissUpdated says whether the agent was updated since the pass that left
// files in use out began, so the same pass works now.
func vsSnapMissUpdated(p vsPair, version string) bool {
	return p.SnapMissed && p.SnapMissAgent != "" && version != "" && version != p.SnapMissAgent
}

const vsSnapRetryEvery = 10 * time.Minute

// vsStillFilling says the destination grew at more than 1 MB a second at
// its last sample, taken in the last two minutes.
func vsStillFilling(p vsPair, now time.Time) bool {
	return p.State != "running" && p.Rate > 1<<20 && !p.SampledAt.IsZero() && now.Sub(p.SampledAt) < 2*time.Minute
}

// vsPassOK: robocopy codes 0 to 7 mean done (8 and above: some failed).
func vsPassOK(code int) bool { return code >= 0 && code < 8 }

// vsReadyForPrepare says why the drives are not ready for the switch, or "".
func vsReadyForPrepare(plan *vsPlan) string {
	if plan != nil && plan.Native != nil {
		return nativeHeld
	}
	if plan == nil {
		return ""
	}
	var missing []string
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		if p.State == "running" {
			return p.Letter + ": is being copied now. Wait for it to finish."
		}
		if !p.FinalOK {
			missing = append(missing, p.Letter+":")
		}
	}
	if len(missing) > 0 {
		return "Run the final copy of " + strings.Join(missing, ", ") + " after the old server's applications are stopped."
	}
	return ""
}

// vsDriveLetters is what Prepare gives the copy: each old letter and the
// volume of this computer that takes it.
func vsDriveLetters(plan *vsPlan) []map[string]string {
	var out []map[string]string
	if plan == nil {
		return out
	}
	for _, p := range plan.Pairs {
		if p.Dest != "" && !p.System && vsLetterPattern.MatchString(p.Letter) {
			out = append(out, map[string]string{"letter": strings.ToUpper(p.Letter), "path": p.Dest})
		}
	}
	return out
}

func vsMax64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// The system drive as files (rule 215).

// vsStageFolderName is the folder on this computer's system drive that
// holds the old server's system drive until the restart swaps it in.
const vsStageFolderName = "Moved server"

// vsStageRoot is the staging root on a system drive ("C:").
func vsStageRoot(systemDrive string) string {
	return strings.TrimRight(systemDrive, `\`) + `\` + vsStageFolderName
}

// vsStagePath is where the old server's drive letter is staged.
func vsStagePath(systemDrive, letter string) string {
	return vsStageRoot(systemDrive) + `\` + strings.ToUpper(letter) + `\`
}

// vsSystemFacts is what choosing the system drive's method needs.
type vsSystemFacts struct {
	Used      int64 // the old system drive's data in use
	Shadow    int64 // VSS storage physically allocated on that source volume
	Listed    int64 // last file listing, already net of excluded paths
	Staged    int64 // verified or measured files still on this target
	Total     int64 // capacity of the target's system volume
	Free      int64 // free space on this computer's system drive
	WinRE     bool  // a recovery image this computer can start for the swap
	BitLocker bool  // this computer's system drive is encrypted
	FromVHD   bool  // this computer already runs from a virtual disk
	Block     string
	// Reclaim is what the job's own virtual disk copy of the system drive
	// holds on this computer's system drive: copying the files instead
	// makes it unneeded, so it is removed once the job is saved with files.
	Reclaim int64
	// Explicit is true when the person chose files, so the copy may go.
	Explicit bool
}

// vsSystemNeed is the room the staged system drive needs: its data, a
// hundredth for changes while it stages (at least 1 GB; the space guard
// pauses copies before the drive fills) and the swap reserve.
func vsSystemNeed(used int64) int64 {
	grow := used / 100
	if grow < vsGiB {
		grow = vsGiB
	}
	if used > (1<<63-1)-grow-vsSwapReserve {
		return 1<<63 - 1
	}
	return used + grow + vsSwapReserve
}

// vsSwapReserve is room left on the system drive beyond the staged copy:
// the swap image, its boot files and this computer's own Windows while
// both are on the drive.
const vsSwapReserve = 4 * vsGiB

// The file listing can be older than the volume reading. Allow for growth
// since that pass, and never deduct shadow storage from a file listing.
// Reusable files reduce the data left to write, never the safety margins.
func (f vsSystemFacts) space() (need int64, detail string) {
	data := f.Used
	if f.Shadow > 0 && f.Shadow < data {
		data -= f.Shadow
		detail = vsGB(f.Shadow) + " of source shadow storage excluded. "
	}
	if f.Listed > data {
		data = f.Listed
	}
	staged := f.Staged
	if staged > data {
		staged = data
	}
	if staged < 0 {
		staged = 0
	}
	if staged > 0 {
		detail += vsGB(staged) + " already staged. "
	}
	return vsSystemNeed(data) - staged, detail
}

// vsChooseSystemMethod picks how the system drive comes over: as files
// whenever this computer can swap them in, because the target then needs
// only the data in use and the moved server runs from a real volume; as a
// virtual disk otherwise, with the reason.
func vsChooseSystemMethod(f vsSystemFacts) (string, string) {
	if f.Free < 0 || f.Used < 0 || f.Listed < 0 {
		return "vhdx", "Read the Windows drives again to check their sizes."
	}
	need, detail := f.space()
	free := f.Free
	if f.Explicit && f.Reclaim > 0 && f.Reclaim <= (1<<63-1)-free {
		free += f.Reclaim
	}
	switch {
	case f.Block != "":
		return "vhdx", f.Block
	case f.FromVHD:
		return "vhdx", "This computer already starts from a virtual disk, so its system drive cannot take the files."
	case f.BitLocker:
		return "vhdx", "This computer's system drive uses BitLocker, so the files cannot be swapped in at the restart."
	case !f.WinRE:
		return "vhdx", "This computer has no Windows Recovery image to start for the swap."
	case free < need && !f.Explicit && f.Reclaim >= need-free:
		return "vhdx", detail + fmt.Sprintf("This computer's Windows drive has %s free and needs %s including reserve. Choose \"Its files\" for the Windows drive to remove the %s virtual disk copy and use that space.", vsGB(f.Free), vsGB(need), vsGB(f.Reclaim))
	case free < need:
		return "vhdx", detail + fmt.Sprintf("The Windows drive needs %s including reserve and has %s available. Free up another %s.", vsGB(need), vsGB(free), vsGB(need-free))
	}
	if f.Explicit && f.Free < need {
		return "files", detail + fmt.Sprintf("The Windows drive needs %s including reserve and will have %s free after removing the %s virtual disk copy.", vsGB(need), vsGB(free), vsGB(f.Reclaim))
	}
	return "files", detail + fmt.Sprintf("The remaining files and reserve need %s of the %s free on the Windows drive.", vsGB(need), vsGB(free))
}

// vsSystemPair is the system drive's pair while it goes as files, or nil.
func vsSystemPair(plan *vsPlan) *vsPair {
	if plan == nil {
		return nil
	}
	for i := range plan.Pairs {
		if plan.Pairs[i].System {
			return &plan.Pairs[i]
		}
	}
	return nil
}

// vsFilesSystem: the plan copies the system drive as files.
func vsFilesSystem(plan *vsPlan) bool {
	p := vsSystemPair(plan)
	return plan != nil && plan.SystemMethod == "files" && p != nil && p.Dest != ""
}

// vsLessBase takes away what the destination volume held before the old
// system drive began staging into it, so a staged system drive counts only
// its own copied data.
func vsLessBase(p vsPair, used int64) int64 {
	if !p.System || p.Base <= 0 {
		return used
	}
	if used -= p.Base; used < 0 {
		return 0
	}
	return used
}

// vsSystemDecision applies a method choice to a plan. want is "" (keep the
// person's choice, else choose), "auto", "files" or "vhdx". It returns the
// chosen method and a message only when the person's explicit choice cannot
// be honoured.
func vsSystemDecision(plan *vsPlan, f vsSystemFacts, want string) (string, string) {
	explicit := f
	explicit.Explicit = true
	auto, why := vsChooseSystemMethod(f)
	switch want {
	case "files":
		if auto != "files" {
			if auto, why = vsChooseSystemMethod(explicit); auto != "files" {
				return "", why
			}
		}
		plan.SystemMethod, plan.SystemWhy, plan.SystemSet = "files", "You chose to copy it as files. "+why, true
	case "vhdx":
		plan.SystemMethod, plan.SystemWhy, plan.SystemSet = "vhdx", "You chose a virtual disk.", true
	case "":
		kept := auto == "files"
		if !kept && plan.SystemSet && plan.SystemMethod == "files" {
			// A choice of files may count the copy it replaces.
			if m, w := vsChooseSystemMethod(explicit); m == "files" {
				kept, why = true, w
			}
		}
		if plan.SystemSet && (plan.SystemMethod == "vhdx" || (plan.SystemMethod == "files" && kept)) {
			if plan.SystemMethod == "files" {
				plan.SystemWhy = "You chose to copy it as files. " + why
			}
			break
		}
		// Refreshing a job must never turn a space warning into a change
		// of method that detaches its existing copy. The live space guard
		// still pauses writes, and a new selection must still fit.
		if p := vsSystemPair(plan); !kept && plan.SystemMethod == "files" && p != nil && p.Dest != "" &&
			f.Block == "" && !f.FromVHD && !f.BitLocker && f.WinRE {
			plan.SystemShort, plan.SystemWhy = true, "Keeping the existing file copy. "+why
			return "files", ""
		}
		if plan.SystemSet && plan.SystemMethod == "files" {
			why = "Your choice of files no longer fits: " + why
		}
		plan.SystemMethod, plan.SystemWhy, plan.SystemSet = auto, why, false
	default: // "auto"
		plan.SystemMethod, plan.SystemWhy, plan.SystemSet = auto, why, false
	}
	plan.SystemShort = false
	return plan.SystemMethod, ""
}

// vsSnapMissNote explains a live pass whose only failures were files in use
// that did not all come from a shadow copy: it leads with why, because that
// is what the person can act on (rule 208).
func vsSnapMissNote(n int64, inUse []string, tried bool, why string, snap vsSnapResult, transient bool) string {
	base := vsInUseNote(n, transient)
	attempted := len(snap.Copied) + len(snap.Gone) + len(snap.Failed)
	total := len(inUse)
	if attempted > total {
		total = attempted
	}
	if total == 0 {
		return base
	}
	if why != "" {
		return fmt.Sprintf("%d file(s) in use were not copied from a shadow copy on the old server: %s. %s", total, strings.TrimSuffix(why, "."), base)
	}
	if tried && len(snap.Failed) > 0 {
		return fmt.Sprintf("%d of %d file(s) in use could not be copied from the shadow copy, for example %s. %s", len(snap.Failed), total, snap.Failed[0], base)
	}
	return base
}

// vsDomainAccount reports whether user is a domain account: DOMAIN\user
// whose domain is neither the old server nor this computer, or user@domain.
// A local account never reaches another computer by Kerberos (rule 211).
func vsDomainAccount(user, source, computer string) bool {
	user = strings.TrimSpace(user)
	if i := strings.Index(user, "@"); i > 0 && i < len(user)-1 {
		return strings.Contains(user[i+1:], ".")
	}
	i := strings.Index(user, `\`)
	if i <= 0 || i == len(user)-1 {
		return false
	}
	domain := user[:i]
	short := strings.TrimSpace(source)
	if j := strings.Index(short, "."); j > 0 {
		short = short[:j]
	}
	if domain == "." || strings.EqualFold(domain, short) || strings.EqualFold(domain, strings.TrimSpace(computer)) || net.ParseIP(domain) != nil {
		return false
	}
	return true
}

// vsReclaimCopies are the job's own finished-or-not virtual disk copies that
// nothing uses now: not being written and not held (a test, a failover, a
// boot entry).
func vsReclaimCopies(copies []replCopyInfo, job string) []replCopyInfo {
	var out []replCopyInfo
	for _, c := range copies {
		if c.Job != job || c.Busy || c.Held != "" || !strings.EqualFold(filepath.Ext(c.Name), ".vhdx") {
			continue
		}
		out = append(out, c)
	}
	return out
}

// vsPlanMatchesTarget reports whether a drive-copy plan uses user on the
// pushed target server, matching by server name, paired agent ID, or the
// agent's reported computer name so IP-addressed agents still match.
func vsPlanMatchesTarget(plan *vsPlan, host, agentID, agentComputer, user string) bool {
	if plan == nil {
		return false
	}
	planUser := strings.TrimSpace(plan.User)
	wantUser := strings.TrimSpace(user)
	if planUser == "" || wantUser == "" || !strings.EqualFold(planUser, wantUser) {
		return false
	}
	host = replAgentHost(host)
	if ffSameServer(plan.Source, host) {
		return true
	}
	if agentID != "" && plan.Agent != "" && plan.Agent == agentID {
		return true
	}
	if agentComputer != "" && ffSameServer(plan.Source, agentComputer) {
		return true
	}
	return false
}

// vsHeldMatch reports whether a drive-copy held account belongs to an agent
// target, matching by agent ID, server name, or the agent's computer name
// even when heldAgent is empty on an unbound plan.
func vsHeldMatch(heldAgent, heldUser, heldSource, host, agentID, agentComputer string) bool {
	if strings.TrimSpace(heldUser) == "" {
		return false
	}
	if agentID != "" && heldAgent != "" && agentID == heldAgent {
		return true
	}
	host = replAgentHost(host)
	if heldSource != "" && ffSameServer(heldSource, host) {
		return true
	}
	if agentComputer != "" && heldSource != "" && ffSameServer(heldSource, agentComputer) {
		return true
	}
	return false
}

// vsRememberHost returns the server portion of a volsync: key, or "".
func vsRememberHost(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	if !strings.HasPrefix(k, "volsync:") {
		return ""
	}
	return strings.TrimSpace(k[len("volsync:"):])
}

// vsFindRememberedPassword looks up a remembered password for a drive-copy
// plan's source server and user across exact volsync: keys, short-name/FQDN
// volsync: matches, and repl: agent push entries in the same store.
func vsFindRememberedPassword(store *vcRemember, source, user string) (string, bool) {
	if store == nil || !store.Enabled() {
		return "", false
	}
	source, user = strings.TrimSpace(source), strings.TrimSpace(user)
	if source == "" || user == "" {
		return "", false
	}
	if u, pw, _, ok := store.Get(vsRememberKey(source)); ok && pw != "" && strings.EqualFold(strings.TrimSpace(u), user) {
		return pw, true
	}
	for _, prefix := range []string{"volsync:", replPushRememberPrefix} {
		for _, server := range store.Servers() {
			low := strings.ToLower(strings.TrimSpace(server))
			if !strings.HasPrefix(low, prefix) {
				continue
			}
			host := strings.TrimSpace(low[len(prefix):])
			if host == "" || !ffSameServer(host, source) {
				continue
			}
			if u, pw, _, ok := store.Get(server); ok && pw != "" && strings.EqualFold(strings.TrimSpace(u), user) {
				return pw, true
			}
		}
	}
	return "", false
}

// vsForgetPassword removes every remembered password that
// vsFindRememberedPassword could find for the account.
func vsForgetPassword(store *vcRemember, source, user string) error {
	if store == nil {
		return nil
	}
	for _, server := range store.Servers() {
		low := strings.ToLower(strings.TrimSpace(server))
		for _, prefix := range []string{"volsync:", replPushRememberPrefix} {
			if !strings.HasPrefix(low, prefix) || !ffSameServer(strings.TrimSpace(low[len(prefix):]), source) {
				continue
			}
			if u, _, _, ok := store.Get(server); ok && strings.EqualFold(strings.TrimSpace(u), strings.TrimSpace(user)) {
				if err := store.Forget(server, ""); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// vsFindRememberedAccountForSource returns the remembered username and password
// for a drive-copy source server when the plan itself has no explicit user,
// checking volsync: entries before repl: agent-push entries and preferring
// domain-qualified accounts (DOMAIN\user or user@domain).
func vsFindRememberedAccountForSource(store *vcRemember, source string) (user, password string, ok bool) {
	if store == nil || !store.Enabled() {
		return "", "", false
	}
	source = strings.TrimSpace(source)
	if source == "" {
		return "", "", false
	}
	if u, pw, _, hit := store.Get(vsRememberKey(source)); hit && strings.TrimSpace(u) != "" && pw != "" {
		if strings.Contains(u, `\`) || strings.Contains(u, "@") {
			return strings.TrimSpace(u), pw, true
		}
		user, password, ok = strings.TrimSpace(u), pw, true
	}
	for _, prefix := range []string{"volsync:", replPushRememberPrefix} {
		var fallbackUser, fallbackPW string
		var domainUser, domainPW string
		for _, server := range store.Servers() {
			low := strings.ToLower(strings.TrimSpace(server))
			if !strings.HasPrefix(low, prefix) {
				continue
			}
			host := strings.TrimSpace(low[len(prefix):])
			if host == "" || !ffSameServer(host, source) {
				continue
			}
			u, pw, _, hit := store.Get(server)
			u = strings.TrimSpace(u)
			if !hit || u == "" || pw == "" {
				continue
			}
			if strings.Contains(u, `\`) || strings.Contains(u, "@") {
				if domainUser == "" {
					domainUser, domainPW = u, pw
				}
			} else if fallbackUser == "" {
				fallbackUser, fallbackPW = u, pw
			}
		}
		if domainUser != "" {
			return domainUser, domainPW, true
		}
		if prefix == "volsync:" && ok && (strings.Contains(user, `\`) || strings.Contains(user, "@")) {
			return user, password, true
		}
		if fallbackUser != "" && !ok {
			return fallbackUser, fallbackPW, true
		}
		if prefix == "volsync:" && ok {
			return user, password, true
		}
	}
	return user, password, ok
}

// vsServiceCanRunPlan reports whether this runtime can run the drive-copy plan
// safely: the LocalSystem service requires explicit credentials with a password
// and must never fall back to NT AUTHORITY\SYSTEM SMB access.
func vsServiceCanRunPlan(serviceMode bool, plan *vsPlan, password string) bool {
	if plan == nil {
		return false
	}
	if serviceMode {
		return strings.TrimSpace(plan.User) != "" && password != ""
	}
	return strings.TrimSpace(plan.User) == "" || password != ""
}

// vsKeepPlanPassword updates the in-memory password, clears any waiting
// password note on resuming drives, and seals the password into store when
// Remember sign-ins is on.
func vsKeepPlanPassword(plan *vsPlan, held *string, store *vcRemember, password string, now time.Time) {
	if password == "" || plan == nil || plan.User == "" {
		return
	}
	if held != nil {
		*held = password
	}
	if store != nil {
		_ = store.Remember(vsRememberKey(plan.Source), plan.User, password, "", now)
	}
	for i := range plan.Pairs {
		plan.Pairs[i].RetryAt = time.Time{} // a typed password is tried at once
		if plan.Pairs[i].Resume && plan.Pairs[i].Note == vsPasswordNote(plan.User) {
			plan.Pairs[i].Note = vsInterruptedNote
		}
	}
}

// vsOfferPlanPassword gives a matching drive-copy plan a verified push
// password and seals it when Remember sign-ins is on, even when an older or
// unremembered password was already in memory.
func vsOfferPlanPassword(plan *vsPlan, held *string, store *vcRemember, host, agentID, agentComputer, user, password string, now time.Time) bool {
	if (strings.TrimSpace(host) == "" && agentID == "" && strings.TrimSpace(agentComputer) == "") || strings.TrimSpace(user) == "" || password == "" {
		return false
	}
	if !vsPlanMatchesTarget(plan, host, agentID, agentComputer, user) {
		return false
	}
	vsKeepPlanPassword(plan, held, store, password, now)
	return true
}

// A capacity check can run while other drives copy. Reject a stale result
// when this Windows drive or its owner changed, ignoring unrelated updates.
type vsSystemRevision struct {
	Source, Agent, Job, Method, Letter, Dest, StageID string
	Chosen                                            bool
	LastPass                                          time.Time
}

func vsSystemStamp(plan *vsPlan) vsSystemRevision {
	var s vsSystemRevision
	if plan != nil {
		s.Source, s.Agent, s.Job = plan.Source, plan.Agent, plan.Job
		s.Method, s.Chosen = plan.SystemMethod, plan.SystemSet
		if p := vsSystemPair(plan); p != nil {
			s.Letter, s.Dest, s.StageID, s.LastPass = p.Letter, p.Dest, p.StageID, p.LastPass
		}
	}
	return s
}

// vsApplySystemChoiceToPlan copies only the system-drive decision and the
// system pair onto current, leaving D:/E: data-drive pairs untouched.
func vsApplySystemChoiceToPlan(current, updated *vsPlan) {
	if current == nil || updated == nil {
		return
	}
	good := vsReceiptsNow(current)
	defer func() { good.keep(current) }()
	current.SystemMethod = updated.SystemMethod
	current.SystemWhy = updated.SystemWhy
	current.SystemSet = updated.SystemSet
	current.SystemShort = updated.SystemShort
	if p, q := vsSystemPair(current), vsSystemPair(updated); p != nil && q != nil {
		*p = *q
	}
}

// vsReplacedDrives says what reading host's drives would end: this target
// holds the drive plan of one old server, and another server's drives that
// are set up here stop copying when it is replaced (rule 486). Nil when
// nothing is lost.
func vsReplacedDrives(old *vsPlan, host string) *userMsg {
	if old == nil || old.Source == "" || ffSameServer(old.Source, host) {
		return nil
	}
	var set []string
	for _, p := range old.Pairs {
		if p.Dest != "" || p.System && old.SystemMethod == "files" {
			set = append(set, strings.ToUpper(strings.TrimSuffix(p.Letter, ":"))+":")
		}
	}
	if len(set) == 0 {
		return nil
	}
	return &userMsg{
		Say: "The drives of " + old.Source + " are set up on this target (" + strings.Join(set, ", ") + "). A target copies the drives of one server at a time, so reading " + host + " replaces them and they stop copying",
		Do:  "Use another target for " + host + ", or replace them only when the move of " + old.Source + " is finished or no longer needed",
	}
}

// vsMergeReadPlan builds an updated plan after reading the source server's
// drives, preserving every matching drive's live copy state and options.
func vsMergeReadPlan(old *vsPlan, host, user, agent, job string, fresh []vsPair, readAt time.Time) *vsPlan {
	pairs := append([]vsPair(nil), fresh...)
	same := old != nil && ffSameServer(old.Source, host)
	if same {
		seen := map[string]bool{}
		for i := range pairs {
			seen[strings.ToLower(pairs[i].Letter)] = true
			for _, o := range old.Pairs {
				if strings.EqualFold(o.Letter, pairs[i].Letter) {
					u, t, ss := pairs[i].UsedBytes, pairs[i].TotalBytes, pairs[i].ShadowStorageBytes
					pairs[i] = o
					pairs[i].UsedBytes, pairs[i].TotalBytes = u, t
					if ss > 0 {
						pairs[i].ShadowStorageBytes = ss
					}
					break
				}
			}
		}
		for _, o := range old.Pairs {
			if !seen[strings.ToLower(o.Letter)] && o.Dest != "" {
				pairs = append(pairs, o)
			}
		}
	}
	plan := &vsPlan{
		Source:   host,
		User:     strings.TrimSpace(user),
		Pairs:    pairs,
		ReadAt:   readAt,
		Agent:    agent,
		Job:      job,
		Shutdown: true,
	}
	if same {
		plan.Every, plan.Shutdown, plan.Restart = old.Every, old.Shutdown, old.Restart
		if plan.Agent == "" || (plan.Job == "" && strings.EqualFold(plan.Agent, old.Agent)) {
			plan.Agent, plan.Job = old.Agent, old.Job
		}
		plan.SystemMethod, plan.SystemWhy, plan.SystemSet = old.SystemMethod, old.SystemWhy, old.SystemSet
		plan.SystemShort = old.SystemShort
		if plan.Job == old.Job && plan.Agent == old.Agent {
			plan.Network = old.Network
			plan.Paused, plan.JobUnavailable = old.Paused, old.JobUnavailable
		}
		plan.Watch = old.Watch && plan.Job == old.Job && plan.Agent == old.Agent
		plan.WatchOff = old.WatchOff && plan.Job == old.Job && plan.Agent == old.Agent
	}
	return plan
}

// vsFinalizeReadPlan reconciles a newly read plan against the live locked plan
// so any drive currently copying keeps its live pair state untouched.
func vsFinalizeReadPlan(live, next *vsPlan, active func(letter string) bool) *vsPlan {
	if live == nil || next == nil || !ffSameServer(live.Source, next.Source) {
		return next
	}
	liveByLetter := map[string]vsPair{}
	for _, p := range live.Pairs {
		liveByLetter[strings.ToLower(p.Letter)] = p
	}
	for i := range next.Pairs {
		key := strings.ToLower(next.Pairs[i].Letter)
		lp, ok := liveByLetter[key]
		if !ok {
			continue
		}
		if lp.System && next.Pairs[i].System {
			if active == nil || !active(lp.Letter) {
				continue
			}
			next.SystemMethod, next.SystemWhy, next.SystemSet, next.SystemShort = live.SystemMethod, live.SystemWhy, live.SystemSet, live.SystemShort
		}
		u, t, ss := next.Pairs[i].UsedBytes, next.Pairs[i].TotalBytes, next.Pairs[i].ShadowStorageBytes
		suggestDest := next.Pairs[i].Dest
		next.Pairs[i] = lp
		if u > 0 || t > 0 {
			next.Pairs[i].UsedBytes, next.Pairs[i].TotalBytes = u, t
		}
		if ss > 0 {
			next.Pairs[i].ShadowStorageBytes = ss
		}
		if next.Pairs[i].Dest == "" && !next.Pairs[i].LeftOut && suggestDest != "" && (active == nil || !active(lp.Letter)) {
			next.Pairs[i].Dest = suggestDest
		}
	}
	next.Every, next.Shutdown, next.Restart = live.Every, live.Shutdown, live.Restart
	if live.Agent != "" && (next.Agent == "" || (next.Job == "" && strings.EqualFold(next.Agent, live.Agent))) {
		next.Agent, next.Job = live.Agent, live.Job
	}
	if next.Job == live.Job && next.Agent == live.Agent {
		next.Network = live.Network
		next.Paused, next.JobUnavailable = live.Paused, live.JobUnavailable
	}
	next.Watch = live.Watch && next.Job == live.Job && next.Agent == live.Agent
	next.WatchOff = live.WatchOff && next.Job == live.Job && next.Agent == live.Agent
	return next
}

// vsApplyAgentVolumes updates each matching drive pair's VSS shadow-storage
// bytes (and refreshes source volume totals when reported) from the paired
// source agent's /agent/v1/disks reply. Returns true if any pair changed.
func vsApplyAgentVolumes(plan *vsPlan, disks []replDiskInfo) bool {
	if plan == nil || len(plan.Pairs) == 0 || len(disks) == 0 {
		return false
	}
	byLetter := map[string]replVolumeInfo{}
	for _, d := range disks {
		for _, v := range d.Volumes {
			for _, m := range v.Mounts {
				m = strings.TrimSpace(m)
				// A volume mounted below C:\ is not C:. Never deduct its
				// shadow allocation from the drive containing the mount.
				if (len(m) == 2 || len(m) == 3 && (m[2] == '\\' || m[2] == '/')) && m[1] == ':' && ((m[0] >= 'A' && m[0] <= 'Z') || (m[0] >= 'a' && m[0] <= 'z')) {
					byLetter[strings.ToUpper(m[:1])] = v
					break
				}
			}
		}
	}
	if len(byLetter) == 0 {
		return false
	}
	changed := false
	for i := range plan.Pairs {
		p := &plan.Pairs[i]
		v, ok := byLetter[strings.ToUpper(strings.TrimSpace(p.Letter))]
		if !ok {
			continue
		}
		if v.ShadowStorageBytes != p.ShadowStorageBytes && (v.ShadowStorageBytes > 0 || p.ShadowStorageBytes > 0) {
			p.ShadowStorageBytes = v.ShadowStorageBytes
			changed = true
		}
		if v.Used > 0 && v.Used != p.UsedBytes {
			p.UsedBytes = v.Used
			changed = true
		}
		if v.Length > 0 && p.TotalBytes <= 0 {
			p.TotalBytes = v.Length
			changed = true
		}
	}
	return changed
}

// vsAuditPrivilegeMissing: robocopy could not copy auditing lists because
// the account lacks the right to manage auditing (error 1314, rule 301).
func vsAuditPrivilegeMissing(text string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if m := vsErrorLine.FindStringSubmatch(line); m != nil && m[1] == "1314" {
			return true
		}
	}
	return false
}

// vsNoAuditArgs copies owner and access only (the permission check then
// writes the auditing lists itself, rule 301).
func vsNoAuditArgs(args []string) []string {
	out := append([]string(nil), args...)
	for i, a := range out {
		if strings.EqualFold(a, "/COPY:DATSOU") {
			out[i] = "/COPY:DATSO"
		}
	}
	return out
}
