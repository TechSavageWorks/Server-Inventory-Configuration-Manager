package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Services a person stopped before the cutover (AGENTS.md rule 291,
// 2026-12-16 incident 5). The source agent remembers, for every service a
// job stops at cutover, the startup type it had the last time it was seen
// running (service-starts.json in the agent folder, kept by the services
// list, the five-minute watch and the cutover itself). When the cutover
// starts, a listed service that is already stopped is recorded in the job's
// recovery record (Prestopped), so every recovery path (a failed or
// cancelled cutover, the agent restarting mid-cutover, a failed final drive
// copy, Roll back) starts it again; and a listed service whose startup type
// was changed by hand (Automatic to Disabled, say) is set back to its usual
// type before anything stops, so the copy the moved server starts from has
// it and Windows starts it there, and a rollback can start it on the old
// server. Nothing is started on the source at cutover start.

const (
	cutSvcFile  = "service-starts.json"
	cutSvcEvery = 5 * time.Minute
)

// cutSvcSeen is what the agent last knew about one listed service.
type cutSvcSeen struct {
	Name  string    `json:"name"`
	Start string    `json:"start"` // startup type while it ran
	Seen  time.Time `json:"seen"`
}

type cutSvcStore struct {
	Jobs map[string]map[string]cutSvcSeen `json:"jobs"`
}

var cutSvcMu sync.Mutex

func cutSvcLoad(dir string) cutSvcStore {
	var s cutSvcStore
	if raw, err := os.ReadFile(filepath.Join(dir, cutSvcFile)); err == nil {
		_ = json.Unmarshal(raw, &s)
	}
	if s.Jobs == nil {
		s.Jobs = map[string]map[string]cutSvcSeen{}
	}
	return s
}

func cutSvcSave(dir string, s cutSvcStore) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, cutSvcFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// cutSvcKey matches service names the way the platform does: Windows
// service names ignore case, systemd units may drop ".service".
func cutSvcKey(name string, linux bool) string {
	name = strings.TrimSpace(name)
	if linux {
		return strings.TrimSuffix(name, ".service")
	}
	return strings.ToLower(name)
}

// cutSvcIndex finds rows by name and alias.
func cutSvcIndex(rows []replServiceInfo, linux bool) map[string]*replServiceInfo {
	out := map[string]*replServiceInfo{}
	for i := range rows {
		out[cutSvcKey(rows[i].Name, linux)] = &rows[i]
		for _, alias := range rows[i].Aliases {
			out[cutSvcKey(alias, linux)] = &rows[i]
		}
	}
	return out
}

// cutSvcUsable is a startup type worth putting back: one that lets the
// service run.
func cutSvcUsable(start string) bool {
	switch start {
	case "Automatic", "Automatic (delayed)", "Manual":
		return true
	}
	return false
}

// cutSvcObserve records the startup type of every listed service that runs
// now. It reports whether anything changed.
func cutSvcObserve(s *cutSvcStore, jobs map[string][]string, rows []replServiceInfo, linux bool, now time.Time) bool {
	index := cutSvcIndex(rows, linux)
	changed := false
	for job, names := range jobs {
		for _, n := range names {
			row := index[cutSvcKey(n, linux)]
			if row == nil || row.State != "Running" || !cutSvcUsable(row.StartType) {
				continue
			}
			seen := s.Jobs[job]
			if seen == nil {
				seen = map[string]cutSvcSeen{}
				s.Jobs[job] = seen
			}
			key := cutSvcKey(row.Name, linux)
			old, had := seen[key]
			// Write the file only when the type changes or the last sighting
			// is an hour old, not on every read.
			if !had || old.Start != row.StartType || now.Sub(old.Seen) > time.Hour {
				seen[key] = cutSvcSeen{Name: row.Name, Start: row.StartType, Seen: now.UTC()}
				changed = true
			}
		}
	}
	return changed
}

// cutSvcUsual is the startup type a listed service should have: the one it
// had when last seen running. Without a sighting a Disabled service gets
// Automatic back, because the job editor only lets a running service that
// is not Disabled be chosen; any other type is left as it is.
func cutSvcUsual(seen map[string]cutSvcSeen, row replServiceInfo, linux bool) string {
	if s, ok := seen[cutSvcKey(row.Name, linux)]; ok && cutSvcUsable(s.Start) {
		return s.Start
	}
	if row.StartType == "Disabled" {
		return "Automatic"
	}
	return row.StartType
}

// cutSvcChange is one listed service that is not as the job last saw it.
type cutSvcChange struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	StartType string `json:"startType,omitempty"`
	Usual     string `json:"usual,omitempty"`
}

// cutSvcChanges lists the job's services that someone stopped or whose
// startup type someone changed: Prestopped are not running, a non-empty
// Usual differs from StartType.
func cutSvcChanges(seen map[string]cutSvcSeen, rows []replServiceInfo, names []string, linux bool) []cutSvcChange {
	index := cutSvcIndex(rows, linux)
	var out []cutSvcChange
	done := map[string]bool{}
	for _, n := range names {
		row := index[cutSvcKey(n, linux)]
		if row == nil || replServiceBlock(row.Name) != "" || done[cutSvcKey(row.Name, linux)] {
			continue
		}
		done[cutSvcKey(row.Name, linux)] = true
		c := cutSvcChange{Name: row.Name, State: row.State, StartType: row.StartType}
		if usual := cutSvcUsual(seen, *row, linux); usual != "" && row.StartType != "" && usual != row.StartType {
			c.Usual = usual
		}
		if row.State == "Stopped" || c.Usual != "" {
			out = append(out, c)
		}
	}
	return out
}

// replStartTypeSetter sets a service's startup type (Windows only).
type replStartTypeSetter interface {
	SetServiceStartType(name, start string) error
}

