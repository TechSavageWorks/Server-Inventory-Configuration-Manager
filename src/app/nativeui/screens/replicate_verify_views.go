package screens

import (
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The Test failover, Applications, Services and Findings views of
// Verification (vrTests, vrApps, vrServices, vrFindings).

// vrGuide is .vr-guide: numbered steps.
func vrGuide(steps ...string) *ui.Box {
	b := ui.VBox(14)
	b.Style.Padding = ui.Insets{Top: 4, Bottom: 4}
	for i, s := range steps {
		n := &vrNumber{n: strconv.Itoa(i + 1)}
		row := ui.HBox(10, n, grow(vrText(s)))
		row.Align = ui.AlignStart
		if len(s) < 60 {
			row.Align = ui.AlignCenter
		}
		b.Children = append(b.Children, row)
	}
	return b
}

// vrNumber is a step's number in its round badge.
type vrNumber struct {
	ui.Node
	n string
}

func (b *vrNumber) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 24, H: 24} }
func (b *vrNumber) Layout(_ *ui.Ctx, r ui.Rect)      { b.Bounds = r }
func (b *vrNumber) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (b *vrNumber) Paint(x *ui.Ctx, c ui.Canvas) {
	r := ui.Rect{X: b.Bounds.X, Y: b.Bounds.Y, W: 24, H: 24}
	c.FillRoundRect(r, 12, softBlue(x))
	f := x.Theme.SansFont(13, ui.WeightSemibold)
	ui.TextCentered(c, f, vrInk(x.Theme, ui.Hex("#164fc0")), r.X+(r.W-c.MeasureText(f, b.n).W)/2, r, b.n)
}

func nonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// tests is vrTests.
func (v *vrWin) tests() []ui.Widget {
	v.testDraft = false
	d := v.data
	out := v.vrSummary("test-failover")
	list := d.Verification.Tests
	if len(list) == 0 {
		help := vrPanel(vrH3("Verify a test copy"))
		if d.Live {
			help.Children = append(help.Children, vrNote("Live Windows file jobs do not start a receiver VM. Check the applications on the source and the replacement in Applications. A rehearsal never counts as a production check."))
		} else {
			help.Children = append(help.Children,
				vrGuide("Start a test failover on the target platform or use Start VMs from copies on the receiving Hyper-V host.",
					"Use the isolated VM console to check startup and a representative workflow. Record who checked and what worked.",
					"End the test in this application. A pass requires confirmed cleanup and matching copy settings."),
				vrNote("This console can link a Hyper-V copy only when one paired job matches the local receiver, recovery point and every disk."))
		}
		out = append(out, help)
	}
	for i := len(list) - 1; i >= 0; i-- {
		t := list[i]
		o, current := t.Result, d.CurrentTests[t.ID]
		status, label := "unknown", "No result"
		switch {
		case !current:
			status, label = "stale", "Historical"
		case t.Cleanup != "removed":
			status, label = "warn", "Cleanup pending"
		case t.StartUnconfirmed:
			status, label = "warn", "Startup unconfirmed"
		case o != nil:
			status, label = o.Status, "Test failed"
			if o.Status == "pass" {
				label = "Test passed"
			}
		}
		panel := vrPanel(vrLine(true, vrH3(t.Name+" · "+v.when(t.Started)), vrStatus(status, label)),
			vrText(t.Platform+" · "+t.Server+" · "+t.SourceVM))
		clean := map[string]string{"running": "Test running", "incomplete": "Removal unconfirmed", "removed": "Removed " + v.when(t.Updated)}[t.Cleanup]
		if clean == "" {
			clean = "Cleanup unknown"
		}
		panel.Children = append(panel.Children, vrNote("Recovery point "+v.when(t.RecoveryPoint)+" · "+clean))
		if o != nil {
			res := "Failed"
			if o.Status == "pass" {
				res = "Passed"
			}
			panel.Children = append(panel.Children, vrText(res+" · "+o.Owner+" · "+v.when(o.At)+" — "+o.Note))
		}
		tt := t
		rev := t.Revision
		if rev == "" {
			rev = "unavailable"
		}
		panel.Children = append(panel.Children, v.vrDetailsLink("Copy details", t.Name+" copy details", func() ui.Widget {
			return vrNote("Job settings " + rev + " · Source " + tt.SourceID + " · Test VM " + tt.VMID)
		}))
		if o != nil && o.Status != "pass" {
			if b := v.linkFinding("test", o.Status, o.At, t.Name); b != nil {
				panel.Children = append(panel.Children, vrActions(b))
			}
		}
		if t.Cleanup != "removed" && (t.Platform == "scale" || t.Platform == "nutanix" || t.Platform == "proxmox") {
			x := TtTest{ID: t.ID, Name: t.Name, Platform: t.Platform, Server: t.Server, SourceVM: t.SourceVM, SourceID: t.SourceID, VMID: t.VMID, RecoveryPoint: t.RecoveryPoint, StartUnconfirmed: t.StartUnconfirmed, Agent: v.agent, Job: v.id}
			if st := v.r.tt; st != nil {
				for _, y := range st.Tests {
					if y.ID == t.ID {
						x.Agent, x.Job = y.Agent, y.Job
					}
				}
			}
			b := ui.SecondaryButton("Review cleanup…", "", func() { v.r.ttManage(x, v) })
			panel.Children = append(panel.Children, vrActions(b))
		}
		if t.StartUnconfirmed {
			n := "Startup was not confirmed. Use End test to finish cleanup."
			if t.Cleanup == "removed" {
				n = "Startup was not confirmed. Run a new isolated test."
			}
			panel.Children = append(panel.Children, vrNote(n))
			out = append(out, panel)
			continue
		}
		if o == nil && current && t.Cleanup != "incomplete" {
			panel.Children = append(panel.Children, v.testEntry(t))
		}
		out = append(out, panel)
	}
	return out
}

