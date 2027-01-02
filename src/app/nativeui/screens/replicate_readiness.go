package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Cutover readiness (readiness.go, rule 260; rdyDraw, ahRender): the
// job's checks with one fix each, exceptions for advisory checks, what was
// checked ahead of the cutover and the expected downtime by step (rule
// 306). Every action posts /api/repl/readiness and shows the answer.

var rdyDecision = map[string]string{"ready": "Ready to cut over", "review": "Ready after review", "blocked": "Cutover blocked", "done": "Cut over"}

// rdyTone is RDY_STATUS's class for each status.
var rdyTone = map[string]string{"pass": "ok", "warn": "warn", "fail": "block", "unknown": "unknown", "stale": "warn", "na": "ok", "exception": "warn", "pending": "unknown"}

var rdyActions = map[string]string{"ahead": "Check before cutover", "secsweep": "Run it now", "refreshpass": "Run a refresh pass now", "journalon": "Turn on the change journal", "journalgrow": "Make the change journal larger", "swapcheck": "Check again", "swapdrivers": "Download the drivers", "rolecheck": "Check again", "rolestops": "Add them to the stop list", "dcpartnerstart": "Start it", "dcsysvolon": "Turn it on", "dcsysvoloff": "Turn it off"}

var rdyActionSay = map[string]string{
	"ahead":          "Checking ahead of the cutover, one check at a time in the background. Each result shows here when it is done.",
	"secsweep":       "Comparing every item's permissions with the old server in the background. This can take a while; the result shows here.",
	"refreshpass":    "Starting a refresh pass to record a journal checkpoint. The result shows here when the pass is done.",
	"swapdrivers":    "Downloading the drivers, then checking this computer again. This can take several minutes; the result shows here.",
	"rolecheck":      "Reading the old server's roles again. The result shows here in a minute.",
	"rolestops":      "Adding the services to the stop list.",
	"dcpartnerstart": "Starting SYSVOL replication on the other domain controllers, then reading the roles again.",
	"dcsysvolon":     "Turning on Make SYSVOL authoritative on the moved server.",
	"dcsysvoloff":    "Turning off Make SYSVOL authoritative on the moved server.",
}

// nwCheckColors are .nw-check's ok, warn, block and unknown colors.
var nwCheckColors = map[string][2]ui.Color{
	"ok":      {ui.Hex("#e9f6ee"), ui.Hex("#1d6b43")},
	"warn":    {ui.Hex("#fff4e2"), ui.Hex("#8a5610")},
	"block":   {ui.Hex("#fdecec"), ui.Hex("#8f2f2f")},
	"unknown": {ui.Hex("#f1f4f8"), ui.Hex("#334156")},
}

// checkTint is a check's fill or ink in t's look. An unknown check has dark
// colors of its own, which no dark twin replaces (.nw-check.unknown).
func checkTint(t ui.Theme, c ui.Color, kind ui.TwinKind) ui.Color {
	if t.IsDark() {
		switch c {
		case nwCheckColors["unknown"][0]:
			return ui.Hex("#1b293b")
		case nwCheckColors["unknown"][1]:
			return ui.Hex("#c7d5e7")
		}
	}
	return t.Themed(c, kind)
}

// rdyRow is one .nw-check row: its status word, text, more and buttons.
func rdyRow(tone, word, text, more string, buttons ...ui.Widget) ui.Widget {
	col := nwCheckColors[tone]
	if col[0].A == 0 {
		col = nwCheckColors["unknown"]
	}
	ink := func(x *ui.Ctx) ui.Color { return checkTint(x.Theme, col[1], ui.TwinText) }
	w := &ui.Label{Text: word, Size: 12.5, Weight: ui.WeightBold, ColorFn: ink}
	t := &ui.Label{Text: text, Size: 12.5, Wrap: true, ColorFn: ink}
	// flex-wrap, the text flex: 1 1 320px; more takes its own line, so the
	// buttons after it stand under the text.
	t.Grow, t.MinW = 1, 320
	line := func(kids ...ui.Widget) *ui.Box {
		l := ui.HBox(7, kids...)
		l.Align, l.Wrap, l.RowGap = ui.AlignCenter, true, 4.2
		return l
	}
	row := line(w, t)
	b := ui.VBox(4.2, row)
	if more != "" {
		b.Children = append(b.Children, formHelp(more))
		if len(buttons) > 0 {
			b.Children = append(b.Children, line(buttons...))
		}
	} else {
		row.Children = append(row.Children, buttons...)
	}
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		s := ui.Style{Background: checkTint(x.Theme, col[0], ui.TwinFill), Radius: 7, Padding: ui.Insets{Top: 4.2, Right: 6.3, Bottom: 4.2, Left: 6.3}}
		if tone == "unknown" {
			s.Border, s.BorderW, s.Dashed = ink(x), 1, true
		}
		return s
	}
	return b
}

