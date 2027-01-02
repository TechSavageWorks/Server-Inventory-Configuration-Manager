package screens

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Rule 377 on Replicate servers: a job whose drive copies lost their
// password, or had their last copy, says so in its row and its details, and
// the Cut over window asks for what a refused cutover needs. Rule 375: the
// result of Update agent is told once it is known.

// failDetails is the Details link under a failed request whose answer keeps
// its raw text apart (userMsg.Details); it opens a right-side drawer.
type failDetails struct {
	w    *ui.LinkButton
	text string
}

func newFailDetails(ctx func() *ui.Ctx) *failDetails {
	d := &failDetails{}
	d.w = ui.NewLinkButton("Details", func() {
		if x := ctx(); x != nil {
			openDetails(x, "Details", d.text)
		}
	})
	d.w.Hidden = true
	return d
}

// set shows the link when err carries details, and hides it otherwise.
func (d *failDetails) set(err error) {
	d.text = ""
	var refused interface{ ErrBody() []byte }
	if err != nil && errors.As(err, &refused) {
		var b struct {
			Details string `json:"details"`
		}
		_ = readJSON(refused.ErrBody(), &b)
		d.text = strings.TrimSpace(b.Details)
	}
	d.w.Hidden = d.text == ""
}

// passwordNeeded is rpPasswordNeeded: the account whose password this job's
// drive copies need again, or "" when nothing is needed.
func (r *Replicate) passwordNeeded(agentID string, j RpJob) string {
	if js := j.Status.State; j.Spec.ID == "" || js == "cut-over" || js == "cutting-over" || r.state == nil {
		return ""
	}
	// The newest reading of the drive plan counts (rule 381). Two readings of
	// one plan can be some seconds apart: a password that one saw is there.
	var first *VSPlan
	var held []*VSPlan
	add := func(pl *VSPlan, has bool) {
		if pl == nil || pl.Job != j.Spec.ID || pl.Agent != "" && pl.Agent != agentID {
			return
		}
		if has {
			held = append(held, pl)
		}
		if first == nil || vsPlanNewer(pl, first) {
			first = pl
		}
	}
	t := rpTargetForJob(r.state, j)
	for i := range r.state.Targets {
		x := &r.state.Targets[i]
		if t != nil && x.ID != t.ID {
			continue
		}
		if x.Live.Info != nil && x.Live.Reachable && !x.Live.NeedsKey {
			add(x.Live.Info.VolSyncPlan, x.Live.Info.VolSyncHasCreds)
		}
	}
	if t == nil && r.vs != nil {
		add(r.vs.Plan, r.vs.HasPassword == nil || *r.vs.HasPassword)
	}
	if first == nil || first.User == "" {
		return ""
	}
	for _, pl := range held {
		if !vsPlanNewer(first, pl) {
			return ""
		}
	}
	for _, p := range first.Pairs {
		if p.Dest != "" {
			return first.User
		}
	}
	return ""
}

// vsPlanNewer is vsPlanNewer: a was read from its target after b.
func vsPlanNewer(a, b *VSPlan) bool {
	at, okA := vsParse(a.Updated)
	bt, okB := vsParse(b.Updated)
	return okA && (!okB || at.After(bt))
}

// copiesEnded is rpCopiesEnded: the job replicates, but its drives had their
// last copy, so nothing copies them until a person starts them again.
func (r *Replicate) copiesEnded(agentID string, j RpJob) bool {
	if r.rpLiveCutoverFor(agentID, j.Spec.ID).calledOff() {
		a, ok := r.agent(agentID)
		return ok && a.Live.Reachable
	}
	switch j.Status.State {
	case "idle", "syncing", "error":
	default:
		return false
	}
	a, ok := r.agent(agentID)
	if !ok || !a.Live.Reachable {
		return false
	}
	if cut := r.rpLiveCutoverFor(agentID, j.Spec.ID); cut != nil && (cut.Running || cut.Paused != nil) {
		return false
	}
	pl := r.net.livePlanFor(agentID, j)
	if pl == nil || len(pl.Native) > 0 && string(pl.Native) != "null" {
		return false
	}
	for _, p := range pl.Pairs {
		if p.Dest != "" && p.State != "running" && (p.FinalOK || p.LastFinal && pl.Every == 0) {
			return true
		}
	}
	return false
}

