package main

// The central console: the Replication tab keeps a list of the agents it
// manages, polls each for its jobs and alerts, and passes job changes on.
// Agent keys are stored only encrypted for the signed-in Windows user
// (DPAPI), never in plain text, logs or state answers.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const replPollInterval = 10 * time.Second

type replAgentRecord struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Address    string    `json:"address"`
	Thumbprint string    `json:"thumbprint"`
	SealedKey  string    `json:"sealedKey"`
	OS         string    `json:"os"`
	Added      time.Time `json:"added"`
	Pushed     bool      `json:"pushed"`
	// SSH is how a Linux agent was installed (its SSH port and the host
	// key fingerprint trusted then), so it can be uninstalled the same way.
	SSHPort    int    `json:"sshPort,omitempty"`
	SSHHostKey string `json:"sshHostKey,omitempty"`
	key        string
}

type replAgentLive struct {
	LastContact  time.Time `json:"lastContact,omitempty"`
	Capabilities []string  `json:"capabilities,omitempty"`
	Reachable    bool      `json:"reachable"`
	// Pending says that this agent was not asked yet since the application
	// started, so nothing says that it does not answer (rule 381).
	Pending bool   `json:"pending,omitempty"`
	Error   string `json:"error,omitempty"`
	// Hint explains Error in plain words (see replAgentErrorHint).
	Hint string `json:"hint,omitempty"`
	// LastStop is the agent's own account of an unclean end of its
	// previous run (a crash, or ended from outside).
	LastStop     string    `json:"lastStop,omitempty"`
	LastStopAt   time.Time `json:"lastStopAt,omitempty"`
	Checked      time.Time `json:"checked"`
	Observed     time.Time `json:"observed,omitempty"` // last successful job report, not the last attempt
	AgentTime    time.Time `json:"agentTime,omitempty"`
	Version      string    `json:"version,omitempty"`
	Computer     string    `json:"computer,omitempty"`
	Platform     string    `json:"platform,omitempty"`
	DirectUpdate bool      `json:"directUpdate,omitempty"`
	// MovedFor lists the jobs this server says it is the moved server of;
	// TellsMoved: its agent would say so, so silence means the old server.
	MovedFor   []string      `json:"movedFor,omitempty"`
	TellsMoved bool          `json:"tellsMoved,omitempty"`
	Jobs       []replJobView `json:"jobs"`
	Alerts     []replAlert   `json:"alerts"`
}

// replAgentRow is one agent as the console page sees it (no key).
type replAgentRow struct {
	Features     []mcFeature   `json:"features,omitempty"`
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Address      string        `json:"address"`
	Thumbprint   string        `json:"thumbprint"`
	OS           string        `json:"os"`
	Pushed       bool          `json:"pushed"`
	DirectUpdate bool          `json:"directUpdate,omitempty"`
	Live         replAgentLive `json:"live"`
}

// replAgentSupportsDirectUpdate reports whether a reachable non-Linux agent
// can be updated directly over its paired TLS connection without Windows
// credentials (explicitly advertised via /hello or version 3.5.54+).
func replAgentSupportsDirectUpdate(row replAgentRow) bool {
	if !row.Live.Reachable {
		return false
	}
	if strings.Contains(strings.ToLower(row.Live.Platform+" "+row.OS), "linux") {
		return false
	}
	if row.Live.DirectUpdate {
		return true
	}
	ver := strings.TrimSpace(row.Live.Version)
	if ver == "" {
		return false
	}
	order, err := compareVersions(ver, "3.5.54")
	return err == nil && order >= 0
}

type replSummary struct {
	Agents      int `json:"agents"`
	Unreachable int `json:"unreachable"`
	Jobs        int `json:"jobs"`
	Healthy     int `json:"healthy"`
	Behind      int `json:"behind"`
	Failing     int `json:"failing"`
	Paused      int `json:"paused"`
	CutOver     int `json:"cutOver"`
	Alerts      int `json:"alerts"`
}

type replConsole struct {
	mu     sync.Mutex
	path   string
	agents []*replAgentRecord
	// gone are the record IDs of servers taken off the list, by the agent's
	// certificate. Paired again, a server gets its ID back: its drive plan
	// and an unfinished cutover on the target name it (rule 684).
	gone      map[string]string
	live      map[string]*replAgentLive
	seal      func([]byte) ([]byte, error)
	unseal    func([]byte) ([]byte, error)
	newClient func(record *replAgentRecord) (replAgentAPI, error)
	refreshMu sync.Mutex
	// liveSaved is when the last known jobs were written to disk, so a
	// restart or an update still shows each agent's jobs (3.5.37 showed
	// "No replication jobs yet" after an update while the agent turned the
	// console away and its round kept copying).
	liveSaved time.Time
	// seen keeps each job's copied disk identities and cutover time as this
	// console saw them (rule 224), by agent and job ID.
	seen      map[string]*replSeenJob
	seenDirty bool
	// onHistory, when set, is called after RefreshOne updates a reachable
	// agent (outside c.mu) so completed rounds and cutovers are recorded.
	onHistory func(agent replAgentRecord, prev, cur *replAgentLive)
	// onMoved is told of every answer of a moved server (rule 446).
	onMoved func(agent string, movedFor []string, at, booted time.Time)
}

// replLiveCachePath is where the last known jobs of each agent are kept,
// beside agents.json. It holds what the agents reported, never a key.
func replLiveCachePath(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + "-live.json"
}

// loadLiveCache fills c.live with the last known jobs, marked as not
// answering until the first poll, for agents that have no entry yet.
func (c *replConsole) loadLiveCache() {
	raw, err := vmReadRecordFile(replLiveCachePath(c.path))
	if err != nil {
		return
	}
	var saved map[string]*replAgentLive
	if json.Unmarshal(raw, &saved) != nil {
		return
	}
	for _, record := range c.agents {
		cached := saved[record.ID]
		if cached == nil {
			continue
		}
		if existing := c.live[record.ID]; existing != nil {
			existing.Jobs, existing.Alerts, existing.Version, existing.Computer, existing.Platform, existing.DirectUpdate = cached.Jobs, cached.Alerts, cached.Version, cached.Computer, cached.Platform, cached.DirectUpdate
			existing.LastContact, existing.Capabilities = cached.LastContact, cached.Capabilities
			continue
		}
		cached.Reachable, cached.Pending = false, true
		cached.Error = "Not checked since this application started; showing the last known jobs."
		c.live[record.ID] = cached
	}
}

