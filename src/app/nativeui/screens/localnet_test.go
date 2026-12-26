package screens

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

type netAPI struct{ fakeAPI }

func (a *netAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/netuse" {
		return json.Unmarshal([]byte(netUseJSON(path)), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func TestLocalNetRows(t *testing.T) {
	var m bwMeters
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	rows := []JobRow{
		{Key: "a", Name: "SQL01", PlanName: "Wave plan", BytesPerSecond: 12_500_000},
		{Key: "b", Name: "FS01", Phase: "verify", BytesPerSecond: 9_000_000},
		{Key: "c", Name: "APP01", BytesRead: 1_000_000},
	}
	got := jobsNetRows(rows, &m, now)
	if len(got) != 1 || got[0].name != "SQL01 (Wave plan)" || got[0].bits != 100e6 {
		t.Fatalf("rows %+v", got)
	}
	// A row with only a byte count is measured between reads (bwRate).
	rows[2].BytesRead = 26_000_000
	got = jobsNetRows(rows, &m, now.Add(2*time.Second))
	if len(got) != 2 || got[1].name != "APP01" || got[1].bits != 100e6 {
		t.Fatalf("measured %+v", got)
	}
	p := &Plan{VMs: []PlanVM{{Name: "DC01", Live: map[string]any{"phase": "copy", "bytesPerSecond": 2.5e6}}, {Name: "DC02", Live: map[string]any{"phase": "verify", "bytesPerSecond": 9e6}}, {Name: "DC03"}}}
	if pr := planNetRows(p); len(pr) != 1 || pr[0].name != "DC01" || pr[0].bits != 20e6 {
		t.Fatalf("plan rows %+v", pr)
	}
}

func TestLocalNetRender(t *testing.T) {
	q := make(uiThread, 64)
	state := false
	n := newLocalNet(&netAPI{}, q.post, nil, func(*bwMeters, time.Time) ([]bwRow, bool) {
		if !state {
			return nil, false
		}
		return []bwRow{{name: "SQL01", bits: 100e6}}, true
	})
	go n.load()
	q.drain(func() bool { return n.view != nil })
	if !n.W.Off || !n.W.Hidden {
		t.Fatal("shown before the screen has its state")
	}
	state = true
	n.Render()
	if n.W.Off || n.W.Total == "" || len(n.W.Rows) != 1 || n.W.Rows[0].Name != "SQL01" {
		t.Fatalf("widget %+v", n.W)
	}
}
