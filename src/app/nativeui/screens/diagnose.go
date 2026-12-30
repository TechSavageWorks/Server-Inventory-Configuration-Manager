package screens

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Diagnose start problem (mpDiagBox, movebatch_diagnose.go): a new VM that
// does not start is checked in place, read only; a boot test runs a plain
// VM on a child disk of the copy; each finding offers the fix the
// application can make.

// PlanDiag is a plan VM's latest diagnosis (mbDiag).
type PlanDiag struct {
	At       string        `json:"at"`
	Step     string        `json:"step"`
	Started  string        `json:"started"`
	Headline string        `json:"headline"`
	Level    string        `json:"level"`
	Findings []DiagFinding `json:"findings"`
	Identity string        `json:"identity"`
	Error    string        `json:"error"`
}

// DiagFinding is one line of a diagnosis (mbDiagFinding).
type DiagFinding struct {
	Code     string `json:"code"`
	Level    string `json:"level"`
	Say      string `json:"say"`
	Evidence string `json:"evidence"`
	Fix      string `json:"fix"`
}

// diagHasVM is mpDiagHasVM: there is a new VM to check.
func diagHasVM(v *PlanVMMore) bool {
	if v.HyperVID != "" {
		return true
	}
	if lo := v.Leftover; lo != nil && lo.Ours && lo.ID != "" {
		return true
	}
	rb := v.RolledBack
	return rb != nil && rb.NewID != "" && !when(rb.Deleted)
}

// diagOffered is mpDiagOffered: shown for a new VM whose fix-up did not
// finish, a VM a cutover left, a rolled-back VM, and any VM already
// checked, but not while a roll back of it runs.
func diagOffered(v *PlanVMMore, after *AfterCutover) bool {
	if after.rollingBack(v.Name) {
		return false
	}
	if v.isHalfBack() {
		return false
	}
	if v.Diag != nil {
		return true
	}
	if v.State == "done" && v.Leftover == nil && !v.isRolledBack() && after != nil {
		for _, f := range after.Fixups {
			if strings.EqualFold(f.VM, v.Name) && (f.State == "done" || f.State == "warning" || f.State == "running") {
				return false
			}
		}
	}
	return diagHasVM(v)
}

// diagLevelInk is .mp-diag-head's color by level.
var diagLevelInk = map[string]string{"fail": "#9b2c22", "warn": "#7a5410", "ok": "#1d6b3a"}

// diagPart is the start problem's box, so the checklist can bring it into
// view.
type diagPart struct{ ui.Box }

func newDiagPart(w ui.Widget) *diagPart {
	d := &diagPart{}
	d.Axis, d.Align, d.Children = ui.AxisColumn, ui.AlignStretch, []ui.Widget{w}
	return d
}

// showDiag brings the start problem's box in the details into view.
func (j *Jobs) showDiag() {
	if j.ctx == nil || j.pane == nil {
		return
	}
	ui.Walk(j.pane, func(w ui.Widget) bool {
		d, ok := w.(*diagPart)
		if ok {
			j.pane.RevealNear(j.ctx, d)
		}
		return !ok
	})
	j.relayout()
}

// diagStep is acDiagnose: the step that finds out why the new VM of a plan
// doesn't start, the check itself or what it found since then (rule 578).
// up says that Windows runs after all.
func (c *acCtx) diagStep(since string) (act *acAction, up bool) {
	d := PlanDiag{}
	if c.v.Diag != nil {
		d = *c.v.Diag
	}
	known, bad := false, false
	if at, err := time.Parse(time.RFC3339Nano, d.At); err == nil && when(d.At) && d.Error == "" {
		from, err := time.Parse(time.RFC3339Nano, since)
		known = err != nil || !at.Before(from)
	}
	if known {
		for _, f := range d.Findings {
			up, bad = up || f.Code == "running", bad || f.Level == "fail"
		}
	}
	switch {
	case d.Step != "" || up:
		return nil, up
	case known:
		label := "Show the last check"
		if bad {
			label = "Show the cause"
		}
		return &acAction{label: label, key: "diagshow|" + c.name, title: "Goes to what the last check found", fn: c.j.showDiag}, false
	}
	return &acAction{label: "Diagnose start problem", key: "diagnose|" + c.name, title: "Reads the new VM and finds out why Windows does not start. Nothing is changed.",
		fn: func() {
			c.j.showDiag()
			c.post(map[string]any{"action": "diagnose"})
		}}, false
}

