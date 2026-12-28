package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Finish the move (rule 310). After a files-method live target move (rule
// 215) the target keeps the way back: its own old Windows in
// `C:\Before move <time>`, the swap's Windows Recovery image in
// `C:\SIMMSwap`, the swap's one-time boot entry and the swap's records in
// `C:\Moved server`. "Finish the move" removes them, so the space comes back
// and nothing can start the swap again, and closes the job. It removes the
// way back ("Switch replacement back", rule 292), so it runs only when a
// person asks for it (a tick box in the dialog) or, when the job's setting
// is on, by itself N days after the cutover once the moved server's own
// after-move checks (rule 309) pass. The agent in the moved server does the
// work in Go: file deletion and bcdedit only, no PowerShell or WMI.

const (
	fmActFinish     = "finish-move"
	fmActAfterPref  = "finish-move-after:"
	fmMaxAfterDays  = 90
	fmJournalFolder = "swap-journal.json"
)

// fmRow is one line of the finish's result, Pass/Review/Fail with evidence
// (rule 207).
type fmRow struct {
	Name     string `json:"name"`
	Result   string `json:"result"` // pass, review, fail
	Evidence string `json:"evidence"`
}

// fmStatus is the job's Finish the move state, kept in the job's status on
// the moved server's agent.
type fmStatus struct {
	// AfterDays turns on the timed finish: N days after the cutover, once
	// the after-move checks pass. 0 is off.
	AfterDays  int       `json:"afterDays,omitempty"`
	DueAt      time.Time `json:"dueAt,omitempty"`
	Running    bool      `json:"running,omitempty"`
	By         string    `json:"by,omitempty"` // person or timer
	StartedAt  time.Time `json:"startedAt,omitempty"`
	FinishedAt time.Time `json:"finishedAt,omitempty"`
	Result     string    `json:"result,omitempty"`
	Rows       []fmRow   `json:"rows,omitempty"`
	// Waiting says why the timed finish has not run yet.
	Waiting string `json:"waiting,omitempty"`
}

// fmDone: the move was finished and nothing is left to remove.
func (f *fmStatus) fmDone() bool {
	return f != nil && !f.Running && !f.FinishedAt.IsZero() && f.Result == "pass"
}

// fmBoot finds and removes the swap's boot entries. Find returns none (no
// error) when they are already gone.
type fmBoot interface {
	Find(root string) ([]string, error)
	Delete(entry string) error
}

type fmNoBoot struct{}

func (fmNoBoot) Find(string) ([]string, error) { return nil, nil }
func (fmNoBoot) Delete(string) error           { return nil }

// fmRemove removes one file or empty folder. finishmove_windows.go makes it
// take over what Windows refuses (read-only, TrustedInstaller-owned files of
// the old Windows).
var fmRemove = os.Remove

// fmIsLink: a link or other reparse point is removed itself, never followed.
var fmIsLink = func(path string, info os.FileInfo) bool {
	return info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0
}

// fmRemoveTree removes path and everything under it without following links.
// It carries on past failures and returns how many were removed, how many
// were not and the first error.
func fmRemoveTree(path string) (removed, left int, first error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 1, err
	}
	if info.IsDir() && !fmIsLink(path, info) {
		entries, err := os.ReadDir(path)
		if err != nil && first == nil {
			first = err
		}
		for _, e := range entries {
			r, l, err := fmRemoveTree(filepath.Join(path, e.Name()))
			removed += r
			left += l
			if err != nil && first == nil {
				first = err
			}
		}
	}
	if err := fmRemove(path); err != nil && !os.IsNotExist(err) {
		left++
		if first == nil {
			first = err
		}
		return removed, left, first
	}
	return removed + 1, left, first
}

// fmBeforeName: the swap journal's folder of the computer's own old files
// is one plain folder at the root.
func fmBeforeName(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "before move ") && !strings.ContainsAny(name, `\/:`) && !strings.Contains(name, "..")
}