// oldTarget is rpCopiesOldTarget: the Target Service that holds this job's
// drives when it is too old to start their copies again.
func (r *Replicate) oldTarget(j RpJob) *RpTargetRow {
	if r.state == nil {
		return nil
	}
	t := rpTargetForJob(r.state, j)
	if t == nil || t.IsLocal || t.Live.Info == nil {
		return nil
	}
	for _, c := range t.Live.Info.Capabilities {
		if c == "start-copies" {
			return nil
		}
	}
	return t
}

// copiesFix is the button for stopped drive copies.
func (r *Replicate) copiesFix(j RpJob) string {
	if r.oldTarget(j) != nil {
		return "Update target"
	}
	return "Start drive copies"
}

// fitNeeds gives the State column room for a hint and its button while a row
// has one, from the Job and Server columns and the free space at the end; a
// State width the person set stays.
func (r *Replicate) fitNeeds() {
	const plain = 206
	wide := 300.0
	if r.list.Bounds.W >= 1440 {
		wide = 372 // the track fits beside its button
	}
	needs := false
	r.anyNeeds = false
	for _, k := range r.keys {
		if a, j, ok := r.rowJob(k); ok {
			n := r.rowNeed(a, j)
			needs = needs || n.Fix != "" && (n.Hint != "" || wide > 300) || len(n.Hint) > 20
			r.anyNeeds = r.anyNeeds || n.Hint != "" || n.Fix != ""
		}
	}
	col := map[string]*ui.ListColumn{}
	for _, c := range r.list.Columns {
		col[c.Key] = c
	}
	job, server, state := col["job"], col["server"], col["state"]
	if job == nil || server == nil || state == nil {
		return
	}
	switch {
	case needs && (state.Width == plain || state.Width == 300 && wide > 300):
		if state.Width == 300 {
			state.Width = wide
			break
		}
		state.Width = wide
		job.Width -= 40
		server.Width -= 10
	case !needs && (state.Width == 300 || state.Width == 372):
		state.Width = plain
		job.Width += 40
		server.Width += 10
	}
}

// startCopies is rpStartCopies: only a person starts the copies again.
func (r *Replicate) startCopies(agentID, jobID string) {
	_, j, ok := r.job(agentID, jobID)
	if !ok || r.busy {
		return
	}
	if t := r.oldTarget(j); t != nil {
		r.updateTarget(t.ID)
		return
	}
	r.post(vsURL(r.cutTargetID(j), ""), map[string]any{"action": "resumecopies", "agent": agentID, "job": jobID}, func(err error) {
		if err != nil {
			r.note, r.isErr = err.Error(), true
			return
		}
		// The target confirmed it, so the row says so now and not after the
		// next read, which can take a while during a copy.
		if pl := r.net.livePlanFor(agentID, j); pl != nil {
			for i := range pl.Pairs {
				pl.Pairs[i].FinalOK, pl.Pairs[i].LastFinal = false, false
			}
		}
		r.note, r.isErr = "The drives of "+j.Spec.Name+" are copied between rounds again.", false
	})
}

// copiesEndedRow is #rpLiveEnded.
func (r *Replicate) copiesEndedRow(agentID, jobID string) []ui.Widget {
	_, j, ok := r.job(agentID, jobID)
	if !ok || !r.copiesEnded(agentID, j) {
		return nil
	}
	t := ui.Text("Drive copies stopped: these drives had their last copy, so nothing copies them now. Cut over also copies them again.", 12, ui.WeightNormal, ui.ToneWarn)
	t.Wrap = true
	b := ui.SecondaryButton(r.copiesFix(j), "", func() { r.startCopies(agentID, jobID) })
	b.Disabled = r.busy
	row := ui.HBox(8, grow(t), b)
	row.Align = ui.AlignCenter
	return []ui.Widget{row}
}

