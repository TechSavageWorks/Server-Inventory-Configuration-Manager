package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// GuestFix is Move VMs' Prepare and fix up (the page's #vmViewGuest, a
// wizard drawn by pfRender, rule 124): which machine and what it runs, the
// sign-in, then for Windows record its settings and check and fix, for
// Linux what to do over SSH. It reads GET /api/state every 2 s while it
// shows, the guest result when its serial changes and the inventory when
// Discovery reads again.
type GuestFix struct {
	ui.Node
	api API
	// log is the card's Log fold and Stop bar (vmtoollog.go).
	log *vmToolLog
	// head holds Moving to, the last message and the busy notice.
	head *vmToolHead
	// OpenTool shows the tool that holds a step up.
	OpenTool func(tool string)
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// OpenLog opens a VM's own log; nil uses Jobs' log window
	// (Jobs.openVMLog).
	OpenLog func(name string)
	Jobs    *Jobs
	// Elevate restarts the application as administrator; nil posts
	// /api/restart-admin itself.
	Elevate func()
	Now     func() time.Time

	ctx  *ui.Ctx
	stop chan struct{}
	st   *GtState
	inv  *GtInventory
	busy bool

	invSerial    int64
	invLoaded    bool
	guestSerial  int64
	guestLoading bool
	guestLoaded  bool
	result       *GtResult

	// The wizard (pf).
	step    int
	os      string
	err     string
	stepper *ui.Stepper
	panes   []*ui.Box
	winOnly []ui.Widget
	lxOnly  []ui.Widget

	// The machine form (vmGuestForm): the operator's choice until Sign in
	// and continue sends it.
	form    GtTarget
	hasForm bool
	touched bool
	signed  bool
	// again fills the form in once more when what it goes by has been read
	// (applyPreset); was is the form it left, so a choice made since stays.
	again func() GtTarget
	was   GtTarget

	// Which machine.
	here     *ui.Label
	machines *ui.ChoiceGrid
	osGrid   *ui.ChoiceGrid

	// Sign in (Windows).
	vmPick, host                 *ui.Select
	vmPickNote                   *ui.Label
	vmName, computer, user, pass *ui.TextField
	vmPickF, vmNameF, hostF      ui.Widget
	computerF                    ui.Widget
	signIn                       *installSignIn
	signInBox                    *ui.Box
	fields                       *ui.Box
	offline                      *ui.Box
	// fixState is #vmGuestOfflineState: the chosen VM's fix-up (rule 595);
	// fixSig is what it was drawn from, and fixSaid the answer to Check now.
	fixState        *ui.Box
	fixSig, fixSaid string
	// rollSig is rolls() as the list last showed it.
	rollSig      string
	offlineB     *ui.Button
	offlineWhy   *ui.Label
	forgetB      *ui.Button
	targetNote   *ui.Label
	adminBox     *NoteBox
	identityLink *ui.LinkButton
	identityMsg  string
	identityBad  bool
	vms          []GtVMChoice
	vmsMode      string
	vmsAt        time.Time
	vmsLoading   bool
	vmsProblem   string

	// Sign in (Linux).
	lxVm                         *ui.Select
	lxAddress, lxPort            *ui.TextField
	lxUser, lxPass               *ui.TextField
	lxAddressL                   *ui.Label
	lxMode                       *ui.Select
	lxDisk                       *ui.TextField
	lxTools, lxDaemons, lxReboot *ui.Checkbox
	lxTrust                      *NoteBox
	lxTrustText                  *ui.Label
	lxOffered                    string
	lxTick                       *ui.ConfirmTick
	lxTickKey                    string
	lxForget                     *ui.Button
	lxLog                        *ui.Button
	lxStatus                     *ui.Label
	lxRunBox                     *ui.Box
	lxRunSig                     string
	lxWhy                        string

	// Record settings.
	recordNote               *ui.Label
	captureB, loadB, openB   *ui.Button
	message                  *ui.Label
	facts                    *ui.Box
	factComputer, factOn     *ui.Label
	factOS, factRecorded     *ui.Label
	findings                 *ui.Box
	vcLink                   *ui.LinkButton
	vcPicked                 string
	vcMsg                    *ui.Label
	empty                    *ui.Label
	cards                    *ui.Box
	ipText, ghostText        *ui.Label
	diskText, toolsText      *ui.Label
	ipRows, ghostRows        *ui.Box
	diskRows, actText        *ui.Box
	applyB, undoB, ghostsB   *ui.Button
	disksB, bitlockerB       *ui.Button
	key                      *ui.TextField
	avmaB, activateB, toolsB *ui.Button
	afterNotes               *ui.Box
	ipChoices                map[string]*gtIPChoice
	ghostChoices             map[string]bool
	diskChoices              map[string]bool
	resultSig                string

	// The footer.
	back, next, use, statusB, runB *ui.Button
	why                            *ui.Label
}

// gtIPChoice is one recorded adapter's pick: the adapter now that takes
// its settings (0 leaves it) and whether it gets the old name.
type gtIPChoice struct {
	index  int
	rename bool
	// done is whether the adapter had its address when this was picked, and
	// byHand that a person picked it: any other pick follows the address.
	done, byHand bool
}

// NewGuestFix builds the tool; Start reads the state.
func NewGuestFix(api API) *GuestFix {
	g := &GuestFix{api: api, Now: time.Now, os: "windows", ipChoices: map[string]*gtIPChoice{}, ghostChoices: map[string]bool{}, diskChoices: map[string]bool{}}
	g.build()
	return g
}

func (g *GuestFix) onUI(fn func()) {
	if g.Post != nil {
		g.Post(fn)
		return
	}
	fn()
}

func (g *GuestFix) relayout() {
	if g.Relayout != nil {
		g.Relayout()
	}
}

