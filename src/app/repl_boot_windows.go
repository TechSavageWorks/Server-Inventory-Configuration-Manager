//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// All scripts are constants. Both the local agent and the local Hyper-V
// console accept typed data over stdin. Do not echo script output on error.
func bootCall(ctx context.Context, script string, request, reply any) error {
	data, err := json.Marshal(request)
	if err != nil {
		return errBootPending
	}
	limited, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limited, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Stdin = bytes.NewReader(data)
	raw, err := cmd.Output()
	if err != nil || limited.Err() != nil || json.Unmarshal(raw, reply) != nil {
		return errBootPending
	}
	return nil
}

func bootLink(digest string) (string, error) {
	links, err := net.Interfaces()
	if err != nil || !recoveryDigest(digest) {
		return "", errBootNetwork
	}
	var mac string
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		actual := hex.EncodeToString(link.HardwareAddr)
		if accessMAC(actual) == digest {
			if mac != "" {
				return "", errBootNetwork
			}
			mac = actual
		}
	}
	if mac == "" {
		return "", errBootNetwork
	}
	return mac, nil
}

func (replWindowsPlatform) bootRead(ctx context.Context, digest string) (bootReading, error) {
	var snapshot bootReading
	mac, err := bootLink(digest)
	if err != nil {
		return snapshot, err
	}
	if bootCall(ctx, bootNetworkScript, map[string]string{"mac": mac, "sample": "read"}, &snapshot) != nil {
		return bootReading{}, errBootNetwork
	}
	if snapshot.Refused != "" {
		return bootReading{Refused: snapshot.Refused}, errBootNetwork
	}
	if snapshot.Started.IsZero() || !recoveryDigest(snapshot.Guard) || snapshot.Profile.Addresses == nil {
		return bootReading{}, errBootNetwork
	}
	for _, f := range snapshot.Leases {
		if f != "IPv4" && f != "IPv6" {
			return bootReading{}, errBootNetwork
		}
	}
	return snapshot, nil
}

func (replWindowsPlatform) bootApply(ctx context.Context, digest string, old bootReading, add bootNetwork, until time.Time) error {
	mac, err := bootLink(digest)
	if err != nil || add.empty() || !recoveryDigest(old.Guard) || !time.Now().Before(until) || time.Until(until) > bootLease {
		return errBootChanged
	}
	var reply struct{ Applied bool }
	q := map[string]any{"mac": mac, "guard": old.Guard, "add": add, "until": until.Unix()}
	if len(old.Leases) != 0 {
		q["release"] = old.Leases
	}
	if bootCall(ctx, bootNetworkScript, q, &reply) != nil || !reply.Applied {
		return errBootTarget
	}
	return nil
}

