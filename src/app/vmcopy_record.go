package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// vmRecordReplaceBudget is how long a copy record save keeps trying when
// something holds the record open for a moment.
var vmRecordReplaceBudget = 30 * time.Second

// vmReplaceRecord writes data to a temporary file beside path and moves it
// over path, trying again with growing waits while another program holds
// path, and taking off a read-only attribute first. The temporary name is
// unique to this writer so two writers never share one.
func vmReplaceRecord(path string, data []byte) error {
	temporary := fmt.Sprintf("%s.%d-%d.tmp", path, os.Getpid(), time.Now().UnixNano())
	if err := os.WriteFile(temporary, data, 0600); err != nil {
		return err
	}
	deadline := time.Now().Add(vmRecordReplaceBudget)
	wait := 50 * time.Millisecond
	for {
		err := os.Rename(temporary, path)
		if err == nil {
			return nil
		}
		if !vmRecordReplaceRetryable(err) || time.Now().After(deadline) {
			os.Remove(temporary)
			return fmt.Errorf("could not save %s: %w (another program kept it open for %s; check that security software or a backup agent is not locking %s)",
				filepath.Base(path), err, vmRecordReplaceBudget, filepath.Dir(path))
		}
		vmClearReadOnly(path)
		time.Sleep(wait)
		if wait < 2*time.Second {
			wait *= 2
		}
	}
}

// vmRemoveStaleRecordTemps removes temporary record files a stopped writer
// left beside path (older than an hour).
func vmRemoveStaleRecordTemps(path string) {
	matches, _ := filepath.Glob(path + ".*.tmp")
	for _, match := range matches {
		if info, err := os.Stat(match); err == nil && time.Since(info.ModTime()) > time.Hour {
			os.Remove(match)
		}
	}
}
