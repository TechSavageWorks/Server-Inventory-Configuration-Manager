package main

// Start this computer as the moved server (AGENTS.md rule 198). A running
// Windows target that received a whole server's copy (Replicate servers, a
// job to this computer's receiver) starts from that copy with Windows' own
// native boot from a virtual disk. Switch-ToCopy.ps1 adds drivers to the copy,
// writes a one-time fix-up into it and adds a boot entry used for the next
// start only. This file holds the rules; boothere_windows.go runs them.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	bhScriptName = "Switch-ToCopy.ps1"
	// bhDescription is the boot entry's name; Undo removes only an entry
	// with this name that points at the copy.
	bhDescription = "Moved server (copy)"
)

// bhOnStart runs inside the copy's one-time fix-up as soon as it starts: the
// copy started, so it becomes the default. Until then this computer's own
// Windows stays the default, and any start that fails goes back to it.
const bhOnStart = `        try { Start-Process -FilePath (Join-Path $env:SystemRoot 'System32\bcdedit.exe') -ArgumentList '/default', '{current}' -Wait -WindowStyle Hidden } catch { }
        $report.steps += , @('Boot entry', 'done', 'The moved server starts by default now. This computer''s earlier Windows stays in the boot menu.')`

var bhEntryPattern = regexp.MustCompile(`^\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}$`)

// bhFacts is what Switch-ToCopy.ps1 -Mode Check reads.
type bhFacts struct {
	Computer       string          `json:"computer"`
	Windows        string          `json:"windows"`
	Build          int             `json:"build"`
	UEFI           bool            `json:"uefi"`
	Image          string          `json:"image"`
	ImageBytes     int64           `json:"imageBytes"`
	VirtualBytes   int64           `json:"virtualBytes"`
	Volume         string          `json:"volume"`
	FileSystem     string          `json:"fileSystem"`
	FreeBytes      int64           `json:"freeBytes"`
	NeedBytes      int64           `json:"needBytes"`
	BitLocker      bool            `json:"bitLocker"`
	MemoryBytes    int64           `json:"memoryBytes"`
	RunningFromVHD bool            `json:"runningFromVhd"`
	Attached       bool            `json:"attached"`
	GuestDrivers   *bhGuestDrivers `json:"guestDrivers"`
	// Rehearsed: CheckFiles tried every write Prepare makes (rule 307,
	// Test-PrepareWrites); a write it could not fix is one of Blocks,
	// starting "Prepare could not write".
	Rehearsed        bool     `json:"rehearsed,omitempty"`
	RehearsalSeconds float64  `json:"rehearsalSeconds,omitempty"`
	Disks            []bhDisk `json:"disks,omitempty"`
	Blocks           []string `json:"blocks"`
	Notes            []string `json:"notes"`
	// BootStorage and WinRE are read by CheckFiles (rule 306).
	BootStorage []sfBootStorage `json:"bootStorage,omitempty"`
	WinRE       *sfWinRE        `json:"winre,omitempty"`
}

