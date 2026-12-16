package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The one-time swap that makes the moved server's staged files this
// computer's own (rule 215). Windows Recovery starts this program as
// `--swap-system <marker>` from a copy of its own image; it finds the volume
// whose `Moved server\swap.json` names that marker, moves everything at the
// volume's root (but the boot files and the stage) into `Before move <time>`,
// moves the staged files to the root and keeps a journal so a swap that stops
// part way finishes or is put back at the next try. It only renames on that
// one volume: it never copies, deletes or formats.

type swapPlan struct {
	Marker     string `json:"marker"`
	Stage      string `json:"stage"`
	Folder     string `json:"folder"`
	PreparedAt string `json:"preparedAt,omitempty"`
	Computer   string `json:"computer,omitempty"`
	// Entry is the swap's own one-time boot entry (rule 292): the swap arms
	// it again while it moves, so a power cut part way starts the swap
	// again instead of a half-swapped Windows, and an undo uses it.
	Entry string `json:"entry,omitempty"`
}

type swapMove struct {
	From string `json:"from"`
	To   string `json:"to"`
	Done bool   `json:"done,omitempty"`
}

type swapJournal struct {
	Marker string `json:"marker"`
	Before string `json:"before"`
	// Stage is the stage folder's letter, so an undo knows where the moved
	// server's files go back to.
	Stage string     `json:"stage,omitempty"`
	Phase string     `json:"phase"`
	Moves []swapMove `json:"moves"`
}

type swapResult struct {
	OK              bool      `json:"ok"`
	Marker          string    `json:"marker"`
	Root            string    `json:"root"`
	Before          string    `json:"before,omitempty"`
	Moved           int       `json:"moved"`
	Error           string    `json:"error,omitempty"`
	RolledUp        bool      `json:"putBack,omitempty"`
	At              time.Time `json:"at"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds,omitempty"`
}

// swapKeep: names at the volume's root that stay where they are, on both
// sides: this computer's boot files and recovery, and the swap's own folders.
var swapKeep = map[string]bool{
	"system volume information": true, "$recycle.bin": true, "recovery": true,
	"bootmgr": true, "bootnxt": true, "boot": true, "efi": true,
	"simmswap": true,
}

var swapStagePattern = regexp.MustCompile(`^[A-Za-z]$`)

func swapKept(name string) bool {
	low := strings.ToLower(name)
	return swapKeep[low] || low == strings.ToLower(vsStageFolderName) || strings.HasPrefix(low, "before move ")
}

// swapFindRoot returns the root (like `D:\`) whose stage names marker.
func swapFindRoot(roots []string, marker string) (string, *swapPlan) {
	for _, root := range roots {
		plan, err := swapReadPlan(root)
		if err == nil && plan.Marker == marker {
			return root, plan
		}
	}
	return "", nil
}

func swapReadPlan(root string) (*swapPlan, error) {
	data, err := os.ReadFile(filepath.Join(root, vsStageFolderName, "swap.json"))
	if err != nil {
		return nil, err
	}
	var p swapPlan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if !sfMarkerPattern.MatchString(p.Marker) || !swapStagePattern.MatchString(p.Stage) || (p.Folder != "" && p.Folder != vsStageFolderName) {
		return nil, errors.New("swap.json is not one this application wrote")
	}
	return &p, nil
}

func swapWriteJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	temp := path + ".tmp"
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	_ = os.Remove(path)
	return os.Rename(temp, path)
}

