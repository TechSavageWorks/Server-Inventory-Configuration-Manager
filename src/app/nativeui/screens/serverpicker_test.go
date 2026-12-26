package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestServerPicker(t *testing.T) {
	r, _, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	a := r.openAdd("source", "")
	if a == nil {
		t.Fatal("Add a server did not open")
	}
	a.hosts.SetValue("sql02")
	a.r.found = nil
	pick := findButtonUI(u, "Pick servers…")
	if pick == nil || pick.Disabled {
		t.Fatal("Pick servers… is off")
	}
	pick.OnClick()
	var p *ServerPicker
	// The picker is the newest overlay; find it through its Add button.
	q.drain(func() bool { return pickSrvDirCache != nil && len(findPicker(u).rows) == 4 && findPicker(u).foundDone })
	p = findPicker(u)
	if p.d.Title != "Pick servers to replicate" || p.from != "ad" {
		t.Fatalf("picker %q %q", p.d.Title, p.from)
	}
	if !strings.HasPrefix(p.why.Text, "Enabled server computers of example.com") {
		t.Fatalf("why %q", p.why.Text)
	}
	// web03 is an agent already; sql02 is typed; newapp01 has an agent.
	if got := p.inList("web03.example.com"); got != "Agent already added" {
		t.Fatalf("web03 %q", got)
	}
	if got := p.inList("sql02.example.com"); got != "Already in the list" {
		t.Fatalf("sql02 %q", got)
	}
	if p.note("newapp01.example.com") != "Agent installed" {
		t.Fatal("installed agent not marked")
	}
	if !p.add.Disabled || p.count.Text != "Tick the servers to add." {
		t.Fatalf("add %v %q", p.add.Disabled, p.count.Text)
	}
	p.setAll(true)
	if p.add.Text != "Add 2 servers" {
		t.Fatalf("add %q", p.add.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "server-picker")
	// Find narrows the rows; Select none clears only what it shows.
	p.find.SetValue("app01")
	p.renderList()
	if len(p.shown()) != 2 {
		t.Fatalf("find %d", len(p.shown()))
	}
	p.find.SetValue("")
	// The VM tab refuses a Linux VM for Windows and a VM that is off.
	p.seg.Pick(0)
	q.drain(func() bool { return p.vmDone && len(p.rows) == 3 })
	if p.rows[0].Name != "file01.example.com" || p.rows[0].Off != "" || !strings.HasPrefix(p.rows[1].Off, "A Linux server") || p.rows[2].Off != "Turned off" {
		t.Fatalf("vm rows %+v", p.rows)
	}
	p.seg.Pick(1)
	q.drain(func() bool { return p.hostDone && len(p.rows) > 0 })
	if len(p.rows) != 1 || p.rows[0].Name != "hv02.example.com" {
		t.Fatalf("host rows %+v", p.rows)
	}
	p.seg.Pick(3)
	q.drain(func() bool { return p.readDone && len(p.rows) > 0 })
	if len(p.rows) != 1 || p.rows[0].Label != "DC01" || !strings.HasPrefix(p.rows[0].Detail, "Read ") {
		t.Fatalf("read rows %+v", p.rows)
	}
	p.seg.Pick(4)
	if len(p.rows) != 2 || p.rows[1].Detail != "Agent 3.6.37 on port 44390" {
		t.Fatalf("agent rows %+v", p.rows)
	}
	p.doAdd()
	if got := a.hosts.Value; got != "sql02, app01.example.com, newapp01.example.com" {
		t.Fatalf("hosts %q", got)
	}
	if len(a.r.found) != 2 {
		t.Fatal("found agents not passed back")
	}
	for _, o := range u.Overlays() {
		if o.Widget == ui.Widget(p.d) {
			t.Fatal("picker still open")
		}
	}
}

// findPicker is the open picker, found by its drawer.
func findPicker(*ui.UI) *ServerPicker { return lastPicker }
