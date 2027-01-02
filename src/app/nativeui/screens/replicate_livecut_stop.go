package screens

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// What a live cutover says beside its steps: a target that went silent
// (rule 446), how long the old server's services are down (rule 437) and
// Stop the cutover (rule 447).

// rpClock is fmtClock: a time without its day.
func rpClock(t string, now time.Time) string { return acClock(t, now) }

// lcAwayAfter is how long a target may be silent before its cutover counts
// as unknown: the restart at the end takes a while.
const lcAwayAfter = 2 * time.Minute

// lcLost is what is known of a cutover whose target went silent while it ran.
type lcLost struct{ ID, Name, At, Say string }

// lcAway is lcAway; nil while all is well.
func (r *Replicate) lcAway(agent string, cv *LcView) *lcLost {
	if cv == nil || !cv.Running || agent == "" || r.state == nil {
		return nil
	}
	a, j, ok := r.job(agent, cv.Job)
	if !ok {
		return nil
	}
	t := rpTargetForJob(r.state, j)
	if t == nil || t.IsLocal || t.Live.Reachable {
		return nil
	}
	heard, ok := lcParse(rpTime(t.Live.LastContact))
	if !ok || r.Now().Sub(heard) < lcAwayAfter {
		return nil
	}
	old := a.Name
	if old == "" {
		old = a.Address
	}
	if old == "" {
		old = "the old server"
	}
	tg := targetName(*t)
	say := "A server answers at " + old + ", but its agent is too old to say whether it is the moved one. Update its agent, then check again."
	switch {
	case !a.Live.Reachable:
		say = "Nothing answers at " + old + " either. The moved server can still be starting. If this stays so, look at the console of " + tg + "."
	case len(a.Live.MovedFor) > 0:
		say = "A server that was moved by another job answers at " + old + ". Check that address."
	case a.Live.TellsMoved:
		say = "The old server " + old + " answers, not the moved one, so the move is not finished. Look at the console of " + tg + " to see where it stopped."
	}
	return &lcLost{ID: t.ID, Name: tg, At: t.Live.LastContact, Say: say}
}

func (r *Replicate) lostText(l *lcLost) string {
	return l.Name + " has not answered since " + rpClock(l.At, r.Now()) + ". " + l.Say
}

// lcAwayBox is lcAwayBox: why this computer cannot tell, and Check now,
// which asks the target and the server at the old address again.
func (r *Replicate) lcAwayBox(agent, job string, l *lcLost) ui.Widget {
	k := agent + "|" + job
	b := ui.PrimaryButton("Check now", func() { r.lcAsk(k, agent, l.ID) })
	if r.lcAsking[k] {
		b.Text, b.Disabled = "Checking…", true
	}
	box := ui.VBox(4, ui.Text("This computer cannot tell whether the cutover is finished", 13, ui.WeightSemibold, ui.ToneText),
		formHelp(r.lostText(l)+" Once the moved server answers, this closes by itself."), ui.HBox(8, b))
	box.StyleFn = lcNowStyle("needs-you")
	return box
}

// lcNowStyle is .lc-now: a tinted box with a 3 px bar at its left, in the
// state's color.
func lcNowStyle(state string) func(*ui.Ctx) ui.Style {
	bar, bg := "#2563eb", "#f5f8fd"
	switch state {
	case "failed":
		bar, bg = "#c2413a", "#fff8f7"
	case "needs-you":
		bar, bg = "#a15c00", "#fffbf0"
	}
	return func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex(bg), ui.TwinFill), Border: x.Theme.Themed(ui.Hex(bar), ui.TwinText), BorderW: 3,
			BorderSides: ui.Sides(false, false, false, true), Radius: 4, Padding: ui.Insets{Top: 8, Right: 8, Bottom: 8, Left: 11}}
	}
}

