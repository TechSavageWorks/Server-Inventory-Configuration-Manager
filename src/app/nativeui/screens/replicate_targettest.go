package screens

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Test failover on HyperCore, Nutanix and Proxmox (receiver media jobs):
// the page's #ttSection and #ttForm, `GET`/`POST /api/repl/targettest`.
// The job pauses at the end of its round, the receiver VM is cloned with
// its network disconnected, and ending the test removes only the clone.

// TtTest is replTargetTest.
type TtTest struct {
	StartUnconfirmed bool   `json:"startUnconfirmed"`
	ID               string `json:"id"`
	Platform         string `json:"platform"`
	Server           string `json:"server"`
	Agent            string `json:"agent"`
	Job              string `json:"job"`
	SourceVM         string `json:"sourceVM"`
	SourceID         string `json:"sourceID"`
	Name             string `json:"name"`
	VMID             string `json:"vmID"`
	RecoveryPoint    string `json:"recoveryPoint"`
}

func (t TtTest) key() map[string]any {
	return map[string]any{"agent": t.Agent, "job": t.Job, "platform": t.Platform, "server": t.Server, "sourceID": t.SourceID, "vmID": t.VMID}
}

// TtState is GET /api/repl/targettest.
type TtState struct {
	Connected   bool   `json:"connected"`
	Platform    string `json:"platform"`
	Server      string `json:"server"`
	User        string `json:"user"`
	Certificate *struct {
		Thumbprint string `json:"thumbprint"`
		Message    string `json:"message"`
	} `json:"certificate"`
	Running   bool     `json:"running"`
	Log       []string `json:"log"`
	Error     string   `json:"error"`
	Tests     []TtTest `json:"tests"`
	Operation string   `json:"operation"`
	Agent     string   `json:"agent"`
	Job       string   `json:"job"`
}

var ttPlatforms = regexp.MustCompile(`^(scale|nutanix|proxmox)$`)
var ttNames = map[string]string{"scale": "Scale Computing HyperCore", "nutanix": "Nutanix AHV", "proxmox": "Proxmox VE"}
var ttDiskTarget = regexp.MustCompile(`(?i)^disk-`)

// ttCanStart: a seeded copy into receiver disks that is not cut over.
func ttCanStart(j RpJob) bool {
	if len(j.Spec.Disks) == 0 || j.Spec.FilesOnly || j.Status.State == "cut-over" || j.Status.State == "cutting-over" {
		return false
	}
	for _, d := range j.Spec.Disks {
		if !ttDiskTarget.MatchString(d.Target) {
			return false
		}
	}
	return true
}

// ttFor is the page's ttFor: the test belongs to the job on that source.
func (r *Replicate) ttFor(agentOf, jobOf, agent, job string) bool {
	if jobOf != job {
		return false
	}
	if agentOf != "" {
		return agentOf == agent
	}
	// A legacy job ID alone must not pick between two source servers.
	n, only := 0, ""
	for _, a := range r.agents() {
		for _, j := range a.Live.Jobs {
			if j.Spec.ID == job {
				n++
				only = a.ID
			}
		}
	}
	return n == 1 && only == agent
}

func ttMatch(x TtTest, t *TtState) bool {
	return t != nil && t.Connected && ttPlatforms.MatchString(x.Platform) && x.Platform == t.Platform && x.Server != "" && strings.EqualFold(x.Server, t.Server)
}

func (r *Replicate) ttActive(x TtTest) bool {
	if r.tt == nil {
		return false
	}
	n := 0
	var m TtTest
	for _, t := range r.tt.Tests {
		if t.ID == x.ID {
			n++
			m = t
		}
	}
	if n != 1 || m.Name != x.Name {
		return false
	}
	a, _ := json.Marshal(m.key())
	b, _ := json.Marshal(x.key())
	return string(a) == string(b)
}

