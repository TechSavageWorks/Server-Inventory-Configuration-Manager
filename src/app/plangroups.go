package main

// Plans as the one home of every job (rule 207, stages 1 and 2). Agent
// replication jobs, agents without jobs (agent:<id>), Move VMs rows,
// inventory VMs and tool tasks join a plan here: either a migration plan
// (its ID) or a replication plan, which groups rows under one name.
// Membership lives in its own file (LocalAppData Replication\plan-groups.json),
// so neither the replication engine nor the migration plans file changes,
// and rollback versions ignore it. The list (asBuild) groups every row by
// its plan.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// planGroupMax caps replication plans and members so the file stays small.
const (
	planGroupMax       = 200
	planGroupMemberMax = 5000
)

type planGroup struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
}

type planGroupFile struct {
	Groups []planGroup `json:"groups"`
	// Members maps a non-plan row key (job:agent|job, agent:<id>, move:<vm>,
	// vm:<vm>, task:...) to the plan it belongs to: a replication plan's ID
	// or a migration plan's ID.
	Members map[string]string `json:"members"`
	// Since is when New migration last put a one-off task (task:restore,
	// task:shares, ...) in a plan. A run that ended before belongs to the
	// plan that had the task then.
	Since map[string]time.Time `json:"since,omitempty"`
	// Past keeps how each plan's one-off task ended, because this computer
	// remembers only the last run of each tool (rule 512).
	Past []planPastTask `json:"past,omitempty"`
	// Disk is the disk image New migration's steps chose for the disk
	// conversion of the present plan, until it runs (rule 684).
	Disk *planDiskPick `json:"disk,omitempty"`
}

// planDiskPick is what was chosen for a disk conversion before it runs.
type planDiskPick struct {
	Source   string `json:"source"`
	Target   string `json:"target,omitempty"`
	Format   string `json:"format,omitempty"`
	Verify   bool   `json:"verify"`
	Platform string `json:"platform,omitempty"`
}

// clean trims the pick, and gives nil when no file was chosen.
func (p *planDiskPick) clean() *planDiskPick {
	if p == nil || strings.TrimSpace(p.Source) == "" {
		return nil
	}
	cut := func(text string, most int) string {
		text = strings.TrimSpace(text)
		if len(text) > most {
			return ""
		}
		return text
	}
	out := &planDiskPick{Source: cut(p.Source, 2000), Target: cut(p.Target, 2000), Format: cut(p.Format, 20), Verify: p.Verify, Platform: cut(p.Platform, 20)}
	if out.Source == "" {
		return nil
	}
	return out
}

// planDiskFile is the file's own name in a Windows or UNC path.
func planDiskFile(path string) string {
	return path[strings.LastIndexAny(path, "\\/")+1:]
}

// PickDisk keeps the choices of New migration for the disk conversion that
// was just put in a plan. nil forgets an earlier choice.
func (s *planGroupStore) PickDisk(pick *planDiskPick) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pick = pick.clean()
	if pick == nil && s.data.Disk == nil {
		return
	}
	s.data.Disk = pick
	_ = s.saveLocked()
}

type planGroupStore struct {
	mu   sync.Mutex
	path string
	data planGroupFile
}

func newPlanGroupStore(path string) *planGroupStore {
	s := &planGroupStore{path: path}
	if raw, err := os.ReadFile(path); err == nil {
		json.Unmarshal(raw, &s.data)
	}
	if s.data.Members == nil {
		s.data.Members = map[string]string{}
	}
	return s
}

