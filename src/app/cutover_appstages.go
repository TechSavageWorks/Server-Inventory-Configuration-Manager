package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Application stages of the downtime estimate (rule 277, migration review
// items 640 and 641). The fourth phase, Reboot into production, is split
// into Restart, Applications start and Check applications. The two new
// stages appear only when the job stops services at cutover or the
// after-cutover checks measured them, so the four phases still add up to
// the total and estimates of jobs without applications do not change.

const (
	ceAppStartHeavySec = int64(90) // SQL Server, Exchange and other databases
	ceAppStartSec      = int64(20) // any other application service
	ceAppStartMaxSec   = int64(900)
	ceAppCheckBaseSec  = int64(30)
	ceAppCheckSQLSec   = int64(15) // per SQL Server instance signed in to
	mhAppReadyKeep     = 5
	// A check more than two hours after the restart measures a server that
	// was already up, not how long its applications take to start.
	mhAppReadyWindow = 2 * time.Hour
)

// mhAppReady is one measurement from the after-cutover checks: how long the
// applications took to answer after the restart, and how long checking them
// took.
type mhAppReady struct {
	CutoverID    string    `json:"cutoverId,omitempty"`
	At           time.Time `json:"at"`
	StartSeconds float64   `json:"startSeconds"`
	CheckSeconds float64   `json:"checkSeconds"`
	Services     int       `json:"services,omitempty"`
}

func ceHeavyService(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"mssql", "sqlserver", "sqlagent", "msexchange", "oracle", "postgres", "mysql", "mariadb", "db2", "sapdb", "sybase"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

func ceSQLService(name string) bool {
	n := strings.ToLower(name)
	return n == "mssqlserver" || strings.HasPrefix(n, "mssql$")
}

// ceAppStages returns the two application substeps for a job, with where
// each figure came from. ok is false when the job has neither services
// nor a measurement.
func ceAppStages(m mhMigration, ctx ceContext) (start, check ceSubstep, ok bool) {
	var services []string
	if ctx.AgentJob != nil {
		services = ctx.AgentJob.Spec.StopServices
	}
	var last *mhAppReady
	if n := len(m.AppReady); n > 0 {
		last = &m.AppReady[n-1]
	}
	if len(services) == 0 && last == nil {
		return ceSubstep{}, ceSubstep{}, false
	}
	start = ceSubstep{ID: "app_start", Title: "Applications start", Source: "default"}
	check = ceSubstep{ID: "app_check", Title: "Check applications", Source: "default"}
	if last != nil && last.StartSeconds >= 0 {
		start.Seconds = int64(math.Round(last.StartSeconds))
		start.Source = "measured"
		start.Basis = "Measured by the after-cutover checks: the time after the restart until every service the cutover stopped was running."
	} else {
		heavy := 0
		for _, s := range services {
			if ceHeavyService(s) {
				heavy++
			}
		}
		sec := int64(heavy)*ceAppStartHeavySec + int64(len(services)-heavy)*ceAppStartSec
		if sec > ceAppStartMaxSec {
			sec = ceAppStartMaxSec
		}
		start.Seconds = sec
		start.Basis = fmt.Sprintf("%d %s the cutover stops %s to start on the moved server (about %d s for a database, %d s for others).",
			len(services), cePlural(len(services), "service", "services"), cePlural(len(services), "has", "have"), ceAppStartHeavySec, ceAppStartSec)
	}
	if last != nil && last.CheckSeconds > 0 {
		check.Seconds = int64(math.Ceil(last.CheckSeconds))
		check.Source = "measured"
		check.Basis = "Measured from the last after-cutover checks."
	} else {
		sql := 0
		for _, s := range services {
			if ceSQLService(s) {
				sql++
			}
		}
		check.Seconds = ceAppCheckBaseSec + int64(sql)*ceAppCheckSQLSec
		check.Basis = "The after-cutover checks read services, shares, name lookups and web answers, and sign in to each SQL Server instance."
	}
	return start, check, true
}

func cePlural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ceAddAppStages splits phase 4 into Restart, Applications start and Check
// applications. The phase keeps its id and title, and its seconds and
// bounds grow by the two stages.
func ceAddAppStages(p cePhase, m mhMigration, ctx ceContext, minFactor, maxFactor float64) cePhase {
	if !p.Applicable {
		return p
	}
	start, check, ok := ceAppStages(m, ctx)
	if !ok {
		return p
	}
	restart := ceSubstep{ID: "restart", Title: "Restart", Seconds: p.Seconds, Source: p.Source, Basis: p.Basis}
	add := start.Seconds + check.Seconds
	minS, maxS := ceBounds(add, minFactor, maxFactor)
	p.Seconds += add
	p.MinSeconds += minS
	p.MaxSeconds += maxS
	p.Substeps = append([]ceSubstep{restart, start, check}, p.Substeps...)
	p.Basis = strings.TrimSpace(p.Basis + " Then the applications start and the after-cutover checks confirm them.")
	if p.Source == "measured" && (start.Source != "measured" || check.Source != "measured") {
		p.Source = "derived"
	}
	return p
}

// mhAppReadyFor builds the measurement for the latest finished cutover, or
// false when there is none to measure: no finished cutover, one already
// measured, or a check outside the window after its restart.
func mhAppReadyFor(m mhMigration, at time.Time, checkSeconds float64, services int) (mhAppReady, bool) {
	var cut *mhCutoverRun
	for i := len(m.Cutovers) - 1; i >= 0; i-- {
		if m.Cutovers[i].Status == "done" {
			cut = &m.Cutovers[i]
			break
		}
	}
	if cut == nil {
		return mhAppReady{}, false
	}
	for _, r := range m.AppReady {
		if r.CutoverID == cut.ID {
			return mhAppReady{}, false
		}
	}
	restartAt, restartSec := cut.FinishedAt, 0.0
	for _, p := range cut.Phases {
		if p.ID == mhPhaseRebootDest && !p.StartedAt.IsZero() {
			restartAt = p.StartedAt
			restartSec = p.DurationSeconds
		}
	}
	if restartAt.IsZero() || at.Before(restartAt) || at.Sub(restartAt) > mhAppReadyWindow {
		return mhAppReady{}, false
	}
	// The checks began checkSeconds before at. Take off the restart the
	// fourth phase already counts, and the boot the estimate assumes when
	// the restart step only issued the restart.
	start := at.Sub(restartAt).Seconds() - checkSeconds - math.Max(restartSec, float64(ceDefaultBootSec))
	if start < 0 {
		start = 0
	}
	return mhAppReady{CutoverID: cut.ID, At: at.UTC(), StartSeconds: math.Round(start), CheckSeconds: math.Round(checkSeconds*10) / 10, Services: services}, true
}

// RecordAppReady saves the after-cutover checks' measurement for the job's
// latest cutover, once per cutover.
func (s *mhStore) RecordAppReady(agent, job string, at time.Time, checkSeconds float64, services int) bool {
	if s == nil {
		return false
	}
	s.ensureLoaded()
	s.mu.Lock()
	idx := mhFindMigrationIndex(s.file.Migrations, "", agent, job, "", "", "")
	if idx < 0 {
		s.mu.Unlock()
		return false
	}
	m := &s.file.Migrations[idx]
	ready, ok := mhAppReadyFor(*m, at, checkSeconds, services)
	if ok {
		m.AppReady = append(m.AppReady, ready)
		if len(m.AppReady) > mhAppReadyKeep {
			m.AppReady = append([]mhAppReady{}, m.AppReady[len(m.AppReady)-mhAppReadyKeep:]...)
		}
	}
	s.mu.Unlock()
	if !ok {
		return false
	}
	return s.persist() == nil
}
