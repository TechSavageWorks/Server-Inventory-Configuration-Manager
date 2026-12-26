package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// DiskCopy is Build & Move > Receive and send disks (#vmViewDisks, the
// page's renderVmDiskRole, renderVmDiskCopy, renderTransfers, the Send and
// Receive handlers and vmBuildMedia): which computer this is, the Receive
// card (start the receiver, its pairing code, address and thumbprint with
// Copy, pairing requests, the receiver service, Stop, Open folder), the
// Send card (this computer's disks, the receiver's details with Find
// receivers and paste, where each disk goes, options and Send disks), the
// live transfers on both sides, and the receiver media card. It reads
// GET /api/state every 2 s while it shows.
type DiskCopy struct {
	ui.Node
	api API
	// OpenLog opens a VM's log window; "" is the whole log (openVmLog).
	OpenLog func(name string)
	log     *vmToolLog
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// Elevate restarts the application as administrator; nil posts
	// /api/restart-admin itself.
	Elevate func()
	Now     func() time.Time

	ctx  *ui.Ctx
	stop chan struct{}
	st   *DkState
	busy bool

	role     string
	roleSeen bool
	roleGrid *ui.ChoiceGrid

	recvCard, sendCard, mediaCard *ui.Box
	cards                         *equalCols
	// head is what the page shows above the tool: Moving to, the last
	// message and what holds it up.
	head *vmToolHead
	// OpenTool shows the tool that holds a step up.
	OpenTool func(tool string)

	// Receive.
	recvIdle, recvRun                      *ui.Box
	svcRunningNote                         ui.Widget
	folder, port                           *ui.TextField
	firewall, newIdentity, discover        *ui.Checkbox
	recvOptLink                            *ui.LinkButton
	startB                                 *ui.Button
	code, address, thumb, fprint, discNote *ui.Label
	saving, sessions                       *ui.Label
	pairs                                  *ui.Box
	pairKey                                string
	service                                *ui.Checkbox
	serviceNote                            *ui.Label
	serviceBusy                            bool
	copyAllB, stopB, openB                 *ui.Button
	recvStatus                             *ui.Label
	otherRow                               *ui.Box
	other                                  *DkOther
	recvXfer                               *ui.Box
	wasRunning                             *bool

	// Send.
	sendAdmin              ui.Widget
	findB                  *ui.Button
	computer               *ui.Label
	diskBox                *ui.Box
	disks                  []DkDisk
	diskTicks              map[int]*ui.Checkbox
	fields                 *RecvFields
	finder                 *ReceiverFinder
	checkB                 *ui.Button
	recvNote               *ui.Label
	targetBox              *ui.Box
	receiver               *DkReceiverDisks
	targetSel              map[int]*ui.Select
	compress, verify, live *ui.Checkbox
	level                  *ui.Select
	limit                  *ui.TextField
	sendOptLink            *ui.LinkButton
	sendB                  *ui.Button
	sendStatus             *ui.Label
	sendXfer               *ui.Box
	results                *ui.Box
	sendSerial             int64
	recheck                *time.Timer
	recheckGen             int

	// Media.
	mediaTarget *ui.Select
	drivers     *ui.TextField
	mediaB      *ui.Button
	mediaStatus *ui.Label
	mediaAsked  bool
	mediaNote   *ui.Label
}

// DkTransfer is one disk being copied (vmTransfer).
type DkTransfer struct {
	ID               string  `json:"id"`
	Kind             string  `json:"kind"`
	Label            string  `json:"label"`
	Source           string  `json:"source"`
	Target           string  `json:"target"`
	Peer             string  `json:"peer"`
	Size             float64 `json:"size"`
	Pass             int     `json:"pass"`
	Chunks           float64 `json:"chunks"`
	Done             float64 `json:"done"`
	BytesRead        float64 `json:"bytesRead"`
	BytesWritten     float64 `json:"bytesWritten"`
	BytesSent        float64 `json:"bytesSent"`
	Updated          string  `json:"updated"`
	Finished         string  `json:"finished"`
	State            string  `json:"state"`
	Verified         bool    `json:"verified"`
	Error            string  `json:"error"`
	Verifying        bool    `json:"verifying"`
	VerifyBytes      float64 `json:"verifyBytes"`
	VerifyTotalBytes float64 `json:"verifyTotalBytes"`
	Percent          float64 `json:"percent"`
	BytesPerSecond   float64 `json:"bytesPerSecond"`
	EtaSeconds       float64 `json:"etaSeconds"`
}

// DkPair is a sender asking to pair (vmPairRequest).
type DkPair struct {
	ID       string `json:"id"`
	Computer string `json:"computer"`
	Address  string `json:"address"`
	Check    string `json:"check"`
}

// DkReceiver is vmReceiverState.
type DkReceiver struct {
	Running          bool         `json:"running"`
	Port             int          `json:"port"`
	Code             string       `json:"code"`
	Thumbprint       string       `json:"thumbprint"`
	Folder           string       `json:"folder"`
	Addresses        []string     `json:"addresses"`
	Sessions         int          `json:"sessions"`
	Firewall         bool         `json:"firewall"`
	Message          string       `json:"message"`
	DefaultFolder    string       `json:"defaultFolder"`
	FreeBytes        float64      `json:"freeBytes"`
	Transfers        []DkTransfer `json:"transfers"`
	Fingerprint      string       `json:"fingerprint"`
	Discoverable     *bool        `json:"discoverable"`
	PairRequests     []DkPair     `json:"pairRequests"`
	ServiceInstalled bool         `json:"serviceInstalled"`
	ServiceRunning   bool         `json:"serviceRunning"`
	AgentInstalled   bool         `json:"agentInstalled"`
	AgentRunning     bool         `json:"agentRunning"`
}

// DkSendResult is one disk's send result (vmAgentSendResult).
type DkSendResult struct {
	Disk         int     `json:"disk"`
	Name         string  `json:"name"`
	BytesRead    float64 `json:"bytesRead"`
	BytesWritten float64 `json:"bytesWritten"`
	Verified     bool    `json:"verified"`
	Passes       int     `json:"passes"`
	Shadowed     int     `json:"shadowed"`
	BytesSent    float64 `json:"bytesSent"`
	Error        string  `json:"error"`
}

// DkVMware is the part of vmwareStateResponse this tool reads.
type DkVMware struct {
	Running bool   `json:"running"`
	Action  string `json:"action"`
	// CancelRequested and Logs feed the card's Log and Stop (vmtoollog.go).
	CancelRequested bool           `json:"cancelRequested"`
	Logs            []VmLogLine    `json:"logs"`
	Transfers       []DkTransfer   `json:"transfers"`
	Send            []DkSendResult `json:"send"`
	SendSerial      int64          `json:"sendSerial"`
	SendError       string         `json:"sendError"`
	Receiver        DkReceiver     `json:"receiver"`
	Target          *struct {
		MediaPath string `json:"mediaPath"`
		Message   string `json:"message"`
		Failed    bool   `json:"failed"`
	} `json:"target"`
}

