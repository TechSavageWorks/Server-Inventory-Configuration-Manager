package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	rmMonitorHold = "review"
	rmNoticeLimit = 12
)

// Read-only projection sent with the console monitor. The receiver and the
// source refer to the same generation even when two consoles use different
// local IDs for the same source certificate.
type rmBackgroundView struct {
	Available    bool             `json:"available"`
	Owned        bool             `json:"owned"`
	SourceStop   bool             `json:"sourceStop,omitempty"`
	Reason       string           `json:"reason,omitempty"`
	Expected     string           `json:"expected,omitempty"`
	Revision     string           `json:"revision,omitempty"`
	PlanRevision string           `json:"planRevision,omitempty"`
	Record       *rmServiceRecord `json:"record,omitempty"`
}

type rmServiceChange struct {
	Action       string     `json:"action"`
	Agent        string     `json:"agent"`
	Source       string     `json:"source"`
	Target       string     `json:"target"`
	Job          string     `json:"job"`
	Enable       bool       `json:"-"`
	Expected     string     `json:"expected"`
	Revision     string     `json:"revision"`
	PlanRevision string     `json:"planRevision"`
	Settings     rmSettings `json:"settings"`
}

// The durable record is also the operator's incident history. No agent key,
// user credentials, receiver code, file paths or raw network errors belong here.
type rmNotice struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
}
type rmServiceRecord struct {
	Disks         []string      `json:"disks,omitempty"`
	Owner         rmOwner       `json:"owner"`
	Expected      string        `json:"expected,omitempty"`
	Pending       bool          `json:"pending,omitempty"`
	Serial        uint64        `json:"serial"`
	Settings      rmSettings    `json:"settings"`
	PlanRevision  string        `json:"planRevision"`
	DriveRevision string        `json:"driveRevision,omitempty"`
	Status        rmStatus      `json:"status"`
	Recovery      *replRecovery `json:"recovery,omitempty"`
	Hold          string        `json:"hold,omitempty"`
	Outage        bool          `json:"outage,omitempty"`
	Overdue       bool          `json:"overdue,omitempty"`
	History       []rmNotice    `json:"history,omitempty"`
}

func (r rmServiceRecord) key() string    { return rmKey(r.Owner.Source, r.Owner.Job) }
func (r rmServiceRecord) watching() bool { return r.Owner.Active || r.Pending }

func (r *rmServiceRecord) notice(now time.Time, kind, detail string) {
	id := fmt.Sprintf("%s-%d-%s", r.Owner.ID, r.Serial+1, kind)
	r.Status.Decision = id
	n := rmNotice{ID: id, At: now.UTC(), Kind: kind, Text: detail}
	// Views can still refer to the previous record. Treat its slice as immutable.
	if len(r.History) >= rmNoticeLimit {
		r.History = r.History[len(r.History)-rmNoticeLimit+1:]
	}
	r.History = append(append([]rmNotice(nil), r.History...), n)
}

type rmServiceFile struct {
	Version int                        `json:"version"`
	Records map[string]rmServiceRecord `json:"records"`
}

type rmJournal struct {
	mu         sync.Mutex
	path       string
	records    map[string]rmServiceRecord
	loadError  error
	writeError bool
	notify     func(rmServiceRecord, rmNotice)
}

func openRMJournal(dir string, notify func(rmServiceRecord, rmNotice)) *rmJournal {
	j := &rmJournal{path: filepath.Join(dir, "service-monitors.json"), records: map[string]rmServiceRecord{}, notify: notify}
	data, err := os.ReadFile(j.path)
	if os.IsNotExist(err) {
		return j
	}
	var saved rmServiceFile
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Version != rmProtocol || saved.Records == nil {
		j.loadError = errors.New("the Target Service monitor history could not be read, check service-monitors.json")
		return j
	}
	for key, r := range saved.Records {
		normalized, err := rmAlertSettings(r.Settings)
		if err != nil || normalized != r.Settings || r.Settings.Job != r.Owner.Job || !r.Owner.valid() || key != r.key() || r.Serial == 0 || len(r.History) > rmNoticeLimit || r.Status.Auto {
			j.loadError = errors.New("the Target Service monitor history has an invalid record, review it before resuming")
			return j
		}
	}
	j.records = saved.Records
	return j
}

func rmAlertSettings(s rmSettings) (rmSettings, error) {
	if s.Mode != rmModeAlert {
		return rmSettings{}, errors.New("background monitoring supports alerts only")
	}
	return rmCheckSettings(rmSettings{Agent: s.Agent, Job: s.Job, Mode: rmModeAlert, Beat: s.Beat, Missed: s.Missed, Witness: s.Witness, Updated: s.Updated})
}