// rdyFor is rdyFor.
func (r *Replicate) rdyFor(agent, id string) *RdyResult {
	if r.state == nil {
		return nil
	}
	if res, ok := r.state.Readiness[agent+"/"+id]; ok {
		return &res
	}
	return nil
}

// rdyPost is rdyPost: the answer's readiness replaces the job's.
func (r *Replicate) rdyPost(body map[string]any, done func(error)) {
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var out struct {
			Readiness *RdyResult `json:"readiness"`
		}
		err := r.api.Post(ctx, "/api/repl/readiness", body, &out)
		r.onUI(func() {
			if err == nil && out.Readiness != nil && r.state != nil {
				if r.state.Readiness == nil {
					r.state.Readiness = map[string]RdyResult{}
				}
				r.state.Readiness[body["agent"].(string)+"/"+body["id"].(string)] = *out.Readiness
				r.refresh()
			}
			if done != nil {
				done(err)
			}
			r.relayout()
		})
	}()
}

// rdyAct makes the button of one action. item is the id of the check, the
// prepared item or the flag it belongs to.
type rdyAct func(action, item string) *ui.Button

func (r *Replicate) rdyActor(agent, id string, say func(string, bool), redraw func()) rdyAct {
	held := r.rdyHeldWhy(agent, id)
	return func(action, item string) *ui.Button {
		var b *ui.Button
		b = ui.SecondaryButton(rdyActions[action], "", func() {
			if action == "journalon" {
				r.journalOn(b, agent, id, strings.TrimPrefix(item, "journal-"), say, redraw)
				return
			}
			if action == "journalgrow" {
				if _, j, ok := r.job(agent, id); ok {
					d := growDrive(item)
					growJournal(r.ctx, agent, id, d, growSize(j.Status.JobStatus, d), r.rdyPost, say, func() { r.refresh(); redraw() })
				}
				return
			}
			b.Disabled = true
			m := rdyActionSay[action]
			if m == "" {
				m = "Checking the Windows swap again. The result shows here in a minute."
			}
			say(m, false)
			r.rdyPost(map[string]any{"agent": agent, "id": id, "action": action}, func(err error) {
				b.Disabled = false
				if err != nil {
					say(err.Error(), true)
				}
				redraw()
			})
		})
		if held != "" && (action == "ahead" || action == "secsweep" || action == "refreshpass") {
			b.Disabled, b.Tooltip = true, held
		}
		return b
	}
}

// rdyHeldWhy is rdyHeldWhy: nothing is copied or checked ahead of a cutover
// that runs, or that stopped and was neither continued nor rolled back, so
// those buttons say that instead (rule 671).
func (r *Replicate) rdyHeldWhy(agent, id string) string {
	_, j, ok := r.job(agent, id)
	if !ok {
		return ""
	}
	cv := r.lcRowView(agent, j)
	switch {
	case cv == nil || cv.Done:
		return ""
	case cv.Running:
		return "The cutover is running."
	}
	return "The cutover of " + j.Spec.Name + " stopped. Continue it or roll it back first."
}

