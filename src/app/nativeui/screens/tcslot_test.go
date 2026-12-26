package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The new VM's kept checkpoint (tcFillSlot): its chip, Go back to it… with
// the warning, and Remove now… (a button once the checkpoint is old).
func TestTcSlot(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	list := []Checkpoint{{ID: "c1", VM: "APP01", Name: "Before first start", Created: "2026-12-21T08:00:00Z", State: "kept", Host: "HV01"}}
	w := j.tcSlot(list, "app01", now)
	if w == nil || j.tcSlot(list, "APP02", now) != nil {
		t.Fatal("slot")
	}
	if got := hbTexts(w); !strings.Contains(got, "Checkpoint \"Before first start\" kept") {
		t.Fatal(got)
	}
	findButton(w, "Go back to it…").OnClick()
	j.planConfirmLast.tick.Checked = true
	j.planConfirmLast.run.Disabled = false
	j.planConfirmLast.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted()[0]; p["_path"] != "/api/target-checkpoints" || p["action"] != "restore" || p["id"] != "c1" || p["confirm"] != "APP01" {
		t.Fatal(p)
	}
	list[0].Old = true
	if b := findButton(j.tcSlot(list, "APP01", now), "Remove now…"); b == nil || b.Kind != ui.BtnPrimary {
		t.Fatal("an old checkpoint's Remove now… is the primary button")
	}
}
