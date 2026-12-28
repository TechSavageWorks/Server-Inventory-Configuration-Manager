package main

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Values are from the primary receiver's transfer meter. Transmission is
// compressed payload and written is the receiver's logical write count.
// Absent is different from a confirmed no-change pass.
type trendBytes struct {
	Read    int64  `json:"read"`
	Sent    int64  `json:"sent"`
	Written *int64 `json:"written,omitempty"`
	Partial bool   `json:"partial,omitempty"`
}

func trendRoundBytes(rec replRoundRecord, disks []replDiskStatus) *trendBytes {
	if len(rec.Disks) == 0 {
		return nil
	}
	n, w := 0, int64(0)
	x := trendBytes{Partial: rec.Status != "ok"}
	for _, d := range disks {
		m := d.Transfer
		if m == nil || m.SampledAt.Before(rec.StartedAt) || m.SampledAt.After(rec.FinishedAt) {
			continue
		}
		if d.Read < 0 || d.Sent < 0 || m.Written < 0 || d.Read > math.MaxInt64-x.Read || d.Sent > math.MaxInt64-x.Sent || m.Written > math.MaxInt64-w {
			return nil
		}
		n++
		x.Read += d.Read
		x.Sent += d.Sent
		w += m.Written
		x.Partial = x.Partial || !m.Complete
	}
	if n == 0 {
		return nil
	}
	x.Partial = x.Partial || n != len(disks)
	x.Written = &w
	return &x
}

type trendPass struct {
	Seq    int         `json:"seq"`
	At     time.Time   `json:"at"`
	Kind   string      `json:"kind"`
	Status string      `json:"status"`
	Bytes  *trendBytes `json:"bytes,omitempty"`
	Drive  string      `json:"drive,omitempty"`
	Copied *int64      `json:"copied,omitempty"`
}

func trendPasses(st replJobStatus) []trendPass {
	var passes []trendPass
	for _, r := range st.RecentRounds {
		if rdyZero(r.FinishedAt) {
			continue
		}
		p := trendPass{Seq: r.Seq, At: r.FinishedAt.UTC(), Kind: r.Kind, Status: r.Status, Bytes: r.Bytes}
		if p.Bytes == nil && r.Status == "ok" && len(r.Disks) > 0 && r.Read >= 0 && r.Sent >= 0 {
			// Older agents measured only read and sent, and only on success.
			p.Bytes = &trendBytes{Read: r.Read, Sent: r.Sent}
		}
		passes = append(passes, p)
	}
	return passes
}

const (
	trendLimit    = 1440
	trendBatch    = 36
	trendInterval = 30 * time.Second
	trendGap      = 90 * time.Second
)

