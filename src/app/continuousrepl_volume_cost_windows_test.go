//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Count the private test process, never the machine. These counters
// include network and cached I/O. Journal lengths and TLS bytes are
// independent observations, not additional bytes to add to the counters.
type jointCost struct {
	io           windows.IO_COUNTERS
	user, kernel uint64
}

var jointIOCounters = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessIoCounters")

func sampleJointCost(t *testing.T) jointCost {
	t.Helper()
	proc := windows.CurrentProcess()
	trialOK(t, jointIOCounters.Find())
	var c jointCost
	ok, _, err := jointIOCounters.Call(uintptr(proc), uintptr(unsafe.Pointer(&c.io)))
	if ok == 0 {
		t.Fatalf("GetProcessIoCounters failed: %v", err)
	}
	var created, exited, kernel, user windows.Filetime
	trialOK(t, windows.GetProcessTimes(proc, &created, &exited, &kernel, &user))
	ticks := func(v windows.Filetime) uint64 { return uint64(v.HighDateTime)<<32 | uint64(v.LowDateTime) }
	c.kernel, c.user = ticks(kernel), ticks(user)
	return c
}

// These non-overlapping intervals are subsets of the target process
// totals. Leave every independent digest and reopen check in place.
func jointReceiverStep(t *testing.T, name string) func() {
	if *labRole != "target" || (*labStage != "joint-debit" && *labStage != "joint-credit") {
		return func() {}
	}
	before := sampleJointCost(t).io
	start := time.Now()
	return func() {
		elapsed := time.Since(start)
		after := sampleJointCost(t).io
		if after.ReadTransferCount < before.ReadTransferCount || after.WriteTransferCount < before.WriteTransferCount {
			t.Fatal("receiver counter regressed")
		}
		report := func() {
			t.Logf("joint interval %s %s read_bytes=%d write_bytes=%d wall_ns=%d", *labStage, name,
				after.ReadTransferCount-before.ReadTransferCount, after.WriteTransferCount-before.WriteTransferCount, elapsed.Nanoseconds())
		}
		// The supervisor consumes stdout up to the target-ready message.
		// Preserve the pre-listen sample and print it after the handshake.
		if name == "install" {
			t.Cleanup(report)
			return
		}
		report()
	}
}

// Call only after the guarded pair and stage have been selected. Include
// setup of this journal, reopened history checks and deferred closes.
// Receiver elapsed time also includes waiting for the sender.
func measureJointTransfer(t *testing.T, dir string) func() {
	t.Helper()
	role, stage := *labRole, *labStage
	files := []string{"target.crq"}
	if role == "source" {
		files = []string{"source.crq", "capture.crq", "capture.head"}
	} else if role != "target" {
		t.Fatal("unexpected cost role")
	}
	before := sampleJointCost(t)
	start := time.Now()
	return func() {
		elapsed := time.Since(start)
		if t.Failed() {
			return
		}
		after := sampleJointCost(t)
		delta := func(a, b uint64) uint64 {
			if b < a {
				t.Fatal("process counter regressed")
			}
			return b - a
		}
		var length int64
		for _, name := range files {
			f, err := os.Lstat(filepath.Join(dir, name))
			trialOK(t, err)
			if !f.Mode().IsRegular() || f.Size() < 1 {
				t.Fatal("expected a regular journal or head")
			}
			length += f.Size()
		}
		a, b := before.io, after.io
		t.Logf("joint cost %s %s read_ops=%d read_bytes=%d write_ops=%d write_bytes=%d other_ops=%d other_bytes=%d user_100ns=%d kernel_100ns=%d wall_ns=%d journal_bytes=%d",
			stage, role, delta(a.ReadOperationCount, b.ReadOperationCount), delta(a.ReadTransferCount, b.ReadTransferCount),
			delta(a.WriteOperationCount, b.WriteOperationCount), delta(a.WriteTransferCount, b.WriteTransferCount),
			delta(a.OtherOperationCount, b.OtherOperationCount), delta(a.OtherTransferCount, b.OtherTransferCount),
			delta(before.user, after.user), delta(before.kernel, after.kernel), elapsed.Nanoseconds(), length)
	}
}
