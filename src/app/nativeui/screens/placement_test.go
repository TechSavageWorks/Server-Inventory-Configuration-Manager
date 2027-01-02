package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func samplePlacement() *Placement {
	var p Placement
	_ = json.Unmarshal([]byte(`{"needMB":16384,"needCPUs":4,"planned":"HV01","chosen":"HV01","canMove":true,"storage":"C:\\ClusterStorage\\Volume1","storageFree":2199023255552,
"others":["HV03"],"why":"HV01 has 6 GB free and HV02 has 9 GB free; APP02 needs 16 GB.","detail":"HV01: 6 GB free of 128 GB\nHV02: 9 GB free of 128 GB",
"fitMB":8192,"fitNode":"HV02","fitWarn":"Windows Server needs at least 2 GB.","fitDynamic":true,"fitMinMB":2048,"fitMaxMB":16384,
"nodes":[{"name":"HV01","state":"Up","availableMB":6144,"totalMB":131072,"cpus":32,"runningVMs":11,"runningVCPUs":40,"why":"6 GB free"},{"name":"HV03","state":"Up","availableMB":40960,"totalMB":131072,"cpus":32,"runningVMs":4,"runningVCPUs":12,"fits":true}],
"dynamic":{"node":"HV01","needMB":16384,"availableMB":6144,"hash":"dh1","why":"Two VMs on HV01 can use Dynamic Memory.",
 "changes":[{"vm":"FILE02","id":"v1","os":"Windows Server 2019","memoryMB":12288,"startupMB":4096,"minMB":2048,"maxMB":12288,"chosen":true},
            {"vm":"PRINT01","id":"v2","os":"Windows Server 2016","memoryMB":8192,"startupMB":2048,"minMB":1024,"maxMB":8192,"guestMinMB":2048,"chosen":true}],
 "left":[{"vm":"SQL03","why":"SQL Server keeps its memory."}]}}`), &p)
	return &p
}

func TestPlacementBox(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	pl := samplePlacement()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|vm-9", Kind: "plan", Plan: "p1", PlanName: "Wave 2", VM: "vm-9", Method: "Migration plan", Name: "APP02", State: "failed", StateText: "Failed", Percent: -1,
		Reason: "No Hyper-V host has room for APP02", Placement: pl, Actions: []string{"sync"}})
	api := &fakeAPI{rows: rows}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	r := j.row("plan:p1|vm-9")
	if txt, fn := j.placeFix(r); fn == nil || txt != "Make room: switch 2 VMs to Dynamic Memory…" {
		t.Fatal(txt)
	}
	j.list.Selected = r.Key
	j.showPane()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "placement-box")

	// Start on another node posts startOn with the plan's name as confirm.
	j.askStartOn(r, "HV03")
	j.planConfirmLast.tick.Checked = true
	j.planConfirmLast.run.Disabled = false
	j.planConfirmLast.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	p := api.posted()[0]
	if p["action"] != "startOn" || p["node"] != "HV03" || p["confirm"] != "Wave 2" || p["vmIds"].([]any)[0] != "vm-9" {
		t.Fatal(p)
	}

	// Dynamic Memory: values are checked before anything is sent.
	picks, gain, frees, err := DynRead(pl.Dynamic.Changes, map[string]bool{"v1": true, "v2": true}, map[string]string{"v1": "4", "v2": "2"}, map[string]string{"v1": "2", "v2": "1"})
	if err != "" || len(picks) != 2 || gain != (12288-4096)+(8192-2048) || frees["v1"] == "" {
		t.Fatal(picks, gain, frees, err)
	}
	if _, _, _, err := DynRead(pl.Dynamic.Changes, map[string]bool{"v1": true}, map[string]string{"v1": "x"}, map[string]string{"v1": "2"}); err == "" {
		t.Fatal("bad startup accepted")
	}
	w := j.openDynMem(r, *pl.Dynamic)
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "placement-dynmem")
	if w.apply.Disabled || !strings.Contains(w.total.Text, "These free 14.0 GB on HV01") {
		t.Fatal(w.apply.Disabled, w.total.Text)
	}
	w.checks["v2"].OnChange(false)
	w.picked["v2"] = false
	w.check()
	if !w.apply.Disabled || !strings.Contains(w.total.Text, "more is needed") {
		t.Fatal(w.total.Text)
	}
	w.picked["v2"] = true
	w.check()
	w.doApply()
	j.planConfirmLast.tick.Checked = true
	j.planConfirmLast.run.Disabled = false
	j.planConfirmLast.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 1 })
	p = api.posted()[1]
	if p["action"] != "dynamicMemory" || p["dynamicHash"] != "dh1" || len(p["dynamic"].([]any)) != 2 {
		t.Fatal(p)
	}

	// Where it starts reads the hosts and saves the picked node.
	ww := j.openWhere(r)
	q.drain(func() bool { return ww.readOnce })
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "placement-where")
	ww.chosen = "HV03"
	ww.doSave()
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["action"] == "setNode" {
				return true
			}
		}
		return false
	})
	found := false
	for _, p := range api.posted() {
		if p["action"] == "setNode" && p["node"] == "HV03" {
			found = true
		}
	}
	if !found {
		t.Fatal(api.posted())
	}
}
