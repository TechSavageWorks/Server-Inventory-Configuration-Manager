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
	files := mfFiles([]byte("script"), "job1", []string{"MSSQLSERVER", " mssqlserver ", "", "SQLSERVERAGENT"})
	for _, name := range []string{"Complete-Move.ps1", "Complete-Move.cmd", "move-drives.json"} {
		if files[name] == "" {
			t.Fatalf("no %s", name)
		}
	}
	raw, _ := base64.StdEncoding.DecodeString(files["move-drives.json"])
	var plan mfPlan
	if err := json.Unmarshal(raw, &plan); err != nil || plan.Job != "job1" || strings.Join(plan.Services, ",") != "MSSQLSERVER,SQLSERVERAGENT" {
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
		"function Set-CopyRemovableLetters", "Set-CopyRemovableLetters $key $Letters ([ref]$changed)", "#cdrom", "Complete-Move\\.cmd", "function Get-VolumeKey",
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
