package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// The drives step of a live cutover in parts (rule 296, 2026-12-16: a share
// check failed after the final copy of 42 million files had finished, and
// Continue the cutover copied and walked every file again for 45 minutes
// while production was down). Each drive's final copy and each check after
// it are recorded with the runner's record (livecut.json); Continue the
// cutover keeps a finished copy while the old server provably did not
// change, and runs again only the checks that failed or did not run.

// lcDriveMark is one drive's final copy as the drives step keeps it.
type lcDriveMark struct {
	Letter string `json:"letter"`
	// State: copying (first copy of this cutover), again (copied again,
	// Reason says why), copied (finished in this attempt), kept (finished
	// in an earlier attempt and kept, Reason is the evidence), failed.
	State    string    `json:"state"`
	CopiedAt time.Time `json:"copiedAt,omitempty"`
	Method   string    `json:"method,omitempty"` // journal or walk
	// Through is the old drive's change-journal position the copy covers;
	// nothing changed after it may be missed (vsFinalRun.Through).
	Through *vsCursor `json:"through,omitempty"`
	// CutoverAt is the old server's job cutover (services stopped) the
	// copy was made under; StoppedSeen is when this console saw it.
	CutoverAt   time.Time `json:"cutoverAt,omitempty"`
	StoppedSeen time.Time `json:"stoppedSeen,omitempty"`
	Reason      string    `json:"reason,omitempty"`
}

// lcCheck is one check after the final copy, with its evidence.
type lcCheck struct {
	ID     string    `json:"id"` // copy, permissions, shares
	Letter string    `json:"letter,omitempty"`
	Title  string    `json:"title"`
	State  string    `json:"state"` // pending, running, passed, failed
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at,omitempty"`
	// Kept: passed in an earlier attempt and not run again.
	Kept bool `json:"kept,omitempty"`
}

// lcCheckpoint is what the runner hands the drives step: when this run saw
// the old server's services stopped, what earlier attempts recorded, and
// where to record what this one does.
type lcCheckpoint struct {
	StoppedSeen time.Time
	Marks       []lcDriveMark
	Checks      []lcCheck
	// Accepted lists the findings a Continue anyway accepted (rule 299):
	// a part that finds exactly those again goes on.
	Accepted map[string]bool
	Save     func(marks []lcDriveMark, checks []lcCheck)
}

// lcCheckpointer is an optional part of lcOps: the drives step keeps its
// parts (lcWindowsOps).
type lcCheckpointer interface {
	SetCheckpoint(cp lcCheckpoint)
}

// lcCarryParts returns the drives step's parts of a stopped cutover of the
// same job and plan, for the next attempt; nil when nothing may carry.
func lcCarryParts(prev *lcView, agent, job string, sameBinding bool) (marks []lcDriveMark, checks []lcCheck) {
	if prev == nil || !sameBinding || prev.Done || prev.Running || prev.Agent != agent || prev.Job != job || !prev.RolledBack.IsZero() {
		return nil, nil
	}
	for _, s := range prev.Steps {
		if s.ID == "drives" {
			return append([]lcDriveMark(nil), s.Marks...), append([]lcCheck(nil), s.Checks...)
		}
	}
	return nil, nil
}

// lcKeepFinalCopy decides whether a drive's final copy from an earlier
// attempt still counts. It counts only when it finished after that attempt
// saw the old server's services stopped (rule 293), the old server's job is
// still cut over from that same stop (no recovery, rollback or new
// cutover since), none of the services it stops runs, the drive's record
// still holds that copy, and the old drive's change journal shows nothing
// changed since the position the copy covers. cutAt is the job's cutover
// time now (zero: not cut over); running lists stopped services seen
// running; quiet reads the journal from a position and returns how many
// paths changed, or why it could not tell. The text is the evidence when
// kept and the reason it is copied again otherwise.
func lcKeepFinalCopy(m lcDriveMark, p vsPair, cutAt time.Time, running []string, quiet func(vsCursor) (int, string)) (bool, string) {
	if m.State != "copied" && m.State != "kept" || m.CopiedAt.IsZero() {
		if m.State == "failed" && m.Reason != "" {
			return false, "its last copy did not finish (" + strings.TrimSuffix(m.Reason, ".") + ")"
		}
		return false, "its last copy did not finish"
	}
	if m.StoppedSeen.IsZero() || m.CopiedAt.Before(m.StoppedSeen) {
		return false, "the copy finished before the cutover saw the old server's services stopped"
	}
	if cutAt.IsZero() || m.CutoverAt.IsZero() || !cutAt.Equal(m.CutoverAt) {
		return false, "the old server's services were started again since the copy (its job is no longer stopped from the same cutover)"
	}
	if len(running) > 0 {
		return false, strings.Join(running, ", ") + " runs again on the old server"
	}
	if !p.FinalOK || !p.FinalAt.Equal(m.CopiedAt) {
		return false, "the drive's copy record changed since (another copy or a reset)"
	}
	if m.Through == nil || m.Through.ID == "" || m.Through.Next <= 0 {
		return false, "no change-journal position was recorded with the copy, so it cannot be shown that nothing changed since"
	}
	n, why := quiet(*m.Through)
	if why != "" {
		return false, "it could not be confirmed that nothing changed since: " + strings.TrimSuffix(why, ".")
	}
	if n > 0 {
		word := "paths"
		if n == 1 {
			word = "path"
		}
		return false, fmt.Sprintf("%d %s changed on the old server since the copy", n, word)
	}
	return true, "Copied at " + uiClock(m.CopiedAt) + ", kept: the old server's services stayed stopped and its change journal shows no change since"
}

