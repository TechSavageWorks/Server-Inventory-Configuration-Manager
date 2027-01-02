package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// While a finished roll back cleans up the new VM, the headline says that the
// old VM runs again (rule 613).
func TestRollBackCleanUpHeadline(t *testing.T) {
	rb := &RBRecord{State: "running", Steps: []RBStep{{Key: "start", Title: "Start the old VM", State: "running"}}}
	if _, head, short := acHead(nil, "HV02", nil, rb); head != "Rolling back to the old VM: the new VM is turned off first." || short != "Rolling back" {
		t.Fatal(head, short)
	}
	rb.Steps[0].State = "ok"
	rb.Steps = append(rb.Steps, RBStep{Key: "cleanup", Title: "The old VM runs again; cleaning up the new one", State: "running"})
	if tone, head, _ := acHead(nil, "HV02", nil, rb); head != "The old VM runs again; cleaning up the new one." || tone != "warning" {
		t.Fatal(tone, head)
	}
}

// Every heading of the details' tables stands above its cells, in normal
// letters, and the tables sort as the page's do.
func TestDirectoryTablesLineUp(t *testing.T) {
	nativeuitest.LoadIcons(t)
	ad := `{"result":{"kind":"ad","ad":{"domain":"corp.example.com","dcs":[{"name":"DC01-WITH-A-LONG-NAME","os":"Windows Server 2019 Standard","site":"Main","gc":true},{"name":"DC02","os":"Windows Server 2016","site":"Branch office","replication":[{"partner":"DC01","result":8456,"failures":3}]}]}}}`
	api := newDxAPI()
	api.get["/api/directory?id=ad1"] = ad
	d := NewDirectory(api)
	q := make(uiThread, 64)
	d.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	u.Resize(ui.Size{W: 1440, H: 900})
	go d.load()
	q.drain(func() bool { return d.results["ad1|2026-12-21T09:00:00Z"] != nil })
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1440, H: 900}, "directory-dcs")
	tb := findWidget[*vmTableW](d)
	if tb == nil || strings.Join(tb.Cols.Heads, "|") != "Name|Windows|Site|Global catalog|Replication" || tb.Cols.NoSort || shownText(tb.cells[1][4]) != "1 failing" {
		t.Fatal("the domain controllers' table")
	}

	offer := &DxOffer{ID: "stale", Title: "Turn off unused accounts", Say: "Turns off the ticked accounts."}
	if err := json.Unmarshal([]byte(`{"items":[{"key":"a","label":"olduser","detail":"Jun 1, 2026"},{"key":"b","label":"temp-account-2","detail":"Never"}]}`), offer); err != nil {
		t.Fatal(err)
	}
	d.openFix(d.rows[0], offer, nil)
	u.Layout()
	u.Resize(ui.Size{W: 1440, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1440, H: 900}, "directory-fix")
}

// Nothing is cut off in an 800x600 window: Discovery Servers scrolls to its
// list, and Directory and Exchange with nothing read keeps its details and
// its count in view while the empty list scrolls.
func TestSmallWindowDiscovery(t *testing.T) {
	nativeuitest.LoadIcons(t)
	size := ui.Size{W: 744, H: 449} // the room for a tool there

	api := newDiscAPI()
	api.get["/api/remotediscovery"], api.get["/api/state"] = rdViewJSON, collStateJSON
	s := NewServers(api)
	q := make(uiThread, 64)
	s.SetPost(q.post, func() {})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(size)
	go s.List.load()
	q.drain(func() bool { return s.List.view != nil && s.List.local != nil })
	u.Layout()
	nativeuitest.Render(t, u, size, "small-servers")
	if l := s.List.list; l.Bounds.H < l.RowH*2 {
		t.Error("the server list is cut to", l.Bounds.H)
	}

	d := NewDirectory(newDxAPI())
	d.answered = true
	d.render()
	u = ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	u.Resize(size)
	u.Layout()
	nativeuitest.Render(t, u, size, "small-directory")
	if d.count.Bounds.Bottom() > size.H || d.pane.Bounds.H < 60 || d.list.Bounds.H < 60 {
		t.Error("cut off", d.list.Bounds, d.pane.Bounds, d.count.Bounds)
	}
	card, y := d.list.EmptyCard, d.list.EmptyCard.Base().Bounds.Y
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: d.list.Bounds.X + 30, Y: d.list.Bounds.Bottom() - 20}, Wheel: -20})
	u.Layout()
	nativeuitest.Render(t, u, size, "small-directory-end")
	if b := card.Base().Bounds; b.Y >= y || b.Bottom() > d.list.Bounds.Bottom() {
		t.Error("the empty list does not scroll to its end", b, d.list.Bounds)
	}
}

// Without a chosen server, Jobs opens the first one that needs a person, one
// rolled back included (asPaneRender).
func TestJobsOpensARolledBackServerFirst(t *testing.T) {
	rows := sampleRows()
	j := NewJobs(&fakeAPI{rows: rows})
	q := make(uiThread, 64)
	j.Post = q.post
	go j.load()
	q.drain(func() bool { return len(j.keys) > 0 })
	order := []string{}
	for _, x := range j.list.Order() {
		if !ui.IsGroupRow(x) {
			order = append(order, x)
		}
		r := j.byKey[x]
		r.State = "ready"
		j.byKey[x] = r
	}
	// Two rows need a person: the first by wave and name opens, not the one
	// its plan's place in the list puts first.
	first, last := order[0], order[len(order)-1]
	r := j.byKey[first]
	r.State = "failed"
	j.byKey[first] = r
	r = j.byKey[last]
	r.RolledBack = &PlanRollback{At: "2026-12-21T09:00:00Z"}
	j.byKey[last] = r
	j.keys = append([]string{last}, first)
	if got := j.firstPick(); got != last {
		t.Fatal(got, last)
	}
}

// A cutover that stopped before the shutdown isn't a failed VM in the plan's
// words, and skipped actions get no green mark.
func TestStoppedCutoversInAPlansWords(t *testing.T) {
	for want, s := range map[string]PlanSummary{
		"Cutover stopped":       {Failed: 1, Stopped: 1},
		"Cutover did not start": {Failed: 1, NotStarted: 1},
		"1 failed, 2 cutovers stopped, 1 cutover did not start": {Failed: 4, Stopped: 2, NotStarted: 1},
	} {
		if got, tone := PlanState(s, false); got != want || tone != "failed" {
			t.Errorf("%q, not %q", got, want)
		}
	}
	one := PlanAdvice(Plan{Summary: PlanSummary{Total: 2, Failed: 1, Stopped: 1}}, time.Now())
	two := PlanAdvice(Plan{Summary: PlanSummary{Total: 2, Failed: 2, Stopped: 2}}, time.Now())
	if one != "A cutover stopped before the old VM was shut down, so the old VM keeps running. Read the message under it, choose Sync now, then cut over again." || !strings.HasPrefix(two, "2 cutovers stopped") {
		t.Error(one, two)
	}
}