// fmLeftovers are the swap's own records in the Moved server folder; they
// go with the finish. Anything else there is kept and named.
func fmLeftover(name string) bool {
	low := strings.ToLower(name)
	switch low {
	case "swap.json", "swap-done.json", "swap-failed.json", "swap-result.json", "swap-journal.json", "swap.log",
		"undo-done.json", "undo-failed.json", "undo-result.json", "undo-journal.json":
		return true
	}
	return strings.HasSuffix(low, ".json.tmp")
}

// fmFinish finishes the move on root (the moved server's system volume, like
// `C:\`). It refuses, changing nothing, when this Windows was not swapped in
// by the files method, the swap was undone, or a switch back is waiting.
func fmFinish(root string, boot fmBoot, log func(string)) ([]fmRow, string) {
	if log == nil {
		log = func(string) {}
	}
	if boot == nil {
		boot = fmNoBoot{}
	}
	moved := filepath.Join(root, vsStageFolderName)
	journalPath := filepath.Join(moved, fmJournalFolder)
	fail := func(text string) ([]fmRow, string) {
		log("Finish the move did not start: " + text)
		return []fmRow{{Name: "Ready to finish", Result: "fail", Evidence: text}}, "fail"
	}
	data, err := os.ReadFile(journalPath)
	if err != nil {
		return fail("This computer was not swapped in by the files method (no " + journalPath + "), so there is nothing to finish here.")
	}
	var j swapJournal
	if json.Unmarshal(data, &j) != nil || !sfMarkerPattern.MatchString(j.Marker) {
		return fail("The swap's journal (" + journalPath + ") could not be read, so nothing was removed.")
	}
	switch j.Phase {
	case "done", "finishing":
	case "undone":
		return fail("The swap was undone: this is the computer's own Windows, so nothing was removed.")
	default:
		return fail("The swap did not finish (" + j.Phase + "), so nothing was removed.")
	}
	if !fmBeforeName(j.Before) {
		return fail("The swap's journal does not name a \"Before move\" folder, so nothing was removed.")
	}
	if _, err := os.Stat(filepath.Join(moved, "undo.json")); err == nil {
		return fail("A switch back to the computer's own Windows is waiting for the next restart. Let it run, or restart first; nothing was removed.")
	}
	if _, err := os.Stat(filepath.Join(root, "Windows", "System32", "config", "SYSTEM")); err != nil {
		return fail("The running Windows was not found at " + filepath.Join(root, "Windows") + ", so nothing was removed.")
	}
	if j.Phase != "finishing" {
		j.Phase = "finishing"
		if err := swapWriteJSON(journalPath, j); err != nil {
			return fail("The swap's journal could not be marked as finishing (" + err.Error() + "), so nothing was removed.")
		}
	}
	log("Finishing the move on " + root + ": the way back is being removed.")
	var rows []fmRow
	allPass := true
	add := func(r fmRow) {
		rows = append(rows, r)
		if r.Result != "pass" {
			allPass = false
		}
		log(r.Name + ": " + r.Result + ". " + r.Evidence)
	}

	// 1. The swap's boot entries, so nothing starts the swap again.
	entries, err := boot.Find(root)
	switch {
	case err != nil:
		add(fmRow{Name: "Swap boot entry", Result: "review", Evidence: "The boot entries could not be read (" + err.Error() + "); the swap's entry may still be there."})
	case len(entries) == 0:
		add(fmRow{Name: "Swap boot entry", Result: "pass", Evidence: "No \"Moved server (swap files)\" boot entry is left."})
	default:
		var gone, kept []string
		for _, e := range entries {
			if err := boot.Delete(e); err != nil {
				kept = append(kept, e+" ("+err.Error()+")")
			} else {
				gone = append(gone, e)
			}
		}
		if len(kept) > 0 {
			add(fmRow{Name: "Swap boot entry", Result: "review", Evidence: "Not removed: " + strings.Join(kept, ", ") + "."})
		} else {
			add(fmRow{Name: "Swap boot entry", Result: "pass", Evidence: "Removed " + strings.Join(gone, ", ") + "."})
		}
	}

	// 2. The computer's own old Windows.
	before := filepath.Join(root, j.Before)
	add(fmTreeRow("Old Windows of this computer", before))

	// 3. The swap's Windows Recovery files (3.6.7 at the root, earlier
	// versions in the stage).
	swapRow := fmTreeRow("Swap recovery files", filepath.Join(root, "SIMMSwap"))
	if old := filepath.Join(moved, "Swap"); fmExists(old) {
		r := fmTreeRow("Swap recovery files", old)
		if r.Result != "pass" {
			swapRow = r
		} else {
			swapRow.Evidence += " " + r.Evidence
		}
	}
	add(swapRow)

	// 4. The Moved server folder: only once everything above went, so a
	// finish that stopped part way can run again from its journal.
	if !allPass {
		add(fmRow{Name: "Moved server folder", Result: "review", Evidence: "Kept, with the swap's journal, so Finish the move can run again for what is left."})
	} else {
		add(fmMovedFolderRow(moved))
	}
	if others := fmOtherBefore(root, j.Before); len(others) > 0 {
		add(fmRow{Name: "Other old folders", Result: "review", Evidence: "Not removed, because this move did not make them: " + strings.Join(others, ", ") + ". Delete them by hand when they are not needed."})
	}
	result := "pass"
	for _, r := range rows {
		if r.Result == "fail" {
			result = "fail"
		} else if r.Result == "review" && result == "pass" {
			result = "review"
		}
	}
	if result == "pass" {
		log("The move is finished: the way back was removed and the job is closed.")
	}
	return rows, result
}

func fmExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func fmTreeRow(name, path string) fmRow {
	if !fmExists(path) {
		return fmRow{Name: name, Result: "pass", Evidence: path + " is not there (already removed)."}
	}
	removed, left, err := fmRemoveTree(path)
	if left == 0 && !fmExists(path) {
		return fmRow{Name: name, Result: "pass", Evidence: fmt.Sprintf("Removed %s (%d items).", path, removed)}
	}
	why := ""
	if err != nil {
		why = " First problem: " + err.Error() + "."
	}
	return fmRow{Name: name, Result: "review", Evidence: fmt.Sprintf("%d items in %s could not be removed (%d were).%s Run Finish the move again, or delete what is left by hand.", left, path, removed, why)}
}

// fmMovedFolderRow removes the swap's records and empty folders from the
// Moved server folder, then the folder itself when nothing else is there.
func fmMovedFolderRow(moved string) fmRow {
	if !fmExists(moved) {
		return fmRow{Name: "Moved server folder", Result: "pass", Evidence: moved + " is not there."}
	}
	var keep []string
	var sweep func(dir string, top bool) bool // reports empty
	sweep = func(dir string, top bool) bool {
		entries, err := os.ReadDir(dir)
		if err != nil {
			keep = append(keep, dir)
			return false
		}
		empty := true
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			info, err := os.Lstat(p)
			switch {
			case err != nil:
				empty = false
			case info.IsDir() && !fmIsLink(p, info):
				if sweep(p, false) && fmRemove(p) == nil {
					continue
				}
				empty = false
			case top && fmLeftover(e.Name()):
				if fmRemove(p) != nil {
					keep = append(keep, p)
					empty = false
				}
			default:
				keep = append(keep, p)
				empty = false
			}
		}
		return empty
	}
	if sweep(moved, true) && fmRemove(moved) == nil {
		return fmRow{Name: "Moved server folder", Result: "pass", Evidence: "Removed " + moved + "."}
	}
	sort.Strings(keep)
	more := ""
	if len(keep) > 5 {
		more = fmt.Sprintf(" and %d more", len(keep)-5)
		keep = keep[:5]
	}
	return fmRow{Name: "Moved server folder", Result: "review", Evidence: "Kept " + moved + ", because it still holds files the swap did not make: " + strings.Join(keep, ", ") + more + "."}
}

