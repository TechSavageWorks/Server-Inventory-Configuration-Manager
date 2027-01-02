package screens

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// rpLivePass is #rpLivePass and #rpLiveStatus for one job: the drive
// copies of a live move that need the source account's password.
type rpLivePass struct {
	agent, job string
	need       bool
	user       string
	status     string
	field      *ui.TextField
	remember   *ui.Checkbox
	// keep: a restart dropped the password, so the row asks for it before
	// the cutover does (rpLivePassSync); kept hides it once it worked.
	keep, kept bool
}

// rpReconnectChoice is rpCanReconnect's answer.
type rpReconnectChoice struct {
	Agent, Job, Source, Letter, To, Target string
}

var rpPasswordErr = regexp.MustCompile(`(?i)password`)

// canReconnect is rpCanReconnect: a paused files-only job whose one
// system drive has no destination yet but has a finished pass, so the
// Windows files already copied can be reused.
func (r *Replicate) canReconnect(agentID, jobID string) *rpReconnectChoice {
	a, j, ok := r.job(agentID, jobID)
	if !ok || !(j.Spec.FilesOnly && len(j.Spec.Disks) == 0) || !a.Live.Reachable || j.Status.State != "paused" ||
		len(j.Spec.Also) > 0 || j.Spec.Receiver.Then != nil || rpCutAt(j) != "" {
		return nil
	}
	tid := r.cutTargetID(j)
	if tid == "" && !r.state.isLocal(j.Spec.Receiver.Address) {
		return nil
	}
	pl := r.net.livePlanFor(agentID, j)
	if pl == nil || !pl.Paused || pl.JobUnavailable || pl.Job != jobID || pl.Agent != agentID || pl.Source == "" {
		return nil
	}
	var systems []VSPair
	for _, p := range pl.Pairs {
		if p.System {
			systems = append(systems, p)
		}
	}
	if len(systems) != 1 {
		return nil
	}
	p := systems[0]
	if p.Dest != "" || !(p.UsedBytes > 0 && p.SourceBytes > 0) || rpTime(p.LastPass) == "" || !(p.SyncedBytes > 0 || p.DestUsed > 0) {
		return nil
	}
	for _, q := range pl.Pairs {
		if q.State == "running" {
			return nil
		}
	}
	return &rpReconnectChoice{Agent: agentID, Job: jobID, Source: pl.Source, Letter: p.Letter, To: j.Spec.Receiver.Address, Target: tid}
}

const rpReconnectHint = "Check the original folder and reuse the files already copied. The job stays paused."

// reconnectRow is #rpReconnectRow: Reconnect Windows files and its hint.
func (r *Replicate) reconnectRow(agentID, jobID string) []ui.Widget {
	c := r.canReconnect(agentID, jobID)
	if c == nil {
		return nil
	}
	hint := rpReconnectHint
	if r.rcBusy {
		hint = "Checking the paused job, existing files and free space…"
	}
	b := ui.SecondaryButton("Reconnect Windows files", "", func() { r.reconnect(agentID, jobID) })
	b.Disabled = r.busy || r.rcBusy
	h := formHelp(hint)
	row := ui.HBox(10, b, grow(h))
	row.Align = ui.AlignCenter
	return []ui.Widget{row}
}

// reconnect is #rpReconnect's click: ask, then reconnect-system on the
// target that holds the plan.
func (r *Replicate) reconnect(agentID, jobID string) {
	c := r.canReconnect(agentID, jobID)
	if c == nil || r.busy || r.rcBusy {
		return
	}
	r.ask("Reconnect Windows files?", []string{
		"Check the original " + c.Letter + ": file copy from " + c.Source + " on " + c.To + ". The check uses the last source readings and measures the space available on the target.",
		"If the files fit, the job will use the Windows swap at restart and stay paused. When you resume, it compares the files and copies changes. Other drives keep their destinations. Neither computer will restart now.",
	}, "Reconnect", false, func() {
		now := r.canReconnect(agentID, jobID)
		if r.busy || now == nil || *now != *c {
			return
		}
		r.rcBusy = true
		r.showPane()
		r.relayout()
		api := r.api
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			var out struct {
				Plan *VSPlan `json:"plan"`
			}
			err := api.Post(ctx, vsURL(c.Target, ""), map[string]any{"action": "reconnect-system", "agent": c.Agent, "job": c.Job}, &out)
			r.onUI(func() {
				r.rcBusy = false
				switch {
				case err != nil:
					r.note, r.isErr = err.Error(), true
				case rpReconnected(out.Plan, c):
					dest := ""
					for _, p := range out.Plan.Pairs {
						if p.System {
							dest = p.Dest
						}
					}
					r.note, r.isErr = "Windows files reconnected at "+dest+" The job is paused. Choose Resume to compare files and copy changes.", false
				default:
					r.note, r.isErr = "The target did not confirm the Windows folder. Check the drive before resuming.", true
				}
				r.showPane()
				r.relayout()
			})
			r.load()
		}()
	})
}