// swapSystem does the swap on root for marker. log gets one line per step.
func swapSystem(root, marker string, now time.Time, log func(string)) swapResult {
	if log == nil {
		log = func(string) {}
	}
	wallStart := time.Now()
	res := swapResult{Marker: marker, Root: root, At: now.UTC(), StartedAt: now.UTC()}
	moved := filepath.Join(root, vsStageFolderName)
	journalPath := filepath.Join(moved, "swap-journal.json")
	finish := func(err error) swapResult {
		if err != nil {
			res.Error = err.Error()
			log("The swap did not finish: " + res.Error)
		}
		elapsed := time.Since(wallStart)
		if elapsed < 0 {
			elapsed = 0
		}
		res.At = now.UTC().Add(elapsed)
		res.DurationSeconds = elapsed.Seconds()
		res.OK = err == nil
		_ = swapWriteJSON(filepath.Join(moved, "swap-result.json"), res)
		name := "swap-done.json"
		if err != nil {
			name = "swap-failed.json"
		}
		if _, statErr := os.Stat(filepath.Join(moved, "swap.json")); statErr == nil {
			_ = os.Remove(filepath.Join(moved, name))
			_ = os.Rename(filepath.Join(moved, "swap.json"), filepath.Join(moved, name))
		}
		return res
	}
	plan, err := swapReadPlan(root)
	if err != nil || plan.Marker != marker {
		return finish(errors.New("this volume's swap.json does not name this swap"))
	}
	stage := filepath.Join(moved, strings.ToUpper(plan.Stage))
	var j swapJournal
	if data, readErr := os.ReadFile(journalPath); readErr == nil && json.Unmarshal(data, &j) == nil && j.Marker == marker && j.Phase == "moving" {
		log("Finishing a swap that stopped part way.")
	} else {
		if _, err := os.Stat(filepath.Join(stage, "Windows", "System32", "config", "SYSTEM")); err != nil {
			return finish(fmt.Errorf("the staged files in %s hold no Windows; nothing was moved", stage))
		}
		j = swapJournal{Marker: marker, Before: "Before move " + now.Local().Format("2006-01-02 1504"), Stage: strings.ToUpper(plan.Stage), Phase: "moving"}
		before := filepath.Join(root, j.Before)
		rootEntries, err := os.ReadDir(root)
		if err != nil {
			return finish(err)
		}
		for _, e := range rootEntries {
			if swapKept(e.Name()) {
				continue
			}
			j.Moves = append(j.Moves, swapMove{From: filepath.Join(root, e.Name()), To: filepath.Join(before, e.Name())})
		}
		stageEntries, err := os.ReadDir(stage)
		if err != nil {
			return finish(err)
		}
		for _, e := range stageEntries {
			if swapKept(e.Name()) {
				continue
			}
			j.Moves = append(j.Moves, swapMove{From: filepath.Join(stage, e.Name()), To: filepath.Join(root, e.Name())})
		}
		if err := os.MkdirAll(before, 0700); err != nil {
			return finish(err)
		}
		if err := swapWriteJSON(journalPath, j); err != nil {
			return finish(fmt.Errorf("the swap's journal could not be written: %w", err))
		}
	}
	res.Before = j.Before
	// A power cut from here on must start the swap again, never the
	// half-swapped Windows: arm the swap's entry for the next start while
	// the moves run, and disarm it once they are done or put back.
	swapArm(plan.Entry, true, log)
	defer swapArm(plan.Entry, false, log)
	log(fmt.Sprintf("Moving %d items on %s.", len(j.Moves), root))
	count, err := swapRunMoves(&j, journalPath, log)
	res.Moved = count
	if err != nil {
		res.RolledUp = swapPutBack(&j, journalPath, log) == nil
		return finish(err)
	}
	j.Phase = "done"
	_ = swapWriteJSON(journalPath, j)
	log("Swapped. The moved server starts next.")
	return finish(nil)
}

// swapRename moves one entry of the swap on its volume. swap_rename_windows.go
// makes it take over what Windows refuses and wait for what is in use.
var swapRename = os.Rename

// swapArmBoot arms (or disarms) a boot entry as the next start's one-time
// choice. swap_system_windows.go sets it to bcdedit; elsewhere it does
// nothing. A failure is only logged: the swap still runs, as before.
var swapArmBoot = func(entry string, arm bool) error { return nil }

var swapEntryPattern = regexp.MustCompile(`^\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}$`)

func swapArm(entry string, arm bool, log func(string)) {
	if !swapEntryPattern.MatchString(entry) {
		return
	}
	if err := swapArmBoot(entry, arm); err != nil {
		if arm {
			log("The swap could not arm itself for a restart part way (" + err.Error() + "); carrying on.")
		} else {
			log("The swap's next-start choice could not be cleared (" + err.Error() + "); the next start may run the swap once more, which then does nothing.")
		}
	}
}

// swapRunMoves does the journal's moves that are not done yet, writing the
// journal after each. A move whose source is gone and whose target is there
// happened before a stop. It returns how many it moved.
func swapRunMoves(j *swapJournal, journalPath string, log func(string)) (int, error) {
	moved := 0
	for i := range j.Moves {
		m := &j.Moves[i]
		if m.Done {
			continue
		}
		_, fromErr := os.Lstat(m.From)
		_, toErr := os.Lstat(m.To)
		var err error
		switch {
		case fromErr != nil && toErr == nil:
			// Moved before the stop, journal not yet written.
		case fromErr == nil && toErr == nil:
			err = fmt.Errorf("%s is already there", m.To)
		default:
			if mkErr := os.MkdirAll(filepath.Dir(m.To), 0700); mkErr != nil {
				err = mkErr
			} else {
				err = swapRename(m.From, m.To)
			}
		}
		if err != nil {
			log("Putting everything back: " + err.Error())
			return moved, fmt.Errorf("moving %s failed: %w", m.From, err)
		}
		m.Done = true
		moved++
		_ = swapWriteJSON(journalPath, *j)
	}
	return moved, nil
}

