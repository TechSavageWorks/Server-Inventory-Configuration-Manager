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

// planStateLines is mpStateCell for a plan VM row.
func (j *Jobs) planStateLines(r JobRow) []ui.Widget {
	p, v := j.planVM(r)
	if v == nil || p == nil || v.State == "done" {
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
		out = append(out, mpRow(mpNote(v.Held, ui.ToneWarn), link))
	} else if v.Live == nil && v.Waiting != "" {
		out = append(out, mpNote(v.Waiting, ui.ToneWarn))
	}
	if p.Paused || v.Paused {
		t := "Paused by itself. The rest of the plan " + planName + " carries on."
		if p.Paused {
			t = "Paused with the whole plan " + planName + " (every VM in it). Resume on this row carries on with this VM only."
		}
		out = append(out, mpNote(t, ui.ToneWarn))
	}
	if v.Method == "offline" {
		note := mpNote("Copied at its cutover, while shut down: vSphere cannot read it while it runs, so it is off for its whole copy.", ui.ToneMuted)
		if v.State != "cutting" {
			lv := ui.NewLinkButton("Copy it while it runs instead", func() {
				j.planPost(map[string]any{"action": "method", "id": plan, "vmIds": []string{id}, "method": ""})
			})
			lv.Tooltip = "Needs VDDK for a VM with a virtual TPM"
			out = append(out, ui.VBox(2, note, lv))
		} else {
			out = append(out, note)
		}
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
		out = append(out, mpNote(t, ui.ToneMuted))
	}
	if g := v.Gate; g != nil && g.Test {
		kids := []ui.Widget{ui.Text("Cutover waiting for a tested copy: nothing was changed.", 12, ui.WeightSemibold, ui.ToneBad)}
		for _, b := range g.Blocks {
			kids = append(kids, mpNote(b, ui.ToneBad))
		}
		out = append(out, ui.VBox(4, append(kids, mpRow(j.noChecks(plan, id, name, planName, "Cuts "+name+" over now without a tested copy")))...))
	} else if g != nil {
		var kids []ui.Widget
		switch {
		case g.Running:
			kids = append(kids, mpNote("Checking the old server (read only)...", ui.ToneMuted))
		case len(g.Blocks) > 0:
			kids = append(kids, ui.Text("Cutover stopped by the old server's checks: nothing was changed. Fix what is listed on the old server, then check again.", 12, ui.WeightSemibold, ui.ToneBad))
			for _, b := range g.Blocks {
				kids = append(kids, mpNote(b, ui.ToneBad))
			}
		case g.Skipped != "":
			kids = append(kids, mpNote(g.Skipped, ui.ToneMuted))
		default:
			kids = append(kids, mpNote("The old server passed its checks "+FmtWhen(g.CheckedAt, j.Now(), true)+".", ui.ToneGood))
		}
		for _, n := range g.Notes {
			kids = append(kids, mpErrLine(n, ui.ToneMuted))
		}
		if !g.Running {
			check := j.gateCheckButton(p, v)
			acts := []ui.Widget{check}
			if len(g.Blocks) > 0 {
				nc := j.noChecks(plan, id, name, planName, "Cuts "+name+" over now without checking its old server first")
				acts = append(acts, nc)
			}
			kids = append(kids, mpRow(acts...))
		}
		out = append(out, ui.VBox(4, kids...))
	}
	if v.Attention != "" {
		out = append(out, ui.VBox(4, mpNote("Needs attention: the last copy round left the VM on vSphere with something to clean up. The next round reads every block until it is clean.", ui.ToneWarn)))
		if e := ErrorExplain(v.Attention); e != nil {
			run := j.errFix(r, e.Fix)
			if e.Fix == "retry" && (v.Test != nil || v.Method == "offline" || v.State == "cutting") {
				run = nil
			}
			l := mpNote(v.Attention, ui.ToneMuted)
			l.Size = 11
			out = append(out, NewErrHelp(e, e.FixText, run), l)
		} else {
			out = append(out, mpNote(v.Attention, ui.ToneBad))
		}
	}
	if v.Seeded && v.State != "cutting" {
		if v.ResetCBT {
			out = append(out, mpNote("Change tracking is reset in the next round, which reads every block.", ui.ToneMuted))
		} else {
			b := ui.SecondaryButton("Reset change tracking and copy every block…", "", func() {
				j.planConfirm("Reset change tracking of "+name, "Reset and copy every block",
					[]string{"In its next round, changed block tracking on the VMware VM " + name + " is turned off and on again. While it runs, one snapshot is taken and removed in between to apply it, which pauses the VM for a moment, as any copy round does. A record of the VM is saved first.", "That round reads every block of every disk and writes only the parts that differ, so it takes about as long as reading the disks. Nothing else on the VM changes. A VM moved from Hyper-V keeps its tracking and is read in full."},
					"I understand "+name+"'s change tracking is turned off and on again and its next round reads every block",
					map[string]any{"action": "resetCBT", "id": plan, "vmIds": []string{id}, "confirm": planName})
			})
			b.Disabled = v.State == "copying" || v.State == "testing" || v.Live != nil
			b.Tooltip = "Use when you think changed block tracking missed changes, for example after a host crash or a snapshot removed outside this application"
			if b.Disabled {
				b.Tooltip = "Wait for the round or the test to end"
			}
			out = append(out, mpRow(b))
		}
	}
	if v.Test != nil && v.Test.Name != "" {
		t := "Test VM " + v.Test.Name
		if v.Test.VMID == "" {
			t += " (its ID was not recorded: Test VM console looks for it; End test cleans up)"
		}
		out = append(out, mpNote(t+". Syncs wait until the test ends.", ui.ToneMuted))
		if v.Test.Error != "" {
			out = append(out, mpErrLine(v.Test.Error, ui.ToneBad))
		}
	}
	if tb := j.testCheckBox(p, v); tb != nil {
		out = append(out, tb)
	}
	if v.Error != "" {
		var acts []ui.Widget
		if v.State == "failed" && v.Test == nil && v.Method != "offline" && v.Leftover == nil && !mpEncHomeRe.MatchString(v.Error) {
			if e := j.explain(r); e == nil || j.errFix(r, e.Fix) == nil {
				rt := ui.SecondaryButton("Retry", "", func() { j.run("sync", r.Key) })
				rt.Tooltip = "Copies " + name + " again now"
				acts = append(acts, rt)
			}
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
				j.planAsk("/api/plans", "Copy "+name+" at cutover", "Copy at cutover", name+" is no longer copied while it runs. At its cutover the guest is shut down through VMware Tools, the whole VM is copied and checked while it is off, and the Hyper-V VM is created. It stays off for that whole copy. Nothing changes until the cutover, and you can switch back.", map[string]any{"action": "method", "id": plan, "vmIds": []string{id}, "method": "offline"})
			})
			of.Tooltip = name + " is copied only when it is cut over, while it is off"
			acts = append(acts, of)
		}
		if mpEjectRe.MatchString(v.Error) {
			ej := ui.SecondaryButton("Eject the CD/DVD images and copy again", "", func() { j.ejectAndRetry(plan, id, name, planName) })
			ej.Tooltip = "Turns on Eject CD/DVD and floppy images for this plan and copies " + name + " now"
			acts = append(acts, ej)
		}
		if len(acts) > 0 {
			out = append(out, mpRow(acts...))
		}
	}
	// The last two notes of its rounds, then mpVerifyBox and mpSeedBox: a
	// running check or restored copy shows its progress and can be stopped
	// here; the result stays, with its report.
	var notes []string
	for _, n := range v.Notes {
		if !acStaleNote(n, false, v.OldVM != nil) {
			notes = append(notes, tcPlain(n))
		}
	}
	if len(notes) > 2 {
		notes = notes[len(notes)-2:]
	}
	for _, n := range notes {
		out = append(out, mpNote(n, ui.ToneGood))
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
	return out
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
	go func() {
		err := discPost(j.api, "/api/plans", body, nil)
		j.onUI(func() {
			j.actErr, j.note = "", ""
			if err != nil {
				j.actErr = err.Error()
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
			j.onUI(func() { j.actErr = err.Error(); j.showPane(); j.relayout() })
		}
	}()
}

// ejectAndRetry is mpEjectRetry: the plan's ejectMedia turns on (its other
// settings read fresh and kept), then the VM copies again.
func (j *Jobs) ejectAndRetry(plan, id, name, planName string) {
	if j.ctx == nil {
		return
	}
	cfmAsk(j.ctx, "Eject CD/DVD images", []string{"Every VM in plan " + planName + " gets its CD/DVD and floppy drives set to a client device, not connected, before its next copy. Each ISO path is recorded first, so it can be put back by hand. Only the drives change."}, "Eject and copy again", func() {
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
					j.actErr = err.Error()
				}
				j.showPane()
				j.relayout()
			})
			j.load()
		}()
	})
}
