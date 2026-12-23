package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The page's Add a server drawer (#rpSetupFold, rpSetupOpen): a source
// server gets the agent (found on the network, installed over PowerShell
// remoting or SSH, or added by its key); a target server gets the Target
// service (started over PowerShell remoting, or paired when it already
// runs). Its two folds open as right-side drawers (rule 330).

// rpAdd is the open drawer.
type rpAdd struct {
	r     *Replicate
	d     *ui.Drawer
	close func()
	// onClosed runs once the drawer has closed.
	onClosed func()
	role     string

	roles   *ui.ChoiceGrid
	srcPane *ui.Box
	tgtPane *ui.Box

	// Source: Find agents.
	findHost   *ui.TextField
	findBtn    *ui.Button
	findStatus *ui.Label
	findRows   *ui.Box
	found      []NwFoundAgent
	finding    bool
	findAt     time.Time

	// Source: install.
	platform  *ui.Select
	helpWin   *ui.Label
	helpLinux *ui.Label
	hosts     *ui.TextArea
	user      *ui.TextField
	pass      *ui.TextField
	userF     ui.Widget
	userLabel *ui.Label
	port      *ui.TextField
	sshPort   *ui.TextField
	sshF      ui.Widget
	sign      *installSignIn
	results   *ui.Box
	log       *ui.TextArea
	serial    int
	pending   map[string]any
	trusted   map[string]any

	// Target: start the service, or pair one that runs.
	tHost     *ui.TextField
	tFolder   *ui.TextField
	tUser     *ui.TextField
	tPass     *ui.TextField
	tSign     *installSignIn
	tPush     *ui.Button
	tStatus   *ui.Label
	tDetails  *failDetails
	tFields   *RecvFields
	tAdminKey *ui.TextField
	tFinder   *ReceiverFinder
	tPair     *ui.Button
	tAddState *ui.Label

	// Foot.
	here   *ui.Button
	status *ui.Label
	stop   *ui.Button
	push   *ui.Button
}

const rpSubSource = "Find servers with the agent installed, or install the Source agent on Windows or Linux servers to replicate from them."
const rpSubTarget = "Start the Target service on a Windows server that will receive copies, or pair a target that is already running."

// addServer is the toolbar's Add a server: the Targets view opens it on
// Target server, the others on Source server.
func (r *Replicate) addServer() {
	role := "source"
	if r.view == "targets" {
		role = "target"
	}
	r.openAdd(role, "")
}

// openAdd is rpSetupOpen (and rpOpenSetup with a host to install on).
func (r *Replicate) openAdd(role, host string) *rpAdd {
	if r.ctx == nil {
		return nil
	}
	if r.add != nil && r.add.close != nil {
		r.add.setRole(role)
		if host != "" {
			r.add.hosts.SetValue(host)
		}
		return r.add
	}
	a := &rpAdd{r: r, pending: map[string]any{}, trusted: map[string]any{}, serial: -1}
	a.build()
	r.add = a
	a.setRole(role)
	if host != "" {
		a.hosts.SetValue(host)
	}
	a.close = a.d.Open(r.ctx)
	if a.role == "source" {
		a.findAgents(true)
	}
	a.sync()
	return a
}

func card(title string, kids ...ui.Widget) *NoteBox {
	n := &NoteBox{Fill: ui.Hex("#ffffff"), Line: ui.Hex("#dbe3ed"), Pad: ui.Insets{Top: 10, Right: 10, Bottom: 10, Left: 10}}
	if title != "" {
		h := ui.Text(title, 13, ui.WeightBold, ui.ToneText)
		h.Wrap = true
		kids = append([]ui.Widget{h}, kids...)
	}
	n.Children = []ui.Widget{ui.VBox(8, kids...)}
	return n
}

