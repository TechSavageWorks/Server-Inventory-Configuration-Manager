package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Replica checks (rule 216): a plan's schedule, its recent runs and each
// run's report (#rckDialog, rckFill).

// ReplicaCheckRun is one check of one VM's copy.
type ReplicaCheckRun struct {
	ID       string `json:"id"`
	PlanID   string `json:"planId"`
	VMID     string `json:"vmId"`
	VM       string `json:"vm"`
	State    string `json:"state"`
	StepText string `json:"stepText"`
	TestVM   string `json:"testVm"`
	Started  string `json:"started"`
	Finished string `json:"finished"`
	Message  string `json:"message"`
	Report   string `json:"report"`
	Checks   []struct {
		Name     string `json:"name"`
		State    string `json:"state"`
		Expected string `json:"expected"`
		Found    string `json:"found"`
		Evidence string `json:"evidence"`
	} `json:"checks"`
}

// ReplicaSchedule is one plan's schedule.
type ReplicaSchedule struct {
	PlanID      string   `json:"planId"`
	Enabled     bool     `json:"enabled"`
	At          string   `json:"at"`
	Days        []int    `json:"days"`
	VMs         []string `json:"vms"`
	BootMinutes int      `json:"bootMinutes"`
	Services    []string `json:"services"`
	Ping        []string `json:"ping"`
	Script      string   `json:"script"`
	Next        string   `json:"next"`
}

// ReplicaChecks is mpState.replicaChecks.
type ReplicaChecks struct {
	Schedules []ReplicaSchedule `json:"schedules"`
	Runs      []ReplicaCheckRun `json:"runs"`
	Active    *ReplicaCheckRun  `json:"active"`
	Queued    []struct {
		PlanID string `json:"planId"`
		VMID   string `json:"vmId"`
	} `json:"queued"`
}

// RckStateText is rckStateText.
var RckStateText = map[string]string{"passed": "Passed", "warning": "Needs a look", "failed": "Failed", "stopped": "Stopped", "skipped": "Skipped", "running": "Running", "queued": "Waiting"}

var rckDayNames = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// rckTimes is the At choices: every half hour, 12-hour words (rule 148),
// the value sent as HH:MM as the page's time input sends it.
func rckTimes(cur string) []ui.Option {
	var out []ui.Option
	seen := false
	for m := 0; m < 24*60; m += 30 {
		v := fmt.Sprintf("%02d:%02d", m/60, m%60)
		seen = seen || v == cur
		out = append(out, ui.Option{Value: v, Text: clock12(m/60, m%60)})
	}
	if !seen && len(cur) == 5 {
		h, _ := strconv.Atoi(cur[:2])
		mi, _ := strconv.Atoi(cur[3:])
		out = append(out, ui.Option{Value: cur, Text: clock12(h, mi)})
	}
	return out
}

func clock12(h, m int) string {
	ap := "AM"
	if h >= 12 {
		ap = "PM"
	}
	return fmt.Sprintf("%d:%02d %s", (h+11)%12+1, m, ap)
}

// ReplicaChecksWin is the window.
type ReplicaChecksWin struct {
	s      *PlanSettings
	id     string
	closed bool

	dlg      *ui.Dialog
	enabled  *ui.Checkbox
	at       *ui.Select
	boot     *ui.TextField
	days     []*ui.Checkbox
	which    *ui.SegSwitch
	vmBoxes  []*ui.Checkbox
	vmIDs    []string
	vms      *ui.Box
	services *ui.TextField
	ping     *ui.TextField
	script   *ui.TextField
	save     *ui.Button
	runNow   *ui.Button
	stop     *ui.Button
	status   *ui.Label
	runs     *ui.Box
	runsSig  string
}

func (s *PlanSettings) rckSched(id string) ReplicaSchedule {
	if s.state != nil {
		for _, x := range s.state.ReplicaChecks.Schedules {
			if x.PlanID == id {
				return x
			}
		}
	}
	return ReplicaSchedule{}
}

