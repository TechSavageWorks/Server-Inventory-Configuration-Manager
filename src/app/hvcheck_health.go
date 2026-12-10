package main

// Read-only health checks of Hyper-V hosts and clusters (rule 190; 2026-12-08,
// owner at MCHC: "I shouldn't have to type any PowerShell in for any kind of
// discovery review or anything if using the app"). Each check reads what an
// engineer would otherwise type by hand: the cluster's VMs and duplicates,
// checkpoints and differencing disks, the guest integration services the
// application relies on, ports between the nodes, SMB sessions and leftover
// temporary shares, services that run as a person's account, the backup agent
// and endpoint protection. The facts come from hvCheckHealthBody, which only
// reads; a Fix is always guidance or a step this application already owns.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// hvCheckGuest is one VM a host holds.
type hvCheckGuest struct {
	Name        string   `json:"name"`
	ID          string   `json:"id"`
	State       string   `json:"state"`
	Clustered   bool     `json:"clustered"`
	Checkpoints []string `json:"checkpoints"`
	DiffDisks   []string `json:"diffDisks"`
	// Integration services by role: kvp, gsi, heartbeat. Each is
	// "off" when turned off, else Windows' status ("OK", "No Contact").
	KVP       string `json:"kvp"`
	GSI       string `json:"gsi"`
	Heartbeat string `json:"heartbeat"`
	// MemoryMB is the memory the VM holds (its startup memory while off).
	MemoryMB int64 `json:"memoryMB"`
}

// hvCheckSMB is what a host's SMB server and client hold.
type hvCheckSMB struct {
	Read bool `json:"read"`
	// TempShares are shares named only by a GUID, which backup and copy
	// tools create for one job and leave behind when the job is cut short.
	TempShares []string `json:"tempShares"`
	// IdleSessions are sessions idle for more than a day, as "user from
	// client".
	IdleSessions []string `json:"idleSessions"`
	// Mixed are servers this host is connected to as more than one user,
	// as "server: user1, user2" (Windows error 1219 comes from this).
	Mixed []string `json:"mixed"`
}

// hvCheckService is a service the check reads: one that runs as an
// account, or a backup or endpoint protection agent.
type hvCheckService struct {
	Name      string `json:"name"`
	Display   string `json:"display"`
	State     string `json:"state"`
	StartMode string `json:"startMode"`
	Account   string `json:"account"`
}

// hvCheckPort is one TCP connect from a host to another computer.
type hvCheckPort struct {
	To   string `json:"to"`
	Port int    `json:"port"`
	OK   bool   `json:"ok"`
}

