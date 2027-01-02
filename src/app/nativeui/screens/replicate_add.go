package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	ui "serverinventory/src/app/nativeui"
)

// The page's Add a server drawer (#rpSetupFold, rpSetupOpen): a source
// server gets the agent (found on the network, installed over PowerShell
// remoting or SSH, or added by its key); a target server gets the Target
// service (started over PowerShell remoting, or paired when it already
// runs). Its two folds open as right-side drawers (rule 330).

// rpAdd is the open drawer.
type rpAdd struct {
	// The folds under the form: setup on the server itself, and an agent by key.
	setup, manual *foldHere
	keyAddr       *ui.TextField
	r             *Replicate
	d             *ui.Drawer
	close         func()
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
	log       *logPane
	serial    int
	// pushed are the results shown; foundSig is what the found table was
	// drawn from.
	pushed   []RpPushResult
	foundSig string
	pending  map[string]any
	trusted  map[string]any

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
	r.openAdd(role, "").focusFirst()
}

// focusFirst puts the cursor in the first field of the chosen role, as Add a
// server and its Source and Target buttons do.
func (a *rpAdd) focusFirst() {
	if a == nil || a.r.ctx == nil {
		return
	}
	if a.role == "target" {
		a.r.ctx.Focus(a.tHost)
		return
	}
	a.r.ctx.Focus(a.hosts)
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
	n := cardBox()
	if title != "" {
		h := inked(ui.Text(title, 13, ui.WeightBold, ui.ToneText), "#1b2942")
		h.Wrap = true
		kids = append([]ui.Widget{h}, kids...)
	}
	n.Children = []ui.Widget{ui.VBox(8, kids...)}
	return n
}

func cardBox() *NoteBox {
	return &NoteBox{Fill: ui.Hex("#ffffff"), Line: ui.Hex("#dbe3ed"), Pad: ui.Insets{Top: 10, Right: 10, Bottom: 10, Left: 10}}
}

// spacedCard is card with each block's own space over it (newMarginCol).
func spacedCard(title string, parts ...any) *NoteBox {
	n, h := cardBox(), inked(ui.Text(title, 13, ui.WeightBold, ui.ToneText), "#1b2942")
	h.Wrap = true
	n.Children = []ui.Widget{newMarginCol(append([]any{h}, parts...)...)}
	return n
}

// fieldOver is smallField with the space a .vm-field has over it, which
// goes away with the field.
func fieldOver(label string, w ui.Widget) ui.Widget {
	return fieldPad(ui.VBox(4, bodyText(label, 12, ui.WeightNormal, "#52647c"), capWide(520, w)))
}

func fieldPad(b *ui.Box) *ui.Box {
	b.Style.Padding.Top = 8
	return b
}

