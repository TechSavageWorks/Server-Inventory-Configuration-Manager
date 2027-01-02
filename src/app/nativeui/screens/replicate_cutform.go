package screens

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Replicate servers Cut over window (#rpCutForm, rpCutOpenForm,
// rpCutLiveSync, rpcoReview, rpCutLoadEstimate): the safety banner, the
// Cutover review, a live job's shutdown, restart and final check choices,
// the rehearsal (rule 330: in a right drawer of its own), the expected
// downtime, a time to schedule, the job name confirmation (a tick box,
// rule 55), the readiness issues and Cut over now, Schedule cutover and
// Finish cutover by hand. Every action is rpJobAction on /api/repl/job.

// cutVerify are the Final copy and check choices with their titles.
var cutVerify = []struct{ Value, Text, Help string }{
	{"after", "Copy and check what changed; read every file after the restart (recommended)", "The final copy takes only what the change journal lists since the last complete pass and checks those files; after the restart the moved server reads every copied file once in the background (the old server is off by then, so that read is not a comparison)."},
	{"before", "Compare every file first, before the services stop", "Every file is compared now while the old server still runs, which can take hours. Nothing stops until it matches; then the final copy takes only what changed since."},
	{"changed", "Copy and check what changed only", "The final copy takes only what changed and checks those files. Nothing is read after the restart."},
	{"downtime", "Compare every file during the downtime (slowest)", "The final copy compares every file while the services are stopped, as before. A large drive can take hours of downtime."},
}

// rpcoSvcHit is one agent's rpcoSvcCache entry.
type rpcoSvcHit struct {
	at       time.Time
	busy     bool
	err      string
	rows     map[string]rpcoSvcRow
	restores bool
	loaded   bool
}

type rpcoSvcRow struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	StartType string `json:"startType"`
	Usual     string `json:"usual"`
}

// cutWin is the open Cut over window.
type cutWin struct {
	r          *Replicate
	agent, job string
	d          *ui.Drawer
	closeFn    func()
	closed     bool
	rehearse   bool
	verify     string
	// picked: the person chose the final check. An untouched choice is left
	// to the target, which knows at that moment whether a compare is still
	// needed (rules 389 and 396).
	picked      bool
	recompare   *ui.Label
	verifyOpts  []*radioOpt
	verifyHelp  *ui.Label
	reviewRows  *ui.Box
	reviewNote  *ui.Label
	reviewEntry *RpcoEntry
	reviewSeq   int
	live        *ui.Box
	liveText    *ui.Label
	shutdown    *ui.Checkbox
	self        *ui.Checkbox
	left        *ui.Checkbox // drives the new server does not get (rule 743)
	leftKey     string
	restart     *ui.Checkbox
	rehLink     *ui.LinkButton
	rehNote     *ui.Label
	est         *ui.Box
	estSeq      int
	estData     *CeEstimate
	estFailed   bool
	at          *ui.TextField
	tick        *ui.ConfirmTick
	rdy         *ui.Box
	why         *ui.Label
	steps       *ui.Box
	iso         *ui.Label
	status      *ui.Label
	more        *failDetails
	// carries: this cutover saw the old server off, so the window asks only
	// whether it stayed off (rule 382); first is what that hides.
	carries   bool
	carryText *ui.Label
	first     []ui.Widget
	// asking: the choices are being saved before the cutover is asked for.
	asking bool
	// offRow and stayed ask whether an old server that is off was used
	// again; pass asks for the drive copies' password (rule 377).
	offRow  *ui.Box
	offHelp *ui.Label
	stayed  *ui.Checkbox
	pass    *cutPass
	cut     *ui.Button
	sched   *ui.Button
	byHand  *ui.Button
}

// cutLosing continues a cutover whose old server ran again after its last
// copy (rule 672): never the main button, as the roll back loses nothing.
const cutLosing = "Continue and lose changes…"

// cutOpenText is rpCutOpen's text: Continue or Finish a live cutover that
// stopped or is waiting for its restart, otherwise Cut over….
func (r *Replicate) cutOpenText(agent, job string, j RpJob) (text string, resume bool) {
	done := j.Status.State == "cut-over" || r.cutCarries(agent, j) != nil
	pl := r.net.livePlanFor(agent, j)
	cv := r.rpLiveCutoverFor(agent, job)
	mine := cv != nil && pl != nil && cv.Job == pl.Job
	stopped := mine && cv.Error != "" && !cv.Running && !cv.Done && rpTime(cv.RolledBack) == "" // rolled back: the next one starts anew
	resume = done && pl != nil && !(mine && (lcDone(cv) || cv.Running))
	switch {
	case stopped && done && rpTime(cv.StartedAgain) != "":
		return cutLosing, resume
	case stopped:
		return "Continue the cutover…", resume
	case resume:
		return "Finish the cutover…", resume
	}
	return "Cut over…", resume
}

// postCutover is whether the job is past its cutover: cut over, with
// nothing of a live cutover left to finish or still running.
func (r *Replicate) postCutover(agent, job string, j RpJob) bool {
	if j.Status.State != "cut-over" && r.cutCarries(agent, j) == nil && !r.failedOver(agent, j) {
		return false
	}
	pl, cv := r.net.livePlanFor(agent, j), r.rpLiveCutoverFor(agent, job)
	_, resume := r.cutOpenText(agent, job, j)
	return !resume && !(cv != nil && pl != nil && cv.Job == pl.Job && cv.Running)
}

// rdyUnread is rdyUnread (rule 407): nothing failed, the servers' answers are
// only too old or not here yet, as right after the application started.
func rdyUnread(res *RdyResult) bool {
	if res == nil || res.Decision != "blocked" {
		return false
	}
	open := false
	for _, c := range res.Checks {
		if !c.Required {
			continue
		}
		switch c.Status {
		case "fail":
			return false
		case "unknown", "stale":
			open = true
		}
	}
	return open
}

// rdyBlockText is rdyBlockText.
func rdyBlockText(res *RdyResult) string {
	var n []string
	if res != nil {
		for _, c := range res.Checks {
			if c.Required && (c.Status == "fail" || c.Status == "unknown" || c.Status == "stale") {
				n = append(n, strings.ToLower(c.Title))
			}
		}
	}
	if rdyUnread(res) {
		for _, c := range res.Checks {
			if c.Required && (c.Status == "unknown" || c.Status == "stale") {
				d := c.Detail
				if d == "" {
					d = "not read yet."
				}
				return "the servers have not confirmed the job's current state yet. " + c.Title + ": " + d
			}
		}
	}
	if len(n) > 0 {
		return "these required checks have not passed: " + strings.Join(n, ", ") + "."
	}
	return "its readiness is blocked."
}