func rpReconnected(pl *VSPlan, c *rpReconnectChoice) bool {
	if pl == nil || !pl.Paused || pl.Agent != c.Agent || pl.Job != c.Job || pl.SystemMethod != "files" {
		return false
	}
	for _, p := range pl.Pairs {
		if p.System {
			return p.Dest != "" && p.StagePending
		}
	}
	return false
}

// syncAll is rpSyncAll: a round for the job, and the live drive copies
// that are due.
func (r *Replicate) syncAll(agentID, jobID string) {
	r.jobAction(agentID, jobID, "sync", nil)
	_, j, ok := r.job(agentID, jobID)
	if !ok {
		return
	}
	pl := r.net.livePlanFor(agentID, j)
	if pl == nil {
		return
	}
	for _, p := range pl.Pairs {
		if p.Dest != "" && !p.FinalOK && p.State != "running" {
			r.liveCopy(agentID, jobID, "")
			return
		}
	}
}

// liveCopy is rpLiveCopy: start the drive copies; a refusal that wants
// the source account's password shows the password row.
func (r *Replicate) liveCopy(agentID, jobID, pw string) {
	_, j, ok := r.job(agentID, jobID)
	if !ok {
		return
	}
	pl := r.net.livePlanFor(agentID, j)
	if pl == nil {
		return
	}
	lp := r.livePassFor(agentID, jobID)
	lp.status = "Starting the drive copies…"
	user := pl.User
	tid := r.cutTargetID(j)
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, vsURL(tid, ""), map[string]any{"action": "sync", "agent": agentID, "job": jobID, "password": pw}, &raw)
		r.onUI(func() {
			lp.field.SetValue("")
			lp.need = err != nil && rpPasswordErr.MatchString(err.Error()) && user != ""
			lp.user = user
			switch {
			case lp.need:
				lp.status = "Type the password of " + user + " to copy the drives; it is kept only while the application is open."
			case err != nil:
				lp.status = err.Error()
			default:
				lp.status = driveCopiesStarted
				time.AfterFunc(20*time.Second, func() {
					r.onUI(func() {
						if lp.status == driveCopiesStarted {
							lp.status = ""
							r.showPane()
							r.relayout()
						}
					})
				})
			}
			r.showPane()
			r.relayout()
			if lp.need && r.ctx != nil {
				r.ctx.Focus(lp.field)
			}
		})
		r.load()
	}()
}

func (r *Replicate) livePassFor(agentID, jobID string) *rpLivePass {
	if r.lp == nil || r.lp.agent != agentID || r.lp.job != jobID {
		f := formInput("", 220)
		f.Password = true
		lp := &rpLivePass{agent: agentID, job: jobID, field: f, remember: ui.NewCheckbox("", false, nil)}
		lp.remember.Wrap = true
		r.lp = lp
		f.OnEnter = func() { r.livePassGo(lp) }
	}
	return r.lp
}

// livePassGo is rpLiveCopy's button: keep the password a restart dropped, or
// start the drive copies with it.
func (r *Replicate) livePassGo(lp *rpLivePass) {
	if lp.keep && lp.field.Value != "" {
		r.keepPassword(lp)
		return
	}
	if lp.field.Value == "" {
		lp.status = "Type the password first."
		r.showPane()
		r.relayout()
		if r.ctx != nil {
			r.ctx.Focus(lp.field)
		}
		return
	}
	r.liveCopy(lp.agent, lp.job, lp.field.Value)
}

// livePassRow is #rpLivePass, #rpLivePassKeep and #rpLiveStatus while they
// have something to say for this job (rpLivePassSync).
func (r *Replicate) livePassRow(agentID, jobID string) []ui.Widget {
	_, j, ok := r.job(agentID, jobID)
	if !ok {
		return nil
	}
	if user := r.passwordNeeded(agentID, j); user != "" {
		if lp := r.livePassFor(agentID, jobID); !lp.keep {
			lp.keep, lp.kept, lp.need, lp.user = true, false, false, user
			lp.field.SetValue("")
			lp.status = "The drive copies need the password of " + user + " again: it is not held any more, or the old server refused it."
		}
	} else if lp := r.lp; lp != nil && lp.agent == agentID && lp.job == jobID && lp.keep {
		lp.keep, lp.kept, lp.status = false, false, ""
		lp.field.SetValue("")
	}
	lp := r.lp
	if lp == nil || lp.agent != agentID || lp.job != jobID {
		return nil
	}
	var out []ui.Widget
	if lp.need || lp.keep && !lp.kept {
		label, button := "Password", "Copy the drives"
		if lp.user != "" {
			label = "Password of " + lp.user
		}
		if lp.keep {
			button = "Use this password"
		}
		row := &fieldsBox{look: ui.RowFields}
		row.Children = []ui.Widget{endRow(formField(label, lp.field), ui.SecondaryButton(button, "", func() { r.livePassGo(lp) }))}
		out = append(out, row)
		if lp.keep {
			lp.remember.Text = r.rememberText(j)
			out = append(out, lp.remember)
		}
	}
	if strings.TrimSpace(lp.status) != "" {
		out = append(out, formHelp(lp.status))
	}
	return out
}

// driveCopiesStarted goes away by itself: the drive cards show the copies.
const driveCopiesStarted = "Drive copies started."
