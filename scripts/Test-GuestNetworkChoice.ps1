# Rule 582: which IP settings a new VM gets when the recording has no static
# address. Runs the engine's own functions on made-up adapters; nothing on this
# computer is read or changed.
$ErrorActionPreference = 'Stop'
$engine = [IO.Path]::Combine($PSScriptRoot, '..', 'src', 'app', 'Migrate-VmGuest.ps1')
$ast = [Management.Automation.Language.Parser]::ParseFile([IO.Path]::GetFullPath($engine), [ref]$null, [ref]$null)
foreach ($name in 'ConvertTo-SubnetMask', 'Format-AddressWithMask', 'ConvertTo-MacKey', 'Get-AutoAdapterPairs', 'Resolve-OldNetwork') {
    $found = @($ast.FindAll({ param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name }, $false))
    if ($found.Count -ne 1) { throw ('FAIL the engine has no function ' + $name) }
    . ([scriptblock]::Create($found[0].Extent.Text))
}
function Assert([bool]$Condition, [string]$Description) { if (-not $Condition) { throw ('FAIL ' + $Description) }; Write-Host ('PASS ' + $Description) }
$portA = '2B0C7A11-0000-4000-8000-00000000000A'; $portB = '2B0C7A11-0000-4000-8000-00000000000B'
$inUse = 'VMBUS\{f8615163-df3e-46c5-913f-f2d2f965ed0e}\{' + $portA.ToLowerInvariant() + '}'
$second = 'VMBUS\{f8615163-df3e-46c5-913f-f2d2f965ed0e}\{' + $portB.ToLowerInvariant() + '}'
$leftover = 'VMBUS\{f8615163-df3e-46c5-913f-f2d2f965ed0e}\{99999999-0000-4000-8000-000000000001}'
function New-Old([string]$Id, [string]$Address) { [pscustomobject]@{ Name = 'Ethernet'; MacAddress = ''; Dhcp = $false; Static = $true; InstanceId = $Id; Addresses = @([pscustomobject]@{ Address = $Address; PrefixLength = 24; Family = 'IPv4'; Origin = 'Manual' }) } }
function New-Windows([string[]]$Seen, [object[]]$Adapters) { [pscustomobject]@{ Seen = $Seen; State = [pscustomobject]@{ Adapters = $Adapters } } }
function New-Recorded([bool]$Confirmed, [string[]]$Macs) { [pscustomobject]@{ Source = 'Hyper-V host'; Confirmed = $Confirmed; State = [pscustomobject]@{ Adapters = @($Macs | ForEach-Object { [pscustomobject]@{ MacAddress = $_; Dhcp = $true; Static = $false; Addresses = @() } }) } } }
$mac = '00-15-5D-00-00-0A'; $macB = '00-15-5D-00-00-0B'
$map = @([pscustomobject]@{ capture = $mac; oldPort = $portA; mac = '00155D000101' })
$plain = @([pscustomobject]@{ capture = $mac; mac = '00155D000101' })
$two = @($map[0], [pscustomobject]@{ capture = $macB; oldPort = $portB; mac = '00155D000102' })

$windows = New-Windows @($inUse, $leftover) @((New-Old $leftover '192.0.2.61'), (New-Old $inUse '192.0.2.62'))
$choice = Resolve-OldNetwork -Capture (New-Recorded $false @($mac)) -Windows $windows -Present 1 -Map $map
$static = @($windows.State.Adapters | Where-Object { $_.Static })
Assert ($choice.Use -eq 'windows' -and $static.Count -eq 1 -and $static[0].Addresses[0].Address -eq '192.0.2.62' -and $static[0].MacAddress -eq $mac) 'The adapter in use is taken, never the leftover of another server'
$pairs = @(Get-AutoAdapterPairs -Static $static -Present @([pscustomobject]@{ Name = 'Ethernet 2'; MacAddress = '00-15-5D-00-01-01'; Description = 'Microsoft Hyper-V Network Adapter #2'; InterfaceIndex = 7 }) -Map $map)
Assert ($pairs.Count -eq 1 -and $pairs[0].Target.InterfaceIndex -eq 7) 'Its settings go to the new adapter the plan names'

$windows = New-Windows @($inUse, $leftover) @((New-Old $leftover '192.0.2.61'))
Assert ((Resolve-OldNetwork -Capture $null -Windows $windows -Present 1 -Map $map).Use -eq 'dhcp') 'An adapter in use with DHCP stays on DHCP beside a leftover static one'
$windows = New-Windows @($leftover) @((New-Old $leftover '192.0.2.61'))
$choice = Resolve-OldNetwork -Capture (New-Recorded $false @($mac)) -Windows $windows -Present 1 -Map $map
Assert ($choice.Use -eq 'check' -and $choice.Found -match '192\.0\.2\.61') 'Only a leftover is found: nothing is put back and the result says to check'
$windows = New-Windows @($inUse, $leftover) @((New-Old $leftover '192.0.2.61'), (New-Old $inUse '192.0.2.62'))
Assert ((Resolve-OldNetwork -Capture $null -Windows $windows -Present 1 -Map $plain).Use -eq 'check') 'Without the adapter''s key, two old adapters are never guessed between'
$windows = New-Windows @($inUse) @((New-Old $inUse '192.0.2.62'))
Assert ((Resolve-OldNetwork -Capture $null -Windows $windows -Present 1 -Map $plain).Use -eq 'windows' -and $windows.State.Adapters[0].MacAddress -eq $mac) 'Without the key, the only old adapter is taken'

$windows = New-Windows @($inUse, $second) @((New-Old $second '192.0.2.72'))
$choice = Resolve-OldNetwork -Capture (New-Recorded $false @($mac, $macB)) -Windows $windows -Present 2 -Map $two
Assert ($choice.Use -eq 'windows' -and @($windows.State.Adapters).Count -eq 2 -and @($windows.State.Adapters | Where-Object { $_.Static })[0].MacAddress -eq $macB) 'With two adapters the static one keeps its place and the other its recording'

Assert ((Resolve-OldNetwork -Capture (New-Recorded $true @($mac)) -Windows (New-Windows @() @()) -Present 1 -Map $map).Use -eq 'recorded') 'DHCP reported by the running VM stands'
Assert ((Resolve-OldNetwork -Capture (New-Recorded $false @($mac)) -Windows (New-Windows @() @()) -Present 1 -Map $map).Use -eq 'check') 'DHCP recorded while the VM was off is not taken for certain'
Assert ((Resolve-OldNetwork -Capture $null -Windows $null -Present 1 -Map $map).Use -eq 'none') 'Nothing recorded and nothing found is said as such'
