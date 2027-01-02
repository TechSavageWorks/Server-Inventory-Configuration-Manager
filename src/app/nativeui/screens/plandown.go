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
	// New is what the new host shows of the new VM (runs, unknown, off or
	// none), NewHost that host and NewProblem why it could not be read.
	New        string `json:"new"`
	NewHost    string `json:"newHost"`
	NewProblem string `json:"newProblem"`
	// Restarted: the old VM was started again at Stopped and went off since
	// (rule 667).
	Restarted bool `json:"restarted"`
}

// newRuns is a stopped cutover whose new VM runs; newMaybe is one whose new
// host could not be read (rule 644). Neither may start or cut over again.
func (d *PlanDown) newRuns() bool  { return d.Step == "" && d.New == "runs" }
func (d *PlanDown) newMaybe() bool { return d.Step == "" && d.New == "unknown" }

func (d *PlanDown) off() bool { return d.State == "off" }

// isDown is mpDown: the stopped cutover is what the row is about.
func (v *PlanVMMore) isDown() bool {
	return v.Down != nil && v.State != "done" && v.State != "cutting" && v.State != "copying" && !v.isRolledBack()
}

// downMayRun is mpDownNewMayRun: until the new host was read, the new VM may
// run on the copies, so nothing offers to write to them.
func (v *PlanVMMore) downMayRun() bool {
	d := v.Down
	return v.isDown() && (!d.off() && d.Problem == "" || d.New == "runs" || d.New == "unknown")
}

// copiesInUse is a VM whose copies a new VM may run on, so they are neither
// tested nor verified (rule 663).
func (v *PlanVMMore) copiesInUse() bool { return v.Leftover != nil || v.downMayRun() }

// downHint is mpDownHint, and the track's short words.
func downHint(d *PlanDown) (text, tone string) {
	switch {
	case d.Step != "":
		return "Starting the old VM", "warn"
	case d.newRuns():
		return "New VM runs, cutover not finished", "warn"
	case d.newMaybe():
		return "Server may be off", "bad"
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
	case d.newRuns():
		return "Next: finish the cutover with the new VM, which runs."
	case d.newMaybe():
		return "Next: find out whether the new VM runs."
	case d.off():
		return "Next: finish the cutover, or start the old VM. Neither happens by itself."
	}
	return "Next: find out whether the old VM is off."
}

func (d *PlanDown) newHost() string {
	if d.NewHost != "" {
		return d.NewHost
	}
	return "the new Hyper-V host"
}

// DownText is mpDownText.
func DownText(d *PlanDown, name string, now time.Time) string {
	at := FmtWhen(d.Stopped, now, false)
	if d.New == "runs" || d.New == "unknown" {
		old, host := "The old VM is off.", d.newHost()
		if !d.off() {
			old = strings.TrimSpace("Whether the old VM is off is not known. " + d.Problem)
		}
		if d.New == "runs" {
			return "The cutover of " + name + " stopped before it was finished, but the new VM runs on " + host + ". " + old + " Finish the cutover with that VM."
		}
		return "The cutover of " + name + " stopped on " + at + ". " + old + " The new VM may be running on " + host + ", which could not be read, so it is not known whether this server can be used. It is read again every minute. If " + host + " stays away, make sure that it is off before you start the old VM on its own host."
	}
	began := "the application stopped during its cutover, which began on " + at
	if !d.off() {
		t := name + " may be off: " + began + ", and the old VM has not been read since."
		if d.Problem != "" {
			t += " " + d.Problem
		}
		return t
	}
	if d.Restarted {
		return name + " is off: its old VM was started again on " + at + ", but it is off now. Nobody can use this server. Start the old VM again and look at its console, or finish the cutover. Neither happens by itself."
	}
	why := "its cutover stopped on " + at + ", after the old VM was shut down"
	if d.Interrupted {
		why = began
	}
	return name + " is off: " + why + ". Nobody can use this server. Finish the cutover, or start the old VM. Neither happens by itself."
}

const (
	downReadText = "Checking both hosts…"
	downReadTip  = "Reading the old VM and the new one. A host that does not answer can take a minute."
)

// downCause is the first sentence of what stopped a cutover; the whole text
// stands below, often out of view. A very long one is left to that text.
func downCause(why string) string {
	why = strings.TrimSuffix(why, ".")
	if i := strings.Index(why, ". "); i >= 0 {
		why = why[:i]
	}
	if len([]rune(why)) >= 260 {
		return ""
	}
	return why
}