// cutSvcListed lists every job's services to stop, for the watch and the
// services list; moved-server jobs are left out.
func (a *replAgent) cutSvcListed() map[string][]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string][]string{}
	for id, j := range a.jobs {
		if len(j.spec.StopServices) > 0 && !a.moved[id] {
			out[id] = append([]string(nil), j.spec.StopServices...)
		}
	}
	return out
}

func (a *replAgent) cutSvcLinux() bool { return a.platform.Name() == "Linux" }

// cutSvcRemember records the running listed services' startup types.
func (a *replAgent) cutSvcRemember(rows []replServiceInfo) {
	jobs := a.cutSvcListed()
	if len(jobs) == 0 {
		return
	}
	cutSvcMu.Lock()
	defer cutSvcMu.Unlock()
	s := cutSvcLoad(a.dir)
	if cutSvcObserve(&s, jobs, rows, a.cutSvcLinux(), a.now()) {
		_ = cutSvcSave(a.dir, s)
	}
}

// cutSvcAnnotate fills Usual on the listed services whose startup type was
// changed by hand, for the job's readiness card.
func (a *replAgent) cutSvcAnnotate(rows []replServiceInfo) {
	jobs := a.cutSvcListed()
	if len(jobs) == 0 {
		return
	}
	cutSvcMu.Lock()
	s := cutSvcLoad(a.dir)
	cutSvcMu.Unlock()
	linux := a.cutSvcLinux()
	usual := map[string]string{}
	for job, names := range jobs {
		for _, c := range cutSvcChanges(s.Jobs[job], rows, names, linux) {
			if c.Usual != "" {
				usual[cutSvcKey(c.Name, linux)] = c.Usual
			}
		}
	}
	for i := range rows {
		if u := usual[cutSvcKey(rows[i].Name, linux)]; u != "" {
			rows[i].Usual = u
		}
	}
}

// watchServiceStarts keeps the startup types while the agent runs, so a
// change made by hand before a cutover is recognised even when no console
// had the job open.
func (a *replAgent) watchServiceStarts(ctx context.Context) {
	source, ok := a.platform.(replServiceSource)
	if !ok {
		return
	}
	go func() {
		wait := 30 * time.Second
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = cutSvcEvery
			if len(a.cutSvcListed()) == 0 {
				continue
			}
			if rows, err := source.CutoverServices(); err == nil {
				a.cutSvcRemember(rows)
			}
		}
	}()
}

// cutSvcBeforeStop runs when the cutover starts, before any service stops:
// it sets back the startup type of the listed services someone changed
// (first, so a failure leaves nothing to recover) and records the ones
// someone already stopped (started again by every recovery). It returns the
// services as they are after that.
func (a *replAgent) cutSvcBeforeStop(job *replJob, source replServiceSource, rows []replServiceInfo, names []string, log func(string)) ([]replServiceInfo, error) {
	linux := a.cutSvcLinux()
	a.cutSvcRemember(rows)
	cutSvcMu.Lock()
	s := cutSvcLoad(a.dir)
	cutSvcMu.Unlock()
	a.mu.Lock()
	id := job.spec.ID
	a.mu.Unlock()
	changes := cutSvcChanges(s.Jobs[id], rows, names, linux)
	setter, canSet := a.platform.(replStartTypeSetter)
	reset := false
	for _, c := range changes {
		if c.Usual == "" {
			continue
		}
		if !canSet {
			log(c.Name + " starts " + strings.ToLower(c.StartType) + " now; it was " + strings.ToLower(c.Usual) + " when the job last saw it running. Set it back on the source if it should start on the moved server.")
			continue
		}
		if err := setter.SetServiceStartType(c.Name, c.Usual); err != nil {
			return nil, fmt.Errorf("someone changed how %s starts (%s, it was %s). It could not be set back: %v. Set it to %s in Services on the source, then choose Cut over again", c.Name, c.StartType, c.Usual, err, c.Usual)
		}
		reset = true
		log("Set " + c.Name + " back to " + c.Usual + " (someone had changed it to " + c.StartType + "), so it starts on the moved server and after a rollback.")
	}
	// Those this cutover stopped itself, when its last round is repeated.
	already := map[string]bool{}
	a.mu.Lock()
	if job.recovery != nil {
		for _, n := range job.recovery.Names {
			already[strings.ToLower(n)] = true
		}
	}
	a.mu.Unlock()
	var stopped []string
	for _, c := range changes {
		if c.State == "Stopped" && !already[strings.ToLower(c.Name)] {
			stopped = append(stopped, c.Name)
		}
	}
	var err error
	a.mu.Lock()
	// A job without a recovery record restores its whole list already.
	if job.recovery != nil {
		previous := job.recovery.Prestopped
		job.recovery.Prestopped = stopped
		if err = a.saveLocked(); err != nil {
			job.recovery.Prestopped = previous
		}
	}
	a.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("could not save the list of services that were already stopped: %w", err)
	}
	if len(stopped) > 0 {
		log(fmt.Sprintf("%s already stopped by someone before the cutover: %s. %s started again if the cutover is cancelled or rolled back, and the after-cutover checks check %s on the moved server.",
			cutSvcCount(len(stopped)), strings.Join(stopped, ", "), map[bool]string{true: "It is", false: "They are"}[len(stopped) == 1], map[bool]string{true: "it", false: "them"}[len(stopped) == 1]))
	}
	if !reset {
		return rows, nil
	}
	fresh, err := source.CutoverServices()
	if err != nil {
		return nil, err
	}
	return fresh, nil
}

func cutSvcCount(n int) string {
	if n == 1 {
		return "1 service was"
	}
	return fmt.Sprintf("%d services were", n)
}
