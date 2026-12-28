package screens

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Native replication (nrpOpen, rules 276 and 277): a saved Windows file
// job hands one data drive to Storage Replica, a database to an existing
// SQL Server availability group, or a mailbox database to a passive
// Exchange copy. Setup, Review and Status; every step goes through
// /api/repl/native and is checked again on both servers.

// NrpMenu is the options answer.
type NrpMenu struct {
	Source  string     `json:"source"`
	Target  string     `json:"target"`
	Paused  bool       `json:"paused"`
	SQL     []string   `json:"sql"`
	TgtSQL  []string   `json:"targetSQL"`
	Exch    bool       `json:"exchange"`
	RawDrvs []NrpDrive `json:"drives"`
}

// NrpDrive is a data drive Storage Replica could take.
type NrpDrive struct {
	Drive       string   `json:"drive"`
	Destination string   `json:"destination"`
	Size        float64  `json:"size"`
	Reason      string   `json:"reason"`
	SourceLogs  []string `json:"sourceLogs"`
	TargetLogs  []string `json:"targetLogs"`
}

// NrpPlan is the reviewed or held copy.
type NrpPlan struct {
	ID             string  `json:"id"`
	Method         string  `json:"method"`
	Source         string  `json:"source"`
	Target         string  `json:"target"`
	Drive          string  `json:"drive"`
	Destination    string  `json:"destination"`
	Size           float64 `json:"size"`
	SourceLog      string  `json:"sourceLog"`
	TargetLog      string  `json:"targetLog"`
	Group          string  `json:"group"`
	Database       string  `json:"database"`
	Instance       string  `json:"instance"`
	TargetInstance string  `json:"targetInstance"`
}

// NrpEvidence is what the provider reported.
type NrpEvidence struct {
	State     string   `json:"state"`
	Detail    string   `json:"detail"`
	Topology  string   `json:"topology"`
	Copied    *float64 `json:"copied"`
	Remaining *float64 `json:"remaining"`
	Redo      *float64 `json:"redo"`
	SeedSize  *float64 `json:"seedSize"`
	SeedRate  *float64 `json:"seedRate"`
	Queue     *float64 `json:"queue"`
	Replay    *float64 `json:"replay"`
}

type nrpReply struct {
	State     string       `json:"state"`
	Menu      *NrpMenu     `json:"menu"`
	Plan      *NrpPlan     `json:"plan"`
	Evidence  *NrpEvidence `json:"evidence"`
	Token     any          `json:"token"`
	Detail    string       `json:"detail"`
	Checked   string       `json:"checked"`
	CanReturn bool         `json:"canReturn"`
	Do        string       `json:"do"`
	Next      string       `json:"next"`
}

func nrpName(m string) string {
	switch m {
	case "sql":
		return "SQL Server"
	case "exchange":
		return "Exchange"
	}
	return "Storage Replica"
}

func nrpBytes(n *float64) string {
	if n == nil || *n < 0 || math.IsInf(*n, 0) || math.IsNaN(*n) {
		return "Unknown"
	}
	v, i := *n, 0
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	s := fmt.Sprintf("%.1f", v)
	s = strings.TrimSuffix(s, ".0")
	return s + " " + units[i]
}

func fp(v float64) *float64 { return &v }

type nrpWin struct {
	r               *Replicate
	agent, job, tgt string
	name            string
	busy, locked    bool
	closed          bool
	choice          string
	inputs          map[string]map[string]string
	menu            *NrpMenu
	plan            *NrpPlan
	timer           *time.Timer
	validate        func()
	stepper         *ui.HeadSteps
	route, content  *ui.Box
	note            *ui.Label
	next, back      *ui.Button
	onNext, onBack  func()
	d               *ui.Drawer
}

