package screens

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// Drives copied as files by a live target move (volsync.go): the pairs of
// GET /api/repl/volsync, as drivePairMetrics turns each into a card and the
// Drive Inspector's model.

// VSPassListing is vsPassListing: the current full walk's totals.
type VSPassListing struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

// VSSnapNow is vsSnapNow: the shadow copy file being read now.
type VSSnapNow struct {
	Payload   int64          `json:"payload"`
	SampledAt string         `json:"sampledAt"`
	ResumedAt int64          `json:"resumedAt"`
	Journal   bool           `json:"journal"`
	Listing   *VSPassListing `json:"listing"`
	File      int            `json:"file"`
	Files     int            `json:"files"`
	Name      string         `json:"name"`
	Sent      int64          `json:"sent"`
	FileDone  int64          `json:"fileDone"`
	FileSize  int64          `json:"fileSize"`
	Waiting   bool           `json:"waiting"` // the agent gives no answer (rule 535)
	StartedAt string         `json:"startedAt"`
}

// VSWatch is vsWatchStatus: the quick journal copies' last check.
type VSWatch struct {
	CheckedAt string `json:"checkedAt"`
	Since     string `json:"since"`
	Pending   int    `json:"pending"`
	Mode      string `json:"mode"`
	// Observed counts paths seen changing since the check (a number).
	Observed     int64  `json:"observed"`
	Detail       string `json:"detail"`
	PendingBytes int64  `json:"pendingBytes"`
	BytesKnown   bool   `json:"bytesKnown"`
	SentAt       string `json:"sentAt"`
	SentBytes    int64  `json:"sentBytes"`
	Files        int64  `json:"files"`
}

// VSFailedFile is vsFailedFile.
type VSFailedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Code   string `json:"code"`
	Size   int64  `json:"size"`
}

// VSPair is vsPair, the fields the cards and the inspector read.
type VSPair struct {
	Letter             string `json:"letter"`
	Label              string `json:"label"`
	FileSystem         string `json:"fileSystem"`
	UsedBytes          int64  `json:"usedBytes"`
	TotalBytes         int64  `json:"totalBytes"`
	DestTotal          int64  `json:"destTotal"`
	Base               int64  `json:"base"`
	ShadowStorageBytes int64  `json:"shadowStorageBytes"`
	Dest               string `json:"dest"`
	LeftOut            bool   `json:"leftOut"` // set to "Not copied" after it was copied (rule 743)
	DestUsed           int64  `json:"destUsed"`
	State              string `json:"state"`
	Step               string `json:"step"`
	LastPass           string `json:"lastPass"`
	LastOK             string `json:"lastOk"`
	LastFinal          bool   `json:"lastFinal"`
	FinalOK            bool   `json:"finalOk"`
	FinalAt            string `json:"finalAt"`
	// Recompare: the moved server used this drive before a rollback, so every
	// file is compared once (rule 389).
	Recompare     bool           `json:"recompare"`
	NoJournal     string         `json:"noJournal"`
	Files         int64          `json:"files"`
	Copied        int64          `json:"copied"`
	Bytes         int64          `json:"bytes"`
	SourceBytes   int64          `json:"sourceBytes"`
	Measured      int64          `json:"measured"` // what the old server counted (rule 737)
	SyncedFiles   int64          `json:"syncedFiles"`
	SyncedBytes   int64          `json:"syncedBytes"`
	SkippedFiles  int64          `json:"skippedFiles"`
	SkippedBytes  int64          `json:"skippedBytes"`
	SnapBytes     int64          `json:"snapBytes"`
	Failed        int64          `json:"failed"`
	FailedFiles   []string       `json:"failedFiles"`
	FailedDetails []VSFailedFile `json:"failedDetails"`
	SnapError     string         `json:"snapError"`
	Error         string         `json:"error"`
	Note          string         `json:"note"`
	Full          bool           `json:"full"`
	System        bool           `json:"system"`
	StagePending  bool           `json:"stagePending"`
	SnapFiles     []string       `json:"snapFiles"`
	SnapMissed    bool           `json:"snapMissed"`
	SnapMissDown  bool           `json:"snapMissDown"`
	SnapNow       *VSSnapNow     `json:"snapNow"`
	StartedAt     string         `json:"startedAt"`
	SampledAt     string         `json:"sampledAt"`
	Rate          int64          `json:"rate"`
	Restored      bool           `json:"restored"`
	PassCount     int            `json:"passCount"`
	Compare       *VSCompare     `json:"compare"`
	WatchStatus   *VSWatch       `json:"watchStatus"`
	Half          *VSHalf        `json:"half"`
	// NoAnswer is since when the old server is silent while this drive copies (rule 708).
	NoAnswer string `json:"noAnswer"`
	// RetryAt is when a failed drive is tried again (rule 712). Silenced: the
	// old server was silent in the last pass (rule 713).
	RetryAt  string `json:"retryAt"`
	Silenced bool   `json:"silenced"`
}

// VSCompare is vsSeedCompare: a restored copy compared with the old drive.
type VSCompare struct {
	Files     int64  `json:"files"`
	SameFiles int64  `json:"sameFiles"`
	NewFiles  int64  `json:"newFiles"`
	Extras    int64  `json:"extras"`
	Bytes     int64  `json:"bytes"`
	SameBytes int64  `json:"sameBytes"`
	SendBytes int64  `json:"sendBytes"`
	Running   bool   `json:"running"`
	Error     string `json:"error"`
}

// silentText is vsSilentText: the old server has been silent while this
// drive copies (rule 708).
func silentText(p VSPair, source string, now time.Time) string {
	srv := "The old server"
	if source != "" {
		srv += " " + source
	}
	return srv + " has not answered since " + FmtWhen(p.NoAnswer, now, false) + ". The copy of " + p.Letter + ": goes on by itself once it answers. Check that the server is on and its network works."
}

// copiedBefore is vsCopiedBefore.
func copiedBefore(p VSPair) bool {
	return (p.LastPass != "" && !strings.HasPrefix(p.LastPass, "0001-")) || p.Bytes > 0
}

// SeedLine is vsSeedInto's text, whether a compare runs, and the button's
// label ("" when the drive was copied before).
func SeedLine(p VSPair) (text string, running bool, button string) {
	c := p.Compare
	b := func(v int64) string { return BytesShort(float64(v)) }
	switch {
	case c == nil:
		text = "Restored copy on " + p.Dest + "; not compared yet."
	case c.Running:
		text = "Comparing " + p.Letter + ": with the restored copy…"
	case c.Error != "":
		text = "The compare did not finish: " + c.Error
	default:
		text = b(c.SameBytes) + " of " + b(c.Bytes) + " is already there; the first copy sends " + b(c.SendBytes)
		if c.Extras > 0 {
			text += fmt.Sprintf(" and removes %d file(s) %s: does not have", c.Extras, p.Letter)
		}
		text += "."
	}
	if c != nil && c.Running {
		return text, true, ""
	}
	if !copiedBefore(p) {
		button = "Compare with the restored copy"
		if c != nil {
			button = "Compare again"
		}
	}
	return
}