// testEntry records a test's result.
func (v *vrWin) testEntry(t VrTest) ui.Widget {
	var b *ui.Button
	var who, result, note *vrIn
	var check *ui.Checkbox
	ready := func() {
		v.testDraft = true
		b.Disabled = who.val() == "" || result.val() == "" || len([]rune(note.val())) < 4 || !check.Checked
		v.relayout()
	}
	who = vrField("Checked by", "", nil, "Operator name", ready)
	result = vrField("Result", "", [][2]string{{"", "Choose a result"}, {"pass", "Passed"}, {"fail", "Failed"}}, "", ready)
	note = vrField("What did you observe?", "", nil, "Leave out credentials and personal data", ready)
	check = vrTick(ui.NewCheckbox("I verified this isolated copy is the intended receiver and recovery point.", false, func(bool) { ready() }))
	b = ui.PrimaryButton("Record result", func() {
		v.send(map[string]any{"action": "test", "id": t.ID, "owner": who.val(), "status": result.val(), "note": note.val(), "confirmed": check.Checked}, "Test result recorded.")
	})
	b.Disabled = true
	return vrEntry(vrFields(who.box, result.box), note.box, check, vrActions(b))
}

var vrKinds = [][2]string{{"https", "HTTPS page"}, {"http", "HTTP page"}, {"share", "Shared file"}, {"sql", "SQL database"}, {"service", "Windows service"}, {"workflow", "Owner workflow"}}

// vrAppName is vrAppName.
func vrAppName(c VrApp) string {
	for _, k := range vrKinds {
		if k[0] == c.Kind {
			return k[1] + " · " + c.Target
		}
	}
	return "Check · " + c.Target
}

// vrAppSpec is the editor's words for each check type.
var vrAppSpec = map[string][5]string{
	"https":    {"Page path", "/health", "Expected text", "System available", "Read a page on the paired host with certificate checks. HTTP 200 and the expected text must both match. Redirects are refused."},
	"http":     {"Page path", "/health", "Expected text", "System available", "Read an unencrypted page on the paired host. Use only a public status page. Redirects are refused."},
	"share":    {"Share and file", "Documents\\Welcome.txt", "Expected text (optional)", "Welcome", "Open a known file on the paired server using your current Windows sign-in. Text checks read up to 65,536 characters."},
	"sql":      {"Database name", "Orders", "Instance (optional)", "Default instance", "Use your Windows sign-in to verify the named database is online. No SQL statement is needed."},
	"service":  {"Service name", "W3SVC", "", "", "Ask the paired agent whether this exact service is running. This does not start it."},
	"workflow": {"Workflow", "Submit a test order", "Expected outcome", "Order appears in the queue", "The application owner records the observed result separately before and after the move."},
}

// appEditor is vrAppEditor.
func (v *vrWin) appEditor(apps []VrApp, current int) ui.Widget {
	var old VrApp
	if current >= 0 && current < len(apps) {
		old = apps[current]
	}
	title := "Add a check"
	if old.Kind != "" {
		title = "Edit check"
	}
	kindV := old.Kind
	if kindV == "" {
		kindV = "https"
	}
	details := newAutoGrid(190, 10)
	desc := vrNote("")
	var target, expected *vrIn
	var kind *vrIn
	draw := func() {
		spec, same := vrAppSpec[kind.val()], kind.val() == old.Kind
		tv, ev := "", ""
		if same {
			tv, ev = old.Target, old.Expected
		}
		target = vrField(spec[0], tv, nil, spec[1], nil)
		details.Children = []ui.Widget{target.box}
		expected = nil
		if spec[2] != "" {
			expected = vrField(spec[2], ev, nil, spec[3], nil)
			details.Children = append(details.Children, expected.box)
		}
		desc.Text = spec[4]
		v.relayout()
	}
	kind = vrField("Check type", kindV, vrKinds, "", func() { draw() })
	draw()
	var acts []ui.Widget
	if len(apps) > 0 {
		acts = append(acts, ui.SecondaryButton("Cancel", "", func() { v.editor = nil; v.draw() }))
	}
	acts = append(acts, ui.PrimaryButton("Save check", func() {
		list := append([]VrApp(nil), apps...)
		e := VrApp{Kind: kind.val(), Target: target.val()}
		if expected != nil {
			e.Expected = expected.val()
		}
		if e.Target == "" {
			v.message("Enter the item to check.", true)
			return
		}
		if current < 0 {
			list = append(list, e)
		} else {
			list[current] = e
		}
		v.send(map[string]any{"action": "plan", "apps": list, "rto": v.data.Verification.RTO}, "Application checks saved. Run them on the reviewed server.")
	}))
	return vrPanel(vrH3(title), vrFields(kind.box), details, desc,
		vrNote("Do not enter secrets. Changing the checks makes earlier results and approvals historical."), vrActions(acts...))
}

