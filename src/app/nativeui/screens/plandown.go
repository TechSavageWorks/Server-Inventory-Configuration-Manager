package screens

import (
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A plan VM whose cutover stopped and may have left its server off
// (movebatch_down.go, rule 569): said in red, with both ways on, Finish the
// cutover and Start the old VM (mpDownBox). Neither happens by itself.

// PlanDown is mbDown.
type PlanDown struct {
	Stopped     string `json:"stopped"`
	Interrupted bool   `json:"interrupted"`
	State       string `json:"state"`
	Problem     string `json:"problem"`
	Step        string `json:"step"`
	Error       string `json:"error"`
}

func (d *PlanDown) off() bool { return d.State == "off" }

// isDown is mpDown: the stopped cutover is what the row is about.
func (v *PlanVMMore) isDown() bool {
	return v.Down != nil && v.State != "done" && v.State != "cutting" && v.State != "copying" && !v.isRolledBack()
}

// downHint is mpDownHint, and the track's short words.
func downHint(d *PlanDown) (text, tone string) {
	switch {
	case d.Step != "":
		return "Starting the old VM", "warn"
	case d.off():
		return "Server is off", "bad"
	}
	return "Server may be off", "bad"
}

// downNext is the track's Next line.
func downNext(d *PlanDown) string {
	switch {
	case d.Step != "":
		return "Starting the old VM."
	case d.off():
		return "Next: finish the cutover, or start the old VM. Neither happens by itself."
	}
	return "Next: find out whether the old VM is off."
}

// DownText is mpDownText.
func DownText(d *PlanDown, name string, now time.Time) string {
	at := FmtWhen(d.Stopped, now, false)
	began := "the application stopped during its cutover, which began on " + at
	if !d.off() {
		t := name + " may be off: " + began + ", and the old VM has not been read since."
		if d.Problem != "" {
			t += " " + d.Problem
		}
		return t
	}
	why := "its cutover stopped on " + at + ", after the old VM was shut down"
	if d.Interrupted {
		why = began
	}
	return name + " is off: " + why + ". Nobody can use this server. Finish the cutover, or start the old VM. Neither happens by itself."
}

// downBox is mpDownBox. planName is the plan's name, which the server wants
// back with a cutover; canCut offers Finish the cutover.
func (j *Jobs) downBox(d *PlanDown, plan, planName, vm, name string, canCut bool) ui.Widget {
	red := mvColor("#9b2c22")
	head := "This server may be off"
	if d.Step != "" {
		head = "Starting the old VM"
	} else if d.off() {
		head = "This server is off"
	}
	title := rbTitle(head)
	title.ColorFn = red
	kids := []ui.Widget{title}
	if d.Step != "" {
		l := ui.Text("Checking the new host, then starting the old VM of "+name+"…", 12, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		kids = append(kids, l, &progressBar{})
		return rbPart("#fff4f3", "#f1b3ad", kids...)
	}
	say := DownText(d, name, j.Now())
	if !canCut {
		say = strings.Replace(say, "Finish the cutover, or start", "Fix the cause shown here and cut over again, or start", 1)
	}
	text := ui.Text(say, 12.5, ui.WeightNormal, ui.ToneText)
	text.FzMin, text.Wrap = 10.5, true
	kids = append(kids, text)
	if d.Error != "" {
		kids = append(kids, inkErrLine("The old VM was not started: "+d.Error, mpErrInk))
	}
	var row []ui.Widget
	if canCut {
		b := ui.PrimaryButton("Finish the cutover", func() { j.askFinishCut(plan, planName, vm, name) })
		b.Tooltip = "Asks first, then cuts " + name + " over again: the last changes are copied and the new VM is created"
		row = append(row, b)
	}
	if d.off() {
		b := ui.SecondaryButton("Start the old VM", "", func() { j.askStartOld(plan, vm, name) })
		b.Tooltip = "Asks first, then gives the cutover up and starts the old VM on its old host"
		row = append(row, b)
	}
	check := ui.SecondaryButton("Check now", "", nil)
	check.Tooltip = "Reads the old VM on its host again; nothing is changed"
	check.OnClick = func() {
		if j.planBusy {
			return
		}
		check.Disabled, check.Text = true, "Checking…"
		j.relayout()
		j.planPost(map[string]any{"action": "checkDown", "id": plan, "vmIds": []string{vm}})
	}
	return rbPart("#fff4f3", "#f1b3ad", append(kids, stateRow(append(row, check)...))...)
}

func (j *Jobs) askFinishCut(plan, planName, vm, name string) {
	j.planConfirm("Finish the cutover of "+name, "Finish the cutover",
		[]string{"The cutover runs again from the start: the old VM is shut down if it runs, its last changes are copied and verified, and the new VM is created.", "Nothing that was copied before is lost."},
		"I understand "+name+" is cut over now",
		map[string]any{"action": "cutover", "id": plan, "vmIds": []string{vm}, "at": "now", "confirm": planName})
}

func (j *Jobs) askStartOld(plan, vm, name string) {
	j.planConfirm("Start the old VM of "+name, "Start the old VM",
		[]string{"The new host is read first. The old VM is started only when no new VM named " + name + " runs there, so both never run at once.", "Copies then carry on, and you can cut over again when you are ready."},
		"I understand the cutover of "+name+" is given up and its old VM is started",
		map[string]any{"action": "startOld", "id": plan, "vmIds": []string{vm}, "confirm": name})
}

// rowDownCut is whether a Jobs row offers Finish the cutover on its own
// record, before its plan is read.
func rowDownCut(r JobRow) bool {
	return r.Down != nil && strings.TrimSpace(r.Plan) != "" && r.Leftover == nil && r.Seeded
}
