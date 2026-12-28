package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Jobs' console tasks: New VM console and Test VM console (the page's
// vaResolve newVM and testConsoleButton).

// Consoles returns the app's console holder, made on first use.
func (j *Jobs) Consoles() *Consoles {
	if j.consoles == nil {
		// The window asks for the consoles before it is open and has a Post,
		// so read Post at each use: without it every answer would change the
		// screen from its own thread.
		j.consoles = NewConsoles(j.api, func(fn func()) {
			if j.Post != nil {
				j.Post(fn)
				return
			}
			fn()
		})
		j.consoles.Places = j.Places
		j.consoles.Now = j.Now
	}
	return j.consoles
}

// planHost is the Hyper-V host a plan's VMs run on (settings node or remoteHost).
func planHost(p *PlanMore) string {
	if p == nil {
		return ""
	}
	if p.Settings.Node != "" {
		return p.Settings.Node
	}
	return p.Settings.RemoteHost
}

// openTestConsole reads the test VM first (findTest, read only); a test VM
// that is off is offered Start before its console opens.
func (j *Jobs) openTestConsole(planID, vmID, test, host string) {
	if j.ctx == nil {
		return
	}
	where := host
	if where == "" {
		where = "this host"
	}
	j.note = "Reading the test VM " + test + "…"
	j.showPane()
	j.relayout()
	api := j.api
	open := func(id string) {
		j.Consoles().Open(j.ctx, ConsoleTarget{Platform: "hyperv", ID: id, Name: test, Host: host})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			VMID  string `json:"vmId"`
			State string `json:"state"`
		}
		err := api.Post(ctx, "/api/plans", map[string]any{"action": "findTest", "id": planID, "vmIds": []string{vmID}}, &out)
		j.onUI(func() {
			j.note = ""
			if err != nil {
				j.actErr = "The test VM " + test + " could not be read on " + where + ": " + err.Error()
				j.relayout()
				return
			}
			if out.VMID == "" {
				j.actErr = "No test VM " + test + " made by this test was found on " + where + ". End test removes its test disks, then Test makes it again."
				j.relayout()
				return
			}
			if out.State != "" && !strings.EqualFold(out.State, "running") {
				j.askStartTest(planID, vmID, test, where, out.State, func() { open(out.VMID) })
				return
			}
			open(out.VMID)
		})
		j.load()
	}()
}

// askStartTest is the page's "Start the test VM" question, with a tick box (rule 55).
func (j *Jobs) askStartTest(planID, vmID, test, where, state string, then func()) {
	text := formHelp("The test VM " + test + " on " + where + " is " + state + ": making it stopped before it was started. Start it now and open its console? Its network stays as the test made it, disconnected unless the plan has a test switch.")
	tick := ui.NewConfirmTick("I understand the test VM starts now", nil)
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	run := ui.PrimaryButton("Start and open console", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Start the test VM "+test, ui.VBox(12, text, tick, status), run, cancel).Confirm(480)
	var closeFn, failed func()
	tick.OnChange = func(on bool) { run.Disabled = !on; j.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		run.Disabled = true
		d.SetStatus("Starting the test VM…")
		api := j.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 3*time.Minute)
			defer c()
			err := api.Post(ctx, "/api/plans", map[string]any{"action": "startTestVM", "id": planID, "vmIds": []string{vmID}}, nil)
			j.onUI(func() {
				d.SetStatus("")
				if err != nil {
					status.Text = err.Error()
					run.Disabled = false
					failed()
					j.relayout()
					return
				}
				closeFn()
				then()
			})
			j.load()
		}()
	}
	startConfirm(d, j.ctx, tick, run, true, &closeFn, &failed)
	j.planConfirmLast = &planConfirmUI{tick: tick, run: run}
}