// Keep a separate bounded record. Sampling must not invalidate an editor
// that has a verification record or a cutover confirmation open.
type trendSample struct {
	Estimated bool   `json:"estimated,omitempty"`
	At        int64  `json:"at"`
	State     string `json:"state"`
	Goal      int64  `json:"goal"`
	Point     int64  `json:"point,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Journal   string `json:"journal,omitempty"`
	Pending   *int64 `json:"pending,omitempty"`
	Kind      string `json:"kind,omitempty"`
}

func trendObservation(in rdyInput) (trendSample, []trendPass) {
	now, st, spec := in.Now.UTC(), in.View.Status, in.View.Spec
	goal := spec.RPOMinutes
	if goal <= 0 {
		goal = replDefaultRPO
	}
	s := trendSample{At: now.Unix(), Goal: int64(goal) * 60, State: st.State}
	switch {
	case !in.Reachable || rdyZero(in.Checked) || in.Checked.After(now) || now.Sub(in.Checked) > rdyFreshFor:
		s.State = "offline"
		return s, nil
	case in.TargetProblem != "" || spec.FilesOnly && in.Plan == nil:
		s.State = "unconfirmed"
		return s, nil
	case st.State == replStatePaused || in.Plan != nil && in.Plan.Paused:
		s.State = "paused"
		return s, nil
	case !in.View.FailedOverAt.IsZero() || strings.HasPrefix(st.Message, "Rolled back") || st.RestoringServices || st.Rehearsing || st.State == replStateHeld || st.State == replStateCutDone || st.State == replStateCutover || st.Native != nil || in.Plan != nil && in.Plan.Native != nil:
		s.State = "held"
		return s, nil
	}
	// Use the same paired observation and pass receipts as the job card.
	// A valid boot disk alone never establishes the age of a mixed job.
	r := in.View.Recovery
	if r == nil {
		observed := recoveryForJob(replAgentRow{ID: in.Agent, Live: replAgentLive{Reachable: in.Reachable, Checked: in.Checked}}, in.View, in.Plan, now)
		r = &observed
	}
	if r.Stale || r.ClockError || r.Files && !recoveryHasDrives(in.Plan) {
		s.State = "unconfirmed"
		return s, nil
	}
	point := r.CopyAt
	valid := r.AgeSeconds >= 0 && !rdyZero(point) && !point.After(now)
	s.Estimated = valid && !spec.FilesOnly && !in.View.RecoveryTracking
	scope := []any{replCopyIdentity(spec), spec.Receiver.Thumbprint, spec.Receiver.Address, st.InitialCopyAt}
	if st.Failures > 0 || rdyDiskErrors(st) > 0 {
		s.State = "failed"
	}
	var filePasses []trendPass
	if in.Plan != nil {
		if in.Plan.JobUnavailable || in.Plan.Agent != in.Agent || in.Plan.Job != spec.ID {
			s.State = "unconfirmed"
			return s, nil
		}
		var journal []string
		var pending int64
		complete := vsWatchOn(in.Plan)
		mapped := 0
		for _, p := range in.Plan.Pairs {
			if strings.TrimSpace(p.Dest) == "" {
				continue
			}
			mapped++
			scope = append(scope, vsPassScope(in.Plan, p))
			s.Estimated = s.Estimated || valid && p.Receipt == nil
			if p.State == "failed" || p.Failed > 0 {
				s.State = "failed"
			}
			if !rdyZero(p.LastPass) && !p.LastPass.After(now) && (p.State == "done" || p.State == "failed") {
				pass := trendPass{Kind: "files", Drive: p.Letter, At: p.LastPass.UTC(), Status: "failed"}
				if p.State == "done" && p.LastPass.Equal(p.LastOK) && p.Failed == 0 && !p.StagePending && !p.Resume && !p.Full && !p.SnapMissed && p.Error == "" && len(p.FailedFiles)+len(p.FailedDetails) == 0 && (p.Receipt == nil || p.Receipt.matches(in.Plan, p)) {
					pass.Status = "ok"
					// p.Bytes can be cumulative across incremental journal
					// passes. Only use an explicitly measured per-pass count.
					if p.PassBytes != nil && *p.PassBytes >= 0 {
						b := *p.PassBytes
						pass.Copied = &b
					}
				}
				filePasses = append(filePasses, pass)
			}
			w := p.WatchStatus
			// Journal counters are estimates of pending file payload. A reset,
			// partial listing or stale poll cannot establish a zero backlog.
			if p.Journal.ID == "" || p.Journal.Next <= 0 || p.State != "done" || !p.LastPass.Equal(p.LastOK) || p.Failed != 0 || w == nil ||
				(w.Mode != "pending" && w.Mode != "idle") || w.Pending < 0 || !w.BytesKnown || w.PendingBytes < 0 ||
				w.CheckedAt.Before(p.LastOK) || w.CheckedAt.After(now) || now.Sub(w.CheckedAt) > trendGap || w.PendingBytes > math.MaxInt64-pending {
				complete = false
				continue
			}
			journal = append(journal, p.Letter, p.Journal.ID, p.Journal.Scope)
			pending += w.PendingBytes
		}
		if mapped == 0 && spec.FilesOnly {
			valid = false
		}
		if mapped > 0 {
			s.Kind = "files"
			if complete && valid && r.PendingBytes != nil && *r.PendingBytes == pending {
				s.Pending = &pending
				s.Journal = vrHash(journal)[:16]
			}
		}
	}
	if s.Kind == "" && !spec.FilesOnly {
		// The source knows the selected disk work after opening the snapshot.
		// Idle is not proof of zero pending writes to a live source.
		s.Kind = "disk"
		if st.State == replStateSyncing && len(st.Disks) > 0 && len(st.Disks) == len(spec.Disks) {
			count := int64(0)
			ok := true
			for _, d := range st.Disks {
				m := d.Transfer
				if m == nil || m.SampledAt.Before(st.LastStart) || m.SampledAt.After(now) || now.Sub(m.SampledAt) > trendGap || m.Planned < 0 || m.Confirmed < 0 || m.Confirmed > m.Planned || m.Planned-m.Confirmed > math.MaxInt64-count {
					ok = false
					break
				}
				count += m.Planned - m.Confirmed
			}
			if ok {
				s.Pending = &count
				s.Journal = vrHash(st.LastStart)[:16]
			}
		}
	}
	s.Scope = vrHash(append(scope, s.Estimated))[:16]
	if valid {
		s.Point = point.Unix()
	}
	return s, filePasses
}

type trendLog struct {
	Agent   string        `json:"agent"`
	Job     string        `json:"job"`
	Samples []trendSample `json:"samples"`
	Passes  []trendPass   `json:"passes,omitempty"`
}

type trendPoint struct {
	Estimated bool   `json:"estimated,omitempty"`
	At        int64  `json:"at"`
	State     string `json:"state"`
	Goal      int64  `json:"goal"`
	Age       *int64 `json:"age,omitempty"`
	Pending   *int64 `json:"pending,omitempty"`
	Delta     *int64 `json:"delta,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Gap       bool   `json:"gap,omitempty"`
}