// saveLiveCacheLocked writes the last known jobs at most every 30 seconds.
// Caller holds c.mu.
func (c *replConsole) saveLiveCacheLocked(force bool) {
	if !force && time.Since(c.liveSaved) < 30*time.Second {
		return
	}
	keep := map[string]*replAgentLive{}
	for _, record := range c.agents {
		if live := c.live[record.ID]; live != nil && (len(live.Jobs) > 0 || !live.LastContact.IsZero()) {
			keep[record.ID] = live
		}
	}
	raw, err := json.Marshal(keep)
	if err != nil {
		return
	}
	if vmReplaceRecord(replLiveCachePath(c.path), raw) == nil {
		c.liveSaved = time.Now()
	}
}

// replAgentAPI is what the console calls on an agent (a fake in tests).
type replAgentAPI interface {
	Hello(ctx context.Context) (replAgentHello, error)
	Disks(ctx context.Context) ([]replDiskInfo, error)
	Jobs(ctx context.Context) (replAgentJobs, error)
	SaveJob(ctx context.Context, spec replJobSpec) (replJobView, error)
	Action(ctx context.Context, id, action string) error
	Schedule(ctx context.Context, id string, at *time.Time) error
	Log(ctx context.Context, id string) ([]string, error)
	CheckReceiver(ctx context.Context, link replReceiverLink) (replReceiverCheck, error)
}

func newReplConsole(path string, seal, unseal func([]byte) ([]byte, error)) (*replConsole, error) {
	c := &replConsole{path: path, live: map[string]*replAgentLive{}, seal: seal, unseal: unseal}
	c.newClient = func(record *replAgentRecord) (replAgentAPI, error) {
		return newReplAgentClient(record.Address, record.Thumbprint, record.key)
	}
	c.loadSeen()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	var saved struct {
		Agents []*replAgentRecord `json:"agents"`
		Gone   map[string]string  `json:"gone"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", path, err)
	}
	c.gone = saved.Gone
	for _, record := range saved.Agents {
		sealed, err := base64.StdEncoding.DecodeString(record.SealedKey)
		if err == nil {
			var plain []byte
			if plain, err = unseal(sealed); err == nil {
				record.key = string(plain)
			}
		}
		if err != nil {
			// Another Windows user's key cannot be read; the agent is
			// listed so it can be added again with its key.
			c.live[record.ID] = &replAgentLive{Error: "The agent key could not be read for this Windows user; add the agent again with its key."}
		}
		c.agents = append(c.agents, record)
	}
	c.loadLiveCache()
	return c, nil
}

func (c *replConsole) loadSeen() {
	c.seen = map[string]*replSeenJob{}
	raw, err := vmReadRecordFile(replSeenPath(c.path))
	if err != nil {
		return
	}
	if json.Unmarshal(raw, &c.seen) != nil || c.seen == nil {
		c.seen = map[string]*replSeenJob{}
	}
}

// Seen returns this console's record of a job from before a failover.
func (c *replConsole) Seen(agent, job string) replSeenJob {
	c.mu.Lock()
	defer c.mu.Unlock()
	if record := c.seen[agent+"|"+job]; record != nil {
		copy := *record
		if c.seenDirty {
			copy.Boundary = nil
			copy.PendingSave = true
		} else if record.Boundary != nil {
			b := *record.Boundary
			copy.Boundary = &b
		}
		copy.Identities = map[string]string{}
		for k, v := range record.Identities {
			copy.Identities[k] = v
		}
		return copy
	}
	return replSeenJob{}
}

// Caller holds c.mu.
func (c *replConsole) noteSeenLocked(agent string, jobs []replJobView) {
	if c.seen == nil {
		c.seen = map[string]*replSeenJob{}
	}
	host := ""
	if live := c.live[agent]; live != nil && live.Reachable {
		host = live.Computer
	}
	if !replNoteSeenHost(c.seen, agent, host, jobs) && !c.seenDirty {
		return
	}
	// Never authorize a return from a cutover this console cannot recover.
	// A later poll retries the write even if the next observation is identical.
	c.seenDirty = recoverySave(replSeenPath(c.path), c.seen) != nil
}

// Caller holds c.mu.
func (c *replConsole) saveLocked() error {
	saved := struct {
		Agents []*replAgentRecord `json:"agents"`
		Gone   map[string]string  `json:"gone,omitempty"`
	}{c.agents, c.gone}
	raw, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(c.path+".tmp", raw, 0600); err != nil {
		return err
	}
	return os.Rename(c.path+".tmp", c.path)
}

// replAgentAddress checks host or host:port for an agent.
func replAgentAddress(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("enter the server's name or address")
	}
	host, port, err := net.SplitHostPort(text)
	if err != nil {
		host, port = strings.Trim(text, "[]"), fmt.Sprint(replAgentPort)
	}
	if host == "" || strings.ContainsAny(host, `/\@ "'`) {
		return "", errors.New("enter the server as a name or IP address, with :port if it is not " + fmt.Sprint(replAgentPort))
	}
	var number int
	if _, err := fmt.Sscan(port, &number); err != nil || number < 1 || number > 65535 {
		return "", errors.New("the port must be a number from 1 to 65535")
	}
	return net.JoinHostPort(host, fmt.Sprint(number)), nil
}