// Start reads the state and keeps it current while the tool shows.
func (g *GuestFix) Start() {
	if g.stop != nil {
		return
	}
	g.stop = make(chan struct{})
	stop := g.stop
	go func() {
		for {
			g.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reads.
func (g *GuestFix) Stop() {
	if g.stop != nil {
		close(g.stop)
		g.stop = nil
	}
}

func (g *GuestFix) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := g.api.Get(ctx, "/api/state", &raw); err != nil {
		return
	}
	var st GtState
	if readJSON(raw, &st) != nil {
		return
	}
	g.onUI(func() {
		g.apply(&st)
		g.head.sync(raw, g.busy)
		g.relayout()
	})
}

// apply takes a state read: the guest result and the inventory are read
// again when their serials change (loadVmGuest).
func (g *GuestFix) apply(st *GtState) {
	g.st = st
	if st.UI.ConfirmStyle != "" {
		ui.ConfirmStyle = st.UI.ConfirmStyle
	}
	v := st.VMware
	if (!g.guestLoaded || v.GuestSerial != g.guestSerial) && !g.guestLoading {
		g.loadGuest(v.GuestSerial)
	}
	if !g.invLoaded || v.InventorySerial != g.invSerial {
		g.invLoaded, g.invSerial = true, v.InventorySerial
		g.loadInventory()
	} else {
		g.applyAgain()
	}
	g.log.sync(v.Running, v.Action, v.CancelRequested, v.Logs)
	g.signIn.st = SignInState{ComputerName: st.ComputerName, SignedInAccount: st.SignedInAccount}
	g.renderTarget(false)
	g.relayout()
}

func (g *GuestFix) loadGuest(serial int64) {
	g.guestLoading = true
	api := g.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var out struct {
			Serial *int64    `json:"serial"`
			Result *GtResult `json:"result"`
		}
		err := api.Get(ctx, "/api/vmware/guest", &out)
		g.onUI(func() {
			g.guestLoading, g.guestLoaded, g.guestSerial = false, true, serial
			if err != nil {
				return
			}
			if out.Serial != nil {
				g.guestSerial = *out.Serial
			}
			g.result = out.Result
			g.renderResult()
			g.relayout()
		})
	}()
}

func (g *GuestFix) loadInventory() {
	api := g.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var inv GtInventory
		if err := api.Get(ctx, "/api/vmware/inventory", &inv); err != nil {
			g.onUI(g.applyAgain)
			return
		}
		g.onUI(func() {
			defer g.applyAgain()
			g.inv = &inv
			g.renderLxVMs()
			g.renderTarget(false)
			g.relayout()
		})
	}()
}

// loadVMs is vmGuestLoadVMs: the host's VMs, read again after a minute.
func (g *GuestFix) loadVMs(mode string, force bool) {
	if g.vmsLoading || (!force && g.vmsMode == mode && g.now().Sub(g.vmsAt) < time.Minute) {
		return
	}
	g.vmsLoading, g.vmsMode = true, mode
	api := g.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			VMs   []GtVMChoice `json:"vms"`
			Error string       `json:"error"`
		}
		err := api.Get(ctx, "/api/vmware/guest-target/vms?mode="+url.QueryEscape(mode), &out)
		g.onUI(func() {
			g.vmsLoading, g.vmsAt = false, g.now()
			g.vms = nil
			g.vmsProblem = out.Error
			if err != nil {
				g.vmsProblem = err.Error()
			} else {
				g.vms = out.VMs
			}
			g.renderVMs()
			g.render()
			g.relayout()
		})
	}()
}

func (g *GuestFix) openLog(name string) {
	if g.OpenLog != nil {
		g.OpenLog(name)
	} else if g.Jobs != nil {
		g.Jobs.openVMLog(name)
	}
}

func (g *GuestFix) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *GuestFix) vm() GtVMware {
	if g.st == nil {
		return GtVMware{}
	}
	return g.st.VMware
}

func (g *GuestFix) admin() bool { return g.st != nil && g.st.IsAdministrator }

func (g *GuestFix) computerName() string {
	if g.st == nil {
		return ""
	}
	return g.st.ComputerName
}

// target is vmGuestTargetState.
func (g *GuestFix) target() GtTarget {
	if t := g.vm().GuestTarget; t != nil {
		if t.Mode == "" {
			c := *t
			c.Mode = "local"
			return c
		}
		return *t
	}
	return GtTarget{Mode: "local", Label: g.computerName()}
}

// needsAdmin is vmGuestNeedsAdmin.
func (g *GuestFix) needsAdmin() bool {
	m := g.target().Mode
	return m == "local" || m == "direct"
}

// otherBusy is vmOtherBusy.
func (g *GuestFix) otherBusy() bool {
	if g.st == nil {
		return false
	}
	s := g.st
	return s.Running || s.Restore.Status == "running" || (s.Migrate != nil && s.Migrate.Running) || s.Convert.Running
}

// locked is vmGuestLocked for a mode ("" is the target's).
func (g *GuestFix) locked(mode string) bool {
	v := g.vm()
	if mode == "" {
		mode = firstNonEmpty(g.target().Mode, "local")
	}
	return g.busy || v.Running || g.otherBusy() || (v.PlanCopy != nil && mode == "local")
}

// hosts is vmGuestHosts: the nodes of the connected Hyper-V host or cluster.
func (g *GuestFix) hosts() []string {
	h := g.vm().HVRemote
	var out []string
	if h == nil || !h.Connected || h.Info == nil {
		return out
	}
	for _, n := range h.Info.Nodes {
		if n.Name != "" {
			out = append(out, n.Name)
		}
	}
	if len(out) == 0 && h.Info.Computer != "" {
		out = append(out, h.Info.Computer)
	}
	return out
}

func (g *GuestFix) mode() string {
	if g.hasForm && g.form.Mode != "" {
		return g.form.Mode
	}
	return "local"
}

// post is vmPost: one request at a time, a refusal in status, then the
// state is read again.
func (g *GuestFix) post(path string, body any, status *ui.Label, done func(error, json.RawMessage)) {
	if g.busy {
		return
	}
	g.busy = true
	if status != nil {
		mgSay(status, "", false)
	}
	g.render()
	api := g.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, path, body, &raw)
		g.onUI(func() {
			g.busy = false
			if err != nil && status != nil {
				mgSay(status, err.Error(), true)
			}
			if done != nil {
				done(err, raw)
			}
			g.render()
			g.relayout()
		})
		g.load()
	}()
}

// markRunning is vmMarkRunning for a guest step: the tool shows it busy
// with its message until the next read.
func (g *GuestFix) markRunning(action, message string) {
	if g.st == nil {
		return
	}
	g.st.VMware.Running, g.st.VMware.Action = true, action
	g.st.VMware.GuestMessage, g.st.VMware.GuestError = message, false
	g.render()
	g.relayout()
}

// run is runVmGuest.
func (g *GuestFix) run(action, message string) {
	g.post("/api/vmware/guest/"+action, map[string]any{}, g.message, func(err error, _ json.RawMessage) {
		if err == nil {
			g.markRunning("guest-"+action, message)
		}
	})
}

func (g *GuestFix) elevate() {
	if g.Elevate != nil {
		g.Elevate()
		return
	}
	g.post("/api/restart-admin", map[string]any{}, g.message, nil)
}

// PresetFor is vmGuestTargetFor: a VM before the move, over the network.
func (g *GuestFix) PresetFor(vm, computer string) {
	if computer == "" {
		computer = vm
	}
	g.applyPreset(func() GtTarget { return GtTarget{Mode: "winrm", VM: vm, Computer: computer} })
}

// PresetNewVM is vmGuestTargetNewVm: the new VM after a cutover, through
// PowerShell Direct on this host or the connected host or cluster.
func (g *GuestFix) PresetNewVM(name, host string) {
	g.applyPreset(func() GtTarget {
		here, hosts := g.vm().HyperVHere, g.hosts()
		f := GtTarget{Mode: "direct", VM: name, Host: host}
		switch {
		case here != nil && *here:
		case len(hosts) > 0:
			f.Mode = "hostdirect"
		case here != nil:
			f.Mode, f.Computer = "winrm", name
		}
		if f.Host == "" && len(hosts) > 0 {
			f.Host = hosts[0]
		}
		return f
	})
}