func (j *rmJournal) snapshot() ([]rmServiceRecord, string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.loadError != nil {
		return nil, j.loadError.Error()
	}
	out := make([]rmServiceRecord, 0, len(j.records))
	for _, r := range j.records {
		out = append(out, r)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].key() < out[k].key() })
	if j.writeError {
		return out, "The Target Service could not save the last check. Check its data folder."
	}
	return out, ""
}

func (j *rmJournal) get(source, job string) rmServiceRecord {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.records[rmKey(source, job)]
}

var errRMChanged = errors.New("the monitor changed, refresh it before trying again")

// Compare-and-swap each result against its starting serial. A slow heartbeat
// cannot undo a stop or publish an incident for a superseded generation.
// The history is committed before the optional Windows notification.
func (j *rmJournal) commit(next rmServiceRecord) error {
	j.mu.Lock()
	if j.loadError != nil {
		j.mu.Unlock()
		return j.loadError
	}
	key := next.key()
	prev, exists := j.records[key]
	if prev.Serial != next.Serial {
		j.mu.Unlock()
		return errRMChanged
	}
	next.Serial++
	j.records[key] = next
	raw, err := json.Marshal(rmServiceFile{Version: rmProtocol, Records: j.records})
	if err == nil {
		err = rmSaveFile(j.path, raw)
	}
	j.writeError = err != nil
	if err != nil {
		if exists {
			j.records[key] = prev
		} else {
			delete(j.records, key)
		}
		j.mu.Unlock()
		return errors.New("the Target Service could not persist the monitor record")
	}
	j.mu.Unlock()
	if j.notify != nil && next.Status.Decision != "" && prev.Status.Decision != next.Status.Decision {
		prefix := fmt.Sprintf("%s-%d-", next.Owner.ID, next.Serial)
		for _, n := range next.History {
			if strings.HasPrefix(n.ID, prefix) {
				j.notify(next, n)
			}
		}
	}
	return nil
}

// Flush the new contents before replacing the previous monitor state.
// A leftover temporary file is never interpreted as a committed decision.
func rmSaveFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".monitor-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (r rmServiceRecord) due(now time.Time) bool {
	return r.watching() && (r.Status.LastCheck.IsZero() || now.Before(r.Status.LastCheck) || now.Sub(r.Status.LastCheck) >= time.Duration(r.Settings.Beat)*time.Second)
}

// A different receiver can inherit an explicitly released source job.
// This also covers a return to a previously used, now inactive receiver.
// The source records an explicit stop even if the previous receiver is lost.
// A replacement with no journal can enroll only against that exact release.
func rmReleasedAfter(o *rmOwner, prev rmServiceRecord, source, job string) bool {
	return o != nil && !o.Active && o.valid() && o.Source == source && o.Job == job &&
		(prev.Owner.Generation < o.Generation || prev.Pending && prev.Owner.Generation == o.Generation && prev.Owner.ID != o.ID)
}

func rmDriveRevision(p *vsPlan) string {
	if p == nil {
		return ""
	}
	return rmPlanRevision(replJobView{}, p)
}

