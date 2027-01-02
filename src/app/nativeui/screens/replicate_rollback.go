package screens

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Roll back the move (lmOpen, rule 259) and Finish the move (fmOpen, rules
// 310 and 346) for a live target move that is cut over. Both read the
// moved server every 15 seconds while they show; the server refuses each
// step unless the right computer answers, so the window only shows the
// state and asks.

// LmState is POST /api/repl/livetarget-rollback's state.
type LmState struct {
	Review        string            `json:"review"`
	OtherMove     bool              `json:"otherMove"`
	Answering     bool              `json:"answering"`
	Computer      string            `json:"computer"`
	Error         string            `json:"error"`
	Moved         bool              `json:"moved"`
	JobState      string            `json:"jobState"`
	JobMessage    string            `json:"jobMessage"`
	Restoring     bool              `json:"restoring"`
	Services      []string          `json:"services"`
	ServiceStates map[string]string `json:"serviceStates"`
	PowerReady    bool              `json:"powerReady"`
	// PowerWay is how this console can turn the old server on now: "vm",
	// "wake" or "none".
	PowerWay  string `json:"powerWay"`
	Version   string `json:"version"`
	Note      string `json:"note"`
	CutoverAt string `json:"cutoverAt"`
	// NeverStarted: the target says that it never started as the moved
	// server. Settled: it cannot by itself either (rule 445). Untold: this
	// roll back could not tell the target.
	NeverStarted bool `json:"neverStarted"`
	Settled      bool `json:"settled"`
	Untold       bool `json:"untold"`
}

// lmNewAgent is lmNewAgent: an agent from 3.5.84 on names its role.
func lmNewAgent(v string) bool {
	a := strings.Split(strings.TrimPrefix(v, "v"), ".")
	b := []int{3, 5, 84}
	for i := 0; i < 3; i++ {
		n := 0
		if i < len(a) {
			n, _ = strconv.Atoi(a[i])
		}
		if n != b[i] {
			return n > b[i]
		}
	}
	return true
}

// lmIsOriginal is lmIsOriginal: whether the original server itself answers.
// An agent from before 3.5.84 cannot tell which of the two it runs on, and
// no answer proves nothing.
func lmIsOriginal(st *LmState) bool {
	return st != nil && st.Answering && st.Computer != "" && st.Error == "" && !st.Moved && !st.OtherMove && st.Version != "" && lmNewAgent(st.Version)
}

// warnBox is .restore-alert.danger around a text.
func warnBox(l *ui.Label) ui.Widget {
	l.Size, l.FzMin, l.Weight = 12, 10.5, ui.WeightNormal
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#8c2626"), ui.TwinText) }
	b := ui.VBox(0, l)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fff2f2"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#f0b4b4"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 8, Right: 9.4, Bottom: 8, Left: 9.4}}
	}
	return b
}

// spaceOver gives w a margin above and below, on top of its box's gap.
func spaceOver(top, bottom float64, w ui.Widget) *ui.Box {
	b := ui.VBox(0, w)
	b.Style.Padding = ui.Insets{Top: top, Bottom: bottom}
	return b
}

// lmWin is the Roll back the move drawer.
type lmWin struct {
	r                *Replicate
	agent, job, name string
	computer         string
	st               *LmState
	at               time.Time
	busy             bool
	err, sent        string
	cert             string
	// quiet: the check every 15 seconds, or Check now, runs; the buttons
	// stay usable and next is the step pressed meanwhile (rule 379). asked
	// is Check now's own wait. stepErr is what a step answered, for the
	// state stepReview. missed: the last check got no answer; held: what was
	// known before it stays. cleared: a change took the answers away.
	quiet, asked          bool
	next                  string
	stepErr, stepReview   string
	missed, held, cleared bool
	// left: this window switched the replacement back; untold: only the
	// target is left to tell of the rollback (rule 398).
	left, untold bool
	closed       bool
	timer        *time.Timer

	writes                     *ui.Select
	isolated, old, certTick    *ui.Checkbox
	isoBox, oldBox, writesBox  *nextMark
	startBox, writeHelp, never ui.Widget
	stopBox                    *ui.Box
	askBox, startWarnBox       *ui.Box
	liveSig                    string
	// settled: that question no longer matters (rule 684).
	settled bool
	// neverRan: the target said that it never started as the moved server.
	neverRan                   bool
	steps                      *ui.Box
	startWarn                  *ui.Label
	status                     *ui.Label
	bmc, bmcUser, bmcPass      *ui.TextField
	bmcLink                    *ui.LinkButton
	check, leave, power, rollb *ui.Button
	// powerOffline is #lmPowerOffline: the server's adapters would not connect
	// again (offline), so it can start without them (noNetwork, one press).
	powerOffline       *ui.Button
	offline, noNetwork bool
	drawer             *ui.Drawer
	// askDlg is the open question of askedBy's step, or nil.
	askDlg  *ui.Dialog
	askedBy *ui.Button
}

// lmCheck is .vm-check in #lmDialog, whose text is 13 px.
func lmCheck(text string, on bool, fn func(bool)) *ui.Checkbox {
	c := nwCheck(text, on, fn)
	c.FontSize, c.FzMin, c.ColorFn = 13, 13, nil
	return c
}