// DkState is the part of GET /api/state this tool reads.
type DkState struct {
	ComputerName    string   `json:"computerName"`
	IsAdministrator bool     `json:"isAdministrator"`
	VMware          DkVMware `json:"vmware"`
	Migrate         *struct {
		Running bool `json:"running"`
	} `json:"migrate"`
	Convert struct {
		Running bool `json:"running"`
	} `json:"convert"`
	Restore struct {
		Status string `json:"status"`
	} `json:"restore"`
}

// DkDisk is one disk of this computer (vmAgentDiskInfo).
type DkDisk struct {
	Number  int     `json:"number"`
	Size    float64 `json:"size"`
	System  bool    `json:"system"`
	Volumes []struct {
		Mounts     []string `json:"mounts"`
		FileSystem string   `json:"fileSystem"`
		Length     float64  `json:"length"`
	} `json:"volumes"`
}

// DkReceiverDisks is receiverdisks' answer: a folder for VHDX files and the
// new machine's disks.
type DkReceiverDisks struct {
	Folder bool `json:"folder"`
	Disks  []struct {
		Name      string  `json:"name"`
		Label     string  `json:"label"`
		Size      float64 `json:"size"`
		Overwrite bool    `json:"overwrite"`
	} `json:"disks"`
}

// DkOther is a copy of this application that holds the receiver's port.
type DkOther struct {
	PID  int `json:"pid"`
	Port int `json:"port"`
}

const dkHelp = "Every copy, whether from Move VMs, Replicate servers or Send here, goes to a receiver on the new machine. On a Hyper-V host or any Windows computer, start Receive here: each disk is saved as a VHDX file. A new HyperCore, Nutanix, Proxmox or physical machine boots receiver media instead and writes each disk straight onto its own disks. Send copies the disks of the computer it runs on by hand, for one machine without the replication agent; sending again later sends only what changed. To keep servers in sync until a scheduled cutover, use Replicate servers; to move a VMware or Hyper-V VM with nothing installed in it, use Move VMs."

// NewDiskCopy builds the tool; Start reads the state.
func NewDiskCopy(api API) *DiskCopy {
	d := &DiskCopy{api: api, Now: time.Now, sendSerial: -1, diskTicks: map[int]*ui.Checkbox{}, targetSel: map[int]*ui.Select{}}
	d.roleGrid = ui.NewChoiceGrid(&ui.Choice{Title: "The machine being moved", Desc: "Send its disks"},
		&ui.Choice{Title: "The computer receiving the disks", Desc: "Usually the new Hyper-V host"})
	d.roleGrid.OnPick = func(i int) { d.SetRole([]string{"send", "receive"}[i]) }
	// .vm-role-pick: the question and its two cards in one row. The gap
	// grows with the window, so the least width leaves room for it.
	d.roleGrid.Pair, d.roleGrid.MinW = true, 196
	ask := bodyText("Which computer is this?", 12, ui.WeightBold, "#1b2942")
	ask.Wrap = false
	d.roleGrid.MaxW = 405.6
	rolePick := ui.HBox(6, ask, grow(d.roleGrid))
	rolePick.Align = ui.AlignCenter
	d.buildReceive()
	d.buildSend()
	d.buildMedia()
	d.cards = newEqualCols(2, 7)
	d.cards.Top = true
	d.cards.Children = []ui.Widget{d.recvCard, d.sendCard}
	d.log = newVMToolLog(api, d.onUI, d.relayout, func() *ui.Ctx { return d.ctx })
	d.log.OpenWhole = func() {
		if d.OpenLog != nil {
			d.OpenLog("")
		}
	}
	d.head = newVMToolHead(api, "diskcopy", d.onUI, d.relayout)
	d.head.OpenTool = func(tool string) {
		if d.OpenTool != nil {
			d.OpenTool(tool)
		}
	}
	sc := ui.NewScroll(ui.VBox(7, rolePick, d.cards, d.mediaCard, d.log.Link))
	sc.Grow = 1
	card := ui.NewToolCard("Receive and send disks", d.openAbout, d.head.Message, d.head.Busy, sc)
	card.AddHead(d.head.Target)
	card.SetFoot(d.log.Bar)
	card.Grow = 1
	d.Children = []ui.Widget{card}
	d.Grow = 1
	d.sync()
	return d
}

func (d *DiskCopy) onUI(fn func()) {
	if d.Post != nil {
		d.Post(fn)
	} else {
		fn()
	}
}

func (d *DiskCopy) relayout() {
	if d.Relayout != nil {
		d.Relayout()
	} else if d.ctx != nil && d.ctx.UI != nil {
		d.ctx.UI.Layout()
	}
}

// Start reads the state now and every 2 seconds until Stop.
func (d *DiskCopy) Start() {
	if d.stop != nil {
		return
	}
	d.stop = make(chan struct{})
	stop := d.stop
	go func() {
		for {
			d.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (d *DiskCopy) Stop() {
	if d.stop != nil {
		close(d.stop)
		d.stop = nil
	}
}

func (d *DiskCopy) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := d.api.Get(ctx, "/api/state", &raw); err != nil {
		return
	}
	var st DkState
	if json.Unmarshal(raw, &st) != nil {
		return
	}
	d.onUI(func() {
		d.st = &st
		d.head.sync(raw, d.busy)
		d.sync()
		d.relayout()
	})
}

// SetRole is setVmDiskRole: picking the chosen card again shows both.
func (d *DiskCopy) SetRole(role string) {
	d.roleSeen = true
	if d.role == role {
		d.role = ""
	} else {
		d.role = role
	}
	d.sync()
	d.relayout()
}

// ShowReceive is vmOpenReceiverSetup: the Receive card on its own.
func (d *DiskCopy) ShowReceive() {
	d.role, d.roleSeen = "receive", true
	d.sync()
	d.relayout()
}

func (d *DiskCopy) vm() DkVMware {
	if d.st == nil {
		return DkVMware{}
	}
	return d.st.VMware
}

// locked is vmLocked: this tool or another is busy.
func (d *DiskCopy) locked() bool {
	if d.busy || d.st == nil {
		return d.busy
	}
	s := d.st
	return s.VMware.Running || (s.Migrate != nil && s.Migrate.Running) || s.Convert.Running || s.Restore.Status == "running"
}

func (d *DiskCopy) admin() bool { return d.st != nil && d.st.IsAdministrator }

// post is vmPost: one request at a time, a refusal in status.
func (d *DiskCopy) post(path string, body any, status *ui.Label, done func(error, json.RawMessage)) {
	if d.busy {
		return
	}
	d.busy = true
	if status != nil {
		mgSay(status, "", false)
	}
	d.sync()
	api := d.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, path, body, &raw)
		d.onUI(func() {
			d.busy = false
			if err != nil && status != nil {
				mgSay(status, err.Error(), true)
			}
			if done != nil {
				done(err, raw)
			}
			d.sync()
			d.relayout()
		})
		d.load()
	}()
}

