package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// A job set to fixed-size disks makes the receiver create a fixed VHDX; a
// dynamic one stays the default, and an existing file keeps its type.
func TestReceiverCreatesFixedOrDynamicDisks(t *testing.T) {
	dir := t.TempDir()
	size := int64(8 << 20)
	for _, fixed := range []bool{false, true} {
		target := filepath.Join(dir, map[bool]string{false: "dyn.vhdx", true: "fixed.vhdx"}[fixed])
		sink := &vmLocalSink{target: target, fixed: fixed}
		if _, _, err := sink.Open("src", size, 1<<20); err != nil {
			t.Fatal(err)
		}
		sink.Close()
		v, err := openVHDX(target, true)
		if err != nil {
			t.Fatal(err)
		}
		if v.fixed != fixed {
			t.Fatalf("%s: fixed=%v", target, v.fixed)
		}
		v.Close()
	}
	// The open request carries the choice; older receivers ignore it.
	raw, _ := json.Marshal(vmReceiverOpen{Name: "a.vhdx", Fixed: true})
	if !strings.Contains(string(raw), `"fixed":true`) {
		t.Fatalf("open request %s", raw)
	}
	raw, _ = json.Marshal(vmReceiverOpen{Name: "a.vhdx"})
	if strings.Contains(string(raw), "fixed") {
		t.Fatalf("dynamic is the default and is not sent: %s", raw)
	}
}

func TestFixedDiskNeedsItsWholeSize(t *testing.T) {
	dir := t.TempDir()
	if why := vmFixedSpaceProblem(dir, 1<<60); !strings.Contains(why, "Grow as data is written") {
		t.Fatalf("a disk larger than the drive: %q", why)
	}
	if why := vmFixedSpaceProblem(dir, 1<<20); why != "" {
		t.Fatalf("a small disk: %q", why)
	}
	sink := &vmLocalSink{target: filepath.Join(dir, "huge.vhdx"), fixed: true}
	if _, _, err := sink.Open("src", 1<<50, 1<<20); err == nil || !strings.Contains(err.Error(), "fixed-size disk") {
		t.Fatalf("huge fixed disk: %v", err)
	}
	if names := replSettingsNotKept(replJobSpec{FixedDisks: true}, replJobSpec{}); len(names) != 1 || names[0] != "fixed-size disks" {
		t.Fatalf("an older agent dropping fixed disks is named: %v", names)
	}
}
