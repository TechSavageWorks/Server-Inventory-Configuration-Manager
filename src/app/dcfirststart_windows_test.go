package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Rule 313: the first-start steps' own logic, run in Windows PowerShell on
// sample inputs. Each function is taken from the script as it ships (by
// its AST), so the test runs the shipped code, not a copy.
func TestDcFirstStartScriptLogic(t *testing.T) {
	folder := t.TempDir()
	syncOK, err := os.ReadFile(filepath.Join("testdata", "repadmin-syncall-ok.txt"))
	if err != nil {
		t.Fatal(err)
	}
	syncBad, err := os.ReadFile(filepath.Join("testdata", "repadmin-syncall-onefails.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"ok.txt": syncOK, "bad.txt": syncBad} {
		if err := os.WriteFile(filepath.Join(folder, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	dcm, _ := filepath.Abs("Complete-DcMove.ps1")
	mv, _ := filepath.Abs("Complete-Move.ps1")
	sw, _ := filepath.Abs("Switch-ToCopy.ps1")
	check := `$bad = 0
function Get-Fn([string]$File, [string[]]$Names) {
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($File, [ref]$null, [ref]$null)
    foreach ($f in $ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $Names -contains $n.Name }, $true)) { [Console]::Out.WriteLine('loaded ' + $f.Name); $f.Extent.Text }
}
function Say([string]$t) { $script:bad++; [Console]::Out.WriteLine($t) }
foreach ($t in @(Get-Fn $args[1] @('Test-SyncAllOutput', 'Get-SysvolState', 'Get-Uptime', 'Get-BootTime'))) { . ([scriptblock]::Create($t)) }
# 7: every naming context must succeed.
$ok = Test-SyncAllOutput ([IO.File]::ReadAllText((Join-Path $args[0] 'ok.txt'))) 0
if (-not $ok.ok -or $ok.partitions -ne 5) { Say ('sync ok: ' + ($ok | ConvertTo-Json -Compress)) }
$one = Test-SyncAllOutput ([IO.File]::ReadAllText((Join-Path $args[0] 'bad.txt'))) 0
if ($one.ok -or $one.partitions -ne 5 -or @($one.failed).Count -ne 1 -or ([string]$one.failed[0]) -notmatch 'DC=DomainDnsZones.*8452') { Say ('sync one fails: ' + ($one | ConvertTo-Json -Compress)) }
$to = Test-SyncAllOutput ([IO.File]::ReadAllText((Join-Path $args[0] 'ok.txt')) + "` + "`" + `r` + "`" + `nSIMM-TIMEOUT: repadmin.exe was stopped after 180 seconds.") $null
if ($to.ok) { Say 'a stopped run passed' }
$none = Test-SyncAllOutput 'Error binding to DC2: 1722 The RPC server is unavailable.' 1
if ($none.ok -or $none.partitions -ne 0) { Say 'output with no naming context passed' }
$ex = Test-SyncAllOutput ([IO.File]::ReadAllText((Join-Path $args[0] 'ok.txt'))) 5
if ($ex.ok) { Say 'a non-zero exit code passed' }
# 2: SYSVOL state by record number, not time (the clock went back 5 h between 4614 and 4604).
$ev = @([pscustomobject]@{ log = 'DFS Replication'; id = 4614; record = 10; time = '2026-12-17T02:22:00Z' }, [pscustomobject]@{ log = 'DFS Replication'; id = 4604; record = 11; time = '2026-12-16T21:25:19Z' })
if ((Get-SysvolState $ev) -ne 'ready') { Say ('sysvol by record: ' + (Get-SysvolState $ev)) }
$ev2 = @([pscustomobject]@{ log = 'DFS Replication'; id = 4604; record = 3; time = '2026-12-16T21:25:19Z' }, [pscustomobject]@{ log = 'DFS Replication'; id = 4614; record = 9; time = '2026-12-16T20:00:00Z' })
if ((Get-SysvolState $ev2) -ne 'waiting') { Say ('sysvol waiting: ' + (Get-SysvolState $ev2)) }
if ((Get-SysvolState @()) -ne 'unknown') { Say 'sysvol unknown' }
$u = Get-Uptime
if ($u.TotalMilliseconds -le 0) { Say 'uptime' }
if ([Math]::Abs(((Get-Date) - (Get-BootTime) - $u).TotalSeconds) -gt 5) { Say 'boot time is not now minus uptime' }
# 4: RealTimeIsUniversal on both sides of UTC.
foreach ($t in @(Get-Fn $args[2] @('Test-UtcHardwareClock', 'Test-ApipaAddress'))) { . ([scriptblock]::Create($t)) }
$cases = @(
    @(-18000, -18000, $true),   # Eastern: UTC hardware clock read as local is 5 h ahead, set back 5 h
    @(36000, 36000, $true),     # Sydney: 10 h behind, set forward 10 h
    @(19800, 19800, $true),     # India +5:30
    @(-17880, -18000, $true),   # 2 minutes of drift on top
    @(18000, -18000, $false),   # the old test's sign: never a UTC clock
    @(-36000, 36000, $false),
    @(-600, -18000, $false),    # 10 minutes off is drift, not the zone
    @(0, 0, $false),            # UTC itself never sets it
    @(-1200, -1200, $false)     # a zone under 30 minutes never sets it
)
foreach ($c in $cases) { if ((Test-UtcHardwareClock $c[0] $c[1]) -ne $c[2]) { Say ('utc clock ' + $c[0] + ' ' + $c[1]) } }
# 5: only 169.254 records are ever removed.
foreach ($ip in @('169.254.10.12', '169.254.0.1')) { if (-not (Test-ApipaAddress $ip)) { Say ('apipa ' + $ip) } }
foreach ($ip in @('10.77.0.99', '10.77.0.12', '169.25.1.1', '1169.254.1.1', '192.168.169.254', '')) { if (Test-ApipaAddress $ip) { Say ('not apipa ' + $ip) } }
# The first start's unexpected-shutdown pair is left out, called as the check
# calls it (inside @()); lab run 2 found the list nested there and matching nothing.
foreach ($t in @(Get-Fn $args[2] @('Get-ExpectedFirstStartEvents'))) { . ([scriptblock]::Create($t)) }
$errs = @(
    [pscustomobject]@{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-Power'; Id = 41; RecordId = 964; Message = '' },
    [pscustomobject]@{ LogName = 'System'; ProviderName = 'EventLog'; Id = 6008; RecordId = 953; Message = '' },
    [pscustomobject]@{ LogName = 'System'; ProviderName = 'NETLOGON'; Id = 5774; RecordId = 1103; Message = '' })
$expected = @(Get-ExpectedFirstStartEvents $errs @())
if ($expected.Count -ne 2 -or $expected -notcontains 'System#964' -or $expected -notcontains 'System#953') { Say ('expected first-start events: ' + ($expected | ConvertTo-Json -Compress)) }
$left = @($errs | Where-Object { $expected -notcontains ([string]$_.LogName + '#' + [string]$_.RecordId) })
if ($left.Count -ne 1 -or $left[0].Id -ne 5774) { Say ('left after the expected ones: ' + $left.Count) }
# 8: boot.sdi from the staged copy or Windows Setup media when Windows\Boot\DVD is missing (Server Core).
foreach ($t in @(Get-Fn $args[3] @('Find-BootSdi'))) { . ([scriptblock]::Create($t)) }
function Find-RecoveryImage([string]$Work) { return $null }
$fake = Join-Path $args[0] 'core'
New-Item -ItemType Directory -Path (Join-Path $fake 'Windows') -Force | Out-Null
$stage = Join-Path $args[0] 'stage'
New-Item -ItemType Directory -Path (Join-Path $stage 'Windows\Boot\DVD\EFI') -Force | Out-Null
[IO.File]::WriteAllText((Join-Path $stage 'Windows\Boot\DVD\EFI\boot.sdi'), 'sdi')
$WorkPath = Join-Path $args[0] 'work'
$keepRoot = $env:SystemRoot; $keepDrive = $env:SystemDrive
try {
    $env:SystemRoot = Join-Path $fake 'Windows'; $env:SystemDrive = $fake
    $r = Find-BootSdi $true $stage
    if ($r.Path -ne (Join-Path $stage 'Windows\Boot\DVD\EFI\boot.sdi') -or $r.Source -ne 'the staged copy') { Say ('boot.sdi from the stage: ' + ($r | Out-String)) }
    New-Item -ItemType Directory -Path (Join-Path $fake 'Windows\System32\Recovery') -Force | Out-Null
    [IO.File]::WriteAllText((Join-Path $fake 'Windows\System32\Recovery\boot.sdi'), 'sdi')
    $r = Find-BootSdi $true $stage
    if ($r.Source -notmatch 'Windows Recovery') { Say ('boot.sdi from WinRE first: ' + ($r | Out-String)) }
    New-Item -ItemType Directory -Path (Join-Path $fake 'Windows\Boot\DVD\PCAT') -Force | Out-Null
    [IO.File]::WriteAllText((Join-Path $fake 'Windows\Boot\DVD\PCAT\boot.sdi'), 'sdi')
    $r = Find-BootSdi $true $stage
    if ($r.Source -ne 'this Windows') { Say ('boot.sdi from this Windows first: ' + ($r | Out-String)) }
} finally { $env:SystemRoot = $keepRoot; $env:SystemDrive = $keepDrive }
[Console]::Out.WriteLine('bad=' + $bad)`
	checker := filepath.Join(t.TempDir(), "Check.ps1")
	if err := os.WriteFile(checker, []byte(check), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", checker, folder, dcm, mv, sw).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "bad=0") {
		t.Fatalf("%v\n%s", err, output)
	}
	for _, fn := range []string{"Test-SyncAllOutput", "Get-SysvolState", "Get-Uptime", "Get-BootTime", "Test-UtcHardwareClock", "Test-ApipaAddress", "Find-BootSdi"} {
		if !strings.Contains(string(output), "loaded "+fn) {
			t.Errorf("%s was not found in the scripts", fn)
		}
	}
}