// ttLoad is ttLoad: read the state, every 1.3 s while a cleanup review
// waits on a running step.
func (r *Replicate) ttLoad() {
	r.ttAt = r.Now()
	r.ttSeq++
	seq := r.ttSeq
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		var st TtState
		err := api.Get(ctx, "/api/repl/targettest", &st)
		r.onUI(func() {
			if seq != r.ttSeq {
				return
			}
			if err != nil {
				st = TtState{Error: err.Error()}
			}
			r.tt = &st
			if w := r.ttWin; w != nil && w.review != nil {
				w.review.waiting = false
			}
			r.ttRender()
			if st.Running && r.ttWin != nil && r.ttWin.review != nil {
				time.AfterFunc(1300*time.Millisecond, func() { r.onUI(r.ttLoad) })
			}
		})
	}()
}

func (r *Replicate) ttSay(text string, bad bool) {
	r.ttMsg, r.ttBad = text, bad
	if w := r.ttWin; w != nil {
		w.status.Text, w.status.Tone = text, ui.ToneMuted
		if bad {
			w.status.Tone = ui.ToneBad
		}
	}
}

// ttPost is ttPost.
func (r *Replicate) ttPost(body map[string]any, message string) {
	if r.ttBusy {
		return
	}
	r.ttBusy = true
	r.ttSay(message, false)
	r.ttRender()
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		err := api.Post(ctx, "/api/repl/targettest", body, nil)
		r.onUI(func() {
			r.ttBusy = false
			if err != nil {
				r.ttSay(err.Error(), true)
			} else if body["action"] == "start" && r.ttWin != nil {
				r.ttWin.close()
			}
			r.ttLoad()
		})
	}()
}

// ttSection is #ttSection in the job pane: the job's active tests, Stop
// and the log. It reads the state when it is old (renderTt).
func (r *Replicate) ttSection(agent, job string, j RpJob) []ui.Widget {
	can := ttCanStart(j)
	t := r.tt
	var active []TtTest
	mine := false
	if t != nil {
		for _, x := range t.Tests {
			if r.ttFor(x.Agent, x.Job, agent, job) {
				active = append(active, x)
			}
		}
		mine = r.ttFor(t.Agent, t.Job, agent, job)
	}
	show := can || len(active) > 0 || mine && t.Running
	age := 2 * time.Second
	if t != nil {
		age = 10 * time.Second
		if t.Running {
			age = 2500 * time.Millisecond
		}
	}
	if (show || r.ttWin != nil || t == nil) && r.Now().Sub(r.ttAt) > age {
		r.ttLoad()
	}
	if !show {
		return nil
	}
	var kids []ui.Widget
	busy := r.ttBusy || t != nil && t.Running
	for _, x := range active {
		x := x
		verb := " runs on "
		if x.StartUnconfirmed {
			verb = " needs cleanup on "
		}
		label := "Review cleanup…"
		if ttMatch(x, t) {
			label = "End test…"
		}
		b := ui.SecondaryButton(label, "", func() {
			if ttMatch(x, r.tt) {
				r.ttEnd(x)
			} else {
				r.ttManage(x, nil)
			}
		})
		b.Small, b.Disabled = true, busy
		line := rdyText(x.Name+verb+x.Server+" from the recovery point of "+FmtWhen(x.RecoveryPoint, r.Now(), false)+".", ui.ToneWarn)
		kids = append(kids, ui.HBox(8, grow(line), b))
	}
	if mine && t.Running {
		stop := ui.SecondaryButton("Stop", "", func() {
			if r.tt != nil && r.tt.Running {
				r.ttPost(map[string]any{"action": "cancel", "operation": r.tt.Operation}, "Stopping.")
			}
		})
		stop.Small, stop.Disabled = true, r.ttBusy
		kids = append(kids, ui.HBox(0, stop, ui.Spacer()))
	}
	if t != nil && !t.Running && t.Error != "" && !r.ttBusy && (mine || t.Operation == "") && r.ttMsg == "" {
		r.ttMsg, r.ttBad = t.Error, true
	}
	if r.ttMsg != "" {
		tone := ui.ToneMuted
		if r.ttBad {
			tone = ui.ToneBad
		}
		kids = append(kids, rdyText(r.ttMsg, tone))
	}
	if mine && t != nil && len(t.Log) > 0 {
		log := lightLogPane("Log", r.api, func() *ui.Ctx { return r.ctx }, r.onUI)
		log.set(t.Log)
		kids = append(kids, log.box)
	}
	if len(kids) == 0 {
		return nil
	}
	return append([]ui.Widget{rcHead("Test failover on the target platform")}, kids...)
}

