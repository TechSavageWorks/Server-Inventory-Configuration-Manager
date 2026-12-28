package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type paneAPI struct{ fakeAPI }

const panePlans = `{"plans":[{"id":"p1","name":"Branch wave","settings":{"node":"HV-HOST01","remoteHost":"HV-HOST01","testSwitch":"Test-Isolated"},"vms":[
 {"id":"v1","name":"DC01","state":"ready","seeded":true,"usableAt":"2026-12-20T10:55:00Z","points":[{},{},{},{},{},{},{},{},{}],"wave":2,"roles":["dc"],"roleWhy":"Found by its services","lastSync":"2026-12-20T10:55:00Z","nextSync":"2026-12-20T11:10:00Z","lastMode":"changed","lastVia":"vddk","lastTracked":643825664,"lastRead":643825664,"lastWritten":643825664,"lastSeconds":22,"copyFolder":"C:\\ClusterStorage\\Volume1\\Hyper-V\\Copies\\DC01","volumes":[{"kind":"ntfs","disk":0,"partition":2,"sizeBytes":128849018880}],"verify":{"summary":"Every block matches its record.","passed":true,"report":"C:\\Reports\\DC01.html"}},
 {"id":"v2","name":"BR-FS01","state":"copying","wave":3,"live":{"step":"copy","percent":2,"doneBytes":6549825126,"totalBytes":322122547200,"bytesPerSecond":1288490188,"secondsLeft":180}},
 {"id":"v3","name":"SQL02","state":"ready","seeded":true,"wave":3,"verify":{"running":true,"percent":41,"bytes":44023414784,"totalBytes":107374182400,"bytesPerSecond":524288000,"secondsLeft":120},"size":{"memoryMB":8192,"cpus":4}},
 {"id":"v4","name":"APP09","state":"waiting","wave":3,"attention":"The snapshot could not be removed."}]}]}`

