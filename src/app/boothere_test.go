package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestBootHerePicksOnlyAWholeOneDiskCopy(t *testing.T) {
	copies := []replCopyInfo{
		{Name: "app01-disk0.vhdx", Complete: true, Round: "job1@2026-12-08T10:00:00Z"},
		{Name: "db01-disk0.vhdx", Complete: true, Round: "job2@2026-12-08T10:00:00Z"},
		{Name: "db01-disk1.vhdx", Complete: true, Round: "job2@2026-12-08T10:00:00Z"},
		{Name: "web01.vhdx", Complete: false},
		{Name: "busy.vhdx", Complete: true, Busy: true},
		{Name: "held.vhdx", Complete: true, Held: "test failover X"},
		{Name: "raw.img", Complete: true},
	}
	if got, m := bhPickCopy(copies, "APP01-disk0.vhdx"); m != nil || got.Name != "app01-disk0.vhdx" {
		t.Fatalf("one-disk copy refused: %v", m)
	}
	for name, want := range map[string]string{
		"":                "No copy",
		"none.vhdx":       "not in this computer",
		"db01-disk0.vhdx": "2 disks",
		"web01.vhdx":      "not a whole copy",
		"busy.vhdx":       "being written",
		"held.vhdx":       "held",
		"raw.img":         "not a VHDX",
	} {
		_, m := bhPickCopy(copies, name)
		if m == nil || !strings.Contains(m.Text(), want) {
			t.Errorf("%q: got %v, want %q", name, m, want)
		}
	}
}

func TestBootHereJudgesFirmware(t *testing.T) {
	if b := bhJudge(bhFacts{UEFI: false}, replCopyInfo{Generation: 2}); len(b) != 1 || !strings.Contains(b[0], "UEFI") {
		t.Fatalf("UEFI copy on BIOS target: %v", b)
	}
	if b := bhJudge(bhFacts{UEFI: true, Blocks: []string{"x"}}, replCopyInfo{Generation: 2}); len(b) != 1 {
		t.Fatalf("matching firmware: %v", b)
	}
}

func TestBootHereFilesStageTheFixupWithoutVMwareSteps(t *testing.T) {
	if _, err := bhFiles(nil, "r1"); err == nil {
		t.Fatal("no engine accepted")
	}
	files, err := bhFiles([]byte("engine"), "r1")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Migrate-VmGuest.ps1", "Plan.json", "Run-OfflineFixup.ps1", "Run-OfflineFixup.cmd"} {
		if files[name] == "" {
			t.Fatalf("%s missing", name)
		}
	}
	raw, _ := base64.StdEncoding.DecodeString(files["Plan.json"])
	var plan struct {
		Auto guestAutoFixOptions `json:"auto"`
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Auto.Tools || plan.Auto.OldPlatform != "Other" || !plan.Auto.Network || !plan.Auto.Ghosts {
		t.Fatalf("plan: %+v", plan.Auto)
	}
	runner, _ := base64.StdEncoding.DecodeString(files["Run-OfflineFixup.ps1"])
	if !strings.Contains(string(runner), "'/default', '{current}'") {
		t.Fatal("the runner does not make the copy the default once it starts")
	}
}

func TestSwitchToCopyScriptOnlyUsesBuiltInBootTools(t *testing.T) {
	data, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(string(data))
	for _, bad := range []string{"recoveryenabled", "bootstatuspolicy", "vssadmin", "wmic", "-encodedcommand", "new-service", "register-scheduledtask", "invoke-wmimethod", "add-type", "cmd.exe", "bypass", "pnputil", "install-"} {
		if strings.Contains(text, bad) {
			t.Errorf("Switch-ToCopy.ps1 contains %q", bad)
		}
	}
	for _, need := range []string{"/bootsequence", "/export", "mount-diskimage", "dismount-diskimage", "reg.exe", "get-authenticodesignature", "-access readonly", "add-windowsdriver"} {
		if !strings.Contains(text, need) {
			t.Errorf("Switch-ToCopy.ps1 lacks %q", need)
		}
	}
}

func TestBootHereUndoNeedsARecordedEntry(t *testing.T) {
	if bhUndoAllowed(nil) == nil || bhUndoAllowed(&bhRecord{Entry: "bad"}) == nil || bhUndoAllowed(&bhRecord{Entry: "{11111111-2222-3333-4444-555555555555}", Removed: true}) == nil {
		t.Fatal("undo allowed without a live entry")
	}
	if m := bhUndoAllowed(&bhRecord{Entry: "{11111111-2222-3333-4444-555555555555}"}); m != nil {
		t.Fatal(m)
	}
}
