package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The guided return (rvGuideRender): Compare, Copy, Client check and
// Protect, each step's owner report, confirmations and one request.

// guideCall is rvGuideCall.
func (v *rvWin) guideCall(r *RvRecord, g *rvGuide, action string) {
	if v.busy || g != v.guide || r != v.record {
		return
	}
	body := map[string]any{"id": r.ID, "action": action, "revision": r.Guided.Version}
	reviewed := action == "connect" || action == "finish" || action == "resume-return"
	if reviewed || action == "preview" {
		body["evidence"] = g.raw
	}
	if action == "connect" {
		body["address"] = v.address
	}
	if action != "preview" && action != "template" {
		for k, x := range g.fields {
			body[k] = x
		}
		if reviewed {
			if g.preview == nil || len(g.preview.Problems) > 0 {
				return
			}
			body["reviewed"] = g.preview.Digest
		}
	}
	v.err, v.busy = "", true
	v.render()
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
		defer c()
		var out rvReply
		err := v.r.api.Post(ctx, "/api/repl/reverse", body, &out)
		v.r.onUI(func() {
			if v.closed {
				return
			}
			v.busy = false
			if err != nil {
				v.err = err.Error()
				v.render()
				if action != "preview" && action != "template" {
					v.load()
				}
				return
			}
			if len(out.Template) > 0 {
				var t map[string]any
				if readJSON(out.Template, &t) == nil {
					g.template = t
				}
			}
			if out.Preview != nil {
				g.preview, g.template, g.fields = out.Preview, nil, rcFields{}
			}
			if out.Record != nil {
				v.record, v.guide = out.Record, nil
				go v.r.load()
			}
			v.render()
		})
	}()
}

// guidePreview is rvGuidePreview; it reports whether there are no problems.
func (v *rvWin) guidePreview(p *RvPreview) ([]ui.Widget, bool) {
	c, l := p.Changes, p.Loss
	head := "Review the replacement’s changes"
	if len(p.Problems) > 0 {
		head = "Keep both copies for review"
	}
	kids := []ui.Widget{rcHead(head), kvGrid([][2]string{{"Report", p.Report}, {"Owner", p.Owner}, {"Protected fallback", p.Rollback}, {"Original", p.OriginalID}, {"Replacement", p.ReplacementID},
		{"Files, folders and shares", fmt.Sprintf("%d new · %d changed · %d deleted · %d renamed", c.New, c.Changed, c.Deleted, c.Renamed)}, {"Access changes", itoa(c.Permissions)}, {"Shares affected", itoa(c.Shares)},
		{"Transactions", fmt.Sprintf("%d new · %d acknowledged", c.Writes, l.Expected)}, {"Reconciliation", fmt.Sprintf("%d missing · %d altered · %d repeated · %d unexpected", l.Missing, l.Altered, l.Duplicates, l.Unexpected)}})}
	for _, line := range p.Problems {
		kids = append(kids, rcProblem(line))
	}
	if len(p.Details) > 0 {
		details := p.Details
		kids = append(kids, ui.NewLinkButton("Review individual changes (first 200)", func() {
			var lines []ui.Widget
			for _, d := range details {
				lines = append(lines, rdyText("•  "+d, ui.ToneText))
			}
			d := ui.NewDrawer("Individual changes", ui.VBox(4, lines...))
			d.Width = 640
			d.Open(v.r.ctx)
		}))
	}
	return kids, len(p.Problems) == 0
}