func (a *rpAdd) build() {
	r := a.r
	a.roles = ui.NewChoiceGrid(
		&ui.Choice{Title: "Source server", Desc: "Server you are moving (installs Source agent)"},
		&ui.Choice{Title: "Target server", Desc: "Server receiving copies (runs Target service)"})
	a.roles.OnPick = func(i int) {
		a.setRole(map[int]string{0: "source", 1: "target"}[i])
	}

	// Find agents (rule 202).
	a.findHost = formInput("app01.example.com", 0)
	a.findHost.OnEnter = func() { a.findAgents(false) }
	a.findBtn = ui.SecondaryButton("Find agents", "", func() { a.findAgents(false) })
	fh := formField("Look on one computer (for another subnet; leave empty to ask this network)", a.findHost)
	fh.Base().Grow = 1
	findRow := ui.HBox(8, fh, a.findBtn)
	findRow.Align = ui.AlignEnd
	a.findStatus = formHelp("")
	a.findRows = ui.VBox(4)
	find := ui.VBox(6, ui.Text("Agents already installed on this network", 12.5, ui.WeightSemibold, ui.ToneText), findRow, a.findStatus, a.findRows)

	// Install.
	a.platform = ui.NewSelect([]ui.Option{{Value: "windows", Text: "Windows (installed through PowerShell remoting)"}, {Value: "linux", Text: "Linux (installed over SSH)"}}, "windows", nil)
	a.platform.PageLook = true
	a.helpWin = formHelp("Installs over PowerShell remoting, signed in with Kerberos. Needs administrator rights on the server and WinRM (on by default). An agent that is already installed is paired with this console too." + map[bool]string{true: " Stricter security is on, so its other consoles are removed.", false: ""}[strictSecurity])
	a.helpWin.Base().Tooltip = "Runs on this computer and installs the agent on each server through PowerShell remoting (WinRM, signed in with Kerberos by the server's name). The signed program travels inside that session, its SHA-256 and signature are checked on the server, and it installs itself there as a service, exactly as a local install does. A server that already runs a current agent is paired as it is, without installing again; an older agent is upgraded in place. Nothing goes through the administrative share or the remote service manager. You need administrator rights on the server and WinRM turned on (it is by default on Windows Server 2012 and later)."
	a.helpLinux = formHelp("Installs over SSH as a systemd service, from simm-agent-linux-amd64 beside this program. Use root or an account that may use sudo.")
	a.helpLinux.Base().Tooltip = "Runs on this computer and installs the agent as a systemd service on each server over SSH, using simm-agent-linux-amd64 from the folder this program is in (download it from the same release). Use root or an account that may use sudo. The first time, the server's SSH key is shown so you can check and trust it. Logical volumes on LVM are copied from LVM snapshots; other mounted partitions are copied as they are. To install by hand, run sudo ./simm-agent-linux-amd64 --agent-install on the server and add it below."
	pick := ui.SecondaryButton("Pick servers…", "", func() { a.openPicker() })
	pickRow := ui.HBox(8, pick, formHelp("From Active Directory, Discovery, recorded hosts and agents on this network, with installed agents marked."))
	pickRow.Align = ui.AlignCenter
	a.hosts = ui.NewTextArea("app01.example.com\nsql01.example.com", func(string) { a.sync() })
	a.hosts.Rows = 3
	a.user = formInput("EXAMPLE\\admin", 0)
	a.pass = formInput("", 0)
	a.pass.Password = true
	a.pass.OnEnter = func() { a.startPush(a.hosts.Value, false) }
	a.userLabel = ui.Text("Account", 12, ui.WeightSemibold, ui.ToneText)
	a.userF = ui.VBox(4, a.userLabel, a.user)
	passF := formField("Password", a.pass)
	a.userF.Base().Grow, passF.Base().Grow = 1, 1
	a.sign = &installSignIn{user: a.user, pass: a.pass, userF: a.userF, passF: passF, platform: a.platform, relayout: r.relayout,
		admin: "Your account needs administrator rights on each server. Windows signs you in to it with Kerberos over WinRM."}
	a.sign.build()
	a.sign.readFrom(r.api, r.onUI)
	a.platform.OnChange = func(string) { a.syncPlatform() }
	a.port = formInput("", 0)
	a.port.SetValue("44390")
	a.sshPort = formInput("", 0)
	a.sshPort.SetValue("22")
	portF := formField("Agent port", a.port)
	a.sshF = formField("SSH port", a.sshPort)
	portF.Base().Grow, a.sshF.Base().Grow = 1, 1
	a.results = ui.VBox(6)
	a.log = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk}
	a.log.MinH, a.log.Rows = 120, 8
	a.log.Hidden = true
	manual := ui.HBox(16,
		ui.NewLinkButton("Or set up an agent on the server itself", func() { a.openSetupHere("") }),
		ui.NewLinkButton("Or add an agent by its key", func() { a.openAddByKey("") }))
	manual.Wrap = true
	install := card("Install the agent on the servers you are copying",
		withTip(formHelp("Only the source servers get the agent."), "The new machines run a receiver instead, which a job starts for you under Where the copy goes."),
		find,
		formField("The servers run", a.platform), a.helpWin, a.helpLinux,
		pickRow,
		formField("Servers (names or addresses, one per line or separated by commas)", a.hosts),
		a.sign.box,
		ui.HBox(12, a.userF, passF),
		ui.HBox(12, portF, a.sshF),
		a.results, a.log, manual)
	a.srcPane = ui.VBox(10, install)

	// Target: start the service over PowerShell remoting.
	a.tHost = formInput("target01.example.com", 0)
	a.tFolder = formInput("D:\\Replicas", 0)
	a.tUser = formInput("EXAMPLE\\admin", 0)
	a.tPass = formInput("", 0)
	a.tPass.Password = true
	a.tPass.OnEnter = a.pushTarget
	th, tf := formField("Server name or address", a.tHost), formField("Storage folder (optional)", a.tFolder)
	th.Base().Grow, tf.Base().Grow = 1, 1
	tu, tp := formField("Account", a.tUser), formField("Password", a.tPass)
	tu.Base().Grow, tp.Base().Grow = 1, 1
	winOnly := ui.NewSelect([]ui.Option{{Value: "windows", Text: "Windows"}}, "windows", nil)
	a.tSign = &installSignIn{user: a.tUser, pass: a.tPass, userF: tu, passF: tp, platform: winOnly, relayout: r.relayout,
		admin: "Your account needs administrator rights on that server and PowerShell remoting (WinRM)."}
	a.tSign.build()
	a.tSign.readFrom(r.api, r.onUI)
	a.tPush = ui.PrimaryButton("Start target service", a.pushTarget)
	a.tStatus = formHelp("")
	a.tDetails = newFailDetails(func() *ui.Ctx { return a.r.ctx })
	startCard := card("Start target service on a Windows server",
		formHelp("Starts the Target service over PowerShell remoting (WinRM), opens port 44380, and pairs the target with this console automatically. Works on physical Windows servers, Scale HyperCore/Nutanix/Proxmox live VMs, or Hyper-V hosts."),
		ui.HBox(12, th, tf), a.tSign.box, ui.HBox(12, tu, tp), ui.HBox(0, a.tPush, ui.Spacer()), a.tStatus, a.tDetails.w)

	// Target: pair one that already runs.
	a.tFields = NewRecvFields()
	a.tFields.Changed = a.sync
	a.tFields.AcceptPaste(r.api, r.onUI)
	a.tFinder = NewReceiverFinder(r.api, r.onUI, r.relayout, a.tFields)
	ta, tc := formField("Target address", a.tFields.Address), formField("Pairing code", a.tFields.Code)
	ta.Base().Grow, tc.Base().Grow = 1, 1
	a.tAdminKey = formInput("", 0)
	a.tAdminKey.Password = true
	adminKey := formField("Administration key (leave empty to only copy disks to it)", a.tAdminKey)
	adminKey.Base().Hidden = !strictSecurity
	a.tPair = ui.PrimaryButton("Pair target", a.pairTarget)
	a.tAddState = formHelp("")
	pairCard := card("Or pair a target that is already running",
		formHelp("If you already set up a Target service on another Windows server or receiver ISO, look it up on this network or paste its address, certificate thumbprint and pairing code."),
		a.tFinder.Widget(), ui.HBox(12, ta, tc), adminKey, formField("Certificate thumbprint", a.tFields.Thumb), ui.HBox(0, a.tPair, ui.Spacer()), a.tAddState)
	a.tgtPane = ui.VBox(10, startCard, pairCard)

	// Foot: Set up this computer… on the left, then the status, Stop
	// after this server and Install agents.
	a.here = ui.SecondaryButton("Set up this computer…", "", func() {
		if a.close != nil {
			a.close()
		}
		r.OpenHere()
	})
	a.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	a.status.Wrap, a.status.Shrink = true, true
	a.stop = ui.SecondaryButton("Stop after this server", "", func() {
		r.post("/api/repl/agent", map[string]any{"action": "stop-push"}, nil)
	})
	a.push = ui.PrimaryButton("Install agents", func() { a.startPush(a.hosts.Value, false) })
	body := ui.VBox(10, a.roles, a.srcPane, a.tgtPane)
	a.d = ui.NewDrawer("Add a server", body)
	a.d.Width = ui.DrawerWide
	a.d.Sub = rpSubSource
	a.d.SetButtons(a.stop, a.push)
	a.d.SetFootLead(a.here, a.status)
	a.d.OnClose = func() {
		a.pass.SetValue("")
		a.tPass.SetValue("")
		a.tAdminKey.SetValue("")
		a.close = nil
		if r.add == a {
			r.add = nil
		}
		if a.onClosed != nil {
			a.onClosed()
		}
	}
	a.syncPlatform()
}

