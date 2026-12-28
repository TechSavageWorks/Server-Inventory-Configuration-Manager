package screens

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Client isolation (isoOpen, rules 224 and 225): a Hyper-V host's two VMs,
// the original and its replacement, with the listed ports blocked on one
// or both. Everything goes through /api/repl/reverse. A missed reply is
// never sent again; the window only reads the recorded outcome.

// IsoChoice is what the isolation blocks and checks.
type IsoChoice struct {
	Original     string `json:"original"`
	Replacement  string `json:"replacement"`
	TestIP       string `json:"testIP"`
	TCP          string `json:"tcp"`
	UDP          string `json:"udp"`
	Restore      bool   `json:"restore"`
	Background   bool   `json:"background"`
	Applications bool   `json:"applications"`
}

// IsoStartup is the Windows startup check after the previous owner is off.
type IsoStartup struct {
	State   string `json:"state"`
	Message string `json:"message"`
	At      string `json:"at"`
	Grant   *struct {
		Original bool `json:"original"`
	} `json:"grant"`
	Evidence *struct {
		Result  string `json:"result"`
		Started string `json:"started"`
	} `json:"evidence"`
}

// IsoProfile is the network the startup check restores.
type IsoProfile struct {
	Addresses []struct {
		IP     string `json:"ip"`
		Prefix int    `json:"prefix"`
		Skip   bool   `json:"skip"`
	} `json:"addresses"`
	Routes []struct {
		Gateway string `json:"gateway"`
	} `json:"routes"`
	DNS []string `json:"dns"`
}

// IsoEvent is one line of an access or return history.
type IsoEvent struct {
	At        string `json:"at"`
	State     string `json:"state"`
	Step      string `json:"step"`
	Writer    string `json:"writer"`
	Reference string `json:"reference"`
}

// IsoAccess is a record's client access.
type IsoAccess struct {
	Pending Truthy      `json:"pending"` // the change on its way
	State   string      `json:"state"`
	Version int64       `json:"version"`
	Host    string      `json:"host"`
	Network string      `json:"network"`
	Choice  IsoChoice   `json:"choice"`
	Startup *IsoStartup `json:"startup"`
	Profile *IsoProfile `json:"profile"`
	Events  []IsoEvent  `json:"events"`
}

// IsoApp is the Target Service's application check.
type IsoApp struct {
	Verdict string `json:"verdict"`
	At      string `json:"at"`
	Message string `json:"message"`
	Passed  bool   `json:"passed"`
}

// RvLoss is a report's reconciliation of acknowledged writes.
type RvLoss struct {
	Expected   int `json:"expected"`
	Observed   int `json:"observed"`
	Missing    int `json:"missing"`
	Altered    int `json:"altered"`
	Duplicates int `json:"duplicates"`
	Unexpected int `json:"unexpected"`
}

// RvGuided is a guided return's state.
type RvGuided struct {
	Version           int64  `json:"version"`
	Step              string `json:"step"`
	Writer            string `json:"writer"`
	Hold              string `json:"hold"`
	FrozenAt          string `json:"frozenAt"`
	Retried           bool   `json:"retried"`
	ReviewOnInterrupt bool   `json:"reviewOnInterrupt"`
	Boundary          struct {
		Host  string `json:"host"`
		Point string `json:"point"`
	} `json:"boundary"`
	Initial *struct {
		Rollback string `json:"rollback"`
	} `json:"initial"`
	Recovered *struct {
		Report string `json:"report"`
		At     string `json:"at"`
		Digest string `json:"digest"`
		Loss   RvLoss `json:"loss"`
	} `json:"recovered"`
	Takeover *struct {
		Report   string `json:"report"`
		Rollback string `json:"rollback"`
	} `json:"takeover"`
	Final *struct {
		LastCommit any `json:"lastCommit"`
	} `json:"final"`
	Events    []IsoEvent `json:"events"`
	Protected *struct {
		Job string `json:"job"`
	} `json:"protected"`
}

// RvRecord is a reverse protection or isolation record.
type RvRecord struct {
	ID           string     `json:"id"`
	Agent        string     `json:"agent"`
	Job          string     `json:"job"`
	ReverseJob   string     `json:"reverseJob"`
	ReverseName  string     `json:"reverseName"`
	Forward      string     `json:"forward"`
	Name         string     `json:"name"`
	Server       string     `json:"server"`
	State        string     `json:"state"`
	Media        string     `json:"media"`
	PartialMedia bool       `json:"partialMedia"`
	Message      string     `json:"message"`
	Receiver     string     `json:"receiver"`
	ReceiverGone bool       `json:"receiverGone"`
	RecoveryHold string     `json:"recoveryHold"`
	Access       *IsoAccess `json:"access"`
	Application  *IsoApp    `json:"application"`
	Guided       *RvGuided  `json:"guided"`
	// StartupJob and StartupState are the moved server's first start, as
	// isolation checked it (confirmed, manual, attention or pending).
	StartupJob   string `json:"startupJob"`
	StartupState string `json:"startupState"`
}