// rpTestHolds is why a job whose copy a test VM runs from can't be cut over
// (rule 684).
const rpTestHolds = "Cutover is off while a test VM runs from the copy. End the test first."

// canCutNow is syncRpButtons' canCut, with the readiness block: a files job
// needs every drive's clean copy, others their first round.
func (r *Replicate) canCutNow(agent, job string, j RpJob) (bool, string) {
	st := j.Status
	files := j.Spec.FilesOnly && len(j.Spec.Disks) == 0
	ok := rpSeeded(j) || !files && st.Rounds > 0
	if !ok {
		if files {
			return false, "Cutover is off until every drive finishes a clean copy."
		}
		return false, "Cutover is off until the first round has finished."
	}
	if rdy := r.rdyFor(agent, job); rdy != nil && rdy.Decision == "blocked" && st.State != "cut-over" && st.State != "cutting-over" && r.cutCarries(agent, j) == nil {
		return false, "Cutover is off: " + rdyBlockText(rdy)
	}
	if rpHeldByTest(st) {
		return false, rpTestHolds
	}
	return true, ""
}

// cutHosts is svcLiveNames: the old server's and the target's names.
func (r *Replicate) cutHosts(agent string, j RpJob, pl *VSPlan) (src, tgt string) {
	if a, ok := r.agent(agent); ok {
		src = svcName(a)
	} else if pl != nil {
		src = pl.Source
	}
	var t *RpTargetRow
	if r.state != nil {
		t = rpTargetForJob(r.state, j)
	}
	switch {
	case t != nil && t.Live.Info != nil && t.Live.Info.Computer != "":
		tgt = t.Live.Info.Computer
	case t != nil && t.Name != "":
		tgt = t.Name
	case t != nil:
		tgt = t.Address
	default:
		tgt = r.localInfo().Computer
		if tgt == "" {
			tgt = "the target"
		}
	}
	return src, tgt
}

func (r *Replicate) cutTargetID(j RpJob) string {
	if r.state == nil {
		return ""
	}
	if t := rpTargetForJob(r.state, j); t != nil {
		return t.ID
	}
	return ""
}

// svcCutSummary is svcCutSummary.
func (r *Replicate) svcCutSummary(agent string, j RpJob) string {
	src := "source server"
	if a, ok := r.agent(agent); ok {
		src = svcName(a)
	}
	s := "No source services selected. "
	if len(j.Spec.StopServices) > 0 {
		s = strings.Join(j.Spec.StopServices, ", ") + " will stop on " + src + " before the final copy. "
	}
	if j.Spec.ShutdownAfterCutover {
		return s + "Source server " + src + " will shut down after verification succeeds."
	}
	return s + "Isolate " + src + " before reusing its name or address."
}

// openCutForm is rpCutOpenForm.
func (r *Replicate) openCutForm(agent, job string) {
	if r.ctx == nil {
		return
	}
	_, j, ok := r.job(agent, job)
	if !ok {
		return
	}
	if r.cut != nil && !r.cut.closed {
		r.cut.closeFn()
	}
	w := &cutWin{r: r, agent: agent, job: job, verify: "after"}
	r.cut = w
	w.build(j)
	if pl := r.net.livePlanFor(agent, j); pl != nil {
		// A live cutover that already started cleared the agent's own
		// shutdownAfterCutover (the target shuts the old server down), so
		// after one the target's plan decides; before one, the job's own.
		cv := r.rpLiveCutoverFor(agent, job)
		ran := false
		if cv != nil {
			ran = rpTime(cv.Started) != ""
			for _, s := range cv.Steps {
				if s.State != "" && s.State != "pending" {
					ran = true
				}
			}
		}
		if ran {
			w.shutdown.Checked = pl.Shutdown
		} else {
			w.shutdown.Checked = j.Spec.ShutdownAfterCutover
		}
		w.restart.Checked = pl.Restart
	}
	w.sync()
	if !w.carries {
		w.review()
		w.loadEstimate()
	}
}

