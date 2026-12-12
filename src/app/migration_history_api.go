package main

// Untagged read-only HTTP API handlers for Migration History and the 4-phase
// Cutover Time Estimator. Both the Windows desktop app and the Linux test
// suite execute this exact HTTP/JSON contract.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const mhMaxEstimateBodyBytes = 1 << 20

// mhRegisterHistoryRoutes registers /api/history/migrations and
// /api/history/cutover-estimate on mux, enforcing requireAuth before handling.
func mhRegisterHistoryRoutes(mux *http.ServeMux, appDataRoot string, requireAuth func(http.ResponseWriter, *http.Request) bool) {
	mux.HandleFunc("/api/history/migrations", func(w http.ResponseWriter, r *http.Request) {
		if requireAuth == nil || !requireAuth(w, r) {
			return
		}
		mhServeMigrations(w, r, appDataRoot)
	})
	mux.HandleFunc("/api/history/cutover-estimate", func(w http.ResponseWriter, r *http.Request) {
		if requireAuth == nil || !requireAuth(w, r) {
			return
		}
		mhServeCutoverEstimate(w, r, appDataRoot)
	})
}

func mhWriteAPIJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func mhServeMigrations(w http.ResponseWriter, r *http.Request, appDataRoot string) {
	if r.Method != http.MethodGet {
		mhWriteAPIJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":    false,
			"error": "Use GET to read migration history.",
		})
		return
	}

	q := r.URL.Query()
	key := strings.TrimSpace(q.Get("key"))
	agent := strings.TrimSpace(q.Get("agent"))
	job := strings.TrimSpace(q.Get("job"))
	planID := strings.TrimSpace(q.Get("plan"))
	vmID := strings.TrimSpace(q.Get("vm"))
	source := strings.TrimSpace(q.Get("source"))

	store := mhStoreForDir(appDataRoot)
	now := time.Now().UTC()
	if store != nil {
		now = store.nowUTC()
	}

	// Single-migration detail mode.
	if key != "" || (agent != "" && job != "") || (planID != "" && vmID != "") || source != "" {
		mig, ok := mhLookupMigration(store, key, agent, job, planID, vmID, source)
		if !ok {
			mhWriteAPIJSON(w, http.StatusNotFound, map[string]any{
				"ok":    false,
				"error": "That migration record was not found.",
			})
			return
		}
		ctx := mhLoadEstimateContext(appDataRoot, *mig)
		est := ceEstimateMigration(*mig, ctx, ceOptions{}, now)
		mhWriteAPIJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"summary":    mhSummarizeMigrations([]mhMigration{*mig}),
			"migrations": []mhMigration{},
			"estimates":  map[string]ceResult{},
			"migration":  mig,
			"estimate":   est,
			"now":        now.Format(time.RFC3339),
		})
		return
	}

	// List mode.
	limit := 100
	if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
		n, err := strconv.Atoi(rawLim)
		if err != nil || n < 0 {
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{
				"ok":    false,
				"error": "Limit must be a non-negative whole number.",
			})
			return
		}
		if n == 0 {
			limit = 100
		} else if n > mhMaxMigrations {
			limit = mhMaxMigrations
		} else {
			limit = n
		}
	}

	kindFilter := strings.ToLower(strings.TrimSpace(q.Get("kind")))
	stateFilter := strings.ToLower(strings.TrimSpace(q.Get("state")))
	errorsOnly := mhIsTruthyParam(q.Get("errorsOnly"))
	includeSyncs := mhIsTruthyParam(q.Get("includeSyncs"))

	var all []mhMigration
	if store != nil {
		all = store.List()
	}

	filtered := make([]mhMigration, 0, len(all))
	estimates := map[string]ceResult{}
	for _, m := range all {
		if kindFilter != "" && !mhMatchKind(m.Kind, kindFilter) {
			continue
		}
		if stateFilter != "" && !strings.EqualFold(m.State, stateFilter) {
			continue
		}
		if errorsOnly && !mhMigrationHasErrors(m) {
			continue
		}
		ctx := mhLoadEstimateContext(appDataRoot, m)
		estimates[m.ID] = ceEstimateMigration(m, ctx, ceOptions{}, now)
		if !includeSyncs {
			m.Syncs = []mhSyncRun{}
		}
		filtered = append(filtered, m)
		if len(filtered) >= limit {
			break
		}
	}

	mhWriteAPIJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"summary":    mhSummarizeMigrations(filtered),
		"migrations": filtered,
		"estimates":  estimates,
		"migration":  nil,
		"estimate":   nil,
		"now":        now.Format(time.RFC3339),
	})
}