var isoStates = map[string]string{"original": "Original open", "replacement": "Replacement open", "blocked": "Both blocked", "test-original": "Test client only on original", "test-replacement": "Test client only on replacement", "removed": "Removed"}

func isoSummary(a *IsoAccess) string {
	if a == nil {
		return "Unknown"
	}
	if a.Pending {
		return "Unconfirmed · check both adapters"
	}
	if s, ok := isoStates[a.State]; ok {
		return s
	}
	return "Unknown"
}

// isoFor is the isolation record of a job, its reverse job or its forward.
func (r *Replicate) isoFor(agent, id string) *RvRecord {
	if r.state == nil {
		return nil
	}
	for i := range r.state.Isolation {
		x := &r.state.Isolation[i]
		if x.Agent == agent && (id == x.Job || id == x.ReverseJob || id == x.Forward) {
			return x
		}
	}
	return nil
}

func isoWaiting(a *IsoAccess) bool {
	if a == nil || a.Startup == nil {
		return false
	}
	switch a.Startup.State {
	case "waiting", "requested", "verifying":
		return true
	}
	return false
}

// isoMatchedStatus is the one fresh record that still matches r: the same
// job, choices and host, and no older access.
func isoMatchedStatus(r *RvRecord, list []RvRecord) *RvRecord {
	var m []RvRecord
	for _, x := range list {
		if x.ID == r.ID {
			m = append(m, x)
		}
	}
	if len(m) != 1 || r.ID == "" || r.Agent == "" || r.Job == "" || r.Access == nil {
		return nil
	}
	f := m[0]
	a := f.Access
	if a == nil || f.Agent != r.Agent || f.Job != r.Job {
		return nil
	}
	if _, ok := isoStates[a.State]; !ok {
		return nil
	}
	if a.Version < r.Access.Version || a.Host != r.Access.Host || a.Network != r.Access.Network || a.Choice != r.Access.Choice {
		return nil
	}
	if a.Version == r.Access.Version && (a.State != r.Access.State || a.Pending != r.Access.Pending) {
		return nil
	}
	return &f
}

// rcFields holds a page's inputs by key, like the page's fields objects.
type rcFields map[string]any

func (f rcFields) str(k string) string { s, _ := f[k].(string); return s }
func (f rcFields) on(k string) bool    { b, _ := f[k].(bool); return b }

func rcInput(f rcFields, key, label string) ui.Widget {
	in := formInput("", 0)
	in.Value = f.str(key)
	in.OnChange = func(v string) { f[key] = v }
	in.Height = 34
	return formField(label, in)
}

func rcTick(f rcFields, key, label string, then func()) *ui.Checkbox {
	return ui.NewCheckbox(label, f.on(key), func(on bool) {
		f[key] = on
		if then != nil {
			then()
		}
	})
}

// rcNameTick is the page's "Type NAME to confirm" field with its tick box
// (cfmField): it follows Help > Settings' confirmation style, and once
// confirmed it sends the name as confirm.
func rcNameTick(f rcFields, name, what string) *ui.ConfirmTick {
	t := ui.NewConfirmTick(what, func(on bool) {
		if on {
			f["confirm"] = name
		} else {
			delete(f, "confirm")
		}
	})
	t.Checked = f.str("confirm") != ""
	typedAs(t, name, "")
	if t.Auto {
		f["confirm"] = name
	}
	return t
}

// rcTickWhy is what a refusal says while a confirmation is open: ticks in
// the page's tick style, typed in its typed style.
func rcTickWhy(typed, tick string) string {
	if ui.ConfirmStyle == "typed" {
		return typed
	}
	return tick
}

func rcGrid(kids ...ui.Widget) ui.Widget {
	var rows []ui.Widget
	for i := 0; i < len(kids); i += 2 {
		row := newEqualCols(2, 14)
		row.Children = append(row.Children, kids[i])
		if i+1 < len(kids) {
			row.Children = append(row.Children, kids[i+1])
		}
		rows = append(rows, row)
	}
	return spaceOver(8, 0, ui.VBox(18, rows...))
}

func rcProblem(s string) ui.Widget { return rdyText(s, ui.ToneBad) }

func rcHead(s string) ui.Widget { return ui.Text(s, 14, ui.WeightBold, ui.ToneText) }

// isoWin is the Client isolation drawer.
type isoWin struct {
	r        *Replicate
	ref      *[2]string
	guide    *RvRecord
	record   *RvRecord
	preview  map[string]any
	plan     map[string]any
	fields   rcFields
	busy     bool
	editing  bool
	changed  bool
	closed   bool
	timer    *time.Timer
	watch    int
	body     *ui.Box
	status   *ui.Label
	d        *ui.Drawer
	onClosed func()
}

