package screens

import (
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The Now cells of the demo's Jobs rows (docs/demo, 1366x768).
func TestNowCells(t *testing.T) {
	var rows []JobRow
	_ = json.Unmarshal([]byte(`[
	 {"key":"a","kind":"job","state":"insync","stateText":"In sync","percent":-1,"readiness":{"decision":"ready","summary":"Every check passed."}},
	 {"key":"b","kind":"plan","state":"seeding","stateText":"Initial copy","percent":0,"bytesPerSecond":923795456,"secondsLeft":240},
	 {"key":"c","kind":"vm","state":"notconfigured","stateText":"Not configured","percent":-1},
	 {"key":"d","kind":"job","state":"failed","stateText":"Failed","reason":"The receiver refused the copy.","percent":-1},
	 {"key":"e","kind":"plan","state":"seeding","stateText":"Initial copy","percent":-1,"seeded":false,"live":{"phase":"snapshot","percent":0}},
	 {"key":"f","kind":"job","state":"behind","stateText":"Behind","reason":"Late","percent":-1}
	]`), &rows)
	n := Now(rows[0])
	if n.Stack || n.Chip != "" || n.Hint != "Ready to cut over" || n.Tone != "good" {
		t.Fatalf("ready %+v", n)
	}
	n = Now(rows[1])
	if !n.Stack || n.Top != "Initial copy" || n.Sub != "0% · 881 MB/s · about 4 min left" {
		t.Fatalf("seeding %+v", n)
	}
	n = Now(rows[2])
	if n.Chip != "Not configured" || n.Hint != "" || n.ChipTone != ui.ChipNeutral {
		t.Fatalf("chip %+v", n)
	}
	n = Now(rows[3])
	if n.Stack || n.Chip != "" || n.Hint != "Failed" || n.Tone != "bad" {
		t.Fatalf("failed %+v", n)
	}
	n = Now(rows[4])
	if !n.Stack || n.Top != "Snapshot" || !n.Busy || n.Sub != "Working…" {
		t.Fatalf("snapshot %+v", n)
	}
	n = Now(rows[5])
	if n.Hint != "Behind" || n.Tone != "warn" {
		t.Fatalf("behind %+v", n)
	}
	if k, w := ViaText("rct", "changed"); w != "good" || k == "" {
		t.Fatal("rct")
	}
	if XferDuration(30) != "under a minute" || XferDuration(3900) != "about 1 h 5 min" || BytesShort(512) != "512 bytes" || BytesShort(1536) != "1.5 KB" {
		t.Fatal("formats")
	}
}

func TestDiskItems(t *testing.T) {
	st := *dcStatus()
	a, b := DiskItem(st.Disks[0], st), DiskItem(st.Disks[1], st)
	if a.Tone != "good" || a.Pct != 100 || a.Amount != "120 GB of 120 GB checked" {
		t.Fatalf("C: %+v", a)
	}
	if b.Tone != "danger" || b.Pct != 98 || b.Amount != "362 GB of 369 GB checked" {
		t.Fatalf("D: %+v", b)
	}
	st.State = "syncing"
	d := DiskStatus{Source: "E:", Chunks: 100, Done: 40, WorkTotal: 1000, WorkDone: 400, ResumedAt: 500, DiskSize: 1000}
	e := DiskItem(d, st)
	if e.Tone != "active" || e.Pct != 70 {
		t.Fatalf("E: %+v", e)
	}
	if rpAge(180) != "3 minutes" || formatCount(12840) != "12,840" {
		t.Fatal("formats")
	}
}