// lcCountChanges counts the journal changes a pass would copy.
func lcCountChanges(changes []vsChange, system bool) int {
	n := 0
	for _, c := range changes {
		if c.Path == "" || vsFinalSkip(c.Path, system) {
			continue
		}
		n++
	}
	return n
}

// lcServicesRunning lists the services the cutover stops that run now.
func lcServicesRunning(states map[string]string, names []string) []string {
	var out []string
	for _, n := range names {
		if strings.EqualFold(states[strings.ToLower(n)], "running") {
			out = append(out, n)
		}
	}
	return out
}

// lcCheckTitle names a check in plain words.
func lcCheckTitle(id, letter string) string {
	switch id {
	case "copy":
		return "Every drive has its final copy"
	case "permissions":
		return "Ownership, access and auditing on " + strings.ToUpper(letter) + ":"
	case "shares":
		return "Shares and their permissions"
	}
	return id
}

// lcFinalChecks lists the checks of this attempt: the copy check always
// runs (it only reads the record); a drive's permissions check that passed
// is kept unless the drive was copied again; the shares check that passed
// is kept. files adds the files method's permissions and shares checks.
func lcFinalChecks(prev []lcCheck, letters []string, files bool, recopied map[string]bool) []lcCheck {
	passed := map[string]lcCheck{}
	for _, c := range prev {
		if c.State == "passed" {
			c.Title = lcCheckTitle(c.ID, c.Letter)
			passed[c.ID+"|"+strings.ToUpper(c.Letter)] = c
		}
	}
	out := []lcCheck{{ID: "copy", Title: lcCheckTitle("copy", ""), State: "pending"}}
	if !files {
		return out
	}
	sorted := append([]string(nil), letters...)
	sort.Strings(sorted)
	for _, l := range sorted {
		L := strings.ToUpper(l)
		if c, ok := passed["permissions|"+L]; ok && !recopied[L] {
			c.Kept = true
			out = append(out, c)
			continue
		}
		out = append(out, lcCheck{ID: "permissions", Letter: L, Title: lcCheckTitle("permissions", L), State: "pending"})
	}
	if c, ok := passed["shares|"]; ok {
		c.Kept = true
		out = append(out, c)
	} else {
		out = append(out, lcCheck{ID: "shares", Title: lcCheckTitle("shares", ""), State: "pending"})
	}
	return out
}

// lcCheckSet records a check's outcome in the list.
func lcCheckSet(checks []lcCheck, id, letter, state, detail string, at time.Time) []lcCheck {
	for i := range checks {
		if checks[i].ID == id && strings.EqualFold(checks[i].Letter, letter) {
			checks[i].State, checks[i].Detail, checks[i].At, checks[i].Kept = state, detail, at.UTC(), false
			return checks
		}
	}
	return append(checks, lcCheck{ID: id, Letter: strings.ToUpper(letter), Title: lcCheckTitle(id, letter), State: state, Detail: detail, At: at.UTC()})
}

// lcCheckNeeded says whether a check of the list has still to run.
func lcCheckNeeded(checks []lcCheck, id, letter string) bool {
	for _, c := range checks {
		if c.ID == id && strings.EqualFold(c.Letter, letter) {
			return c.State != "passed"
		}
	}
	return false
}

// lcMarkSet records a drive's mark in the list.
func lcMarkSet(marks []lcDriveMark, m lcDriveMark) []lcDriveMark {
	m.Letter = strings.ToUpper(m.Letter)
	for i := range marks {
		if strings.EqualFold(marks[i].Letter, m.Letter) {
			marks[i] = m
			return marks
		}
	}
	return append(marks, m)
}

// lcMarkOf finds a drive's mark.
func lcMarkOf(marks []lcDriveMark, letter string) (lcDriveMark, bool) {
	for _, m := range marks {
		if strings.EqualFold(m.Letter, letter) {
			return m, true
		}
	}
	return lcDriveMark{}, false
}

