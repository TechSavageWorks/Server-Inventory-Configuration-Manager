package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestLeftoverBox(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	lo := &Leftover{Name: "WEB01", Host: "HV02", Ours: true, CanClean: true, FromCutover: true, Adoptable: true, CreateError: "The VM could not join the cluster.",
		Why: "The last cutover made WEB01 on HV02 and stopped before finishing it.", Detail: "VM ID 3f1e… recorded at the cutover; disks on C:\\ClusterStorage\\Volume1\\WEB01."}
	rows := append(sampleRows(), JobRow{Key: "plan:p1|vm-7", Kind: "plan", Plan: "p1", VM: "vm-7", Method: "Migration plan", Name: "WEB01", State: "failed", StateText: "Failed", Percent: -1,
		Reason: "A VM named WEB01 is already on HV02", Leftover: lo, Actions: []string{"sync"}})
	api := &fakeAPI{rows: rows}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	if LeftoverTitle(*lo) != "The new VM was made but not finished" {
		t.Fatal(LeftoverTitle(*lo))
	}
	paras, und := CleanupText("WEB01", *lo)
	if !strings.Contains(paras[0], "stopped before finishing it: The VM could not join the cluster.") || und != "I understand the unfinished VM WEB01 the last cutover made is removed and WEB01 is shut down and cut over now" {
		t.Fatal(paras[0], und)
	}
	j.list.Selected = "plan:p1|vm-7"
	j.showPane()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "leftover-box")
	// Nothing is copied beside the VM in the way, so no Sync now, not even a gray one.
	j.plansMore = &PlansMore{Plans: []PlanMore{{ID: "p1", VMs: []PlanVMMore{{ID: "vm-7", Name: "WEB01", State: "failed", Seeded: true, Leftover: lo}}}}}
	for _, x := range j.rowTasks(j.row("plan:p1|vm-7"), true) {
		if x.Text == "Sync now" {
			t.Error("Sync now is offered beside the VM in the way")
		}
	}
	j.plansMore = nil
	j.askCleanup(j.row("plan:p1|vm-7"))
	j.planConfirmLast.tick.Checked = true
	j.planConfirmLast.run.Disabled = false
	j.planConfirmLast.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	p := api.posted()[0]
	if p["action"] != "cleanupCutover" || p["id"] != "p1" || p["vmIds"].([]any)[0] != "vm-7" || p["confirm"] != "WEB01" {
		t.Fatal(p)
	}
}