func (d *DiskCopy) copyText(text string, b *ui.LinkButton) {
	label := b.Text
	ok := d.ctx != nil && d.ctx.Host != nil && d.ctx.Host.SetClipboardText(text)
	if ok {
		b.Text = "Copied"
	} else {
		b.Text = "Copy failed: select the text"
	}
	d.relayout()
	go func() {
		time.Sleep(1600 * time.Millisecond)
		d.onUI(func() { b.Text = label; d.relayout() })
	}()
}

func (d *DiskCopy) copyAll() {
	b := d.copyAllB
	label := b.Text
	if d.ctx != nil && d.ctx.Host != nil && d.ctx.Host.SetClipboardText(d.details("all")) {
		b.Text = "Copied"
	} else {
		b.Text = "Copy failed: select the text"
	}
	d.relayout()
	go func() {
		time.Sleep(1600 * time.Millisecond)
		d.onUI(func() { b.Text = label; d.relayout() })
	}()
}

// dkKV is .vm-kv: a label column and its value.
func dkKV(label string, value ...ui.Widget) ui.Widget {
	k := ui.Text(label, 12, ui.WeightSemibold, ui.ToneMuted)
	k.FixedW = 160
	v := ui.HBox(8, value...)
	v.Align, v.Wrap = ui.AlignCenter, true
	r := ui.HBox(8, k, grow(v))
	r.Align = ui.AlignStart
	return r
}

func dkCard(title string, kids ...ui.Widget) *ui.Box {
	return mgCard(title, kids...).(*ui.Box)
}

func (d *DiskCopy) buildReceive() {
	d.svcRunningNote = warnAlert("This computer is receiving through the receiver service, which keeps receiving while the application is closed and after a restart. Run the application as administrator to see its transfers and pairing requests here.")
	d.folder = formInput("", 0)
	d.folder.Height = 28
	fb := PathBrowse(d.api, d.Post, d.folder, nil, PathPick{Title: "Choose the folder on this computer for the received disks. It needs room for every disk."})
	frow := upTo(520, d.folder, fb)
	d.port = formInput("", 120)
	d.port.SetValue("44380")
	d.firewall = ui.NewCheckbox("Allow this port through Windows Firewall while receiving", true, nil)
	d.newIdentity = ui.NewCheckbox("Make a new pairing code and certificate", false, nil)
	d.newIdentity.Tooltip = "Senders and replication jobs then need the new ones."
	d.discover = ui.NewCheckbox("Let senders on this network find this receiver", true, nil)
	d.discover.Tooltip = "They still need your approval here, or the pairing code."
	d.recvOptLink = foldLink("Options", d.openRecvOptions)
	d.startB = ui.PrimaryButton("Start receiving", d.startReceiving)
	d.recvIdle = ui.VBox(8, d.svcRunningNote, cardField("Save received disks in", frow), ui.HBox(0, d.recvOptLink, ui.Spacer()), ui.HBox(0, d.startB, ui.Spacer()))

	// .vm-receive-code: a tinted box with the code in large Consolas.
	d.code = ui.Text("", 20, ui.WeightBold, ui.ToneText)
	d.code.Mono, d.code.Spacing = true, 1.2
	d.address, d.thumb, d.fprint = ui.Text("", 12, ui.WeightNormal, ui.ToneText), ui.Text("", 11, ui.WeightNormal, ui.ToneText), ui.Text("", 11, ui.WeightNormal, ui.ToneText)
	d.address.Wrap, d.thumb.Wrap, d.fprint.Wrap = true, true, true
	d.thumb.Mono, d.fprint.Mono = true, true
	d.discNote = formHelp("")
	d.saving, d.sessions = ffWrap(""), ffWrap("")
	copyB := func(what string) *ui.LinkButton {
		var b *ui.LinkButton
		b = ui.NewLinkButton("Copy", func() { d.copyText(d.details(what), b) })
		b.Tooltip = "Copy the " + what
		return b
	}
	codeLine := ui.HBox(10, d.code, copyB("code"), ui.Spacer())
	codeLine.Align = ui.AlignCenter
	codeRow := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	codeRow.Children = []ui.Widget{ui.VBox(4, ui.Text("Pairing code", 12, ui.WeightSemibold, ui.ToneMuted), codeLine)}
	d.pairs = ui.VBox(8)
	d.service = ui.NewCheckbox("Keep receiving after a reboot and while this application is closed", false, d.toggleService)
	d.service.Tooltip = "Installs a Windows service on this computer only. This window still receives while it is open; when the application closes, or Windows restarts, the service receives with the same folder, port, certificate and pairing code, so replication jobs carry on. Untick to remove the service, its firewall rules and its folders."
	d.serviceNote = formHelp("")
	d.copyAllB = ui.SecondaryButton("Copy all connection details", "", nil)
	d.copyAllB.OnClick = func() { d.copyAll() }
	d.stopB = ui.SecondaryButton("Stop receiving", "", func() {
		d.post("/api/vmware/receiver", map[string]any{"action": "stop"}, d.recvStatus, func(err error, _ json.RawMessage) {
			if err == nil {
				mgSay(d.recvStatus, "Stopped. Senders resume where they stopped when it starts again.", false)
			}
		})
	})
	d.openB = ui.SecondaryButton("Open folder", "", func() { d.post("/api/open", map[string]any{"kind": "receivefolder"}, d.recvStatus, nil) })
	paste := formHelp("Paste all three where the copy starts: Send, a replication job or a VM's Move section. They stay the same across restarts.")
	paste.Tooltip = "Copy all three at once and paste them into the receiver address box where the copy is started: Send, a replication job or a VM's Move section. The code and certificate stay the same when the receiver restarts, and a receiver left running starts again by itself when this application opens (after a restart or an update), so jobs carry on; tick Make a new pairing code and certificate before starting to change them."
	btns := ui.HBox(8, d.copyAllB, d.stopB, d.openB, ui.Spacer())
	btns.Wrap = true
	d.recvRun = ui.VBox(8, codeRow,
		dkKV("Address", d.address, copyB("address")),
		dkKV("Certificate thumbprint", d.thumb, copyB("thumbprint")),
		dkKV("Fingerprint", d.fprint),
		dkKV("", d.discNote),
		dkKV("Saving in", d.saving),
		dkKV("Connected senders", d.sessions),
		d.pairs, paste, d.service, d.serviceNote, btns)
	d.recvStatus = mgStatus()
	closeOther := ui.SecondaryButton("Close the other copy and start receiving", "", d.closeOther)
	d.otherRow = ui.HBox(0, closeOther, ui.Spacer())
	d.otherRow.Hidden = true
	d.recvXfer = ui.VBox(8)
	d.recvCard = dkCard("Receive: run on the computer receiving the disks", d.recvIdle, d.recvRun, d.recvStatus, d.otherRow, d.recvXfer)
}

