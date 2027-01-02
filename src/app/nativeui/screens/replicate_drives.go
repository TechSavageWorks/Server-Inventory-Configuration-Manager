package screens

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// A job that copies drives as files, alone or beside its disks, takes its
// state from the target's drive plan (rpPlanDriveSummary): the agent only
// knows its own disk rounds.

// rpDrives is rpPlanDriveSummary's result.
type rpDrives struct {
	plan  *VSPlan
	pairs []VSPair

	seeded bool
	state  string
	pct    int

	used, rawUsed, copied   int64
	excluded, vss, otherExc int64
	rate, writeRate         float64
	oldestPass              string
	oldestSec               int64
	running, waiting        int
	failed, inUse, issues   int
	full                    int // failed ones that only wait for room
	failedFiles             int64
	firstError              string
	comparing               *VSPair
	silent                  *VSPair // its old server does not answer (rule 708)

	// at is when this was worked out; dest names the job's target.
	at   time.Time
	dest string
}

// roomOnly is rpRoomOnly: every drive with a problem only waits for room on
// its target (rule 744).
func (d *rpDrives) roomOnly() bool { return d != nil && d.failed > 0 && d.full == d.failed }

const roomWord = "Waiting for room"

func (d *rpDrives) count() int { return len(d.pairs) }

func rpIsFilesOnly(j RpJob) bool { return j.Spec.FilesOnly && len(j.Spec.Disks) == 0 }

func sentence(s string) string {
	if strings.HasSuffix(s, ".") {
		return s
	}
	return s + "."
}

// rpPlanDrives is rpPlanDriveSummary.
func rpPlanDrives(pl *VSPlan, state string, now time.Time) *rpDrives {
	out := &rpDrives{plan: pl, state: "waiting", oldestSec: -1, at: now}
	if pl != nil {
		for _, p := range pl.Pairs {
			if p.Dest != "" {
				out.pairs = append(out.pairs, p)
			}
		}
	}
	if len(out.pairs) == 0 {
		return out
	}
	allClean := true
	var oldest time.Time
	for i := range out.pairs {
		p := out.pairs[i]
		if comparingStage(p) {
			out.comparing = &out.pairs[i]
		}
		expected := expectedBytes(p)
		there := p.DestUsed
		if expected > 0 && there > expected {
			there = expected
		}
		live := pairIsLive(p, pl, now)
		files := ParseFiles(p)
		fails := p.Failed
		if n := int64(len(files)); n > fails {
			fails = n
		}
		inUseOnly := fails > 0 && FileErrorKind(files).AllInUse() && !p.SnapMissed && !p.Full && p.Error == "" && p.SnapError == "" && p.State != "failed"
		full := !live && p.State == "waiting" && p.Full
		hard := !live && (p.State == "failed" || full || p.SnapMissed || fails > 0 && !inUseOnly)
		held := !live && !hard && fails > 0
		cleanDone := !p.StagePending && (p.FinalOK || p.State == "done" && !hard && !held)
		okAt := rpTime(p.LastOK)
		if okAt == "" && cleanDone {
			okAt = rpTime(p.LastPass)
		}
		clean := cleanDone || (live || p.State == "waiting") && hasCleanCopy(p) && fails == 0 && !p.SnapMissed && !p.Full
		out.used += expected
		if p.UsedBytes > 0 {
			out.rawUsed += p.UsedBytes
		} else {
			out.rawUsed += expected
		}
		if ex := ExcludedOf(p); ex != nil {
			out.excluded += ex.Excl
			out.vss += ex.VSS
			out.otherExc += ex.Other
		}
		switch {
		case clean && !hard && !held:
			if p.SyncedBytes > 0 {
				out.copied += p.SyncedBytes
			} else {
				out.copied += expected
			}
		case cleanDone && !live && expected > 0 && there == 0:
			out.copied += expected
		default:
			out.copied += there
		}
		if live && rpTime(p.NoAnswer) != "" {
			out.silent = &out.pairs[i]
		}
		if live {
			out.running++
			out.rate += pairRate(p, now)
			out.writeRate += float64(p.Rate)
		} else if p.State == "waiting" && !p.Full {
			out.waiting++
		}
		switch {
		case hard:
			out.failed++
			if full {
				out.full++
			}
			out.issues++
			out.failedFiles += fails
			if out.firstError == "" {
				e := p.Error
				switch {
				case e != "":
				case p.SnapError != "":
					e = p.SnapError
				case full && p.Note != "":
					e = p.Note
				case full:
					e = "Destination drive is almost full."
				case p.SnapMissed:
					e = "Shadow copy could not read open files or Windows links."
				case fails > 0:
					e = rpPlural(fails, "file") + " not copied on " + p.Letter + ":."
				default:
					e = "Drive copy failed on " + p.Letter + ":."
				}
				out.firstError = e
			}
		case held:
			out.inUse++
			out.issues++
			out.failedFiles += fails
			if out.firstError == "" {
				if out.firstError = p.Note; p.Note == "" {
					out.firstError = rpPlural(fails, "file") + " held open on the old server."
				}
			}
		}
		if !clean {
			allClean = false
		} else if t, ok := vsParse(okAt); ok && (oldest.IsZero() || t.Before(oldest)) {
			oldest, out.oldestPass = t, okAt
		}
	}
	out.seeded = allClean && out.issues == 0
	if !oldest.IsZero() && !oldest.After(now) {
		out.oldestSec = int64(now.Sub(oldest).Seconds())
	}
	most := 99.0
	if out.seeded {
		most = 100
	}
	switch {
	case out.used > 0:
		out.pct = int(math.Min(most, math.Floor(float64(out.copied)*100/float64(out.used))))
	case out.seeded:
		out.pct = 100
	}
	switch {
	case state == "cut-over" || state == "cutting-over" || state == "paused" || state == "held":
		out.state = state
	case out.issues > 0:
		out.state = "error"
	case out.running > 0 || out.waiting > 0:
		out.state = "syncing"
	case !out.seeded:
		out.state = "waiting"
	default:
		out.state = "idle"
	}
	return out
}