// buildReport is rvBuildReport, as a right-side drawer (rule 330).
func (v *rvWin) buildReport(g *rvGuide, final bool) ui.Widget {
	return ui.NewLinkButton("Prepare the report here", func() {
		if g.assembly == nil {
			owner, _ := g.template["owner"].(string)
			g.assembly = map[string]*rvInv{"common": {}, "original": {}, "replacement": {}, "acknowledged": {}}
			g.extra = map[string]*rvInv{"common": {raw: `{"objects":[],"writes":[]}`}, "original": {raw: `{"objects":[],"writes":[]}`}, "replacement": {raw: `{"objects":[],"writes":[]}`}}
			g.form = rcFields{"owner": owner}
		}
		w := g.assembly
		area := ui.VBox(10, rcGrid(rcInput(g.form, "owner", "Workload owner"), rcInput(g.form, "report", "New report reference")))
		names := [][2]string{{"common", "Shared inventory saved at takeover"}, {"original", "Isolated original"}, {"replacement", "Replacement"}}
		if final {
			names[1][1], names[2][1] = "Staged original", "Frozen replacement"
		}
		for _, x := range names {
			x := x
			var link *ui.LinkButton
			mark := func() {
				link.Text = x[1]
				if strings.TrimSpace(w[x[0]].raw) != "" {
					link.Text += " · supplied"
				}
			}
			link = ui.NewLinkButton(x[1], func() {
				d := ui.NewDrawer(x[1], ui.VBox(10, v.inventoryEntry(w[x[0]], g.extra[x[0]], x[1]+" inventory")...))
				d.Width = 640
				d.OnClose = func() { mark(); v.r.relayout() }
				d.Open(v.r.ctx)
			})
			mark()
			area.Children = append(area.Children, link)
		}
		area.Children = append(area.Children, formHelp("Use the independent observer’s JSON array of acknowledged writes in order, each with id and sha256. Use [] only for an empty ledger."))
		area.Children = append(area.Children, v.rcReport(w["acknowledged"], "Independent transaction log", 5, nil)...)
		area.Children = append(area.Children, rcTick(g.form, "rollbackProtected", "The recorded fallback is protected.", nil),
			rcTick(g.form, "completeHistory", "These inventories cover the full agreed scope and transaction history.", nil),
			rcTick(g.form, "originalIsolated", "The original is isolated.", nil))
		if final {
			area.Children = append(area.Children, rcTick(g.form, "writesFrozen", "Client writes are frozen.", nil))
		}
		note := rcProblem("").(*ui.Label)
		area.Children = append(area.Children, note)
		var close func()
		use := ui.PrimaryButton("Use these inventories", func() {
			meta := map[string]any{}
			for k, x := range g.template {
				meta[k] = x
			}
			for k, x := range g.form {
				meta[k] = x
			}
			var parts []string
			for _, k := range []string{"common", "original", "replacement", "acknowledged"} {
				raw := strings.TrimSpace(w[k].raw)
				var obj any
				err := json.Unmarshal([]byte(raw), &obj)
				_, isArr := obj.([]any)
				_, isObj := obj.(map[string]any)
				if err != nil || (k == "acknowledged" && !isArr) || (k != "acknowledged" && !isObj) {
					note.Text = "Supply all three inventory documents and the independent array of acknowledged writes."
					v.r.relayout()
					return
				}
				delete(meta, k)
				kb, _ := json.Marshal(k)
				parts = append(parts, string(kb)+":"+raw)
			}
			// The original JSON passes through for the server's
			// duplicate-field checks.
			mb, _ := json.Marshal(meta)
			head := strings.TrimSuffix(string(mb), "}")
			if head != "{" {
				head += ","
			}
			g.raw = head + strings.Join(parts, ",") + "}"
			g.template, g.fields = nil, rcFields{}
			v.err = ""
			close()
			v.render()
		})
		d := ui.NewDrawer("Prepare the report here", area, use)
		d.Width = 700
		close = d.Open(v.r.ctx)
	})
}