func (w *cutWin) build(j RpJob) {
	r := w.r
	banner := safetyBanner("Production cutover — listed services will stop for the final sync", "Review the source services and the shutdown choice before confirming. A failed final agent round triggers service recovery on the source.")
	help := formHelp("The source agent stops selected services and their active dependents before the final copy. Verify recovery if the copy fails. Keep the source offline before the replacement takes its name or IP address.")

	w.reviewRows = ui.VBox(0)
	w.reviewNote = formHelp("")
	edit := ui.SecondaryButton("Edit settings", "", func() {
		c := r.openCutoverSettings(w.agent, w.job, nil)
		if c != nil {
			c.onClosed = func() {
				if !w.closed {
					w.review()
				}
			}
		}
	})
	rh := ui.HBox(10, grow(ui.Text("Cutover review", 13, ui.WeightBold, ui.ToneText)), edit)
	rh.Align = ui.AlignCenter
	reviewCard := ui.VBox(6, rh, w.reviewRows, w.reviewNote)
	reviewCard.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.Line, BorderW: 1, Radius: 8, Padding: ui.Uniform(12)}
	}

	w.steps = ui.VBox(0)
	w.liveText = formHelp("")
	w.shutdown = ui.NewCheckbox("Shut down the source server after the final copy succeeds", true, func(bool) { w.sync(); w.loadEstimate(); w.drawReview(w.reviewEntry) })
	w.self = ui.NewCheckbox("I will shut down the source server before the target takes over", false, func(bool) { w.sync() })
	w.left = ui.NewCheckbox("", false, func(bool) { w.sync() })
	w.left.Hidden = true
	w.restart = ui.NewCheckbox("Restart the target server when the copy is ready", false, func(bool) { w.sync(); w.loadEstimate(); w.drawReview(w.reviewEntry) })
	vb := ui.VBox(6, ui.Text("Final copy and check", 12.5, ui.WeightSemibold, ui.ToneText))
	for _, v := range cutVerify {
		v := v
		o := &radioOpt{Text: v.Text, Wrap: true, On: v.Value == w.verify}
		o.OnPick = func() { w.verify, w.picked = v.Value, true; w.sync() }
		w.verifyOpts = append(w.verifyOpts, o)
		vb.Children = append(vb.Children, o)
	}
	w.verifyHelp = formHelp("")
	w.recompare = ui.Text("", 12, ui.WeightNormal, ui.ToneWarn)
	w.recompare.Wrap, w.recompare.Hidden = true, true
	vb.Children = append(vb.Children, w.verifyHelp)
	w.rehNote = formHelp("")
	w.rehLink = ui.NewLinkButton("Rehearsal options…", w.openRehearsal)
	w.live = ui.VBox(8, w.liveText, w.left, w.shutdown, formHelp("Once the old server is asked to shut down, a roll back means turning it on again."), w.self, w.restart, w.recompare, vb, ui.HBox(8, w.rehLink), w.rehNote)

	w.est = ui.VBox(6)
	w.at = whenInput(0)
	w.at.OnChange = func(string) { w.sync() }
	atF := formField("At (this computer's time), only to schedule", w.at)
	w.tick = ui.NewConfirmTick("I understand cutover stops the listed services on the server and, if the job is set to, shuts it down", func(bool) { w.sync() })
	w.rdy = ui.VBox(6)
	w.why = actWhy()
	w.iso = formHelp("")
	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.status.Wrap, w.status.Hidden = true, true
	w.more = newFailDetails(func() *ui.Ctx { return r.ctx })
	w.stayed = ui.NewCheckbox("The old server stayed off and was not used since its last copy", false, func(bool) { w.sync() })
	w.stayed.Wrap = true
	w.offHelp = formHelp("")
	w.offRow = ui.VBox(6, w.stayed, w.offHelp)
	w.offWords()
	w.offRow.Hidden = true
	w.buildPass()
	w.carryText = formHelp("")
	w.first = []ui.Widget{banner, help, reviewCard, w.est, atF, w.rdy}
	body := ui.VBox(14, banner, w.carryText, help, reviewCard, w.steps, w.live, w.est, atF, w.tick, w.rdy, w.why, w.iso, w.status, w.more.w, w.offRow, w.pass.box)

	w.cut = ui.PrimaryButton("Cut over now", w.doCut)
	w.sched = ui.SecondaryButton("Schedule cutover", "", w.doSchedule)
	w.byHand = ui.SecondaryButton("Finish cutover by hand", "", w.doByHand)
	w.byHand.Tooltip = "Use this when you shut the source down and started the new VM yourself: the job stops replicating and shows cut over. Nothing on the server changes."
	cancel := ui.SecondaryButton("Cancel", "", func() { w.closeFn() })
	w.d = ui.NewDrawer("Cut over "+j.Spec.Name, body, w.cut, w.sched, w.byHand, cancel).Center(520)
	w.d.Fields = ui.RowFields
	w.d.OnClose = func() {
		w.closed = true
		if r.cut == w {
			r.cut = nil
		}
	}
	w.closeFn = w.d.Open(r.ctx)
}

func (w *cutWin) say(t string, bad bool) {
	w.status.Text, w.status.Hidden = t, t == ""
	w.more.set(nil)
	w.status.Tone = ui.ToneMuted
	if bad {
		w.status.Tone = ui.ToneBad
	}
	w.r.relayout()
	if bad {
		w.show(w.status)
	}
}

// show scrolls the window to x, so an answer is never out of sight.
func (w *cutWin) show(x ui.Widget) {
	if w.d != nil && w.r.ctx != nil && !w.closed {
		w.d.Reveal(w.r.ctx, x)
	}
}

// openRehearsal is the Rehearsal options fold as a right drawer (rule 330).
func (w *cutWin) openRehearsal() {
	r := w.r
	cb := ui.NewCheckbox("Rehearse service recovery only. Selected services stop briefly on the source. The application simulates a failed copy, restores the services it stopped and leaves the job paused. No data is copied and neither server restarts.", w.rehearse, nil)
	var closeFn func()
	use := ui.PrimaryButton("Use these options", func() {
		w.rehearse = cb.Checked
		closeFn()
		w.sync()
	})
	cancel := ui.SecondaryButton("Cancel", "", func() { closeFn() })
	d := ui.NewDrawer("Rehearsal options", ui.VBox(10, cb), use, cancel)
	d.Width = 480
	closeFn = d.Open(r.ctx)
}