// journalOn is rdyJournalOn (rule 402): a drive's change journal is turned on
// by this press only.
func (r *Replicate) journalOn(b *ui.Button, agent, id, drive string, say func(string, bool), redraw func()) {
	d := drive + ":"
	r.askCfm("Turn on the change journal of "+d+"?", []string{
		"Windows on the old server then lists which files change on " + d + ", in up to 64 MB of its space. Nothing restarts and no file changes. Backup and search programs use the same list.",
		"The next copy of " + d + " compares every file once more, while the old server works. After that the copies and the cutover read only what changed.",
		"The app also needs it to copy or name what changes in the last moments before the old server shuts down.",
	}, "Turn it on", false, func() {
		b.Disabled = true
		say("Turning on the change journal of "+d+".", false)
		r.rdyPost(map[string]any{"agent": agent, "id": id, "action": "journalon", "drive": drive}, func(err error) {
			b.Disabled = false
			if err != nil {
				say(err.Error(), true)
			} else {
				say("The change journal of "+d+" is on. The next copy compares every file once and records its position.", false)
			}
			redraw()
		})
	})
}

// readinessCard is #rpcoReadiness: rdyDraw with its actions, Open
// verification… and Write closeout reports. say shows what happened.
func (r *Replicate) readinessCard(agent, id string, done bool, say func(string, bool), redraw func()) ui.Widget {
	res := r.rdyFor(agent, id)
	outer, box, checks := ui.VBox(8), ui.VBox(0), ui.VBox(3.5)
	when := func(t string) string { return FmtWhen(t, r.Now(), false) }
	if res == nil {
		box.Children = append(box.Children, formHelp("Readiness shows here once the source agent answers."))
	} else {
		head := rdyDecision[res.Decision]
		if head == "" {
			head = res.Decision
		}
		if res.Copy.Text != "" {
			head += ". Copy: " + res.Copy.Text
		}
		box.Children = append(box.Children, spaceOver(0, 5.6, bodyText(head, 12.5, ui.WeightBold, "#334156")))
		if res.Summary != "" {
			box.Children = append(box.Children, formHelp(res.Summary))
		}
		act := r.rdyActor(agent, id, say, redraw)
		for _, c := range res.Checks {
			c := c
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
			if c.Fix != "" && c.Status != "pass" && c.Status != "na" {
				more = append(more, "To fix: "+c.Fix)
			}
			var buttons []ui.Widget
			if c.Action != "" && c.Status != "pass" && c.Status != "na" && rdyActions[c.Action] != "" {
				buttons = append(buttons, act(c.Action, c.ID))
			}
			if !done && !c.Required && c.Status != "pending" {
				if c.Exception != nil {
					buttons = append(buttons, ui.SecondaryButton("Withdraw", "", func() { r.rdyWithdraw(agent, id, c, say, redraw) }))
				} else if c.Status == "warn" || c.Status == "unknown" || c.Status == "stale" || c.Status == "fail" {
					buttons = append(buttons, ui.SecondaryButton("Accept for now…", "", func() { r.rdyAccept(agent, id, c, say, redraw) }))
				}
			}
			checks.Children = append(checks.Children, rdyRow(rdyTone[c.Status], word, text, strings.Join(more, "; "), buttons...))
		}
		box.Children = append(box.Children, checks)
		if res.Approval != nil && rpTime(res.Approval.At) != "" {
			t := " on settings that have since changed."
			if res.Approval.Current {
				t = " on these settings."
			}
			box.Children = append(box.Children, formHelp("Last confirmed "+when(res.Approval.At)+t))
		}
		if res.Ahead != nil {
			box.Children = append(box.Children, spaceOver(8, 0, r.aheadBox(agent, id, res.Ahead, act, when, say)))
		}
	}
	var closeout *ui.Button
	closeout = ui.SecondaryButton("Write closeout reports", ui.IconFor("Write closeout reports"), func() {
		closeout.Disabled = true
		say("Writing the closeout reports...", false)
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
			defer c()
			var out struct {
				Record  string `json:"record"`
				Summary string `json:"summary"`
			}
			err := r.api.Post(ctx, "/api/repl/readiness", map[string]any{"agent": agent, "id": id, "action": "closeout"}, &out)
			r.onUI(func() {
				closeout.Disabled = false
				if err != nil {
					say(err.Error(), true)
					return
				}
				say("Closeout reports written: "+out.Record+" and "+out.Summary, false)
			})
		}()
	})
	closeout.Tooltip = "Write the technical migration record and a separate client summary from this job's history, approvals, exceptions and measured outage."
	open := ui.SecondaryButton("Open verification…", ui.IconFor("Open verification…"), func() { r.openVerification(agent, id, "tests") })
	card := ivCard("Cutover readiness", outer)
	rows := ui.VBox(0)
	q := &rpcoSum{r: r, agent: agent, job: id, box: rows, ready: true, post: done}
	q.edit = func() {
		if done {
			r.openPostChecklist(agent, id)
		} else {
			r.openCutoverSettings(agent, id, nil)
		}
	}
	q.again = func() { q.draw(r.cutEntry[agent+"|"+id]) }
	q.again()
	// The plan's lines stand between the checks and the buttons.
	outer.Children = []ui.Widget{box, rows, spaceOver(4, 0, ui.HBox(8, open, closeout))}
	return card
}