// applyPreset fills the form in. The tool may have just been opened, with
// the connected host and the inventory not read yet or changed since, so
// the form is filled in again after the next read, unless it was changed.
func (g *GuestFix) applyPreset(form func() GtTarget) {
	g.preset(form())
	g.again, g.was = form, g.form
}

func (g *GuestFix) applyAgain() {
	form := g.again
	g.again = nil
	if form != nil && g.form == g.was && g.step == 1 && g.pass.Value == "" {
		g.preset(form())
	}
}

// PresetComputer is vmGuestTargetFor: a VM of the inventory, over the
// network.
func (g *GuestFix) PresetComputer(vm, computer string) {
	g.applyPreset(func() GtTarget { return GtTarget{Mode: "winrm", VM: vm, Computer: computer} })
}

// PresetNetwork is the guided steps' network preset: a computer over the
// network, nothing filled in.
func (g *GuestFix) PresetNetwork() { g.preset(GtTarget{Mode: "winrm"}) }

// preset is vmGuestPreset: a Linux VM of the inventory opens the Linux
// sign-in with it picked; any other opens Sign in for Windows.
func (g *GuestFix) preset(f GtTarget) {
	g.form, g.hasForm, g.touched = f, true, true
	var lx *GtInvVM
	if f.VM != "" {
		for _, m := range gtLinuxVMs(g.inv) {
			if m.Name == f.VM {
				m := m
				lx = &m
			}
		}
	}
	g.step = 1
	g.os = "windows"
	if lx != nil {
		g.os = "linux"
		g.renderLxVMs()
		g.lxVm.Value = lx.Name
		g.lxVmChanged()
		if f.Mode == "local" {
			g.form.Mode = "winrm"
		}
	}
	g.fillForm()
	g.renderTarget(false)
	g.relayout()
}

func (g *GuestFix) fillForm() {
	g.vmName.SetValue(g.form.VM)
	g.computer.SetValue(g.form.Computer)
	g.user.SetValue(g.form.User)
	if g.form.User != "" {
		g.signIn.current = false
		g.signIn.picked = true
		g.signIn.apply()
	}
}

func (g *GuestFix) build() {
	g.here = formHelp("")
	head := runsOn("Nothing has to be installed in the machine being moved.", g.here)
	g.head = newVMToolHead(g.api, "guest", g.onUI, g.relayout)
	g.head.OpenTool = func(tool string) {
		if g.OpenTool != nil {
			g.OpenTool(tool)
		}
	}
	// vmGuestLocked: a plan's copies hold back only a fix-up of this computer,
	// the one signed in to or the one picked.
	g.head.Held = func() bool {
		return g.locked("") || g.locked(g.mode())
	}

	// Which machine.
	var ch []*ui.Choice
	for _, m := range gtMachines {
		ch = append(ch, &ui.Choice{Title: m.name, Desc: m.detail})
	}
	g.machines = ui.NewChoiceGrid(ch...)
	g.machines.OnPick = func(i int) { g.pickMode(gtMachines[i].mode) }
	g.osGrid = ui.NewChoiceGrid(
		&ui.Choice{Title: "Windows", Desc: "PowerShell from outside the machine. Records and puts back IP settings, disks, services and activation, and removes VMware Tools."},
		&ui.Choice{Title: "Linux", Desc: "SSH, as root or an account that may use sudo. RHEL, Rocky, AlmaLinux, Oracle Linux, CentOS, Fedora, Debian, Ubuntu and SUSE."})
	g.osGrid.OnPick = func(i int) {
		g.os = []string{"windows", "linux"}[i]
		if g.os == "linux" && g.mode() == "local" {
			g.pickMode("winrm")
		}
		g.render()
		g.relayout()
	}
	p0 := ui.VBox(0, newMarginCol(4, gtHeading("Which machine?"), g.machines, 4, gtHeading("What does it run?"), g.osGrid))

	p1 := g.buildSignIn()
	p2 := g.buildRecord()
	p3 := g.buildCheck()
	g.panes = []*ui.Box{p0, p1, p2, p3}
	g.stepper = ui.NewStepper("Which machine", "Sign in", "Record settings", "Check and fix")
	g.stepper.OnPick = g.goStep

	g.back = ui.SecondaryButton("Back", "", func() { g.goStep(g.step - 1) })
	g.why = formHelp("")
	g.next = ui.PrimaryButton("Next", func() {
		if !g.next.Disabled {
			g.goStep(g.step + 1)
		}
	})
	g.use = ui.PrimaryButton("Sign in and continue", g.useTarget)
	g.statusB = ui.PrimaryButton("Check what needs fixing", func() { g.run("status", "Reading this VM's current state.") })
	g.runB = ui.PrimaryButton("Run", func() { g.lxRun("") })
	foot := ui.HBox(8, g.back, grow(g.why), g.next, g.use, g.statusB, g.runB)
	foot.Align = ui.AlignCenter
	foot.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.LineToken, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 1 + 10*x.Sp()}}
	}
	g.log = newVMToolLog(g.api, g.onUI, g.relayout, func() *ui.Ctx { return g.ctx })
	g.log.OpenWhole = func() { g.openLog("") }
	// Only the step scrolls, so its buttons stay in view; on a window too
	// low for that, the whole tool does.
	step := ui.NewScroll(ui.VBox(0, p0, p1, p2, p3))
	step.MaxH = 1
	fit := newMarginCol(7, g.head.Message, 5, g.head.Busy, head, 8, g.stepper, 12, step, 12, foot, 8.5, g.log.Link)
	fit.Before = func(x *ui.Ctx) { step.MaxH = math.Max(220, x.WindowSize().H-300) }
	sc := ui.NewScroll(fit)
	sc.Grow = 1
	card := ui.NewToolCard("Prepare and fix up", g.openAbout, sc)
	card.AddHead(g.head.Target)
	card.SetFoot(g.log.Bar)
	card.Grow = 1
	g.Children = []ui.Widget{card}
	g.Grow = 1
	g.renderTarget(true)
}

// gtPairs lays the shown widgets two to a row (.vm-two); equalCols places
// hidden children too, so they are left out.
func gtPairs(ws ...ui.Widget) []ui.Widget {
	var shown []ui.Widget
	for _, w := range ws {
		if !w.Base().Hidden {
			shown = append(shown, w)
		}
	}
	var rows []ui.Widget
	for i := 0; i < len(shown); i += 2 {
		e := newEqualCols(2, 12)
		e.Top = true
		e.Children = shown[i:min2(i+2, len(shown))]
		rows = append(rows, e)
	}
	return rows
}

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// gtHeading is .nw-heading.
func gtHeading(t string) *ui.Label {
	l := inked(ui.Text(t, 14, ui.WeightBold, ui.ToneText), "#1f2a3a")
	l.Wrap = true
	return l
}

