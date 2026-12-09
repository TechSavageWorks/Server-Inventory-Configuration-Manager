package main

// Re-IP rules by subnet (AGENTS.md rule 219): a VM whose recorded address is
// in a rule's source subnet gets the address with the same host part in the
// rule's target subnet, with the rule's gateway and DNS servers, at its
// cutover. Rule sets are kept in Settings\reip-rules.json so plans can share
// them; a plan keeps its own copy of the set it uses (cxSettings.ReIP), so a
// cutover never depends on a file that may have changed or gone. A VM's own
// address typed in its cutover actions wins over the rules, and KeepAddress
// keeps the recorded one.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// reipRule maps one source subnet to one target subnet.
type reipRule struct {
	// From and To are subnets as address/prefix ("10.1.20.0/24"); the page
	// shows and takes the dotted mask too (rule 80).
	From       string   `json:"from"`
	To         string   `json:"to"`
	Gateway    string   `json:"gateway,omitempty"`
	DNSServers []string `json:"dnsServers,omitempty"`
	Note       string   `json:"note,omitempty"`
}

// reipSet is a named list of rules; the first rule that matches wins.
type reipSet struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Rules   []reipRule `json:"rules"`
	SavedAt time.Time  `json:"savedAt,omitempty"`
}

const (
	reipMaxRules = 64
	reipMaxSets  = 100
)

// reipSubnet reads a subnet in any form parseIPv4WithMask takes and returns
// it as network/prefix. A host address is turned into its network.
func reipSubnet(text string) (*net.IPNet, error) {
	ip, prefix, err := parseIPv4WithMask(text)
	if err != nil {
		return nil, err
	}
	if prefix < 8 || prefix > 30 {
		return nil, errors.New("give the subnet with a mask from 255.0.0.0 (/8) to 255.255.255.252 (/30)")
	}
	_, network, err := net.ParseCIDR(fmt.Sprintf("%s/%d", ip, prefix))
	if err != nil {
		return nil, err
	}
	return network, nil
}

// reipCheckRules validates and tidies a set's rules.
func reipCheckRules(rules []reipRule) error {
	if len(rules) > reipMaxRules {
		return fmt.Errorf("a rule set holds at most %d rules", reipMaxRules)
	}
	for index := range rules {
		rule := &rules[index]
		label := fmt.Sprintf("rule %d", index+1)
		from, err := reipSubnet(rule.From)
		if err != nil {
			return fmt.Errorf("%s: the source subnet: %v", label, err)
		}
		to, err := reipSubnet(rule.To)
		if err != nil {
			return fmt.Errorf("%s: the target subnet: %v", label, err)
		}
		fromOnes, _ := from.Mask.Size()
		toOnes, _ := to.Mask.Size()
		rule.From, rule.To = fmt.Sprintf("%s/%d", from.IP, fromOnes), fmt.Sprintf("%s/%d", to.IP, toOnes)
		rule.Gateway = strings.TrimSpace(rule.Gateway)
		if rule.Gateway != "" {
			gw := net.ParseIP(rule.Gateway).To4()
			if gw == nil || !to.Contains(gw) {
				return fmt.Errorf("%s: the gateway %s is not in the target subnet %s", label, rule.Gateway, ipMaskText(rule.To))
			}
			rule.Gateway = gw.String()
		}
		servers := []string{}
		for _, server := range rule.DNSServers {
			server = strings.TrimSpace(server)
			if server == "" {
				continue
			}
			ip := net.ParseIP(server).To4()
			if ip == nil {
				return fmt.Errorf("%s: %s is not an IPv4 DNS server address", label, server)
			}
			servers = append(servers, ip.String())
		}
		if len(servers) > 4 {
			return fmt.Errorf("%s: give at most 4 DNS servers", label)
		}
		rule.DNSServers = servers
		rule.Note = strings.TrimSpace(rule.Note)
		if len(rule.Note) > 200 || strings.ContainsAny(rule.Note, "\r\n") {
			return fmt.Errorf("%s: the note must be one line of at most 200 characters", label)
		}
		for before := 0; before < index; before++ {
			if rules[before].From == rule.From {
				return fmt.Errorf("%s: the source subnet %s is already mapped by rule %d", label, ipMaskText(rule.From), before+1)
			}
		}
	}
	return nil
}

// reipCheckSet validates a set and gives it an ID.
func reipCheckSet(set *reipSet) error {
	set.Name = strings.TrimSpace(set.Name)
	if set.Name == "" || len(set.Name) > 80 || strings.ContainsAny(set.Name, "\r\n") {
		return errors.New("give the rule set a name of at most 80 characters")
	}
	if len(set.Rules) == 0 {
		return errors.New("add at least one rule")
	}
	if err := reipCheckRules(set.Rules); err != nil {
		return err
	}
	if set.ID == "" {
		raw := make([]byte, 8)
		rand.Read(raw)
		set.ID = "reip-" + hex.EncodeToString(raw)
	}
	return nil
}