// VSPlan is vsPlan, the fields the cards read.
type VSPlan struct {
	// Updated is when the target last changed the plan.
	Updated        string    `json:"updated"`
	Paused         bool      `json:"paused"`
	JobUnavailable bool      `json:"jobUnavailable"`
	Watch          bool      `json:"watch"`
	WatchOff       bool      `json:"watchOff"`
	Source         string    `json:"source"`
	Agent          string    `json:"agent"`
	Job            string    `json:"job"`
	Pairs          []VSPair  `json:"pairs"`
	Network        []NicPair `json:"network"`
	Every          int       `json:"every"`
	SystemMethod   string    `json:"systemMethod"`
	SystemWhy      string    `json:"systemWhy"`
	SystemSet      bool      `json:"systemSet"`
	SystemShort    bool      `json:"systemShort"`
	User           string    `json:"user"`
	// Shutdown and Restart are the last Cut over choices: shut the old
	// server down after the final copy, restart this computer into it.
	Shutdown bool `json:"shutdown"`
	Restart  bool `json:"restart"`
	// Native is set while a native replication holds the file copies.
	Native json.RawMessage `json:"native"`
}

// VSState is GET /api/repl/volsync?dests=1.
type VSState struct {
	Plan *VSPlan `json:"plan"`
	// HasPassword: this computer holds the plan's password; nil when an
	// older answer does not say (rule 377).
	HasPassword *bool `json:"hasPassword"`
	// PasswordSaved: it is remembered there, encrypted (rule 405).
	PasswordSaved bool `json:"passwordSaved"`
	// Cutover is the live cutover this computer runs (lcView).
	Cutover *LcView `json:"cutover"`
	Running bool    `json:"running"`
	Error   string  `json:"error"`
	// Dests and BlankDisks come with ?dests=1: the target's volumes and
	// empty disks a drive can go to.
	Dests      []VSDest      `json:"dests"`
	BlankDisks []VSBlankDisk `json:"blankDisks"`
}

// ShownPairs is vsShownPairs: a system drive that goes as a virtual disk
// copy has no card asking for a destination (rule 336). A files-only job has
// no disk copy: its Windows drive without a folder stays listed, since
// Reconnect Windows files is what it needs (rule 370).
func ShownPairs(pl *VSPlan, filesOnly bool) []VSPair {
	var out []VSPair
	if pl == nil {
		return nil
	}
	for _, p := range pl.Pairs {
		if !(p.System && p.Dest == "" && pl.SystemMethod == "vhdx" && !filesOnly) {
			out = append(out, p)
		}
	}
	return out
}

// PlanFor is driveItemsForJob's plan: this computer's live move plan when
// it is bound to the job (rpLivePlanFor without Replicate servers' targets).
func (s *VSState) PlanFor(agent, job string) *VSPlan {
	if s == nil || s.Plan == nil || s.Plan.Job != job || job == "" {
		return nil
	}
	if s.Plan.Agent != "" && agent != "" && s.Plan.Agent != agent {
		return nil
	}
	return s.Plan
}

func vsParse(t string) (time.Time, bool) {
	if rpTime(t) == "" {
		return time.Time{}, false
	}
	tm, err := time.Parse(time.RFC3339Nano, t)
	return tm, err == nil
}

func hasCleanCopy(p VSPair) bool { return !p.StagePending && (rpTime(p.LastOK) != "" || p.FinalOK) }

func currentListing(p VSPair) *VSPassListing {
	if p.State == "running" && p.SnapNow != nil {
		return p.SnapNow.Listing
	}
	return nil
}

func comparingStage(p VSPair) bool {
	if !p.System {
		return false
	}
	if p.StagePending {
		return true
	}
	l, old := currentListing(p), p.SourceBytes
	return p.State == "running" && old > 0 && ((l != nil && math.Abs(float64(old-l.Bytes)) > 1073741824) ||
		(l == nil && p.UsedBytes > 0 && old > p.UsedBytes+1073741824))
}

func expectedBytes(p VSPair) int64 {
	if comparingStage(p) {
		if l := currentListing(p); l != nil {
			return l.Bytes
		}
		return 0
	}
	if p.SourceBytes > 0 {
		return p.SourceBytes
	}
	if p.Measured > p.UsedBytes {
		return p.Measured
	}
	return p.UsedBytes
}

// snapTel is vsSnapTelemetry.
type snapTel struct {
	active, links, waiting   bool
	file, files              int
	path                     string
	sent, fileDone, fileSize int64
	rate                     float64
}

func snapTelemetry(p VSPair, now time.Time) snapTel {
	sn := p.SnapNow
	if p.State != "running" || sn == nil {
		return snapTel{}
	}
	t := snapTel{active: sn.Files > 0, links: sn.Files <= 0 && sn.Name != "", file: sn.File, files: sn.Files, waiting: sn.Waiting, path: sn.Name, sent: sn.Sent, fileDone: sn.FileDone, fileSize: sn.FileSize}
	if t.file < 1 {
		t.file = 1
	}
	if st, ok := vsParse(sn.StartedAt); ok {
		if secs := now.Sub(st).Seconds(); secs > 5 && sn.Sent > 0 && !sn.Waiting {
			t.rate = float64(sn.Sent) / secs
		}
	}
	return t
}

func snapPct(t snapTel) int {
	if t.files <= 0 {
		return 0
	}
	frac := 0.0
	if t.fileSize > 0 {
		frac = math.Min(1, math.Max(0, float64(t.fileDone))/float64(t.fileSize))
	}
	return int(math.Max(0, math.Min(99, math.Round((float64(t.file-1)+frac)/float64(t.files)*100))))
}

func pairRate(p VSPair, now time.Time) float64 {
	if sn := snapTelemetry(p, now); sn.active && sn.rate >= 1024 {
		return sn.rate
	}
	if p.Rate >= 1024 {
		return float64(p.Rate)
	}
	return 0
}

func pairIsLive(p VSPair, pl *VSPlan, now time.Time) bool {
	if p.State == "running" {
		return true
	}
	if pl != nil && (pl.Paused || pl.JobUnavailable) {
		return false
	}
	at, ok := vsParse(p.SampledAt)
	return p.State != "failed" && !(p.State == "waiting" && p.Full) && p.Rate > 1048576 && ok && now.Sub(at) < 2*time.Minute
}

// vsText is vsStateText's result.
type vsText struct {
	cls, text, detail, amount, rate, eta, ctx, ctxTitle, title string
	pct                                                        int
	hasPct, rateMuted                                          bool
}