// sync is rpCutLiveSync with the Cut over window's part of syncRpButtons.
func (w *cutWin) sync() {
	if w.closed {
		return
	}
	r := w.r
	_, j, ok := r.job(w.agent, w.job)
	if !ok {
		w.closeFn()
		return
	}
	st, spec := j.Status, j.Spec
	typedAs(w.tick, spec.Name, "Type the job name to confirm")
	carry := r.cutCarries(w.agent, j)
	done, busy := st.State == "cut-over" || carry != nil, st.State == "cutting-over" && carry == nil
	pl := r.net.livePlanFor(w.agent, j)
	cv := r.rpLiveCutoverFor(w.agent, w.job)
	mine := cv != nil && pl != nil && cv.Job == pl.Job
	_, resume := r.cutOpenText(w.agent, w.job, j)
	cutDone := done && !resume
	canCut, cutWhy := r.canCutNow(w.agent, w.job, j)
	waiting := r.busy || w.asking
	// The question about continuing never turns into another one under the
	// pointer: it closes once the old server answers again (rule 690).
	if a, _ := r.agent(w.agent); !waiting && w.carries && carry == nil && a.Live.Reachable {
		w.closeFn()
		r.notice("The old server is on again, so the question about continuing the cutover was closed. Nothing was changed.", false)
		return
	}
	// The window closes by itself only when its cutover runs or there is
	// nothing left to cut over, and never while a request runs: its answer
	// shows here (rules 377 and 382).
	if !waiting && (cutDone || busy || rpCutAsked(j) || mine && cv.Running) {
		w.closeFn()
		return
	}
	w.carry(carry, spec)
	if w.carries {
		w.d.SetTitle("Continue the cutover of " + spec.Name)
	} else {
		w.d.SetTitle("Cut over " + spec.Name)
	}

	// A cutover that stopped shows its steps here too (#rpCutSteps).
	w.steps.Children, w.steps.Hidden = nil, true
	if mine && cv.Error != "" && !cv.Running && !cv.Done {
		w.steps.Children, w.steps.Hidden = []ui.Widget{r.lcTimeline(cv, lcOpts{Compact: true, NoFix: true})}, false
	}

	w.live.Hidden = pl == nil || w.carries
	w.sched.Base().Hidden = pl != nil && w.rehearse || w.carries
	w.verifySync(pl)
	w.byHand.Hidden = w.carries
	if pl != nil {
		n := 0
		for _, p := range pl.Pairs {
			if p.Dest != "" {
				n++
			}
		}
		src, tName := r.cutHosts(w.agent, j, pl)
		w.shutdown.Text = "Shut down source server " + src + " after the final copy succeeds"
		w.self.Text = "I will shut down " + src + " before " + tName + " takes over its name and IP address"
		w.restart.Text = "Restart target server " + tName + " when the copy is ready"
		t := "Source: " + src + ". Target: " + tName + ". "
		if pl.Source != "" && !sameServer(src, pl.Source) {
			t += "The drive plan names " + pl.Source + ". Confirm that it is the same source before continuing. "
		}
		t += "The final copy of " + plural(n, "drive") + " must finish before target preparation starts."
		w.self.Hidden = w.rehearse || w.shutdown.Checked
		w.shutdown.Disabled, w.restart.Disabled = w.rehearse, w.rehearse
		if w.rehearse {
			t = "Rehearsal on " + src + ". The target " + tName + " stays unchanged."
			if tName == "the target" {
				t = "Rehearsal on " + src + ". The target stays unchanged."
			}
			w.rehNote.Text = "Rehearsal is on: Cut over now becomes Rehearse recovery."
		} else {
			w.rehNote.Text = ""
		}
		w.liveText.Text = t
		w.leftSync(j, pl)
		for i, o := range w.verifyOpts {
			o.On = cutVerify[i].Value == w.verify
			if o.On {
				w.verifyHelp.Text = cutVerify[i].Help
			}
		}
	} else {
		w.rehearse = false
	}

	typed := cfmOk(w.tick)
	w.cut.Text = "Cut over now"
	if w.carries {
		w.cut.Text = "Continue the cutover"
	}
	if w.carries && !w.tick.Typed() {
		// This tick is the confirmation; a second one would ask the same.
		typed = w.stayed.Checked
	}
	w.cut.Disabled = waiting || !typed || !canCut
	w.cut.Tooltip = ""
	if waiting {
		w.cut.Tooltip = "Waiting for the servers to answer. What happens now is said in this window."
	}
	_, okAt := parseLocal(w.at.Value, r.Now().Location())
	w.sched.Disabled = w.cut.Disabled || !okAt
	w.byHand.Disabled = w.rehearse || waiting || done || !typed || st.State == "syncing"
	why := ""
	switch {
	case !canCut && !done:
		why = cutWhy
	case !typed && w.carries && !w.tick.Typed():
		why = "Tick that the old server stayed off to continue."
		if w.startedAgain() != "" {
			why = "Choose Roll back the move, or tick what is lost to continue."
		}
	case !typed && w.tick.Typed():
		why = "Type the job name to turn on Cut over and Finish cutover by hand."
	case !typed:
		why = "Tick \"I understand\" to turn on Cut over and Finish cutover by hand."
	case st.State == "syncing":
		why = "Finish cutover by hand is off while a round runs: pause the job first."
	}
	if w.rehearse {
		w.cut.Text = "Rehearse recovery"
		w.sched.Disabled = true
		if pl == nil || done || rpCutAt(j) != "" || len(spec.StopServices) == 0 || st.State == "syncing" || st.Rehearsing {
			w.cut.Disabled = true
			why = "The rehearsal needs an idle live job with a complete copy and no scheduled cutover."
			if len(spec.StopServices) == 0 {
				why = "Select source services in the job before rehearsing."
			}
		}
	}
	w.why.Text = why
	if strings.TrimSpace(w.at.Value) != "" && !okAt && !w.sched.Base().Hidden {
		w.why.Text = strings.TrimSpace(why + " Type the date and time like 12/22/2026 6:00 PM.")
	}
	w.iso.Hidden = true
	if iso := r.isoFor(w.agent, w.job); iso != nil {
		w.iso.Hidden = false
		w.iso.Text = "Client isolation is on: both VMs block client access before the final copy, and access stays blocked until you verify the new owner."
	}
	w.drawReadiness()
	r.relayout()
}

// startedAgain is rpCutStartedAgain (rule 672): the old server wrote after
// its last copy, and going on loses that.
func (w *cutWin) startedAgain() string { return lcStartedAgain(w.r.rpLiveCutoverFor(w.agent, w.job)) }

// lastCopy is rpCutLastCopy: the time of the last copy, of the drive copied
// first, since what was saved later is lost. When the old server was seen
// started again says nothing about that. "" while a drive has none.
func (w *cutWin) lastCopy() string {
	_, j, ok := w.r.job(w.agent, w.job)
	if !ok {
		return ""
	}
	pl := w.r.net.livePlanFor(w.agent, j)
	if pl == nil {
		return ""
	}
	first := ""
	for _, p := range pl.Pairs {
		if p.Dest == "" {
			continue
		}
		t := rpTime(p.FinalAt)
		if !p.FinalOK || t == "" {
			return ""
		}
		if first == "" || bootWhen(t).Before(bootWhen(first)) {
			first = t
		}
	}
	if first == "" {
		return ""
	}
	return " (" + FmtWhen(first, w.r.Now(), false) + ")"
}

// offWords is rpCutOffWords: what the tick confirms.
func (w *cutWin) offWords() {
	w.stayed.Text = "The old server stayed off and was not used since its last copy"
	w.offHelp.Text = "If it was used, start over: turn it on, choose Roll back the move, resume the job and cut over again."
	if w.startedAgain() != "" {
		w.stayed.Text = "The old server can't be turned on any more. Continue without what was saved on it after its last copy" + w.lastCopy()
		w.offHelp.Text = "If it can be turned on, do that instead: choose Roll back the move, resume the job and cut over again. Then nothing is lost."
	}
}

// carry is rpCutCarrySync: for a cutover that carries on after the old
// server was seen off, what no longer applies is hidden and the question
// comes first.
func (w *cutWin) carry(cv *LcView, spec RpSpec) {
	w.offWords()
	on := cv != nil
	if on != w.carries {
		w.carries, w.rehearse = on, false
		w.tick.Checked = false
		w.offRow.Hidden, w.stayed.Checked = !on, false
		if !on && w.reviewEntry == nil {
			w.review()
			w.loadEstimate()
		}
	}
	for _, x := range w.first {
		x.Base().Hidden = on
	}
	w.tick.Hidden = w.tick.Auto || on && !w.tick.Typed()
	w.carryText.Hidden = !on
	if !on {
		return
	}
	next := "the next step"
	for _, s := range cv.Steps {
		if s.State != "done" && s.State != "skipped" {
			if s.Title != "" {
				next = s.Title
			}
			break
		}
	}
	lead := " was seen off after its last copy, so nothing is copied or shut down again. The cutover carries on"
	if w.startedAgain() != "" {
		lead = " ran again after its last copy, and going on copies nothing more from it. The cutover would carry on"
	}
	w.carryText.Text = spec.Name + lead + " at \"" + next + "\"."
}

