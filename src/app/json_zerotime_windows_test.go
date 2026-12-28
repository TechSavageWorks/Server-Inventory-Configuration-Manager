//go:build windows

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A Scale, Nutanix or Proxmox VM that is only created and paired must not
// reach the page with a cut over time (it showed "Already cut over" and could
// not be picked again in New migration).
func TestPlatformRecordBeforeCutoverHasNoCutOverTime(t *testing.T) {
	created := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	record := vmTargetRecord{VMwareID: "vm-1", VMwareName: "APP01", Platform: "hypercore", VM: vmTargetVM{ID: "uuid-1", Name: "APP01"}, Created: created, PairingName: "APP01-pairing.iso"}
	state := map[string]any{"vmware": map[string]any{"target": map[string]any{"created": map[string]vmTargetRecord{"vm-1": record}}}}

	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, state)
	body := rec.Body.String()
	if strings.Contains(body, "0001-01-01") || strings.Contains(body, `"cutOver"`) || strings.Contains(body, `"pairingRemoved"`) {
		t.Fatalf("an unset time reached the page: %s", body)
	}
	var back struct {
		Vmware struct {
			Target struct {
				Created map[string]vmTargetRecord `json:"created"`
			} `json:"target"`
		} `json:"vmware"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	got := back.Vmware.Target.Created["vm-1"]
	if !got.CutOver.IsZero() || !got.Created.Equal(created) || got.PairingName != record.PairingName {
		t.Fatalf("record did not survive the round trip: %+v", got)
	}

	// Once cut over, the time is sent as before.
	record.CutOver = created.Add(time.Hour)
	rec = httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]vmTargetRecord{"vm-1": record})
	if !strings.Contains(rec.Body.String(), `"cutOver":"2026-12-21T11:00:00Z"`) {
		t.Fatalf("a real cutover time was lost: %s", rec.Body.String())
	}
}

// Every JSON helper the page reads goes through the same cleaner.
func TestEveryAPIJSONHelperDropsUnsetTimes(t *testing.T) {
	value := struct {
		At   time.Time `json:"at,omitempty"`
		Name string    `json:"name"`
	}{Name: "x"}
	for name, write := range map[string]func(http.ResponseWriter, int, any){
		"writeJSON": writeJSON, "consoleJSON": consoleJSON, "writeReportsJSON": writeReportsJSON, "mhWriteAPIJSON": mhWriteAPIJSON,
	} {
		rec := httptest.NewRecorder()
		write(rec, http.StatusOK, value)
		if got := strings.TrimSpace(rec.Body.String()); got != `{"name":"x"}` {
			t.Errorf("%s wrote %s", name, got)
		}
	}
}