func fmtEtaLeft(sec float64) string {
	if d := XferDuration(sec); d != "" {
		return capFirst(d) + " left"
	}
	return ""
}

var ntfsRe = regexp.MustCompile(`(?i)^NTFS$`)

// liveState is vsLiveState (rule 270).
func liveState(p VSPair, pl *VSPlan, now time.Time) *vsText {
	on := pl != nil && pl.Agent != "" && pl.Job != "" && (pl.Watch || !pl.WatchOff) && !pl.Paused && !pl.JobUnavailable
	if !on || p.FinalOK || !ntfsRe.MatchString(p.FileSystem) {
		return nil
	}
	w := p.WatchStatus
	var checked time.Time
	fresh := false
	if w != nil {
		if t, ok := vsParse(w.CheckedAt); ok {
			checked, fresh = t, now.Sub(t) < 2*time.Minute
		}
	}
	if w == nil || !fresh {
		return &vsText{cls: "ok", text: "In sync", title: "Changes are copied within seconds once the source answers the next quick check. The scheduled copies cover it meanwhile."}
	}
	from := checked
	if s, ok := vsParse(w.Since); ok && w.Pending != 0 {
		from = s
	}
	behind := int(math.Max(0, math.Round(now.Sub(from).Seconds())))
	lag := fmt.Sprintf("%d s behind", behind)
	if behind >= 60 {
		lag = fmt.Sprintf("%d min behind", int(math.Round(float64(behind)/60)))
	}
	at := FmtWhen(w.CheckedAt, now, false)
	switch {
	case w.Mode == "copying":
		return &vsText{cls: "ok", text: "Live, " + lag, title: "Copying the changes saved in the last few seconds."}
	case w.Mode == "idle" && w.Pending == 0 && w.Observed == 0:
		t := "Live, " + lag
		if behind < 45 {
			t = "Live, current"
		}
		return &vsText{cls: "ok", text: t, title: "Every change copied up to " + at + "."}
	case w.Mode == "idle" || w.Mode == "pending":
		return &vsText{cls: "ok", text: "Live, " + lag, title: "Changes found at " + at + " are being copied."}
	}
	d := w.Detail
	if d == "" {
		d = "Quick copies are waiting."
	}
	return &vsText{cls: "ok", text: "In sync", title: d + " Sync now copies everything early."}
}

// stateText is vsStateText.
func stateText(p VSPair, pl *VSPlan, dest string, now time.Time) vsText {
	if half := halfText(p, now); half != "" && p.State != "failed" && !p.Full && !pairIsLive(p, pl, now) {
		t := vsText{cls: "warn", text: halfWord, title: half}
		if pl != nil && pl.Paused {
			t.text = "Paused, not finished"
		}
		return t
	}
	if pl != nil && pl.Paused && p.State == "waiting" && !p.Full {
		return vsText{text: "Paused"}
	}
	if pl != nil && pl.JobUnavailable && p.State == "waiting" && !p.Full {
		return vsText{text: "Waiting for the source job"}
	}
	b := func(v int64) string { return BytesShort(float64(v)) }
	live := pairIsLive(p, pl, now)
	if live && rpTime(p.NoAnswer) != "" {
		src := ""
		if pl != nil {
			src = pl.Source
		}
		return vsText{cls: "run", text: "No answer from the old server", title: silentText(p, src, now)}
	}
	if live {
		expected, destUsed := expectedBytes(p), p.DestUsed
		there := destUsed
		if expected > 0 && destUsed > expected {
			there = expected
		}
		writeRate, effRate, sn := float64(p.Rate), pairRate(p, now), snapTelemetry(p, now)
		isDelta, comparing := hasCleanCopy(p), comparingStage(p)
		staged := "Checking staged files"
		if destUsed > 0 {
			staged = b(destUsed) + " staged"
		}
		join := func(parts ...string) string {
			var out []string
			for _, s := range parts {
				if s != "" {
					out = append(out, s)
				}
			}
			return strings.Join(out, " · ")
		}
		if sn.active {
			amt := "Shadow copy running"
			switch {
			case !isDelta && expected > 0:
				amt = b(there) + " of " + b(expected) + " copied"
			case destUsed > 0:
				amt = b(destUsed) + " on " + dest
			}
			rate := "Measuring speed"
			switch {
			case effRate >= 1024:
				rate = BytesShort(effRate) + "/s"
			case sn.waiting:
				rate = "No answer"
			case sn.fileSize > 0:
				rate = "Checking file"
			}
			if comparing {
				amt = staged
			}
			eta := ""
			if !comparing && !isDelta && writeRate >= 1024 && expected > there {
				eta = fmtEtaLeft(float64(expected-there) / writeRate)
			}
			ctx := "In-use " + formatCount(sn.file) + " of " + formatCount(sn.files)
			switch {
			case sn.fileSize > 0:
				ctx += " · " + b(sn.fileDone) + " of " + b(sn.fileSize)
			case sn.sent > 0:
				ctx += " · " + b(sn.sent) + " read"
			}
			ctxTitle := ""
			if sn.path != "" {
				ctxTitle = "Current in-use file: " + sn.path
				switch {
				case sn.fileSize > 0:
					ctxTitle += " (" + b(sn.fileDone) + " of " + b(sn.fileSize) + ")"
				case sn.sent > 0:
					ctxTitle += " (" + b(sn.sent) + " read)"
				}
			}
			files := "files"
			if sn.files == 1 {
				files = "file"
			}
			text := "Copying " + formatCount(sn.files) + " " + files + " in use from a shadow copy"
			if sn.waiting {
				text = "Waiting for the agent on the old server"
			}
			return vsText{cls: "run", text: text, pct: snapPct(sn), hasPct: true, detail: join(amt, rate, eta),
				amount: amt, rate: rate, rateMuted: effRate < 1024, eta: eta, ctx: ctx, ctxTitle: ctxTitle,
				title: "The old server holds these files open (often SQL Server databases), so they are read from a shadow copy there. The first time reads them whole; later copies send only the parts that changed."}
		}
		if sn.links {
			pct := 0
			switch {
			case isDelta:
				pct = 100
			case expected > 0:
				pct = int(math.Min(99, math.Round(100*float64(there)/float64(expected))))
			}
			amt := "Shadow copy running"
			switch {
			case !isDelta && expected > 0:
				amt = b(there) + " of " + b(expected) + " copied"
			case destUsed > 0:
				amt = b(destUsed) + " on " + dest
			}
			if comparing {
				amt = staged
			}
			rate := ""
			if effRate >= 1024 {
				rate = BytesShort(effRate) + "/s"
			}
			return vsText{cls: "run", text: "Copying Windows links from a shadow copy", pct: pct, hasPct: true, detail: join(amt, rate), amount: amt, rate: rate, ctx: "Copying Windows links",
				title: "Junctions and symbolic links are read from a shadow copy on the old server."}
		}
		if comparing {
			return vsText{cls: "run", text: "Comparing Windows files", detail: staged, amount: staged, ctx: "Checking existing files"}
		}
		if isDelta {
			fail := p.Failed
			if fail == 0 {
				fail = int64(len(p.FailedFiles))
			}
			verified := p.SyncedBytes
			if verified <= 0 {
				verified = destUsed
				if verified <= 0 {
					verified = expected
				}
			}
			pct := 100
			if fail > 0 && expected > 0 {
				x := p.SyncedBytes
				if x <= 0 {
					x = there
				}
				pct = int(math.Max(0, math.Min(99, math.Round(100*float64(x)/float64(expected)))))
			}
			action := "Checking changes"
			switch {
			case p.Step == "final copy":
				action = "Final copy"
			case writeRate >= 1024:
				action = "Syncing changes"
			}
			amt := "Verified"
			if verified > 0 {
				amt = b(verified) + " verified"
			}
			if p.SyncedFiles > 0 {
				amt += " (" + formatCount(int(p.SyncedFiles)) + " files)"
			}
			rate := ""
			if writeRate >= 1024 {
				rate = BytesShort(writeRate) + "/s"
			}
			eta := ""
			if writeRate < 1024 && p.Step == "final copy" {
				eta = "Running final copy"
			}
			return vsText{cls: "run", text: action, pct: pct, hasPct: true, detail: join(amt, rate, eta), amount: amt, rate: rate, eta: eta}
		}
		pct := 0
		if expected > 0 {
			pct = int(math.Min(99, math.Round(100*float64(there)/float64(expected))))
		}
		amt := "Copying files"
		switch {
		case expected > 0:
			amt = b(there) + " of " + b(expected) + " copied"
		case there > 0:
			amt = b(there) + " copied"
		}
		rate := "Measuring speed"
		if effRate >= 1024 {
			rate = BytesShort(effRate) + "/s"
		}
		eta := ""
		if writeRate >= 1024 && expected > there {
			eta = fmtEtaLeft(float64(expected-there) / writeRate)
		}
		word := "Copying"
		if p.State == "running" && p.Step == "final copy" {
			word = "Final copy"
		}
		return vsText{cls: "run", text: fmt.Sprintf("%s %d%%", word, pct), pct: pct, hasPct: true, detail: join(amt, rate, eta), amount: amt, rate: rate, rateMuted: effRate < 1024, eta: eta}
	}
	switch {
	case p.State == "failed":
		t := "Failed"
		if p.Error != "" {
			t += ": " + p.Error
		}
		return vsText{cls: "fail", text: t}
	case p.State == "waiting" && p.Full:
		return vsText{cls: "warn", text: "Waiting: the drive is almost full", title: p.Note}
	case p.State == "waiting":
		return vsText{cls: "run", text: "Copies again in a moment"}
	case p.FinalOK:
		return vsText{cls: "ok", text: "Final copy done"}
	case p.State == "done":
		if p.Failed > 0 {
			return vsText{cls: "warn", text: fmt.Sprintf("%d file(s) not copied", p.Failed)}
		}
		if p.SnapMissed {
			return vsText{cls: "warn", text: "Shadow copy pending"}
		}
		if l := liveState(p, pl, now); l != nil {
			return *l
		}
		return vsText{cls: "ok", text: "In sync"}
	}
	if p.Dest != "" {
		return vsText{text: "Not copied yet"}
	}
	if p.System && pl != nil && pl.SystemMethod == "vhdx" {
		return vsText{text: "Goes as a virtual disk"}
	}
	return vsText{text: "Pick where it goes"}
}