// waitText is rpCutWaitText: a press is answered at once (rule 379). A
// round that runs is finished first, which can take a while.
func (w *cutWin) waitText(action string) {
	_, j, _ := w.r.job(w.agent, w.job)
	t := "Starting the cutover…"
	switch {
	case action == "finish-by-hand":
		t = "Finishing the cutover…"
	case action == "schedule":
		t = "Saving the time…"
	case action == "rehearse":
		t = "Asking for the rehearsal…"
	case w.carries:
		t = "Checking that the old server is still off. The cutover then carries on."
	case j.Status.State == "syncing":
		t = "A copy round is running. The cutover starts by itself as soon as it ends. Nothing is stopped yet."
	}
	w.say(t, false)
	w.show(w.status)
}

// drawReadiness is rdyDraw(rdyCutBox, rdy, {issuesOnly, cut}): only the
// checks that did not pass, and the expected downtime in the estimate's
// place.
func (w *cutWin) drawReadiness() {
	r := w.r
	res := r.rdyFor(w.agent, w.job)
	w.rdy.Children = nil
	if res == nil {
		return
	}
	head := rdyDecision[res.Decision]
	if head == "" {
		head = res.Decision
	}
	if res.Copy.Text != "" {
		head += ". Copy: " + res.Copy.Text
	}
	w.rdy.Children = append(w.rdy.Children, ui.Text(head, 12.5, ui.WeightBold, ui.ToneText))
	if res.Summary != "" {
		w.rdy.Children = append(w.rdy.Children, formHelp(res.Summary))
	}
	when := func(t string) string { return FmtWhen(t, r.Now(), false) }
	act := r.rdyActor(w.agent, w.job, w.say, func() {
		if !w.closed {
			w.sync()
		}
	})
	for _, c := range res.Checks {
		tone := rdyTone[c.Status]
		if tone == "ok" {
			continue
		}
		word := rdyStatus[c.Status]
		if word == "" {
			word = c.Status
		}
		text := c.Title
		if !c.Required {
			text += " (advisory)"
		}
		text += ": " + c.Detail
		var more []string
		if c.Source != "" {
			more = append(more, "From "+c.Source)
		}
		if rpTime(c.ObservedAt) != "" {
			more = append(more, "seen "+when(c.ObservedAt))
		}
		if rpTime(c.ExpiresAt) != "" {
			more = append(more, "good until "+when(c.ExpiresAt))
		}
		if c.Exception != nil {
			more = append(more, "accepted by "+c.Exception.Owner+" until "+when(c.Exception.Expires)+": "+c.Exception.Reason)
		}
		if c.Fix != "" {
			more = append(more, "To fix: "+c.Fix)
		}
		var buttons []ui.Widget
		if c.Action != "" && rdyActions[c.Action] != "" {
			buttons = append(buttons, act(c.Action, c.ID))
		}
		w.rdy.Children = append(w.rdy.Children, rdyRow(tone, word, text, strings.Join(more, "; "), buttons...))
	}
	if res.Ahead != nil && res.Ahead.Downtime != nil {
		w.est.Children = r.downtimeParts(w.agent, w.job, res.Ahead, act, w.say, true)
	}
}

// loadEstimate is rpCutLoadEstimate: the measured phases for this job's
// cutover with the choices made here; a job checked ahead shows its
// expected downtime instead (rule 306).
func (w *cutWin) loadEstimate() {
	r := w.r
	if res := r.rdyFor(w.agent, w.job); res != nil && res.Ahead != nil && res.Ahead.Downtime != nil {
		return
	}
	body := map[string]any{"agent": w.agent, "job": w.job}
	if !w.live.Hidden {
		body["shutdown"], body["restart"] = w.shutdown.Checked, w.restart.Checked
	}
	w.estSeq++
	seq := w.estSeq
	if len(w.est.Children) == 0 {
		w.est.Children = []ui.Widget{formHelp("Calculating cutover phases…")}
	}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var out struct {
			Estimate *CeEstimate `json:"estimate"`
		}
		err := r.api.Post(ctx, "/api/history/cutover-estimate", body, &out)
		r.onUI(func() {
			if w.closed || seq != w.estSeq {
				return
			}
			if res := r.rdyFor(w.agent, w.job); res != nil && res.Ahead != nil && res.Ahead.Downtime != nil {
				return
			}
			est := out.Estimate
			compact := false
			if err != nil || est == nil {
				if w.estData != nil {
					est = w.estData
				} else {
					_, j, _ := r.job(w.agent, w.job)
					est = cutFallbackEstimate(j)
				}
				compact = true
			} else {
				w.estData = est
			}
			w.est.Children = nil
			if b := CeBreakdown(est, compact, ""); b != nil {
				w.est.Children = []ui.Widget{b}
			}
			r.relayout()
		})
	}()
}

// cutFallbackEstimate is mhFallbackCutoverPreview.
func cutFallbackEstimate(j RpJob) *CeEstimate {
	fs := j.Spec.FilesOnly && len(j.Spec.Disks) == 0
	pick := func(a, b float64) float64 {
		if fs {
			return a
		}
		return b
	}
	conf := "baseline"
	if j.Status.Rounds >= 5 {
		conf = "medium"
	}
	yes := true
	return &CeEstimate{TotalSeconds: pick(540, 480), MinSeconds: 240, MaxSeconds: 960, Confidence: conf, Phases: []CePhase{
		{ID: "final_copy_source", Title: "Final copy from source", Seconds: pick(180, 120), Applicable: &yes, Source: "derived"},
		{ID: "turn_off_source", Title: "Turn off source", Seconds: 90, Applicable: &yes, Source: "default"},
		{ID: "final_copy_destination", Title: "Final copy to destination", Seconds: pick(150, 180), Applicable: &yes, Source: "default"},
		{ID: "reboot_destination", Title: "Reboot into production on destination", Seconds: 120, Applicable: &yes, Source: "default"},
	}}
}

