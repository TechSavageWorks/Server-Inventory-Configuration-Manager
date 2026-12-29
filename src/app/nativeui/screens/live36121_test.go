package screens

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// While the old server still runs, nothing says that it is shut down (rule 608).
func TestACutoverSaysWhenItChecks(t *testing.T) {
	for phase, want := range map[string][2]string{
		"checks":   {"Cutting over: checking first", "Checking first"},
		"script":   {"Cutting over: running your script before cutover", "Running script"},
		"shutdown": {"Cutting over: shutting the guest down", "Shutting down"},
	} {
		st := LiveStep(JobRow{Seeded: true, Live: map[string]any{"phase": phase, "cutover": true, "percent": 40.0}})
		if st.Text != want[0] || st.Short != want[1] || !st.Busy || !st.Own || st.Pct != 0 {
			t.Error(phase, st)
		}
	}
}

// A cutover that just stopped is not a failed copy: a sync is all it needs,
// and its message goes away as one (rule 605).
func TestAStoppedCutoverOffersASync(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)
	v := PlanVMMore{Name: "WEB01", State: "failed", Error: "The cutover did not go on: a disk of the old VM is larger now.", CutoverWhy: "a disk of the old VM is larger now."}
	if s, tone, title := PlanRowHint(v, nil, nil, now); s != "Cutover stopped" || tone != "bad" || title != v.Error {
		t.Fatal(s, tone, title)
	}
	if text, _ := v.retryWords(); text != "Sync now" {
		t.Fatal(text)
	}
	v.CutoverWhy = ""
	if text, _ := v.retryWords(); text != "Copy again" {
		t.Fatal(text)
	}
	for _, stopped := range []bool{true, false} {
		want := clearMissed
		if stopped {
			want = clearStopped
		}
		got := ""
		ui.Walk(missedCutBox("x", true, stopped, func() {}, func() {}), func(w ui.Widget) bool {
			if b, ok := w.(*ui.Button); ok {
				got = b.Text
			}
			return true
		})
		if got != want {
			t.Fatal(got, want)
		}
	}
}

// What still waits after the cutover ends with a roll back (rules 604, 608).
func TestARollBackComesFirst(t *testing.T) {
	c := &CxNow{}
	if json.Unmarshal([]byte(`{"steps":[{"state":"done"},{"state":"waiting"}]}`), c) != nil {
		t.Fatal("json")
	}
	if a, b := c.statusChip(true).Text, c.statusChip(false).Text; a != "Stopping for the roll back" || b != "Waiting for you" {
		t.Fatal(a, b)
	}
	c.Steps = c.Steps[:1]
	if s := c.statusChip(true).Text; s != "Cutover actions done" {
		t.Fatal(s)
	}
}

type histHereAPI struct{ historyAPI }

func (h *histHereAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/history/migrations" {
		return json.Unmarshal([]byte(`{"ok":true,"migrations":[{"id":"x1","name":"FS01","agentId":"a3","jobId":"j3"},{"id":"x2","name":"WEB01","planId":"p1","vmId":"v1"}]}`), out)
	}
	return h.historyAPI.Get(ctx, path, out)
}

// History opens at the row chosen by hand, and a row without a history shows
// none (rule 607).
func TestHistoryOpensAtTheChosenRow(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := []JobRow{
		{Key: "job:a3|j3", Kind: "job", Agent: "a3", Job: "j3", Name: "FS01", State: "insync", Percent: -1},
		{Key: "job:a3|j9", Kind: "job", Agent: "a3", Job: "j9", Name: "NEW01", State: "insync", Percent: -1},
		{Key: "plan:p1|v1", Kind: "plan", Plan: "p1", VM: "v1", Name: "WEB01", State: "insync", Percent: -1}}
	j := NewJobs(&histHereAPI{historyAPI{fakeAPI: fakeAPI{rows: rows}}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	open := func() string {
		h := j.openHistoryHere()
		q.drain(func() bool { return h.loaded })
		return h.list.Selected
	}
	if s := open(); s != "" {
		t.Fatal("nothing chosen yet", s)
	}
	for key, want := range map[string]string{"job:a3|j3": "x1", "job:a3|j9": "", "plan:p1|v1": "x2"} {
		j.list.OnSelect(key)
		if s := open(); s != want {
			t.Fatal(key, s, want)
		}
	}
	// A row that the filter hides no longer counts.
	j.list.OnSelect("plan:p1|v1")
	j.keys = j.keys[:0]
	if s := open(); s != "" {
		t.Fatal("hidden row", s)
	}
}
