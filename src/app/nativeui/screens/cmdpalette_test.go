package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestCmdResults(t *testing.T) {
	nav := &CmdNav{}
	all := nav.Catalog()
	// With nothing typed: up to 5 Actions, then 8 Tools (no live groups).
	got := CmdResults(all, "")
	if len(got) != 13 || got[0].Group != CmdActions || got[4].Group != CmdActions || got[5].Group != CmdTools {
		t.Fatalf("%d %+v", len(got), got[0])
	}
	if got[0].Title != "Start a new migration" || got[5].Title != "Discovery › Servers" {
		t.Fatal(got[0].Title, got[5].Title)
	}
	// An exact title beats a prefix, a prefix beats a match inside.
	got = CmdResults(all, "roll back")
	if len(got) == 0 || got[0].Title != "Roll back" {
		t.Fatalf("%+v", got)
	}
	got = CmdResults(all, "  JOBS ")
	if got[0].Title != "Jobs" {
		t.Fatal(got[0].Title)
	}
	// Every term must match somewhere.
	if got := CmdResults(all, "acronis rmm"); len(got) != 1 || got[0].Title != "Backups and identity" {
		t.Fatalf("%+v", got)
	}
	if got := CmdResults(all, "zzzz"); len(got) != 0 {
		t.Fatal(got)
	}
	if CmdCountText(1) != "1 match" || CmdCountText(3) != "3 matches" {
		t.Fatal(CmdCountText(1))
	}
}

func TestCmdPalette(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	nativeuitest.LoadIcons(t)
	for _, it := range (&CmdNav{}).Catalog() {
		if ui.Icons[it.Icon] == "" {
			t.Errorf("%s: no icon %q", it.Title, it.Icon)
		}
	}
	j := NewJobs(&fakeAPI{rows: sampleRows()})
	j.SetState(&JobsState{OK: true, Rows: sampleRows()})
	j.state.Summary.Plans = append(j.state.Summary.Plans, struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	}{"p1", "Branch office", "migration"})
	var went []string
	acted := ""
	nav := &CmdNav{Jobs: j,
		Go:  func(area, tool string) { went = append(went, area+"/"+tool) },
		Act: map[string]func(){"helpAbout": func() { acted = "about" }},
		Now: func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) },
	}
	root := ui.VBox(0)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), root)
	u.Resize(ui.Size{W: 1366, H: 768})
	p := nav.Open(&u.Ctx, nil)
	if again := nav.Open(&u.Ctx, p); again != p {
		t.Fatal("a second palette opened")
	}
	if p.Active() != 0 || p.Items()[0].Group != CmdActions {
		t.Fatal(p.Active(), p.Items()[0])
	}
	var groups []string
	for _, it := range p.Items() {
		if len(groups) == 0 || groups[len(groups)-1] != it.Group {
			groups = append(groups, it.Group)
		}
	}
	if strings.Join(groups, ",") != "Actions,Plans & Jobs,Tools" {
		t.Fatal(groups)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "cmdpalette")

	// Typing narrows and regroups; Down moves; Enter opens.
	p.SetQuery("dc01")
	if len(p.Items()) != 1 || p.Items()[0].Title != "DC01" || p.Items()[0].Hint != "Open in Jobs" {
		t.Fatalf("%+v", p.Items())
	}
	p.SetQuery("migration")
	n := len(p.Items())
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyArrowDown})
	if p.Active() != 1 {
		t.Fatal(p.Active())
	}
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyArrowUp})
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyArrowUp})
	if p.Active() != n-1 {
		t.Fatal("Up from the first should wrap to the last", p.Active(), n)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "cmdpalette-search")
	p.SetQuery("branch office")
	if p.Items()[0].Title != "Branch office" || p.Items()[0].Group != CmdPlans {
		t.Fatalf("%+v", p.Items()[0])
	}
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEnter})
	if p.Open() || len(went) != 1 || went[0] != "migration/servers" {
		t.Fatal(p.Open(), went)
	}
	if j.openFor == nil || j.openFor.Plan != "p1" {
		t.Fatalf("%+v", j.openFor)
	}

	// An action runs through the app menu's actions; Escape and Ctrl+K close.
	p = nav.Open(&u.Ctx, p)
	p.SetQuery("about server")
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEnter})
	if acted != "about" {
		t.Fatal(acted)
	}
	p = nav.Open(&u.Ctx, p)
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEscape})
	if p.Open() || len(u.Overlays()) != 0 {
		t.Fatal("Escape left it open")
	}
	p = nav.Open(&u.Ctx, p)
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.Key('K'), Mods: ui.ModCtrl})
	if p.Open() {
		t.Fatal("Ctrl+K left it open")
	}
	// No match.
	p = nav.Open(&u.Ctx, p)
	p.SetQuery("zzzz")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "cmdpalette-empty")
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEnter})
	if !p.Open() {
		t.Fatal("Enter with no match closed it")
	}
}
