package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBootHerePicksEveryDiskOfTheRound(t *testing.T) {
	copies := []replCopyInfo{
		{Name: "app01-disk0.vhdx", Complete: true, Round: "job1@2026-12-08T10:00:00Z", Job: "job1"},
		{Name: "db01-disk1.vhdx", Complete: true, Round: "job2@2026-12-08T10:00:00Z", Job: "job2"},
		{Name: "db01-disk0.vhdx", Complete: true, Round: "job2@2026-12-08T10:00:00Z", Job: "job2"},
		{Name: "db01-old.vhdx", Complete: true, Round: "job2@2026-12-07T10:00:00Z", Job: "job2"},
		{Name: "sql-disk0.vhdx", Complete: true, Round: "job3@2026-12-08T10:00:00Z", Job: "job3"},
		{Name: "sql-disk1.vhdx", Complete: false, Round: "job3@2026-12-08T10:00:00Z", Job: "job3"},
		{Name: "web01.vhdx", Complete: false},
		{Name: "busy.vhdx", Complete: true, Busy: true},
		{Name: "held.vhdx", Complete: true, Held: "test failover X"},
		{Name: "mine.vhdx", Complete: true, Held: bhHoldReason},
		{Name: "raw.img", Complete: true},
	}
	if got, m := bhPickCopies(copies, "APP01-disk0.vhdx"); m != nil || len(got) != 1 || got[0].Name != "app01-disk0.vhdx" {
		t.Fatalf("one-disk copy: %v %v", got, m)
	}
	got, m := bhPickCopies(copies, "db01-disk1.vhdx")
	if m != nil || len(got) != 2 || got[0].Name != "db01-disk1.vhdx" || got[1].Name != "db01-disk0.vhdx" {
		t.Fatalf("two-disk server: %v %v", got, m)
	}
	if _, m := bhPickCopies(copies, "mine.vhdx"); m != nil {
		t.Fatalf("a copy this switch holds is refused: %v", m)
	}
	for name, want := range map[string]string{
		"":               "No copy",
		"none.vhdx":      "not in this computer",
		"sql-disk0.vhdx": "sql-disk1.vhdx (one disk of this server) is not a whole copy",
		"web01.vhdx":     "not a whole copy",
		"busy.vhdx":      "being written",
		"held.vhdx":      "held",
		"raw.img":        "not a VHDX",
	} {
		_, m := bhPickCopies(copies, name)
		if m == nil || !strings.Contains(strings.ToLower(m.Text()), strings.ToLower(want)) {
			t.Errorf("%q: got %v, want %q", name, m, want)
		}
	}
	if list := bhImageList(`D:\Received`, got); !strings.Contains(list, "|") || !strings.Contains(list, "db01-disk0.vhdx") {
		t.Fatalf("image list: %q", list)
	}
	boot, data, err := bhSplitRecord(got, `D:\Received\DB01-DISK0.vhdx`)
	if err != nil || boot.Name != "db01-disk0.vhdx" || len(data) != 1 || data[0] != "db01-disk1.vhdx" {
		t.Fatalf("split: %v %v %v", boot, data, err)
	}
	if _, _, err := bhSplitRecord(got, `D:\Received\other.vhdx`); err == nil {
		t.Fatal("a Windows disk outside the copies was accepted")
	}
	if name, m := bhJobCopy(copies, "job2"); m != nil || name != "db01-disk0.vhdx" {
		t.Fatalf("job copy: %q %v", name, m)
	}
	if _, m := bhJobCopy(copies, "nojob"); m == nil {
		t.Fatal("a job with no copy was accepted")
	}
	rec := bhRecord{Copy: "db01-disk0.vhdx", Data: []string{"db01-disk1.vhdx"}}
	if c := rec.Copies(); len(c) != 2 {
		t.Fatalf("record copies: %v", c)
	}
}

