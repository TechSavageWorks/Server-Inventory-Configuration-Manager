package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Starting a replication job from a restored copy (rule 222): a disk of an
// agent job whose receiver is this computer can be given a restored backup
// or a disk shipped by hand before its first whole round, so that round
// compares and sends only chunks that differ.

// replSeedDisk is one disk of a seed request: the job's source disk, its
// target name on the receiver, and the restored file on this computer.
type replSeedDisk struct {
	Source  string `json:"source"`
	Target  string `json:"target"`
	From    string `json:"from"`
	InPlace bool   `json:"inPlace"`
	// Size is the source disk's size, read from the agent.
	Size int64 `json:"size,omitempty"`
}

// replSeedResult is one disk's outcome.
type replSeedResult struct {
	Target string `json:"target"`
	From   string `json:"from"`
	State  string `json:"state"` // waiting, running, done, failed, skipped
	Note   string `json:"note,omitempty"`
}

// replSeedTask is the seed that runs now or ran last.
type replSeedTask struct {
	Agent   string           `json:"agent"`
	Job     string           `json:"job"`
	JobName string           `json:"jobName"`
	State   string           `json:"state"` // running, done, failed, stopped
	Step    string           `json:"step,omitempty"`
	Disk    string           `json:"disk,omitempty"`
	Done    int64            `json:"done"`
	Total   int64            `json:"total"`
	Error   string           `json:"error,omitempty"`
	Started time.Time        `json:"started"`
	Ended   time.Time        `json:"ended,omitempty"`
	Disks   []replSeedResult `json:"disks"`
	// Paused says the seed paused the job and resumes it when it ends.
	Paused bool `json:"paused,omitempty"`
}

// replSeedTargetPath turns a job's target name into the file in the
// receiver's folder. Only a plain .vhdx name is accepted: raw disks
// (disk-N) are the target computer's own disks, not files here.
func replSeedTargetPath(folder, target string) (string, error) {
	target = strings.TrimSpace(target)
	if strings.HasPrefix(strings.ToLower(target), "disk-") {
		return "", fmt.Errorf("%s is a disk of the receiving computer, not a copy file; a restored copy can start only a copy saved as a VHDX", target)
	}
	if target == "" || strings.ContainsAny(target, `\/:`) || target == "." || target == ".." || !strings.EqualFold(filepath.Ext(target), ".vhdx") {
		return "", fmt.Errorf("%q is not a copy name this receiver keeps", target)
	}
	if strings.TrimSpace(folder) == "" {
		return "", errors.New("the receiver on this computer has no folder")
	}
	return filepath.Join(folder, target), nil
}

// replSeedJobProblem says why a job cannot be started from a restored
// copy here, or "". thumb is this computer's receiver's thumbprint.
func replSeedJobProblem(view replJobView, thumb string) string {
	switch {
	case thumb == "":
		return "the receiver on this computer is not running; start it (save the job with This computer as the target) and try again"
	case !replSeedSameThumb(view.Spec.Receiver.Thumbprint, thumb):
		return "this job sends to another computer's receiver; start it from a restored copy on that computer"
	case view.Status.State == replStateCutDone || view.Status.State == replStateCutover:
		return "the job is cut over"
	case !view.Status.InitialCopyAt.IsZero():
		return "the job has already copied every disk once; later rounds already send only changes"
	}
	return ""
}

// replSeedPartial says what is at target now: nothing (false, nil), this
// application's own unfinished first copy, a record with no finished pass
// (true, nil), or something a seed must never replace (an error).
func replSeedPartial(target string) (bool, error) {
	_, fileErr := os.Stat(target)
	_, recStat := os.Stat(vmCopyStatePath(target))
	if os.IsNotExist(fileErr) && os.IsNotExist(recStat) {
		return false, nil
	}
	if os.IsNotExist(recStat) {
		return false, fmt.Errorf("%s already exists and was not made by a copy; move it away, or start this disk without a restored copy", filepath.Base(target))
	}
	state, err := loadVMCopyState(target)
	if err != nil {
		return false, fmt.Errorf("%s has a copy record that could not be read: %v", filepath.Base(target), err)
	}
	if !replCopyNeverWhole(state) {
		return false, fmt.Errorf("%s already holds a whole copy; later rounds already send only changes", filepath.Base(target))
	}
	return true, nil
}