// openIsolation is isoOpen: ref is the job, or nil for every isolated job.
func (r *Replicate) openIsolation(agent, job string, guide *RvRecord) *isoWin {
	if r.ctx == nil {
		return nil
	}
	v := &isoWin{r: r, guide: guide, fields: rcFields{"restore": true}}
	if agent != "" {
		v.ref = &[2]string{agent, job}
	}
	v.body = ui.VBox(12)
	v.status = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	v.status.Wrap = true
	v.d = ui.NewDrawer("Client isolation", v.body).Center(730)
	v.d.SetLook(ui.DrawerLook{Plain: true, Title: 16, TitleMin: 10.5, SubSize: 12, PadX: [3]float64{18, 1, 18},
		HeadTop: 14, HeadBottom: 14, BodyTop: 18, BodyBottom: 18, FootY: 10, NoFootLine: true})
	v.d.SetFootLead(grow(v.status), nil)
	v.d.OnClose = func() {
		v.closed = true
		v.stop()
		if v.changed {
			go r.load()
		}
		if v.onClosed != nil {
			v.onClosed()
		}
	}
	v.d.Open(r.ctx)
	v.load()
	return v
}

func (v *isoWin) stop() {
	v.watch++
	if v.timer != nil {
		v.timer.Stop()
	}
}

func (v *isoWin) say(s string, bad bool) {
	v.status.Text = s
	v.status.Tone = ui.ToneMuted
	if bad {
		v.status.Tone = ui.ToneBad
	}
	v.d.ShowFoot(s != "")
	v.r.relayout()
}

// isoBar is the row of buttons a page of this window has among its parts.
func isoBar(buttons ...ui.Widget) *ui.Box {
	b := ui.HBox(8, buttons...)
	b.Wrap, b.Align = true, ui.AlignCenter
	b.Style.Padding.Top = 8
	return b
}

func (v *isoWin) page(title string, kids []ui.Widget, buttons ...ui.Widget) {
	v.d.SetTitle(title)
	if len(buttons) > 0 {
		kids = append(kids, isoBar(buttons...))
	}
	v.body.Children = kids
	v.status.Text = ""
	v.d.ShowFoot(false)
	v.r.relayout()
}

// send is isoSend: GET the records, or POST one change, one at a time.
func (v *isoWin) send(body map[string]any, done func(data rvReply)) {
	if v.busy || v.closed {
		return
	}
	v.busy = true
	if body != nil {
		v.say("Checking client access…", false)
	} else {
		v.say("Checking saved jobs…", false)
	}
	rec := v.record
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		var out rvReply
		var err error
		if body != nil {
			err = v.r.api.Post(ctx, "/api/repl/reverse", body, &out)
		} else {
			err = v.r.api.Get(ctx, "/api/repl/reverse", &out)
		}
		v.r.onUI(func() {
			if v.closed {
				return
			}
			v.busy = false
			action, _ := body["action"].(string)
			changed := body != nil && rec != nil && body["id"] == rec.ID && action != "access-check"
			msg := ""
			if err != nil {
				msg = err.Error()
			} else if changed {
				var list []RvRecord
				if out.Record != nil {
					list = []RvRecord{*out.Record}
				}
				if a := isoMatchedStatus(rec, list); a == nil || a.Access.Pending {
					msg = "The reply did not confirm the change for this job."
				}
			} else if action == "access-enable" && (out.Record == nil || out.Record.Access == nil) {
				msg = "Could not confirm the new isolation record."
			}
			if msg != "" {
				v.say(msg, true)
				if body != nil && action != "access-preview" {
					kids := []ui.Widget{rcProblem(msg), formHelp("Keep clients isolated independently until both adapters are verified. A missing reply gives no proof of access.")}
					if changed {
						v.readAfterChange(rec, kids)
						return
					}
					v.page("Check client isolation", kids, ui.SecondaryButton("Reload saved state", "", v.load))
					v.say(msg, true)
				}
				return
			}
			v.say("", false)
			done(out)
		})
	}()
}

// rvReply is POST or GET /api/repl/reverse's answer.
type rvReply struct {
	Isolation []RvRecord          `json:"isolation"`
	Records   []RvRecord          `json:"records"`
	Record    *RvRecord           `json:"record"`
	Building  map[string]bool     `json:"building"`
	Logs      map[string][]string `json:"logs"`
	Checked   string              `json:"checked"`
	// The adapter check's power states.
	OriginalPower    string          `json:"originalPower"`
	ReplacementPower string          `json:"replacementPower"`
	Serving          string          `json:"serving"`
	Reviewed         any             `json:"reviewed"`
	Name             string          `json:"name"`
	Access           *IsoAccess      `json:"access"`
	StopNote         string          `json:"stopNote"`
	Warning          string          `json:"warning"`
	Template         json.RawMessage `json:"template"`
	Preview          *RvPreview      `json:"preview"`
	Inventory        json.RawMessage `json:"inventory"`
}

