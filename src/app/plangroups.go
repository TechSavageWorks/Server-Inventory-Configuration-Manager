package main

// Plans as the one home of every job (rule 207, stage 1). Agent replication
// jobs join a plan here: either a migration plan (its ID) or a replication
// plan, which is only a name that groups jobs. Membership lives in its own
// file (LocalAppData Replication\plan-groups.json), so neither the
// replication engine nor the migration plans file changes, and rollback
// versions ignore it. The list (asBuild) groups every row by its plan.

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
	// Members maps an agent job's row key (job:agent|job) to the plan it
	// belongs to: a replication plan's ID or a migration plan's ID.
	Members map[string]string `json:"members"`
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

// Assign puts agent job rows in a plan ("" takes them out of any plan).
// Only job keys are accepted: migration plan VMs keep their own plan.
func (s *planGroupStore) Assign(keys []string, planID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := 0
	for _, k := range keys {
		if !strings.HasPrefix(k, asKindJob+":") {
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
	// Done counts rows cut over; Worst is the state that needs attention
	// first (asStateRank).
	Done  int    `json:"done"`
	Worst string `json:"worst,omitempty"`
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
	for i := range rows {
		id := ""
		switch rows[i].Kind {
		case asKindPlan:
			id = rows[i].Plan
		case asKindJob:
			id = groups.Members[rows[i].Key]
		}
		at, ok := index[id]
		if id == "" || !ok {
			continue
		}
		rows[i].Group, rows[i].GroupName = id, out[at].Name
		g := &out[at]
		g.Count++
		if rows[i].State == asCutOver {
			g.Done++
		}
		if g.Worst == "" || asStateRank(rows[i].State) < asStateRank(g.Worst) {
			g.Worst = rows[i].State
		}
		if g.Customer == "" {
			g.Customer = rows[i].Customer
		}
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