func (g *GuestFix) openAbout() {
	if g.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Prepare and fix up", aboutBox("guest",
		formHelp("Records a machine's settings before it moves (IP settings, disks, drivers, running services and activation) and, once it runs on the new platform, checks it against the recording and puts back what changed: IP settings, hidden network adapters, offline disks, activation and VMware Tools."),
		formHelp("Nothing is installed in the machine: Windows is reached through PowerShell Direct from the Hyper-V host or PowerShell remoting over the network, and Linux over SSH. Each change asks you to confirm it first, and network changes save the current settings so you can undo them.")))
	dr.Kind = ui.DrawerFold
	dr.Open(g.ctx)
}

func (g *GuestFix) buildSignIn() *ui.Box {
	g.vmPick = ui.NewSelect([]ui.Option{{Value: "", Text: "Looking for VMs…"}}, "", func(n string) { g.vmPicked(n) })
	g.vmPick.Height = 28
	g.vmPickNote = formHelp("")
	g.vmPickF = ui.VBox(4, formField("Hyper-V VM", g.vmPick), g.vmPickNote)
	g.vmName = formInput("", 0)
	g.vmName.Height = 28
	g.vmNameF = formField("Hyper-V VM name (pick above, or type it)", g.vmName)
	g.host = ui.NewSelect(nil, "", func(v string) {
		g.touched = true
		g.form.Host = v
	})
	g.host.Height = 28
	g.hostF = formField("Hyper-V host", g.host)
	g.computer = formInput("", 0)
	g.computer.Height = 28
	g.computerF = formField("Computer (DNS name or IP address)", g.computer)
	g.user = formInput(`.\Administrator or DOMAIN\admin`, 0)
	g.user.Height = 28
	g.pass = formInput("", 0)
	g.pass.Height, g.pass.Password = 28, true
	userF := formField("Administrator account of the machine", g.user)
	passF := formField("Password (kept in memory only)", g.pass)
	for _, f := range []*ui.TextField{g.vmName, g.computer, g.user, g.pass} {
		f := f
		f.OnChange = func(string) {
			g.touched = true
			g.err = ""
			if f == g.vmName {
				g.form.VM = strings.TrimSpace(f.Value)
			}
			g.render()
			g.relayout()
		}
		f.OnEnter = func() { g.useTarget() }
	}
	g.signIn = &installSignIn{key: "vmGuest", user: g.user, pass: g.pass, userF: userF, passF: passF, relayout: g.relayout,
		cant: func() string {
			if m := g.mode(); m == "direct" || m == "hostdirect" {
				return "PowerShell Direct signs in to Windows inside the VM, which needs an administrator account of the VM and its password. Windows cannot pass your sign-in into a VM."
			}
			return ""
		},
		noteFn:    func() string { return "Your account needs administrator rights on that computer." },
		onCurrent: func() { g.renderTarget(false) },
	}
	g.signIn.build()
	g.signIn.oth.OnPick = func() {
		g.signIn.current, g.signIn.picked = false, true
		g.signIn.apply()
		g.renderTarget(false)
	}
	g.signInBox = ui.VBox(8, g.signIn.box)
	g.fields = ui.VBox(8)
	fields := g.fields

	// Fix up without an account (pfRenderOffline).
	g.offlineB = ui.SecondaryButton("Fix up without an account…", "", g.offlineAsk)
	g.offlineB.Tooltip = "For a VM whose Windows administrator account you do not have"
	g.offlineWhy = bodyText("", 14, ui.WeightNormal, "#1b2333")
	g.fixState = ui.VBox(0)
	g.fixState.Hidden = true
	g.offline = ui.VBox(4, bodyText("No administrator account for this VM? The fix-up can run from the Hyper-V host instead: Windows shuts down once, the fix-up is written onto its disk and it starts again.", 14, ui.WeightNormal, "#1b2333"), ui.HBox(0, g.offlineB, ui.Spacer()), g.offlineWhy)
	g.offline.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 9}}
	}

	g.forgetB = ui.SecondaryButton("Forget the account", "", func() {
		g.post("/api/vmware/guest-target/forget", map[string]any{}, g.message, func(err error, _ json.RawMessage) {
			if err == nil {
				g.touched = false
				g.result = nil
				g.renderResult()
			}
		})
	})
	g.targetNote = formHelp("")
	strong := ui.Text("Run the application as administrator", 12.5, ui.WeightBold, ui.ToneText)
	g.adminBox = mgDangerBox(ui.HBox(4, strong, formHelp("to check this computer or a VM on this Hyper-V host.")), ui.HBox(0, ui.SecondaryButton("Restart as administrator", "", g.elevate), ui.Spacer()))
	g.identityLink = foldText("Give a moved VM the old VMware VM's hardware identity (RMM and remote access agents)", 14, true, "#1b2333", g.openIdentity)
	win := ui.VBox(0, newMarginCol(4, gtHeading("Sign in to the machine"), 8, fields, 8, g.offline, 0, g.fixState, 8, mgRow2(g.forgetB, g.targetNote), 12, g.adminBox, 6, ui.HBox(0, g.identityLink, ui.Spacer())))

	// Linux (lxSection).
	g.lxVm = ui.NewSelect(nil, "", func(string) { g.lxVmChanged() })
	g.lxVm.Height = 28
	g.lxAddress = formInput("", 0)
	g.lxAddress.Height = 28
	g.lxAddressL = ui.Text("Address of the machine (DNS name or IP address)", 12, ui.WeightSemibold, ui.ToneText)
	g.lxAddressL.Wrap = true
	g.lxPort = formInput("", 0)
	g.lxPort.Height = 28
	g.lxPort.SetValue("22")
	g.lxUser = formInput("root", 0)
	g.lxUser.Height = 28
	g.lxPass = formInput("", 0)
	g.lxPass.Height, g.lxPass.Password = 28, true
	for _, f := range []*ui.TextField{g.lxAddress, g.lxPort, g.lxUser, g.lxPass} {
		f.OnChange = func(string) { g.lxSync(); g.relayout() }
	}
	two := func(a, b ui.Widget) ui.Widget {
		e := newEqualCols(2, 12)
		e.Children = []ui.Widget{a, b}
		return e
	}
	lx := ui.VBox(10, gtHeading("Sign in over SSH"),
		two(formField("VM (its recorded IP settings are used)", g.lxVm), ui.VBox(4, g.lxAddressL, g.lxAddress)),
		two(formField("SSH port", g.lxPort), formField("Linux account (root, or an account that may use sudo)", g.lxUser)),
		formField("Password (kept in memory only)", g.lxPass))
	g.winOnly = append(g.winOnly, win)
	g.lxOnly = append(g.lxOnly, lx)
	return ui.VBox(10, win, lx)
}