// comparePanel is rvComparePanel: read from each state poll.
func (v *rvWin) comparePanel(r *RvRecord, g *rvGuide, freeze func() []ui.Widget) []ui.Widget {
	review := r.Guided.Recovered
	note := formHelp("Checking the reverse copy automatically. Keep both servers blocked.")
	kids := []ui.Widget{note, ui.CheckNowButton(func() { go v.r.load() })}
	wait := func(m string) []ui.Widget {
		note.Text = m
		delete(g.fields, "sole")
		delete(g.fields, "services")
		delete(g.fields, "confirm")
		return kids
	}
	st := v.r.state
	if st == nil {
		return wait("Waiting for a fresh report from the replacement. Keep clients blocked. The status updates automatically.")
	}
	var pair []RvRecord
	for _, x := range st.Isolation {
		if x.ID == r.ID {
			pair = append(pair, x)
		}
	}
	var live *RpLive
	n := 0
	for i := range st.Agents {
		if st.Agents[i].ID == r.Agent {
			live = &st.Agents[i].Live
			n++
		}
	}
	if n != 1 {
		live = nil
	}
	now := v.r.Now()
	seen, err1 := time.Parse(time.RFC3339, func() string {
		if live != nil {
			return live.Observed
		}
		return ""
	}())
	at, _ := time.Parse(time.RFC3339, review.At)
	age := now.Sub(seen)
	if live == nil || !live.Reachable || live.Error != "" || err1 != nil || age < 0 || age > time.Minute || seen.Before(at) {
		return wait("Waiting for a fresh report from the replacement. Keep clients blocked. The status updates automatically.")
	}
	var job *RpJob
	jn := 0
	for i := range live.Jobs {
		if live.Jobs[i].Spec.ID == r.ReverseJob {
			job = &live.Jobs[i]
			jn++
		}
	}
	if jn != 1 {
		job = nil
	}
	ra := r.Access
	if len(pair) != 1 || r.ID == "" || r.ReverseJob == "" || ra == nil || ra.State != "blocked" || ra.Pending || r.RecoveryHold != "" || job == nil {
		return wait("Check Client isolation and the reverse job. The current pair and its client blocks could not be confirmed.")
	}
	a := pair[0]
	if a.Agent != r.Agent || a.Job != r.Job || a.ReverseJob != r.ReverseJob || a.Access == nil || a.Access.Version != ra.Version || a.Access.State != "blocked" || bool(a.Access.Pending) ||
		job.Spec.ReturnID != r.ID || !job.Spec.ReviewOnInterrupt {
		return wait("Check Client isolation and the reverse job. The current pair and its client blocks could not be confirmed.")
	}
	s := job.Status
	if s.State == "paused" || s.ReturnPause != nil && s.ReturnPause != false || s.LastError != "" || s.Failures > 0 {
		return wait("The comparison stopped. Keep clients blocked. Open the reverse job and review the interruption before continuing.")
	}
	if review.Digest == "" || s.ReturnReview != review.Digest {
		return wait("Waiting for the replacement to confirm this recovery review. Keep clients blocked and do not send another resume request.")
	}
	if _, err := time.Parse(time.RFC3339, s.RecoveryPoint); s.State != "idle" || !s.Consistent || s.RescanNext || s.PauseAfterRound || s.RestoringServices || s.Rehearsing || err != nil {
		return wait("Comparing the disks again. Keep both servers blocked. The next step appears automatically when the comparison finishes.")
	}
	note.Text = "Disk comparison complete. Both servers remain blocked. Confirm the write freeze when ready."
	return append(kids, freeze()...)
}