// attachDrives gives every job its drive plan's summary: files for a job
// that copies only files (rpFilesSummary), mixed for one that also copies
// disks (rpHybridDriveSummary).
func (r *Replicate) attachDrives() {
	if r.state == nil {
		return
	}
	for i := range r.state.Agents {
		a := &r.state.Agents[i]
		for k := range a.Live.Jobs {
			j := &a.Live.Jobs[k]
			j.files, j.mixed = nil, nil
			j.calledOff = r.rpLiveCutoverFor(a.ID, j.Spec.ID).calledOff()
			j.cutPart = r.cutPart(a.ID, *j)
			sum := rpPlanDrives(r.vsPlan(a.ID, j.Spec.ID), j.Status.State, r.Now())
			sum.dest = r.jobDest(*j)
			if rpIsFilesOnly(*j) {
				j.files = sum
			} else if sum.count() > 0 {
				j.mixed = sum
			}
		}
	}
}

// drives is the job's drive summary of either kind, or nil.
func (j RpJob) drives() *rpDrives {
	if j.files != nil {
		return j.files
	}
	return j.mixed
}

// effState is the state a job shows: its drives' for a files job, or while
// its disk rounds rest.
func (j RpJob) effState() string {
	if j.files != nil {
		return j.files.state
	}
	if j.mixed != nil && j.Status.State == "idle" {
		return j.mixed.state
	}
	return j.Status.State
}

// rpTone is the state chip's tone.
func rpTone(j RpJob) string {
	switch s := j.effState(); s {
	case "error":
		if d := j.drives(); d != nil && (d.failed == 0 || d.roomOnly()) {
			return "warning"
		}
		return "danger"
	case "syncing":
		return "active"
	case "cut-over":
		switch j.cutPart {
		case "running":
			return "active"
		case "stopped":
			return "danger"
		}
		return "good"
	case "paused", "held":
		return ""
	}
	if rpJobBucket(j) == "behind" {
		return "warning"
	}
	if j.away {
		return "" // the last known state, not a good one (rule 528)
	}
	return "good"
}

