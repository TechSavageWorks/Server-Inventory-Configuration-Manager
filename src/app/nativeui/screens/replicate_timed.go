package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Replicate servers' part of rules 386, 388, 398 and 399: the time a live
// move's target keeps for its cutover, an older Target Service that is
// updated with one press, and a rollback its target was not told of.

// RpTimed is lcTimed: the cutover time the job's target keeps, and why it
// did not start or stopped.
type RpTimed struct {
	At      string `json:"at"`
	Problem string `json:"problem"`
	Missed  string `json:"missed"`
	Started bool   `json:"started"`
}

// rpCutAt is rpCutAt: a live move's time is kept by its target, any other
// job's by the agent.
func rpCutAt(j RpJob) string {
	if t := rpTime(j.Spec.CutoverAt); t != "" {
		return t
	}
	if t := j.TimedCutover; t != nil && rpTime(t.Missed) == "" {
		return rpTime(t.At)
	}
	return ""
}

// rpCutMissed is rpCutMissed: why a set cutover did not happen, or "".
func rpCutMissed(j RpJob, now time.Time) string {
	t := j.TimedCutover
	if t == nil || rpTime(t.Missed) == "" {
		return ""
	}
	how := " was not started: "
	if t.Started {
		how = " started and then stopped: "
	}
	return "The cutover scheduled for " + FmtWhen(t.At, now, false) + how + strings.TrimSuffix(t.Problem, ".") + ". Review the readiness, then schedule it again or cut over now."
}

// rpCutAsked is rpCutAsked (rule 424): a cutover was asked for and
// everything is compared first, while the services run.
func rpCutAsked(j RpJob) bool {
	st := j.Status
	return st.State != "cut-over" && st.State != "cutting-over" && rpTime(st.CutoverAsked) != ""
}

// rpCutSays is what the job's status line and advice say about its set
// cutover, or "". asked is what they say of one that is being prepared.
func rpCutSays(j RpJob, now time.Time, asked string) string {
	st := j.Status.State
	if st == "cut-over" || st == "cutting-over" {
		return ""
	}
	if m := rpCutMissed(j, now); m != "" {
		return m
	}
	if rpCutAsked(j) {
		return asked
	}
	if at := rpCutAt(j); st == "paused" && at != "" {
		return "Paused. The cutover on " + FmtWhen(at, now, false) + " resumes it and copies what changed first."
	}
	return ""
}

func rpEndedWhy(j RpJob) string {
	if j.calledOff {
		return "The old server came back before the failover finished, so nothing was taken over. Start drive copies goes on copying from it, and removes what the failover prepared."
	}
	return "The drives of " + j.Spec.Name + " had their last copy, so nothing copies them now. Cut over also copies them again."
}

func targetName(t RpTargetRow) string {
	if t.Name != "" {
		return t.Name
	}
	return t.Address
}

// rollbackUntold is rpRollbackUntold: the old server was rolled back, but
// its target was off or away then and still holds the copy until it is told.
func (r *Replicate) rollbackUntold(agentID string, j RpJob) bool {
	st := j.Status
	switch st.State {
	case "paused", "idle", "syncing", "error", "held":
	default:
		return false
	}
	if rpTime(st.CutoverDone) == "" || st.RestoringServices {
		return false
	}
	if st.State == "held" && strings.Contains(st.Message, "as the moved server") {
		return true
	}
	cv := r.rpLiveCutoverFor(agentID, j.Spec.ID)
	return cv != nil && !cv.Running && lcDone(cv)
}

const untoldTip = "The target was not told about the rollback, so it still holds the copy. Turn it on in its own Windows, then finish the rollback here."