// review is rpcoReview: the saved cutover plan, then its DNS preview and
// the volume audit, each adding a note when something needs a look.
func (w *cutWin) review() {
	r := w.r
	w.reviewSeq++
	seq := w.reviewSeq
	current := func() bool { return !w.closed && seq == w.reviewSeq }
	prior := w.reviewEntry
	w.drawReview(prior)
	w.reviewNote.Text = "Checking the saved plan and volume settings..."
	c := &rpcoCtx{r: r, agent: w.agent, id: w.job}
	c.context()
	c.get(func(err error, e RpcoEntry) {
		if !current() {
			return
		}
		if err != nil {
			w.reviewNote.Text = "Could not refresh the plan. Review settings before proceeding."
			r.relayout()
			return
		}
		w.reviewEntry = &e
		w.drawReview(&e)
		var notes []string
		pending := 0
		show := func() {
			if current() && pending == 0 {
				w.reviewNote.Text = strings.Join(notes, " ")
				r.relayout()
			}
		}
		if prior != nil {
			a, _ := json.Marshal(prior.Settings)
			b, _ := json.Marshal(e.Settings)
			if string(a) != string(b) {
				notes = append(notes, "DNS settings changed since the previous review.")
			}
		}
		if e.Settings.Enabled {
			pending++
			go func() {
				ctx, cc := context.WithTimeout(context.Background(), time.Minute)
				defer cc()
				var out struct {
					Entry *RpcoEntry `json:"entry"`
				}
				err := r.api.Post(ctx, "/api/repl/jobdns", map[string]any{"action": "preview", "agent": w.agent, "job": w.job}, &out)
				r.onUI(func() {
					pending--
					if !current() {
						return
					}
					if err != nil || out.Entry == nil {
						notes = append(notes, "DNS could not be verified. Review records before cutover.")
					} else {
						it := out.Entry
						w.reviewEntry = it
						w.drawReview(it)
						if p := it.Status.Preview; p != nil {
							if it.Settings.Approved != "" && p.Hash != it.Settings.Approved {
								notes = append(notes, "DNS records changed. Review and approve them again.")
							}
							if p.Block != "" {
								notes = append(notes, p.Block)
							}
						}
					}
					show()
				})
			}()
		}
		if rpcoDefault(e).Storage != "skip" && !c.linux {
			pending++
			go func() {
				ctx, cc := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cc()
				var d VSSAnswer
				err := r.api.Post(ctx, "/api/repl/vss", map[string]any{"action": "inspect", "agent": c.agent, "server": c.server, "target": c.target, "refresh": true}, &d)
				r.onUI(func() {
					pending--
					if !current() {
						return
					}
					if err != nil || d.Source == nil || d.TargetError != "" {
						notes = append(notes, "Check volume settings after startup.")
					} else {
						for _, v := range d.Source.Volumes {
							if v.Shadows.PreviousVersions > 0 {
								notes = append(notes, "The Previous Versions made so far stay on the old server.")
								break
							}
						}
					}
					if err == nil && d.Source != nil && d.TargetError == "" && d.Plan != nil {
						for _, v := range d.Plan.Volumes {
							if v.Recommended && !v.Verified {
								notes = append(notes, "Shadow copy settings need review after startup.")
								break
							}
						}
						for _, rm := range d.Plan.Reminders {
							if rm.Title != "" {
								notes = append(notes, rm.Title)
							}
						}
					}
					show()
				})
			}()
		}
		show()
	})
}

// drawReview is rpcoSummary for #rpcoReviewRows.
func (w *cutWin) drawReview(e *RpcoEntry) {
	q := &rpcoSum{r: w.r, agent: w.agent, job: w.job, box: w.reviewRows, down: w.shutdown, restart: w.restart}
	q.again = func() {
		if !w.closed && w.agent == q.agent {
			w.drawReview(w.reviewEntry)
		}
	}
	q.draw(e)
}

// act posts the action and closes the window once it started.
func (w *cutWin) act(action string, extra map[string]any) {
	r := w.r
	if r.busy {
		w.say("The page still waits for another answer. Nothing was started. Press again in a moment.", true)
		return
	}
	body := map[string]any{"agent": w.agent, "id": w.job, "action": action}
	for k, v := range extra {
		body[k] = v
	}
	if res := r.rdyFor(w.agent, w.job); action != "finish-by-hand" && res != nil && res.Revision != "" && body["reviewed"] == nil {
		body["reviewed"] = res.Revision
	}
	r.note = ""
	w.waitText(action)
	r.post("/api/repl/job", body, func(err error) {
		if err != nil {
			r.refusedReadiness(w.agent, w.job, err)
			if !w.closed {
				w.say(err.Error(), true)
				w.more.set(err)
				if action == "cutover" {
					// The settings that were reviewed go along when the
					// password carries this cutover on (rule 395).
					again := map[string]any{}
					for k, v := range extra {
						again[k] = v
					}
					if v := body["reviewed"]; v != nil {
						again["reviewed"] = v
					}
					w.refused(err.Error(), again)
				}
			}
			r.note, r.isErr = err.Error(), true
			return
		}
		msg := map[string]string{"cutover": "The cutover started. Follow it in the job's Cut over steps.", "rehearse": "Rehearsal requested. Check service recovery on the paused source before resuming.", "schedule": "Cutover scheduled.", "finish-by-hand": "The job is marked cut over."}[action]
		if _, j, ok := r.job(w.agent, w.job); ok && action == "cutover" && r.net.livePlanFor(w.agent, j) == nil {
			msg = "The cutover was asked for. Everything is compared first while the server works, unless that was done in the last 2 hours. Then its services stop. Start the new machine once it says Cut over."
		}
		r.note, r.isErr = msg, false
		r.cutSaid = nil
		if action == "cutover" {
			r.cutSaid = &cutSaid{agent: w.agent, job: w.job, text: msg}
		}
		if !w.closed {
			w.closeFn()
		}
	})
}

// refusedReadiness shows the readiness a refused cutover read just now (rule
// 292), so the next Cut over confirms what is current.
func (r *Replicate) refusedReadiness(agent, job string, err error) {
	var refused interface{ ErrBody() []byte }
	if r.state == nil || !errors.As(err, &refused) {
		return
	}
	var b struct {
		Readiness *RdyResult `json:"readiness"`
	}
	if readJSON(refused.ErrBody(), &b) != nil || b.Readiness == nil {
		return
	}
	if r.state.Readiness == nil {
		r.state.Readiness = map[string]RdyResult{}
	}
	r.state.Readiness[agent+"/"+job] = *b.Readiness
}

