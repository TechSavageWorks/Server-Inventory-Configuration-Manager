package main

// One-off tasks of this computer (a restore, a file share migration, a disk
// conversion, a live role move) have one state each, so their row in Jobs is
// always the last run. A second plan with the same task took that row over,
// with the first plan's result, and the first plan lost it (rule 512). Each
// plan now keeps how its own run ended.

import (
	"strconv"
	"strings"
	"time"
)

const (
	planPastMax    = 200
	planPastPrefix = asKindTask + ":past:"
)

// planOneOffTasks are the tasks with one state on this computer. SQL and
// domain controller moves have plans of their own.
var planOneOffTasks = map[string]bool{"task:shares": true, "task:convert": true, "task:restore": true, "task:servermove": true, "task:diskcopy": true}

// planPastTask is how a one-off task ended. Since tells the runs of one task
// apart: it is planGroupFile.Since at the time of the run.
type planPastTask struct {
	Key    string    `json:"key"`
	Since  time.Time `json:"since"`
	Method string    `json:"method"`
	Name   string    `json:"name"`
	Detail string    `json:"detail,omitempty"`
	State  string    `json:"state"`
	Text   string    `json:"text"`
	Reason string    `json:"reason,omitempty"`
	Ended  time.Time `json:"ended"`
	// History and Check are the row's own (asRow).
	History string `json:"history,omitempty"`
	Check   string `json:"check,omitempty"`
	// Disk is what was chosen for a disk conversion that never ran.
	Disk *planDiskPick `json:"disk,omitempty"`
}

// rowKey is the past run's own key in Jobs and in Members.
func (p planPastTask) rowKey() string {
	return planPastPrefix + strings.TrimPrefix(p.Key, asKindTask+":") + ":" + strconv.FormatInt(p.Since.UnixNano(), 10)
}

func (p planPastTask) row(key string) asRow {
	return asRow{Key: key, Kind: asKindTask, Method: p.Method, Name: p.Name, Detail: p.Detail, State: p.State, StateText: p.Text,
		Reason: p.Reason, Percent: -1, LagSeconds: -1, Actions: []string{}, LastSync: p.Ended, History: p.History, Check: p.Check, DiskPick: p.Disk}
}

// planTaskEarlier reports whether a finished run ended before the task was
// put in its present plan.
func planTaskEarlier(row asRow, groups planGroupFile) bool {
	since := groups.Since[row.Key]
	return planOneOffTasks[row.Key] && row.State != asRunning && !since.IsZero() && !row.LastSync.After(since)
}

// Remember keeps how the one-off tasks of plans ended.
func (s *planGroupStore) Remember(rows []asRow) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, row := range rows {
		if row.NoResult || !planOneOffTasks[row.Key] || row.State == asRunning || row.LastSync.IsZero() || s.data.Members[row.Key] == "" || planTaskEarlier(row, s.data) {
			continue
		}
		past := planPastTask{Key: row.Key, Since: s.data.Since[row.Key], Method: row.Method, Name: row.Name, Detail: row.Detail, State: row.State, Text: row.StateText, Reason: row.Reason, Ended: row.LastSync.UTC(), History: row.History, Check: row.Check}
		at := -1
		for i, p := range s.data.Past {
			if p.Key == past.Key && p.Since.Equal(past.Since) {
				at = i
			}
		}
		if at >= 0 && s.data.Past[at].History != "" && past.History == "" {
			// A read that failed, or found nothing new, is not the move.
			continue
		}
		if at >= 0 && s.data.Past[at].State == past.State && s.data.Past[at].Reason == past.Reason && s.data.Past[at].Name == past.Name && s.data.Past[at].Check == past.Check && s.data.Past[at].Ended.Equal(past.Ended) {
			continue
		}
		if at >= 0 {
			s.data.Past[at] = past
		} else {
			s.data.Past = append(s.data.Past, past)
		}
		changed = true
	}
	if changed {
		s.prunePastLocked()
		_ = s.saveLocked()
	}
}

// StartTasks makes room for a new run of each one-off task: what ran before
// stays with the plan that had it, and so does a task that never ran. Assign
// then gives the task its new plan, planID, and saves.
func (s *planGroupStore) StartTasks(keys []string, planID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, key := range keys {
		if planOneOffTasks[key] {
			s.startTaskLocked(key, planID)
			changed = true
		}
	}
	if changed {
		s.prunePastLocked()
		_ = s.saveLocked()
	}
}