// targetOlder is rpTargetOlder: the Target Service that holds a job which
// still replicates when it is older than this app, or nil.
func (r *Replicate) targetOlder(agentID string, j RpJob) *RpTargetRow {
	switch j.Status.State {
	case "idle", "syncing", "error", "paused":
	default:
		return nil
	}
	if r.state == nil {
		return nil
	}
	t := rpTargetForJob(r.state, j)
	if t == nil || t.IsLocal || !t.Live.Reachable || t.Live.Info == nil || !rpOlder(t.Live.Info.Version, r.state.ConsoleVersion) {
		return nil
	}
	if cut := r.rpLiveCutoverFor(agentID, j.Spec.ID); cut != nil && (cut.Running || cut.Paused != nil) {
		return nil
	}
	return t
}

// targetStale is rpTargetStale: a paired Target Service that answers and is
// older than this app, with or without a job (rule 497). Never while it cuts
// over.
func (r *Replicate) targetStale(t RpTargetRow) bool {
	i := t.Live.Info
	return r.state != nil && !t.IsLocal && t.Live.Reachable && !t.Live.NeedsKey && i != nil && rpOlder(i.Version, r.state.ConsoleVersion) && !i.LiveCutRunning
}

// targetUpdateFace is rpTargetUpdateFace: the button's words and tooltip.
func (r *Replicate) targetUpdateFace(t RpTargetRow) (text, tip string, busy bool) {
	n := targetName(t)
	if r.tgtUpdating[t.ID] {
		return "Updating target…", "The Target Service on " + n + " is being updated. This takes a minute or two.", true
	}
	tip = "The Target Service on " + n + " is older than this app"
	if t.Live.Info != nil && t.Live.Info.Version != "" {
		tip = "The Target Service on " + n + " is version " + t.Live.Info.Version + ", older than this app"
	}
	return "Update target", tip + ". Updating it keeps its folder, port, certificate and jobs. The copies carry on after it.", false
}

// updateTarget is rpTargetUpdate: one press with the known address and the
// current sign-in. Only when that is refused does the setup open, filled
// in, with the reason (rule 388). then, if any, runs once it was sent.
func (r *Replicate) updateTarget(id string, then ...func()) {
	t, ok := r.target(id)
	if !ok || r.tgtUpdating[id] {
		return
	}
	if r.tgtUpdating == nil {
		r.tgtUpdating = map[string]bool{}
	}
	name := targetName(t)
	r.tgtUpdating[id] = true
	r.refresh()
	r.relayout()
	api := r.api
	host, _ := rpHostPort(t.Address)
	other, chosen := false, r.tgtOther != nil
	if chosen {
		other = *r.tgtOther
	}
	again := func(why string) {
		delete(r.tgtUpdating, id)
		r.refresh()
		r.relayout()
		r.openTargetAgain(id, why)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if !chosen {
			// A local account of this computer cannot sign in to the target.
			var st SignInState
			if api.Get(ctx, "/api/state", &st) == nil {
				other = st.LocalNote() != ""
			}
		}
		if other {
			r.onUI(func() {
				again("The Target Service on " + name + " is older than this app. Type the account, then press Start target service to update it.")
			})
			return
		}
		err := api.Post(ctx, "/api/repl/receiverpush", map[string]any{"computer": host, "folder": "", "user": "", "password": ""}, nil)
		done := func() {
			for _, f := range then {
				f()
			}
		}
		if err != nil {
			r.onUI(func() {
				defer done()
				again("The Target Service on " + name + " was not updated: " + strings.TrimSuffix(strings.TrimSpace(err.Error()), ".") + ". Check the sign-in, then press Start target service.")
			})
			return
		}
		_ = api.Post(ctx, "/api/repl/targets", map[string]any{"action": "refresh"}, nil)
		r.load()
		r.onUI(func() {
			delete(r.tgtUpdating, id)
			// The restart ends a password that was not remembered there: say
			// so now, not first at the cutover.
			user := ""
			for _, a := range r.agents() {
				for _, j := range a.Live.Jobs {
					if jt := rpTargetForJob(r.state, j); user == "" && jt != nil && jt.ID == id {
						user = r.passwordNeeded(a.ID, j)
					}
				}
			}
			say := "The Target Service on " + name + " is updated."
			if user != "" {
				say += " Its drive copies need the password of " + user + " once more: open the job and type it. Tick Remember and it is not asked for again."
			}
			r.tell(say, false)
			done()
			r.refresh()
			r.relayout()
		})
	}()
}