// openNative is nrpOpen for a saved file job.
func (r *Replicate) openNative(agent, job string) *nrpWin {
	if r.ctx == nil {
		return nil
	}
	_, j, ok := r.job(agent, job)
	target, _, _ := r.growJobInfo(agent, job)
	if !ok || target == "" || !j.Spec.FilesOnly || len(j.Spec.Disks) > 0 {
		r.setNote("Select a saved Windows file job with one paired destination. Disk copy jobs stay on the current method.", true)
		return nil
	}
	if target == "_local" {
		target = ""
	}
	v := &nrpWin{r: r, agent: agent, job: job, tgt: target, name: j.Spec.Name, inputs: map[string]map[string]string{}}
	v.stepper = ui.NewHeadSteps("Setup", "Review", "Status")
	v.stepper.Dot, v.stepper.Line = 21, 0
	v.route = ui.HBox(15)
	v.route.Align = ui.AlignCenter
	v.route.StyleFn = nrpRouteStyle
	v.content = ui.VBox(13)
	v.note = mutedVar(formHelp(""))
	v.next = ui.PrimaryButton("Check setup", func() {
		if v.onNext != nil && !v.busy {
			v.onNext()
		}
	})
	v.back = ui.SecondaryButton("", "", func() {
		if v.onBack != nil && !v.busy {
			v.onBack()
		}
	})
	v.back.Hidden = true
	head := mutedVar(ui.Text(v.name+" · Saved live migration", 12.09, ui.WeightNormal, ui.ToneMuted))
	head.Wrap = true
	v.d = ui.NewDrawer("Native replication", ui.VBox(9, head, spaceOver(0, 7, v.route), v.content), v.back, v.next).Center(760)
	v.d.SetLook(ui.DrawerLook{Mark: "M3 7h17l-4-4M21 17H4l4 4M8 12h8", Title: 19, TitleMin: 17, SubSize: 12,
		PadX: [3]float64{14, 2, 22}, HeadTop: 13, HeadBottom: 13, BodyTop: 14, BodyBottom: 18, FootY: 12, Steps: v.stepper})
	v.d.SetFootLead(grow(v.note), nil)
	v.d.OnClose = func() {
		v.closed = true
		if v.timer != nil {
			v.timer.Stop()
		}
	}
	v.d.Open(r.ctx)
	v.step(0, "", "")
	v.actions("Check setup", nil, "", nil)
	v.ask("options", nil)
	return v
}

func (v *nrpWin) say(s string, bad bool) {
	v.note.Text, v.note.Tone = s, ui.ToneMuted
	if bad {
		v.note.Tone = ui.ToneBad
	}
	v.r.relayout()
}

// step is nrpStep: the step bar and the Source → Destination route.
func (v *nrpWin) step(n int, src, dst string) {
	v.stepper.Go(n)
	v.content.Children = nil
	v.route.Children = nil
	if src != "" && dst != "" {
		v.route.Children = nrpRoute(src, dst)
	}
	v.route.Hidden = len(v.route.Children) == 0
}

// actions is nrpActions.
func (v *nrpWin) actions(next string, onNext func(), back string, onBack func()) {
	v.next.Text, v.onNext = next, onNext
	v.next.Disabled = onNext == nil || v.busy
	v.back.Text, v.onBack = back, onBack
	v.back.Hidden = back == ""
	v.back.Disabled = onBack == nil || v.busy
	v.r.relayout()
}

func (v *nrpWin) setBusy(busy, locked bool) {
	v.busy, v.locked = busy, busy && locked
	v.next.Disabled = busy || v.onNext == nil
	v.back.Disabled = busy || v.onBack == nil
	if !busy && v.validate != nil {
		v.validate()
	}
	v.r.relayout()
}

var nrpBusyText = map[string]string{"options": "Reading both servers…", "pause": "Pausing the saved job…", "review": "Checking the provider and the selected data…", "apply": "Starting the reviewed copy…", "review-return": "Verifying both servers and copy ownership…", "return": "Checking the handoff…", "refresh": "Reading the latest copy status…"}