// ttReview is ttReview: the saved test a cleanup window is about.
type ttReview struct {
	test                         TtTest
	view                         *vrWin
	waiting, submitted, attempts bool
	operation                    string
}

// ttWin is #ttForm.
type ttWin struct {
	r                        *Replicate
	agent, job               string
	review                   *ttReview
	d                        *ui.Drawer
	closeFn                  func()
	connected, status        *ui.Label
	platform                 *ui.Select
	server, user, pass, node *ui.TextField
	userL, passL             *ui.Label
	nodeF                    ui.Widget
	connect, trust           *ui.Button
	connBox, startBox        *ui.Box
	source, name             *ui.TextField
	tick                     *ui.ConfirmTick
	start, end, cancel       *ui.Button
}

func (w *ttWin) close() {
	if w.closeFn != nil {
		w.closeFn()
	}
}

// openTargetTest opens Test failover on the target platform for the job.
func (r *Replicate) openTargetTest(agent, job string) *ttWin {
	_, j, ok := r.job(agent, job)
	if r.ctx == nil || !ok || !ttCanStart(j) {
		return nil
	}
	w := r.newTtWin(agent, job, nil)
	w.source.SetValue(j.Spec.Name)
	w.name.SetValue(j.Spec.Name + "-TEST")
	w.closeFn = w.d.Open(r.ctx)
	r.ttLoad()
	w.sync()
	return w
}

// ttManage is ttManage: Review test cleanup for a saved test.
func (r *Replicate) ttManage(x TtTest, v *vrWin) *ttWin {
	if r.ctx == nil || r.ttBusy {
		return nil
	}
	w := r.newTtWin(x.Agent, x.Job, &ttReview{test: x, view: v, waiting: true})
	w.platform.Value = x.Platform
	w.server.SetValue(x.Server)
	w.closeFn = w.d.Open(r.ctx)
	r.ttLoad()
	w.sync()
	return w
}

