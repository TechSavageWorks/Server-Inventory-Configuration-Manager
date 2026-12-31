package screens

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// A plan VM's state notes and fixes in its Jobs details (mpStateCell, the
// parts the row's reason and fix button do not already show): why it is
// held or paused, the copy method and its switch, physical-mode RDMs, the
// old server's checks before cutover, Reset change tracking, its test VM,
// and the VDDK, copy-at-cutover and Eject fixes of a failed copy.

// mpEncHomeRe matches vmEncryptedHomeHint (vmware_replicate.go);
// mpEncHomeVddkRe vmEncryptedHomeVDDKHint.
var (
	mpEncHomeRe     = regexp.MustCompile(`Choose the VDDK folder in Help > Settings to copy it while it runs|Fix that and sync again to copy it through VDDK while it runs`)
	mpEncHomeVddkRe = regexp.MustCompile(`Fix that and sync again to copy it through VDDK while it runs`)
	mpEjectRe       = regexp.MustCompile(`Tick Eject CD/DVD and floppy images`)
)

func mpNote(text string, tone ui.Tone) *ui.Label {
	l := ui.Text(text, 12, ui.WeightNormal, tone)
	l.Wrap, l.FzMin = true, 10.5
	return l
}

// mpErrLine is errLine in a VM's notes.
func mpErrLine(text string, tone ui.Tone) ui.Widget { return ui.NewErrLine(mpNote(text, tone)) }

func mpRow(ws ...ui.Widget) *ui.Box {
	b := ui.HBox(8, append(ws, ui.Spacer())...)
	b.Align = ui.AlignCenter
	b.Wrap = true
	return b
}

// gateCheckButton runs the checks before a cutover again (data-mp-gatecheck).
func (j *Jobs) gateCheckButton(p *PlanMore, v *PlanVMMore) *ui.Button {
	plan, id := p.ID, v.ID
	run := func() {
		j.note = "Checking the old server (read only)..."
		j.planPost(map[string]any{"action": "checkGate", "id": plan, "vmIds": []string{id}})
	}
	b := ui.SecondaryButton("Check the old server again", "", run)
	if len(v.Gate.Blocks) > 0 {
		b = ui.PrimaryButton("Check the old server again", run)
	}
	b.Tooltip = "Runs the SQL Server and domain controller checks on the old server again, read only"
	return b
}

// Colors of a plan VM's state cell: .mp-held, .mp-err, .mp-err.explained and
// .vm-note.
const (
	heldInk      = "#7a5608"
	mpErrInk     = "#9b2c22"
	explainedInk = "#6b4a46"
	vmNoteInk    = "#596b80"
)

// heldLine is .mp-held: amber words, a bold lead and a button after them.
func heldLine(lead, text string, tail ui.Widget) ui.Widget {
	return mvRich(lead, heldInk, text, heldInk, tail)
}

// inkErrLine is errLine in a color.
func inkErrLine(text, hex string) ui.Widget {
	l := mpNote(text, ui.ToneText)
	l.ColorFn = mvColor(hex)
	return ui.NewErrLine(l)
}

// stateBtn gives a button of the details pane the icon its words call for.
func stateBtn(b *ui.Button) *ui.Button {
	return b.WordIcon()
}

// stateRow is .mp-row-actions: buttons 8 px under what they belong to.
func stateRow(ws ...ui.Widget) ui.Widget {
	for _, w := range ws {
		if b, ok := w.(*ui.Button); ok {
			stateBtn(b)
		}
	}
	return mvTopPx(8, mpRow(ws...))
}

// missedCutBox is missedCutBox: the text and its two buttons. stopped is a
// cutover that began and stopped by itself (rule 605).
func missedCutBox(text string, can, stopped bool, cut, clear func()) ui.Widget {
	var row []ui.Widget
	if can {
		row = append(row, ui.PrimaryButton(sqMissedFix, cut))
	}
	c := ui.SecondaryButton(clearMissed, "", clear)
	c.Tooltip = "Forgets the time. Copies carry on; cut over whenever you are ready."
	if stopped {
		c.Text, c.Tooltip = clearStopped, "Takes it off the row. Copies carry on; cut over whenever you are ready."
	}
	return ui.VBox(0, heldLine("", text, nil), stateRow(append(row, c)...))
}