func (d *DiskCopy) buildSend() {
	adminTxt := ui.Text("Run the application as administrator to read this computer's disks.", 12.5, ui.WeightSemibold, ui.ToneText)
	adminTxt.Wrap = true
	restart := ui.SecondaryButton("Restart as administrator", "", d.elevate)
	nb := mgDangerBox(adminTxt, ui.HBox(0, restart, ui.Spacer()))
	d.sendAdmin = nb
	d.findB = ui.SecondaryButton("Find disks", "", d.findDisks)
	d.computer = formHelp("")
	find := ui.HBox(10, d.findB, d.computer, ui.Spacer())
	find.Align = ui.AlignCenter
	d.diskBox = ui.VBox(6)
	d.fields = NewRecvFields()
	d.fields.Address.Placeholder = "Paste the copied connection details, or type hv01.example.com"
	d.fields.Address.Tooltip = "As shown in its Receive panel: name or address, with :port if not 44380."
	d.fields.Thumb.Placeholder, d.fields.Code.Placeholder = "", ""
	d.fields.Changed = d.receiverChanged
	d.fields.AcceptPaste(d.api, d.onUI)
	d.finder = NewReceiverFinder(d.api, d.onUI, d.relayout, d.fields)
	d.finder.DisksOnly = true
	d.checkB = ui.SecondaryButton("Check receiver", "", d.checkReceiver)
	d.recvNote = formHelp("Shows where each disk goes: a VHDX file, or a disk of the new VM or server.")
	check := ui.HBox(10, d.checkB, grow(d.recvNote))
	check.Align = ui.AlignCenter
	d.targetBox = ui.VBox(8)
	d.compress = ui.NewCheckbox("Compress data on the network", true, nil)
	d.level = ui.NewSelect([]ui.Option{{Value: "", Text: "Fast: least processor time"}, {Value: "normal", Text: "Normal: smaller on slow links"}, {Value: "best", Text: "Best: smallest, for slow WAN links"}}, "", nil)
	d.level.Height = 28
	d.limit = formInput("", 120)
	d.limit.SetValue("0")
	d.verify = ui.NewCheckbox("Check every disk against its recorded hashes when it is done", true, nil)
	d.live = ui.NewCheckbox("Copy volumes as they are if Volume Shadow Copy is unavailable (may be inconsistent)", false, nil)
	d.live.Wrap = true
	d.sendOptLink = foldLink("Options", d.openSendOptions)
	d.sendB = ui.PrimaryButton("Send disks", d.send)
	d.sendStatus = mgStatus()
	d.sendXfer = ui.VBox(8)
	d.results = ui.VBox(4)
	d.sendCard = dkCard("Send: run inside the machine being moved", d.sendAdmin, find, d.diskBox,
		boxField("Receiving computer", d.fields.Address), d.finder.Widget(),
		boxField("Certificate thumbprint", d.fields.Thumb), boxField("Pairing code", d.fields.Code),
		check, d.targetBox, ui.HBox(0, d.sendOptLink, ui.Spacer()), ui.HBox(0, d.sendB, ui.Spacer()), d.sendStatus, d.sendXfer, d.results)
}

func (d *DiskCopy) buildMedia() {
	help := formHelp("A Windows PE ISO the new machine boots to receive its disks, built with the Windows ADK on this computer.")
	help.Tooltip = "Builds a Windows PE ISO with this program as the receiver, using the Windows ADK and its Windows PE add-on on this computer. Boot the new machine from it: the receiver takes every blank disk and shows its address, thumbprint and pairing code on the console. Add the drivers the new machine needs to see its disks and network, such as the VirtIO drivers (virtio-win) for HyperCore, Nutanix and Proxmox, or the server vendor's storage and network drivers."
	d.mediaTarget = ui.NewSelect([]ui.Option{{Value: "scale", Text: "Scale Computing HyperCore"}, {Value: "nutanix", Text: "Nutanix AHV"}, {Value: "proxmox", Text: "Proxmox VE (KVM)"}, {Value: "physical", Text: "Physical server"}}, "scale", nil)
	d.mediaTarget.Height = 28
	d.drivers = formInput(`D:\virtio-win\amd64\2k22`, 0)
	d.drivers.Height = 28
	browse := ui.SecondaryButton("Browse…", "", nil)
	browse.Tooltip = `Choose a drivers folder to add, for example D:\virtio-win\amd64\2k22. Each Browse adds one more folder.`
	// Each Browse adds one more folder (data-browse-append).
	pick := formInput("", 0)
	pick.OnChange = func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		cur := strings.TrimRight(strings.TrimSpace(d.drivers.Value), ";")
		if cur != "" {
			cur += ";"
		}
		d.drivers.SetValue(cur + v)
		d.relayout()
	}
	pb := PathBrowse(d.api, d.Post, pick, nil, PathPick{Title: "Choose a drivers folder to add"})
	browse.OnClick = pb.OnClick
	drow := upTo(520, d.drivers, browse)
	two := newEqualCols(2, 7)
	two.Top = true
	two.Children = []ui.Widget{boxField("The new machine runs on", d.mediaTarget), cardField("Driver folders (separate with ;)", drow)}
	d.mediaB = ui.SecondaryButton("Build receiver media", "", d.buildISO)
	d.mediaNote = formHelp("Runs on this computer. To have the VM created and started for you, use Move VMs instead.")
	row := ui.HBox(10, d.mediaB, grow(d.mediaNote))
	row.Align = ui.AlignCenter
	d.mediaStatus = mgStatus()
	d.mediaCard = dkCard("Receiver media: for a new HyperCore, Nutanix AHV, Proxmox VE or physical machine", help, two, row, d.mediaStatus)
}

func (d *DiskCopy) openAbout() {
	if d.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Receive and send disks", aboutBox("diskcopy", formHelp(dkHelp)))
	dr.Kind = ui.DrawerFold
	dr.Open(d.ctx)
}

// openRecvOptions is the Receive card's Options fold as a right-side
// drawer (rule 330); the boxes keep their values when it closes.
func (d *DiskCopy) openRecvOptions() {
	if d.ctx == nil {
		return
	}
	dr := ui.NewDrawer("Receive options", ui.VBox(10, cardField("Port", d.port), d.firewall, d.newIdentity, d.discover))
	dr.Kind, dr.Width = ui.DrawerFold, ui.DrawerNarrow
	dr.Open(d.ctx)
}

func (d *DiskCopy) openSendOptions() {
	if d.ctx == nil {
		return
	}
	comp := ui.HBox(10, d.compress, d.level)
	comp.Align, comp.Wrap = ui.AlignCenter, true
	dr := ui.NewDrawer("Send options", ui.VBox(10, comp, cardField("Bandwidth limit in Mbps (0 for no limit)", d.limit), d.verify, d.live))
	dr.Kind, dr.Width = ui.DrawerFold, ui.DrawerNarrow
	dr.Open(d.ctx)
}