// swapPutBack moves every done move back, newest first.
func swapPutBack(j *swapJournal, journalPath string, log func(string)) error {
	j.Phase = "putting back"
	_ = swapWriteJSON(journalPath, *j)
	var first error
	for i := len(j.Moves) - 1; i >= 0; i-- {
		m := &j.Moves[i]
		if !m.Done {
			if _, err := os.Lstat(m.From); err != nil {
				if _, toErr := os.Lstat(m.To); toErr == nil {
					m.Done = true
				}
			}
		}
		if !m.Done {
			continue
		}
		if err := swapRename(m.To, m.From); err != nil {
			log("Could not put back " + m.From + ": " + err.Error())
			if first == nil {
				first = err
			}
			continue
		}
		m.Done = false
		_ = swapWriteJSON(journalPath, *j)
	}
	if first == nil {
		j.Phase = "put back"
		_ = swapWriteJSON(journalPath, *j)
	}
	return first
}

// The undo of a done swap (rule 292). The moved server asks for it (the
// agent's leave-moved-server, swapRequestUndo) by writing
// `Moved server\undo.json` naming the swap's marker and arming the swap's
// own boot entry once; Windows Recovery then starts this program with the
// same `--swap-system <marker>` and it finds the request: the moved
// server's root entries go back into the stage (`Moved server\<letter>`, or
// `Moved server\After undo <time>` for a name already there) and the
// computer's own entries come back from `Before move <time>`. Same journal,
// resume and put-back as the swap; it only renames on that one volume.

type swapUndoRequest struct {
	Marker      string `json:"marker"`
	Entry       string `json:"entry,omitempty"`
	RequestedAt string `json:"requestedAt,omitempty"`
	By          string `json:"by,omitempty"`
}

// swapReadUndo returns the volume's undo request, if it names marker.
func swapReadUndo(root, marker string) (*swapUndoRequest, error) {
	data, err := os.ReadFile(filepath.Join(root, vsStageFolderName, "undo.json"))
	if err != nil {
		return nil, err
	}
	var u swapUndoRequest
	if err := json.Unmarshal(data, &u); err != nil {
		return nil, err
	}
	if !sfMarkerPattern.MatchString(u.Marker) || u.Marker != marker {
		return nil, errors.New("undo.json does not name this swap")
	}
	return &u, nil
}

// swapFindUndo returns the root whose undo request names marker.
func swapFindUndo(roots []string, marker string) (string, *swapUndoRequest) {
	for _, root := range roots {
		if u, err := swapReadUndo(root, marker); err == nil {
			return root, u
		}
	}
	return "", nil
}

// swapUndoReady says why a done swap on root cannot be undone, or "".
// It reads only.
func swapUndoReady(root string) (*swapJournal, string) {
	moved := filepath.Join(root, vsStageFolderName)
	data, err := os.ReadFile(filepath.Join(moved, "swap-journal.json"))
	if err != nil {
		return nil, "This Windows was not swapped in by the files method, so there is no swap to undo."
	}
	var j swapJournal
	if json.Unmarshal(data, &j) != nil || !sfMarkerPattern.MatchString(j.Marker) {
		return nil, "The swap's journal could not be read, so the swap cannot be undone by itself."
	}
	switch j.Phase {
	case "done":
	case "undone":
		return &j, "The swap was already undone."
	case "finishing":
		return &j, "The move was finished (Finish the move), so the way back was removed."
	default:
		return &j, "The swap did not finish (" + j.Phase + "), so there is nothing to undo."
	}
	if !strings.HasPrefix(strings.ToLower(j.Before), "before move ") || strings.ContainsAny(j.Before, `\/:`) {
		return &j, "The swap's journal does not name the folder that keeps this computer's own files."
	}
	if _, err := os.Stat(filepath.Join(root, j.Before, "Windows", "System32", "config", "SYSTEM")); err != nil {
		return &j, "This computer's own Windows is no longer in \"" + j.Before + "\", so the swap cannot be undone."
	}
	return &j, ""
}

