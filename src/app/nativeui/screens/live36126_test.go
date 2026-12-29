package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A continued setup comes back whole: folder, networks, VM sizes and
// Cutover actions, also when the inventory was read again since (rule 620).
func TestAContinuedSetupComesBackWhole(t *testing.T) {
	open := func() (*NewMigration, uiThread) {
		m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
		q := make(uiThread, 64)
		m.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
		u.Resize(ui.Size{W: 1366, H: 768})
		m.Start()
		q.drain(func() bool { return m.stRead && m.plans != nil && m.drafts != nil })
		m.source = "vms"
		m.render()
		q.drain(func() bool { return m.inv != nil })
		m.render()
		return m, q
	}
	m, _ := open()
	defer m.Stop()
	m.draftApply(m.drafts[0])
	m.render()
	if m.copyRoot != `C:\ClusterStorage\Volume1\Web` || !m.net["VM Network"].Set || m.net["VM Network"].Sw != "LAN" {
		t.Fatal(m.copyRoot, m.net["VM Network"])
	}
	m.net["VM Network"].VLAN = "42"
	// The servers read again: what was chosen in Where stays, and what was only
	// suggested is suggested anew.
	m.fill = nwFill{copyRoot: `C:\Old suggestion`, vmFolder: m.vmFolder, cluster: true}
	m.invKey += "|later"
	m.render()
	if m.copyRoot != `C:\ClusterStorage\Volume1\Web` || m.net["VM Network"].VLAN != "42" {
		t.Error("a new read put the defaults back", m.copyRoot, m.net["VM Network"])
	}
	m.sizes["vm-5"] = &VMSize{MemoryMB: 12288}
	m.cx = NewCx()
	m.cx.Post, m.cx.VMs["vm-5"] = `C:\Scripts\after.ps1`, &CxVM{Address: "192.0.2.50 255.255.255.0"}
	m.cx.DNS.Enabled, m.cx.DNS.Server, m.cx.Mine.Server = true, "dc01.example.com", true
	m.cx.DNS.Approved["vm-5"] = "h1"
	raw, err := json.Marshal(m.draftState())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{`"cx":{"vms":{"vm-5":{"keep":false,"address":`, `"approved":{}`, `"mine":{"server":true,`, `"sizes":{"vm-5":{"memoryMB":12288}}`} {
		if !strings.Contains(string(raw), name) {
			t.Error("the page cannot read", name)
		}
	}
	n, _ := open()
	defer n.Stop()
	n.invKey += "|read again"
	n.fill = nwFill{copyRoot: `C:\ClusterStorage\Volume1\Web`}
	n.draftApply(NwDraft{ID: "d2", Name: "Web tier", Step: 4, State: raw})
	n.render()
	if n.step != 4 || n.copyRoot != `C:\ClusterStorage\Volume1\Web` || n.net["VM Network"].VLAN != "42" || !n.cluster {
		t.Error(n.step, n.copyRoot, n.net["VM Network"], n.cluster)
	}
	if n.sizes["vm-5"] == nil || n.cx == nil || n.cx.Post != `C:\Scripts\after.ps1` || n.cx.VMs["vm-5"].Address == "" || !n.cx.Mine.Server || len(n.cx.DNS.Approved) != 0 {
		t.Error(n.sizes, n.cx)
	}
	if len(m.cx.DNS.Approved) != 1 {
		t.Error("saving a setup took the approvals of the open one")
	}
	// Start another like this keeps the scripts, not what is typed per VM.
	n.startAnother()
	if n.cx.Post == "" || len(n.cx.VMs) != 0 || len(n.sizes) != 0 {
		t.Error(n.cx, n.sizes)
	}
	n.reset()
	if n.cx != nil || n.summaryRows()[4][1] != "None" {
		t.Error("a new setup starts with the last one's cutover actions")
	}
}

// The count tile names a stopped cutover as the plan list does (rule 617).
func TestCountTileNamesAStoppedCutover(t *testing.T) {
	for want, sm := range map[string]PlanSummary{
		"Failed":                {Failed: 2},
		"Failed or stopped":     {Failed: 2, Stopped: 1},
		"Cutover stopped":       {Failed: 1, Stopped: 1},
		"Cutover did not start": {Failed: 1, NotStarted: 1},
		"Cutover not finished":  {Failed: 2, Stopped: 1, NotStarted: 1},
	} {
		sm.Total = 3
		tiles, segs := planTilesFor(sm), planSegs(sm)
		if got := tiles[len(tiles)-1][1]; got != want {
			t.Errorf("%q, not %q", got, want)
		}
		if got := segs[len(segs)-1].what; got != strings.ToLower(want) {
			t.Errorf("bar %q, not %q", got, want)
		}
	}
	if PlanTiles[8][1] != "Failed" {
		t.Error("the shared list changed")
	}
}

// A tick, the search and Open in Jobs choose a server too (rule 619).
func TestEveryWayToAServerChoosesIt(t *testing.T) {
	rows := append(sampleRows(), JobRow{Key: "plan:p2|v9", Kind: "plan", Plan: "p2", VM: "v9", Name: "APP09", State: "ready", Percent: -1})
	j := NewJobs(&fakeAPI{rows: rows})
	q := make(uiThread, 64)
	j.Post = q.post
	go j.load()
	q.drain(func() bool { return len(j.keys) > 0 })
	j.list.Checked = map[string]bool{"plan:p2|v9": true}
	j.list.OnChecked()
	if j.handPlan != "p2" || j.handRow != "plan:p2|v9" {
		t.Error("tick", j.handPlan, j.handRow)
	}
	j.hand("")
	j.OpenFor("", "", "plan:p2|v9")
	if j.handPlan != "p2" || j.handRow != "plan:p2|v9" {
		t.Error("Open in Jobs", j.handPlan, j.handRow)
	}
}

// A bar whose step has no percent is full and pale, as the page's is without
// animation: a third of it read as 30% done.
func TestABarWithoutAPercentShowsNone(t *testing.T) {
	size := ui.Size{W: 300, H: 60}
	for _, w := range []ui.Widget{&progressBar{}, &busyBar{}, &stackView{N: workStack("Rolling back", "", 0)}} {
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
		u.Resize(size)
		svg := nativeuitest.SVG(u, size)
		var bars []string
		for _, el := range strings.Split(svg, "<rect")[1:] {
			if strings.Contains(el, " rx=") {
				bars = append(bars, el[:strings.Index(el, " fill")])
			}
		}
		if len(bars) != 2 || bars[0] != bars[1] || !strings.Contains(svg, ",0.549)") {
			t.Error(svg)
		}
	}
}