func (v *isoWin) load() {
	v.send(nil, func(data rvReply) {
		if v.ref == nil {
			kids := []ui.Widget{}
			if len(data.Isolation) == 0 {
				kids = append(kids, formHelp("No saved isolations."))
			}
			for i := range data.Isolation {
				x := data.Isolation[i]
				kids = append(kids, ui.HBox(8, ui.SecondaryButton(x.Name+" · "+isoSummary(x.Access), "", func() {
					v.ref = &[2]string{x.Agent, x.Job}
					v.statusPage(&x, nil)
				})))
			}
			v.page("Isolated jobs", kids)
			return
		}
		for i := range data.Isolation {
			x := data.Isolation[i]
			if x.Agent == v.ref[0] && (x.Job == v.ref[1] || x.ReverseJob == v.ref[1] || x.Guided != nil && x.Guided.Protected != nil && x.Guided.Protected.Job == v.ref[1]) {
				v.statusPage(&x, nil)
				return
			}
		}
		if v.record != nil {
			v.page("Reopen the current job", nil)
			return
		}
		v.setup()
	})
}

// readAfterChange is isoReadAfterChange: after a failed change, read the
// recorded outcome only, never resend it.
func (v *isoWin) readAfterChange(rec *RvRecord, kids []ui.Widget) {
	v.stop()
	ticket := v.watch
	note := formHelp("Checking the saved status automatically…")
	controls := ui.HBox(8)
	v.page("Check client isolation", append(kids, note, controls))
	latest := rec
	attempt := 0
	delays := []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second}
	var read func()
	read = func() {
		if v.closed || v.watch != ticket || v.busy {
			return
		}
		controls.Children = nil
		go func() {
			ctx, c := context.WithTimeout(context.Background(), time.Minute)
			defer c()
			var out rvReply
			err := v.r.api.Get(ctx, "/api/repl/reverse", &out)
			v.r.onUI(func() {
				if v.closed || v.watch != ticket {
					return
				}
				var found *RvRecord
				if err == nil {
					found = isoMatchedStatus(latest, out.Isolation)
				}
				if found != nil {
					latest = found
				}
				var a *IsoAccess
				if found != nil {
					a = found.Access
				}
				retry := err != nil || a != nil && bool(a.Pending)
				switch {
				case a == nil && retry && attempt < len(delays):
					note.Text = "The saved status is temporarily unavailable."
				case a == nil:
					note.Text = "No matching status available. Check the paired service and the saved job."
				case bool(a.Pending):
					note.Text = "Unconfirmed · inspect both adapters in Hyper-V. Do not repeat the change."
				case a.Version == rec.Access.Version:
					note.Text = "No newer access record. Check both adapters and the current owner before continuing."
				default:
					note.Text = "Saved status · " + isoSummary(a) + ". Verify both adapters and the current owner before continuing."
				}
				if retry && attempt < len(delays) {
					note.Text += " Checking status again automatically."
					d := delays[attempt]
					attempt++
					v.timer = time.AfterFunc(d, func() { v.r.onUI(read) })
					v.r.relayout()
					return
				}
				if a != nil && !a.Pending && a.State != "removed" {
					controls.Children = append(controls.Children, ui.SecondaryButton("Check both adapters", "", func() {
						v.send(map[string]any{"action": "access-check", "id": rec.ID, "accessVersion": a.Version}, func(p rvReply) {
							var list []RvRecord
							if p.Record != nil {
								list = []RvRecord{*p.Record}
							}
							ok := isoMatchedStatus(found, list)
							if ok == nil || ok.Access.Pending || ok.Access.Version != a.Version || ok.Access.State != a.State || p.Checked == "" {
								note.Text = "The adapter check did not match the saved job. Keep clients isolated."
								v.r.relayout()
								return
							}
							v.statusPage(ok, &p)
						})
					}))
				} else if a != nil && a.Pending {
					f := found
					controls.Children = append(controls.Children, ui.SecondaryButton("Review recovery options", "", func() { v.statusPage(f, nil) }))
				}
				controls.Children = append(controls.Children, ui.SecondaryButton("Check saved status", "", func() { attempt = 0; read() }))
				v.r.relayout()
			})
		}()
	}
	read()
}