// rpFileHold is rpFileHold: file copies that a pause, or a source job the
// target cannot confirm, keeps from starting.
func rpFileHold(j RpJob) (label, message string) {
	d, state := j.drives(), j.Status.State
	if d == nil || j.cutRuns {
		return "", ""
	}
	if state == "paused" {
		if d.plan == nil || !d.plan.Paused {
			return "Source paused", "The target has not confirmed the pause. File copies may still run. Check the target service."
		}
		for _, p := range d.pairs {
			if p.State == "running" || p.WatchStatus != nil && p.WatchStatus.Mode == "copying" {
				return "Pausing", "Stopping file copies on the target."
			}
		}
		return "Paused", strings.TrimSpace("File copies are paused. Choose Resume to continue. " + d.half())
	}
	if d.plan != nil && state != "cut-over" && state != "cutting-over" && state != "held" {
		if d.plan.JobUnavailable {
			if j.awayText != "" {
				return "Not copying", j.awayText
			}
			return "Waiting for source", "New file copies are on hold until the target can confirm the source job."
		}
		if d.plan.Paused {
			return "Target paused", "Waiting for the target to confirm Resume."
		}
	}
	return "", ""
}

// filesStateText is rpStateText for a job's drives; "" leaves the word to
// the disk rounds.
func filesStateText(j RpJob) string {
	st := j.Status.State
	pending := func(d *rpDrives) string {
		if d.plan == nil || !d.plan.Watch {
			return ""
		}
		return rpTransferSnapshot(j, d.plan, false, d.at).Waiting
	}
	if d := j.files; d != nil && st != "cut-over" && st != "cutting-over" && st != "paused" && st != "held" {
		switch d.state {
		case "error":
			if d.roomOnly() {
				return roomWord
			}
			s := "Files in use"
			if d.failed > 0 {
				s = "Failed"
			}
			if d.running > 0 {
				s += " · copying"
			}
			return s
		case "syncing":
			return "Copying"
		case "waiting":
			return "Waiting"
		}
		if d.half() != "" {
			return halfWord
		}
		if rpBehind(j) {
			return "Behind"
		}
		if s := pending(d); s != "" {
			return s
		}
		return "In sync"
	}
	if d := j.mixed; d != nil && (st == "idle" || st == "new") {
		switch d.state {
		case "error":
			if d.roomOnly() {
				return roomWord
			}
			if d.failed == 0 {
				return "Files in use"
			}
			if d.running > 0 {
				return "Failed · copying"
			}
			return "Failed"
		case "syncing":
			return "Copying"
		case "waiting":
			return "Waiting"
		}
		if d.half() != "" {
			return halfWord
		}
		if !rpBehind(j) {
			return pending(d)
		}
	}
	return ""
}

// leftOut is vsLeftOut: the drives set to "Not copied", which stay on the old
// server (rule 741).
func (d *rpDrives) leftOut() string {
	if d == nil || d.plan == nil {
		return ""
	}
	var out []string
	for _, p := range d.plan.Pairs {
		if p.Dest == "" && !(p.System && d.plan.SystemMethod == "vhdx") {
			out = append(out, strings.TrimSuffix(p.Letter, ":")+":")
		}
	}
	switch len(out) {
	case 0:
		return ""
	case 1:
		return " " + out[0] + " is set to Not copied."
	}
	return " " + strings.Join(out, ", ") + " are set to Not copied."
}

// unproven is rpUnproven: the drives finished a copy, but the plan changed
// since, so no time is known until they are compared.
func (j RpJob) unproven() bool {
	r, st := j.Recovery, j.Status.State
	return r != nil && r.AgeSeconds < 0 && r.Hold != "" && !r.Stale && st != "cut-over" && st != "cutting-over" && !j.cutRuns
}

// filesMessage is rpJobStatusMessage's sentence for a files job.
func filesMessage(j RpJob) string {
	d := j.files
	at := "on " + d.dest + "."
	switch {
	case d.state == "error" && d.roomOnly():
		return d.firstError
	case d.state == "error" && d.failed > 0:
		s := "One or more drives failed to copy " + at
		if d.running > 0 {
			s += " Another drive is still copying."
		}
		return s
	case d.state == "error":
		return "Some files held open on the old server could not be copied yet."
	case d.state == "syncing" && !d.seeded:
		return "Copying drives as files " + at
	case d.state == "syncing" && d.rate >= 1024:
		return "Syncing changed files " + at
	case d.state == "syncing":
		return "Checking drives for changes " + at
	case d.seeded:
		if j.unproven() {
			return j.Recovery.Hold
		}
		out, who := d.leftOut(), "Every drive"
		if out != "" {
			who += " with a destination"
		}
		return who + " finished its first copy " + at + out
	}
	return "Waiting for the drives to copy as files " + at
}