// replCopyNeverWhole says that no round of a copy ever finished. Passes can't
// tell: it counts a round when it begins, so a first copy a few seconds old
// was refused as a whole one (rule 684). A block without a hash can't either
// by itself: a failed verification removes hashes of a copy that was whole,
// but the round and the recovery point it holds stay in its record.
func replCopyNeverWhole(state *vmCopyState) bool {
	if state.Complete || state.Round != "" || !state.PointAt.IsZero() {
		return false
	}
	if state.Passes == 0 {
		return true
	}
	for _, hash := range state.Hashes {
		if hash == "" {
			return true
		}
	}
	return false
}

// replSeedClearPartial makes room for a seed at target: this
// application's own unfinished first copy is removed with its record and
// points; anything else replSeedPartial refuses is left as it is.
func replSeedClearPartial(target string) error {
	partial, err := replSeedPartial(target)
	if err != nil || !partial {
		return err
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("the unfinished copy %s could not be removed (is it attached?): %w", filepath.Base(target), err)
	}
	os.Remove(vmCopyStatePath(target))
	vmDropCopyPoints(target)
	return nil
}

// replSeedInspect checks one disk without changing anything: the
// restored file, and room at the target (an unfinished first copy counts
// as room, with a note that it is replaced).
func replSeedInspect(from, target string, size int64) vmSeedCheck {
	partial, err := replSeedPartial(target)
	if err != nil {
		check := vmSeedInspect(from, target+".check", size)
		check.Target = target
		check.Problems = append(check.Problems, err.Error())
		check.OK = false
		return check
	}
	probe := target
	if partial {
		probe = target + ".check"
	}
	check := vmSeedInspect(from, probe, size)
	if partial {
		check.Target = target
		check.Notes = append(check.Notes, "The unfinished first copy of "+filepath.Base(target)+" is replaced; nothing finished is lost.")
	}
	return check
}

// replSeedCheckDisks checks a request against the job's disks: every disk
// named once, a restored file for each, and only disks of this job.
func replSeedCheckDisks(view replJobView, disks []replSeedDisk) error {
	if len(disks) == 0 {
		return errors.New("choose a restored copy for at least one disk")
	}
	byTarget := map[string]string{}
	for _, d := range view.Spec.Disks {
		byTarget[strings.ToLower(d.Target)] = d.Source
	}
	seen := map[string]bool{}
	for _, d := range disks {
		key := strings.ToLower(strings.TrimSpace(d.Target))
		source, ok := byTarget[key]
		if !ok || !strings.EqualFold(source, d.Source) {
			return fmt.Errorf("%s is not a disk of this job", d.Target)
		}
		if seen[key] {
			return fmt.Errorf("%s is listed twice", d.Target)
		}
		seen[key] = true
		if problem := vmSeedPathProblem(d.From); problem != "" {
			return fmt.Errorf("%s: %s", d.Target, problem)
		}
	}
	return nil
}

// replSeedRunning says whether a task still runs.
func replSeedRunning(t *replSeedTask) bool { return t != nil && t.State == "running" }

// replSeedSameThumb compares two thumbprints whatever their colons, spaces
// or case.
func replSeedSameThumb(a, b string) bool {
	clean := func(s string) string {
		var out strings.Builder
		for _, r := range strings.ToUpper(s) {
			if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'F') {
				out.WriteRune(r)
			}
		}
		return out.String()
	}
	x := clean(a)
	return x != "" && x == clean(b)
}