// renderVMs is renderVmGuestVMs: the VMs this application cut over first,
// then the VMs the host lists; picking one fills the name.
func (g *GuestFix) renderVMs() {
	name := strings.ToLower(strings.TrimSpace(g.vmName.Value))
	first := "No VMs found; type the name below"
	if len(g.vms) > 0 {
		first = "Choose a VM…"
	}
	opts := []ui.Option{{Value: "", Text: first}}
	val := ""
	add := func(group string, cut bool) {
		for _, c := range g.vms {
			isCut := rpTime(c.CutOver) != "" && c.Via != ""
			if isCut != cut {
				continue
			}
			var bits []string
			rb := g.rollbackOf(c.ID)
			if rb != nil && rb.State == "done" {
				bits = append(bits, "rolled back "+FmtWhen(rb.Finished, g.now(), false))
			} else if rb != nil {
				bits = append(bits, "being rolled back")
			} else if isCut {
				bits = append(bits, "cut over "+FmtWhen(c.CutOver, g.now(), false)+" by "+c.Via)
			}
			fix := c.Fix
			if f := g.fixupOf(c.Name, ""); f != nil {
				fix = f.State
			}
			if rb != nil {
				// Its fix-up ended with it (rule 604).
			} else if fix != "" {
				w := gtFixWords[fix]
				if w == "" {
					w = fix
				}
				bits = append(bits, w)
			} else if c.Via != "" {
				bits = append(bits, "no fix-up result")
			}
			if c.State != "" {
				bits = append(bits, strings.ToLower(c.State))
			}
			if c.Host != "" && g.vmsMode == "hostdirect" {
				bits = append(bits, "on "+c.Host)
			}
			t := c.Name
			if len(bits) > 0 {
				t += " (" + strings.Join(bits, ", ") + ")"
			}
			opts = append(opts, ui.Option{Value: c.Name, Text: t, Group: group})
			if strings.ToLower(c.Name) == name {
				val = c.Name
			}
		}
	}
	add("Cut over by this application", true)
	other := "On this Hyper-V host"
	if g.vmsMode == "hostdirect" {
		other = "On the connected host or cluster"
	}
	add(other, false)
	g.vmPick.Options, g.vmPick.Value = opts, val
	g.vmPickNote.Text, g.vmPickNote.Hidden = g.vmsProblem, g.vmsProblem == ""
}

// vmPicked is #vmGuestVmPick's change: the name, and the VM's node.
func (g *GuestFix) vmPicked(n string) {
	if n == "" {
		return
	}
	var c GtVMChoice
	for _, x := range g.vms {
		if x.Name == n {
			c = x
		}
	}
	g.vmName.SetValue(n)
	g.touched, g.hasForm = true, true
	g.form.VM = n
	if g.form.Mode == "hostdirect" && c.Host != "" {
		for _, o := range g.host.Options {
			if o.Value == c.Host {
				g.host.Value, g.form.Host = c.Host, c.Host
			}
		}
	}
	g.render()
	g.relayout()
}

// pickMode is a Which machine card: a mode the page offers here.
func (g *GuestFix) pickMode(m string) {
	if g.modeOff(m) != "" {
		return
	}
	if !g.hasForm {
		g.form, g.hasForm = GtTarget{}, true
	}
	g.form.Mode, g.touched = m, true
	g.renderTarget(false)
	g.relayout()
}

// modeOff is pfModeOff: why a machine card is off here.
func (g *GuestFix) modeOff(m string) string {
	if g.os == "linux" && m == "local" {
		return "Linux machines are reached over SSH from here."
	}
	switch {
	case m == "hostdirect" && len(g.hosts()) == 0:
		return "Connect to the Hyper-V host or cluster first: Move VMs, select the VM, Another Hyper-V host or cluster."
	case m == "direct" && g.vm().HyperVHere != nil && !*g.vm().HyperVHere:
		return "This computer is not a Hyper-V host; this works only when this application runs on the host that runs the VM."
	}
	return ""
}

// renderTarget is renderVmGuestTarget: fill is the first fill from the
// server's target, until the operator changes the form.
func (g *GuestFix) renderTarget(fill bool) {
	t := g.target()
	v := g.vm()
	hosts := g.hosts()
	if !g.hasForm || !g.touched {
		g.form = GtTarget{Mode: t.Mode, VM: t.VM, Computer: t.Computer, Host: t.Host, User: t.User}
		if g.form.Mode == "" {
			g.form.Mode = "local"
		}
		g.hasForm = true
		fill = true
	}
	if fill {
		g.fillForm()
	}
	f := g.form
	direct := f.Mode == "direct" || f.Mode == "hostdirect"
	g.signIn.apply()
	current := g.signIn.isCurrent()
	g.vmPickF.Base().Hidden, g.vmNameF.Base().Hidden = !direct, !direct
	g.hostF.Base().Hidden = f.Mode != "hostdirect"
	g.computerF.Base().Hidden = f.Mode != "winrm"
	g.signInBox.Hidden = f.Mode == "local"
	g.signIn.userF.Base().Hidden = f.Mode == "local" || current
	g.signIn.passF.Base().Hidden = f.Mode == "local" || current
	// .vm-two: the fields that show, two to a row, and the sign-in choice
	// under them.
	g.fields.Children = append(gtPairs(g.vmPickF, g.vmNameF, g.hostF, g.computerF, g.signIn.userF, g.signIn.passF), g.signInBox)
	var hopts []ui.Option
	for _, h := range hosts {
		hopts = append(hopts, ui.Option{Value: h, Text: h})
	}
	now := f.Host
	if now == "" {
		now = g.host.Value
	}
	g.host.Options = hopts
	if now != "" && dkHasOption(hopts, now) {
		g.host.Value = now
	} else if len(hopts) > 0 && !dkHasOption(hopts, g.host.Value) {
		g.host.Value = hopts[0].Value
	}
	// The guest administrator account held for the automatic fix-up
	// reaches the same new VMs; the server reuses its password.
	if ga := v.GuestAuto; direct && ga.User != "" && strings.TrimSpace(g.user.Value) == "" && f.User == "" {
		g.user.SetValue(ga.User)
		g.signIn.current, g.signIn.picked = false, true
		g.signIn.apply()
	}
	if direct {
		g.loadVMs(f.Mode, false)
	}
	note := "Checks run on this computer"
	if c := g.computerName(); c != "" {
		note += " (" + c + ")"
	}
	note += "."
	if t.Mode != "" && t.Mode != "local" {
		mn := t.ModeName
		if mn == "" {
			mn = t.Mode
		}
		note = "Checks run on " + t.Label + " (" + mn + ")"
		if t.User != "" {
			note += " as " + t.User
		}
		note += "."
	}
	if t.Kept != "" {
		note += " Recording kept here: from " + t.KeptSource
		if t.KeptAt != "" {
			if w := FmtWhen(t.KeptAt, g.now(), false); w != "" {
				note += ", " + w
			} else {
				note += ", " + t.KeptAt
			}
		}
		note += "."
	} else if t.Mode != "" && t.Mode != "local" {
		note += " No recording kept here for it yet."
	}
	g.targetNote.Text = note
	g.forgetB.Hidden = t.Mode == "" || t.Mode == "local"
	g.adminBox.Hidden = g.admin() || !(f.Mode == "local" || f.Mode == "direct")
	g.here.Text = ""
	if c := g.computerName(); c != "" {
		g.here.Text = "This computer: " + c + "."
	}
	g.identityLink.Base().Hidden = !direct || !g.identityOffered()
	g.vcLink.Base().Hidden = len(g.vmwareVMs()) == 0
	g.render()
}

