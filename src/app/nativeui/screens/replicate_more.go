package screens

import (
	"encoding/json"

	ui "serverinventory/src/app/nativeui"
)

// The job pane's More tasks that open their own windows: Verify copy…,
// Show log and Open this computer's receiver log (rpPaneRender).

// localReceiverRunning reads the state's local receiver.
func (r *Replicate) localReceiverRunning() bool {
	if r.state == nil || len(r.state.Local) == 0 {
		return false
	}
	var l struct {
		Running bool `json:"running"`
	}
	_ = json.Unmarshal(r.state.Local, &l)
	return l.Running
}

func (r *Replicate) paneMore(a RpAgentRow, j RpJob, seeded, done bool) (verify, logs []*ui.Task) {
	agentID, jobID, spec, st := a.ID, j.Spec.ID, j.Spec, j.Status
	off := r.busy
	hasBlock := len(spec.Disks) > 0
	if j.RecoveryTracking && hasBlock && !spec.FilesOnly && !spec.AllowLive && seeded && !done {
		dis := off || !a.Live.Reachable || st.State != "idle" || st.Native != nil || st.Rehearsing || st.RestoringServices || st.PauseAfterRound || rpCutAt(j) != ""
		tip := "Compare and verify the primary disks while the original server runs."
		if dis {
			tip = "Wait for the job to be idle with no scheduled cutover."
		}
		verify = append(verify, &ui.Task{Text: "Verify copy…", Disabled: dis, Tooltip: tip, OnClick: func() { r.askVerifyCopy(agentID, jobID, spec.Name) }})
	}
	logs = append(logs, &ui.Task{Text: "Show log", Icon: "log", Disabled: off, OnClick: func() { r.openJobLog(agentID, jobID, false) }})
	localRecv := spec.Local || r.state.isLocal(spec.Receiver.Address) || r.localReceiverRunning()
	if hasBlock && localRecv {
		logs = append(logs, &ui.Task{Text: "Open this computer's receiver log", Disabled: off, OnClick: func() {
			r.post("/api/open", map[string]any{"kind": "receiverlog"}, func(err error) {
				if err != nil {
					r.note, r.isErr = "The receiver log could not be opened: "+err.Error()+" It is written only on the computer that receives the copies, once its receiver has started.", true
					return
				}
				r.note, r.isErr = "The receiver log opened.", false
			})
		}})
	}
	return verify, logs
}

// verifyWhenReady presses the job's Verify copy, or says why it can't yet.
func (r *Replicate) verifyWhenReady(agent, job string) {
	if a, j, ok := r.job(agent, job); ok {
		verify, _ := r.paneMore(a, j, rpSeeded(j), j.Status.State == "cut-over" || r.cutCarries(agent, j) != nil)
		if len(verify) > 0 && !verify[0].Disabled {
			verify[0].OnClick()
			return
		}
	}
	r.note, r.isErr = "Wait for the initial copy to finish, then choose Verify copy on this job.", false
	r.refresh()
}

// askVerifyCopy is rpVerifyCopy's question (cfmAsk with force).
func (r *Replicate) askVerifyCopy(agent, job, name string) {
	if r.ctx == nil {
		return
	}
	var d *ui.Dialog
	run := ui.PrimaryButton("Verify copy", func() {
		d.Close()
		r.jobAction(agent, job, "verify-copy", nil)
	})
	cancel := ui.SecondaryButton("Cancel", "", func() { d.Close() })
	d = ui.NewDialog("Verify the primary disks of "+name+"?", ui.VBox(8,
		formHelp("This check takes a new snapshot, compares every selected disk, copies differences and reads the primary copy back. It can take as long as a full copy."),
		formHelp("Services keep running. This check covers primary disks only. File drives, other targets and application recovery need separate checks.")), cancel, run)
	d.Show(r.ctx)
}