// ask is nrpAsk.
func (v *nrpWin) ask(action string, params map[string]any) {
	if v.closed || v.busy {
		return
	}
	if v.timer != nil {
		v.timer.Stop()
	}
	write := action == "apply" || action == "return" || action == "pause"
	poll := action == "refresh"
	body := map[string]any{"action": action, "agent": v.agent, "job": v.job, "target": v.tgt}
	for k, x := range params {
		body[k] = x
	}
	path := "/api/repl/native"
	if action == "pause" {
		body, path = map[string]any{"agent": v.agent, "id": v.job, "action": "pause"}, "/api/repl/job"
	}
	v.setBusy(true, write)
	v.say(nrpBusyText[action], false)
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
		defer c()
		var out nrpReply
		err := v.r.api.Post(ctx, path, body, &out)
		v.r.onUI(func() {
			if v.closed {
				return
			}
			v.setBusy(false, false)
			if write {
				go v.r.load()
			}
			if err != nil {
				msg := err.Error()
				if why := firstNonEmpty(out.Do, out.Next); why != "" && !strings.Contains(msg, why) {
					msg += " " + why
				}
				if action == "review" {
					v.say(msg, true)
					return
				}
				v.validate = nil
				n := 0
				if write || poll || action == "review-return" {
					n = 2
				}
				src, dst := v.routeOf()
				v.step(n, src, dst)
				title := "Could not verify the current state"
				if write {
					title = "Check the saved job before retrying"
				}
				v.content.Children = append(v.content.Children, nrpCallout(title, msg, "warn"))
				v.say("No further steps will run until the status is confirmed.", false)
				v.actions("Check again", func() { v.ask("options", nil) }, "", nil)
				return
			}
			if action == "pause" {
				v.ask("options", nil)
				return
			}
			v.validate = nil
			switch out.State {
			case "options":
				if out.Menu != nil {
					v.settings(out.Menu)
				}
			case "review":
				v.review(out, action == "review-return")
			default:
				v.result(out)
			}
		})
	}()
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func (v *nrpWin) routeOf() (string, string) {
	if v.plan != nil {
		return v.plan.Source, v.plan.Target
	}
	if v.menu != nil {
		return v.menu.Source, v.menu.Target
	}
	return "", ""
}

// nrpCallout is .nrp-callout: a title and text in a tinted box.
func nrpCallout(title, text, tone string) ui.Widget {
	fill, ink := ui.Hex("#eff6ff"), ui.Color{}
	switch tone {
	case "warn":
		fill, ink = ui.Hex("#fff5e5"), ui.Hex("#854709")
	case "good":
		fill, ink = ui.Hex("#e6f7ef"), ui.Hex("#06735d")
	}
	colored := func(l *ui.Label) *ui.Label {
		if ink.A > 0 {
			l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ink, ui.TwinText) }
		}
		return l
	}
	kids := []ui.Widget{colored(nrpStrong(title, 13))}
	if text != "" {
		p := ui.Text(text, 12.48, ui.WeightNormal, ui.ToneText)
		p.Wrap = true
		kids = append(kids, colored(p))
	}
	box := ui.VBox(3, kids...)
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(fill, ui.TwinFill), Radius: 10, Padding: ui.Insets{Top: 12, Right: 14, Bottom: 12, Left: 14}}
	}
	return box
}

// nrpStats is .nrp-counters: small label, strong value, in a row.
func nrpStats(items [][2]string) ui.Widget {
	g := newAutoGrid(148, 9)
	for _, it := range items {
		cell := ui.VBox(4, nrpSmall(it[0]), nrpStrong(it[1], 15.08))
		cell.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Panel, Border: x.Theme.Border, BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 13, Right: 15, Bottom: 13, Left: 15}}
		}
		g.Children = append(g.Children, cell)
	}
	return g
}

