package screens

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Verify replication (rpReview*) in Job checks: for a saved job whose
// Windows drive comes over as its files, a quick or full read-only compare
// of the copied shares, permissions and drive roots on the target, its
// findings, an exported report, and the repair of listed permissions.

type rpReviewRow struct {
	State, Drive, Path, Detail string
}

// rpReviewResult is the target's review (Go field names, as the page reads).
type rpReviewResult struct {
	ID, Mode, Status, Job, Source, Started, Finished string
	Checked, Differences, Pending, Unreadable        int
	Repaired, Omitted, Eligible                      int
	Stale, Partial, Running                          bool
	Drives                                           map[string]int
	Rows                                             []rpReviewRow
}

type rpReview struct {
	e      *rpEditor
	tid    string
	result rpReviewResult
	busy   bool
	seq    int
	err    string
	text   string

	box                         *ui.Box
	quick, full, cancel, export *ui.Button
	status                      *ui.Label
	rows                        *ui.TextArea
	fixRow                      *ui.Box
	fix                         *ui.Button
	fixHelp                     *ui.Label
	confirm                     *ui.Box
	confirmText                 *ui.Label
	doFix                       *ui.Button
}

// reviewOn is rpReviewBind's test.
func (e *rpEditor) reviewOn() bool {
	pl := e.editPlan()
	return e.job != nil && pl != nil && pl.Job == e.job.Spec.ID && pl.Agent == e.agent && pl.SystemMethod == "files" && e.supportsFiles()
}

// reviewCard is the checks drawer's Verify replication section.
func (e *rpEditor) reviewCard() ui.Widget {
	v := &rpReview{e: e, tid: e.tid()}
	if e.review != nil && e.review.tid == v.tid {
		v.result = e.review.result
	}
	e.review = v
	v.quick = ui.SecondaryButton("Quick check", "", func() { v.request("reviewQuick") })
	v.full = ui.SecondaryButton("Full check", "", func() { v.request("reviewFull") })
	v.cancel = ui.SecondaryButton("Cancel check", "", func() { v.request("reviewCancel") })
	v.export = ui.SecondaryButton("Export report", "", v.exportReport)
	btns := ui.HBox(8, v.quick, v.full, v.cancel, v.export)
	btns.Wrap, btns.RowGap = true, 8
	v.status = formHelp("")
	v.rows = &ui.TextArea{ReadOnly: true, Mono: true, Fill: logFill, Line: logLine, Ink: logInk}
	v.rows.Rows = 8
	v.rows.Label = "Verification findings"
	v.fix = ui.SecondaryButton("Repair discrepancies", "", v.askFix)
	v.fixHelp = formHelp("")
	v.fixRow = ui.HBox(8, v.fix, grow(v.fixHelp))
	v.fixRow.Align = ui.AlignCenter
	v.confirmText = formHelp("")
	noFix := ui.SecondaryButton("Cancel", "", func() { v.confirm.Hidden = true; e.r.relayout() })
	v.doFix = ui.SecondaryButton("Apply permissions", "", func() {
		if !v.confirm.Hidden {
			v.request("reviewRepair")
		}
	})
	v.confirm = ui.VBox(6, v.confirmText, ui.HBox(8, noFix, v.doFix))
	v.confirm.Hidden = true
	v.box = ui.VBox(8,
		subhead("Verify replication"),
		formHelp("Quick checks persistent shares, share permissions and drive roots. Full also compares ownership, access, inheritance and auditing on copied files and folders. Both use the saved job and leave copying running. Full can add disk and network load. Reports show the first 500 findings."),
		btns, v.status, v.rows, v.fixRow, v.confirm,
		formHelp("Live results can change. Recheck pending items after copying. The final cutover check is still required."))
	v.box.Hidden = !e.reviewOn()
	v.draw()
	if !v.box.Hidden {
		v.request("reviewStatus")
	}
	return v.box
}

// sync is rpReviewBind while the drawer is open.
func (v *rpReview) sync() {
	on := v.e.reviewOn()
	if v.box.Hidden == !on {
		v.buttons()
		return
	}
	v.box.Hidden = !on
	if on {
		v.request("reviewStatus")
	}
}

// buttons is rpReviewButtons.
func (v *rpReview) buttons() {
	r, copying := v.result, false
	if st := v.e.fv.state(); st != nil {
		copying = st.Running
	}
	run := r.Running
	v.quick.Disabled, v.full.Disabled = v.busy || run, v.busy || run
	v.cancel.Base().Hidden = !run
	v.export.Disabled = run || r.ID == ""
	v.fixRow.Hidden = run || r.Eligible == 0 || r.Partial || r.Stale
	v.fix.Disabled = copying || run || v.busy || r.Eligible == 0
	v.doFix.Disabled = v.fix.Disabled
	v.fixHelp.Text = "Only listed file permissions can be repaired. Share differences need a fresh copy or review."
	if copying {
		v.fixHelp.Text = "Wait for the copy to finish."
	}
	if copying || run {
		v.confirm.Hidden = true
	}
}

