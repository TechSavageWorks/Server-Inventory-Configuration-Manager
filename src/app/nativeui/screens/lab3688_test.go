package screens

import (
	"testing"
	"time"
)

// Rule 535: a copy of files in use whose agent gives no answer says so, and
// shows no speed.
func TestCopyFromAShadowCopySaysThatItWaitsForTheAgent(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	sn := &VSSnapNow{File: 2, Files: 4, Name: `E:\Apps\db\store.edb`, FileDone: 1 << 30, FileSize: 4 << 30, Sent: 3 << 30, StartedAt: "2026-12-27T11:58:00Z"}
	p := VSPair{Letter: "E", Dest: `X:\`, State: "running", SourceBytes: 8 << 30, SnapNow: sn}
	pl := &VSPlan{Pairs: []VSPair{p}}
	if it := PairItem(p, "", pl, "BIRCH", now); it.Badge != "Shadow copy" || snapTelemetry(p, now).rate == 0 {
		t.Fatalf("copying %q", it.Badge)
	}
	sn.Waiting = true
	if it := PairItem(p, "", pl, "BIRCH", now); it.Badge != "Waiting for the agent" || snapTelemetry(p, now).rate != 0 || !snapTelemetry(p, now).waiting {
		t.Fatalf("waiting %q", it.Badge)
	}
}