// Snapshot is a copy of the file's contents.
func (s *planGroupStore) Snapshot() planGroupFile {
	if s == nil {
		return planGroupFile{Members: map[string]string{}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := planGroupFile{Groups: append([]planGroup{}, s.data.Groups...), Members: map[string]string{}}
	for k, v := range s.data.Members {
		out.Members[k] = v
	}
	out.Past = append(out.Past, s.data.Past...)
	if s.data.Disk != nil {
		pick := *s.data.Disk
		out.Disk = &pick
	}
	if len(s.data.Since) > 0 {
		out.Since = map[string]time.Time{}
		for k, v := range s.data.Since {
			out.Since[k] = v
		}
	}
	return out
}

func (s *planGroupStore) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return replWriteFileAtomic(s.path, raw)
}

// planGroupCheckName refuses an empty, long or taken name. taken holds the
// lower-case names of every plan already listed (migration plans too).
func planGroupCheckName(name string, taken map[string]bool) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	switch {
	case name == "":
		return "", errors.New("type a name for the plan")
	case utf8.RuneCountInString(name) > 100:
		return "", errors.New("keep the plan's name to 100 characters")
	case taken[strings.ToLower(name)]:
		return "", errors.New("a plan named " + name + " already exists; choose another name")
	}
	return name, nil
}

// Create adds a replication plan. migrationNames are the migration plans'
// names, so two plans never share a name.
func (s *planGroupStore) Create(name string, migrationNames []string) (planGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	taken := map[string]bool{}
	for _, n := range migrationNames {
		taken[strings.ToLower(n)] = true
	}
	for _, g := range s.data.Groups {
		taken[strings.ToLower(g.Name)] = true
	}
	name, err := planGroupCheckName(name, taken)
	if err != nil {
		return planGroup{}, err
	}
	if len(s.data.Groups) >= planGroupMax {
		return planGroup{}, errors.New("this console already has the most replication plans it keeps; delete an empty one first")
	}
	var b [8]byte
	rand.Read(b[:])
	g := planGroup{ID: "rp-" + hex.EncodeToString(b[:]), Name: name, Created: time.Now().UTC()}
	s.data.Groups = append(s.data.Groups, g)
	if err := s.saveLocked(); err != nil {
		s.data.Groups = s.data.Groups[:len(s.data.Groups)-1]
		return planGroup{}, err
	}
	return g, nil
}

// planGroupAssignable reports whether key may join a plan in plan-groups.json.
// Every non-empty typed row key except migration-plan VMs (plan:...) is
// accepted: migration-plan VMs always remain in their own migration plan.
func planGroupAssignable(key string) bool {
	if key == "" || strings.HasPrefix(key, asKindPlan+":") {
		return false
	}
	colon := strings.IndexByte(key, ':')
	return colon > 0 && colon < len(key)-1
}

// Assign puts non-plan rows (jobs, agents, moves, tasks, VMs) in a plan
// ("" takes them out of any plan). Migration plan VMs keep their own plan.
func (s *planGroupStore) Assign(keys []string, planID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := 0
	for _, k := range keys {
		if !planGroupAssignable(k) {
			continue
		}
		if planID == "" {
			if _, ok := s.data.Members[k]; ok {
				delete(s.data.Members, k)
				changed++
			}
			continue
		}
		if s.data.Members[k] == planID {
			continue
		}
		if _, ok := s.data.Members[k]; !ok && len(s.data.Members) >= planGroupMemberMax {
			return changed, errors.New("too many jobs are in plans on this console")
		}
		s.data.Members[k] = planID
		changed++
	}
	if changed == 0 {
		return 0, nil
	}
	return changed, s.saveLocked()
}