func (a *rpAdd) build() {
	r := a.r
	a.roles = ui.NewChoiceGrid(
		&ui.Choice{Title: "Source server", Desc: "Server you are moving (installs Source agent)"},
		&ui.Choice{Title: "Target server", Desc: "Server receiving copies (runs Target service)"})
	a.roles.Role = true
	a.roles.OnPick = func(i int) {
		a.setRole(map[int]string{0: "source", 1: "target"}[i])
		a.focusFirst()
	}

	// Find agents (rule 202).
	a.findHost = formInput("app01.example.com", 0)
	a.findHost.OnEnter = func() { a.findAgents(false) }
	a.findBtn = ui.SecondaryButton("Find agents", "", func() { a.findAgents(false) })
	fh := cardField("Look on one computer (for another subnet; leave empty to ask this network)", a.findHost)
	fh.Base().Grow = 1
	findRow := ui.HBox(8, fh, a.findBtn)
	findRow.Align = ui.AlignEnd
	a.findStatus = formHelp("")
	a.findRows = ui.VBox(4)
	find := ui.VBox(0, newMarginCol(inked(ui.Text("Agents already installed on this network", 13, ui.WeightBold, ui.ToneText), "#23334b"),
		12, fixedPx(8), findRow, 8, a.findStatus, fixedPx(8), a.findRows))
	find.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e8f0"), ui.TwinFill), BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Bottom: 8}}
	}

	// Install.
	a.platform = ui.NewSelect([]ui.Option{{Value: "windows", Text: "Windows (installed through PowerShell remoting)"}, {Value: "linux", Text: "Linux (installed over SSH)"}}, "windows", nil)
	a.platform.PageLook = true
	a.helpWin = formHelp("Installs over PowerShell remoting, signed in with Kerberos. Needs administrator rights on the server and WinRM (on by default). An agent that is already installed is paired with this console too." + map[bool]string{true: " Stricter security is on, so its other consoles are removed.", false: ""}[strictSecurity])
	a.helpWin.Base().Tooltip = "Runs on this computer and installs the agent on each server through PowerShell remoting (WinRM, signed in with Kerberos by the server's name). The signed program travels inside that session, its SHA-256 and signature are checked on the server, and it installs itself there as a service, exactly as a local install does. A server that already runs a current agent is paired as it is, without installing again; an older agent is upgraded in place. Nothing goes through the administrative share or the remote service manager. You need administrator rights on the server and WinRM turned on (it is by default on Windows Server 2012 and later)."
	a.helpLinux = formHelp("Installs over SSH as a systemd service, from simm-agent-linux-amd64 beside this program. Use root or an account that may use sudo.")
	a.helpLinux.Base().Tooltip = "Runs on this computer and installs the agent as a systemd service on each server over SSH, using simm-agent-linux-amd64 from the folder this program is in (download it from the same release). Use root or an account that may use sudo. The first time, the server's SSH key is shown so you can check and trust it. Logical volumes on LVM are copied from LVM snapshots; other mounted partitions are copied as they are. To install by hand, run sudo ./simm-agent-linux-amd64 --agent-install on the server and add it below."
	pick := ui.SecondaryButton("Pick servers…", "", func() { a.openPicker() })
	pickRow := ui.VBox(10.8, ui.HBox(0, pick, ui.Spacer()), formHelp("From Active Directory, Discovery, recorded hosts and agents on this network, with installed agents marked."))
	a.hosts = ui.NewTextArea("app01.example.com\nsql01.example.com", func(string) { a.sync() })
	a.hosts.Rows, a.hosts.FontSize = 3, 10.66
	a.user = formInput("EXAMPLE\\admin", 0)
	a.pass = formInput("", 0)
	a.pass.Password = true
	a.pass.OnEnter = func() { a.startPush(a.hosts.Value, false) }
	a.userLabel = bodyText("Account", 12, ui.WeightNormal, "#52647c")
	a.userF = fieldPad(ui.VBox(4, a.userLabel, a.user))
	passF := fieldOver("Password", a.pass)
	a.userF.Base().Grow, passF.Base().Grow = 1, 1
	a.sign = &installSignIn{key: "rpPush", user: a.user, pass: a.pass, userF: a.userF, passF: passF, platform: a.platform, relayout: r.relayout,
		admin: "Your account needs administrator rights on each server. Windows signs you in to it with Kerberos over WinRM."}
	a.sign.build()
	a.sign.readFrom(r.api, r.onUI)
	a.platform.OnChange = func(string) { a.syncPlatform() }
	a.port = formInput("", 0)
	a.port.SetValue("44390")
	a.sshPort = formInput("", 0)
	a.sshPort.SetValue("22")
	portF := fieldOver("Agent port", a.port)
	a.sshF = fieldOver("SSH port", a.sshPort)
	portF.Base().Grow, a.sshF.Base().Grow = 1, 1
	a.results = ui.VBox(6)
	a.log = lightLogPane("Log", r.api, func() *ui.Ctx { return r.ctx }, r.onUI)
	a.log.box.Hidden = true
	a.setup, a.manual = a.setupFold(), a.keyFold()
	install := spacedCard("Install the agent on the servers you are copying",
		4, withTip(formHelp("Only the source servers get the agent."), "The new machines run a receiver instead, which a job starts for you under Where the copy goes."),
		find,
		fixedPx(10), smallField("The servers run", a.platform), 4, a.helpWin, 4, a.helpLinux,
		fixedPx(8), pickRow,
		fixedPx(8), smallField("Servers (names or addresses, one per line or separated by commas)", a.hosts),
		fixedPx(8), a.sign.box,
		setGrid(2, a.userF, passF),
		setGrid(2, portF, a.sshF),
		fixedPx(8), a.results, fixedPx(8), a.log.box, 12, underLine(a.setup.box), 12, underLine(a.manual.box))
	a.srcPane = spaceOver(8, 0, install)

	// Target: start the service over PowerShell remoting.
	a.tHost = formInput("target01.example.com", 0)
	a.tFolder = formInput("D:\\Replicas", 0)
	a.tUser = formInput("EXAMPLE\\admin", 0)
	a.tPass = formInput("", 0)
	a.tPass.Password = true
	a.tPass.OnEnter = a.pushTarget
	th, tf := fieldOver("Server name or address", a.tHost), fieldOver("Storage folder (optional)", a.tFolder)
	th.Base().Grow, tf.Base().Grow = 1, 1
	tu, tp := fieldOver("Account", a.tUser), fieldOver("Password", a.tPass)
	tu.Base().Grow, tp.Base().Grow = 1, 1
	winOnly := ui.NewSelect([]ui.Option{{Value: "windows", Text: "Windows"}}, "windows", nil)
	a.tSign = &installSignIn{key: "rpPush", user: a.tUser, pass: a.tPass, userF: tu, passF: tp, platform: winOnly, relayout: r.relayout,
		admin: "Your account needs administrator rights on that server and PowerShell remoting (WinRM)."}
	a.tSign.build()
	a.tSign.readFrom(r.api, r.onUI)
	a.tPush = ui.PrimaryButton("Start target service", a.pushTarget)
	a.tStatus = formHelp("")
	a.tDetails = newFailDetails(func() *ui.Ctx { return a.r.ctx })
	startCard := spacedCard("Start target service on a Windows server",
		4, formHelp("Starts the Target service over PowerShell remoting (WinRM), opens port 44380, and pairs the target with this console automatically. Works on physical Windows servers, Scale HyperCore/Nutanix/Proxmox live VMs, or Hyper-V hosts."),
		setGrid(2, th, tf), fixedPx(8), a.tSign.box, setGrid(2, tu, tp), fixedPx(8), ui.HBox(0, a.tPush, ui.Spacer()), 8, a.tStatus, fixedPx(8), a.tDetails.w)

	// Target: pair one that already runs.
	a.tFields = NewRecvFields()
	a.tFields.Address.Placeholder, a.tFields.Code.Placeholder, a.tFields.Thumb.Placeholder = "192.0.2.50:44380", "20-character code", "64 hexadecimal characters"
	a.tFields.Changed = a.sync
	a.tFields.AcceptPaste(r.api, r.onUI)
	a.tFinder = NewReceiverFinder(r.api, r.onUI, r.relayout, a.tFields)
	ta, tc := fieldOver("Target address", a.tFields.Address), fieldOver("Pairing code", a.tFields.Code)
	ta.Base().Grow, tc.Base().Grow = 1, 1
	a.tAdminKey = formInput("", 0)
	a.tAdminKey.Password = true
	adminKey := smallField("Administration key (leave empty to only copy disks to it)", a.tAdminKey)
	adminKey.Base().Hidden = !strictSecurity
	a.tPair = ui.PrimaryButton("Pair target", a.pairTarget)
	a.tAddState = formHelp("")
	pairCard := spacedCard("Or pair a target that is already running",
		4, formHelp("If you already set up a Target service on another Windows server or receiver ISO, look it up on this network or paste its address, certificate thumbprint and pairing code."),
		a.tFinder.Bare().Widget(), setGrid(2, ta, tc), fixedPx(8), adminKey, fixedPx(8), smallField("Certificate thumbprint", a.tFields.Thumb), fixedPx(8), ui.HBox(0, a.tPair, ui.Spacer()), 8, a.tAddState)
	pair := &cardPair{}
	pair.Children = []ui.Widget{startCard, pairCard}
	a.tgtPane = ui.VBox(0, pair)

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
	body := ui.VBox(15, a.roles, a.srcPane, a.tgtPane)
	ui.Walk(body, func(w ui.Widget) bool {
		if l, ok := w.(*ui.Label); ok && l.LineHeight == 0 {
			l.LineHeight = 1.45
		}
		return true
	})
	a.d = ui.NewDrawer("Add a server", body)
	a.d.Fields = ui.RowFields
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
	if src && time.Since(a.r.findAt) > time.Minute && a.close != nil {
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
	if st != nil {
		a.log.box.Hidden = len(st.PushLog) == 0
		a.log.set(st.PushLog)
		if st.Serial != a.serial {
			a.renderResults(st.PushResults)
			if a.serial >= 0 && !pushing {
				a.status.Text = ""
			}
			a.serial = st.Serial
		}
		a.follow(pushing)
		if pushing && strings.TrimSpace(a.status.Text) == "" {
			a.status.Text, a.status.Tone = "Installing. Each server takes about a minute.", ui.ToneMuted
		}
	}
	r.relayout()
}