// Add checks an agent answers with this key and certificate, then keeps it.
// An agent already listed at the same address is replaced (a reinstall).
func (c *replConsole) Add(ctx context.Context, address, thumbprint, key string, pushed bool) (*replAgentRecord, error) {
	address, err := replAgentAddress(address)
	if err != nil {
		return nil, err
	}
	thumbprint = vmNormalizeThumbprint(thumbprint)
	if thumbprint == "" {
		return nil, errors.New("enter the agent's certificate thumbprint (64 characters)")
	}
	key = strings.TrimSpace(key)
	if len(key) < 20 {
		return nil, errors.New("enter the agent key the install printed")
	}
	record := &replAgentRecord{ID: replNewID(), Address: address, Thumbprint: thumbprint, key: key, Added: time.Now().UTC(), Pushed: pushed}
	client, err := c.newClient(record)
	if err != nil {
		return nil, err
	}
	hello, err := client.Hello(ctx)
	if err != nil {
		return nil, fmt.Errorf("the agent did not answer: %w", err)
	}
	record.Name, record.OS = hello.Computer, hello.Platform
	if record.Name == "" {
		record.Name = address
	}
	sealed, err := c.seal([]byte(key))
	if err != nil {
		return nil, fmt.Errorf("the agent key could not be protected: %w", err)
	}
	record.SealedKey = base64.StdEncoding.EncodeToString(sealed)
	// A record with the same computer name counts as this agent only when its
	// address and the new one reach the same computer (looked up outside the
	// lock), because customers' servers often share short names (DC01).
	c.mu.Lock()
	var named []*replAgentRecord
	for _, existing := range c.agents {
		if replSameAgentComputer(existing, record) {
			named = append(named, existing)
		}
	}
	c.mu.Unlock()
	same := map[string]bool{}
	for _, existing := range named {
		if replSameAgentHost(ctx, existing.Address, address, replLookupHost) {
			same[existing.ID] = true
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, existing := range c.agents {
		// The same agent found again under another name (its DNS name after
		// a short name, rule 202) keeps its record and jobs.
		if strings.EqualFold(existing.Address, address) || existing.Thumbprint == thumbprint || same[existing.ID] {
			record.ID = existing.ID
			c.agents[i] = record
			c.live[record.ID] = &replAgentLive{Reachable: true, Checked: time.Now().UTC(), LastContact: time.Now().UTC(), Capabilities: hello.Capabilities, Version: hello.Version, Computer: hello.Computer, Platform: hello.Platform, DirectUpdate: hello.DirectUpdate}
			return record, c.saveLocked()
		}
	}
	if id := c.gone[record.Thumbprint]; id != "" && !c.listedLocked(id) {
		record.ID = id
	}
	delete(c.gone, record.Thumbprint)
	c.agents = append(c.agents, record)
	c.live[record.ID] = &replAgentLive{Reachable: true, Checked: time.Now().UTC(), LastContact: time.Now().UTC(), Capabilities: hello.Capabilities, Version: hello.Version, Computer: hello.Computer, Platform: hello.Platform, DirectUpdate: hello.DirectUpdate}
	return record, c.saveLocked()
}

// replSameAgentComputer is true when a record and a newly paired agent are the
// same computer: one name, one platform. A server paired again by its DNS name
// after being added by address, or answering with a new certificate, keeps its
// record and jobs instead of being listed twice.
func replSameAgentComputer(existing, added *replAgentRecord) bool {
	a, b := strings.TrimSpace(existing.Name), strings.TrimSpace(added.Name)
	if a == "" || b == "" || strings.EqualFold(a, existing.Address) || strings.EqualFold(b, added.Address) {
		return false
	}
	return strings.EqualFold(a, b) && strings.EqualFold(existing.OS, added.OS)
}

// replLookupHost resolves a host name; tests replace it.
var replLookupHost = func(ctx context.Context, host string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupHost(ctx, host)
}

// replSameAgentHost is true when two agent addresses ("host:port") reach a
// common IP address. A name alone never proves two records are one computer.
func replSameAgentHost(ctx context.Context, a, b string, lookup func(context.Context, string) ([]string, error)) bool {
	ips := func(addr string) map[string]bool {
		host := addr
		if h, _, err := net.SplitHostPort(addr); err == nil {
			host = h
		}
		out := map[string]bool{}
		if ip := net.ParseIP(host); ip != nil {
			out[ip.String()] = true
			return out
		}
		list, err := lookup(ctx, host)
		if err != nil {
			return out
		}
		for _, v := range list {
			if ip := net.ParseIP(v); ip != nil {
				out[ip.String()] = true
			}
		}
		return out
	}
	left := ips(a)
	for ip := range ips(b) {
		if left[ip] {
			return true
		}
	}
	return false
}

// Forget removes an agent from the console only.
func (c *replConsole) Forget(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, record := range c.agents {
		if record.ID == id {
			c.agents = append(c.agents[:i], c.agents[i+1:]...)
			delete(c.live, id)
			if record.Thumbprint != "" {
				if c.gone == nil {
					c.gone = map[string]string{}
				}
				c.gone[record.Thumbprint] = id
			}
			return c.saveLocked()
		}
	}
	return errors.New("that agent is not listed")
}

// listedLocked says whether a record has this ID. Caller holds c.mu.
func (c *replConsole) listedLocked(id string) bool {
	for _, record := range c.agents {
		if record.ID == id {
			return true
		}
	}
	return false
}

// SetSSH records how a Linux agent was installed.
func (c *replConsole) SetSSH(id string, port int, hostKey string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, record := range c.agents {
		if record.ID == id {
			record.SSHPort, record.SSHHostKey = port, hostKey
			return c.saveLocked()
		}
	}
	return errors.New("that agent is not listed")
}

// UpsertLink records or updates a paired Source Agent's connection details and
// key in agents.json without synchronously polling Hello (used when an Admin
// Console pushes a Source Agent's link to a Target Service over pinned TLS).
func (c *replConsole) UpsertLink(id, name, address, thumbprint, key string) error {
	return c.saveSourceLink(id, name, address, thumbprint, key, false)
}

func (c *replConsole) saveSourceLink(id, name, address, thumbprint, key string, addOnly bool) error {
	addr, err := replAgentAddress(address)
	if err != nil {
		return err
	}
	pinned := vmNormalizeThumbprint(thumbprint)
	if pinned == "" {
		return errors.New("enter the agent's certificate thumbprint (64 characters)")
	}
	key = strings.TrimSpace(key)
	if len(key) < 20 {
		return errors.New("enter the agent key the install printed")
	}
	sealed, err := c.seal([]byte(key))
	if err != nil {
		return fmt.Errorf("the agent key could not be protected: %w", err)
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		cleanID = replNewID()
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = asHostOf(addr)
	}
	record := &replAgentRecord{
		ID:         cleanID,
		Name:       cleanName,
		Address:    addr,
		Thumbprint: pinned,
		SealedKey:  base64.StdEncoding.EncodeToString(sealed),
		OS:         "Windows",
		Added:      time.Now().UTC(),
		Pushed:     true,
		key:        key,
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, existing := range c.agents {
		if (id != "" && existing.ID == id) || existing.Thumbprint == pinned || strings.EqualFold(existing.Address, addr) {
			if addOnly {
				if existing.Thumbprint == pinned {
					return nil
				}
				return errors.New("another source is already paired under this address or ID")
			}
			oldID := existing.ID
			if id == "" {
				record.ID = oldID
			}
			if existing.Name != "" && record.Name == asHostOf(addr) {
				record.Name = existing.Name
			}
			if existing.OS != "" {
				record.OS = existing.OS
			}
			c.agents[i] = record
			if oldID != record.ID {
				if live := c.live[oldID]; live != nil {
					c.live[record.ID] = live
					delete(c.live, oldID)
				}
			}
			return c.saveLocked()
		}
	}
	c.agents = append(c.agents, record)
	if err := c.saveLocked(); err != nil {
		c.agents = c.agents[:len(c.agents)-1]
		return err
	}
	return nil
}

func (c *replConsole) Record(id string) (replAgentRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, record := range c.agents {
		if record.ID == id {
			return *record, true
		}
	}
	return replAgentRecord{}, false
}

// Records returns a copy of every listed agent record.
func (c *replConsole) Records() []replAgentRecord {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]replAgentRecord, 0, len(c.agents))
	for _, record := range c.agents {
		out = append(out, *record)
	}
	return out
}

// Client connects to one listed agent.
func (c *replConsole) Client(id string) (replAgentAPI, error) {
	c.mu.Lock()
	var found *replAgentRecord
	for _, record := range c.agents {
		if record.ID == id {
			copy := *record
			found = &copy
		}
	}
	c.mu.Unlock()
	if found == nil {
		return nil, errors.New("that agent is not listed")
	}
	if found.key == "" {
		return nil, errors.New("the agent key could not be read; add the agent again with its key")
	}
	return c.newClient(found)
}

// Refresh polls every agent at once (at most eight at a time).
func (c *replConsole) Refresh(ctx context.Context) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.mu.Lock()
	ids := []string{}
	for _, record := range c.agents {
		if record.key != "" {
			ids = append(ids, record.ID)
		}
	}
	c.mu.Unlock()
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			c.RefreshOne(ctx, id)
		}(id)
	}
	wg.Wait()
}