// Excluded is vsExcludedBreakdown: data on the old drive that is not
// copied (shadow copies, system files).
type Excluded struct {
	Used, Src, Copyable, DestUsed, Verified, Excl, VSS, Other int64
	ShowOnCard                                                bool
	CardLabel, DetailNote, CopyableLabel                      string
}

// ExcludedOf is vsExcludedBreakdown.
func ExcludedOf(p VSPair) *Excluded {
	used, src, destUsed, synced, rawVss := p.UsedBytes, p.SourceBytes, p.DestUsed, p.SyncedBytes, p.ShadowStorageBytes
	const gib = int64(1073741824)
	b := func(v int64) string { return BytesShort(float64(v)) }
	if comparingStage(p) {
		if rawVss < gib || used < rawVss {
			return nil
		}
		return &Excluded{Used: used, Copyable: used - rawVss, CopyableLabel: "Outside shadow storage", DestUsed: destUsed, Excl: rawVss, VSS: rawVss, ShowOnCard: true,
			CardLabel: "+ " + b(rawVss) + " shadow copies not copied", DetailNote: "Space outside shadow storage includes system files that may be skipped. File totals update after comparison."}
	}
	excluded := int64(0)
	switch {
	case src > 0 && used > src+gib:
		excluded = used - src
	case rawVss >= gib && used > rawVss:
		excluded = rawVss
	}
	if excluded < gib {
		return nil
	}
	vss := int64(0)
	if rawVss >= gib {
		vss = rawVss
		if excluded < vss {
			vss = excluded
		}
	}
	other := int64(0)
	if excluded > vss {
		other = excluded - vss
	}
	if vss > 0 && other < gib {
		vss, other = excluded, 0
	}
	copyable := src
	if copyable <= 0 {
		copyable = used - excluded
		if copyable < 0 {
			copyable = 0
		}
	}
	verified := synced
	if verified <= 0 && destUsed > 0 {
		verified = destUsed
		if copyable > 0 && copyable < destUsed {
			verified = copyable
		}
	}
	e := &Excluded{Used: used, Src: src, Copyable: copyable, DestUsed: destUsed, Verified: verified, Excl: excluded, VSS: vss, Other: other}
	e.ShowOnCard = used > 0 && (float64(excluded)/float64(used) >= 0.05 || vss >= gib)
	switch {
	case vss >= gib && other < gib:
		e.CardLabel = "+ " + b(vss) + " shadow copies not copied"
	case vss >= gib:
		e.CardLabel = "+ " + b(excluded) + " shadow & system not copied"
	default:
		e.CardLabel = "+ " + b(excluded) + " shadow/system not copied"
	}
	switch {
	case vss >= gib && other >= gib:
		e.DetailNote = "Source drive uses " + b(used) + " total: " + b(vss) + " in Windows Volume Shadow Copies (System Volume Information) and " + b(other) + " in excluded system, paging, or recycle data that is not copied."
	case vss >= gib:
		e.DetailNote = "Source drive uses " + b(used) + " total; " + b(vss) + " is Windows Volume Shadow Copy storage (System Volume Information) that stays on the old server and is not copied."
	default:
		e.DetailNote = "Source drive uses " + b(used) + " total; " + b(excluded) + " is excluded system, shadow-copy, or recycle data that is not copied."
	}
	return e
}

