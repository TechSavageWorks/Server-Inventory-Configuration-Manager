package screens

import (
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func newDockTest(t *testing.T) (*Jobs, *fakeAPI, *ui.UI, uiThread) {
	t.Helper()
	nativeuitest.LoadIcons(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	t.Cleanup(func() { ui.Motion.Setting = was })
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	j.Now = func() time.Time { return time.Date(2026, 12, 21, 11, 10, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	go j.load()
	q.drain(func() bool { return j.state != nil })
	j.stop = make(chan struct{}) // the screen shows
	u.Layout()
	return j, api, u, q
}

func TestBulkResultsRow(t *testing.T) {
	j, _, u, _ := newDockTest(t)
	if j.dock.count.Text != "No servers selected." || !j.dock.line.Hidden {
		t.Fatalf("count %q line hidden %v", j.dock.count.Text, j.dock.line.Hidden)
	}
	r1, r2 := j.state.Rows[0], j.state.Rows[1]
	j.state.Bulk = &JobsBulk{Action: "cutover", Total: 2}
	j.syncDock()
	if !j.dock.line.Hidden {
		t.Fatal("an old action shows although nothing was pressed here")
	}
	// Running shows on its own, with Stop.
	j.bulkStarted("cutover", []string{r2.Key, r1.Key})
	j.state.Bulk.Running = true
	j.state.Bulk.Results = []JobsBulkResult{{Key: r1.Key, Name: r1.Name, OK: true, Text: "Cutover started."}}
	j.refresh()
	j.tellRefused()
	if j.dock.line.Hidden || j.dock.stop.Hidden || j.dock.text.Text != "Cut over: 1 of 2 done" || j.dock.bar.Pct != 50 || j.dock.open {
		t.Fatalf("text %q pct %d open %v", j.dock.text.Text, j.dock.bar.Pct, j.dock.open)
	}
	// It ends with one refused server: the results open by themselves, once.
	j.state.Bulk.Running = false
	j.state.Bulk.Results = append(j.state.Bulk.Results, JobsBulkResult{Key: r2.Key, Name: r2.Name, Text: "The old server did not answer. Nothing was stopped."})
	j.refresh()
	j.tellRefused()
	u.Layout()
	if !j.dock.open || j.dock.results.Title != "Cut over: 1 of 2 started, 1 not" || !j.dock.stop.Hidden || len(j.dock.resultsBox.Children) != 2 {
		t.Fatalf("open %v text %q", j.dock.open, j.dock.text.Text)
	}
	if !hasText(j.dock.resultsBox.Children[0], "• "+r2.Name+":") {
		t.Fatal("the refused server is not first")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-results")
	j.dock.results.Close()
	if j.dock.open {
		t.Fatal("still open after Close")
	}
	j.tellRefused()
	if j.dock.open {
		t.Fatal("the results opened twice for one press")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-dock")
	u.Resize(ui.Size{W: 1024, H: 768})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "jobs-dock-1024")
	if j.dock.line.Bounds.Right() > j.Bounds.Right() {
		t.Fatal("the row runs past the window")
	}
}

func TestAMissedCutoverInJobs(t *testing.T) {
	r := JobRow{Name: "FS01", CutoverMissed: "The cutover scheduled for today 3:00 AM started and then stopped: the target restarted."}
	if text, tone := RowHint(r); text != "Scheduled cutover stopped" || tone != "warn" || needTitle(r) != r.CutoverMissed || !NeedsYou(r) {
		t.Fatalf("hint %q %q", text, tone)
	}
	r.CutoverMissed = "The cutover scheduled for today 3:00 AM was not started: the old server is off."
	if text, _ := RowHint(r); text != "Scheduled cutover not started" {
		t.Fatalf("hint %q", text)
	}
}

// Sync now and Test failover only ask for the round or the test (rule 567).
func TestSyncAndTestSayStarted(t *testing.T) {
	for action, want := range map[string]string{"sync": "Sync now: 1 of 1 started", "test": "Test failover: 1 of 1 started", "pause": "Pause: 1 of 1 done"} {
		b := &JobsBulk{Action: action, Total: 1, Results: []JobsBulkResult{{Key: "a", OK: true}}}
		if text, _, tone := bulkState(b); text != want || tone != "good" {
			t.Errorf("%s: %q, %s", action, text, tone)
		}
	}
}
