package screens

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// repAreaAPI answers the Reports area's routes with fictional reports.
type repAreaAPI struct {
	placeAPI
	smu    sync.Mutex
	loaded bool
	html   string
}

const repLibJSON = `{"root":"D:\\Output\\Status-Reports","truncated":false,"reports":[
 {"id":"a1","title":"Server inventory","group":"server","groupLabel":"Server inventories","server":"HV01","modifiedAt":"2026-12-21T09:14:00Z","folder":"D:\\Output\\HV01","htmlPath":"D:\\Output\\HV01\\report.html","wordPath":"D:\\Output\\HV01\\report.docx","pdfPath":"D:\\Output\\HV01\\report.pdf"},
 {"id":"a2","title":"Discovery and readiness","group":"discovery","groupLabel":"Discovery and readiness","server":"VC01","modifiedAt":"2026-12-20T16:02:00Z","folder":"D:\\Output\\VC01","htmlPath":"D:\\Output\\VC01\\discovery.html"},
 {"id":"a3","title":"Migration status","group":"migration","groupLabel":"Migration and operations","server":"","modifiedAt":"2026-12-19T22:40:00Z","folder":"D:\\Output\\Status-Reports","pdfPath":"D:\\Output\\Status-Reports\\Migration status.pdf"}]}`

func (r *repAreaAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/state":
		r.smu.Lock()
		defer r.smu.Unlock()
		st := map[string]any{"ui": map[string]any{"confirmStyle": "tick"}}
		if r.loaded {
			st["loadedReportAvailable"] = true
			st["loadedReportPath"] = `D:\Output\HV01\report.html`
			st["loadedReportDocxPath"] = `D:\Output\HV01\report.docx`
			st["loadedReportName"] = "HV01 server inventory"
			st["loadedReportSerial"] = 1
		}
		b, _ := json.Marshal(st)
		return json.Unmarshal(b, out)
	case "/api/reports/list":
		return json.Unmarshal([]byte(repLibJSON), out)
	}
	return r.placeAPI.Get(ctx, path, out)
}

func (r *repAreaAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/servers/report" {
		return json.Unmarshal([]byte(reportListJSON), out)
	}
	if path == "/api/reports/open" {
		r.fakeAPI.Post(ctx, path, body, nil)
		r.smu.Lock()
		r.loaded = true
		r.smu.Unlock()
		return json.Unmarshal([]byte(`{"ok":true,"mode":"viewer","loaded":true}`), out)
	}
	return r.placeAPI.Post(ctx, path, body, out)
}

func (r *repAreaAPI) Stream(_ context.Context, method, path string, _ any) (io.ReadCloser, error) {
	if method != "GET" || !strings.HasPrefix(path, "/report/current?serial=") {
		return nil, io.ErrUnexpectedEOF
	}
	return io.NopCloser(strings.NewReader(r.html)), nil
}

