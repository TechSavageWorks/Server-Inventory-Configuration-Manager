package screens

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Sign in where you are (siOpen, rule 204): a fix that needs a vCenter,
// ESXi or Hyper-V sign-in, or a fresh read of one, opens this window over
// the screen it was pressed on, filled in, and closes itself once the read
// finished; it never sends the person to Discovery. It is the source
// picker's own sign-in (srcConnectPanel), reading GET /api/state and
// posting /api/vmware/connect or /api/vmware/hyperv as the page does.

// VMConn is one open Discovery connection (vmConnectionState).
type VMConn struct {
	Server     string `json:"server"`
	Kind       string `json:"kind"`
	ServerType string `json:"serverType"`
	Account    string `json:"account"`
	SignedIn   bool   `json:"signedIn"`
	Active     bool   `json:"active"`
	VMs        int    `json:"vms"`
	Hosts      int    `json:"hosts"`
	ReadAt     string `json:"collectedAt"`
}

// VMwareNow is the part of vmwareStateResponse the sign-in reads.
type VMwareNow struct {
	Running         bool     `json:"running"`
	Action          string   `json:"action"`
	InventorySerial int64    `json:"inventorySerial"`
	Status          string   `json:"status"`
	Message         string   `json:"message"`
	Server          string   `json:"server"`
	LastServer      string   `json:"lastServer"`
	LastUser        string   `json:"lastUser"`
	Connections     []VMConn `json:"connections"`
	Certificate     *struct {
		Thumbprint string `json:"thumbprint"`
	} `json:"certificate"`
	PlanCopy any `json:"planCopy"`
	Remember struct {
		Enabled bool `json:"enabled"`
		Entries []struct {
			Server string `json:"server"`
			User   string `json:"user"`
			Kind   string `json:"kind"`
		} `json:"entries"`
	} `json:"remember"`
}

// SignInState is the part of GET /api/state the sign-in reads.
type SignInState struct {
	ComputerName    string    `json:"computerName"`
	SignedInAccount string    `json:"signedInAccount"`
	VMware          VMwareNow `json:"vmware"`
}

var hostScheme, hostPath, hostPort, hostIP = regexp.MustCompile(`^[a-z]+://`), regexp.MustCompile(`[/?#].*$`), regexp.MustCompile(`:\d+$`), regexp.MustCompile(`^[\d.]+$`)

// HostKey is vmHostKey: a server name without scheme, path, port or
// domain, so vc01 and vc01.example.com match.
func HostKey(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = hostPort.ReplaceAllString(hostPath.ReplaceAllString(hostScheme.ReplaceAllString(n, ""), ""), "")
	if hostIP.MatchString(n) {
		return n
	}
	return strings.Split(n, ".")[0]
}

// ConnFor is siKindOf's connection for server.
func (s SignInState) ConnFor(server string) *VMConn {
	for i, c := range s.VMware.Connections {
		if c.Server != "" && HostKey(c.Server) == HostKey(server) {
			return &s.VMware.Connections[i]
		}
	}
	return nil
}

// RememberedFor is vmRememberedFor.
func (s SignInState) RememberedFor(server, user string) bool {
	r := s.VMware.Remember
	if !r.Enabled || server == "" || user == "" {
		return false
	}
	for _, e := range r.Entries {
		if e.Kind == "" && strings.EqualFold(e.Server, server) && strings.EqualFold(e.User, user) {
			return true
		}
	}
	return false
}

// SignInLabel is signInLabel.
func (s SignInState) SignInLabel() string {
	if s.SignedInAccount != "" {
		return "My current sign-in (" + s.SignedInAccount + ")"
	}
	return "My current sign-in"
}