// vmwareVMs is the inventory's VMware VMs (not templates), for Record from
// vCenter and the hardware identity.
func (g *GuestFix) vmwareVMs() []GtInvVM {
	var out []GtInvVM
	if g.inv == nil || g.inv.Inventory == nil || g.inv.Inventory.ServerType == "Hyper-V host" {
		return out
	}
	for _, m := range g.inv.Inventory.VMs {
		if !m.Template && m.Source != "hyperv" {
			out = append(out, m)
		}
	}
	if len(out) > 2000 {
		out = out[:2000]
	}
	return out
}

func (g *GuestFix) identityOffered() bool {
	for _, m := range g.vmwareVMs() {
		m := m
		if gtIdentityWhy(&m) == "" {
			return true
		}
	}
	return false
}

// signedIn is pfSigned: the machine chosen is the one the checks run on.
func (g *GuestFix) signedIn() bool {
	t, m := g.target(), g.mode()
	return t.Mode == m && (m == "local" || t.Label != "")
}

// useTarget is vmGuestUse: Sign in and continue.
func (g *GuestFix) useTarget() {
	if g.use.Disabled || g.step != 1 || g.os != "windows" {
		return
	}
	f := g.form
	body := map[string]any{"mode": f.Mode, "vm": strings.TrimSpace(g.vmName.Value), "computer": strings.TrimSpace(g.computer.Value), "host": g.host.Value,
		"user": strings.TrimSpace(g.user.Value), "password": g.pass.Value, "keepPassword": true}
	if g.signIn.isCurrent() || f.Mode == "local" {
		body["user"], body["password"] = "", ""
	}
	if f.Mode == "winrm" && body["vm"] == "" && f.VM != "" {
		body["vm"] = f.VM
	}
	g.post("/api/vmware/guest-target", body, g.message, func(err error, _ json.RawMessage) {
		g.pass.SetValue("")
		g.err = ""
		if err != nil {
			g.err = err.Error()
			return
		}
		g.touched = false
		g.goStep(2)
		if f.Mode != "local" {
			what, _ := body["vm"].(string)
			if what == "" {
				what, _ = body["computer"].(string)
			}
			go func() {
				time.Sleep(300 * time.Millisecond)
				g.onUI(func() { g.run("status", "Reading "+what+" as it is now.") })
			}()
		}
	})
}

// names is pfNames.
func (g *GuestFix) names() []string {
	if g.os == "linux" {
		return []string{"Which machine", "Sign in", "What to do"}
	}
	return []string{"Which machine", "Sign in", "Record settings", "Check and fix"}
}

// goStep is pfGo.
func (g *GuestFix) goStep(i int) {
	n := len(g.names())
	if i < 0 {
		i = 0
	}
	if i > n-1 {
		i = n - 1
	}
	if i > 0 && g.modeOff(g.mode()) != "" {
		return
	}
	g.err = ""
	g.step = i
	g.render()
	g.relayout()
}

// render is pfRender: the step shown, the step bar, the cards and the
// footer's one primary button with the reason it waits.
func (g *GuestFix) render() {
	names := g.names()
	if g.step >= len(names) {
		g.step = len(names) - 1
	}
	m, linux := g.mode(), g.os == "linux"
	signed := g.signedIn()
	if linux {
		signed = g.lxSignWhy() == ""
	}
	off := g.modeOff(m)
	for i, p := range g.panes {
		p.Hidden = i != g.step
	}
	for _, w := range g.winOnly {
		w.Base().Hidden = linux
	}
	for _, w := range g.lxOnly {
		w.Base().Hidden = !linux
	}

	// The step bar.
	for len(g.stepper.Steps) > len(names) {
		g.stepper.Steps = g.stepper.Steps[:len(g.stepper.Steps)-1]
	}
	for len(g.stepper.Steps) < len(names) {
		g.stepper.Steps = append(g.stepper.Steps, &ui.WizardStep{})
	}
	var mach string
	for _, x := range gtMachines {
		if x.mode == m {
			mach = x.name
			if linux {
				mach += ", Linux"
			}
		}
	}
	t := g.target()
	sums := []string{mach, "", "", ""}
	if linux {
		sums[1] = strings.TrimSpace(g.lxAddress.Value)
	} else if g.signedIn() && m != "local" {
		sums[1] = t.Label
	}
	for i, st := range g.stepper.Steps {
		st.Name = names[i]
		st.Sum = ""
		dis := (i > 0 && off != "") || (i >= 2 && !signed)
		switch {
		case i == g.step:
			st.State = ui.StepCurrent
		case dis:
			st.State = ui.StepTodo
		case i < g.step:
			st.State = ui.StepDone
			st.Sum = sums[i]
		default:
			st.State = ui.StepOpen
		}
	}

	// The cards.
	g.machines.Selected = -1
	for i, x := range gtMachines {
		why := g.modeOff(x.mode)
		c := g.machines.Choices[i]
		c.Disabled, c.Tooltip, c.Needs = why != "", why, why
		if x.mode == m && why == "" {
			g.machines.Selected = i
		}
	}
	g.osGrid.Selected = 0
	if linux {
		g.osGrid.Selected = 1
	}

	// The footer.
	g.back.Disabled = g.step == 0
	show := g.next
	switch {
	case g.step == 1 && !linux:
		show = g.use
	case g.step == 3 && !linux:
		show = g.statusB
	case g.step == 2 && linux:
		show = g.runB
	}
	for _, b := range []*ui.Button{g.next, g.use, g.statusB, g.runB} {
		b.Hidden = b != show
	}
	why := ""
	g.next.Disabled = false
	switch {
	case g.step == 0:
		why = off
		g.next.Disabled = off != ""
	case g.step == 1 && linux:
		why = g.lxSignWhy()
		g.next.Disabled = why != ""
	case g.step == 1:
		need := ""
		if (m == "direct" || m == "hostdirect") && strings.TrimSpace(g.vmName.Value) == "" {
			need = "Pick or type the VM."
		} else if m == "winrm" && strings.TrimSpace(g.computer.Value) == "" {
			need = "Type the computer's name or address."
		}
		lockedForm := g.locked(m)
		g.use.Disabled = lockedForm || need != ""
		if lockedForm {
			why = "Wait for the running step to finish."
		} else {
			why = need
		}
		g.use.Text = "Sign in and continue"
		if m == "local" {
			g.use.Text = "Use this computer"
		}
	case g.step == 2 && linux:
		why = g.lxWhy
	case g.step == 2:
		why = ""
		if g.result == nil || g.result.Capture == nil {
			why = "Optional: record settings first, or go on."
		}
		// A VM reached through PowerShell Direct already runs on Hyper-V:
		// say which recording the fix-up uses instead of offering a
		// Record settings that cannot work.
		var moved *GtVMChoice
		name := strings.ToLower(strings.TrimSpace(g.vmName.Value))
		for i, x := range g.vms {
			if strings.ToLower(x.Name) == name && rpTime(x.CutOver) != "" {
				moved = &g.vms[i]
			}
		}
		onHv := (m == "direct" || m == "hostdirect") && moved != nil
		g.captureB.Hidden, g.recordNote.Hidden = onHv, !onHv
		if onHv {
			txt := moved.Name + " was already cut over to Hyper-V, so there is nothing to record from it now. "
			if t.Kept != "" {
				from := "before the move"
				if t.KeptSource != "" {
					from = "from " + t.KeptSource
				}
				at := ""
				if t.KeptAt != "" {
					at = strings.Replace(t.KeptAt, "T", " ", 1)
					if len(at) > 16 {
						at = at[:16]
					}
					at = " on " + at
				}
				txt += "The fix-up uses the settings recorded " + from + at + "."
			} else {
				txt += "No recording from before the move is kept for it here; load one if you have it, or go on: Check and fix reads it as it is now."
			}
			g.recordNote.Text = txt
			why = ""
		}
	case g.step == 3:
		g.statusB.Disabled = g.locked("") || (g.needsAdmin() && !g.admin())
		if g.statusB.Disabled {
			if g.needsAdmin() && !g.admin() {
				why = "Run the application as administrator."
			} else {
				why = "Wait for the running step to finish."
			}
		}
	}
	errNow := g.step == 1 && !linux && g.err != ""
	if errNow {
		why = g.err
	}
	g.why.Text = why
	g.why.Tone = ui.ToneMuted
	if errNow {
		g.why.Tone = ui.ToneBad
	}
	g.renderOffline(m, linux)
	g.syncButtons()
	if linux {
		g.lxSyncQuiet()
	}
}