func TestReportsArea(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	// The demo report is the fictional HV01 inventory the public demo shows.
	html, err := os.ReadFile("../../../../docs/demo/report.html")
	if err != nil {
		t.Fatal(err)
	}
	api := &repAreaAPI{placeAPI: placeAPI{place: map[string]any{}}, html: string(html)}
	places := NewPlaces(api)
	places.After = func(_ time.Duration, f func()) { f() }
	if err := places.Load(); err != nil {
		t.Fatal(err)
	}
	a := NewReportsArea(api, places)
	q := make(uiThread, 64)
	a.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), a)
	u.Resize(ui.Size{W: 1366, H: 768})
	a.loadLib(false)
	go a.load()
	q.drain(func() bool { return a.lib.loaded && a.state != nil })
	u.Layout()
	if a.reader != nil || a.viewerOpen || a.libPane.status != `Saved in D:\Output\Status-Reports` {
		t.Fatalf("empty: %v %v %q", a.reader != nil, a.viewerOpen, a.libPane.status)
	}
	if got := len(a.libPane.shown()); got != 3 {
		t.Fatal("library rows", got)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-empty")
	// Small windows: the library's buttons and the empty state stay whole.
	for _, size := range []ui.Size{{W: 740, H: 497}, {W: 964, H: 636}} {
		u.Resize(size)
		u.Layout()
		p := a.libPane
		if w := ui.MeasureOf(&u.Ctx, p.genB, ui.Size{W: 400, H: 28}).W; p.genB.Bounds.W < w || p.openB.Bounds.Y == p.genB.Bounds.Y {
			t.Fatalf("%v: Generate reports is %v of %v wide", size, p.genB.Bounds.W, w)
		}
		if a.empty.Bounds.Bottom() > a.Bounds.Bottom()-8 {
			t.Fatalf("%v: the empty state ends at %v", size, a.empty.Bounds.Bottom())
		}
	}
	u.Resize(ui.Size{W: 1366, H: 768})

	// Opening a saved report loads it into the viewer and reads it.
	a.openItem(a.lib.reports[0])
	q.drain(func() bool { return a.reader != nil })
	if a.reader == nil || !a.viewerOpen || a.name.Text == "" {
		t.Fatalf("viewer: %v %v %q", a.reader != nil, a.viewerOpen, a.name.Text)
	}
	if n := len(a.reader.Doc.Sections); n < 10 {
		t.Fatal("sections", n)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-viewer")

	// Search finds matches across sections and steps through them.
	a.search.SetValue("windows")
	a.searchEnter()
	if !strings.HasPrefix(a.sStatus.Text, "Match 1 of ") {
		t.Fatal(a.sStatus.Text)
	}
	a.searchEnter()
	if !strings.HasPrefix(a.sStatus.Text, "Match 2 of ") {
		t.Fatal(a.sStatus.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-search")
	a.search.SetValue("no-such-text-anywhere")
	a.doSearch()
	if a.sStatus.Text != `No matches for "no-such-text-anywhere".` {
		t.Fatal(a.sStatus.Text)
	}
	a.clearSearch(false)
	if a.sStatus.Text != "Search the complete loaded report." || a.search.Value != "" {
		t.Fatal(a.sStatus.Text)
	}

	// The library folds away and the choice is remembered.
	a.setCollapsed(true)
	api.mu.Lock()
	kept := api.place["repLibCollapsed"]
	api.mu.Unlock()
	if kept != true {
		t.Fatal("collapsed not kept", kept)
	}
	u.Resize(ui.Size{W: 1024, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "reports-collapsed")
	a.setCollapsed(false)

	// Generate reports hosts the Write reports wizard.
	a.SetView("generate")
	q.drain(func() bool { return a.gen.list != nil })
	if a.View != "generate" || a.genCard.Hidden {
		t.Fatal("generate view")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-generate")
	u.Resize(ui.Size{W: 800, H: 600})
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "reports-generate-800")
}

func TestParseReportSmall(t *testing.T) {
	doc := ParseReport(`<html><head><title>T</title><style>p{}</style></head><body>
<header><h1>APP01</h1><p class="subtitle">Collected by EXAMPLE\admin</p></header>
<nav><button data-section="s1">01. Overview</button><button data-section="s2">02. Disks</button></nav>
<section id="s1"><h2>01. Overview</h2><p>Windows Server 2012 R2 runs here.</p>
<div class="kv"><span class="label">Domain</span><span class="value">example.com</span></div></section>
<section id="s2"><h2>02. Disks</h2><table><thead><tr><th>Drive</th><th>Size</th></tr></thead>
<tbody><tr><td>C:</td><td>80 GB</td></tr><tr><td>D:</td><td>500 GB</td></tr></tbody></table></section>
<script>var x = "<section>";</script></body></html>`)
	if doc.Title != "APP01" || len(doc.Sections) != 2 {
		t.Fatalf("%q %d", doc.Title, len(doc.Sections))
	}
	if doc.Sections[0].Title != "Overview" || doc.Sections[1].Number != "02" {
		t.Fatalf("%+v", doc.Sections[0])
	}
	var tbl *RBlock
	for i := range doc.Sections[1].Blocks {
		if doc.Sections[1].Blocks[i].Kind == "table" {
			tbl = &doc.Sections[1].Blocks[i]
		}
	}
	if tbl == nil || len(tbl.Columns) != 2 || len(tbl.Rows) != 2 || tbl.Rows[1][1] != "500 GB" {
		t.Fatalf("table %+v", tbl)
	}
	if m := doc.Search("500 gb"); len(m) != 1 || m[0].Section != 1 || m[0].Row != 1 {
		t.Fatalf("search %+v", m)
	}
}