const hvCheckHealthBody = `Try-Read 'Virtual machines' {
    if (Get-Command -Module Hyper-V -Name Get-VM -ErrorAction SilentlyContinue) {
        $result.guests = @(Hyper-V\Get-VM | ForEach-Object {
            $vm = $_
            $g = @{ name = [string]$vm.Name; id = [string]$vm.Id; state = [string]$vm.State; clustered = [bool]$vm.IsClustered; checkpoints = @(); diffDisks = @(); kvp = ''; gsi = ''; heartbeat = ''; memoryMB = [int64]([double]$vm.MemoryAssigned / 1MB) }
            if ($g.memoryMB -le 0) { $g.memoryMB = [int64]([double]$vm.MemoryStartup / 1MB) }
            try { $g.checkpoints = @(Hyper-V\Get-VMSnapshot -VM $vm -ErrorAction Stop | ForEach-Object { [string]$_.Name }) } catch { }
            try { $g.diffDisks = @(Hyper-V\Get-VMHardDiskDrive -VM $vm | Where-Object { [string]$_.Path -match '\.avhdx?$' } | ForEach-Object { [string]$_.Path }) } catch { }
            try {
                foreach ($s in @(Hyper-V\Get-VMIntegrationService -VM $vm)) {
                    $sid = ([string]$s.Id).ToUpper(); $v = 'off'; if ($s.Enabled) { $v = [string]$s.PrimaryStatusDescription; if (-not $v) { $v = 'Unknown' } }
                    if ($sid.EndsWith('2A34B1C2-FD73-4043-8A5B-DD2159BC743F')) { $g.kvp = $v }
                    elseif ($sid.EndsWith('6C09BB55-D683-4DA0-8931-C9BF705F6480')) { $g.gsi = $v }
                    elseif ($sid.EndsWith('84EAAE65-2F2E-45F5-9BB5-0E857DC8EB47')) { $g.heartbeat = $v }
                }
            } catch { }
            $g
        })
    }
}
Try-Read 'SMB' {
    $smb = @{ read = $true; tempShares = @(); idleSessions = @(); mixed = @() }
    $smb.tempShares = @(Get-SmbShare -ErrorAction Stop | Where-Object { [string]$_.Name -match '^\{?[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}?\$?$' } | ForEach-Object { [string]$_.Name + ' (' + [string]$_.Path + ')' })
    try { $smb.idleSessions = @(Get-SmbSession -ErrorAction Stop | Where-Object { [long]$_.SecondsIdle -gt 86400 } | ForEach-Object { [string]$_.ClientUserName + ' from ' + [string]$_.ClientComputerName }) } catch { }
    try { $smb.mixed = @(Get-SmbConnection -ErrorAction Stop | Group-Object -Property ServerName | Where-Object { @($_.Group | ForEach-Object { [string]$_.UserName } | Sort-Object -Unique).Count -gt 1 } | ForEach-Object { [string]$_.Name + ': ' + ((@($_.Group | ForEach-Object { [string]$_.UserName } | Sort-Object -Unique)) -join ', ') }) } catch { }
    $result.smb = $smb
}
Try-Read 'Services' {
    $builtin = '^(|LocalSystem|\.\\LocalSystem|NT AUTHORITY\\.*|NT SERVICE\\.*)$'
    $agents = '(?i)acronis|sentinel|falcon|crowdstrike|windefend|^sense$|defender|sophos|cylance|carbon ?black|cbdefense|trend ?micro|bitdefender|\beset\b|huntress|malwarebytes|webroot|cortex|traps|^mms$'
    $result.services = @(Get-CimInstance -ClassName Win32_Service | Where-Object { ([string]$_.StartName -notmatch $builtin) -or ([string]$_.Name -match $agents) -or ([string]$_.DisplayName -match $agents) } | ForEach-Object { @{ name = [string]$_.Name; display = [string]$_.DisplayName; state = [string]$_.State; startMode = [string]$_.StartMode; account = [string]$_.StartName } })
}
Try-Read 'Ports' {
    $result.ports = @(foreach ($peer in $wantPeers) { foreach ($port in @(445, 135)) {
        $ok = $false; try { $t = New-Object Net.Sockets.TcpClient; $wait = $t.BeginConnect($peer, $port, $null, $null); $ok = $wait.AsyncWaitHandle.WaitOne(3000) -and $t.Connected; $t.Close() } catch { }
        @{ to = [string]$peer; port = $port; ok = [bool]$ok }
    } })
}
`

const (
	hvCheckKVPID       = "2A34B1C2-FD73-4043-8A5B-DD2159BC743F"
	hvCheckHeartbeatID = "84EAAE65-2F2E-45F5-9BB5-0E857DC8EB47"
)

