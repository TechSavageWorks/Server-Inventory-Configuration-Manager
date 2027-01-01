package main

// Starting a Hyper-V VM from replicated copies, on the Hyper-V host that
// receives them. A test failover attaches new differencing disks whose
// parents are the copies, so the test VM's writes never reach the copies,
// and holds the copies on the receiver so no round writes into a parent
// while the test runs (that would corrupt the test disks). Ending the test
// turns the test VM off, removes it and its differencing disks, and releases
// the copies; the source never stopped, so the next round sends everything
// that changed meanwhile. A production start attaches the copies themselves
// after the job's cutover and keeps them held.
//
// The copies of all disks must come from the same replication round
// (vmCopyState.Round), so a multi-disk server starts from one moment.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type replCopyInfo struct {
	Name          string    `json:"name"`
	Size          int64     `json:"size"`
	Complete      bool      `json:"complete"`
	Verified      bool      `json:"verified"`
	Round         string    `json:"round,omitempty"`
	Job           string    `json:"job,omitempty"`
	RecoveryPoint time.Time `json:"recoveryPoint,omitempty"`
	Updated       time.Time `json:"updated"`
	Busy          bool      `json:"busy"`
	Held          string    `json:"held,omitempty"`
	// Generation is 1 (BIOS) or 2 (UEFI), read from a finished copy; 0
	// while the copy is being written.
	Generation int `json:"generation"`
	// Machine is the source computer's shape, when the sender recorded it.
	Machine *vmSourceMachine `json:"machine,omitempty"`
}

// replParseRound splits a round tag (job ID @ recovery point).
func replParseRound(round string) (string, time.Time) {
	at := strings.LastIndex(round, "@")
	if at < 0 {
		return "", time.Time{}
	}
	when, err := time.Parse(time.RFC3339, round[at+1:])
	if err != nil {
		return "", time.Time{}
	}
	return round[:at], when
}

// replListCopies lists the VHDX copies in a receiver folder with their copy
// records.
func replListCopies(folder string, busy func(string) bool, held func(string) string) ([]replCopyInfo, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		if os.IsNotExist(err) {
			return []replCopyInfo{}, nil
		}
		return nil, err
	}
	copies := []replCopyInfo{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(name), ".vhdx") {
			continue
		}
		path := filepath.Join(folder, name)
		state, err := loadVMCopyState(path)
		if err != nil || state == nil {
			continue // not a copy this application made
		}
		info := replCopyInfo{Name: name, Size: state.Size, Complete: state.Complete, Verified: state.Verified, Round: state.Round, Updated: state.Updated}
		info.Job, info.RecoveryPoint = replParseRound(state.Round)
		if info.Job == "" && state.Writer != "" && state.Writer != vmReceiverComparing {
			info.Job = state.Writer
		}
		info.Machine = state.Machine
		if busy != nil {
			info.Busy = busy(name)
		}
		if held != nil {
			info.Held = held(name)
		}
		if info.Complete && !info.Busy {
			info.Generation = replDetectGeneration(path)
		}
		copies = append(copies, info)
	}
	sort.Slice(copies, func(a, b int) bool { return strings.ToLower(copies[a].Name) < strings.ToLower(copies[b].Name) })
	return copies, nil
}

// replDetectGeneration reads the protective MBR and GPT header of a copy: a
// GPT disk boots with UEFI (generation 2), anything else with BIOS.
func replDetectGeneration(path string) int {
	image, err := openDiskImage(path)
	if err != nil {
		return 1
	}
	defer image.Close()
	header := make([]byte, 520)
	if _, err := image.ReadAt(header, 512); err != nil {
		return 1
	}
	if string(header[:8]) == "EFI PART" {
		return 2
	}
	return 1
}