// offlineChoice is pfOfflineChoice: a VM picked from the list (its Hyper-V
// ID is known) on this host or the connected host or cluster.
func (g *GuestFix) offlineChoice(m string) (vm, id, host, why string) {
	n := strings.ToLower(strings.TrimSpace(g.vmName.Value))
	if n == "" {
		return "", "", "", "Pick the VM from the list first."
	}
	for _, x := range g.vms {
		if strings.ToLower(x.Name) == n && x.ID != "" {
			if m == "hostdirect" {
				host = x.Host
				if host == "" {
					host = g.host.Value
				}
			}
			if rb := g.rollbackOf(x.ID); rb != nil && rb.State == "running" {
				why = x.Name + " is being rolled back, so it is not fixed up now."
			}
			return x.Name, x.ID, host, why
		}
	}
	return "", "", "", "Pick the VM from the list, so its Hyper-V ID is known."
}

// renderOffline is pfRenderOffline.
func (g *GuestFix) renderOffline(m string, linux bool) {
	on := g.step == 1 && !linux && (m == "direct" || m == "hostdirect")
	g.offline.Hidden = !on
	var name, id, why string
	if on {
		name, id, _, why = g.offlineChoice(m)
	}
	g.renderFixState(name, id)
	if !on {
		return
	}
	g.offlineB.Disabled = id == "" || why != ""
	g.offlineWhy.Text, g.offlineWhy.Hidden = why, why == ""
}

// fixupOf is the fix-up of the new VM name; with an id, not that of another
// new VM of the same name.
func (g *GuestFix) fixupOf(name, id string) *FixupNow {
	list := g.vm().Fixups
	for i := range list {
		if strings.EqualFold(list[i].VM, name) && (id == "" || list[i].HyperVID == "" || strings.EqualFold(list[i].HyperVID, id)) {
			return &list[i]
		}
	}
	return nil
}

// rollbackOf is rbOfNew: the roll back of the new VM with this Hyper-V ID
// that runs or is done, of its latest cutover.
func (g *GuestFix) rollbackOf(id string) *RBRecord {
	list := g.vm().Rollback.Records
	var newest *RBRecord
	for i := range list {
		if r := &list[i]; id != "" && strings.EqualFold(r.New.ID, id) && (newest == nil || rbTime(r.CutoverAt).After(rbTime(newest.CutoverAt))) {
			newest = r
		}
	}
	if newest == nil || newest.State != "running" && newest.State != "done" {
		return nil
	}
	return newest
}

// rolls says which of the listed VMs are or were rolled back.
func (g *GuestFix) rolls() string {
	s := ""
	for _, c := range g.vms {
		if r := g.rollbackOf(c.ID); r != nil {
			s += c.ID + r.State
		}
	}
	return s
}

// renderFixState is pfRenderFixState: the chosen VM's fix-up while it runs
// and its result, here where it was started (rule 595). The list above says
// the same state.
func (g *GuestFix) renderFixState(name, id string) {
	// A roll back that starts or ends changes what the list says too.
	if s := g.rolls(); s != g.rollSig {
		g.rollSig = s
		g.renderVMs()
	}
	var f *FixupNow
	if name != "" {
		f = g.fixupOf(name, id)
	}
	sig := ""
	if f != nil {
		minute := int64(0)
		if f.State == "waiting" {
			minute = g.now().Unix() / 60
		}
		sig = fmt.Sprintf("%+v %d %s", *f, minute, g.fixSaid)
	}
	if sig == g.fixSig {
		return
	}
	g.fixSig, g.fixState.Hidden, g.fixState.Children = sig, f == nil, nil
	if f == nil {
		return
	}
	kids := fixupFrame(f, g.now(), g.openFold, nil, nil)
	if f.State == "waiting" {
		vm := f.VM
		check := ui.SecondaryButton("Check now", "", nil)
		check.Tooltip = "Asks again now instead of waiting for the next try. Changes nothing."
		check.OnClick = func() {
			check.Disabled = true
			g.fixCheckNow(vm)
		}
		kids = append(kids, ui.HBox(0, check, ui.Spacer()))
		if g.fixSaid != "" {
			kids = append(kids, mvHelp(g.fixSaid))
		}
	}
	g.fixState.Children = kids
	g.renderVMs()
}