// lmHelp is .migrate-help in #lmDialog, never under 12 px.
func lmHelp(s string) *ui.Label {
	l := formHelp(s)
	l.FzMin = 12
	return l
}

// openRollback is lmOpen.
func (r *Replicate) openRollback(agent, job string) *lmWin {
	_, j, ok := r.job(agent, job)
	if !ok || r.ctx == nil {
		return nil
	}
	w := &lmWin{r: r, agent: agent, job: job, name: j.Spec.Name}
	if a, ok := r.agent(agent); ok {
		w.computer = agentName(a)
	}
	w.writes = pageSelect([]ui.Option{{Value: "", Text: "Review new data on the replacement"}, {Value: "none", Text: "There have been no new writes"}, {Value: "saved", Text: "I saved the new data separately"}}, "")
	w.writes.Label = "Changes since cutover"
	w.writes.OnChange = func(string) { w.cleared = false; w.draw() }
	w.isolated = lmCheck("I checked at the console that the replacement is off or isolated from clients and the original server.", false, func(bool) { w.cleared = false; w.draw() })
	w.old = lmCheck("I verified that the original server is answering. This older agent cannot identify its role.", false, func(bool) { w.cleared = false; w.draw() })
	w.certTick = lmCheck("", false, nil)
	w.certTick.Base().Hidden = true
	w.steps = ui.VBox(0)
	w.startWarn = rdyText("", ui.ToneBad).(*ui.Label)
	w.startWarn.Wrap = true
	w.startBox = warnBox(w.startWarn)
	w.status = formHelp("")
	w.bmc = formInput("", 0)
	w.bmc.OnChange = func(string) { w.forgetController(); w.draw() }
	w.bmcUser = formInput("", 0)
	w.bmcPass = formInput("", 0)
	w.bmcPass.Password = true
	w.bmcLink = ui.NewLinkButton("Only for a physical server: its iDRAC or iLO", func() { w.openBMC() })
	w.isoBox, w.oldBox = &nextMark{}, &nextMark{}
	w.isoBox.Children, w.oldBox.Children = []ui.Widget{w.isolated}, []ui.Widget{w.old}
	w.writesBox = &nextMark{}
	w.writes.Height, w.writes.FontSize = 35, 13
	name := ui.Text("Changes since cutover", 13, ui.WeightSemibold, ui.ToneText)
	name.FzMin = 13
	w.writesBox.Children = []ui.Widget{ui.VBox(5, name, w.writes)}
	w.status.FzMin = 12
	w.writeHelp = lmHelp("Stop new writes first. Rollback keeps the replacement copy but does not transfer changes back. Restore or reconcile saved data before reopening access.")
	w.never = lmHelp("The replacement never started as the moved server, so there is no new data on it.")
	w.stopBox = ui.VBox(8)
	w.check = ui.CheckNowButton(w.checkNow)
	w.leave = ui.SecondaryButton("Switch replacement back", "", func() {
		w.confirm("leave", "Switch the replacement back?", "The replacement restarts into its original Windows in about a minute. When its C: drive was swapped in as files, Windows Recovery first puts the original files back and keeps the moved server’s files in C:\\Moved server. Verify isolation before turning on the old server.", "Switch back")
	})
	w.power = ui.SecondaryButton("Turn on original server", "", func() {
		w.confirm("power", "Start the original server?", "Keep the replacement isolated. Windows may start applications automatically.", "Turn on")
	})
	w.powerOffline = ui.SecondaryButton("Start it without its network", "", func() {
		review, stay := w.review(), lmIsolated
		if w.settled {
			stay = lmCanStay
		}
		w.r.ask("Start the original server without its network?", []string{"Its network adapters could not be connected again. It starts with them disconnected; connect them in vSphere once you are ready.", stay, cfmNames([]string{w.computer})}, "Start without network", false, func() {
			if w.closed {
				return
			}
			if w.st != nil && review == w.st.Review && !w.powerOffline.Disabled {
				w.noNetwork = true
				w.call("power")
				return
			}
			w.changed()
		})
	})
	w.rollb = ui.PrimaryButton("Restore services", func() {
		if w.untold {
			w.confirm("rollback", "Finish the rollback?", "The target is told that the original server runs again. It releases the copy and starts its own Windows by default. Nothing changes on the original server.", "Finish the rollback")
			return
		}
		w.confirm("rollback", "Restore the old server’s services?", "Keep the replacement isolated. The job stays paused until you resume it. Check applications and reconcile saved data first.", "Restore services")
	})
	review := ui.VBox(10, w.writesBox, w.writeHelp, w.isoBox)
	review.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#eff6ff"), ui.TwinFill), Border: x.Theme.Line, BorderW: 1, Radius: 12, Padding: ui.Uniform(15)}
	}
	w.askBox, w.startWarnBox = spaceOver(4, 12, review), spaceOver(8.4, 0, w.startBox)
	body := ui.VBox(8, w.stopBox, w.askBox, w.never,
		w.steps, w.startWarnBox, w.bmcLink, w.certTick, w.oldBox, w.status)
	body.Bleed = 7
	w.drawer = ui.NewDrawer("Roll back the move of "+w.name, body, w.check, w.leave, w.power, w.powerOffline, w.rollb).Center(580).EndButtons()
	w.drawer.TitleSize, w.drawer.TitleMin = 18, 16
	w.drawer.Fields = &ui.FieldLook{Line: "#dbe3ed", Ink: "#172033", Light: true}
	w.drawer.OnClose = func() { w.stop() }
	w.drawer.Open(r.ctx)
	w.draw()
	w.call("state")
	r.lmRedraw = func() {
		if w.liveSig != w.liveNow().sig {
			w.draw()
		}
	}
	return w
}

