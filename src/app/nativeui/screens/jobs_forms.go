package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// postForm posts a form's body to /api/servers and closes the drawer when
// it is taken, or shows the answer's message in the drawer.
func (j *Jobs) postForm(d *ui.Drawer, status *ui.Label, run *ui.Button, body map[string]any, closeFn *func(), failed ...func()) {
	j.busy = true
	run.Disabled = true
	status.Text = ""
	d.SetStatus("Starting…")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := j.api.Post(ctx, "/api/servers", body, nil)
		done := func() {
			j.busy = false
			d.SetStatus("")
			if err != nil {
				status.Text = err.Error()
				run.Disabled = false
				for _, f := range failed {
					f()
				}
				j.relayout()
				return
			}
			(*closeFn)()
			act, _ := body["action"].(string)
			keys, _ := body["keys"].([]string)
			j.bulkStarted(act, keys)
		}
		if j.Post != nil {
			j.Post(done)
		} else {
			done()
		}
		j.load()
	}()
}

// formStatus is a form's line for why it was refused, whole on as many lines
// as it needs: the end of it often says what to do.
func formStatus() *ui.Label {
	l := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	l.Wrap = true
	return l
}

func formHelp(s string) *ui.Label {
	l := ui.Text(s, 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	return l
}

// formField is .vm-field: its name over the input, which stops at 520 px.
func formField(label string, w ui.Widget) ui.Widget {
	switch w.(type) {
	case *ui.TextField, *ui.Select, *ui.TextArea:
		if n := w.Base(); n.FixedW == 0 && n.MaxW == 0 {
			w = capWide(520, w)
		}
	}
	return wideField(label, w)
}

// wideField is a .vm-field whose input takes the whole width, as the
// windows with their own field rules have it.
func wideField(label string, w ui.Widget) ui.Widget {
	l := ui.Text(label, 14, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.FzMin = true, 10.5
	nameField(label, w)
	return ui.VBox(4, l, w)
}

// nameField gives a field without a name of its own the words over it, for a
// screen reader; the field can stand in a box that only limits its width.
func nameField(label string, w ui.Widget) {
	for {
		n := w.Base()
		switch w.(type) {
		case *ui.TextField, *ui.Select, *ui.TextArea:
			if n.Label == "" {
				n.Label = label
			}
			return
		}
		if len(n.Children) != 1 {
			return
		}
		w = n.Children[0]
	}
}

// pageField is .vm-field on a tool's own page: its name in the page's ink,
// 8 px under what is above.
func pageField(label string, w ui.Widget) ui.Widget {
	nameField(label, w)
	b := ui.VBox(4, bodyText(label, 14, ui.WeightNormal, "#1b2333"), w)
	b.Style.Padding.Top = 8
	return b
}

// openWave is #asFormWave: a wave number from 0 to 99 for the rows.
func (j *Jobs) openWave(x *ui.Ctx, rows []JobRow) {
	num := ui.NewTextField("", nil)
	num.SetValue("1")
	num.Height, num.MaxW = 28, 260
	status := formStatus()
	body := ui.VBox(12, formHelp("Cut over in waves uses these numbers: wave 1 first, then wave 2 after the gap you choose. VMs in a Migration plan keep the wave in their plan; agent replication jobs keep it on this console. 0 takes them out of any wave."),
		formField("Wave (0 to 99)", upTo(260, num)), status)
	run := ui.PrimaryButton("Set wave", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Put the selected servers in a wave", body, run, cancel).Center(520)
	var closeFn func()
	valid := func() (int, bool) {
		v := strings.TrimSpace(num.Value)
		if len(v) < 1 || len(v) > 2 {
			return 0, false
		}
		n, err := strconv.Atoi(v)
		return n, err == nil && n >= 0
	}
	num.OnChange = func(string) { _, ok := valid(); run.Disabled = j.busy || !ok; j.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if n, ok := valid(); ok {
			j.postForm(d, status, run, map[string]any{"action": "wave", "keys": keysOf(rows), "wave": n}, &closeFn)
		}
	}
	closeFn = d.Open(x)
}

// openTest is #asFormTest for Test failover and End test: the test network
// (switches from /api/plans) and a tick-box confirmation; it posts
// {action, keys, testSwitch, confirm} as asRun does.
func (j *Jobs) openTest(x *ui.Ctx, act string, rows []JobRow) {
	n := len(rows)
	test := act == "test"
	title, button, help := "End the tests of the selected servers", "End tests",
		"Each test VM is turned off and removed with its test disks, found by the ID recorded when it was made, never by name alone. The copies are untouched and syncs carry on."
	if test {
		title, button, help = "Test failover for the selected servers", "Start test VMs",
			"Each server gets a test VM named SERVER-TEST, one after another, and production is untouched. Migration plan VMs start on differencing disks of their copies (the plan's test network) and their syncs wait. Replication jobs start on differencing disks of the copies on this Hyper-V host, sized like the source server, and their rounds wait. Windows shows not activated while isolated; that is expected."
	}
	sw := ui.NewSelect([]ui.Option{{Value: "", Text: "Disconnected (recommended)"}}, "", nil)
	sw.PageLook = true
	what := "I understand " + plural(n, "test VM") + " will be started"
	if !test {
		what = "I understand the test VMs of " + plural(n, "server") + " are removed"
	}
	tick := typedAs(ui.NewConfirmTick(what, nil), strconv.Itoa(n), countLabel(n, "servers"))
	status := formStatus()
	kids := []ui.Widget{formHelp(help)}
	if test {
		kids = append(kids, formField("Network for the test VMs from replication copies", sw))
	}
	kids = append(kids, tick, status)
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, kids...), run, cancel).Center(520)
	var closeFn func()
	run.Disabled = !tick.Checked
	tick.OnChange = func(on bool) { run.Disabled = j.busy || !on; j.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		testSwitch := ""
		if test {
			testSwitch = sw.Value
		}
		ask, say := "End the tests of ", "Each test VM and its test disks are removed, and syncs carry on."
		if test {
			ask, say = "Start test VMs for ", "Each server gets a test VM named SERVER-TEST, one after another. Production is not changed."
		}
		cfmAsk(x, ask+plural(n, "server"), []string{say, cfmNames(rowNames(rows))}, button, func() {
			j.postForm(d, status, run, map[string]any{"action": act, "keys": keysOf(rows), "testSwitch": testSwitch, "confirm": strconv.Itoa(n)}, &closeFn)
		})
	}
	closeFn = d.Open(x)
	if test {
		go func() {
			ctx, cancelCtx := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancelCtx()
			var plans struct {
				Switches []struct{ Name, Type string } `json:"switches"`
			}
			if j.api.Get(ctx, "/api/plans", &plans) != nil {
				return
			}
			apply := func() {
				opts := []ui.Option{{Value: "", Text: "Disconnected (recommended)"}}
				for _, s := range plans.Switches {
					opts = append(opts, ui.Option{Value: s.Name, Text: s.Name + " (" + s.Type + ")"})
				}
				sw.Options = opts
				j.relayout()
			}
			if j.Post != nil {
				j.Post(apply)
			} else {
				apply()
			}
		}()
	}
}

// testElsewhere is asTestElsewhere: the other Hyper-V host that receives the
// copies of every one of these jobs, or "". A test VM runs there, so its Start
// VMs from copies opens (rule 684).
func testElsewhere(api API, rows []JobRow, onUI func(func()), then func(target string)) {
	for _, r := range rows {
		if r.Kind != "job" {
			then("")
			return
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var st RpFull
		at := ""
		if api.Get(ctx, "/api/repl/state", &st) == nil {
			at = testTarget(&st, rows)
		}
		onUI(func() { then(at) })
	}()
}

func testTarget(st *RpFull, rows []JobRow) string {
	at := ""
	for _, r := range rows {
		var t *RpTargetRow
		for _, a := range st.Agents {
			for _, j := range a.Live.Jobs {
				if a.ID == r.Agent && j.Spec.ID == r.Job {
					t = rpTargetForJob(st, j)
				}
			}
		}
		if t == nil || t.IsLocal || at != "" && at != t.ID {
			return ""
		}
		at = t.ID
	}
	return at
}

// openForm opens the native form for a form action, or reports false.
func (j *Jobs) openForm(act string, rows []JobRow) bool {
	if j.ctx == nil || len(rows) == 0 {
		return false
	}
	switch act {
	case "cutover":
		if len(rows) == 1 && planOnly(rows) {
			j.openPlanCutover(j.ctx, rows)
			break
		}
		j.openCutover(j.ctx, rows)
	case "wave":
		j.openWave(j.ctx, rows)
	case "test":
		if j.OpenFailover == nil {
			j.openTest(j.ctx, act, rows)
			break
		}
		testElsewhere(j.api, rows, j.onUI, func(target string) {
			if target != "" {
				j.OpenFailover(target)
				return
			}
			j.openTest(j.ctx, act, rows)
		})
	case "endtest":
		j.openTest(j.ctx, act, rows)
	case "install":
		j.openInstall(j.ctx, rows)
	case "createjob":
		j.openCreateJob(j.ctx, rows)
	default:
		return false
	}
	return true
}

// nativeForms are the form actions with a native form so far.
var nativeForms = map[string]bool{"cutover": true, "wave": true, "test": true, "endtest": true, "install": true, "createjob": true}

// openInstall is #asFormInstall: the servers' names (their hosts), what they
// run, the account and password, and the agent port; it posts to
// /api/repl/push as the page does, and clears the password either way.
func (j *Jobs) openInstall(x *ui.Ctx, rows []JobRow) *installForm {
	var hosts []string
	for _, r := range rows {
		if r.Host != "" {
			hosts = append(hosts, r.Host)
		}
	}
	list := ui.NewTextArea("", nil)
	list.SetValue(strings.Join(hosts, "\n"))
	list.Rows = 4
	platform := ui.NewSelect([]ui.Option{{Value: "windows", Text: "Windows"}, {Value: "linux", Text: "Linux (SSH port 22)"}}, "windows", nil)
	platform.PageLook = true
	user := ui.NewTextField("EXAMPLE\\admin", nil)
	user.Height = 28
	pass := ui.NewTextField("", nil)
	pass.Password, pass.Height = true, 28
	port := ui.NewTextField("", nil)
	port.SetValue("44390")
	port.Height, port.FixedW = 28, 90
	status := formStatus()
	userF, passF := formField("Account", user), formField("Password", pass)
	userF.Base().Grow, passF.Base().Grow = 1, 1
	sign := &installSignIn{key: "asInstall", user: user, pass: pass, userF: userF, passF: passF, platform: platform, relayout: j.relayout}
	sign.build()
	platform.OnChange = func(string) { sign.apply() }
	body := ui.VBox(12,
		formHelp("Runs on this computer and installs the replication agent on each server: Windows through PowerShell remoting (WinRM with Kerberos, the signed program checked on the server before it runs), Linux over SSH. Each server is paired with this console by itself. Edit the list if a VM's name in the guest differs."),
		formField("Servers (one per line)", list),
		ui.HBox(12, formField("The servers run", platform), userF, passF),
		sign.box,
		formField("Agent port", port), status)
	sign.read(j)
	run := ui.PrimaryButton("Install agents", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Install the agent on the selected servers", body, run, cancel).Center(520)
	var closeFn func()
	syncRun := func() {
		run.Disabled = j.busy || strings.TrimSpace(list.Value) == ""
		j.relayout()
	}
	list.OnChange = func(string) { syncRun() }
	cancel.OnClick = func() { pass.SetValue(""); closeFn() }
	run.OnClick = func() {
		p, err := strconv.Atoi(strings.TrimSpace(port.Value))
		if err != nil || p < 1024 || p > 65535 {
			status.Text = "Choose an agent port from 1024 to 65535."
			j.relayout()
			return
		}
		body := map[string]any{"hosts": strings.TrimSpace(list.Value), "user": strings.TrimSpace(user.Value), "password": pass.Value, "port": p, "platform": platform.Value}
		pass.SetValue("")
		j.busy = true
		run.Disabled = true
		status.Text = ""
		d.SetStatus("Starting…")
		go func() {
			ctx, cancelCtx := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancelCtx()
			err := j.api.Post(ctx, "/api/repl/push", body, nil)
			done := func() {
				j.busy = false
				d.SetStatus("")
				if err != nil {
					status.Text = err.Error()
					syncRun()
					return
				}
				j.actErr = ""
				j.note = "Installing the agent. Each server takes about a minute; its row changes to Agent installed when it answers."
				closeFn()
				j.watchPush()
				j.showPane()
				j.relayout()
			}
			if j.Post != nil {
				j.Post(done)
			} else {
				done()
			}
			j.load()
		}()
	}
	syncRun()
	closeFn = d.Open(x)
	return &installForm{list, user, pass, port, run, sign}
}

// installForm is the Install agent drawer's inputs, for tests.
type installForm struct {
	list             *ui.TextArea
	user, pass, port *ui.TextField
	run              *ui.Button
	sign             *installSignIn
}

// OpenFormFor opens act's native form for the row key from another screen
// (Replicate servers' Tasks), reading /api/servers first when this screen
// has not read the row yet.
func (j *Jobs) OpenFormFor(x *ui.Ctx, act, key string) {
	if x != nil {
		j.ctx = x
	}
	if r, ok := j.byKey[key]; ok {
		j.openForm(act, []JobRow{r})
		return
	}
	api := j.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var st JobsState
		err := api.Get(ctx, "/api/servers", &st)
		j.onUI(func() {
			if err != nil {
				return
			}
			j.SetState(&st)
			if r, ok := j.byKey[key]; ok {
				j.openForm(act, []JobRow{r})
			}
		})
	}()
}

// OpenInstallFor opens Install agents for these servers from another screen
// (Replicate servers' Add a server).
func (j *Jobs) OpenInstallFor(x *ui.Ctx, hosts []string) {
	if x != nil {
		j.ctx = x
	}
	var rows []JobRow
	for _, h := range hosts {
		rows = append(rows, JobRow{Host: h})
	}
	j.openInstall(j.ctx, rows)
}

// noteConfirmStyle keeps the toolkit's confirmation style to Help >
// Settings' (cfmStyle), so a ConfirmTick with Expected shows the typed
// field when typed confirmations are chosen.
func noteConfirmStyle(s string) {
	switch s {
	case "typed", "prompt", "none":
	default:
		s = "tick"
	}
	ui.ConfirmStyle = s
}

// typedAs gives a confirmation the name or number the page's typed style
// asks for (cfmOk's expected value) and the field's label; an empty label
// is "Type <expected> to confirm".
func typedAs(t *ui.ConfirmTick, expected, label string) *ui.ConfirmTick {
	t.Expected, t.TypedLabel = expected, label
	// "Don't ask" and "Ask in a dialog" show no box (cfmShow and cfmOk).
	switch auto := ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"; {
	case auto:
		t.Hidden, t.Checked, t.Auto = true, expected != "", true
	case t.Auto:
		t.Hidden, t.Checked, t.Auto = false, false, false
	}
	return t
}

// bodyExpected is the name a request confirms (its confirm or typed
// value), which the typed style asks for; "1" and empty confirm nothing.
func bodyExpected(body map[string]any) string {
	for _, k := range []string{"confirm", "typed"} {
		if v, ok := body[k].(string); ok && v != "" && v != "1" {
			return v
		}
	}
	return ""
}

// countLabel is the page's "Type 3 (the number of servers) to confirm".
func countLabel(n int, what string) string {
	return fmt.Sprintf("Type %d (the number of %s) to confirm", n, what)
}