func swapUndo(root, marker string, now time.Time, log func(string)) swapResult {
	if log == nil {
		log = func(string) {}
	}
	wallStart := time.Now()
	res := swapResult{Marker: marker, Root: root, At: now.UTC(), StartedAt: now.UTC()}
	moved := filepath.Join(root, vsStageFolderName)
	swapJournalPath := filepath.Join(moved, "swap-journal.json")
	journalPath := filepath.Join(moved, "undo-journal.json")
	finish := func(err error) swapResult {
		if err != nil {
			res.Error = err.Error()
			log("The undo did not finish: " + res.Error)
		}
		elapsed := time.Since(wallStart)
		if elapsed < 0 {
			elapsed = 0
		}
		res.At = now.UTC().Add(elapsed)
		res.DurationSeconds = elapsed.Seconds()
		res.OK = err == nil
		_ = swapWriteJSON(filepath.Join(moved, "undo-result.json"), res)
		name := "undo-done.json"
		if err != nil {
			name = "undo-failed.json"
		}
		if _, statErr := os.Stat(filepath.Join(moved, "undo.json")); statErr == nil {
			_ = os.Remove(filepath.Join(moved, name))
			_ = os.Rename(filepath.Join(moved, "undo.json"), filepath.Join(moved, name))
		}
		return res
	}
	req, err := swapReadUndo(root, marker)
	if err != nil {
		return finish(errors.New("this volume's undo.json does not name this swap"))
	}
	var j swapJournal
	if data, readErr := os.ReadFile(journalPath); readErr == nil && json.Unmarshal(data, &j) == nil && j.Marker == marker && j.Phase == "moving" {
		log("Finishing an undo that stopped part way.")
	} else {
		sj, why := swapUndoReady(root)
		if why != "" {
			return finish(errors.New(why))
		}
		if sj.Marker != marker {
			return finish(errors.New("the swap's journal names another swap; nothing was moved"))
		}
		stageLetter := strings.ToUpper(sj.Stage)
		if !swapStagePattern.MatchString(stageLetter) {
			stageLetter = swapStageOf(sj, moved)
		}
		if stageLetter == "" {
			return finish(errors.New("the stage folder of the swap is not known; nothing was moved"))
		}
		stage := filepath.Join(moved, stageLetter)
		holding := filepath.Join(moved, "After undo "+now.Local().Format("2006-01-02 1504"))
		before := filepath.Join(root, sj.Before)
		j = swapJournal{Marker: marker, Before: sj.Before, Stage: stageLetter, Phase: "moving"}
		rootEntries, err := os.ReadDir(root)
		if err != nil {
			return finish(err)
		}
		for _, e := range rootEntries {
			if swapKept(e.Name()) {
				continue
			}
			to := filepath.Join(stage, e.Name())
			if _, err := os.Lstat(to); err == nil {
				to = filepath.Join(holding, e.Name())
			}
			j.Moves = append(j.Moves, swapMove{From: filepath.Join(root, e.Name()), To: to})
		}
		beforeEntries, err := os.ReadDir(before)
		if err != nil {
			return finish(err)
		}
		for _, e := range beforeEntries {
			j.Moves = append(j.Moves, swapMove{From: filepath.Join(before, e.Name()), To: filepath.Join(root, e.Name())})
		}
		if err := os.MkdirAll(stage, 0700); err != nil {
			return finish(err)
		}
		if err := swapWriteJSON(journalPath, j); err != nil {
			return finish(fmt.Errorf("the undo's journal could not be written: %w", err))
		}
	}
	res.Before = j.Before
	swapArm(req.Entry, true, log)
	defer swapArm(req.Entry, false, log)
	log(fmt.Sprintf("Undoing the swap: moving %d items on %s.", len(j.Moves), root))
	count, err := swapRunMoves(&j, journalPath, log)
	res.Moved = count
	if err != nil {
		res.RolledUp = swapPutBack(&j, journalPath, log) == nil
		return finish(err)
	}
	j.Phase = "done"
	_ = swapWriteJSON(journalPath, j)
	// The emptied Before move folder goes (only if empty), and the swap is
	// marked undone so it is never undone twice.
	_ = os.Remove(filepath.Join(root, j.Before))
	if data, readErr := os.ReadFile(swapJournalPath); readErr == nil {
		var sj swapJournal
		if json.Unmarshal(data, &sj) == nil && sj.Marker == marker {
			sj.Phase = "undone"
			_ = swapWriteJSON(swapJournalPath, sj)
		}
	}
	log("Undone. This computer's own Windows starts next; the moved server's files are back in " + filepath.Join(vsStageFolderName, j.Stage) + ".")
	return finish(nil)
}

