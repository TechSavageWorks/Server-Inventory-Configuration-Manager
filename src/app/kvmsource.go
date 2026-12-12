package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// KVM-family platforms as migration sources (2026-12-09, gap item 10:
// "add Proxmox VE, Nutanix AHV, Scale HyperCore and plain KVM/libvirt as
// migration sources, with inventory and discovery, agentless reads where
// the platform allows and agent fallback otherwise"; owner: parity with
// Veeam Replication, Double-Take, Nutanix Move and StarWind).
//
// Each platform is read into the ordinary vmInventory, so Discovery's tabs,
// readiness, waves, Move VMs and migration plans work unchanged. Proxmox VE
// and plain KVM (libvirt) hosts are read over SSH with their own command line
// tools and copied agentless: each round takes the platform's own snapshot
// of a running VM (Proxmox qm snapshot, libvirt's external disk-only
// snapshot), exports every frozen disk read only with qemu-nbd on the host
// and reads it through the SSH connection (nbd.go), then removes the
// snapshot. Nutanix AHV and Scale HyperCore are read over their REST APIs;
// their VMs move with the in-guest agent (Replicate servers), because
// neither API reads a running VM's disk without making images or exports
// on the platform. Nothing is installed on any host.

const (
	vmSourceProxmox   = "proxmox"
	vmSourceKVM       = "kvm"
	vmSourceNutanix   = "nutanix"
	vmSourceHyperCore = "hypercore"

	kvmServerProxmox   = "Proxmox VE"
	kvmServerLibvirt   = "KVM host"
	kvmServerNutanix   = "Nutanix AHV"
	kvmServerHyperCore = "Scale HyperCore"

	vmConnKindKVM = "kvm"

	// kvmSnapshotName is the snapshot a copy round takes and removes again.
	// Proxmox and libvirt take letters, digits and dashes only.
	kvmSnapshotName = "MigrationManagerCopy"
	// kvmOverlaySuffix ends the file libvirt writes to while a round reads
	// the frozen disk.
	kvmOverlaySuffix = ".migration-manager-copy.qcow2"
	// kvmShutdownWait is how long a cutover waits for the guest to shut down.
	kvmShutdownWait = 10 * time.Minute
	// kvmOutputLimit caps what one read command may print.
	kvmOutputLimit = 64 << 20
)

// vmIsVMwareSource is true for a VM read from vCenter or ESXi.
func vmIsVMwareSource(vm vmMachine) bool { return vm.Source == vmSourceVMware }

// kvmPlatformSource is true for the KVM-family platforms of this file.
func kvmPlatformSource(source string) bool {
	switch source {
	case vmSourceProxmox, vmSourceKVM, vmSourceNutanix, vmSourceHyperCore:
		return true
	}
	return false
}

// kvmAgentless is true where every running VM is copied without an agent
// over SSH (Proxmox VE and libvirt hosts).
func kvmAgentless(source string) bool { return source == vmSourceProxmox || source == vmSourceKVM }

// kvmAgentlessVM is true when this VM can be copied without an agent:
// always on Proxmox VE, KVM and Nutanix AHV, and on HyperCore when the
// cluster was read with an export share (vmMachine.CopyPath).
func kvmAgentlessVM(vm vmMachine) bool {
	switch vm.Source {
	case vmSourceProxmox, vmSourceKVM, vmSourceNutanix:
		return true
	case vmSourceHyperCore:
		return vm.CopyPath == kvmCopyPathExport
	}
	return false
}

// kvmCopyPathExport marks a HyperCore VM read with an export share.
const kvmCopyPathExport = "export"

func kvmServerTypeOf(source string) string {
	switch source {
	case vmSourceProxmox:
		return kvmServerProxmox
	case vmSourceKVM:
		return kvmServerLibvirt
	case vmSourceNutanix:
		return kvmServerNutanix
	case vmSourceHyperCore:
		return kvmServerHyperCore
	}
	return ""
}

// kvmSourceOfServerType is the source of an inventory's ServerType, or "".
func kvmSourceOfServerType(serverType string) string {
	for _, source := range []string{vmSourceProxmox, vmSourceKVM, vmSourceNutanix, vmSourceHyperCore} {
		if strings.EqualFold(serverType, kvmServerTypeOf(source)) {
			return source
		}
	}
	return ""
}

// kvmPlatformWords names a source for messages.
func kvmPlatformWords(source string) string {
	switch source {
	case vmSourceProxmox:
		return "Proxmox VE"
	case vmSourceKVM:
		return "the KVM host"
	case vmSourceNutanix:
		return "Nutanix AHV"
	case vmSourceHyperCore:
		return "Scale HyperCore"
	}
	return "the source platform"
}

// kvmQuote quotes one word for a POSIX shell.
func kvmQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

