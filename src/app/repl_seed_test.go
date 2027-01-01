package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A job is started from a restored copy only on its own receiver, before
// its first whole round, and only into a plain VHDX name.
func TestReplicationJobSeedRulesAndTargets(t *testing.T) {
	view := replJobView{Spec: replJobSpec{ID: "j1", Name: "APP01", Receiver: replReceiverLink{Thumbprint: "AA:BB"}, Disks: []replDiskMap{{Source: "0", Target: "APP01-disk0.vhdx"}, {Source: "1", Target: "disk-2"}}}}
	if p := replSeedJobProblem(view, "aabb"); p != "" {
		t.Fatalf("own receiver refused: %s", p)
	}
	if p := replSeedJobProblem(view, "ccdd"); !strings.Contains(p, "another computer") {
		t.Fatalf("another receiver = %q", p)
	}
	if p := replSeedJobProblem(view, ""); p == "" {
		t.Fatal("no receiver must be refused")
	}
	seeded := view
	seeded.Status.InitialCopyAt = time.Now()
	if p := replSeedJobProblem(seeded, "aabb"); p == "" {
		t.Fatal("a job with a whole copy must be refused")
	}
	if _, err := replSeedTargetPath(`C:\R`, "disk-2"); err == nil {
		t.Fatal("a raw disk target must be refused")
	}
	for _, bad := range []string{`..\x.vhdx`, "a/b.vhdx", "x.vhd", ""} {
		if _, err := replSeedTargetPath(`C:\R`, bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	if err := replSeedCheckDisks(view, []replSeedDisk{{Source: "0", Target: "APP01-disk0.vhdx", From: `\\nas\r\a.vhdx`}}); err != nil {
		t.Fatal(err)
	}
	if err := replSeedCheckDisks(view, []replSeedDisk{{Source: "9", Target: "APP01-disk0.vhdx", From: `\\nas\r\a.vhdx`}}); err == nil {
		t.Fatal("a disk of another source must be refused")
	}
	if err := replSeedCheckDisks(view, []replSeedDisk{{Source: "0", Target: "APP01-disk0.vhdx", From: `\\nas\r\a.vhdx`}, {Source: "0", Target: "APP01-disk0.vhdx", From: `\\nas\r\a.vhdx`}}); err == nil {
		t.Fatal("a disk listed twice must be refused")
	}
}

// The job's own unfinished first copy makes way for the restored one; a
// whole copy or a file no copy made is never replaced.
func TestReplicationSeedReplacesOnlyAnUnfinishedFirstCopy(t *testing.T) {
	dir := t.TempDir()
	_, data := seedTestSource(t, dir)
	restored := filepath.Join(dir, "restored.img")
	if err := os.WriteFile(restored, data, 0600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "copies")
	os.MkdirAll(folder, 0700)
	target := filepath.Join(folder, "APP01-disk0.vhdx")

	// A file no copy made.
	os.WriteFile(target, []byte("not ours"), 0600)
	if check := replSeedInspect(restored, target, seedTestSize); check.OK {
		t.Fatal("a file no copy made must not be replaced")
	}
	if err := replSeedClearPartial(target); err == nil {
		t.Fatal("clearing a file no copy made must fail")
	}
	os.Remove(target)

	// An unfinished first copy: a record with no finished pass.
	state := &vmCopyState{Version: vmCopyStateVersion, Target: target, Size: seedTestSize, ChunkSize: vmCopyChunkSize, Hashes: make([]string, seedTestSize/vmCopyChunkSize)}
	os.WriteFile(target, []byte("partial"), 0600)
	if err := saveVMCopyState(state); err != nil {
		t.Fatal(err)
	}
	check := replSeedInspect(restored, target, seedTestSize)
	if !check.OK || len(check.Notes) == 0 || check.Target != target {
		t.Fatalf("check = %+v", check)
	}
	if err := replSeedClearPartial(target); err != nil {
		t.Fatal(err)
	}
	if _, err := vmSeedAdopt(context.Background(), restored, target, seedTestSize, false, nil); err != nil {
		t.Fatal(err)
	}
	if adopted, err := loadVMCopyState(target); err != nil || !vmIsSeedRecord(adopted) {
		t.Fatalf("record = %+v, %v", adopted, err)
	}

	// A first copy that began: its pass is counted from the start (rule 684).
	state.Passes = 1
	state.Hashes[0] = "ab"
	if err := saveVMCopyState(state); err != nil {
		t.Fatal(err)
	}
	if partial, err := replSeedPartial(target); err != nil || !partial {
		t.Fatalf("a running first copy counts as whole: %v, %v", partial, err)
	}
	// A whole copy whose check failed loses hashes, but keeps its round.
	state.Round, state.PointAt = "job@2027-01-01T00:00:00Z", time.Unix(1000, 0)
	if err := saveVMCopyState(state); err != nil {
		t.Fatal(err)
	}
	if _, err := replSeedPartial(target); err == nil {
		t.Fatal("a copy that was whole must not be replaced after a failed check")
	}

	// A whole copy.
	state.Round, state.PointAt, state.Complete = "", time.Time{}, true
	if err := saveVMCopyState(state); err != nil {
		t.Fatal(err)
	}
	if _, err := replSeedPartial(target); err == nil {
		t.Fatal("a whole copy must not be replaced")
	}
}