var (
	genericReason = regexp.MustCompile(`(?i)in use by a program on the old server|^error \d+$`)
	inUseRe       = regexp.MustCompile(`(?i)in use`)
	sqlFileRe     = regexp.MustCompile(`(?i)\.(mdf|ldf|ndf)$`)
	dfsrLogRe     = regexp.MustCompile(`(?i)\\dfsr[^\\]*\.log$`)
	evtxRe        = regexp.MustCompile(`(?i)\.evtx$`)
	searchDBRe    = regexp.MustCompile(`(?i)\\windows\.edb$`)
	ntuserRe      = regexp.MustCompile(`(?i)\\ntuser\.dat$`)
	err5Re        = regexp.MustCompile(`(?i)^error 5$`)
	failedLineRe  = regexp.MustCompile(`(?i)^(.*?):\s+(.*?)(?:\s+\(error\s+(\d+)\))?$`)
)

// EnrichReason is driveEnrichReason: which program usually holds a file.
func EnrichReason(path, reason, code string) string {
	generic := reason == "" || genericReason.MatchString(reason)
	ec := ""
	if code != "" {
		ec = " · error " + code
	}
	if generic && (code == "32" || code == "33" || inUseRe.MatchString(reason)) {
		switch {
		case sqlFileRe.MatchString(path):
			return "Held by SQL Server (MSSQLSERVER)" + ec + " · copied at cutover"
		case dfsrLogRe.MatchString(path):
			return "Held by DFSR service" + ec
		case evtxRe.MatchString(path):
			return "Held by Windows Event Log" + ec
		case searchDBRe.MatchString(path):
			return "Held by Windows Search" + ec
		case ntuserRe.MatchString(path):
			return "User registry hive · copied at cutover"
		}
		return "Open handle · copied at cutover" + ec
	}
	if (reason == "" || err5Re.MatchString(reason)) && code == "5" {
		return "Access denied: the account cannot read it · error 5"
	}
	if code != "" && !strings.Contains(reason, "error "+code) {
		return reason + " · error " + code
	}
	return reason
}

// ParseFiles is driveParseFiles.
func ParseFiles(p VSPair) []VSFailedFile {
	var out []VSFailedFile
	if len(p.FailedDetails) > 0 {
		for _, d := range p.FailedDetails {
			out = append(out, VSFailedFile{Path: d.Path, Reason: EnrichReason(d.Path, d.Reason, d.Code), Code: d.Code, Size: d.Size})
		}
		return out
	}
	for _, raw := range p.FailedFiles {
		m := failedLineRe.FindStringSubmatch(raw)
		if m == nil {
			out = append(out, VSFailedFile{Path: raw})
			continue
		}
		out = append(out, VSFailedFile{Path: m[1], Reason: EnrichReason(m[1], m[2], m[3]), Code: m[3]})
	}
	return out
}

// ErrKind is driveFileErrorKind.
type ErrKind struct {
	InUse, Denied, Other, Total int
	// Lost are those the connection to the old server broke off (rule 729).
	Lost int
}

func (e ErrKind) AllInUse() bool { return e.Total > 0 && e.InUse == e.Total }

// AllLost says that the connection went, so no service holds these files.
func (e ErrKind) AllLost() bool { return e.Lost > 0 && e.Lost+e.InUse == e.Total }

func (e ErrKind) AllDenied() bool   { return e.Total > 0 && e.Denied == e.Total }
func (e ErrKind) HasNonInUse() bool { return e.Denied > 0 || e.Other > 0 }

var (
	inUseText  = regexp.MustCompile(`(?i)in use|being used by another process|locked a portion|copied at cutover`)
	deniedText = regexp.MustCompile(`(?i)access(?: is)? denied|cannot read it`)
)

// FileErrorKind is driveFileErrorKind.
func FileErrorKind(files []VSFailedFile) ErrKind {
	k := ErrKind{Total: len(files)}
	for _, f := range files {
		c := strings.TrimSpace(f.Code)
		switch c {
		case "53", "59", "64", "67", "121", "1231", "1232", "1236":
			k.Lost++
		}
		switch {
		case c == "32" || c == "33" || (c == "" && inUseText.MatchString(f.Reason)):
			k.InUse++
		case c == "5" || (c == "" && deniedText.MatchString(f.Reason)):
			k.Denied++
		default:
			k.Other++
		}
	}
	return k
}

var (
	snapNoteRe = regexp.MustCompile(`(?is)shadow copy on the old server:\s*(.*?)(?:\.\s+(?:Copied|Files in use)|$)`)
	netNoteRe  = regexp.MustCompile(`(?i)Post\s+"https?:|dial tcp|connectex:|could not be copied from the shadow copy|Windows links were not copied`)
	okSummary  = regexp.MustCompile(`^NTFS journal checked \d+ paths\. Copied \d+ files \(\d+(?:\.\d+)? [GT]B transferred\)\.$`)
)

// TechError is driveTechError.
func TechError(p VSPair, agentErr string) string {
	if p.SnapError != "" {
		return p.SnapError
	}
	if m := snapNoteRe.FindStringSubmatch(p.Note); m != nil && strings.TrimSpace(m[1]) != "" {
		return strings.TrimSpace(m[1])
	}
	if netNoteRe.MatchString(p.Note) {
		return p.Note
	}
	if p.Error != "" {
		return p.Error
	}
	if p.SnapMissDown && agentErr != "" {
		return agentErr
	}
	if p.State == "failed" && len(p.FailedFiles) > 0 {
		return p.FailedFiles[0]
	}
	return ""
}

func noteNeedsReview(note string) bool {
	if note == "" || strings.HasPrefix(note, "Copied.") || strings.HasPrefix(note, "The agent answers again") {
		return false
	}
	return !okSummary.MatchString(note)
}