// askPlanCut is the plan's own question before a missed cutover, or the
// overdue one of a paused VM, starts now (data-mp-misscut, data-mp-resumecut).
// The row's button and the details ask the same.
func (j *Jobs) askPlanCut(p *PlanMore, v *PlanVMMore) {
	title, button := "Resume and cut over "+v.Name, "Resume and cut over now"
	text := v.Name + " is resumed by itself (the rest of the plan stays as it is) and its scheduled cutover starts now: "
	if v.missed() {
		title, button = "Cut over "+v.Name+" now", "Cut over now"
		text = "Its cutover was scheduled for " + FmtWhen(v.CutoverMissed, j.Now(), false) + " and did not start. It starts now instead: "
		if v.CutoverWhy != "" {
			text = v.missedText(j.Now()) + " It starts again now: "
		}
	}
	j.confirmTo("/api/plans", title, button, []string{text + "its guest is shut down, its last changes are copied and verified, and the Hyper-V VM is created."},
		"I understand "+v.Name+" is shut down and moved now", map[string]any{"action": "resumeCutover", "id": p.ID, "vmIds": []string{v.ID}, "confirm": p.Name}, j.cutNotesBox([]string{v.ID}))
}

// canCut is mpCanCut.
func (v *PlanVMMore) canCut() bool {
	return v.Test == nil && v.Leftover == nil && v.State != "testing" && (v.Method == "offline" || v.Seeded)
}

// rbPart is .mp-rb: a framed part of the state cell, 8 px under what is
// above it.
func rbPart(fill, line string, kids ...ui.Widget) ui.Widget {
	return mvTopPx(8, &NoteBox{Node: ui.Node{Children: []ui.Widget{ui.VBox(4, kids...)}}, Fill: ui.Hex(fill), Line: ui.Hex(line), Pad: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}})
}

// rbTitle is .mp-rb-title.
func rbTitle(text string) *ui.Label {
	l := ui.Text(text, 14, ui.WeightSemibold, ui.ToneText)
	l.FzMin, l.Wrap, l.ColorFn = 10.5, true, mvColor("#74551f")
	return l
}

// greenNote is .mp-notes.
func greenNote(text string) *ui.Label {
	l := mpNote(text, ui.ToneText)
	l.ColorFn = mvColor("#1f6a3a")
	return l
}

// planFail is the failure block under a plan VM's state: what happened in
// plain words with its fix, then the message itself.
func (j *Jobs) planFail(r JobRow, text string, canRetry bool) (out []ui.Widget, fixed bool) {
	ink := mpErrInk
	if e := ErrorExplain(text); e != nil {
		run := j.errFix(r, e.Fix)
		if e.Fix == "retry" && !canRetry || e.Fix == "leftover" && r.Leftover != nil {
			run = nil
		}
		fixed = run != nil && (e.Fix == "retry" || e.Fix == "leftover" || e.Fix == "leftcheckpoint")
		out, ink = append(out, mvTop(4, NewErrHelp(e, e.FixText, run))), explainedInk
	}
	return append(out, inkErrLine(text, ink)), fixed
}