// RefreshOne polls one agent.
func (c *replConsole) RefreshOne(ctx context.Context, id string) {
	live := &replAgentLive{Checked: time.Now().UTC()}
	var hello replAgentHello
	client, err := c.Client(id)
	if err == nil {
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)

		if hello, err = client.Hello(callCtx); err == nil {
			live.LastContact, live.Capabilities = time.Now().UTC(), hello.Capabilities
			var jobs replAgentJobs
			if jobs, err = client.Jobs(callCtx); err == nil {
				live.Reachable, live.Version, live.Computer, live.Platform, live.DirectUpdate = true, hello.Version, hello.Computer, hello.Platform, hello.DirectUpdate
				live.LastStop, live.LastStopAt = hello.LastStop, hello.LastStopAt
				live.MovedFor, live.TellsMoved = hello.MovedFor, lmNewAgent(hello.Version)
				live.Jobs, live.Alerts = jobs.Jobs, jobs.Alerts
				live.Observed, live.AgentTime = time.Now().UTC(), jobs.Time
				live.Checked = live.Observed
			}
		}
		cancel()
	}
	if err != nil {
		live.Error = err.Error()
		live.Hint = replAgentErrorHint(err)
		c.mu.Lock()
		if previous := c.live[id]; previous != nil {
			// Keep the last known jobs so the page still shows them.
			live.Observed, live.AgentTime = previous.Observed, previous.AgentTime
			if live.Observed.IsZero() && previous.Reachable {
				live.Observed = previous.Checked
			}
			live.Jobs, live.Alerts, live.Version, live.Computer, live.Platform, live.DirectUpdate = previous.Jobs, previous.Alerts, previous.Version, previous.Computer, previous.Platform, previous.DirectUpdate
			if live.LastContact.IsZero() {
				live.LastContact, live.Capabilities = previous.LastContact, previous.Capabilities
			} else {
				live.Version, live.Computer, live.Platform, live.DirectUpdate = hello.Version, hello.Computer, hello.Platform, hello.DirectUpdate
			}
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	prev := c.live[id]
	var recCopy replAgentRecord
	for _, record := range c.agents {
		if record.ID == id {
			recCopy = *record
			recCopy.key = ""
			break
		}
	}
	if recCopy.ID == "" {
		recCopy.ID = id
	}
	c.live[id] = live
	if live.Reachable {
		c.noteSeenLocked(id, live.Jobs)
		c.saveLiveCacheLocked(false)
	}
	cb, moved := c.onHistory, c.onMoved
	c.mu.Unlock()
	if live.Reachable && moved != nil && len(live.MovedFor) > 0 {
		booted := time.Time{} // an agent from before 3.6.60 doesn't say
		if len(live.Jobs) > 0 && live.Jobs[0].AwakeMs > 0 {
			booted = live.Observed.Add(-time.Duration(live.Jobs[0].AwakeMs) * time.Millisecond)
		}
		moved(id, live.MovedFor, live.LastContact, booted)
	}
	if live.Reachable && cb != nil {
		cb(recCopy, prev, live)
	}
}

// Rows lists the agents with their last poll and a summary across them.
func (c *replConsole) Rows() ([]replAgentRow, replSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows := []replAgentRow{}
	summary := replSummary{}
	for _, record := range c.agents {
		row := replAgentRow{ID: record.ID, Name: record.Name, Address: record.Address, Thumbprint: record.Thumbprint, OS: record.OS, Pushed: record.Pushed}
		if live := c.live[record.ID]; live != nil {
			row.Live = *live
		} else {
			row.Live.Pending = true
		}
		row.Features = mcFeatureList(row.Live.Version, row.Live.Capabilities, false)
		row.DirectUpdate = replAgentSupportsDirectUpdate(row)
		if row.DirectUpdate {
			row.Live.DirectUpdate = true
		}
		if row.Live.Jobs == nil {
			row.Live.Jobs = []replJobView{}
		}
		jobs := make([]replJobView, len(row.Live.Jobs))
		copy(jobs, row.Live.Jobs)
		for i := range jobs {
			jobs[i].Recovery = nil
			jobs[i].RPOSecond = recoveryAge(time.Now(), replDiskCopyAt(jobs[i]))
			if seen := c.seen[record.ID+"|"+jobs[i].Spec.ID]; seen != nil && jobs[i].Status.CutoverAt.IsZero() && !seen.CutoverAt.IsZero() {
				jobs[i].FailedOverAt = seen.CutoverAt
			}
		}
		row.Live.Jobs = jobs
		if row.Live.Alerts == nil {
			row.Live.Alerts = []replAlert{}
		}
		summary.Agents++
		if !row.Live.Reachable && !row.Live.Pending {
			summary.Unreachable++
		}
		for _, job := range row.Live.Jobs {
			summary.Jobs++
			switch {
			case job.Status.State == replStateCutDone:
				summary.CutOver++
			case job.Status.State == replStatePaused || job.Status.State == replStateHeld:
				summary.Paused++
			case job.Status.State == replStateError:
				summary.Failing++
			case !row.Live.Reachable && !row.Live.Pending || job.RPOSecond < 0 || job.RPOSecond > int64(job.Spec.RPOMinutes)*60:
				summary.Behind++
			default:
				summary.Healthy++
			}
		}
		for _, alert := range row.Live.Alerts {
			if !alert.Cleared {
				summary.Alerts++
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name) })
	return rows, summary
}

// replAgentErrorHint says what an agent that does not answer most likely
// means, for the console.
func replAgentErrorHint(err error) string {
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "actively refused") || strings.Contains(text, "connection refused"):
		return "The server answers, but nothing is listening on the agent's port, so the agent service is not running. " +
			"If it stopped during a round, security software may have ended it: look in SentinelOne, Microsoft Defender or CrowdStrike for a detection or quarantine of SIMM-Agent.exe, release it and add the exclusions in the endpoint protection guide. " +
			"Then start the service on the server (Start-Service SIMMReplicationAgent), or run Install agents for it again. Its jobs carry on where they stopped."
	case strings.Contains(text, "timeout") || strings.Contains(text, "deadline exceeded") || strings.Contains(text, "did not properly respond"):
		return "The server did not answer in time: it may be off, unreachable from this computer, or a firewall drops the agent's port."
	case strings.Contains(text, "no such host"):
		return "The server's name could not be found in DNS from this computer."
	case strings.Contains(text, "certificate") || strings.Contains(text, "thumbprint"):
		return "Something answers on the agent's port with a different certificate. If the agent was reinstalled, remove the server from the list and add it again with its new thumbprint."
	}
	return ""
}

