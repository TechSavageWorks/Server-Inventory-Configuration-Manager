package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// An old VM that runs beside the new one has the main button, before a failed
// role check, and can be read again right there (rule 639).
func TestARunningOldVMComesFirst(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	v := &PlanVMMore{}
	if err := json.Unmarshal([]byte(`{"id":"v1","name":"APP01","state":"done","oldVM":{"source":"hyperv","name":"APP01","powerState":"poweredOn","fix":"Shut the old VM down","lines":[{"text":"It runs again.","warn":true}]}}`), v); err != nil {
		t.Fatal(err)
	}
	c := &acCtx{j: j, r: JobRow{Source: "hyperv"}, p: &PlanMore{ID: "p1"}, v: v, name: "APP01"}
	old := c.oldItem()
	if !old.urgent || old.second == nil || old.second.label != "Check the old VM again" {
		t.Fatalf("%+v", old)
	}
	roles := &acItem{key: "roles", state: "fail", action: &acAction{label: "Run the role checks again"}}
	if acLead([]*acItem{roles, old}) != old {
		t.Error("the role check comes first")
	}
	if got := hbTexts(j.acPanelOf(c)); !strings.Contains(got, "Shut the old VM down") || !strings.Contains(got, "Check the old VM again") {
		t.Error(got)
	}
	v.OldVM.PowerState, v.OldVM.Fix = "poweredOff", "Stop the old VM from starting by itself"
	if old = c.oldItem(); old.urgent || old.second == nil || acLead([]*acItem{roles, old}) != roles {
		t.Errorf("%+v", old)
	}
}

// However long the notes are, the buttons that start a cutover stay in view.
func TestCutoverButtonsStayInView(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1024, H: 600})
	body := ui.VBox(8)
	for i := 0; i < 60; i++ {
		body.Children = append(body.Children, formHelp("APP01: the final copy reads the whole disks."))
	}
	run := ui.PrimaryButton("Cut over now", nil)
	ui.NewDrawer("Cut over the selected servers", body, run).Center(520).Open(&u.Ctx)
	u.Layout()
	if b := run.Bounds; b.H < 10 || b.Bottom() > 600 || b.Y < 300 {
		t.Error(b)
	}
}
