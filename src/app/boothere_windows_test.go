package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Switch-ToCopy.ps1 and the attach script must parse in Windows PowerShell,
// and the attach line must stay in the policy the one-time fix-up puts back,
// ahead of the fix-up's own line (AGENTS.md rule 214).
func TestBootHereScriptsParseAndKeepTheAttachLine(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "attach.ps1"), []byte(bhAttachScript), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "finish.ps1"), []byte(bhFinishPermanentScript), 0600); err != nil {
		t.Fatal(err)
	}
	// Rule 308 and 302: the first-start steps Prepare writes into the copy.
	for _, name := range []string{"Complete-Move.ps1", "Complete-DcMove.ps1"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	source, err := filepath.Abs("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	check := `$bad = 0
foreach ($file in @((Get-ChildItem -LiteralPath $args[0] -Filter *.ps1).FullName) + @($args[1])) {
    $tokens = $null; $errors = $null
    [void][System.Management.Automation.Language.Parser]::ParseFile($file, [ref]$tokens, [ref]$errors)
    foreach ($e in $errors) { $bad++; [Console]::Out.WriteLine((Split-Path -Leaf $file) + ':' + $e.Extent.StartLineNumber + ': ' + $e.Message) }
}
$ast = [System.Management.Automation.Language.Parser]::ParseFile($args[1], [ref]$null, [ref]$null)
foreach ($f in $ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] -and @('Add-StartupLine', 'Remove-StartupLine', 'Update-GptIni') -contains $n.Name }, $true)) { . ([scriptblock]::Create($f.Extent.Text)) }
$ini = Join-Path $args[0] 'scripts.ini'; $saved = Join-Path $args[0] 'saved.ini'; $gpt = Join-Path $args[0] 'gpt.ini'
[IO.File]::WriteAllLines($ini, [string[]]@('[Startup]', '0CmdLine=existing.cmd', '0Parameters='), [Text.Encoding]::Unicode)
Add-StartupLine $ini 'attach.cmd' 'attach\.cmd'
Update-GptIni $gpt
Copy-Item -LiteralPath $ini -Destination $saved
Add-StartupLine $ini 'once.cmd' 'once\.cmd'
Add-StartupLine $ini 'attach.cmd' 'attach\.cmd'
Update-GptIni $gpt
$now = [IO.File]::ReadAllText($ini); $kept = [IO.File]::ReadAllText($saved); $g = [IO.File]::ReadAllText($gpt)
if ($now -notmatch '1CmdLine=attach\.cmd' -or $now -notmatch '2CmdLine=once\.cmd' -or ([regex]::Matches($now, 'attach\.cmd')).Count -ne 1) { $bad++; [Console]::Out.WriteLine('order: ' + $now) }
if ($kept -notmatch 'attach\.cmd' -or $kept -match 'once\.cmd') { $bad++; [Console]::Out.WriteLine('saved: ' + $kept) }
if ($g -notmatch 'Version=2' -or $g -notmatch '42B5FAAE') { $bad++; [Console]::Out.WriteLine('gpt: ' + $g) }
Remove-StartupLine $ini 'attach\.cmd'
$afterRemove = [IO.File]::ReadAllText($ini)
if ($afterRemove -match 'attach\.cmd' -or $afterRemove -notmatch '0CmdLine=existing\.cmd' -or $afterRemove -notmatch '1CmdLine=once\.cmd') { $bad++; [Console]::Out.WriteLine('remove: ' + $afterRemove) }
[Console]::Out.WriteLine('bad=' + $bad)`
	checker := filepath.Join(t.TempDir(), "Check.ps1")
	if err := os.WriteFile(checker, []byte(check), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", checker, folder, source).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "bad=0") {
		t.Fatalf("%v\n%s", err, output)
	}
}