// aheadBox is ahRender: what was checked ahead and the expected downtime.
func (r *Replicate) aheadBox(agent, id string, ah *RdyAhead, act rdyAct, when func(string) string, say func(string, bool)) ui.Widget {
	state := map[string][2]string{"valid": {"ok", "Valid"}, "stale": {"warn", "Out of date"}, "missing": {"unknown", "Not yet"}, "failed": {"block", "Fail"}, "running": {"unknown", "Checking"}, "na": {"ok", "Not needed"}}
	go1 := act("ahead", "")
	if ah.Running {
		go1.Text, go1.Disabled = "Checking…", true
	}
	if r.rdyHeldWhy(agent, id) == "" {
		go1.Tooltip = "Runs now, one at a time in the background, every check older than an hour: Windows swap, server roles, journal checkpoints and the permissions sweep (when older than 12 hours). It never runs during a cutover."
	}
	head := ui.HBox(10, grow(ui.Text("Checked ahead of the cutover", 13, ui.WeightBold, ui.ToneText)), go1)
	head.Align = ui.AlignCenter
	b := ui.VBox(7, head)
	for _, it := range ah.Items {
		s := state[it.State]
		if s[0] == "" {
			s = [2]string{"unknown", it.State}
		}
		more := ""
		if rpTime(it.At) != "" {
			more = "Checked " + when(it.At)
		}
		var buttons []ui.Widget
		if it.Action != "" && rdyActions[it.Action] != "" {
			fx := act(it.Action, it.ID)
			if it.Label != "" {
				fx.Text = it.Label
			}
			buttons = append(buttons, fx)
		}
		b.Children = append(b.Children, rdyRow(s[0], s[1], it.Title+": "+it.Detail, more, buttons...))
	}
	if rpTime(ah.Pressed) != "" {
		b.Children = append(b.Children, formHelp("Check before cutover last pressed "+when(ah.Pressed)+"."))
	}
	b.Children = append(b.Children, r.downtimeParts(agent, id, ah, act, say, false)...)
	return b
}