// draw is rpReviewDraw.
func (v *rpReview) draw() {
	r := v.result
	summary := ""
	if r.ID != "" {
		summary = r.Mode + " • " + r.Status + " " + strconv.Itoa(r.Checked) + " checked, " + strconv.Itoa(r.Differences) + " different, " + strconv.Itoa(r.Pending) + " pending, " + strconv.Itoa(r.Unreadable) + " not checked, " + strconv.Itoa(r.Repaired) + " repaired."
	}
	if r.Stale {
		summary += " Earlier results. Run a new check."
	}
	if r.Omitted > 0 {
		summary += " " + strconv.Itoa(r.Omitted) + " more findings omitted."
	}
	var lines []string
	var keys []string
	for k := range r.Drives {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		lines = append(lines, k+"   "+strconv.Itoa(r.Drives[k])+" checked")
	}
	for _, x := range r.Rows {
		sep := ":\\"
		if x.Drive == "Shares" {
			sep = "   "
		}
		lines = append(lines, x.State+"   "+x.Drive+sep+x.Path+"   "+x.Detail)
	}
	if v.err != "" {
		summary = v.err
	}
	v.status.Text = summary
	v.status.Hidden = summary == ""
	v.rows.SetValue(strings.Join(lines, "\n"))
	v.rows.Base().Hidden = len(lines) == 0
	v.text = strings.Join(append([]string{"Replication verification", r.Job, r.Source, r.Started, r.Finished, summary, "Live observation of saved file mappings. Normal copy exclusions apply. Final verification is still required.", ""}, lines...), "\r\n")
	v.buttons()
	v.e.r.relayout()
}

// request is rpReviewRequest; a running check is asked again every 2 s.
func (v *rpReview) request(action string) {
	e := v.e
	if e.review != v || v.tid != e.tid() || e.closed {
		return
	}
	if v.busy && action != "reviewCancel" {
		return
	}
	v.busy = true
	v.buttons()
	v.seq++
	n := v.seq
	body := map[string]any{"action": action, "job": e.job.Spec.ID, "agent": e.agent, "revision": v.result.ID}
	if action == "reviewRepair" {
		body["confirm"] = "Repair listed permissions"
	}
	v.confirm.Hidden = true
	api, tid := e.r.api, v.tid
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var out struct {
			Review *rpReviewResult `json:"review"`
		}
		err := api.Post(ctx, vsURL(tid, ""), body, &out)
		e.r.onUI(func() {
			if e.review != v || v.tid != e.tid() || v.seq != n || e.closed {
				return
			}
			v.busy = false
			v.err = ""
			if err != nil || out.Review == nil {
				v.result = rpReviewResult{}
				v.err = "Update the receiver to check replication."
				if err != nil {
					v.err = err.Error()
				}
				v.draw()
				return
			}
			v.result = *out.Review
			v.draw()
			if v.result.Running {
				go func() {
					time.Sleep(2 * time.Second)
					e.r.onUI(func() {
						if v.seq == n && v.box != nil && !v.box.Hidden {
							v.request("reviewStatus")
						}
					})
				}()
			}
		})
	}()
}

// askFix shows the repair question in place.
func (v *rpReview) askFix() {
	r := v.result
	v.confirmText.Text = "Apply the original permissions to " + strconv.Itoa(r.Eligible) + " listed items on the receiving computer for " + r.Job + "? This can change access, ownership and auditing. No files will be copied or shares published. Changes already applied will remain if cancelled."
	v.confirm.Hidden = false
	v.e.r.relayout()
}

// exportReport is rpExportReview: the findings saved as a text file.
func (v *rpReview) exportReport() {
	if v.result.ID == "" || v.result.Running {
		return
	}
	e, text := v.e, v.text
	api := e.r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var out struct {
			Path      string `json:"path"`
			Cancelled bool   `json:"cancelled"`
		}
		err := api.Post(ctx, "/api/savetext", map[string]any{"name": "Replication verification", "text": text}, &out)
		e.r.onUI(func() {
			if e.review != v || out.Cancelled {
				return
			}
			if err != nil {
				e.say(err.Error(), true)
				return
			}
			e.say("Report saved to "+out.Path, false)
		})
	}()
}
