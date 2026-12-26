package screens

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// historyAPI answers the history routes with fictional migrations, and
// the Jobs routes through fakeAPI.
type historyAPI struct {
	fakeAPI
	keys []string
}

const historyJSON = `{"ok":true,
"summary":{"totalSyncs":31,"totalActiveSeconds":19800,"totalDriveSeconds":30600,"migrationsWithErrors":1},
"migrations":[
 {"id":"agent:a1","kind":"agent","name":"FS01","source":"FS01","target":"HV-LAB01","state":"active","lastSyncAt":"2026-12-21T08:10:00Z","totalActiveSeconds":4680,"totalDriveSeconds":7140,"totalWallSeconds":90000,"syncCount":18,"errorCount":0},
 {"id":"volsync:v2","kind":"volsync","name":"APP02","source":"APP02","target":"APP02-NEW","state":"failed","lastSyncAt":"2026-12-21T07:40:00Z","totalActiveSeconds":9000,"totalDriveSeconds":15000,"syncCount":9,"failedSyncCount":2,"errorCount":3},
 {"id":"vmplan:p3","kind":"vmplan","name":"SQL01","source":"esx-lab.example.com","target":"HV-LAB02","planName":"Wave 1","state":"completed","lastSyncAt":"2026-12-20T22:00:00Z","totalActiveSeconds":6120,"totalDriveSeconds":8460,"syncCount":4,"errorCount":0}],
"estimates":{"agent:a1":{"totalSeconds":540},"volsync:v2":{"insufficient":true},"vmplan:p3":{"totalSeconds":1260}}}`

const historyDetailJSON = `{"ok":true,"estimate":{"totalSeconds":0,"insufficient":true,"confidence":"low","phases":[
 {"id":"final_copy_source","title":"Final copy from source","insufficient":true,"source":"derived","basis":"Parallel final pass across drives (longest drive sets the pace).","drives":[{"key":"C:","totalSeconds":120},{"key":"D:","insufficient":true}]},
 {"id":"turn_off_source","title":"Turn off source","seconds":90,"minSeconds":60,"maxSeconds":120,"source":"baseline","basis":"Stops listed services and cleanly shuts down the source server."},
 {"id":"final_copy_destination","title":"Final copy to destination","applicable":false,"source":"not_applicable"},
 {"id":"production_reboot","title":"Reboot into production on destination","seconds":120,"minSeconds":60,"maxSeconds":120,"source":"measured","substeps":[{"id":"restart","title":"Restart","seconds":80,"source":"measured","basis":"The last test start"}]}],
 "assumptions":["The last pass reads only what changed."]},"migration":
 {"id":"volsync:v2","kind":"volsync","name":"APP02","source":"APP02","target":"APP02-NEW","state":"failed","lastSyncAt":"2026-12-21T07:40:00Z","totalActiveSeconds":9000,"totalDriveSeconds":15000,"totalWallSeconds":172800,"syncCount":9,"failedSyncCount":2,"errorCount":3,
 "drives":[{"key":"C:","label":"System","syncCount":9,"totalSeconds":9000,"initialSeconds":6600,"lastSeconds":240,"medianDeltaSeconds":300,"lastSyncAt":"2026-12-21T07:40:00Z"},
  {"key":"D:","label":"Data","syncCount":9,"failedCount":2,"totalSeconds":6000,"initialSeconds":4800,"lastSeconds":180,"medianDeltaSeconds":150,"lastSyncAt":"2026-12-21T07:40:00Z","lastError":"Access is denied on D:\\Shares\\Finance\\locked.xlsx."}],
 "syncs":[{"seq":8,"kind":"initial","trigger":"manual","status":"failed","startedAt":"2026-12-21T06:00:00Z","finishedAt":"2026-12-21T06:05:00Z","durationSeconds":300,"bytesTransferred":1073741824,
   "errors":[{"drive":"D:","code":"5","message":"Access is denied.","filesCount":2,"sampleFiles":["D:\\Shares\\Finance\\locked.xlsx","D:\\Shares\\HR\\open.docx"]}]},
  {"seq":9,"status":"failed","startedAt":"2026-12-21T07:36:00Z","finishedAt":"2026-12-21T07:40:00Z","durationSeconds":240,"bytesTransferred":536870912,
   "drives":[{"key":"D:","error":"The process cannot access the file because it is being used by another process.","durationSeconds":240,"filesFailed":1}]}],
 "cutovers":[{"startedAt":"2026-12-21T07:50:00Z","status":"failed","durationSeconds":300,"phases":[{"id":"final_copy_source","title":"Final copy from source","status":"done","durationSeconds":180},{"id":"turn_off_source","title":"Turn off source","status":"skipped"}]}]}}`

