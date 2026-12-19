package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Rule 334: the agent's job records must survive a power cut. Phase 7 lab
// run 3 (2026-12-19): the lab host was turned off at 21:38, six minutes after
// the replacement's agent saved jobs.json; the file came back as 28,307 zero
// bytes, and the agent refused to start on every try ("the job records … are
// damaged"), so no console could reach it to say why. A rename can reach the
// disk before the data it names, so the new file is flushed before it
// replaces the old one, and the old one is kept as jobs.json.prev.

const (
	replJobsFile = "jobs.json"
	// Shown once at start and as the agent's last stop.
	replJobsFromPrevious = "The job records were damaged, most likely by a power cut while they were being saved. The agent started from the copy saved before them, so changes from the last moments before the cut may be missing. Check each job and run a full check before a cutover."
	replJobsLost         = "The job records were damaged, most likely by a power cut while they were being saved, and no earlier copy could be read. The agent started with no jobs; the damaged file is kept next to it. Set up protection for this server again."
)

// replWriteJobs writes the records to a flushed temporary file, keeps the
// current file as the previous copy and then puts the new one in place.
func replWriteJobs(dir string, raw []byte) error {
	name := filepath.Join(dir, replJobsFile)
	f, err := os.OpenFile(name+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(name + ".tmp")
		return err
	}
	if replJobsReadable(name) {
		if err := os.Rename(name, name+".prev"); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.Rename(name+".tmp", name)
}

func replJobsReadable(path string) bool {
	raw, err := os.ReadFile(path)
	var saved replSaved
	return err == nil && json.Unmarshal(raw, &saved) == nil
}

// replReadJobs returns the newest readable records and, when they are not the
// current file, what the agent tells the operator. A damaged file is kept
// beside the others, never deleted. raw is nil when there are no records.
func replReadJobs(dir string, now time.Time) (raw []byte, note string, err error) {
	name := filepath.Join(dir, replJobsFile)
	current, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		return nil, "", err
	}
	var saved replSaved
	if err == nil && json.Unmarshal(current, &saved) == nil {
		return current, "", nil
	}
	damaged := err == nil
	// A save that stopped between its two renames leaves no current file:
	// the flushed new file, then the previous one, are complete.
	for _, candidate := range []string{name + ".tmp", name + ".prev"} {
		if damaged && candidate == name+".tmp" {
			continue // a damaged current file means the last save did not finish
		}
		data, rerr := os.ReadFile(candidate)
		if rerr != nil || json.Unmarshal(data, &saved) != nil {
			continue
		}
		if damaged {
			if err := replSetAsideJobs(name, now); err != nil {
				return nil, "", err
			}
			return data, replJobsFromPrevious, nil
		}
		return data, "", nil
	}
	if !damaged {
		return nil, "", nil
	}
	if err := replSetAsideJobs(name, now); err != nil {
		return nil, "", err
	}
	return nil, replJobsLost, nil
}

func replSetAsideJobs(name string, now time.Time) error {
	aside := fmt.Sprintf("%s.damaged-%s", name, now.UTC().Format("20060102T150405Z"))
	if err := os.Rename(name, aside); err != nil {
		return fmt.Errorf("the damaged job records could not be set aside as %s: %w", aside, err)
	}
	return nil
}