func (j RpJob) rpoMinutes() int { return int(j.rpoLimit() / 60) }

// filesAdvice is rpJobAdvice for a files job.
func filesAdvice(j RpJob, bucket, password string, ended bool) string {
	d := j.files
	switch bucket {
	case "failing":
		if d.roomOnly() {
			return d.firstError
		}
		if d.failed == 0 {
			return rpPlural(d.failedFiles, "file") + " held open on the old server could not be copied while running. Open the job to inspect or retry the shadow copy."
		}
		s := ""
		if d.firstError != "" {
			s = "Error: " + sentence(d.firstError) + " "
		}
		s += "One or more drives did not finish copying."
		if d.running > 0 {
			s += " Another drive is still copying."
		}
		return s + " Open the job to see which drive needs attention."
	case "syncing":
		return "Drives are copying changes as files to " + d.dest + "."
	case "seeding":
		return "The drives are still copying as files. It is not ready to cut over until every drive finishes a clean first copy."
	case "behind":
		switch {
		case ended:
			return rpEndedWhy(j)
		case password != "":
			return "The drive copies wait for the password of " + password + ". Open the job and type it."
		case !d.seeded:
			return "Waiting for the first file copy of the drives to finish."
		case j.unproven():
			return j.Recovery.Hold
		}
		return "The oldest copied drive is " + rpAge(float64(d.oldestSec)) + " old, over the job's " + strconv.Itoa(j.rpoMinutes()) + "-minute recovery point limit."
	}
	return ""
}