// Leave keeps a plan's finished run with the plan when the same tool turns to
// another server, name, without a new plan (rule 555). A run that never did
// its work, such as one with a mistyped name, stays the plan's own.
func (s *planGroupStore) Leave(key, name string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Members[key] == "" {
		return
	}
	for _, p := range s.data.Past {
		if p.Key != key || !p.Since.Equal(s.data.Since[key]) || smSameServer(p.Name, name) {
			continue
		}
		// Reading the shares of a server ends as Finished too; only a copy
		// gives a share migration its History.
		if p.History == "" && (key == "task:shares" || p.State != asFinished) {
			return
		}
		s.startTaskLocked(key, "")
		delete(s.data.Members, key)
		s.prunePastLocked()
		_ = s.saveLocked()
		return
	}
}

func (s *planGroupStore) startTaskLocked(key, planID string) {
	if plan := s.data.Members[key]; plan != "" {
		kept := false
		for _, p := range s.data.Past {
			if p.Key == key && p.Since.Equal(s.data.Since[key]) {
				s.data.Members[p.rowKey()] = plan
				kept = true
			}
		}
		if !kept && plan != planID {
			only := planGroupFile{Groups: s.data.Groups, Members: map[string]string{key: plan}, Disk: s.data.Disk}
			for _, r := range asPlannedTaskStubs(nil, only) {
				p := planPastTask{Key: key, Since: s.data.Since[key], Method: r.Method, Name: r.Name, Detail: r.Detail, State: r.State, Text: r.StateText, Reason: r.Reason, Disk: r.DiskPick}
				s.data.Past = append(s.data.Past, p)
				s.data.Members[p.rowKey()] = plan
			}
		}
	}
	if s.data.Since == nil {
		s.data.Since = map[string]time.Time{}
	}
	// Since tells two runs apart, so it always moves on: Windows' clock can
	// give the same time twice.
	now := time.Now().UTC()
	if last := s.data.Since[key]; !now.After(last) {
		now = last.Add(1)
	}
	s.data.Since[key] = now
}

// Rerun gives the task's run that has just started to the plan whose earlier
// run, rowKey, was opened, in place of that run (rule 524). It reports
// whether that run is still kept.
func (s *planGroupStore) Rerun(rowKey string) (bool, error) {
	if s == nil {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	plan := s.data.Members[rowKey]
	for _, p := range s.data.Past {
		if plan == "" || p.rowKey() != rowKey || p.Since.Equal(s.data.Since[p.Key]) {
			continue
		}
		s.startTaskLocked(p.Key, plan)
		s.data.Members[p.Key] = plan
		delete(s.data.Members, rowKey)
		s.prunePastLocked()
		return true, s.saveLocked()
	}
	return false, nil
}

// prunePastLocked drops runs whose plan is gone and the oldest above the
// limit.
func (s *planGroupStore) prunePastLocked() {
	kept := s.data.Past[:0:0]
	for _, p := range s.data.Past {
		current := p.Since.Equal(s.data.Since[p.Key])
		if s.data.Members[p.rowKey()] != "" || current && s.data.Members[p.Key] != "" {
			kept = append(kept, p)
		}
	}
	for len(kept) > planPastMax {
		delete(s.data.Members, kept[0].rowKey())
		kept = kept[1:]
	}
	s.data.Past = kept
}

// planTaskSame reports whether a run that has only looked so far belongs to the
// plan that has its task: the plan's last run was for the same server.
func planTaskSame(row asRow, groups planGroupFile) bool {
	if groups.Members[row.Key] == "" {
		return false
	}
	for _, p := range groups.Past {
		if p.Key == row.Key && p.Since.Equal(groups.Since[row.Key]) {
			return smSameServer(p.Name, row.Name)
		}
	}
	return true
}

// planTaskRows are the one-off tasks as Jobs lists them: this computer's last
// runs, without one that belongs to an earlier plan, and what each plan kept.
func planTaskRows(tasks []asRow, groups planGroupFile) []asRow {
	out := []asRow{}
	live := map[string]bool{}
	for _, row := range tasks {
		if planTaskEarlier(row, groups) || row.NoResult && !planTaskSame(row, groups) {
			continue
		}
		live[row.Key] = true
		out = append(out, row)
	}
	for _, p := range groups.Past {
		if p.Since.Equal(groups.Since[p.Key]) {
			// The present plan's own last run, once this computer forgot it.
			if !live[p.Key] && groups.Members[p.Key] != "" {
				out = append(out, p.row(p.Key))
			}
			continue
		}
		if groups.Members[p.rowKey()] != "" {
			out = append(out, p.row(p.rowKey()))
		}
	}
	return out
}
