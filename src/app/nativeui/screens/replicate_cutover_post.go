package screens

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Post-cutover checklist (rpcoOpen(false, true), #rpcoChecks): the
// Cutover settings drawer in its "after" form. It shows what the app
// checked on the moved server (POST /api/repl/aftercut, rule 207), the
// target's answers (shadow storage, schedules, DNS, local services) and a
// tick for each thing only a person can confirm; Save checklist keeps the
// ticks with the job.

// acCheck is one row of /api/repl/aftercut.
type acCheck struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Result   string `json:"result"`
	Evidence string `json:"evidence"`
	Fix      string `json:"fix"`
	Covers   string `json:"covers"`
	// List is everything the evidence names a part of (rule 740).
	List []string `json:"list"`
}

// acAnswer is acCache's entry: when it was read and what came back.
type acAnswer struct {
	At     time.Time
	Err    string
	Checks []acCheck
}

// acCache and acBusy are kept across openings, keyed by agent|job, as the
// page's are: a caller that asks while a read is on its way gets that
// read's answer too.
var (
	acMu    sync.Mutex
	acCache = map[string]*acAnswer{}
	acBusy  = map[string][]func(*acAnswer){}
)

func (c *rpcoCtx) acKey() string { return c.agent + "|" + c.id }

// acFetch is acFetch; cb runs on the UI thread.
func (c *rpcoCtx) acFetch(body map[string]any, cb func(*acAnswer)) {
	k := c.acKey()
	acMu.Lock()
	if w, on := acBusy[k]; on && body == nil {
		if cb != nil {
			acBusy[k] = append(w, cb)
		}
		acMu.Unlock()
		return
	}
	if cb != nil {
		acBusy[k] = append(acBusy[k], cb)
	} else if _, on := acBusy[k]; !on {
		acBusy[k] = nil
	}
	acMu.Unlock()
	req := map[string]any{"agent": c.agent, "job": c.id}
	for key, v := range body {
		req[key] = v
	}
	r := c.r
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		var out struct {
			Checks []acCheck `json:"checks"`
		}
		err := r.api.Post(ctx, "/api/repl/aftercut", req, &out)
		a := &acAnswer{At: time.Now()}
		if err != nil {
			a.Err = err.Error()
		} else {
			a.Checks = out.Checks
		}
		acMu.Lock()
		acCache[k] = a
		waiting := acBusy[k]
		delete(acBusy, k)
		acMu.Unlock()
		r.onUI(func() {
			for _, f := range waiting {
				f(a)
			}
		})
	}()
}

func acCached(k string) *acAnswer {
	acMu.Lock()
	defer acMu.Unlock()
	return acCache[k]
}

// acCovered is acCovered: the manual ticks a passing check stands for.
func acCovered(a *acAnswer) map[string]bool {
	out := map[string]bool{}
	if a == nil {
		return out
	}
	for _, x := range a.Checks {
		if x.Result == "pass" && x.Covers != "" {
			out[x.Covers] = true
		}
	}
	return out
}

// rpcoPost holds the checklist's parts on rpcoCtx.
type rpcoPost struct {
	card      *ui.Box
	results   *ui.Box
	auto      *ui.Box
	rows      *ui.Box
	manual    *ui.Box
	verify    *ui.Button
	ticks     map[string]*ui.Checkbox
	byApp     map[string]bool
	acToken   int
	acStart   time.Time
	renameU   *ui.TextField
	renamePw  *ui.TextField
	renameMsg *ui.Label
}

// cutSwitch is rpcoSwitch: the proof that a cutover of the job really
// switched to the new server (rule 295) and when, or "". The agent's cut-over
// flag alone never counts.
func (r *Replicate) cutSwitch(agent string, j RpJob) (key, at string) {
	id, st := j.Spec.ID, j.Status
	if cv := r.rpLiveCutoverFor(agent, id); cv != nil && cv.Job == id && (cv.Agent == "" || cv.Agent == agent) && lcDone(cv) && !cv.Running && cv.Error == "" {
		for _, s := range cv.Steps {
			if s.ID == "restart" && s.State == "done" && rpTime(cv.Finished) != "" {
				// Heard of afterwards (rule 446): new to this console from then on.
				if at := rpTime(cv.HeardAt); at != "" {
					return "lc|" + cv.Finished, at
				}
				return "lc|" + cv.Finished, cv.Finished
			}
		}
	}
	if st.State != "cut-over" {
		return "", ""
	}
	if st.StopReceipt != nil && rpTime(st.StopReceipt.Mark) != "" {
		if at = rpTime(st.CutoverDone); at == "" {
			at = st.StopReceipt.Mark
		}
		return "mv|" + st.StopReceipt.Mark, at
	}
	if iso := r.isoFor(agent, id); iso != nil && iso.StartupJob == id && iso.StartupState == "confirmed" {
		if at = rpTime(j.FailedOverAt); at == "" {
			at = rpTime(st.CutoverDone)
		}
		if at != "" {
			return "vm|" + iso.ID + "|" + at, at
		}
	}
	return "", ""
}