var fxNoAnswerRe, fxOffRe = regexp.MustCompile(` has been on for (\d+) s; Windows in it has not answered`), regexp.MustCompile(` is Off$`)

// fxNoAnswer says how many seconds the new VM is on without any answer from
// Windows, or -1.
func fxNoAnswer(f *FixupNow) float64 {
	n := -1.0
	if m := fxNoAnswerRe.FindStringSubmatch(f.LastTry); m != nil {
		fmt.Sscan(m[1], &n)
	}
	return n
}

// fxStuck says that the fix-up waits for a VM that is "off", or for one that
// is on for minutes without an answer from Windows ("quiet"); then the row
// needs the person.
func fxStuck(f *FixupNow, now time.Time) string {
	if at, err := time.Parse(time.RFC3339Nano, f.Started); err == nil && when(f.Started) && now.Sub(at) >= 2*time.Minute && fxOffRe.MatchString(f.LastTry) {
		return "off"
	}
	if fxNoAnswer(f) >= 300 {
		return "quiet"
	}
	return ""
}

var startRefusedRe = regexp.MustCompile(`^The (old VM of|app can't see whether the old VM)`)

// startRefused is mpStartRefused: the app did not start the new VM, because
// its old VM is on or can't be checked (rule 589).
func (d *PlanDiag) startRefused() bool { return d != nil && startRefusedRe.MatchString(d.Error) }

// notStarted changes the step of a fix-up that waits for a new
// VM that may hang at its start, or that is off (rules 588 and 589).
func (c *acCtx) notStarted(it *acItem) {
	if quiet := fxNoAnswer(c.fx); quiet >= 300 && diagHasVM(c.v) {
		if act, up := c.diagStep(c.fx.Started); !up {
			it.state, it.text = "warn", c.name+" has been on for "+mpDuration(quiet)+", but Windows in it has not answered. It may not start."
			if act != nil {
				it.action, it.lead = act, true
			}
			return
		}
	}
	if fxStuck(c.fx, c.now) == "off" && c.v.State == "done" && !c.v.isRolledBack() && (c.v.Diag == nil || c.v.Diag.Step == "") {
		it.state, it.text, it.lead = "warn", c.name+" is off, so its fix-up cannot run. Start it to finish the move.", true
		if c.v.Diag.startRefused() {
			it.text = c.v.Diag.Error
		}
		it.action = &acAction{label: "Start the new VM", key: "startnew|" + c.name, title: "Starts the new VM on the host it is on; the old VM stays off",
			fn: func() { c.j.startNewAsk(c.p.ID, c.v.ID, c.name) }}
	}
}

// startNewAsk is mpStartNewAsk.
func (j *Jobs) startNewAsk(planID, vmID, name string) {
	j.planConfirm("Start the new VM "+name, "Start it", []string{
		"The new VM " + name + " is off. It is started where it is now, with its own disks and settings.",
		"The old VM must stay off: both have the same name and address. The app asks its host first and starts nothing while the old VM is on. If the fix-up has not run yet, it runs once Windows has started.",
	}, "I understand "+name+" is started on Hyper-V and takes its place on the network; the old VM stays off",
		map[string]any{"action": "diagStart", "id": planID, "vmIds": []string{vmID}, "confirm": name})
}

// diagBeforeRollback says that what a check found is from before the roll
// back, so no longer so (mpDiagNow, rule 604).
func (v *PlanVMMore) diagBeforeRollback() bool {
	if v.Diag == nil || v.Diag.Step != "" || !v.isRolledBack() {
		return false
	}
	return rbTime(v.Diag.At).Before(rbTime(v.RolledBack.At))
}