func TestBootHereAttachScriptOnlyAttachesAndStartsServices(t *testing.T) {
	for _, bad := range []string{"Start-Process", "New-Service", "sc.exe", "Register-ScheduledTask", "schtasks", "-EncodedCommand", "vssadmin", "wmic", "Invoke-Expression", "Bypass", "Remove-Item", "Format-Volume", "Clear-Disk", "Initialize-Disk"} {
		if strings.Contains(bhAttachScript, bad) || strings.Contains(bhAttachCmd, bad) {
			t.Errorf("attach files contain %q", bad)
		}
	}
	for _, want := range []string{"Mount-DiskImage", "Test-Identity", "Dismount-DiskImage", "IsOffline", "Disks.json", "MSSQL$"} {
		if !strings.Contains(bhAttachScript, want) {
			t.Errorf("attach script lacks %q", want)
		}
	}
	if !strings.Contains(bhAttachCmd, "RemoteSigned") || !strings.Contains(bhAttachCmd, bhAttachFolder) {
		t.Fatalf("attach command: %q", bhAttachCmd)
	}
	files := bhAttachFiles()
	if len(files) != 2 || files["Attach-CopyDisks.ps1"] == "" || files["Attach-CopyDisks.cmd"] == "" {
		t.Fatalf("attach files: %v", files)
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

// The swap image (rule 215) gets this computer's own storage drivers, so
// Windows Recovery sees the drive it swaps on a KVM platform's VirtIO disk,
// and every write into the app's own copies takes the file over when
// Windows refuses it (winpeshl.ini, PCRODBROCNEW 2026-12-16).
func TestSwapImageAddsStorageDriversAndTakesOverRefusedWrites(t *testing.T) {
	data, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	start := strings.Index(text, "function New-SwapImage")
	end := strings.Index(text, "function Remove-SwapEntries")
	if start < 0 || end < start {
		t.Fatal("New-SwapImage not found")
	}
	body := text[start:end]
	for _, want := range []string{"Get-OwnStorageDrivers", "Add-WindowsDriver -Path $mount", "Grant-AdminWrite $iniPath", "Invoke-Write $iniPath", "Get-WindowsImage -Mounted", "Clear-WindowsCorruptMountPoint"} {
		if !strings.Contains(body, want) {
			t.Errorf("New-SwapImage lacks %s", want)
		}
	}
	for _, want := range []string{"'SCSIAdapter', 'HDC'", "'/a'", "*S-1-5-32-544:F", "Test-AccessDenied", "Test-InUse"} {
		if !strings.Contains(text, want) {
			t.Errorf("Switch-ToCopy.ps1 lacks %s", want)
		}
	}
}

// The swap's ramdisk files live in a root folder without a space, which the
// swap leaves at the root.
func TestSwapRamdiskPathHasNoSpace(t *testing.T) {
	data, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "$rel = '\\SIMMSwap'") || strings.Contains(text, "$moved.Substring(2) + '\\Swap'") {
		t.Fatal("the swap's ramdisk path must be \\SIMMSwap")
	}
	if !swapKept("SIMMSwap") {
		t.Fatal("the swap must leave SIMMSwap at the root")
	}
}

// Rule 344: Roll back the move releases the copy for that job even after
// this computer started from it once and was switched back.
func TestBootHereRollbackReleasesAfterASwitchBack(t *testing.T) {
	rec := &bhRecord{Copy: "s-disk0.vhdx", Job: "j1", Entry: "{8dc20341-fc2b-11f1-8fed-00155d010619}", RestartAt: time.Now()}
	if !bhRollbackReleases(rec, "j1") {
		t.Fatal("a copy started once and switched back must be released by its job's rollback")
	}
	if bhRollbackReleases(rec, "other") || bhRollbackReleases(rec, "") || bhRollbackReleases(nil, "j1") {
		t.Fatal("only the job's own rollback releases its copy")
	}
	removed := *rec
	removed.Removed = true
	if bhRollbackReleases(&removed, "j1") {
		t.Fatal("a removed entry is not removed again")
	}
}

func TestHeldMessageNamesTheMovedServerHold(t *testing.T) {
	err := errors.New("the target disk is in use by a VM started from the copy (the receiver refused: s-disk0.vhdx is held: " + bhHoldReason + ".)")
	if m := replHeldMessage(err); !strings.Contains(m, "Roll back the move") {
		t.Fatalf("a moved-server hold must say what releases it, got %q", m)
	}
	if m := replHeldMessage(errors.New("held: test VM")); !strings.Contains(m, "test failover") {
		t.Fatalf("a test hold keeps its message, got %q", m)
	}
}