func (a *paneAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/plans") {
		return json.Unmarshal([]byte(panePlans), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func paneRows() []JobRow {
	rows := sampleRows()
	add := func(vm, name, state, text string, acts ...string) {
		rows = append(rows, JobRow{Key: "plan:p1|" + vm, Kind: "plan", Plan: "p1", VM: vm, PlanName: "Branch wave", Group: "p1", GroupName: "Branch wave", Method: "Migration plan", Name: name, State: state, StateText: text, Percent: -1, Wave: 2, Actions: acts})
	}
	add("v1", "DC01", "insync", "In sync, ready to cut over", "cutover", "sync", "pause", "wave")
	rows[len(rows)-1].UsableAt, rows[len(rows)-1].EarlierPoints = "2026-12-20T10:55:00Z", 8
	add("v2", "BR-FS01", "seeding", "Initial copy", "pause", "wave")
	add("v3", "SQL02", "insync", "In sync", "cutover", "pause")
	add("v4", "APP09", "seeding", "Waiting", "pause")
	return append(rows, JobRow{Key: "move:m1", Kind: "move", Name: "MON01", Method: "Hyper-V move", State: "insync", StateText: "In sync", Percent: -1, Wave: 1, LastSync: "2026-12-20T10:00:00Z", LagSeconds: 4200, LimitMinutes: 60, LastRound: &readRound{Mode: "changed", Via: "rct", Tracked: 1 << 30, Read: 1 << 30, Written: 1 << 30, Seconds: 40}, Actions: []string{"cutover", "sync"}})
}

func newPaneJobs(t *testing.T, th ui.Theme) (*Jobs, *ui.UI, *paneAPI, uiThread) {
	t.Helper()
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	t.Cleanup(func() { ui.Motion = was })
	api := &paneAPI{fakeAPI{rows: paneRows()}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(th, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1306, H: 860})
	j.ctx = &u.Ctx
	j.load()
	q.drain(func() bool { return len(j.keys) == len(api.rows) && j.plansMore != nil })
	return j, u, api, q
}

func labelsOf(l []*ui.Task) string {
	var out []string
	for _, t := range l {
		out = append(out, t.Text)
	}
	return strings.Join(out, "|")
}

// A plan VM's pane shows the facts and tools of the live page: its role,
// how it was read, its size, a check of its copy and where it starts.
func TestPlanVMPane(t *testing.T) {
	j, u, api, q := newPaneJobs(t, ui.Light)
	show := func(key string) string {
		j.list.Selected = key
		j.showPane()
		u.Layout()
		return hbTexts(j.body)
	}
	txt := show("plan:p1|v1")
	for _, want := range []string{"Next: test it, then cut over.", "Usable copy from", "+8 earlier", "In sync", "Role", "Its final copy is made while it is shut down and reads every block", "614 MB changed, 614 MB read, 614 MB written in 22 s", "Not encrypted (NTFS)", "Copy folder", "Starts on the node with room at cutover.", "Choose where it starts…", "Size on Hyper-V…", "Every block matches its record.", "Open the verification report", "Open in Word", "Open PDF"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q in %s", want, txt)
		}
	}
	if j.tasks.Primary == nil || j.tasks.Primary.Text != "Cut over…" {
		t.Fatalf("primary %+v", j.tasks.Primary)
	}
	if g := j.tasks.Groups[0]; g.Name != "Actions" || labelsOf(g.Tasks) != "Test|Sync now|Pause|Settings…|Verify copy" {
		t.Fatalf("%q %q", g.Name, labelsOf(g.Tasks))
	}
	// Verify copy asks the plan and says so until the answer arrives.
	jobTask(j, "Verify copy").OnClick()
	q.drain(func() bool { return len(api.posted()) == 1 })
	if p := api.posted()[0]; p["action"] != "verify" || p["id"] != "p1" {
		t.Fatal(p)
	}
	q.flush()
	// The role is set by hand.
	var sel *ui.Select
	var walk func(ui.Widget)
	walk = func(w ui.Widget) {
		if s, ok := w.(*ui.Select); ok {
			sel = s
		}
		for _, c := range w.Base().Children {
			walk(c)
		}
	}
	show("plan:p1|v1")
	walk(j.body)
	if sel == nil || sel.Options[0].Text != "Found automatically: Domain controller" {
		t.Fatalf("role %+v", sel)
	}
	sel.OnChange("none")
	q.drain(func() bool { return strings.Contains(hbTexts(j.body), "DC01 is copied and checked as an ordinary VM.") })
	if p := api.posted()[1]; p["action"] != "role" || p["role"] != "none" {
		t.Fatal(p)
	}
	j.note = ""

	if txt = show("plan:p1|v2"); !strings.Contains(txt, "First copy running.") || !strings.Contains(txt, "Read after the first copy") {
		t.Error(txt)
	}
	if j.tasks.Primary == nil || j.tasks.Primary.Text != "Log" || jobTask(j, "Verify copy") != nil {
		t.Errorf("primary %+v", j.tasks.Primary)
	}
	if txt = show("plan:p1|v3"); !strings.Contains(txt, "Verifying the copy: 41%") || !strings.Contains(txt, "Change size…") || jobTask(j, "Verify copy") != nil {
		t.Error(txt)
	}
	findLinkText(j.body, "Stop").OnClick()
	q.drain(func() bool { return len(api.posted()) == 3 })
	if p := api.posted()[2]; p["action"] != "stopVerify" {
		t.Fatal(p)
	}
	q.flush()
	if txt = show("plan:p1|v4"); !strings.Contains(txt, "Needs attention: the last copy round left the VM on vSphere") || jobTask(j, "Start from a restored copy…") == nil {
		t.Error(txt)
	}
	if txt = show("move:m1"); !strings.Contains(txt, "1 h 10 min old (limit 60 min)") || !strings.Contains(txt, "Hyper-V move") {
		t.Error(txt)
	}
}

// Select rows ticks a state, a wave or everything the filter shows, and
// the reason some actions are missing stands beside the count.
func TestSelectRowsAndWhy(t *testing.T) {
	j, u, _, _ := newPaneJobs(t, ui.Light)
	j.selectBy("insync")
	for k := range j.list.Checked {
		if j.row(k).State != "insync" {
			t.Fatal(k)
		}
	}
	if len(j.list.Checked) == 0 {
		t.Fatal("none ticked")
	}
	j.selectBy("wave2")
	for _, r := range j.ticked() {
		if r.Wave != 2 {
			t.Fatal(r.Name)
		}
	}
	j.search.SetValue("BR-FS01")
	j.search.OnChange("BR-FS01")
	j.selectBy("shown")
	if s := j.ticked(); len(s) != 2 || s[0].Name != "BR-FS01" {
		t.Fatal(s)
	}
	if !strings.Contains(j.dock.why.Text, "Servers still on their initial copy cannot be tested or cut over yet.") {
		t.Fatal(j.dock.why.Text)
	}
	j.selectBy("none")
	if len(j.ticked()) != 0 || j.dock.why.Text != "" {
		t.Fatal("not cleared")
	}
	j.openColumns()
	u.Layout()
	if !strings.Contains(hbTexts(u.Overlays()[0].Widget), "SELECT ROWS") {
		t.Fatal("no Select rows")
	}
}

func TestPanePreviews(t *testing.T) {
	for _, d := range []bool{false, true} {
		th, sfx := ui.Light, ""
		if d {
			th, sfx = ui.Dark, "-dark"
		}
		j, u, _, _ := newPaneJobs(t, th)
		size := ui.Size{W: 1306, H: 860}
		shot := func(name string) {
			u.Resize(size)
			u.Layout()
			nativeuitest.SVG(u, size)
			nativeuitest.Render(t, u, size, name+sfx)
		}
		for _, k := range []string{"plan:p1|v1", "plan:p1|v2", "plan:p1|v3", "plan:p1|v4", "move:m1", "job:a1:DC01"} {
			j.list.Selected = k
			j.showPane()
			shot("pane-" + strings.NewReplacer(":", "-", "|", "-").Replace(k))
		}
		j.list.Checked = map[string]bool{"plan:p1|v1": true, "plan:p1|v2": true}
		j.list.OnChecked()
		shot("pane-bulk")
		j.openColumns()
		shot("pane-columns")
	}
}