// seenKey is rpcoSeenKey: the page's own key, so both windows agree.
func seenKey(agent, job, sw string) string {
	k := []rune("rpco:" + agent + "|" + job + "|" + sw)
	if len(k) > 79 {
		k = k[len(k)-79:]
	}
	return string(k)
}

// checklistAfterSwitch is rpcoRefreshJob's automatic opening: the picked
// job's checklist opens by itself once per switch, within six hours of it,
// remembered across restarts (rule 379), and never over another window.
func (r *Replicate) checklistAfterSwitch(agent, job string) {
	_, j, ok := r.job(agent, job)
	if !ok || r.Places == nil || r.ctx == nil || r.ctx.UI == nil || len(r.ctx.UI.Overlays()) > 0 {
		return
	}
	sw, at := r.cutSwitch(agent, j)
	t, okAt := vsParse(at)
	if sw == "" || !okAt {
		return
	}
	if ago := r.Now().Sub(t); ago >= 6*time.Hour || ago <= -5*time.Minute {
		return
	}
	k := seenKey(agent, job, sw)
	if seen, known := r.Places.Seen(k); seen || !known {
		return
	}
	r.Places.SetSeen(k)
	r.openPostChecklist(agent, job)
}

// openPostChecklist is rpcoOpen(false, true): Post-cutover checklist….
func (r *Replicate) openPostChecklist(agent, id string) *rpcoCtx {
	if r.ctx == nil {
		return nil
	}
	c := &rpcoCtx{r: r, agent: agent, id: id, post: &rpcoPost{}, driveGB: map[string]*ui.TextField{}, driveSched: map[string]*ui.Checkbox{}}
	c.context()
	c.build()
	c.status.Text, c.status.Hidden = "Loading saved settings...", false
	c.save.Disabled = true
	c.get(func(err error, entry RpcoEntry) {
		if c.closed {
			return
		}
		c.status.Text, c.status.Hidden = "", true
		if err != nil {
			c.say(err.Error(), true)
			return
		}
		c.fill(entry)
	})
	return c
}

// postCard is #rpcoChecks: After startup, Verify again, DNS records and
// rollback, the results and the manual ticks.
func (c *rpcoCtx) postCard() *ui.Box {
	p := c.post
	p.verify = ui.SecondaryButton("Verify again", "", func() { c.inspect(true) })
	head := ui.HBox(8, ui.Text("After startup", 14, ui.WeightBold, ui.ToneText), ui.Spacer(), p.verify)
	head.Align = ui.AlignCenter
	adv := ui.SecondaryButton("DNS records and rollback", "", func() {
		if c.dirty {
			c.say("Save settings first to review the updated records.", true)
			return
		}
		c.r.openJobDNS(c.agent, c.id)
	})
	p.auto = ui.VBox(0)
	p.rows = ui.VBox(0)
	p.results = ui.VBox(0, p.auto, p.rows)
	p.manual = ui.VBox(8)
	p.ticks, p.byApp = map[string]*ui.Checkbox{}, map[string]bool{}
	p.card = rpcoCard(head, adv, p.results,
		formHelp("Confirm each item after testing the replacement. A responding computer alone does not confirm that the right server started."),
		p.manual)
	return p.card
}

// postChecked is the ticks as they stand: saved ones, then what is shown.
func (c *rpcoCtx) postChecked() map[string]bool {
	out := map[string]bool{}
	for k, v := range c.plan.Checked {
		out[k] = v
	}
	for k, cb := range c.post.ticks {
		out[k] = cb.Checked
	}
	return out
}