// details is vmReceiverDetails for Copy and Copy all.
func (d *DiskCopy) details(what string) string {
	r := d.vm().Receiver
	var addrs []string
	for _, a := range r.Addresses {
		if strings.Contains(a, ":") {
			a = "[" + a + "]"
		}
		addrs = append(addrs, a)
	}
	port := r.Port
	if port == 0 {
		port = 44380
	}
	p := fmt.Sprintf(":%d", port)
	first := ""
	if d.st != nil {
		first = d.st.ComputerName
	}
	if len(addrs) > 0 {
		first = addrs[0]
	}
	address := first + p
	var others []string
	for _, a := range addrsAfter(addrs) {
		others = append(others, a+p)
	}
	switch what {
	case "code":
		return r.Code
	case "address":
		return address
	case "thumbprint":
		return r.Thumbprint
	}
	t := "Receiver: " + address
	if len(others) > 0 {
		t += "\r\nOther addresses: " + strings.Join(others, ", ")
	}
	return t + "\r\nThumbprint: " + r.Thumbprint + "\r\nPairing code: " + r.Code
}

func addrsAfter(a []string) []string {
	if len(a) < 2 {
		return nil
	}
	return a[1:]
}

var dkPortRe = regexp.MustCompile(`^[0-9]{1,5}$`)

// startReceiving is startVmReceiver.
func (d *DiskCopy) startReceiving() {
	port := strings.TrimSpace(d.port.Value)
	if port != "" && !dkPortRe.MatchString(port) {
		mgSay(d.recvStatus, "Type the port as a number, such as 44380.", true)
		d.relayout()
		return
	}
	n := 0
	fmt.Sscan(port, &n)
	d.other, d.otherRow.Hidden = nil, true
	body := map[string]any{"action": "start", "folder": strings.TrimSpace(d.folder.Value), "port": n, "firewall": d.firewall.Checked, "discoverable": d.discover.Checked, "newIdentity": d.newIdentity.Checked}
	d.post("/api/vmware/receiver", body, d.recvStatus, func(err error, raw json.RawMessage) {
		if err == nil {
			d.newIdentity.Checked = false
			return
		}
		// A copy of this application left running still holds the port:
		// offer to close exactly that process.
		var out struct {
			OtherInstance *DkOther `json:"otherInstance"`
		}
		if json.Unmarshal(raw, &out) == nil && out.OtherInstance != nil && out.OtherInstance.PID != 0 {
			d.other, d.otherRow.Hidden = out.OtherInstance, false
		}
	})
}

func (d *DiskCopy) closeOther() {
	o := d.other
	if o == nil {
		return
	}
	d.post("/api/vmware/receiver", map[string]any{"action": "close-other", "pid": o.PID, "port": o.Port}, d.recvStatus, func(err error, _ json.RawMessage) {
		if err != nil {
			return
		}
		d.other, d.otherRow.Hidden = nil, true
		d.onUI(d.startReceiving)
	})
}

func (d *DiskCopy) toggleService(on bool) {
	d.serviceBusy = true
	d.service.Disabled = true
	if on {
		mgSay(d.recvStatus, "Setting up the receiver service…", false)
	} else {
		mgSay(d.recvStatus, "Removing the receiver service…", false)
	}
	action := "service-off"
	if on {
		action = "service-on"
	}
	d.busy = false
	d.post("/api/vmware/receiver", map[string]any{"action": action}, d.recvStatus, func(err error, _ json.RawMessage) {
		d.serviceBusy = false
		if err != nil {
			d.service.Checked = !on
			return
		}
		if on {
			mgSay(d.recvStatus, "The receiver service is set up. It takes over when the application closes and starts with Windows.", false)
		} else {
			mgSay(d.recvStatus, "The receiver service was removed. This computer receives only while the application is open.", false)
		}
	})
}

func (d *DiskCopy) elevate() {
	if d.Elevate != nil {
		d.Elevate()
		return
	}
	d.post("/api/restart-admin", map[string]any{}, d.sendStatus, nil)
}

// findDisks is findVmSendDisks.
func (d *DiskCopy) findDisks() {
	d.post("/api/vmware/agent/disks", map[string]any{}, d.sendStatus, func(err error, raw json.RawMessage) {
		if err != nil {
			return
		}
		var out struct {
			Computer string   `json:"computer"`
			Disks    []DkDisk `json:"disks"`
		}
		if json.Unmarshal(raw, &out) != nil {
			return
		}
		d.disks = out.Disks
		if d.disks == nil {
			d.disks = []DkDisk{}
		}
		d.computer.Text = ""
		if out.Computer != "" {
			d.computer.Text = "Disks of " + out.Computer
		}
		d.renderDisks()
		d.renderTargets()
	})
}

// renderDisks is renderVmSendDisks: every disk starts ticked.
func (d *DiskCopy) renderDisks() {
	d.diskBox.Children = nil
	d.diskTicks = map[int]*ui.Checkbox{}
	if d.disks == nil {
		return
	}
	if len(d.disks) == 0 {
		d.diskBox.Children = []ui.Widget{formHelp("No disks were found.")}
		return
	}
	for _, x := range d.disks {
		var vols []string
		for _, v := range x.Volumes {
			m := strings.Join(v.Mounts, " ")
			if m == "" {
				m = "no drive letter"
			}
			if v.FileSystem != "" {
				m += " " + v.FileSystem
			}
			vols = append(vols, m+" "+formatBytesShort(v.Length))
		}
		t := fmt.Sprintf("Disk %d, %s", x.Number, formatBytesShort(x.Size))
		if x.System {
			t += " (Windows)"
		}
		if len(vols) > 0 {
			t += ": " + strings.Join(vols, "; ")
		} else {
			t += ": no volumes"
		}
		c := ui.NewCheckbox(t, true, func(bool) { d.renderTargets(); d.sync(); d.relayout() })
		c.Wrap = true
		d.diskTicks[x.Number] = c
		d.diskBox.Children = append(d.diskBox.Children, c)
	}
}

func (d *DiskCopy) chosen() []int {
	var out []int
	for _, x := range d.disks {
		if c := d.diskTicks[x.Number]; c != nil && c.Checked {
			out = append(out, x.Number)
		}
	}
	return out
}

// renderTargets is renderVmSendTargets: each ticked disk's destination,
// keeping a choice already made.
func (d *DiskCopy) renderTargets() {
	prev := map[int]string{}
	for n, s := range d.targetSel {
		prev[n] = s.Value
	}
	d.targetSel = map[int]*ui.Select{}
	d.targetBox.Children = nil
	r := d.receiver
	if r == nil {
		return
	}
	if !r.Folder && len(r.Disks) == 0 {
		d.targetBox.Children = []ui.Widget{formHelp("This receiver has no folder and no disks to write.")}
		return
	}
	for i, n := range d.chosen() {
		var opts []ui.Option
		if r.Folder {
			opts = append(opts, ui.Option{Value: "vhdx", Text: "A VHDX file on the receiver"})
		}
		for _, x := range r.Disks {
			label := x.Label
			if label == "" {
				label = "disk"
			}
			t := x.Name + ": " + label + ", " + formatBytesShort(x.Size)
			if x.Overwrite {
				t += " (will be overwritten)"
			}
			opts = append(opts, ui.Option{Value: x.Name, Text: t})
		}
		val := ""
		if len(opts) > 0 {
			val = opts[0].Value
		}
		if p, ok := prev[n]; ok && dkHasOption(opts, p) {
			val = p
		} else if !r.Folder && i < len(r.Disks) {
			val = r.Disks[i].Name
		}
		s := ui.NewSelect(opts, val, nil)
		s.Height = 28
		d.targetSel[n] = s
		d.targetBox.Children = append(d.targetBox.Children, cardField(fmt.Sprintf("Disk %d goes to", n), s))
	}
}