// fmOtherBefore lists other "Before move" folders at the root.
func fmOtherBefore(root, mine string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && fmBeforeName(e.Name()) && !strings.EqualFold(e.Name(), mine) {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	return out
}

// fmParseAfter reads the timed finish setting from an action.
func fmParseAfter(action string) (int, bool, error) {
	if !strings.HasPrefix(action, fmActAfterPref) {
		return 0, false, nil
	}
	days, err := strconv.Atoi(strings.TrimPrefix(action, fmActAfterPref))
	if err != nil || days < 0 || days > fmMaxAfterDays {
		return 0, true, fmt.Errorf("finish the move by itself takes 0 (off) to %d days", fmMaxAfterDays)
	}
	return days, true, nil
}

// fmDue says whether the timed finish should start now and, when not, why
// it waits (empty when the timer is off or the move is finished). health is
// the moved server's own after-move checks (rule 309).
func fmDue(f *fmStatus, now time.Time, health *mfHealth) (bool, string) {
	if f == nil || f.AfterDays <= 0 || f.Running || f.fmDone() {
		return false, ""
	}
	if !f.FinishedAt.IsZero() {
		// A finish that did not fully pass is never retried by itself
		// (rule 9): a person looks at what is left.
		return false, "Finish the move ran " + uiWhen(f.FinishedAt) + " and left something to look at, so it does not run again by itself."
	}
	if now.Before(f.DueAt) {
		return false, "Finishes by itself " + uiWhen(f.DueAt) + " once the after-move checks pass."
	}
	switch {
	case health == nil:
		return false, "Waiting for the moved server's after-move checks before finishing by itself."
	case !strings.EqualFold(health.Result, "pass"):
		return false, "Not finished by itself: the after-move checks are " + orText(health.Result, "not done") + ". Fix what they show, or finish the move by hand."
	}
	return true, ""
}

// fmSetAfter applies the timed finish setting; cutAt is the cutover time.
func fmSetAfter(f *fmStatus, days int, cutAt, now time.Time) *fmStatus {
	if f == nil {
		f = &fmStatus{}
	}
	c := *f
	c.AfterDays = days
	c.DueAt = time.Time{}
	c.Waiting = ""
	if days > 0 {
		from := cutAt
		if from.IsZero() {
			from = now
		}
		c.DueAt = from.Add(time.Duration(days) * 24 * time.Hour)
	}
	return &c
}

// fmMoveHealth reads the moved server's own after-move checks (rule 309);
// finishmove_windows.go sets it.
var fmMoveHealth = func() *mfHealth { return nil }

// replMoveFinisher is the platform part of Finish the move.
type replMoveFinisher interface {
	FinishMove(log func(string)) ([]fmRow, string)
}

// fmRunsFromCopyText: a moved server that runs from a virtual disk copy (VHD
// boot) has no files swap to finish; Make it permanent moves it onto the
// computer's own disk and removes the way back (rule 346).
const fmRunsFromCopyText = "This moved server runs from a virtual disk copy, not a files swap, so there is no swap to finish. Make it permanent moves it onto this computer's own disk and removes the way back: choose Make it permanent."

var errFmNotMoved = errors.New("this computer is not the moved server of this job, so there is nothing to finish here")

// fmConsoleRefusal says why the console does not send a finish action.
func fmConsoleRefusal(action string, confirmed bool, days int, st lmState) string {
	switch {
	case action != "finish" && action != "after":
		return "Unknown action."
	case !st.Answering:
		return "Nothing answers at the server's address. Check the moved server (the target) and try again."
	case !st.Moved:
		return "The computer answering is not the moved server, so there is nothing to finish there."
	case st.JobState != replStateCutDone:
		return "The moved server does not show this job as cut over, so the move cannot be finished yet."
	case st.RunsFromCopy:
		return fmRunsFromCopyText
	case action == "finish" && !confirmed:
		return "Tick that you understand the way back is removed, then try again."
	case action == "after" && (days < 0 || days > fmMaxAfterDays):
		return fmt.Sprintf("Choose 0 (off) to %d days.", fmMaxAfterDays)
	}
	return ""
}