// LocalNote is signInLocalNote: a local account of this computer cannot
// sign in to another computer.
func (s SignInState) LocalNote() string {
	acct := s.SignedInAccount
	i := strings.Index(acct, `\`)
	if i <= 0 {
		return ""
	}
	here := strings.Split(strings.ToUpper(s.ComputerName), ".")[0]
	if here == "" || strings.ToUpper(acct[:i]) != here {
		return ""
	}
	return "You are signed in with a local account of this computer (" + acct + "), which other computers accept only when they have the same account with the same password. Else choose A different account."
}

// kvmPlatforms is srcKvmPlatforms.
var kvmPlatforms = map[string]string{"Proxmox VE": "proxmox", "KVM host": "kvm", "Nutanix AHV": "nutanix", "Scale HyperCore": "hypercore"}

// radioOpt is one choice of a radiogroup (.migrate-account label): a round
// mark and its text; the whole line picks.
type radioOpt struct {
	ui.Node
	// Body gives it the window's own text size and color.
	Body         bool
	Text         string
	On, Disabled bool
	OnPick       func()
	// Ink gives it the window's text color at its own size.
	Ink bool
	// Wrap breaks a long text over lines in the width given (the job
	// editor's "Another server: …" choice).
	Wrap bool
	// Quiet is the muted text of a .vm-check.
	Quiet bool
	// Dim fades the words of a choice that can't be picked here
	// (label.disabled); otherwise only the button turns gray.
	Dim bool
	// Bright keeps the words of a Quiet choice as they are while it can't be
	// picked (a radio disabled without label.disabled).
	Bright bool
	// Then is the box that gets the cursor once this choice is picked (the
	// page's o.focus: User name after "A different account").
	Then func() ui.Widget
}

// pick chooses it.
func (r *radioOpt) pick(x *ui.Ctx) {
	was := r.On
	r.OnPick()
	if r.Then == nil || was {
		return
	}
	if w := r.Then(); w != nil && !w.Base().Hidden {
		x.Focus(w)
	}
}

// tickInk is a tick box label's color where the page doesn't use the text
// color of the window around it.
func tickInk(hex string) func(*ui.Ctx) ui.Color {
	c := ui.Hex(hex)
	return func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
}

// lead is the button and the space after it.
func (r *radioOpt) lead(x *ui.Ctx) float64 { return 15 + 6*x.Sp() }

// least is the least height: a .vm-check's button stands in a 2 px margin.
func (r *radioOpt) least() float64 {
	if r.Quiet {
		return 20
	}
	return 15
}

func (r *radioOpt) lines(x *ui.Ctx, w float64) []string {
	if !r.Wrap || w <= r.lead(x) {
		return []string{r.Text}
	}
	return ui.WrapText(x, r.font(x), r.Text, w-r.lead(x))
}

func (r *radioOpt) font(x *ui.Ctx) ui.Font {
	size := 13.0
	if r.Body {
		size = 14
	}
	return x.Theme.SansFont(x.FzSize(size, 10.5), ui.WeightNormal)
}
func (r *radioOpt) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	f := r.font(x)
	if r.Wrap && avail.W > 0 {
		ls := r.lines(x, avail.W)
		w := 0.0
		for _, l := range ls {
			w = math.Max(w, x.Measure(f, l).W)
		}
		return ui.Size{W: r.lead(x) + math.Ceil(w), H: math.Max(r.least(), math.Ceil(ui.LineHeight(f)*float64(len(ls))))}
	}
	return ui.Size{W: r.lead(x) + math.Ceil(x.Measure(f, r.Text).W), H: math.Max(r.least(), math.Ceil(ui.LineHeight(f)))}
}
func (r *radioOpt) Layout(_ *ui.Ctx, b ui.Rect) { r.Bounds = b }
func (r *radioOpt) Paint(x *ui.Ctx, c ui.Canvas) {
	t, b, f := x.Theme, r.Bounds, r.font(x)
	cy := b.Y + b.H/2
	ls := r.lines(x, b.W)
	if len(ls) > 1 {
		cy = b.Y + ui.LineHeight(f)/2
	}
	dot := ui.Rect{X: b.X, Y: cy - 7.5, W: 15, H: 15}
	ui.PaintRadio(x, c, dot, r.On, r.Disabled)
	ink := t.Themed(ui.Hex("#334156"), ui.TwinText)
	if r.Body || r.Ink {
		ink = t.Themed(ui.Hex("#1b2333"), ui.TwinText)
	}
	if r.Quiet {
		ink = t.Themed(ui.Hex("#52647c"), ui.TwinText)
	}
	if r.Disabled && (r.Dim || r.Quiet) && !r.Bright {
		ink = ink.WithAlpha(0.55)
	}
	for i, l := range ls {
		c.Text(f, ink, b.X+r.lead(x), cy-ui.LineHeight(f)/2+float64(i)*ui.LineHeight(f), l)
	}
}
func (r *radioOpt) Event(x *ui.Ctx, e *ui.Event) bool {
	if r.Disabled {
		return false
	}
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if r.Bounds.Contains(e.Pos) && r.OnPick != nil {
			r.pick(x)
		}
		return true
	case ui.KeyDown:
		if (e.Key == ui.KeySpace || e.Key == ui.KeyEnter) && r.OnPick != nil {
			r.pick(x)
			return true
		}
	}
	return false
}

// SignInWindow is #siDialog.
type SignInWindow struct {
	j *Jobs
	// in is the source picker that shows this sign-in in itself instead of
	// a window (srcConnectPanel in srcDraw).
	in      *SourcePicker
	server  string
	kind    string
	again   bool
	started bool
	closed  bool
	st      SignInState
	read    bool

	// What the person typed (srcState), kept across redraws.
	host, user, pass string
	hvUser           string
	hvUserBox        *ui.TextField
	current          bool
	picked           bool
	allNodes         bool
	remember         bool
	msg              string
	msgErr           bool

	dlg    *ui.Dialog
	lead   *ui.Label
	status *ui.Label
	body   *ui.Box
	stop   chan struct{}
	// form is the sign-in form, built again only when its shape changes so
	// a field keeps its focus and text while the state is read.
	form    ui.Widget
	formSig string
	// Done runs after the read finished and the window closed.
	Done func()
	// chooseKind shows the choice of VMware or Hyper-V first (the source
	// picker's Connect to another host or vCenter); kindHint is the kind of
	// a recorded host chosen in the picker.
	chooseKind bool
	kindHint   string
}

// openSignIn is siOpen.
func (j *Jobs) openSignIn(server string, again bool) *SignInWindow {
	return j.openSignInWith(server, "", again, false, nil)
}

// openSignInWith is siOpen with the source picker's choices: kind names the
// kind of a recorded host, choose asks VMware or Hyper-V first, and done
// runs once the read finished.
func (j *Jobs) openSignInWith(server, kind string, again, choose bool, done func()) *SignInWindow {
	if j.ctx == nil {
		return nil
	}
	w := &SignInWindow{j: j, server: strings.TrimSpace(server), kind: "vsphere", again: again, current: true, remember: true, chooseKind: choose, kindHint: kind, Done: done}
	if kind == "hyperv" {
		w.kind = "hyperv"
	}
	title := "Sign in to " + server
	if server == "" {
		title = "Sign in to vCenter or a Hyper-V host"
	}
	lead := "The sign-in has ended. Sign in again here; the work carries on by itself once it is read."
	if choose {
		title, lead = "Connect to another host or vCenter", "Choose where the VMs are and sign in. Reading changes nothing on the server."
	} else if kind != "" && server != "" {
		lead = "No saved read on this computer. Sign in to read it."
	}
	if again {
		name := server
		if name == "" {
			name = "the server"
		}
		title = "Read " + name + " again"
		lead = "Reads it again so the plan has its VMs as they are now. Nothing changes on the server."
	}
	w.lead = formHelp(lead)
	w.status = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	w.status.Wrap = true
	w.body = ui.VBox(10)
	w.dlg = actDialog(j.ctx, title, ui.VBox(10, w.lead, w.body, w.status))
	w.dlg.Width = 640
	w.stop = make(chan struct{})
	w.dlg.OnClose = func() {
		if !w.closed {
			w.closed = true
			close(w.stop)
		}
	}
	w.dlg.Show(j.ctx)
	j.signInWin = w
	w.draw()
	w.poll(true)
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				w.poll(false)
			}
		}
	}()
	return w
}

// poll reads GET /api/state; the first read fills the form and, for Read
// again with a sign-in this computer still holds, reads again at once.
func (w *SignInWindow) poll(first bool) {
	api := w.j.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
		defer c()
		var st SignInState
		err := api.Get(ctx, "/api/state", &st)
		w.j.onUI(func() {
			if w.closed || err != nil {
				return
			}
			w.st, w.read = st, true
			if first {
				w.fill()
				if c := st.ConnFor(w.server); w.again && c != nil && w.server != "" {
					w.started = true
					w.readAgain(*c)
				}
			}
			w.draw()
			w.j.relayout()
		})
	}()
}

// fill is siOpen's srcState: the kind and the account from the connection.
func (w *SignInWindow) fill() {
	v := w.st.VMware
	if w.chooseKind {
		if v.LastServer != "" && w.st.ConnFor(v.LastServer) == nil {
			w.host, w.user = v.LastServer, v.LastUser
		}
		if w.st.LocalNote() != "" {
			w.current = false
		}
		return
	}
	if w.server == "" {
		for _, c := range v.Connections {
			if c.Active {
				w.server = c.Server
			}
		}
		if w.server == "" {
			w.server = v.Server
		}
		if w.server == "" {
			w.server = v.LastServer
		}
	}
	if w.kindHint != "" {
		w.kind = "vsphere"
		if w.kindHint == "hyperv" {
			w.kind = "hyperv"
		}
	}
	if c := w.st.ConnFor(w.server); c != nil {
		if c.Kind == "hyperv" {
			w.kind = "hyperv"
		} else if c.Account != "" {
			w.user = c.Account
		}
	}
	if w.kind == "hyperv" {
		w.host = w.server
	} else {
		w.host = w.server
		if w.user == "" && w.host == "" && v.LastServer != "" && w.st.ConnFor(v.LastServer) == nil {
			w.host, w.user = v.LastServer, v.LastUser
		}
	}
	if w.st.LocalNote() != "" {
		w.current = false
	}
}

func (w *SignInWindow) say(text string, bad bool) {
	if w.in != nil {
		w.in.say(text, bad)
		return
	}
	w.msg, w.msgErr = text, bad
	w.redraw()
}

// post sends a read and marks the window as waiting for it.
func (w *SignInWindow) post(path string, body map[string]any, after func()) {
	w.started = true
	if w.in != nil {
		w.in.send(path, body, after)
		return
	}
	api := w.j.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		err := api.Post(ctx, path, body, nil)
		w.j.onUI(func() {
			if after != nil {
				after()
			}
			if err != nil {
				w.say(err.Error(), true)
				return
			}
			w.msg, w.msgErr = "", false
			w.st.VMware.Running, w.st.VMware.Action, w.st.VMware.Status = true, map[string]string{"/api/vmware/hyperv": "hyperv", "/api/vmware/kvmsource": "kvmread"}[path], "connecting"
			if w.st.VMware.Action == "" {
				w.st.VMware.Action = "connect"
			}
			w.st.VMware.Message = "Reading " + w.server + "."
			w.draw()
			w.j.relayout()
		})
	}()
}

// readAgain is srcReadAgain for this window.
func (w *SignInWindow) readAgain(c VMConn) {
	if p := kvmPlatforms[c.ServerType]; p != "" {
		if c.Account != "" && c.SignedIn {
			w.say("Reading "+w.server+" again…", false)
			w.post("/api/vmware/kvmsource", map[string]any{"platform": p, "host": w.server, "user": c.Account, "password": ""}, nil)
			return
		}
		w.say("Read "+w.server+" again in Discovery, KVM platforms: its account is kept only while this application runs.", true)
		return
	}
	if c.Kind == "hyperv" {
		if c.Account == "" || strings.EqualFold(c.Account, w.st.SignedInAccount) {
			w.say("Reading "+w.server+" again…", false)
			w.post("/api/vmware/hyperv", map[string]any{"host": w.server, "user": "", "password": "", "onlyThisHost": false}, nil)
			return
		}
		w.kind, w.host, w.current, w.hvUser = "hyperv", w.server, false, c.Account
		w.started = false
		w.say("Type the password for "+c.Account+" to read "+w.server+" again.", false)
		return
	}
	if c.Account != "" && (c.SignedIn || w.st.RememberedFor(w.server, c.Account)) {
		w.say("Reading "+w.server+" again…", false)
		w.post("/api/vmware/connect", map[string]any{"server": w.server, "user": c.Account, "password": ""}, nil)
		return
	}
	w.kind, w.host, w.user = "vsphere", w.server, c.Account
	w.started = false
	w.say("Sign in to read "+w.server+" again.", false)
}

// readHyperV is the Hyper-V panel's Read it.
func (w *SignInWindow) readHyperV() {
	user, pass := strings.TrimSpace(w.hvUser), w.pass
	if w.current {
		user, pass = "", ""
	}
	if user != "" && pass == "" {
		w.say("Type the password for "+user+", or choose your current sign-in.", true)
		return
	}
	host := strings.TrimSpace(w.host)
	w.pass = ""
	w.post("/api/vmware/hyperv", map[string]any{"host": host, "user": user, "password": pass, "onlyThisHost": !w.allNodes}, nil)
}

// readVCenter is the vSphere panel's Sign in and read (and Trust this
// thumbprint and connect).
func (w *SignInWindow) readVCenter(thumbprint string) {
	server, user, pass := strings.TrimSpace(w.host), strings.TrimSpace(w.user), w.pass
	if server == "" {
		w.say("Type the vCenter or ESXi host name.", true)
		return
	}
	if user == "" {
		w.say("Type a user name, for example administrator@vsphere.local or root.", true)
		return
	}
	held := false
	for _, x := range w.st.VMware.Connections {
		if x.Kind == "vsphere" && x.SignedIn && strings.EqualFold(x.Account, user) && HostKey(x.Server) == HostKey(server) {
			held = true
		}
	}
	if pass == "" && !held && !w.st.RememberedFor(server, user) {
		w.say("Type the password for "+user+".", true)
		return
	}
	body := map[string]any{"server": server, "user": user, "password": pass}
	if thumbprint != "" {
		body["thumbprint"] = thumbprint
	}
	if w.st.VMware.Remember.Enabled && w.remember {
		body["remember"] = true
	}
	// The password stays only until this read ends, so trusting the
	// certificate does not ask again.
	w.post("/api/vmware/connect", body, nil)
}

// redraw shows a changed choice, in the window or in the picker.
func (w *SignInWindow) redraw() {
	if w.in != nil {
		w.in.build()
		w.in.relayout()
		return
	}
	w.draw()
	w.j.relayout()
}

// formNow is the sign-in form. It keeps what the person is typing: the form
// is built again only when its shape changes (the kind, the account choice,
// a certificate).
func (w *SignInWindow) formNow() ui.Widget {
	v := w.st.VMware
	sig := fmt.Sprint(w.kind, w.current, v.Certificate != nil, v.Remember.Enabled, w.st.LocalNote())
	if w.form == nil || sig != w.formSig {
		w.form, w.formSig = w.panel(), sig
	}
	return w.form
}

// draw is siDraw.
func (w *SignInWindow) draw() {
	if w.closed {
		return
	}
	v := w.st.VMware
	reading := v.Running && (v.Action == "connect" || v.Action == "hyperv" || v.Action == "kvmread")
	failed := w.started && !v.Running && v.Status == "connectfailed"
	switch {
	case reading:
		w.status.Text, w.status.Tone = "", ui.ToneMuted
	case failed:
		w.status.Text, w.status.Tone = v.Message, ui.ToneBad
		if w.status.Text == "" {
			w.status.Text = "The sign-in did not work."
		}
	default:
		w.status.Text, w.status.Tone = w.msg, ui.ToneMuted
		if w.msgErr {
			w.status.Tone = ui.ToneBad
		}
	}
	w.status.Hidden = w.status.Text == ""
	if reading {
		w.started = true
		m := v.Message
		if m == "" {
			m = "Reading…"
		}
		w.body.Children = []ui.Widget{ui.VBox(6, ui.Text(m, 12.5, ui.WeightNormal, ui.ToneText), &progressBar{})}
		return
	}
	if w.started && w.read && !v.Running && v.Status != "connectfailed" && v.Certificate == nil && !w.msgErr {
		w.closed = true
		close(w.stop)
		w.dlg.Close()
		name := w.server
		if name == "" {
			name = "the server"
		}
		w.j.note = "Read " + name + ". The work carries on by itself."
		w.j.load()
		if w.Done != nil {
			w.Done()
		}
		return
	}
	if !w.read {
		w.body.Children = []ui.Widget{formHelp("Reading what this computer holds…")}
		return
	}
	w.body.Children = []ui.Widget{w.formNow()}
}

// panel is srcConnectPanel: the kind's choice cards when the picker asked
// for them, then that kind's sign-in.
func (w *SignInWindow) panel() ui.Widget {
	form := w.kindPanel()
	if !w.chooseKind {
		return form
	}
	g := ui.NewChoiceGrid(&ui.Choice{Title: "VMware vCenter or ESXi", Desc: "Signs in with the vCenter or host account."}, &ui.Choice{Title: "Hyper-V host or cluster", Desc: "Your Windows sign-in, or another account."})
	g.Selected = 0
	if w.kind == "hyperv" {
		g.Selected = 1
	}
	g.OnPick = func(i int) {
		w.kind = "vsphere"
		if i == 1 {
			w.kind = "hyperv"
		}
		w.redraw()
	}
	return ui.VBox(12, g, form)
}

// kindPanel is srcConnectPanel for one kind.
func (w *SignInWindow) kindPanel() ui.Widget {
	v := w.st.VMware
	field := func(label, value, ph string, password bool, set func(string), enter func()) ui.Widget {
		f := ui.NewTextField(ph, set)
		if label == "User name" {
			w.hvUserBox = f
		}
		f.SetValue(value)
		f.Password, f.Label, f.OnEnter = password, label, enter
		return grow(formField(label, f))
	}
	if w.kind == "hyperv" {
		cur := &radioOpt{Text: w.st.SignInLabel(), On: w.current}
		oth := &radioOpt{Text: "A different account", On: !w.current}
		cur.OnPick = func() { w.current, w.picked, w.hvUser, w.pass = true, true, "", ""; w.redraw() }
		oth.OnPick = func() {
			w.current, w.picked = false, true
			if w.hvUser == "" {
				w.hvUser = acctDefault("srcHv", w.st.SignedInAccount)
			}
			w.redraw()
		}
		oth.Then = func() ui.Widget { return w.hvUserBox }
		choice := ui.HBox(16, ui.Text("Connect as", 12.5, ui.WeightSemibold, ui.ToneText), cur, oth)
		choice.Align, choice.Wrap = ui.AlignCenter, true
		kids := []ui.Widget{choice}
		if n := w.st.LocalNote(); n != "" && w.current {
			kids = append(kids, formHelp(n))
		}
		row := ui.HBox(10, field("Hyper-V host or cluster", w.host, "hvclu.example.com (empty: this computer)", false, func(s string) { w.host = s }, nil))
		if !w.current {
			row.Children = append(row.Children,
				field("User name", w.hvUser, `EXAMPLE\admin`, false, func(s string) { w.hvUser = s; acctRemember("srcHv", s) }, nil),
				field("Password", "", "", true, func(s string) { w.pass = s }, w.readHyperV))
		}
		kids = append(kids, row,
			ui.NewCheckbox("Read every node of its cluster", w.allNodes, func(on bool) { w.allNodes = on }),
			ui.HBox(0, ui.PrimaryButton("Read it", w.readHyperV)))
		return ui.VBox(10, kids...)
	}
	pwLabel := "Password"
	if w.st.RememberedFor(strings.TrimSpace(w.host), strings.TrimSpace(w.user)) {
		pwLabel = "Password (remembered)"
	}
	kids := []ui.Widget{
		formHelp("vCenter and ESXi have their own accounts (vCenter Single Sign-On, or the host's root account), so your Windows sign-in cannot be passed through. Reading changes nothing in vSphere."),
		ui.HBox(10,
			field("vCenter or ESXi", w.host, "vcenter.example.com", false, func(s string) { w.host = s }, nil),
			field("User name", w.user, "administrator@vsphere.local", false, func(s string) { w.user = s }, nil),
			field(pwLabel, "", "", true, func(s string) { w.pass = s }, func() { w.readVCenter("") })),
	}
	if v.Remember.Enabled {
		kids = append(kids, ui.NewCheckbox("Remember this sign-in on this computer", w.remember, func(on bool) { w.remember = on }))
	}
	kids = append(kids, ui.HBox(0, ui.PrimaryButton("Sign in and read", func() { w.readVCenter("") })))
	if v.Certificate != nil {
		tp := v.Certificate.Thumbprint
		t := ui.Text("Windows does not trust this server's certificate. SHA-256 thumbprint: "+tp+". Trust it only if it matches the one shown on the server.", 12.5, ui.WeightNormal, ui.ToneText)
		t.Wrap = true
		kids = append(kids, &NoteBox{Node: ui.Node{Children: []ui.Widget{ui.VBox(8, t, ui.HBox(0, ui.SecondaryButton("Trust this thumbprint and connect", "", func() { w.readVCenter(tp) })))}},
			Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}})
	}
	return ui.VBox(10, kids...)
}

// signInFor opens the sign-in for a plan VM's source: the row's plan
// server (asPlanServer), read from /api/plans.
func (j *Jobs) signInFor(r JobRow, again bool) {
	api := j.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
		defer c()
		var out struct {
			Plans []Plan `json:"plans"`
		}
		_ = api.Get(ctx, "/api/plans", &out)
		server := ""
		for _, p := range out.Plans {
			if p.ID == r.Plan {
				server = p.Server
			}
		}
		j.onUI(func() { j.openSignIn(server, again); j.relayout() })
	}()
}

// OpenSignIn opens the Sign in window from another screen (New migration's
// source picker).
// x is that screen's window context, used when Jobs has not been shown yet.
func (j *Jobs) OpenSignIn(x *ui.Ctx, server, kind string, again, choose bool, done func()) {
	if j.ctx == nil {
		j.ctx = x
	}
	j.openSignInWith(server, kind, again, choose, done)
}

// KeyParts is the choice itself.
func (r *radioOpt) KeyParts() []ui.Rect {
	if r.Disabled || r.OnPick == nil {
		return nil
	}
	return []ui.Rect{r.Bounds}
}