// planStateLines is mpStateCell for a plan VM row that is neither done nor
// rolled back, after its track and state, in the page's order.
func (j *Jobs) planStateLines(r JobRow) []ui.Widget {
	p, v := j.planVM(r)
	if v == nil || p == nil {
		return nil
	}
	if v.State == "done" {
		return nil
	}
	var out []ui.Widget
	plan, id, name, planName := p.ID, v.ID, v.Name, p.Name
	if v.Live == nil && v.Held != "" {
		link := ui.NewLinkButton("Production protection settings", func() {
			if j.OpenSettings != nil {
				j.OpenSettings("production")
			}
		})
		out = append(out, heldLine("", v.Held, link))
	} else if v.Live == nil && v.Waiting != "" {
		out = append(out, heldLine("", v.Waiting, nil))
	}
	if p.Paused || v.Paused {
		t := "Paused. Resume carries on with it."
		for i := range p.VMs {
			if x := &p.VMs[i]; x.ID != v.ID && x.State != "done" && !x.Paused {
				t = "Paused by itself. The rest of the plan " + planName + " carries on."
			}
		}
		if p.Paused {
			t = "Paused with the whole plan " + planName + " (every VM in it). Resume on this row carries on with this VM only."
		}
		if loResumes(v) {
			t = "It was paused. It carries on by itself for the cutover after the clean-up."
		}
		out = append(out, heldLine("", t, nil))
	}
	if v.CutoverBlocked != "" {
		var rc ui.Widget
		if p.Paused || v.Paused {
			b := stateBtn(ui.SecondaryButton("Resume and cut over now", "", func() { j.askPlanCut(p, v) }))
			b.Tooltip = "Resumes " + name + " alone and starts its cutover now"
			rc = b
		}
		out = append(out, heldLine("", v.CutoverBlocked, rc))
	}
	if v.missed() {
		out = append(out, missedCutBox(v.missedText(j.Now()), v.canCut(), v.CutoverWhy != "", func() { j.askPlanCut(p, v) }, func() { j.planPost(map[string]any{"action": "cancelCutover", "id": plan, "vmIds": []string{id}}) }))
	}
	if v.Method == "offline" {
		var live ui.Widget
		if v.State != "cutting" {
			lv := ui.NewLinkButton("Copy it while it runs instead", func() {
				j.planPost(map[string]any{"action": "method", "id": plan, "vmIds": []string{id}, "method": ""})
			})
			lv.Tooltip = "Needs VDDK for a VM with a virtual TPM"
			live = lv
		}
		out = append(out, mvRich("", "", "Copied at its cutover, while shut down: vSphere cannot read it while it runs, so it is off for its whole copy.", vmNoteInk, live))
	}
	if v.RDM == "leave" {
		var ls []string
		for l := range v.PassThrough {
			ls = append(ls, l)
		}
		sort.Strings(ls)
		t := "Physical-mode RDMs are left out of the copy; no host disk is passed through, so attach their LUNs after the cutover."
		if len(ls) > 0 {
			var parts []string
			for _, l := range ls {
				parts = append(parts, "host disk "+jsonText(v.PassThrough[l])+" for "+l)
			}
			t = "Physical-mode RDMs are left out of the copy; at cutover the new VM gets " + strings.Join(parts, ", ") + "."
		}
		out = append(out, mvNote(t))
	}
	placing := r.Placement != nil && r.Placement.Chosen == "" && v.State == "failed" && v.Leftover == nil && !v.isDown()
	if placing {
		out = append(out, j.placeBox(r))
	} else if l := j.placeLine(r, p, v); l != nil {
		out = append(out, l)
	}
	if v.isDown() {
		out = append(out, j.downBox(v.Down, plan, planName, id, name, v.canCut(), v.Error))
	}
	if v.Leftover != nil && r.Leftover != nil && !(v.isDown() && v.Leftover.saidByDown(v.Down)) {
		out = append(out, j.leftoverBoxIn(r, v.isDown(), v.State == "cutting"))
		if db := j.diagBox(r); db != nil {
			out = append(out, db)
		}
	}
	if g := v.Gate; g != nil && g.Test {
		kids := []ui.Widget{heldLine("Cutover waiting for a tested copy:", "nothing was changed.", nil)}
		for _, b := range g.Blocks {
			kids = append(kids, inkErrLine(b, mpErrInk))
		}
		out = append(out, ui.VBox(0, append(kids, stateRow(j.noChecks(plan, id, name, planName, "Cuts "+name+" over now without a tested copy")))...))
	} else if g != nil {
		var kids []ui.Widget
		switch {
		case g.Running:
			kids = append(kids, heldLine("", "Checking the old server (read only)...", nil))
		case len(g.Blocks) > 0:
			kids = append(kids, heldLine("Cutover stopped by the old server's checks:", "nothing was changed. Fix what is listed on the old server, then check again.", nil))
			for _, b := range g.Blocks {
				kids = append(kids, inkErrLine(b, mpErrInk))
			}
		case g.Skipped != "":
			kids = append(kids, heldLine("", g.Skipped, nil))
		default:
			kids = append(kids, heldLine("", "The old server passed its checks "+FmtWhen(g.CheckedAt, j.Now(), false)+".", nil))
		}
		for _, n := range g.Notes {
			kids = append(kids, inkErrLine(n, vmNoteInk))
		}
		if !g.Running {
			check := j.gateCheckButton(p, v)
			acts := []ui.Widget{check}
			if len(g.Blocks) > 0 {
				nc := j.noChecks(plan, id, name, planName, "Cuts "+name+" over now without checking its old server first")
				acts = append(acts, nc)
			}
			kids = append(kids, stateRow(acts...))
		}
		out = append(out, ui.VBox(0, kids...))
	}
	if v.Attention != "" {
		out = append(out, heldLine("Needs attention:", "the last copy round left the VM on vSphere with something to clean up. The next round reads every block until it is clean.", nil))
		fail, _ := j.planFail(r, v.Attention, v.Test == nil && v.Method != "offline" && v.State != "cutting")
		out = append(out, fail...)
	}
	if v.Seeded && v.State != "cutting" && v.Leftover == nil && !v.isDown() {
		if v.ResetCBT {
			out = append(out, mvTopPx(8, mvNote("Change tracking is reset in the next round, which reads every block.")))
		} else {
			paras := []string{"In its next round, changed block tracking on the VMware VM " + name + " is turned off and on again. While it runs, one snapshot is taken and removed in between to apply it, which pauses the VM for a moment, as any copy round does. A record of the VM is saved first.", "That round reads every block of every disk and writes only the parts that differ, so it takes about as long as reading the disks. Nothing else on the VM changes. A VM moved from Hyper-V keeps its tracking and is read in full."}
			understand := "I understand " + name + "'s change tracking is turned off and on again and its next round reads every block"
			if v.Source == "hyperv" {
				paras = []string{"The next round reads every block of every disk of the Hyper-V VM " + name + " and writes only the parts that differ, so it takes about as long as reading the disks. Nothing on the VM changes."}
				understand = "I understand the next round of " + name + " reads every block"
			}
			b := ui.SecondaryButton("Reset change tracking and copy every block…", "", func() {
				j.planConfirm("Reset change tracking of "+name, "Reset and copy every block", paras, understand,
					map[string]any{"action": "resetCBT", "id": plan, "vmIds": []string{id}, "confirm": planName})
			})
			b.Disabled = v.State == "copying" || v.State == "testing" || v.Live != nil
			b.Tooltip = "Use when you think changed block tracking missed changes, for example after a host crash or a snapshot removed outside this application"
			if b.Disabled {
				b.Tooltip = "Wait for the round or the test to end"
			}
			out = append(out, stateRow(b))
		}
	}
	if v.Test != nil && v.Test.Name != "" {
		t := "Test VM " + v.Test.Name
		if v.Test.VMID == "" {
			t += " (its ID was not recorded: Test VM console looks for it; End test cleans up)"
		}
		t += ". Syncs wait until the test ends."
		if !v.Test.NotStarted && len(v.Disks) > 1 {
			t += " Windows Server can keep data disks that are new to it offline: if a drive is missing in the test VM, bring its disk online in Disk Management there. The fix-up after the cutover does that by itself."
		}
		out = append(out, mvNote(t))
		if v.Test.Error != "" {
			out = append(out, ui.NewErrLine(mpNote(v.Test.Error, ui.ToneText)))
		}
	}
	if tb := j.testCheckBox(p, v); tb != nil {
		out = append(out, tb)
	}
	if v.Error != "" && !placing && !(v.isDown() && v.Down.Interrupted) && !(v.Leftover != nil && v.Leftover.FromCutover && v.Leftover.CreateError != "") {
		can := v.State == "failed" && !v.isDown() && v.Leftover == nil && v.Test == nil && v.Method != "offline"
		fail, fixed := j.planFail(r, v.Error, can)
		out = append(out, fail...)
		var acts []ui.Widget
		if can && !fixed && !mpEncHomeRe.MatchString(v.Error) {
			text, tip := v.retryWords()
			rt := ui.SecondaryButton(text, "", func() { j.run("sync", r.Key) })
			rt.Tooltip = tip
			acts = append(acts, rt)
		}
		if v.Method != "offline" && mpEncHomeRe.MatchString(v.Error) {
			if mpEncHomeVddkRe.MatchString(v.Error) {
				rv := ui.SecondaryButton("Retry with VDDK", "", func() { j.planPost(map[string]any{"action": "sync", "id": plan, "vmIds": []string{id}}) })
				rv.Tooltip = "Copies " + name + " again now through VDDK"
				lg := ui.SecondaryButton("Open the VDDK log", "", func() { j.openKind("vddklog") })
				lg.Tooltip = "Opens VixDiskLib's own log on this computer"
				acts = append(acts, rv, lg)
			} else {
				vd := ui.SecondaryButton("Set up VDDK…", "", func() {
					if j.OpenSettings != nil {
						j.OpenSettings("vddk")
					}
				})
				vd.Tooltip = "Opens Help > Settings at the VDDK folder. Then Sync copies " + name + " while it runs."
				acts = append(acts, vd)
			}
			of := ui.SecondaryButton("Copy at cutover, while shut down", "", func() {
				j.planAsk("/api/plans", "Copy "+name+" at cutover", "Copy at cutover", name+" is no longer copied while it runs. At its cutover the guest is shut down through VMware Tools, the whole VM is copied and checked while it is off, and the Hyper-V VM is created. It stays off for that whole copy. Nothing changes until the cutover, and you can switch back.", map[string]any{"action": "method", "id": plan, "vmIds": []string{id}, "method": "offline"}, name)
			})
			of.Tooltip = name + " is copied only when it is cut over, while it is off"
			acts = append(acts, of)
		}
		if !p.Settings.EjectMedia && mpEjectRe.MatchString(v.Error) {
			ej := ui.SecondaryButton("Eject the CD/DVD images and copy again", "", func() { j.ejectAndRetry(plan, id, name, planName) })
			ej.Tooltip = "Turns on Eject CD/DVD and floppy images for this plan and copies " + name + " now"
			acts = append(acts, ej)
		}
		if len(acts) > 0 {
			for _, a := range acts {
				stateBtn(a.(*ui.Button))
			}
			out = append(out, mpRow(acts...))
		}
	}
	// The last two notes of its rounds, then mpVerifyBox and mpSeedBox: a
	// running check or restored copy shows its progress and can be stopped
	// here; the result stays, with its report.
	var notes []string
	for _, n := range v.Notes {
		if !acStaleNote(n, false, v.oldNow() != nil) {
			notes = append(notes, tcPlain(n))
		}
	}
	if len(notes) > 2 {
		notes = notes[len(notes)-2:]
	}
	for _, n := range notes {
		out = append(out, greenNote(n))
	}
	if f := v.Verify; f != nil {
		if f.Running {
			st := ui.NewLinkButton("Stop", j.planAct("stopVerify", plan, id, ""))
			st.Tooltip = "Stops checking the copy; nothing is changed"
			out = append(out, stepBox(fmt.Sprintf("Verifying the copy: %d%%", f.Percent), f.Percent, false, "verify", verifyBits(float64(f.Bytes), float64(f.TotalBytes), float64(f.BytesPerSecond), float64(f.SecondsLeft)), 520), mpRow(st))
		} else {
			tone := ui.ToneWarn
			if f.Passed {
				tone = ui.ToneGood
			}
			kids := []ui.Widget{mpNote(f.Summary, tone)}
			if f.Report != "" {
				open := func(text, ext string) ui.Widget {
					b := ui.NewLinkButton(text, func() { j.openKind("planverify" + ext + ":" + plan + "|" + id) })
					b.Tooltip = f.Report
					if ext != "" {
						b.Tooltip = strings.TrimSuffix(f.Report, ".html") + "." + ext
					}
					return b
				}
				kids = append(kids, mpRow(open("Open the verification report", ""), open("Open in Word", "docx"), open("Open PDF", "pdf")))
			}
			out = append(out, ui.VBox(2, kids...))
		}
	}
	if sd := v.Seed; sd != nil {
		if sd.Running {
			st := ui.NewLinkButton("Stop", j.planAct("stopSeed", plan, id, ""))
			st.Tooltip = "Stops; the disk it was on is put back as it was"
			out = append(out, stepBox(fmt.Sprintf("%s: %d%%", RowWork(PlanVMMore{Seed: sd}, nil, nil, nil).Text, sd.Percent), sd.Percent, false, "active", verifyBits(float64(sd.Bytes), float64(sd.TotalBytes), float64(sd.BytesPerSecond), float64(sd.SecondsLeft)), 520), mpRow(st))
		} else if sd.Summary != "" {
			tone := ui.ToneWarn
			if sd.Passed {
				tone = ui.ToneGood
			}
			out = append(out, mpNote(sd.Summary, tone))
		}
	}
	return []ui.Widget{ui.VBox(0, out...)}
}