// ownerEntry is vrOwner: the application owner's observation.
func (v *vrWin) ownerEntry(index int, phase string) ui.Widget {
	var record *ui.Button
	var copyIn, who, result, note *vrIn
	var confirm *ui.Checkbox
	ready := func() {
		record.Disabled = !confirm.Checked || result.val() == "" || who.val() == "" || len([]rune(note.val())) < 4
		v.relayout()
	}
	var fields []ui.Widget
	if phase == "rehearsal" {
		choices := [][2]string{{"", "Other isolated rehearsal"}}
		for _, t := range v.data.Verification.Tests {
			if v.data.CurrentTests[t.ID] && t.Cleanup == "running" {
				choices = append(choices, [2]string{t.ID, t.Name})
			}
		}
		if len(choices) > 1 {
			copyIn = vrField("Test copy", choices[1][0], choices, "", nil)
			fields = append(fields, copyIn.box)
		}
	}
	who = vrField("Application owner", "", nil, "Name", ready)
	result = vrField("Workflow result", "", [][2]string{{"", "Choose a result"}, {"pass", "Passed"}, {"fail", "Failed"}}, "", ready)
	fields = append(fields, who.box, result.box)
	note = vrField("Observed outcome", "", nil, "Briefly describe the result without sensitive details", ready)
	where := map[string]string{"source": "the source", "rehearsal": "an isolated rehearsal", "moved": "the moved server"}[phase]
	confirm = vrTick(ui.NewCheckbox("The owner checked this on "+where+".", false, func(bool) { ready() }))
	record = ui.PrimaryButton("Record observation", func() {
		v.send(map[string]any{"action": "observe", "phase": phase, "index": index, "id": copyIn.val(), "owner": who.val(), "status": result.val(), "note": note.val(), "confirmed": confirm.Checked}, "Owner observation recorded.")
	})
	record.Disabled = true
	return vrEntry(vrFields(fields...), note.box, confirm, vrActions(record))
}

// appResult is vrAppResult.
func (v *vrWin) appResult(r VrAppResult, old bool) ui.Widget {
	t := map[string]string{"source": "Source", "rehearsal": "Rehearsal", "moved": "After move"}[r.Phase]
	if t == "" {
		t = "Check"
	}
	if old {
		t += " · Historical"
	}
	return vrEntry(vrLine(false, vrStatus(r.Status, ""), ui.Text(t, 13, ui.WeightBold, ui.ToneText)),
		vrNote(nonEmpty(r.Origin, r.Owner, r.Endpoint, v.when(r.At))), vrText(r.Note))
}

