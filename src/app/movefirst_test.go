package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Rule 308 (PCRODBROCNEW, 2026-12-16): after the swap the Windows ISO took
// D: and the guest tools disc E:, so SQL and every E: share failed; the
// clock came up 5 hours off; inbound replication showed 8524.
func TestMoveFirstStartFiles(t *testing.T) {
	files := mfFiles([]byte("script"), "job1", []string{"MSSQLSERVER", " mssqlserver ", "", "SQLSERVERAGENT"}, "SRV1", []string{"192.0.2.10"})
	for _, name := range []string{"Complete-Move.ps1", "Complete-Move.cmd", "move-drives.json"} {
		if files[name] == "" {
			t.Fatalf("no %s", name)
		}
	}
	raw, _ := base64.StdEncoding.DecodeString(files["move-drives.json"])
	var plan mfPlan
	if err := json.Unmarshal(raw, &plan); err != nil || plan.Job != "job1" || plan.SourceName != "SRV1" || len(plan.SourceIPs) != 1 || strings.Join(plan.Services, ",") != "MSSQLSERVER,SQLSERVERAGENT" {
		t.Fatalf("%s %v", raw, err)
	}
	cmd, _ := base64.StdEncoding.DecodeString(files["Complete-Move.cmd"])
	if !strings.Contains(string(cmd), `Move\Complete-Move.ps1" -Mode Startup`) || !strings.Contains(string(cmd), "exit /b 0") {
		t.Fatal(string(cmd))
	}
}

func TestMoveFirstStartScripts(t *testing.T) {
	sw, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	s := string(sw)
	for _, want := range []string{
		"function Add-MoveFirstFiles", "Add-MoveFirstFiles $Root $MoveFiles $MoveLetters", "$in.moveFirst $letters", "$in.moveFirst @($letters | Where-Object { $_.letter -ne 'C' })",
		"function Set-CopyRemovableLetters", "Set-CopyRemovableLetters $key $Letters ([ref]$changed)", "SanPolicy -Value 1", "'\\DosDevices\\' + ([string]$vol.DriveLetter)", "#cdrom", "Complete-Move\\.cmd", "function Get-VolumeKey",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("Switch-ToCopy.ps1 lacks %s", want)
		}
	}
	// The CD entries go in while the copy's letter list is open.
	i, j := strings.Index(s, "Set-CopyRemovableLetters $key"), strings.Index(s, "('HKLM\\' + $hiveName))")
	if i < 0 || j < i {
		t.Error("the CD letters are not written inside the loaded hive's try/finally")
	}
	cm, err := os.ReadFile("Complete-Move.ps1")
	if err != nil {
		t.Fatal(err)
	}
	c := string(cm)
	for _, want := range []string{"Set-Partition", "DriveType", "RealTimeIsUniversal", "w32tm.exe' @('/stripchart'", "Set-Date -Adjust", "Restart-Service -Name LanmanServer", "ExitCode", "MOVE-RESULT", "$tries -ge 3"} {
		if !strings.Contains(c, want) {
			t.Errorf("Complete-Move.ps1 lacks %s", want)
		}
	}
	for _, never := range []string{"-EncodedCommand", "Invoke-Expression", "Bypass", "Install-", "vssadmin", "wmic", "cmd.exe", "diskpart"} {
		if strings.Contains(c, never) {
			t.Errorf("Complete-Move.ps1 uses %s", never)
		}
	}
	if strings.Count(c, "{") != strings.Count(c, "}") {
		t.Error("Complete-Move.ps1 braces do not balance")
	}
	dc, _ := os.ReadFile("Complete-DcMove.ps1")
	d := string(dc)
	for _, want := range []string{"'/syncall', $env:COMPUTERNAME, '/A', '/e', '/d')", "'/syncall', $env:COMPUTERNAME, '/A', '/e', '/d', '/P')", "nltest.exe' @('/dsregdns')", "terminated with no errors"} {
		if !strings.Contains(d, want) {
			t.Errorf("Complete-DcMove.ps1 lacks %s", want)
		}
	}
}