// Build a write-ahead record. An existing generation must be explicitly
// acknowledged on both ends, even when the previous owner was turned off.
func rmPrepareChange(prev rmServiceRecord, req rmServiceChange, v replJobView, plan *vsPlan, now time.Time) (rmServiceRecord, error) {
	current := v.Status.Monitor
	moved := req.Enable && !prev.watching() && rmReleasedAfter(current, prev, req.Source, req.Job)
	if prev.Pending || req.Expected != rmOwnerID(current) || !moved && (req.Expected != prev.Owner.ID || current != nil && *current != prev.Owner) {
		return prev, errRMChanged
	}
	if v.MonitorVersion != rmProtocol || !rmValidPin(req.Source) || !rmValidPin(req.Target) || req.Job != v.Spec.ID || req.Agent == "" || req.Target != vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint) {
		return prev, errors.New("update and refresh the paired source and receiver for this job")
	}
	if req.Enable {
		if why := rmTransitionBlock(v); why != "" {
			return prev, errors.New(why)
		}
		if v.Spec.FilesOnly && !recoveryHasDrives(plan) || plan != nil && (plan.Agent != req.Agent || plan.Job != req.Job || plan.Native != nil || plan.JobUnavailable) {
			return prev, errors.New("the service cannot confirm the saved drive plan for this job")
		}
		if req.Revision != rmSourceRevision(v.Spec) || req.PlanRevision != rmPlanRevision(v, plan) {
			return prev, errors.New("the copy plan changed, refresh the job before starting background alerts")
		}
	} else if !prev.Owner.Active || prev.Owner.Source != req.Source || prev.Owner.Target != req.Target {
		return prev, errors.New("this service does not monitor that job")
	}
	settings := req.Settings
	if !req.Enable {
		settings = prev.Settings
	}
	settings.Agent, settings.Job, settings.Updated = req.Agent, req.Job, now.UTC()
	s, err := rmAlertSettings(settings)
	if err != nil {
		return prev, err
	}
	o := rmOwner{Source: req.Source, Target: req.Target, Job: req.Job, ID: replNewID(), Generation: prev.Owner.Generation + 1, Revision: rmSourceRevision(v.Spec), Active: req.Enable}
	if moved {
		o.Generation = current.Generation + 1
	}
	if !o.valid() {
		return prev, errRMChanged
	}
	r := rmServiceRecord{Owner: o, Expected: req.Expected, Pending: true, Settings: s, PlanRevision: rmPlanRevision(v, plan), Serial: prev.Serial, History: prev.History}
	r.DriveRevision = rmDriveRevision(plan)
	for _, d := range v.Spec.Disks {
		r.Disks = append(r.Disks, rmTransferID(d.Target))
	}
	r.Status = rmStatus{Agent: s.Agent, Job: s.Job, State: rmMonitorHold, Detail: "Waiting for the source to confirm the monitor change."}
	return r, nil
}

func rmTransferID(target string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(target))))
}

// The service has no action runner. The same heartbeat rules as the
// interactive app feed only the incident journal, even with a witness.
// Count actual observations, never beats inferred from time spent offline.
func (r rmServiceRecord) observe(beat rmBeat, sample *replRecovery, hold string, now time.Time) rmServiceRecord {
	if !r.watching() {
		return r
	}
	old := r.Status
	if old.LastCheck.After(now) {
		hold = "The service clock moved backwards. Check both clocks."
	}
	if sample != nil {
		copy := *sample
		r.Recovery = &copy
	} else if r.Recovery != nil {
		last := *r.Recovery
		last.Stale, last.VerifiedCurrent, last.Rate, last.QueueBytes = true, false, nil, nil
		last.PendingPaths, last.PendingBytes = nil, nil
		if !last.ClockError {
			last.AgeSeconds, last.VerifiedAgeSeconds = recoveryAge(now, last.CopyAt), recoveryAge(now, last.VerifiedAt)
			last.Overdue = last.AgeSeconds > int64(last.LimitMinutes)*60
		}
		last.Hold = "Last known copy only. Refresh the source and target."
		last.Summary = last.describe()
		r.Recovery = &last
	}
	if hold != "" || r.Pending {
		if hold == "" {
			hold = "Waiting for the source to confirm the monitor change."
		}
		r.Status.State, r.Status.LastCheck, r.Status.Detail, r.Status.Missed = rmMonitorHold, now, hold, 0
		if r.Hold != hold {
			r.notice(now, "review", hold)
		}
		r.Hold = hold
		return r
	}
	r.Hold = ""
	r.Settings.Mode = rmModeAlert
	// Do not pass a job or any failover capability to the decision function.
	r.Status, _ = rmStep(old, r.Settings, replJobView{}, beat, now)
	switch r.Status.State {
	case rmDown:
		if !r.Outage {
			r.notice(now, "unreachable", r.Status.Detail+" Check both servers. No takeover was started.")
			r.Outage = true
		}
	case rmAgentOnly, rmCutOff:
		if old.State != r.Status.State {
			r.notice(now, r.Status.State, r.Status.Detail)
		}
	case rmWatching:
		if beat.Answered && (r.Outage || old.State == rmAgentOnly || old.State == rmCutOff || old.State == rmMonitorHold) {
			r.notice(now, "restored", "The paired agent is reporting again.")
			r.Outage = false
		}
	}
	if x := r.Recovery; x != nil && x.AgeSeconds >= 0 && !x.ClockError {
		if x.Overdue && !r.Overdue {
			r.notice(now, "overdue", x.Summary)
		}
		if !x.Overdue && r.Overdue && !x.Stale {
			r.notice(now, "current", "The copy is within the configured age limit again.")
		}
		if !x.Stale || x.Overdue {
			r.Overdue = x.Overdue
		}
	}
	return r
}