// lcMarkAfterCopy is a drive's mark once its final copy of this attempt
// ended: copied with what the copy covers, or failed with why.
func lcMarkAfterCopy(p vsPair, started, stoppedSeen, cutAt time.Time) lcDriveMark {
	m := lcDriveMark{Letter: strings.ToUpper(p.Letter), CutoverAt: cutAt, StoppedSeen: stoppedSeen}
	if !p.FinalOK || p.FinalAt.Before(started) {
		m.State = "failed"
		m.Reason = strings.TrimSpace(vmNonEmpty(p.Error, p.Note))
		if p.Full {
			m.Reason = "the volume it copies into is almost full"
		}
		return m
	}
	m.State, m.CopiedAt = "copied", p.FinalAt
	if f := p.FinalRun; f != nil && !f.StartedAt.Before(started) {
		m.Method = f.Method
		if f.Through != nil && f.Through.ID != "" {
			t := *f.Through
			m.Through = &t
		}
	}
	return m
}

// lcDrivesWithMarks adds what the drives step decided to the drives the
// page draws: a kept copy shows done with when it was copied, a drive copied
// again says why.
func lcDrivesWithMarks(drives []lcDrive, marks []lcDriveMark) []lcDrive {
	out := append([]lcDrive(nil), drives...)
	for i := range out {
		m, ok := lcMarkOf(marks, out[i].Letter)
		if !ok {
			continue
		}
		switch m.State {
		case "kept":
			out[i].Kept, out[i].CopiedAt, out[i].Again = true, m.CopiedAt, ""
			out[i].State, out[i].EtaSec, out[i].Error = "done", 0, ""
			if out[i].Method == "" {
				out[i].Method = m.Method
			}
		case "again":
			out[i].Again = m.Reason
		}
	}
	return out
}

// lcChecksFailText is the drives step's error when a check failed: what
// failed, what passed and is kept, and that Continue redoes only that.
func lcChecksFailText(checks []lcCheck, err error) string {
	var kept []string
	for _, c := range checks {
		if c.State == "passed" {
			title := lcCheckTitle(c.ID, c.Letter)
			kept = append(kept, strings.ToLower(title[:1])+title[1:])
		}
	}
	text := strings.TrimSuffix(err.Error(), ".") + "."
	if len(kept) > 0 {
		text += " Passed and kept: " + strings.Join(kept, "; ") + "."
	}
	return text + " Fix it, then choose Continue the cutover: drives whose copy is unchanged are kept and only what failed runs again."
}

// lcCheckPassedIn says whether a check passed in the list.
func lcCheckPassedIn(checks []lcCheck, id, letter string) bool {
	for _, c := range checks {
		if c.ID == id && strings.EqualFold(c.Letter, letter) {
			return c.State == "passed"
		}
	}
	return false
}

// lcHadFinalCopy says whether an earlier attempt finished a final copy of
// the drive (its changes then need a permissions check too).
func lcHadFinalCopy(marks []lcDriveMark, letter string) bool {
	m, ok := lcMarkOf(marks, letter)
	return ok && (m.State == "copied" || m.State == "kept")
}

// lcCopyEvidence says what the copy check found: each drive copied now or
// kept from an earlier attempt, and when.
func lcCopyEvidence(marks []lcDriveMark) string {
	var parts []string
	for _, m := range marks {
		name := strings.ToUpper(m.Letter) + ":"
		switch m.State {
		case "kept":
			parts = append(parts, name+" kept (copied at "+uiClock(m.CopiedAt)+")")
		case "copied":
			parts = append(parts, name+" copied at "+uiClock(m.CopiedAt))
		}
	}
	if len(parts) == 0 {
		return "Every drive has its final copy."
	}
	return strings.Join(parts, "; ") + "."
}

// vsPairOf finds a drive of the plan.
func vsPairOf(plan *vsPlan, letter string) (vsPair, bool) {
	if plan == nil {
		return vsPair{}, false
	}
	for _, p := range plan.Pairs {
		if strings.EqualFold(p.Letter, letter) {
			return p, true
		}
	}
	return vsPair{}, false
}

// lcDrivesWithChecks puts each drive's permission check (rule 300) on its
// card: its state and what it says (the live count while it runs).
func lcDrivesWithChecks(drives []lcDrive, checks []lcCheck) []lcDrive {
	out := append([]lcDrive(nil), drives...)
	for i := range out {
		for _, c := range checks {
			if c.ID == "permissions" && strings.EqualFold(c.Letter, out[i].Letter) {
				out[i].PermissionsState, out[i].Permissions = c.State, c.Detail
			}
		}
	}
	return out
}