func mhServeCutoverEstimate(w http.ResponseWriter, r *http.Request, appDataRoot string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		mhWriteAPIJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":    false,
			"error": "Use GET or POST to request a cutover estimate.",
		})
		return
	}

	var key, agent, job, planID, vmID, source string
	var opts ceOptions

	if r.Method == http.MethodGet {
		q := r.URL.Query()
		key = strings.TrimSpace(q.Get("key"))
		agent = strings.TrimSpace(q.Get("agent"))
		job = strings.TrimSpace(q.Get("job"))
		planID = strings.TrimSpace(q.Get("plan"))
		vmID = strings.TrimSpace(q.Get("vm"))
		source = strings.TrimSpace(q.Get("source"))

		var ok bool
		if opts.Shutdown, ok = mhParseOptBoolQuery(q.Get("shutdown")); !ok {
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The shutdown setting must be true or false."})
			return
		}
		if opts.Restart, ok = mhParseOptBoolQuery(q.Get("restart")); !ok {
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The restart setting must be true or false."})
			return
		}
		rawFull := q.Get("fullRead")
		if rawFull == "" {
			rawFull = q.Get("fullReadAtCutover")
		}
		if opts.FullReadAtCut, ok = mhParseOptBoolQuery(rawFull); !ok {
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The full-read setting must be true or false."})
			return
		}
		if opts.FixUp, ok = mhParseOptBoolQuery(q.Get("fixUp")); !ok {
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The fix-up setting must be true or false."})
			return
		}
		if opts.IncludePermanent, ok = mhParseOptBoolQuery(q.Get("includePermanent")); !ok {
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The permanent-copy setting must be true or false."})
			return
		}
	} else {
		var body struct {
			Key              string `json:"key"`
			Agent            string `json:"agent"`
			Job              string `json:"job"`
			Plan             string `json:"plan"`
			VM               string `json:"vm"`
			Source           string `json:"source"`
			Shutdown         *bool  `json:"shutdown"`
			Restart          *bool  `json:"restart"`
			FullReadAtCut    *bool  `json:"fullReadAtCutover"`
			FixUp            *bool  `json:"fixUp"`
			IncludePermanent *bool  `json:"includePermanent"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, mhMaxEstimateBodyBytes))
		if err := dec.Decode(&body); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				mhWriteAPIJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
					"ok":    false,
					"error": "The request is too large.",
				})
				return
			}
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{
				"ok":    false,
				"error": "The estimate request could not be read.",
			})
			return
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			mhWriteAPIJSON(w, http.StatusBadRequest, map[string]any{
				"ok":    false,
				"error": "The estimate request contained extra data.",
			})
			return
		}
		key = strings.TrimSpace(body.Key)
		agent = strings.TrimSpace(body.Agent)
		job = strings.TrimSpace(body.Job)
		planID = strings.TrimSpace(body.Plan)
		vmID = strings.TrimSpace(body.VM)
		source = strings.TrimSpace(body.Source)
		opts = ceOptions{
			Shutdown:         body.Shutdown,
			Restart:          body.Restart,
			FullReadAtCut:    body.FullReadAtCut,
			FixUp:            body.FixUp,
			IncludePermanent: body.IncludePermanent,
		}
	}

	store := mhStoreForDir(appDataRoot)
	now := time.Now().UTC()
	if store != nil {
		now = store.nowUTC()
	}

	mig, ok := mhLookupMigration(store, key, agent, job, planID, vmID, source)
	if !ok {
		mhWriteAPIJSON(w, http.StatusNotFound, map[string]any{
			"ok":    false,
			"error": "That migration record was not found.",
		})
		return
	}

	ctx := mhLoadEstimateContext(appDataRoot, *mig)
	est := ceEstimateMigration(*mig, ctx, opts, now)
	mhWriteAPIJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"estimate": est,
		"now":      now.Format(time.RFC3339),
	})
}

func mhLookupMigration(store *mhStore, key, agent, job, planID, vmID, source string) (*mhMigration, bool) {
	if store == nil {
		return nil, false
	}
	if source == "" && key != "" {
		low := strings.ToLower(key)
		switch {
		case strings.HasPrefix(low, "volsync:"):
			source = strings.TrimSpace(key[len("volsync:"):])
		case strings.HasPrefix(low, "shares:"):
			rest := strings.TrimSpace(key[len("shares:"):])
			if sep := strings.Index(rest, "|"); sep > 0 {
				source = strings.TrimSpace(rest[:sep])
			} else {
				source = rest
			}
		}
	}
	return store.Find(key, agent, job, planID, vmID, source)
}

func mhIsTruthyParam(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "1" || s == "true" || s == "yes"
}

func mhParseOptBoolQuery(v string) (*bool, bool) {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return nil, true
	}
	switch s {
	case "1", "true":
		b := true
		return &b, true
	case "0", "false":
		b := false
		return &b, true
	default:
		return nil, false
	}
}

func mhMatchKind(kind, want string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == want {
		return true
	}
	if (k == "plan" || k == "vmplan") && (want == "plan" || want == "vmplan") {
		return true
	}
	if (k == "filejob" || k == "filejobs") && (want == "filejob" || want == "filejobs") {
		return true
	}
	return false
}

func mhMigrationHasErrors(m mhMigration) bool {
	if m.ErrorCount > 0 || m.FailedSyncCount > 0 || strings.EqualFold(m.State, "failed") {
		return true
	}
	for _, d := range m.Drives {
		if d.ErrorCount > 0 || d.FailedCount > 0 || strings.TrimSpace(d.LastError) != "" {
			return true
		}
	}
	for _, s := range m.Syncs {
		if mhSyncHasError(s) {
			return true
		}
	}
	for _, c := range m.Cutovers {
		if strings.EqualFold(c.Status, "failed") || len(c.Errors) > 0 {
			return true
		}
	}
	return false
}

// mhLoadEstimateContext reads supplemental configuration strictly read-only
// from LocalAppData so cutover estimates reflect saved toggles, SnapBytes,
// throttles, and relay chain settings without modifying any file on disk.
func mhLoadEstimateContext(appDataRoot string, m mhMigration) ceContext {
	var ctx ceContext
	if strings.TrimSpace(appDataRoot) == "" {
		return ctx
	}

	if raw, err := vmReadRecordFile(filepath.Join(appDataRoot, "Settings", "prodguard.json")); err == nil {
		var pg pgSettings
		if json.Unmarshal(raw, &pg) == nil {
			ctx.GlobalThrottle = pg.Bandwidth
		}
	}

	// VolSync plan.
	if raw, err := vmReadRecordFile(filepath.Join(appDataRoot, "Replication", "volsync.json")); err == nil {
		var plan vsPlan
		if json.Unmarshal(raw, &plan) == nil {
			sameJob := (m.AgentID != "" && m.JobID != "" && strings.EqualFold(plan.Agent, m.AgentID) && strings.EqualFold(plan.Job, m.JobID))
			sameSrc := m.Source != "" && plan.Source != "" && ffSameServer(plan.Source, m.Source)
			sameName := m.Name != "" && plan.Source != "" && ffSameServer(plan.Source, m.Name)
			if sameJob || sameSrc || sameName {
				ctx.VolSync = &plan
			}
		}
	}

	// Replication agents-live.json.
	if raw, err := vmReadRecordFile(filepath.Join(appDataRoot, "Replication", "agents-live.json")); err == nil {
		var liveMap map[string]*replAgentLive
		if json.Unmarshal(raw, &liveMap) == nil {
			for agID, live := range liveMap {
				if live == nil {
					continue
				}
				for i := range live.Jobs {
					j := &live.Jobs[i]
					matchAgentJob := m.AgentID != "" && m.JobID != "" && strings.EqualFold(agID, m.AgentID) && strings.EqualFold(j.Spec.ID, m.JobID)
					matchJobOnly := m.JobID != "" && strings.EqualFold(j.Spec.ID, m.JobID)
					matchSrc := m.Source != "" && live.Computer != "" && ffSameServer(live.Computer, m.Source) && strings.EqualFold(j.Spec.Name, m.Name)
					if matchAgentJob || matchJobOnly || matchSrc {
						copied := *j
						ctx.AgentJob = &copied
						break
					}
				}
				if ctx.AgentJob != nil {
					break
				}
			}
		}
	}

	// Migration plans.
	if m.PlanID != "" || m.Kind == "plan" || m.Kind == "vmplan" || strings.HasPrefix(strings.ToLower(m.ID), "plan:") {
		if raw, err := vmReadRecordFile(filepath.Join(appDataRoot, "VMware", "migration-plans.json")); err == nil {
			var plans []*mbPlan
			if json.Unmarshal(raw, &plans) == nil {
				wantPlan := m.PlanID
				wantVM := m.VMID
				if (wantPlan == "" || wantVM == "") && strings.HasPrefix(strings.ToLower(m.ID), "plan:") {
					rest := m.ID[len("plan:"):]
					if sep := strings.Index(rest, "|"); sep > 0 {
						wantPlan = rest[:sep]
						wantVM = rest[sep+1:]
					}
				}
				for _, p := range plans {
					if p == nil {
						continue
					}
					if wantPlan != "" && !strings.EqualFold(p.ID, wantPlan) {
						continue
					}
					for _, vm := range p.VMs {
						if vm == nil {
							continue
						}
						if (wantVM != "" && strings.EqualFold(vm.ID, wantVM)) || (wantVM == "" && m.Name != "" && strings.EqualFold(vm.Name, m.Name)) {
							ctx.Plan = p
							ctx.PlanVM = vm
							break
						}
					}
					if ctx.PlanVM != nil {
						break
					}
				}
			}
		}
	}

	// File jobs.
	if m.Kind == "files" || m.Kind == "filejob" || m.Kind == "filejobs" || strings.HasPrefix(strings.ToLower(m.ID), "files:") {
		if raw, err := vmReadRecordFile(filepath.Join(appDataRoot, "FileJobs", "file-jobs.json")); err == nil {
			var wrapped struct {
				Jobs []ffJob `json:"jobs"`
			}
			var jobs []ffJob
			if json.Unmarshal(raw, &wrapped) == nil && wrapped.Jobs != nil {
				jobs = wrapped.Jobs
			} else {
				_ = json.Unmarshal(raw, &jobs)
			}
			if len(jobs) > 0 {
				wantID := m.JobID
				if wantID == "" && strings.HasPrefix(strings.ToLower(m.ID), "files:") {
					wantID = m.ID[len("files:"):]
				}
				for i := range jobs {
					if strings.EqualFold(jobs[i].ID, wantID) {
						copied := jobs[i]
						ctx.FileJob = &copied
						break
					}
				}
			}
		}
	}

	// Share migrations.
	if m.Kind == "shares" || strings.HasPrefix(strings.ToLower(m.ID), "shares:") {
		matches, _ := filepath.Glob(filepath.Join(appDataRoot, "Migrations", "*", "state.json"))
		for _, p := range matches {
			raw, err := vmReadRecordFile(p)
			if err != nil {
				continue
			}
			var saved mhBackfillMigrateSaved
			if json.Unmarshal(raw, &saved) != nil {
				continue
			}
			candID := "shares:" + strings.ToLower(migrateWorkKey(saved.Source, saved.Target))
			if strings.EqualFold(candID, m.ID) || (m.Source != "" && saved.Source != "" && ffSameServer(saved.Source, m.Source)) {
				copied := saved
				ctx.SharesState = &copied
				break
			}
		}
	}

	return ctx
}