// PairItem is drivePairMetrics: a drive copied as files, as a card and the
// Drive Inspector's model. dest names the computer that holds the copy.
func PairItem(p VSPair, agentErr string, pl *VSPlan, dest string, now time.Time) DriveItem {
	paused := pl != nil && pl.Paused
	s := stateText(p, pl, dest, now)
	sn := snapTelemetry(p, now)
	used, expected := p.UsedBytes, expectedBytes(p)
	destShown := p.DestUsed
	if expected > 0 && destShown > expected {
		destShown = expected
	}
	live := s.cls == "run"
	copying := live && p.State != "waiting"
	isDelta := hasCleanCopy(p)
	comparing := comparingStage(p)
	noPct := comparing && !sn.active
	srcBytes, sbSynced, sfSynced := p.SourceBytes, p.SyncedBytes, p.SyncedFiles
	files := ParseFiles(p)
	waiting := int(p.Failed)
	if waiting == 0 {
		waiting = len(files)
	}
	ek := FileErrorKind(files)
	rate := float64(p.Rate)
	verified := sbSynced
	if verified <= 0 {
		switch {
		case srcBytes > 0 && waiting == 0:
			verified = srcBytes
		case destShown > 0:
			verified = destShown
		default:
			verified = expected
		}
	}
	var copied int64
	switch {
	case copying:
		copied = destShown
		if isDelta {
			copied = verified
		}
	case p.State == "done" || p.FinalOK:
		switch {
		case sbSynced > 0:
			copied = sbSynced
		case srcBytes > 0 && waiting > 0:
			copied = destShown
		case srcBytes > 0:
			copied = srcBytes
		default:
			copied = used
		}
	case isDelta && waiting == 0:
		copied = verified
	case destShown > 0:
		copied = destShown
	case p.Bytes > 0:
		copied = p.Bytes
		if expected > 0 && expected < copied {
			copied = expected
		}
	}
	pct := 0
	switch {
	case s.hasPct:
		pct = s.pct
	case p.State == "done" || p.FinalOK:
		pct = 100
		if waiting > 0 && expected > 0 && sbSynced > 0 {
			pct = int(math.Min(99, math.Round(100*float64(sbSynced)/float64(expected))))
		}
	case isDelta && p.State == "waiting" && waiting == 0:
		pct = 100
	case expected > 0 && copied > 0:
		pct = int(math.Min(99, math.Round(100*float64(copied)/float64(expected))))
	}
	isSnap := sn.active || sn.links
	tone, badge := "muted", "Pick destination"
	if p.Dest != "" {
		badge = "Not copied yet"
	} else if p.LeftOut {
		badge = "Not copied"
	}
	skipped := func() string {
		if ek.AllInUse() {
			return " · " + formatCount(waiting) + " in use"
		}
		return " · " + formatCount(waiting) + " skipped"
	}
	switch {
	case live:
		tone = "active"
		switch {
		case rpTime(p.NoAnswer) != "":
			tone, badge = "warning", "No answer"
		case isSnap:
			badge = "Shadow copy"
			if sn.waiting {
				badge = "Waiting for the agent"
			}
		case p.State == "waiting":
			badge = "Copies soon"
			if p.StagePending {
				badge = "Comparison pending"
			}
		case p.StagePending && p.Step != "final copy":
			badge = "Comparing files"
		case isDelta:
			badge = "Checking changes"
			if p.Step == "final copy" {
				badge = "Final copy"
			} else if rate >= 1024 {
				badge = "Syncing changes"
			}
			if waiting > 0 {
				badge += skipped()
			}
		default:
			badge = "Copying"
			if p.Step == "final copy" {
				badge = "Final copy"
			}
			if waiting > 0 {
				badge += skipped()
			}
		}
	case p.State == "failed":
		tone, badge = "danger", "Failed"
		if waiting > 0 {
			badge = "Failed · " + formatCount(waiting) + " skipped"
		}
	case p.State == "waiting" && p.Full:
		tone, badge = "warning", "Destination full"
		if strings.HasPrefix(p.Note, "The files of ") {
			badge = "Does not fit" // told before the copy reached the reserve (rule 737)
		}
	case p.FinalOK:
		tone, badge = "good", "Final copy done"
	case p.State == "done":
		switch {
		case waiting > 0 && ek.HasNonInUse():
			tone, badge = "danger", "Failed · "+formatCount(waiting)+" skipped"
		case waiting > 0:
			tone, badge = "warning", formatCount(waiting)+" in use"
		case p.SnapMissed:
			tone, badge = "warning", "Shadow copy pending"
		default:
			tone, badge = "good", "In sync"
		}
	}
	// The old server's agent gives no answer: this is the state of the last
	// copy (rule 528). A final copy that is done stays done.
	if tone == "good" && !p.FinalOK && pl != nil && pl.JobUnavailable {
		tone, badge = "muted", "Last known: in sync"
	}
	half, failedHalf := halfText(p, now), ""
	if p.State == "failed" || p.Full {
		// Its own reason comes first, beside the files it took (rule 696).
		if half != "" && !p.Full && (len(p.Half.Gone) > 0 || p.Half.count() > 0) {
			failedHalf = half
		}
		half = ""
	}
	if paused && p.State == "running" {
		badge = "Stopping"
	} else if half != "" {
		tone, badge = "warning", halfWord
		if paused {
			badge = "Paused · not finished"
		}
	} else if paused && p.State == "waiting" && !p.Full {
		tone, badge = "muted", "Paused"
	}
	ex := ExcludedOf(p)
	b := func(v int64) string { return BytesShort(float64(v)) }
	it := DriveItem{Key: "file:" + p.Letter, Kind: "file", Pct: pct, Tone: tone, Badge: badge, Waiting: waiting, Pair: &p, Plan: pl, Files: files, ErrKind: ek, Snap: sn, Dest: dest, NoPct: noPct}
	if live && rpTime(p.NoAnswer) != "" {
		it.Silent = silentText(p, "", now)
	}
	switch {
	case copying:
		it.Amount = s.amount
		if it.Amount == "" {
			it.Amount = "Copying files"
			if expected > 0 {
				it.Amount = b(destShown) + " of " + b(expected) + " copied"
			}
		}
		it.Rate, it.RateMuted, it.Eta, it.Ctx, it.CtxTip = s.rate, s.rateMuted, s.eta, s.ctx, s.ctxTitle
	case p.State == "waiting" && !p.Full:
		switch {
		case p.StagePending:
			it.Amount = b(destShown) + " already staged"
		case isDelta && waiting == 0 && (sbSynced > 0 || srcBytes > 0):
			vf := sfSynced
			if vf <= 0 {
				vf = p.Files
			}
			it.Amount = b(verified) + " verified"
			if vf > 0 {
				it.Amount += " (" + formatCount(int(vf)) + " files)"
			}
		case expected > 0:
			it.Amount = b(copied) + " of " + b(expected) + " copied"
		default:
			it.Amount = "Waiting for copy"
		}
		switch {
		case paused:
		case pl != nil && pl.JobUnavailable:
			it.Eta = "Waiting for the source job"
		case p.StagePending:
			it.Eta = "Next pass compares existing files"
		default:
			it.Eta = "Copies again in a moment"
		}
		if p.StagePending && !paused && pl != nil && !pl.JobUnavailable && pl.WatchOff && !pl.Watch {
			it.Eta = "Choose Sync now to compare files"
			if pl.Every > 0 {
				it.Eta = "Next scheduled check or Sync now"
			}
		}
	case p.State == "waiting" && p.Full:
		it.Amount = "Destination full"
		if expected > 0 {
			it.Amount = b(copied) + " of " + b(expected) + " copied"
		}
		it.Eta = "Paused until space is freed"
	case p.State == "failed":
		switch {
		case expected > 0:
			it.Amount = b(copied) + " of " + b(expected) + " copied"
		case copied > 0:
			it.Amount = b(copied) + " copied"
		default:
			it.Amount = "Copy failed"
		}
	case p.FinalOK || p.State == "done":
		switch {
		case sbSynced > 0 || srcBytes > 0:
			vb := sbSynced
			if vb <= 0 {
				vb = srcBytes
			}
			vf := sfSynced
			if vf <= 0 && waiting == 0 {
				vf = p.Files
			}
			it.Amount = b(vb) + " synced"
			if vf > 0 {
				it.Amount += " (" + formatCount(int(vf)) + " files verified)"
			}
		case used > 0:
			it.Amount = b(copied) + " of " + b(used) + " copied"
		case copied > 0:
			it.Amount = b(copied) + " copied"
		default:
			it.Amount = "In sync"
		}
	case p.Dest != "":
		it.Amount = "Waiting for first copy"
		if expected > 0 {
			it.Amount, it.Eta = b(0)+" of "+b(expected)+" copied", "Waiting for first copy"
		}
	case p.LeftOut:
		it.Amount = "Stays on the old server"
	default:
		it.Amount = "Destination not chosen"
		if expected > 0 {
			it.Amount = b(expected) + " to copy"
		}
	}
	if half += failedHalf; half != "" {
		it.Half, it.Amount, it.Eta = half, p.Half.amount(), ""
	}
	it.Name = p.Letter + ":"
	if p.Label != "" {
		it.Name += " " + p.Label
	}
	d := p.Dest
	if d == "" {
		d = "not chosen yet"
	}
	it.Where = "Goes to " + d
	if p.Dest == "" && p.LeftOut {
		it.Where = "Left out, as chosen"
	}
	it.Last = "Not copied yet"
	// A failed drive shows its last good copy (rule 704).
	last := p.LastPass
	if p.State == "failed" && rpTime(p.LastOK) != "" {
		last = p.LastOK
	}
	if rpTime(last) != "" {
		it.Last = "Last copy " + FmtWhen(last, now, false)
		if p.LastFinal {
			it.Last += " (final)"
		}
	}
	if p.State == "failed" && rpTime(p.LastOK) == "" {
		it.Last = "No copy has finished yet"
	}
	it.Sub = it.Where
	switch {
	case !comparing && srcBytes > 0:
		it.Sub += " · " + b(srcBytes) + " files"
	case used > 0:
		it.Sub += " · " + b(used) + " used"
	}
	it.Sub += " · " + it.Last
	it.TechError = TechError(p, agentErr)
	if ex != nil {
		it.Ex = ex
		if ex.ShowOnCard {
			it.Excluded = ex.CardLabel
		}
	}
	if copying {
		first := "Drive progress"
		val := it.Amount
		if comparing {
			first = "On " + dest
		} else {
			val += fmt.Sprintf(" (%d%%)", pct)
		}
		facts := [][2]string{{first, val}}
		if it.Rate != "" {
			facts = append(facts, [2]string{"Speed", it.Rate})
		}
		if sn.active {
			v := "File " + formatCount(sn.file) + " of " + formatCount(sn.files)
			if comparing {
				v += fmt.Sprintf(" (%d%%)", pct)
			}
			facts = append(facts, [2]string{"In-use files", v})
			if sn.fileSize > 0 {
				facts = append(facts, [2]string{"Current file progress", b(sn.fileDone) + " of " + b(sn.fileSize)})
			}
			if sn.sent > 0 || sn.fileSize <= 0 {
				facts = append(facts, [2]string{"Read from shadow copy", b(sn.sent)})
			}
		}
		if it.Eta != "" {
			k := "Estimated time left"
			if isDelta && !isSnap {
				k = "Status"
			}
			facts = append(facts, [2]string{k, it.Eta})
		}
		if !sn.active && p.Dest != "" {
			facts = append(facts, [2]string{"Destination", p.Dest})
		}
		title := "Current transfer"
		switch {
		case sn.active:
			title = "Active shadow copy"
		case sn.links:
			title = "Shadow copy links"
		}
		it.Live = &DriveLive{Title: title, Facts: facts}
		if sn.active {
			it.Live.CurFile = sn.path
		}
	}
	var sw string
	switch {
	case waiting > 0 && (p.State == "failed" || ek.HasNonInUse()):
		sw = formatCount(waiting) + " skipped"
	case waiting > 0:
		sw = formatCount(waiting) + " in use"
	case tone == "danger":
		sw = "Failed"
	case tone == "good":
		sw = "Synced"
	case tone == "active" && isDelta && !isSnap:
		sw = badge
	case tone == "active":
		sw = fmt.Sprintf("%d%%", pct)
	default:
		sw = badge
	}
	if noPct && tone == "active" && waiting == 0 {
		sw = badge
		if sn.links {
			sw = "Windows links"
		}
	}
	it.Switch = it.Name + " · " + sw
	it.Running = p.State == "running" || copying
	it.Review = tone == "danger" || tone == "warning" || p.Error != "" || it.TechError != "" || noteNeedsReview(p.Note) || p.Restored || waiting > 0
	return it
}