// openReplicaChecks is rckFill and actShow.
func (s *PlanSettings) openReplicaChecks() *ReplicaChecksWin {
	p := s.plan()
	if p == nil || s.ctx == nil {
		return nil
	}
	sc := s.rckSched(p.ID)
	w := &ReplicaChecksWin{s: s, id: p.ID}
	s.rck = w
	intro := formHelp("Each check starts a VM's copy as an isolated test VM, waits for Windows, reads its heartbeat, services, pings and SQL Server or domain controller roles, runs your check script if you choose one, writes a report, then removes the test VM. Nothing changes on the old server or the copies.")
	w.enabled = ui.NewCheckbox("Check this plan's copies on a schedule", sc.Enabled, nil)
	at := sc.At
	if at == "" {
		at = "02:00"
	}
	w.at = pageSelect(rckTimes(at), at)
	bm := sc.BootMinutes
	if bm == 0 {
		bm = 15
	}
	w.boot = ui.NewTextField("15", nil)
	w.boot.SetValue(strconv.Itoa(bm))
	w.boot.Height = 28
	days := ui.HBox(14)
	days.Wrap, days.RowGap = true, 4
	for i, n := range rckDayNames {
		on := false
		for _, d := range sc.Days {
			on = on || d == i
		}
		c := ui.NewCheckbox(n, on, nil)
		w.days = append(w.days, c)
		days.Children = append(days.Children, c)
	}
	w.which = ui.NewSegSwitch([]string{"Every VM in sync", "Only the VMs ticked here"}, func(int) { w.sync() })
	if len(sc.VMs) > 0 {
		w.which.Active = 1
	}
	w.vms = ui.HBox(14)
	w.vms.Wrap, w.vms.RowGap = true, 4
	for _, v := range p.VMs {
		if v.State == "done" {
			continue
		}
		on := false
		for _, id := range sc.VMs {
			on = on || id == v.ID
		}
		name := v.Name
		if !v.Seeded {
			name += " (not copied yet)"
		}
		c := ui.NewCheckbox(name, on, nil)
		c.OnChange = func(on bool) {
			if on {
				w.which.Active = 1
			}
			w.sync()
		}
		w.vmBoxes, w.vmIDs = append(w.vmBoxes, c), append(w.vmIDs, v.ID)
		w.vms.Children = append(w.vms.Children, c)
	}
	w.services = ui.NewTextField("W3SVC, MSSQLSERVER", nil)
	w.services.SetValue(strings.Join(sc.Services, ", "))
	w.services.Height = 28
	w.ping = ui.NewTextField("10.0.0.1", nil)
	w.ping.SetValue(strings.Join(sc.Ping, ", "))
	w.ping.Height = 28
	w.script = ui.NewTextField("", nil)
	w.script.SetValue(sc.Script)
	w.script.Height, w.script.Grow, w.script.Label = 28, 1, "Check script"
	note := ui.Text("", 11.5, ui.WeightNormal, ui.ToneBad)
	note.Wrap, note.Hidden = true, true
	browse := PathBrowse(s.api, s.Post, w.script, note, PathPick{Kind: "file", Filter: "script", Title: "Choose a .ps1 file to run inside each test VM"})
	w.save = ui.PrimaryButton("Save", w.saveSchedule)
	w.runNow = ui.SecondaryButton("Run the checks now", "", w.run)
	w.stop = ui.SecondaryButton("Stop", "", w.stopChecks)
	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.status.Wrap, w.status.Grow, w.status.Shrink = true, 1, true
	if sc.Enabled && sc.Next != "" {
		w.status.Text = "Next check " + FmtWhen(sc.Next, s.Now(), false, false) + "."
	}
	w.runs = ui.VBox(0)
	row := ui.HBox(8, w.save, w.runNow, w.stop, w.status)
	row.Align = ui.AlignCenter
	grid3 := newEqualCols(3, 12)
	grid3.Children = []ui.Widget{formField("At (this computer's time)", w.at), formField("Wait for Windows (minutes)", w.boot), formField("On these days (none ticked is every day)", days)}
	grid2 := newEqualCols(2, 12)
	grid2.Children = []ui.Widget{formField("Services that must be running (comma separated, optional)", w.services), formField("Ping from inside the test VM (needs a test switch)", w.ping)}
	body := ui.VBox(8, intro, w.enabled, grid3,
		formField("Which VMs", ui.VBox(6, ui.HBox(0, w.which, ui.Spacer()), w.vms)),
		grid2,
		formField("Check script (optional, a .ps1 run inside the test VM: an error, $false or a FAIL line fails it, a WARN line asks for a look)", ui.HBox(8, w.script, browse)), note,
		row, ui.Text("Recent checks", 14, ui.WeightBold, ui.ToneText), w.runs)
	w.dlg = actDialog(s.ctx, "Replica checks of "+p.Name, body)
	w.dlg.Width = 900
	w.dlg.OnClose = func() { w.closed = true }
	w.sync()
	w.runsAndStop()
	w.dlg.Show(s.ctx)
	return w
}