func (r *Replicate) lcAsk(k, agent, target string) {
	if r.lcAsking[k] {
		return
	}
	if r.lcAsking == nil {
		r.lcAsking = map[string]bool{}
	}
	r.lcAsking[k] = true
	r.refresh()
	r.relayout()
	left := int32(2)
	ask := func(path, id string) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := r.api.Post(ctx, path, map[string]any{"action": "refresh", "id": id}, nil)
		last := atomic.AddInt32(&left, -1) == 0
		r.onUI(func() {
			if err != nil {
				r.note, r.isErr = err.Error(), true
			}
			if last {
				delete(r.lcAsking, k)
			}
			r.refresh()
			r.relayout()
		})
		if last {
			r.load()
		}
	}
	go ask("/api/repl/agent", agent)
	go ask("/api/repl/targets", target)
}

// lcDownNote is lcDownNote: how long the old server's services are down,
// over every run of the cutover and the waits between them.
func (r *Replicate) lcDownNote(cv *LcView, agent string, away, rolled bool) string {
	at, ok := lcParse(rpTime(cv.DownSince))
	if !ok || rolled {
		return ""
	}
	now := r.Now()
	since := rpClock(cv.DownSince, now)
	switch {
	case rpTime(cv.HeardAt) != "":
		// When it ended is not known here, so no length is claimed.
		return "The old server's services stopped at " + since + ". This computer did not hear when the moved server took over."
	case away:
		return "The old server's services stopped at " + since + "."
	case r.lcRestartOf(agent, cv) != "":
		return "The old server's services have been stopped since " + since + ". The move ends once the target restarts."
	case cv.Done:
		if end, ok := lcParse(rpTime(cv.Finished)); ok && end.After(at) {
			return "The old server's services were down for " + lcClock(end.Sub(at).Seconds()) + " up to the restart, from " + since + " on."
		}
		return ""
	case cv.Running:
		return "The old server's services have been down for " + lcClock(now.Sub(at).Seconds()) + ", since " + since + "."
	}
	// Once the job replicates again, its services run again.
	if _, j, ok := r.job(agent, cv.Job); ok && j.Status.State != "" && j.Status.State != "cut-over" && j.Status.State != "cutting-over" {
		return ""
	}
	// An old server that was turned on again may run them (rule 690).
	seen := rpTime(cv.StartedAgain)
	if seen == "" {
		seen = rpTime(cv.CameBack)
	}
	if on, ok := lcParse(seen); ok && on.After(at) {
		return "The old server's services were stopped at " + since + ". It was seen on again at " + rpClock(seen, now) + ", so they may run again."
	}
	return "The old server's services are still stopped, since " + since + ". The cutover waits for you."
}

// lcStopped is what came of a press on Stop the cutover.
type lcStopped struct {
	busy, ok bool
	err      string
}

func lcStopKey(agent string, cv *LcView) string {
	return agent + "|" + cv.Job + "|" + rpTime(cv.Started)
}

// lcStopView is lcStopPart: the button (Go), or why there is none, and the
// last answer.
type lcStopView struct {
	Go, Busy, Bad bool
	Target, Text  string
}

var lcTooLate = regexp.MustCompile("too late")