// paintState is the State cell: the track, then Drive copies stopped with
// its button, or Password needed. Where they do not all fit, what needs the
// person comes before the track.
func (r *Replicate) paintState(x *ui.Ctx, c ui.Canvas, k string, a RpAgentRow, j RpJob, states []string, cell ui.Rect) {
	delete(r.fixAt, "copies:"+k)
	delete(r.tips, "state:"+k)
	spot := func(at ui.Rect, t string) { r.tips.add("state:"+k, at, t) }
	n := r.rowNeed(a, j)
	hint, fix := n.Hint, n.Fix
	if hint == "" && fix == "" {
		cell.W = math.Min(cell.W, 180) // .dp-cell without a need
		paintTrack(x, c, states, cell.X, cell, spot)
		return
	}
	hf := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
	hw := c.MeasureText(hf, hint).W
	at := cell.X
	// The steps stand beside what the job needs; only a small window leaves
	// them out (.dp-cell.rp-needs under 1200 px).
	if x.WindowSize().W > 1200 {
		at = paintTrack(x, c, states, at, cell, spot) + 8
	}
	if hint != "" {
		ink := x.Theme.Themed(hintWarn, ui.TwinText)
		if n.Calm {
			ink = x.Theme.Themed(hintInk, ui.TwinText)
		} else if n.Bad {
			ink = x.Theme.Themed(hintBad, ui.TwinText)
		}
		ui.TextCentered(c, hf, ink, at, cell, hint)
		at += hw + 8
	}
	if fix != "" {
		r.fixAt["copies:"+k] = r.rowButton(x, c, fix, false, at, cell)
	}
}

// stateNeed is the room a row's steps with its need and fix take, 0 for a
// row that needs nothing: the page lets those cells grow (.rp-needs).
func (r *Replicate) stateNeed(x *ui.Ctx, a RpAgentRow, j RpJob) float64 {
	n := r.rowNeed(a, j)
	if n.Hint == "" && n.Fix == "" {
		return 0
	}
	w := 0.0
	if x.WindowSize().W > 1200 {
		states, _ := rpJobTrack(j, !a.Live.Reachable && len(a.Live.Jobs) > 0)
		w = trackWidth(x, states) + 8
	}
	if n.Hint != "" {
		w += x.Measure(x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal), n.Hint).W + 8
	}
	if n.Fix != "" {
		w += rowButtonW(x, n.Fix, false)
	}
	return w
}

// watchChip is the job row's failover monitoring chip (data-rm-chip).
func (r *Replicate) watchChip(k string) *ui.Chip {
	kind, a, b := rpKeyParts(k)
	if kind != "j" {
		return nil
	}
	v := r.rmViewOf(a, b)
	if v.Short == "" {
		return nil
	}
	tone := ui.ChipNeutral
	if s := v.Status.State; s == "failedover" || s == "back" || s == "failing" {
		tone = ui.ChipWarning
	}
	ch := ui.NewChip(v.Short, tone)
	ch.Tooltip = v.Summary
	return ch
}

// rememberText is rpRememberLabels: the tick names the computer that runs
// the drive copies, since the password is kept there.
func (r *Replicate) rememberText(j RpJob) string {
	if r.state != nil {
		if t := rpTargetForJob(r.state, j); t != nil {
			n := t.Name
			if n == "" {
				n = t.Address
			}
			return "Remember it on " + n + ", encrypted by Windows there, so a restart never asks again"
		}
	}
	return "Remember it on this computer, encrypted by Windows, so a restart never asks again (turns on Remember sign-ins in Help > Settings)"
}

// sendPassword posts the drive copies' password to the computer that runs
// them; note is what that computer adds to its answer.
func (r *Replicate) sendPassword(j RpJob, pw string, remember bool, done func(note string, err error)) {
	api, url := r.api, vsURL(r.cutTargetID(j), "")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var out struct {
			Note string `json:"note"`
		}
		err := api.Post(ctx, url, map[string]any{"action": "password", "password": pw, "remember": remember}, &out)
		r.onUI(func() { done(out.Note, err) })
		r.load()
	}()
}