// apps is vrApps.
func (v *vrWin) apps() []ui.Widget {
	d := v.data
	journal := d.Verification
	apps := journal.Apps
	actual := d.Phase
	if actual == "" {
		actual = "source"
	}
	phase := actual
	if v.rehearse && actual == "source" {
		phase = "rehearsal"
	}
	manual := phase == "rehearsal"
	hasAuto := false
	for _, a := range apps {
		if !manual && a.Kind != "workflow" {
			hasAuto = true
		}
	}
	var out []ui.Widget
	if v.editor != nil || len(apps) == 0 {
		cur := -1
		if v.editor != nil {
			cur = *v.editor
		}
		out = append(out, v.appEditor(apps, cur))
		if len(apps) > 0 {
			return out
		}
	}
	if len(apps) > 0 {
		out = append(out, v.vrSummary("application")...)
		var bar []ui.Widget
		if actual == "source" {
			which := vrField("Checking", phase, [][2]string{{"source", "Source before move"}, {"rehearsal", "Isolated rehearsal"}}, "", nil)
			which.sel.OnChange = func(val string) { v.rehearse = val == "rehearsal"; v.owner = nil; v.draw() }
			which.box.Base().FixedW = 159
			bar = append(bar, which.box)
		} else {
			bar = append(bar, ui.Text("Moved server", 13, ui.WeightBold, ui.ToneText))
		}
		if len(apps) < 16 {
			bar = append(bar, ui.SecondaryButton("Add check", "", func() { v.editor = intp(-1); v.draw() }))
		}
		if hasAuto {
			bar = append(bar, ui.PrimaryButton("Run checks", func() {
				v.send(map[string]any{"action": "run", "index": -1, "phase": phase}, "Results saved. Review each check below.")
			}))
		}
		line := ui.HBox(10, bar...)
		line.Align = ui.AlignCenter
		out = append(out, line)
		n := "The paired agent must confirm it is the moved server for this job."
		switch {
		case manual:
			n = "Record observations from the isolated console. No request goes to the application."
		case actual == "source":
			n = "Use the paired source for a 24-hour baseline. A workflow needs the owner’s observation."
		}
		out = append(out, vrNote(n))
	}
	if v.editor == nil {
		out = append(out, v.ownerGoal())
	}
	var runs []VrAppResult
	for i := len(journal.AppResults) - 1; i >= 0; i-- {
		runs = append(runs, journal.AppResults[i])
	}
	for i, c := range apps {
		i, c := i, c
		var row *VrAppResult
		for k := range runs {
			r := runs[k]
			if r.Revision == d.Readiness.Revision && r.Phase == phase && r.Check.Kind == c.Kind && r.Check.Target == c.Target && r.Check.Expected == c.Expected && (phase != "moved" || r.Cutover == d.Cutover) {
				row = &runs[k]
				break
			}
		}
		head := []ui.Widget{vrH3(vrAppName(c))}
		if row == nil {
			head = append(head, vrStatus("unknown", "Unchecked"))
		}
		panel := vrPanel(vrLine(true, head...))
		if c.Expected != "" {
			p := "Expected · "
			if c.Kind == "sql" {
				p = "Instance · "
			}
			panel.Children = append(panel.Children, vrNote(p+c.Expected))
		}
		if row != nil {
			panel.Children = append(panel.Children, v.appResult(*row, false))
		}
		var acts []ui.Widget
		if row != nil {
			if b := v.linkFinding("application", row.Status, row.At, c.Target); b != nil {
				acts = append(acts, b)
			}
		}
		if v.removeApp != nil && *v.removeApp == i {
			panel.Children = append(panel.Children, vrNote("Removing this check changes the reviewed settings. The history stays available."))
			acts = append(acts, ui.SecondaryButton("Keep", "", func() { v.removeApp = nil; v.draw() }),
				ui.SecondaryButton("Confirm removal", "", func() {
					var keep []VrApp
					for n, a := range apps {
						if n != i {
							keep = append(keep, a)
						}
					}
					v.send(map[string]any{"action": "plan", "apps": keep, "rto": journal.RTO}, "Check removed.")
				}))
			panel.Children = append(panel.Children, vrActions(acts...))
			out = append(out, panel)
			continue
		}
		acts = append(acts, ui.SecondaryButton("Remove", "", func() { v.removeApp = intp(i); v.draw() }),
			ui.SecondaryButton("Edit", "", func() { v.editor = intp(i); v.draw() }))
		var entry ui.Widget
		if manual || c.Kind == "workflow" {
			open := v.owner != nil && *v.owner == i
			t := "Record outcome"
			if open {
				t = "Cancel"
				entry = v.ownerEntry(i, phase)
			}
			acts = append(acts, ui.SecondaryButton(t, "", func() {
				if open {
					v.owner = nil
				} else {
					v.owner = intp(i)
				}
				v.draw()
			}))
		} else {
			t := "Check now"
			if row != nil {
				t = "Retest"
			}
			acts = append(acts, ui.SecondaryButton(t, "", func() {
				v.send(map[string]any{"action": "run", "index": i, "phase": phase}, "New result saved.")
			}))
		}
		panel.Children = append(panel.Children, vrActions(acts...))
		if entry != nil {
			panel.Children = append(panel.Children, entry)
		}
		out = append(out, panel)
	}
	if len(runs) > 0 {
		out = append(out, v.vrFoldPanel("Application history · "+strconv.Itoa(len(runs)), "Application history", func() ui.Widget {
			b := ui.VBox(9)
			for _, r := range runs {
				old := r.Revision != d.Readiness.Revision || r.Phase == "moved" && r.Cutover != d.Cutover
				b.Children = append(b.Children, ui.Text(vrAppName(r.Check), 13, ui.WeightBold, ui.ToneText), v.appResult(r, old))
			}
			return b
		}))
	}
	return out
}

// ownerGoal is trendOwnerGoal: the recovery time goal.
func (v *vrWin) ownerGoal() ui.Widget {
	rec := v.data.Verification
	label := "Set a recovery time goal (RTO)"
	if rec.RTO > 0 {
		label = "Access goal (RTO) · " + trendDuration(float64(rec.RTO*60))
	}
	return v.vrFoldPanel(label, "Recovery time goal", func() ui.Widget {
		b := ui.VBox(10, vrNote("Trends measures when the application owner confirms all selected workflows on the moved server. A successful boot alone cannot confirm access."))
		if v.data.Phase == "moved" {
			b.Children = append(b.Children, vrNote("The original goal stays with the completed move."))
			return b
		}
		val := ""
		if rec.RTO > 0 {
			val = strconv.Itoa(rec.RTO)
		}
		in := vrField("Access goal in minutes", val, nil, "Optional", nil)
		in.box.Base().FixedW = 220
		save := ui.SecondaryButton("Save goal", "", func() {
			s := in.val()
			n, err := strconv.Atoi(s)
			if s != "" && (err != nil || len(s) > 5 || n < 1 || n > 10080) {
				v.message("Enter 1 to 10,080 minutes or leave the goal blank.", true)
				return
			}
			v.send(map[string]any{"action": "plan", "apps": rec.Apps, "rto": n}, "Access goal saved. Review the checks for this revision.")
		})
		row := ui.HBox(10, in.box, save)
		row.Align = ui.AlignEnd
		b.Children = append(b.Children, row, vrNote("Changing the goal starts a new review. Previous checks remain in the history."))
		return b
	})
}