// sync is rckSync.
func (w *ReplicaChecksWin) sync() {
	some := w.which.Active == 1
	any := false
	for _, c := range w.vmBoxes {
		c.Disabled = !some
		any = any || c.Checked
	}
	why := ""
	if some && !any {
		why = "Tick at least one VM, or choose Every VM in sync."
	}
	for _, b := range []*ui.Button{w.save, w.runNow} {
		b.Disabled, b.Tooltip = why != "", why
	}
	w.s.relayout()
}

func rckList(s string) []string {
	out := []string{}
	for _, x := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func (w *ReplicaChecksWin) ticked() []string {
	out := []string{}
	for i, c := range w.vmBoxes {
		if c.Checked {
			out = append(out, w.vmIDs[i])
		}
	}
	return out
}

// body is rckBody.
func (w *ReplicaChecksWin) body() map[string]any {
	days := []int{}
	for i, c := range w.days {
		if c.Checked {
			days = append(days, i)
		}
	}
	vms := []string{}
	if w.which.Active == 1 {
		vms = w.ticked()
	}
	boot, _ := strconv.Atoi(strings.TrimSpace(w.boot.Value))
	if boot == 0 {
		boot = 15
	}
	return map[string]any{"action": "save", "plan": w.id, "schedule": map[string]any{
		"enabled": w.enabled.Checked, "at": w.at.Value, "days": days, "vms": vms, "bootMinutes": boot,
		"services": rckList(w.services.Value), "ping": rckList(w.ping.Value), "script": strings.TrimSpace(w.script.Value)}}
}

func (w *ReplicaChecksWin) say(text string, bad bool) {
	w.status.Text, w.status.Tone = text, ui.ToneMuted
	if bad {
		w.status.Tone = ui.ToneBad
	}
	w.s.relayout()
}

func (w *ReplicaChecksWin) postRck(body map[string]any, out any, done func(error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := w.s.api.Post(ctx, "/api/replicachecks", body, out)
		w.s.post(func() { done(err) })
		w.s.Load()
	}()
}

func (w *ReplicaChecksWin) saveSchedule() {
	w.say("Saving…", false)
	var out struct {
		Schedule ReplicaSchedule `json:"schedule"`
	}
	w.postRck(w.body(), &out, func(err error) {
		switch {
		case err != nil:
			w.say(err.Error(), true)
		case out.Schedule.Enabled:
			w.say("Saved. Next check "+FmtWhen(out.Schedule.Next, w.s.Now(), false, false)+".", false)
		default:
			w.say("Saved. Checks run only when you start them.", false)
		}
	})
}

// RckQueuedText is rckRunNow's answer in words.
func RckQueuedText(queued int, skipped map[string]string) (string, bool) {
	msg := "No VM was checked."
	switch {
	case queued == 1:
		msg = "The replica check is queued. It starts a test VM, checks it and removes it again."
	case queued > 1:
		msg = fmt.Sprintf("%d replica checks are queued. They run one VM at a time.", queued)
	}
	if len(skipped) > 0 {
		var bits []string
		for _, n := range sortedKeys(skipped) {
			bits = append(bits, n+" ("+skipped[n]+")")
		}
		msg += " Left out: " + strings.Join(bits, "; ") + "."
	}
	return msg, queued == 0
}

func sortedKeys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (w *ReplicaChecksWin) run() {
	only := w.which.Active == 1
	vms := []string{}
	if only {
		vms = w.ticked()
		if len(vms) == 0 {
			w.say("Tick at least one VM, or choose Every VM in sync.", true)
			return
		}
	}
	w.say("Queuing…", false)
	var out struct {
		Queued  []any             `json:"queued"`
		Skipped map[string]string `json:"skipped"`
	}
	w.postRck(map[string]any{"action": "run", "plan": w.id, "vmIds": vms, "only": only}, &out, func(err error) {
		if err != nil {
			w.say(err.Error(), true)
			return
		}
		w.say(RckQueuedText(len(out.Queued), out.Skipped))
	})
}

func (w *ReplicaChecksWin) stopChecks() {
	w.postRck(map[string]any{"action": "stop", "plan": w.id}, nil, func(err error) {
		if err != nil {
			w.say(err.Error(), true)
			return
		}
		w.say("Stopping. A running check removes its test VM before it ends.", false)
	})
}

// runsAndStop is rckRenderRuns and the Stop button's half of rckSync.
func (w *ReplicaChecksWin) runsAndStop() {
	var rc ReplicaChecks
	if w.s.state != nil {
		rc = w.s.state.ReplicaChecks
	}
	busy := rc.Active != nil && rc.Active.PlanID == w.id
	for _, q := range rc.Queued {
		busy = busy || q.PlanID == w.id
	}
	w.stop.Hidden = !busy
	var runs []ReplicaCheckRun
	if rc.Active != nil && rc.Active.PlanID == w.id {
		runs = append(runs, *rc.Active)
	}
	n := 0
	for _, r := range rc.Runs {
		if r.PlanID == w.id && n < 20 {
			runs = append(runs, r)
			n++
		}
	}
	sig := fmt.Sprintf("%+v", runs)
	if sig == w.runsSig && len(w.runs.Children) > 0 {
		return
	}
	w.runsSig = sig
	if len(runs) == 0 {
		w.runs.Children = []ui.Widget{formHelp("No check has run for this plan yet.")}
		w.s.relayout()
		return
	}
	now := w.s.Now()
	head := []string{"VM", "When", "Result", "What it found", ""}
	weights := []float64{1.4, 1.2, 1.2, 3, 2.2}
	cell := func(i int, wd ui.Widget) ui.Widget {
		if l, ok := wd.(*ui.Label); ok {
			l.Wrap = true
		}
		wd.Base().Grow = weights[i]
		wd.Base().Shrink = true
		wd.Base().FixedW = 1
		return wd
	}
	hr := ui.HBox(8)
	for i, h := range head {
		hr.Children = append(hr.Children, cell(i, ui.Text(h, 12, ui.WeightSemibold, ui.ToneText)))
	}
	hr.Style = ui.Style{Padding: ui.Insets{Top: 6, Right: 8, Bottom: 6, Left: 8}}
	rows := []ui.Widget{hr}
	for _, r := range runs {
		r := r
		res := RckStateText[r.State]
		if res == "" {
			res = r.State
		}
		if r.State == "running" {
			res = r.StepText
			if res == "" {
				res = "Running"
			}
		}
		tone := ui.ToneText
		switch r.State {
		case "failed":
			tone = ui.ToneBad
		case "warning":
			tone = ui.ToneWarn
		case "passed":
			tone = ui.ToneGood
		}
		when := r.Finished
		if when == "" {
			when = r.Started
		}
		msg := ui.Text(r.Message, 12, ui.WeightNormal, ui.ToneText)
		msg.Wrap = true
		btns := ui.HBox(4)
		if r.Report != "" {
			for _, x := range [][3]string{{"", "Open report", "The interactive web page"}, {"docx", "Word", ""}, {"pdf", "PDF", ""}} {
				ext := x[0]
				b := ui.SecondaryButton(x[1], "", func() { w.open(r.ID, ext) })
				b.Tooltip = x[2]
				btns.Children = append(btns.Children, b)
			}
		}
		line := ui.HBox(8, cell(0, ui.Text(r.VM, 12, ui.WeightNormal, ui.ToneText)), cell(1, ui.Text(FmtWhen(when, now, true, false), 12, ui.WeightNormal, ui.ToneText)),
			cell(2, ui.Text(res, 12, ui.WeightSemibold, tone)), cell(3, msg), cell(4, btns))
		line.Align = ui.AlignCenter
		line.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Border: x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 6, Right: 8, Bottom: 6, Left: 8}}
		}
		rows = append(rows, line)
	}
	w.runs.Children = rows
	w.s.relayout()
}

// open is rckOpen: the run's report, as a web page, Word or PDF.
func (w *ReplicaChecksWin) open(id, ext string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := w.s.api.Post(ctx, "/api/open", map[string]any{"kind": "replicacheck" + ext + ":" + id}, nil)
		if err != nil {
			w.s.post(func() { w.say("The report could not be opened: "+err.Error(), true) })
		}
	}()
}
