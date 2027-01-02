package screens

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Failover monitoring (rule 215, renderRm and rmForm): each job's watch,
// its state and the one-click failover. The server checks; the window only
// shows and asks. GET /api/repl/state carries monitors; POST
// /api/repl/monitor saves, clears and fails over.

// RmSettings is rmSettings.
type RmSettings struct {
	Mode    string `json:"mode"`
	Beat    int    `json:"beatSeconds"`
	Missed  int    `json:"missed"`
	Witness string `json:"witness"`
	VMName  string `json:"vmName"`
	Switch  string `json:"switch"`
	VLAN    int    `json:"vlan"`
	Cluster bool   `json:"cluster"`
	NoStart bool   `json:"noStart"`
	Restart bool   `json:"restart"`
}

// RmView is rmView.
type RmView struct {
	Confirmation string     `json:"confirmation"`
	Settings     RmSettings `json:"settings"`
	Status       struct {
		State       string `json:"state"`
		LastCheck   string `json:"lastCheck"`
		ReviewRoles bool   `json:"reviewRoles"`
	} `json:"status"`
	Kind       string `json:"kind"`
	KindWhy    string `json:"kindWhy"`
	Why        string `json:"why"`
	CanFailNow bool   `json:"canFailNow"`
	FailNowWhy string `json:"failNowWhy"`
	Summary    string `json:"summary"`
	Short      string `json:"short"`
	Background *struct {
		Available    bool   `json:"available"`
		Owned        bool   `json:"owned"`
		SourceStop   bool   `json:"sourceStop"`
		Reason       string `json:"reason"`
		Expected     string `json:"expected"`
		Revision     string `json:"revision"`
		PlanRevision string `json:"planRevision"`
		Record       *struct {
			History []struct {
				At   string `json:"at"`
				Text string `json:"text"`
			} `json:"history"`
		} `json:"record"`
	} `json:"background"`
}

var rmAgain = regexp.MustCompile(`^(failedover|back|failfailed)$`)

func (r *Replicate) rmViewOf(agent, job string) RmView {
	if r.state != nil && r.state.Monitors != nil {
		if v, ok := r.state.Monitors[agent+"|"+job]; ok {
			return v
		}
	}
	return RmView{}
}

func rmDur(sec int) string {
	switch {
	case sec < 120:
		return itoa(sec) + " seconds"
	case sec < 7200:
		return itoa(int(float64(sec)/60+0.5)) + " minutes"
	}
	return itoa(int(float64(sec)/3600+0.5)) + " hours"
}

// rmStarts is rmStarts: a copy can start as the server, from disks or from
// every drive's files (rule 697).
func rmStarts(j RpJob) bool { return len(j.Spec.Disks) > 0 || j.Spec.FilesOnly }

// rmSection is #rmSection with its three tasks.
func (r *Replicate) rmSection(agent, job string, j RpJob) ([]ui.Widget, []*ui.Task) {
	v := r.rmViewOf(agent, job)
	st, s := v.Status, v.Settings
	done, busy := j.Status.State == "cut-over", j.Status.State == "cutting-over"
	again := rmAgain.MatchString(st.State)
	owned := v.Background != nil && v.Background.Owned
	avail := v.Background != nil && v.Background.Available
	if !((rmStarts(j) || avail || owned) && (!done || again || st.State == "failing" || owned)) {
		return nil, nil
	}
	sum := v.Summary
	if sum == "" {
		sum = "Not watched."
	}
	if owned && v.Background.Record != nil {
		h := v.Background.Record.History
		if rpTime(st.LastCheck) != "" {
			sum += " Last checked " + FmtWhen(st.LastCheck, r.Now(), false) + "."
		}
		if len(h) > 0 {
			l := h[len(h)-1]
			sum += " Latest event · " + FmtWhen(l.At, r.Now(), false) + " · " + l.Text
		}
	}
	if v.Why != "" && s.Mode != "" && s.Mode != "off" {
		sum += " " + v.Why
	}
	kids := []ui.Widget{subhead("Failover monitoring"), formHelp(sum)}
	if st.State == "failing" {
		kids = append(kids, &progressBar{Pct: 0})
	}
	var tasks []*ui.Task
	if !(done || busy) || owned {
		tasks = append(tasks, &ui.Task{Text: "Failover monitoring…", Icon: "settings", Disabled: r.busy, OnClick: func() { r.openMonitor(agent, job) }})
	}
	if v.CanFailNow {
		tasks = append(tasks, &ui.Task{Text: "Fail over now…", Icon: "cutover", Disabled: r.busy, OnClick: func() { r.rmFailAsk(agent, job) }})
	}
	if again {
		tasks = append(tasks, &ui.Task{Text: "Watch again", Icon: "refresh", Disabled: r.busy, OnClick: func() { r.rmWatchAgain(agent, job) }})
	}
	return kids, tasks
}