// drawPost is rpcoPost: the app's checks, the target's answers and the
// manual ticks.
func (c *rpcoCtx) drawPost(d VSSAnswer) {
	p := c.post
	checked := c.postChecked()
	p.rows.Children = nil
	p.manual.Children = nil
	p.ticks = map[string]*ui.Checkbox{}
	c.acDraw(acCached(c.acKey()))
	p.acToken++
	token := p.acToken
	p.acStart = time.Now()
	var loop func()
	loop = func() {
		c.acFetch(nil, func(a *acAnswer) {
			if c.closed || c.post.acToken != token {
				return
			}
			c.acDraw(a)
			failing := a.Err != ""
			for _, x := range a.Checks {
				if x.Result == "fail" || x.Result == "running" {
					failing = true
				}
			}
			if failing && time.Since(p.acStart) < 10*time.Minute {
				time.AfterFunc(20*time.Second, func() {
					c.r.onUI(func() {
						if !c.closed && c.post.acToken == token {
							loop()
						}
					})
				})
			}
		})
	}
	loop()
	row := func(title, label, tone string) {
		p.rows.Children = append(p.rows.Children, postRow(title, label, tone))
	}
	if d.Target != nil && d.Target.Computer != "" {
		row("Target management", "Responded - "+d.Target.Computer, "ok")
	} else {
		tone := "check"
		if d.Target != nil {
			tone = "ok"
		}
		row("Target management", "Verify manually", tone)
	}
	if c.target == "local" && d.Target != nil && d.Target.Computer != "" && d.Computer != "" && strings.EqualFold(d.Computer, d.Target.Computer) {
		audit := c.audit
		c.jobdns(map[string]any{"action": "localServices"}, func(x jv, err error) {
			if err != nil || c.closed || c.audit != audit {
				return
			}
			svc := x.o("services")
			for _, name := range jvKeys(svc) {
				on, _ := svc[name].(bool)
				label, tone := "Check service", "check"
				if on {
					label, tone = "Running", "ok"
				}
				row(name+" on "+d.Computer, label, tone)
			}
			c.r.relayout()
		})
	}
	if c.set.Enabled && c.audit != nil {
		idx := len(p.rows.Children)
		row("DNS resolution", "Checking", "auto")
		c.jobdns(map[string]any{"action": "verify"}, func(x jv, err error) {
			if c.closed || idx >= len(p.rows.Children) {
				return
			}
			label, tone := "Review address", "check"
			switch {
			case err != nil:
				label = "Verify manually"
			case x.b("match"):
				label, tone = "Matches new IP", "ok"
			}
			p.rows.Children[idx] = postRow("DNS resolution", label, tone)
			c.r.relayout()
		})
	}
	var vols []VSSVolPlan
	if d.Plan != nil {
		vols = d.Plan.Volumes
	}
	if !c.linux && c.plan.Storage != "skip" {
		for _, v := range vols {
			if v.Source == nil {
				continue
			}
			t, k := v.Target, v.key()
			wanted := c.plan.Drives[k]
			limit := t != nil && t.DiffArea != nil && t.DiffArea.MaxBytes > 0 && !t.DiffArea.Unbounded
			schedule := t != nil && t.Schedule != nil && t.Schedule.Enabled
			if wanted.GB > 0 && limit {
				limit = math.Abs(float64(t.DiffArea.MaxBytes)-wanted.GB*1073741824) < 1048576
			}
			switch {
			case t == nil:
				row(k+": shadow storage", "Target unavailable", "check")
			case limit:
				row(k+": shadow storage", "Bounded - "+formatBytesShort(float64(t.DiffArea.MaxBytes)), "ok")
			default:
				row(k+": shadow storage", "Review limit", "check")
			}
			if wanted.Schedule || v.EnableSchedule || schedule {
				if schedule {
					row(k+": Previous Versions", "Scheduled", "ok")
				} else {
					row(k+": Previous Versions", "Review schedule", "check")
				}
			}
		}
	}
	type item struct{ key, text string }
	items := []item{
		{"network", "Replacement started and clients can connect"},
		{"services", "Required services are running"},
		{"backup", "Backup job targets this server and completed successfully"},
		{"apps", "Users can open applications and access their data"},
	}
	if iso := c.r.isoFor(c.agent, c.id); iso != nil && iso.StartupJob == c.id && iso.StartupState != "" {
		st := iso.StartupState
		label, tone := "Pending · see Client isolation", "check"
		switch st {
		case "confirmed":
			label, tone = "Confirmed automatically", "ok"
		case "manual":
			label = "Checked by operator"
		case "attention":
			label = "Review Client isolation"
		}
		row("Windows startup and network", label, tone)
		items = items[1:]
		items[len(items)-1].text = "Client isolation tests passed and users can open applications and access their data"
	}
	if !c.set.Enabled && c.plan.Network == "change" {
		items = append(items, item{"dns", "Clients resolve the server name to the intended IP"})
	}
	if !c.linux && c.plan.Storage != "skip" {
		items = append(items, item{"storage", "Shadow storage and schedules reviewed"})
	}
	dfsr := !c.linux && d.Source == nil
	for _, v := range vols {
		if v.Source != nil && v.Source.SVIFeatures.DFSR {
			dfsr = !c.linux
		}
	}
	if dfsr {
		items = append(items, item{"dfsr", "DFS Replication is healthy or does not apply"})
	}
	covered := acCovered(acCached(c.acKey()))
	for _, it := range items {
		it := it
		cb := ui.NewCheckbox(it.text, checked[it.key], func(bool) { c.dirty = true })
		cb.Height, cb.FontSize, cb.Side = 25, 14, 15
		cb.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#172033"), ui.TwinText) }
		p.ticks[it.key] = cb
		if covered[it.key] && !cb.Checked {
			cb.Checked = true
			p.byApp[it.key] = true
		}
		p.manual.Children = append(p.manual.Children, c.tickRow(it.key, cb))
	}
	c.r.relayout()
}