// Return range totals with the same observation snapshot as the chart.
// A range can begin inside an interval. Clip only after testing the
// original gap so that zooming never turns missing time into measured time.
type trendPeriod struct {
	Minutes  int   `json:"minutes,omitempty"`
	Since    int64 `json:"since,omitempty"`
	Observed int64 `json:"observed"`
	Over     int64 `json:"over"`
	Unknown  int64 `json:"unknown"`
}

func (p *trendPeriod) add(prev, s trendSample, known bool) {
	if s.At <= p.Since {
		return
	}
	start := prev.At
	if start < p.Since {
		start = p.Since
	}
	dt := s.At - start
	if !known {
		p.Unknown += dt
		return
	}
	// A newer complete copy can only improve age. The previous point
	// bounds time proven within goal, the newer one time proven late.
	late := func(point int64) int64 {
		t := s.At - point - s.Goal
		if t < 0 {
			return 0
		}
		if t > dt {
			return dt
		}
		return t
	}
	possible, certain := late(prev.Point), late(s.Point)
	p.Observed += dt - possible + certain
	p.Over += certain
	p.Unknown += possible - certain
}

type trendSummary struct {
	trendPeriod
	Periods []trendPeriod `json:"periods,omitempty"`
	Samples []trendPoint  `json:"samples"`
	Passes  []trendPass   `json:"passes"`
	Access  trendAccess   `json:"access"`
	Problem string        `json:"problem,omitempty"`
}

func trendBuild(log trendLog) trendSummary {
	out := trendSummary{Passes: log.Passes}
	if n := len(log.Samples); n > 0 {
		first, end := log.Samples[0].At, log.Samples[n-1].At
		if len(log.Passes) > 0 && log.Passes[0].At.Unix() < first {
			first = log.Passes[0].At.Unix()
		}
		for _, minutes := range []int{15, 60, 360} {
			since := end - int64(minutes*60)
			if since > first {
				out.Periods = append(out.Periods, trendPeriod{Since: since, Minutes: minutes})
			}
		}
	}
	var prev trendSample
	for _, s := range log.Samples {
		if s.At <= prev.At {
			continue
		}
		row := trendPoint{Estimated: s.Estimated, At: s.At, State: s.State, Goal: s.Goal, Pending: s.Pending, Kind: s.Kind}
		if s.Point > 0 && s.Point <= s.At {
			age := s.At - s.Point
			row.Age = &age
		}
		if prev.At > 0 {
			dt := s.At - prev.At
			continuous := dt <= int64(trendGap/time.Second) && prev.Scope != "" && s.Scope == prev.Scope && (s.Point == 0 || s.Point >= prev.Point)
			row.Gap = !continuous
			if continuous && s.Pending != nil && prev.Pending != nil && s.Kind == prev.Kind && s.Journal != "" && s.Journal == prev.Journal {
				delta := *s.Pending - *prev.Pending
				row.Delta = &delta
			}
			known := continuous && row.Age != nil && prev.Point > 0 && prev.Point <= prev.At && s.Goal > 0 && s.Goal == prev.Goal
			out.trendPeriod.add(prev, s, known)
			for i := range out.Periods {
				out.Periods[i].add(prev, s, known)
			}
		}
		out.Samples = append(out.Samples, row)
		prev = s
	}
	return out
}

