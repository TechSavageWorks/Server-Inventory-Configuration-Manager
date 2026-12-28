package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The offline fix-up's and a rolled-back VM's host scripts must parse in
// Windows PowerShell; GitHub runners have no Hyper-V role to run them.
func TestOfflineFixupAndRollbackScriptsParseInWindowsPowerShell(t *testing.T) {
	in := guestOfflineTestInput()
	scripts := map[string]string{
		"stage":      guestOfflineStageScript(in),
		"stagelocal": strings.Replace(guestOfflineStageScript(in), "Write-Output (", "[Console]::Out.WriteLine(", 1),
		"runner":     guestOfflineRunnerScript(in.Run),
		"poll":       guestOfflinePollScript(in.VMID, in.VMName, "[Console]::Out.WriteLine(%s)"),
		"rbrole":     mbRBRoleScript(in.VMID, "HV02", "Write-Output (%s)"),
		"rbdelete":   mbRBDeleteScript(in.VMID, in.VMName, []string{`C:\Copies\a.vhdx`}, "[Console]::Out.WriteLine(%s)"),
	}
	folder := t.TempDir()
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(folder, name+".ps1"), []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := `$bad = 0; foreach ($file in Get-ChildItem -LiteralPath $args[0] -Filter *.ps1) { $tokens = $null; $errors = $null; [void][System.Management.Automation.Language.Parser]::ParseFile($file.FullName, [ref]$tokens, [ref]$errors); foreach ($e in $errors) { $bad++; [Console]::Out.WriteLine($file.Name + ':' + $e.Extent.StartLineNumber + ': ' + $e.Message) } }; [Console]::Out.WriteLine('bad=' + $bad)`
	checker := filepath.Join(t.TempDir(), "Check.ps1")
	if err := os.WriteFile(checker, []byte(check), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", checker, folder).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "bad=0") {
		t.Fatalf("parse errors: %v\n%s", err, output)
	}
}

// Rule 361: the stage script's startup lines must carry the whole command.
// @(@('a', 'b')) flattens to two strings, so $ofCommand[0] became one
// letter ("%", "C"): Windows ran nothing at startup and the host waited 30
// minutes for a report. Parsing alone never caught it, so this runs the
// block that writes scripts.ini, with and without the after-move checks.
func TestOfflineFixupStageWritesWholeStartupLines(t *testing.T) {
	stage := guestOfflineStageScript(guestOfflineTestInput())
	start := strings.Index(stage, "$ofCommands = @(")
	end := strings.Index(stage, "$text = \"[General]")
	if start < 0 || end < start {
		t.Fatal("the startup-line block was not found in the stage script")
	}
	block := stage[start:end]
	const offline = `%ProgramData%\Server Inventory and Migration Manager\Guest-Migration\Offline\Run-OfflineFixup.cmd`
	const move = `%ProgramData%\Server Inventory and Migration Manager\Move\Complete-Move.cmd`
	cases := []struct {
		name, setup string
		want        []string
	}{
		{"fixup only", "$ofMove = $null", []string{"0CmdLine=" + offline}},
		{"with move checks", "$ofMove = @{}", []string{"0CmdLine=" + move, "1CmdLine=" + offline}},
		{"after an existing line", "$ofMove = $null; [IO.File]::WriteAllLines($ini, [string[]]@('[Startup]', '0CmdLine=existing.cmd', '0Parameters='), [Text.Encoding]::Unicode)", []string{"0CmdLine=existing.cmd", "1CmdLine=" + offline}},
	}
	for _, c := range cases {
		folder := t.TempDir()
		script := "$ErrorActionPreference = 'Stop'\n$windowsRoot = $args[0]\n$ini = Join-Path $args[0] 'scripts.ini'\n" + c.setup + "\n" +
			"for ($pass = 0; $pass -lt 2; $pass++) {\n" + block + "\n}\n" +
			"[Console]::Out.Write([IO.File]::ReadAllText($ini, [Text.Encoding]::Unicode))\n"
		path := filepath.Join(folder, "Lines.ps1")
		if err := os.WriteFile(path, []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		output, err := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", path, folder).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", c.name, err, output)
		}
		got := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(output), "\r\n", "\n")), "\n")
		var commands []string
		for _, line := range got {
			if strings.Contains(line, "CmdLine=") {
				commands = append(commands, line)
			}
		}
		if strings.Join(commands, "|") != strings.Join(c.want, "|") {
			t.Fatalf("%s: startup lines (run twice) = %q, want %q", c.name, commands, c.want)
		}
	}
}