func dkHasOption(opts []ui.Option, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

// receiverChanged is the details' input handler: a filled set is checked
// again after a short pause; a changed one forgets the last check.
func (d *DiskCopy) receiverChanged() {
	had := d.receiver != nil
	if had {
		d.receiver = nil
		d.renderTargets()
	}
	d.recheckGen++
	gen := d.recheckGen
	a, t, c := d.fields.Values()
	if receiverReady(a, t, c) {
		d.recvNote.Text = "Checking the receiver…"
		go func() {
			time.Sleep(600 * time.Millisecond)
			d.onUI(func() {
				if gen == d.recheckGen && !d.checkB.Disabled {
					d.checkReceiver()
				}
			})
		}()
	} else if had {
		d.recvNote.Text = "The receiver's details changed. Fill in its address, thumbprint and pairing code to check it again."
	}
	d.sync()
	d.relayout()
}

// checkReceiver is checkVmSendReceiver.
func (d *DiskCopy) checkReceiver() {
	a, t, c := d.fields.Values()
	d.post("/api/vmware/agent/receiverdisks", map[string]any{"address": a, "thumbprint": t, "code": c}, d.sendStatus, func(err error, raw json.RawMessage) {
		if err != nil {
			return
		}
		var r DkReceiverDisks
		if json.Unmarshal(raw, &r) != nil {
			return
		}
		d.receiver = &r
		var parts string
		if r.Folder {
			parts = "Saves VHDX files"
		}
		if r.Folder && len(r.Disks) > 0 {
			parts += " and writes "
		}
		if len(r.Disks) > 0 {
			if !r.Folder {
				parts += "Writes "
			}
			parts += plural(len(r.Disks), "disk") + " of the new VM or server"
		}
		d.recvNote.Text = parts + "."
		d.renderTargets()
	})
}

var dkLimitRe = regexp.MustCompile(`^[0-9]{1,6}$`)

// send is startVmSend.
func (d *DiskCopy) send() {
	disks := d.chosen()
	a, t, c := d.fields.Values()
	if len(t) != 64 {
		mgSay(d.sendStatus, "Type the certificate thumbprint the receiving computer shows (64 hexadecimal digits; colons and spaces are fine).", true)
		d.relayout()
		return
	}
	if len(strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(c)) != 20 {
		mgSay(d.sendStatus, "Type the 20-character pairing code the receiving computer shows.", true)
		d.relayout()
		return
	}
	limit := strings.TrimSpace(d.limit.Value)
	if limit == "" {
		limit = "0"
	}
	if !dkLimitRe.MatchString(limit) {
		mgSay(d.sendStatus, "Type the bandwidth limit as a number of megabits per second, or 0 for no limit.", true)
		d.relayout()
		return
	}
	n := 0
	fmt.Sscan(limit, &n)
	targets := map[string]string{}
	for k, s := range d.targetSel {
		targets[fmt.Sprint(k)] = s.Value
	}
	if disks == nil {
		disks = []int{}
	}
	body := map[string]any{"disks": disks, "address": a, "thumbprint": t, "code": c, "verify": d.verify.Checked, "allowLive": d.live.Checked,
		"targets": targets, "compress": d.compress.Checked, "compressLevel": d.level.Value, "limitMbps": n}
	d.post("/api/vmware/agent/send", body, d.sendStatus, func(err error, _ json.RawMessage) {
		if err != nil {
			return
		}
		if d.st != nil {
			d.st.VMware.Running, d.st.VMware.Action = true, "send"
		}
		mgSay(d.sendStatus, "Sending. Volume shadow copies are taken first, then each disk is sent.", false)
	})
}

// buildISO is vmBuildMedia.
func (d *DiskCopy) buildISO() {
	var drivers []string
	for _, p := range regexp.MustCompile(`[;\r\n]+`).Split(d.drivers.Value, -1) {
		if p = strings.TrimSpace(p); p != "" {
			drivers = append(drivers, p)
		}
	}
	if drivers == nil {
		drivers = []string{}
	}
	mgSay(d.mediaStatus, "", false)
	d.post("/api/vmware/target/media", map[string]any{"target": d.mediaTarget.Value, "drivers": drivers}, d.mediaStatus, func(err error, _ json.RawMessage) {
		if err == nil {
			d.mediaAsked = true
			if d.st != nil {
				d.st.VMware.Running, d.st.VMware.Action = true, "media"
			}
		}
	})
}

// pairBox is renderVmPairRequests' one request.
func (d *DiskCopy) pairBox(p DkPair) ui.Widget {
	head := ui.Text(p.Computer+" ("+p.Address+") asks to send disks here", 12.5, ui.WeightSemibold, ui.ToneText)
	head.Wrap = true
	check := ui.Text(p.Check, 14, ui.WeightBold, ui.ToneAccent)
	line := ui.HBox(8, formHelp("Allow it only if the sender shows this check number:"), check)
	line.Align = ui.AlignCenter
	var allow, deny *ui.Button
	answer := func(ok bool) {
		allow.Disabled, deny.Disabled = true, true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := d.api.Post(ctx, "/api/vmware/receiver/pair", map[string]any{"id": p.ID, "allow": ok}, nil)
			d.onUI(func() {
				if err != nil {
					mgSay(d.recvStatus, err.Error(), true)
				}
				d.pairKey = ""
				d.relayout()
			})
			d.load()
		}()
	}
	allow = ui.PrimaryButton("Allow", func() { answer(true) })
	deny = ui.SecondaryButton("Deny", "", func() { answer(false) })
	nb := &NoteBox{Fill: ui.Hex("#fff8e6"), Line: ui.Hex("#f0d08a"), Pad: ui.Uniform(10)}
	nb.Children = []ui.Widget{ui.VBox(6, head, line, ui.HBox(8, allow, deny, ui.Spacer()))}
	return nb
}