// reipMap works out one address under the rules: the new address with its
// prefix, the rule used, or why no rule fits ("" when none matches).
func reipMap(rules []reipRule, address string) (string, *reipRule, string) {
	ip := net.ParseIP(cxBareIP(strings.TrimSpace(address))).To4()
	if ip == nil {
		return "", nil, ""
	}
	for index := range rules {
		rule := &rules[index]
		from, err1 := reipSubnet(rule.From)
		to, err2 := reipSubnet(rule.To)
		if err1 != nil || err2 != nil || !from.Contains(ip) {
			continue
		}
		toOnes, _ := to.Mask.Size()
		host := make(net.IP, 4)
		result := make(net.IP, 4)
		for i := 0; i < 4; i++ {
			host[i] = ip[i] &^ from.Mask[i]
			if host[i]&to.Mask[i] != 0 {
				return "", rule, fmt.Sprintf("its host part does not fit in %s", ipMaskText(rule.To))
			}
			result[i] = to.IP[i] | host[i]
		}
		broadcast := make(net.IP, 4)
		for i := 0; i < 4; i++ {
			broadcast[i] = to.IP[i] | ^to.Mask[i]
		}
		if result.Equal(to.IP) || result.Equal(broadcast) {
			return "", rule, fmt.Sprintf("%s would be the network or broadcast address of %s", result, ipMaskText(rule.To))
		}
		if rule.Gateway != "" && result.Equal(net.ParseIP(rule.Gateway).To4()) {
			return "", rule, fmt.Sprintf("%s is the rule's gateway", result)
		}
		return fmt.Sprintf("%s/%d", result, toOnes), rule, ""
	}
	return "", nil, ""
}

// cxReIP is the rule set a plan uses: its own copy of the rules.
type cxReIP struct {
	SetID string     `json:"setId,omitempty"`
	Name  string     `json:"name,omitempty"`
	Rules []reipRule `json:"rules"`
}

// cxReIPResult says where a VM's new address comes from.
type cxReIPResult struct {
	VMID    string   `json:"vmId"`
	VM      string   `json:"vm"`
	NIC     int      `json:"nic,omitempty"`
	Old     string   `json:"old,omitempty"`
	New     string   `json:"new,omitempty"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns,omitempty"`
	// From is "hand" (typed for the VM), "rule" or "" (the address stays).
	From string `json:"from,omitempty"`
	Rule string `json:"rule,omitempty"`
	Why  string `json:"why,omitempty"`
}

// cxResolve is a VM's cutover actions with the plan's re-IP rules applied:
// an address typed for the VM wins, KeepAddress keeps the recorded one, and
// otherwise the first adapter whose recorded address a rule maps gets the
// rule's address, gateway and DNS servers.
func cxResolve(s *cxSettings, vm vmMachine) (cxVM, cxReIPResult) {
	own := cxVM{VMID: vm.ID, Name: vm.Name}
	if actions := s.cxFor(vm.ID); actions != nil {
		own = *actions
		own.DNSServers = append([]string(nil), actions.DNSServers...)
		own.Services = append([]string(nil), actions.Services...)
	}
	result := cxReIPResult{VMID: vm.ID, VM: vm.Name}
	if own.Address != "" {
		result.NIC, result.Old, result.New, result.Gateway, result.DNS, result.From = own.NIC, cxOldAddress(vm, own.NIC), own.Address, own.Gateway, own.DNSServers, "hand"
		return own, result
	}
	if own.KeepAddress {
		result.Why = "set to keep its recorded address"
		return own, result
	}
	if s == nil || s.ReIP == nil || len(s.ReIP.Rules) == 0 {
		return own, result
	}
	count := len(vm.NICs)
	if count == 0 {
		count = 1
	}
	recorded := false
	for nic := 1; nic <= count; nic++ {
		// With the adapters recorded, each adapter is matched on its own
		// addresses only: the VM-wide address may be another adapter's.
		old := cxOldAddress(vm, nic)
		if len(vm.NICs) > 0 {
			old = cxAdapterAddress(vm, nic)
		}
		if old == "" {
			continue
		}
		recorded = true
		address, rule, why := reipMap(s.ReIP.Rules, old)
		if rule == nil {
			continue
		}
		if why != "" {
			result.NIC, result.Old, result.Why = nic, old, why
			return own, result
		}
		own.NIC, own.Address, own.Gateway, own.DNSServers = nic, address, rule.Gateway, append([]string(nil), rule.DNSServers...)
		result.NIC, result.Old, result.New, result.Gateway, result.DNS, result.From = nic, old, address, rule.Gateway, own.DNSServers, "rule"
		result.Rule = ipMaskText(rule.From) + " to " + ipMaskText(rule.To)
		return own, result
	}
	if !recorded {
		result.Why = "no IPv4 address was recorded for it when its server was read"
	} else {
		result.Why = "its address is in no rule's source subnet"
	}
	return own, result
}

