package main

// Rename, network-adapter disconnect, live old-VM reading and rollback restore
// for Proxmox VE and KVM (libvirt) sources (rules 62, 82, 83, 150, 225, 234).
//
// Everything here runs only through the pinned-host-key SSH session's shell
// using single-quoted arguments checked by kvmCheckSourceCommand: never an
// arbitrary command or a force-off. Before changing a VM, it must be powered
// off with the same ID and name, and a JSON record of the original name,
// description and every adapter configuration line is saved under the move's
// record folder.

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// proxmoxMigratedPrefix starts a migrated Proxmox VM's name: Proxmox
	// requires DNS-like names without spaces and no longer than 63 bytes.
	proxmoxMigratedPrefix = "MIGRATED-DO-NOT-POWER-ON-"
	proxmoxNameLimit      = 63
)

var (
	proxmoxDNSNamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
	kvmSafeTokenPattern   = regexp.MustCompile(`^[A-Za-z0-9_.:/=-]+$`)
	proxmoxConfigNodePath = regexp.MustCompile(`^/nodes/([A-Za-z0-9][A-Za-z0-9.-]{0,62})/qemu/([1-9][0-9]{1,8})/config$`)
)

// kvmShellOpener opens a command shell on the cluster/host read in Discovery
// (node "") or on a named node of a Proxmox VE cluster. Tests supply a fake.
type kvmShellOpener interface {
	ShellForNode(ctx context.Context, node string) (kvmShell, error)
}

func (h *kvmSSHHost) ShellForNode(ctx context.Context, node string) (kvmShell, error) {
	return h.shell(ctx, vmMachine{Source: h.session.Source, Host: node})
}

// kvmMigratedName returns the MIGRATED name each platform allows.
func kvmMigratedName(source, name string) string {
	switch source {
	case vmSourceProxmox:
		return proxmoxMigratedName(name)
	case vmSourceKVM:
		return libvirtMigratedName(name)
	}
	return vmMigratedName(name)
}

// proxmoxMigratedName returns MIGRATED-DO-NOT-POWER-ON-<name>, sanitised to a
// DNS-like Proxmox VM name within 63 characters.
func proxmoxMigratedName(name string) string {
	if strings.HasPrefix(name, proxmoxMigratedPrefix) && len(name) <= proxmoxNameLimit && proxmoxDNSNamePattern.MatchString(name) {
		return name
	}
	rest := strings.TrimPrefix(name, proxmoxMigratedPrefix)
	rest = strings.TrimPrefix(rest, vmMigratedPrefix)
	var b strings.Builder
	for _, r := range rest {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	clean := b.String()
	for {
		next := strings.ReplaceAll(clean, "..", ".")
		next = strings.ReplaceAll(next, "--", "-")
		next = strings.ReplaceAll(next, ".-", ".")
		next = strings.ReplaceAll(next, "-.", ".")
		next = strings.Trim(next, "-.")
		if next == clean {
			break
		}
		clean = next
	}
	if clean == "" {
		return "MIGRATED-DO-NOT-POWER-ON"
	}
	out := proxmoxMigratedPrefix + clean
	if len(out) > proxmoxNameLimit {
		out = out[:proxmoxNameLimit]
	}
	out = strings.TrimRight(out, "-.")
	if out == "" || !proxmoxDNSNamePattern.MatchString(out) {
		return "MIGRATED-DO-NOT-POWER-ON"
	}
	return out
}

// libvirtMigratedName returns MIGRATED - DO NOT POWER ON - <name>, keeping
// names valid for libvirt (no slashes or control characters, at most 80
// runes).
func libvirtMigratedName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r == '/' || r < 0x20 || r == 0x7f {
			b.WriteByte('-')
		} else {
			b.WriteRune(r)
		}
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" {
		clean = "vm"
	}
	out := strings.TrimRight(vmMigratedName(clean), " ")
	if out == "" {
		return "MIGRATED - DO NOT POWER ON"
	}
	return out
}

func proxmoxValidVMName(name string) bool {
	return len(name) > 0 && len(name) <= proxmoxNameLimit && proxmoxDNSNamePattern.MatchString(name)
}