func withTip(l *ui.Label, tip string) *ui.Label {
	l.Base().Tooltip = tip
	return l
}

// setRole is setRpAddRole.
func (a *rpAdd) setRole(role string) {
	if role != "target" {
		role = "source"
	}
	a.role = role
	a.roles.Selected = map[string]int{"source": 0, "target": 1}[role]
	src := role == "source"
	a.srcPane.Hidden, a.tgtPane.Hidden = !src, src
	a.push.Hidden = !src
	a.status.Hidden = !src
	if src {
		a.d.SetSub(rpSubSource)
	} else {
		a.d.SetSub(rpSubTarget)
		a.stop.Hidden = true
	}
	if src && time.Since(a.findAt) > time.Minute && a.close != nil {
		a.findAgents(true)
	}
	a.sync()
}

func (a *rpAdd) linux() bool { return a.platform.Value == "linux" }

// syncPlatform is syncRpPlatform.
func (a *rpAdd) syncPlatform() {
	l := a.linux()
	a.helpWin.Hidden, a.helpLinux.Hidden, a.sshF.Base().Hidden = l, !l, !l
	if l {
		a.user.Placeholder, a.userLabel.Text = "root", "Account (root or a sudo account)"
	} else {
		a.user.Placeholder, a.userLabel.Text = "EXAMPLE\\admin", "Account"
	}
	a.sign.apply()
	a.r.relayout()
}