// bhParseResult reads Switch-ToCopy.ps1's Result.json (rule 337). Any
// output a PowerShell function leaves on the pipeline becomes part of its
// return value, so Write-Result (Invoke-Prepare) can write an array with
// the result object last: that object is the answer.
func bhParseResult(data []byte) (bhResult, error) {
	var result bhResult
	data = []byte(strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff")))
	err := json.Unmarshal(data, &result)
	if err == nil {
		return result, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(data, &items) != nil {
		return bhResult{}, err
	}
	for i := len(items) - 1; i >= 0; i-- {
		var probe map[string]json.RawMessage
		if json.Unmarshal(items[i], &probe) != nil {
			continue
		}
		if _, ok := probe["ok"]; !ok {
			continue
		}
		var last bhResult
		if e := json.Unmarshal(items[i], &last); e != nil {
			return bhResult{}, e
		}
		return last, nil
	}
	return bhResult{}, err
}

// bhResult is the script's answer for any mode.
type bhResult struct {
	OK           bool                `json:"ok"`
	Error        string              `json:"error"`
	Step         string              `json:"step"`
	Facts        *bhFacts            `json:"facts"`
	PermCheck    *bhPermCheckResult  `json:"permCheck,omitempty"`
	Drivers      int                 `json:"drivers"`
	GuestDrivers json.RawMessage     `json:"guestDrivers"`
	BootDrivers  json.RawMessage     `json:"bootDrivers"`
	Entry        string              `json:"entry"`
	Options      string              `json:"options,omitempty"`
	Removed      bool                `json:"removed"`
	Path         string              `json:"path"`
	Letters      json.RawMessage     `json:"letters"`
	Attached     json.RawMessage     `json:"attached"`
	DataMappings []bhPermDataMapping `json:"dataMappings,omitempty"`
	Deleted      []string            `json:"deleted,omitempty"`
}

// bhRecord is kept in LocalAppData Replication\boothere.json: the boot
// entry this application added, so Undo removes only that one.
type bhRecord struct {
	Image      string    `json:"image"`
	Copy       string    `json:"copy"`
	Job        string    `json:"job,omitempty"`
	Round      string    `json:"round,omitempty"`
	Entry      string    `json:"entry"`
	Drivers    int       `json:"drivers"`
	PreparedAt time.Time `json:"preparedAt"`
	PreparedBy string    `json:"preparedBy,omitempty"`
	RestartAt  time.Time `json:"restartAt,omitempty"`
	Removed    bool      `json:"removed,omitempty"`
	// NeverRan: rolled back before this computer started from the copy.
	NeverRan bool `json:"neverRan,omitempty"`
	// Disarmed: its cutover was stopped, so the next start is this computer's
	// own Windows until the cutover is continued (rule 447).
	Disarmed bool `json:"disarmed,omitempty"`
	// ArmedAt is when a continued cutover set the next start again (rule 688).
	ArmedAt time.Time `json:"armedAt,omitempty"`
	// Data are the server's other disks, attached at every start of the
	// moved server (AGENTS.md rule 214).
	Data []string `json:"data,omitempty"`
}

// Copies are every copy the record holds on the receiver.
func (r *bhRecord) Copies() []string {
	if r == nil || r.Copy == "" {
		return nil
	}
	return append([]string{r.Copy}, r.Data...)
}

// bhDisk is one copy Check looked at.
type bhDisk struct {
	Image        string `json:"image"`
	Windows      bool   `json:"windows"`
	ImageBytes   int64  `json:"imageBytes"`
	VirtualBytes int64  `json:"virtualBytes"`
	Volume       string `json:"volume"`
	Style        string `json:"style,omitempty"`
	Letters      string `json:"letters,omitempty"`
}

// bhPickCopies finds the copies a switch starts from: the copy picked and
// every other copy of the same round, so a server with several disks moves
// whole (AGENTS.md rule 214). Switch-ToCopy.ps1 finds which one holds
// Windows; the others are attached at every start. Only finished copies
// that nothing writes or holds are taken, and the copy picked comes first.
func bhPickCopies(copies []replCopyInfo, name string) ([]replCopyInfo, *userMsg) {
	name = strings.TrimSpace(name)
	var picked *replCopyInfo
	for i := range copies {
		if strings.EqualFold(copies[i].Name, name) {
			picked = &copies[i]
			break
		}
	}
	if name == "" {
		return nil, &userMsg{Say: "No copy was chosen.", Do: "Pick the copy of the server this computer should become."}
	}
	if picked == nil {
		return nil, &userMsg{Say: "The copy " + name + " is not in this computer's receive folder.", Do: "Check the folder, or replicate the server to this computer first."}
	}
	picks := []replCopyInfo{*picked}
	if picked.Round != "" {
		others := []replCopyInfo{}
		for _, c := range copies {
			if c.Round == picked.Round && !strings.EqualFold(c.Name, picked.Name) {
				others = append(others, c)
			}
		}
		sort.Slice(others, func(i, j int) bool { return strings.ToLower(others[i].Name) < strings.ToLower(others[j].Name) })
		picks = append(picks, others...)
	}
	for _, c := range picks {
		if m := bhCopyProblem(c, len(picks) > 1); m != nil {
			return nil, m
		}
	}
	return picks, nil
}

// bhCopyProblem says why one copy cannot be started from or attached.
func bhCopyProblem(c replCopyInfo, several bool) *userMsg {
	of := ""
	if several {
		of = " (one disk of this server)"
	}
	switch {
	case !strings.EqualFold(filepath.Ext(c.Name), ".vhdx"):
		return &userMsg{Say: c.Name + of + " is not a VHDX copy.", Do: "Replicate the server to this computer's receiver, which writes VHDX copies."}
	case c.Busy:
		return &userMsg{Say: c.Name + of + " is being written now.", Do: "Wait for the round to finish, or cut the job over first so the last round is a verified final one."}
	case c.Held != "" && c.Held != bhHoldReason:
		return &userMsg{Say: c.Name + of + " is held: " + c.Held + ".", Do: "End that step first."}
	case !c.Complete:
		return &userMsg{Say: c.Name + of + " is not a whole copy yet.", Do: "Let the next round finish, then try again."}
	}
	return nil
}

// bhJobCopy picks a copy of a job's newest round, for the job's Cut over.
func bhJobCopy(copies []replCopyInfo, job string) (string, *userMsg) {
	best, bestAt, bestComplete := "", time.Time{}, false
	for _, c := range copies {
		if c.Job != job || !strings.EqualFold(filepath.Ext(c.Name), ".vhdx") {
			continue
		}
		_, at := replParseRound(c.Round)
		if best == "" || (c.Complete && !bestComplete) || (c.Complete == bestComplete && (at.After(bestAt) || (at.Equal(bestAt) && strings.ToLower(c.Name) < strings.ToLower(best)))) {
			best, bestAt, bestComplete = c.Name, at, c.Complete
		}
	}
	if best == "" {
		return "", &userMsg{Say: "The job's copy is not in this computer's receive folder.", Do: "Let the job's round finish here first."}
	}
	return best, nil
}

// bhImageList joins the copies' paths for -ImageList ('|' cannot be in a
// Windows path).
func bhImageList(folder string, picks []replCopyInfo) string {
	paths := make([]string, 0, len(picks))
	for _, c := range picks {
		paths = append(paths, filepath.Join(folder, c.Name))
	}
	return strings.Join(paths, "|")
}

// bhSplitRecord turns the copy Prepare found holding Windows into the
// record's boot copy and its other disks.
func bhSplitRecord(picks []replCopyInfo, windowsImage string) (replCopyInfo, []string, error) {
	base := windowsImage
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	var boot *replCopyInfo
	data := []string{}
	for i := range picks {
		if strings.EqualFold(picks[i].Name, base) {
			boot = &picks[i]
		} else {
			data = append(data, picks[i].Name)
		}
	}
	if boot == nil {
		return replCopyInfo{}, nil, fmt.Errorf("the disk found holding Windows (%s) is not one of the copies", base)
	}
	return *boot, data, nil
}

// bhJudge turns the facts into blocks the page shows, adding the ones only
// the copy's record can tell.
func bhJudge(f bhFacts, copy replCopyInfo) []string {
	blocks := append([]string{}, f.Blocks...)
	if copy.Generation == 2 && !f.UEFI {
		blocks = append(blocks, "The copy is of a server that starts with UEFI, but this computer starts with BIOS. Set this VM to start with UEFI (on Hyper-V, create it as a generation 2 VM), then choose Prepare again.")
	}
	if copy.Generation == 1 && f.UEFI {
		blocks = append(blocks, "The copy is of a server that starts with BIOS, but this computer starts with UEFI. Set this VM to start with BIOS (on Hyper-V, create it as a generation 1 VM), then choose Prepare again.")
	}
	return blocks
}

// bhPlan is the AutoFixup plan the copy's one-time fix-up reads: this
// computer's adapters take the source's static settings (read from the
// copy's own registry at first start), the source's hidden adapters are
// removed, data disks come online and Windows is activated if it can be.
// Nothing of VMware's is removed: the source may be any computer.
func bhPlan() ([]byte, error) {
	options := guestAutoFixDefaults()
	options.Tools, options.OldPlatform = false, "Other"
	return json.Marshal(map[string]any{"auto": options, "adapters": []guestAutoFixAdapter{}})
}

// bhFiles are the files written into the copy's ProgramData, base64 by name,
// sent to the script on standard input.
func bhFiles(engine []byte, run string) (map[string]string, error) {
	if len(engine) == 0 {
		return nil, fmt.Errorf("the guest engine is missing")
	}
	plan, err := bhPlan()
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"Migrate-VmGuest.ps1":  bhB64(engine),
		"Plan.json":            bhB64(plan),
		"Run-OfflineFixup.ps1": bhB64([]byte(guestOfflineRunnerScriptWith(run, bhOnStart))),
		"Run-OfflineFixup.cmd": bhB64([]byte(guestOfflineCmd)),
	}, nil
}

// bhUndoAllowed says whether a recorded entry can be removed.
func bhUndoAllowed(r *bhRecord) *userMsg {
	if r == nil || r.Removed || !bhEntryPattern.MatchString(r.Entry) {
		return &userMsg{Say: "No boot entry for a copy was added on this computer.", Do: "Nothing needs removing."}
	}
	return nil
}

// bhRollbackReleases says whether Roll back the move removes this
// computer's boot entry for job and releases the copy it holds (rule 344).
// The caller has already refused while this computer runs from a copy, so a
// recorded restart only means the computer started from the copy before and
// was switched back to its own Windows: the entry and the hold go then too,
// or no later round ever copies that disk again.
func bhRollbackReleases(rec *bhRecord, job string) bool {
	return rec != nil && job != "" && rec.Job == job && bhUndoAllowed(rec) == nil
}

func bhB64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// bhHoldReason holds a prepared copy on the receiver, so no later round
// writes into a copy that has this computer's drivers and the fix-up in it.
const bhHoldReason = "this computer starts from it as the moved server"

// bhAttachFolder is where Prepare puts the attach files inside the copy
// that holds Windows, under ProgramData.
const bhAttachFolder = `Server Inventory and Migration Manager\Attach-Disks`

// bhAttachCmd is the permanent local Group Policy startup line of a moved
// server with more than one disk. It runs the attach script with
// RemoteSigned, never Bypass, and never fails the start.
const bhAttachCmd = "@echo off\r\n\"%SystemRoot%\\System32\\WindowsPowerShell\\v1.0\\powershell.exe\" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File \"%ProgramData%\\Server Inventory and Migration Manager\\Attach-Disks\\Attach-CopyDisks.ps1\"\r\nexit /b 0\r\n"

// bhAttachScript runs at every start of a moved server whose data disks are
// copies (VHDX files) on this computer's own volumes. It attaches each copy
// listed in Disks.json, checks it is the same disk Prepare recorded, brings
// it online and writable, then starts the services that could not start
// while their drive was missing. It changes nothing else, creates no service
// or task and starts no other program. Windows PowerShell 3.0 compatible.
const bhAttachScript = `# Attach the data disks of a moved server (Server Inventory and Migration Manager).
$ErrorActionPreference = 'Stop'
$folder = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Attach-Disks'
$log = Join-Path $folder 'Attach.log'
function Write-AttachLog([string]$text) {
    try {
        if ((Test-Path -LiteralPath $log) -and ((Get-Item -LiteralPath $log).Length -gt 1MB)) {
            Move-Item -LiteralPath $log -Destination ($log + '.1') -Force
        }
        Add-Content -LiteralPath $log -Value ((Get-Date).ToString('yyyy-MM-dd hh:mm:ss tt') + '  ' + $text) -Encoding UTF8
    } catch { }
}
function Find-Image([string]$relative) {
    $volumes = @(Get-WmiObject -Class Win32_Volume -Filter 'DriveType=3' | Where-Object { $_.Name })
    foreach ($v in $volumes) {
        $path = Join-Path $v.Name $relative
        if (Test-Path -LiteralPath $path) { return $path }
    }
    return $null
}
function Get-DiskOf([string]$path) {
    $image = Get-DiskImage -ImagePath $path
    if (-not $image.Attached) { return $null }
    return Get-Disk | Where-Object { $_.Path -eq $image.DevicePath -or $_.Number -eq $image.Number } | Select-Object -First 1
}
function Test-Identity($disk, $want) {
    if ($want.style -eq 'GPT') { return ([string]$disk.Guid).Trim('{}') -eq ([string]$want.id).Trim('{}') }
    return ([string]$disk.Signature) -eq ([string]$want.id)
}
$attached = @()
try {
    $list = @(Get-Content -LiteralPath (Join-Path $folder 'Disks.json') -Raw | ConvertFrom-Json)
} catch {
    Write-AttachLog ('Could not read Disks.json: ' + $_.Exception.Message)
    exit 0
}
foreach ($want in $list) {
    try {
        $path = Find-Image ([string]$want.relative)
        if (-not $path) { Write-AttachLog ('Not found on any volume: ' + $want.relative); continue }
        $disk = Get-DiskOf $path
        if (-not $disk) {
            Mount-DiskImage -ImagePath $path -StorageType VHDX -Access ReadWrite | Out-Null
            Start-Sleep -Seconds 2
            $disk = Get-DiskOf $path
        }
        if (-not $disk) { Write-AttachLog ('Attached but no disk appeared: ' + $path); continue }
        if (-not (Test-Identity $disk $want)) {
            Write-AttachLog ('Not the disk Prepare recorded, detached: ' + $path)
            Dismount-DiskImage -ImagePath $path | Out-Null
            continue
        }
        if ($disk.IsOffline) { Set-Disk -Number $disk.Number -IsOffline $false }
        if ($disk.IsReadOnly) { Set-Disk -Number $disk.Number -IsReadOnly $false }
        $letters = @(Get-Partition -DiskNumber $disk.Number | Where-Object { $_.DriveLetter } | ForEach-Object { [string]$_.DriveLetter + ':' })
        $attached += $letters
        Write-AttachLog ('Attached ' + $path + ' as disk ' + $disk.Number + ' (' + ($letters -join ', ') + ')')
    } catch {
        Write-AttachLog ('Could not attach ' + $want.relative + ': ' + $_.Exception.Message)
    }
}
if ($attached.Count -eq 0) { exit 0 }
function Test-OnAttached([string]$text) {
    if (-not $text) { return $false }
    foreach ($l in $attached) { if ($text -match ('(?i)(^|[\s"=;])' + [regex]::Escape($l))) { return $true } }
    return $false
}
# SQL Server instances whose data or log folders are on an attached drive.
$sqlKeys = @()
try {
    $names = Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Microsoft SQL Server\Instance Names\SQL' -ErrorAction Stop
    foreach ($p in $names.PSObject.Properties) {
        if ($p.Name -like 'PS*') { continue }
        $root = 'HKLM:\SOFTWARE\Microsoft\Microsoft SQL Server\' + $p.Value + '\MSSQLServer'
        $text = ''
        try { $text += ' ' + ((Get-ItemProperty -LiteralPath ($root + '\Parameters')).PSObject.Properties | Where-Object { $_.Name -like 'SQLArg*' } | ForEach-Object { ([string]$_.Value).Substring(2) }) -join ' ' } catch { }
        try { $s = Get-ItemProperty -LiteralPath $root; $text += ' ' + [string]$s.DefaultData + ' ' + [string]$s.DefaultLog } catch { }
        $service = if ($p.Name -eq 'MSSQLSERVER') { 'MSSQLSERVER' } else { 'MSSQL$' + $p.Name }
        if (Test-OnAttached $text) { $sqlKeys += @{ service = $service; agent = $(if ($p.Name -eq 'MSSQLSERVER') { 'SQLSERVERAGENT' } else { 'SQLAgent$' + $p.Name }) } }
    }
} catch { }
foreach ($s in $sqlKeys) {
    try {
        $svc = Get-Service -Name $s.service -ErrorAction Stop
        if ($svc.Status -eq 'Running') { Restart-Service -Name $s.service -Force; Write-AttachLog ('Restarted ' + $s.service + ' so it opens its databases on the attached drive') }
        else { Start-Service -Name $s.service; Write-AttachLog ('Started ' + $s.service) }
        $agent = Get-WmiObject -Class Win32_Service -Filter ("Name='" + $s.agent.Replace("'", "''") + "'")
        if ($agent -and $agent.StartMode -eq 'Auto' -and $agent.State -ne 'Running') { Start-Service -Name $s.agent; Write-AttachLog ('Started ' + $s.agent) }
    } catch { Write-AttachLog ('Could not start ' + $s.service + ': ' + $_.Exception.Message) }
}
# Other automatic services whose program is on an attached drive.
foreach ($svc in @(Get-WmiObject -Class Win32_Service -Filter "StartMode='Auto' AND State='Stopped'")) {
    if (-not (Test-OnAttached ([string]$svc.PathName))) { continue }
    try {
        $delayed = (Get-ItemProperty -LiteralPath ('HKLM:\SYSTEM\CurrentControlSet\Services\' + $svc.Name) -ErrorAction SilentlyContinue).DelayedAutostart
        if ($delayed -eq 1) { continue }
        Start-Service -Name $svc.Name
        Write-AttachLog ('Started ' + $svc.Name)
    } catch { Write-AttachLog ('Could not start ' + $svc.Name + ': ' + $_.Exception.Message) }
}
exit 0
`

// bhAttachFiles is what Prepare writes into the copy that holds Windows for
// a server with data disks, as base64 for the script's input.
func bhAttachFiles() map[string]string {
	return map[string]string{
		"Attach-CopyDisks.ps1": base64.StdEncoding.EncodeToString([]byte("\ufeff" + bhAttachScript)),
		"Attach-CopyDisks.cmd": base64.StdEncoding.EncodeToString([]byte(bhAttachCmd)),
	}
}

// replHeldMessage says why the target holds a copy (rule 344): a test VM
// started from it, or the target was prepared to start from it as the moved
// server, which only Roll back the move or Finish the move ends.
func replHeldMessage(err error) string {
	if err != nil && strings.Contains(err.Error(), bhHoldReason) {
		return "Paused: the target was prepared to start from this copy as the moved server, so it keeps the copy as it is. Roll back the move (or Finish the rollback, when the old server already runs again) releases it, and rounds then resume by themselves."
	}
	if err != nil && strings.Contains(err.Error(), "the production VM ") {
		return "Paused: a new server runs from this copy on the target, so the copy stays as it is. Roll the move back to replicate again."
	}
	return "Paused while a VM runs from the copy on the target (a test failover). Rounds resume by themselves when the test ends."
}