const bootKVPBase = `SOFTWARE\Microsoft\Virtual Machine\`
const bootKVPName = "SIMM-Startup-"

// Rule 318: one sealed reason, written once, for the console to show.
func (replWindowsPlatform) bootNote(ctx context.Context, g bootGrant, reason string) error {
	if !g.valid() || bootNoteText[reason] == "" {
		return errBootPending
	}
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, bootKVPBase+"Guest", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return errBootPending
	}
	defer key.Close()
	name := bootKVPName + g.Tag + "-note"
	if _, _, err = key.GetStringValue(name); !errors.Is(err, registry.ErrNotExist) {
		return errBootPending
	}
	return key.SetStringValue(name, g.note(reason))
}

// The guest challenges the host over the VM bus. The answer contains no
// network settings. Only the short-lived match for this boot is accepted.
func (replWindowsPlatform) bootOffer(ctx context.Context, g bootGrant, ready string) (time.Time, error) {
	var none time.Time
	if !g.valid() || !g.challenge(ready) || !g.fresh(time.Now()) {
		return none, errBootPending
	}
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, bootKVPBase+"Guest", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return none, errBootPending
	}
	defer key.Close()
	name := bootKVPName + g.Tag
	if _, _, err = key.GetStringValue(name); !errors.Is(err, registry.ErrNotExist) {
		return none, errBootPending
	}
	if key.SetStringValue(name, ready) != nil {
		return none, errBootPending
	}
	defer func() {
		if val, _, e := key.GetStringValue(name); e == nil && val == ready {
			_ = key.DeleteValue(name)
		}
	}()
	for ctx.Err() == nil {
		k, e := registry.OpenKey(registry.LOCAL_MACHINE, bootKVPBase+"External", registry.QUERY_VALUE)
		if e == nil {
			answer, _, readErr := k.GetStringValue(name)
			k.Close()
			if readErr == nil {
				if !g.permits(ready, answer, time.Now()) {
					return none, errBootPending
				}
				return bootDeadline(answer), nil
			}
		}
		if vmSleep(ctx, 2*time.Second) != nil {
			break
		}
	}
	return none, errBootPending
}

const bootNetworkScript = `
$ErrorActionPreference='Stop'
$WarningPreference='SilentlyContinue'
$ProgressPreference='SilentlyContinue'
[Console]::InputEncoding=New-Object Text.UTF8Encoding($false)
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
$q=[Console]::In.ReadToEnd()|ConvertFrom-Json
try{
if(Test-Path 'HKLM:\SYSTEM\CurrentControlSet\Control\MiniNT'){throw 'setup'}
if((Get-Service vmickvpexchange).Status -ne 'Running'){throw 'exchange'}
function Get-BootLink {
 $up=@(Get-NetAdapter | Where-Object Status -eq 'Up')
 if($up.Count -ne 1 -or $up[0].MacAddress.Replace('-','') -ine $q.mac){throw 'adapter'}
 return [int]$up[0].ifIndex
}
$idx=Get-BootLink
# Rule 318: an adapter whose only settings came from DHCP reports the
# leased families and an empty profile. Any fixed address, route or DNS
# server of its own beside a lease is still refused as dynamic.
function Read-BootLeases {
 $list=@(Get-NetIPAddress -InterfaceIndex $idx)
 $found=@($list|Where-Object {$_.PrefixOrigin -eq 'Dhcp'}|ForEach-Object {if($_.IPAddress.Contains(':')){'IPv6'}else{'IPv4'}}|Sort-Object -Unique)
 if($found.Count -eq 0){return @()}
 foreach($v in $list){
  $ip=[ipaddress]$v.IPAddress
  if($ip.IsIPv6LinkLocal -or ($v.IPAddress -like '169.254.*' -and $v.PrefixOrigin -ne 'Manual')){continue}
  if($v.PrefixOrigin -ne 'Dhcp'){throw 'dynamic'}
 }
 if(@(Get-NetIPAddress -InterfaceIndex $idx -PolicyStore PersistentStore -ErrorAction SilentlyContinue).Count -or
    @(Get-NetRoute -InterfaceIndex $idx -PolicyStore PersistentStore -ErrorAction SilentlyContinue).Count){throw 'dynamic'}
 $guid=(Get-NetAdapter -InterfaceIndex $idx).InterfaceGuid
 foreach($stack in 'Tcpip','Tcpip6'){
  $ns=(Get-ItemProperty -Path ('HKLM:\SYSTEM\CurrentControlSet\Services\'+$stack+'\Parameters\Interfaces\'+$guid) -Name NameServer -ErrorAction SilentlyContinue).NameServer
  if($ns){throw 'dynamic'}
 }
 return [string[]]$found
}
function Read-BootNetwork([object[]]$snapshot) {
if($null -eq $snapshot){
 if((Read-BootLeases).Count){return [ordered]@{addresses=@();routes=@();dns=@()}}
 $list=@(Get-NetIPAddress -InterfaceIndex $idx | Sort-Object IPAddress)
}else{
if($null -ne $q.add -or $q.sample -cne 'read' -or !$snapshot.Count -or ($snapshot|Where-Object PrefixOrigin -eq 'Dhcp')){throw 'dynamic'}
$list=@($snapshot|Sort-Object IPAddress)
}
 $ips=@(foreach($v in $list){
  $ip=[ipaddress]$v.IPAddress
  if($ip.IsIPv6LinkLocal -or ($v.IPAddress -like '169.254.*' -and $v.PrefixOrigin -ne 'Manual')){continue}
  if($v.AddressState -ne 'Preferred' -or $v.Type -ne 'Unicast' -or $v.PrefixOrigin -ne 'Manual' -or $v.SuffixOrigin -ne 'Manual'){throw 'dynamic'}
  [ordered]@{ip=$v.IPAddress;prefix=[int]$v.PrefixLength;skip=[bool]$v.SkipAsSource}
 })
 $gateways=@(foreach($route in @(Get-NetRoute -InterfaceIndex $idx|Sort-Object DestinationPrefix,NextHop)){
  if($route.DestinationPrefix -notin '0.0.0.0/0','::/0'){
   if($route.Protocol -eq 'NetMgmt' -and $route.NextHop -notin '0.0.0.0','::'){throw 'custom route'}
   continue
  }
  if($route.Protocol -ne 'NetMgmt'){throw 'gateway'}
  [ordered]@{gateway=$route.NextHop;metric=[int]$route.RouteMetric}
 })
 $dns=@(foreach($family in 'IPv4','IPv6'){
  foreach($server in @((Get-DnsClientServerAddress -InterfaceIndex $idx -AddressFamily $family).ServerAddresses)){
   if($server -and $server -notmatch '^fec0:0:0:ffff::[123](%\d+)?$'){[string]$server}
  }
 })
 return [ordered]@{addresses=$ips;routes=$gateways;dns=$dns}
}
$os=Get-CimInstance -ClassName Win32_OperatingSystem
$started=$os.LastBootUpTime.ToUniversalTime().ToString('o')
# Reuse one address enumeration only inside this read-only sample.
# A lease, an application request and any later call use separate reads.
$first=$null
if($null -eq $q.add -and $q.sample -ceq 'read'){
 $first=@(Get-NetIPAddress -InterfaceIndex $idx)
}
if($first.Count -gt 0 -and !($first|Where-Object PrefixOrigin -eq 'Dhcp')){
 $leases=@()
 $before=Read-BootNetwork -snapshot $first
}else{
$leases=@(Read-BootLeases)
$before=Read-BootNetwork
}
}catch{
 $why=[string]$_.Exception.Message
 if($null -eq $q.add -and $why -in 'setup','exchange','adapter','dynamic','custom route','gateway'){
  @{refused=$why}|ConvertTo-Json -Compress
  return
 }
 throw
}
$dhcp=@(Get-NetIPInterface -InterfaceIndex $idx | Where-Object Dhcp -eq 'Enabled' | ForEach-Object {[string]$_.AddressFamily}|Sort-Object)
$raw=@($idx,$q.mac,$started,$before,$dhcp,$leases)|ConvertTo-Json -Depth 7 -Compress
$sha=[Security.Cryptography.SHA256]::Create()
try{$guard=[BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($raw))).Replace('-','')}finally{$sha.Dispose()}
if($null -eq $q.add){
 @{profile=$before;started=$started;guard=$guard;leases=[string[]]$leases}|ConvertTo-Json -Depth 7 -Compress
 return
}
function Confirm-BootLease {
 if(([datetime]::UtcNow -ge $until) -or (Get-BootLink) -ne $idx){throw 'stale'}
}
if(!$q.guard -or $q.guard -cne $guard){throw 'changed'}
$until=([datetime]'1970-01-01T00:00:00Z').ToUniversalTime().AddSeconds([long]$q.until)
$ips=@()
$routes=@()
$setDNS=$false
$released=@()
if((@($q.release)|Where-Object {$_}) -join ',' -cne ($leases -join ',')){throw 'changed'}
try{
 # Rule 318: release only a lease this read reported, under the same permit.
 foreach($family in $leases){
  Confirm-BootLease
  Set-NetIPInterface -InterfaceIndex $idx -AddressFamily $family -Dhcp Disabled
  $released+=$family
 }
 if($released.Count){
  for($n=0;$n -lt 25;$n++){
   if(@(Get-NetIPAddress -InterfaceIndex $idx|Where-Object PrefixOrigin -eq 'Dhcp').Count -eq 0){break}
   Start-Sleep -Milliseconds 400
  }
  if(@(Get-NetIPAddress -InterfaceIndex $idx|Where-Object PrefixOrigin -eq 'Dhcp').Count){throw 'lease'}
 }
 foreach($a in $q.add.addresses){
  Confirm-BootLease
  $opts=@{InterfaceIndex=$idx;IPAddress=$a.ip;PrefixLength=[int]$a.prefix;SkipAsSource=[bool]$a.skip}
  $null=New-NetIPAddress @opts
  $ips+=$a
 }
 foreach($a in $ips){
  $ok=$false
  for($n=0;$n -lt 24;$n++){
   $state=@(Get-NetIPAddress -InterfaceIndex $idx -IPAddress $a.ip)
   if($state.Count -ne 1 -or $state[0].AddressState -eq 'Duplicate'){throw 'address'}
   if($state[0].AddressState -eq 'Preferred'){$ok=$true;break}
   Start-Sleep -Milliseconds 400
  }
  if(!$ok){throw 'not ready'}
 }
 foreach($r in $q.add.routes){
  Confirm-BootLease
  $prefix=if($r.gateway.Contains(':')){'::/0'}else{'0.0.0.0/0'}
  $null=New-NetRoute -InterfaceIndex $idx -NextHop $r.gateway -DestinationPrefix $prefix -RouteMetric $r.metric
  $routes+=@{destination=$prefix;via=$r.gateway;metric=$r.metric}
 }
 if($q.add.dns){
  Confirm-BootLease
  if((Read-BootNetwork).dns.Count -ne 0){throw 'DNS changed'}
  Set-DnsClientServerAddress -InterfaceIndex $idx -ServerAddresses ([string[]]$q.add.dns)
  $setDNS=$true
 }
 Confirm-BootLease
 $current=Read-BootNetwork
 foreach($a in $ips){
  if(@($current.addresses|Where-Object {$_.ip -eq $a.ip -and $_.prefix -eq $a.prefix -and $_.skip -eq $a.skip}).Count -ne 1){throw 'address mismatch'}
 }
 foreach($r in $routes){
  if(@($current.routes|Where-Object {$_.gateway -eq $r.via -and $_.metric -eq $r.metric}).Count -ne 1){throw 'gateway mismatch'}
 }
 if($setDNS -and ($current.dns -join ',') -ine ($q.add.dns -join ',')){throw 'DNS mismatch'}
 @{applied=$true}|ConvertTo-Json -Compress
} catch {
 # Roll back only entries this invocation added, still on this exact adapter.
 if((Get-BootLink) -eq $idx){
  if($setDNS -and ((Read-BootNetwork).dns -join ',') -ieq ($q.add.dns -join ',')){
   Set-DnsClientServerAddress -InterfaceIndex $idx -ResetServerAddresses
  }
  foreach($r in $routes){
   $ours=@(Get-NetRoute -InterfaceIndex $idx -DestinationPrefix $r.destination -NextHop $r.via -ErrorAction SilentlyContinue | Where-Object RouteMetric -eq $r.metric)
   if($ours.Count -eq 1){Remove-NetRoute -InterfaceIndex $idx -DestinationPrefix $r.destination -NextHop $r.via -Confirm:$false}
  }
  foreach($a in $ips){
   $ours=@(Get-NetIPAddress -InterfaceIndex $idx -IPAddress $a.ip -ErrorAction SilentlyContinue | Where-Object {$_.PrefixLength -eq $a.prefix -and $_.SkipAsSource -eq $a.skip -and $_.PrefixOrigin -eq 'Manual'})
   if($ours.Count -eq 1){Remove-NetIPAddress -InterfaceIndex $idx -IPAddress $a.ip -Confirm:$false}
  }
  foreach($family in $dhcp){
   if(@($ips|Where-Object {($_.ip.Contains(':')) -eq ($family -eq 'IPv6')}).Count -and
      @($before.addresses|Where-Object {($_.ip.Contains(':')) -eq ($family -eq 'IPv6')}).Count -eq 0){
    Set-NetIPInterface -InterfaceIndex $idx -AddressFamily $family -Dhcp Enabled
   }
  }
  foreach($family in $released){
   Set-NetIPInterface -InterfaceIndex $idx -AddressFamily $family -Dhcp Enabled
  }
 }
 throw 'check settings'
}
`