// swapStageOf finds the stage letter from the swap's moves (journals made
// before the stage was recorded).
func swapStageOf(j *swapJournal, moved string) string {
	prefix := strings.ToLower(moved) + string(filepath.Separator)
	for _, m := range j.Moves {
		if !strings.HasPrefix(strings.ToLower(m.From), prefix) {
			continue
		}
		rest := m.From[len(prefix):]
		if i := strings.IndexRune(rest, filepath.Separator); i > 0 && swapStagePattern.MatchString(rest[:i]) {
			return strings.ToUpper(rest[:i])
		}
	}
	return ""
}

// runSwapSystem is `--swap-system <marker>`, started by Windows Recovery.
func runSwapSystem(args []string) int {
	if len(args) < 1 || !sfMarkerPattern.MatchString(args[0]) {
		return 2
	}
	var roots []string
	for c := 'C'; c <= 'Z'; c++ {
		roots = append(roots, string(c)+`:\`)
	}
	logTo := func(root string) func(string) {
		logPath := filepath.Join(root, vsStageFolderName, "swap.log")
		return func(line string) {
			f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err == nil {
				fmt.Fprintf(f, "%s %s\r\n", uiLogStamp(time.Now()), line)
				f.Close()
			}
		}
	}
	// An undo the moved server asked for comes first: the same image runs
	// it, with the same marker (rule 292).
	if root, _ := swapFindUndo(roots, args[0]); root != "" {
		if swapUndo(root, args[0], time.Now(), logTo(root)).OK {
			return 0
		}
		return 1
	}
	root, _ := swapFindRoot(roots, args[0])
	if root == "" {
		return 3
	}
	if swapSystem(root, args[0], time.Now(), logTo(root)).OK {
		return 0
	}
	return 1
}

// swapDoneEntry is the swap's boot entry as its done plan recorded it, or "".
func swapDoneEntry(root string) (string, string) {
	data, err := os.ReadFile(filepath.Join(root, vsStageFolderName, "swap-done.json"))
	if err != nil {
		return "", ""
	}
	var p swapPlan
	if json.Unmarshal(data, &p) != nil || !sfMarkerPattern.MatchString(p.Marker) {
		return "", ""
	}
	if !swapEntryPattern.MatchString(p.Entry) {
		return "", p.Marker
	}
	return p.Entry, p.Marker
}

// swapWriteUndo checks that the done swap on root can be undone, that the
// swap's own Windows Recovery image is still there to run it, and writes the
// request naming the swap and entry. The caller then arms entry and
// restarts; if that fails it removes the request (swapCancelUndo).
func swapWriteUndo(root, entry, by string, now time.Time) (*swapUndoRequest, error) {
	j, why := swapUndoReady(root)
	if why != "" {
		return nil, errors.New(why)
	}
	if !swapEntryPattern.MatchString(entry) {
		return nil, errors.New("the swap's boot entry was not found, so Windows Recovery cannot be started to undo it")
	}
	// 3.6.7 keeps the swap's Windows Recovery files in \SIMMSwap at the
	// root; a swap prepared by an earlier version kept them in the stage.
	swapFolder := filepath.Join(root, "SIMMSwap")
	if _, err := os.Stat(filepath.Join(swapFolder, "swap.wim")); err != nil {
		swapFolder = filepath.Join(root, vsStageFolderName, "Swap")
	}
	for _, name := range []string{"swap.wim", "boot.sdi"} {
		if st, err := os.Stat(filepath.Join(swapFolder, name)); err != nil || st.Size() == 0 {
			return nil, errors.New("the swap's Windows Recovery files (" + filepath.Join(swapFolder, name) + ") are gone, so the swap cannot be undone by itself")
		}
	}
	u := swapUndoRequest{Marker: j.Marker, Entry: entry, RequestedAt: now.UTC().Format(time.RFC3339), By: by}
	if err := swapWriteJSON(filepath.Join(root, vsStageFolderName, "undo.json"), u); err != nil {
		return nil, err
	}
	return &u, nil
}

// swapCancelUndo removes an undo request that was never started.
func swapCancelUndo(root string) {
	_ = os.Remove(filepath.Join(root, vsStageFolderName, "undo.json"))
}