// settings is nrpSettings: the three methods as choice cards and each
// method's fields.
func (v *nrpWin) settings(menu *NrpMenu) {
	v.menu, v.plan = menu, nil
	v.step(0, menu.Source, menu.Target)
	entries := menu.RawDrvs
	var usable []NrpDrive
	for _, d := range entries {
		if d.Reason == "" {
			usable = append(usable, d)
		}
	}
	hasSQL := len(menu.SQL) > 0 && len(menu.TgtSQL) > 0
	desc := func(ok bool, yes, no string) string {
		if ok {
			return yes
		}
		return no
	}
	methods := []string{"storage-replica", "sql", "exchange"}
	cards := []*nrpChoice{
		{title: "Storage Replica", desc: desc(len(usable) > 0, rpPlural(int64(len(usable)), "data drive")+" to check", "No eligible drive")},
		{title: "SQL Server", desc: desc(hasSQL, "Always On group", "Check both instances")},
		{title: "Exchange", desc: desc(menu.Exch, "Passive mailbox copy", "Check both servers")}}
	grid := newEqualCols(len(cards), 9)
	for i, m := range methods {
		cards[i].path = nrpMarks[m]
		grid.Children = append(grid.Children, cards[i])
	}
	// The fields stand two in a row; the first of Storage Replica takes one
	// by itself.
	form, pairs := ui.VBox(12), newEqualCols(2, 12)
	add := func(w ui.Widget, wide bool) {
		if wide {
			form.Children = append(form.Children, w)
			return
		}
		if len(pairs.Children) == 0 {
			form.Children = append(form.Children, pairs)
		}
		pairs.Children = append(pairs.Children, w)
	}
	help := ui.VBox(8)
	v.content.Children = []ui.Widget{grid, form, help}
	chosen := v.choice
	if chosen == "" {
		switch {
		case len(usable) > 0:
			chosen = "storage-replica"
		case hasSQL:
			chosen = "sql"
		case menu.Exch:
			chosen = "exchange"
		default:
			chosen = "storage-replica"
		}
	}
	var choose func(k string)
	choose = func(k string) {
		v.choice = k
		for i, m := range methods {
			cards[i].on = m == k
		}
		pairs.Children = nil
		form.Children, help.Children, v.validate = nil, nil, nil
		prev := v.inputs[k]
		c := map[string]string{}
		v.inputs[k] = c
		bindSel := func(label, key string, opts []ui.Option) *ui.Select {
			val := ""
			if prev != nil {
				val = prev[key]
			}
			found := false
			for _, o := range opts {
				if o.Value == val {
					found = true
				}
			}
			if !found && len(opts) > 0 {
				val = opts[0].Value
			}
			s := pageSelect(opts, val)
			c[key] = val
			s.OnChange = func(x string) {
				c[key] = x
				if v.validate != nil {
					v.validate()
				}
			}
			s.Height, s.FontSize, s.Pad = 37, 12.48, 10
			add(nrpField(label, s), key == "drive")
			return s
		}
		bindIn := func(label, key, ph string) {
			in := formInput(ph, 0)
			if prev != nil {
				in.Value = prev[key]
			}
			c[key] = strings.TrimSpace(in.Value)
			in.OnChange = func(x string) {
				c[key] = strings.TrimSpace(x)
				if v.validate != nil {
					v.validate()
				}
			}
			in.Height, in.FontSize, in.Pad = 37, 12.48, 10
			add(nrpField(label, in), false)
		}
		blocked := func(msg string) {
			help.Children = append(help.Children, nrpCallout("Keep using file copies", msg, "warn"))
			v.say("No settings have changed.", false)
			v.actions("Check again", func() { v.ask("options", nil) }, "", nil)
		}
		ready := func() {
			if !menu.Paused {
				help.Children = append(help.Children, nrpCallout("Pause before setup", "Pausing stops scheduled and quick file copies. The job stays paused until you resume it. Clear any scheduled cutover first.", "warn"))
				v.say("Only the saved job is used.", false)
				v.actions("Pause job", func() { v.ask("pause", nil) }, "", nil)
				return
			}
			v.say("Checks use your current Windows sign-in.", false)
			v.actions("Check setup", func() {
				ch := map[string]any{"method": k}
				for key, x := range c {
					ch[key] = x
				}
				v.ask("review", map[string]any{"choice": ch})
			}, "", nil)
			v.validate = func() {
				valid := c["drive"] != "" && c["sourceLog"] != "" && c["targetLog"] != ""
				if k != "storage-replica" {
					valid = c["database"] != "" && (k == "exchange" || c["group"] != "" && c["instance"] != "" && c["targetInstance"] != "")
				}
				v.next.Disabled = v.busy || !valid
				v.r.relayout()
			}
			v.validate()
		}
		switch k {
		case "storage-replica":
			if len(usable) == 0 {
				blocked("Storage Replica needs a matching data drive and a separate log disk on each server.")
				for _, d := range entries {
					form.Children = append(form.Children, formHelp(d.Drive+": · "+d.Reason))
				}
				v.r.relayout()
				return
			}
			var opts []ui.Option
			for _, d := range usable {
				opts = append(opts, ui.Option{Value: d.Drive, Text: d.Drive + ": → " + d.Destination + ": · " + nrpBytes(fp(d.Size))})
			}
			sel := bindSel("Data drive and destination", "drive", opts)
			logs := func() {
				v.validate = nil
				form.Children, pairs.Children = form.Children[:1], nil
				help.Children = nil
				var d NrpDrive
				for _, x := range usable {
					if x.Drive == c["drive"] {
						d = x
					}
				}
				lopts := func(arr []string) []ui.Option {
					var o []ui.Option
					if len(arr) > 1 {
						o = append(o, ui.Option{Value: "", Text: "Select a log drive"})
					}
					for _, l := range arr {
						o = append(o, ui.Option{Value: l, Text: l + ":"})
					}
					return o
				}
				bindSel("Source log drive", "sourceLog", lopts(d.SourceLogs))
				bindSel("Destination log drive", "targetLog", lopts(d.TargetLogs))
				if menu.Paused {
					help.Children = append(help.Children, nrpCallout("Only the selected data volume will replicate", "Windows checks for empty log drives and an empty destination. Setup replaces the destination volume and hides it while replication runs.", ""))
				}
				ready()
			}
			sel.OnChange = func(x string) {
				c["drive"] = x
				prev = nil
				logs()
			}
			logs()
			v.r.relayout()
			return
		case "sql":
			if !hasSQL {
				blocked("Both servers need SQL Server and an existing availability group. Check now to refresh the installed instances.")
				v.r.relayout()
				return
			}
			inst := func(arr []string) []ui.Option {
				var o []ui.Option
				for _, s := range arr {
					t := s
					if s == "MSSQLSERVER" {
						t = "Default instance"
					}
					o = append(o, ui.Option{Value: s, Text: t})
				}
				return o
			}
			bindSel("Primary instance", "instance", inst(menu.SQL))
			bindSel("Secondary instance", "targetInstance", inst(menu.TgtSQL))
			bindIn("Availability group", "group", "Group name")
		default:
			if !menu.Exch {
				blocked("The Exchange information store must be installed on both Mailbox servers in the same database availability group.")
				v.r.relayout()
				return
			}
		}
		label := "Database"
		if k == "exchange" {
			label = "Mailbox database"
		}
		bindIn(label, "database", "Exact database name")
		if menu.Paused {
			if k == "sql" {
				help.Children = append(help.Children, nrpCallout("Seed an existing Always On group", "Use two synchronous replicas and automatic seeding. Keep data and log drives outside the file plan.", ""))
			} else {
				help.Children = append(help.Children, nrpCallout("Add a passive database copy", "Exchange checks the current active copy and the group. Use empty destination folders outside the file plan.", ""))
			}
		}
		ready()
		v.r.relayout()
	}
	for i, m := range methods {
		m := m
		cards[i].onPick = func() { choose(m) }
	}
	choose(chosen)
}