// downtimeParts is ahDowntimeBox: the expected downtime by step and its
// flags. The Cut over window shows it in the estimate's place (ahCutShow).
func (r *Replicate) downtimeParts(agent, id string, ah *RdyAhead, act rdyAct, say func(string, bool), cut bool) []ui.Widget {
	b := ui.VBox(7)
	if dt := ah.Downtime; dt != nil {
		about := "About "
		if dt.Unknown {
			about = "At least "
		}
		conf := map[string]string{"high": "High confidence", "medium": "Medium confidence"}[dt.Confidence]
		if conf == "" {
			conf = "Low confidence"
		}
		dh := ui.HBox(10, grow(ui.Text("Expected downtime", 13, ui.WeightBold, ui.ToneText)), ui.Text(about+MhDur(dt.Total), 15, ui.WeightBold, ui.ToneText), newBadge(conf, map[string]string{"high": "good", "low": "warning", "medium": "neutral", "baseline": "neutral", "": "neutral"}[dt.Confidence]))
		dh.Align = ui.AlignCenter
		b.Children = append(b.Children, dh)
		if dt.Max > dt.Total {
			b.Children = append(b.Children, formHelp(MhDur(dt.Min)+" to "+MhDur(dt.Max)))
		}
		bar := &ahBar{total: dt.Total}
		for _, s := range dt.Steps {
			bar.segs = append(bar.segs, [2]float64{s.Seconds, map[bool]float64{true: 1, false: 0}[s.Long]})
		}
		b.Children = append(b.Children, bar)
		src := map[string]string{"measured": "measured", "rehearsal": "from the rehearsal", "estimate": "estimated from the last passes", "default": "typical time"}
		for i, s := range dt.Steps {
			t := MhDur(s.Seconds)
			if s.Unknown {
				t = "Not enough data yet"
			}
			tm := ui.Text(t, 12, ui.WeightSemibold, ui.ToneText)
			if s.Long {
				tm.Tone = ui.ToneWarn
			}
			row := ui.HBox(9, &ahDot{i: i}, grow(ui.Text(s.Label, 12, ui.WeightNormal, ui.ToneText)), tm)
			row.Align = ui.AlignCenter
			b.Children = append(b.Children, row)
			so := src[s.Source]
			if so == "" {
				so = s.Source
			}
			if s.Basis != "" {
				so += ": " + s.Basis
			}
			// The Cut over window explains only the long steps.
			if so != "" && (!cut || s.Long) {
				ind := ui.HBox(0, formHelp(so))
				ind.StyleFn = func(*ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Left: 19}} }
				b.Children = append(b.Children, ind)
			}
		}
		if len(dt.Flags) == 0 {
			b.Children = append(b.Children, formHelp("Nothing found that would make the downtime long."))
		}
		for _, f := range dt.Flags {
			tone, word := "unknown", "Note"
			switch f.Severity {
			case "block":
				tone, word = "block", "Stops the restart"
			case "long":
				tone, word = "warn", "Long"
				if f.AddsSec > 0 {
					word = "Adds about " + MhDur(f.AddsSec)
				}
			}
			var buttons []ui.Widget
			if f.Action == "bmc" {
				addr := formInput("iDRAC or iLO address, such as 192.0.2.10", 0)
				addr.Label = "Controller address of the old server"
				lbl := f.Label
				if lbl == "" {
					lbl = "Record its controller"
				}
				var rec *ui.Button
				rec = ui.SecondaryButton(lbl, "", func() {
					a := strings.TrimSpace(addr.Value)
					if a == "" {
						say("Type the controller's address first.", true)
						return
					}
					rec.Disabled = true
					say("Recording the controller.", false)
					r.rdyPost(map[string]any{"agent": agent, "id": id, "action": "bmc", "address": a}, func(err error) {
						rec.Disabled = false
						if err != nil {
							say(err.Error(), true)
							return
						}
						say("Recorded. Force power off can use it if the old server does not shut down; its account is asked for then.", false)
					})
				})
				row := ui.HBox(6, grow(addr), rec)
				row.Align = ui.AlignCenter
				chk := rdyRow(tone, word, f.Text, "").(*ui.Box)
				chk.Children = append(chk.Children, row)
				b.Children = append(b.Children, chk)
				continue
			}
			if f.Action != "" && rdyActions[f.Action] != "" {
				fx := act(f.Action, f.ID)
				if f.Label != "" {
					fx.Text = f.Label
				}
				if f.Action == "journalgrow" {
					if _, j, ok := r.job(agent, id); ok {
						growFace(fx, agent, id, growDrive(f.ID), j.Status.JobStatus)
					}
				}
				buttons = append(buttons, fx)
			}
			b.Children = append(b.Children, rdyRow(tone, word, f.Text, "", buttons...))
		}
	}
	return b.Children
}

var ahColors = []ui.Color{ui.Hex("#7b8aa0"), ui.Hex("#2563eb"), ui.Hex("#0f7f74"), ui.Hex("#b4690e"), ui.Hex("#6d4bd1"), ui.Hex("#1d8a52")}

