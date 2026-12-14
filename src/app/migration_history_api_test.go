package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testHistoryAuth(tok string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		got := r.Header.Get("X-App-Token")
		if got == "" {
			got = r.URL.Query().Get("token")
		}
		if got == tok {
			return true
		}
		mhWriteAPIJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Unauthorized."})
		return false
	}
}

func TestMigrationHistoryHTTPAPI(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	store := mhStoreForDir(dir)
	store.now = func() time.Time { return now }

	meta := mhMigrationMeta{
		ID: "job:ag1|j1", Kind: "livetarget", Name: "SQL01", Source: "SQL01.corp.local",
		Target: "SQL01-Target", AgentID: "ag1", JobID: "j1", Method: "files", State: "active",
		CreatedAt: now.Add(-2 * time.Hour),
	}
	if err := store.RecordSync(meta, mhSyncRun{
		DedupeKey: "s1", Kind: "initial", StartedAt: now.Add(-time.Hour), FinishedAt: now.Add(-50 * time.Minute),
		DurationSeconds: 600, Status: "warning", BytesTransferred: 10 << 30,
		Drives: []mhDriveSync{{Key: "C:", DurationSeconds: 600, BytesTotal: 40 << 30, BytesTransferred: 10 << 30, Status: "warning", Error: "password=LeakXYZ locked"}},
		Errors: []mhError{{At: now.Add(-50 * time.Minute), Scope: "file", Drive: "C:", Code: "32", Message: "password=LeakXYZ 1 file locked"}},
	}); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mhRegisterHistoryRoutes(mux, dir, testHistoryAuth("secret-tok"))

	// 1. Missing token -> 403 + Cache-Control: no-store
	req := httptest.NewRequest(http.MethodGet, "/api/history/migrations", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("unauth status=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	// 2. Method not allowed -> 405
	req = httptest.NewRequest(http.MethodDelete, "/api/history/migrations", nil)
	req.Header.Set("X-App-Token", "secret-tok")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}

	// 3. List mode omits syncs by default and populates estimates map, redacting secrets.
	req = httptest.NewRequest(http.MethodGet, "/api/history/migrations", nil)
	req.Header.Set("X-App-Token", "secret-tok")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "LeakXYZ") {
		t.Fatalf("secret leaked in API response: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "0001-01-01") {
		t.Fatalf("zero time leaked in API response: %s", rec.Body.String())
	}
	var listResp struct {
		OK         bool                `json:"ok"`
		Summary    mhSummary           `json:"summary"`
		Migrations []mhMigration       `json:"migrations"`
		Estimates  map[string]ceResult `json:"estimates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if !listResp.OK || len(listResp.Migrations) != 1 || len(listResp.Migrations[0].Syncs) != 0 {
		t.Fatalf("unexpected list response: %+v", listResp)
	}
	est, ok := listResp.Estimates["job:ag1|j1"]
	if !ok {
		t.Fatalf("missing estimate for job:ag1|j1")
	}
	assertValidCutoverEstimate(t, est)

	// 4. Lookup via volsync:<short> FQDN match
	req = httptest.NewRequest(http.MethodGet, "/api/history/migrations?key=volsync:SQL01", nil)
	req.Header.Set("X-App-Token", "secret-tok")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("fqdn lookup failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. Cutover estimate POST toggles + invalid GET bool + bad JSON
	body := []byte(`{"key":"job:ag1|j1","shutdown":false,"restart":false}`)
	req = httptest.NewRequest(http.MethodPost, "/api/history/cutover-estimate", bytes.NewReader(body))
	req.Header.Set("X-App-Token", "secret-tok")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST estimate status=%d body=%s", rec.Code, rec.Body.String())
	}
	var estResp struct {
		OK       bool     `json:"ok"`
		Estimate ceResult `json:"estimate"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &estResp); err != nil {
		t.Fatal(err)
	}
	assertValidCutoverEstimate(t, estResp.Estimate)
	if estResp.Estimate.Phases[1].Applicable || estResp.Estimate.Phases[3].Applicable {
		t.Fatalf("expected phases 2 and 4 not applicable: %+v", estResp.Estimate.Phases)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/history/cutover-estimate?key=job:ag1|j1&shutdown=maybe", nil)
	req.Header.Set("X-App-Token", "secret-tok")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid bool query, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/history/cutover-estimate?key=job:missing|9", nil)
	req.Header.Set("X-App-Token", "secret-tok")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown key, got %d", rec.Code)
	}
}