// nextMark is .lm-next: the outline around the answer that is asked for now.
type nextMark struct {
	ui.Node
	On bool
}

func (m *nextMark) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return m.Children[0].Measure(x, avail) }
func (m *nextMark) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (m *nextMark) Layout(x *ui.Ctx, r ui.Rect) {
	m.Bounds = r
	m.Children[0].Layout(x, r)
}
func (m *nextMark) Paint(x *ui.Ctx, c ui.Canvas) {
	if m.On {
		b := m.Bounds
		c.StrokeRoundRect(ui.Rect{X: b.X - 6, Y: b.Y - 6, W: b.W + 12, H: b.H + 12}, 6, 2, x.Theme.Accent)
	}
	ui.PaintChildren(x, c, &m.Node)
}

// lmLive is lmLive: what the target says now, as this console reads it every
// few seconds. The check in this window is up to 15 seconds old.
type lmLive struct {
	cv                 *LcView
	stop               *lcStopView
	runs, done, silent bool
	telling, untold    bool
	sig                string
}

func (w *lmWin) liveNow() lmLive {
	r := w.r
	v := lmLive{cv: r.rpLiveCutoverFor(w.agent, w.job)}
	if v.cv != nil && v.cv.Job != w.job {
		v.cv = nil
	}
	if v.cv != nil {
		v.runs, v.done = v.cv.Running, v.cv.Done
	}
	if v.runs {
		v.stop = r.lcStopPart(w.agent, v.cv)
	}
	if _, j, ok := r.job(w.agent, w.job); ok {
		v.untold = r.rollbackUntold(w.agent, j)
		if r.state != nil {
			t := rpTargetForJob(r.state, j)
			v.silent = t != nil && !t.IsLocal && !t.Live.Reachable
		}
	}
	v.telling = r.lmTold[w.agent+"|"+w.job].After(r.Now())
	v.sig = fmt.Sprint(v.runs, v.done, v.silent, v.telling, v.untold, lcRestarts(v.cv))
	if v.stop != nil {
		v.sig += fmt.Sprint(*v.stop)
	}
	return v
}

// told notes until when the target may still be hearing of the roll back:
// this console learns of it a few seconds later, and until then nothing says
// that it was not told.
func (w *lmWin) told(d time.Duration) {
	if w.r.lmTold == nil {
		w.r.lmTold = map[string]time.Time{}
	}
	w.r.lmTold[w.agent+"|"+w.job] = w.r.Now().Add(d)
}

func (w *lmWin) stop() {
	w.closed = true
	w.r.lmRedraw = nil
	if w.timer != nil {
		w.timer.Stop()
	}
}

func (w *lmWin) forgetController() {
	w.cert = ""
	w.bmcPass.Value = ""
	w.certTick.Checked = false
	w.certTick.Base().Hidden = true
}

// openBMC is #lmBmcBox, a fold, as a right-side drawer (rule 330).
func (w *lmWin) openBMC() {
	body := ui.VBox(10, formHelp("A VM needs nothing here: Turn on original server starts it when its host is open in Discovery. The account is used once and not kept. Without it the app sends Wake-on-LAN to the adapters it saw before the cutover."))
	row := ui.HBox(8, grow(formField("iDRAC or iLO address", w.bmc)), grow(formField("User name", w.bmcUser)), grow(formField("Password", w.bmcPass)))
	row.Align = ui.AlignEnd
	body.Children = append(body.Children, row)
	d := ui.NewDrawer("Only for a physical server: its iDRAC or iLO", body)
	d.Fields = &ui.FieldLook{Line: "#dbe3ed", Ink: "#172033", Light: true}
	d.Width = 560
	d.Open(w.r.ctx)
}

// What the questions of Roll back say of the replacement: it stays on once it
// is known that it never started as the moved server (rule 684).
const (
	lmIsolated = "Keep the replacement isolated."
	lmCanStay  = "The replacement never started as the moved server, so it can stay on."
)

func (w *lmWin) confirm(action, title, detail, button string) {
	review := w.review()
	if w.settled {
		detail = strings.Replace(detail, lmIsolated, lmCanStay, 1)
	}
	b := map[string]*ui.Button{"leave": w.leave, "power": w.power, "rollback": w.rollb}[action]
	// Rule 672: the question closes when its step is no longer needed.
	w.askedBy = b
	w.askDlg = cfmAskAlert(w.r.ctx, title, "", []string{detail, "Changes on the replacement will not be copied back.", cfmNames([]string{w.computer})}, button, func() {
		w.askDlg = nil
		if w.closed {
			return
		}
		if w.st != nil && review == w.st.Review && !b.Disabled {
			w.call(action)
			return
		}
		w.changed()
	})
}