// keepPassword is rpLiveKeepPassword.
func (r *Replicate) keepPassword(lp *rpLivePass) {
	_, j, ok := r.job(lp.agent, lp.job)
	if !ok {
		return
	}
	remember := lp.remember.Checked
	pw := lp.field.Value
	lp.status = "Checking the password of " + lp.user + "…"
	r.showPane()
	r.relayout()
	r.sendPassword(j, pw, remember, func(note string, err error) {
		lp.field.SetValue("")
		if err != nil {
			lp.status = err.Error()
			r.showPane()
			r.relayout()
			if r.ctx != nil {
				r.ctx.Focus(lp.field)
			}
			return
		}
		lp.kept, lp.status, lp.remember.Checked = true, "", false
		if note == "" {
			note = "It is kept while the application is open."
			if remember {
				note = "It is remembered, so a restart does not ask again."
			}
		}
		r.setNote("The password of "+lp.user+" works. "+note, false)
	})
}

// cutPass is #rpCutPass: the password a refused cutover needs, asked for in
// the Cut over window; one that works carries the confirmed cutover on.
type cutPass struct {
	box      *ui.Box
	label    *ui.Label
	field    *ui.TextField
	use      *ui.Button
	remember *ui.Checkbox
	extra    map[string]any
	// down is since when the old server's services are stopped, as the
	// refusal said it, or "".
	down string
}

var (
	cutPassErr = regexp.MustCompile(`Type the password of (.+?) for the drive copies`)
	cutDownErr = regexp.MustCompile(`(The old server's services have been stopped since .+?\.) The cutover waits`)
	cutOffErr  = "nobody can tell from here whether it was used again"
)

func (w *cutWin) buildPass() {
	p := &cutPass{}
	p.label = ui.Text("Password", 12, ui.WeightSemibold, ui.ToneText)
	p.field = formInput("", 220)
	p.field.Password = true
	p.field.OnEnter = w.usePassword
	p.use = ui.SecondaryButton("Use it and cut over", "", w.usePassword)
	p.remember = ui.NewCheckbox("", false, nil)
	p.remember.Wrap = true
	p.box = ui.VBox(6, endRow(ui.VBox(4, p.label, p.field), p.use), p.remember)
	p.box.Hidden = true
	w.pass = p
}

// refused shows what a refused cutover asks for.
func (w *cutWin) refused(msg string, extra map[string]any) {
	if strings.Contains(msg, cutOffErr) || strings.HasPrefix(msg, "The old server started again after its last copy") {
		w.offWords()
		w.offRow.Hidden, w.stayed.Checked = false, false
	}
	m := cutPassErr.FindStringSubmatch(msg)
	if m == nil {
		w.r.relayout()
		if !w.offRow.Hidden {
			w.show(w.offRow)
		}
		return
	}
	_, j, _ := w.r.job(w.agent, w.job)
	p := w.pass
	p.extra = extra
	p.label.Text = "Password of " + m[1]
	p.remember.Text = w.r.rememberText(j)
	p.field.SetValue("")
	p.use.Disabled, p.box.Hidden = false, false
	why := "Nothing was stopped. The final drive copy needs the password of " + m[1] + ": it is not held any more, or the old server refused it."
	if p.down = ""; cutDownErr.MatchString(msg) {
		p.down = cutDownErr.FindStringSubmatch(msg)[1]
		why = "The cutover waits for this password while the old server's services are stopped. " + p.down + " The password of " + m[1] + " is not held any more, or the old server refused it."
	}
	w.say(why+" Type it to carry on with the cutover.", true)
	w.show(p.box)
	if w.r.ctx != nil {
		w.r.ctx.Focus(p.field)
	}
}

// usePassword is rpCutUsePassword.
func (w *cutWin) usePassword() {
	r, p := w.r, w.pass
	_, j, ok := r.job(w.agent, w.job)
	if !ok || w.closed || p.box.Hidden || p.use.Disabled {
		return
	}
	pw := p.field.Value
	focus := func() {
		if r.ctx != nil {
			r.ctx.Focus(p.field)
		}
	}
	if pw == "" {
		w.say("Type the password first.", true)
		focus()
		return
	}
	p.use.Disabled = true
	w.say("Checking the password…", false)
	r.sendPassword(j, pw, p.remember.Checked, func(_ string, err error) {
		p.use.Disabled = false
		p.field.SetValue("")
		if w.closed {
			return
		}
		if err != nil {
			w.say(err.Error(), true)
			w.more.set(err)
			focus()
			return
		}
		p.box.Hidden, p.remember.Checked = true, false
		w.say("The password works. Cutting over…", false)
		w.afterCopies(p.extra, r.Now())
	})
}