func nrpSelection(p *NrpPlan) ui.Widget {
	switch p.Method {
	case "storage-replica":
		return nrpStats([][2]string{{"Data volume", p.Drive + ": → " + p.Destination + ":"}, {"Capacity", nrpBytes(fp(p.Size))}, {"Log drives", "Source " + p.SourceLog + ": · Target " + p.TargetLog + ":"}})
	case "sql":
		return nrpStats([][2]string{{"Group", p.Group}, {"Database", p.Database}, {"Instances", p.Instance + " → " + p.TargetInstance}})
	}
	return nrpStats([][2]string{{"Mailbox database", p.Database}, {"Copy type", "Passive"}})
}

// review is nrpReview: the plan, what it does, two confirmations.
func (v *nrpWin) review(data nrpReply, release bool) {
	p := data.Plan
	if p == nil {
		return
	}
	e := data.Evidence
	if e == nil {
		e = &NrpEvidence{}
	}
	sr, sql := p.Method == "storage-replica", p.Method == "sql"
	v.plan = p
	v.step(1, p.Source, p.Target)
	name := nrpName(p.Method)
	text := e.Detail
	if release {
		switch {
		case e.State == "clear":
			text = "The provider reports no copy. Clear the reservation and keep this job paused."
		case sr:
			text = "Disconnect only the groups for this job. Windows must make the destination available again before file copying can resume. The next copy will compare all files."
		default:
			text = "Leave the healthy copy with " + name + ". Keep the database and its logs outside the file copy. Manage activation and removal in " + name + "."
		}
	}
	title := name + " · Review setup"
	if release {
		title = "Finish monitoring"
		if sr {
			title = "Return to file copies"
		}
	}
	tone := ""
	if sr {
		tone = "warn"
	}
	kids := []ui.Widget{nrpSelection(p), nrpCallout(title, text, tone)}
	if !release && sr && e.Topology != "" {
		topo := e.Topology
		kids = append(kids, nrpFold("Windows topology report", func() { openDetails(v.r.ctx, "Windows topology report", topo) }))
	}
	f := rcFields{}
	nameTick := rcNameTick(f, p.Target, "I understand this changes "+p.Target)
	accept := "I verified the backup and free space. Exchange can seed a new passive copy."
	switch {
	case release && sr:
		accept = "I verified the original source and understand the job will remain paused."
	case release:
		accept = "I will manage this application copy separately and keep its files outside the migration."
	case sr:
		accept = "I reviewed the topology and verified the backup. Windows can replace all data on " + p.Target + " " + p.Destination + ": and use both log drives."
	case sql:
		accept = "I confirmed backups, free space and permission for this group to create the secondary database."
	}
	tick := ui.NewCheckbox(accept, false, nil)
	tick.FontSize, tick.Wrap = 13, true
	kids = append(kids, nameTick, tick)
	v.content.Children = append(v.content.Children, kids...)
	act := "Add passive copy"
	switch {
	case release && sr:
		act = "Return to files"
	case release:
		act = "Finish monitoring"
	case sr:
		act = "Start replication"
	case sql:
		act = "Add database"
	}
	what := "apply"
	if release {
		what = "return"
	}
	v.actions(act, func() {
		if v.next.Disabled {
			return // nothing is written without both confirmations
		}
		v.r.askCfm(act+" on "+p.Target+"?", []string{text}, act, false, func() {
			v.ask(what, map[string]any{"token": data.Token, "confirm": f.str("confirm"), "acknowledge": tick.Checked})
		})
	}, "Back", func() { v.ask("options", nil) })
	v.validate = func() {
		v.next.Disabled = v.busy || !tick.Checked || !strings.EqualFold(f.str("confirm"), p.Target)
		v.r.relayout()
	}
	tick.OnChange = func(bool) { v.validate() }
	nameTick.OnChange = func(on bool) {
		if on {
			f["confirm"] = p.Target
		} else {
			delete(f, "confirm")
		}
		v.validate()
	}
	v.validate()
	v.say("Review expires in 5 minutes. Both servers will be checked again.", false)
}