// listed says that a server of this name or address is in the list.
func (r *Replicate) listed(host string) bool {
	for _, g := range r.agents() {
		h, _ := rpHostPort(g.Address)
		if sameServer(g.Name, host) || sameServer(h, host) {
			return true
		}
	}
	return false
}

// markPushed keeps which servers of the last installs were in the list since.
// The list knows it, not the Add a server drawer: a server can be paired and
// removed while that is closed.
func (r *Replicate) markPushed() {
	if r.state == nil || r.state.Pushing {
		return
	}
	if r.pushSeen == nil || r.pushSeenOf != r.state.Serial {
		r.pushSeen, r.pushSeenOf = map[string]bool{}, r.state.Serial
	}
	for _, p := range r.state.PushResults {
		if p.OK && r.listed(p.Host) {
			r.pushSeen[p.Host] = true
		}
	}
}

// follow is rpFoundFollow and rpPushFollow: a server paired or removed since
// the search changes what the table says, and one uninstalled or removed since
// is no longer called installed and answering (rule 684).
func (a *rpAdd) follow(pushing bool) {
	if len(a.r.found) > 0 && a.foundKey() != a.foundSig {
		a.renderFound()
	}
	if pushing {
		return
	}
	left := make([]RpPushResult, 0, len(a.pushed))
	for _, p := range a.pushed {
		if p.OK && !a.r.listed(p.Host) && a.r.pushSeen[p.Host] {
			continue
		}
		left = append(left, p)
	}
	if len(left) != len(a.pushed) {
		a.renderResults(left)
	}
}