// afterCopies is rpCutAfterCopies (rule 395): drives that only waited for
// the password are copied first, while the old server still works. The
// cutover that was confirmed then goes on by itself, on the settings that
// were reviewed. Closing the window ends it.
func (w *cutWin) afterCopies(extra map[string]any, since time.Time) {
	r := w.r
	_, j, ok := r.job(w.agent, w.job)
	if !ok || w.closed || !w.pass.box.Hidden {
		return
	}
	api, url := r.api, vsURL(r.cutTargetID(j), "")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var v VSState
		err := api.Get(ctx, url, &v)
		r.onUI(func() {
			if w.closed || !w.pass.box.Hidden {
				return
			}
			var on []string
			if err == nil && v.Plan != nil {
				for _, p := range v.Plan.Pairs {
					if p.Dest != "" && (p.State == "running" || p.State == "failed" && strings.Contains(p.Error, "was refused by") && r.Now().Sub(since) < time.Minute) {
						on = append(on, p.Letter+":")
					}
				}
			}
			if len(on) == 0 && !r.busy {
				w.act("cutover", extra)
				return
			}
			if len(on) > 0 {
				then := "starts by itself. Nothing is stopped yet."
				if w.pass.down != "" {
					then = "carries on by itself. " + w.pass.down
				}
				w.say("The password works. Drive "+strings.Join(on, ", ")+" is copied first, then the cutover "+then, false)
			}
			time.AfterFunc(cutLookAgain, func() { r.onUI(func() { w.afterCopies(extra, since) }) })
		})
	}()
}

// cutLookAgain is how often afterCopies looks (tests shorten it).
var cutLookAgain = 2 * time.Second

// rpPairing is rpPairPending: the agent update or pairing whose result is
// still to come.
type rpPairing struct {
	host, mode string
	serial     int
	// The agent and the account the small window offers when a start fails.
	agent RpAgentRow
	user  string
}

// runMode is rpRunMode: what runs on an agent now is what was asked for here,
// else what its state says.
func (r *Replicate) runMode(a RpAgentRow, start bool) string {
	host, _ := rpHostPort(a.Address)
	if p := r.pairing; p.host != "" && sameServer(p.host, host) {
		switch p.mode {
		case "update", "start", "pair":
			return p.mode
		}
	}
	switch {
	case a.Live.Reachable:
		return "update"
	case start:
		return "start"
	}
	return "pair"
}

func (r *Replicate) pushSerial() int {
	if r.state == nil {
		return -1
	}
	return r.state.Serial
}

// pairResult is rpNoticePairResult, for results newer than the press.
func (r *Replicate) pairResult() {
	p := r.pairing
	if p.host == "" || r.state.Serial == p.serial {
		return
	}
	for _, m := range r.state.PushResults {
		if m.Host == "" || !sameServer(m.Host, p.host) {
			continue
		}
		r.pairing = rpPairing{}
		update := p.mode == "update"
		switch {
		case m.Waiting:
			r.note, r.isErr = m.Host+" is copying now, so its agent is updated in the next pause between two rounds. That happens by itself.", false
		case m.OK && update:
			r.note, r.isErr = "Agent updated on "+m.Host+".", false
		case m.OK:
			done := "Paired again with "
			if p.mode == "start" {
				done = "Agent started on "
			}
			r.note, r.isErr = done+m.Host+".", false
		default:
			why := m.Error
			if why == "" {
				why = "see the setup log."
			}
			if p.mode == "start" && p.agent.ID != "" && r.ctx != nil && r.ctx.UI != nil && len(r.ctx.UI.Overlays()) == 0 {
				// The small window says why and takes another account (rule 575).
				if m.Error == "" {
					why = "See the setup log."
				}
				r.note = ""
				r.openPairSaying(p.agent, "start", p.user, "Start agent failed. "+why)
				return
			}
			verb := "Pair again failed on "
			if update {
				verb = "Agent update failed on "
			} else if p.mode == "start" {
				verb = "Start agent failed on "
			}
			r.note, r.isErr = verb+m.Host+": "+why, true
		}
		return
	}
}