// services is vrServices.
func (v *vrWin) services() []ui.Widget {
	d := v.data
	plan := d.Verification.ServicePlan
	after := d.Phase == "moved"
	var runs []VrRun
	for i := len(d.Verification.ServiceRuns) - 1; i >= 0; i-- {
		runs = append(runs, d.Verification.ServiceRuns[i])
	}
	running := len(runs) > 0 && runs[0].State == "running" && runs[0].Cutover == d.Cutover
	out := v.vrSummary("services")
	if !d.Live || len(d.Stops) == 0 {
		n := "Destination startup is available on a live Windows file job. The service selection on a disk job applies to the source."
		if d.Live {
			n = "Choose the services to stop in Change before saving a startup plan. If none need to stop, record that decision in Change."
		}
		out = append(out, vrPanel(vrH3("Destination startup"), vrNote(n)))
	}
	if plan != nil {
		t := "Verify only"
		if plan.Mode == "start" {
			t = "Start and verify"
		}
		st, lab := "stale", "Review again"
		if d.ServiceCurrent {
			st, lab = "pending", "Saved plan"
		}
		p := vrPanel(vrLine(true, vrH3(t), vrStatus(st, lab)), vrNote("Reviewed "+v.when(plan.Saved)+" · Up to "+strconv.Itoa(plan.Timeout)+" seconds per service"))
		if len(plan.Names) == 0 {
			p.Children = append(p.Children, vrNote("No selected services were running at review. Verify the exclusions after cutover. No services will be started."))
		} else {
			p.Children = append(p.Children, vrGuide(plan.Names...))
		}
		if len(plan.Skipped) > 0 {
			p.Children = append(p.Children, vrNote("Already stopped on the source · "+strings.Join(plan.Skipped, ", ")+". Someone stopped these before the cutover. Their startup type is put back at the cutover and the after-cutover checks check them on the moved server."))
		}
		if !after {
			p.Children = append(p.Children, vrNote("The agent checks which services actually stopped during the move. A changed dependency order requires review."))
		}
		out = append(out, p)
	}
	if d.Live && len(d.Stops) > 0 && !after {
		t := "Plan destination startup"
		if plan != nil {
			t = "Change the plan"
		}
		mv, tv := "verify", "60"
		if plan != nil {
			mv, tv = plan.Mode, strconv.Itoa(plan.Timeout)
		}
		mode := vrField("After the move", mv, [][2]string{{"verify", "Verify only"}, {"start", "Start and verify"}}, "", nil)
		secs := vrField("Timeout per service (seconds)", tv, nil, "", nil)
		var acts []ui.Widget
		if plan != nil {
			acts = append(acts, ui.SecondaryButton("Remove plan", "", func() {
				v.send(map[string]any{"action": "service-plan", "mode": "remove"}, "Destination plan removed.")
			}))
		}
		acts = append(acts, ui.PrimaryButton("Read dependencies and save", func() {
			n, err := strconv.Atoi(secs.val())
			if err != nil || n < 5 || n > 180 {
				v.message("Choose a timeout of 5 to 180 seconds.", true)
				return
			}
			v.send(map[string]any{"action": "service-plan", "mode": mode.val(), "timeout": n}, "Service order saved. Check the list before cutover.")
		}))
		out = append(out, vrPanel(vrH3(t),
			vrNote("The source stops "+strings.Join(d.Stops, ", ")+". The agent checks which services depend on it and reverses the stop order for the moved server."),
			vrFields(mode.box, secs.box),
			vrNote("Saving a plan does not start services. After cutover, confirm the moved server and run the plan here. A rehearsal never starts destination services."),
			vrActions(acts...)))
	}
	if after && plan != nil && !running {
		if d.ServiceProblem != "" || d.ServiceReview == "" || d.Computer == "" {
			p := d.ServiceProblem
			if p == "" {
				p = "Refresh to verify the moved server and its stop list."
			}
			out = append(out, vrHero("Check destination ownership", p, "warn", ""))
		} else {
			what := "Only the recorded exclusions will be checked."
			switch {
			case plan.Mode == "start":
				what = "This can start the listed services. Windows verifies each one before proceeding."
			case len(plan.Names) > 0:
				what = "This reads service status only."
			}
			bt := "Verify services"
			if plan.Mode == "start" {
				bt = "Start and verify services"
			}
			var run *ui.Button
			// Rule 55: tick boxes unless Settings asks for typed names; the
			// computer the console read is sent with them.
			var check, host *ui.ConfirmTick
			ready := func(bool) { run.Disabled = !check.Checked || !cfmOk(host); v.relayout() }
			check = ui.NewConfirmTick("I confirmed the original server is isolated and this is the active replacement.", ready)
			act := "service status is read"
			if plan.Mode == "start" {
				act = "the listed services may be started"
			}
			host = typedAs(ui.NewConfirmTick("I understand "+act+" on "+d.Computer, ready), d.Computer, "")
			run = ui.PrimaryButton(bt, func() {
				cfmAsk(v.r.ctx, bt+" on "+d.Computer+"?", []string{what}, bt, func() {
					v.send(map[string]any{"action": "run-services", "confirmed": check.Checked, "computer": cfmVal(host), "review": d.ServiceReview}, "Request recorded. Waiting for the moved server.")
				})
			})
			run.Disabled = true
			out = append(out, vrPanel(vrH3("Run on "+d.Computer), vrNote("Moved server · Cut over "+v.when(d.Cutover)+". "+what), check, host, vrActions(run)))
		}
	}
	for _, it := range runs {
		t := "Verification"
		if it.Plan.Mode == "start" {
			t = "Startup"
		}
		var badge *ui.Box
		switch it.State {
		case "running":
			badge = vrStatus("pending", "In progress")
		case "interrupted":
			badge = vrStatus("warn", "Interrupted")
		default:
			badge = vrStatus(it.State, "")
		}
		card := vrPanel(vrLine(true, vrH3(t+" · "+v.when(it.Started)), badge))
		for _, o := range it.Outcomes {
			line := []ui.Widget{vrStatus(o.Status, ""), ui.Text(o.Name, 13, ui.WeightBold, ui.ToneText), vrNote(v.when(o.At))}
			if b := v.linkFinding("service", o.Status, o.At, o.Name); b != nil {
				line = append(line, b)
			}
			card.Children = append(card.Children, vrEntry(vrLine(false, line...), vrNote(o.Detail)))
		}
		if it.State == "interrupted" {
			card.Children = append(card.Children, vrNote("Check the current state before requesting another run. No start was replayed."))
		}
		out = append(out, card)
	}
	if running {
		v.message("Checking service status…", false)
		v.stopTimer()
		v.timer = afterFunc(3, func() {
			v.r.onUI(func() {
				if !v.closed && v.tab == "services" && !v.busy {
					v.send(map[string]any{"action": "get"}, "")
				}
			})
		})
	}
	return out
}