// replCutoverRuns says whether a cutover was asked for and has not ended:
// everything is compared before it (rule 424), or it runs.
func replCutoverRuns(status replJobStatus) bool {
	return status.State == replStateCutover || status.State != replStateCutDone && !status.CutoverAsked.IsZero()
}

// replCutoverUnheard is how long the last word of an agent that stopped
// answering in the middle of a cutover still counts.
const replCutoverUnheard = 5 * time.Minute

// CuttingOver says whether a server cuts over now, from the moment it is
// asked for until the old server is told to go off. An agent that does not
// answer for a moment (it restarts, the network broke) counts by what it said
// last; one that shuts its server down is done once it is silent.
func (c *replConsole) CuttingOver() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, live := range c.live {
		if live == nil || !live.Reachable && time.Since(live.Observed) > replCutoverUnheard {
			continue
		}
		for _, job := range live.Jobs {
			if replCutoverRuns(job.Status) || live.Reachable && replShuttingDown(job.Status) {
				return true
			}
		}
	}
	return false
}

// CachedJobs is the agent's jobs as it last reported them (kept on disk).
func (c *replConsole) CachedJobs(id string) []replJobView {
	c.mu.Lock()
	defer c.mu.Unlock()
	if live := c.live[id]; live != nil {
		return append([]replJobView(nil), live.Jobs...)
	}
	return nil
}

// Live says whether the agent answered its last poll (ok is false for an
// agent the console does not know).
func (c *replConsole) Live(id string) (reachable, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if live := c.live[id]; live != nil {
		return live.Reachable, true
	}
	return false, false
}

// LiveVersion is the version an agent last reported while it answered, or "".
func (c *replConsole) LiveVersion(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if live := c.live[id]; live != nil && live.Reachable {
		return live.Version
	}
	return ""
}

// AgentOfJob is the agent that reports a job with this ID now, so a
// record tied to the job finds it again when the agent's record was
// replaced (paired again, or added again after an update).
func (c *replConsole) AgentOfJob(job string) (string, bool) {
	if job == "" {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	found := ""
	for id, live := range c.live {
		if live == nil {
			continue
		}
		for _, j := range live.Jobs {
			if j.Spec.ID == job {
				if found != "" && found != id {
					return "", false
				}
				found = id
			}
		}
	}
	return found, found != ""
}

// KnownThumbprints lists the certificate thumbprints of the agents this
// console already has, so a found agent can say it is added (rule 202).
func (c *replConsole) KnownThumbprints() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]string{}
	for _, record := range c.agents {
		out[record.Thumbprint] = record.ID
	}
	return out
}

// mhIngestReplLive records completed rounds, failures, and cutovers reported
// by an agent into store. It performs zero disk writes when nothing changed.
func mhIngestReplLive(store *mhStore, agent replAgentRecord, prev, cur *replAgentLive) {
	if store == nil || cur == nil || len(cur.Jobs) == 0 {
		return
	}
	store.ensureLoaded()
	store.mu.Lock()
	changed := mhIngestReplLiveIntoFile(&store.file, agent, prev, cur, false, store.nowUTC())
	store.mu.Unlock()
	if !changed {
		return
	}
	_ = store.persist()
}