// rmPost is rmPost: the answer's monitor replaces the job's.
func (r *Replicate) rmPost(body map[string]any, done func(error)) {
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var out struct {
			Monitor *RmView `json:"monitor"`
		}
		err := r.api.Post(ctx, "/api/repl/monitor", body, &out)
		r.onUI(func() {
			if err == nil && out.Monitor != nil && r.state != nil {
				if r.state.Monitors == nil {
					r.state.Monitors = map[string]RmView{}
				}
				r.state.Monitors[body["agent"].(string)+"|"+body["job"].(string)] = *out.Monitor
				r.refresh()
			}
			if done != nil {
				done(err)
			}
			r.relayout()
		})
		r.load()
	}()
}

// rmFailAsk is rmFailAsk: the isolation question, then the tick box.
func (r *Replicate) rmFailAsk(agent, job string) {
	_, j, ok := r.job(agent, job)
	v := r.rmViewOf(agent, job)
	if !ok || !v.CanFailNow {
		return
	}
	where := "This computer is prepared to start as the old server from its copy; restart it afterwards."
	if v.Settings.Restart {
		where = "This computer is prepared to start as the old server from its copy and restarts into it."
	}
	if v.Kind == "hyperv" {
		where = "A VM is made from the newest whole copy on this Hyper-V host and started."
	}
	key := ""
	if v.Background != nil {
		key = v.Background.Expected
	}
	r.ask("Is the original server isolated?", []string{"Check the original server independently. It must be powered off or unable to accept writes. A failed heartbeat or a responding witness cannot confirm that.", "If both servers accept changes, their data can diverge."}, "I confirmed it cannot accept writes", false, func() {
		var paras []string
		if v.Summary != "" {
			paras = append(paras, v.Summary)
		}
		if v.KindWhy != "" {
			paras = append(paras, v.KindWhy) // how old the copy is
		}
		paras = append(paras, where, "Keep the original isolated until you have checked both roles.")
		r.confirmWith("Fail over "+j.Spec.Name, "Fail over now", paras, "I confirm the original cannot accept writes", "/api/repl/monitor",
			map[string]any{"action": "failover", "agent": agent, "job": job, "isolated": true, "confirmation": v.Confirmation, "expected": key, "confirm": j.Spec.Name}, func() {
				r.setNote(rmFailing, false)
			})
	})
}

// rmFailing is RM_FAILING: it goes once the failover was called off.
const rmFailing = "Failing over. Each step shows here."

// rmWatchAgain is Watch again, asking first when both roles need review.
func (r *Replicate) rmWatchAgain(agent, job string) {
	v := r.rmViewOf(agent, job)
	review := v.Status.ReviewRoles
	key := ""
	if v.Background != nil {
		key = v.Background.Expected
	}
	resume := func() {
		r.rmPost(map[string]any{"action": "clear", "agent": agent, "job": job, "expected": key, "rolesReviewed": review}, func(err error) {
			if err != nil {
				r.setNote(err.Error(), true)
			}
		})
	}
	if review {
		r.ask("Have you checked both roles?", []string{"Confirm which server is running and that only one server can accept writes. Clearing this warning will not start, stop or roll back either server."}, "I checked both roles", false, resume)
		return
	}
	resume()
}

