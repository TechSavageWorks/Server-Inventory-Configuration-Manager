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
	Letter      string    `json:"letter"` // the old server's drive letter, "D"
	Label       string    `json:"label"`
	FileSystem  string    `json:"fileSystem"`
	Cluster     int64     `json:"cluster"`
	UsedBytes   int64     `json:"usedBytes"`
	TotalBytes  int64     `json:"totalBytes"`
	Dest        string    `json:"dest"` // a volume of this computer: "X:\" or an access path folder
	DestUsed    int64     `json:"destUsed"`
	DestTotal   int64     `json:"destTotal"`
	State       string    `json:"state"` // "", running, done, failed
	Step        string    `json:"step,omitempty"`
	LastPass    time.Time `json:"lastPass,omitempty"`
	LastFinal   bool      `json:"lastFinal,omitempty"`
	FinalAt     time.Time `json:"finalAt,omitempty"`
	FinalOK     bool      `json:"finalOk,omitempty"`
	Files       int64     `json:"files"`
	Copied      int64     `json:"copied"`
	Bytes       int64     `json:"bytes"`
	Failed      int64     `json:"failed"`
	FailedFiles []string  `json:"failedFiles,omitempty"`
	Error       string    `json:"error,omitempty"`
	Note        string    `json:"note,omitempty"`
	RootACL     bool      `json:"rootAcl,omitempty"`
	Resume      bool      `json:"resume,omitempty"`
}

// vsPlan is the old server and its drives, saved without a password.
type vsPlan struct {
	Source string `json:"source"`
	// Agent and Job tie the plan to the replication job of the same server:
	// its Cut over makes the last copy of these drives too (livecut).
	Agent string `json:"agent,omitempty"`
	Job   string `json:"job,omitempty"`
	// Shutdown shuts the old server down once every drive's last copy is
	// done; Restart restarts this computer into the copy at the end.
	Shutdown bool      `json:"shutdown,omitempty"`
	Restart  bool      `json:"restart,omitempty"`
	User     string    `json:"user,omitempty"`
	Pairs    []vsPair  `json:"pairs"`
	Every    int       `json:"every"` // minutes between passes, 0 off
	ReadAt   time.Time `json:"readAt,omitempty"`
	Updated  time.Time `json:"updated,omitempty"`
}

// vsDest is a volume of this computer a drive can go to.
type vsDest struct {
	Path       string `json:"path"`
	Label      string `json:"label"`
	FileSystem string `json:"fileSystem"`
	UsedBytes  int64  `json:"usedBytes"`
	TotalBytes int64  `json:"totalBytes"`
	Why        string `json:"why,omitempty"` // why it cannot take a drive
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
		if out[i].Dest != "" {
			continue
		}
		for _, d := range free {
			if d.Why != "" || taken[strings.ToLower(d.Path)] || d.TotalBytes < vsMinBytes(out[i].UsedBytes) {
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

// vsRobocopyArgs copies one drive: mirror with security, owner and auditing,
// back-up semantics, folder dates; never the drive's system folders or page
// files. A live pass tries a locked file once (the final pass, with the old
// server's applications stopped, tries harder). Links are copied as links
// when this robocopy can (/SJ /SL), else junctions are skipped.
func vsRobocopyArgs(source, dest string, final, links bool, threads int) []string {
	if threads < 1 || threads > 64 {
		threads = 16
	}
	args := []string{source, dest, "/MIR", "/B", "/COPYALL", "/DCOPY:DAT"}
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
	args = append(args, "/MT:"+strconv.Itoa(threads), "/XD", "System Volume Information", "$RECYCLE.BIN",
		"/XF", "pagefile.sys", "hiberfil.sys", "swapfile.sys", "/NP", "/NDL", "/NFL", "/BYTES")
	return args
}

// vsRobocopySummary is robocopy's closing table, read by position because
// its labels are localized: rows Dirs, Files, Bytes; columns Total, Copied,
// Skipped, Mismatch, Failed, Extras.
type vsRobocopySummary struct {
	Dirs, Files, Bytes [6]int64
	Found              bool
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
var vsErrorLine = regexp.MustCompile(`ERROR\s+\d+\s+\(0x[0-9A-Fa-f]{8}\)\s+(.*)$`)

func vsFailedFiles(text string, limit int) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if m := vsErrorLine.FindStringSubmatch(line); m != nil {
			out = append(out, strings.TrimSpace(m[1]))
			if len(out) >= limit {
				break
			}
		}
	}
	return out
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
		msg := strings.ToLower(strings.TrimRight(strings.TrimSpace(m[1]), `\`))
		if !strings.HasSuffix(msg, " "+root) {
			return false
		}
	}
	return seen
}

// vsRootNote explains a pass whose only failure was the top folder.
const vsRootNote = "Copied. Windows kept this computer's owner on the drive's top folder (it refused the old one); every file and folder inside has its own permissions."

// vsInterruptedNote says a copy the application stopped (an update or a
// restart) starts again by itself.
const vsInterruptedNote = "The application stopped during the last copy, so it starts again by itself; only what is missing is sent."

// vsDue: a drive whose last copy was interrupted copies again at once; others
// when their schedule says so.
func vsDue(p vsPair, every int, now time.Time) bool {
	if p.Dest == "" || p.FinalOK {
		return false
	}
	if p.Resume {
		return true
	}
	return every > 0 && now.Sub(p.LastPass) >= time.Duration(every)*time.Minute
}

// vsPassOK: robocopy codes 0 to 7 mean done (8 and above: some failed).
func vsPassOK(code int) bool { return code >= 0 && code < 8 }

// vsReadyForPrepare says why the drives are not ready for the switch, or "".
func vsReadyForPrepare(plan *vsPlan) string {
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
		if p.Dest != "" && vsLetterPattern.MatchString(p.Letter) {
			out = append(out, map[string]string{"letter": strings.ToUpper(p.Letter), "path": p.Dest})
		}
	}
	return out
}