func (r *Replicate) newTtWin(agent, job string, rv *ttReview) *ttWin {
	if r.ttWin != nil {
		r.ttWin.close()
	}
	w := &ttWin{r: r, agent: agent, job: job, review: rv}
	cleanup := rv != nil
	w.connected = formHelp("")
	w.status = formHelp("")
	w.platform = pageSelect([]ui.Option{{Value: "scale", Text: "Scale Computing HyperCore"}, {Value: "nutanix", Text: "Nutanix AHV (Prism Central)"}, {Value: "proxmox", Text: "Proxmox VE"}}, "scale")
	w.platform.OnChange = func(string) { w.sync() }
	w.platform.Disabled = cleanup
	w.server = formInput("hc3.example.com", 0)
	w.server.ReadOnly = cleanup
	w.user, w.pass, w.node = formInput("", 0), formInput("", 0), formInput("", 0)
	w.pass.Password = true
	for _, f := range []*ui.TextField{w.server, w.user, w.pass, w.node} {
		f.OnChange = func(string) { w.sync() }
	}
	w.userL = ui.Text("User name", 12, ui.WeightSemibold, ui.ToneText)
	w.passL = ui.Text("Password", 12, ui.WeightSemibold, ui.ToneText)
	w.nodeF = formField("Proxmox node (blank for the first)", w.node)
	w.connect = ui.SecondaryButton("Connect", "", func() { w.doConnect("") })
	w.trust = ui.SecondaryButton("Trust this thumbprint and connect", "", func() {
		if r.tt != nil && r.tt.Certificate != nil {
			w.doConnect(r.tt.Certificate.Thumbprint)
		}
	})
	two := func(a, b ui.Widget) ui.Widget {
		g := newEqualCols(2, 12)
		g.Children = []ui.Widget{a, b}
		return g
	}
	w.connBox = ui.VBox(10, two(formField("Platform", w.platform), formField("Server", w.server)),
		two(ui.VBox(4, w.userL, w.user), ui.VBox(4, w.passL, w.pass)), w.nodeF, ui.HBox(8, w.connect, w.trust, ui.Spacer()))
	w.source, w.name = formInput("", 0), formInput("", 0)
	w.source.OnChange = func(string) { w.sync() }
	w.name.OnChange = func(string) { w.tick.Checked = false; w.sync() }
	w.tick = ui.NewConfirmTick("I understand the receiver VM is cloned as the test VM", func(bool) { w.sync() })
	w.startBox = ui.VBox(10, two(formField("VM that runs the receiver", w.source), formField("Name for the test VM", w.name)), w.tick)
	body := ui.VBox(12)
	if cleanup {
		x := rv.test
		head := "End this isolated test"
		if x.StartUnconfirmed {
			head = "Startup was not confirmed"
		}
		panel := ui.VBox(6, ui.Text(head, 13, ui.WeightSemibold, ui.ToneText),
			kvGrid([][2]string{{"Remove", x.Name + " (" + x.VMID + ") and its disks"}, {"Keep", x.SourceVM + " (" + x.SourceID + ") and its disks"}}),
			formHelp("End test turns off and deletes the test VM. You cannot undo this step."))
		panel.Style = ui.Style{BorderW: 1, Radius: 8, Padding: ui.Uniform(10)}
		panel.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Surface2, Border: x.Theme.LineToken, BorderW: 1, Radius: 8, Padding: ui.Uniform(10)}
		}
		body.Children = append(body.Children, panel, w.connected, w.connBox)
	} else {
		body.Children = append(body.Children, formHelp("For VMs on Scale Computing HyperCore, Nutanix AHV or Proxmox VE. The application pauses the job at the end of its current round, clones the receiver with separate disks and resumes replication. The test VM starts with its network disconnected. Ending the test removes only the test VM and its disks."),
			w.connected, w.connBox, w.startBox)
	}
	w.start = ui.PrimaryButton("Start test failover", w.doStart)
	w.end = ui.PrimaryButton("End test…", func() {
		if w.review != nil && !w.end.Disabled {
			r.ttEnd(w.review.test)
		}
	})
	w.cancel = ui.SecondaryButton("Cancel", "", func() { w.close() })
	title := "Test failover on the target platform"
	if cleanup {
		title, w.cancel.Text = "Review test cleanup", "Close"
		w.start.Hidden = true
	} else {
		w.end.Hidden = true
	}
	w.d = ui.NewDrawer(title, body, w.start, w.end, w.cancel).Center(520)
	w.d.Fields = ui.RowFields
	w.d.SetFootLead(grow(w.status), nil)
	w.d.OnClose = func() {
		w.pass.SetValue("")
		if r.ttWin == w {
			r.ttWin = nil
			r.showPane()
			r.relayout()
		}
	}
	r.ttWin = w
	r.ttSay("", false)
	return w
}

