package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// A roll back that stopped part way without starting the old VM: both VMs
// are off, so it isn't "Rolled back" (rule 621).

const (
	halfBackText = "Partly rolled back" // asHalfBack
	bothOffText  = "Both VMs are off"
	againText    = "Roll back again…"
)

func rbHalfDone(partial bool, message string) bool {
	return partial && !strings.Contains(message, " is back on the old VM, but ")
}

// half is rbHalf.
func (rb *PlanRollback) half() bool { return rb != nil && rbHalfDone(rb.Partial, rb.Message) }

// cutWhy is mpCanCutOverView of a rolled-back VM.
func (rb *PlanRollback) cutWhy() string {
	if rb.half() {
		return "only partly rolled back, choose Roll back again first"
	}
	return "rolled back, choose Migrate again first"
}

func (v *PlanVMMore) isHalfBack() bool { return v.isRolledBack() && v.RolledBack.half() }

// halfRow is asHalfRow.
func halfRow(r JobRow) bool { return r.State == "rolledback" && r.StateText == halfBackText }

// rowTone is asChipClass, the color of a row's state chip.
func rowTone(r JobRow, by map[string]ui.ChipTone) ui.ChipTone {
	if halfRow(r) || r.mayBeDown {
		return ui.ChipDanger
	}
	return by[r.State]
}

// markRolling is mpSum for each plan: a VM whose roll back runs now counts as
// that, not as cut over. It is called once on each answer.
//
// unsure says that a roll back of the VM did not finish, so nobody knows yet
// which VM runs (mpBackOpen, rule 661): that is not cut over either.
func markRolling(plans []Plan, runs, unsure func(name string) bool) {
	for i := range plans {
		p := &plans[i]
		s := &p.Summary
		less := func(n *int) {
			if *n > 0 {
				*n--
			}
		}
		for k := range p.VMs {
			v := &p.VMs[k]
			if v.State == "done" && !v.isRolledBack() && unsure != nil && unsure(v.Name) {
				s.Unsure++
				s.unsure = append(s.unsure, v.Name)
				less(&s.Done)
				continue
			}
			if v.State != "done" || runs == nil || !runs(v.Name) {
				continue
			}
			v.rolling = true
			s.Rolling++
			if !v.isRolledBack() {
				less(&s.Done)
				continue
			}
			less(&s.RolledBack)
			if v.RolledBack.half() {
				less(&s.HalfBack)
			}
		}
	}
}

// halfAdvice is mpAdvice's words for such VMs and for running roll backs.
func halfAdvice(p Plan) string {
	n, name := 0, ""
	for _, v := range p.VMs {
		if v.isRolledBack() && v.RolledBack.half() && !v.rolling {
			n, name = n+1, v.Name
		}
	}
	switch r := p.Summary.Rolling; {
	case n == 1:
		return name + " is only partly rolled back: the old VM and the new VM are both off. Choose Roll back again in the row."
	case n > 1:
		return itoa(n) + " VMs are only partly rolled back: the old VM and the new VM are both off. Choose Roll back again in the row."
	case p.Summary.Unsure > 0:
		who := "this server"
		if p.Summary.Unsure > 1 {
			who = "these servers"
		}
		return "The roll back of " + strings.Join(p.Summary.unsure, ", ") + " did not finish, so " + who + " may be down. Choose Roll back again in the row."
	case r == 1:
		return "A VM is being rolled back: the old VM takes over again."
	case r > 1:
		return itoa(r) + " VMs are being rolled back: the old VM takes over again."
	}
	return ""
}

// flat keeps one space for every run of blanks and line ends, as the page
// draws them.
func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