// sync is syncRpButtons and renderRpPush: run on every state read.
func (a *rpAdd) sync() {
	if a == nil || a.d == nil {
		return
	}
	r := a.r
	st := r.state
	pushing := st != nil && st.Pushing
	a.push.Disabled = r.busy || pushing || strings.TrimSpace(a.hosts.Value) == ""
	for _, w := range []*ui.Node{a.hosts.Base(), a.user.Base(), a.pass.Base(), a.port.Base(), a.platform.Base(), a.sshPort.Base()} {
		w.Disabled = pushing
	}
	a.stop.Hidden = !pushing || a.role != "source"
	a.tPair.Disabled = !receiverReady(a.tFields.Values())
	if st != nil {
		a.log.Hidden = len(st.PushLog) == 0
		if !a.log.Hidden {
			v := strings.Join(st.PushLog, "\n")
			if v != a.log.Value {
				a.log.SetValue(v)
				a.log.CaretToEnd()
			}
		}
		if st.Serial != a.serial {
			a.renderResults(st.PushResults)
			if a.serial >= 0 && !pushing {
				a.status.Text = ""
			}
			a.serial = st.Serial
		}
		if pushing && strings.TrimSpace(a.status.Text) == "" {
			a.status.Text, a.status.Tone = "Installing. Each server takes about a minute.", ui.ToneMuted
		}
	}
	r.relayout()
}

// renderResults is the push results list (pushResultItem with
// rpPushFixes, and Trust this key for a Linux server's SSH key).
func (a *rpAdd) renderResults(res []RpPushResult) {
	var kids []ui.Widget
	for _, p := range res {
		p := p
		if p.OK {
			kids = append(kids, ui.Text(p.Host+": installed and answering.", 12, ui.WeightNormal, ui.ToneGood))
			continue
		}
		if p.Waiting {
			t := ui.Text(p.Host+": copying now. Its agent is updated in the next pause between two rounds.", 12, ui.WeightNormal, ui.ToneGood)
			t.Wrap = true
			kids = append(kids, t)
			continue
		}
		var row []ui.Widget
		if e := ErrorExplain(p.Error); e != nil {
			var run func()
			switch e.Fix {
			case "pushlocal":
				run = func() { a.openSetupHere(p.Host) }
			case "account":
				run = func() {
					a.sign.current, a.sign.picked = false, true
					a.sign.apply()
					a.hosts.SetValue(p.Host)
					a.sync()
				}
			}
			row = append(row, NewErrHelp(e, e.FixText, run))
			raw := ui.Text(p.Host+": "+p.Error, 11, ui.WeightNormal, ui.ToneMuted)
			raw.Wrap = true
			row = append(row, raw)
		} else {
			t := p.Host + ": " + p.Error
			if p.HostKey != nil {
				t += "."
			}
			l := ui.Text(t, 12, ui.WeightNormal, ui.ToneWarn)
			l.Wrap = true
			row = append(row, l)
		}
		if p.HostKey != nil {
			a.pending[p.Host] = p.HostKey
			text := "Trust this key and install"
			if p.Changed {
				text = "Trust the new key and install"
			}
			row = append(row, ui.HBox(0, ui.SecondaryButton(text, "", func() { a.trust(p.Host) }), ui.Spacer()))
		}
		kids = append(kids, ui.VBox(4, row...))
	}
	a.results.Children = kids
	a.results.Hidden = len(kids) == 0
}