func init() {
	read := hvCheckGate{Step: hvCheckStepRead, Phase: hvCheckPre}
	watch := hvCheckGate{Step: hvCheckStepWatch, Phase: hvCheckPost}
	cluster := hvCheckGate{Step: "cluster", Phase: hvCheckPost}
	hvRegisterCheck(hvCheckDef{ID: "cluster-vms", Number: 19, Title: "Cluster VMs and duplicates", Gates: []hvCheckGate{read, cluster, watch}, Run: hvCheckClusterVMsRun})
	hvRegisterCheck(hvCheckDef{ID: "vm-checkpoints", Number: 20, Title: "Checkpoints and differencing disks", Gates: []hvCheckGate{read, watch}, Run: hvCheckVMCheckpointsRun})
	hvRegisterCheck(hvCheckDef{ID: "guest-services", Number: 21, Title: "Guest integration services", Gates: []hvCheckGate{read, watch}, Run: hvCheckGuestServicesRun})
	hvRegisterCheck(hvCheckDef{ID: "node-ports", Number: 22, Title: "File sharing and RPC between computers", Gates: []hvCheckGate{read, {"network", hvCheckPost}, cluster, watch}, Run: hvCheckNodePortsRun})
	hvRegisterCheck(hvCheckDef{ID: "smb-sessions", Number: 23, Title: "SMB sessions and temporary shares", Gates: []hvCheckGate{read, watch}, Run: hvCheckSMBRun})
	hvRegisterCheck(hvCheckDef{ID: "service-accounts", Number: 24, Title: "Services that run as an account", Gates: []hvCheckGate{read, watch}, Run: hvCheckServiceAccountsRun})
	hvRegisterCheck(hvCheckDef{ID: "backup-agent", Number: 25, Title: "Backup agent", Gates: []hvCheckGate{read, watch}, Run: hvCheckBackupAgentRun})
	hvRegisterCheck(hvCheckDef{ID: "edr", Number: 26, Title: "Endpoint protection (information)", Gates: []hvCheckGate{read, watch}, Run: hvCheckEDRRun})
}

// hvCheckHealthScript adds the health reads to a computer's check script,
// just before its result is written.
func hvCheckHealthScript(body string, peers []string) string {
	marker := "$result.warnings = @($warnings)\n"
	return strings.Replace(body, marker, "$wantPeers = "+hvCheckPSList(peers)+"\n"+hvCheckHealthBody+marker, 1)
}

// hvCheckEachReached calls fn for each computer that answered and adds a
// Fail for each that did not.
func hvCheckEachReached(in *hvCheckInput, fn func(name, label string, node *hvCheckNode) []hvCheckResult) []hvCheckResult {
	out := []hvCheckResult{}
	for _, name := range in.computers() {
		node := in.node(name)
		if bad := hvCheckUnreached(name, node); bad != nil {
			out = append(out, *bad)
			continue
		}
		out = append(out, fn(name, hvCheckLabel(name, node), node)...)
	}
	return out
}

// --- 19. Cluster VMs and duplicates -----------------------------------

func hvCheckClusterVMsRun(in *hvCheckInput) []hvCheckResult {
	type seen struct {
		host string
		vm   hvCheckGuest
	}
	byName, byID := map[string][]seen{}, map[string][]seen{}
	clusterName := ""
	if in.Cluster != nil && in.Cluster.Error == "" {
		clusterName = hvCheckEmpty(in.Cluster.Name, in.Plan.Cluster.Name)
	}
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		for _, vm := range node.Guests {
			s := seen{host: label, vm: vm}
			byName[strings.ToLower(vm.Name)] = append(byName[strings.ToLower(vm.Name)], s)
			if vm.ID != "" {
				byID[strings.ToUpper(vm.ID)] = append(byID[strings.ToUpper(vm.ID)], s)
			}
		}
		return r
	})
	target := hvCheckEmpty(clusterName, "Hyper-V hosts")
	names := make([]string, 0, len(byName))
	for key := range byName {
		names = append(names, key)
	}
	sort.Strings(names)
	problems := 0
	for _, key := range names {
		list := byName[key]
		if len(list) < 2 {
			continue
		}
		hosts := []string{}
		for _, s := range list {
			hosts = append(hosts, s.host+" ("+hvCheckEmpty(s.vm.State, "unknown")+")")
		}
		problems++
		out = append(out, hvCheckR(target, "VM "+list[0].vm.Name, hvCheckFail, "On one host", "On "+fmt.Sprint(len(list))+" hosts: "+strings.Join(hosts, ", "), hvFixGuidance,
			"Two VMs with the same name confuse backups, monitoring and this application. Keep the one that runs and is clustered; turn the other off and rename it, then remove it once you are sure it is not needed."))
	}
	for id, list := range byID {
		if len(list) < 2 || strings.EqualFold(list[0].vm.Name, list[1].vm.Name) {
			continue
		}
		problems++
		out = append(out, hvCheckR(target, "VM ID "+id, hvCheckFail, "One VM", list[0].vm.Name+" and "+list[1].vm.Name, hvFixGuidance, "Two hosts hold a VM with the same ID, usually one copy registered twice. Keep the one that runs; remove the other from Hyper-V without deleting its files until you have checked them."))
	}
	if clusterName != "" {
		groups := map[string]hvCheckClusterGroup{}
		for _, g := range in.Cluster.Groups {
			if strings.Contains(strings.ToLower(g.Type), "virtualmachine") {
				groups[strings.ToLower(g.Name)] = g
			}
		}
		for _, key := range names {
			for _, s := range byName[key] {
				if s.vm.Clustered {
					continue
				}
				if _, ok := groups[key]; ok {
					continue
				}
				problems++
				out = append(out, hvCheckR(s.host, "VM "+s.vm.Name, hvCheckWarn, "Clustered", "Not highly available", hvFixGuidance, "This VM runs only on "+s.host+" and stops if that node goes down. Make it highly available in Migration plans or Failover Cluster Manager (Configure Role, Virtual Machine)."))
			}
		}
		gnames := make([]string, 0, len(groups))
		for key := range groups {
			gnames = append(gnames, key)
		}
		sort.Strings(gnames)
		for _, key := range gnames {
			g := groups[key]
			if _, ok := byName[key]; ok || g.Owner == "" || in.node(g.Owner) == nil || !in.node(g.Owner).Reached {
				continue
			}
			problems++
			out = append(out, hvCheckR(clusterName, "Role "+g.Name, hvCheckWarn, "VM on "+g.Owner, "No VM by that name on "+g.Owner, hvFixGuidance, "The cluster role names a VM its owner node does not list. The VM may have been renamed or removed outside the cluster; check the role in Failover Cluster Manager."))
		}
	}
	if problems == 0 && len(byName) > 0 {
		out = append(out, hvCheckR(target, "VMs", hvCheckPass, "Each VM once", fmt.Sprint(len(byName))+" VM(s), each on one host", ""))
	}
	return out
}