func (w *cutWin) doCut() {
	r := w.r
	_, j, ok := r.job(w.agent, w.job)
	if !ok || w.cut.Disabled {
		return
	}
	name := j.Spec.Name
	tid := r.cutTargetID(j)
	pl := r.net.livePlanFor(w.agent, j)
	extra := map[string]any{"typed": name}
	if tid != "" {
		extra["target"] = tid
	}
	if !w.offRow.Hidden && w.stayed.Checked {
		extra["offStayed"] = true
	}
	if w.rehearse {
		if pl == nil || len(j.Spec.StopServices) == 0 {
			w.say("Review the current drive plan and selected services first.", true)
			return
		}
		src, _ := r.cutHosts(w.agent, j, pl)
		rev := ""
		if res := r.rdyFor(w.agent, w.job); res != nil {
			rev = res.Revision
		}
		r.ask("Rehearse recovery on "+src+"?", []string{
			"These services and their active dependents will stop briefly: " + strings.Join(j.Spec.StopServices, ", ") + ".",
			"The agent will simulate a failed copy, restore the services it stopped and pause the job. Neither server will switch or shut down.",
		}, "Rehearse recovery", true, func() {
			now := ""
			if res := r.rdyFor(w.agent, w.job); res != nil {
				now = res.Revision
			}
			if w.closed || !w.rehearse || now != rev {
				w.say("The job changed. Review it again.", true)
				return
			}
			w.act("rehearse", extra)
		})
		return
	}
	if w.carries {
		if !w.stayed.Checked {
			t := "Tick that the old server stayed off, or start over as described below."
			if w.startedAgain() != "" {
				t = "Choose Roll back the move, or tick below what is lost."
			}
			w.say(t, true)
			return
		}
		extra["offStayed"] = true
		_, tName := r.cutHosts(w.agent, j, pl)
		lead := "The old server stayed off since its last copy. "
		if w.startedAgain() != "" {
			lead = "What was saved on the old server after its last copy" + w.lastCopy() + " is lost. "
		}
		r.askCfm("Continue the cutover of "+name, []string{lead + tName + " is prepared to start as the old server."}, "Continue the cutover", true, func() {
			if !w.closed {
				w.act("cutover", extra)
			}
		})
		return
	}
	if pl != nil {
		if w.leftMissing(j, pl) {
			return
		}
		down, restart := w.shutdown.Checked, w.restart.Checked
		src, tName := r.cutHosts(w.agent, j, pl)
		// Rule 337: continuing a cutover whose old server was already shut
		// down and confirmed off needs no shutdown choice again.
		if cv := r.rpLiveCutoverFor(w.agent, w.job); cv != nil && !down && !w.self.Checked {
			for _, s := range cv.Steps {
				if s.ID == "shutdown" && s.State == "done" {
					down = true
				}
			}
		}
		if !down && !w.self.Checked {
			w.say("Confirm you will shut "+src+" down yourself or select automatic shutdown before "+tName+" takes over. Two servers must never use the same IP address.", true)
			return
		}
		extra["finalVerify"] = w.verifyValue()
		t := ""
		if drives := recompareDrives(pl); !w.picked && len(drives) > 0 {
			t = "Every file of " + strings.Join(drives, ", ") + " is compared first, while " + src + " still works. "
		}
		t += "The selected services on " + src + " will stop before the final copy. "
		if down {
			t += src + " will shut down once the copy succeeds. "
		} else {
			t += "Shut down " + src + " manually before takeover. "
		}
		t += tName + " will be prepared to start as " + pl.Source
		if restart {
			t += " and restart automatically."
		} else {
			t += ". Restart the target when ready."
		}
		r.askCfm("Cut over "+name, []string{t}, "Cut over now", true, func() {
			w.saveOptions(tid, down, restart, "cutover", extra)
		})
		return
	}
	prompt := []string{r.svcCutSummary(w.agent, j)}
	if iso := r.isoFor(w.agent, w.job); iso != nil {
		extra["isolation"] = iso.ID
		// The console checks the client access version (the page reads the
		// same number from the state's isolation index).
		if iso.Access != nil {
			extra["accessVersion"] = iso.Access.Version
		}
		prompt = append(prompt, "Block client access on both VMs before the final copy. Access stays blocked until you verify the new owner.")
	}
	ask := r.askCfm
	if extra["isolation"] != nil {
		ask = r.ask
	}
	ask("Cut over "+name, prompt, "Cut over now", true, func() { w.act("cutover", extra) })
}

func (w *cutWin) doSchedule() {
	r := w.r
	_, j, ok := r.job(w.agent, w.job)
	if !ok || !cfmOk(w.tick) {
		return
	}
	t, okAt := parseLocal(w.at.Value, r.Now().Location())
	if !okAt {
		w.say("Choose the date and time to cut over.", true)
		return
	}
	when := FmtWhen(t.UTC().Format(time.RFC3339), r.Now(), false)
	if pl := r.net.livePlanFor(w.agent, j); pl != nil {
		w.scheduleLive(j, pl, t, when)
		return
	}
	r.askCfm("Schedule the cutover of "+j.Spec.Name, []string{"Scheduled for " + when + ". " + r.svcCutSummary(w.agent, j)}, "Schedule cutover", false, func() {
		w.act("schedule", map[string]any{"at": t.UTC().Format(time.RFC3339), "typed": j.Spec.Name})
	})
}

func (w *cutWin) doByHand() {
	r := w.r
	_, j, ok := r.job(w.agent, w.job)
	if !ok || !cfmOk(w.tick) {
		return
	}
	if pl := r.net.livePlanFor(w.agent, j); pl != nil && w.leftMissing(j, pl) {
		return
	}
	r.askCfm("Finish the cutover of "+j.Spec.Name+" by hand", []string{"The job is marked cut over and stops replicating. Nothing is changed on the server: do this only when you already shut it down."}, "Finish cutover by hand", true, func() {
		w.act("finish-by-hand", map[string]any{"typed": j.Spec.Name})
	})
}

// leftPairs is rpCutLeftPairs: the drives that the new server does not get.
func (w *cutWin) leftPairs(j RpJob, pl *VSPlan) []string {
	if w.rehearse {
		return nil
	}
	// Only the cutover that still counts shut the old server down (rule 753).
	if cv := w.r.rpLiveCutoverFor(w.agent, w.job); cv != nil && rpTime(cv.RolledBack) == "" && !w.r.lcCopiedSince(w.agent, j, cv) {
		for _, s := range cv.Steps {
			if s.ID == "shutdown" && s.State == "done" {
				return nil
			}
		}
	}
	disks := 0
	if !j.Spec.FilesOnly {
		disks = len(j.Spec.Disks)
	}
	var out []string
	for _, p := range pl.Pairs {
		if p.Dest == "" && !(p.System && pl.SystemMethod == "vhdx" && disks > 0) && (disks < 2 || p.LeftOut) {
			out = append(out, strings.TrimSuffix(p.Letter, ":")+":")
		}
	}
	return out
}

