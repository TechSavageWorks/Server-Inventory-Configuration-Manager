package screens

import ui "serverinventory/src/app/nativeui"

// A cutover that left the target prepared and its restart to a person
// (rule 478): the job says so and restarts it on a press.

// lcRestartOf is lcRestartOf: the target's name while its restart is left
// to a person; empty once it restarted, or while it does not answer.
func (r *Replicate) lcRestartOf(agent string, cv *LcView) string {
	if agent == "" || cv == nil || r.state == nil || cv.Running || !cv.Done || cv.Error != "" || !cv.Armed && !cv.Disarmed || rpTime(cv.RolledBack) != "" {
		return ""
	}
	prepared := false
	for _, s := range cv.Steps {
		if s.ID == "restart" {
			return ""
		}
		prepared = prepared || s.ID == "prepare" && s.State == "done"
	}
	_, j, ok := r.job(agent, cv.Job)
	if !prepared || !ok {
		return ""
	}
	// An old server that is off can be last known as still cutting over.
	if a, _ := r.agent(agent); j.Status.State != "cut-over" && (j.Status.State != "cutting-over" || a.Live.Reachable) {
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

// lcInText is a computer's name inside a sentence.
func lcInText(name string) string {
	if name == "This computer" {
		return "this computer"
	}
	return name
}

// lcRestartBox is lcRestartBox: what is left, and Restart.
func (r *Replicate) lcRestartBox(agent string, cv *LcView, name string) ui.Widget {
	k, job := lcStopKey(agent, cv), cv.Job
	start := name
	name = lcInText(name)
	b := ui.PrimaryButton("Restart "+name+"…", nil)
	b.OnClick = func() {
		r.ask("Restart "+name, []string{start + " restarts now and starts as the old server. This computer first checks once more that the old server is off.",
			"Was the old server turned on since the cutover? Then cancel and choose Roll back the move: what was saved on it since then is not on " + name + "."}, "Restart now", false, func() {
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
	}
	if r.lcRestarting[k] {
		b.Text, b.Disabled = "Restarting…", true
	}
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
