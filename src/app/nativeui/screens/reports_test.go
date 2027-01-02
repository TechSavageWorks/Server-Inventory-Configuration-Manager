package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// reportsAPI answers /api/servers/report with fictional reports.
type reportsAPI struct{ placeAPI }

const reportListJSON = `{"kinds":[
 {"id":"status","title":"Migration status","what":"Where every server stands, with progress and what is next.","for":"Project managers","group":"migration"},
 {"id":"cutover","title":"Cutover runbook","what":"Each wave's cutover steps and times.","for":"Engineers on the night","group":"migration"},
 {"id":"asbuilt","title":"As-built environment","what":"Hosts, clusters and VMs as they run now.","for":"Handover","group":"environment","needs":"environment"},
 {"id":"audit","title":"Change log","what":"Every change made, by whom and when.","for":"Auditors","group":"operations"}],
 "formats":[{"id":"html","name":"Web page","what":"Interactive, sortable and filterable."},{"id":"docx","name":"Word","what":"Editable document."},{"id":"pdf","name":"PDF","what":"For printing and sending."},{"id":"csv","name":"CSV","what":"Tables only, for spreadsheets."}],
 "options":{"details":[{"id":"","name":"Full detail"},{"id":"summary","name":"Summary only"}],"groups":[{"id":"","name":"No grouping"},{"id":"wave","name":"Wave"}],"sorts":[{"id":"","name":"Report order"},{"id":"name","name":"Name"}],"themes":[{"id":"","name":"Light"},{"id":"dark","name":"Dark"}],"accents":[{"id":"teal","name":"Teal"},{"id":"blue","name":"Blue"}]},
 "environments":[]}`

const reportDocJSON = `{"doc":{"title":"Migration status","subtitle":"Every server · 21 Dec 2026, 9:00 AM",
 "facts":[["Prepared by","IT team"],["Servers","5"],["Waves","3"]],
 "tiles":[{"value":"2","label":"In sync","tone":"good"},{"value":"2","label":"Copying"},{"value":"1","label":"Cut over","detail":"DC01"},{"value":"0","label":"Failed","tone":"bad"}],
 "sections":[{"title":"Where every server stands","blocks":[
   {"kind":"para","text":"Two servers are ready to cut over in wave 2."},
   {"kind":"note","text":"SQL01 is still copying its first full read."},
   {"kind":"chart","chart":{"title":"Copied so far","unit":"%","bars":[{"label":"APP01","value":100,"max":100,"tone":"good"},{"label":"FS01","value":42,"max":100,"text":"42% of 1.2 TB"}]}},
   {"kind":"table","table":{"columns":["Server","Wave","State","Last copy"],"weights":[3,1,2,2],"rows":[
     {"cells":[{"text":"APP01","bold":true,"sub":"app01.example.com"},{"text":"2"},{"text":"In sync","tone":"good"},{"text":"8:50 AM"}]},
     {"cells":[{"text":"FS01","bold":true},{"text":"3"},{"text":"Copying","tone":"live"},{"text":"—"}]},
     {"cells":[{"text":"SQL01","bold":true,"badges":["SQL"]},{"text":"4"},{"text":"Copying","tone":"live"},{"text":"—"}]}]}}]},
  {"title":"Next steps: this week","part":"next","level":1,"blocks":[{"kind":"kv","pairs":[["Next cutover","Tue 22 Dec, 11:00 PM"],["Wave","2"]]}]}],
 "look":{"theme":"","accentHex":""}}}`

func (r *reportsAPI) Post(ctx context.Context, path string, body, out any) error {
	if path != "/api/servers/report" {
		return r.placeAPI.Post(ctx, path, body, out)
	}
	r.fakeAPI.Post(ctx, path, body, nil)
	m, _ := json.Marshal(body)
	var b map[string]any
	_ = json.Unmarshal(m, &b)
	switch {
	case b["list"] == true:
		return json.Unmarshal([]byte(reportListJSON), out)
	case b["preview"] != nil:
		return json.Unmarshal([]byte(reportDocJSON), out)
	}
	return json.Unmarshal([]byte(`{"folder":"D:\\Output\\Status-Reports","files":[
	 {"title":"Migration status","format":"html","name":"Migration status 2026-12-21.html"},
	 {"title":"Migration status","format":"pdf","name":"Migration status 2026-12-21.pdf"}]}`), out)
}