// fmSilent is a request's error that only says that nothing answered.
var fmSilent = regexp.MustCompile(`(?i)deadline exceeded|timed? ?out|refused|no route|unreachable|no such host|did not properly respond|connection (was )?(reset|aborted|closed)|forcibly closed`)

func (w *lmWin) review() string {
	if w.st == nil {
		return ""
	}
	return w.st.Review
}

// changed is lmChanged: a press that is not sent says so.
func (w *lmWin) changed() {
	w.stepErr, w.stepReview = "Nothing was sent: the server or its job changed while it was checked. Check the steps and press again.", w.review()
	w.draw()
}

// checkNow shows that it checks, and a step pressed meanwhile waits for it.
func (w *lmWin) checkNow() {
	w.stepErr = ""
	if w.st == nil {
		w.call("state")
		return
	}
	if !w.busy {
		w.send("state", true)
	}
	w.asked = w.busy
	w.draw()
}

func (w *lmWin) call(action string) { w.send(action, false) }

// send is lmCall. The check every 15 seconds is quiet: the buttons stay
// usable while it runs, and a step pressed meanwhile goes on when it has
// ended with the same state (rule 379).
func (w *lmWin) send(action string, quiet bool) {
	if w.closed {
		return
	}
	if w.busy && w.quiet && !quiet {
		w.next, w.quiet = action, false
		w.draw()
		return
	}
	if w.busy {
		return
	}
	review := w.review()
	body := map[string]any{"agent": w.agent, "job": w.job, "computer": w.computer, "action": action, "reviewed": review, "writes": w.writes.Value, "isolated": w.isolated.Checked, "oldConfirmed": w.old.Checked}
	if action == "power" {
		thumb := ""
		if w.certTick.Checked {
			thumb = w.cert
		}
		power := map[string]any{"bmc": strings.TrimSpace(w.bmc.Value), "bmcUser": strings.TrimSpace(w.bmcUser.Value), "bmcPassword": w.bmcPass.Value, "bmcThumbprint": thumb}
		if w.noNetwork {
			power["noNetwork"] = true
		}
		body["power"] = power
		w.bmcPass.Value = ""
	}
	if w.timer != nil {
		w.timer.Stop()
	}
	w.busy, w.quiet = true, quiet
	if action == "rollback" {
		w.told(150 * time.Second)
	}
	if !quiet {
		w.err, w.stepErr = "", ""
		w.draw()
	}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 3*time.Minute)
		defer c()
		var out struct {
			State *LmState `json:"state"`
		}
		err := w.r.api.Post(ctx, "/api/repl/livetarget-rollback", body, &out)
		w.r.onUI(func() {
			if action == "rollback" {
				if err != nil || out.State != nil && out.State.Untold {
					w.told(0)
				} else {
					w.told(30 * time.Second)
				}
			}
			if !w.closed {
				w.answered(action, review, out.State, err)
			}
		})
	}()
}

// answered is lmCall's callback.
func (w *lmWin) answered(action, review string, now *LmState, err error) {
	next := w.next
	w.next, w.busy, w.quiet, w.asked, w.err = "", false, false, false, ""
	if err != nil {
		w.err, now = err.Error(), nil
	}
	var refusal struct {
		NoNetwork   bool `json:"noNetwork"`
		Certificate *struct {
			Thumbprint string `json:"thumbprint"`
		} `json:"certificate"`
	}
	var refused interface{ ErrBody() []byte }
	if action == "power" && errors.As(err, &refused) {
		_ = readJSON(refused.ErrBody(), &refusal)
	}
	// One check of the original server without an answer (a slow or dead
	// address) is no change: what is known stays, and so do the ticks. A
	// refused step changes nothing here either.
	was, silent := w.st, now == nil || now.Error != ""
	w.held = action == "state" && !w.missed && silent && was != nil && was.Review != "" && was.Answering && !was.Moved && !was.OtherMove && was.Error == ""
	if action == "state" {
		w.missed = w.held || w.missed && silent
	}
	if w.held {
		w.err = ""
	}
	if w.held || action != "state" && err != nil {
		w.st = was
	} else {
		w.st = now
	}
	if now != nil {
		w.at = w.r.Now()
	}
	// What a step answered stays until the next press, or until the check
	// finds another state; the quiet check never wipes it.
	if action != "state" && err != nil {
		w.stepErr, w.stepReview = w.err, review
	} else if w.st != nil && w.stepErr != "" && w.st.Review != w.stepReview {
		w.stepErr = ""
	}
	if w.st == nil || review != "" && w.st.Review != review {
		had, wrote := w.isolated.Checked, w.writes.Value
		// The tick is about the replacement: it holds while only the original
		// server changes and is what answers at the address (rule 390).
		same := action == "state" && was != nil && !was.Moved && !was.OtherMove && lmIsOriginal(w.st)
		w.old.Checked = false
		if !same {
			w.isolated.Checked = false
		}
		w.forgetController()
		if action == "state" {
			// The answer about new data holds once the replacement was
			// switched back from here: nothing writes on it any more.
			if review != "" && !same && (w.sent == "" || w.st != nil && w.st.Moved) {
				w.writes.Value = ""
			}
			if !same && (had || wrote != "" && w.writes.Value == "") {
				w.cleared = true
			}
		}
	}
	if action == "power" {
		w.forgetController()
		w.offline, w.noNetwork = refusal.NoNetwork, false
		if refusal.Certificate != nil {
			w.cert = refusal.Certificate.Thumbprint
			w.certTick.Text = "Verify the controller certificate (" + w.cert + "), check the server again and re-enter the password."
			w.certTick.Base().Hidden = false
		}
	}
	if action != "state" && err == nil {
		w.sent = action
		if action == "rollback" && now != nil && now.Untold {
			w.sent = ""
		}
		if action == "leave" {
			w.left = true
		}
		go w.r.load()
	}
	w.draw()
	if next != "" && (next == "state" || w.st != nil && w.st.Review == review) {
		w.call(next)
		return
	}
	if next != "" {
		w.noNetwork = false
		w.changed()
	}
	w.timer = time.AfterFunc(15*time.Second, func() { w.r.onUI(func() { w.send("state", true) }) })
}