// mhIngestReplLiveIntoFile ingests one agent's job snapshot into f using
// identical dedupe keys for both live polling and agents-live.json backfill.
func mhIngestReplLiveIntoFile(f *mhFile, agent replAgentRecord, prev, cur *replAgentLive, backfilled bool, now time.Time) bool {
	if f == nil || cur == nil || len(cur.Jobs) == 0 {
		return false
	}
	prevJobs := map[string]replJobView{}
	if prev != nil {
		for _, pj := range prev.Jobs {
			prevJobs[pj.Spec.ID] = pj
		}
	}
	changed := false
	for _, job := range cur.Jobs {
		if job.Spec.ID == "" {
			continue
		}
		meta := mhReplJobMeta(agent, cur, job, backfilled)
		st := job.Status
		if len(st.RecentRounds) > 0 {
			for _, rec := range st.RecentRounds {
				// Skip 0-byte no-op block ticks on FilesOnly jobs; real drive
				// copies come from volsync, while cutovers and errors still record.
				if job.Spec.FilesOnly && len(rec.Disks) == 0 && rec.Error == "" && !rec.Final {
					continue
				}
				run := mhReplRoundToSyncRun(agent.ID, job.Spec.ID, rec, backfilled)
				if mhRecordSyncInFile(f, meta, run, now) {
					changed = true
				}
			}
		} else {
			// Older agent (<= 3.5.60) fallback: detect round/failure transitions.
			pj, hasPrev := prevJobs[job.Spec.ID]
			running := st.State == replStateSyncing || st.State == replStateCutover
			held := st.State == replStateHeld || (st.Failures == 0 && st.LastError != "")
			if !running && !held && !st.LastEnd.IsZero() {
				switch {
				case st.Rounds > 0 && st.Failures == 0 && st.LastError == "":
					if !job.Spec.FilesOnly && (!hasPrev || st.Rounds > pj.Status.Rounds || !st.LastEnd.Equal(pj.Status.LastEnd)) {
						run := mhReplLegacySuccessRun(agent.ID, job, backfilled)
						if mhRecordSyncInFile(f, meta, run, now) {
							changed = true
						}
					}
				case st.Failures > 0 && st.LastError != "":
					if !hasPrev || st.Failures > pj.Status.Failures || !st.LastEnd.Equal(pj.Status.LastEnd) || st.LastError != pj.Status.LastError {
						run := mhReplLegacyFailureRun(agent.ID, job, backfilled)
						if mhRecordSyncInFile(f, meta, run, now) {
							changed = true
						}
					}
				}
			}
		}

		// Record agent-level cutover completion (unless FilesOnly, rolled back, or livecut already owns it).
		if !st.CutoverAt.IsZero() && !job.Spec.FilesOnly && st.State == replStateCutDone {
			if !mhHasNearbyLiveCut(f, meta.ID, st.CutoverAt) {
				cut := mhReplCutoverRun(agent.ID, job, backfilled)
				if mhRecordCutoverInFile(f, meta, cut, now) {
					changed = true
				}
			}
		}
		// Propagate rollback entry and post-rollback Resume/failure transitions for
		// existing agent/livetarget migrations even when no new rounds arrived
		// (e.g. <= 3.5.60 agents or FilesOnly jobs).
		if existIdx := mhFindExistingReplMigration(f.Migrations, meta); existIdx >= 0 {
			curState := f.Migrations[existIdx].State
			if meta.State == "rolled-back" || (!meta.Backfilled && curState == "rolled-back" && (meta.State == "active" || meta.State == "failed")) {
				if mhUpsertMigrationMeta(f, meta, now) {
					changed = true
				}
			}
		}
	}
	return changed
}

// mhFindExistingReplMigration locates an existing agent/livetarget/volsync
// migration matching meta's identity rules (exact ID, re-paired JobID on an
// agent/livetarget migration, or an unbound volsync:<source> record), never
// matching unrelated shares:/plan:/files: migrations by source host name.
func mhFindExistingReplMigration(migrations []mhMigration, meta mhMigrationMeta) int {
	id := strings.TrimSpace(meta.ID)
	if id != "" {
		for i := range migrations {
			if strings.EqualFold(migrations[i].ID, id) {
				return i
			}
		}
	}
	jobID := strings.TrimSpace(meta.JobID)
	if jobID != "" {
		for i := range migrations {
			m := &migrations[i]
			lowID := strings.ToLower(m.ID)
			if !(strings.HasPrefix(lowID, "job:") || m.Kind == "agent" || m.Kind == "livetarget") {
				continue
			}
			if m.JobID != "" && strings.EqualFold(m.JobID, jobID) {
				return i
			}
		}
	}
	source := strings.TrimSpace(meta.Source)
	if source != "" {
		for i := range migrations {
			m := &migrations[i]
			if strings.HasPrefix(strings.ToLower(m.ID), "volsync:") &&
				strings.TrimSpace(m.Source) != "" &&
				ffSameServer(m.Source, source) {
				return i
			}
		}
	}
	return -1
}

func mhReplJobMeta(agent replAgentRecord, cur *replAgentLive, job replJobView, backfilled bool) mhMigrationMeta {
	kind := "agent"
	method := "block"
	target := job.Spec.Receiver.Address
	if job.Spec.FilesOnly {
		kind = "livetarget"
		method = "files"
		target = ""
	}
	state := "active"
	switch job.Status.State {
	case replStateCutDone:
		state = "completed"
	case replStateError:
		state = "failed"
	case replStatePaused:
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(job.Status.Message)), "rolled back") || (job.Status.RescanNext && !job.Status.CutoverAt.IsZero()) {
			state = "rolled-back"
		} else {
			state = "paused"
		}
	}
	source := mhFirstNonEmpty(cur.Computer, agent.Name, replAgentHost(agent.Address))
	createdAt := job.Status.InitialCopyAt
	if createdAt.IsZero() {
		createdAt = job.Status.LastStart
	}
	return mhMigrationMeta{
		ID:          "job:" + agent.ID + "|" + job.Spec.ID,
		Kind:        kind,
		Name:        mhFirstNonEmpty(job.Spec.Name, source, job.Spec.ID),
		Source:      source,
		Target:      target,
		AgentID:     agent.ID,
		JobID:       job.Spec.ID,
		Method:      method,
		State:       state,
		Backfilled:  backfilled,
		CreatedAt:   createdAt,
		CompletedAt: job.Status.CutoverAt,
	}
}

