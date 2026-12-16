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
}

type swapMove struct {
	From string `json:"from"`
	To   string `json:"to"`
	Done bool   `json:"done,omitempty"`
}

type swapJournal struct {
	Marker string     `json:"marker"`
	Before string     `json:"before"`
	Phase  string     `json:"phase"`
	Moves  []swapMove `json:"moves"`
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
		j = swapJournal{Marker: marker, Before: "Before move " + now.Local().Format("2006-01-02 1504"), Phase: "moving"}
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
	log(fmt.Sprintf("Moving %d items on %s.", len(j.Moves), root))
	for i := range j.Moves {
		m := &j.Moves[i]
		if m.Done {
			continue
		}
		_, fromErr := os.Lstat(m.From)
		_, toErr := os.Lstat(m.To)
		switch {
		case fromErr != nil && toErr == nil:
			// Moved before the stop, journal not yet written.
		case fromErr == nil && toErr == nil:
			err = fmt.Errorf("%s is already there", m.To)
		default:
			err = os.Rename(m.From, m.To)
		}
		if err != nil {
			log("Putting everything back: " + err.Error())
			res.RolledUp = swapPutBack(&j, journalPath, log) == nil
			return finish(fmt.Errorf("moving %s failed: %w", m.From, err))
		}
		m.Done = true
		res.Moved++
		_ = swapWriteJSON(journalPath, j)
	}
	j.Phase = "done"
	_ = swapWriteJSON(journalPath, j)
	log("Swapped. The moved server starts next.")
	return finish(nil)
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
		if err := os.Rename(m.To, m.From); err != nil {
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

// runSwapSystem is `--swap-system <marker>`, started by Windows Recovery.
func runSwapSystem(args []string) int {
	if len(args) < 1 || !sfMarkerPattern.MatchString(args[0]) {
		return 2
	}
	var roots []string
	for c := 'C'; c <= 'Z'; c++ {
		roots = append(roots, string(c)+`:\`)
	}
	root, _ := swapFindRoot(roots, args[0])
	if root == "" {
		return 3
	}
	logPath := filepath.Join(root, vsStageFolderName, "swap.log")
	log := func(line string) {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err == nil {
			fmt.Fprintf(f, "%s %s\r\n", uiLogStamp(time.Now()), line)
			f.Close()
		}
	}
	if swapSystem(root, args[0], time.Now(), log).OK {
		return 0
	}
	return 1
}