func (w *lmWin) draw() {
	busy := w.busy && !w.quiet
	live := w.liveNow()
	w.liveSig = live.sig
	w.stopBox.Children = nil
	w.stopBox.Hidden = live.stop == nil
	if v := live.stop; v != nil {
		if v.Go {
			say := "The cutover still runs and prepares the target to start as the moved server."
			if lcRestarts(live.cv) {
				say = "The cutover still runs and restarts the target as the moved server when it is ready."
			}
			w.stopBox.Children = append(w.stopBox.Children, rdyText(say, ui.ToneText),
				ui.HBox(8, w.r.lcStopButton(w.agent, live.cv, v)))
		}
		w.stopBox.Children = append(w.stopBox.Children, lcStopNote(v))
	}
	st := w.st
	if st == nil {
		st = &LmState{}
	}
	verified := w.st != nil && st.Review != "" && !st.OtherMove && w.computer != ""
	answered := verified && st.Answering && st.Computer != "" && st.Error == ""
	moved, old := answered && st.Moved, answered && !st.Moved
	cut := answered && st.JobState == "cut-over"
	off := verified && !st.Answering
	// The console can turn the old server on itself, or an iDRAC or iLO is
	// typed; never assume that the server is physical (rule 379).
	bmc := strings.TrimSpace(w.bmc.Value) != ""
	canPower := off && !live.runs && st.PowerReady && (st.PowerWay != "none" || bmc)
	paused := old && st.JobState == "paused"
	// Rule 358: a rolled-back job may Roll back again, which only tells the
	// target servers again.
	retell := false
	switch st.JobState {
	case "paused", "idle", "syncing", "error", "held":
		retell = old && rpTime(st.CutoverAt) != "" && !st.Restoring
	}
	// Rule 398: only the target is left to tell; the button says so.
	w.untold = retell && live.untold
	w.rollb.Text = "Restore services"
	if w.untold {
		w.rollb.Text = "Finish the rollback"
	}
	missing := "Check again"
	if busy {
		missing = "Checking…"
	}
	// Only while nothing says otherwise: a target that is silent, still cuts
	// over or finished may be the moved server by now (rule 447).
	never := verified && st.NeverStarted && !moved && !live.runs && !live.done && !live.silent
	settled := never && st.Settled
	// The roll back removes the preparation, and with it what the target
	// knew. What was shown before it still holds.
	if never {
		w.neverRan = true
	} else if w.neverRan && w.sent == "rollback" && old && !live.runs {
		never, settled = true, true
	}
	reviewed := never || w.writes.Value != ""
	w.settled = settled
	isolated := settled || w.isolated.Checked
	canAct := verified && reviewed && !busy && !st.Restoring
	svc := ""
	if old && len(st.Services) > 0 {
		var parts []string
		for _, n := range st.Services {
			s := st.ServiceStates[n]
			if s == "" {
				s = "unknown"
			}
			parts = append(parts, n+" "+s)
		}
		svc = strings.Join(parts, ", ")
	}
	pick := func(conds []bool, vals []string, def string) string {
		for i, c := range conds {
			if c {
				return vals[i]
			}
		}
		return def
	}
	s1 := pick([]bool{moved, old, off}, []string{"Replacement is running", "Original server answers", "Nothing answers, as expected until the original server is on"}, missing)
	t1 := pick([]bool{moved, old}, []string{"check", "ok"}, "auto")
	s2 := pick([]bool{old, moved, off && live.runs, off && !canPower, off && st.PowerWay == "wake" && !bmc, off}, []string{st.Computer + " answers", "Wait for step 1", "Wait until the cutover has stopped",
		"Verify isolation, then turn it on where it runs: a VM in Hyper-V Manager or its platform, a physical server at its power button. Then choose Check now.",
		"Verify isolation, then choose Turn on original server. It sends Wake-on-LAN, which wakes only a physical server; turn a VM on where it runs.",
		"Verify isolation, then choose Turn on original server"}, missing)
	t2 := pick([]bool{old}, []string{"ok"}, "check")
	s3 := missing
	switch {
	case !old:
		s3 = "Wait for the original server"
	case st.Restoring:
		s3 = "Starting services…"
	case cut:
		s3 = "Waiting for approval"
	case w.untold && live.telling:
		s3 = "Done. Telling the target…"
	case w.untold:
		s3 = "Done, but the target was not told"
	case paused:
		s3 = "Paused"
		if svc != "" {
			s3 += " · " + svc
		}
	case st.JobMessage != "":
		s3 = st.JobMessage
	}
	t3 := "check"
	// Services that all run again are done, not something to look at (rule 509).
	if paused && !st.Restoring && lmAllRunning(st) {
		t3 = "ok"
	}
	w.steps.Children = []ui.Widget{rpcoRowW("1. Switch the replacement back", s1, t1), rpcoRowW("2. Turn on the original server", s2, t2), rpcoRowW("3. Restore services and pause the job", s3, t3)}
	// Rule 398: only step 1 changes what the replacement starts next. One
	// that was turned off instead starts the moved server again.
	w.startWarnBox.Hidden = w.st == nil || moved || w.left || settled
	w.startWarn.Text = "If the replacement was turned off without step 1, it starts as the moved server again, with the same name and address as the original. "
	var lpl *VSPlan
	onHost := false // the replacement is a new VM there, without a Windows of its own (rule 748)
	if _, j, ok := w.r.job(w.agent, w.job); ok {
		lpl = w.r.net.livePlanFor(w.agent, j)
		if t := rpTargetForJob(w.r.state, j); t != nil {
			onHost = lpl == nil && t.Live.Info != nil && t.Live.Info.IsHyperV
		} else {
			onHost = lpl == nil && w.r.localInfo().HyperV
		}
	}
	if lpl != nil && lpl.SystemMethod == "files" {
		w.startWarn.Text += "Keep it off. To get its own Windows back, turn the original server off first, start the replacement and use step 1."
	} else {
		w.startWarn.Text += "Before you turn it on, disconnect its network. Then choose its own Windows in the boot menu, not “Moved server (copy)”, and connect the network again."
	}
	if never {
		w.startWarn.Text = "The replacement has not restarted since the cutover. Do not restart it before the roll back is finished: it could start as the moved server, with the same name and address as the original."
	}
	if onHost {
		w.startWarn.Text = "Keep the new VM turned off: it starts as the moved server, with the same name and address as the original."
	}
	needTick := old && cut && !(st.Version != "" && lmNewAgent(st.Version))
	w.oldBox.Base().Hidden = !needTick
	w.isoBox.Base().Hidden = w.st == nil || moved || settled
	w.askBox.Hidden = never && settled
	w.writesBox.Hidden, w.writeHelp.Base().Hidden, w.never.Base().Hidden = never, never, !never
	w.isolated.Disabled = busy || moved
	w.writes.Disabled = busy
	w.old.Disabled = busy
	w.power.Hidden = !canPower
	w.leave.Hidden = !moved || !cut
	w.rollb.Hidden = !old || !(cut || retell)
	if w.askDlg != nil && w.askedBy.Hidden {
		w.askDlg.Close()
		w.askDlg = nil
	}
	w.power.Disabled = !canAct || !canPower || !isolated || w.sent == "power"
	w.powerOffline.Hidden = !w.offline || !off
	w.powerOffline.Disabled = !canAct || !off || !isolated || w.sent == "power"
	w.bmcLink.Hidden = !(off && st.PowerReady) && w.cert == ""
	w.leave.Disabled = !canAct || !moved || !cut || w.sent == "leave"
	w.leave.Tooltip = w.leaveWhy(busy, reviewed)
	w.rollb.Disabled = !canAct || !old || !(cut || retell) || !isolated || (needTick && !w.old.Checked) || w.sent == "rollback"
	w.check.Disabled = busy || w.asked
	// Rule 445: the first answer that is still missing is marked and named.
	need := ""
	w.writesBox.On, w.isoBox.On, w.oldBox.On = false, false, false
	if verified && !live.runs && !busy && !st.Restoring && w.sent == "" && (old && (cut || retell) || canPower || moved && cut) {
		switch {
		case !reviewed:
			w.writesBox.On, need = true, "Next: choose an answer under Changes since cutover."
		case !moved && !isolated:
			w.isoBox.On, need = true, "Next: check the replacement at the console and tick the box above."
		case needTick && !w.old.Checked:
			w.oldBox.On, need = true, "Next: tick that the original server is the one that answers."
		}
	}
	w.rollb.Tooltip, w.power.Tooltip = need, need
	issue := w.err
	if issue == "" {
		issue = w.stepErr
	}
	if issue == "" && st.OtherMove {
		issue = "The replacement belongs to another move. Check the job and both servers."
	}
	if issue == "" && !off {
		issue = st.Error
	}
	w.status.Tone = ui.ToneMuted
	switch {
	case busy || w.asked:
		w.status.Text = "Checking the server and job…"
	case issue != "":
		w.status.Text = issue
	case w.cleared && !(reviewed && isolated):
		w.status.Text = "The server’s state changed, so answer the questions above again."
	case live.runs && live.stop != nil && live.stop.Go:
		w.status.Text = "Next: choose Stop the cutover above."
	case live.runs:
		w.status.Text = "The cutover on the target still runs."
	case w.held:
		w.status.Text = "The last check got no answer. It is asked again every 15 seconds."
	case need != "":
		w.status.Text = need
	case st.Note != "":
		w.status.Text = st.Note
	case paused && st.JobMessage != "":
		w.status.Text = st.JobMessage
	case !w.at.IsZero():
		w.status.Text = "Last checked " + FmtWhen(w.at.Format(time.RFC3339), w.r.Now(), true) + ". Checks again every 15 seconds."
	default:
		w.status.Text = ""
	}
	w.r.relayout()
}