func mhReplDiskKey(source string) string {
	s := strings.TrimSpace(source)
	if s == "" {
		return "Disk"
	}
	if strings.HasPrefix(strings.ToLower(s), "disk ") || strings.HasPrefix(s, "/") {
		return s
	}
	return "Disk " + s
}

func mhReplRoundToSyncRun(agentID, jobID string, rec replRoundRecord, backfilled bool) mhSyncRun {
	dedupe := ""
	if rec.Seq > 0 {
		dedupe = fmt.Sprintf("repl:%s|%s|seq%d|%s", agentID, jobID, rec.Seq, rec.StartedAt.UTC().Format(time.RFC3339Nano))
	} else {
		dedupe = fmt.Sprintf("repl:%s|%s|r%d|%s", agentID, jobID, rec.Round, rec.FinishedAt.UTC().Format(time.RFC3339Nano))
	}
	drives := make([]mhDriveSync, 0, len(rec.Disks))
	var errs []mhError
	for _, d := range rec.Disks {
		dStatus := "ok"
		if rec.Status == "stopped" {
			dStatus = "stopped"
		} else if d.Error != "" {
			dStatus = "failed"
		} else if rec.Status == "canceled" {
			dStatus = "canceled"
		}
		copySec := d.DurationSeconds - d.VerifySeconds
		if copySec < 0 {
			copySec = 0
		}
		key := mhReplDiskKey(d.Source)
		drives = append(drives, mhDriveSync{
			Key:              key,
			Label:            d.Target,
			Kind:             "disk",
			Method:           "block",
			Dest:             d.Target,
			StartedAt:        d.StartedAt.UTC(),
			FinishedAt:       d.FinishedAt.UTC(),
			DurationSeconds:  d.DurationSeconds,
			CopySeconds:      copySec,
			VerifySeconds:    d.VerifySeconds,
			BytesTotal:       d.Size,
			BytesRead:        d.Read,
			BytesTransferred: d.Sent,
			Status:           dStatus,
			Error:            d.Error,
		})
		if d.Error != "" {
			errs = append(errs, mhError{At: d.FinishedAt.UTC(), Scope: "disk", Drive: key, Message: d.Error})
		}
	}
	if rec.Error != "" {
		errs = append(errs, mhError{At: rec.FinishedAt.UTC(), Scope: "job", Message: rec.Error})
	}
	trigger := "scheduled"
	if backfilled {
		trigger = "backfill"
	} else if rec.Final {
		trigger = "cutover"
	}
	return mhSyncRun{
		DedupeKey:        dedupe,
		Round:            rec.Round,
		Kind:             vmNonEmpty(rec.Kind, "sync"),
		Trigger:          trigger,
		StartedAt:        rec.StartedAt.UTC(),
		FinishedAt:       rec.FinishedAt.UTC(),
		DurationSeconds:  rec.DurationSeconds,
		Status:           mhNormStatus(rec.Status),
		BytesRead:        rec.Read,
		BytesTransferred: rec.Sent,
		Backfilled:       backfilled,
		Drives:           drives,
		Errors:           errs,
	}
}

func mhReplLegacySuccessRun(agentID string, job replJobView, backfilled bool) mhSyncRun {
	st := job.Status
	end := st.LastEnd.UTC()
	start := st.LastStart.UTC()
	if start.IsZero() && st.LastDuration > 0 {
		start = end.Add(-time.Duration(st.LastDuration * float64(time.Second))).UTC()
	}
	if start.IsZero() {
		start = end
	}
	kind := "sync"
	if !st.CutoverAt.IsZero() {
		diff := end.Sub(st.CutoverAt.UTC())
		if diff < 0 {
			diff = -diff
		}
		if st.State == replStateCutDone || diff <= 5*time.Second {
			kind = "cutover"
		}
	}
	if kind == "sync" && st.Rounds == 1 {
		kind = "initial"
	}
	drives := make([]mhDriveSync, 0, len(st.Disks))
	for _, d := range st.Disks {
		sz := d.Size
		if sz == 0 {
			sz = d.DiskSize
		}
		drives = append(drives, mhDriveSync{
			Key:              mhReplDiskKey(d.Source),
			Label:            d.Target,
			Kind:             "disk",
			Method:           "block",
			Dest:             d.Target,
			StartedAt:        d.StartedAt.UTC(),
			FinishedAt:       d.FinishedAt.UTC(),
			DurationSeconds:  d.DurationSeconds,
			VerifySeconds:    d.VerifySeconds,
			BytesTotal:       sz,
			BytesRead:        d.Read,
			BytesTransferred: d.Sent,
			Status:           "ok",
		})
	}
	trigger := "scheduled"
	if backfilled {
		trigger = "backfill"
	} else if kind == "cutover" {
		trigger = "cutover"
	}
	return mhSyncRun{
		DedupeKey:        fmt.Sprintf("repl-delta:%s|%s|r%d|%s", agentID, job.Spec.ID, st.Rounds, end.Format(time.RFC3339)),
		Round:            st.Rounds,
		Kind:             kind,
		Trigger:          trigger,
		StartedAt:        start,
		FinishedAt:       end,
		DurationSeconds:  st.LastDuration,
		Status:           "ok",
		BytesRead:        st.LastRead,
		BytesTransferred: st.LastSent,
		Backfilled:       backfilled,
		Drives:           drives,
	}
}