func (a *rpAdd) foundKey() string {
	var b strings.Builder
	for _, f := range a.r.found {
		fmt.Fprintf(&b, "%v|%s|%s|%s\n", f.Known, f.Name, f.Host, f.Thumbprint)
	}
	for _, g := range a.r.agents() {
		fmt.Fprintf(&b, "%s|%s|%s|%s\n", g.ID, g.Name, g.Address, g.Thumbprint)
	}
	return b.String()
}

// rpThumbKey is rpThumbKey: a thumbprint without its separators.
func rpThumbKey(t string) string {
	return strings.ToUpper(strings.Map(func(c rune) rune {
		if strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return c
		}
		return -1
	}, t))
}

// addedAgent is the found agent's own entry in this console: the one the
// application names, or the one with its certificate.
func (a *rpAdd) addedAgent(f NwFoundAgent) (RpAgentRow, bool) {
	if id, ok := f.Known.(string); ok && id != "" {
		if g, ok := a.r.agent(id); ok {
			return g, true
		}
		return RpAgentRow{}, false
	}
	for _, g := range a.r.agents() {
		if f.Thumbprint != "" && rpThumbKey(g.Thumbprint) == rpThumbKey(f.Thumbprint) {
			return g, true
		}
	}
	return RpAgentRow{}, false
}