// rowDownWhy is what stopped the cutover of a row that is down.
func rowDownWhy(reason string) string {
	const head = "The cutover failed after the old VM was shut down: "
	if strings.HasPrefix(reason, head) {
		return reason[len(head):]
	}
	return ""
}

// downBox is mpDownBox. planName is the plan's name, which the server wants
// back with a cutover; canCut offers Finish the cutover.
func (j *Jobs) downBox(d *PlanDown, plan, planName, vm, name string, canCut bool, why string) ui.Widget {
	runs, maybe := d.newRuns(), d.newMaybe()
	head := "This server may be off"
	if d.Step != "" {
		head = "Starting the old VM"
	} else if runs {
		head = "The new VM runs, but the cutover is not finished"
	} else if maybe && d.off() {
		head = "The old VM is off, the new one may be running"
	} else if d.off() {
		head = "This server is off"
	}
	title := rbTitle(head)
	if !runs {
		title.ColorFn = mvColor("#9b2c22")
	}
	kids := []ui.Widget{title}
	if d.Step != "" {
		l := ui.Text("Checking the new host, then starting the old VM of "+name+"…", 12, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		kids = append(kids, l, &progressBar{})
		return rbPart("#fff4f3", "#f1b3ad", kids...)
	}
	say := DownText(d, name, j.Now())
	if !canCut {
		instead := "Fix the cause shown here and cut over again, or start"
		if d.New == "off" {
			instead = "Finish the cutover with the new VM named below, or start"
		}
		say = strings.Replace(say, "Finish the cutover, or start", instead, 1)
	}
	text := ui.Text(say, 12.5, ui.WeightNormal, ui.ToneText)
	text.FzMin, text.Wrap = 10.5, true
	kids = append(kids, text)
	if !runs && !maybe && !d.Interrupted {
		if cause := downCause(why); cause != "" {
			c := ui.Text("Why it stopped: "+capFirst(cause)+".", 12.5, ui.WeightNormal, ui.ToneText)
			c.FzMin, c.Wrap = 10.5, true
			kids = append(kids, c)
		}
	}
	if maybe && d.NewProblem != "" {
		host := d.NewHost
		if host == "" {
			host = "The new host"
		}
		kids = append(kids, inkErrLine(host+" could not be read: "+d.NewProblem, mpErrInk))
	}
	if d.Error != "" {
		kids = append(kids, inkErrLine("The old VM was not started: "+d.Error, mpErrInk))
	}
	var row []ui.Widget
	if canCut && !runs && !maybe {
		b := ui.PrimaryButton("Finish the cutover", func() { j.askFinishCut(plan, planName, vm, name) })
		b.Tooltip = "Asks first, then cuts " + name + " over again: the last changes are copied and the new VM is created"
		row = append(row, b)
	}
	if d.off() && !runs && !maybe {
		b := ui.SecondaryButton("Start the old VM", "", func() { j.askStartOld(plan, vm, name) })
		b.Tooltip = "Asks first, then gives the cutover up and starts the old VM on its old host"
		row = append(row, b)
	}
	check := ui.SecondaryButton("Check now", "", nil)
	if maybe {
		check = ui.PrimaryButton("Check now", nil)
	}
	check.Tooltip = "Reads the old VM and the new one on their hosts again; nothing is changed"
	check.OnClick = func() {
		if j.planBusy {
			return
		}
		j.downRead = vm
		waitButton(check, downReadText, downReadTip)
		j.relayout()
		j.planPost(map[string]any{"action": "checkDown", "id": plan, "vmIds": []string{vm}})
	}
	// A host that is gone takes a minute to say so: the box is drawn again
	// meanwhile, and still says that it reads.
	if j.planBusy && j.downRead == vm {
		waitButton(check, downReadText, downReadTip)
	}
	kids = append(kids, stateRow(append(row, check)...))
	if runs {
		return rbPart("#fff9ea", "#f0cf8a", kids...)
	}
	return rbPart("#fff4f3", "#f1b3ad", kids...)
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
	return r.Down != nil && strings.TrimSpace(r.Plan) != "" && r.Leftover == nil && r.Seeded && !r.Down.newRuns() && !r.Down.newMaybe()
}
