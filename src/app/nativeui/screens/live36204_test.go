package screens

import (
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A full target alone is a wait, one real failure beside it isn't (rule 744).
func TestAFullTargetWaitsForRoom(t *testing.T) {
	full := VSPair{Letter: "D", Dest: `D:\`, State: "waiting", Full: true, Note: "Needs 12 GB more."}
	j := RpJob{files: rpPlanDrives(&VSPlan{Pairs: []VSPair{full}}, "idle", time.Now())}
	j.Status.State = "idle"
	if s, next := rpJobTrack(j, false); s[0] != trkWarn || next != "Free up or add room" {
		t.Error(s, next)
	}
	if s := filesMessage(j); s != "Needs 12 GB more." {
		t.Error(s)
	}
	if p, _ := filesProgress(j); p.Line != "Waiting for room: Needs 12 GB more." {
		t.Error(p.Line)
	}
	j.mixed, j.files = j.files, nil
	if s := filesStateText(j); s != "Waiting for room" || rpTone(j) != "warning" {
		t.Error(s, rpTone(j))
	}
	j.files = rpPlanDrives(&VSPlan{Pairs: []VSPair{full, {Letter: "E", Dest: `E:\`, State: "failed"}}}, "idle", time.Now())
	if j.files.roomOnly() || rpTone(j) != "danger" {
		t.Error("a failed drive is hidden behind the full one")
	}
}

// Files of the Windows drive that don't fit: the whole disk is one button
// away (rule 745).
func TestCopyTheWholeDiskInstead(t *testing.T) {
	_, _, _, _, e := leftEditor(t, false)
	find := func() *ui.Button { e.renderDisks(); return findButton(e.disksBox, "Copy the whole disk instead") }
	for _, d := range e.disks {
		if d.System {
			e.picks[d.ID].On = true
		}
	}
	if find() != nil {
		t.Fatal("offered without need")
	}
	pl := e.editPlan()
	pl.SystemMethod, pl.Pairs[0].Full = "files", true
	b := find()
	if b == nil {
		t.Fatal("no button")
	}
	pl.Pairs[0].LastOK = "2027-01-02T08:00:00Z"
	if sysShort(pl) {
		t.Error("a complete copy exists")
	}
	pl.Pairs[0].LastOK, pl.Pairs[0].Full, pl.SystemShort = "", false, true
	if !sysShort(pl) {
		t.Error("SystemShort")
	}
	b.OnClick()
	if !e.fv.checkSys {
		t.Error("nothing was sent")
	}
}
