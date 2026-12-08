package main

// Match Windows settings (rule 191, 2026-12-08, owner on HV-HOST03's
// validation: the processor capability finding was blamed on the BIOS while
// the processor and BIOS matched HV-HOST02). The per-node step
// "cpumatch:<node>" is the Fix of validation's processor capability finding
// when the Windows settings that change what the hypervisor offers VMs
// differ: it runs on this computer, reads those settings from the reference
// computer (the first existing member, else another node) and from the node
// over WinRM with the signed-in account, and sets on the node only the ones
// that differ. Each takes effect after a restart, which the step says.
// Nothing is removed and no restart is made. Untagged so it is tested
// everywhere.

import (
	"strings"
)

const hvBuildCPUMatchPrefix = "cpumatch:"

// hvBuildCPUMatchSettings are the registry values the step may set: what
// validation's processor capability test is changed by on a host.
// Kind is the registry type: DWord, or String for MinVmVersionForCpuBasedMitigations, which
// Microsoft documents as a REG_SZ such as "1.0".
var hvBuildCPUMatchSettings = []struct{ Path, Name, Title, Kind string }{
	{`HKLM:\SYSTEM\CurrentControlSet\Control\DeviceGuard`, "EnableVirtualizationBasedSecurity", "Virtualization-based security", "DWord"},
	{`HKLM:\SYSTEM\CurrentControlSet\Control\DeviceGuard\Scenarios\HypervisorEnforcedCodeIntegrity`, "Enabled", "Memory integrity (HVCI)", "DWord"},
	{`HKLM:\SYSTEM\CurrentControlSet\Control\Lsa`, "LsaCfgFlags", "Credential Guard", "DWord"},
	{`HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management`, "FeatureSettingsOverride", "Processor security mitigations (FeatureSettingsOverride)", "DWord"},
	{`HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management`, "FeatureSettingsOverrideMask", "Processor security mitigations (FeatureSettingsOverrideMask)", "DWord"},
	{`HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Virtualization`, "MinVmVersionForCpuBasedMitigations", "Processor mitigations for VMs (MinVmVersionForCpuBasedMitigations)", "String"},
}

func hvBuildCPUMatchNode(id string) string {
	if !strings.HasPrefix(id, hvBuildCPUMatchPrefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(id, hvBuildCPUMatchPrefix))
}

// hvBuildCPUMatchReference is the computer whose settings the node takes:
// the first existing cluster member, else the first other active node.
func hvBuildCPUMatchReference(full hvBuildPlan, node string) string {
	for _, member := range hvBuildMembers(full) {
		if !strings.EqualFold(member, node) && hvBuildShort(member) != hvBuildShort(node) {
			return member
		}
	}
	for _, other := range hvBuildActive(full).Nodes {
		if other.Name != "" && !strings.EqualFold(other.Name, node) {
			return other.Name
		}
	}
	return ""
}

func hvBuildCPUMatchStep(full hvBuildPlan, id string) (hvBuildStepInfo, bool) {
	name := hvBuildCPUMatchNode(id)
	if name == "" {
		return hvBuildStepInfo{}, false
	}
	node, found := hvBuildNodeByName(hvBuildActive(full), name)
	if !found || node.Name == "" {
		return hvBuildStepInfo{}, false
	}
	ref := hvBuildCPUMatchReference(full, node.Name)
	detail := "Reads the Windows settings that change which processor features Hyper-V offers VMs (virtualization-based security, memory integrity, Credential Guard, processor security mitigations, the hypervisor scheduler) on " + node.Name
	if ref != "" {
		detail += " and " + ref + ", and sets on " + node.Name + " only those that differ from " + ref + "."
	} else {
		detail += "; there is no other node to compare with yet."
	}
	detail += " They take effect after a restart of " + node.Name + ". Nothing is removed."
	return hvBuildStepInfo{
		ID:     hvBuildCPUMatchPrefix + node.Name,
		Title:  "Match Windows settings on " + node.Name,
		Detail: detail,
		Where:  hvWhereHere,
	}, true
}