// --- 20. Checkpoints and differencing disks ---------------------------

func hvCheckVMCheckpointsRun(in *hvCheckInput) []hvCheckResult {
	count := 0
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		for _, vm := range node.Guests {
			switch {
			case len(vm.Checkpoints) > 0:
				count++
				res := hvCheckR(label, "VM "+vm.Name, hvCheckWarn, "No checkpoints", strings.Join(vm.Checkpoints, ", "), hvFixGuidance,
					"Checkpoints grow without limit, slow the VM, and stop application-aware backups. Applying an old one loses everything since. Remove a checkpoint this application made with Review checkpoints in Migration plans; remove others in Hyper-V Manager once you know they are not needed.")
				hvCheckHealthAppend(&res, vm.DiffDisks)
				r = append(r, res)
			case len(vm.DiffDisks) > 0:
				count++
				r = append(r, hvCheckR(label, "VM "+vm.Name, hvCheckFail, "Runs on its own disks", "Runs on "+strings.Join(vm.DiffDisks, ", ")+" with no checkpoint", hvFixGuidance,
					"A VM on an .avhdx with no checkpoint usually means a merge did not finish. Its data is safe, but backups and live migration may fail. Turn the VM off cleanly and Hyper-V finishes the merge; if it does not, ask for help before deleting any file."))
			}
		}
		return r
	})
	if count == 0 {
		out = append(out, hvCheckR("Hyper-V hosts", "VMs", hvCheckPass, "No checkpoints", "None", ""))
	}
	return out
}

func hvCheckHealthAppend(r *hvCheckResult, disks []string) {
	if len(disks) > 0 {
		r.Evidence = append(r.Evidence, "Running on: "+strings.Join(disks, ", "))
	}
}

// --- 21. Guest integration services -----------------------------------