// noChecks is the way past a cutover's checks, asked first.
func (j *Jobs) noChecks(plan, id, name, planName, tip string) *ui.Button {
	nc := ui.SecondaryButton("Cut over without the checks", "", func() {
		j.planConfirm("Cut over "+name+" without checking the old server", "Cut over without the checks",
			[]string{name + " is cut over now: its guest is shut down, its last changes are copied and verified, and the Hyper-V VM is created. Its old server is not checked first this time, so a database that is not online or a directory that does not replicate is copied as it is.", "The old VM stays as it is, so Roll back can start it again."},
			"I understand "+name+" is shut down and moved now although its old server did not pass its checks",
			map[string]any{"action": "cutoverNoChecks", "id": plan, "vmIds": []string{id}, "confirm": planName})
	})
	nc.Tooltip = tip
	return nc
}

func jsonText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

// planPost posts one plan action (mpPost) and reads the list again.
func (j *Jobs) planPost(body map[string]any) {
	if j.planBusy {
		return // one action at a time, as mpBusy
	}
	j.planBusy = true
	go func() {
		err := discPost(j.api, "/api/plans", body, nil)
		j.onUI(func() {
			j.planBusy = false
			j.actErr, j.note = "", ""
			if err != nil {
				j.answerErr(err)
			}
			j.showPane()
			j.relayout()
		})
		j.load()
	}()
}