func trendDue(prev, s trendSample) bool {
	if prev.State == "recording unavailable" && s.At-prev.At < int64(trendInterval/time.Second) {
		return false
	}
	return prev.At == 0 || s.At > prev.At && (s.At-prev.At >= int64(trendInterval/time.Second) ||
		s.State != prev.State || s.Point != prev.Point || s.Journal != prev.Journal || s.Scope != prev.Scope || s.Goal != prev.Goal)
}

func (l *trendLog) add(s trendSample, files []trendPass, st replJobStatus) {
	if n := len(l.Samples); n > 0 && s.At <= l.Samples[n-1].At {
		return
	}
	l.merge([]trendSample{s}, append(files, trendPasses(st)...))
}

// A restart between the two atomic writes may leave the same window
// in both files. Replaying that window cannot duplicate a reading or pass.
func (l *trendLog) merge(samples []trendSample, passes []trendPass) {
	for _, s := range samples {
		if n := len(l.Samples); n == 0 || s.At > l.Samples[n-1].At {
			l.Samples = append(l.Samples, s)
		}
	}
	if len(l.Samples) == 0 {
		return
	}
	through := l.Samples[len(l.Samples)-1].At
	if n := len(l.Samples); n > trendLimit {
		l.Samples = l.Samples[n-trendLimit:]
	}
	// Backfill the bounded agent round log when a console reconnects.
	// File payloads come from the separate per-drive pass, never the empty
	// control rounds that a files-only agent runs to maintain the schedule.
	type key struct {
		Kind, Drive string
		Seq         int
		At          int64
	}
	seen := map[key]bool{}
	id := func(p trendPass) key { return key{p.Kind, p.Drive, p.Seq, p.At.UnixNano()} }
	for _, p := range l.Passes {
		seen[id(p)] = true
	}
	for _, p := range passes {
		if p.At.Unix() > through || seen[id(p)] {
			continue
		}
		seen[id(p)] = true
		l.Passes = append(l.Passes, p)
	}
	sort.SliceStable(l.Passes, func(i, j int) bool { return l.Passes[i].At.Before(l.Passes[j].At) })
	if n := len(l.Passes); n > 100 {
		l.Passes = l.Passes[n-100:]
	}
}

// Keep the measurements outside readiness.json. A damaged observation
// history must neither stop scheduled copies nor overwrite the evidence.
var trendMu sync.Mutex

func (s *rdyStore) trendPath(agent, job string) string {
	return filepath.Join(filepath.Dir(s.path), "RecoveryTrends", vrHash([]string{agent, job})+".json")
}

// Only the short recent window changes on each poll. Fold it into the
// bounded history every 36 readings. Never rewrite the whole history on
// the console poll for every healthy job.
func (s *rdyStore) trendPart(agent, job, suffix string) (trendLog, error) {
	var l trendLog
	if agent == "" || job == "" || s.path == "" {
		return l, errors.New("the job identity is missing")
	}
	path := s.trendPath(agent, job) + suffix
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return trendLog{Agent: agent, Job: job}, nil
	}
	if err != nil {
		return l, err
	}
	defer f.Close()
	const max = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return l, err
	}
	if len(raw) > max || json.Unmarshal(raw, &l) != nil || l.Agent != agent || l.Job != job || len(l.Samples) > trendLimit || len(l.Passes) > 100 {
		return trendLog{}, errors.New("the recovery readings are unavailable")
	}
	var previous int64
	for _, p := range l.Samples {
		if p.At <= previous {
			return trendLog{}, errors.New("the saved recovery times are out of order")
		}
		previous = p.At
	}
	return l, nil
}

func (s *rdyStore) trendLoad(agent, job string) (trendLog, error) {
	recent, err := s.trendPart(agent, job, "")
	if err != nil {
		return trendLog{}, err
	}
	return s.trendHistory(recent)
}

func (s *rdyStore) trendHistory(recent trendLog) (trendLog, error) {
	l, err := s.trendPart(recent.Agent, recent.Job, ".history")
	if err != nil {
		return trendLog{}, err
	}
	l.merge(recent.Samples, recent.Passes)
	return l, nil
}

func trendSave(path string, l trendLog) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return replWriteFileAtomic(path, b)
}