// renderResults is the push results list (pushResultItem with
// rpPushFixes, and Trust this key for a Linux server's SSH key).
func (a *rpAdd) renderResults(res []RpPushResult) {
	a.pushed = res
	for _, p := range res {
		if !p.OK && !p.Waiting && p.HostKey != nil {
			a.pending[p.Host] = p.HostKey
		}
	}
	a.results.Children = pushResultRows(res, func(kind, host string) func() {
		switch kind {
		case "pushlocal":
			return func() { a.openSetupHere(host) }
		case "account":
			return func() {
				a.sign.current, a.sign.picked = false, true
				a.sign.apply()
				a.hosts.SetValue(host)
				a.sync()
			}
		}
		return nil
	}, func(p RpPushResult) { a.trust(p.Host) })
	a.results.Hidden = len(a.results.Children) == 0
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
func (a *rpAdd) startPush(hosts string, held bool) { a.startPushFor(hosts, held, "") }

// startPushFor is startPush for a row's Start agent, Pair again or Update
// agent (mode).
func (a *rpAdd) startPushFor(hosts string, held bool, mode string) {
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
	startOnly(body, mode)
	a.say("Starting…", false)
	var out pushAnswer
	r.postOut("/api/repl/push", body, &out, func(err error) {
		if err != nil {
			a.say(err.Error(), true)
			return
		}
		a.pass.SetValue("")
		if text := deferredText(out.Deferred); text != "" {
			a.say(text, false)
		} else {
			a.say("Installing. Each server takes about a minute.", false)
		}
		if r.state != nil && len(out.Deferred) < len(strings.FieldsFunc(hosts, func(c rune) bool { return unicode.IsSpace(c) || c == ',' || c == ';' })) {
			r.state.Pushing = true
		}
		a.sync()
	})
}

// findAgents is rpFindAgents: one read-only find request, to this network
// or to one typed computer.
func (a *rpAdd) findAgents(quiet bool) {
	r := a.r
	a.findBtn.Disabled = true
	if r.finding {
		return
	}
	host := strings.TrimSpace(a.findHost.Value)
	if !quiet {
		where := host
		if where == "" {
			where = "this network"
		}
		a.findStatus.Text, a.findStatus.Tone = "Asking "+where+"…", ui.ToneMuted
	}
	r.findAgents(host, quiet)
}

// foundDone shows what a search answered.
func (a *rpAdd) foundDone(host string, quiet bool, err error) {
	r := a.r
	a.findBtn.Disabled = false
	if err != nil {
		a.findStatus.Text, a.findStatus.Tone = "", ui.ToneMuted
		if !quiet {
			a.findStatus.Text, a.findStatus.Tone = err.Error(), ui.ToneBad
		}
		return
	}
	a.renderFound()
	switch n := len(r.found); {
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
	a.foundSig = a.foundKey()
	console := ""
	if a.r.state != nil {
		console = a.r.state.ConsoleVersion
	}
	var rows [][]any
	for _, f := range a.r.found {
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
		added, isAdded := a.addedAgent(f)
		if !isAdded {
			same, isSame = a.sameAgent(f)
		}
		state := "Not added"
		switch {
		case isAdded:
			state = "Added as " + agentName(added)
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
		case isAdded || isSame:
			btnText = "Pair again"
		}
		b := ui.SecondaryButton(btnText, "", func() { a.pairFound(f, older) })
		b.Tooltip = "Signs in to " + host + " with the account chosen below and pairs its agent. A current agent is not installed again."
		if older {
			b.Tooltip = "Signs in to " + host + " with the account chosen below and installs this console's version. Its port and jobs are kept."
		}
		cert := bodyText(short, 12, ui.WeightNormal, "#1b2942")
		cert.Mono, cert.Tooltip = true, thumb
		rows = append(rows, []any{host, os + f.Version, strconv.Itoa(f.Port), cert, state, b})
	}
	a.findRows.Children = nil
	if len(rows) > 0 {
		t := vmTable([]string{"Server", "Agent", "Port", "Certificate", "State", ""}, rows)
		t.HeadInk = "#475467"
		t.Cols.Key = "rpFindRows"
		a.findRows.Children = []ui.Widget{t}
	}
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

// OpenAgentSetup opens Add a server with the commands that set an agent up
// on host itself (rpOpenSetup).
func (r *Replicate) OpenAgentSetup(host string) {
	if a := r.openAdd("source", ""); a != nil {
		a.openSetupHere(host)
	}
}

// openSetupHere is rpOpenSetup's local setup: both folds open, with the
// server's name filled in.
func (a *rpAdd) openSetupHere(host string) {
	a.setup.set(true)
	a.manual.set(true)
	if host != "" {
		a.keyAddr.SetValue(host)
		a.keyAddr.OnChange(host)
	}
	a.d.Reveal(a.r.ctx, a.setup.link)
}

// underLine is .rp-manual: a fold under a thin line.
func underLine(w ui.Widget) *ui.Box {
	b := ui.VBox(0, w)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e8f0"), ui.TwinFill), BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 5.6}}
	}
	return b
}

// setupFold is "Or set up an agent on the server itself": the Windows and
// Linux commands with Copy.
func (a *rpAdd) setupFold() *foldHere {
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
		// .rp-setup-command: plain words that can be selected, no box.
		th := ui.Light
		if r.ctx != nil {
			th = r.ctx.Theme
		}
		c := &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, FzMin: 10.5, Fill: th.Panel, Line: th.Panel, Ink: th.Themed(hintInk, ui.TwinText)}
		c.SetValue(t)
		c.Rows = strings.Count(t, "\n") + 1
		return c
	}
	winCmd := `.\Server-Inventory-Configuration-Manager.exe --agent-install`
	linCmd := "chmod u+x ./simm-agent-linux-amd64\nsudo ./simm-agent-linux-amd64 --agent-install"
	wrap := formHelp
	inner := func(title string, kids ...ui.Widget) ui.Widget {
		return linedBox(9, ui.Insets{Top: 11, Right: 11, Bottom: 11, Left: 11}, newFoldHere(title, 13, true, "#23334b", 8, r.relayout, kids...).box)
	}
	win := inner("Windows source server",
		richHelp("Easiest: open this application on the source server and click this computer's role chip at the top of the window (or **Set up this computer…** below). Or open a terminal as administrator in the folder containing the signed application and run:"),
		code(winCmd), ui.HBox(0, ui.SecondaryButton("Copy Windows command", "", copyCmd(winCmd)), ui.Spacer()),
		wrap("Find agents then lists it, and Pair adds it. To pair by hand instead, keep the agent key and certificate thumbprint it prints and add it below; --agent-pair prints a new key for an agent already installed. Installation creates the service on that server only."))
	lin := inner("Linux source server",
		wrap("On the source server, use the Linux agent from this same release and run:"),
		code(linCmd), ui.HBox(0, ui.SecondaryButton("Copy Linux commands", "", copyCmd(linCmd)), ui.Spacer()),
		wrap("Keep the agent key and certificate thumbprint it prints. Add that server below. LVM volumes use snapshots; other mounted partitions need the job's explicit live-read choice."))
	cards := ui.VBox(7, win, lin)
	cards.Style.Padding = ui.Insets{Top: 10, Right: 10, Bottom: 10, Left: 10}
	return newFoldHere("Or set up an agent on the server itself", 12.5, true, "#23334b", 8, r.relayout, cards, status).bold()
}