// trust is the Trust button: the key is kept for this host and the install
// runs again (the password must be typed again).
func (a *rpAdd) trust(host string) {
	if _, ok := a.pending[host]; !ok {
		return
	}
	if a.pass.Value == "" {
		a.say("Type the password again, then choose Trust.", true)
		return
	}
	a.trusted[host] = a.pending[host]
	a.startPush(host, false)
}

func (a *rpAdd) say(text string, bad bool) {
	a.status.Text, a.status.Tone = text, ui.ToneMuted
	if bad {
		a.status.Tone = ui.ToneBad
	}
	a.r.relayout()
}

func allDigits(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	return strings.Trim(s, "0123456789") == ""
}

// startPush is rpStartPush: POST /api/repl/push.
func (a *rpAdd) startPush(hosts string, held bool) {
	r := a.r
	port := strings.TrimSpace(a.port.Value)
	if port == "" {
		port = "44390"
	}
	ssh := strings.TrimSpace(a.sshPort.Value)
	if ssh == "" {
		ssh = "22"
	}
	l := a.linux()
	user, pass := strings.TrimSpace(a.user.Value), a.pass.Value
	switch {
	case strings.TrimSpace(hosts) == "":
		return
	case !allDigits(port, 4, 5):
		a.say("Type the agent port as a number from 1024 to 65535.", true)
		return
	case l && (user == "" || pass == ""):
		a.say("Type the Linux account and its password.", true)
		return
	case l && !allDigits(ssh, 1, 5):
		a.say("Type the SSH port as a number.", true)
		return
	case !l && !held && !a.sign.isCurrent() && user != "" && pass == "":
		a.say("Type the account's password, or choose your current sign-in.", true)
		return
	}
	pn, _ := strconv.Atoi(port)
	body := map[string]any{"hosts": hosts, "user": user, "password": pass, "port": pn}
	if held {
		body["user"], body["password"], body["held"] = "", "", true
	}
	if l {
		sn, _ := strconv.Atoi(ssh)
		body["platform"], body["sshPort"], body["hostKeys"] = "linux", sn, a.trusted
	}
	a.say("Starting…", false)
	r.post("/api/repl/push", body, func(err error) {
		if err != nil {
			a.say(err.Error(), true)
			return
		}
		a.pass.SetValue("")
		a.say("Installing. Each server takes about a minute.", false)
		if r.state != nil {
			r.state.Pushing = true
		}
		a.sync()
	})
}

// findAgents is rpFindAgents: one read-only find request, to this network
// or to one typed computer.
func (a *rpAdd) findAgents(quiet bool) {
	if a.finding {
		return
	}
	r := a.r
	host := strings.TrimSpace(a.findHost.Value)
	a.finding, a.findAt = true, time.Now()
	a.findBtn.Disabled = true
	if !quiet {
		where := host
		if where == "" {
			where = "this network"
		}
		a.findStatus.Text, a.findStatus.Tone = "Asking "+where+"…", ui.ToneMuted
	}
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Agents []NwFoundAgent `json:"agents"`
		}
		err := api.Post(ctx, "/api/repl/findagents", map[string]any{"host": host}, &out)
		r.onUI(func() {
			a.finding, a.findBtn.Disabled = false, false
			if err != nil {
				a.findStatus.Text, a.findStatus.Tone = "", ui.ToneMuted
				if !quiet {
					a.findStatus.Text, a.findStatus.Tone = err.Error(), ui.ToneBad
				}
				r.relayout()
				return
			}
			a.found = out.Agents
			a.renderFound()
			switch n := len(a.found); {
			case n == 1:
				a.findStatus.Text = "1 agent answered."
			case n > 1:
				a.findStatus.Text = fmt.Sprintf("%d agents answered.", n)
			default:
				on := " on this network"
				if host != "" {
					on = " on " + host
				}
				a.findStatus.Text = "No agent answered" + on + ". Agents on another subnet answer when you type the computer's name."
			}
			a.findStatus.Tone = ui.ToneMuted
			r.relayout()
		})
	}()
}

