package main

import (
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

// DNS for agent replication jobs (rule 223). A server replicated by an agent
// job may come up at its cutover or failover under another address (a
// disaster recovery site, a new subnet). The job's DNS settings move only
// the A record of its name and the PTR records of its old and new address
// on a Windows DNS server, through the same reader, change list, hash
// approval and record file as a migration plan's cutover actions (rule 119):
// previewed first, approved by its hash, made by itself at the cutover only
// when Automatic is on and DNS still holds what was approved, saved first so
// Roll back (or Put the old records back) undoes it. The console keeps the
// settings in Replication\job-dns.json; nothing in it is secret.

// jdSettings are one job's DNS settings.
type jdSettings struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server"`
	Zone    string `json:"zone"`
	// HostName is the server's DNS name, short or full.
	HostName string `json:"hostName"`
	// OldAddress is the address the server has now (empty: looked up from
	// DNS when the changes are worked out). NewAddress is the address it
	// answers on after the cutover, address/prefix.
	OldAddress string `json:"oldAddress,omitempty"`
	NewAddress string `json:"newAddress"`
	// Auto makes the approved changes by themselves at the cutover.
	Auto       bool      `json:"auto"`
	Approved   string    `json:"approved,omitempty"`
	ApprovedAt time.Time `json:"approvedAt,omitempty"`
}

// jdStatus is what the job's DNS last did.
type jdStatus struct {
	State   string        `json:"state,omitempty"` // cxPending .. cxSkipped
	Message string        `json:"message,omitempty"`
	At      time.Time     `json:"at,omitempty"`
	Preview *cxDNSPreview `json:"preview,omitempty"`
	// Record is the file saved before the records changed; Undone is set
	// once Put the old records back made them as they were.
	Record string `json:"record,omitempty"`
	Undone bool   `json:"undone,omitempty"`
	// OldResolved is the old address this computer's DNS gave when Old
	// address was left blank; a retry after a partial apply reuses it,
	// because DNS may already answer with the new address.
	OldResolved string `json:"oldResolved,omitempty"`
	// Interrupted is set when the application stopped while records
	// changed; ApplyKey names the settings that apply worked from. The next
	// read of DNS with the same settings marks the planned changes DNS now
	// holds as made (jdReconcile), so undo and Roll back cover them.
	Interrupted bool   `json:"interrupted,omitempty"`
	ApplyKey    string `json:"applyKey,omitempty"`
	// ApplySettings are the settings that apply worked from, with the old
	// address it used, so an interrupted apply is read back against them
	// even after the job's settings changed or DNS changes were turned off.
	ApplySettings *jdSettings `json:"applySettings,omitempty"`
}

// jdSettingsKey names what a change list is worked out from.
func jdSettingsKey(s jdSettings) string {
	return strings.ToLower(strings.Join([]string{s.Server, s.Zone, s.HostName, s.OldAddress, s.NewAddress}, "|"))
}

// jdInterruptedSettings are the settings an interrupted apply worked from,
// with the old address it used and turned on, so it is checked against what
// it changed even after the job's settings changed or were turned off.
func jdInterruptedSettings(e jdEntry) (jdSettings, error) {
	if e.Status.ApplySettings != nil {
		used := *e.Status.ApplySettings
		used.Enabled = true
		return used, nil
	}
	// Saved by a version that kept only the settings' key.
	if e.Status.ApplyKey != jdSettingsKey(e.Settings) {
		return jdSettings{}, errors.New("the application stopped while DNS changed and the settings changed since; put back the settings that change used (server " + e.Settings.Server + ") so DNS can be checked, then try again")
	}
	used := e.Settings
	if used.OldAddress == "" {
		used.OldAddress = e.Status.OldResolved
	}
	used.Enabled = true
	return used, nil
}

