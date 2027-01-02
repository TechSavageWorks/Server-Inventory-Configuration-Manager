package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// While a roll back runs nothing is offered on the new VM, and its window
// says what its own ticks do (rule 602, lab points 212 and 213).
func TestNothingIsOfferedDuringARollBack(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v5", Kind: "plan", Plan: "p1", VM: "v5", Name: "SQL01", State: "cutover", Percent: -1})
	j := NewJobs(&acAPI{fakeAPI{rows: rows}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })

	w := j.openRollback("rb1")
	if w == nil || !strings.Contains(w.tick.Text, "and the original starts again;") {
		t.Fatal("the window says something else", w)
	}
	w.o.Start = false
	w.sync()
	if !strings.Contains(w.tick.Text, "and the original stays off until I start it myself;") {
		t.Fatal(w.tick.Text)
	}
	w.dlg.Close()

	c := j.acContext(j.row("plan:p1|v5"))
	c.fx.State = "failed"
	offers := func() (n int, text string) {
		for _, i := range c.items() {
			if i.action != nil || i.mark {
				n++
			}
		}
		parts := append(j.acDetailParts(c), j.acPanelOf(c), j.tcSlot(j.after.Checkpoints, "SQL01", j.Now()))
		return n, hbTexts(ui.VBox(0, parts...))
	}
	words := []string{"Fix up now", "Fix up without an account…", "Mark as fixed up", "Remove now…", "Go back to it…"}
	n, all := offers()
	for _, s := range words {
		if n == 0 || !strings.Contains(all, s) {
			t.Fatal("not offered before:", s)
		}
	}
	j.after.Rollback.Records[0].State = "running"
	n, all = offers()
	for _, s := range words {
		if n != 0 || strings.Contains(all, s) {
			t.Fatal("offered during the roll back:", n, s)
		}
	}
}

// Saved defaults without a folder leave the one filled in (lab point 214).
func TestDefaultsWithoutAFolderKeepIt(t *testing.T) {
	m := &NewMigration{opts: nwDefaultOpts(), copyRoot: `D:\Copies`, vmFolder: `D:\VMs`}
	m.useProfile(Profile{})
	if m.copyRoot != `D:\Copies` || m.vmFolder != `D:\VMs` {
		t.Error("New migration lost its folders:", m.copyRoot, m.vmFolder)
	}
	m.useProfile(Profile{CopyRoot: `E:\Copies`})
	if m.copyRoot != `E:\Copies` || m.vmFolder != `D:\VMs` {
		t.Error("the defaults' own folder is not used:", m.copyRoot, m.vmFolder)
	}
	f := NewPlanForm(&PlanSettings{api: &pfAPI{}, Post: func(func()) {}}, nil, PlanFormState{}, PlanFormGlobals{}, nil)
	f.copyRoot.SetValue(`D:\Copies`)
	f.vmFolder.SetValue(`D:\VMs`)
	f.useProfile(Profile{VMFolder: `E:\VMs`})
	if f.copyRoot.Value != `D:\Copies` || f.vmFolder.Value != `E:\VMs` {
		t.Error("the plan form:", f.copyRoot.Value, f.vmFolder.Value)
	}
}