func libvirtValidVMName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > vmNameLimit {
		return false
	}
	for _, r := range name {
		if r == '/' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// kvmAdapterRecord saves one Proxmox network line or libvirt interface state
// before a cutover or rollback changes it.
type kvmAdapterRecord struct {
	Key      string `json:"key"`
	MAC      string `json:"mac,omitempty"`
	Line     string `json:"line"`
	LinkDown bool   `json:"linkDown"`
}

// kvmAdapterRecordFile is the JSON file saved under the move's record folder
// before disconnecting or reconnecting a KVM-family VM's adapters.
type kvmAdapterRecordFile struct {
	VM       string             `json:"vm"`
	ID       string             `json:"id"`
	Source   string             `json:"source"`
	Node     string             `json:"node,omitempty"`
	Action   string             `json:"action"`
	From     string             `json:"from,omitempty"`
	Time     time.Time          `json:"time"`
	Adapters []kvmAdapterRecord `json:"adapters"`
}

type kvmCommandToken struct {
	Text   string
	Quoted bool
}

// kvmSplitCommandTokens splits one space-separated shell command whose
// variable arguments use kvmQuote single-quoting, rejecting unquoted shell
// metacharacters, command separators and control bytes.
func kvmSplitCommandTokens(command string) ([]kvmCommandToken, bool) {
	tokens := []kvmCommandToken{}
	i := 0
	n := len(command)
	for i < n {
		for i < n && command[i] == ' ' {
			i++
		}
		if i >= n {
			break
		}
		if command[i] == '\'' {
			var b strings.Builder
			i++
			for {
				if i >= n {
					return nil, false
				}
				if command[i] == '\'' {
					if i+3 < n && command[i+1] == '\\' && command[i+2] == '\'' && command[i+3] == '\'' {
						b.WriteByte('\'')
						i += 4
						continue
					}
					i++
					if i < n && command[i] != ' ' {
						return nil, false
					}
					break
				}
				if command[i] == 0 {
					return nil, false
				}
				b.WriteByte(command[i])
				i++
			}
			tokens = append(tokens, kvmCommandToken{Text: b.String(), Quoted: true})
			continue
		}
		start := i
		for i < n && command[i] != ' ' {
			i++
		}
		word := command[start:i]
		if !kvmSafeTokenPattern.MatchString(word) {
			return nil, false
		}
		tokens = append(tokens, kvmCommandToken{Text: word})
	}
	return tokens, len(tokens) > 0
}

// kvmCheckSourceCommand allows only the exact read, rename/note and network
// link commands used on Proxmox VE and libvirt hosts. Any other command (such
// as stop, destroy, undefine or shell pipelines) is refused.
func kvmCheckSourceCommand(source, command string) error {
	tokens, ok := kvmSplitCommandTokens(command)
	if !ok {
		return errors.New("this command is not in the allowed host commands")
	}
	switch source {
	case vmSourceProxmox:
		switch {
		case len(tokens) == 7 && !tokens[0].Quoted && !tokens[1].Quoted && !tokens[2].Quoted && !tokens[3].Quoted && !tokens[4].Quoted && !tokens[5].Quoted && !tokens[6].Quoted &&
			tokens[0].Text == "pvesh" && tokens[1].Text == "get" && tokens[2].Text == "/cluster/resources" && tokens[3].Text == "--type" && tokens[4].Text == "vm" && tokens[5].Text == "--output-format" && tokens[6].Text == "json":
			return nil
		case len(tokens) == 3 && !tokens[0].Quoted && !tokens[1].Quoted && !tokens[2].Quoted &&
			tokens[0].Text == "qm" && tokens[1].Text == "status" && kvmVMIDPattern.MatchString(tokens[2].Text):
			return nil
		case len(tokens) == 5 && !tokens[0].Quoted && !tokens[1].Quoted && tokens[2].Quoted && !tokens[3].Quoted && !tokens[4].Quoted &&
			tokens[0].Text == "pvesh" && tokens[1].Text == "get" && tokens[3].Text == "--output-format" && tokens[4].Text == "json":
			if m := proxmoxConfigNodePath.FindStringSubmatch(tokens[2].Text); len(m) == 3 && kvmNodePattern.MatchString(m[1]) && kvmVMIDPattern.MatchString(m[2]) {
				return nil
			}
		case len(tokens) == 5 && !tokens[0].Quoted && !tokens[1].Quoted && !tokens[2].Quoted && !tokens[3].Quoted && tokens[4].Quoted &&
			tokens[0].Text == "qm" && tokens[1].Text == "set" && kvmVMIDPattern.MatchString(tokens[2].Text):
			key, ok := strings.CutPrefix(tokens[3].Text, "--")
			if ok && proxmoxNetKey.MatchString(key) && tokens[4].Text != "" && !strings.ContainsAny(tokens[4].Text, "\r\n\x00") {
				return nil
			}
			if tokens[3].Text == "--name" && proxmoxValidVMName(tokens[4].Text) {
				return nil
			}
		case len(tokens) == 7 && !tokens[0].Quoted && !tokens[1].Quoted && !tokens[2].Quoted && !tokens[3].Quoted && tokens[4].Quoted && !tokens[5].Quoted &&
			tokens[0].Text == "qm" && tokens[1].Text == "set" && kvmVMIDPattern.MatchString(tokens[2].Text) &&
			tokens[3].Text == "--name" && proxmoxValidVMName(tokens[4].Text):
			if tokens[5].Text == "--description" && tokens[6].Quoted && !strings.ContainsRune(tokens[6].Text, 0) {
				return nil
			}
			if tokens[5].Text == "--delete" && !tokens[6].Quoted && tokens[6].Text == "description" {
				return nil
			}
		}
	case vmSourceKVM:
		if len(tokens) < 4 || tokens[0].Quoted || tokens[1].Quoted || tokens[2].Quoted ||
			tokens[0].Text != "virsh" || tokens[1].Text != "-c" || tokens[2].Text != "qemu:///system" {
			return errors.New("this command is not in the allowed libvirt commands")
		}
		switch {
		case len(tokens) == 6 && !tokens[3].Quoted && !tokens[4].Quoted && !tokens[5].Quoted &&
			tokens[3].Text == "list" && tokens[4].Text == "--all" && tokens[5].Text == "--uuid":
			return nil
		case len(tokens) == 5 && !tokens[3].Quoted && !tokens[4].Quoted &&
			(tokens[3].Text == "domstate" || tokens[3].Text == "dumpxml") && kvmUUIDPattern.MatchString(tokens[4].Text):
			return nil
		case len(tokens) == 8 && !tokens[3].Quoted && !tokens[4].Quoted && tokens[5].Quoted && !tokens[6].Quoted && !tokens[7].Quoted &&
			tokens[3].Text == "domif-setlink" && kvmUUIDPattern.MatchString(tokens[4].Text) && proxmoxMAC.MatchString(tokens[5].Text) &&
			(tokens[6].Text == "down" || tokens[6].Text == "up") && tokens[7].Text == "--config":
			return nil
		case len(tokens) == 6 && !tokens[3].Quoted && !tokens[4].Quoted && tokens[5].Quoted &&
			tokens[3].Text == "domrename" && kvmUUIDPattern.MatchString(tokens[4].Text) && libvirtValidVMName(tokens[5].Text):
			return nil
		case len(tokens) == 8 && !tokens[3].Quoted && !tokens[4].Quoted && !tokens[5].Quoted && !tokens[6].Quoted && tokens[7].Quoted &&
			tokens[3].Text == "desc" && kvmUUIDPattern.MatchString(tokens[4].Text) && tokens[5].Text == "--config" && tokens[6].Text == "--new-desc" &&
			!strings.ContainsRune(tokens[7].Text, 0):
			return nil
		}
	}
	return errors.New("this command is not in the allowed host commands")
}

func kvmRunChecked(ctx context.Context, shell kvmShell, source, command string) (string, error) {
	if err := kvmCheckSourceCommand(source, command); err != nil {
		return "", err
	}
	return shell.Run(ctx, command)
}

func proxmoxSetLinkDown(line string) (string, bool, error) {
	if line == "" || strings.ContainsAny(line, "\r\n\x00") {
		return "", false, errors.New("the Proxmox network configuration line cannot be changed safely")
	}
	_, opts := proxmoxOptions(line)
	if opts["link_down"] == "1" {
		return line, false, nil
	}
	kept := []string{}
	for _, part := range strings.Split(line, ",") {
		if key, _, ok := strings.Cut(part, "="); ok && key == "link_down" {
			continue
		}
		kept = append(kept, part)
	}
	kept = append(kept, "link_down=1")
	return strings.Join(kept, ","), true, nil
}

func proxmoxRestoreAdapterLink(currentLine string, wantLinkDown bool, recordedLine string) (string, bool, error) {
	if currentLine == "" || strings.ContainsAny(currentLine, "\r\n\x00") {
		return "", false, errors.New("the Proxmox network configuration line cannot be changed safely")
	}
	_, curOpts := proxmoxOptions(currentLine)
	if (curOpts["link_down"] == "1") == wantLinkDown {
		return currentLine, false, nil
	}
	if wantLinkDown {
		return proxmoxSetLinkDown(currentLine)
	}
	kept := []string{}
	for _, part := range strings.Split(currentLine, ",") {
		if key, _, ok := strings.Cut(part, "="); ok && key == "link_down" {
			continue
		}
		kept = append(kept, part)
	}
	_, recOpts := proxmoxOptions(recordedLine)
	if recOpts["link_down"] == "0" {
		kept = append(kept, "link_down=0")
	}
	return strings.Join(kept, ","), true, nil
}

type kvmLiveSourceVM struct {
	Missing     bool
	Node        string
	Name        string
	PowerState  string
	Description string
	Adapters    []kvmAdapterRecord
}

func proxmoxAdaptersFromConfig(config map[string]any) []kvmAdapterRecord {
	keys := make([]string, 0, len(config))
	for key := range config {
		if proxmoxNetKey.MatchString(key) {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return proxmoxKeyLess(keys[i], keys[j]) })
	adapters := []kvmAdapterRecord{}
	for _, key := range keys {
		value := proxmoxString(config, key)
		_, opts := proxmoxOptions(value)
		mac := ""
		for _, m := range []string{"virtio", "e1000", "e1000e", "rtl8139", "vmxnet3"} {
			if opts[m] != "" {
				mac = strings.ToLower(opts[m])
			}
		}
		adapters = append(adapters, kvmAdapterRecord{
			Key:      key,
			MAC:      mac,
			Line:     value,
			LinkDown: opts["link_down"] == "1",
		})
	}
	return adapters
}

func libvirtAdaptersFromDomain(domain libvirtDomain) []kvmAdapterRecord {
	adapters := make([]kvmAdapterRecord, 0, len(domain.Devices.Interfaces))
	for i, nic := range domain.Devices.Interfaces {
		mac := strings.ToLower(strings.TrimSpace(nic.MAC.Address))
		down := strings.EqualFold(strings.TrimSpace(nic.Link.State), "down")
		link := "up"
		if down {
			link = "down"
		}
		adapters = append(adapters, kvmAdapterRecord{
			Key:      fmt.Sprintf("net%d", i),
			MAC:      mac,
			Line:     fmt.Sprintf("type=%s,mac=%s,model=%s,link=%s", nic.Type, mac, nic.Model.Type, link),
			LinkDown: down,
		})
	}
	return adapters
}

func kvmIsMissingOutput(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "does not exist") ||
		strings.Contains(lower, "not found") ||
		strings.Contains(lower, "failed to get domain") ||
		strings.Contains(lower, "no domain with matching")
}