// sync is renderVmDiskRole, renderVmDiskCopy, renderVmMedia and
// syncVmDiskButtons.
func (d *DiskCopy) sync() {
	v := d.vm()
	d.log.sync(v.Running, v.Action, v.CancelRequested, v.Logs)
	r := v.Receiver
	role := d.role
	if role == "" && !d.roleSeen {
		recv := r.Running || r.ServiceRunning
		send := r.AgentInstalled
		switch {
		case send && !recv:
			role = "send"
		case recv && !send:
			role = "receive"
		}
		// The default sticks once chosen, so picking its card again
		// shows both, as a picked role does.
		if role != "" {
			d.role, d.roleSeen = role, true
		}
	}
	d.roleGrid.Selected = -1
	if role == "send" {
		d.roleGrid.Selected = 0
	} else if role == "receive" {
		d.roleGrid.Selected = 1
	}
	d.recvCard.Hidden = role == "send"
	d.sendCard.Hidden = role == "receive"
	d.mediaCard.Hidden = role == "send"
	// equalCols places every child, hidden or not, so it holds only the
	// cards that show.
	cols := d.cards
	cols.Children = nil
	for _, c := range []*ui.Box{d.recvCard, d.sendCard} {
		if !c.Hidden {
			cols.Children = append(cols.Children, c)
		}
	}
	cols.n = len(cols.Children)
	if cols.n == 0 {
		cols.n = 1
	}

	// Receive.
	running := r.Running
	if d.wasRunning != nil && *d.wasRunning != running {
		mgSay(d.recvStatus, "", false)
	}
	d.wasRunning = &running
	d.recvIdle.Hidden, d.recvRun.Hidden = running, !running
	d.folder.Placeholder = r.DefaultFolder
	d.svcRunningNote.Base().Hidden = running || !r.ServiceRunning
	admin := d.admin()
	if !d.serviceBusy {
		d.service.Checked = r.ServiceInstalled
	}
	d.service.Disabled = d.serviceBusy || !admin || !running
	d.serviceNote.Text = "Installs a Windows service on this computer only (needs administrator rights). This window still receives while it is open; when the application closes, or Windows restarts, the service receives with the same folder, port, certificate and pairing code, so replication jobs carry on. Untick to remove the service, its firewall rules and its folders."
	if !admin {
		d.serviceNote.Text = "Run the application as administrator to keep receiving after a reboot: it installs a Windows service on this computer."
	}
	if running {
		d.code.Text, d.thumb.Text = r.Code, r.Thumbprint
		d.saving.Text = r.Folder
		if r.FreeBytes > 0 {
			d.saving.Text += " (" + formatBytesShort(r.FreeBytes) + " free)"
		}
		var addrs []string
		for _, a := range r.Addresses {
			if strings.Contains(a, ":") {
				a = "[" + a + "]"
			}
			if r.Port != 44380 {
				a += fmt.Sprintf(":%d", r.Port)
			}
			addrs = append(addrs, a)
		}
		at := "this computer's name"
		if len(addrs) > 0 {
			at = addrs[0]
			if len(addrs) > 1 {
				at += " (default route; also " + strings.Join(addrs[1:], ", ") + ")"
			}
		}
		if r.Port == 44380 {
			at += " (port 44380)"
		}
		if r.Firewall {
			at += ", allowed in Windows Firewall"
		}
		d.address.Text = at
		d.fprint.Text = r.Fingerprint
		if r.Discoverable != nil && !*r.Discoverable {
			d.discNote.Text = "Not announced: senders type the address."
		} else {
			d.discNote.Text = "Senders that find this receiver show the same fingerprint."
		}
		peers, seen := []string{}, map[string]bool{}
		for _, t := range r.Transfers {
			if t.State == "running" && t.Peer != "" && !seen[t.Peer] {
				seen[t.Peer] = true
				peers = append(peers, t.Peer)
			}
		}
		if r.Sessions > 0 {
			s := strings.Join(peers, ", ")
			if len(peers) > 0 {
				s += ": "
			}
			d.sessions.Text = s + plural(r.Sessions, "disk") + " open"
		} else {
			d.sessions.Text = "None yet"
		}
		var ids []string
		for _, p := range r.PairRequests {
			ids = append(ids, p.ID)
		}
		if k := strings.Join(ids, ","); k != d.pairKey {
			d.pairKey = k
			d.pairs.Children = nil
			for _, p := range r.PairRequests {
				d.pairs.Children = append(d.pairs.Children, d.pairBox(p))
			}
		}
	}
	empty := "Start receiving to see copies arrive."
	if running {
		empty = "No sender has connected yet."
	}
	d.recvXfer.Children = d.transfers(r.Transfers, "Copies arriving here", "From", empty)
	var sends []DkTransfer
	for _, t := range v.Transfers {
		if t.Kind == "send" {
			sends = append(sends, t)
		}
	}
	d.sendXfer.Children = d.transfers(sends, "Disks sent from here", "To", "Nothing sent yet.")
	if r.Message != "" && !running && d.recvStatus.Text == "" {
		mgSay(d.recvStatus, r.Message, false)
	}
	d.sendAdmin.Base().Hidden = d.st == nil || admin
	if d.st != nil && v.SendSerial != d.sendSerial {
		if d.sendSerial >= 0 {
			mgSay(d.sendStatus, "", false)
		}
		d.sendSerial = v.SendSerial
		d.renderResults(v)
	}

	// Buttons (syncVmDiskButtons).
	locked := d.locked()
	for _, w := range []*ui.TextField{d.folder, d.port} {
		w.ReadOnly = d.busy
	}
	d.startB.Disabled = d.busy || running
	d.stopB.Disabled = d.busy
	d.findB.Disabled = locked || !admin
	sending := v.Running && v.Action == "send"
	for _, f := range []*ui.TextField{d.fields.Address, d.fields.Thumb, d.fields.Code, d.limit} {
		f.ReadOnly = sending
	}
	for _, c := range []*ui.Checkbox{d.verify, d.live, d.compress} {
		c.Disabled = sending
	}
	for _, s := range d.targetSel {
		s.Disabled = sending
	}
	for _, c := range d.diskTicks {
		c.Disabled = sending
	}
	a, t, c := d.fields.Values()
	filled := a != "" && t != "" && strings.TrimSpace(d.fields.Code.Value) != ""
	_ = c
	d.checkB.Disabled = sending || !filled
	d.sendB.Disabled = locked || !admin || running || len(d.chosen()) == 0 || !filled
	d.sendB.Tooltip = ""
	switch {
	case !admin:
		d.sendB.Tooltip = "Run the application as administrator to read this computer's disks."
	case running:
		d.sendB.Tooltip = "This computer is receiving: stop receiving to send from it."
	case len(d.chosen()) == 0:
		d.sendB.Tooltip = "Find disks and tick at least one."
	case !filled:
		d.sendB.Tooltip = "Fill in the receiving computer, its thumbprint and its pairing code."
	}

	// Media (renderVmMedia).
	building := v.Running && v.Action == "media"
	d.mediaB.Disabled = locked
	d.mediaTarget.Disabled, d.drivers.ReadOnly = building, building
	switch {
	case building:
		mgSay(d.mediaStatus, "Building receiver media. This takes several minutes; the log shows each step.", false)
	case d.mediaAsked && v.Target != nil && v.Target.Message != "":
		mgSay(d.mediaStatus, v.Target.Message, v.Target.Failed)
	case v.Target != nil && v.Target.MediaPath != "":
		mgSay(d.mediaStatus, "Built: "+v.Target.MediaPath, false)
	}
}

