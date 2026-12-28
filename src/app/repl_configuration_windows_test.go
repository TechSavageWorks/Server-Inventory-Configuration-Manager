//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Exercise the provider's own inventory, compare, update and readback
// code. Only these in-memory commands can receive an adapter operation.
// No Hyper-V module, real hostname, production mutex or guest is used.
const configurationHyperV = `
$ErrorActionPreference='Stop'
function Fixture-Get-VM($Name,$Id) {
 foreach($n in @($inventory.original,$inventory.replacement)){
  if($n.name -eq $case.target -and $case.fault -eq 'remote'){continue}
  if($n.name -eq $Name -or $n.vm -eq $Id){
   [pscustomobject]@{Name=$n.name;Id=[guid]$n.vm;State=$n.power;Info=$n;IsClustered=$false}
  }
 }
}
function Fixture-Get-VMNetworkAdapter($VM) {
 $n=$VM.Info
 $nic=[pscustomobject]@{Info=$n;Id=$n.adapter;SwitchId=$n.switch;SwitchName=$n.network;MacAddress=$n.mac
  Connected=$true;IsManagementOs=$false;IsLegacy=$false;IovWeight=0;AllowTeaming='Off';MacAddressSpoofing='Off'}
 $nic
 if($n.name -eq $case.target){
  [void]$reads.Add($n.name)
  if($case.fault -eq 'extra' -or ($case.fault -eq 'late' -and $reads.Count -gt 1)){
   [pscustomobject]@{Id='another';Connected=$true}
  }
  if($case.fault -eq 'spare'){[pscustomobject]@{Id='spare';Connected=$false}}
 }
}
function Fixture-Get-VMHardDiskDrive($VM) {
 [pscustomobject]@{Path=($VM.Name+'.vhdx')}
 if($VM.Name -eq $case.target -and $case.fault -eq 'disk'){[pscustomobject]@{Path='extra.vhdx'}}
}
function Fixture-Get-VHD($Path) {
 foreach($n in @($inventory.original,$inventory.replacement)){
  if($Path -eq ($n.name+'.vhdx')){[pscustomobject]@{DiskIdentifier=$n.disk;Size=$n.size}}
 }
}
function Fixture-Get-VMNetworkAdapterAcl($VMNetworkAdapter) {
 if($VMNetworkAdapter.Info.name -eq $case.target -and $case.fault -eq 'policy'){1}
}
function Fixture-Get-VMNetworkAdapterExtendedAcl($VMNetworkAdapter) {
 foreach($key in $VMNetworkAdapter.Info.rules){
  $p=$key.Split('|')
  [pscustomobject]@{Direction='Inbound';IdleSessionTimeout=0;IsolationID=0;LocalIPAddress='ANY';RemotePort='ANY'
   Weight=$p[0];Action=$p[1];Protocol=$p[2];LocalPort=$p[3];RemoteIPAddress=$p[4]}
 }
}
function Fixture-Add-VMNetworkAdapterExtendedAcl($VMNetworkAdapter,$Direction,$Weight,$Action,$Protocol,$LocalPort,$Stateful,$RemoteIPAddress='ANY') {
 [void]$changes.Add('add'+$Action)
 $n=$VMNetworkAdapter.Info
 $n.rules=@($n.rules)+(@($Weight,$Action,$Protocol,$LocalPort,$RemoteIPAddress) -join '|')
}
function Fixture-Remove-VMNetworkAdapterExtendedAcl($VMNetworkAdapter,$Direction,$Weight,$Confirm) {
 $n=$VMNetworkAdapter.Info
 foreach($key in $n.rules){
  $p=$key.Split('|')
  if($p[0] -eq $Weight){[void]$changes.Add('remove'+$p[1])}
 }
 $n.rules=@($n.rules|Where-Object {$_.Split('|')[0] -ne $Weight})
}
$cases=[Console]::In.ReadToEnd()|ConvertFrom-Json
foreach($case in $cases){
 $inventory=$case.inventory
 $changes=New-Object Collections.ArrayList
 $reads=New-Object Collections.ArrayList
 $out=&{
`

type configurationAccessCase struct {
	Name      string
	Target    string
	Fault     string
	Inventory accessPair
	Request   accessRequest
	want      string
	writes    int
}