// kvmReadSourceVM reads one VM's live node, name, power state, description
// and network adapters from Proxmox VE or libvirt, returning the shell that
// edits it (on Proxmox, connected to the VM's current node).
func kvmReadSourceVM(ctx context.Context, opener kvmShellOpener, source, vmID string) (kvmLiveSourceVM, kvmShell, error) {
	if opener == nil {
		return kvmLiveSourceVM{}, nil, errors.New("no connection to " + kvmPlatformWords(source) + " is open")
	}
	switch source {
	case vmSourceProxmox:
		if !kvmVMIDPattern.MatchString(vmID) {
			return kvmLiveSourceVM{}, nil, errors.New("the VM ID is not a Proxmox VM ID")
		}
		entryShell, err := opener.ShellForNode(ctx, "")
		if err != nil {
			return kvmLiveSourceVM{}, nil, err
		}
		resOut, err := kvmRunChecked(ctx, entryShell, vmSourceProxmox, "pvesh get /cluster/resources --type vm --output-format json")
		if err != nil {
			return kvmLiveSourceVM{}, nil, fmt.Errorf("the old VM could not be read: %w", err)
		}
		var resources []proxmoxResource
		if err := json.Unmarshal([]byte(resOut), &resources); err != nil {
			return kvmLiveSourceVM{}, nil, errors.New("the Proxmox cluster VM list could not be read")
		}
		var found *proxmoxResource
		for i := range resources {
			if resources[i].Type == "qemu" && strconv.Itoa(resources[i].VMID) == vmID {
				found = &resources[i]
				break
			}
		}
		if found == nil {
			return kvmLiveSourceVM{Missing: true}, nil, nil
		}
		if !kvmNodePattern.MatchString(found.Node) {
			return kvmLiveSourceVM{}, nil, fmt.Errorf("the Proxmox node %q could not be validated", found.Node)
		}
		nodeShell, err := opener.ShellForNode(ctx, found.Node)
		if err != nil {
			return kvmLiveSourceVM{}, nil, err
		}
		statusOut, err := kvmRunChecked(ctx, nodeShell, vmSourceProxmox, "qm status "+vmID)
		if err != nil {
			if kvmIsMissingOutput(err) {
				return kvmLiveSourceVM{Missing: true}, nil, nil
			}
			return kvmLiveSourceVM{}, nil, fmt.Errorf("the old VM could not be read: %w", err)
		}
		power := proxmoxPowerState(statusOut)
		if power == "" {
			return kvmLiveSourceVM{}, nil, errors.New("the old VM's power state could not be read")
		}
		cfgPath := fmt.Sprintf("/nodes/%s/qemu/%s/config", found.Node, vmID)
		cfgOut, err := kvmRunChecked(ctx, nodeShell, vmSourceProxmox, "pvesh get "+kvmQuote(cfgPath)+" --output-format json")
		if err != nil {
			if kvmIsMissingOutput(err) {
				return kvmLiveSourceVM{Missing: true}, nil, nil
			}
			return kvmLiveSourceVM{}, nil, fmt.Errorf("the old VM's configuration could not be read: %w", err)
		}
		cfg := map[string]any{}
		if err := json.Unmarshal([]byte(cfgOut), &cfg); err != nil {
			return kvmLiveSourceVM{}, nil, errors.New("the old VM's configuration could not be read")
		}
		return kvmLiveSourceVM{
			Node:        found.Node,
			Name:        vmNonEmpty(proxmoxString(cfg, "name"), found.Name),
			PowerState:  power,
			Description: proxmoxString(cfg, "description"),
			Adapters:    proxmoxAdaptersFromConfig(cfg),
		}, nodeShell, nil

	case vmSourceKVM:
		if !kvmUUIDPattern.MatchString(vmID) {
			return kvmLiveSourceVM{}, nil, errors.New("the VM ID is not a libvirt UUID")
		}
		shell, err := opener.ShellForNode(ctx, "")
		if err != nil {
			return kvmLiveSourceVM{}, nil, err
		}
		listOut, err := kvmRunChecked(ctx, shell, vmSourceKVM, kvmVirsh+" list --all --uuid")
		if err != nil {
			return kvmLiveSourceVM{}, nil, fmt.Errorf("the old VM could not be read: %w", err)
		}
		exists := false
		for _, line := range strings.Split(listOut, "\n") {
			if strings.EqualFold(strings.TrimSpace(line), vmID) {
				exists = true
				break
			}
		}
		if !exists {
			return kvmLiveSourceVM{Missing: true}, nil, nil
		}
		stateOut, err := kvmRunChecked(ctx, shell, vmSourceKVM, kvmVirsh+" domstate "+vmID)
		if err != nil {
			if kvmIsMissingOutput(err) {
				return kvmLiveSourceVM{Missing: true}, nil, nil
			}
			return kvmLiveSourceVM{}, nil, fmt.Errorf("the old VM could not be read: %w", err)
		}
		xmlOut, err := kvmRunChecked(ctx, shell, vmSourceKVM, kvmVirsh+" dumpxml "+vmID)
		if err != nil {
			if kvmIsMissingOutput(err) {
				return kvmLiveSourceVM{Missing: true}, nil, nil
			}
			return kvmLiveSourceVM{}, nil, fmt.Errorf("the old VM's configuration could not be read: %w", err)
		}
		var domain libvirtDomain
		if err := xml.Unmarshal([]byte(xmlOut), &domain); err != nil {
			return kvmLiveSourceVM{}, nil, errors.New("the old VM's configuration could not be read")
		}
		return kvmLiveSourceVM{
			Name:        domain.Name,
			PowerState:  libvirtPowerState(stateOut),
			Description: domain.Description,
			Adapters:    libvirtAdaptersFromDomain(domain),
		}, shell, nil
	}
	return kvmLiveSourceVM{}, nil, fmt.Errorf("unsupported source platform %q", source)
}