// sameAgent is the found agent's entry in this console, when the same
// computer answers with another certificate.
func (a *rpAdd) sameAgent(f NwFoundAgent) (RpAgentRow, bool) {
	for _, g := range a.r.agents() {
		h, _ := rpHostPort(g.Address)
		if sameServer(g.Name, f.Name) || sameServer(g.Name, f.Host) || sameServer(h, f.Host) || sameServer(g.Live.Computer, f.Host) {
			return g, true
		}
	}
	return RpAgentRow{}, false
}

// renderFound is rpRenderFound: Server, Agent, Port, Certificate, State and
// Pair, Pair again or Update agent.
func (a *rpAdd) renderFound() {
	console := ""
	if a.r.state != nil {
		console = a.r.state.ConsoleVersion
	}
	cell := func(t string, w float64, mono bool) *ui.Label {
		l := ui.Text(t, 12, ui.WeightNormal, ui.ToneText)
		l.Mono, l.FixedW = mono, w
		return l
	}
	var rows []ui.Widget
	if len(a.found) > 0 {
		h := ui.HBox(8, cell("Server", 150, false), cell("Agent", 110, false), cell("Port", 50, false), cell("Certificate", 80, false), cell("State", 0, false))
		for _, w := range h.Children {
			w.(*ui.Label).Weight, w.(*ui.Label).Tone = ui.WeightSemibold, ui.ToneMuted
		}
		rows = append(rows, h)
	}
	for _, f := range a.found {
		f := f
		host := f.Host
		if host == "" {
			host = f.Name
		}
		os := "Windows "
		if f.OS == "linux" {
			os = "Linux "
		}
		thumb := f.Thumbprint
		short := thumb
		if len(short) > 8 {
			short = short[:8] + "…"
		}
		older := f.OS != "linux" && rpOlder(f.Version, console)
		same, isSame := RpAgentRow{}, false
		knownAs := ""
		if k, ok := f.Known.(string); ok && k != "" {
			knownAs = k
		} else {
			same, isSame = a.sameAgent(f)
		}
		state := "Not added"
		switch {
		case knownAs != "":
			state = "Added as " + knownAs
		case isSame:
			state = "Added as " + agentName(same) + ", certificate changed"
		}
		if older {
			state += ", out of date (this console is " + console + ")"
		}
		btnText := "Pair"
		switch {
		case older:
			btnText = "Update agent"
		case knownAs != "" || isSame:
			btnText = "Pair again"
		}
		b := ui.SecondaryButton(btnText, "", func() { a.pairFound(f, older) })
		b.Tooltip = "Signs in to " + host + " with the account chosen below and pairs its agent. A current agent is not installed again."
		if older {
			b.Tooltip = "Signs in to " + host + " with the account chosen below and installs this console's version. Its port and jobs are kept."
		}
		tc := cell(short, 80, true)
		tc.Base().Tooltip = thumb
		st := cell(state, 0, false)
		st.Wrap, st.Grow, st.Shrink = true, 1, true
		row := ui.HBox(8, cell(host, 150, false), cell(os+f.Version, 110, false), cell(strconv.Itoa(f.Port), 50, false), tc, st, b)
		row.Align = ui.AlignCenter
		rows = append(rows, row)
	}
	a.findRows.Children = rows
	a.findRows.Hidden = len(rows) == 0
}

// pairFound is the found row's button: an out-of-date agent this console
// already pairs updates over its paired connection; the rest run the
// ordinary install, which pairs a current agent without installing again.
func (a *rpAdd) pairFound(f NwFoundAgent, older bool) {
	host := f.Host
	if host == "" {
		return
	}
	if g, ok := a.sameAgent(f); ok && older && rpCanDirectUpdate(g) {
		a.r.repair(g, "update")
		return
	}
	os := "windows"
	if f.OS == "linux" {
		os = "linux"
	}
	if a.platform.Value != os {
		a.platform.Value = os
		a.syncPlatform()
	}
	if f.Port > 0 {
		a.port.SetValue(strconv.Itoa(f.Port))
	}
	a.hosts.SetValue(host)
	local := a.sign.st.LocalNote() != ""
	if os != "linux" && local {
		if g, ok := a.sameAgent(f); ok && a.r.heldFor(g) != "" {
			a.startPush(host, true)
			return
		}
	}
	// rpNeedsDomain: a local account of this computer can't reach it.
	if os != "linux" && local && (a.sign.isCurrent() || strings.TrimSpace(a.user.Value) == "" || a.pass.Value == "") {
		a.sign.current, a.sign.picked = false, true
		a.sign.apply()
		a.say("This computer is signed in with a local account. Type a domain administrator for "+host+", then press Install.", false)
		return
	}
	a.startPush(host, false)
}

