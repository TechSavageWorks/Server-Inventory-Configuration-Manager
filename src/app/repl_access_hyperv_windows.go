//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// This code runs only on the local Hyper-V management host, outside both
// guests. The command is constant. Names, identities and access rules are
// data on stdin. Do not pass a browser-provided script or command line.
func hyperVClientAccess(ctx context.Context, q accessRequest) (accessPair, error) {
	var empty accessPair
	if !accessName(q.Original) || !accessName(q.Replacement) || (q.Before == nil) != (q.After == nil) {
		return empty, errAccessDrift
	}
	data, err := json.Marshal(q)
	if err != nil {
		return empty, err
	}
	command := exec.CommandContext(ctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", accessHyperVScript)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	command.Stdin = bytes.NewReader(data)
	raw, err := command.Output()
	if err != nil || ctx.Err() != nil {
		return empty, errors.New("Hyper-V did not confirm the operation. Inspect both adapters before proceeding")
	}
	var reply struct {
		Pair  accessPair `json:"pair"`
		Error string     `json:"error"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return empty, errAccessUnknown
	}
	switch reply.Error {
	case "":
		return reply.Pair, nil
	case "busy":
		return empty, errors.New("another console is checking this host. Wait and recheck client isolation")
	case "shape":
		return empty, errors.New("use two non-clustered VMs with one connected, non-legacy adapter and one VHDX each on this Hyper-V host. Disable adapter teaming, spoofing and SR-IOV for this route")
	case "policy":
		return empty, errors.New("a different network policy is present. Leave it intact and keep clients isolated independently")
	case "changed":
		return empty, errAccessDrift
	case "host":
		return empty, errors.New("run the console on the Hyper-V host with permission to manage both VMs. Check the names and Hyper-V management tools")
	case "partial":
		return empty, errAccessUnknown
	}
	return empty, errors.New("Hyper-V could not verify the requested adapter rules. Inspect both VMs")
}

const accessHyperVPrelude = `
$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
$WarningPreference='SilentlyContinue'
[Console]::InputEncoding=New-Object Text.UTF8Encoding($false)
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
function Read-AccessNode($name) {
 $v=@(Hyper-V\Get-VM -Name $name)
 if($v.Count -ne 1 -or $v[0].Name -ine $name){throw 'host'}
 $vm=$v[0]
 $links=@(Hyper-V\Get-VMNetworkAdapter -VM $vm)
 $drives=@(Hyper-V\Get-VMHardDiskDrive -VM $vm)
 if($vm.IsClustered -or $links.Count -ne 1 -or $drives.Count -ne 1 -or $drives[0].Path -notlike '*.vhdx'){throw 'shape'}
 $nic=$links[0]
 if($nic.IsManagementOs -or $nic.IsLegacy -or !$nic.Connected -or !$nic.SwitchName -or $nic.IovWeight -ne 0 -or
    [string]$nic.AllowTeaming -ne 'Off' -or [string]$nic.MacAddressSpoofing -ne 'Off'){throw 'shape'}
 $disk=Hyper-V\Get-VHD -Path $drives[0].Path
 if($disk.ParentPath -or !$disk.DiskIdentifier -or $disk.DiskIdentifier -eq [Guid]::Empty){throw 'shape'}
 if(@(Hyper-V\Get-VMNetworkAdapterAcl -VMNetworkAdapter $nic).Count){throw 'policy'}
 $rules=@(foreach($r in @(Hyper-V\Get-VMNetworkAdapterExtendedAcl -VMNetworkAdapter $nic)){
  if($r.Direction -ne 'Inbound' -or $r.Stateful -or $r.IdleSessionTimeout -ne 0 -or $r.IsolationID -ne 0 -or
     $r.LocalIPAddress -ne 'ANY' -or $r.RemotePort -ne 'ANY' -or $r.IsTemplate -or $r.IsDeleted){throw 'policy'}
  @($r.Weight,$r.Action,$r.Protocol,$r.LocalPort,$r.RemoteIPAddress) -join '|'
 })
 return [pscustomobject]@{
  name=$vm.Name;vm=[string]$vm.Id;adapter=[string]$nic.Id;switch=[string]$nic.SwitchId;network=$nic.SwitchName
  mac=$nic.MacAddress;disk=[string]$disk.DiskIdentifier;size=[long]$disk.Size;power=[string]$vm.State
  rules=@($rules|Sort-Object)
 }
}
function Read-AccessPair {
 [pscustomobject]@{host=$env:COMPUTERNAME;original=Read-AccessNode $q.original;replacement=Read-AccessNode $q.replacement}
}
function Confirm-AccessPair($actual,$want) {
 if($actual.host -cne $want.host){throw 'changed'}
 foreach($key in @('original','replacement')){
  $x=$actual.$key
  $y=$want.$key
  foreach($prop in @('name','vm','adapter','switch','network','mac','disk','size','power')){
   if([string]$x.$prop -cne [string]$y.$prop){throw 'changed'}
  }
  if(($x.rules -join ',') -cne ($y.rules -join ',')){throw 'changed'}
 }
}
`
const accessHyperVScript = accessHyperVPrelude + `
function Set-AccessRule($which,$key,$remove) {
 $node=$seen.$which
 $link=@(Hyper-V\Get-VMNetworkAdapter -VM (Hyper-V\Get-VM -Id ([guid]$node.vm)))
 if($link.Count -ne 1 -or $link[0].Id -cne $node.adapter -or [string]$link[0].SwitchId -cne $node.switch){throw 'changed'}
 $nic=$link[0]
 $argsList=$key.Split('|')
 $weight=[int]$argsList[0]
 # Verify peers, power and the exact intermediate rule sets again before
 # each change that could admit traffic, even within a multi-port plan.
 if(($remove -and $argsList[1] -eq 'Deny') -or (!$remove -and $argsList[1] -eq 'Allow')){
  Confirm-AccessPair (Read-AccessPair) $seen
 }
 if($remove){
  # Removal uses direction and weight. Check all fields again at the point of use.
  $current=Read-AccessNode $node.name
  if($current.adapter -cne $node.adapter -or $current.vm -cne $node.vm -or $current.power -cne $node.power -or
     $current.disk -cne $node.disk -or $current.mac -cne $node.mac -or $current.rules -cnotcontains $key -or
     @($current.rules|Where-Object {$_.StartsWith(([string]$weight+'|'))}).Count -ne 1){throw 'changed'}
  Hyper-V\Remove-VMNetworkAdapterExtendedAcl -VMNetworkAdapter $nic -Direction Inbound -Weight $weight -Confirm:$false
  $node.rules=@($node.rules|Where-Object {$_ -cne $key})
 } else {
  $rule=@{VMNetworkAdapter=$nic;Direction='Inbound';Weight=$weight;Action=$argsList[1];Protocol=$argsList[2];LocalPort=$argsList[3];Stateful=$false}
  if($argsList[4] -ne 'ANY'){$rule.RemoteIPAddress=$argsList[4]}
  Hyper-V\Add-VMNetworkAdapterExtendedAcl @rule
  $node.rules=@((@($node.rules)+$key)|Sort-Object)
 }
}
$lock=$null
$locked=$false
$changing=$false
try {
 $q=[Console]::In.ReadToEnd()|ConvertFrom-Json
 $lock=New-Object Threading.Mutex($false,'Global\SIMM-HyperV-ClientAccess')
 # The foreground readback and Target Service can inspect the same
 # admission concurrently. Wait once for a read, then take a fresh
 # inventory under the lock. Never queue an adapter change.
 $wait=0
 if($null -eq $q.before -and $null -eq $q.after){$wait=30000}
 try {$locked=$lock.WaitOne($wait)}catch [Threading.AbandonedMutexException]{$locked=$true;throw 'changed'}
 if(!$locked){throw 'busy'}
 $seen=Read-AccessPair
 if($null -ne $q.before -and $null -ne $q.after){
  Confirm-AccessPair $seen $q.before
  # Add every deny before any exception. Withdraw exceptions before
  # removing a deny. Never erase a pre-existing or unrelated ACL.
  $changing=$true
  foreach($phase in @('addDeny','dropAllow','addAllow','dropDeny')){
   foreach($who in @('original','replacement')){
    $was=$seen.$who.rules
    $next=$q.after.$who.rules
    if($phase.StartsWith('add')){
     foreach($key in $next){
      if($was -cnotcontains $key -and ('add'+$key.Split('|')[1]) -ceq $phase){Set-AccessRule $who $key $false}
     }
    } else {
     foreach($key in $was){
      if($next -cnotcontains $key -and ('drop'+$key.Split('|')[1]) -ceq $phase){Set-AccessRule $who $key $true}
     }
    }
   }
  }
  $seen=Read-AccessPair
  Confirm-AccessPair $seen $q.after
 }
 @{pair=$seen}|ConvertTo-Json -Depth 8 -Compress
} catch {
 $problem=$_.Exception.Message
 if($changing){$problem='partial'}elseif($problem -notin 'shape','changed','policy','busy'){$problem='host'}
 @{error=$problem}|ConvertTo-Json -Compress
} finally {
 if($locked){$lock.ReleaseMutex()}
 if($lock){$lock.Dispose()}
}
`
