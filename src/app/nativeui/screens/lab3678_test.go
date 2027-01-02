package screens

import (
	"context"
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A rolled-back server's Needs cell in the Servers list is Migrate again, as
// on the page, and the server whose details show is highlighted.
func TestServersListRowFixAndHighlight(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v4", Kind: "plan", Plan: "p1", VM: "v4", Method: "Migration plan", Name: "SQL02", State: "rolledback", StateText: "Rolled back", Percent: -1})
	j := NewJobs(&rbBoxAPI{fakeAPI{rows: rows}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) && j.plansMore != nil })
	j.view.Pick(1)
	j.list.Selected = "plan:p1|v4"
	j.showPane()
	u.Layout()
	if j.srv.Selected != "sql02" {
		t.Fatalf("highlighted %q", j.srv.Selected)
	}
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
	b, ok := j.srvFixAt["sql02"]
	if !ok {
		t.Fatal("no button for SQL02")
	}
	if text, _ := j.serverFix(j.row("plan:p1|v4")); text != "Migrate again" {
		t.Fatalf("fix %q", text)
	}
	need := j.srv.Columns[len(j.srv.Columns)-1]
	if !need.Click("sql02", ui.Point{X: b.X + 5, Y: b.Y + 5}, b) || j.planConfirmLast == nil {
		t.Fatal("the button asks nothing")
	}
}

type invOnlyAPI struct{ fakeAPI }

func (a *invOnlyAPI) Get(_ context.Context, path string, out any) error {
	body := map[string]string{
		"/api/state":            `{"vmware":{"inventorySerial":3}}`,
		"/api/vmware/sources":   `{"sources":[]}`,
		"/api/vmware/inventory": `{"inventory":{"server":"vc01.example.com","serverType":"VMware vCenter","vms":[{},{}]}}`,
	}[path]
	if body == "" {
		body = "{}"
	}
	return json.Unmarshal([]byte(body), out)
}

// An open inventory without a connection is where the VMs are (vmConnList).
func TestSourcePickerCountsTheOpenInventory(t *testing.T) {
	q := make(uiThread, 8)
	p := NewSourcePicker(&invOnlyAPI{}, q.post, "Moving from", "", nil)
	defer p.Stop()
	q.drain(func() bool { return p.read })
	_, active := p.entries()
	if active == nil || active.Server != "vc01.example.com" || active.VMs != 2 || p.connect || len(p.Children) != 3 {
		t.Fatalf("source %+v, %d parts", active, len(p.Children))
	}
}

func TestReportDatesAreDateBoxes(t *testing.T) {
	r := &Reports{opt: map[string]any{"since": "2026-12-01"}, docs: map[string]*ReportDoc{}}
	var f *ui.TextField
	var find func(ui.Widget)
	find = func(w ui.Widget) {
		if t, ok := w.(*ui.TextField); ok {
			f = t
		}
		for _, c := range w.Base().Children {
			find(c)
		}
	}
	find(r.dateField("From", "since"))
	if f == nil || f.Value != "12/01/2026" || f.When == nil || !f.When.DateOnly || f.Placeholder != "mm/dd/yyyy" {
		t.Fatalf("%+v", f)
	}
	for in, want := range map[string]string{"12/24/2026": "2026-12-24", "12/2": "", "": ""} {
		f.OnChange(in)
		if r.opt["since"] != want {
			t.Fatalf("%q kept as %q", in, r.opt["since"])
		}
	}
}

// Without a chosen color the preview's lines are the theme's own, though the
// report names the default color (look.accentHex).
func TestPreviewAccentIsTheThemesUnlessChosen(t *testing.T) {
	d := &ReportDoc{}
	d.Look.AccentHex = "08796F"
	if got := reportColors(d, true).accent; got == ui.Hex("#08796f") {
		t.Fatal("dark green lines in the dark theme")
	}
	d.Look.Accent, d.Look.AccentHex = "purple", "6D28D9"
	if got := reportColors(d, true).accent; got != ui.Hex("#6d28d9") {
		t.Fatalf("chosen color drawn as %+v", got)
	}
}
