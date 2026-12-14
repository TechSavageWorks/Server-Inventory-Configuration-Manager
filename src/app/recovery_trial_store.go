package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The history is separate from exceptions and approvals. No path here
// can authorize a cutover. A saved trial is always a historical result.
type trialHistory struct {
	Agent    string        `json:"agent"`
	Job      string        `json:"job"`
	Sequence uint64        `json:"sequence"`
	Pending  *trialRun     `json:"pending,omitempty"`
	Results  []trialResult `json:"results,omitempty"`
}

type trialFile struct {
	History  trialHistory `json:"history"`
	Checksum string       `json:"checksum"`
}

type trialRequest struct {
	Agent    string            `json:"agent"`
	Job      string            `json:"job"`
	Target   string            `json:"target"`
	Action   string            `json:"action"`
	Method   string            `json:"method"`
	ID       string            `json:"id"`
	Sequence uint64            `json:"sequence"`
	Values   map[string]string `json:"values"`
	Digest   string            `json:"digest"`
}

type trialView struct {
	OK      bool         `json:"ok"`
	History trialHistory `json:"history"`
	Fields  []trialField `json:"fields,omitempty"`
	Preview *trialResult `json:"preview,omitempty"`
}

var errTrialChanged = errors.New("the recovery test changed in another window. Reopen its history before continuing")

func (s *rdyStore) trialPath(agent, job string) string {
	return filepath.Join(filepath.Dir(s.path), "RecoveryTrials", nativeHash([]string{agent, job})+".json")
}

// Caller holds s.mu. Never silently replace an unreadable history.
func (s *rdyStore) trialLoad(agent, job string) (trialHistory, error) {
	h := trialHistory{Agent: agent, Job: job}
	if s.path == "" || !trialText(agent) || !trialText(job) {
		return h, errors.New("choose a saved job and its source")
	}
	raw, err := os.ReadFile(s.trialPath(agent, job))
	if os.IsNotExist(err) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	var saved trialFile
	if json.Unmarshal(raw, &saved) != nil || saved.History.Agent != agent || saved.History.Job != job ||
		saved.History.Sequence == 0 || saved.Checksum == "" || nativeHash(saved.History) != saved.Checksum {
		return h, errors.New("the recovery history is damaged or belongs to another job. Preserve it and review the original reports")
	}
	return saved.History, nil
}

func (s *rdyStore) trials(agent, job string) (trialHistory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trialLoad(agent, job)
}

// The signed-in operator can have more than one window. Recheck after any
// network wait, and persist the entire transition or leave it pending.
func (s *rdyStore) trialSave(h trialHistory) (trialHistory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.trialLoad(h.Agent, h.Job)
	if err != nil {
		return current, err
	}
	if current.Sequence != h.Sequence {
		return current, errTrialChanged
	}
	h.Sequence++
	raw, err := json.Marshal(trialFile{h, nativeHash(h)})
	if err != nil {
		return current, err
	}
	path := s.trialPath(h.Agent, h.Job)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return current, err
	}
	if err = replWriteFileAtomic(path, raw); err != nil {
		return current, err
	}
	return h, nil
}

func trialHistoryView(h trialHistory) trialView {
	v := trialView{OK: true, History: h}
	if h.Pending != nil {
		v.Fields = trialFields(h.Pending.Method)
	}
	// Keep every record on disk. The dialog lists the 20 most recent.
	if len(h.Results) > 20 {
		v.History.Results = h.Results[len(h.Results)-20:]
	}
	return v
}

func (s *rdyStore) trialAction(ctx context.Context, q trialRequest, c trialReader) (trialView, error) {
	var zero trialView
	h, err := s.trials(q.Agent, q.Job)
	if err != nil {
		return zero, err
	}
	if q.Action == "history" {
		return trialHistoryView(h), nil
	}
	if q.Sequence != h.Sequence {
		return zero, errTrialChanged
	}
	r := nativeRequest{Agent: q.Agent, Job: q.Job, Target: q.Target}
	switch q.Action {
	case "begin":
		if h.Pending != nil || !trialKind(q.Method) {
			return zero, errors.New("finish the open test before recording a new starting state")
		}
		run, opening, err := c.observe(ctx, r, q.Method, nil)
		if err != nil {
			return zero, err
		}
		run.ID, err = nativeID()
		if err != nil {
			return zero, err
		}
		run.Started, run.Opening = c.now().UTC(), opening
		h.Pending = &run
	case "preview", "finish", "end":
		run := h.Pending
		if run == nil || run.ID == "" || q.ID != run.ID {
			return zero, errTrialChanged
		}
		var result trialResult
		if q.Action == "end" {
			// Offline exit preserves an incomplete outcome and every native
			// hold. It cannot be used to count a test as successful.
			result = trialResult{Run: *run, Owner: strings.TrimSpace(q.Values["owner"]), Reference: strings.TrimSpace(q.Values["reference"]),
				Outcome: "incomplete", Closing: "Closed without final checks. No application recovery result was established."}
			if !trialText(result.Owner) || !trialText(result.Reference) {
				return zero, errors.New("enter the owner and report or ticket ID for the incomplete test")
			}
		} else {
			if q.Target != run.Target {
				return zero, errors.New("select the original paired destination")
			}
			result, err = trialCompare(*run, q.Values)
			if err != nil {
				return zero, err
			}
			if q.Action == "preview" {
				v := trialHistoryView(h)
				v.Preview = &result
				return v, nil
			}
			if q.Digest == "" || q.Digest != result.Digest {
				return zero, errors.New("review the updated comparison before saving")
			}
			_, result.Closing, err = c.observe(ctx, r, run.Method, run)
			if err != nil {
				return zero, err
			}
		}
		result.Finished = c.now().UTC()
		if result.Finished.Before(run.Started) {
			return zero, errors.New("check the console clock before closing the test")
		}
		h.Pending = nil
		h.Results = append(h.Results, result)
	default:
		return zero, errors.New("choose a recovery test action")
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	h, err = s.trialSave(h)
	if err != nil {
		return zero, err
	}
	return trialHistoryView(h), nil
}

func trialClock() time.Time { return time.Now().UTC() }