// jdNetChanges folds a record's history into what it changed from the
// records DNS held before the first apply: a change that reverses an earlier
// done change (an address moved A to B, then back to A) cancels it, so undo
// never adds and then removes the same record. Changes not made yet stay, so
// an interrupted apply can still be read back.
func jdNetChanges(changes []cxDNSChange) []cxDNSChange {
	out := []cxDNSChange{}
	for _, c := range changes {
		if c.State == "done" {
			cancelled := false
			for i := len(out) - 1; i >= 0; i-- {
				o := out[i]
				if o.State == "done" && o.Op != c.Op && strings.EqualFold(o.Type, c.Type) && strings.EqualFold(o.Zone, c.Zone) && strings.EqualFold(o.Name, c.Name) && strings.EqualFold(o.Data, c.Data) {
					out = append(out[:i], out[i+1:]...)
					cancelled = true
					break
				}
			}
			if cancelled {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// jdSameChange says whether two changes are the same record change.
func jdSameChange(a, b cxDNSChange) bool {
	return a.Op == b.Op && strings.EqualFold(a.Type, b.Type) && strings.EqualFold(a.Zone, b.Zone) && strings.EqualFold(a.Name, b.Name) && strings.EqualFold(a.Data, b.Data)
}

// jdReconcile marks the changes an interrupted apply planned (State empty)
// as made when DNS no longer needs them: a fresh read of the same settings
// no longer lists them. It returns how many it marked.
func jdReconcile(record *cxDNSRecordFile, now []cxDNSChange) int {
	marked := 0
	for index := range record.Changes {
		c := &record.Changes[index]
		if c.State != "" {
			continue
		}
		still := false
		for _, n := range now {
			if jdSameChange(*c, n) {
				still = true
				break
			}
		}
		if still {
			c.State, c.Message = "skipped", "Not made before the application stopped."
		} else {
			c.State, c.Message = "done", "Made before the application stopped (DNS holds it)."
			marked++
		}
	}
	return marked
}

// jdEntry is one job's DNS settings and status.
type jdEntry struct {
	Plan     *cutoverPlan `json:"plan,omitempty"`
	Agent    string       `json:"agent"`
	Job      string       `json:"job"`
	JobName  string       `json:"jobName,omitempty"`
	Settings jdSettings   `json:"settings"`
	Status   jdStatus     `json:"status"`
}

func jdKey(agent, job string) string {
	return strings.ToLower(strings.TrimSpace(agent)) + "|" + strings.ToLower(strings.TrimSpace(job))
}

// jdCheck tidies and checks the settings.
func jdCheck(s *jdSettings) error {
	s.Server = strings.TrimSpace(s.Server)
	s.Zone = strings.Trim(strings.ToLower(strings.TrimSpace(s.Zone)), ".")
	s.HostName = strings.Trim(strings.ToLower(strings.TrimSpace(s.HostName)), ".")
	s.OldAddress, s.NewAddress = strings.TrimSpace(s.OldAddress), strings.TrimSpace(s.NewAddress)
	if !s.Enabled {
		return nil
	}
	if s.Server == "" || (!cxHostPattern.MatchString(s.Server) && net.ParseIP(s.Server) == nil) {
		return errors.New("name the Windows DNS server whose records change")
	}
	if s.Zone != "" && !cxHostPattern.MatchString(s.Zone) {
		return errors.New("the DNS zone is not a valid name")
	}
	if s.HostName == "" || !cxHostPattern.MatchString(s.HostName) {
		return errors.New("type the server's DNS name")
	}
	if s.Zone == "" && !strings.Contains(s.HostName, ".") {
		return errors.New("type the DNS zone, or the server's full DNS name")
	}
	ip, prefix, err := parseIPv4WithMask(s.NewAddress)
	if err != nil {
		return fmt.Errorf("the new address: %v", err)
	}
	if prefix < 8 || prefix > 32 {
		return errors.New("give the new address with its subnet mask")
	}
	s.NewAddress = fmt.Sprintf("%s/%d", ip, prefix)
	if s.OldAddress != "" {
		old := net.ParseIP(cxBareIP(s.OldAddress)).To4()
		if old == nil {
			return errors.New("the old address is not an IPv4 address")
		}
		s.OldAddress = old.String()
	}
	return nil
}

// jdItem is the job's DNS item, or why it has none. old is the address
// looked up when the settings name none.
func jdItem(e jdEntry, old string) (cxDNSItem, string) {
	s := e.Settings
	item := cxDNSItem{Key: jdKey(e.Agent, e.Job), VM: vmNonEmpty(e.JobName, s.HostName)}
	if !s.Enabled {
		return item, "DNS changes are off for this job"
	}
	item.New = cxBareIP(s.NewAddress)
	item.Old = vmNonEmpty(cxBareIP(s.OldAddress), old)
	if item.Old == "" {
		return item, "the server's old address is not known: type it, or check that " + s.HostName + " resolves from this computer"
	}
	if item.Old == item.New {
		return item, "its address does not change, so DNS stays as it is"
	}
	name, zone := s.HostName, s.Zone
	if dot := strings.Index(name, "."); dot > 0 {
		if zone == "" || !strings.HasSuffix(name, "."+zone) {
			zone = name[dot+1:]
		}
		name = strings.TrimSuffix(name, "."+zone)
	}
	if zone == "" {
		return item, "no DNS zone is known for it: type the zone or a full name"
	}
	item.Name, item.Zone = name, zone
	return item, ""
}

// jdFQDN is the name looked up for the old address.
func jdFQDN(s jdSettings) string {
	if s.Zone == "" || strings.HasSuffix(s.HostName, "."+s.Zone) {
		return s.HostName
	}
	return s.HostName + "." + s.Zone
}

// jdDecide says what a cutover does with the job's DNS: apply the changes
// (Automatic on, the list is the approved one), done (nothing to change),
// or wait with why.
func jdDecide(s jdSettings, p cxDNSPreview) (apply bool, state, why string) {
	switch {
	case p.Block != "":
		return false, cxWaiting, "Nothing was changed: " + p.Block + "."
	case len(p.Changes) == 0:
		return false, cxDone, "DNS already points " + p.FQDN + " at " + p.New + "."
	case !s.Auto:
		return false, cxWaiting, "Review and approve the DNS changes to make them."
	case s.Approved == "":
		return false, cxWaiting, "The DNS changes were never approved, so nothing was changed. Review and approve them."
	case s.Approved != p.Hash:
		return false, cxWaiting, "DNS holds something other than what was approved, so nothing was changed. Review the changes and approve them again."
	}
	return true, cxRunning, ""
}

// jdStore keeps every job's DNS settings in one file.
type jdStore struct {
	mu      sync.Mutex
	path    string
	entries map[string]*jdEntry
	// busy holds the jobs whose DNS records are being changed or put back,
	// so two requests never change one job's records at once.
	busy map[string]bool
}

// Claim marks the job's DNS as being changed; it returns false when it
// already is. Release ends the claim.
func (s *jdStore) Claim(agent, job string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	key := jdKey(agent, job)
	if s.busy[key] {
		return false
	}
	s.busy[key] = true
	return true
}

func (s *jdStore) Release(agent, job string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, jdKey(agent, job))
}

// errJDBusy is the answer while another request changes the job's records.
var errJDBusy = errors.New("this job's DNS records are being changed already; wait for that to finish")

func newJDStore(path string) *jdStore {
	s := &jdStore{path: path, entries: map[string]*jdEntry{}}
	if data, err := os.ReadFile(path); err == nil {
		var list []jdEntry
		if json.Unmarshal(data, &list) == nil {
			for i := range list {
				e := list[i]
				if e.Status.State == cxRunning {
					// The application stopped while records changed: the
					// record file says which were made.
					e.Status.State, e.Status.Message = cxFailed, "The application stopped while DNS changed. DNS is read again to see which changes were made."
					e.Status.Interrupted = e.Status.Record != ""
				}
				s.entries[jdKey(e.Agent, e.Job)] = &e
			}
		}
	}
	return s
}

func (s *jdStore) saveLocked() error {
	list := make([]jdEntry, 0, len(s.entries))
	for _, e := range s.entries {
		list = append(list, *e)
	}
	sort.Slice(list, func(i, j int) bool { return jdKey(list[i].Agent, list[i].Job) < jdKey(list[j].Agent, list[j].Job) })
	data, err := json.MarshalIndent(list, "", "  ")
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

// Get returns a copy of the job's entry, or nil.
func (s *jdStore) Get(agent, job string) *jdEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.entries[jdKey(agent, job)]; e != nil {
		c := *e
		return &c
	}
	return nil
}

// List returns every entry.
func (s *jdStore) List() []jdEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]jdEntry, 0, len(s.entries))
	for _, e := range s.entries {
		list = append(list, *e)
	}
	sort.Slice(list, func(i, j int) bool { return jdKey(list[i].Agent, list[i].Job) < jdKey(list[j].Agent, list[j].Job) })
	return list
}