// replCheckCopies refuses copies that are unfinished, being received, held,
// or from different rounds.
func replCheckCopies(chosen []replCopyInfo) error {
	if len(chosen) == 0 {
		return errors.New("choose the copied disks to start the VM from")
	}
	round := chosen[0].Round
	for _, info := range chosen {
		switch {
		case info.Busy:
			return fmt.Errorf("%s is being received right now; wait for the round to finish", info.Name)
		case info.Held != "":
			return fmt.Errorf("%s is already in use: %s", info.Name, info.Held)
		case !info.Complete:
			return fmt.Errorf("%s is not a finished copy yet; wait for a round to finish", info.Name)
		case info.Round != round:
			return fmt.Errorf("%s and %s come from different replication rounds; wait for the round in progress to finish so every disk is from the same moment", chosen[0].Name, info.Name)
		}
	}
	return nil
}

// replMissingCopies names the copies of the chosen disks' job that are not
// chosen: a VM started without one of its disks doesn't start, or runs
// without its data (rule 685). without names those the operator confirmed.
func replMissingCopies(chosen, all []replCopyInfo, without []string) []string {
	jobs, known := map[string]bool{}, map[string]bool{}
	for _, info := range chosen {
		if info.Job != "" {
			jobs[info.Job] = true
		}
		known[strings.ToLower(info.Name)] = true
	}
	for _, name := range without {
		known[strings.ToLower(strings.TrimSpace(name))] = true
	}
	missing := []string{}
	for _, info := range all {
		if jobs[info.Job] && !known[strings.ToLower(info.Name)] {
			missing = append(missing, info.Name)
		}
	}
	return missing
}

type replFailoverRequest struct {
	Mode       string   `json:"mode"` // test or production
	Name       string   `json:"name"`
	Copies     []string `json:"copies"` // boot disk first
	Generation int      `json:"generation"`
	CPUs       int      `json:"cpus"`
	MemoryMB   int64    `json:"memoryMB"`
	SecureBoot string   `json:"secureBoot"` // windows, linux or off
	TPM        bool     `json:"tpm"`
	Switch     string   `json:"switch"`
	VLAN       int      `json:"vlan"`
	Start      bool     `json:"start"`
	// Cluster makes a production VM highly available in this host's
	// failover cluster (a test VM never joins the cluster).
	Cluster bool `json:"cluster,omitempty"`
	// Adapters is how many network adapters the VM gets (the source's
	// count); 0 means one. Without Networks every adapter is on Switch and
	// VLAN.
	Adapters int `json:"adapters,omitempty"`
	// Networks gives each adapter its own switch and VLAN, in adapter
	// order (one entry per adapter); empty uses Switch and VLAN for all.
	Networks []replAdapterNetwork `json:"networks,omitempty"`
	// JoinNetwork is the operator's confirmation that a test VM may join
	// an external switch, where it can meet the running source server.
	JoinNetwork bool `json:"joinNetwork,omitempty"`
	// TimeSyncOff turns Hyper-V's Time Synchronization service off for a
	// production VM that is a domain controller (vmtimesync.go, rule 371:
	// the page sends it unless the job's migration plan keeps it on).
	// Never for a test VM.
	TimeSyncOff bool `json:"timeSyncOff,omitempty"`
	// Without names the copies of the same job that the operator confirmed
	// the VM starts without (replMissingCopies).
	Without []string `json:"without,omitempty"`
	// wholeJob marks a request built from the job's own list of disks, so
	// an old file of a disk that left the job doesn't stop it.
	wholeJob bool
}

// replAdapterNetwork is one adapter's switch ("" is not connected) and
// VLAN (0 is none).
type replAdapterNetwork struct {
	Switch string `json:"switch"`
	VLAN   int    `json:"vlan"`
}

// adapterNetworks lists every adapter's switch and VLAN.
func (r replFailoverRequest) adapterNetworks() []replAdapterNetwork {
	if len(r.Networks) > 0 {
		out := make([]replAdapterNetwork, len(r.Networks))
		for i, n := range r.Networks {
			out[i] = replAdapterNetwork{Switch: strings.TrimSpace(n.Switch), VLAN: n.VLAN}
		}
		return out
	}
	count := r.Adapters
	if count < 1 {
		count = 1
	}
	out := make([]replAdapterNetwork, count)
	for i := range out {
		out[i] = replAdapterNetwork{Switch: strings.TrimSpace(r.Switch), VLAN: r.VLAN}
	}
	return out
}