// withHalf adds the files that are missing or may be half written, by name.
func (it DriveItem) withHalf(x string) string {
	if it.Half == "" {
		return x
	}
	return x + " " + it.Half
}

// PairDiag is driveDiagSummary for a drive copied as files; srv names the
// old server.
func PairDiag(it DriveItem, srv string) (tone, title, text string) {
	p, n := it.Pair, it.Waiting
	if srv == "" {
		srv = "the old server"
	}
	ek := it.ErrKind
	files := func(n int) string {
		if n == 1 {
			return " file"
		}
		return " files"
	}
	these := func(a, b string) string {
		if n == 1 {
			return a
		}
		return b
	}
	if it.Silent != "" {
		return "warning", "Waiting for " + srv, capFirst(strings.Replace(it.Silent, "The old server", srv, 1))
	}
	if it.Tone == "danger" {
		if n > 0 {
			switch {
			case ek.AllDenied():
				return "danger", formatCount(n) + files(n) + " could not be read (access denied, error 5)",
					"The account copying from " + srv + " does not have permission to read " + these("this file", "these files") + " over the network share. Stopping applications at Cut over will not clear a permission error — check permissions on " + srv + ", or retry the shadow copy so the local agent can read " + these("it", "them") + " directly."
			case ek.Denied > 0 && ek.InUse > 0:
				return "danger", formatCount(n) + files(n) + " not copied (access denied and in use)",
					"Some files on " + srv + " returned access denied (error 5) because the copying account cannot read them over the share, while others were held open by running programs (error 32/33). Files in use copy at Cut over once applications stop, but access-denied files need permissions checked or a shadow copy read by the agent."
			case ek.AllInUse():
				t := formatCount(n) + files(n) + " skipped during copy"
				if ek.InUse > 0 && hasErr32(it.Files) {
					t += " (error 32)"
				}
				return "danger", t, "Files locked by active Windows services on " + srv + " cannot be copied while running. They are automatically copied during the final copy at Cut over once stopped applications release them."
			}
			t := formatCount(n) + files(n) + " not copied"
			if ek.Denied > 0 {
				t += " (access denied)"
			}
			x := p.Error
			if x == "" {
				x = "One or more files on " + srv + " could not be copied because of errors other than open-file locks. Review the files and error detail below before cutting over."
			}
			return "danger", t, it.withHalf(x)
		}
		t := "Drive copy needs attention"
		if p.Error != "" {
			t = "Drive copy failed"
		}
		x := p.Error
		if x == "" {
			x = p.Note
		}
		if x == "" {
			x = "Review the error detail below and retry the shadow copy once the connection issue is cleared."
		}
		return "danger", t, it.withHalf(x)
	}
	if n > 0 {
		if ek.HasNonInUse() {
			t := formatCount(n) + files(n) + " not copied"
			x := p.Error
			if x == "" {
				x = p.Note
			}
			if x == "" {
				x = "Review the files listed below before cutting over."
			}
			if ek.AllDenied() {
				t += " (access denied, error 5)"
				x = "The account copying from " + srv + " does not have permission to read " + these("this file", "these files") + ". Check permissions on " + srv + " or retry the shadow copy."
			}
			return "danger", t, it.withHalf(x)
		}
		return "warning", formatCount(n) + files(n) + " in use held open on old server",
			"Shadow copy could not lock " + formatCount(n) + " active" + files(n) + " (often SQL Server databases or service logs). The final copy at Cut over takes them once the old server's applications are stopped."
	}
	switch {
	case p.SnapMissed:
		return "warning", "Shadow copy unavailable on " + srv, "Windows links or open files could not be read from a shadow copy yet. They copy once the old server's agent answers, or at Cut over."
	case it.Half != "":
		x := it.Half
		if it.Plan != nil && it.Plan.Paused {
			x += " Choose Resume on the job to finish it."
		}
		return "warning", "The last copy of " + it.Name + " is not finished", x
	case it.Badge == "Paused":
		return "", "File copy paused", "Choose Resume on the job to continue this copy."
	case it.Badge == "Stopping":
		return "", "Stopping the file copy", "The target is finishing the current operation."
	case it.Tone == "active":
		if it.Snap.active {
			return "", "Copying " + formatCount(it.Snap.files) + " in-use" + files(it.Snap.files) + " from a shadow copy", "Open files (such as databases and active logs) are read from a shadow copy on " + srv + ". Only changed blocks travel on repeat copies."
		}
		if it.Snap.links {
			return "", "Copying Windows links from a shadow copy", "Junctions and symbolic links on " + it.Name + " are read from a shadow copy on " + srv + "."
		}
		t := "Copying " + it.Name
		if hasCleanCopy(*p) {
			t = "Checking changes on " + it.Name
			if p.Rate >= 1024 {
				t = "Syncing changes on " + it.Name
			}
		}
		x := "Copying drive files to " + it.Dest + "."
		if it.Amount != "" {
			x = it.Amount
			if it.Rate != "" && !it.RateMuted {
				x += " at " + it.Rate
			}
			x += "."
		}
		return "", t, x
	case it.Tone == "good":
		vc, vb := p.SyncedFiles, p.SyncedBytes
		if vc == 0 {
			vc = p.Files
		}
		if vb == 0 {
			vb = p.SourceBytes
		}
		x := p.Note
		if x == "" {
			x = "Every file matches " + srv + " as of the latest copy."
			if vc > 0 && vb > 0 {
				x = formatCount(int(vc)) + " files (" + BytesShort(float64(vb)) + ") match " + srv + " as of the latest copy."
			}
		}
		return "good", it.Name + " is in sync and healthy", x
	}
	x := p.Note
	if x == "" {
		x = "Pick a destination volume in the job settings first."
		if p.Dest != "" {
			x = "Ready to copy files to " + p.Dest + "."
		}
	}
	return "", it.Name + " is waiting for its first copy", x
}