// PromoteAgent transfers an agent:<id> plan membership to its created jobs
// (job:<id>|<jobID>) once jobs appear, removing agent:<id> so individual jobs
// can later switch or leave plans independently.
func (s *planGroupStore) PromoteAgent(agentID string, jobIDs []string) {
	if s == nil || agentID == "" || len(jobIDs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	agentKey := asKey(asKindAgent, agentID)
	planID := s.data.Members[agentKey]
	if planID == "" {
		return
	}
	for _, jobID := range jobIDs {
		if jobID == "" {
			continue
		}
		jobKey := asKey(asKindJob, agentID, jobID)
		if s.data.Members[jobKey] == "" {
			s.data.Members[jobKey] = planID
		}
	}
	delete(s.data.Members, agentKey)
	_ = s.saveLocked()
}

// Delete removes a replication plan and takes its jobs out of it. The jobs
// themselves are never changed.
func (s *planGroupStore) Delete(id string) (planGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, g := range s.data.Groups {
		if g.ID != id {
			continue
		}
		s.data.Groups = append(s.data.Groups[:i:i], s.data.Groups[i+1:]...)
		for k, v := range s.data.Members {
			if v == id {
				delete(s.data.Members, k)
			}
		}
		return g, s.saveLocked()
	}
	return planGroup{}, errors.New("that replication plan is no longer listed")
}

// ForgetPlan takes jobs out of a migration plan that was deleted.
func (s *planGroupStore) ForgetPlan(planID string) {
	if s == nil || planID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for k, v := range s.data.Members {
		if v == planID {
			delete(s.data.Members, k)
			changed = true
		}
	}
	if changed {
		s.saveLocked()
	}
}

// asPlanGroup is one plan as the Plans list groups it: a migration plan or
// a replication plan, with its rows' count and worst state.
type asPlanGroup struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"` // migration or replication
	Count int    `json:"count"`
	// Done counts rows cut over and one-off tasks that finished; Worst is the state that needs attention
	// first (asStateRank).
	Done  int    `json:"done"`
	Worst string `json:"worst,omitempty"`
	// WorstText names Worst when its own name would say too much: every
	// failed row is a cutover that did not start (rule 593).
	WorstText string `json:"worstText,omitempty"`
	// Customer is the plan's customer or site when it has one.
	Customer string `json:"customer,omitempty"`
}

const (
	asGroupMigration   = "migration"
	asGroupReplication = "replication"
)

// asApplyGroups sets each row's plan (Group, GroupName) and returns every
// plan with its counts: migration plans first in their order, then
// replication plans by name. Jobs in a plan that no longer exists are left
// out of any plan.
func asApplyGroups(rows []asRow, plans []mbPlanView, groups planGroupFile) []asPlanGroup {
	out := []asPlanGroup{}
	index := map[string]int{}
	for _, p := range plans {
		index[p.ID] = len(out)
		out = append(out, asPlanGroup{ID: p.ID, Name: p.Name, Kind: asGroupMigration})
	}
	repl := append([]planGroup{}, groups.Groups...)
	sort.SliceStable(repl, func(i, j int) bool { return strings.ToLower(repl[i].Name) < strings.ToLower(repl[j].Name) })
	for _, g := range repl {
		index[g.ID] = len(out)
		out = append(out, asPlanGroup{ID: g.ID, Name: g.Name, Kind: asGroupReplication})
	}
	failedText := map[string]string{}
	half := map[string]bool{}
	for i := range rows {
		id := ""
		switch rows[i].Kind {
		case asKindPlan:
			id = rows[i].Plan
		case asKindJob:
			id = groups.Members[rows[i].Key]
			if id == "" && rows[i].Agent != "" {
				id = groups.Members[asKey(asKindAgent, rows[i].Agent)]
			}
		default:
			id = groups.Members[rows[i].Key]
			if id == "" && rows[i].Kind == asKindMove && rows[i].VM != "" {
				id = groups.Members[asKey(asKindVM, rows[i].VM)]
			}
			if id == "" && rows[i].Kind == asKindTask {
				switch {
				case strings.HasPrefix(rows[i].Key, "task:sql:"):
					id = groups.Members["task:sql"]
				case strings.HasPrefix(rows[i].Key, "task:dc:"):
					id = groups.Members["task:dc"]
				}
			}
		}
		at, ok := index[id]
		if id == "" || !ok {
			rows[i].Group, rows[i].GroupName = "", ""
			continue
		}
		rows[i].Group, rows[i].GroupName = id, out[at].Name
		g := &out[at]
		g.Count++
		if rows[i].State == asCutOver || rows[i].State == asFinished {
			g.Done++
		}
		if g.Worst == "" || asStateRank(rows[i].State) < asStateRank(g.Worst) {
			g.Worst = rows[i].State
		}
		if rows[i].StateText == asHalfBack {
			half[id] = true
		}
		if rows[i].State == asFailed {
			text := "-"
			if mbCutoverNotStarted(rows[i].Reason) {
				text = "Cutover did not start"
			} else if rows[i].StateText == asCutoverStopped {
				text = asCutoverStopped
			}
			if was, ok := failedText[id]; ok && was != text {
				text = "-"
			}
			failedText[id] = text
		}
		if g.Customer == "" {
			g.Customer = rows[i].Customer
		}
	}
	for i := range out {
		if half[out[i].ID] && out[i].Worst == asRolledBack {
			out[i].WorstText = asHalfBack
		}
		if text := failedText[out[i].ID]; text != "" && text != "-" && out[i].Worst == asFailed {
			out[i].WorstText = text
		}
	}
	return out
}