// openMonitor is rmOpenForm: the settings as a right-side drawer.
func (r *Replicate) openMonitor(agent, job string) *ui.Drawer {
	_, j, ok := r.job(agent, job)
	if !ok || r.ctx == nil {
		return nil
	}
	v := r.rmViewOf(agent, job)
	s := v.Settings
	owned := v.Background != nil && v.Background.Owned
	avail := v.Background != nil && v.Background.Available
	noStart := !rmStarts(j)
	opts := []ui.Option{{Value: "off", Text: "Off"}, {Value: "alert", Text: "Console · Alert only"}, {Value: "oneclick", Text: "Console · Alert and offer Fail over now", Disabled: owned || noStart}}
	if s.Mode == "auto" {
		opts = append(opts, ui.Option{Value: "auto", Text: "Automatic preference saved · Approval required", Disabled: true})
	}
	opts = append(opts, ui.Option{Value: "service", Text: "Target Service · Background alerts only", Disabled: !avail})
	if owned {
		opts[1].Disabled = true
	}
	val := s.Mode
	switch {
	case owned:
		val = "service"
	case noStart && s.Mode == "oneclick":
		val = "alert"
	case val == "":
		val = "oneclick"
	}
	mode := pageSelect(opts, val)
	mode.Label = "Monitoring"
	num := func(n, def int) string {
		if n == 0 {
			n = def
		}
		return itoa(n)
	}
	beat := formInput("", 0)
	beat.Value = num(s.Beat, 30)
	missed := formInput("", 0)
	missed.Value = num(s.Missed, 10)
	witness := formInput("gateway or another server", 0)
	witness.Value = s.Witness
	vmName := formInput("", 0)
	vmName.Value = s.VMName
	if vmName.Value == "" {
		vmName.Value = j.Spec.Name
	}
	sw := formInput("", 0)
	sw.Value = s.Switch
	vlan := formInput("", 0)
	vlan.Value = itoa(s.VLAN)
	start := ui.NewCheckbox("Start it once it is made", !s.NoStart, nil)
	cluster := ui.NewCheckbox("Make it highly available in this host's cluster", s.Cluster, nil)
	restart := ui.NewCheckbox("Restart this computer into the moved server once it is ready", s.Restart, nil)
	bodyCheck("#172033", start, cluster, restart)
	ownerHelp := formHelp("")
	downText := formHelp("")
	status := ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	status.Wrap = true
	row3 := func(a, b, c ui.Widget) ui.Widget {
		h := ui.HBox(10, grow(a), grow(b), grow(c))
		h.Align = ui.AlignEnd
		return h
	}
	hvBox := ui.VBox(8, subhead("The VM made from the copies"),
		row3(formField("Name", vmName), formField("Virtual switch (empty: the only external one)", sw), formField("VLAN (0 for none)", vlan)), start, cluster)
	hereBox := ui.VBox(8, restart)
	kindWhy := v.KindWhy
	if owned {
		kindWhy = v.Background.Reason
		if kindWhy == "" {
			kindWhy = "The Target Service owns these checks."
		}
	}
	saving := false
	var save *ui.Button
	sync := func() {
		m := mode.Value
		off := m == "off"
		for _, f := range []*ui.TextField{beat, missed, witness, vmName, sw, vlan} {
			f.Disabled = off
		}
		start.Disabled, cluster.Disabled, restart.Disabled = off, off, off
		ask := m == "oneclick" || m == "auto"
		hvBox.Hidden = !ask || v.Kind != "hyperv"
		hereBox.Hidden = !ask || v.Kind != "here"
		srcStop := v.Background != nil && v.Background.SourceStop
		reason := ""
		if v.Background != nil {
			reason = v.Background.Reason
		}
		switch {
		case m == "service":
			ownerHelp.Text = "The Target Service records alerts in the Windows Application log, the receiver log and this job’s history. It cannot start the copy. Email and webhook settings stay with the console."
		case srcStop:
			ownerHelp.Text = "Saving Off revokes this assignment at the source. The old service can still log alerts until it reconnects."
		case owned:
			ownerHelp.Text = "Saving Off stops the background checks. Choose a console setting afterward to resume local checks."
		case m == "auto":
			ownerHelp.Text = "Your automatic preference is saved. Starting the copy requires operator confirmation that the original cannot accept writes."
		default:
			ownerHelp.Text = reason
		}
		ownerHelp.Base().Hidden = ownerHelp.Text == ""
		save.Disabled = (owned || m == "service") && !avail && !(off && srcStop) || saving
		b, _ := strconv.Atoi(strings.TrimSpace(beat.Value))
		n, _ := strconv.Atoi(strings.TrimSpace(missed.Value))
		downText.Text = ""
		if !off && b > 0 && n > 0 {
			downText.Text = "Alert after about " + rmDur(b*n) + " without an answer."
		}
		r.relayout()
	}
	mode.OnChange = func(string) { sync() }
	beat.OnChange = func(string) { sync() }
	missed.OnChange = func(string) { sync() }
	var closeFn func()
	save = ui.PrimaryButton("Save", func() {
		atoi := func(f *ui.TextField) int { n, _ := strconv.Atoi(strings.TrimSpace(f.Value)); return n }
		settings := map[string]any{"mode": mode.Value, "beatSeconds": atoi(beat), "missed": atoi(missed), "witness": strings.TrimSpace(witness.Value), "vmName": strings.TrimSpace(vmName.Value), "switch": strings.TrimSpace(sw.Value), "vlan": atoi(vlan), "noStart": !start.Checked, "cluster": cluster.Checked, "restart": restart.Checked}
		action := "save"
		srcStop := v.Background != nil && v.Background.SourceStop
		switch {
		case mode.Value == "service":
			action = "enable"
			settings = map[string]any{"mode": "alert", "beatSeconds": settings["beatSeconds"], "missed": settings["missed"], "witness": settings["witness"]}
		case owned && mode.Value == "off" && srcStop:
			action = "stop-at-source"
		case owned && mode.Value == "off":
			action = "stop"
		}
		var exp, rev, plan string
		if v.Background != nil {
			exp, rev, plan = v.Background.Expected, v.Background.Revision, v.Background.PlanRevision
		}
		apply := func() {
			if saving {
				return
			}
			saving = true
			sync()
			status.Text, status.Tone = "Saving.", ui.ToneMuted
			r.rmPost(map[string]any{"action": action, "agent": agent, "job": job, "settings": settings, "expected": exp, "revision": rev, "planRevision": plan}, func(err error) {
				saving = false
				sync()
				if err != nil {
					status.Text, status.Tone = err.Error(), ui.ToneBad
					return
				}
				closeFn()
			})
		}
		switch {
		case action == "enable" && !owned:
			r.ask("Move alerts to the Target Service?", []string{"The paired service will use the existing source pairing to check this job even when the console is closed. It saves the pairing on the target if needed.", "Console monitoring for this job will stop. The service records alerts only. It will never start a replacement server."}, "Move alerts", false, apply)
		case action == "stop-at-source":
			r.ask("Stop alerts at the source?", []string{"The Target Service cannot confirm this change. The source will revoke its monitoring assignment. The old service may still log alerts until it checks in again.", "Console monitoring stays off until you select a setting. No server will start or stop."}, "Stop at source", false, apply)
		case action == "stop":
			r.ask("Stop background alerts?", []string{"Monitoring stays off until you choose a new setting. If the source is unavailable, the target will confirm the change when the source returns."}, "Stop alerts", false, apply)
		default:
			apply()
		}
	})
	cancel := ui.SecondaryButton("Cancel", "", func() { closeFn() })
	body := ui.VBox(12,
		formHelp("The console watches while it is open. The Target Service can keep checking after you sign out. A missed check does not prove the original server stopped accepting changes."),
		formField("Monitoring", mode), ownerHelp)
	if v.Background != nil && v.Background.Record != nil && len(v.Background.Record.History) > 0 {
		hist := v.Background.Record.History
		body.Children = append(body.Children, ui.NewLinkButton("Recent service alerts and changes", func() {
			list := ui.VBox(5)
			for i := len(hist) - 1; i >= 0; i-- {
				list.Children = append(list.Children, rdyText(FmtWhen(hist[i].At, r.Now(), false)+" · "+hist[i].Text, ui.ToneText))
			}
			d := ui.NewDrawer("Recent service alerts and changes", list)
			d.Width = 520
			d.Open(r.ctx)
		}))
	}
	body.Children = append(body.Children, row3(formField("Check every (seconds)", beat), formField("Down after this many missed checks", missed), formField("Second check (optional)", witness)), downText, hvBox, hereBox)
	if kindWhy != "" {
		body.Children = append(body.Children, formHelp(kindWhy))
	}
	d := ui.NewDrawer("Failover monitoring of "+j.Spec.Name, body, save, cancel).Center(520)
	d.Fields = ui.RowFields
	d.SetFootLead(grow(status), nil)
	sync()
	closeFn = d.Open(r.ctx)
	return d
}