func hvCheckGuestServicesRun(in *hvCheckInput) []hvCheckResult {
	ok := 0
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		for _, vm := range node.Guests {
			if !strings.EqualFold(vm.State, "Running") {
				continue
			}
			missing := []string{}
			if !strings.EqualFold(vm.Heartbeat, "OK") {
				missing = append(missing, "heartbeat "+hvCheckEmpty(vm.Heartbeat, "not read"))
			}
			if !strings.EqualFold(vm.KVP, "OK") {
				missing = append(missing, "data exchange "+hvCheckEmpty(vm.KVP, "not read"))
			}
			if strings.EqualFold(vm.GSI, "off") || vm.GSI == "" {
				missing = append(missing, "guest services "+hvCheckEmpty(vm.GSI, "not read"))
			}
			if len(missing) == 0 {
				ok++
				continue
			}
			r = append(r, hvCheckR(label, "VM "+vm.Name, hvCheckWarn, "Heartbeat, data exchange and guest services answer", strings.Join(missing, ", "), hvFixGuidance,
				"Without data exchange the application cannot read the VM's addresses and Windows version; without the heartbeat it cannot tell that Windows is up; without guest services it cannot copy files in. Turn them on in the VM's settings (Integration Services) and update the integration services inside older guests."))
		}
		return r
	})
	if ok > 0 && len(out) == 0 {
		out = append(out, hvCheckR("Hyper-V hosts", "Running VMs", hvCheckPass, "Integration services answer", fmt.Sprint(ok)+" VM(s) OK", ""))
	}
	return out
}

// --- 22. File sharing and RPC between computers -----------------------

func hvCheckNodePortsRun(in *hvCheckInput) []hvCheckResult {
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		for _, p := range node.Ports {
			what := map[int]string{445: "file sharing (TCP 445)", 135: "RPC (TCP 135)"}[p.Port]
			if p.OK {
				r = append(r, hvCheckR(label, "To "+p.To+" "+what, hvCheckPass, "Answers", "Answers", ""))
				continue
			}
			r = append(r, hvCheckR(label, "To "+p.To+" "+what, hvCheckFail, "Answers", "No answer in 3 seconds", hvFixGuidance,
				"Live migration, Cluster Shared Volumes, copies and remote reads need file sharing and RPC between these computers. Check the Windows Firewall rules File and Printer Sharing and Windows Management Instrumentation on "+p.To+", and any firewall between them."))
		}
		return r
	})
	return out
}

// --- 23. SMB sessions and temporary shares ----------------------------

func hvCheckSMBRun(in *hvCheckInput) []hvCheckResult {
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		if !node.SMB.Read {
			return
		}
		clean := true
		if len(node.SMB.TempShares) > 0 {
			clean = false
			r = append(r, hvCheckR(label, "Temporary shares", hvCheckWarn, "None", strings.Join(node.SMB.TempShares, "; "), hvFixGuidance,
				"Shares named only by an ID are made by backup and copy jobs and left behind when a job is cut short. Check that no job is running, then remove them in Computer Management (Shared Folders); the folders stay."))
		}
		if len(node.SMB.Mixed) > 0 {
			clean = false
			r = append(r, hvCheckR(label, "Connections as two accounts", hvCheckWarn, "One account per server", strings.Join(node.SMB.Mixed, "; "), hvFixGuidance,
				"Windows allows one account per server: a second sign-in to the same server fails with error 1219 (multiple connections by the same user, using more than one user name). Sign out of the older connection (net use \\\\server /delete) or reach the server by the same name and account each time."))
		}
		if len(node.SMB.IdleSessions) > 0 {
			clean = false
			r = append(r, hvCheckR(label, "Sessions idle over a day", hvCheckWarn, "None", strings.Join(node.SMB.IdleSessions, "; "), hvFixGuidance,
				"Old sessions keep files open and can hold an account that has since changed its password. Close them in Computer Management (Shared Folders, Sessions) once you know who they belong to."))
		}
		if clean {
			r = append(r, hvCheckR(label, "SMB", hvCheckPass, "No leftovers", "None", ""))
		}
		return r
	})
	return out
}

// --- 24. Services that run as an account ------------------------------

// hvCheckBuiltinAccount reports accounts Windows manages itself.
var hvCheckBuiltinAccount = regexp.MustCompile(`(?i)^(|localsystem|\.\\localsystem|nt authority\\.*|nt service\\.*)$`)

// hvCheckPersonAccount guesses that an account belongs to a person: not a
// managed service account (ending in $) and not named like a service.
var hvCheckServiceName = regexp.MustCompile(`(?i)(^|\\)(svc|srv|service|sa[-_]|sql|backup|app|task|sched|gmsa)|(svc|service|_sa)$`)