// setup is isoSetup.
func (v *isoWin) setup() {
	f := v.fields
	kids := []ui.Widget{formHelp("Run the console on the Hyper-V host. Use two VMs on the same switch, each with one adapter and one VHDX. Start the standby on paired receiver media.")}
	kids = append(kids, rcGrid(rcInput(f, "original", "Original VM name"), rcInput(f, "replacement", "Replacement VM name"), rcInput(f, "tcp", "TCP ports"), rcInput(f, "udp", "UDP ports"), rcInput(f, "testIP", "Test client IPv4 address")))
	kids = append(kids, formHelp("List every incoming application port, separated by commas. Leave an unused protocol blank. Other ports stay unchanged. Use one dedicated client with a fixed, unshared address."))
	effect := formHelp("")
	show := func() {
		effect.Hidden = !f.on("applications")
		effect.Text = ""
		if f.on("applications") {
			if v.guide == nil {
				effect.Text = "Review isolation can add MSSQLSERVER to this job’s stop list, even if a later check fails. SQL stops at cutover before the final copy. "
			}
			effect.Text += "After you allow the test client, the application reads known data, creates one test file and one SQL row, then reads both back. On a workgroup, verify network access as a standard user."
		}
		v.r.relayout()
	}
	kids = append(kids, spaceOver(8, 0, rcTick(f, "applications", "Run disposable share and SQL Server checks in the local Target Service after test admission", show)),
		formHelp("Lab only. Use this Hyper-V host as the dedicated test client, automatic startup, TCP 445 and 1433, and the SIMMRecovery fixtures."), effect,
		spaceOver(8, 0, rcTick(f, "restore", "Confirm Windows startup and restore fixed network addresses automatically", nil)),
		formHelp("Start the new owner only after the previous owner is off. Keep Hyper-V Data Exchange enabled. For DHCP or custom routes, clear this option and handle the network settings manually."),
		spaceOver(8, 0, rcTick(f, "background", "Continue final copy and startup checks in the local Target Service when this console closes", nil)),
		formHelp("Requires automatic startup and the same paired agent in the service. On the move and return, approve each restart, test access and ordinary access separately."))
	show()
	review := ui.PrimaryButton("Review isolation", func() {
		g := v.guide
		job, id, rev := v.ref[1], "", int64(0)
		if g != nil {
			job, id = g.ReverseJob, g.ID
			if g.Guided != nil {
				rev = g.Guided.Version
			}
		}
		access := map[string]any{"original": f.str("original"), "replacement": f.str("replacement"), "tcp": f.str("tcp"), "udp": f.str("udp"), "testIP": f.str("testIP"), "restore": f.on("restore")}
		if f.on("applications") {
			access["applications"] = true
		}
		if f.on("background") {
			access["background"] = true
		}
		if (f.on("background") || f.on("applications")) && !f.on("restore") {
			v.say("Enable automatic startup for Target Service checks.", true)
			return
		}
		v.plan = map[string]any{"agent": v.ref[0], "job": job, "id": id, "revision": rev, "access": access}
		body := map[string]any{"action": "access-preview"}
		for k, x := range v.plan {
			body[k] = x
		}
		v.send(body, func(p rvReply) {
			v.preview = map[string]any{"reviewed": p.Reviewed, "name": p.Name, "access": p.Access, "stopNote": p.StopNote, "warning": p.Warning}
			label := "Block the original"
			if p.Serving == "original" {
				label = "Block the replacement"
			}
			v.confirm("enable", label)
		})
	})
	v.page("Client isolation", kids, review)
}

// isoFold is a <summary> of this window, opened as a right-side drawer.
func isoFold(text string, open func()) ui.Widget {
	return ui.HBox(0, foldText(text, 14, true, "#172033", open), ui.Spacer())
}

func isoStartupKids(a *IsoAccess, now time.Time, r *Replicate) []ui.Widget {
	if a == nil || !a.Choice.Restore {
		return nil
	}
	var kids []ui.Widget
	b := a.Startup
	if a.Choice.Background {
		kids = append(kids, formHelp("The local Target Service checks the approved final copy and Windows startup while the console is closed. Reopen this job to review results and approve each next step."))
	}
	if b != nil {
		who := "Replacement"
		if b.Grant != nil && b.Grant.Original {
			who = "Original"
		}
		switch b.State {
		case "confirmed":
			kids = append(kids, rcHead(who+" · Windows startup confirmed"))
			t := "Existing addresses verified. No change needed."
			if b.Evidence != nil && b.Evidence.Result == "restored" {
				t = "Missing addresses restored and verified."
			}
			kids = append(kids, formHelp(t))
			if b.Evidence != nil && b.Evidence.Started != "" {
				kids = append(kids, discFacts([][2]string{{"Windows started", FmtWhen(b.Evidence.Started, now, true)}, {"Network verified", FmtWhen(b.At, now, true)}}))
			}
		case "manual":
			kids = append(kids, formHelp(b.Message))
		default:
			t := "Checking Windows startup…"
			if b.State == "attention" {
				t = "Startup needs attention"
			}
			kids = append(kids, rcHead(who+" · "+t))
			m := b.Message
			if m == "" {
				m = "Waiting for the verified final copy, the previous server to be off and the copied Windows system to start."
				if !a.Choice.Background {
					m += " Keep this console running."
				}
			}
			kids = append(kids, formHelp(m))
		}
	}
	n := a.Profile
	if n == nil {
		n = &IsoProfile{}
	}
	var ips, gws []string
	for _, x := range n.Addresses {
		s := x.IP + "/" + itoa(x.Prefix)
		if x.Skip {
			s += " (secondary)"
		}
		ips = append(ips, s)
	}
	for _, x := range n.Routes {
		gws = append(gws, x.Gateway)
	}
	or := func(s, d string) string {
		if s == "" {
			return d
		}
		return s
	}
	facts := [][2]string{{"Fixed addresses", or(strings.Join(ips, ", "), "Unavailable")}, {"Gateways", or(strings.Join(gws, ", "), "None")}, {"DNS servers", or(strings.Join(n.DNS, ", "), "None")}}
	note := "Only missing settings are restored, and only after the other VM shuts down. A different address, gateway or DNS setting stops the change."
	title := "Network settings to verify"
	if b != nil && b.State == "confirmed" {
		title = "Verified network settings"
	}
	if b == nil {
		// The page opens this fold when there is no startup yet.
		fold := newFoldHere(title, 14, true, "#172033", 3, r.relayout, spaceOver(5, 0, discFacts(facts)), formHelp(note))
		fold.set(true)
		kids = append(kids, fold.box)
	} else {
		kids = append(kids, isoFold(title, func() {
			d := ui.NewDrawer(title, ui.VBox(10, discFacts(facts), formHelp(note)))
			d.Width = 520
			d.Open(r.ctx)
		}))
	}
	return kids
}