// asPlannedTaskStubs returns placeholder rows for singleton tool tasks
// assigned to an existing plan when no active or recently finished task
// row exists yet (for example, right after New migration finishes).
func asPlannedTaskStubs(rows []asRow, groups planGroupFile) []asRow {
	if len(groups.Groups) == 0 || len(groups.Members) == 0 {
		return nil
	}
	validGroup := map[string]bool{}
	for _, g := range groups.Groups {
		validGroup[g.ID] = true
	}
	present := map[string]bool{}
	hasSQL, hasDC := false, false
	for _, r := range rows {
		present[r.Key] = true
		if strings.HasPrefix(r.Key, "task:sql:") {
			hasSQL = true
		}
		if strings.HasPrefix(r.Key, "task:dc:") {
			hasDC = true
		}
	}
	defs := []struct {
		key, method, name, detail, reason string
	}{
		{"task:shares", "Move file shares", "File shares", "Open to read shares and copy", "Open Move file shares to read shares, copy and cut over."},
		{"task:convert", "Disk conversion", "Disk image conversion", "Open to inspect and convert", "Open Convert disk images to inspect, fix up or send."},
		{"task:restore", "Restore", "Server roles restore", "Open to choose package and restore", "Open Restore to choose the package and restore."},
		{"task:servermove", "Move a server live", "Server roles (live)", "Open to read old server and copy", "Open Restore (live server move) to read and copy roles."},
		{"task:diskcopy", "Receive and send disks", "Direct disk copy", "Open to pair receiver and send", "Open Receive and send disks to pair and copy."},
		{"task:sql", "Move SQL databases", "SQL Server databases", "Open to read SQL Servers and start", "Open Move SQL databases to read servers and start."},
		{"task:dc", "Move a domain controller", "Domain controller move", "Open to read domain controllers", "Open Move a domain controller to read and promote."},
	}
	out := []asRow{}
	for _, d := range defs {
		gid := groups.Members[d.key]
		if gid == "" || !validGroup[gid] || present[d.key] {
			continue
		}
		if (d.key == "task:sql" && hasSQL) || (d.key == "task:dc" && hasDC) {
			continue
		}
		var pick *planDiskPick
		if d.key == "task:convert" && groups.Disk != nil {
			pick = groups.Disk
			d.name, d.detail = planDiskFile(pick.Source), "Open to check the disk and convert"
			if pick.Target != "" {
				d.detail = "To " + pick.Target
			}
		}
		out = append(out, asRow{
			DiskPick:   pick,
			Key:        d.key,
			Kind:       asKindTask,
			Method:     d.method,
			Name:       d.name,
			Detail:     d.detail,
			State:      asPaused,
			StateText:  "Ready to start",
			Reason:     d.reason,
			Percent:    -1,
			LagSeconds: -1,
			Actions:    []string{},
		})
	}
	return out
}

// asPick returns the rows named by keys, in list order.
func asPick(rows []asRow, keys []string) []asRow {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	out := []asRow{}
	for _, row := range rows {
		if want[row.Key] {
			out = append(out, row)
		}
	}
	return out
}