// result is nrpResult: the copy's state, its counters and the handoff.
func (v *nrpWin) result(data nrpReply) {
	p := data.Plan
	if p == nil {
		p = v.plan
	}
	src, dst := "", ""
	if p != nil {
		src, dst = p.Source, p.Target
	}
	v.step(2, src, dst)
	e := data.Evidence
	if e == nil {
		e = &NrpEvidence{}
	}
	state := data.State
	if state == "files" {
		v.content.Children = append(v.content.Children, nrpCallout("File plan available", data.Detail, "good"))
		v.say("Resume when ready from the job in Replicate servers.", false)
		v.actions("Done", func() {
			if o := v.d.Overlay(); o != nil && o.Dismiss != nil {
				o.Dismiss()
			}
		}, "", nil)
		return
	}
	if p == nil {
		return
	}
	v.plan = p
	sr, sql := p.Method == "storage-replica", p.Method == "sql"
	label := map[string]string{"copying": "Synchronizing", "healthy": "Healthy", "clear": "No copy found", "attention": "Check required", "partial": "Cleanup incomplete"}[state]
	if label == "" {
		label = "Check required"
	}
	tone := "warn"
	switch state {
	case "healthy":
		tone = "good"
	case "copying":
		tone = ""
	}
	kids := []ui.Widget{nrpCallout(nrpName(p.Method)+" · "+label, data.Detail, tone), nrpSelection(p)}
	metric := func(n *float64, bytes bool) string {
		if n == nil || *n < 0 {
			return "Unknown"
		}
		if bytes {
			return nrpBytes(n)
		}
		return formatCount(int(*n))
	}
	if state == "copying" || state == "healthy" || state == "attention" {
		var total *float64
		if sr && e.Remaining != nil && *e.Remaining >= 0 && e.Copied != nil {
			total = fp(*e.Copied + *e.Remaining)
		} else if sql {
			total = e.SeedSize
		}
		measured := e.Copied != nil && *e.Copied >= 0 && total != nil && *total > 0 && *total >= *e.Copied
		pct := ""
		if measured {
			pct = " · " + itoa(int(math.Floor(100**e.Copied / *total))) + "%"
		}
		var metrics [][2]string
		switch {
		case sr:
			metrics = [][2]string{{"Initial copy" + pct, metric(e.Copied, true)}, {"Remaining", metric(e.Remaining, true)}}
		case sql:
			metrics = [][2]string{{"Send queue", metric(e.Remaining, true)}, {"Redo queue", metric(e.Redo, true)}}
		default:
			metrics = [][2]string{{"Copy queue (logs)", metric(e.Queue, false)}, {"Replay queue (logs)", metric(e.Replay, false)}}
		}
		if sql && state == "copying" {
			rate := "Unknown"
			if e.SeedRate != nil && *e.SeedRate >= 0 {
				rate = nrpBytes(e.SeedRate) + "/s"
			}
			kids = append(kids, nrpStats([][2]string{{"Seeded" + pct, metric(e.Copied, true)}, {"Database size", metric(e.SeedSize, true)}, {"Seeding speed", rate}}))
		}
		kids = append(kids, nrpStats(metrics))
		if measured {
			kids = append(kids, &progressBar{Pct: int(math.Max(1, math.Floor(100**e.Copied / *total)))})
		}
	}
	lines := []string{"Job " + v.name, "Reference " + p.ID}
	if sr {
		lines = append(lines, "Source group SIMM-S-"+p.ID, "Destination group SIMM-T-"+p.ID)
	}
	lines = append(lines, "File copies and cutover are paused.")
	detail := strings.Join(lines, "\n")
	kids = append(kids, nrpFold("Saved copy details", func() { openDetails(v.r.ctx, "Saved copy details", detail) }))
	v.content.Children = append(v.content.Children, kids...)
	auto := state == "copying" || state == "healthy"
	checked := "Check the current state"
	if rpTime(data.Checked) != "" {
		checked = "Checked " + FmtWhen(data.Checked, v.r.Now(), true)
	}
	t := "File job paused · " + checked
	if auto {
		t += " · Refreshes every 15 seconds"
	}
	v.say(t, false)
	fresh := func() { v.ask("refresh", nil) }
	if data.CanReturn {
		lbl := "Review handoff"
		if sr {
			lbl = "Review return to files"
		}
		v.actions(lbl, func() { v.ask("review-return", nil) }, "Refresh", fresh)
	} else {
		v.actions("Refresh", fresh, "", nil)
	}
	if auto {
		v.timer = time.AfterFunc(15*time.Second, func() {
			v.r.onUI(func() {
				if !v.closed && !v.busy {
					fresh()
				}
			})
		})
	}
}

// nrpHeld says whether native replication holds the job's file plan.
func (r *Replicate) nrpHeld(agent, job string, j RpJob) bool {
	if j.Status.Native != nil {
		return true
	}
	if pl := r.vsPlan(agent, job); pl != nil && len(pl.Native) > 0 && string(pl.Native) != "null" {
		return true
	}
	return false
}