func mhReplLegacyFailureRun(agentID string, job replJobView, backfilled bool) mhSyncRun {
	st := job.Status
	end := st.LastEnd.UTC()
	start := st.LastStart.UTC()
	if start.IsZero() && st.LastDuration > 0 {
		start = end.Add(-time.Duration(st.LastDuration * float64(time.Second))).UTC()
	}
	if start.IsZero() {
		start = end
	}
	var drives []mhDriveSync
	var errs []mhError
	if st.LastError != "" {
		errs = append(errs, mhError{At: end, Scope: "job", Message: st.LastError})
	}
	for _, d := range st.Disks {
		key := mhReplDiskKey(d.Source)
		dStatus := "ok"
		if d.Error != "" {
			dStatus = "failed"
			errs = append(errs, mhError{At: end, Scope: "disk", Drive: key, Message: d.Error})
		}
		sz := d.Size
		if sz == 0 {
			sz = d.DiskSize
		}
		drives = append(drives, mhDriveSync{
			Key:              key,
			Label:            d.Target,
			Kind:             "disk",
			Method:           "block",
			Dest:             d.Target,
			StartedAt:        d.StartedAt.UTC(),
			FinishedAt:       d.FinishedAt.UTC(),
			DurationSeconds:  d.DurationSeconds,
			VerifySeconds:    d.VerifySeconds,
			BytesTotal:       sz,
			BytesRead:        d.Read,
			BytesTransferred: d.Sent,
			Status:           dStatus,
			Error:            d.Error,
		})
	}
	trigger := "scheduled"
	if backfilled {
		trigger = "backfill"
	}
	return mhSyncRun{
		DedupeKey:        fmt.Sprintf("repl-delta:%s|%s|f%d|%s", agentID, job.Spec.ID, st.Failures, end.Format(time.RFC3339)),
		Kind:             "sync",
		Trigger:          trigger,
		StartedAt:        start,
		FinishedAt:       end,
		DurationSeconds:  st.LastDuration,
		Status:           "failed",
		BytesRead:        st.LastRead,
		BytesTransferred: st.LastSent,
		Backfilled:       backfilled,
		Drives:           drives,
		Errors:           errs,
	}
}

func mhReplCutoverRun(agentID string, job replJobView, backfilled bool) mhCutoverRun {
	st := job.Status
	cutAt := st.CutoverAt.UTC()
	var finalDur, stopDur float64
	startAt := cutAt
	for i := len(st.RecentRounds) - 1; i >= 0; i-- {
		rr := st.RecentRounds[i]
		if rr.Final && rr.Status == "ok" {
			finalDur = rr.DurationSeconds
			stopDur = rr.StopServicesSeconds
			if !rr.StartedAt.IsZero() {
				startAt = rr.StartedAt.UTC()
			}
			if stopDur == 0 && rr.CutoverAttempt > 1 {
				lastAttempt := rr.CutoverAttempt
				for j := i - 1; j >= 0; j-- {
					prev := st.RecentRounds[j]
					if !prev.Final || prev.Status == "ok" || prev.CutoverAttempt <= 0 || prev.CutoverAttempt >= lastAttempt {
						break
					}
					lastAttempt = prev.CutoverAttempt
					if prev.StopServicesSeconds > 0 {
						stopDur = prev.StopServicesSeconds
						break
					}
					if prev.CutoverAttempt == 1 {
						break
					}
				}
			}
			break
		}
	}
	if finalDur == 0 && st.LastDuration > 0 {
		finalDur = st.LastDuration
		if !st.LastStart.IsZero() {
			startAt = st.LastStart.UTC()
		}
	}
	turnOffStatus := "skipped"
	turnOffDetail := ""
	if stopDur > 0 || job.Spec.ShutdownAfterCutover || len(job.Spec.StopServices) > 0 {
		turnOffStatus = "done"
		if job.Spec.ShutdownAfterCutover {
			turnOffDetail = "Stopped services and scheduled source shutdown"
		} else if len(job.Spec.StopServices) > 0 {
			turnOffDetail = "Stopped source services"
		}
	}
	return mhCutoverRun{
		DedupeKey:       fmt.Sprintf("repl-cut:%s|%s|%s", agentID, job.Spec.ID, cutAt.Format(time.RFC3339)),
		StartedAt:       startAt,
		FinishedAt:      cutAt,
		DurationSeconds: finalDur + stopDur,
		Status:          "done",
		Mode:            "block",
		Backfilled:      backfilled,
		Phases: mhEnsureCanonicalPhases([]mhCutoverPhase{
			{ID: mhPhaseFinalCopySource, EngineStep: "cutover", StartedAt: startAt, FinishedAt: cutAt, DurationSeconds: finalDur, Status: "done"},
			{ID: mhPhaseTurnOffSource, EngineStep: "stop_services", DurationSeconds: stopDur, Status: turnOffStatus, Detail: turnOffDetail},
			{ID: mhPhaseFinalCopyDest, Status: "skipped"},
			{ID: mhPhaseRebootDest, Status: "skipped"},
		}),
	}
}

func mhHasNearbyLiveCut(f *mhFile, migID string, at time.Time) bool {
	for _, m := range f.Migrations {
		if !strings.EqualFold(m.ID, migID) {
			continue
		}
		for _, c := range m.Cutovers {
			if !strings.HasPrefix(c.DedupeKey, "livecut:") {
				continue
			}
			ref := c.FinishedAt
			if ref.IsZero() {
				ref = c.StartedAt
			}
			if ref.IsZero() {
				continue
			}
			diff := at.Sub(ref)
			if diff < 0 {
				diff = -diff
			}
			if diff <= 15*time.Minute {
				return true
			}
		}
	}
	return false
}

// replRefusal passes an answer on and keeps why it refused.
type replRefusal struct {
	http.ResponseWriter
	status int
	body   []byte
}

func (r *replRefusal) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *replRefusal) Write(b []byte) (int, error) {
	if r.status >= 400 && len(r.body) < 1<<20 {
		r.body = append(r.body, b...)
	}
	return r.ResponseWriter.Write(b)
}

// Why is the reason of a refusal, "" for an answer that was none.
func (r *replRefusal) Why() string {
	if r.status < 400 {
		return ""
	}
	var said struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(r.body, &said) != nil || said.Error == "" {
		return http.StatusText(r.status)
	}
	return strings.TrimPrefix(said.Error, "The cutover was not started: ")
}
