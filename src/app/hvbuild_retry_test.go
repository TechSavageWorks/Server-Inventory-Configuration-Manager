package main

import (
	"strings"
	"testing"
	"time"
)

// The storage step waits for each new address, tests the path, retries the
// portal once and reports Windows' own words (HV-HOST03, 2026-12-07).
func TestStorageStepWaitsForAddressesAndExplainsFailures(t *testing.T) {
	steps := hvBuildPrelude + hvBuildStoragePrelude
	set := strings.Index(steps, "function Set-StaticAddress")
	if set < 0 || !strings.Contains(steps[set:set+900], "Wait-AddressReady $x.ip 30") {
		t.Fatal("a new address is not waited for before the next change")
	}
	for _, want := range []string{
		"'Preferred'", "'Duplicate'", "Waiting for ' + $Address + ' to come up...",
		"Test-ISCSIPath", "PING.EXE", "'-f', '-l', [string]$Size", "8972", "System.Net.Sockets.TcpClient",
		"trying once more in 5 seconds", "$failure.already",
		"'EFFF0004'", "'EFFF0003' =", "function Format-StepError",
		"(MAC ' + [string]$nic.MacAddress + ')",
	} {
		if !strings.Contains(steps, want) {
			t.Fatalf("the step helpers lack %q", want)
		}
	}
	for _, never := range []string{"cmd.exe", "cscript", "wscript", "Add-Type"} {
		if strings.Contains(strings.ToLower(steps), strings.ToLower(never)) {
			t.Fatalf("the step helpers use %s", never)
		}
	}
	if !strings.Contains(hvBuildEpilogue, "errorDetail") || !strings.Contains(hvBuildEpilogue, "Format-StepError $_") {
		t.Fatal("a failed change does not keep Windows' own words")
	}
}

func TestLiveProgressKeepsDetailRawTextAndCode(t *testing.T) {
	now := time.Now()
	step := hvBuildStepInfo{ID: "storage", Title: "Connect storage"}
	live := newHVBuildLive(step, []string{"HV3"}, map[string][]string{"HV3": {"Set iSCSI-A", "Add the iSCSI target portal 10.10.100.100:3260"}}, nil, now)
	live.Line("HV3", `SIMM-STEP {"i":1,"state":"running"}`, now)
	live.Line("HV3", `SIMM-STEP {"i":1,"state":"running","detail":"Waiting for 10.10.100.13 to come up..."}`, now)
	item := live.Runs[0].Items[1]
	if item.State != "running" || item.Detail != "Waiting for 10.10.100.13 to come up..." {
		t.Fatalf("running detail: %+v", item)
	}
	live.Line("HV3", `SIMM-STEP {"i":1,"state":"failed","error":"Windows' iSCSI service gave a general failure.","raw":"An internal error occurred. [MI RESULT 1]","code":""}`, now)
	item = live.Runs[0].Items[1]
	if item.State != "failed" || item.Detail != "" || item.Raw != "An internal error occurred. [MI RESULT 1]" {
		t.Fatalf("failed item: %+v", item)
	}
	if !strings.Contains(strings.Join(live.Log, "\n"), "Windows said: An internal error occurred.") {
		t.Fatalf("the step log lacks Windows' words: %v", live.Log)
	}
}

func TestAfterAFailedApplyOnlyThatStepIsCheckedAgain(t *testing.T) {
	steps := []hvBuildStepInfo{{ID: "network"}, {ID: "storage"}, {ID: "validate"}}
	got := hvBuildFollowUpTargets(steps, "storage", true)
	if len(got) != 1 || got[0].ID != "storage" {
		t.Fatalf("failed apply: %+v", got)
	}
	got = hvBuildFollowUpTargets(steps, "storage", false)
	if len(got) != 2 || got[0].ID != "storage" || got[1].ID != "validate" {
		t.Fatalf("applied: %+v", got)
	}
}