// oldTargetRow is #rpLiveOld.
func (r *Replicate) oldTargetRow(agentID, jobID string) []ui.Widget {
	_, j, ok := r.job(agentID, jobID)
	if !ok || r.copiesEnded(agentID, j) {
		return nil
	}
	t := r.targetOlder(agentID, j)
	if t == nil {
		return nil
	}
	l := bodyText("The Target Service is older than this app. The drive copies and the cutover run there, so update it to get the latest fixes. Jobs and settings are kept.", 12, ui.WeightNormal, "#596b80")
	l.Wrap = true
	text, tip, busy := r.targetUpdateFace(*t)
	id := t.ID
	b := ui.SecondaryButton(text, "", func() { r.updateTarget(id) })
	b.Disabled, b.Tooltip = busy, tip
	row := ui.HBox(8, grow(l), b)
	row.Align = ui.AlignCenter
	return []ui.Widget{row}
}

// rowNeed is what a job's State cell says beside its track: a short hint,
// its button and what the button does.
type rowNeed struct {
	Hint, Fix, Tip string
	Busy           bool
	Run            func()
	// Calm: the hint says what goes on, nothing is wrong.
	Calm bool
	// Bad: the hint is red.
	Bad bool
}

// rowStale: the agent does not answer, so its rows show what it said last.
func (r *Replicate) rowStale(a RpAgentRow) bool { return !a.Live.Reachable && len(a.Live.Jobs) > 0 }

func (r *Replicate) rowNeed(a RpAgentRow, j RpJob) rowNeed {
	id := j.Spec.ID
	if r.rollbackUntold(a.ID, j) {
		return rowNeed{Hint: "Rollback not finished", Fix: "Finish the rollback…", Tip: untoldTip, Run: func() { r.openRollback(a.ID, id) }}
	}
	if rpStillOn(a, j) {
		return rowNeed{Hint: rpStillOnText(j), Fix: shutOffText, Tip: j.Status.Message, Bad: true, Run: func() { r.askShutOff(a.ID, id) }}
	}
	asked := !r.rowStale(a) && rpCutAsked(j)
	missed := func(n rowNeed) rowNeed {
		if n.Hint == "" && j.Status.State != "cut-over" && j.Status.State != "cutting-over" && r.rowCutover(a.ID, j) == nil {
			if m := rpCutMissed(j, r.Now()); m != "" {
				n.Hint, n.Tip = "Scheduled cutover not started", m
				if j.TimedCutover.Started {
					n.Hint = "Scheduled cutover stopped"
				}
			}
		}
		if n.Hint == "" && asked {
			n.Hint, n.Tip, n.Calm = "Preparing the cutover", rpJobAdvice(a, j, "", false, r.Now()), true
		}
		return n
	}
	if r.copiesEnded(a.ID, j) {
		return rowNeed{Hint: "Drive copies stopped", Fix: r.copiesFix(j), Tip: rpEndedWhy(j), Run: func() { r.startCopies(a.ID, id) }}
	}
	if u := r.passwordNeeded(a.ID, j); u != "" {
		return rowNeed{Hint: "Password needed", Tip: "The drive copies need the password of " + u + " again. Open the job and type it."}
	}
	if t := r.targetOlder(a.ID, j); t != nil {
		tid := t.ID
		n := rowNeed{Run: func() { r.updateTarget(tid) }}
		n.Fix, n.Tip, n.Busy = r.targetUpdateFace(*t)
		return missed(n)
	}
	return missed(rowNeed{})
}

// rowCutover is lcRowView: the live cutover this row shows, or nil.
func (r *Replicate) rowCutover(agentID string, j RpJob) *LcView {
	return r.lcRowView(agentID, j)
}