func TestWriteReports(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &reportsAPI{placeAPI{fakeAPI: fakeAPI{rows: sampleRows()}, place: map[string]any{
		"reports": map[string]any{"formats": []any{"html", "gone"}, "kinds": []any{"status"}, "options": map[string]any{"preparedBy": "IT team"}},
	}}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	j.Places = NewPlaces(api)
	j.Places.After = func(_ time.Duration, f func()) { f() }
	if err := j.Places.Load(); err != nil {
		t.Fatal(err)
	}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	r := j.openReports()
	q.drain(func() bool { return r.list != nil })
	// Nothing is ticked; formats and options come back from last time.
	if len(r.chosen()) != 0 || !r.next.Disabled || r.foot.Why.Text != "Pick one or more reports." {
		t.Fatal("nothing should be picked", r.foot.Why.Text)
	}
	if f := r.chosenFormatIDs(); len(f) != 1 || f[0] != "html" || r.opt["preparedBy"] != "IT team" {
		t.Fatal(f, r.opt)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-pick")
	r.picked["status"] = true
	r.render()
	if r.next.Disabled || r.foot.Why.Text != "1 report chosen." {
		t.Fatal(r.foot.Why.Text)
	}
	r.onNext() // Options
	q.drain(func() bool { return r.list != nil })
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-options")
	r.onNext() // Formats
	r.fpicked["pdf"] = true
	r.render()
	if r.next.Text != "Preview" || !strings.Contains(r.foot.Why.Text, "Web page, PDF") {
		t.Fatal(r.next.Text, r.foot.Why.Text)
	}
	r.onNext() // Preview
	q.drain(func() bool { return len(r.docs) == 1 })
	r.render()
	if r.next.Text != "Write 2 files" {
		t.Fatal(r.next.Text)
	}
	prev, ok := r.body.Children[2].(*ReportPreview)
	if !ok {
		t.Fatalf("%T", r.body.Children[2])
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-preview")
	prev.toggle.OnClick()
	if prev.anyOpen() || prev.toggle.Text != "Expand all" {
		t.Fatal("collapse all", prev.toggle.Text)
	}
	prev.filter.SetValue("sql")
	prev.Filter("sql")
	if prev.count.Text != "1 of 3 rows" || !prev.secs[prev.owner[0]].Open || prev.clear.Hidden {
		t.Fatal("a filter opens the section it finds", prev.count.Text)
	}
	prev.clear.OnClick()
	if prev.anyOpen() || prev.count.Text != "3 preview rows" || !prev.clear.Hidden {
		t.Fatal("clearing puts the sections back", prev.count.Text)
	}
	last := len(prev.secs) - 1
	u.Resize(ui.Size{W: 1000, H: 420})
	prev.toggle.OnClick()
	u.Layout()
	prev.jumpTo(strconv.Itoa(last))
	if h := prev.secs[last].Head().Base().Bounds; !prev.secs[last].Open || h.Y < r.scroll.Bounds.Y || h.Bottom() > r.scroll.Bounds.Bottom() || prev.jump.Value != "" {
		t.Fatal("jump", h, r.scroll.Bounds)
	}
	if y := prev.tools.Bounds.Y; r.scroll.Offset == 0 || y < r.scroll.Bounds.Y {
		t.Fatal("the tools stay in view", y, r.scroll.Bounds, r.scroll.Offset)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1000, H: 420}, "reports-preview-jump")
	u.Resize(ui.Size{W: 1366, H: 768})
	r.openShape()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-shape")
	if s := r.shapes["status"]; len(s.parts) != 1 || s.parts[0].title != "Next steps" || len(s.cols) != 3 || s.cols[0] != "Wave" {
		t.Fatalf("%+v", s)
	}
	r.leaveOut("skip", "status:next", true)
	r.leaveOut("hideColumns", "Wave", true)
	r.leaveOut("hideColumns", "State", true)
	r.leaveOut("hideColumns", "State", false)
	q.drain(func() bool { return r.docs[r.preview+"\\x00"+r.optKey()] != nil })
	last = 0
	for _, p := range api.posted() {
		if o, ok := p["options"].(map[string]any); ok && p["preview"] != nil && o["skip"] != nil && o["hideColumns"] != nil {
			last++
		}
	}
	if last == 0 {
		t.Fatal("the preview is built again without them")
	}
	r.onNext() // write
	q.drain(func() bool { return r.written != nil })
	if r.step != 4 || r.next.Text != "Done" || !r.back.Hidden {
		t.Fatal("written step")
	}
	var wrote map[string]any
	for _, p := range api.posted() {
		if p["kinds"] != nil {
			wrote = p
		}
	}
	if wrote == nil || wrote["formats"].([]any)[1] != "pdf" || wrote["options"].(map[string]any)["preparedBy"] != "IT team" ||
		fmt.Sprint(wrote["options"].(map[string]any)["skip"], wrote["options"].(map[string]any)["hideColumns"]) != "[status:next] [Wave]" {
		t.Fatal(wrote)
	}
	api.mu.Lock()
	kept, _ := json.Marshal(api.place["reports"])
	api.mu.Unlock()
	if !strings.Contains(string(kept), `"kinds":["status"]`) || !strings.Contains(string(kept), `"pdf"`) {
		t.Fatal(string(kept))
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reports-written")
}