// FmFinish is finish-move's finish record.
type FmFinish struct {
	Result    string `json:"result"`
	Running   bool   `json:"running"`
	StartedAt string `json:"startedAt"`
	AfterDays int    `json:"afterDays"`
	Waiting   string `json:"waiting"`
	Rows      []struct {
		Name     string `json:"name"`
		Result   string `json:"result"`
		Evidence string `json:"evidence"`
	} `json:"rows"`
}

// fmWin is the Finish the move drawer.
type fmWin struct {
	r          *Replicate
	agent, job string
	st         *LmState
	runsCopy   bool
	f          *FmFinish
	at         time.Time
	busy       bool
	err        string
	closed     bool
	timer      *time.Timer
	warn       *ui.Label
	tick       *ui.Checkbox
	after      *ui.Select
	afterHelp  ui.Widget
	afterField ui.Widget
	tickBox    *ui.Box
	rows       *ui.Box
	status     *ui.Label
	check, goB *ui.Button
}

const fmWarnText = "This removes the way back. On the moved server (the target) it deletes the target's own old Windows in C:\\Before move, the swap's recovery files in C:\\SIMMSwap and its boot entry, and the empty C:\\Moved server folder, then closes the job. Switch replacement back and Roll back the move no longer work afterwards."

// openFinish is fmOpen.
func (r *Replicate) openFinish(agent, job string) *fmWin {
	_, j, ok := r.job(agent, job)
	if !ok || r.ctx == nil {
		return nil
	}
	w := &fmWin{r: r, agent: agent, job: job}
	w.warn = rdyText(fmWarnText, ui.ToneBad).(*ui.Label)
	warning := warnBox(w.warn)
	w.tick = nwCheck("I checked the moved server and understand that the way back is removed.", false, func(bool) { w.draw() })
	w.tickBox = spaceOver(8, 0, w.tick)
	w.after = pageSelect([]ui.Option{{Value: "0", Text: "Off"}, {Value: "7", Text: "7 days after the cutover"}, {Value: "14", Text: "14 days after the cutover"}, {Value: "30", Text: "30 days after the cutover"}}, "0")
	w.after.OnChange = func(string) { w.call("after") }
	w.afterField = formField("Finish the move by itself", w.after)
	w.afterHelp = formHelp("When on, the moved server finishes the move by itself once the time has passed and its after-move checks pass. It never runs again by itself after a finish that left something to look at.")
	w.rows = ui.VBox(0)
	w.status = formHelp("")
	w.check = ui.CheckNowButton(func() { w.call("state") })
	w.goB = ui.PrimaryButton("Finish the move", func() {
		if w.st != nil && w.st.Answering && w.st.Moved && w.runsCopy {
			w.call("permanent")
			return
		}
		w.call("finish")
	})
	d := ui.NewDrawer("Finish the move of "+j.Spec.Name, ui.VBox(8, spaceOver(8.4, 0, warning), w.tickBox, spaceOver(5.6, 0, w.afterField), w.afterHelp, w.rows, w.status), w.check, w.goB).Center(520).EndButtons()
	d.Fields = ui.RowFields
	d.OnClose = func() {
		w.closed = true
		if w.timer != nil {
			w.timer.Stop()
		}
	}
	d.Open(r.ctx)
	w.draw()
	w.call("state")
	return w
}