// SetSettings saves the job's settings. A change of what the records would
// be drops the approval, so a new list is approved again.
func (s *jdStore) SetSettings(agent, job, name string, settings jdSettings) (jdEntry, error) {
	return s.saveCutover(agent, job, name, settings, nil)
}
func (s *jdStore) saveCutover(agent, job, name string, settings jdSettings, plan *cutoverPlan) (jdEntry, error) {
	if err := jdCheck(&settings); err != nil {
		return jdEntry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := jdKey(agent, job)
	if s.busy[key] {
		return jdEntry{}, errJDBusy
	}
	e := s.entries[key]
	previous := e
	if e != nil {
		copy := *e
		e = &copy
	}
	if plan != nil {
		var rev uint64
		if e != nil && e.Plan != nil {
			rev = e.Plan.Revision
		}
		if plan.Revision != rev {
			return jdEntry{}, errors.New("the cutover plan changed. Reopen it to see the latest settings")
		}
		next := *plan
		if err := next.validate(settings); err != nil {
			return jdEntry{}, err
		}
		next.Revision++
		plan = &next
	}
	if e == nil {
		e = &jdEntry{Agent: agent, Job: job}
		s.entries[key] = e
	}
	old := e.Settings
	settings.Approved, settings.ApprovedAt = old.Approved, old.ApprovedAt
	if old.Server != settings.Server || old.Zone != settings.Zone || old.HostName != settings.HostName || old.OldAddress != settings.OldAddress || old.NewAddress != settings.NewAddress || !settings.Enabled {
		settings.Approved, settings.ApprovedAt = "", time.Time{}
		e.Status.Preview = nil
	}
	if !strings.EqualFold(old.Zone, settings.Zone) || !strings.EqualFold(old.HostName, settings.HostName) {
		e.Status.OldResolved = ""
	}
	e.JobName = vmNonEmpty(name, e.JobName)
	e.Settings = settings
	if plan != nil {
		e.Plan = plan
	} else if e.Plan != nil {
		next := *e.Plan
		next.Revision++
		if settings.Enabled {
			next.Network = "change"
			next.Address = settings.NewAddress
		}
		e.Plan = &next
	}
	s.entries[key] = e
	if err := s.saveLocked(); err != nil {
		if previous == nil {
			delete(s.entries, key)
		} else {
			s.entries[key] = previous
		}
		return jdEntry{}, err
	}
	return *e, nil
}

// Approve keeps the hash of the change list the operator approved.
func (s *jdStore) Approve(agent, job, hash string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[jdKey(agent, job)]
	if e == nil {
		return errors.New("this job has no DNS settings")
	}
	e.Settings.Approved, e.Settings.ApprovedAt = hash, at
	return s.saveLocked()
}

// Change edits the job's status.
func (s *jdStore) Change(agent, job string, change func(*jdStatus)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[jdKey(agent, job)]
	if e == nil {
		return
	}
	change(&e.Status)
	s.saveLocked()
}

// Forget removes a deleted job's settings.
func (s *jdStore) Forget(agent, job string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[jdKey(agent, job)]; ok {
		delete(s.entries, jdKey(agent, job))
		s.saveLocked()
	}
}

// jdDueAtCutover says whether a job that cut over by itself onto a new
// machine's own disks (receiver media on HyperCore, Nutanix, Proxmox or a
// physical server: every target is a disk-N) still needs its DNS changes.
// Jobs to Hyper-V change DNS when their VM starts from the copies, and live
// target moves in their own cutover.
func jdDueAtCutover(e jdEntry, v replJobView, bound bool) bool {
	if !e.Settings.Enabled || bound || v.Status.State != replStateCutDone || v.Status.CutoverAt.IsZero() || len(v.Spec.Disks) == 0 {
		return false
	}
	for _, d := range v.Spec.Disks {
		if !strings.HasPrefix(strings.ToLower(d.Target), "disk-") {
			return false
		}
	}
	return e.Status.At.IsZero() || e.Status.At.Before(v.Status.CutoverAt)
}

// jdEarlierChanges are the changes the job's last record made that were not
// put back. A record that cannot be read is an error, never "no changes",
// because the next apply would then replace it and lose what it holds.
func jdEarlierChanges(status jdStatus) ([]cxDNSChange, string, error) {
	if status.Record == "" || status.Undone {
		return nil, "", nil
	}
	data, err := os.ReadFile(status.Record)
	if err != nil {
		return nil, "", errors.New("the record of this job's earlier DNS changes (" + status.Record + ") cannot be read, so nothing more is changed until it can: " + err.Error())
	}
	var old cxDNSRecordFile
	if err := json.Unmarshal(data, &old); err != nil {
		return nil, "", errors.New("the record of this job's earlier DNS changes (" + status.Record + ") is damaged, so nothing more is changed until it is put right")
	}
	out := []cxDNSChange{}
	for _, c := range old.Changes {
		if c.State == "done" {
			out = append(out, c)
		}
	}
	return out, old.Server, nil
}

// jdOldAnswers reports whether the old address still answers. It only opens
// and closes connections on the ports rmProbePorts lists.
var jdOldAnswers = func(address string) bool {
	return rmAnswers(address, rmProbePorts, 3*time.Second)
}

// jdIsolationWait is the pause between the two looks at the old address.
var jdIsolationWait = 5 * time.Second

// jdIsolated decides whether the cutover may point the name at the new
// address on its own (AGENTS rule 267): the old address must answer on
// none of the probe ports at two looks in a row, so two servers never
// answer for one name. Same old and new address (the new server takes the
// old address) cannot be told apart and is left to the cutover's own
// shutdown step.
func jdIsolated(p cxDNSPreview) (bool, string) {
	oldIP := strings.TrimSpace(strings.SplitN(p.Old, "/", 2)[0])
	newIP := strings.TrimSpace(strings.SplitN(p.New, "/", 2)[0])
	if oldIP == "" || net.ParseIP(oldIP) == nil || oldIP == newIP {
		return true, ""
	}
	for look := 0; look < 2; look++ {
		if look > 0 {
			time.Sleep(jdIsolationWait)
		}
		if jdOldAnswers(oldIP) {
			return false, "Nothing was changed: the old server still answers at " + oldIP + ", so " + vmNonEmpty(p.FQDN, "the name") + " would point at two running servers. Shut the old server down or disconnect it, then choose Make the changes now."
		}
	}
	return true, ""
}
