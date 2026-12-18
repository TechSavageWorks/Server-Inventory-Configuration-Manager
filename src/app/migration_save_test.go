package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Block only the temporary file used to commit jobs. No user files or
// permissions change and this works on both Windows and Linux.
func blockMigrationSave(t *testing.T, a *replAgent) func() {
	t.Helper()
	path := filepath.Join(a.dir, "jobs.json.tmp")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationSaveRollbackAndRestart(t *testing.T) {
	a, p, _, r, _ := replTestSetup(t)
	allow := blockMigrationSave(t, a)
	if _, err := a.SaveJob(replTestSpec(r)); err == nil || len(a.Jobs()) != 0 {
		t.Fatal("failed create left a job behind")
	}
	allow()
	view, err := a.SaveJob(replTestSpec(r))
	if err != nil {
		t.Fatal(err)
	}
	spec := view.Spec
	job := a.jobs[spec.ID]
	before := len(job.logs)
	spec.Name = "Edited"
	spec.IntervalMinutes = 31
	spec.RescanFirst = true
	allow = blockMigrationSave(t, a)
	check := func() {
		t.Helper()
		if _, err := a.SaveJob(spec); err == nil {
			t.Fatal("failed write reported success")
		}
		if v := a.Jobs()[0]; v.Spec.Name != "APP01" || v.Status.RescanNext || v.Spec.IntervalMinutes != 5 || a.jobs[spec.ID] != job || len(job.logs) != before || job.pending != nil {
			t.Fatalf("settings changed on error: %+v", v.Spec)
		}
	}
	check()
	job.running = true
	job.status.State = replStateSyncing
	cancelled := false
	job.cancel = func() { cancelled = true }
	spec.RescanFirst = false
	check() // schedule-only while active
	spec.Compress = false
	check() // copy change while active
	if cancelled {
		t.Fatal("failed edit interrupted the pass")
	}
	allow()
	reloaded, err := newReplAgent(a.dir, p)
	if err != nil || reloaded.Jobs()[0].Spec.Name != "APP01" {
		t.Fatal("durable settings changed on failure", err)
	}
	if _, err = a.SaveJob(spec); err != nil || !cancelled {
		t.Fatal("pending change did not commit", err)
	}
	allow = blockMigrationSave(t, a)
	second := spec
	second.Name = "Rejected"
	if _, err = a.SaveJob(second); err == nil || a.Jobs()[0].Spec.Name != "Edited" {
		t.Fatal("failed change replaced an accepted pending edit")
	}
	allow()
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err = newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Jobs()[0]; got.Spec.Name != "Edited" || got.Spec.Compress || got.Spec.IntervalMinutes != 31 || !got.HasCode || got.Spec.Receiver.Code != "" {
		t.Fatalf("restart lost the accepted edit: %+v", got.Spec)
	}
}