// Rule 309: the moved server's own checks become after-cutover rows, with
// what it fixed by itself, and every migration type installs them.
func TestMoveChecksRowsAndInstall(t *testing.T) {
	h := &mfHealth{At: "2026-12-16T20:00:00Z", Checks: []mfCheck{
		{ID: "letters", Name: "Drive letters", Result: "pass", Evidence: "Every drive has its letter.", Fixed: "Moved the CD from D: to Z:."},
		{ID: "dc-repl", Name: "Replication", Result: "fail", Evidence: "Failing from DC2: 8524."},
		{ID: "odd", Name: "Odd", Result: "maybe"},
	}}
	rows := mfAfter(h)
	if len(rows) != 3 || rows[0].ID != "move:letters" || rows[0].Result != "pass" || !strings.Contains(rows[0].Evidence, "Fixed by itself: Moved the CD") {
		t.Fatalf("%+v", rows)
	}
	if rows[1].Result != "fail" || rows[2].Result != "warn" || !strings.HasPrefix(rows[1].Name, "Moved server: ") {
		t.Fatalf("%+v", rows)
	}
	if mfAfter(nil) != nil {
		t.Fatal("rows without a report")
	}
	if got := lrAfter(nil, &lrFacts{Move: h}, nil); len(got) < 3 || got[0].ID != "move:letters" {
		t.Fatalf("lrAfter %+v", got)
	}
	stage := guestOfflineStageScript(guestOfflineInput{VMID: "x", VMName: "v", Run: "r", Move: mfFiles([]byte("s"), "", nil, "v", nil)})
	for _, want := range []string{"$ofMove['Complete-Move.ps1']", "Complete-Move\\.cmd", "foreach ($ofCommand in $ofCommands)"} {
		if !strings.Contains(stage, want) {
			t.Errorf("stage script lacks %s", want)
		}
	}
	runner := guestOfflineRunnerScript("r")
	if i, j := strings.Index(runner, "    Restore-Policy\n    Add-KeptStartup"), strings.Index(runner, "function Add-KeptStartup"); i < 0 || j < 0 {
		t.Error("the one-time runner does not keep the after-move checks' startup line")
	}
	cm, _ := os.ReadFile("Complete-Move.ps1")
	c := string(cm)
	for _, want := range []string{"function Test-Identity", "Restart-Service -Name NlaSvc", "DomainAuthenticated", "Remove-DnsServerResourceRecord", "169.254", "Win32_Share", "TriggerInfo", "Start-Sleep -Seconds 60", "._msdcs.", "'/showrepl', '*', '/csv'", "4604", "2095", "1113", "/skip:NCSecDesc", "10016", "RidManager", "$loop.Elapsed.TotalHours -lt 2", "Get-ExpectedFirstStartEvents $errs $ds", "Test-HasGateway", "Wait-Address 300", "Repair-Clock $plan 1", "They could not be removed yet because this server''s clock is not right yet", "$how = Set-ClockRight $ref $offset", "'/resync', '/rediscover'", "Set-Date -Adjust ([TimeSpan]::FromSeconds($Offset)) -ErrorAction Stop", "gc._msdcs.", "MethodName Activate", "{ Test-Activation }"} {
		if !strings.Contains(c, want) {
			t.Errorf("Complete-Move.ps1 lacks %s", want)
		}
	}
}

// Rule 311: dynamic-disk and folder-mounted volumes get their letters and
// folders back, a CD takes the old server's CD letter when it is free, and
// the last good backup is a check row.
func TestMoveFirstStartDynamicMountsCdAndBackup(t *testing.T) {
	sw, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	s := string(sw)
	for _, want := range []string{
		"function Get-VolumeOf", "function Get-MountFolders", "function Get-FolderOnlyVolumes", "volumeId = ''; serial = 0; capacity = 0; dynamic = (-not $part); mounts = @()",
		"'DMIO:ID:') + $guid.ToByteArray()", "$script:SourceCdLetters = @($sourceCd", "$out['cdLetters'] = @($script:SourceCdLetters)", "$letter = $freeCd[0]",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("Switch-ToCopy.ps1 lacks %s", want)
		}
	}
	// The old server's CD letters are read before Prepare writes the plan.
	if i, j := strings.Index(s, "Set-CopyRemovableLetters $key $Letters"), strings.Index(s, "Add-StartupScript $root $files $attach"); i < 0 || j < i {
		t.Error("the CD letters are not known when move-drives.json is written")
	}
	cm, err := os.ReadFile("Complete-Move.ps1")
	if err != nil {
		t.Fatal(err)
	}
	c := string(cm)
	for _, want := range []string{
		"function Find-PlannedVolume", "$vol = Find-PlannedVolume $w", "Set-CimInstance -InputObject $vol -Property @{ DriveLetter = ($letter + ':') }",
		"function Repair-MountFolders", "$rows += @(Repair-MountFolders $Plan)", "Add-PartitionAccessPath", "Remove-PartitionAccessPath",
		"function Restore-CdLetters", "Restore-CdLetters $Plan", "function Enable-PlannedDisk", "function Remove-AutoLetter", "Remove-AutoLetter $w $Plan", "function Remove-StaleMount", "function Remove-MountPath", "function Add-VolumeMount", "Add-VolumeMount $vol $mount", "if (Remove-MountPath $old)", "Remove-StaleMount $row.letter", "-Filter 'Before move*'", "Enable-PlannedDisk $part", "-IsOffline $false", "-IsReadOnly $false", "$Plan.cdLetters",
		"function Get-LastBackups", "function Test-Backup", "{ Test-Backup $Plan }", "Get-WBSummary", "'Veeam Agent'", "Id = 190", "'Acronis*'", "AddHours(-24)",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("Complete-Move.ps1 lacks %s", want)
		}
	}
	for _, never := range []string{"Start-WBBackup", "wbadmin", "Start-VBR", "Start-Job"} {
		if strings.Contains(c, never) {
			t.Errorf("Complete-Move.ps1 starts a backup with %s", never)
		}
	}
	if strings.Count(c, "{") != strings.Count(c, "}") || strings.Count(s, "{") != strings.Count(s, "}") {
		t.Error("braces do not balance")
	}
	rows := mfAfter(&mfHealth{Checks: []mfCheck{{ID: "backup", Name: "Last good backup", Result: "warn", Evidence: "No successful backup was found."}}})
	if len(rows) != 1 || rows[0].ID != "move:backup" || rows[0].Result != "warn" || rows[0].Name != "Moved server: Last good backup" {
		t.Fatalf("%+v", rows)
	}
}