var vrAreas = [][2]string{{"application", "Applications"}, {"service", "Windows services"}, {"test", "Isolated testing"}, {"access", "File access"}, {"other", "Other follow-up"}}

func vrAreaName(k string) string {
	for _, a := range vrAreas {
		if a[0] == k {
			return a[1]
		}
	}
	return k
}

var vrSteps = map[string]string{"assign": "Assign owner", "correct": "Record correction", "pass": "Retest passed", "fail": "Retest failed", "resolve": "Sign off fix", "exception": "Accept exception", "reopen": "Reopen for review", "accept": "Record acceptance", "withdraw": "Withdraw acceptance"}
var vrPast = map[string]string{"assign": "Assigned", "correct": "Correction recorded", "pass": "Retest passed", "fail": "Retest failed", "resolve": "Signed off", "exception": "Exception accepted", "reopen": "Reopened", "accept": "Accepted by business owner", "withdraw": "Acceptance withdrawn"}
var vrStage = map[string]string{"assign": "Assigned", "correct": "Needs retest", "pass": "Needs sign-off", "fail": "Retest failed", "resolve": "Resolved", "exception": "Accepted exception", "reopen": "Reopened", "review": "Review again"}

// historyLink is vrHistory: a finding's or the acceptance's events.
func (v *vrWin) historyLink(title string, events []VrStep) ui.Widget {
	return v.vrDetailsLink("History · "+strconv.Itoa(len(events)), title, func() ui.Widget {
		b := ui.VBox(12)
		for _, e := range events {
			where := " · Source"
			if e.Scope.Phase == "moved" {
				where = " · After move"
			}
			b.Children = append(b.Children, ui.VBox(3, ui.Text(vrPast[e.Status]+" · "+e.Owner, 13, ui.WeightBold, ui.ToneText), vrNote(v.when(e.At)+where), vrText(e.Note)))
		}
		return b
	})
}