// guideRender is rvGuideRender.
func (v *rvWin) guideRender(r *RvRecord) []ui.Widget {
	gd := r.Guided
	step := gd.Step
	av := int64(0)
	if r.Access != nil {
		av = r.Access.Version
	}
	key := fmt.Sprintf("%s|%d|%d", r.ID, gd.Version, av)
	host := gd.Boundary.Host
	done := step == "complete" || step == "cancelled"
	var reverse *RpJob
	if gd.ReviewOnInterrupt {
		if _, j, ok := v.r.job(r.Agent, r.ReverseJob); ok {
			reverse = &j
		}
	}
	paused := reverse != nil && reverse.Status.State == "paused"
	if v.guide == nil || v.guide.key != key {
		v.guide = &rvGuide{key: key, fields: rcFields{}}
	}
	g := v.guide
	fields := g.fields
	stage := map[string]int{"review": 0, "seeding": 1, "copying": 1, "starting": 2, "client": 2, "protection": 3, "complete": 3, "cancelled": 0}[step]
	frozen := gd.FrozenAt != "" && !strings.HasPrefix(gd.FrozenAt, "0001")
	owners := map[string]string{"unconfirmed": "Verify both servers", "unknown": "Unknown. Keep clients blocked.", "replacement": "Replacement · " + r.Server, "frozen": "Writes frozen", "original": "Original · " + host}
	name := r.Name
	if name == "" {
		name = r.Job
	}
	v.d.SetTitle("Return to the original server · " + name)
	v.setStepper([]string{"Compare", "Copy", "Client check", "Protect"}, stage, func(i int) bool { return step == "complete" || i < stage })
	v.step = 3
	if v.busy {
		v.why.Text = "Checking the current return…"
	}
	now := v.r.Now()
	var kids []ui.Widget
	add := func(w ...ui.Widget) { kids = append(kids, w...) }
	help := func(s string) { add(formHelp(s)) }
	var btns []*ui.Button
	// A button drawn right after confirm() is the action it confirms: in the
	// prompt style it asks first (rule 55).
	asks := ""
	button := func(title, action string, primary bool) *ui.Button {
		var b *ui.Button
		ask := asks
		asks = ""
		press := func() {
			if ask == "" {
				v.guideCall(r, g, action)
				return
			}
			v.r.askCfm(title+"?", []string{"This acts on " + ask + " now."}, title, false, func() { v.guideCall(r, g, action) })
		}
		if primary {
			b = ui.PrimaryButton(title, press)
		} else {
			b = ui.SecondaryButton(title, "", press)
		}
		btns = append(btns, b)
		return b
	}
	row := func(bs ...ui.Widget) {
		h := ui.HBox(8, bs...)
		h.Wrap = true
		add(h)
	}
	reference := func() ui.Widget { return rcInput(fields, "reference", "Owner’s ticket or report reference") }
	confirm := func(nm, sole, services string) []ui.Widget {
		out := []ui.Widget{rcTick(fields, "sole", sole, nil)}
		if services != "" {
			out = append(out, rcTick(fields, "services", services, nil))
		}
		asks = nm
		return append(out, rcNameTick(fields, nm, "I understand this acts on "+nm+" now"))
	}
	freeze := func() []ui.Widget {
		t := "Let the reverse job catch up. Drain sessions and stop new writes. Block client traffic outside both servers, for example at the load balancer. A local firewall rule may disappear when the server boots from the copy."
		s := "I verified writes are frozen and clients cannot reach either server."
		b := "Record the write freeze"
		if r.Access != nil {
			t = "Drain active sessions and stop application writes. The console blocks the listed ports on both VMs and verifies the rules before recording the freeze. Cover all other paths separately."
			s = "I drained writers and will keep other paths blocked."
			b = "Block both and record the freeze"
		}
		out := []ui.Widget{formHelp(t), reference()}
		out = append(out, confirm(r.Server, "Only the replacement was serving clients. The original remains isolated.", s)...)
		return append(out, ui.HBox(8, button(b, "freeze", true)))
	}
	pause := func() {
		hold := rcFields{}
		holdKids := []ui.Widget{formHelp("Keep both copies. A hold blocks the return and asks the replacement to pause its reverse job. Verify that copying has stopped and check isolation separately."), rcInput(hold, "reference", "Incident reference")}
		incident := func(title, action string) *ui.Button {
			b := ui.SecondaryButton(title, "", func() {
				g.fields = rcFields{"reference": hold.str("reference")}
				v.guideCall(r, g, action)
			})
			btns = append(btns, b)
			return b
		}
		t := "Record hold"
		if step == "copying" {
			t = "Hold and pause the reverse copy"
		}
		holdKids = append(holdKids, ui.HBox(8, incident(t, "hold")))
		if step == "review" && !gd.Retried {
			holdKids = append(holdKids, formHelp("Cancelling before a copy removes only this operation’s failback media."), ui.HBox(8, incident("Cancel this return and delete media", "cancel")))
		}
		if paused {
			// The page opens this fold when the reverse copy is paused.
			add(rcHead("Record a problem or stop here"))
			add(holdKids...)
			return
		}
		add(ui.NewLinkButton("Record a problem or stop here", func() {
			d := ui.NewDrawer("Record a problem or stop here", ui.VBox(10, holdKids...))
			d.Width = 560
			d.OnClose = func() { v.render() }
			d.Open(v.r.ctx)
		}))
	}
	changeReport := func() {
		row(ui.SecondaryButton("Change report", "", func() { g.preview, g.fields = nil, rcFields{}; v.err = ""; v.render() }))
	}
	recover := func() {
		if r.Access == nil || r.Access.Pending || r.Access.State != "blocked" {
			add(rcProblem("Open Client isolation and choose Block both. Confirm that writers have stopped on every other path before reviewing the interruption."))
			return
		}
		add(rcHead("Reconcile the replacement’s writes"))
		if g.preview == nil {
			help("Keep both machines blocked. Check the replacement and its paired receiver. Use a fresh read-only export from the replacement and the independent client log. Never repeat a write with an uncertain result.")
			row(button("Get recovery template", "template", false))
			if g.template != nil {
				add(v.rcDocument(g.template, "Recovery report template", "SIMM-return-recovery.json")...)
				help("Set observedAt to the UTC observation time after the hold and block. Use a new report reference. List IDs and SHA-256 results in commit order under acknowledged and recovered. Verify every outcome before leaving unconfirmed empty. Evidence expires after ten minutes.")
			}
			inv := &rvInv{raw: g.raw}
			add(v.rcReport(inv, "Choose the recovery report", 24, func() { g.raw = inv.raw; g.fields = rcFields{} })...)
			row(button("Compare acknowledged writes", "preview", true))
			return
		}
		p, l := g.preview, g.preview.Loss
		add(kvGrid([][2]string{{"Report", p.Report}, {"Owner", p.Owner}, {"Protected fallback", p.Rollback}, {"Acknowledged", itoa(l.Expected)}, {"On replacement", itoa(l.Observed)},
			{"Differences", fmt.Sprintf("%d missing · %d altered · %d repeated · %d unexpected", l.Missing, l.Altered, l.Duplicates, l.Unexpected)}}))
		changeReport()
		if len(p.Problems) > 0 {
			for _, line := range p.Problems {
				add(rcProblem(line))
			}
			return
		}
		add(confirm(r.Server, "The replacement alone owns the data. The original is isolated on the approved receiver media.", "All writers are stopped and I accounted for every acknowledgement.")...)
		help("Resume compares both disks again. Both machines stay blocked. Cutover, startup and each change in client access need separate approval.")
		row(button("Resume reverse copy", "resume-return", true))
	}
	report := func(final bool) {
		if g.preview == nil {
			if final {
				help("After cutover, compare the staged original with the frozen replacement. Include every acknowledged write and the same protected fallback.")
			} else {
				help("Before copying, compare the last shared point with both servers. The original must still match that point.")
			}
			help("Ask the workload owner for a JSON report from read-only copies. Include stable file and share IDs, content and permission hashes, and the independent transaction log. Keep the full report with the recovery ticket.")
			row(button("Get the report template", "template", false))
			if g.template != nil {
				add(v.rcDocument(g.template, "Owner report template", "SIMM-return-"+step+".json")...)
				add(v.buildReport(g, final))
			}
			inv := &rvInv{raw: g.raw}
			add(v.rcReport(inv, "Choose the owner’s report", 24, func() { g.raw = inv.raw; g.fields = rcFields{} })...)
			if g.raw != "" && g.assembly != nil && g.template == nil {
				raw := g.raw
				row(ui.SecondaryButton("Save report JSON…", "", func() {
					var val any
					if json.Unmarshal([]byte(raw), &val) != nil {
						v.err = "Check the assembled report format."
						v.render()
						return
					}
					d := ui.NewDrawer("Owner report", ui.VBox(10, v.rcDocument(val, "Owner report", "SIMM-return-"+step+".json")...))
					d.Width = 640
					d.Open(v.r.ctx)
				}))
			}
			row(button("Preview changes", "preview", true))
			return
		}
		changeReport()
		pk, ok := v.guidePreview(g.preview)
		add(pk...)
		if !ok {
			return
		}
		if !final {
			ai := formInput("", 0)
			ai.Value = v.address
			ai.OnChange = func(s string) { v.address = s }
			add(formField("Original receiver address on another network (optional)", ai))
		}
		if gd.Hold != "" {
			add(reference())
		}
		if final {
			add(confirm(r.Server, "The replacement is shut down and isolated. The original alone may start.", "")...)
			help("Verify the replacement is off and client traffic is blocked outside both servers. This sends one restart request to the original. Keep the replacement isolated.")
			if r.Access != nil && r.Access.Choice.Restore {
				help("After that one request, the console checks the original and restores missing network settings. Wait for confirmation before allowing a client test.")
			}
			row(button("Start the original once", "finish", true))
		} else {
			add(confirm(r.Server, "The replacement alone accepts writes. The original is isolated on the approved media.", "")...)
			help("This starts a reverse job that writes changes onto the original disks. Keep the protected fallback until the return is complete.")
			row(button("Approve and start reverse copy", "connect", true))
		}
	}

	stageName := rvStageNames[step]
	if stageName == "" {
		stageName = "Check the current return"
	}
	add(rcHead(stageName))
	writer := owners[gd.Writer]
	if writer == "" {
		writer = "Check ownership"
	}
	fb := ""
	if gd.Initial != nil {
		fb = gd.Initial.Rollback
	}
	add(kvGrid([][2]string{{"Last recorded writer", writer}, {"Shared point", FmtWhen(gd.Boundary.Point, now, true)}, {"Operation", r.ID}, {"Fallback", fb}}, "Operation"))
	if rc := gd.Recovered; rc != nil {
		add(kvGrid([][2]string{{"Last recovery review", rc.Report}, {"Reviewed", FmtWhen(rc.At, now, true)}, {"Acknowledged writes", itoa(rc.Loss.Expected)}}))
	}
	if r.Access != nil && r.Access.State != "removed" || step == "copying" && !frozen && gd.Hold == "" {
		var opt []ui.Widget
		if r.Access != nil {
			opt = append(opt, formHelp("Client access · "+isoSummary(r.Access)+" (last recorded)"))
		}
		label := "Set up client isolation…"
		if r.Access != nil {
			label = "Client isolation…"
		}
		rec := r
		opt = append(opt, ui.SecondaryButton(label, "", func() {
			v.iso = v.r.openIsolation(rec.Agent, rec.Job, rec)
			v.iso.onClosed = func() {
				if v.iso != nil && (v.iso.changed || v.iso.record != nil && v.iso.record.Access != nil && v.iso.record.Access.Choice.Applications) {
					go v.r.load()
					v.guide = nil
					v.load()
				}
				v.iso = nil
			}
		}))
		h := ui.HBox(8, opt...)
		h.Align = ui.AlignCenter
		add(h)
	}
	if gd.Hold != "" {
		add(rcProblem("On hold · " + gd.Hold + ". Preserve both copies and document how the issue was resolved."))
	}
	switch {
	case step == "review":
		help("Boot the original from its failback media and keep client access blocked on it. Verify the original disk identities before continuing.")
		if r.Media != "" {
			add(kvGrid([][2]string{{"Media", r.Media}}, "Media"))
		}
		report(false)
		pause()
	case step == "seeding":
		help("The copy request was saved. Look for that exact reverse job on the paired replacement before doing anything else.")
		row(button("Find the saved job", "find-seed", true))
		if !gd.Retried {
			help("Only if the investigation found no job, request one new review. The console checks the agent again. This step sends no copy request.")
			add(reference())
			add(confirm(r.Server, "I verified no reverse job was created. Only the replacement accepts writes.", "")...)
			row(button("Reopen review once", "retry-review", false))
		}
	case step == "copying":
		openB := ui.SecondaryButton("Open the reverse job", "", func() { v.openJob(r.ReverseJob, false) })
		btns = append(btns, openB)
		var cut *ui.Button
		switch {
		case gd.Hold != "" && gd.ReviewOnInterrupt:
			row(openB)
			recover()
		case gd.Hold != "":
			row(openB)
			add(reference())
			s := "I verified the replacement alone serves clients and the original is isolated."
			if frozen {
				s = "I verified that both servers are still isolated and writes remain frozen."
			}
			add(confirm(r.Server, s, "")...)
			help("After the issue is resolved, resume the paused reverse job separately. Verify that only the approved copy is running.")
			row(button("Record resolution", "resolve", true))
		case gd.ReviewOnInterrupt && gd.Recovered != nil && !frozen && r.Access != nil:
			row(openB)
			add(v.comparePanel(r, g, freeze)...)
		case gd.Recovered != nil && !frozen && (reverse == nil || reverse.Status.ReturnReview != gd.Recovered.Digest):
			row(openB)
			help("Check the reverse job on the replacement. Reopen this return when the new disk comparison finishes. If the agent still shows the earlier pause, record a new hold and review fresh evidence.")
		case paused:
			row(openB)
			add(rcProblem("The reverse copy was paused. Record a hold, block both machines in Client isolation and reconcile the independent client log before resuming."))
		case !frozen:
			row(openB)
			add(freeze()...)
		default:
			cut = ui.SecondaryButton("Review final cutover…", "", func() { v.openJob(r.ReverseJob, true) })
			btns = append(btns, cut)
			row(openB, cut)
			help("Use the reverse job’s cutover checks to send the final changes and shut down the replacement. Reopen this return from the forward job when the cutover finishes. The final report template needs that job’s verified completion.")
			report(true)
		}
		if gd.Hold == "" {
			pause()
		}
	case step == "starting":
		if r.Access != nil && r.Access.Choice.Restore {
			add(isoStartupKids(r.Access, now, v.r)...)
			t := " Open Client isolation if a manual check is needed."
			if r.Access.Choice.Background || r.Access.Choice.Applications {
				t = " Review saved results in Client isolation."
			}
			help("Keep the replacement off and client access blocked. A lost reply does not trigger a second restart." + t)
			if v.timer != nil {
				v.timer.Stop()
			}
			if isoWaiting(r.Access) {
				rec := r
				v.timer = time.AfterFunc(5*time.Second, func() {
					v.r.onUI(func() {
						if !v.closed && !v.busy && v.record == rec {
							v.load()
						}
					})
				})
			}
			break
		}
		add(rcProblem("The original may have started. Keep client access blocked. Check power and disk identity on both servers. The application may answer before its agent starts. The console will not repeat the restart."))
		add(reference())
		add(confirm(host, "The replacement is shut down and isolated. Only the original can write.", "I verified the original is running from its own disks.")...)
		row(button("Record confirmed ownership", "reconcile", true))
	case step == "client":
		if r.Access != nil && r.Access.Startup != nil {
			add(isoStartupKids(r.Access, now, v.r)...)
		}
		if r.Access != nil && (r.Access.Pending || r.Access.State != "test-original") {
			help("Use Client isolation to allow only the test client on the original. Keep the replacement off.")
			break
		}
		if r.RecoveryHold != "" {
			add(rcProblem(r.RecoveryHold))
			break
		}
		automated := r.Access != nil && r.Access.Choice.Applications
		clientFields := [][2]string{{"expected", "Expected ID"}, {"read", "ID read from the original"}}
		if automated {
			if r.Application == nil || !r.Application.Passed {
				m := "Waiting for application checks."
				if r.Application != nil {
					m = r.Application.Message
				}
				help(m + " Review the result in Client isolation.")
				break
			}
			help("The Target Service verified the share and database writes. Keep the replacement off. Confirm the endpoint and review the saved results.")
			if gd.Final != nil && gd.Final.LastCommit != nil && gd.Final.LastCommit != "" && gd.Final.LastCommit != false {
				help("Read the last acknowledged ID from the original and confirm it matches the report.")
			} else {
				clientFields = nil
			}
		} else {
			help("Verify the replacement is off and the original is serving from its own disks. Allow only the test client. Confirm the endpoint, read the last acknowledged ID, then write and read back a new ID. For files, read a known value. Use short non-sensitive IDs.")
			clientFields = append(clientFields, [2]string{"write", "New ID written"}, [2]string{"readBack", "New ID read back"})
		}
		if len(clientFields) > 0 {
			var ins []ui.Widget
			for _, p := range clientFields {
				ins = append(ins, rcInput(fields, p[0], p[1]))
			}
			add(rcGrid(ins...))
		}
		add(reference())
		add(confirm(host, "The original alone accepts writes. The replacement is isolated.", "I checked the network name, application services and client endpoint.")...)
		row(button("Verify the client report", "client", true))
	case step == "protection":
		if r.Access != nil && (r.Access.Pending || r.Access.State != "original") {
			help("The client check passed. Use Client isolation to open the original before starting the replacement on receiver media.")
			break
		}
		help("Create a new forward job on the original using the same disks and destination. Run a verified copy after the client check. Keep the fallback while the new job is catching up.")
		row(ui.SecondaryButton("Set up a new forward job…", "", func() { v.closeNow(); v.r.openEditor(r.Agent, nil) }))
		opts := []ui.Option{{Value: "", Text: "Choose a job…"}}
		if a, ok := v.r.agent(r.Agent); ok {
			for _, j := range a.Live.Jobs {
				s := j.Spec
				if s.ID == "" || s.ID == r.Job || s.ID == r.ReverseJob || s.ReturnID != "" || len(s.Disks) == 0 {
					continue
				}
				n := s.Name
				if n == "" {
					n = s.ID
				}
				opts = append(opts, ui.Option{Value: s.ID, Text: n})
			}
		}
		jobs := pageSelect(opts, fields.str("forward"))
		var verify *ui.Button
		verify = ui.SecondaryButton("Review a full verification…", "", func() {
			id := jobs.Value
			_, j, ok := v.r.job(r.Agent, id)
			if id == "" || !ok || j.Spec.ReturnID != "" || id == r.Job || id == r.ReverseJob {
				return
			}
			v.openJob(id, false)
			v.r.verifyWhenReady(r.Agent, id)
		})
		verify.Disabled = jobs.Value == ""
		jobs.OnChange = func(s string) { fields["forward"] = s; verify.Disabled = s == ""; v.r.relayout() }
		add(formField("New forward job", jobs))
		row(verify)
		if len(opts) == 1 {
			help("No new forward job is visible yet. Refresh the job list and reopen this return.")
		}
		add(confirm(host, "Only the original accepts writes. The fallback is still protected.", "")...)
		help("When the new point is verified, the console closes the return and removes its failback media. Keep or release the separate fallback according to your recovery policy.")
		row(button("Check proof and finish", "protect", true))
	case done:
		if step == "complete" {
			help("A new verified forward copy protects the original. Review the return history before releasing the separate fallback.")
		} else {
			help("No reverse copy was authorized.")
		}
		if r.Media != "" {
			add(rcProblem("Eject the media and delete it. It contains the receiver’s pairing information."))
			b := ui.SecondaryButton("Delete the failback media", "", func() { v.post(map[string]any{"action": "deletemedia", "id": r.ID}, nil) })
			btns = append(btns, b)
			row(b)
		}
	}
	events := gd.Events
	historyLines := func() []ui.Widget {
		var out []ui.Widget
		for i, e := range events {
			parts := []string{FmtWhen(e.At, now, true)}
			st := rvStageNames[e.Step]
			if st == "" {
				st = e.Step
			}
			w := owners[e.Writer]
			if w == "" {
				w = e.Writer
			}
			for _, s := range []string{st, w, e.Reference} {
				if s != "" {
					parts = append(parts, s)
				}
			}
			out = append(out, formHelp(itoa(i+1)+". "+strings.Join(parts, " · ")))
		}
		return out
	}
	if done {
		add(rcHead("Return history"))
		add(historyLines()...)
	} else {
		add(ui.NewLinkButton("Return history", func() {
			d := ui.NewDrawer("Return history", ui.VBox(6, historyLines()...))
			d.Width = 600
			d.Open(v.r.ctx)
		}))
	}
	if v.busy {
		for _, b := range btns {
			b.Disabled = true
		}
	}
	return kids
}