// pushTarget is Start target service: POST /api/repl/receiverpush, then
// the targets read again.
func (a *rpAdd) pushTarget() {
	r := a.r
	comp, folder := strings.TrimSpace(a.tHost.Value), strings.TrimSpace(a.tFolder.Value)
	setT := func(t string, bad bool) {
		a.tStatus.Text, a.tStatus.Tone = t, ui.ToneMuted
		a.tDetails.set(nil)
		if bad {
			a.tStatus.Tone = ui.ToneBad
		}
		r.relayout()
	}
	if comp == "" {
		setT("Type the target server name or address.", true)
		return
	}
	body := map[string]any{"computer": comp, "folder": folder, "user": "", "password": ""}
	other := !a.tSign.isCurrent()
	r.tgtOther = &other
	if !a.tSign.isCurrent() {
		u, p := strings.TrimSpace(a.tUser.Value), a.tPass.Value
		if u == "" || p == "" {
			setT("Type the account and its password, or choose your current sign-in.", true)
			return
		}
		body["user"], body["password"] = u, p
	}
	a.tPush.Disabled = true
	a.tPush.Tooltip = "The target service is being started on " + comp + ". This takes a minute or two."
	setT("Starting the target service on "+comp+". Sending the program takes a minute or two…", false)
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Computer string `json:"computer"`
		}
		err := api.Post(ctx, "/api/repl/receiverpush", body, &out)
		body["password"] = ""
		if err == nil {
			_ = api.Post(ctx, "/api/repl/targets", map[string]any{"action": "refresh"}, nil)
		}
		r.onUI(func() {
			a.tPass.SetValue("")
			a.tPush.Disabled, a.tPush.Tooltip = false, ""
			if err != nil {
				setT(err.Error(), true)
				a.tDetails.set(err)
				return
			}
			name := out.Computer
			if name == "" {
				name = comp
			}
			setT("Target service is running on "+name+" and paired with this console.", false)
		})
		r.load()
	}()
}

// pairTarget is Pair target: POST /api/repl/targets {action: add}.
func (a *rpAdd) pairTarget() {
	r := a.r
	addr, thumb, code := a.tFields.Values()
	addr, thumb, code = strings.TrimSpace(addr), thumbHex(thumb), strings.TrimSpace(code)
	say := func(t string, bad bool) {
		a.tAddState.Text, a.tAddState.Tone = t, ui.ToneMuted
		if bad {
			a.tAddState.Tone = ui.ToneBad
		}
		r.relayout()
	}
	if addr == "" || thumb == "" || code == "" {
		say("Enter the target address, certificate thumbprint and pairing code.", true)
		return
	}
	say("Connecting to "+addr+"…", false)
	key := strings.TrimSpace(a.tAdminKey.Value)
	a.tAdminKey.SetValue("")
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/repl/targets", map[string]any{"action": "add", "address": addr, "thumbprint": thumb, "code": code, "targetKey": key}, nil)
		r.onUI(func() {
			if err != nil {
				say(err.Error(), true)
				return
			}
			a.tFields.Code.SetValue("")
			a.tFields.Address.SetValue("")
			a.tFields.Thumb.SetValue("")
			say("Paired target server added.", false)
		})
		r.load()
	}()
}