// fixCheckNow asks the VM now; the answer is news, which goes away by itself.
func (g *GuestFix) fixCheckNow(vm string) {
	api := g.api
	say := func(text string) {
		g.fixSaid, g.fixSig = text, ""
		g.render()
		g.relayout()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Message string `json:"message"`
		}
		err := api.Post(ctx, "/api/checknow", map[string]any{"kind": "fixup", "name": vm}, &out)
		text := out.Message
		if err != nil {
			text = err.Error()
		} else if text == "" {
			text = "Asking again now."
		}
		g.onUI(func() { say(text) })
		if err == nil {
			time.AfterFunc(newsFor, func() {
				g.onUI(func() {
					if g.fixSaid == text {
						say("")
					}
				})
			})
		}
	}()
}

// openFold opens a fold's content as a right-side drawer (rule 330).
func (g *GuestFix) openFold(title string, body ui.Widget) {
	if g.ctx == nil {
		return
	}
	d := ui.NewDrawer(title, body)
	d.Kind = ui.DrawerFold
	d.Open(g.ctx)
}

// offlineAsk is fxOfflineAsk.
func (g *GuestFix) offlineAsk() {
	name, id, host, _ := g.offlineChoice(g.mode())
	if id == "" || g.ctx == nil {
		return
	}
	openMigrateDialog(g.ctx, g.api, g.onUI, g.relayout, migrateDialog{
		Title: "Fix up " + name + " without an account", Path: "/api/vmware/guest-auto/offline", Field: "confirm", Expected: name,
		Label: "Type the VM's name to confirm", Button: "Fix up without an account",
		Understand: "I understand " + name + " is shut down through Windows once and started again",
		Paras: []string{"Windows in " + name + " is asked to shut down (never turned off). From the Hyper-V host its disk then gets the recorded IP settings and the fix-up as a one-time startup script of its own local Group Policy, and the VM starts again. The script runs as SYSTEM before anyone signs in, puts that policy back as it was, removes itself and reports here.",
			"No account or password is created or changed. A checkpoint is taken first when none is kept. A disk protected by BitLocker cannot be fixed up this way."},
		Body: map[string]any{"vm": name, "hyperVId": id, "host": host},
	})
}

// openIdentity is the hardware identity fold, as a right-side drawer
// (rule 330).
func (g *GuestFix) openIdentity() {
	if g.ctx == nil {
		return
	}
	opts := []ui.Option{{Value: "", Text: "The VM with the same name"}}
	for _, m := range g.vmwareVMs() {
		m := m
		o := ui.Option{Value: m.ID, Text: m.Name}
		if m.BiosUUID == "" {
			o.Text += " (read vCenter again first)"
		}
		if m.BiosUUID != "" && gtIdentityWhy(&m) != "" {
			o.Disabled = true
			o.Text = m.Name + " (its identity cannot carry over to Hyper-V)"
		}
		opts = append(opts, o)
	}
	sel := ui.NewSelect(opts, "", nil)
	sel.Height = 28
	msg := mgStatus()
	if g.identityMsg != "" {
		mgSay(msg, g.identityMsg, g.identityBad)
	}
	var closeFn func()
	keep := ui.SecondaryButton("Keep the old identity…", "", nil)
	keep.Disabled = g.locked("") || strings.TrimSpace(g.vmName.Value) == ""
	if keep.Disabled {
		keep.Tooltip = "Pick or type the Hyper-V VM in Sign in first."
	}
	keep.OnClick = func() {
		name := strings.TrimSpace(g.vmName.Value)
		if name == "" {
			return
		}
		src := (*GtInvVM)(nil)
		if g.inv != nil && g.inv.Inventory != nil {
			for i, m := range g.inv.Inventory.VMs {
				if m.ID == sel.Value && sel.Value != "" {
					src = &g.inv.Inventory.VMs[i]
				}
			}
		}
		var c GtVMChoice
		for _, x := range g.vms {
			if x.Name == name {
				c = x
			}
		}
		srcName := name
		if src != nil {
			srcName = src.Name
		}
		if closeFn != nil {
			closeFn()
		}
		openMigrateDialog(g.ctx, g.api, g.onUI, g.relayout, migrateDialog{
			Title: "Keep " + srcName + "'s identity", Path: "/api/vmware/guest-auto/identity", Field: "confirm", Expected: name,
			Label: "Type the VM's name to confirm", Button: "Keep the old identity",
			Understand: "I understand " + name + " gets the BIOS UUID, serial number and MAC addresses of the old VMware VM " + srcName + ", which must stay off",
			Body:       map[string]any{"vm": name, "id": c.ID, "mode": g.form.Mode, "host": g.host.Value, "sourceId": sel.Value},
			Paras:      []string{"Agents that know a machine by its hardware (RMM, monitoring, ScreenConnect and the like) then see " + name + " as the same machine as " + srcName + ". Nothing runs inside either VM."},
			List: []string{"vSphere is asked now that " + srcName + " is powered off; nothing changes if it is running",
				"the Hyper-V VM " + name + " must be shut down; it gets " + srcName + "'s BIOS UUID and serial number",
				"its adapters named Network Adapter 1, 2 and so on get " + srcName + "'s MAC addresses in the same order",
				"start " + name + " again afterwards in Hyper-V Manager or Failover Cluster Manager"},
			AfterData: func(raw json.RawMessage) {
				var out struct {
					Notes []string `json:"notes"`
				}
				_ = readJSON(raw, &out)
				g.identityMsg, g.identityBad = "Nothing needed changing.", false
				if len(out.Notes) > 0 {
					g.identityMsg = strings.Join(out.Notes, " ")
					for _, n := range out.Notes {
						if strings.Contains(n, "was not given") {
							g.identityBad = true
						}
					}
				}
				g.relayout()
			},
		})
	}
	dr := ui.NewDrawer("Keep the old hardware identity", ui.VBox(10,
		formHelp("RMM, monitoring and remote access agents such as ScreenConnect usually know a machine by its BIOS UUID, serial number and MAC addresses. A new Hyper-V VM gets new ones, so it can show up as a second machine. This gives the VM chosen in Sign in the old VMware VM's values. Nothing runs inside either VM. The new VM must be shut down, and vSphere is asked first that the old VM is off: two machines with one identity must never run at once. Only VMs whose whole identity fits Hyper-V are offered: Hyper-V takes serial numbers of at most 32 characters, and VMware's own have 54, so a VMware VM qualifies only when its serial number was set by hand."),
		formField("Old VMware VM", sel), ui.HBox(0, keep, ui.Spacer()), msg))
	dr.Kind = ui.DrawerFold
	dr.Width = ui.DrawerNarrow
	closeFn = dr.Open(g.ctx)
}

func (g *GuestFix) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (g *GuestFix) Layout(x *ui.Ctx, rc ui.Rect) {
	g.ctx = x
	g.Bounds = rc
	g.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (g *GuestFix) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &g.Node) }

func (g *GuestFix) Event(*ui.Ctx, *ui.Event) bool { return false }
