package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHVBuildLiveMigrationTestStepAndScript(t *testing.T) {
	plan := hvCheckTestPlan()
	if node, vm, stay := hvBuildLMTestParts("lmtest:HV-HOST02|APP 01"); node != "HV-HOST02" || vm != "APP 01" || stay {
		t.Fatalf("parts %q %q %v", node, vm, stay)
	}
	if node, vm, stay := hvBuildLMTestParts("lmtest:HV-HOST02!|APP 01"); node != "HV-HOST02" || vm != "APP 01" || !stay {
		t.Fatalf("stay parts %q %q %v", node, vm, stay)
	}
	if id := hvBuildLMTestID("HV-HOST03", "PRINT", true); id != "lmtest:HV-HOST03!|PRINT" {
		t.Fatalf("stay id %q", id)
	}
	for _, bad := range []string{"lmtest:", "lmtest:|vm", "lmtest:!|vm", "lmtest:HV-HOST02|", "storage"} {
		if node, _, _ := hvBuildLMTestParts(bad); node != "" {
			t.Errorf("%q parsed", bad)
		}
	}
	if _, ok := hvBuildStepByID(plan, "lmtest:NOT A NODE|APP01"); ok {
		t.Fatal("a name that cannot be a computer is accepted")
	}
	// An existing member is a target too, so a VM already on the new node
	// can go to it and back; the script checks it is an Up cluster node.
	if step, ok := hvBuildStepByID(plan, "lmtest:HV-HOST01|APP01"); !ok || step.Where != hvWhereHere {
		t.Fatal("an existing member is not offered as a target")
	}
	if step, ok := hvBuildStepByID(plan, "lmtest:hv-host02!|APP01"); !ok || !strings.HasSuffix(step.Title, "to HV-HOST02") {
		t.Fatalf("stay step %+v", step)
	}
	step, ok := hvBuildStepByID(plan, "lmtest:hv-host02|O'Brien VM")
	if !ok || step.Where != hvWhereHere || step.Missing != "" {
		t.Fatalf("step %+v %v", step, ok)
	}
	if hvCheckGateKey(step.ID) != "lmtest" || len(hvChecksFor(hvCheckGateKey(step.ID), hvCheckPost)) != 1 {
		t.Fatal("check 16 is not gated after the test")
	}
	if _, err := hvBuildScript(plan, step.ID, "HV-HOST02"); err == nil {
		t.Fatal("the test may run only on this computer")
	}
	script, err := hvBuildScript(plan, step.ID, hvBuildHere)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"'O''Brien VM'", "Move-ClusterVirtualMachineRole", "-MigrationType Live", "Hyper-V\\Get-VM", "Id = 21502", "$result.liveMigration = $state.liveMigration"} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	body := hvBuildLMTestScript(plan, "HV-HOST02", "APP01", false)
	// The preview refuses a target the VM already runs on instead of
	// quietly picking another node, and lists what the move needs.
	for _, want := range []string{"already runs on", "MemoryAssigned", "Get-VMProcessor", "CompatibilityForMigrationEnabled", "Get-VMSecurity", "Shielded VM Local Certificates", "MigrationExcludeNetworks", "can give", "finalOwner", "$stay = $false"} {
		if !strings.Contains(body, want) {
			t.Errorf("preview lacks %q", want)
		}
	}
	if strings.Contains(body, "$to = $other") {
		t.Error("the test still swaps the target by itself")
	}
	if !strings.Contains(hvBuildLMTestScript(plan, "HV-HOST02", "APP01", true), "$stay = $true") {
		t.Error("a one-way test does not say so")
	}
	for _, bad := range []string{"Remove-", "Stop-VM", "Set-VM", "Restart-", "Set-Cluster", "-Force", "Start-Job", "Start-Process"} {
		if strings.Contains(body, bad) {
			t.Errorf("script contains %q", bad)
		}
	}
	plan.Cluster.Enabled = false
	if step, _ := hvBuildStepByID(plan, "lmtest:HV-HOST02|APP01"); step.Missing == "" {
		t.Fatal("a plan without a cluster offers the test")
	}
}

func TestHVCheckLiveMigrationResults(t *testing.T) {
	in := hvCheckTestInput()
	if got := hvCheckLiveMigration(in); got != nil {
		t.Fatal("no test means no result, so Verify everything keeps the last one")
	}
	raw, _ := json.Marshal(map[string]any{"vm": "APP01", "address": "10.0.10.50", "legs": []map[string]any{
		{"from": "HV-HOST01", "to": "HV-HOST02", "ok": true, "seconds": 14, "sent": 28, "lost": 1, "longestGapMs": 900},
		{"from": "HV-HOST02", "to": "HV-HOST01", "ok": true, "seconds": 40, "sent": 80, "lost": 9, "longestGapMs": 4500},
	}})
	in.LiveMigration = hvCheckDecodeLM(raw)
	got := hvRunChecks(hvChecksFor("lmtest", hvCheckPost), in)
	if len(got) != 2 || got[0].Status != hvCheckPass || got[1].Status != hvCheckWarn || got[0].Number != 16 {
		t.Fatalf("results %+v", got)
	}
	if !strings.Contains(strings.Join(got[1].Evidence, " "), "longest gap 4.5 s") {
		t.Fatalf("evidence %v", got[1].Evidence)
	}
	in.LiveMigration = &hvCheckLMResult{VM: "APP01", Legs: []hvCheckLMLeg{{From: "HV-HOST01", To: "HV-HOST02", Error: "APP01 is still on HV-HOST01: the live migration did not complete.", Event: "Live migration of 'Virtual Machine APP01' failed. Virtual machine migration operation for 'APP01' failed at migration destination 'HV-HOST02'. The virtual machine cannot be moved to the destination computer. The hardware on the destination computer is not compatible with the hardware requirements of this virtual machine. ... processor"}}}
	got = hvCheckLiveMigration(in)
	if len(got) != 1 || got[0].Status != hvCheckFail || !strings.Contains(strings.Join(got[0].Evidence, " "), "processor compatibility") {
		t.Fatalf("failure %+v", got)
	}
	for text, want := range map[string]string{
		"Could not find Ethernet switch 'SETswitch'":                  "virtual switch",
		"The key protector could not be unwrapped":                    "Shielded VM",
		"Failed to authenticate the connection at the source host":    "sign in",
		"The operation timed out while connecting to the destination": "live migration networks",
	} {
		if !strings.Contains(hvCheckLMExplain(text), want) {
			t.Errorf("%q explained as %q", text, hvCheckLMExplain(text))
		}
	}
	// A one-way test the operator chose does not ask for the way back, and
	// each move says where the VM ended up.
	in.LiveMigration = &hvCheckLMResult{VM: "PRINT", Stay: true, FinalOwner: "HV-HOST03", Legs: []hvCheckLMLeg{{From: "HV-HOST01", To: "HV-HOST03", OK: true, Seconds: 9, Owner: "HV-HOST03"}}}
	got = hvCheckLiveMigration(in)
	if len(got) != 1 || got[0].Status != hvCheckPass || !strings.Contains(strings.Join(got[0].Evidence, " "), "Ended on HV-HOST03") {
		t.Fatalf("one-way %+v", got)
	}
	in.LiveMigration.Stay = false
	if got = hvCheckLiveMigration(in); len(got) != 2 || got[1].Status != hvCheckFail {
		t.Fatalf("a round trip that never came back passed: %+v", got)
	}
	if hvCheckDecodeLM(json.RawMessage("null")) != nil || hvCheckDecodeLM(nil) != nil {
		t.Fatal("empty output decoded")
	}
}