func (w *fmWin) call(action string) {
	if w.busy || w.closed {
		return
	}
	days, _ := strconv.Atoi(w.after.Value)
	body := map[string]any{"agent": w.agent, "job": w.job, "action": action, "confirmed": w.tick.Checked, "days": days}
	if w.timer != nil {
		w.timer.Stop()
	}
	w.busy, w.err = true, ""
	w.draw()
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
		defer c()
		var out struct {
			State *struct {
				LmState
				RunsFromCopy bool `json:"runsFromCopy"`
			} `json:"state"`
			Finish   *FmFinish `json:"finish"`
			TargetID string    `json:"targetId"`
		}
		err := w.r.api.Post(ctx, "/api/repl/finish-move", body, &out)
		w.r.onUI(func() {
			if w.closed {
				return
			}
			w.busy = false
			if err != nil {
				w.err = err.Error()
			}
			if out.State != nil {
				st := out.State.LmState
				w.st, w.runsCopy, w.f, w.at = &st, out.State.RunsFromCopy, out.Finish, w.r.Now()
			}
			if action == "permanent" && err == nil && out.TargetID != "" {
				// Rule 346: Make it permanent goes on in Failover & prep,
				// on the moved server's own target page.
				w.closed = true
				w.r.openFailoverOn(out.TargetID)
				return
			}
			if action != "state" && err == nil {
				go w.r.load()
			}
			w.draw()
			w.timer = time.AfterFunc(15*time.Second, func() { w.r.onUI(func() { w.call("state") }) })
		})
	}()
}