var (
	kvmVMIDPattern   = regexp.MustCompile(`^[1-9][0-9]{1,8}$`)
	kvmUUIDPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	kvmNodePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)
	kvmTargetPattern = regexp.MustCompile(`^[a-z]{2,4}[a-z0-9]{1,6}$`)
	kvmHostPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:\-]{0,252}$`)
	// kvmPathPattern is a disk path safe to pass (quoted) to a shell: no
	// control characters and no parent folder steps.
	kvmPathPattern = regexp.MustCompile(`^[^\x00-\x1f]+$`)
)

func kvmSafePath(path string) bool {
	return len(path) <= 1024 && kvmPathPattern.MatchString(path) && !strings.Contains(path, "/../") && !strings.HasSuffix(path, "/..")
}

// kvmSizeBytes reads sizes like 32G, 512M, 1T or plain bytes.
func kvmSizeBytes(text string) int64 {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	unit := int64(1)
	switch text[len(text)-1] {
	case 'K', 'k':
		unit = 1 << 10
	case 'M', 'm':
		unit = 1 << 20
	case 'G', 'g':
		unit = 1 << 30
	case 'T', 't':
		unit = 1 << 40
	}
	if unit != 1 {
		text = text[:len(text)-1]
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || value < 0 {
		return 0
	}
	return int64(value * float64(unit))
}

// kvmSession is what Discovery keeps for a platform it read: the account
// (in memory only, never saved or shown) and what a copy needs to reach
// each node again.
type kvmSession struct {
	Source string
	Server string
	SSH    replSSHTarget
	// NodeAddress and NodeKeys reach the other nodes of a Proxmox cluster:
	// each node's address and the SHA256 fingerprints its host keys have in
	// the cluster's own known_hosts.
	NodeAddress map[string]string
	NodeKeys    map[string][]string
	// API is the REST account of Nutanix or HyperCore.
	API vmTargetConnection
	// Share is where HyperCore exports VMs for agentless copies.
	Share kvmExportShare
}

// kvmSessions holds the sessions of every platform open in Discovery,
// by lower-case server name.
type kvmSessions struct {
	mu   sync.Mutex
	list map[string]*kvmSession
}

func (s *kvmSessions) Set(session *kvmSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.list == nil {
		s.list = map[string]*kvmSession{}
	}
	s.list[strings.ToLower(session.Server)] = session
}

func (s *kvmSessions) Get(server string) *kvmSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session := s.list[strings.ToLower(strings.TrimSpace(server))]; session != nil {
		copy := *session
		return &copy
	}
	return nil
}

func (s *kvmSessions) Forget(server string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session := s.list[strings.ToLower(strings.TrimSpace(server))]; session != nil {
		session.SSH.Password, session.API.Password, session.Share.Password = "", "", ""
	}
	delete(s.list, strings.ToLower(strings.TrimSpace(server)))
}

// kvmShell runs one command on a host and returns its standard output.
// Tests replace it.
type kvmShell interface {
	Run(ctx context.Context, command string) (string, error)
}

// kvmSSHShell runs commands over one SSH connection, as root through sudo
// (the password reaches sudo only on standard input) unless the account is
// root.
type kvmSSHShell struct {
	client *ssh.Client
	target replSSHTarget
}

func (s *kvmSSHShell) Run(ctx context.Context, command string) (string, error) {
	session, err := s.client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	line, stdin := replSSHSudo(s.target, "sh -c "+kvmQuote(command))
	var out, errOut replLimitedBuffer
	out.limit, errOut.limit = kvmOutputLimit, 16<<10
	session.Stdout, session.Stderr, session.Stdin = &out, &errOut, stdin
	done := make(chan error, 1)
	go func() { done <- session.Run(line) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		session.Signal(ssh.SIGTERM)
		return "", ctx.Err()
	}
	if err != nil {
		message := strings.TrimSpace(replSSHScrub(errOut.String(), s.target.Password))
		if message == "" {
			message = err.Error()
		}
		return out.String(), errors.New(kvmFirstLines(message, 3))
	}
	return out.String(), nil
}

// kvmFirstLines keeps the first n lines of a command's error output.
func kvmFirstLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}

// kvmSections splits output printed as "@@<tag> <name>" lines followed by
// their text.
func kvmSections(output string) []kvmSection {
	sections := []kvmSection{}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "@@") {
			fields := strings.Fields(strings.TrimPrefix(line, "@@"))
			if len(fields) == 0 {
				continue
			}
			sections = append(sections, kvmSection{Tag: fields[0], Args: fields[1:]})
			continue
		}
		if n := len(sections); n > 0 {
			sections[n-1].Text += line + "\n"
		}
	}
	return sections
}

type kvmSection struct {
	Tag  string
	Args []string
	Text string
}

// kvmFinishInventory fills counts and sorts an inventory built by a reader.
func kvmFinishInventory(inventory *vmInventory) {
	hostVMs := map[string]int{}
	networkVMs := map[string]int{}
	datastoreVMs := map[string]int{}
	for i := range inventory.VMs {
		vm := &inventory.VMs[i]
		hostVMs[vm.Host]++
		seen := map[string]bool{}
		for _, nic := range vm.NICs {
			if nic.Network != "" && !seen["n"+nic.Network] {
				seen["n"+nic.Network] = true
				networkVMs[nic.Network]++
			}
		}
		for _, disk := range vm.Disks {
			if disk.Datastore != "" && !seen["d"+disk.Datastore] {
				seen["d"+disk.Datastore] = true
				datastoreVMs[disk.Datastore]++
			}
			vm.ProvisionedBytes += disk.CapacityBytes
		}
	}
	for i := range inventory.Hosts {
		inventory.Hosts[i].VMCount = hostVMs[inventory.Hosts[i].Name]
	}
	for i := range inventory.Networks {
		inventory.Networks[i].VMCount = networkVMs[inventory.Networks[i].Name]
	}
	for i := range inventory.Datastores {
		inventory.Datastores[i].VMCount = datastoreVMs[inventory.Datastores[i].Name]
	}
	sort.SliceStable(inventory.VMs, func(i, j int) bool {
		return strings.ToLower(inventory.VMs[i].Name) < strings.ToLower(inventory.VMs[j].Name)
	})
	if inventory.Warnings == nil {
		inventory.Warnings = []string{}
	}
	if inventory.Datacenters == nil {
		inventory.Datacenters = []string{}
	}
	assessInventory(inventory, inventory.CollectedAt)
}

// kvmNetworkFor adds a network once and returns its name.
func kvmNetworkFor(inventory *vmInventory, seen map[string]bool, name, kind, sw, vlan string) string {
	if name == "" {
		return ""
	}
	if !seen[name] {
		seen[name] = true
		inventory.Networks = append(inventory.Networks, vmNetwork{Name: name, Datacenter: vmFirstOr(inventory.Datacenters, ""), Kind: kind, Switch: sw, VLAN: vlan})
	}
	return name
}

func vmFirstOr(list []string, fallback string) string {
	if len(list) > 0 {
		return list[0]
	}
	return fallback
}

// kvmGuestFromOSType turns a Proxmox ostype or libvirt os name into the
// guest words readiness reads (Windows or Linux).
func kvmGuestFromOSType(osType string) (string, string) {
	switch strings.ToLower(osType) {
	case "win11":
		return "windows11_64Guest", "Microsoft Windows 11 or Windows Server 2022 and later"
	case "win10":
		return "windows9Server64Guest", "Microsoft Windows 10 or Windows Server 2016/2019"
	case "win8":
		return "windows8Server64Guest", "Microsoft Windows 8 or Windows Server 2012"
	case "win7":
		return "windows7Server64Guest", "Microsoft Windows 7 or Windows Server 2008 R2"
	case "w2k8", "wvista":
		return "windows7Server64Guest", "Microsoft Windows Server 2008 or Vista"
	case "w2k3", "w2k", "wxp":
		return "winNetEnterpriseGuest", "Microsoft Windows XP or Server 2003"
	case "l26", "l24", "linux":
		return "otherLinux64Guest", "Linux"
	case "solaris":
		return "solaris11_64Guest", "Solaris"
	}
	return "otherGuest", "Other"
}

// kvmLimitedReader keeps a cap on a reader.
func kvmReadAll(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the answer was larger than %s", vmFormatBytes(limit))
	}
	return data, err
}

// kvmFindings are the readiness findings of a VM on a KVM-family platform:
// how it is copied, and what the move puts back by itself.
func kvmFindings(vm vmMachine, target string, windows bool) []vmFinding {
	findings := []vmFinding{}
	add := func(severity, code, message, action string) {
		findings = append(findings, vmFinding{Severity: severity, Code: code, Message: message, Action: action})
	}
	platform := kvmPlatformWords(vm.Source)
	powered := strings.EqualFold(vm.PowerState, "poweredOn")
	switch {
	case vm.Source == vmSourceNutanix:
		add(vmSeverityInfo, "copy-method", "Copied without an agent: each copy makes a point-in-time image of every disk in Prism Central, streams it and deletes the image again.", "No changed-block tracking can be read from Nutanix AHV, so each copy reads the disks' data and writes only the chunks that changed. Prism Central needs room for the images while a copy runs.")
	case vm.Source == vmSourceHyperCore && vm.CopyPath == kvmCopyPathExport:
		add(vmSeverityWarning, "copy-method", "Copied without an agent through HyperCore's export: each copy exports the whole VM to the share you gave, reads it and removes it, so the share needs room for one compressed copy of the VM's used data while a copy runs.", "The agent inside the VM (Replicate servers) needs no share and no extra space, and copies only what changed: use it for large VMs. Acknowledge this to keep the export.")
	case vm.Source == vmSourceHyperCore:
		add(vmSeverityBlocker, "export-share", "HyperCore lets its VMs be read only through its export to an SMB share, so this VM moves with the agent inside it, which needs no extra space.", "Install the agent with Replicate servers (Pick servers finds the VM by name). To copy without an agent instead, read the cluster again in Discovery with Export share filled in; the share then needs room for one compressed copy of the VM's used data while a copy runs.")
		return findings
	}
	if !kvmAgentless(vm.Source) {
		if windows && target == vmTargetHyperV {
			add(vmSeverityInfo, "static-ip", "After the cutover the fix-up reads the old adapters' static IP settings from Windows itself and puts them on the new Hyper-V adapters.", "Enter the guest administrator account once in the migration plan, or let the fix-up run from the Hyper-V host without one.")
		}
		return findings
	}
	noSnapshot := []string{}
	for _, disk := range vm.Disks {
		if disk.NoSnapshot != "" {
			noSnapshot = append(noSnapshot, disk.Label+": "+disk.NoSnapshot)
		}
	}
	switch {
	case len(noSnapshot) > 0 && powered:
		add(vmSeverityWarning, "live-copy", "The VM runs on storage that cannot be snapshotted ("+strings.Join(noSnapshot, "; ")+"), so it is copied only at its cutover, while shut down.", "Set its copy method to Copy at cutover, while shut down (migration plans and New migration do this for it), or replicate it live with the agent (Replicate servers).")
	case len(noSnapshot) > 0:
		add(vmSeverityInfo, "copy-method", "The VM is off, so its disks are read as they are without a snapshot.", "Starting it before the move means it can be copied only at its cutover, because its storage cannot be snapshotted.")
	default:
		add(vmSeverityInfo, "copy-method", "Copied without an agent: each copy takes a "+platform+" snapshot of the running VM, reads the frozen disks read only over SSH and removes the snapshot.", "No changed-block tracking can be read from "+platform+", so each copy reads the disks' used data and writes only the chunks that changed.")
	}
	if powered && vm.ToolsStatus == "" {
		add(vmSeverityInfo, "guest-agent", "The QEMU guest agent is not turned on, so copies are crash-consistent (like a power cut).", "Turn on the QEMU guest agent in the VM's options and install it in the guest for copies with the file systems flushed first.")
	}
	if windows && target == vmTargetHyperV {
		add(vmSeverityInfo, "static-ip", "After the cutover the fix-up reads the old adapters' static IP settings from Windows itself and puts them on the new Hyper-V adapters.", "Enter the guest administrator account once in the migration plan, or let the fix-up run from the Hyper-V host without one.")
		add(vmSeverityInfo, "virtio-drivers", "Windows keeps its VirtIO drivers; the Hyper-V drivers it needs are built into Windows.", "Nothing to install before the move. Remove the VirtIO guest tools after the cutover if you like.")
	}
	return findings
}

// kvmNeedsOffline is true for a running Proxmox VE or KVM VM with a disk on
// storage that cannot be snapshotted: it is copied at its cutover.
func kvmNeedsOffline(vm vmMachine) bool {
	if !kvmAgentless(vm.Source) || !strings.EqualFold(vm.PowerState, "poweredOn") {
		return false
	}
	for _, disk := range vm.Disks {
		if disk.NoSnapshot != "" {
			return true
		}
	}
	return false
}

// kvmInventory is true for an inventory read from Proxmox VE, a KVM host,
// Nutanix AHV or Scale HyperCore.
func kvmInventory(inventory *vmInventory) bool {
	if inventory == nil {
		return false
	}
	switch inventory.ServerType {
	case kvmServerProxmox, kvmServerLibvirt, kvmServerNutanix, kvmServerHyperCore:
		return true
	}
	return false
}

// kvmLiveSource is true when the inventory on screen can be copied now: a
// Hyper-V read, a vSphere sign-in held for its server, or the account of a
// Proxmox VE, KVM, Nutanix or HyperCore read held in memory (never put in
// the vSphere password).
func kvmLiveSource(inventory *vmInventory, kvm *kvmSessions, password, server string) bool {
	if inventory == nil {
		return false
	}
	if strings.EqualFold(inventory.ServerType, hypervServerType) {
		return true
	}
	if kvmInventory(inventory) {
		return kvm.Get(inventory.Server) != nil
	}
	return password != "" && strings.EqualFold(inventory.Server, server)
}