func hvCheckServiceAccountsRun(in *hvCheckInput) []hvCheckResult {
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		found := false
		for _, s := range node.Services {
			if hvCheckBuiltinAccount.MatchString(strings.TrimSpace(s.Account)) {
				continue
			}
			found = true
			account := strings.TrimSpace(s.Account)
			switch {
			case strings.HasSuffix(account, "$"):
				r = append(r, hvCheckR(label, s.Display, hvCheckPass, "Managed account", account, ""))
			case hvCheckServiceName.MatchString(account):
				r = append(r, hvCheckR(label, s.Display, hvCheckWarn, "Service or managed account", account, hvFixGuidance, "This looks like a service account. Make sure its password does not expire, or use a group managed service account."))
			default:
				r = append(r, hvCheckR(label, s.Display, hvCheckWarn, "Service or managed account", account+" (looks like a person's account)", hvFixGuidance,
					"When that person changes their password or leaves, "+s.Display+" stops starting. Give it its own service account or a group managed service account, and set the new account in the service's Log On tab."))
			}
		}
		if !found {
			r = append(r, hvCheckR(label, "Services", hvCheckPass, "Built-in accounts", "All services use Windows' own accounts", ""))
		}
		return r
	})
	return out
}

// --- 25. Backup agent and 26. Endpoint protection ---------------------

var (
	hvCheckBackupAgent = regexp.MustCompile(`(?i)acronis|^mms$|veeam|\bcommvault\b|datto|cohesity|rubrik`)
	hvCheckEDRAgent    = regexp.MustCompile(`(?i)sentinel|falcon|crowdstrike|windefend|^sense$|defender|sophos|cylance|carbon ?black|cbdefense|trend ?micro|bitdefender|\beset\b|huntress|malwarebytes|webroot|cortex|traps`)
)

func hvCheckAgentsOf(node *hvCheckNode, re *regexp.Regexp) []hvCheckService {
	out := []hvCheckService{}
	for _, s := range node.Services {
		if re.MatchString(s.Name) || re.MatchString(s.Display) {
			out = append(out, s)
		}
	}
	return out
}

func hvCheckBackupAgentRun(in *hvCheckInput) []hvCheckResult {
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		agents := hvCheckAgentsOf(node, hvCheckBackupAgent)
		if len(agents) == 0 {
			r = append(r, hvCheckR(label, "Backup agent", hvCheckPass, "Information", "None found on the host", "", "VMs can still be backed up from inside each guest or by a host-level product installed elsewhere."))
			return
		}
		for _, s := range agents {
			if strings.EqualFold(s.State, "Running") || strings.EqualFold(s.StartMode, "Disabled") || strings.EqualFold(s.StartMode, "Manual") {
				r = append(r, hvCheckR(label, s.Display, hvCheckPass, "Runs when set to start automatically", s.State+", "+s.StartMode, "",
					"Application-aware backup from the host signs in to each guest; endpoint protection may report that as lateral movement. Turn it off in the backup plan when the guest has its own agent."))
				continue
			}
			r = append(r, hvCheckR(label, s.Display, hvCheckWarn, "Running", s.State+", "+s.StartMode, hvFixGuidance, "The backup agent is set to start automatically but is not running, so backups of this host's VMs may fail. Start it in Services and check the backup console."))
		}
		return r
	})
	return out
}

func hvCheckEDRRun(in *hvCheckInput) []hvCheckResult {
	out := hvCheckEachReached(in, func(name, label string, node *hvCheckNode) (r []hvCheckResult) {
		agents := hvCheckAgentsOf(node, hvCheckEDRAgent)
		if len(agents) == 0 {
			r = append(r, hvCheckR(label, "Endpoint protection", hvCheckPass, "Information", "None found", ""))
			return
		}
		list := []string{}
		for _, s := range agents {
			list = append(list, s.Display+" ("+s.State+")")
		}
		r = append(r, hvCheckR(label, "Endpoint protection", hvCheckPass, "Information", strings.Join(list, ", "), "",
			"Shown for information only; the application never changes endpoint protection. docs/EDR-EXCLUSIONS.md lists what the application runs on each computer."))
		return r
	})
	return out
}
