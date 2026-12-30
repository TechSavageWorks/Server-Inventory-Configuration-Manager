package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A remote run says "Creating the VM" only when its script runs New-VM
// (2026-12-07: a checkpoint lookup on HV-HOST02 was logged as creating a VM).
func TestRemoteRunSaysCreatingTheVMOnlyWhenNewVMRuns(t *testing.T) {
	plan := &vmHyperVPlan{Name: "APP01", Generation: 2, MemoryBytes: 4 << 30, CPUs: 2, Path: `C:\VMs`, Disks: []string{`C:\VMs\a.vhdx`}}
	create := plan.Script()
	if !hvScriptCreatesVM(create) {
		t.Fatalf("the creation script should count as creating a VM")
	}
	if got := hvRemotePurpose(context.Background(), "HV-HOST02", create); !strings.Contains(got, "Creating the VM on HV-HOST02") {
		t.Fatalf("creation purpose = %q", got)
	}
	others := map[string]string{
		"checkpoint removal": tcRemoveScript(tcRecord{VM: "APP01", HyperVID: "vm-id", CheckpointID: "cp-id", Name: "Before first start"}, true),
		"checkpoint scan":    tcScanScript("C:\\x.json"),
		"owner lookup":       vmOwnerScript("vm-id", "C:\\x.json"),
	}
	for name, script := range others {
		if hvScriptCreatesVM(script) {
			t.Fatalf("%s counted as creating a VM", name)
		}
		if got := hvRemotePurpose(context.Background(), "HV-HOST02", script); strings.Contains(got, "Creating the VM") {
			t.Fatalf("%s logged %q", name, got)
		}
	}
	ctx := hvRemoteWithPurpose(context.Background(), "Background: looking for the checkpoint of APP01 on HV-HOST02.")
	if got := hvRemotePurpose(ctx, "HV-HOST02", create); !strings.HasPrefix(got, "Background:") {
		t.Fatalf("a caller's purpose should win, got %q", got)
	}
	script, err := os.ReadFile("Connect-HyperVTarget.ps1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(script), "'Creating the VM on '") {
		t.Fatalf("Connect-HyperVTarget.ps1 still says Creating the VM for every script")
	}
	// No Hyper-V remoting path claims to create a VM unless it runs New-VM
	// (platform moves create VMs through their own APIs and are not checked).
	files, _ := filepath.Glob("*.go")
	claim := regexp.MustCompile(`"Creating the VM`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "logwording.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		if claim.Match(b) && strings.Contains(string(b), "runHVRemote(") && !strings.Contains(string(b), "New-VM") {
			t.Errorf("%s says Creating the VM but runs no New-VM", f)
		}
	}
}

// Engine lines stamped in 24-hour time are shown in the chosen format, so one
// pane uses one format.
func TestEngineStampsFollowTheChosenTimeFormat(t *testing.T) {
	was := uiTime24.Load()
	defer uiTime24.Store(was)
	setUITimeFormat(timeFormat12)
	when := time.Date(2026, 12, 7, 22, 1, 5, 0, time.Local)
	got := vmLogLocalStamp("2026-12-07 22:01:05 Connecting to HV-HOST02.")
	want := uiLogStamp(when) + " Connecting to HV-HOST02."
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if again := vmLogLocalStamp(got); again != got {
		t.Fatalf("a 12-hour line changed again: %q", again)
	}
	for _, s := range []string{"", "no stamp here", "2026-12-07 bad", "Background: x"} {
		if vmLogLocalStamp(s) != s {
			t.Fatalf("%q changed", s)
		}
	}
	if !strings.HasPrefix(vmBackgroundLine("plan Wave 1", "x"), "Background (plan Wave 1): ") {
		t.Fatalf("background line")
	}
}

func TestOwnerLookupKeepsItsOwnWords(t *testing.T) {
	bg := hvRemoteWithPurpose(context.Background(), vmBackgroundLine("checkpoint clean-up", "removing the checkpoint of APP01 on {host}."))
	got := hvRemotePurpose(hvRemoteLookupPurpose(bg, "APP01"), "HV-HOST01", "")
	if got != "Background: looking for APP01 on HV-HOST01 to find which node runs it now." {
		t.Fatalf("got %q", got)
	}
	got = hvRemotePurpose(hvRemoteLookupPurpose(context.Background(), "APP01"), "HV-HOST02", "")
	if !strings.HasPrefix(got, "Looking for APP01 on HV-HOST02") {
		t.Fatalf("got %q", got)
	}
}

func TestOldVMFailureIsLoggedOncePerServer(t *testing.T) {
	var o vmOnceLog
	text := oldVMReadFailureText("10.50.20.35", true, nil)
	if !strings.HasPrefix(text, "Background (old VM check): ") || !strings.Contains(text, "last read is kept") {
		t.Fatalf("unexpected text: %q", text)
	}
	if !o.Say("10.50.20.35", text) || o.Say("10.50.20.35", text) {
		t.Fatal("the same failure must be said once")
	}
	o.Clear("10.50.20.35")
	if !o.Say("10.50.20.35", text) {
		t.Fatal("a failure after a success must be said again")
	}
}

// The lab saw "09:32:03 PM 2026-12-29 21:32:02 The old VM ..." in one log.
func TestLogLinesHaveOneTime(t *testing.T) {
	for _, line := range []string{"2026-12-29 21:32:02 The old VM APP1 starts again.", "2026-12-29 09:32:02 PM The old VM APP1 starts again.", "The old VM APP1 starts again."} {
		if got := vmLogBare(line); got != "The old VM APP1 starts again." {
			t.Errorf("%q gives %q", line, got)
		}
	}
	if got := vmLogStamp("2026-12-29 21:32:02 Done.", time.Now()); got != "2026-12-29 09:32:02 PM Done." {
		t.Errorf("an engine line in a VM's log: %q", got)
	}
	runner := newMBRunner(filepath.Join(t.TempDir(), "plans.json"), nil)
	all, own := "", ""
	runner.log, runner.logVM = func(text string) { all = text }, func(vm, text string) { own = text }
	runner.logFor("APP1", "2026-12-29 21:32:02 Done.")
	if all != "APP1: Done." || own != "Done." {
		t.Errorf("a plan's line: %q and %q", all, own)
	}
}

func TestLogLinesHaveNoEmptyLinesBetween(t *testing.T) {
	if got := vmLogBare("'APP1' failed to start.\r\n\r\n  Not enough memory.\r\n\r\n"); got != "'APP1' failed to start.\n  Not enough memory." {
		t.Fatalf("%q", got)
	}
}