// filesProgress is rpProgressCell for a files job; ok is false where the
// disk rounds' own progress shows.
func filesProgress(j RpJob) (p rpProgress, ok bool) {
	d, st := j.files, j.Status.State
	if label, msg := rpFileHold(j); label != "" && (d != nil || st == "paused") {
		return rpProgress{Hide: true, Word: label, Line: msg}, true
	}
	if d == nil || st == "cut-over" || st == "cutting-over" || st == "paused" || st == "held" {
		return p, false
	}
	b := func(v int64) string { return BytesShort(float64(v)) }
	run, bad, hard := d.running > 0 || d.state == "syncing", d.state == "error", d.state == "error" && d.failed > 0 && !d.roomOnly()
	half, comparison := d.half(), ""
	stop := !run && !bad && j.calledOff // rule 711
	if d.comparing != nil {
		comparison = "Comparison pending"
		if d.comparing.State == "running" {
			comparison = "Comparing files"
		}
	}
	p.Pct = d.pct
	// How much of the comparison is done isn't known, but what is there is,
	// and so is the file of a shadow copy (rule 670).
	snap := false
	if comparison != "" {
		p.Pct = 0
		if t := snapTelemetry(*d.comparing, d.at); t.active {
			snap, p.Pct = true, snapPct(t)
		}
	}
	switch {
	case hard:
		p.Tone = "danger"
	case bad:
		p.Tone = "warning"
	case run:
		p.Tone = "active"
	case half != "" || stop || rpJobBucket(j) == "behind":
		p.Tone = "warning"
	default:
		p.Tone = "good"
	}
	speed, eta := "", ""
	if d.rate >= 1024 {
		speed = BytesShort(d.rate) + "/s"
	}
	if comparison == "" && run && !d.seeded && d.writeRate >= 1024 && d.used > d.copied {
		eta = XferDuration(float64(d.used-d.copied) / d.writeRate)
	}
	switch {
	case bad:
		p.Line = "Files in use"
		if hard {
			p.Line = "Failed"
		} else if d.roomOnly() {
			p.Line = roomWord
		}
		if d.firstError != "" {
			p.Line += ": " + d.firstError
		}
		if d.running > 0 {
			p.Line += " (" + plural(d.running, "other drive") + " copying, " + strconv.Itoa(d.pct) + "%)"
		}
	case comparison != "":
		p.Line = d.comparing.Letter + ": " + comparison + ". " + b(d.comparing.DestUsed) + " already staged. The comparison skips matching files."
	case run && d.silent != nil:
		src := ""
		if d.plan != nil {
			src = d.plan.Source
		}
		p.Line = silentText(*d.silent, src, d.at)
	case run && d.seeded:
		p.Line = "Checking changes: " + b(d.copied) + " verified"
		if speed != "" {
			p.Line = "Syncing changes: " + b(d.copied) + " verified, " + speed
		}
	case run:
		p.Line = "Initial copy: " + strconv.Itoa(d.pct) + "%, " + b(d.copied) + " of " + b(d.used)
		if speed != "" {
			p.Line += ", " + speed
		}
		if eta != "" {
			p.Line += ", " + eta + " left"
		}
	case half != "":
		p.Line = half
	case d.seeded && stop:
		p.Line = "All " + plural(d.count(), "drive") + " copied. Their copies are stopped." + d.leftOut()
	case d.seeded && j.unproven():
		p.Line = j.Recovery.Hold
	case d.seeded:
		p.Line = "All " + plural(d.count(), "drive") + " copied. Ready to cut over." + d.leftOut()
	default:
		p.Line = "Waiting for the first file copy of the drives."
	}
	switch {
	case hard && d.running > 0:
		p.Word = "Drive copy failed · copying"
	case hard:
		p.Word = "Drive copy failed"
	case bad && d.roomOnly():
		p.Word = roomWord
	case bad:
		p.Word = rpPlural(d.failedFiles, "file") + " in use"
	case run && d.silent != nil:
		p.Word = "No answer"
	case snap:
		p.Word = "Copying open files"
	case comparison != "":
		p.Word = comparison
	case run && !d.seeded:
		p.Word = "Initial copy"
	case run && speed != "":
		p.Word = "Syncing changes"
	case run:
		p.Word = "Checking changes"
	case half != "":
		p.Word = halfWord
	case stop:
		p.Word = "Copies stopped"
	case d.seeded && j.unproven():
		p.Word = "Needs a comparison"
	case d.seeded:
		p.Word = "Ready to cut over"
	default:
		p.Word = "Waiting for the first copy"
	}
	if comparison != "" && !bad {
		if snap {
			t := snapTelemetry(*d.comparing, d.at)
			p.Keep = append(p.Keep, "file "+formatCount(t.file)+" of "+formatCount(t.files))
		}
		if d.comparing.DestUsed > 0 {
			p.Keep = append(p.Keep, b(d.comparing.DestUsed)+" there")
		}
	}
	if run {
		if comparison == "" {
			p.Keep = append(p.Keep, strconv.Itoa(d.pct)+"%")
			switch {
			case d.used <= 0:
			case d.seeded:
				p.Keep = append(p.Keep, b(d.copied)+" verified")
			default:
				p.Keep = append(p.Keep, b(d.copied)+" of "+b(d.used))
			}
		}
		if speed != "" {
			p.Keep = append(p.Keep, speed)
		}
		if eta != "" {
			p.Keep = append(p.Keep, eta+" left")
		}
	}
	return p, true
}

// noticeSeeded is rpNoticeSeeded: says once that a job's initial copy
// completed while the application watched.
func (r *Replicate) noticeSeeded() {
	first := r.seenSeeded == nil
	seen := map[string]bool{}
	var done []string
	for _, a := range r.agents() {
		for _, j := range a.Live.Jobs {
			key, now := a.ID+"|"+j.Spec.ID, rpSeeded(j)
			if was, known := r.seenSeeded[key]; !first && now && known && !was && j.Status.State != "cut-over" {
				done = append(done, j.Spec.Name+" on "+agentName(a))
			}
			// A copy that failed since does not make the next one the first.
			seen[key] = now || r.seenSeeded[key]
		}
	}
	r.seenSeeded = seen
	if len(done) == 0 || r.ctx == nil || r.ctx.UI == nil || r.ctx.UI.Notice == nil {
		return
	}
	each := "each job"
	if len(done) == 1 {
		each = "the job"
	}
	r.ctx.UI.Notice("Initial copy complete: "+strings.Join(done, ", ")+". Changes keep replicating. Open "+each+" to see its cutover readiness before a test failover or cutover.", false)
}