// kvmReadOldVMs reads what old Proxmox VE or libvirt VMs look like now
// (movebatch_oldvm.go): name, power state and how many network adapters still
// connect. It only reads. A deleted VM comes back Missing; other failures end
// the read.
func kvmReadOldVMs(parent context.Context, opener kvmShellOpener, source string, ids []string) (map[string]vmOldVMRead, error) {
	out := map[string]vmOldVMRead{}
	if len(ids) == 0 {
		return out, nil
	}
	if opener == nil {
		return nil, errors.New("no connection to " + kvmPlatformWords(source) + " is open")
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	shell, err := opener.ShellForNode(ctx, "")
	if err != nil {
		return nil, err
	}
	switch source {
	case vmSourceProxmox:
		resOut, err := kvmRunChecked(ctx, shell, vmSourceProxmox, "pvesh get /cluster/resources --type vm --output-format json")
		if err != nil {
			return nil, fmt.Errorf("the old VM could not be read: %w", err)
		}
		var resources []proxmoxResource
		if err := json.Unmarshal([]byte(resOut), &resources); err != nil {
			return nil, errors.New("the Proxmox cluster VM list could not be read")
		}
		byID := map[string]proxmoxResource{}
		for _, r := range resources {
			if r.Type == "qemu" {
				byID[strconv.Itoa(r.VMID)] = r
			}
		}
		for _, id := range ids {
			if !kvmVMIDPattern.MatchString(id) {
				out[id] = vmOldVMRead{Missing: true, Source: vmSourceProxmox}
				continue
			}
			r, found := byID[id]
			if !found {
				out[id] = vmOldVMRead{Missing: true, Source: vmSourceProxmox}
				continue
			}
			if !kvmNodePattern.MatchString(r.Node) {
				return out, fmt.Errorf("the Proxmox node %q could not be validated", r.Node)
			}
			cfgPath := fmt.Sprintf("/nodes/%s/qemu/%s/config", r.Node, id)
			cfgOut, err := kvmRunChecked(ctx, shell, vmSourceProxmox, "pvesh get "+kvmQuote(cfgPath)+" --output-format json")
			if err != nil {
				if kvmIsMissingOutput(err) {
					out[id] = vmOldVMRead{Missing: true, Source: vmSourceProxmox}
					continue
				}
				return out, fmt.Errorf("the old VM could not be read: %w", err)
			}
			cfg := map[string]any{}
			if err := json.Unmarshal([]byte(cfgOut), &cfg); err != nil {
				return out, errors.New("the old VM's configuration could not be read")
			}
			adapters := proxmoxAdaptersFromConfig(cfg)
			connecting := 0
			for _, a := range adapters {
				if !a.LinkDown {
					connecting++
				}
			}
			power := "poweredOff"
			if r.Status == "running" {
				power = "poweredOn"
			}
			out[id] = vmOldVMRead{
				Name:       vmNonEmpty(proxmoxString(cfg, "name"), r.Name),
				PowerState: power,
				Adapters:   len(adapters),
				Connecting: connecting,
				Source:     vmSourceProxmox,
			}
		}
		return out, nil

	case vmSourceKVM:
		listOut, err := kvmRunChecked(ctx, shell, vmSourceKVM, kvmVirsh+" list --all --uuid")
		if err != nil {
			return nil, fmt.Errorf("the old VM could not be read: %w", err)
		}
		present := map[string]bool{}
		for _, line := range strings.Split(listOut, "\n") {
			if u := strings.ToLower(strings.TrimSpace(line)); u != "" {
				present[u] = true
			}
		}
		for _, id := range ids {
			lowerID := strings.ToLower(strings.TrimSpace(id))
			if !kvmUUIDPattern.MatchString(lowerID) || !present[lowerID] {
				out[id] = vmOldVMRead{Missing: true, Source: vmSourceKVM}
				continue
			}
			stateOut, err := kvmRunChecked(ctx, shell, vmSourceKVM, kvmVirsh+" domstate "+lowerID)
			if err != nil {
				if kvmIsMissingOutput(err) {
					out[id] = vmOldVMRead{Missing: true, Source: vmSourceKVM}
					continue
				}
				return out, fmt.Errorf("the old VM could not be read: %w", err)
			}
			xmlOut, err := kvmRunChecked(ctx, shell, vmSourceKVM, kvmVirsh+" dumpxml "+lowerID)
			if err != nil {
				if kvmIsMissingOutput(err) {
					out[id] = vmOldVMRead{Missing: true, Source: vmSourceKVM}
					continue
				}
				return out, fmt.Errorf("the old VM's configuration could not be read: %w", err)
			}
			var domain libvirtDomain
			if err := xml.Unmarshal([]byte(xmlOut), &domain); err != nil {
				return out, errors.New("the old VM's configuration could not be read")
			}
			adapters := libvirtAdaptersFromDomain(domain)
			connecting := 0
			for _, a := range adapters {
				if !a.LinkDown {
					connecting++
				}
			}
			out[id] = vmOldVMRead{
				Name:       domain.Name,
				PowerState: libvirtPowerState(stateOut),
				Adapters:   len(adapters),
				Connecting: connecting,
				Source:     vmSourceKVM,
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported source platform %q", source)
}

// kvmDisconnectSourceAdaptersRecord saves a JSON record of every adapter line
// and sets every active adapter of the powered-off Proxmox VE or libvirt VM to
// link-down.
func kvmDisconnectSourceAdaptersRecord(parent context.Context, opener kvmShellOpener, source, vmID, name, recordFolder string, log func(string)) (int, string, error) {
	if log == nil {
		log = func(string) {}
	}
	if !kvmAgentless(source) {
		return 0, "", fmt.Errorf("unsupported source platform %q", source)
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	live, shell, err := kvmReadSourceVM(ctx, opener, source, vmID)
	if err != nil {
		return 0, "", err
	}
	if live.Missing {
		return 0, "", fmt.Errorf("%s is no longer on %s", name, kvmPlatformWords(source))
	}
	if live.Name != name {
		return 0, "", &vmRenamedError{Now: live.Name, Want: name}
	}
	if live.PowerState != "poweredOff" {
		return 0, "", errors.New("the VM is not powered off; its adapters were not changed")
	}
	commands := []string{}
	for _, a := range live.Adapters {
		if a.LinkDown {
			continue
		}
		var cmd string
		switch source {
		case vmSourceProxmox:
			updated, changed, err := proxmoxSetLinkDown(a.Line)
			if err != nil {
				return 0, "", err
			}
			if !changed {
				continue
			}
			cmd = "qm set " + vmID + " --" + a.Key + " " + kvmQuote(updated)
		case vmSourceKVM:
			if !proxmoxMAC.MatchString(a.MAC) {
				return 0, "", fmt.Errorf("the adapter %s has no valid MAC address; nothing was changed", a.Key)
			}
			cmd = kvmVirsh + " domif-setlink " + strings.ToLower(vmID) + " " + kvmQuote(a.MAC) + " down --config"
		}
		if err := kvmCheckSourceCommand(source, cmd); err != nil {
			return 0, "", err
		}
		commands = append(commands, cmd)
	}
	if len(commands) == 0 {
		return 0, "", nil
	}
	if recordFolder == "" {
		return 0, "", errors.New("no folder for the adapters' record; nothing was changed")
	}
	if err := os.MkdirAll(recordFolder, 0700); err != nil {
		return 0, "", err
	}
	record := kvmAdapterRecordFile{
		VM:       live.Name,
		ID:       vmID,
		Source:   source,
		Node:     live.Node,
		Action:   "disconnect network adapters after cutover",
		Time:     time.Now().UTC(),
		Adapters: live.Adapters,
	}
	raw, _ := json.MarshalIndent(record, "", "  ")
	file := filepath.Join(recordFolder, vmUnsafeFileName.ReplaceAllString(live.Name, "-")+"-"+time.Now().UTC().Format("20060102-150405")+"-adapters.json")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		return 0, "", err
	}
	log(fmt.Sprintf("Setting %d network adapter(s) of the old VM to not connect (record: %s).", len(commands), file))
	for _, cmd := range commands {
		if _, err := kvmRunChecked(ctx, shell, source, cmd); err != nil {
			return 0, file, fmt.Errorf("the old VM's adapters could not be disconnected: %w", err)
		}
	}
	return len(commands), file, nil
}

// kvmMarkSourceMigrated saves a JSON record of the old name, note and adapter
// lines, then renames the powered-off Proxmox VE or libvirt VM to its MIGRATED
// name and adds the migration note.
func kvmMarkSourceMigrated(parent context.Context, opener kvmShellOpener, source, vmID, name, target, recordFolder string, log func(string)) (string, string, error) {
	if log == nil {
		log = func(string) {}
	}
	if !kvmAgentless(source) {
		return "", "", fmt.Errorf("unsupported source platform %q", source)
	}
	if recordFolder == "" {
		return "", "", errors.New("no folder for the record; the old VM was not renamed")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	live, shell, err := kvmReadSourceVM(ctx, opener, source, vmID)
	if err != nil {
		return "", "", err
	}
	if live.Missing {
		return "", "", fmt.Errorf("%s is no longer on %s", name, kvmPlatformWords(source))
	}
	if live.Name != name {
		return "", "", &vmRenamedError{Now: live.Name, Want: name}
	}
	record, err := vmMarkPlan(live.Name, name, live.PowerState, live.Description, target, time.Now())
	if err != nil {
		return "", "", err
	}
	record.ID = vmID
	record.Source = source
	record.Node = live.Node
	record.NewName = kvmMigratedName(source, name)
	record.Adapters = live.Adapters
	var cmds []string
	switch source {
	case vmSourceProxmox:
		cmds = []string{"qm set " + vmID + " --name " + kvmQuote(record.NewName) + " --description " + kvmQuote(record.NewAnnotation)}
	case vmSourceKVM:
		lowerID := strings.ToLower(vmID)
		cmds = []string{
			kvmVirsh + " domrename " + lowerID + " " + kvmQuote(record.NewName),
			kvmVirsh + " desc " + lowerID + " --config --new-desc " + kvmQuote(record.NewAnnotation),
		}
	}
	for _, cmd := range cmds {
		if err := kvmCheckSourceCommand(source, cmd); err != nil {
			return "", "", err
		}
	}
	file, err := vmSaveMarkRecord(record, recordFolder)
	if err != nil {
		return "", "", err
	}
	log(fmt.Sprintf("Renaming the old VM to %q and adding a note (record: %s).", record.NewName, file))
	for i, cmd := range cmds {
		if _, err := kvmRunChecked(ctx, shell, source, cmd); err != nil {
			if source == vmSourceKVM && i == 1 {
				return record.NewName, file, fmt.Errorf("the old VM was renamed %s, but its note could not be added: %w", record.NewName, err)
			}
			return "", "", fmt.Errorf("the old VM was not renamed: %w", err)
		}
	}
	return record.NewName, file, nil
}

// kvmUnmarkSource renames a cut-over Proxmox VE or libvirt VM back from its
// saved record and restores its original note if the note was not edited after
// the cutover.
func kvmUnmarkSource(parent context.Context, opener kvmShellOpener, source, vmID, recordFile string, log func(string)) (bool, error) {
	if log == nil {
		log = func(string) {}
	}
	if recordFile == "" {
		return false, nil
	}
	if !kvmAgentless(source) {
		return false, fmt.Errorf("unsupported source platform %q", source)
	}
	record, err := vmReadMarkRecord(recordFile, vmID)
	if err != nil {
		return false, err
	}
	if record.Source != "" && record.Source != source {
		return false, errors.New("the record of the old name belongs to another platform")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	live, shell, err := kvmReadSourceVM(ctx, opener, source, vmID)
	if err != nil {
		return false, err
	}
	if live.Missing {
		return false, fmt.Errorf("%s is no longer on %s", record.VM, kvmPlatformWords(source))
	}
	if live.Name == record.VM {
		log("The old VM is already called " + record.VM + ".")
		return false, nil
	}
	if live.Name != record.NewName {
		return false, &vmRenamedError{Now: live.Name, Want: record.NewName}
	}
	if live.PowerState != "poweredOff" {
		return false, errors.New("the old VM is not powered off; it was not renamed back")
	}
	restoreNote := live.Description == record.NewAnnotation
	if !restoreNote {
		log("The old VM's note was changed after the cutover, so it is left as it is.")
	}
	cmds := []string{}
	switch source {
	case vmSourceProxmox:
		cmd := "qm set " + vmID + " --name " + kvmQuote(record.VM)
		if restoreNote {
			if record.Annotation == "" {
				cmd += " --delete description"
			} else {
				cmd += " --description " + kvmQuote(record.Annotation)
			}
		}
		cmds = append(cmds, cmd)
	case vmSourceKVM:
		lowerID := strings.ToLower(vmID)
		cmds = append(cmds, kvmVirsh+" domrename "+lowerID+" "+kvmQuote(record.VM))
		if restoreNote {
			cmds = append(cmds, kvmVirsh+" desc "+lowerID+" --config --new-desc "+kvmQuote(record.Annotation))
		}
	}
	for _, cmd := range cmds {
		if err := kvmCheckSourceCommand(source, cmd); err != nil {
			return false, err
		}
	}
	log(fmt.Sprintf("Renaming the old VM back to %q.", record.VM))
	for _, cmd := range cmds {
		if _, err := kvmRunChecked(ctx, shell, source, cmd); err != nil {
			return false, fmt.Errorf("the old VM was not renamed back: %w", err)
		}
	}
	return true, nil
}

// kvmReconnectSourceAdapters puts a Proxmox VE or libvirt VM's network adapter
// link state back to what the cutover's saved record captured, saving a
// rollback adapter record first.
func kvmReconnectSourceAdapters(parent context.Context, opener kvmShellOpener, source, vmID, name, recordFile, saveFolder string, log func(string)) (int, error) {
	if log == nil {
		log = func(string) {}
	}
	if recordFile == "" {
		return 0, nil
	}
	if !kvmAgentless(source) {
		return 0, fmt.Errorf("unsupported source platform %q", source)
	}
	raw, err := os.ReadFile(recordFile)
	if err != nil {
		return 0, fmt.Errorf("the record of the adapters (%s) could not be read: %v", recordFile, err)
	}
	var record kvmAdapterRecordFile
	if err := json.Unmarshal(raw, &record); err != nil {
		return 0, fmt.Errorf("the record of the adapters (%s) could not be read: %v", recordFile, err)
	}
	if record.ID != "" && !strings.EqualFold(record.ID, vmID) {
		return 0, errors.New("the record of the adapters belongs to another VM")
	}
	if record.Source != "" && record.Source != source {
		return 0, errors.New("the record of the adapters belongs to another platform")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	live, shell, err := kvmReadSourceVM(ctx, opener, source, vmID)
	if err != nil {
		return 0, err
	}
	if live.Missing {
		return 0, fmt.Errorf("%s is no longer on %s", name, kvmPlatformWords(source))
	}
	if live.Name != name {
		return 0, &vmRenamedError{Now: live.Name, Want: name}
	}
	if live.PowerState != "poweredOff" {
		return 0, errors.New("the old VM is not powered off; its adapters were not changed")
	}
	byKey := map[string]kvmAdapterRecord{}
	byMAC := map[string]kvmAdapterRecord{}
	for _, a := range live.Adapters {
		byKey[a.Key] = a
		if a.MAC != "" {
			byMAC[strings.ToLower(a.MAC)] = a
		}
	}
	before := []kvmAdapterRecord{}
	commands := []string{}
	missing := 0
	for _, want := range record.Adapters {
		var cur kvmAdapterRecord
		var found bool
		if source == vmSourceProxmox {
			cur, found = byKey[want.Key]
		} else {
			if want.MAC != "" {
				cur, found = byMAC[strings.ToLower(want.MAC)]
			}
			if !found {
				cur, found = byKey[want.Key]
			}
		}
		if !found {
			missing++
			continue
		}
		before = append(before, cur)
		var cmd string
		switch source {
		case vmSourceProxmox:
			restored, changed, err := proxmoxRestoreAdapterLink(cur.Line, want.LinkDown, want.Line)
			if err != nil {
				return 0, err
			}
			if !changed {
				continue
			}
			cmd = "qm set " + vmID + " --" + cur.Key + " " + kvmQuote(restored)
		case vmSourceKVM:
			if cur.LinkDown == want.LinkDown {
				continue
			}
			if !proxmoxMAC.MatchString(cur.MAC) {
				return 0, fmt.Errorf("the adapter %s has no valid MAC address; its adapters were not changed", cur.Key)
			}
			linkState := "up"
			if want.LinkDown {
				linkState = "down"
			}
			cmd = kvmVirsh + " domif-setlink " + strings.ToLower(vmID) + " " + kvmQuote(cur.MAC) + " " + linkState + " --config"
		}
		if err := kvmCheckSourceCommand(source, cmd); err != nil {
			return 0, err
		}
		commands = append(commands, cmd)
	}
	if missing > 0 {
		log(fmt.Sprintf("%d adapter(s) in the record are no longer on the VM.", missing))
	}
	if len(commands) == 0 {
		return 0, nil
	}
	if saveFolder == "" {
		return 0, errors.New("no folder for the adapters' record; nothing was changed")
	}
	if err := os.MkdirAll(saveFolder, 0700); err != nil {
		return 0, err
	}
	saveRecord := kvmAdapterRecordFile{
		VM:       live.Name,
		ID:       vmID,
		Source:   source,
		Node:     live.Node,
		Action:   "reconnect network adapters for a rollback",
		From:     recordFile,
		Time:     time.Now().UTC(),
		Adapters: before,
	}
	data, _ := json.MarshalIndent(saveRecord, "", "  ")
	file := filepath.Join(saveFolder, vmUnsafeFileName.ReplaceAllString(live.Name, "-")+"-"+time.Now().UTC().Format("20060102-150405")+"-rollback-adapters.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		return 0, err
	}
	log(fmt.Sprintf("Putting %d network adapter(s) of the old VM back as they were before the cutover (record: %s).", len(commands), file))
	for _, cmd := range commands {
		if _, err := kvmRunChecked(ctx, shell, source, cmd); err != nil {
			return 0, fmt.Errorf("the old VM's adapters could not be put back: %w", err)
		}
	}
	return len(commands), nil
}