// ahBar is .ah-bar: the expected downtime by step.
type ahBar struct {
	ui.Node
	segs  [][2]float64
	total float64
}

func (a *ahBar) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 14} }
func (a *ahBar) Layout(x *ui.Ctx, r ui.Rect)              { a.Bounds = r }
func (a *ahBar) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (a *ahBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := a.Bounds
	c.PushClip(r)
	c.FillRoundRect(r, 7, x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill))
	px := r.X
	for i, s := range a.segs {
		if s[0] <= 0 || a.total <= 0 {
			continue
		}
		w := r.W * s[0] / a.total
		if w < 3 {
			w = 3
		}
		c.FillRect(ui.Rect{X: px, Y: r.Y, W: w - 1, H: r.H}, ahColors[i%6])
		px += w
	}
	c.PopClip()
}

// ahDot is .ah-dot: a step's color.
type ahDot struct {
	ui.Node
	i int
}

func (d *ahDot) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: 10, H: 10} }
func (d *ahDot) Layout(x *ui.Ctx, r ui.Rect)              { d.Bounds = r }
func (d *ahDot) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (d *ahDot) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(d.Bounds, 3, ahColors[d.i%6])
}

// rdyWithdraw asks, then withdraws an exception.
func (r *Replicate) rdyWithdraw(agent, id string, c RdyCheck, say func(string, bool), redraw func()) {
	cfmAsk(r.ctx, "Withdraw the exception", []string{"The " + strings.ToLower(c.Title) + " check needs review again before cutover."}, "Withdraw", func() {
		r.rdyPost(map[string]any{"agent": agent, "id": id, "action": "unexcept", "check": c.ID}, func(err error) {
			if err != nil {
				say(err.Error(), true)
			}
			redraw()
		})
	})
}

// rdyAccept is #rdyExForm: accept an advisory check for a while.
func (r *Replicate) rdyAccept(agent, id string, c RdyCheck, say func(string, bool), redraw func()) {
	owner := formInput("", 0)
	reason := &ui.TextArea{}
	reason.Rows = 3
	days := pageSelect([]ui.Option{{Value: "1", Text: "1 day"}, {Value: "3", Text: "3 days"}, {Value: "7", Text: "7 days"}}, "1")
	status := ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	status.Wrap = true
	var d *ui.Drawer
	var closeFn func()
	var save *ui.Button
	save = ui.PrimaryButton("Accept the check", func() {
		o, why := strings.TrimSpace(owner.Value), strings.TrimSpace(reason.Value)
		if o == "" {
			status.Text, status.Tone = "Enter who accepts the check.", ui.ToneBad
			r.relayout()
			return
		}
		if len([]rune(why)) < 8 {
			status.Text, status.Tone = "Say why it is safe to go ahead (at least 8 characters).", ui.ToneBad
			r.relayout()
			return
		}
		save.Disabled = true
		status.Text, status.Tone = "Saving.", ui.ToneMuted
		n := map[string]int{"1": 1, "3": 3, "7": 7}[days.Value]
		r.rdyPost(map[string]any{"agent": agent, "id": id, "action": "except", "check": c.ID, "owner": o, "reason": why, "days": n}, func(err error) {
			save.Disabled = false
			if err != nil {
				status.Text, status.Tone = err.Error(), ui.ToneBad
				return
			}
			closeFn()
			redraw()
		})
	})
	cancel := ui.SecondaryButton("Cancel", "", func() { closeFn() })
	body := ui.VBox(12, formHelp(c.Detail), wideField("Who accepts it", owner), wideField("Why it is safe to go ahead", reason), wideField("Accepted for", days),
		formHelp("The exception ends sooner if the job's target, drives, services or network change. Required checks cannot be accepted."))
	d = ui.NewDrawer("Accept \""+c.Title+"\"", body, save, cancel).Center(520)
	d.Fields = ui.RowFields
	d.SetFootLead(grow(status), nil)
	closeFn = d.Open(r.ctx)
}