// leftSync is rpCutLeftSync: the tick counts only for the drives it names.
func (w *cutWin) leftSync(j RpJob, pl *VSPlan) []string {
	names := w.leftPairs(j, pl)
	if key := strings.Join(names, ","); key != w.leftKey {
		w.leftKey, w.left.Checked = key, false
	}
	w.left.Hidden = len(names) == 0
	if len(names) > 0 {
		is, its, it := " is", "Its", "it"
		if len(names) > 1 {
			is, its, it = " are", "Their", "them"
		}
		t := strings.Join(names, ", ") + is + " not copied. " + its + " files stay on the old server"
		if !j.Spec.FilesOnly && len(j.Spec.Disks) > 0 {
			t += ", unless a disk of this job holds " + it + "."
		} else {
			t += ", and the new server does not get them."
		}
		w.left.Text = t + w.leftShares()
	}
	return names
}

// leftShares is rpCutLeftShares: shared folders on those drives end with the
// move (rule 750).
func (w *cutWin) leftShares() string {
	rdy := w.r.rdyFor(w.agent, w.job)
	if rdy == nil {
		return ""
	}
	for _, c := range rdy.Checks {
		if c.ID != "left-out" {
			continue
		}
		s, more := c.Shares, ""
		if len(s) == 0 {
			return ""
		}
		if len(s) == 1 {
			return " The shared folder " + s[0] + " is there too, so users cannot open it on the new server."
		}
		if len(s) > 5 {
			s, more = s[:5], " and "+itoa(len(s)-5)+" more"
		}
		return " The shared folders " + strings.Join(s, ", ") + more + " are there too, so users cannot open them on the new server."
	}
	return ""
}

// leftMissing is rpCutLeftMissing.
func (w *cutWin) leftMissing(j RpJob, pl *VSPlan) bool {
	names := w.leftSync(j, pl)
	if len(names) == 0 || w.left.Checked {
		return false
	}
	stay, goes := " stays", "it goes."
	if len(names) > 1 {
		stay, goes = " stay", "they go."
	}
	w.say("Tick that "+strings.Join(names, ", ")+stay+" on the old server, or close this window and choose under Change where "+goes, true)
	return true
}

// scheduleLive is rpScheduleLive (rule 386): the target keeps the time of a
// live move and cuts over whole, the last copy of the drives included.
func (w *cutWin) scheduleLive(j RpJob, pl *VSPlan, at time.Time, when string) {
	r := w.r
	src, tName := r.cutHosts(w.agent, j, pl)
	restart, tid := w.restart.Checked, r.cutTargetID(j)
	if !w.shutdown.Checked {
		w.say("Tick Shut down source server "+src+" first. At a set time nobody may be there to shut it down, and two servers must never use the same name and IP address.", true)
		return
	}
	if w.leftMissing(j, pl) {
		return
	}
	extra := map[string]any{"at": at.UTC().Format(time.RFC3339), "typed": j.Spec.Name, "finalVerify": w.verifyValue()}
	if tid != "" {
		extra["target"] = tid
	}
	t := "At " + when + " the selected services on " + src + " stop, its drives are copied a last time and " + src + " shuts down. " + tName + " is prepared to start as " + pl.Source
	if restart {
		t += " and restarts by itself."
	} else {
		t += ". Restart it when you are ready."
	}
	keeps := tName + " keeps the time, so this computer may be off then"
	if w.reviewEntry != nil && w.reviewEntry.Settings.Enabled {
		keeps += ", except for the DNS records: keep this application open to have them changed."
	} else {
		keeps += "."
	}
	r.askCfm("Schedule the cutover of "+j.Spec.Name, []string{t, keeps}, "Schedule cutover", false, func() {
		w.saveOptions(tid, true, restart, "schedule", extra)
	})
}

// saveOptions posts the shutdown and restart choices to the computer that
// runs the drive copies, then the action.
func (w *cutWin) saveOptions(tid string, down, restart bool, action string, extra map[string]any) {
	if w.asking || w.closed {
		return
	}
	r := w.r
	w.asking = true
	w.sync()
	w.waitText(action)
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		err := r.api.Post(ctx, vsURL(tid, ""), map[string]any{"action": "options", "shutdown": down, "restart": restart}, nil)
		r.onUI(func() {
			w.asking = false
			if w.closed {
				return
			}
			w.sync()
			if err != nil {
				w.say(err.Error(), true)
				return
			}
			// The confirmed choice goes with it, so the review it changes
			// still counts (rule 488).
			send := map[string]any{"chosen": map[string]any{"shutdown": down, "restart": restart}}
			for k, v := range extra {
				send[k] = v
			}
			w.act(action, send)
		})
	}()
}

// recompareDrives is rpCutRecompare: the drives the moved server used before
// a rollback, whose files are all compared once (rule 389).
func recompareDrives(pl *VSPlan) []string {
	var out []string
	if pl != nil {
		for _, p := range pl.Pairs {
			if p.Dest != "" && p.Recompare {
				out = append(out, strings.ToUpper(p.Letter)+":")
			}
		}
	}
	return out
}

// unreadJournals are the drives of recompareDrives whose change journal can't
// be read, so they are compared twice (rule 405).
func unreadJournals(pl *VSPlan) []string {
	var out []string
	if pl != nil {
		for _, p := range pl.Pairs {
			if p.Dest != "" && p.Recompare && p.NoJournal != "" {
				out = append(out, strings.ToUpper(p.Letter)+":")
			}
		}
	}
	return out
}

func (w *cutWin) verifyValue() string {
	if !w.picked {
		return ""
	}
	return w.verify
}

// verifySync is rpCutVerifySync: unless the person picks something else, the
// whole compare after a rollback happens before anything stops.
func (w *cutWin) verifySync(pl *VSPlan) {
	drives := recompareDrives(pl)
	w.recompare.Hidden = len(drives) == 0
	names := strings.Join(drives, ", ")
	w.recompare.Text = "The moved server used " + names + " before the rollback, so every file there has to be compared once. That runs first, while the old server still works, and can take hours on a large drive. Database, mail and virtual disk files there are copied again in full, in place, because their dates do not always show a change. Nothing stops until it is done."
	if again := unreadJournals(pl); len(again) > 0 {
		w.recompare.Text += " The change journal of " + strings.Join(again, ", ") + " cannot be read, so every file there is compared once more after the services stop."
	}
	switch {
	case !w.picked && len(drives) > 0:
		w.verify = "before"
	case !w.picked:
		w.verify = "after"
	case w.verify != "before":
		w.recompare.Text = "The moved server used " + names + " before the rollback, so every file there has to be compared once. With this choice that happens after the services stop, which can add hours of downtime."
	}
}