// sync is syncTt plus the window's part of renderTt.
func (w *ttWin) sync() {
	r := w.r
	t := r.tt
	if t == nil {
		t = &TtState{}
	}
	px := w.platform.Value == "proxmox"
	w.nodeF.Base().Hidden = !px
	w.userL.Text, w.passL.Text = "User name", "Password"
	if px {
		w.userL.Text, w.passL.Text = "API token ID (user@realm!token)", "Token secret"
	}
	supported := t.Connected && ttPlatforms.MatchString(t.Platform)
	switch {
	case !t.Connected:
		w.connected.Text = "Connect to the platform that runs the receiver VM. The password or token secret stays in memory only."
	case supported:
		w.connected.Text = "Connected to " + ttNames[t.Platform] + " at " + t.Server + " as " + t.User + "."
	default:
		w.connected.Text = "Connected to " + t.Server + ", which is not HyperCore, Nutanix or Proxmox. Connect to one of those below."
	}
	rv := w.review
	if rv != nil {
		x := rv.test
		found, match := r.ttActive(x), ttMatch(x, t)
		supported = match || !found || rv.waiting
		switch {
		case rv.waiting:
			w.connected.Text = "Checking the saved test…"
		case !found:
			w.connected.Text = "This test is no longer in the active list or its identity changed. Close this window and refresh Verification."
			if (t.Operation == "" || r.ttFor(t.Agent, t.Job, x.Agent, x.Job)) && t.Error != "" {
				w.connected.Text = t.Error
			}
		case match:
			w.connected.Text = "Connected to " + ttNames[t.Platform] + " at " + t.Server + "."
		default:
			w.connected.Text = "Connect to " + x.Server + " to end this test. The connection is shared with other tools in this application."
		}
		if rv.submitted && !t.Running && !rv.waiting {
			same := rv.operation != "" && rv.operation == t.Operation
			gone := true
			for _, y := range t.Tests {
				if y.ID == x.ID {
					gone = false
				}
			}
			rv.submitted = false
			if same && t.Error == "" && gone {
				w.close()
				if v := rv.view; v != nil && !v.closed && v.tab == "tests" {
					if v.testDraft {
						v.message("Test cleanup confirmed. Save your pending result or refresh to see the latest history.", false)
					} else {
						v.send(map[string]any{"action": "get"}, "Test cleanup confirmed.")
					}
				}
				return
			} else if !same || t.Error == "" {
				r.ttSay("Cleanup has not been confirmed. Refresh Verification and check the saved test before trying again.", true)
			}
		}
	}
	w.connBox.Hidden = supported
	cert := t.Certificate != nil && !t.Connected && (rv == nil || rv.attempts)
	w.trust.Hidden = !cert
	if cert {
		w.trust.Tooltip = "SHA-256 " + t.Certificate.Thumbprint
		msg := t.Certificate.Message
		if msg == "" {
			msg = "The certificate is not trusted. Its SHA-256 thumbprint is " + t.Certificate.Thumbprint + ". Check it, then trust it."
		}
		r.ttSay(msg, true)
	}
	busy := r.ttBusy || t.Running
	name := strings.TrimSpace(w.name.Value)
	if name != "" {
		w.tick.Text = "I understand the receiver VM is cloned as " + name
		typedAs(w.tick, name, "Type the test VM's name to confirm")
	} else {
		w.tick.Text = "I understand the receiver VM is cloned as the test VM"
		w.tick.Expected = ""
	}
	blocked := rv != nil && (rv.waiting || rv.submitted || !r.ttActive(rv.test))
	w.connect.Disabled = busy || blocked || strings.TrimSpace(w.server.Value) == "" || strings.TrimSpace(w.user.Value) == ""
	w.trust.Disabled = w.connect.Disabled
	_, j, ok := r.job(w.agent, w.job)
	w.start.Disabled = rv != nil || !ok || !ttCanStart(j) || busy || !supported || name == "" || strings.TrimSpace(w.source.Value) == "" || !w.tick.Checked
	w.end.Disabled = rv == nil || blocked || busy || !ttMatch(rv.test, t)
	r.relayout()
}

// ttRender is renderTt: the pane and the open window.
func (r *Replicate) ttRender() {
	if r.ttWin != nil {
		r.ttWin.sync()
	}
	r.showPane()
	r.relayout()
}