// hvBuildCPUMatchScript runs on this computer.
func hvBuildCPUMatchScript(full hvBuildPlan, node string) string {
	ref := hvBuildCPUMatchReference(full, node)
	rows := []string{}
	for _, setting := range hvBuildCPUMatchSettings {
		rows = append(rows, "@{ path = "+vmPSQuote(setting.Path)+"; name = "+vmPSQuote(setting.Name)+"; title = "+vmPSQuote(setting.Title)+"; kind = "+vmPSQuote(setting.Kind)+" }")
	}
	return `
$node = ` + vmPSQuote(node) + `
$ref = ` + vmPSQuote(ref) + `
$settings = @(` + strings.Join(rows, ", ") + `)
$readCaps = {
    param($list)
    $out = @{}
    foreach ($s in $list) {
        $v = $null
        try { $v = (Get-ItemProperty -LiteralPath $s.path -Name $s.name -ErrorAction Stop).($s.name) } catch { }
        if ($null -eq $v) { $out[$s.path + '|' + $s.name] = $null } elseif ($s.kind -eq 'String') { $out[$s.path + '|' + $s.name] = ([string]$v).Trim() } else { try { $out[$s.path + '|' + $s.name] = [string][int64]$v } catch { $out[$s.path + '|' + $s.name] = [string]$v } }
    }
    $kind = $null
    try { $e = Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Hyper-V-Hypervisor'; Id = 2 } -MaxEvents 1 -ErrorAction Stop; $kind = [int]$e.Properties[0].Value } catch { }
    $out['scheduler'] = $kind
    $out
}
# The account chosen for the plan (Build-HyperVHost.ps1's $invoke) reads and
# changes both computers, the same one the checks used.
$cmRemote = @{ ErrorAction = 'Stop' }
if ($invoke -and $invoke.Credential) { $cmRemote.Credential = $invoke.Credential }
if (-not $ref) { Block ('There is no other node to compare ' + $node + ' with yet.') }
else {
    $mine = $null; $theirs = $null
    try { $theirs = Invoke-Command @cmRemote -ComputerName $ref -ScriptBlock $readCaps -ArgumentList (,$settings) } catch { Block ('Could not read ' + $ref + ': ' + $_.Exception.Message) }
    try { $mine = Invoke-Command @cmRemote -ComputerName $node -ScriptBlock $readCaps -ArgumentList (,$settings) } catch { Block ('Could not read ' + $node + ': ' + $_.Exception.Message) }
    if ($mine -and $theirs) {
        foreach ($s in $settings) {
            $key = $s.path + '|' + $s.name
            $want = $theirs[$key]; $have = $mine[$key]
            $show = { param($v) if ($null -eq $v) { 'not set' } else { [string]$v } }
            if ($want -eq $have) { Met ($s.title + ' is ' + (& $show $have) + ' on both ' + $node + ' and ' + $ref + '.'); continue }
            if ($null -eq $want) {
                Note ($s.title + ' is ' + (& $show $have) + ' on ' + $node + ' and not set on ' + $ref + '. Not set means Windows'' default; the step does not remove values, so remove it on ' + $node + ' by hand if that is the difference.')
                continue
            }
            Plan-Change ('Set ' + $s.title + ' on ' + $node + ' to ' + [string]$want + ' (now ' + (& $show $have) + '), as on ' + $ref) {
                param($a)
                Invoke-Command @cmRemote -ComputerName $a.node -ArgumentList $a.path, $a.name, $a.value, $a.kind -ScriptBlock {
                    param($path, $name, $value, $kind)
                    if (-not (Test-Path -LiteralPath $path)) { [void](New-Item -Path $path -Force) }
                    if ($kind -eq 'String') { [void](New-ItemProperty -LiteralPath $path -Name $name -PropertyType String -Value ([string]$value) -Force) }
                    else { [void](New-ItemProperty -LiteralPath $path -Name $name -PropertyType DWord -Value ([int]$value) -Force) }
                }
            } @{ node = $node; path = $s.path; name = $s.name; value = $want; kind = $s.kind }
        }
        $names = @{ 1 = 'classic'; 2 = 'classic'; 3 = 'core'; 4 = 'root' }
        $want = $names[[int]$theirs['scheduler']]; $have = $names[[int]$mine['scheduler']]
        if (-not $want -or -not $have) { Note 'The hypervisor scheduler type could not be read on both computers.' }
        elseif ($want -eq $have) { Met ('The hypervisor scheduler is ' + $want + ' on both.') }
        elseif ($want -eq 'root') { Note ('The hypervisor scheduler is root on ' + $ref + ' and ' + $have + ' on ' + $node + '; root is chosen by Windows, not set here.') }
        else {
            Plan-Change ('Set the hypervisor scheduler on ' + $node + ' to ' + $want + ' (now ' + $have + '), as on ' + $ref) {
                param($a)
                Invoke-Command @cmRemote -ComputerName $a.node -ArgumentList $a.kind -ScriptBlock {
                    param($kind)
                    $out = & "$env:windir\System32\bcdedit.exe" /set hypervisorschedulertype $kind 2>&1
                    if ($LASTEXITCODE -ne 0) { throw ('bcdedit could not set the scheduler: ' + ($out -join ' ')) }
                }
            } @{ node = $node; kind = $want }
        }
        if ($plan.Count -gt 0) { Note ('These take effect after ' + $node + ' restarts. Drain it first if it already runs VMs, then validate again.') }
    }
}
`
}
