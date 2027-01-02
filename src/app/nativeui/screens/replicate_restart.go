package screens

import ui "serverinventory/src/app/nativeui"

// A cutover that left the target prepared and its restart to a person
// (rule 478): the job says so and restarts it on a press.

// restartReady is what a row says while that restart waits.
const restartReady = "Ready to restart"

// lcRestartOf is lcRestartOf: the target's name while its restart is left
// to a person; empty once it restarted, or while it does not answer.
func (r *Replicate) lcRestartOf(agent string, cv *LcView) string {
	if agent == "" || cv == nil || r.state == nil || cv.Running || !cv.Done || cv.Error != "" || !cv.Armed && !cv.Disarmed || rpTime(cv.RolledBack) != "" {
		return ""
	}
	// A failover only prepares this computer. The job of its dead server
	// stays as it was last heard (rule 702).
	prepared, failover := false, true
	for _, s := range cv.Steps {
		if s.ID == "restart" {
			return ""
		}
		failover = failover && s.ID == "prepare"
		prepared = prepared || s.ID == "prepare" && s.State == "done"
	}
	_, j, ok := r.job(agent, cv.Job)
	if !prepared || !ok {
		return ""
	}
	// An old server that is off can be last known as still cutting over.
	if a, _ := r.agent(agent); j.Status.State != "cut-over" && (a.Live.Reachable || j.Status.State != "cutting-over" && !failover) {
		return ""
	}
	t := rpTargetForJob(r.state, j)
	if t == nil {
		return "This computer"
	}
	if !t.IsLocal && (!t.Live.Reachable || t.Live.Info == nil || !contains(t.Live.Info.Capabilities, "restart-prepared")) {
		return ""
	}
	if n := targetName(*t); n != "" {
		return n
	}
	return "This computer"
}

// failedOver says that the old server is gone and its failover waits for the
// restart: nothing more is copied, whatever the job was last heard to do.
func (r *Replicate) failedOver(agent string, j RpJob) bool {
	cv := r.lcRowView(agent, j)
	return j.Status.State != "cutting-over" && cv != nil && r.lcRestartOf(agent, cv) != ""
}

// lcAsked is the open question about a prepared target's restart.
type lcAsked struct {
	agent, job     string
	started, again string // what the cutover said when it was asked
	dlg            *ui.Dialog
}

// lcAskSync closes that question once its cutover changed, and says so (rule
// 690). A target that only does not answer keeps its question.
func (r *Replicate) lcAskSync() {
	a := r.lcQuestion
	if a == nil || r.state == nil {
		return
	}
	cv := r.rpLiveCutoverFor(a.agent, a.job)
	if _, j, ok := r.job(a.agent, a.job); ok {
		if t := rpTargetForJob(r.state, j); t != nil && !t.IsLocal && !t.Live.Reachable {
			return
		}
	}
	if cv == nil || cv.Started == a.started && r.lcRestartOf(a.agent, cv) != "" {
		return
	}
	a.dlg.Close()
	r.lcQuestion = nil
	text := "The cutover changed meanwhile, so the question about the restart was closed. Nothing was restarted from here."
	if lcOnAgain(cv) != a.again {
		text = "The old server is on again, so the cutover stopped and the question about the restart was closed. Nothing was restarted."
	}
	r.notice(text, false)
}

// lcOnAgain is when the old server was seen on again, as far as cv knows.
func lcOnAgain(cv *LcView) string { return rpTime(cv.StartedAgain) + "|" + rpTime(cv.CameBack) }

// lcInText is a computer's name inside a sentence.
func lcInText(name string) string {
	if name == "This computer" {
		return "this computer"
	}
	return name
}

// lcRestartBox is lcRestartBox: what is left, and Restart.
func (r *Replicate) lcRestartBox(agent string, cv *LcView, name string) ui.Widget {
	start := name
	name = lcInText(name)
	text, run := r.lcRestartAct(agent, cv, start)
	b := ui.PrimaryButton(text, run)
	b.Disabled = run == nil
	title := bodyText(start+" is ready. Restart it to finish the move", 14, ui.WeightSemibold, "#1b2942")
	title.Wrap = true
	by := "Restarting " + name + " in Windows does the same."
	if !cv.Armed {
		by = "Use this button: a restart in Windows alone would start its own Windows."
	}
	box := ui.VBox(4, title,
		formHelp("It then starts as the old server, with its name and address. The old server's services stay stopped until then. "+by), ui.HBox(8, b))
	box.StyleFn = lcNowStyle("needs-you")
	return box
}

// lcRestartAct is lcRestartButton: its words and its press; no press while
// the restart is on its way.
func (r *Replicate) lcRestartAct(agent string, cv *LcView, name string) (string, func()) {
	k, job := lcStopKey(agent, cv), cv.Job
	if r.lcRestarting[k] {
		return "Restarting…", nil
	}
	start := name
	name = lcInText(name)
	warn := "Was the old server turned on since the cutover? Then cancel and choose Roll back the move: what was saved on it since then is not on " + name + "."
	if cv.Failover { // there is nothing to roll back (rule 719)
		warn = "Was the old server turned on again? Then cancel. Once it answers here, nothing is taken over, and Start drive copies goes on copying from it."
	}
	return "Restart " + name + "…", func() {
		d := cfmAskAlert(r.ctx, "Restart "+name, "", []string{start + " restarts now and starts as the old server. This computer first checks once more that the old server is off.",
			warn}, "Restart now", func() {
			if r.lcRestarting[k] {
				return
			}
			if r.lcRestarting == nil {
				r.lcRestarting = map[string]bool{}
			}
			r.lcRestarting[k] = true
			r.refresh()
			r.relayout()
			r.lcPost(agent, job, map[string]any{"action": "restart-prepared"}, func(error, map[string]any) {
				delete(r.lcRestarting, k)
				r.refresh()
				r.relayout()
			})
		})
		if d != nil {
			a := &lcAsked{agent: agent, job: job, started: cv.Started, again: lcOnAgain(cv), dlg: d}
			was := d.OnClose
			d.OnClose = func() {
				if r.lcQuestion == a {
					r.lcQuestion = nil
				}
				if was != nil {
					was()
				}
			}
			r.lcQuestion = a
		}
	}
}

// RestartOf is the restart that a job's finished cutover or failover left to
// a person, for the job's row in Jobs (rule 702); "" when there is none.
// changed says that a newer state was read.
func (r *Replicate) RestartOf(x *ui.Ctx, agent, job string, changed func()) (string, func()) {
	r.readOld(changed)
	if r.ctx == nil {
		r.ctx = x
	}
	cv := r.rpLiveCutoverFor(agent, job)
	if cv == nil || cv.Job != job {
		return "", nil
	}
	name := r.lcRestartOf(agent, cv)
	if name == "" {
		return "", nil
	}
	return r.lcRestartAct(agent, cv, name)
}