// diagBox is mpDiagBox for a Jobs row, or nil when it is not offered.
func (j *Jobs) diagBox(r JobRow) ui.Widget {
	p, v := j.planVM(r)
	if v == nil || p == nil || p.ID == "" || !diagOffered(v, j.after) {
		return nil
	}
	d := PlanDiag{}
	if v.Diag != nil && !v.diagBeforeRollback() {
		d = *v.Diag
	}
	name := v.Name
	if name == "" {
		name = r.Name
	}
	planID, vmID := p.ID, v.ID
	run := func(action string) func() {
		return func() {
			j.postThen("/api/plans", map[string]any{"action": action, "id": planID, "vmIds": []string{vmID}})
		}
	}
	title := mpNote("Start problem", ui.ToneText)
	title.Weight, title.ColorFn = ui.WeightSemibold, mvColor("#1f3c6b")
	kids := []ui.Widget{title, ui.VBox(0)}
	wrap := func() ui.Widget { return newDiagPart(rbPart("#f5f8fd", "#c9d6ea", kids...)) }
	note := func(s string) { kids = append(kids, greenNote(s)) }
	if d.Step != "" {
		t := mpDiagStep[d.Step]
		if t == "" {
			t = "Checking"
		}
		t += "…"
		if el := (&acCtx{now: j.Now()}).elapsed(d.Started); el != "" {
			t += " " + el
		}
		kids = append(kids, ui.Text(t, 12, ui.WeightNormal, ui.ToneText), &progressBar{})
		if d.Step == "watch" {
			note("The boot test VM runs on a child disk of the copy with no network; it is removed when Windows answers or after 10 minutes.")
		}
		return wrap()
	}
	var row []ui.Widget
	if !when(d.At) && d.Error == "" {
		note("If the new VM does not start (a blue screen, Automatic Repair, a boot loop), this finds out why. It only reads.")
		go1 := ui.SecondaryButton("Diagnose start problem", "", run("diagnose"))
		go1.Tooltip = "Reads the new VM on the Hyper-V host and, while it is off, its disk, read only: Startup Repair's log, storage drivers and disk filters, and how it differs from a test VM. Nothing is changed."
		row = append(row, go1)
		kids = append(kids, stateRow(row...))
		return wrap()
	}
	if d.Headline != "" {
		h := ui.Text(d.Headline, 12.5, ui.WeightNormal, ui.ToneText)
		h.Wrap = true
		if ink, ok := diagLevelInk[d.Level]; ok {
			h.Weight = ui.WeightSemibold
			c := ui.Hex(ink)
			h.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
		}
		kids = append(kids, h)
	}
	if d.Error != "" {
		say := "The last check stopped: " + d.Error
		if d.startRefused() {
			say = d.Error
		}
		kids = append(kids, inkErrLine(say, mpErrInk))
	}
	var fixes []string
	for i, f := range d.Findings {
		if f.Fix != "" && !containsStr(fixes, f.Fix) {
			fixes = append(fixes, f.Fix)
		}
		// The headline said it already: its details alone stay.
		again := i == 0 && f.Say == d.Headline
		if again && f.Evidence == "" {
			continue
		}
		say := ui.Text(f.Say, 12.5, ui.WeightNormal, ui.ToneText)
		say.Wrap = true
		col := ui.VBox(2)
		if !again {
			col.Children = append(col.Children, say)
		}
		if f.Evidence != "" {
			ev, code := f.Evidence, f.Code
			col.Children = append(col.Children, ui.HBox(0, foldText("Details", 12, false, "#2563eb", func() { openDetails(j.ctx, "Details: "+name+" ("+code+")", ev) })))
		}
		lvl := f.Level
		if lvl == "" || acDot[lvl] == "" {
			lvl = "info"
		}
		item := ui.HBox(6, &acStateDot{State: lvl}, grow(col))
		item.Align = ui.AlignStart
		kids = append(kids, item)
	}
	first := true
	add := func(label, tip string, fn func()) {
		var b *ui.Button
		if first {
			b = ui.PrimaryButton(label, fn)
		} else {
			b = ui.SecondaryButton(label, "", fn)
		}
		first = false
		b.Tooltip = tip
		row = append(row, b)
	}
	for _, fx := range fixes {
		switch fx {
		case "turnOff":
			add("Turn it off and read its disk", "Turns off the new VM only while Windows does not answer on it, then reads its disk", func() {
				j.planConfirm("Turn off "+name+" and read its disk", "Turn off and read", []string{
					"Windows is not running on the new VM: Hyper-V's heartbeat has not answered since it started. Turning it off loses nothing and lets its disk be read.",
					"It is turned off only if Windows still does not answer and it has been on for three minutes or more. Its disk is then read without changing anything.",
				}, "I understand the new VM "+name+" is turned off; Windows is not running on it",
					map[string]any{"action": "diagTurnOff", "id": planID, "vmIds": []string{vmID}, "confirm": name})
			})
		case "bootTest":
			add("Run a boot test", "Starts a plain VM on a child disk of the copy (no network, its own BIOS ID, no TPM), waits up to 10 minutes for Windows, then removes it. The copy and the new VM are not changed.", run("diagBootTest"))
		case "endBootTest":
			add("Remove the boot test VM", "Removes the boot test VM by its ID and name and its child disks; the copies are not changed", run("diagEndBootTest"))
		case "newIdentity":
			add("Give it its own hardware ID", "Sets a new BIOS UUID and serial number on the new VM while it is off", func() {
				j.planConfirm("Give "+name+" its own hardware ID", "Give it its own hardware ID", []string{
					"The new VM has the old VM's BIOS UUID and serial number; test VMs, which start, never do. It gets a new BIOS UUID and serial number of its own, as Hyper-V gives any new VM. It must be off.",
					"Monitoring and backup agents may then list it as a new machine. Start it afterwards to see whether Windows starts.",
				}, "I understand "+name+" gets a new BIOS UUID and serial number while it is off",
					map[string]any{"action": "diagNewIdentity", "id": planID, "vmIds": []string{vmID}, "confirm": name})
			})
		case "secureBoot":
			add("Correct Secure Boot and start it", "Sets the new VM's Secure Boot up for Windows and starts it; nothing is copied again", func() {
				j.planConfirm("Correct the Secure Boot of "+name, "Correct it and start", []string{
					"The new VM's Secure Boot is set up for Linux, so it refuses to start Windows. It is set up for Windows, and the VM is started.",
					"A VM that is on is turned off first, only if Windows still does not answer and it has been on for three minutes or more. Nothing is copied again, and the fix-up that Windows missed runs once it has started.",
				}, "I understand "+name+" is turned off if it is on without Windows, then started",
					map[string]any{"action": "diagSecureBoot", "id": planID, "vmIds": []string{vmID}, "confirm": name})
			})
		case "start":
			add("Start the new VM", "Starts the new VM on the host it is on; the old VM stays off", func() { j.startNewAsk(planID, vmID, name) })
		case "rollback":
			if rb := j.after.rbFor(name); rb != nil && rb.State != "done" && rb.State != "running" {
				id := rb.ID
				add("Roll back…", "Turns the new VM off and starts the old VM again; then Migrate again makes a new copy", func() { j.openRollback(id) })
			}
		}
	}
	again := ui.SecondaryButton("Diagnose again", "", run("diagnose"))
	again.Tooltip = "Reads the new VM and, while it is off, its disk again. Nothing is changed."
	row = append(row, again)
	if when(d.At) {
		row = append(row, mvNote("Checked "+FmtWhen(d.At, j.Now(), false)))
	}
	kids = append(kids, stateRow(row...))
	return wrap()
}