// halfBox is mpHalfBox. Its button stands in Tasks and in the row.
func (j *Jobs) halfBox(v *PlanVMMore, more ...ui.Widget) ui.Widget {
	red := mvColor("#9b2c22")
	line := func(s string) ui.Widget {
		l := ui.Text(s, 12.5, ui.WeightNormal, ui.ToneText)
		l.FzMin, l.Wrap = 10.5, true
		return l
	}
	box := func(title string, kids ...ui.Widget) ui.Widget {
		t := rbTitle(title)
		t.ColorFn = red
		return rbPart("#fff4f3", "#f1b3ad", append([]ui.Widget{t}, kids...)...)
	}
	rec, rb := j.after.rbFor(v.Name), v.RolledBack
	if rec != nil && rec.State == "running" {
		// Not red while it runs: nothing is wrong now (mp-down only without it).
		return rbPart("#fff9ea", "#f0cf8a", rbTitle("Rolling back again"), line("Each step shows in Roll back as it happens."))
	}
	newName, host := rb.NewName, ""
	if newName == "" {
		newName = v.Name
	}
	if rb.Host != "" {
		host = " on " + rb.Host
	}
	kids := []ui.Widget{line("Both VMs are off, so nobody can use this server now. The old VM was not started, and the new VM " + newName + " was turned off" + host + ". Nothing is lost.")}
	if rec != nil {
		for _, s := range rec.Steps {
			if s.State == "failed" && s.Message != "" {
				kids = append(kids, line(flat(s.Message)))
				break
			}
		}
	}
	if rb.Message != "" {
		kids = append(kids, line(flat(rb.Message)))
	}
	if rec != nil && len(rec.Manual) > 0 {
		kids = append(kids, rbSteps(rec.Manual))
	}
	kids = append(kids, line("Roll back again tries the missing steps once more. If the old VM already runs because you started it by hand, choose it too: it notices that and finishes the roll back."))
	return box("Partly rolled back "+FmtWhen(rb.At, j.Now(), false), append(kids, more...)...)
}

// halfAgain is its one main action, nil while it can't be chosen.
func (j *Jobs) halfAgain(v *PlanVMMore) *ui.Button {
	rec := j.after.rbFor(v.Name)
	if rec == nil || rec.State == "done" || rec.State == "running" {
		return nil
	}
	id, old := rec.ID, rec.Source.Name
	if old == "" {
		old = v.Name
	}
	b := ui.PrimaryButton(againText, func() { j.openRollback(id) })
	b.Tooltip = "Start the original " + old + " again; the new VM stays off"
	return b
}

// movedRoll is a moved VM without a plan row whose roll back left the server
// down, or maybe down, as such a row's VM (asRollbackOf, rule 652); else nil.
func (j *Jobs) movedRoll(r JobRow) *PlanVMMore {
	if r.Kind != "vm" && r.Kind != "move" {
		return nil
	}
	rec := j.after.rbFor(r.Name)
	if rec == nil || !(halfRow(r) || r.State == "cutover" && rbUnsure(rec)) {
		return nil
	}
	v := &PlanVMMore{RolledBack: &PlanRollback{At: rec.Finished, Partial: true, NewName: rec.New.Name, Host: rec.New.Host, Message: rec.Message}}
	v.Name = r.Name
	return v
}

// rollbackOf is asRollbackOf: how the roll back of a moved VM ended where no
// plan row says it, and one that changed nothing.
func (j *Jobs) rollbackOf(r JobRow) []ui.Widget {
	if v := j.movedRoll(r); v != nil {
		if b := j.unsureBox(r.Name); b != nil {
			return []ui.Widget{b}
		}
		var acts []ui.Widget
		if b := j.halfAgain(v); b != nil && r.boxActs {
			acts = append(acts, stateRow(b))
		}
		return []ui.Widget{j.halfBox(v, acts...)}
	}
	if r.Kind != "vm" && r.Kind != "move" && r.Kind != "plan" || r.State != "cutover" {
		return nil
	}
	rec := j.after.rbFor(r.Name)
	if rec == nil || rec.State != "failed" || !strings.HasPrefix(rec.Message, "Nothing was rolled back") {
		return nil
	}
	return []ui.Widget{heldLine("", FmtWhen(rec.Finished, j.Now(), false)+": "+flat(rec.Message), nil)}
}
