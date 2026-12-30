package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The list grouped by plan (rule 207, asDrawGrouped): headings in the plans'
// order with their progress and buttons, and rows of no plan last.
func TestJobsPlanHeadings(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := sampleRows()
	for i := range rows {
		switch i {
		case 0, 2:
			rows[i].Group = "g1"
			rows[i].Actions = []string{"resume"}
		case 1:
			rows[i].Group = "p1"
			rows[i].Actions = []string{"sync", "pause"}
		default:
			rows[i].Group = ""
		}
	}
	api := &fakeAPI{rows: rows}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	st := &JobsState{OK: true, Rows: rows}
	st.Summary.Plans = []JobsPlan{
		{ID: "p1", Name: "Branch wave", Kind: "migration", Count: 3, Done: 1, Worst: "failed"},
		{ID: "p2", Name: "Empty wave", Kind: "migration"},
		{ID: "g1", Name: "File servers", Kind: "replication", Count: 2, Done: 2, Worst: "paused"},
		{ID: "g2", Name: "Later", Kind: "replication"},
	}
	j.SetState(st)
	j.refresh()
	u.Layout()
	heads := func() (out []string) {
		for _, k := range j.list.Order() {
			if ui.IsGroupRow(k) {
				out = append(out, k[strings.Index(k, ":")+1:])
			}
		}
		return
	}
	if got := strings.Join(heads(), ","); got != "p1,g1,g2," {
		t.Fatalf("headings %q", got)
	}
	if ui.IsGroupRow(j.list.Selected) || j.list.Selected == "" {
		t.Fatalf("a heading was picked: %q", j.list.Selected)
	}
	words := func(id string) string {
		var out []string
		ui.Walk(j.planHead(id), func(w ui.Widget) bool {
			switch v := w.(type) {
			case *ui.Label:
				out = append(out, v.Text)
			case *ui.Chip:
				out = append(out, v.Text)
			case *ui.Button:
				s := v.Text
				if v.Disabled {
					s += " (off)"
				}
				out = append(out, s)
			}
			return true
		})
		return strings.Join(out, "|")
	}
	for id, want := range map[string]string{
		"p1": "Branch wave|Migration plan|1 of 3 cut over|Failed|Select|Sync plan|Pause plan|Open plan",
		"g1": "File servers|Replication plan|2 of 2 cut over|Paused|Select|Sync plan (off)|Resume plan|Delete plan…",
		"g2": "Later|Replication plan|Empty|Sync plan (off)|Pause plan (off)|Delete plan…",
		"":   "Not in a plan|Jobs and servers no plan holds yet. Select servers, jobs or tasks and use Add to plan…|Select",
	} {
		if got := words(id); got != want {
			t.Errorf("%q:\n got %s\nwant %s", id, got, want)
		}
	}
	if j.planHead("p1") != j.planHead("p1") {
		t.Error("the heading is made again although nothing changed")
	}
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 900})

	// A filter that hides a row doesn't leave it out of Resume plan.
	j.text = strings.ToLower(j.planRows("g1")[0].Name)
	j.refresh()
	if n := len(j.planRows("g1")); n != 1 {
		t.Fatalf("the filter shows %d rows", n)
	}
	u.Layout()
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 900})

	// A real press on Resume plan posts the plan's rows.
	b := findButton(j.planHead("g1"), "Resume plan")
	at := ui.Point{X: b.Bounds.X + 5, Y: b.Bounds.Y + 5}
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: at, Button: ui.ButtonLeft, Clicks: 1})
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Pos: at, Button: ui.ButtonLeft, Clicks: 1})
	q.drain(func() bool { return !j.busy })
	api.mu.Lock()
	last := api.posts[len(api.posts)-1]
	api.mu.Unlock()
	if last["action"] != "resume" || len(last["keys"].([]any)) != 2 {
		t.Fatalf("posted %v", last)
	}

	j.text = ""
	j.refresh()
	findButton(j.planHead("g1"), "Select").OnClick()
	if n := len(j.ticked()); n != 2 {
		t.Fatalf("%d ticked", n)
	}

	// Deleting asks first and names the plan.
	findButton(j.planHead("g2"), "Delete plan…").OnClick()
	u.Layout()
	d := u.Overlays()[len(u.Overlays())-1].Widget
	run := findButton(d, "Delete plan")
	if run == nil || !run.Disabled {
		t.Fatal("Delete plan waits for the confirmation")
	}
	tick := findWidget[*ui.ConfirmTick](d)
	if tick == nil || !strings.Contains(tick.Text, "I understand the plan Later is deleted") {
		t.Fatalf("tick %+v", tick)
	}
	tick.Checked = true
	tick.OnChange(true)
	run.OnClick()
	q.drain(func() bool {
		api.mu.Lock()
		defer api.mu.Unlock()
		return api.posts[len(api.posts)-1]["action"] == "deleteplan"
	})
	last = api.posts[len(api.posts)-1]
	if last["plan"] != "g2" || last["confirm"] != "Later" {
		t.Fatalf("posted %v", last)
	}

	// A filter hides the plans without rows.
	j.SetState(st) // the answers above came without plans
	j.text = strings.ToLower(j.byKey[rows[1].Key].Name)
	j.refresh()
	if got := strings.Join(heads(), ","); strings.Contains(got, "g2") || !strings.Contains(got, "p1") {
		t.Fatalf("filtered headings %q", got)
	}
}

func TestJobsPlansPreview(t *testing.T) {
	rows := sampleRows()
	for i := range rows {
		rows[i].Group = []string{"p1", "g1", ""}[i%3]
	}
	for _, d := range []bool{false, true} {
		th, name := ui.Light, "jobs-plans"
		if d {
			th, name = ui.Dark, "jobs-plans-dark"
		}
		j := NewJobs(&fakeAPI{rows: rows})
		st := &JobsState{OK: true, Rows: rows}
		st.Summary.Plans = []JobsPlan{{ID: "p1", Name: "Branch wave", Kind: "migration", Count: 3, Done: 1, Worst: "failed"}, {ID: "g1", Name: "File servers", Kind: "replication", Count: 2, Worst: "insync"}}
		j.SetState(st)
		j.refresh()
		u := ui.NewUI(th, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1306, H: 700})
		u.Layout()
		nativeuitest.Render(t, u, ui.Size{W: 1306, H: 700}, name)
	}
}
