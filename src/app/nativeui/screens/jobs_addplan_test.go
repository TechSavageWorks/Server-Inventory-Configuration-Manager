package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Add to plan… (asPlanOpen): the selected servers join a new replication
// plan by name, refused while the name is taken.
func TestJobsAddToPlan(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.SetState(&JobsState{OK: true, Rows: sampleRows()})
	j.state.Summary.Plans = append(j.state.Summary.Plans, struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	}{"p1", "Branch office", "replication"})
	u.Layout()
	var rows []JobRow
	for _, r := range sampleRows() {
		if r.Kind != "plan" {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		t.Skip("no job rows in the sample")
	}
	task := j.addPlanTask(rows[:1])
	if task.Disabled {
		t.Fatal(task.Tooltip)
	}
	task.OnClick()
	u.Layout()
	ovs := u.Overlays()
	if len(ovs) == 0 {
		t.Fatal("no drawer")
	}
	d := ovs[len(ovs)-1].Widget
	sel := findWidget[*ui.Select](d)
	sel.Value = "new"
	sel.OnChange("new")
	run := findButton(d, "Make the plan")
	if run == nil || !run.Disabled {
		t.Fatal("Make the plan waits for a name")
	}
	f := findWidget[*ui.TextField](d)
	f.SetValue("branch OFFICE")
	f.OnChange(f.Value)
	if !run.Disabled || !strings.Contains(run.Tooltip, "already exists") {
		t.Fatal(run.Tooltip)
	}
	f.SetValue("Wave 2 servers")
	f.OnChange(f.Value)
	run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted()[0]; p["_path"] != "/api/servers" || p["action"] != "newplan" || p["name"] != "Wave 2 servers" {
		t.Fatal(p)
	}
}

// findWidget is the first widget of type T in w's tree.
func findWidget[T ui.Widget](w ui.Widget) T {
	var zero T
	if w == nil {
		return zero
	}
	if t, ok := w.(T); ok {
		return t
	}
	for _, c := range w.Base().Children {
		if t := findWidget[T](c); any(t) != any(zero) {
			return t
		}
	}
	return zero
}