// cxResolvedSettings returns the settings with every VM's own actions
// resolved against the rules (for previews of the DNS changes).
func cxResolvedVMs(s *cxSettings, vms []vmMachine) ([]cxVM, []cxReIPResult) {
	list, results := []cxVM{}, []cxReIPResult{}
	for _, vm := range vms {
		own, result := cxResolve(s, vm)
		results = append(results, result)
		if own.Address != "" || own.KeepAddress || len(own.Services) > 0 || own.Command != "" || own.HostName != "" {
			list = append(list, own)
		}
	}
	return list, results
}

// reipStore keeps the saved rule sets.
type reipStore struct {
	mu   sync.Mutex
	path string
}

var (
	reipStoresMu sync.Mutex
	reipStores   = map[string]*reipStore{}
)

// newReIPStore returns the one store of a settings folder, so every request
// shares its lock over the whole read, change and write.
func newReIPStore(settingsDir string) *reipStore {
	path := filepath.Join(settingsDir, "reip-rules.json")
	reipStoresMu.Lock()
	defer reipStoresMu.Unlock()
	if store := reipStores[path]; store != nil {
		return store
	}
	store := &reipStore{path: path}
	reipStores[path] = store
	return store
}

type reipFile struct {
	Schema int       `json:"schema"`
	Sets   []reipSet `json:"sets"`
}

func (s *reipStore) readLocked() ([]reipSet, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []reipSet{}, nil
		}
		return nil, err
	}
	var file reipFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("the saved re-IP rules could not be read: %v", err)
	}
	if file.Sets == nil {
		file.Sets = []reipSet{}
	}
	return file.Sets, nil
}

func (s *reipStore) writeLocked(sets []reipSet) error {
	sort.SliceStable(sets, func(i, j int) bool { return strings.ToLower(sets[i].Name) < strings.ToLower(sets[j].Name) })
	data, err := json.MarshalIndent(reipFile{Schema: 1, Sets: sets}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	temp := s.path + ".tmp"
	if err := os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	return os.Rename(temp, s.path)
}

// List returns the saved sets.
func (s *reipStore) List() ([]reipSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked()
}

// Get returns one saved set.
func (s *reipStore) Get(id string) (*reipSet, error) {
	sets, err := s.List()
	if err != nil {
		return nil, err
	}
	for index := range sets {
		if sets[index].ID == id {
			return &sets[index], nil
		}
	}
	return nil, errors.New("that rule set is no longer saved")
}

// Save adds or replaces a set (by ID) and returns it as saved.
func (s *reipStore) Save(set reipSet) (reipSet, error) {
	if err := reipCheckSet(&set); err != nil {
		return set, err
	}
	set.SavedAt = time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	sets, err := s.readLocked()
	if err != nil {
		return set, err
	}
	replaced := false
	for index := range sets {
		if sets[index].ID == set.ID {
			sets[index], replaced = set, true
		} else if strings.EqualFold(sets[index].Name, set.Name) {
			return set, fmt.Errorf("a rule set named %s is already saved", sets[index].Name)
		}
	}
	if !replaced {
		if len(sets) >= reipMaxSets {
			return set, fmt.Errorf("at most %d rule sets can be saved", reipMaxSets)
		}
		sets = append(sets, set)
	}
	return set, s.writeLocked(sets)
}

// Delete removes a saved set. Plans that use it keep their own copy.
func (s *reipStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sets, err := s.readLocked()
	if err != nil {
		return err
	}
	kept := sets[:0]
	found := false
	for _, set := range sets {
		if set.ID == id {
			found = true
			continue
		}
		kept = append(kept, set)
	}
	if !found {
		return errors.New("that rule set is no longer saved")
	}
	return s.writeLocked(kept)
}

// UpdateReIPSet gives every plan that uses a saved rule set the set's new
// rules; VMs already cut over keep the address they got. It returns the
// names of the plans changed.
func (r *mbRunner) UpdateReIPSet(set reipSet) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := []string{}
	for _, plan := range r.plans {
		actions := plan.Settings.CutoverActions
		if actions == nil || actions.ReIP == nil || actions.ReIP.SetID != set.ID {
			continue
		}
		actions.ReIP.Name, actions.ReIP.Rules = set.Name, append([]reipRule(nil), set.Rules...)
		changed = append(changed, plan.Name)
		r.log(fmt.Sprintf("%s: the re-IP rules of %s were changed.", plan.Name, set.Name))
	}
	if len(changed) > 0 {
		r.saveLocked()
	}
	return changed
}

// ReIPSetUsers names the plans whose rules came from a saved set.
func (r *mbRunner) ReIPSetUsers(id string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := []string{}
	for _, plan := range r.plans {
		if actions := plan.Settings.CutoverActions; actions != nil && actions.ReIP != nil && actions.ReIP.SetID == id {
			names = append(names, plan.Name)
		}
	}
	return names
}