// editStep is vrEditStep.
func (v *vrWin) editStep(id string, allowed []string) ui.Widget {
	isNew, decision := v.follow == "new", v.follow == "decision"
	review := v.data.Review
	edit := vrEntry()
	var title, area, link, sel *vrIn
	if isNew {
		lv, av, kv := "", "application", ""
		if v.link != nil {
			lv, av, kv = v.link.Label, v.link.Category, v.link.Key
			if len([]rune(lv)) > 150 {
				lv = string([]rune(lv)[:150])
			}
		}
		title = vrField("Finding", lv, nil, "What needs attention?", nil)
		area = vrField("Area", av, vrAreas, "", nil)
		opts := [][2]string{{"", "Manual observation"}}
		for i := len(v.data.Links) - 1; i >= 0; i-- {
			e := v.data.Links[i]
			opts = append(opts, [2]string{e.Key, e.Label + " · " + v.when(e.At)})
		}
		link = vrField("Linked result", kv, opts, "", nil)
		attach := func() {
			area.sel.Disabled = false
			for _, e := range v.data.Links {
				if e.Key == link.val() {
					area.sel.Value = e.Category
					area.sel.Disabled = true
					if title.val() == "" {
						t := e.Label
						if len([]rune(t)) > 150 {
							t = string([]rune(t)[:150])
						}
						title.tf.Value = t
					}
				}
			}
			v.relayout()
		}
		link.sel.OnChange = func(string) { attach() }
		attach()
		edit.Children = append(edit.Children, vrH3("Add a finding"), title.box, vrFields(area.box, link.box))
	} else if !decision {
		var opts [][2]string
		for _, k := range allowed {
			opts = append(opts, [2]string{k, vrSteps[k]})
		}
		first := ""
		if len(allowed) > 0 {
			first = allowed[0]
		}
		sel = vrField("Next step", first, opts, "", nil)
		edit.Children = append(edit.Children, sel.box)
	}
	action := func() string {
		switch {
		case decision && review.Accepted:
			return "withdraw"
		case decision:
			return "accept"
		case isNew:
			return "assign"
		}
		return sel.val()
	}
	fields := ui.VBox(10)
	edit.Children = append(edit.Children, fields)
	var drawFields func()
	drawFields = func() {
		a := action()
		ownerLabel := "Retested by"
		switch {
		case decision:
			ownerLabel = "Business owner"
		case a == "assign" || a == "reopen":
			ownerLabel = "Finding owner"
		case a == "exception" || a == "resolve":
			ownerLabel = "Approved by"
		case a == "correct":
			ownerLabel = "Corrected by"
		}
		prompts := map[string]string{"assign": "Describe the issue and the next action", "correct": "What changed?", "pass": "What did you retest and observe?", "fail": "What still fails?", "resolve": "Why is the correction accepted?", "exception": "Why is this risk acceptable?", "reopen": "What needs another review?", "accept": "What did the owner verify?", "withdraw": "Why is acceptance being withdrawn?"}
		confirms := map[string]string{"pass": "I observed this successful retest.", "fail": "I observed this failed retest.", "resolve": "The owner reviewed the retest and accepts the fix.", "exception": "The owner accepts this exception. It does not change the original check or authorize cutover.", "accept": "The business owner confirmed the move and reviewed any accepted exceptions.", "withdraw": "The business owner withdrew acceptance."}
		var save *ui.Button
		var owner, note *vrIn
		var confirmed *ui.Checkbox
		validate := func() {
			save.Disabled = owner.val() == "" || len([]rune(note.val())) < 4 || isNew && len([]rune(title.val())) < 3 || confirmed != nil && !confirmed.Checked
			v.relayout()
		}
		owner = vrField(ownerLabel, "", nil, "Full name", validate)
		note = vrField("Observation", "", nil, prompts[a], validate)
		fields.Children = []ui.Widget{owner.box, note.box}
		if t := confirms[a]; t != "" {
			confirmed = vrTick(ui.NewCheckbox(t, false, func(bool) { validate() }))
			fields.Children = append(fields.Children, confirmed)
		}
		if title != nil {
			title.tf.OnChange = func(string) { validate() }
		}
		st := vrSteps[a]
		if isNew {
			st = "Save finding"
		}
		save = ui.PrimaryButton(st, func() {
			q := map[string]any{"action": "finding", "review": review.Token, "status": a, "owner": owner.val(), "note": note.val(), "confirmed": confirmed != nil && confirmed.Checked}
			if decision {
				q["action"] = "decision"
			}
			if isNew {
				q["category"], q["title"], q["evidence"] = area.val(), title.val(), link.val()
			} else if !decision {
				q["id"] = id
			}
			v.filter = ""
			msg := vrPast[a] + "."
			if isNew {
				msg = "Finding saved."
			}
			v.send(q, msg)
		})
		fields.Children = append(fields.Children,
			vrNote("Names and observations appear in the technical record only. Leave out passwords and confidential data."),
			vrActions(ui.SecondaryButton("Cancel", "", func() { v.follow, v.link = "", nil; v.draw() }), save))
		validate()
	}
	if sel != nil {
		sel.sel.OnChange = func(string) { drawFields() }
	}
	drawFields()
	return edit
}