func hasErr32(files []VSFailedFile) bool { return FileErrorKind(files).InUse > 0 }

// holderRules is driveHolderFor's table, in its order.
var holderRules = []struct {
	re   *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`(?i)\.(mdf|ndf|ldf)$|\\microsoft sql server\\`), "SQL Server"},
	{regexp.MustCompile(`(?i)\\dfsr\\|\\dfsrprivate\\|system volume information\\dfsr`), "DFS Replication"},
	{regexp.MustCompile(`(?i)\\winevt\\logs\\|\.evtx$`), "Windows Event Log"},
	{regexp.MustCompile(`(?i)\\microsoft\\search\\data\\|windows\.edb$`), "Windows Search"},
	{regexp.MustCompile(`(?i)\\wbem\\repository\\`), "WMI repository"},
	{regexp.MustCompile(`(?i)\\system32\\config\\`), "Windows registry"},
	{regexp.MustCompile(`(?i)\\softwaredistribution\\`), "Windows Update"},
	{regexp.MustCompile(`(?i)\\spool\\printers\\`), "Print Spooler"},
	{regexp.MustCompile(`(?i)\\inetpub\\logs\\|\\logfiles\\w3svc`), "IIS logs"},
	{regexp.MustCompile(`(?i)\\exchange server\\|\\exchsrvr\\`), "Exchange"},
	{regexp.MustCompile(`(?i)\.(pst|ost)$`), "Outlook data files"},
	{regexp.MustCompile(`(?i)(^|\\)(ntuser\.dat|usrclass\.dat)(\.log\d*)?$|\\appdata\\local\\temp\\`), "Signed-in user profiles"},
	{regexp.MustCompile(`(?i)\\pagefile\.sys$|\\hiberfil\.sys$|\\swapfile\.sys$`), "Windows paging"},
}

// HolderOther is DRIVE_HOLDER_OTHER.
const HolderOther = "Other open files"

var sqlInstRe = regexp.MustCompile(`(?i)\\mssql\d+\.([^\\]+)\\`)

// HolderFor is driveHolderFor: which service usually holds a path open.
func HolderFor(path string) string {
	if m := sqlInstRe.FindStringSubmatch(path); m != nil {
		return "SQL Server (" + strings.ToUpper(m[1]) + ")"
	}
	for _, h := range holderRules {
		if h.re.MatchString(path) {
			return h.name
		}
	}
	return HolderOther
}