// openSetupHere is the "Or set up an agent on the server itself" fold as a
// right-side drawer: the Windows and Linux commands with Copy.
func (a *rpAdd) openSetupHere(host string) {
	r := a.r
	status := formHelp("")
	copyCmd := func(text string) func() {
		return func() {
			ok := r.ctx != nil && r.ctx.Host != nil && r.ctx.Host.SetClipboardText(text)
			status.Text, status.Tone = "Copied. Run this on the source server.", ui.ToneMuted
			if !ok {
				status.Text, status.Tone = "Select the command text and copy it.", ui.ToneBad
			}
			r.relayout()
		}
	}
	code := func(t string) *ui.TextArea {
		c := &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk}
		c.SetValue(t)
		c.Rows = strings.Count(t, "\n") + 1
		return c
	}
	winCmd := `.\Server-Inventory-Configuration-Manager.exe --agent-install`
	linCmd := "chmod u+x ./simm-agent-linux-amd64\nsudo ./simm-agent-linux-amd64 --agent-install"
	wrap := func(t string) *ui.Label { l := formHelp(t); l.Tone = ui.ToneText; return l }
	win := card("Windows source server",
		wrap("Easiest: open this application on the source server and click this computer's role chip at the top of the window (or Set up this computer… below). Or open a terminal as administrator in the folder containing the signed application and run:"),
		code(winCmd), ui.HBox(0, ui.SecondaryButton("Copy Windows command", "", copyCmd(winCmd)), ui.Spacer()),
		wrap("Find agents then lists it, and Pair adds it. To pair by hand instead, keep the agent key and certificate thumbprint it prints and add it by its key; --agent-pair prints a new key for an agent already installed. Installation creates the service on that server only."))
	lin := card("Linux source server",
		wrap("On the source server, use the Linux agent from this same release and run:"),
		code(linCmd), ui.HBox(0, ui.SecondaryButton("Copy Linux commands", "", copyCmd(linCmd)), ui.Spacer()),
		wrap("Keep the agent key and certificate thumbprint it prints. Add that server by its key. LVM volumes use snapshots; other mounted partitions need the job's explicit live-read choice."))
	byKey := ui.SecondaryButton("Add an agent by its key…", "", func() { a.openAddByKey(host) })
	d := ui.NewDrawer("Set up an agent on the server itself", ui.VBox(10, win, lin, status), byKey)
	d.Kind = ui.DrawerFold
	d.Open(r.ctx)
}

// openAddByKey is the "Or add an agent by its key" fold as a right-side
// drawer: POST /api/repl/agent {action: add, address, thumbprint, key}.
func (a *rpAdd) openAddByKey(host string) {
	r := a.r
	addr := formInput("", 0)
	addr.SetValue(host)
	thumb := formInput("", 0)
	key := formInput("", 0)
	key.Password = true
	status := formHelp("")
	run := ui.PrimaryButton("Add agent", nil)
	sync := func(string) {
		run.Disabled = r.busy || strings.TrimSpace(addr.Value) == "" || strings.TrimSpace(thumb.Value) == "" || strings.TrimSpace(key.Value) == ""
		r.relayout()
	}
	addr.OnChange, thumb.OnChange, key.OnChange = sync, sync, sync
	d := ui.NewDrawer("Add an agent by its key", ui.VBox(10,
		formField("Server (name or address, with :port if not 44390)", addr),
		formField("Certificate thumbprint", thumb),
		formField("Agent key", key), status), run)
	d.Kind = ui.DrawerFold
	closeFn := d.Open(r.ctx)
	d.OnClose = func() { key.SetValue("") }
	run.OnClick = func() {
		body := map[string]any{"action": "add", "address": strings.TrimSpace(addr.Value), "thumbprint": thumbHex(thumb.Value), "key": strings.TrimSpace(key.Value)}
		run.Disabled = true
		api := r.api
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			var out struct {
				Name string `json:"name"`
			}
			err := api.Post(ctx, "/api/repl/agent", body, &out)
			r.onUI(func() {
				run.Disabled = false
				if err != nil {
					status.Text, status.Tone = err.Error(), ui.ToneBad
					r.relayout()
					return
				}
				key.SetValue("")
				name := out.Name
				if name == "" {
					name = "the agent"
				}
				closeFn()
				a.say("Added "+name+".", false)
			})
			r.load()
		}()
	}
	sync("")
}

// openPicker is rpOpenPicker for #rpPickServers: the shared server picker,
// adding the ticked names after the ones typed in Servers.
func (a *rpAdd) openPicker() {
	r := a.r
	if r.ctx == nil {
		return
	}
	OpenServerPicker(r.ctx, r.api, r.onUI, r.relayout, ServerPickMode{
		Title:    "Pick servers to replicate",
		From:     "ad",
		Platform: func() string { return a.platform.Value },
		InList:   func(name string) string { return rpPickInList(r.agents(), a.hosts.Value, name) },
		Add: func(names []string) {
			a.hosts.SetValue(rpPickAppend(a.hosts.Value, names))
			a.sync()
			r.relayout()
		},
		Found: a.found,
		OnFound: func(found []NwFoundAgent) {
			a.found = found
			a.renderFound()
		},
	})
}