func (v *isoWin) facts(a *IsoAccess) []ui.Widget {
	c := a.Choice
	none := func(s string) string {
		if s == "" {
			return "None"
		}
		return s
	}
	kids := []ui.Widget{discFacts([][2]string{{"Hyper-V host", a.Host}, {"Switch", a.Network}, {"Original", c.Original}, {"Replacement", c.Replacement}, {"TCP", none(c.TCP)}, {"UDP", none(c.UDP)}, {"Test client", c.TestIP}})}
	if c.Applications {
		kids = append(kids, formHelp("Admitting the test client authorizes the local Target Service to check LanmanServer and MSSQLSERVER, check file permissions and write synthetic values to SIMMRecovery$ and the SIMMRecovery database. Review the saved result before opening access."))
	}
	return append(kids, isoStartupKids(a, v.r.Now(), v.r)...)
}

var isoEventWords = map[string]string{"startup-waiting": "Waiting for Windows startup", "startup-requested": "Network restoration authorized", "startup-verifying": "Checking the paired agent", "startup-confirmed": "Windows and addresses verified", "startup-attention": "Startup needs attention", "startup-manual": "Manual startup verified", "manual-boot-review": "Manual review"}

// statusPage is isoStatus.
func (v *isoWin) statusPage(r *RvRecord, check *rvReply) {
	v.record, v.editing = r, false
	v.watchFor(r, 0, false)
	a, g := r.Access, r.Guided
	if a == nil {
		a = &IsoAccess{}
	}
	head := "Last confirmed · "
	if check != nil {
		head = "Checked now · "
	}
	if a.Pending {
		head = ""
	}
	kids := []ui.Widget{rcHead(head + isoSummary(a))}
	now := v.r.Now()
	if check != nil {
		kids = append(kids, formHelp("Original "+check.OriginalPower+" · Replacement "+check.ReplacementPower+" · "+FmtWhen(check.Checked, now, true)))
	}
	if a.Pending {
		kids = append(kids, rcProblem("Keep clients isolated independently. Verify both adapters in Hyper-V and reconcile the pending change before taking any further action."))
	}
	kids = append(kids, v.facts(a)...)
	testing := strings.HasPrefix(a.State, "test-")
	if a.Choice.Applications && testing {
		t := "Ordinary clients remain blocked. Checking the Target Service automatically."
		if x := r.Application; x != nil {
			t = map[string]string{"pass": "Pass · ", "review": "Review · ", "fail": "Fail · "}[x.Verdict]
			if x.At != "" && !strings.HasPrefix(x.At, "0001") {
				t += FmtWhen(x.At, now, true) + " · "
			}
			t += x.Message
		}
		kids = append(kids, formHelp(t))
	}
	bar := isoBar()
	kids = append(kids, bar)
	option := func(key, label string, primary bool) {
		var b *ui.Button
		if primary {
			b = ui.PrimaryButton(label, func() { v.confirm(key, label) })
		} else {
			b = ui.SecondaryButton(label, "", func() { v.confirm(key, label) })
		}
		bar.Children = append(bar.Children, b)
	}
	bar.Children = append(bar.Children, ui.SecondaryButton("Check both adapters", "", func() {
		v.send(map[string]any{"action": "access-check", "id": r.ID, "accessVersion": a.Version}, func(p rvReply) {
			if p.Record != nil {
				v.statusPage(p.Record, &p)
			}
		})
	}))
	if isoWaiting(a) || a.Choice.Applications && testing {
		bar.Children = append(bar.Children, ui.CheckNowButton(func() { v.watchFor(r, 0, true) }))
	}
	needBoot := a.Choice.Restore && (a.Startup == nil || a.Startup.State != "confirmed" && a.Startup.State != "manual")
	step := ""
	if g != nil {
		step = g.Step
	}
	switch {
	case r.RecoveryHold != "":
		kids = append(kids, rcProblem(r.RecoveryHold))
	case !bool(a.Pending) && a.State == "blocked" && needBoot:
		if g == nil {
			kids = append(kids, formHelp("After the final copy is verified, shut down the original and start the replacement from its copied disk. Startup checks never request another restart."))
		}
		if !a.Choice.Background && !a.Choice.Applications && a.Startup != nil && (g == nil || step == "starting") {
			option("manual", "Record a manual startup check", false)
		}
	case !bool(a.Pending) && a.State == "blocked" && (g == nil || step == "client"):
		t := "After the verified final copy, shut down the original and start the replacement. Only the dedicated client may test it."
		if g != nil {
			t = "Keep the replacement off. Test the original from the dedicated client, then verify the report in Protect in reverse."
		} else if a.Choice.Restore {
			t = "Keep the original off. Admit only the test client and check the application before opening access."
		}
		kids = append(kids, formHelp(t))
		option("test", "Allow test client", true)
	case !bool(a.Pending) && (a.State == "test-replacement" || a.State == "test-original" && g != nil && step == "protection"):
		if !a.Choice.Applications || r.Application != nil && r.Application.Passed {
			label := "Open replacement to clients"
			if g != nil {
				label = "Open original to clients"
			}
			option("open", label, true)
		}
	case !bool(a.Pending) && a.State == "original" && g == nil:
		kids = append(kids, formHelp("Use Cut over now on this job. The console blocks both servers before requesting the final copy."))
	case !bool(a.Pending) && a.State == "replacement" && g == nil:
		kids = append(kids, formHelp("Keep the original off. Use Protect in reverse on this job when you are ready to return."))
	}
	option("block", "Block both", false)
	events := a.Events
	kids = append(kids, isoFold("Access history", func() {
		var lines []ui.Widget
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
			label := isoStates[strings.TrimPrefix(e.State, "pending-")]
			if label == "" {
				label = e.State
			}
			if strings.HasPrefix(e.State, "pending-") {
				label = "Requested · " + label
			}
			if e.State == "forward-request" {
				label = "Cutover requested"
			}
			if w := isoEventWords[e.State]; w != "" {
				label = w
			}
			t := FmtWhen(e.At, now, true) + " · " + label
			if e.Reference != "" {
				t += " · " + e.Reference
			}
			lines = append(lines, formHelp(t))
		}
		if len(lines) == 0 {
			lines = append(lines, formHelp("No access changes yet."))
		}
		d := ui.NewDrawer("Access history", ui.VBox(6, lines...))
		d.Width = 560
		d.Open(v.r.ctx)
	}))
	if g == nil || r.State == "done" || r.State == "cancelled" {
		option("remove", "Remove isolation", false)
	}
	name := r.Name
	v.page("Client isolation · "+name, kids)
}