func (w *ttWin) doConnect(thumbprint string) {
	r := w.r
	if w.connect.Disabled {
		return
	}
	if rv := w.review; rv != nil {
		if w.platform.Value != rv.test.Platform || w.server.Value != rv.test.Server {
			return
		}
		rv.attempts = true
	}
	body := map[string]any{"platform": w.platform.Value, "server": strings.TrimSpace(w.server.Value), "user": strings.TrimSpace(w.user.Value), "password": w.pass.Value, "node": strings.TrimSpace(w.node.Value)}
	if thumbprint != "" {
		body["thumbprint"] = thumbprint
	}
	r.ttBusy = true
	r.ttSay("Connecting.", false)
	w.sync()
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		err := api.Post(ctx, "/api/vmware/target/connect", body, nil)
		r.onUI(func() {
			r.ttBusy = false
			if err != nil {
				r.ttSay(err.Error(), true)
			} else {
				w.pass.SetValue("")
				msg := "Connected."
				if w.review != nil {
					msg = ""
				}
				r.ttSay(msg, false)
			}
			r.ttLoad()
		})
	}()
}

func (w *ttWin) doStart() {
	r := w.r
	if w.start.Disabled || w.review != nil {
		return
	}
	nm := strings.TrimSpace(w.name.Value)
	src := strings.TrimSpace(w.source.Value)
	agent, job := w.agent, w.job
	r.askCfm("Start the test VM "+nm, []string{"The job pauses when its current round ends, then the receiver VM is cloned as " + nm + " with its network disconnected. The receiver VM is not changed."}, "Start test", false, func() {
		r.ttPost(map[string]any{"action": "start", "agent": agent, "job": job, "sourceVM": src, "name": nm, "confirm": nm}, "Starting. The job pauses when its current round ends, then the clone is made.")
	})
}

// ttEnd is ttEnd: End the test of NAME, in its own window (rule 153) with
// a tick box that sends the name (rule 55).
func (r *Replicate) ttEnd(x TtTest) {
	if r.ttBusy || r.tt == nil || r.tt.Running || !r.ttActive(x) || !ttMatch(x, r.tt) || r.ctx == nil {
		return
	}
	nm, srv := x.Name, x.Server
	var rv *ttReview
	if r.ttWin != nil {
		rv = r.ttWin.review
	}
	tick := typedAs(ui.NewConfirmTick("I understand "+nm+" is turned off and deleted on "+srv, nil), nm, "Type the test VM's name: "+nm)
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	run := ui.PrimaryButton("End test", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("End the test of "+nm, ui.VBox(12, formHelp("The test VM "+nm+" ("+x.VMID+") is turned off and deleted on "+srv+". The receiver VM "+x.SourceVM+" ("+x.SourceID+") is not changed."), tick, status), run, cancel).Confirm(640)
	var closeFn, failed func()
	tick.OnChange = func(on bool) { run.Disabled = !on; r.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		run.Disabled = true
		d.SetStatus("Working…")
		api := r.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			var reply struct {
				Operation string `json:"operation"`
			}
			err := api.Post(ctx, "/api/repl/targettest", map[string]any{"action": "end", "id": x.ID, "reviewed": x.key(), "confirm": nm}, &reply)
			r.onUI(func() {
				d.SetStatus("")
				if err != nil {
					status.Text = err.Error()
					run.Disabled = false
					failed()
					r.relayout()
					return
				}
				closeFn()
				if rv != nil && r.ttWin != nil && rv == r.ttWin.review {
					rv.submitted, rv.operation, rv.waiting = true, reply.Operation, true
					r.ttWin.sync()
				}
				r.ttSay("Turning the test VM off and deleting it.", false)
				r.ttLoad()
			})
		}()
	}
	startConfirm(d, r.ctx, tick, run, false, &closeFn, &failed)
}