// postRow is a row of the checklist, in its window's own text size.
func postRow(title, label, tone string) ui.Widget { return rpcoRowSize(title, label, tone, 14, 11) }

// tickRow is a manual tick, with "(checked by the app)" when a passing
// check ticked it.
func (c *rpcoCtx) tickRow(key string, cb *ui.Checkbox) ui.Widget {
	if !c.post.byApp[key] {
		return cb
	}
	by := ui.Text(" (checked by the app)", 12, ui.WeightNormal, ui.ToneMuted)
	row := ui.HBox(0, cb, by, ui.Spacer())
	row.Align = ui.AlignCenter
	return row
}

// acDraw is acDraw: "Checked by the app" and each check's row, evidence
// and fix.
func (c *rpcoCtx) acDraw(a *acAnswer) {
	p := c.post
	when := "Checking the moved server..."
	if a != nil {
		when = "Last checked " + FmtWhen(a.At.UTC().Format(time.RFC3339), c.r.Now(), true)
	}
	row := ui.HBox(8, ui.Text("Checked by the app", 14, ui.WeightBold, ui.ToneText), ui.Spacer(), formHelp(when))
	row.Align = ui.AlignCenter
	head := ui.VBox(0, row)
	head.StyleFn = func(*ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 6, Bottom: 7}, Border: ui.Color{R: 130, G: 145, B: 165, A: 56}, BorderW: 1, BorderSides: ui.Sides(false, false, true, false)}
	}
	kids := []ui.Widget{head}
	if a != nil && a.Err != "" {
		kids = append(kids, postRow("Moved server", "Could not check: "+a.Err, "check"))
	} else if a != nil {
		cutFix := false
		var rows []ui.Widget
		for _, x := range a.Checks {
			x := x
			tone := map[string]string{"pass": "ok", "warn": "check", "fail": "stop", "running": "auto"}[x.Result]
			if tone == "" {
				tone = "check"
			}
			word := map[string]string{"pass": "Pass", "warn": "Warn", "fail": "Fail", "running": "Reading"}[x.Result]
			if x.ID == "answers" && x.Result == "running" {
				word = "Starting"
			}
			if word == "" {
				word = x.Result
			}
			rw := postRow(x.Name, word, tone)
			rw.Base().Tooltip = x.Evidence
			rows = append(rows, rw)
			if x.Evidence != "" {
				rows = append(rows, formHelp(x.Evidence))
			}
			if len(x.List) > 0 {
				rows = append(rows, ui.HBox(0, foldText("Details", 12, false, "#2563eb", func() {
					openDetails(c.r.ctx, x.Name, strings.Join(x.List, "\n"))
				}), ui.Spacer()))
			}
			switch x.Fix {
			case "rename":
				rows = append(rows, c.acRenameBox())
			case "dcsysvol", "dcdns":
				sys := x.Fix == "dcsysvol"
				title, text, btn, busy := "Remove the old addresses from DNS?", "Exactly the A records listed above are removed from the moved DC's DNS server, with this console's Windows account.", "Remove them", "Removing..."
				if sys {
					title = "Make SYSVOL authoritative on the moved DC?"
					text = "Only for the domain's only DC: the moved DC sets msDFSR-Enabled=FALSE and msDFSR-Options=1 on its SYSVOL subscription, polls DFS Replication, turns it back on and waits for event 4602. It refuses if another DC exists. This can take up to 15 minutes."
					btn, busy = "Make SYSVOL authoritative", "Working... (up to 15 minutes)"
				}
				var b *ui.Button
				b = ui.PrimaryButton(btn, func() {
					c.r.ask(title, []string{text}, btn, true, func() {
						b.Disabled, b.Text = true, busy
						c.r.relayout()
						c.acFetch(map[string]any{"action": x.Fix}, func(a *acAnswer) {
							if !c.closed {
								c.acDraw(a)
							}
						})
					})
				})
				rows = append(rows, ui.HBox(0, b, ui.Spacer()))
			case "dcpartner":
				var b *ui.Button
				b = ui.PrimaryButton("Start it", func() {
					b.Disabled, b.Text = true, "Starting..."
					c.r.relayout()
					c.acFetch(map[string]any{"action": "dcpartner"}, func(a *acAnswer) {
						if !c.closed {
							c.acDraw(a)
						}
					})
				})
				rows = append(rows, ui.HBox(0, b, ui.Spacer()))
			case "readsweep":
				var b *ui.Button
				b = ui.SecondaryButton("Check again", "", func() {
					b.Disabled, b.Text = true, "Checking..."
					c.r.relayout()
					c.acFetch(map[string]any{"action": "readsweep"}, func(a *acAnswer) {
						if !c.closed {
							c.acDraw(a)
						}
					})
				})
				rows = append(rows, ui.HBox(0, b, ui.Spacer()))
			case "cutover":
				cutFix = true
			}
		}
		if cutFix {
			// Rule 295: the old server answered, so every row failed; one
			// button carries on or undoes the cutover.
			fix := c.r.lcFixButton(c.agent, c.id)
			kids = append(kids, ui.VBox(0, fix))
		}
		kids = append(kids, rows...)
	}
	p.auto.Children = kids
	// A passing check ticks the manual item it covers.
	cov := acCovered(a)
	for k, cb := range p.ticks {
		if cov[k] && !cb.Checked {
			cb.Checked = true
			p.byApp[k] = true
		}
	}
	for i, w := range p.manual.Children {
		for k, cb := range p.ticks {
			if w == ui.Widget(cb) && p.byApp[k] {
				p.manual.Children[i] = c.tickRow(k, cb)
			}
		}
	}
	c.r.relayout()
}

