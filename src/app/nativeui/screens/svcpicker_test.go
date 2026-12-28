package screens

import (
	"context"
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type svcAPI struct{ fakeAPI }

func (a *svcAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/repl/agent" {
		return json.Unmarshal([]byte(`{"agent":"ag1","services":[
 {"name":"Spooler","display":"Print Spooler","about":"Loads files to memory for later printing.","startType":"Automatic","state":"Running"},
 {"name":"MSSQLSERVER","display":"SQL Server (MSSQLSERVER)","startType":"Automatic","state":"Running","dependents":["SQLSERVERAGENT"]},
 {"name":"SQLSERVERAGENT","display":"SQL Server Agent (MSSQLSERVER)","startType":"Automatic","state":"Running"},
 {"name":"W32Time","display":"Windows Time","startType":"Manual","state":"Stopped"},
 {"name":"WinDefend","display":"Microsoft Defender Antivirus Service","startType":"Automatic","state":"Running","blocked":"Protected by Windows."}]}`), out)
	}
	return a.fakeAPI.Post(ctx, path, body, out)
}

func TestServicePicker(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &svcAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	got := ""
	p := j.openServices(JobRow{Key: "agent:ag1", Agent: "ag1", Name: "SQL01"}, "Spooler", func(v string) { got = v })
	q.drain(func() bool { return !p.d.loading })
	if p.count.Text != "4 shown of 5 services" {
		t.Fatal(p.count.Text)
	}
	if p.d.rows[0].Name != "MSSQLSERVER" || p.d.rows[1].Name != "SQLSERVERAGENT" {
		t.Fatal("recommended first", p.d.rows[0].Name)
	}
	p.recommend()
	if _, note := p.d.impact(p.d.order); note != "" {
		t.Fatal(note)
	}
	if p.summary.Text != "3 selected for SQL01" || p.apply.Disabled {
		t.Fatal(p.summary.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "service-picker")
	// A service a chosen one stops is named.
	p.d.drop("sqlserveragent")
	if _, note := p.d.impact(p.d.order); note != "Also stops dependent services: SQLSERVERAGENT." {
		t.Fatal(note)
	}
	// A name the source does not have blocks Use.
	p.d.choose("NoSuch")
	p.draw()
	if !p.apply.Disabled {
		t.Fatal("missing service allowed")
	}
	p.d.drop("nosuch")
	p.draw()
	p.use()
	if got != "Spooler, MSSQLSERVER" {
		t.Fatal(got)
	}
	if rank, tag, _ := SvcAdvice(SvcRow{Name: "W3SVC", State: "Running"}); rank != 1 || tag != "Review" {
		t.Fatal(rank, tag)
	}
}
