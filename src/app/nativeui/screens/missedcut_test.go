package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

const missedText = "The cutover scheduled for 12/20/2026 6:00 PM was not started: the application was closed, or the migration was paused or could not run at that time. Nothing was stopped."

func TestMissedAndOldVMRows(t *testing.T) {
	loadCatalog(t)
	was, motion := ui.ConfirmStyle, ui.Motion
	ui.ConfirmStyle, ui.Motion = "tick", &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.ConfirmStyle, ui.Motion = was, motion }()
	rows := []JobRow{
		{Key: "plan:p1|vm-8", Kind: "plan", Plan: "p1", VM: "vm-8", Name: "APP09", State: "ready", StateText: "In sync", Percent: -1, Seeded: true, Reason: missedText, CutoverMissed: missedText, Actions: []string{"resumecutover", "cancelcutover"}},
		{Key: "job:a1|j1", Kind: "job", Agent: "a1", Job: "j1", Name: "FS01", State: "cutover", StateText: "Cut over", Percent: -1, OldVM: "FS01-old", OldVMFix: "Disconnect and rename the old VM", Actions: []string{"oldvm"}},
	}
	api := &fakeAPI{rows: rows}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	press := func(key, label string, cut bool) map[string]any {
		t.Helper()
		j.list.Selected = key
		j.showPane()
		txt, run := j.rowFix(j.row(key))
		if txt != label {
			t.Fatalf("%s: fix %q", key, txt)
		}
		n := len(api.posted())
		run()
		c := j.planConfirmLast
		if c.tick.Hidden == cut || c.run.Disabled != cut || len(api.posted()) != n {
			t.Fatalf("cutover %v: box hidden %v, button off %v", cut, c.tick.Hidden, c.run.Disabled)
		}
		if cut {
			c.run.OnClick()
			if len(api.posted()) != n {
				t.Fatal("a cutover started without the box")
			}
			c.tick.Checked = true
			c.tick.OnChange(true)
		}
		c.run.OnClick()
		q.drain(func() bool { return len(api.posted()) > n })
		return api.posted()[n]
	}
	if p := press("plan:p1|vm-8", "Cut over now…", true); p["action"] != "resumecutover" || p["confirm"] != "1" {
		t.Fatal(p)
	}
	found := false
	for _, g := range j.tasks.Groups {
		for _, k := range g.Tasks {
			found = found || k.Text == "Clear the missed time"
		}
	}
	if !found {
		t.Fatal("no Clear the missed time")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "missed-jobs")
	if p := press("job:a1|j1", "Disconnect and rename the old VM", false); p["action"] != "oldvm" || p["keys"].([]any)[0] != "job:a1|j1" {
		t.Fatal(p)
	}
}

// Sync now stays, off with the reason, while a job is paused or a round runs
// (rule 413).
func TestSyncNowKeepsItsPlace(t *testing.T) {
	rows := []JobRow{
		{Key: "plan:p1|a", Kind: "plan", Plan: "p1", Name: "A", State: "paused", StateText: "Paused", Percent: -1, Actions: []string{"resume"}},
		{Key: "plan:p1|b", Kind: "plan", Plan: "p1", Name: "B", State: "syncing", StateText: "Syncing", Percent: 10, Actions: []string{"pause"}},
		{Key: "plan:p1|c", Kind: "plan", Plan: "p1", Name: "C", State: "insync", StateText: "In sync", Percent: -1, Actions: []string{"sync", "pause"}},
		{Key: "plan:p1|d", Kind: "plan", Plan: "p1", Name: "D", State: "cutover", StateText: "Cut over", Percent: -1},
	}
	j := NewJobs(&fakeAPI{rows: rows})
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	for key, want := range map[string]string{"plan:p1|a": "Paused. Press Resume first.", "plan:p1|b": syncOffWhy(false), "plan:p1|c": "Copies the changes of C now", "plan:p1|d": ""} {
		j.list.Selected = key
		j.showPane()
		got := ""
		for _, g := range j.tasks.Groups {
			for _, k := range g.Tasks {
				if k.Text == "Sync now" {
					got = k.Tooltip
					if k.Disabled != (key != "plan:p1|c") {
						t.Fatal(key, "Disabled", k.Disabled)
					}
				}
			}
		}
		if got != want {
			t.Fatalf("%s: %q", key, got)
		}
	}
}

func TestMissedPlanHint(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local)
	v := PlanVMMore{State: "ready", Seeded: true, CutoverMissed: "2026-12-20T18:00:00Z"}
	if h, tone, title := PlanRowHint(v, nil, nil, now); !strings.HasPrefix(h, "Cutover missed ") || tone != "warn" || !strings.Contains(title, "Nothing was stopped.") {
		t.Fatal(h, tone, title)
	}
	for _, x := range []PlanVMMore{{State: "done", CutoverMissed: v.CutoverMissed}, {State: "cutting", CutoverMissed: v.CutoverMissed}, {State: "ready", CutoverMissed: v.CutoverMissed, CutoverAt: "2026-12-22T18:00:00Z"}, {State: "ready", CutoverMissed: "0001-01-01T00:00:00Z"}} {
		if x.missed() {
			t.Fatalf("missed: %+v", x)
		}
	}
}

func TestSqlMissedCutover(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	s, api, u, q := newSqTest(t, `"plans":[{"id":"s1","name":"SQL01 to SQL02","source":{"server":"SQL01"},"target":{"server":"SQL02"},"syncMinutes":15,"databases":[
{"name":"Finance","method":"logship","wave":1,"state":"ready","seeded":"2026-12-20T14:00:00Z","cutoverAt":"2026-12-22T18:00:00Z"},
{"name":"Orders","method":"dag","wave":1,"state":"ready","seeded":"2026-12-20T14:00:00Z","cutoverMissed":"2026-12-20T18:00:00Z","facts":{"ag":"AG1"}},
{"name":"Stock","method":"dag","wave":1,"state":"ready","seeded":"2026-12-20T14:00:00Z","facts":{"ag":"AG1"}}]}]`)
	if s.paneKey != "s1|Orders" {
		t.Fatalf("pane %q", s.paneKey)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "missed-sql")
	_ = nativeuitest.SVG(u, ui.Size{W: 1366, H: 900})
	// Clear forgets the time without a question.
	findButtonUI(u, "Clear the missed time").OnClick()
	q.drain(func() bool { return api.last("/api/sql/action") != nil })
	if r := api.last("/api/sql/action"); r["action"] != "unschedule" || r["names"].([]any)[0] != "Orders" {
		t.Fatal(r)
	}
	// Cut over now takes the whole availability group.
	findButtonUI(u, "Cut over now…").OnClick()
	if got := s.planChosen(s.state.plan("s1")); strings.Join(got, ",") != "Orders,Stock" || s.cutTick == nil {
		t.Fatal(got)
	}
	acts := s.dbActions(s.state.plan("s1"), s.state.plan("s1").Databases[:1], false, false)
	found := false
	for _, a := range acts {
		found = found || a.Label == "Cancel scheduled cutover"
	}
	if !found {
		t.Fatal("no Cancel scheduled cutover")
	}
}