// acRenameBox is acRenameBox: rename the moved server to the cutover
// settings' name and restart it (rule 276).
func (c *rpcoCtx) acRenameBox() ui.Widget {
	p := c.post
	to := c.plan.NewName
	if p.renameU == nil {
		p.renameU = formInput(`EXAMPLE\admin`, 0)
		p.renamePw = formInput("", 0)
		p.renamePw.Password = true
		p.renameMsg = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
		p.renameMsg.Wrap = true
	}
	var b *ui.Button
	b = ui.PrimaryButton("Rename to "+to+" and restart", func() {
		user := strings.TrimSpace(p.renameU.Value)
		acct := ""
		if user != "" {
			acct = " and its domain account"
		}
		c.r.ask("Rename the moved server to "+to+"?", []string{"Windows renames the moved server" + acct + ", then restarts it in about a minute. Clients that used the old name need DNS or an alias.", cfmNames([]string{to})}, "Rename and restart", true, func() {
			b.Disabled = true
			p.renameMsg.Text, p.renameMsg.Tone = "Renaming...", ui.ToneMuted
			c.r.relayout()
			pw := p.renamePw.Value
			r := c.r
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				var out struct {
					Note string `json:"note"`
				}
				err := r.api.Post(ctx, "/api/repl/aftercut", map[string]any{"agent": c.agent, "job": c.id, "action": "rename", "user": user, "password": pw}, &out)
				r.onUI(func() {
					p.renamePw.SetValue("")
					b.Disabled = false
					if err != nil {
						p.renameMsg.Text, p.renameMsg.Tone = err.Error(), ui.ToneBad
					} else {
						p.renameMsg.Text = out.Note
						if p.renameMsg.Text == "" {
							p.renameMsg.Text = "Renamed. The moved server restarts in about a minute."
						}
						acMu.Lock()
						delete(acCache, c.acKey())
						acMu.Unlock()
					}
					r.relayout()
				})
			}()
		})
	})
	grid := endRow(grow(formField("Domain account (only if asked)", p.renameU)), grow(formField("Password", p.renamePw)))
	row := ui.HBox(10, b, grow(p.renameMsg))
	row.Align = ui.AlignCenter
	return ui.VBox(8, grid, row)
}

// jobdns posts an action to /api/repl/jobdns for this job; cb runs on the
// UI thread.
func (c *rpcoCtx) jobdns(body map[string]any, cb func(jv, error)) {
	body["agent"], body["job"] = c.agent, c.id
	r := c.r
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var raw map[string]any
		err := r.api.Post(ctx, "/api/repl/jobdns", body, &raw)
		r.onUI(func() { cb(jv(raw), err) })
	}()
}

func jvKeys(m jv) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