func (s *rdyStore) trendWrite(in rdyInput, p trendSample, files []trendPass) error {
	trendMu.Lock()
	defer trendMu.Unlock()
	agent, id := in.Agent, in.View.Spec.ID
	l, err := s.trendPart(agent, id, "")
	if err != nil {
		return err
	}
	path := s.trendPath(agent, id)
	n := len(l.Samples)
	if n != 0 && !trendDue(l.Samples[n-1], p) {
		return nil
	}
	if n == 0 || n >= trendBatch {
		older, err := s.trendHistory(l)
		if err != nil {
			return err
		}
		if k := len(older.Samples); k > 0 && !trendDue(older.Samples[k-1], p) {
			return nil
		}
		if n > 0 {
			if err = trendSave(path+".history", older); err != nil {
				return err
			}
			l = trendLog{Agent: agent, Job: id}
		}
	}
	st := in.View.Status
	if in.View.Spec.FilesOnly {
		st.RecentRounds = nil
	}
	l.add(p, files, st)
	return trendSave(path, l)
}

func (s *rdyStore) trendRead(in rdyInput) trendSummary {
	trendMu.Lock()
	l, err := s.trendLoad(in.Agent, in.View.Spec.ID)
	trendMu.Unlock()
	if err != nil {
		return trendSummary{Problem: "Saved recovery readings could not be read. The record was left in place."}
	}
	p, files := trendObservation(in)
	st := in.View.Status
	if in.View.Spec.FilesOnly {
		st.RecentRounds = nil
	}
	l.add(p, files, st)
	return trendBuild(l)
}

// The first successful observation for all selected owner workflows is
// an upper bound on when access returned. A server boot, rehearsal, HTTP
// probe, or service start is not an application owner's confirmation.
type trendAccess struct {
	Goal      int       `json:"goal"`
	Confirmed time.Time `json:"confirmed"`
	Started   time.Time `json:"started"`
	Seconds   *int64    `json:"seconds,omitempty"`
	Detail    string    `json:"detail"`
}

func trendAccessResult(v vrRecord, rev string, cut, now time.Time, run *mhCutoverRun) trendAccess {
	a := trendAccess{Goal: v.RTO, Detail: "A moved-server workflow needs confirmation by its application owner."}
	if rdyZero(cut) || cut.After(now) || rev == "" {
		return a
	}
	wanted := map[vrApp]bool{}
	for _, c := range v.Apps {
		if c.Kind == "workflow" {
			wanted[c] = false
		}
	}
	if len(wanted) == 0 {
		return a
	}
	results := append([]vrAppResult(nil), v.AppResults...)
	sort.SliceStable(results, func(i, j int) bool { return results[i].At.Before(results[j].At) })
	for _, r := range results {
		if _, ok := wanted[r.Check]; !ok || r.Phase != "moved" || r.Revision != rev || !r.Cutover.Equal(cut) || r.At.Before(cut) || r.At.After(now) || strings.TrimSpace(r.Owner) == "" || r.Origin != "Application owner" || strings.TrimSpace(r.Endpoint) == "" {
			continue
		}
		wanted[r.Check] = r.Status == rdyPass
		all := true
		for _, ok := range wanted {
			all = all && ok
		}
		if all {
			a.Confirmed = r.At
			break
		}
	}
	if rdyZero(a.Confirmed) {
		return a
	}
	a.Detail = "The owner confirmed access. The matching production interruption time is unavailable."
	if run == nil || run.Status != "done" || rdyZero(run.StartedAt) || run.StartedAt.After(cut) || run.FinishedAt.Before(cut) || run.FinishedAt.After(a.Confirmed) {
		return a
	}
	// A live file move can finish the agent's final copy before it
	// shuts down the old server. Both times must belong to this run.
	start := coPhase(run, mhPhaseTurnOffSource)
	if start == nil || start.Status != "done" || rdyZero(start.StartedAt) || start.StartedAt.Before(run.StartedAt) || start.StartedAt.After(run.FinishedAt) || !rdyZero(start.FinishedAt) && (start.FinishedAt.Before(start.StartedAt) || start.FinishedAt.After(run.FinishedAt)) {
		return a
	}
	a.Started = start.StartedAt
	elapsed := a.Confirmed.Sub(a.Started)
	seconds := int64((elapsed + time.Second - 1) / time.Second)
	a.Seconds = &seconds
	a.Detail = "Time from source shutdown starting to the first confirmation of all selected workflows. Access may have returned earlier."
	return a
}