func (h *historyAPI) Get(ctx context.Context, path string, out any) error {
	switch {
	case path == "/api/history/migrations":
		return json.Unmarshal([]byte(historyJSON), out)
	case strings.HasPrefix(path, "/api/history/migrations?key="):
		h.mu.Lock()
		k, _ := url.QueryUnescape(strings.TrimPrefix(path, "/api/history/migrations?key="))
		h.keys = append(h.keys, k)
		h.mu.Unlock()
		return json.Unmarshal([]byte(historyDetailJSON), out)
	}
	return h.fakeAPI.Get(ctx, path, out)
}

func TestHistoryHelpers(t *testing.T) {
	for sec, want := range map[float64]string{0: "0 s", 42: "42 s", 300: "5 min", 4680: "1 h 18 min", 7200: "2 h", 3599 * 1: "60 min", 90000: "1 d 1 h", 172800: "2 d"} {
		if got := MhDur(sec); got != want {
			t.Errorf("MhDur(%v) = %q, want %q", sec, got, want)
		}
	}
	if s, tone := MhState("cut-over"); s != "Completed" || tone != "good" {
		t.Fatal(s, tone)
	}
	if MhKind("live-files", "") != "Live target" || MhKind("other", "Robocopy") != "Robocopy" {
		t.Fatal("kind labels")
	}
	if CeTime(&Estimate{TotalSeconds: 600, Capped: true}) != "More than 10 min" || CeTime(nil) != "—" {
		t.Fatal("estimate text")
	}
	m := Migration{Name: "FS01", Kind: "live-vhdx", State: "active", PlanName: "Wave 1"}
	if !HistoryMatches(m, "wave", "volsync", "active", false) || HistoryMatches(m, "", "", "", true) || HistoryMatches(m, "", "agent", "", false) {
		t.Fatal("filters")
	}
}

func TestHistoryDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &historyAPI{fakeAPI: fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	h := j.openHistory()
	h.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return h.loaded })
	if len(h.keys) != 3 || h.count.Text != "3 of 3 migrations" {
		t.Fatal(h.keys, h.count.Text)
	}
	if h.kpis.Tiles[1][1] != "5 h 30 min" || h.kpis.Tiles[4] != [3]string{"With errors", "1", "warning"} {
		t.Fatal(h.kpis.Tiles)
	}
	h.errOnly = true
	h.apply()
	if len(h.keys) != 1 || h.keys[0] != "volsync:v2" {
		t.Fatal("errors only", h.keys)
	}
	h.errOnly = false
	h.q = "wave"
	h.apply()
	if len(h.keys) != 1 || h.keys[0] != "vmplan:p3" || h.count.Text != "1 of 3 migrations" {
		t.Fatal("search", h.keys)
	}
	h.q = ""
	h.apply()
	h.list.Selected = "volsync:v2"
	h.pick("volsync:v2")
	q.drain(func() bool { _, ok := h.detail["volsync:v2"]; return ok })
	m := h.detail["volsync:v2"]
	if m == nil || len(api.keys) != 1 || api.keys[0] != "volsync:v2" {
		t.Fatal("detail not read", api.keys)
	}
	errs := HistoryErrors(*m)
	if len(errs) != 2 || errs[0].RunLabel != "Sync #9" || errs[1].Code != "5" || errs[1].At != "2026-12-21T06:05:00Z" {
		t.Fatal(errs)
	}
	if CeTime(h.estimate("volsync:v2")) != "Not enough data yet" {
		t.Fatal("estimate from detail")
	}
	for _, th := range []struct {
		name  string
		theme ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		u.SetTheme(th.theme)
		u.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "history-"+th.name)
	}
	// A very short, narrow window: the filter row wraps inside the drawer
	// and the wheel scrolls the drawer to its last line.
	small := ui.Size{W: 800, H: 480}
	u.SetTheme(ui.Light)
	u.Resize(small)
	nativeuitest.Render(t, u, small, "history-small")
	for _, w := range h.Children[0].Base().Children[1].Base().Children {
		if b := w.Base().Bounds; b.Right() > h.Bounds.Right() {
			t.Fatalf("a filter ends at %v of %v", b.Right(), h.Bounds.Right())
		}
	}
	was2 := h.Bounds.Y
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: h.kpis.Bounds.X + 20, Y: h.kpis.Bounds.Y + 10}, Wheel: -20})
	if h.Bounds.Y >= was2 || h.count.Bounds.Bottom() > float64(small.H)-24 {
		t.Fatalf("drawer at %v, was %v; last line ends at %v", h.Bounds.Y, was2, h.count.Bounds.Bottom())
	}
	nativeuitest.Render(t, u, small, "history-small-end")
	u.Resize(ui.Size{W: 1024, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "history-1024")
	u.Resize(ui.Size{W: 1366, H: 768})
	// Export report for this migration writes the history report and
	// opens its web page.
	h.paneExport.OnClick()
	q.drain(func() bool { return !h.paneExport.Disabled })
	p := api.posted()
	if len(p) != 2 || p[0]["_path"] != "/api/servers/report" || p[0]["options"].(map[string]any)["history"] != "volsync:v2" || p[1]["kind"] != "statusreport:0" {
		t.Fatalf("%v", p)
	}
	if !strings.HasPrefix(h.paneStatus.Text, "Wrote the web page, PDF, Word and Excel report to C:\\Reports") {
		t.Fatal(h.paneStatus.Text)
	}
}

func (h *historyAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/servers/report" {
		h.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"files":[{"format":"html"},{"format":"pdf"},{"format":"docx"},{"format":"xlsx"}],"folder":"C:\\Reports\\Status-Reports"}`), out)
	}
	return h.fakeAPI.Post(ctx, path, body, out)
}

func TestMigHistoryDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &historyAPI{fakeAPI: fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	var full string
	w := OpenMigHistoryDrawer(&u.Ctx, api, q.post, MhOpts{Key: "volsync:v2", Name: "APP02", OpenFull: func(k string) { full = k }})
	w.H.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return w.Loaded })
	if w.M == nil || w.M.ID != "volsync:v2" || len(w.Body.Children) < 5 {
		t.Fatal("not loaded", w.M)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1500}, "history-drawer")
	svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 1500})
	for _, s := range []string{"2 failed", "Estimated cutover time (4 phases)", "C: 2 min · D: Not enough data yet", "The last pass reads only what changed.", "Skipped (0 s)", "Median delta",
		"#8 · Initial copy", "#9 · Incremental sync", "1.0 GB · manual", "Recorded cutovers (1)", "Turn off source: Skipped"} {
		if !strings.Contains(svg, s) {
			t.Errorf("the details leave out %q", s)
		}
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	b := findButtonUI(u, "Open Migration history")
	if b == nil {
		t.Fatal("no Open Migration history")
	}
	b.OnClick()
	if full != "volsync:v2" {
		t.Fatal("open full", full)
	}
}