// lcStopPart is lcStopPart: nil when there is nothing to say. Only the
// target is asked, and it says that it won't restart once it answered so.
func (r *Replicate) lcStopPart(agent string, cv *LcView) *lcStopView {
	if agent == "" || cv == nil {
		return nil
	}
	s := r.lcStops[lcStopKey(agent, cv)]
	var t *RpTargetRow
	_, j, ok := r.job(agent, cv.Job)
	if ok && r.state != nil {
		t = rpTargetForJob(r.state, j)
	}
	who, id := "This computer", ""
	if t != nil {
		who, id = targetName(*t), t.ID
		if who == "" {
			who = "This computer"
		}
	}
	late := "Stop the cutover came too late: " + who + " was already restarting as the moved server. To undo the move, keep the old server off and choose Roll back the move."
	if cv.Done && s != nil && !s.ok {
		return &lcStopView{Bad: true, Text: late}
	}
	if !cv.Running {
		return nil
	}
	remote := t != nil && !t.IsLocal
	if remote && (t.Live.Info == nil || !contains(t.Live.Info.Capabilities, "stop-cutover")) {
		return nil
	}
	if s == nil {
		s = &lcStopped{}
	}
	if rpTime(cv.StopAsked) != "" || s.ok {
		return &lcStopView{Text: who + " confirmed: it does not restart as the moved server. The cutover ends after the part it works on now."}
	}
	for _, x := range cv.Steps {
		if x.ID == "restart" && x.State == "running" {
			if s.err != "" || s.busy {
				return &lcStopView{Bad: true, Text: late}
			}
			return &lcStopView{Text: who + " restarts as the moved server now, so the cutover cannot be stopped any more."}
		}
	}
	v := &lcStopView{Go: true, Target: id, Busy: s.busy, Bad: s.err != ""}
	switch {
	case lcTooLate.MatchString(s.err):
		v.Text = s.err
	case s.err != "":
		v.Text = "Not confirmed as stopped: " + s.err + " " + who + " may still restart as the moved server."
	case remote && !t.Live.Reachable:
		v.Text = who + " does not answer now. It may be restarting as the moved server."
	default:
		if who == "This computer" {
			who = "this computer"
		}
		what := " is set to start as the moved server"
		if lcRestarts(cv) {
			what = " restarts"
		}
		v.Text = "Ends it before " + who + what + ". You can continue or roll back afterwards."
	}
	return v
}

// lcStop is lcStop: it works at once, without the old server.
func (r *Replicate) lcStop(agent string, cv *LcView, target string) {
	k := lcStopKey(agent, cv)
	if s := r.lcStops[k]; s != nil && (s.busy || s.ok) {
		return
	}
	if r.lcStops == nil {
		r.lcStops = map[string]*lcStopped{}
	}
	r.lcStops[k] = &lcStopped{busy: true}
	r.refresh()
	r.relayout()
	job := cv.Job
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := r.api.Post(ctx, vsURL(target, ""), map[string]any{"action": "stop", "agent": agent, "job": job}, nil)
		r.onUI(func() {
			r.lcStops[k] = &lcStopped{ok: err == nil}
			if err != nil {
				r.lcStops[k].err = strings.TrimSpace(err.Error())
			}
			r.refresh()
			r.relayout()
		})
		r.load()
	}()
}

func (r *Replicate) lcStopButton(agent string, cv *LcView, v *lcStopView) *ui.Button {
	b := ui.NewButton("Stop the cutover", "", ui.BtnDanger, func() { r.lcStop(agent, cv, v.Target) })
	if v.Busy {
		b.Text, b.Disabled = "Stopping…", true
	}
	b.Tooltip = v.Text
	return b
}

// lcStopHead is lcStopHead: the button stands in the fixed head of the
// job's pane, beside its state, whatever is scrolled below.
func (r *Replicate) lcStopHead(agent, job string) []ui.Widget {
	cv := r.rpLiveCutoverFor(agent, job)
	if cv == nil || cv.Job != job || r.lcAway(agent, cv) != nil {
		return nil
	}
	v := r.lcStopPart(agent, cv)
	if v == nil || !v.Go {
		return nil
	}
	b := r.lcStopButton(agent, cv, v)
	b.Small = true
	return []ui.Widget{b}
}

func lcStopNote(v *lcStopView) ui.Widget {
	if v.Bad {
		return rdyText(v.Text, ui.ToneBad)
	}
	return formHelp(v.Text)
}

// lcRestarts is lcRestarts: without a restart step a person restarts the
// target later.
func lcRestarts(cv *LcView) bool {
	if cv != nil {
		for _, x := range cv.Steps {
			if x.ID == "restart" {
				return true
			}
		}
	}
	return false
}

// lcEnded is lcEnded: a reason ends as a sentence before the next one.
func lcEnded(t string) string {
	t = strings.TrimSpace(t)
	if t != "" && !strings.ContainsAny(t[len(t)-1:], ".!?:") {
		t += "."
	}
	return t
}
