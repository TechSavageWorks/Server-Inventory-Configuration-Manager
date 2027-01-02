package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Rule 734: a server that shuts itself down after its last round (a move whose
// disks go to another computer) sends that round again until nothing new is
// there. What was saved after the round began, until the server went off, was
// lost without a word: 50 seconds in the lab.

const (
	// replOffSoonest leaves every console one poll to see the finished
	// cutover before the server goes off. Without any such read it waits for
	// the whole shutdownDelay.
	replOffSoonest = replPollInterval + 2*time.Second
	// replLateFor is how long the agent reads on after the shutdown request.
	replLateFor = 3 * time.Minute
	// replLateMax bounds the names kept with the job.
	replLateMax = 300
)

// replLookDrive is a drive of the job's disks with the position of its change
// journal before a round began.
type replLookDrive struct {
	Letter string
	System bool
	Mark   vsCursor
}

// replChangeLooker is a platform that can name what changed on its drives.
type replChangeLooker interface {
	LookMarks(disks []string) []replLookDrive
	// LookChanges has the changes since the drive's mark, or why not.
	LookChanges(ctx context.Context, d replLookDrive) ([]vsChange, string)
}

// replGoneLooker is a platform that can say whether a changed file was deleted
// since (rule 748).
type replGoneLooker interface{ LookGone(path string) bool }

// replGoneMax bounds how many files are looked at one by one.
const replGoneMax = 2000

// replLate is what changed on the old server since its last round began. It is
// replaced, never changed in place.
type replLate struct {
	Since time.Time `json:"since"`
	Names []string  `json:"names,omitempty"` // the first replLateMax
	Count int       `json:"count,omitempty"`
	Why   string    `json:"why,omitempty"` // nothing could be read, or the round was not repeated
}

// replRepeatsLast says whether a job's last round is made again before the
// server shuts itself down. A reviewed or returning cutover is made once.
func replRepeatsLast(job *replJob, spec replJobSpec) bool {
	return spec.ShutdownAfterCutover && len(spec.Disks) > 0 && !spec.FilesOnly && !spec.ReviewOnInterrupt && spec.ReturnID == "" && job.boot == nil
}

// replLooksLate says whether the agent tells what changed since a job's last
// round: also for a cutover that the new server runs, which asks for the
// shutdown itself (rule 735).
func replLooksLate(job *replJob, spec replJobSpec) bool {
	return len(spec.Disks) > 0 && !spec.FilesOnly && !spec.ReviewOnInterrupt && spec.ReturnID == "" && job.boot == nil
}

func (a *replAgent) lookMarks(spec replJobSpec) []replLookDrive {
	looker, ok := a.platform.(replChangeLooker)
	if !ok {
		return nil
	}
	var disks []string
	for _, d := range spec.Disks {
		disks = append(disks, d.Source)
	}
	return looker.LookMarks(disks)
}

// lookLate names what changed since the marks. ending leaves out what programs
// write on the Windows drive when they stop. It is nil when nothing can tell.
func (a *replAgent) lookLate(ctx context.Context, drives []replLookDrive, since time.Time, ending bool) *replLate {
	looker, ok := a.platform.(replChangeLooker)
	if !ok || len(drives) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	late := &replLate{Since: since.UTC()}
	// What people miss first: data drives before the Windows drive, and logs
	// and temporary files last (rule 740).
	var first, last []string
	drives = append([]replLookDrive(nil), drives...)
	sort.SliceStable(drives, func(i, j int) bool { return !drives[i].System && drives[j].System })
	for _, d := range drives {
		changes, why := looker.LookChanges(ctx, d)
		if why != "" {
			late.Why = strings.ToUpper(d.Letter) + ": " + why
			continue
		}
		perms, _, names := lcLookSet(changes, d.System)
		for _, rel := range perms {
			if rel != "" && !containsFold(names, rel) && !lcLookOwn(rel, d.System) {
				names = append(names, rel)
			}
		}
		for _, rel := range names {
			if ending && lcLookQuiet(rel, d.System) {
				continue
			}
			name := strings.ToUpper(d.Letter) + `:\` + rel
			if looks, ok := looker.(replGoneLooker); ok && late.Count < replGoneMax && looks.LookGone(name) {
				continue // deleted since: nothing that anyone can miss
			}
			late.Count++
			if replLateMinor(name) {
				last = append(last, name)
			} else {
				first = append(first, name)
			}
		}
	}
	late.Names = append(first, last...)
	if len(late.Names) > replLateMax {
		late.Names = late.Names[:replLateMax:replLateMax]
	}
	return late
}

// replLateMinor says whether a late file is a log, a temporary file or a
// program's own: it is named after the others.
func replLateMinor(path string) bool {
	p := cfNorm(path)
	if cfNoise(p) {
		return true
	}
	for _, o := range cfOwners {
		if o.noise && o.match(p) {
			return true
		}
	}
	return false
}

// replLateList is every name kept, one a line, or nil when the text has them.
func replLateList(late *replLate) []string {
	if late == nil || late.Count <= 5 || len(late.Names) <= 5 {
		return nil
	}
	list := append([]string(nil), late.Names...)
	if more := late.Count - len(list); more > 0 {
		list = append(list, fmt.Sprintf("and %d more", more))
	}
	return list
}

// replUsualRound is how many seconds the job's last ordinary round took, or
// its last one of any kind.
func replUsualRound(status replJobStatus) float64 {
	for i := len(status.RecentRounds) - 1; i >= 0; i-- {
		if r := status.RecentRounds[i]; !r.Final && r.Kind == "sync" && r.Status != "failed" {
			return r.DurationSeconds
		}
	}
	return status.LastDuration
}

// replRoundAgain says whether the last round is made once more. done is how
// many repeats there were, spent how long they took so far, age how long ago
// the last round began. The first one doesn't ask what changed, because a file
// that stays open has no record of what is written to it. tell says why a
// needed one is left out.
func replRoundAgain(done int, spent, age time.Duration, usual float64, late *replLate) (again bool, tell string) {
	fresh := age >= 0 && age <= lcLastDisksFresh
	switch {
	case done == 0 && !fresh:
	case late != nil && late.Count > 0 && done < lcLookRounds && spent < lcLookWait:
	default:
		return false, ""
	}
	if usual > lcLookWait.Seconds() {
		return false, "the last round was not made again, because a round takes about " + lcDurationText(int(usual))
	}
	return true, ""
}

// replLateText tells what can be missing on the new server, or "".
func replLateText(late *replLate) string {
	if late == nil || late.Count == 0 && late.Why == "" {
		return ""
	}
	from := uiClock(late.Since)
	if late.Count == 0 {
		return "What was saved on this server after " + from + " can be missing in the copy (" + late.Why + "). "
	}
	names := late.Names
	if len(names) > 5 {
		names = names[:5]
	}
	text := "Saved on this server after " + from + ", while or after its last changes were sent, so it can be missing in the copy: " + strings.Join(names, ", ")
	if more := late.Count - len(names); more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text + ". This server still has it. "
}

// noteLateLocked keeps what came late with the job, in its message and in one
// alert whose text follows. Caller holds a.mu.
func (a *replAgent) noteLateLocked(job *replJob, base string, late *replLate) bool {
	old := job.status.Late
	if old != nil && !strings.Contains(job.status.Message, replLateText(old)) {
		old = nil // kept by the round, not told yet
	}
	if late == nil || old != nil && old.Count == late.Count && old.Why == late.Why && old.Since.Equal(late.Since) {
		return false
	}
	if late.Why != "" && late.Count == 0 && old != nil && old.Count > 0 {
		return false // a later look that failed takes nothing back
	}
	if old != nil && old.Since.Equal(late.Since) && late.Count < old.Count {
		return false // the same journal, read with fewer names
	}
	job.status.Late = late
	text := replLateText(late)
	job.status.Message = base + text
	if text == "" {
		return true
	}
	text = strings.TrimSpace(text)
	for i := range a.alerts {
		if x := &a.alerts[i]; x.Job == job.spec.ID && x.Kind == replLateAlert && !x.Cleared {
			x.Text = text
			return true
		}
	}
	a.alertLocked(job, "warning", replLateAlert, text)
	return true
}

const replLateAlert = "late-changes"

// queueOwnShutdownLocked shuts the server down after its cutover, at most limit
// from now and sooner once a console read that it finished, and names what still changes until it is off.
// Caller holds a.mu.
func (a *replAgent) queueOwnShutdownLocked(job *replJob, drives []replLookDrive, since time.Time, base string, limit time.Duration) {
	job.shutdownRequested = true
	id, at := job.spec.ID, job.status.CutoverAt
	current := func() bool {
		return !a.stopping && a.jobs[id] == job && !a.moved[id] && job.status.State == replStateCutDone && job.status.CutoverAt.Equal(at)
	}
	look := func(ending bool) bool {
		late := a.lookLate(context.Background(), drives, since, ending)
		a.mu.Lock()
		defer a.mu.Unlock()
		if !current() {
			return false
		}
		a.noteLateLocked(job, base, late)
		return true
	}
	saved := time.Now()
	go func() {
		for {
			spent := time.Since(saved)
			a.mu.Lock()
			read := a.jobsRead.After(saved)
			a.mu.Unlock()
			if spent >= limit || read && spent >= replOffSoonest {
				break
			}
			if !look(false) {
				return
			}
			wait := limit - spent
			if wait > time.Second {
				wait = time.Second
			}
			time.Sleep(wait)
		}
		if late := a.lookLate(context.Background(), drives, since, false); late != nil {
			a.mu.Lock()
			if current() {
				a.noteLateLocked(job, base, late)
				if late.Count > 0 {
					a.logLocked(job, "Saved on this server after its last round began at %s: %s", uiClock(since), strings.Join(late.Names, ", "))
				}
				a.saveLocked()
			}
			a.mu.Unlock()
		}
		a.shutDownNow(job, id, at)
		for until := time.Now().Add(replLateFor); len(drives) > 0 && time.Now().Before(until); time.Sleep(time.Second) {
			if !look(true) {
				return
			}
		}
	}()
}

// replLateOld is replLateText as another computer says it.
func replLateOld(late *replLate) string {
	return strings.NewReplacer("on this server", "on the old server", "This server still has it", "The old server still has it").Replace(replLateText(late))
}

// acLateRows is the after-cutover report's row for what was saved on the old
// server after its last round began.
func acLateRows(late *replLate) []acCheck {
	text := replLateOld(late)
	if text == "" {
		return nil
	}
	if late.Count > 0 {
		text += "To get one of these back, start the old server without its network and copy it from there."
	}
	return []acCheck{{ID: "left-behind", Area: "identity", Name: "Changed on the old server after its last copy", Result: "warn", Evidence: strings.TrimSpace(text), List: replLateList(late)}}
}

func acHas(checks []acCheck, id string) bool {
	for _, c := range checks {
		if c.ID == id {
			return true
		}
	}
	return false
}