func configurationAccessCases() []configurationAccessCase {
	var cases []configurationAccessCase
	for _, role := range []string{accessReplacement, accessOriginal} {
		p, r := configurationPair(false)
		a := r.Access
		v := p.actual
		v.Original.VM = "00000000-0000-0000-0000-000000000001"
		v.Replacement.VM = "00000000-0000-0000-0000-000000000002"
		if role == accessOriginal {
			v.Replacement.Power = "Off"
		} else {
			v.Original.Power = "Off"
		}
		add := func(name, target, fault string, actual, before, after accessPair, want string, writes int) {
			q := a.request()
			q.Before, q.After = &before, &after
			cases = append(cases, configurationAccessCase{role + "/" + name, target, fault, actual, q, want, writes})
		}
		for _, host := range []string{"lab", "lab-2"} {
			v.Host = host
			closed := a.desired(v, r.ID, accessClosed)
			test := a.desired(v, r.ID, "test-"+role)
			open := a.desired(v, r.ID, role)
			add(host+"/test", "", "", closed, closed, test, "", 2)
			add(host+"/release", "", "", test, test, open, "", 4)
			if host != "lab" {
				continue
			}
			for _, target := range []string{v.Original.Name, v.Replacement.Name} {
				for fault, want := range map[string]string{"extra": "shape", "spare": "shape", "disk": "shape", "remote": "host", "policy": "policy", "late": "partial"} {
					add(target+"/"+fault, target, fault, closed, closed, test, want, 0)
					writes := 0
					if fault == "late" && (target == v.Original.Name) != (role == accessOriginal) {
						// On a standby change the two tester exceptions can
						// be withdrawn before the next complete host read.
						writes = 2
					}
					add(target+"/"+fault+"-release", target, fault, test, test, open, want, writes)
				}
			}
			drift := closed
			drift.Host = "lab-2"
			add("moved-host", "", "", drift, closed, test, "changed", 0)
			drift = test
			drift.Host = "lab-2"
			add("moved-host-release", "", "", drift, test, open, "changed", 0)
			drift = test
			drift.Original.Adapter = "new-adapter"
			add("changed-adapter", "", "", drift, test, open, "changed", 0)
		}
	}
	return cases
}

func TestRecoveryConfigurationHyperV(t *testing.T) {
	cases := configurationAccessCases()
	raw, err := json.Marshal(cases)
	returnOK(t, err)
	fixture := strings.NewReplacer(
		`Hyper-V\`, "Fixture-",
		"$env:COMPUTERNAME", "$inventory.host",
		"[Console]::In.ReadToEnd()|ConvertFrom-Json", "$case.request",
		`'Global\SIMM-HyperV-ClientAccess'`, `('SIMM-Trial-'+[guid]::NewGuid().ToString())`,
	).Replace(accessHyperVScript)
	if strings.Contains(fixture, `Hyper-V\`) || strings.Contains(fixture, `Global\`) {
		t.Fatal("fixture must be isolated")
	}
	script := configurationHyperV + fixture + `
 }
 [pscustomobject]@{reply=($out|ConvertFrom-Json);writes=$changes.Count;relaxed=($changes.Contains('addAllow') -or $changes.Contains('removeDeny'))}|ConvertTo-Json -Depth 10 -Compress
}
`
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PowerShell provider fixture: %v %.500s", err, out)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for _, c := range cases {
		var result struct {
			Reply struct {
				Pair  accessPair
				Error string
			}
			Writes  int
			Relaxed bool
		}
		returnOK(t, dec.Decode(&result))
		t.Run(c.Name, func(t *testing.T) {
			if result.Relaxed != (c.want == "") {
				t.Fatal("unexpected access decision", result.Relaxed, result.Reply.Error)
			}
			if result.Reply.Error != c.want || result.Writes != c.writes {
				t.Fatalf("received %q and %d changes, expected %q and %d", result.Reply.Error, result.Writes, c.want, c.writes)
			}
			if c.want == "" && nativeHash(result.Reply.Pair) != nativeHash(*c.Request.After) {
				t.Fatal("wrong client rules or host after readback")
			}
		})
	}
	if dec.More() {
		t.Fatal("unexpected provider output")
	}
}