// replTestSwitches is every switch the request connects an adapter to.
func replTestSwitches(r replFailoverRequest) []string {
	names := []string{}
	for _, n := range r.adapterNetworks() {
		if n.Switch != "" && !vmContains(names, n.Switch) {
			names = append(names, n.Switch)
		}
	}
	return names
}

// replTestNetworkRisk refuses a test VM on an external switch unless the
// operator confirmed it: a test copy has the source's computer name and IP
// addresses, so beside the running source it causes address conflicts and
// can reset the computer account in the domain. Not connected, internal and
// private switches are always allowed.
func replTestNetworkRisk(r replFailoverRequest, switchType string) error {
	return replTestNetworkRiskOn(r, r.Switch, switchType)
}

// replTestNetworkRiskOn checks one switch an adapter of the request joins.
func replTestNetworkRiskOn(r replFailoverRequest, name, switchType string) error {
	if r.Mode != "test" || strings.TrimSpace(name) == "" || r.JoinNetwork || !strings.EqualFold(strings.TrimSpace(switchType), "External") {
		return nil
	}
	return fmt.Errorf("%s is an external switch: a test VM there has the same name and IP addresses as the running source and can disrupt it. Choose Not connected or an internal or private switch, or confirm that the test VM may join that network", name)
}

// replFailover records a VM started from copies, so a test can be ended
// after the application restarts.
type replFailover struct {
	Verification  *replTargetTest `json:"verification,omitempty"`
	ID            string          `json:"id"`
	Mode          string          `json:"mode"`
	Name          string          `json:"name"`
	VMID          string          `json:"vmId"`
	Copies        []string        `json:"copies"`
	Children      []string        `json:"children,omitempty"`
	Folder        string          `json:"folder"`
	Switch        string          `json:"switch,omitempty"`
	RecoveryPoint time.Time       `json:"recoveryPoint,omitempty"`
	Started       time.Time       `json:"started"`
	// NotStarted: the VM was only created, as asked.
	NotStarted    bool   `json:"notStarted,omitempty"`
	ClusterResult string `json:"clusterResult,omitempty"`
	// Notes are what the creation reported, such as time synchronization
	// turned off for a domain controller.
	Notes []string `json:"notes,omitempty"`
}

var replVMNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._()-]{0,99}$`)

// replFailoverPlan builds the Hyper-V VM for the copies in folder. For a
// test, the disks are differencing children made in testFolder.
const replTestVMNote = "Test failover from replicated copies by Server Inventory and Migration Manager"

func replFailoverPlan(request replFailoverRequest, folder, testFolder string) (*vmHyperVPlan, []string, error) {
	request.Name = strings.TrimSpace(request.Name)
	if !replVMNamePattern.MatchString(request.Name) {
		return nil, nil, errors.New("type a VM name of letters, digits, spaces, dots, dashes, underscores or brackets")
	}
	if request.Mode != "test" && request.Mode != "production" {
		return nil, nil, errors.New("choose a test or a production start")
	}
	if request.Generation != 1 && request.Generation != 2 {
		return nil, nil, errors.New("choose generation 1 (BIOS) or 2 (UEFI)")
	}
	if request.CPUs < 1 || request.CPUs > 240 {
		return nil, nil, errors.New("choose 1 to 240 virtual processors")
	}
	if request.MemoryMB < 512 || request.MemoryMB > 12<<20 {
		return nil, nil, errors.New("choose at least 512 MB of memory")
	}
	if request.VLAN < 0 || request.VLAN > 4094 {
		return nil, nil, errors.New("the VLAN must be 1 to 4094, or empty")
	}
	if len(request.Copies) == 0 {
		return nil, nil, errors.New("choose the copied disks to start the VM from")
	}
	plan := &vmHyperVPlan{Name: request.Name, Generation: request.Generation, CPUs: request.CPUs, MemoryBytes: (request.MemoryMB + request.MemoryMB%2) << 20, Start: request.Start}
	plan.Path = filepath.Join(testFolder, request.Name)
	plan.ClusterRole = request.Cluster && request.Mode == "production"
	if request.TimeSyncOff && request.Mode == "production" {
		plan.TimeSyncOff, plan.TimeSyncWhy = true, "its live server job found the domain controller role"
	}
	plan.Notes = "Started from replicated copies by Server Inventory and Migration Manager (production)."
	if request.Mode == "test" {
		plan.Notes = replTestVMNote + ". Ending the test in the application removes this VM and its test disks."
	}
	if request.Generation == 2 {
		switch request.SecureBoot {
		case "windows":
			plan.SecureBoot, plan.SecureBootTemplate = true, "MicrosoftWindows"
		case "linux":
			plan.SecureBoot, plan.SecureBootTemplate = true, "MicrosoftUEFICertificateAuthority"
		case "off", "":
		default:
			return nil, nil, errors.New("choose Windows, Linux or no secure boot")
		}
		plan.TPM = request.TPM
	}
	seen := map[string]bool{}
	children := []string{}
	for index, name := range request.Copies {
		if strings.ContainsAny(name, `/\:`) || strings.Contains(name, "..") || !strings.EqualFold(filepath.Ext(name), ".vhdx") || seen[strings.ToLower(name)] {
			return nil, nil, fmt.Errorf("%q is not one of the copies", name)
		}
		seen[strings.ToLower(name)] = true
		parent := filepath.Join(folder, name)
		if request.Mode == "production" {
			plan.Disks = append(plan.Disks, parent)
			continue
		}
		child := filepath.Join(testFolder, request.Name, fmt.Sprintf("test-%d-%s", index, name))
		plan.Disks = append(plan.Disks, child)
		children = append(children, child)
	}
	if request.Adapters < 0 || request.Adapters > 8 {
		return nil, nil, errors.New("choose 1 to 8 network adapters")
	}
	if len(request.Networks) > 0 {
		want := request.Adapters
		if want < 1 {
			want = 1
		}
		if len(request.Networks) != want {
			return nil, nil, fmt.Errorf("choose a network for each of the %d network adapters", want)
		}
	}
	for index, network := range request.adapterNetworks() {
		if network.VLAN < 0 || network.VLAN > 4094 {
			return nil, nil, fmt.Errorf("network adapter %d: the VLAN must be 1 to 4094, or empty", index+1)
		}
		label := "Network Adapter"
		if index > 0 {
			label = fmt.Sprintf("Network Adapter %d", index+1)
		}
		plan.Adapters = append(plan.Adapters, vmHyperVAdapter{Label: label, Switch: network.Switch, VLAN: network.VLAN})
	}
	return plan, children, nil
}

// replFailoverScript returns the PowerShell that makes the test disks (for a
// test) and creates the VM. It refuses existing test disks and VM names.
func replFailoverScript(plan *vmHyperVPlan, folder string, copies, children []string) string {
	return replFailoverScriptWith(plan, folder, copies, children, false)
}

// replFailoverScriptWith, with prebuilt, uses test disks this application
// already wrote at a recovery point (vmBuildPointDisk): each must exist
// and be a differencing disk of its copy.
func replFailoverScriptWith(plan *vmHyperVPlan, folder string, copies, children []string, prebuilt bool) string {
	var s strings.Builder
	if len(children) > 0 {
		// A test VM runs beside its source, so it never gets the source's
		// BIOS identity (vmidentity.go).
		test := *plan
		test.BIOSGUID, test.BIOSSerial = "", ""
		test.Checkpoint = false
		plan = &test
		s.WriteString("$ErrorActionPreference = 'Stop'\nImport-Module Hyper-V\n")
		fmt.Fprintf(&s, "if (Hyper-V\\Get-VM -Name %s -ErrorAction SilentlyContinue) { throw ('A Hyper-V VM named ' + %s + ' already exists; nothing was changed.') }\n", vmPSQuote(plan.Name), vmPSQuote(plan.Name))
		fmt.Fprintf(&s, "New-Item -ItemType Directory -Force -Path %s | Out-Null\n", vmPSQuote(filepath.Dir(children[0])))
		for index, child := range children {
			parent := filepath.Join(folder, copies[index])
			if prebuilt {
				fmt.Fprintf(&s, "$vhd = Hyper-V\\Get-VHD -Path %s\n", vmPSQuote(child))
				fmt.Fprintf(&s, "if ($vhd.VhdType -ne 'Differencing' -or ($vhd.ParentPath -replace '^\\\\\\\\\\?\\\\','') -ne %s) { throw ('The test disk ' + %s + ' is not a differencing disk of its copy; nothing was created.') }\n", vmPSQuote(parent), vmPSQuote(child))
				continue
			}
			fmt.Fprintf(&s, "if (Test-Path -LiteralPath %s) { throw ('The test disk ' + %s + ' already exists; end the earlier test first.') }\n", vmPSQuote(child), vmPSQuote(child))
			fmt.Fprintf(&s, "Hyper-V\\New-VHD -Path %s -ParentPath %s -Differencing | Out-Null\n", vmPSQuote(child), vmPSQuote(parent))
		}
	}
	s.WriteString(plan.Script())
	return s.String()
}

// replFailoverEndScript turns the test VM off and removes it and its test
// disks. It checks the VM's ID and name, and removes only the differencing
// disks it made, each checked to be a child of its copy.
func replFailoverEndScript(f replFailover, folder string) string {
	var s strings.Builder
	line := func(format string, args ...interface{}) { fmt.Fprintf(&s, format+"\n", args...) }
	line("$ErrorActionPreference = 'Stop'")
	line("Import-Module Hyper-V")
	if f.VMID == "" {
		// No recorded ID: no VM is looked up or removed (never by name).
		line("$vm = $null")
	} else {
		line("$vm = Hyper-V\\Get-VM -Id %s -ErrorAction SilentlyContinue", vmPSQuote(f.VMID))
	}
	line("if ($vm) {")
	line("  if ($vm.Name -ne %s) { throw ('The VM with this ID is now named ' + $vm.Name + '; it was not removed.') }", vmPSQuote(f.Name))
	line("  if ($vm.State -ne 'Off') { Hyper-V\\Stop-VM -VM $vm -TurnOff -Force }")
	line("  Hyper-V\\Remove-VM -VM $vm -Force")
	line("}")
	for index, child := range f.Children {
		parent := filepath.Join(folder, f.Copies[index])
		line("if (Test-Path -LiteralPath %s) {", vmPSQuote(child))
		line("  $vhd = Hyper-V\\Get-VHD -Path %s", vmPSQuote(child))
		line("  if ($vhd.VhdType -ne 'Differencing' -or ($vhd.ParentPath -replace '^\\\\\\\\\\?\\\\','') -ne %s) { throw ('%s is not the test disk this application made; it was left in place.') }", vmPSQuote(parent), strings.ReplaceAll(child, "'", "''"))
		line("  Remove-Item -LiteralPath %s -Force", vmPSQuote(child))
		line("}")
	}
	if len(f.Children) > 0 {
		dir := filepath.Dir(f.Children[0])
		line("if ((Test-Path -LiteralPath %s) -and -not (Get-ChildItem -LiteralPath %s -Recurse -File)) { Remove-Item -LiteralPath %s -Recurse -Force }", vmPSQuote(dir), vmPSQuote(dir), vmPSQuote(dir))
	}
	return s.String()
}

// replNewVMLeft marks an error whose new VM could not be taken away again.
const replNewVMLeft = "It could not be removed again"

// replFailoverUndoScript runs script, which makes plan's VM, and takes the VM
// away again when a later step or its start fails (rule 684): it used to stay
// on the host, off, and blocked the next try. Only the VM object this script
// made is removed, never one found by name, and in production only while it is
// off. Removing a VM never deletes its disks. A test also clears an earlier
// test VM of this application that is off and whose test disks are all gone.
func replFailoverUndoScript(plan *vmHyperVPlan, script string, test bool) string {
	var s strings.Builder
	line := func(format string, args ...interface{}) { fmt.Fprintf(&s, format+"\n", args...) }
	line("$ErrorActionPreference = 'Stop'")
	line("Import-Module Hyper-V")
	line("$vm = $null")
	if test {
		line("foreach ($old in @(Hyper-V\\Get-VM -Name %s -ErrorAction SilentlyContinue)) {", vmPSQuote(plan.Name))
		line("  $oldDisks = @(Hyper-V\\Get-VMHardDiskDrive -VM $old | ForEach-Object { [string]$_.Path })")
		line("  if ($old.Name -eq %s -and $old.Notes -like '%s*' -and [string]$old.State -eq 'Off' -and $oldDisks.Count -gt 0 -and @($oldDisks | Where-Object { -not $_ -or (Test-Path -LiteralPath $_) }).Count -eq 0) { Hyper-V\\Remove-VM -VM $old -Force }", vmPSQuote(plan.Name), replTestVMNote)
		line("}")
	}
	line("try {")
	s.WriteString(script)
	line("")
	line("} catch {")
	line("  $undoWhy = [string]$_.Exception.Message")
	line("  if ($vm) {")
	line("    try {")
	line("      $undoVM = Hyper-V\\Get-VM -Id $vm.Id")
	if test {
		line("      if ([string]$undoVM.State -ne 'Off') { Hyper-V\\Stop-VM -VM $undoVM -TurnOff -Force }")
	} else {
		line("      if ([string]$undoVM.State -ne 'Off') { throw ('it is ' + [string]$undoVM.State) }")
	}
	if plan.ClusterRole {
		line("      Import-Module FailoverClusters")
		line("      $undoGroup = FailoverClusters\\Get-ClusterGroup -VMId $vm.Id -ErrorAction SilentlyContinue")
		line("      if ($undoGroup) { $undoGroup | FailoverClusters\\Remove-ClusterGroup -RemoveResources -Force }")
	}
	line("      Hyper-V\\Remove-VM -VM $undoVM -Force")
	line("      $undoWhy = $undoWhy -replace ' The partly created VM .* was left for review; its copied disks were not changed\\.$', ''")
	line("    } catch { $undoWhy += ' %s (' + [string]$_.Exception.Message + ').' }", replNewVMLeft)
	line("  }")
	line("  throw $undoWhy")
	line("}")
	return s.String()
}

// replStartFailedText is what the page says when plan's VM could not be made
// or started; disksLeft says that a test's disks are still there.
func replStartFailedText(plan *vmHyperVPlan, reason string, disksLeft bool) string {
	lines := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(reason, "\r\n", "\n"), "\n") {
		// What the script reported before it stopped is for the log.
		if at := strings.Index(l, vmSizeMade+" "); at >= 0 {
			l = l[:at]
		}
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	left := " Nothing was left behind, and the copies were not changed."
	if disksLeft {
		left = " Its test disks could not all be removed; delete them in the test failovers folder beside the copies. The copies were not changed."
	}
	if strings.Contains(reason, replNewVMLeft) {
		left = " The new VM " + plan.Name + " is still on the host and could not be removed. Remove it in Hyper-V Manager before the next try; that keeps the copies."
	}
	if strings.Contains(reason, "already exists; nothing was changed") {
		return "A Hyper-V VM named " + plan.Name + " already exists on the host. Nothing was changed. Choose another name, or remove that VM first."
	}
	if mbStartFailedForMemory(reason) {
		return plan.Name + " needs " + vmMemText(plan.MemoryBytes>>20) + " of memory, and the host does not have that much free." + left + " Free memory on the host or choose less for this VM, then try again."
	}
	return "The VM could not be started: " + strings.TrimSuffix(strings.Join(lines, " "), ".") + "." + left
}

// replFailoverStore keeps the started VMs in one JSON file.
type replFailoverStore struct{ path string }

func (s replFailoverStore) Load() ([]replFailover, error) {
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return []replFailover{}, nil
	}
	if err != nil {
		return nil, err
	}
	list := []replFailover{}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	return list, nil
}

func (s replFailoverStore) Save(list []replFailover) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return replWriteFileAtomic(s.path, raw)
}