// watchFor is isoWatch: read this job again every 5 s while startup or
// application checks are waiting; never repeat a decision.
func (v *isoWin) watchFor(r *RvRecord, attempt int, now bool) {
	v.stop()
	if r.Access == nil {
		return
	}
	checks := r.Access.Choice.Applications && strings.HasPrefix(r.Access.State, "test-")
	if v.closed || v.busy || v.editing || !isoWaiting(r.Access) && !checks {
		return
	}
	ticket := v.watch
	read := func() {
		if v.closed || v.watch != ticket || v.busy || v.editing || v.record != r {
			return
		}
		go func() {
			ctx, c := context.WithTimeout(context.Background(), time.Minute)
			defer c()
			var out rvReply
			err := v.r.api.Get(ctx, "/api/repl/reverse", &out)
			v.r.onUI(func() {
				if v.closed || v.watch != ticket || v.record != r {
					return
				}
				var fresh *RvRecord
				if err == nil {
					fresh = isoMatchedStatus(r, out.Isolation)
				}
				if fresh == nil {
					again := err != nil && attempt < 3
					t := "The current job could not be confirmed. Check the paired service and both adapters."
					if again {
						t = "Could not read the latest status. Checking again automatically."
					}
					kids := []ui.Widget{rcProblem(t), formHelp("Keep clients isolated. Checking status never repeats a restart, network change or client approval.")}
					if err != nil {
						e := err.Error()
						kids = append(kids, isoFold("Details", func() {
							d := ui.NewDrawer("Details", rdyText(e, ui.ToneText))
							d.Open(v.r.ctx)
						}))
					}
					v.page("Check client isolation", kids, ui.CheckNowButton(func() { v.watchFor(r, 0, true) }))
					if again {
						v.watchFor(r, attempt+1, false)
					}
					return
				}
				same := func(a, b any) bool {
					x, _ := json.Marshal(a)
					y, _ := json.Marshal(b)
					return string(x) == string(y)
				}
				gv := func(x *RvRecord) int64 {
					if x.Guided == nil {
						return 0
					}
					return x.Guided.Version
				}
				if now || attempt > 0 || r.RecoveryHold != fresh.RecoveryHold || !same(r.Access.Startup, fresh.Access.Startup) || !same(r.Application, fresh.Application) ||
					r.Access.Version != fresh.Access.Version || r.Access.State != fresh.Access.State || r.Access.Pending != fresh.Access.Pending || gv(r) != gv(fresh) {
					v.changed = true
					v.statusPage(fresh, nil)
					return
				}
				v.watchFor(r, 0, false)
			})
		}()
	}
	if now {
		read()
		return
	}
	d := 5 * time.Second
	if attempt > 0 {
		d = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second}[attempt-1]
	}
	v.timer = time.AfterFunc(d, func() { v.r.onUI(read) })
}