func (w *fmWin) draw() {
	st := w.st
	if st == nil {
		st = &LmState{}
	}
	f := w.f
	if f == nil {
		f = &FmFinish{}
	}
	ready := st.Answering && st.Moved && st.JobState == "cut-over"
	done := f.Result == "pass" && !f.Running
	copy := st.Answering && st.Moved && w.runsCopy
	w.status.Tone = ui.ToneMuted
	if copy {
		w.warn.Text = "This moved server runs from a virtual disk copy, so there is no files swap to finish. Make it permanent copies its Windows onto this computer’s own disk, then removes the virtual disk and its boot entry, which removes the way back. It opens on the moved server’s target page, and sets up its Target Service first when it has none."
		w.tickBox.Hidden, w.afterField.Base().Hidden, w.afterHelp.Base().Hidden = true, true, true
		w.goB.Text = "Make it permanent…"
		w.goB.Disabled = w.busy || !ready
		w.check.Disabled = w.busy
		issue := w.err
		if issue == "" {
			issue = st.Error
		}
		switch {
		case w.busy:
			w.status.Text = "Setting up the moved server’s Target Service… this can take a few minutes."
		case issue != "":
			w.status.Text = issue
		case !w.at.IsZero():
			w.status.Text = "Last checked " + FmtWhen(w.at.Format(time.RFC3339), w.r.Now(), true) + "."
		default:
			w.status.Text = ""
		}
		w.r.relayout()
		return
	}
	w.warn.Text = fmWarnText
	w.tickBox.Hidden, w.afterField.Base().Hidden, w.afterHelp.Base().Hidden = false, false, false
	w.goB.Text = "Finish the move"
	w.rows.Children = nil
	if f.Running {
		w.rows.Children = append(w.rows.Children, rpcoRowSize("Finish the move", "Running since "+FmtWhen(f.StartedAt, w.r.Now(), true), "auto", 14, 10.5))
	}
	for _, row := range f.Rows {
		word, tone := "Fail", "stop"
		switch row.Result {
		case "pass":
			word, tone = "Pass", "ok"
		case "review":
			word, tone = "Review", "check"
		}
		w.rows.Children = append(w.rows.Children, rpcoRowSize(row.Name, word+" · "+row.Evidence, tone, 14, 10.5))
	}
	switch f.AfterDays {
	case 0, 7, 14, 30:
		w.after.Value = itoa(f.AfterDays)
	default:
		w.after.Value = "0"
	}
	w.after.Disabled = w.busy || !ready || done
	w.tick.Disabled = w.busy || !ready || done || f.Running
	w.goB.Disabled = w.busy || !ready || done || f.Running || !w.tick.Checked
	w.check.Disabled = w.busy
	issue := w.err
	if issue == "" {
		issue = st.Error
	}
	// Rule 672: no answer is said in plain words, never as the request's error.
	silent := w.st != nil && !st.Answering && (st.Error == "" || fmSilent.MatchString(st.Error))
	w.status.Tooltip = ""
	if silent {
		w.status.Tooltip = st.Error
		if w.err == "" {
			issue = ""
		}
	}
	if issue == "" && silent {
		issue = "Nothing answers at the moved server's address. Check the target at its console, then Check now."
	}
	if issue == "" && st.Answering && !st.Moved {
		issue = "The computer answering is not the moved server, so there is nothing to finish there."
	}
	switch {
	case w.busy:
		w.status.Text = "Checking the moved server…"
	case issue != "":
		w.status.Text = issue
	default:
		t := f.Waiting
		if done {
			t = "The move is finished."
		}
		if !w.at.IsZero() {
			if t != "" {
				t += " "
			}
			t += "Last checked " + FmtWhen(w.at.Format(time.RFC3339), w.r.Now(), true) + "."
		}
		w.status.Text = t
	}
	w.r.relayout()
}

// OpenRollbackIn opens a live target move's Roll back from another screen
// of the same window (the Roll back tool's live rows), reading the
// replication state first when this screen has not.
func (r *Replicate) OpenRollbackIn(x *ui.Ctx, agent, job string) {
	if r.ctx == nil {
		r.ctx = x
	}
	if _, _, ok := r.job(agent, job); ok {
		r.openRollback(agent, job)
		return
	}
	go func() {
		r.load()
		r.onUI(func() { r.openRollback(agent, job) })
	}()
}

// lmAllRunning says every service the job stopped runs again on the old server.
func lmAllRunning(st *LmState) bool {
	for _, n := range st.Services {
		if !strings.EqualFold(st.ServiceStates[n], "running") {
			return false
		}
	}
	return true
}