// findings is vrFindings.
func (v *vrWin) findings() []ui.Widget {
	r := v.data.Review
	if r == nil {
		return []ui.Widget{vrNote("Refresh to load the findings for this job.")}
	}
	rec := v.data.Verification
	hist := rec.Acceptance
	var last *VrStep
	if len(hist) > 0 {
		last = &hist[len(hist)-1]
	}
	verdict := "Pending"
	switch {
	case r.Accepted:
		verdict = "Accepted"
	case last != nil && last.Status == "withdraw":
		verdict = "Withdrawn"
	case last != nil:
		verdict = "Review again"
	}
	detail := r.Pending
	if r.Accepted && last != nil {
		detail = "Recorded by " + last.Owner + " · " + v.when(last.At)
	} else if detail == "" {
		detail = "The checks are complete. The business owner can now confirm the move."
	}
	st := "pending"
	if r.Accepted {
		st = "pass"
	}
	hero := vrHero("Business acceptance", detail, st, verdict)
	if len(hist) > 0 {
		hero.Children = append(hero.Children, v.historyLink("Business acceptance history", hist))
	}
	if v.follow == "decision" {
		hero.Children = append(hero.Children, v.editStep("", nil))
	} else if r.Pending == "" || r.Accepted {
		t := "Review acceptance…"
		if r.Accepted {
			t = "Withdraw acceptance…"
		}
		hero.Children = append(hero.Children, vrActions(ui.SecondaryButton(t, "", func() { v.editFinding("decision", nil) })))
	}
	out := []ui.Widget{hero}
	headLine := []ui.Widget{vrH3("Findings · " + strconv.Itoa(len(rec.Findings)))}
	if v.follow == "" {
		headLine = append(headLine, ui.PrimaryButton("Add finding", func() { v.editFinding("new", nil) }))
	}
	head := vrPanel(vrLine(true, headLine...))
	var filters []ui.Widget
	for _, o := range []struct {
		key, label string
		n          int
	}{{"open", "Outstanding", r.Open}, {"resolved", "Resolved", r.Resolved}, {"exceptions", "Exceptions", r.Exceptions}} {
		o := o
		b := &vrFilter{n: o.n, label: o.label, on: v.filter == o.key}
		b.Disabled = v.follow != "" || o.n == 0
		b.Grow = 1
		b.onClick = func() {
			if v.filter == o.key {
				v.filter = ""
			} else {
				v.filter = o.key
			}
			v.draw()
		}
		filters = append(filters, b)
	}
	head.Children = append(head.Children, ui.HBox(8, filters...))
	switch {
	case v.follow == "new":
		head.Children = append(head.Children, v.editStep("", nil))
	case len(rec.Findings) == 0:
		head.Children = append(head.Children, vrNote("Assign an issue to an owner or start from a failed result. Record the correction and retest before signing off."))
	case v.filter != "":
		head.Children = append(head.Children, vrNote("Select the active count again to show every finding."))
	}
	out = append(out, head)
	for i := len(rec.Findings) - 1; i >= 0; i-- {
		f := rec.Findings[i]
		var owner, state string
		var allowed []string
		found := false
		for _, s := range r.Findings {
			if s.ID == f.ID {
				owner, state, allowed, found = s.Owner, s.State, s.Allowed, true
			}
		}
		if !found {
			continue
		}
		group := "open"
		if state == "resolve" {
			group = "resolved"
		} else if state == "exception" {
			group = "exceptions"
		}
		if v.filter != "" && v.filter != group {
			continue
		}
		bs := "warn"
		if group == "resolved" {
			bs = "pass"
		} else if state == "fail" {
			bs = "fail"
		}
		card := vrPanel(vrLine(true, vrH3(f.ID+" · "+f.Title), vrStatus(bs, vrStage[state])), vrNote(vrAreaName(f.Category)+" · Assigned to "+owner))
		if f.Evidence != nil {
			card.Children = append(card.Children, vrNote("Related result · "+f.Evidence.Label+" · "+v.when(f.Evidence.At)))
		}
		if state == "review" {
			card.Children = append(card.Children, vrNote("The last decision was for an earlier phase or different settings. Reopen to review it for this move."))
		}
		if n := len(f.Events); n > 0 {
			card.Children = append(card.Children, vrText(f.Events[n-1].Note))
		}
		card.Children = append(card.Children, v.historyLink(f.ID+" history", f.Events))
		if v.follow == f.ID {
			card.Children = append(card.Children, v.editStep(f.ID, allowed))
		} else if v.follow == "" {
			t := "Reopen…"
			if group == "open" {
				t = "Next step…"
			}
			id := f.ID
			b := ui.SecondaryButton(t, "", func() { v.editFinding(id, nil) })
			b.Label = t + " " + f.ID
			card.Children = append(card.Children, vrActions(b))
		}
		out = append(out, card)
	}
	if v.follow != "" {
		return out
	}
	paths := ui.VBox(4)
	var exp *ui.Button
	exp = ui.SecondaryButton("Write both reports", "", func() {
		exp.Disabled = true
		v.message("Writing the technical record and client summary…", false)
		v.closeout(func(record, summary string, err error) {
			exp.Disabled = false
			if err != nil {
				v.message(err.Error(), true)
				return
			}
			v.message("Reports written.", false)
			paths.Children = []ui.Widget{vrNote("Technical record · " + record), vrNote("Client summary · " + summary)}
			v.relayout()
		})
	})
	out = append(out, vrPanel(vrLine(true, vrH3("Closeout reports"), exp),
		vrNote("The client summary shows counts and next steps. Names, checks and notes stay in the technical record. Both reports are saved locally as web pages, Word documents and PDFs."), paths))
	return out
}

// vrFilter is one .vr-filters button: a count over its words.
type vrFilter struct {
	ui.Node
	n       int
	label   string
	on      bool
	hover   bool
	onClick func()
}

func (b *vrFilter) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: 120, H: 44.5} }
func (b *vrFilter) Layout(x *ui.Ctx, r ui.Rect)              { b.Bounds = r }

func (b *vrFilter) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	r := b.Bounds
	fill, line, ink := t.Panel, t.Border, t.Text
	if b.on {
		fill, line, ink = softBlue(x), vrInk(t, ui.Hex("#245edb")), vrInk(t, ui.Hex("#164fc0"))
	} else if b.hover && !b.Disabled {
		fill = t.Hover
	}
	c.FillRoundRect(r, 10, fill)
	c.StrokeRoundRect(r, 10, 1, line)
	if b.Disabled {
		ink = t.Muted
	}
	nf, lf := t.SansFont(18, ui.WeightBold), t.SansFont(11.28, ui.WeightNormal)
	n := strconv.Itoa(b.n)
	nw := c.MeasureText(nf, n).W
	ui.TextCentered(c, nf, ink, r.X+10, r, n)
	ui.TextCentered(c, lf, ink, r.X+10+nw+9, r, b.label)
}

func (b *vrFilter) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if !b.hover {
			b.hover = true
			x.Invalidate()
		}
	case ui.MouseLeave:
		b.hover = false
		x.Invalidate()
	case ui.MouseDown:
		if !b.Disabled && b.onClick != nil {
			b.onClick()
			return true
		}
	}
	return false
}

// KeyParts is the filter itself.
func (b *vrFilter) KeyParts() []ui.Rect {
	if b.onClick == nil {
		return nil
	}
	return []ui.Rect{b.Bounds}
}