var isoWarning = map[string]string{
	"enable": "The serving VM stays available. The console blocks the listed ports on the standby now and on both VMs at cutover. Use Cut over now for this job.",
	"block":  "This interrupts client access to both VMs, including the test client. Recovery may require shutting both down.",
	"test":   "Only the dedicated IPv4 client may reach the listed ports. The other server must be off.",
	"open":   "Ordinary clients will reach the verified server. The other server must stay off until it starts as a receiver.",
	"remove": "This removes the rules created for this job. Both VMs must be off. Control access independently before starting either VM.",
	"manual": "Use only after checking the startup disk and repairing the network independently. The console checks the paired agent, both adapters and whether the previous VM is off. Client traffic stays blocked.",
}

// confirm is isoConfirm: the warning, the facts, two tick boxes, the
// reference and the name tick box (rule 55), then the change.
func (v *isoWin) confirm(action, label string) {
	v.stop()
	v.editing = true
	r := v.record
	var g *RvGuided
	var name string
	var a *IsoAccess
	if r != nil {
		g, name, a = r.Guided, r.Name, r.Access
	} else {
		name, _ = v.preview["name"].(string)
		a, _ = v.preview["access"].(*IsoAccess)
	}
	if a == nil {
		a = &IsoAccess{}
	}
	f := rcFields{}
	kids := []ui.Widget{formHelp(isoWarning[action])}
	kids = append(kids, v.facts(a)...)
	if action == "enable" && r == nil {
		if s, _ := v.preview["stopNote"].(string); s != "" {
			kids = append(kids, formHelp(s))
		}
		if s, _ := v.preview["warning"].(string); s != "" {
			kids = append(kids, rcProblem(s))
		}
	}
	if action == "open" && g == nil && !a.Choice.Applications {
		kids = append(kids, formHelp("Use the test client to read a known value, then write a new value and read it back. Enter non-sensitive IDs only."),
			rcGrid(rcInput(f, "expected", "Expected ID"), rcInput(f, "read", "ID read"), rcInput(f, "write", "New ID written"), rcInput(f, "readBack", "New ID read back")))
	}
	sole := "I verified which server alone owns writes."
	switch action {
	case "block":
		sole = "I authorize interrupting both servers."
	case "remove":
		sole = "I verified both VMs are off."
	}
	services := "I checked both VMs, the listed ports and the test client."
	switch action {
	case "manual":
		services = "I verified Windows startup, the copied disk, the network settings and client isolation."
	case "open":
		services = "The application, endpoint and client test passed."
	}
	nameTick := rcNameTick(f, name, "I understand "+label+" acts on "+name+" now")
	kids = append(kids, spaceOver(8, 0, rcTick(f, "sole", sole, nil)), spaceOver(8, 0, rcTick(f, "services", services, nil)), rcGrid(rcInput(f, "reference", "Ticket or report reference"), nameTick))
	back := ui.SecondaryButton("Back", "", func() {
		if r != nil {
			v.statusPage(r, nil)
		} else {
			v.setup()
		}
	})
	apply := ui.PrimaryButton(label, func() {
		if !f.on("sole") || !f.on("services") || strings.TrimSpace(f.str("reference")) == "" || !strings.EqualFold(strings.TrimSpace(f.str("confirm")), name) {
			v.say(rcTickWhy("Check both confirmations, the reference and the job name.", "Tick every confirmation and fill in the reference."), true)
			return
		}
		body := map[string]any{"action": "access-" + action}
		if r != nil {
			rev := int64(0)
			if g != nil {
				rev = g.Version
			}
			body["id"], body["accessVersion"], body["revision"] = r.ID, a.Version, rev
		} else {
			for k, x := range v.plan {
				body[k] = x
			}
			body["reviewed"] = v.preview["reviewed"]
		}
		for k, x := range f {
			body[k] = x
		}
		v.r.askCfm(label+" for "+name+"?", []string{isoWarning[action]}, label, false, func() {
			v.changed = true
			v.send(body, func(data rvReply) {
				go v.r.load()
				if action == "remove" {
					v.page("Isolation removed", []ui.Widget{formHelp("Both VMs were off. Confirm independent access controls before starting either server.")})
					return
				}
				if data.Record != nil {
					v.statusPage(data.Record, nil)
					v.say("Adapter rules verified.", false)
				}
			})
		})
	})
	if action == "block" || action == "remove" {
	}
	v.page(label, kids, back, apply)
}