// openKind is /api/open for a kind (VDDK's log).
func (j *Jobs) openKind(kind string) {
	go func() {
		err := discPost(j.api, "/api/open", map[string]any{"kind": kind}, nil)
		if err != nil {
			j.onUI(func() { j.answerErr(err); j.showPane(); j.relayout() })
		}
	}()
}

// ejectAndRetry is mpEjectRetry: the plan's ejectMedia turns on (its other
// settings read fresh and kept), then the VM copies again.
func (j *Jobs) ejectAndRetry(plan, id, name, planName string) {
	if j.ctx == nil {
		return
	}
	// It changes the whole plan from one VM's row, so it always asks (rule 678).
	cfmAskAlways(j.ctx, "Eject CD/DVD images", []string{"Every VM in plan " + planName + " gets its CD/DVD and floppy drives set to a client device, not connected, before its next copy. Each ISO path is recorded first, so it can be put back by hand. Only the drives change.", cfmNames([]string{name})}, "Eject and copy again", func() {
		go func() {
			var raw json.RawMessage
			err := discGet(j.api, "/api/plans", &raw)
			if err == nil {
				var set map[string]any
				for _, p := range jvParse(raw).a("plans") {
					if p.s("id") == plan {
						set = map[string]any(p.o("settings"))
					}
				}
				if set == nil {
					set = map[string]any{}
				}
				set["ejectMedia"] = true
				err = discPost(j.api, "/api/plans", map[string]any{"action": "update", "id": plan, "settings": set}, nil)
				if err == nil {
					err = discPost(j.api, "/api/plans", map[string]any{"action": "sync", "id": plan, "vmIds": []string{id}}, nil)
				}
			}
			j.onUI(func() {
				if err != nil {
					j.answerErr(err)
				}
				j.showPane()
				j.relayout()
			})
			j.load()
		}()
	})
}