// renderResults is renderVmSendResults.
func (d *DiskCopy) renderResults(v DkVMware) {
	d.results.Children = nil
	anyErr := false
	for _, x := range v.Send {
		if x.Error != "" {
			anyErr = true
			d.results.Children = append(d.results.Children, mgNote(fmt.Sprintf("Disk %d (%s): %s", x.Disk, x.Name, x.Error), "warn"))
			continue
		}
		t := fmt.Sprintf("Disk %d sent as %s: %s read, %s written", x.Disk, x.Name, formatBytesShort(x.BytesRead), formatBytesShort(x.BytesWritten))
		if x.BytesSent > 0 {
			t += " (" + formatBytesShort(x.BytesSent) + " on the network)"
		}
		if x.Passes > 1 {
			t += fmt.Sprintf(" (pass %d, only what changed)", x.Passes)
		}
		if x.Shadowed > 0 {
			t += ", " + plural(x.Shadowed, "volume") + " from a shadow copy"
		}
		if x.Verified {
			t += ", verified"
		}
		l := ui.Text("•  "+t+".", 12, ui.WeightNormal, ui.ToneGood)
		l.Wrap = true
		d.results.Children = append(d.results.Children, l)
	}
	if v.SendError != "" && !anyErr {
		d.results.Children = append(d.results.Children, mgNote(v.SendError, "warn"))
	}
}

var xferStateNames = map[string]string{"running": "Copying", "done": "Finished", "failed": "Failed", "stopped": "Stopped"}

func xferStateName(t DkTransfer) string {
	if t.State == "running" && t.Verifying {
		return "Verifying"
	}
	if n, ok := xferStateNames[t.State]; ok {
		return n
	}
	return t.State
}

func xferChip(t DkTransfer) *ui.Chip {
	tone, ok := map[string]ui.ChipTone{"done": ui.ChipGood, "failed": ui.ChipDanger, "stopped": ui.ChipWarning}[t.State]
	if !ok {
		tone = ui.ChipActive
	}
	return ui.NewChip(xferStateName(t), tone)
}

func xferData(t DkTransfer) string {
	if t.State == "running" && t.Verifying {
		s := formatBytesShort(t.VerifyBytes)
		if t.VerifyTotalBytes > 0 {
			s += " of " + formatBytesShort(t.VerifyTotalBytes)
		}
		return s + " checked"
	}
	s := formatBytesShort(t.BytesRead)
	if t.Size > 0 {
		s += " of " + formatBytesShort(t.Size)
	}
	return s + " read"
}

// xferAgo is the page's xferAgo.
func xferAgo(when string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, when)
	if err != nil || t.Year() <= 1 {
		return ""
	}
	s := int(math.Max(0, math.Round(now.Sub(t).Seconds())))
	switch {
	case s < 5:
		return "just now"
	case s < 60:
		return fmt.Sprintf("%d s ago", s)
	case s < 3600:
		return fmt.Sprintf("%d min ago", int(math.Round(float64(s)/60)))
	}
	return fmt.Sprintf("%d h ago", int(math.Round(float64(s)/3600)))
}

// transfers is renderTransfers: the head with how many disks copy, then one
// row per disk with its bar in the row (rule 105).
func (d *DiskCopy) transfers(list []DkTransfer, title, peer, empty string) []ui.Widget {
	head := ui.HBox(10, mgTitle(title))
	head.Align = ui.AlignCenter
	if len(list) > 0 {
		var n int
		var total, done, rate float64
		for _, t := range list {
			if t.State == "running" {
				n++
				total += t.Chunks
				done += t.Done
				rate += t.BytesPerSecond
			}
		}
		s := "Nothing copying now"
		if n > 0 {
			s = plural(n, "disk") + " copying"
			if total > 0 {
				s += fmt.Sprintf(", %d%% overall", int(math.Floor(done*100/total)))
			}
			if rate > 0 {
				s += ", " + formatBytesShort(rate) + "/s"
			}
		}
		head.Children = append(head.Children, formHelp(s))
	}
	out := []ui.Widget{head}
	if len(list) == 0 {
		return append(out, formHelp(empty))
	}
	now := time.Now()
	if d.Now != nil {
		now = d.Now()
	}
	for _, t := range list {
		src := t.Source
		if src == "" {
			src = t.Label
		}
		to := "to " + t.Target
		if t.Pass > 1 {
			to += fmt.Sprintf(" (pass %d, only changes)", t.Pass)
		}
		if t.Peer != "" {
			to += "  ·  " + peer + " " + t.Peer
		}
		top := ui.HBox(8, ui.Text(src, 12.5, ui.WeightSemibold, ui.ToneText), xferChip(t), ui.Spacer())
		top.Align = ui.AlignCenter
		pct := int(math.Floor(math.Max(0, math.Min(100, t.Percent))))
		bar := &progressBar{Pct: pct, Known: true}
		if t.State == "failed" {
			bar.Tone = "danger"
		} else if t.State == "done" {
			bar.Tone = "good"
		}
		bar.FixedH = 6
		changesOnly := peer == "From" && t.Pass > 1 && !(t.State == "running" && t.Verifying)
		var data string
		if changesOnly {
			b := t.BytesWritten
			if b == 0 {
				b = t.BytesRead
			}
			data = formatBytesShort(b) + " changed and written"
			if t.BytesSent > 0 {
				data += ", " + formatBytesShort(t.BytesSent) + " sent"
			}
		} else {
			data = xferData(t)
			if !t.Verifying && t.BytesWritten > 0 {
				data += ", " + formatBytesShort(t.BytesWritten) + " written"
			}
			if !t.Verifying && t.BytesSent > 0 {
				data += ", " + formatBytesShort(t.BytesSent) + " on the network"
			}
		}
		parts := []string{fmt.Sprintf("%d%%", pct)}
		if t.State == "running" && t.Verifying {
			parts[0] = "Verifying " + parts[0]
		}
		parts = append(parts, data)
		if t.State == "running" {
			if t.BytesPerSecond > 0 {
				parts = append(parts, formatBytesShort(t.BytesPerSecond)+"/s")
			} else {
				parts = append(parts, "Waiting")
			}
			switch {
			case changesOnly:
				parts = append(parts, "time left shown by the sender")
			case t.EtaSeconds > 0:
				parts = append(parts, XferDuration(t.EtaSeconds)+" left")
			default:
				parts = append(parts, "working out the time left")
			}
			if a := xferAgo(t.Updated, now); a != "" {
				parts = append(parts, "last data "+a)
			}
		} else {
			when := xferAgo(t.Finished, now)
			if t.State == "done" && t.Verified {
				when = strings.TrimSuffix("verified, "+when, ", ")
			}
			if when != "" {
				parts = append(parts, when)
			}
		}
		rows := []ui.Widget{top, formHelp(to), bar, formHelp(strings.Join(parts, ", "))}
		if t.Error != "" {
			rows = append(rows, errLineOf(t.Error, 12, ui.ToneBad))
		}
		box := ui.VBox(4, rows...)
		box.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 6, Padding: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		}
		out = append(out, box)
	}
	return out
}

func (d *DiskCopy) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (d *DiskCopy) Layout(x *ui.Ctx, rc ui.Rect) {
	d.ctx = x
	d.Bounds = rc
	d.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (d *DiskCopy) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &d.Node) }

func (d *DiskCopy) Event(*ui.Ctx, *ui.Event) bool { return false }