// keyFold is "Or add an agent by its key": POST /api/repl/agent {action:
// add, address, thumbprint, key}.
func (a *rpAdd) keyFold() *foldHere {
	r := a.r
	addr := formInput("", 0)
	a.keyAddr = addr
	thumb := formInput("", 0)
	key := formInput("", 0)
	key.Password = true
	status := formHelp("")
	run := ui.SecondaryButton("Add agent", "", nil)
	sync := func(string) {
		run.Disabled = r.busy || strings.TrimSpace(addr.Value) == "" || strings.TrimSpace(thumb.Value) == "" || strings.TrimSpace(key.Value) == ""
		r.relayout()
	}
	addr.OnChange, thumb.OnChange, key.OnChange = sync, sync, sync
	fold := newFoldHere("Or add an agent by its key", 12.5, true, "#23334b", 8, r.relayout,
		smallField("Server (name or address, with :port if not 44390)", addr),
		smallField("Certificate thumbprint", thumb),
		smallField("Agent key", key), ui.HBox(0, run, ui.Spacer()), status).bold()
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
				a.setup.set(false)
				status.Text, status.Tone = "Added "+name+".", ui.ToneMuted
				sync("")
			})
			r.load()
		}()
	}
	sync("")
	return fold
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
		Found: a.r.found,
		OnFound: func(found []NwFoundAgent) {
			a.r.found = found
			a.renderFound()
		},
	})
}
