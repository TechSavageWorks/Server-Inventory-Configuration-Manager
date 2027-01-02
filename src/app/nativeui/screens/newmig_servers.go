package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// New migration's Windows or Linux servers (nwSrv*): What lists the
// servers whose agent answers and installs or pairs more; Where is this
// Hyper-V host or a receiver on another machine (set up from here, or
// found, pasted or typed, with the disk map for a boot-media target); How
// is the replication jobs' options; Review checks and Start creates one
// job per server, optionally in a plan; Status follows them here.

// NwFoundAgent is one /api/repl/findagents answer.
type NwFoundAgent struct {
	Name       string `json:"name"`
	Host       string `json:"host"`
	DNS        string `json:"dns"`
	OS         string `json:"os"`
	Version    string `json:"version"`
	Port       int    `json:"port"`
	Thumbprint string `json:"thumbprint"`
	Known      any    `json:"known"`
}

// SrvVolume and SrvDisk are a source agent's or a receiver's disks
// (replDiskInfo, vmReceiverDisk).
type SrvVolume struct {
	Name       string   `json:"name"`
	Mounts     []string `json:"mounts"`
	FileSystem string   `json:"fileSystem"`
	Length     int64    `json:"length"`
	Kind       string   `json:"kind"`
	Used       int64    `json:"used"`
}

type SrvDisk struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Label      string      `json:"label"`
	Device     string      `json:"device"`
	Model      string      `json:"model"`
	Serial     string      `json:"serial"`
	Identity   string      `json:"identity"`
	Size       int64       `json:"size"`
	SectorSize int64       `json:"sectorSize"`
	System     bool        `json:"system"`
	Volumes    []SrvVolume `json:"volumes"`
}

// key is nwDiskKey: a disk is the same only while all it reports matches.
func (d SrvDisk) key() string {
	v := append([]SrvVolume{}, d.Volumes...)
	for i := range v {
		v[i].Mounts = append([]string{}, v[i].Mounts...)
		sort.Strings(v[i].Mounts)
		v[i].Used = 0
	}
	sort.Slice(v, func(a, b int) bool { return v[a].Name < v[b].Name })
	d.Volumes = v
	b, _ := json.Marshal(d)
	return string(b)
}

// label is nwDiskLabel.
func (d SrvDisk) label() string {
	var drives []string
	for _, v := range d.Volumes {
		drives = append(drives, v.Mounts...)
	}
	t := "Disk " + d.ID
	if d.System {
		t += " (system)"
	}
	if len(drives) > 0 {
		t += " · " + strings.Join(drives, ", ")
	}
	return t + " · " + BytesShort(float64(d.Size))
}

// RpState is the part of /api/repl/state New migration shows: the agent
// installs running from here and their log.
type RpState struct {
	Pushing     bool           `json:"pushing"`
	PushLog     []string       `json:"pushLog"`
	PushResults []RpPushResult `json:"pushResults"`
	// Targets are the paired Target Services (nwHvHosts).
	Targets []RpTargetRow `json:"targets"`
}

// nwSrv is nw.srv. The exported fields are the answers a draft keeps
// (nwDraftSrv); never a password, pairing code or confirmation.
type nwSrv struct {
	Picks        map[string]bool `json:"picks"`
	Folder       string          `json:"folder"`
	Interval     int             `json:"interval"`
	RPO          string          `json:"rpo"`
	Compress     bool            `json:"compress"`
	Shutdown     bool            `json:"shutdown"`
	FullRead     bool            `json:"fullRead"`
	Live         bool            `json:"live"`
	Limit        string          `json:"limit"`
	Biz          string          `json:"biz"`
	BizStart     int             `json:"bizStart"`
	BizEnd       int             `json:"bizEnd"`
	Hosts        string          `json:"hosts"`
	Platform     string          `json:"platform"`
	SSHPort      string          `json:"sshPort"`
	User         string          `json:"user"`
	Watch        bool            `json:"watch"`
	Action       string          `json:"action"`
	CutAt        string          `json:"cutAt"`
	RecvComputer string          `json:"recvComputer"`
	RecvFolder   string          `json:"recvFolder"`
	RecvUser     string          `json:"recvUser"`
	// HvTarget is the paired Hyper-V host chosen in Where, or "new".
	HvTarget   string `json:"hvTarget,omitempty"`
	PlanChoice string `json:"planChoice"`
	PlanName   string `json:"planName"`
	PlanID     string `json:"planId"`
	PlanLabel  string `json:"planLabel"`

	level      string
	agents     []string
	serviceMap map[string]string
	noStops    map[string]bool
	svcCur     string
	confirmed  bool

	instErr           string
	trustErr          string
	sent              bool
	found             []NwFoundAgent
	foundSet          bool
	findMsg           string
	findErr, findBusy bool
	recvBusy, recvErr bool
	recvNote          string
	recvFail          error
	recvCheckedKey    string
	// hostTarget is receiver.targetId: the paired host the copies go to.
	hostTarget                 string
	recvChecking, recvOk       bool
	recvFolderMode             bool
	recvDisks, agentDisks      []SrvDisk
	diskTargets                []string
	diskAgent                  string
	recvCheckMsg               string
	recvCheckErr               bool
	checkToken                 int
	preview                    bool
	chosen                     map[string]bool
	runBusy                    bool
	statusMsg                  string
	statusBad, statusStickyOne bool

	w *nwSrvWidgets
}

// nwSrvWidgets are the inputs kept across redraws so typing is never
// interrupted (the page skips renderNw while a field has focus).
type nwSrvWidgets struct {
	hosts, sshPort, user, pass       *ui.TextField
	platform                         *ui.Select
	sign                             *installSignIn
	userF, passF                     ui.Widget
	folder                           *ui.TextField
	recvComputer, recvFolder         *ui.TextField
	recvUser, recvPass               *ui.TextField
	recvSign                         *installSignIn
	recvUserF, recvPassF             ui.Widget
	recv                             *RecvFields
	finder                           *ReceiverFinder
	rpo, limit, biz, services        *ui.TextField
	planName, cutAt                  *ui.TextField
	inst                             *ui.Button
	runBtn                           *ui.Button
	runMsg                           *ui.Label
	actSel                           *ui.Select
	statusTick, reviewTick           *ui.ConfirmTick
	statusDrawerClose                func()
	statusRun                        *ui.Button
	statusWhy                        *ui.Label
	statusDrawerErr                  *ui.Label
	statusRows                       []JobRow
	statusAction                     string
	planPick                         *ui.Select
	recvMsg, checkMsg, installStatus *ui.Label
}

func newSrv() *nwSrv {
	return &nwSrv{Picks: map[string]bool{}, Interval: 15, RPO: "30", Compress: true, Shutdown: true, Limit: "0", Biz: "0",
		Platform: "windows", SSHPort: "22", Action: "sync", PlanChoice: "new",
		serviceMap: map[string]string{}, noStops: map[string]bool{}, chosen: map[string]bool{}}
}

// srv is nw.srv, made on first use.
func (m *NewMigration) srv() *nwSrv {
	if m.srvState == nil {
		m.srvState = newSrv()
	}
	s := m.srvState
	if s.Picks == nil {
		s.Picks = map[string]bool{}
	}
	if s.serviceMap == nil {
		s.serviceMap = map[string]string{}
	}
	if s.noStops == nil {
		s.noStops = map[string]bool{}
	}
	if s.chosen == nil {
		s.chosen = map[string]bool{}
	}
	if s.w == nil {
		m.srvWidgets(s)
	}
	return s
}

// srvEnd is nwSrvEnd: the servers flow that runs from here to Status.
func (m *NewMigration) srvEnd() bool {
	return m.source == "servers" && m.method == "replicate" && m.target != ""
}

func (m *NewMigration) srvRows() []JobRow {
	if m.as == nil {
		return nil
	}
	return m.as.Rows
}

func (m *NewMigration) srvLocal() LocalReceiver {
	if m.as != nil && m.as.Local != nil {
		return *m.as.Local
	}
	return LocalReceiver{}
}

// srvHere is nwSrvHere.
func (m *NewMigration) srvHere() bool {
	return m.as != nil && (m.as.HyperVHere || m.srvLocal().HyperV)
}

// srvCandidates is nwSrvCandidates: agents and jobs, by name.
func (m *NewMigration) srvCandidates() []JobRow {
	var out []JobRow
	for _, r := range m.srvRows() {
		if r.Kind == "agent" || r.Kind == "job" {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// srvPickWhy is nwSrvPickWhy.
func srvPickWhy(r JobRow) string {
	if r.Kind == "job" {
		st := r.StateText
		if st == "" {
			st = r.State
		}
		return "Already replicating (" + st + "). Manage it in Jobs."
	}
	if !contains(r.Actions, "createjob") {
		if r.Reason != "" {
			return r.Reason
		}
		st := r.StateText
		if st == "" {
			st = "Not ready"
		}
		return st + "."
	}
	return ""
}

// srvListRow adds one server's line (.nw-vm-list > .nw-vm) to list.
func srvListRow(list *ui.Box, kids ...ui.Widget) *ui.Box {
	row, first := ui.HBox(5.6, kids...), len(list.Children) == 0
	row.Align = ui.AlignCenter
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		sp := x.Sp()
		st := ui.Style{Padding: ui.Insets{Top: 5 * sp, Right: 8 * sp, Bottom: 5 * sp, Left: 8 * sp}}
		if !first {
			st.BorderW, st.Border, st.BorderSides = 1, x.Theme.Themed(ui.Hex("#edf1f6"), ui.TwinFill), ui.Sides(true, false, false, false)
		}
		if x.Hovered(row) {
			st.Background = x.Theme.Themed(ui.Hex("#f3f6fb"), ui.TwinFill)
		}
		return st
	}
	list.Children = append(list.Children, row)
	return row
}

// srvListBox is .nw-vm-list around its rows.
func srvListBox(list *ui.Box) *NoteBox {
	in := &NoteBox{Fill: ui.Hex("#ffffff"), Line: ui.Hex("#dbe3ed"), Pad: ui.Insets{Top: 0.01}}
	in.Children = []ui.Widget{list}
	return in
}

// srvPicked is nwSrvPicked.
func (m *NewMigration) srvPicked() []JobRow {
	s := m.srv()
	var out []JobRow
	for _, r := range m.srvCandidates() {
		if s.Picks[r.Key] && srvPickWhy(r) == "" {
			out = append(out, r)
		}
	}
	return out
}

func srvNames(rows []JobRow, max int) string {
	var n []string
	for i, r := range rows {
		if max > 0 && i == max {
			break
		}
		n = append(n, r.Name)
	}
	t := strings.Join(n, ", ")
	if max > 0 && len(rows) > max {
		t += " and " + strconv.Itoa(len(rows)-max) + " more"
	}
	return t
}

// srvSig is nwSrvSig.
func (m *NewMigration) srvSig() string {
	s := m.srv()
	var b strings.Builder
	for _, r := range m.srvCandidates() {
		fmt.Fprint(&b, r.Key, ":", r.State, ":", strings.Join(r.Actions, ","), ";")
	}
	l := m.srvLocal()
	fmt.Fprint(&b, "|", m.as != nil, m.srvHere(), l.Running, l.Folder, "|")
	if s.Watch && m.rp != nil {
		fmt.Fprint(&b, m.rp.Pushing, len(m.rp.PushLog), len(m.rp.PushResults))
	}
	fmt.Fprint(&b, "|", s.PlanChoice, s.recvOk, s.recvChecking, s.recvBusy, s.recvErr, s.recvCheckErr, len(s.found), s.findBusy)
	if m.target == "hvhost" {
		for _, t := range m.hvHosts() {
			fmt.Fprint(&b, "|", t.ID, t.Live.Reachable, t.Name)
		}
		b.WriteString(m.hvNot())
	}
	if m.step == 5 {
		b.WriteString(m.srvStatusSig())
	}
	if m.as != nil && m.step == 4 {
		for _, p := range m.as.Summary.Plans {
			b.WriteString("|" + p.ID + p.Name)
		}
	}
	return b.String()
}

// srvLoad is nwSrvLoad (and rpRefresh while an install is watched).
func (m *NewMigration) srvLoad() {
	m.srvPolled = time.Now()
	api := m.api
	watch := m.srv().Watch || m.target == "hvhost" && (m.step == 1 || m.rp == nil || m.rp.Targets == nil)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var st JobsState
		err := api.Get(ctx, "/api/servers", &st)
		var rp *RpState
		if watch {
			var r RpState
			if api.Get(ctx, "/api/repl/state", &r) == nil {
				rp = &r
			}
		}
		m.post(func() {
			if err == nil {
				m.as = &st
			} else if m.as == nil {
				m.as = &JobsState{Error: err.Error()}
			}
			if rp != nil {
				m.rp = rp
				m.srvPushEnded()
			}
			if m.source != "servers" && m.step != 4 {
				return
			}
			if s := m.signature(); s != m.sig {
				m.render()
				m.relayout()
			} else {
				m.renderNav()
				m.relayout()
			}
		})
	}()
}

// srvWidgets makes the kept inputs.
func (m *NewMigration) srvWidgets(s *nwSrv) {
	w := &nwSrvWidgets{}
	s.w = w
	tf := func(ph, v string, fn func(string)) *ui.TextField {
		t := ui.NewTextField(ph, nil)
		t.Height = 28
		t.SetValue(v)
		t.OnChange = fn
		return t
	}
	nav := func() { m.renderNav(); m.relayout() }
	w.hosts = tf("app01, app02.example.com, 10.0.0.15", s.Hosts, func(v string) {
		s.Hosts = v
		if w.inst != nil {
			w.inst.Disabled = m.srvPushing() || strings.TrimSpace(v) == ""
		}
		nav()
	})
	w.platform = pageSelect([]ui.Option{{Value: "windows", Text: "Windows"}, {Value: "linux", Text: "Linux"}}, s.Platform)
	w.platform.OnChange = func(v string) {
		s.Platform = v
		w.sign.apply()
		m.rerender()
	}
	w.sshPort = tf("22", s.SSHPort, func(v string) { s.SSHPort = v })
	w.user = tf("EXAMPLE\\admin", s.User, func(v string) { s.User = v })
	w.pass = tf("", "", nil)
	w.pass.Password = true
	w.userF = pageField("Administrator account (DOMAIN\\user)", w.user)
	w.passF = ui.VBox(4, pageField("Password", w.pass), formHelp("Used for this install only; it is not kept."))
	w.userF.Base().Grow, w.passF.Base().Grow = 1, 1
	w.sign = &installSignIn{key: "nwSrv", late: true, user: w.user, pass: w.pass, userF: w.userF, passF: w.passF, platform: w.platform, relayout: m.relayout}
	w.sign.st = SignInState{ComputerName: m.st.ComputerName, SignedInAccount: m.st.SignedInAccount}
	w.sign.build()

	w.folder = tf("", s.Folder, func(v string) { s.Folder = v; nav() })
	w.recvComputer = tf("NEWSERVER01", s.RecvComputer, func(v string) { s.RecvComputer = v })
	w.recvFolder = tf("Received (empty uses default)", s.RecvFolder, func(v string) { s.RecvFolder = v })
	w.recvUser = tf("EXAMPLE\\admin", s.RecvUser, func(v string) { s.RecvUser = v })
	w.recvPass = tf("", "", nil)
	w.recvPass.Password = true
	w.recvUserF = pageField("Administrator account (DOMAIN\\user)", w.recvUser)
	w.recvPassF = ui.VBox(4, pageField("Password", w.recvPass), formHelp("Used for this setup only; it is not kept."))
	w.recvUserF.Base().Grow, w.recvPassF.Base().Grow = 1, 1
	fixed := pageSelect([]ui.Option{{Value: "windows", Text: "Windows"}}, "windows")
	w.recvSign = &installSignIn{key: "nwSrvRecv", late: true, user: w.recvUser, pass: w.recvPass, userF: w.recvUserF, passF: w.recvPassF, platform: fixed, relayout: m.relayout,
		admin: "Your account needs administrator rights on the new Windows computer."}
	w.recvSign.st = w.sign.st
	w.recvSign.build()

	w.recv = NewRecvFields()
	w.recv.Changed = func() {
		if m.srvRecvKey() != s.recvCheckedKey {
			m.srvResetRecvCheck()
		}
		m.srvMaybeCheck()
		nav()
	}
	w.recv.AcceptPaste(m.api, m.post)
	w.finder = NewReceiverFinder(m.api, m.post, m.relayout, w.recv)

	w.rpo = tf("", s.RPO, func(v string) { s.RPO = strings.TrimSpace(v); nav() })
	w.limit = tf("", s.Limit, func(v string) {
		s.Limit = strings.TrimSpace(v)
		if s.Limit == "" {
			s.Limit = "0"
		}
		nav()
	})
	w.biz = tf("", s.Biz, func(v string) {
		s.Biz = strings.TrimSpace(v)
		if s.Biz == "" {
			s.Biz = "0"
		}
		nav()
	})
	w.services = tf("Service names, separated by commas", "", nil)
	w.planName = tf("Branch servers", s.PlanName, func(v string) {
		s.PlanName = v
		if s.confirmed {
			s.confirmed = false
			if w.reviewTick != nil {
				w.reviewTick.Checked = false
			}
		}
		m.nameTyped()
	})
	w.cutAt = asWhen(tf("", "", func(v string) { s.CutAt = v; m.srvSyncRun() }))
}

// srvPushing is rpState.pushing.
func (m *NewMigration) srvPushing() bool { return m.rp != nil && m.rp.Pushing }

// srvSyncWidgets puts the state back into the kept inputs (a draft or a
// reset changed it).
func (m *NewMigration) srvSyncWidgets() {
	s := m.srv()
	w := s.w
	set := func(t *ui.TextField, v string) {
		if t.Value != v {
			cb := t.OnChange
			t.OnChange = nil
			t.SetValue(v)
			t.OnChange = cb
		}
	}
	set(w.hosts, s.Hosts)
	set(w.sshPort, s.SSHPort)
	set(w.user, s.User)
	set(w.folder, s.Folder)
	set(w.recvComputer, s.RecvComputer)
	set(w.recvFolder, s.RecvFolder)
	set(w.recvUser, s.RecvUser)
	set(w.rpo, s.RPO)
	set(w.limit, s.Limit)
	set(w.biz, s.Biz)
	set(w.planName, s.PlanName)
	w.platform.Value = s.Platform
	w.sign.apply()
}

// --- What -----------------------------------------------------------

// renderSrvWhat is renderNwSrvWhat.
func (m *NewMigration) renderSrvWhat() {
	s := m.srv()
	w := s.w
	if m.as == nil {
		if !m.asAsked {
			m.asAsked = true
			m.srvLoad()
		}
		m.add(formHelp("Reading the servers this console knows…"))
		return
	}
	if m.as.Error != "" {
		m.add(m.alert(m.as.Error))
	}
	lin := s.Platform == "linux"
	cands := m.srvCandidates()
	m.heading("Servers ready to replicate")
	m.add(formHelp("Tick the servers to replicate, or add servers below to set them up in this flow. Each server gets a job that copies every disk while the server keeps running; later rounds send only what changed."))
	if len(cands) > 0 {
		all := ui.SecondaryButton("Tick every server shown that is ready", "", func() {
			for _, r := range cands {
				if srvPickWhy(r) == "" {
					s.Picks[r.Key] = true
				}
			}
			m.rerender()
		})
		none := ui.NewLinkButton("Clear", func() { s.Picks = map[string]bool{}; m.rerender() })
		head := ui.HBox(7, all, none, ui.Spacer())
		head.Align = ui.AlignCenter
		m.add(head)
		list := ui.VBox(0)
		for _, r := range cands {
			r := r
			why := srvPickWhy(r)
			cb := ui.NewCheckbox("", why == "" && s.Picks[r.Key], func(on bool) {
				if on {
					s.Picks[r.Key] = true
				} else {
					delete(s.Picks, r.Key)
				}
				m.rerender()
			})
			cb.Disabled = why != ""
			cb.Label = "Replicate " + r.Name
			note := why
			if note == "" {
				var parts []string
				for _, p := range []string{rowOS(r), r.Host, r.StateText} {
					if p != "" {
						parts = append(parts, p)
					}
				}
				note = strings.Join(parts, " · ")
			}
			tone := ui.ToneText
			if why != "" {
				tone = ui.ToneMuted
			}
			name := ui.Text(r.Name, 12.5, ui.WeightSemibold, tone)
			name.FixedW = 200
			row := srvListRow(list, cb, name, grow(formHelp(note)))
			if why == "" {
				// The row is the tick box's label.
				row.OnClick = func() { cb.OnChange(!s.Picks[r.Key]) }
			}
		}
		m.add(srvListBox(list))
		m.add(formHelp(plural(len(m.srvPicked()), "server") + " ticked."))
	} else {
		m.add(formHelp("No server has the agent yet. Add servers below."))
	}

	m.heading("Add Windows or Linux servers")
	if lin {
		m.add(formHelp("Installs the Linux agent over SSH and checks its host key; pair it below or on the next screen."))
	} else {
		m.add(formHelp("Installs the agent service on each server through PowerShell remoting (WinRM, signed in with Kerberos by the server's name), with its signature and hash checked on the server."))
	}
	pick := ui.PrimaryButton("Pick servers…", m.srvOpenPicker)
	ft := "Find agents on this network"
	if s.findBusy {
		ft = "Finding…"
	}
	find := ui.SecondaryButton(ft, "", m.srvFindAgents)
	find.Disabled = s.findBusy
	prow := ui.HBox(8, pick, find, grow(formHelp("From Active Directory, Discovery, recorded hosts and agents on this network.")))
	prow.Align = ui.AlignCenter
	m.add(under8(prow))
	if s.findMsg != "" {
		l := formHelp(s.findMsg)
		if s.findErr {
			l.Tone = ui.ToneBad
		}
		m.add(l)
	}
	if len(s.found) > 0 {
		fl := ui.VBox(0)
		for i, a := range s.found {
			i, a := i, a
			nm := a.Name
			if nm == "" {
				nm = a.Host
			}
			var parts []string
			for _, p := range []string{a.OS, a.Host} {
				if p != "" {
					parts = append(parts, p)
				}
			}
			n := ui.Text(nm, 12.5, ui.WeightSemibold, ui.ToneText)
			n.FixedW = 200
			row := srvListRow(fl, n, grow(formHelp(strings.Join(parts, " · "))))
			if known(a.Known) {
				row.Children = append(row.Children, formHelp("Already listed"))
			} else {
				row.Children = append(row.Children, ui.SecondaryButton("Add", "", func() { m.srvAddFound(i) }))
			}
		}
		m.add(srvListBox(fl))
	}
	if lin {
		w.hosts.Placeholder = "web01.example.com"
		w.user.Placeholder = "root"
	} else {
		w.hosts.Placeholder = "app01, app02.example.com, 10.0.0.15"
		w.user.Placeholder = "EXAMPLE\\admin"
	}
	hf := pageField("Servers (names or addresses, separated by commas)", w.hosts)
	of := pageField("Operating system", w.platform)
	m.two(hf, of)
	if lin {
		m.add(pageField("SSH port", upTo(520, w.sshPort)))
	}
	userLabel := "Administrator account (DOMAIN\\user)"
	if lin {
		userLabel = "SSH user name"
	}
	if lab, ok := w.userF.(*ui.Box); ok && len(lab.Children) > 0 {
		if l, ok := lab.Children[0].(*ui.Label); ok {
			l.Text = userLabel
		}
	}
	m.add(spaceOver(8, 0, w.sign.box))
	m.two(w.userF, w.passF)
	it := "Install or pair the agent"
	if m.srvPushing() && s.Watch {
		it = "Installing…"
	}
	w.inst = ui.SecondaryButton(it, "", func() { m.srvInstall(nil) })
	w.inst.Disabled = m.srvPushing() || strings.TrimSpace(s.Hosts) == ""
	setup := ui.NewLinkButton("Or set it up on the server itself", func() {
		if m.OpenTool != nil {
			m.OpenTool("replicate")
		}
	})
	jobs := ui.NewLinkButton("Open in Jobs", func() {
		if m.OpenJobs != nil {
			m.OpenJobs("", "", "")
		}
	})
	r2 := ui.HBox(8, w.inst, setup, jobs, ui.Spacer())
	r2.Align = ui.AlignCenter
	m.add(under8(r2))
	if s.instErr != "" {
		l := formHelp(s.instErr)
		l.Tone = ui.ToneBad
		m.add(l)
	}
	if s.Watch && m.rp != nil && !m.rp.Pushing && len(m.rp.PushResults) > 0 {
		// Each server's result with its fix, not the raw log (rule 575).
		rows := pushResultRows(m.rp.PushResults, m.srvPushFix, nil)
		if s.trustErr != "" {
			l := formHelp(s.trustErr)
			l.Tone = ui.ToneBad
			rows = append(rows, l)
		}
		m.add(under8(ui.VBox(8, rows...)))
	} else if s.Watch && m.rp != nil && len(m.rp.PushLog) > 0 {
		lines := m.rp.PushLog
		if len(lines) > 12 {
			lines = lines[len(lines)-12:]
		}
		log := newLogPane("Log", m.api, func() *ui.Ctx { return m.ctx }, m.post)
		log.text.MinH, log.text.MaxH = 78, 360
		log.set(lines)
		m.add(log.box)
	}
}

// srvPushEnded is nwSrvPushEnded: the servers whose install failed go back into
// the box, so a fix is one press away.
func (m *NewMigration) srvPushEnded() {
	s := m.srv()
	if !s.sent || m.rp == nil || m.rp.Pushing || len(m.rp.PushResults) == 0 {
		return
	}
	s.sent = false
	if strings.TrimSpace(s.Hosts) != "" {
		return
	}
	var left []string
	for _, r := range m.rp.PushResults {
		if !r.OK && !r.Waiting {
			left = append(left, r.Host)
		}
	}
	s.Hosts = strings.Join(left, ", ")
	if s.w != nil {
		s.w.hosts.SetValue(s.Hosts)
	}
}

// srvPushFix is the fixes of an install result here: another account, or
// allowing the sign-in to that one server.
func (m *NewMigration) srvPushFix(kind, host string) func() {
	s := m.srv()
	if server, ok := strings.CutPrefix(kind, trustFixKind); ok {
		return func() {
			askTrust(m.ctx, m.api, m.post, server, func(text string, bad bool) {
				s.trustErr = ""
				if bad {
					s.trustErr = text
				}
				m.rerender()
			})
		}
	}
	if kind == "account" {
		return func() {
			s.w.sign.current, s.w.sign.picked = false, true
			s.w.sign.apply()
			m.rerender()
			if m.ctx != nil {
				m.ctx.Focus(s.w.user)
			}
		}
	}
	return nil
}

// rowOS is the operating system the row's agent reported.
func rowOS(r JobRow) string { return r.OS }

func known(v any) bool {
	switch k := v.(type) {
	case bool:
		return k
	case string:
		return k != ""
	}
	return v != nil
}

// srvFindAgents is nwSrvFindAgents.
func (m *NewMigration) srvFindAgents() {
	s := m.srv()
	s.findBusy, s.findErr, s.findMsg = true, false, "Looking for agents on this network…"
	m.rerender()
	host := ""
	if f := strings.FieldsFunc(s.Hosts, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' }); len(f) > 0 {
		host = f[0]
	}
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Agents []NwFoundAgent `json:"agents"`
		}
		err := api.Post(ctx, "/api/repl/findagents", map[string]any{"host": host}, &out)
		m.post(func() {
			s.findBusy = false
			if err != nil {
				s.findErr, s.findMsg = true, err.Error()
			} else {
				s.found, s.findErr = out.Agents, false
				if len(s.found) > 0 {
					s.findMsg = "Found " + plural(len(s.found), "agent") + "."
				} else {
					s.findMsg = "No unpaired agent answered on this network. Install the agent below."
				}
			}
			m.rerender()
		})
	}()
}

// srvAddFound is nwSrvAddFound.
func (m *NewMigration) srvAddFound(i int) {
	s := m.srv()
	if i < 0 || i >= len(s.found) {
		return
	}
	a := s.found[i]
	name := a.Name
	if name == "" {
		name = a.Host
	}
	host := a.Host
	if host == "" {
		host = a.DNS
	}
	port := a.Port
	if port == 0 {
		port = 44390
	}
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := api.Post(ctx, "/api/repl/agent", map[string]any{"action": "add", "name": name, "address": host + ":" + strconv.Itoa(port), "thumbprint": a.Thumbprint}, nil)
		m.post(func() {
			if err != nil {
				s.findErr, s.findMsg = true, err.Error()
				m.rerender()
				return
			}
			if i < len(s.found) {
				s.found[i].Known = "added"
			}
			m.srvLoad()
			m.rerender()
		})
	}()
}

// srvInstall is nwSrvInstall; done gets the error text, or "".
func (m *NewMigration) srvInstall(done func(string)) {
	s := m.srv()
	w := s.w
	body := map[string]any{"hosts": strings.TrimSpace(s.Hosts), "user": strings.TrimSpace(w.user.Value), "password": w.pass.Value, "platform": s.Platform}
	if s.Platform == "linux" {
		p, _ := strconv.Atoi(strings.TrimSpace(s.SSHPort))
		if p == 0 {
			p = 22
		}
		body["sshPort"] = p
	}
	if body["hosts"] == "" {
		if done != nil {
			done("")
		}
		return
	}
	s.instErr, s.trustErr = "", ""
	w.pass.SetValue("")
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := api.Post(ctx, "/api/repl/push", body, nil)
		m.post(func() {
			if err != nil {
				s.instErr = err.Error()
				m.rerender()
				if done != nil {
					done(s.instErr)
				}
				return
			}
			s.Watch, s.sent, s.Hosts = true, true, ""
			w.hosts.SetValue("")
			if m.rp == nil {
				m.rp = &RpState{}
			}
			m.rp.Pushing, m.rp.PushResults = true, nil
			m.srvLoad()
			m.rerender()
			if done != nil {
				done("")
			}
		})
	}()
}

// --- Where ----------------------------------------------------------

func (m *NewMigration) srvRecvKey() string {
	a, t, c := m.srv().w.recv.Values()
	if id := m.srv().hostTarget; id != "" {
		return "target|" + id + "|" + strings.ToLower(a)
	}
	return strings.ToLower(a) + "|" + t + "|" + c
}

// srvResetRecvCheck is nwSrvResetRecvCheck.
func (m *NewMigration) srvResetRecvCheck() {
	s := m.srv()
	s.checkToken++
	s.recvChecking, s.recvOk, s.recvFolderMode, s.preview = false, false, false, false
	s.diskTargets, s.diskAgent, s.recvDisks, s.agentDisks = nil, "", nil, nil
	s.recvCheckedKey, s.recvCheckMsg, s.recvCheckErr, s.confirmed = "", "", false, false
}

// srvMaybeCheck is nwSrvMaybeCheck: check by itself once all three
// details are complete (after a short pause, as the page's 350 ms).
func (m *NewMigration) srvMaybeCheck() {
	s := m.srv()
	if !m.srvRecvReady() || s.recvChecking || m.srvRecvKey() == s.recvCheckedKey {
		return
	}
	key := m.srvRecvKey()
	time.AfterFunc(350*time.Millisecond, func() {
		m.post(func() {
			if m.srvRecvKey() == key && !s.recvChecking && key != s.recvCheckedKey {
				m.srvCheckReceiver(false, nil)
			}
		})
	})
}

// srvSetupBoth is nwSrvSetupBoth.
func (m *NewMigration) srvSetupBoth() {
	s := m.srv()
	if strings.TrimSpace(s.Hosts) != "" {
		m.srvInstall(func(err string) {
			if err == "" && strings.TrimSpace(s.RecvComputer) != "" {
				m.srvPushReceiver()
			}
		})
		return
	}
	m.srvPushReceiver()
}

// srvPushReceiver is nwSrvPushReceiver.
func (m *NewMigration) srvPushReceiver() {
	s := m.srv()
	w := s.w
	comp := strings.TrimSpace(s.RecvComputer)
	other := !w.recvSign.isCurrent()
	if comp == "" {
		s.recvErr, s.recvNote = true, "Type the Windows computer's name."
		m.rerender()
		return
	}
	body := map[string]any{"computer": comp, "folder": strings.TrimSpace(s.RecvFolder), "user": "", "password": ""}
	if m.target == "hvhost" {
		body["hyperV"] = true // looked for before anything is installed (rule 706)
	}
	if other {
		u := strings.TrimSpace(w.recvUser.Value)
		body["user"], body["password"] = u, w.recvPass.Value
		if u != "" && w.recvPass.Value == "" {
			s.recvErr, s.recvNote = true, "Type the password for "+u+", or choose your current sign-in."
			m.rerender()
			return
		}
	}
	w.recvPass.SetValue("")
	s.recvBusy, s.recvErr, s.recvFail, s.recvNote = true, false, nil, "Setting up "+comp+"…"
	m.rerender()
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			TargetID   string   `json:"targetId"`
			Port       int      `json:"port"`
			Address    string   `json:"address"`
			Addresses  []string `json:"addresses"`
			Thumbprint string   `json:"thumbprint"`
			Code       string   `json:"code"`
			Computer   string   `json:"computer"`
			Folder     string   `json:"folder"`
		}
		err := api.Post(ctx, "/api/repl/receiverpush", body, &out)
		m.post(func() {
			s.recvBusy = false
			if err != nil {
				s.recvErr, s.recvNote, s.recvFail = true, err.Error(), err
				m.rerender()
				return
			}
			port := out.Port
			if port == 0 {
				port = 44380
			}
			withPort := func(a string) string {
				if strings.Contains(a, ":") {
					return a
				}
				return a + ":" + strconv.Itoa(port)
			}
			addr := comp + ":" + strconv.Itoa(port)
			if out.Address != "" {
				addr = withPort(out.Address)
			}
			var alts []string
			for _, a := range out.Addresses {
				if a = withPort(a); !strings.EqualFold(a, addr) {
					alts = append(alts, a)
				}
			}
			w.recv.SetAlternates(alts)
			if m.target == "hvhost" && out.TargetID != "" {
				s.hostTarget, s.HvTarget = out.TargetID, out.TargetID
				out.Thumbprint, out.Code = "", ""
			}
			w.recv.Fill(&addr, &out.Thumbprint, &out.Code)
			name := out.Computer
			if name == "" {
				name = comp
			}
			s.recvErr, s.recvNote = false, "Target "+name+" is ready"
			if out.Folder != "" {
				s.recvNote += " (saving in " + out.Folder + ")"
			}
			s.recvNote += "."
			m.srvResetRecvCheck()
			m.srvCheckReceiver(false, nil)
			if s.hostTarget != "" {
				m.srvLoad()
			}
		})
	}()
}

// srvCheckReceiver is nwSrvCheckReceiver; with review it keeps the disk
// map only when the same disks are reported, and done gets the result.
func (m *NewMigration) srvCheckReceiver(review bool, done func(string)) {
	s := m.srv()
	addr, thumb, code := s.w.recv.Values()
	complete := func() {
		if done != nil {
			msg := ""
			if s.recvCheckErr {
				msg = "The receiver or source disks could not be verified. Review the connection in Where and recheck."
			}
			done(msg)
			return
		}
		m.rerender()
	}
	if s.hostTarget == "" && (addr == "" || thumb == "" || code == "") {
		s.recvCheckErr, s.recvCheckMsg = true, "Enter the address, 64-character thumbprint and 20-character pairing code under Technical details."
		complete()
		return
	}
	if !m.srvRecvReady() {
		s.recvCheckErr, s.recvCheckMsg = true, "The thumbprint is 64 hex characters and the pairing code is 20 characters."
		complete()
		return
	}
	picked := m.srvPicked()
	agentID := ""
	if len(picked) > 0 {
		agentID = picked[0].Agent
	}
	type prior struct {
		folder  bool
		agent   string
		choices [][2]string
	}
	var pr *prior
	if review && s.recvOk && s.recvCheckedKey == m.srvRecvKey() {
		pr = &prior{folder: s.recvFolderMode, agent: s.diskAgent, choices: m.srvDiskChoices()}
	}
	m.srvResetRecvCheck()
	token := s.checkToken
	current := func() bool { return m.srvState == s && s.checkToken == token }
	s.recvChecking, s.recvCheckErr, s.recvCheckMsg = true, false, "Checking the target…"
	m.renderNav()
	m.relayout()
	alts, target := s.w.recv.Alternates(), s.hostTarget
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			Folder  bool      `json:"folder"`
			Disks   []SrvDisk `json:"disks"`
			Address string    `json:"address"`
			From    string    `json:"from"`
		}
		if alts == nil {
			alts = []string{}
		}
		ask := map[string]any{"action": "receiverdisks", "id": agentID, "address": addr, "alternates": alts, "thumbprint": thumb, "code": code}
		if target != "" {
			ask["target"] = target
		}
		err := api.Post(ctx, "/api/repl/agent", ask, &out)
		var disks []SrvDisk
		var derr error
		needDisks := err == nil && !out.Folder && len(picked) == 1
		if needDisks {
			var dd struct {
				Disks []SrvDisk `json:"disks"`
			}
			derr = api.Post(ctx, "/api/repl/agent", map[string]any{"action": "disks", "id": picked[0].Agent}, &dd)
			disks = dd.Disks
		}
		m.post(func() {
			if !current() {
				return
			}
			s.recvChecking = false
			if err != nil {
				s.recvOk, s.recvCheckedKey, s.recvCheckErr, s.recvCheckMsg = false, "", true, err.Error()
				complete()
				return
			}
			if out.Address != "" && !strings.EqualFold(out.Address, addr) {
				s.w.recv.SetAlternates(append([]string{addr}, s.w.recv.Alt...))
				a := out.Address
				cb := s.w.recv.Changed
				s.w.recv.Changed = nil
				s.w.recv.Fill(&a, nil, nil)
				s.w.recv.Changed = cb
			}
			s.recvOk, s.recvFolderMode, s.recvDisks, s.recvCheckedKey = true, out.Folder, out.Disks, m.srvRecvKey()
			if pr != nil && pr.folder != s.recvFolderMode {
				s.recvOk, s.recvCheckedKey, s.recvCheckErr = false, "", true
				s.recvCheckMsg = "The receiver mode changed. Check the connection and review the destination again."
				complete()
				return
			}
			s.recvCheckErr = false
			from := map[string]string{"agent": " Checked from the server.", "console": " Checked from this computer."}[out.From]
			if s.recvFolderMode {
				s.recvCheckMsg = "Saves VHDX files in a folder." + from
			} else {
				s.recvCheckMsg = "Writes " + plural(len(s.recvDisks), "disk") + " of the new machine." + from
			}
			if needDisks {
				s.agentDisks = nil
				if derr == nil {
					s.agentDisks = disks
				}
				if len(s.agentDisks) == 0 {
					s.recvOk, s.recvCheckErr = false, true
					s.recvCheckMsg = "No source disks found. Check the connection again."
					if derr != nil {
						s.recvCheckMsg = derr.Error()
					}
				} else {
					s.diskAgent = agentID
					if review {
						var ch [][2]string
						if pr != nil && pr.agent == agentID {
							ch = pr.choices
						}
						s.diskTargets = m.srvRestoreChoices(ch)
					} else {
						s.diskTargets = make([]string, len(s.agentDisks))
						for i := range s.agentDisks {
							if i < len(s.recvDisks) {
								s.diskTargets[i] = s.recvDisks[i].Name
							}
						}
					}
				}
			}
			complete()
		})
	}()
}

// srvDiskChoices is nwDiskChoices.
func (m *NewMigration) srvDiskChoices() [][2]string {
	s := m.srv()
	var out [][2]string
	for i, d := range s.agentDisks {
		t := ""
		var hit []SrvDisk
		for _, r := range s.recvDisks {
			if i < len(s.diskTargets) && r.Name == s.diskTargets[i] {
				hit = append(hit, r)
			}
		}
		if len(hit) == 1 {
			t = hit[0].key()
		}
		out = append(out, [2]string{d.key(), t})
	}
	return out
}

// srvRestoreChoices is nwRestoreDiskChoices.
func (m *NewMigration) srvRestoreChoices(choices [][2]string) []string {
	s := m.srv()
	out := make([]string, len(s.agentDisks))
	for i, d := range s.agentDisks {
		k := d.key()
		var prev [][2]string
		for _, c := range choices {
			if c[0] == k {
				prev = append(prev, c)
			}
		}
		if len(prev) != 1 {
			continue
		}
		var match []SrvDisk
		for _, t := range s.recvDisks {
			if t.key() == prev[0][1] {
				match = append(match, t)
			}
		}
		if len(match) == 1 {
			out[i] = match[0].Name
		}
	}
	return out
}

// srvDiskPair is one row of the disk plan.
type srvDiskPair struct {
	Source, Target, TargetDevice string
}

// srvDiskPlan is nwDiskPlan: one mapping drives Where, Review and Start.
func (m *NewMigration) srvDiskPlan(targets []string) ([]srvDiskPair, string, []string) {
	s := m.srv()
	picked := m.srvPicked()
	if s.recvChecking || !s.recvOk || len(picked) != 1 || s.diskAgent != picked[0].Agent || len(s.agentDisks) == 0 {
		return nil, "Check the source and target disks in Where.", nil
	}
	var rows []srvDiskPair
	var used, sources, issues []string
	first := ""
	for i, d := range s.agentDisks {
		name := ""
		if i < len(targets) {
			name = targets[i]
		}
		var matches []SrvDisk
		for _, t := range s.recvDisks {
			if t.Name == name {
				matches = append(matches, t)
			}
		}
		why := ""
		switch {
		case d.ID == "" || contains(sources, d.ID):
			why = "Check the source disk list again. A disk identifier is missing or duplicated."
		case name == "" || len(matches) != 1:
			why = "Choose a unique target for disk " + d.ID + "."
		case contains(used, name):
			why = "Choose a different target for disk " + d.ID + ". " + name + " is already selected."
		case !(d.Size > 0 && matches[0].Size > 0):
			why = "Check the connection again to verify disk sizes."
		case matches[0].Size < d.Size:
			why = name + " is too small for disk " + d.ID + ". Choose at least " + BytesShort(float64(d.Size)) + "."
		}
		sources, used = append(sources, d.ID), append(used, name)
		if first == "" {
			first = why
		}
		issues = append(issues, why)
		p := srvDiskPair{Source: d.ID, Target: name}
		if len(matches) > 0 {
			p.TargetDevice = matches[0].Device
		}
		rows = append(rows, p)
	}
	return rows, first, issues
}

// srvDiskSuggestion is nwDiskSuggestion: largest first, then the
// smallest unused disk that fits; a valid manual choice wins ties.
func (m *NewMigration) srvDiskSuggestion() []string {
	s := m.srv()
	count := map[string]int{}
	for _, t := range s.recvDisks {
		count[t.Name]++
	}
	var remaining []SrvDisk
	for _, t := range s.recvDisks {
		if t.Name != "" && t.Size > 0 && count[t.Name] == 1 {
			remaining = append(remaining, t)
		}
	}
	order := make([]int, len(s.agentDisks))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return s.agentDisks[order[a]].Size > s.agentDisks[order[b]].Size })
	result := make([]string, len(s.agentDisks))
	for _, i := range order {
		d := s.agentDisks[i]
		if d.Size <= 0 {
			return nil
		}
		best := -1
		cur := ""
		if i < len(s.diskTargets) {
			cur = s.diskTargets[i]
		}
		for j, t := range remaining {
			if t.Size < d.Size {
				continue
			}
			if best < 0 || t.Size < remaining[best].Size || (t.Size == remaining[best].Size && t.Name == cur) {
				best = j
			}
		}
		if best < 0 {
			return nil
		}
		result[i] = remaining[best].Name
		remaining = append(remaining[:best], remaining[best+1:]...)
	}
	return result
}

// renderSrvWhere is renderNwSrvWhere.
func (m *NewMigration) renderSrvWhere() {
	s := m.srv()
	w := s.w
	l := m.srvLocal()
	comp := m.st.ComputerName
	if comp == "" {
		comp = "this computer"
	}
	if h := strings.TrimSpace(s.Hosts); h != "" {
		note := bodyText("Source servers to set up: "+h+".", 12, ui.WeightNormal, "#74551f")
		kids := []ui.Widget{note}
		if m.target == "here" || m.target == "hvhost" && s.hostTarget != "" {
			ib := ui.SecondaryButton("Install agents on these servers now", "", func() { m.srvInstall(nil) })
			ib.Disabled = m.srvPushing()
			kids = append(kids, ib)
		}
		row := ui.HBox(4, kids...)
		row.Align = ui.AlignCenter
		nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		nb.Children = []ui.Widget{row}
		m.add(spaceOver(6, 0, nb))
	}
	if m.target == "here" {
		if !m.srvHere() {
			m.add(m.alert("This computer (" + comp + ") is not a Hyper-V host. Choose Another Hyper-V host to run the migration from here."))
			return
		}
		m.heading("Folder for the copies on this host")
		def := l.DefaultFolder
		if l.Running {
			w.folder.Disabled = true
			if w.folder.Value != l.Folder {
				cb := w.folder.OnChange
				w.folder.OnChange = nil
				w.folder.SetValue(l.Folder)
				w.folder.OnChange = cb
			}
			m.add(pageField("Copies are saved in", upTo(520, w.folder)), formHelp("This computer already saves copies here, so every job to this host uses this folder."))
		} else {
			w.folder.Disabled = false
			if def == "" {
				w.folder.Placeholder = `C:\ClusterStorage\Volume1\Replicas`
			} else {
				w.folder.Placeholder = def
			}
			hf := def
			if hf == "" {
				hf = "the host's default folder"
			}
			note := formHelp("Empty uses " + hf + ". A Cluster Shared Volume lets the new VMs be highly available.")
			m.add(pageField("Copies are saved in", upTo(520, w.folder, PathBrowse(m.api, m.Post, w.folder, note, PathPick{Title: "Choose the folder for the copies"}))), note)
		}
		on := l.Computer
		if on == "" {
			on = comp
		}
		m.add(formHelp("Each server's disks are saved as SERVER-disk0.vhdx, SERVER-disk1.vhdx and so on. This host is prepared and paired with the jobs for you: there is no pairing code, thumbprint or Receive panel to set up. Keep this application open on " + on + " while servers replicate."))
		return
	}
	hv := m.target == "hvhost"
	if hv && m.renderHvHost() {
		return
	}
	tgt := vmTargetName(m.target)
	if m.target == "physical" {
		tgt = "the new physical server"
	}
	if !hv {
		m.heading("Target machine on " + tgt)
	}
	if hv {
		m.add(formHelp("Type the Hyper-V host that will run the new VMs. This application sets it up to receive the copies, over PowerShell remoting."))
	} else if m.target == "physical" {
		m.add(formHelp("Set up a running Windows server below to receive copies, or boot the physical server from media and enter its connection details under Technical details."))
	} else {
		m.add(formHelp("Set up a running Windows VM on " + tgt + " below to receive copies, or boot a new VM there from media and enter its connection details under Technical details."))
	}
	ct := "Target Windows computer (name or address)"
	if hv {
		ct = "Hyper-V host (name or address)"
	}
	cf := pageField(ct, w.recvComputer)
	ff := pageField("Folder on it for copies (optional)", w.recvFolder)
	m.two(cf, ff)
	m.add(spaceOver(8, 0, w.recvSign.box))
	m.two(w.recvUserF, w.recvPassF)
	pt := "Start the receiver on it"
	if hv {
		pt = "Set up this host"
	}
	if strings.TrimSpace(s.Hosts) != "" {
		pt = "Set up source and target"
		if s.recvBusy {
			pt = "Setting up…"
		}
	} else if s.recvBusy && hv {
		pt = "Setting up…"
	} else if s.recvBusy {
		pt = "Starting…"
	}
	pb := ui.PrimaryButton(pt, m.srvSetupBoth)
	if pb.Disabled = s.recvBusy; s.recvBusy {
		pb.Tooltip = "Setting up " + strings.TrimSpace(s.RecvComputer) + ". This can take a few minutes."
	}
	pmsg := formHelp(s.recvNote)
	if s.recvErr {
		pmsg.Tone = ui.ToneBad
	}
	prow := ui.HBox(10, pb, grow(pmsg))
	if s.recvErr && s.recvFail != nil && s.recvNote == s.recvFail.Error() {
		more := newFailDetails(func() *ui.Ctx { return m.ctx })
		more.set(s.recvFail)
		prow.Children = append(prow.Children, more.w)
	}
	prow.Align = ui.AlignCenter
	m.add(under8(prow))
	if s.recvCheckMsg != "" {
		c := formHelp(s.recvCheckMsg)
		if s.recvCheckErr {
			c.Tone = ui.ToneBad
		}
		m.add(c)
	}
	if hv {
		return
	}
	// Technical details opens as a right-side drawer (rule 330).
	m.add(under8(ui.HBox(0, foldText("Technical details", 12.5, true, "#1f5fbf", func() { m.openFold("Technical details", m.srvTechBody) }), ui.Spacer())))
	picked := m.srvPicked()
	if s.recvOk && !s.recvFolderMode && !s.recvChecking && len(picked) == 1 {
		if s.diskAgent != picked[0].Agent {
			m.srvCheckReceiver(false, nil)
			return
		}
		m.renderSrvDiskMap()
	}
}

// srvTechBody is the Technical details: the receiver's address, the
// finder, thumbprint and code, Check connection and boot media.
func (m *NewMigration) srvTechBody() ui.Widget {
	s := m.srv()
	w := s.w
	ct := "Check connection"
	if s.recvChecking {
		ct = "Checking…"
	}
	check := ui.SecondaryButton(ct, "", func() { m.srvCheckReceiver(false, nil) })
	check.Disabled = s.recvChecking
	media := ui.NewLinkButton("Build boot media in Receive and send disks", func() {
		if m.OpenTool != nil {
			m.OpenTool("diskcopy")
		}
	})
	tf, cf := pageField("Certificate thumbprint", w.recv.Thumb), pageField("Pairing code", w.recv.Code)
	tf.Base().Grow, cf.Base().Grow = 1, 1
	row := ui.HBox(12, check, media, ui.Spacer())
	row.Align = ui.AlignCenter
	return ui.VBox(2,
		pageField("Receiver address (with :port if not 44380)", upTo(520, w.recv.Address)),
		spaceOver(4, 0, w.finder.Widget()),
		endRow(tf, cf),
		spaceOver(6, 0, row))
}

// renderSrvDiskMap is renderNwDiskMap.
func (m *NewMigration) renderSrvDiskMap() {
	s := m.srv()
	m.heading("Disk mapping")
	m.add(spaceOver(8, 14, formHelp("Each selected target disk will be overwritten. Match the full source disk size, even when only part of the disk is used.")))
	_, planErr, issues := m.srvDiskPlan(s.diskTargets)
	for len(s.diskTargets) < len(s.agentDisks) {
		s.diskTargets = append(s.diskTargets, "")
	}
	for i, d := range s.agentDisks {
		i, d := i, d
		src := ui.VBox(1, bodyText(d.label(), 14, ui.WeightBold, "#1b2333"))
		var used int64
		knownUse := false
		for _, v := range d.Volumes {
			if v.Used > 0 {
				knownUse = true
				used += v.Used
			}
		}
		if knownUse {
			src.Children = append(src.Children, formHelp(BytesShort(float64(used))+" used on volumes reporting usage"))
		}
		if d.System {
			src.Children = append(src.Children, formHelp("Required for startup."))
		}
		opts := []ui.Option{{Value: "", Text: "Choose a target disk"}}
		for _, t := range s.recvDisks {
			txt := t.Name + " · " + BytesShort(float64(t.Size))
			if t.Label != "" {
				txt += " · " + t.Label
			}
			if t.Size < d.Size {
				txt += " (too small)"
			}
			opts = append(opts, ui.Option{Value: t.Name, Text: txt})
		}
		sel := pageSelect(opts, s.diskTargets[i])
		sel.Label = "Target for " + d.label()
		sel.OnChange = func(v string) {
			s.diskTargets[i], s.confirmed, s.preview = v, false, false
			m.rerender()
		}
		why := planErr
		if issues != nil {
			why = issues[i]
		}
		fit := ""
		tone := ui.ToneMuted
		if why != "" {
			fit, tone = why, ui.ToneBad
		} else {
			for _, t := range s.recvDisks {
				if t.Name == s.diskTargets[i] {
					if t.Size == d.Size {
						fit = "Same size"
					} else {
						fit = BytesShort(float64(t.Size-d.Size)) + " larger"
					}
				}
			}
			if fit == "" {
				fit = "Choose a target disk."
			}
		}
		fl := formHelp(fit)
		fl.Tone = tone
		dest := ui.VBox(4, pageField("Destination disk", upTo(520, sel)), spaceOver(4, 0, fl))
		// .nw-disk-pair: 1 to 1.15 under a line, on one middle.
		one, two := newPfCell(1, 1, src), newPfCell(1, 1, dest)
		one.Base().Grow, two.Base().Grow = 1, 1.15
		row := ui.HBox(8, one, two)
		row.Align = ui.AlignCenter
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Border: x.Theme.Line, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 8}}
		}
		m.add(row)
	}
	sug := ui.SecondaryButton("Preview size matches", "", func() { s.preview = !s.preview; m.rerender() })
	sug.Grow = 1
	m.add(under8(ui.HBox(0, sug)))
	if !s.preview {
		return
	}
	choices := m.srvDiskSuggestion()
	var kids []ui.Widget
	if _, err, _ := m.srvDiskPlan(choices); len(choices) == 0 || err != "" {
		kids = append(kids, formHelp("No complete match. Check disk sizes and the number of available targets. Your selections are unchanged."))
	} else {
		changed := false
		for i, t := range choices {
			changed = changed || t != s.diskTargets[i]
		}
		head := "The current selections already match by capacity."
		if changed {
			head = "Proposed destinations by capacity"
		}
		kids = append(kids, bodyText(head, 14, ui.WeightBold, "#1b2333"))
		for i, t := range choices {
			var size int64
			for _, x := range s.recvDisks {
				if x.Name == t {
					size = x.Size
				}
			}
			line := s.agentDisks[i].label() + " to " + t + " (" + BytesShort(float64(size)) + ")"
			switch {
			case t == s.diskTargets[i]:
				line += " - unchanged"
			case s.diskTargets[i] != "":
				line += " - replaces " + s.diskTargets[i]
			}
			kids = append(kids, formHelp(line))
		}
		if changed {
			kids = append(kids, formHelp("Confirm the physical disks before starting. Applying these selections only changes this plan."))
			kids = append(kids, ui.HBox(0, ui.SecondaryButton("Use these matches", "", func() {
				if _, err, _ := m.srvDiskPlan(choices); err != "" {
					return
				}
				s.diskTargets, s.confirmed, s.preview = choices, false, false
				m.rerender()
			}), ui.Spacer()))
		}
	}
	m.add(under8(ui.VBox(1, kids...)))
}

// srvWhereWhy is nwWhyNot(1) for the servers.
func (m *NewMigration) srvWhereWhy() string {
	s := m.srv()
	if m.target == "here" {
		if !m.srvHere() {
			return "This computer is not a Hyper-V host. Pick another target, or run this application on the Hyper-V host."
		}
		if s.Folder != "" && !m.srvLocal().Running && !nwFullPath(s.Folder, false) {
			return "Type a full path for the copies, or leave it empty for the default."
		}
		return ""
	}
	a, t, c := s.w.recv.Values()
	if m.target == "hvhost" && s.hostTarget == "" {
		if s.recvBusy {
			return "Setting up the host…"
		}
		return "Choose the Hyper-V host above, or set one up."
	}
	if why := m.hvNot(); why != "" {
		return why
	}
	if s.hostTarget == "" && (a == "" || t == "" || c == "") {
		return "Set up the target above, or enter its connection details under Technical details."
	}
	if !m.srvRecvReady() {
		return "Enter the receiver address, 64-character thumbprint and 20-character pairing code under Technical details."
	}
	if s.recvChecking {
		return "Checking the target…"
	}
	if !s.recvOk {
		if s.recvCheckErr && s.recvCheckMsg != "" {
			return s.recvCheckMsg
		}
		return "Check the target above."
	}
	picked := m.srvPicked()
	if !s.recvFolderMode && len(picked) > 1 {
		return "A boot-media target writes the disks of one machine at a time. Tick one server in What, or set up a running Windows target."
	}
	if !s.recvFolderMode && len(picked) == 1 && len(s.agentDisks) > len(s.recvDisks) {
		return "The target only has " + plural(len(s.recvDisks), "disk") + ", but " + picked[0].Name + " has " + plural(len(s.agentDisks), "disk") + "."
	}
	if !s.recvFolderMode {
		_, err, _ := m.srvDiskPlan(s.diskTargets)
		return err
	}
	return ""
}

// --- How and When ---------------------------------------------------

var srvIntervals = []ui.Option{{Value: "0", Text: "Continuously"}, {Value: "5", Text: "Every 5 minutes"}, {Value: "15", Text: "Every 15 minutes"}, {Value: "30", Text: "Every 30 minutes"}, {Value: "60", Text: "Every hour"}, {Value: "240", Text: "Every 4 hours"}, {Value: "1440", Text: "Once a day"}}

var srvEvery = map[int]string{0: "continuously", 5: "every 5 minutes", 15: "every 15 minutes", 30: "every 30 minutes", 60: "every hour", 240: "every 4 hours", 1440: "once a day"}

// srvInt is nwSrvInt.
func srvInt(v string, min, max int) bool {
	v = strings.TrimSpace(v)
	if v == "" || strings.Trim(v, "0123456789") != "" {
		return false
	}
	n, err := strconv.Atoi(v)
	return err == nil && n >= min && n <= max
}

// srvHowWhy is nwSrvHowWhy.
func (m *NewMigration) srvHowWhy() string {
	s := m.srv()
	if !srvInt(s.RPO, 1, 10080) {
		return "Type the recovery point alert as a number of minutes from 1 to 10080."
	}
	if !srvInt(s.Limit, 0, 100000) || !srvInt(s.Biz, 0, 100000) {
		return "Type the bandwidth limits as numbers of Mbps (0 for none), under Advanced."
	}
	return ""
}

// renderSrvHow is renderNwSrvHow.
func (m *NewMigration) renderSrvHow() {
	s := m.srv()
	w := s.w
	m.heading("Options for the replication jobs")
	iv := pageSelect(srvIntervals, strconv.Itoa(s.Interval))
	iv.OnChange = func(v string) { s.Interval, _ = strconv.Atoi(v); m.renderNav() }
	a, b := pageField("Replicate", iv), pageField("Alert when the copy is older than (minutes)", w.rpo)
	m.two(a, b)

	picked := m.srvPicked()
	if len(picked) > 0 && !srvHasSource(picked, s.svcCur) {
		s.svcCur = svcSourceID(picked[0])
	}
	var cur JobRow
	for _, r := range picked {
		if svcSourceID(r) == s.svcCur {
			cur = r
		}
	}
	name := "source server"
	if len(picked) > 0 {
		name = svcSourceName(cur)
	}
	if w.services.Value != s.serviceMap[s.svcCur] {
		w.services.SetValue(s.serviceMap[s.svcCur])
	}
	noStops := nwCheck("No services need to stop on this source", false, nil)
	noStops.Tooltip = noStopsNote
	syncNone := func() {
		id := s.svcCur
		noStops.Disabled = id == "" || len(svcNames(w.services.Value)) > 0
		if noStops.Disabled {
			delete(s.noStops, id)
		}
		noStops.Checked = !noStops.Disabled && s.noStops[id]
	}
	w.services.OnChange = func(v string) {
		if s.svcCur != "" {
			s.serviceMap[s.svcCur] = v
		}
		syncNone()
		m.relayout()
	}
	w.services.Disabled = s.svcCur == ""
	noStops.OnChange = func(on bool) {
		if s.svcCur != "" {
			s.noStops[s.svcCur] = on
		}
	}
	pick := ui.SecondaryButton("Select services...", "", func() {
		if s.svcCur == "" || m.ctx == nil {
			return
		}
		j := &Jobs{api: m.api, ctx: m.ctx, Post: m.Post, Relayout: m.Relayout}
		j.openServices(cur, w.services.Value, func(v string) {
			w.services.SetValue(v)
			m.relayout()
		})
	})
	pick.Disabled = s.svcCur == ""
	pick.Tooltip = "Read services from " + name
	var svcKids []ui.Widget
	if len(picked) > 1 {
		var opts []ui.Option
		for _, r := range picked {
			opts = append(opts, ui.Option{Value: svcSourceID(r), Text: svcSourceName(r)})
		}
		src := pageSelect(opts, s.svcCur)
		src.Label = "Source server for service choices"
		src.OnChange = func(v string) { s.svcCur = v; m.rerender() }
		src.FixedW, src.Height = 165, 28
		svcKids = append(svcKids, src)
	}
	svcKids = append(svcKids, grow(pageField("Services to stop on "+name+" at cutover", w.services)), pick)
	svcRow := ui.HBox(8, svcKids...) // .svc-field: one row, on one baseline
	svcRow.Align = ui.AlignEnd
	m.add(svcRow)
	syncNone()
	m.add(noStops)
	m.add(nwCheck(shutdownLabel(picked), s.Shutdown, func(on bool) { s.Shutdown = on; m.renderNav() }))
	lv := pageSelect([]ui.Option{{Value: "", Text: "Fast: least processor time"}, {Value: "normal", Text: "Normal: smaller on slow links"}, {Value: "best", Text: "Best: smallest, for slow WAN links"}}, s.level)
	lv.Label = "Compression level"
	lv.Disabled = !s.Compress
	lv.OnChange = func(v string) { s.level = v }
	comp := nwCheck("Compress data on the network", s.Compress, func(on bool) { s.Compress = on; lv.Disabled = !on; m.relayout() })
	cr := ui.HBox(10, comp, lv, ui.Spacer())
	cr.Align = ui.AlignCenter
	m.add(spaceOver(5, 0, cr))
	m.add(m.drawerButton("Advanced: bandwidth, last-round read, live copy", func() ui.Widget {
		hs, he := hourSelect(24, s.BizStart), hourSelect(24, s.BizEnd)
		hs.Label, he.Label = "Business hours start", "Business hours end"
		hs.OnChange = func(v string) { s.BizStart, _ = strconv.Atoi(v) }
		he.OnChange = func(v string) { s.BizEnd, _ = strconv.Atoi(v) }
		lf, bf := pageField("Bandwidth limit, Mbps (0 for none)", w.limit), pageField("During business hours, Mbps (0 for none)", w.biz)
		hf := pageField("Business hours (each server's own time)", ui.HBox(8, grow(hs), grow(he)))
		lf.Base().Grow, bf.Base().Grow, hf.Base().Grow = 1, 1, 1
		return ui.VBox(12, endRow(lf, bf, hf),
			nwCheck("Read every used block in the last round (safest, takes longer)", s.FullRead, func(on bool) { s.FullRead = on }),
			nwCheck("Copy volumes as they are if Volume Shadow Copy is unavailable", s.Live, func(on bool) { s.Live = on }))
	}))
}

func srvHasSource(rows []JobRow, id string) bool {
	for _, r := range rows {
		if svcSourceID(r) == id {
			return true
		}
	}
	return false
}

// renderSrvWhen is renderNwSrvWhen.
func (m *NewMigration) renderSrvWhen() {
	s := m.srv()
	every := srvEvery[s.Interval]
	if every == "" {
		every = "on its schedule"
	}
	m.heading("When does copying start?")
	m.add(formHelp("As soon as you press Start. Each server's first full copy starts within a few seconds while it keeps running; after that it replicates " + every + ", and you are alerted when a copy is older than " + s.RPO + " minutes."))
	m.heading("When does each server cut over?")
	m.add(formHelp("When you choose, from Status, once its first copy has finished (In sync): Cut over now, or at a time you set, for the servers you select. Test failover first if you like: it starts a test VM on differencing disks, disconnected from the network, while replication carries on."))
	m.add(spaceOver(4, 0, formHelp("At cutover, each source stops its selected services before the final copy. Review the choices for each server before starting.")))
}

// --- Review and Start -----------------------------------------------

// srvServicePlan is nwServicePlan.
func (m *NewMigration) srvServicePlan(rows []JobRow) []struct {
	Reviewed bool
	Text     string
} {
	s := m.srv()
	var out []struct {
		Reviewed bool
		Text     string
	}
	for _, r := range rows {
		id := svcSourceID(r)
		names := svcNames(s.serviceMap[id])
		rev := len(names) > 0 || s.noStops[id]
		t := "no services selected"
		switch {
		case len(names) > 0:
			t = strings.Join(names, ", ")
		case rev:
			t = "no stops required"
		}
		out = append(out, struct {
			Reviewed bool
			Text     string
		}{rev, svcSourceName(r) + " (" + t + ")"})
	}
	return out
}

func (m *NewMigration) srvPlans() []struct{ ID, Name string } {
	var out []struct{ ID, Name string }
	if m.as != nil {
		for _, p := range m.as.Summary.Plans {
			out = append(out, struct{ ID, Name string }{p.ID, p.Name})
		}
	}
	return out
}

// srvDefaultPlanName is nwSrvDefaultPlanName.
func (m *NewMigration) srvDefaultPlanName() string {
	base := "Replication " + m.Now().Format("2006-01-02")
	taken := map[string]bool{}
	for _, p := range m.srvPlans() {
		taken[strings.ToLower(p.Name)] = true
	}
	if !taken[strings.ToLower(base)] {
		return base
	}
	for n := 2; n <= 99; n++ {
		c := base + " (" + strconv.Itoa(n) + ")"
		if !taken[strings.ToLower(c)] {
			return c
		}
	}
	return base
}

// srvPlanSummary is nwSrvPlanSummary.
func (m *NewMigration) srvPlanSummary() string {
	s := m.srv()
	switch s.PlanChoice {
	case "":
		return "Not added to a plan"
	case "new":
		n := strings.TrimSpace(s.PlanName)
		if n == "" {
			n = m.srvDefaultPlanName()
		}
		return "New plan: " + n
	}
	for _, p := range m.srvPlans() {
		if p.ID == s.PlanChoice {
			return "Add to plan: " + p.Name
		}
	}
	return "Add to chosen plan"
}

// srvChecks is nwSrvChecks.
func (m *NewMigration) srvChecks() []nwChk {
	var list []nwChk
	add := func(st, t, fix string) { list = append(list, nwChk{S: st, T: t, Fix: fix}) }
	s := m.srv()
	l := m.srvLocal()
	picked := m.srvPicked()
	comp := l.Computer
	if comp == "" {
		comp = m.st.ComputerName
	}
	physical := m.target != "here" && s.recvOk && !s.recvFolderMode
	devices := false
	if physical {
		for _, d := range s.recvDisks {
			if d.Device != "" && contains(s.diskTargets, d.Name) {
				devices = true
			}
		}
	}
	level := ""
	if s.Compress {
		level = s.level
	}
	for _, e := range mcGroupFull(picked, s.noStops, level, physical, devices, physical && len(s.w.recv.Alternates()) > 0, m.Now()) {
		add(e.S, e.T, "how")
	}
	if h := strings.TrimSpace(s.Hosts); h != "" {
		add("block", "Install or clear the typed source servers ("+h+") in What or Where before starting.", "what")
	}
	if m.target == "here" {
		if m.srvHere() {
			add("ok", "This computer ("+comp+") is a Hyper-V host: it receives the copies and later runs the new VMs.", "")
		} else {
			add("block", "This computer is not a Hyper-V host. Run this application on the Hyper-V host that will run the new VMs.", "")
		}
	} else {
		addr, _, _ := s.w.recv.Values()
		if why := m.hvNot(); why != "" {
			add("block", why, "where")
		}
		if s.recvOk {
			what := "writes " + plural(len(s.recvDisks), "disk") + " directly"
			if s.recvFolderMode {
				what = "saves VHDX files"
			}
			who := "Target"
			if h := m.pairedHost(); h != nil {
				who = "Hyper-V host " + h.Name
			}
			add("ok", who+" at "+addr+" answered ("+what+").", "")
		} else {
			add("block", "Set up or check the target in Where before starting.", "where")
		}
		if s.recvOk && !s.recvFolderMode && len(picked) > 1 {
			add("block", "A boot-media target writes the disks of one machine at a time. Tick one server in What, or set up a running Windows target.", "")
		}
		if s.recvOk && !s.recvFolderMode && len(picked) == 1 {
			rows, err, _ := m.srvDiskPlan(s.diskTargets)
			if err != "" {
				add("block", err, "where")
			} else {
				for i, p := range rows {
					d := s.agentDisks[i]
					var size int64
					for _, x := range s.recvDisks {
						if x.Name == p.Target {
							size = x.Size
						}
					}
					add("ok", d.label()+" fits "+p.Target+" ("+BytesShort(float64(size))+").", "")
					for _, v := range d.Volumes {
						if contains([]string{"spanned", "striped", "mirrored", "lvm"}, v.Kind) {
							add("warn", "Disk "+d.ID+" has a "+v.Kind+" volume. Verify that every member disk is included before starting.", "where")
						}
					}
				}
			}
		}
		if s.recvOk && !s.recvFolderMode && len(picked) == 1 && len(s.agentDisks) > len(s.recvDisks) {
			add("block", "The target only has "+plural(len(s.recvDisks), "disk")+", but "+picked[0].Name+" has "+plural(len(s.agentDisks), "disk")+".", "")
		}
	}
	if why := m.srvHowWhy(); why != "" {
		add("block", why, "how")
	} else if rpo, _ := strconv.Atoi(s.RPO); s.Interval > rpo {
		add("warn", "The copy interval exceeds the alert threshold. Alerts can fire between scheduled copies.", "how")
	}
	if s.Live {
		add("warn", "Reading live data after a snapshot failure can produce an inconsistent copy.", "how")
	}
	if !s.Shutdown {
		add("warn", "Isolate the original server before reusing its name or IP address.", "how")
	}
	for _, p := range m.srvServicePlan(picked) {
		if p.Reviewed {
			add("ok", "Cutover services: "+p.Text+".", "how")
		} else {
			add("unknown", "Cutover services: "+p.Text+". Check whether applications need to stop for the final copy.", "how")
		}
	}
	if len(picked) > 0 {
		verb := " answer"
		if len(picked) == 1 {
			verb = " answers"
		}
		add("ok", plural(len(picked), "server")+verb+" and can take a job.", "what")
	} else {
		add("block", "Tick at least one server whose agent answers (in What).", "what")
	}
	var gone []JobRow
	for _, r := range m.srvCandidates() {
		if s.Picks[r.Key] && srvPickWhy(r) != "" {
			gone = append(gone, r)
		}
	}
	if len(gone) > 0 {
		add("warn", srvNames(gone, 0)+" can no longer take a job and "+nwIt(len(gone), "is", "are")+" left out: "+srvPickWhy(gone[0]), "")
	}
	if m.target == "here" {
		if s.Folder != "" && !l.Running && !nwFullPath(s.Folder, false) {
			add("block", `Type a full path for the copies, such as C:\ClusterStorage\Volume1\Replicas, or leave it empty for the default (in Where).`, "")
		}
		if l.Running {
			add("ok", "This host saves the copies in "+l.Folder+" (it is already running).", "")
		} else {
			f := s.Folder
			if f == "" {
				f = l.DefaultFolder
			}
			if f == "" {
				f = "the default folder"
			}
			add("ok", "This host saves the copies in "+f+" and is started and paired for the jobs.", "")
		}
		if m.as != nil && m.as.IsAdministrator != nil && !*m.as.IsAdministrator {
			add("warn", "This application is not running as administrator. Starting VMs from the copies later needs administrator rights.", "")
		}
		add("warn", "Keep this application open on this host while the servers replicate.", "")
	}
	if s.PlanChoice != "" && s.PlanChoice != "new" {
		found := false
		for _, p := range m.srvPlans() {
			found = found || p.ID == s.PlanChoice
		}
		if !found {
			add("block", "This replication plan is no longer available. Choose a plan below.", "plan")
		}
	}
	if s.PlanChoice == "new" {
		nm := strings.TrimSpace(s.PlanName)
		if nm == "" {
			add("block", "Name the replication plan below, or choose an existing plan.", "name")
		} else {
			for _, p := range m.srvPlans() {
				if strings.EqualFold(p.Name, nm) {
					add("block", "A plan named "+nm+" already exists. Choose another name or pick it from Plan below.", "name")
					break
				}
			}
		}
	}
	return list
}

// srvReviewWhy is nwSrvReviewWhy.
func (m *NewMigration) srvReviewWhy() string {
	for _, c := range m.reviewChecks() {
		if c.S == "block" {
			return c.T
		}
	}
	n := len(m.srvPicked())
	if m.needBox() && !m.srv().confirmed {
		return `Tick "I understand" to start replicating ` + plural(n, "server") + "."
	}
	return ""
}

// srvSummary is nwStepSummary for the servers flow.
func (m *NewMigration) srvSummary(i int) string {
	s := m.srv()
	switch i {
	case 0:
		if n := len(m.srvPicked()); n > 0 {
			return plural(n, "server")
		}
		if h := strings.TrimSpace(s.Hosts); h != "" {
			return h
		}
		return "0 servers"
	case 1:
		return NwTargetInfo[m.target][0]
	case 2:
		if md := ModeByID(m.method); md != nil {
			return md.Name
		}
		return m.method
	case 3:
		return "Starts now"
	case 4:
		if s.PlanID != "" || len(s.agents) > 0 {
			return "Started"
		}
	}
	return ""
}

// renderSrvReview is renderNwSrvReview.
func (m *NewMigration) renderSrvReview() {
	s := m.srv()
	w := s.w
	if m.as == nil && !m.asAsked {
		m.asAsked = true
		m.srvLoad()
	}
	if s.PlanChoice == "new" && s.PlanName == "" {
		s.PlanName = m.srvDefaultPlanName()
		w.planName.SetValue(s.PlanName)
	}
	picked := m.srvPicked()
	l := m.srvLocal()
	comp := l.Computer
	if comp == "" {
		comp = m.st.ComputerName
	}
	m.heading("Check and start")
	var sum [][3]string
	row := func(k, v string, step int) { sum = append(sum, [3]string{k, v, strconv.Itoa(step)}) }
	row("What", plural(len(picked), "server")+": "+srvNames(picked, 12), 0)
	if m.target == "here" {
		f := l.Folder
		if !l.Running {
			f = s.Folder
			if f == "" {
				f = l.DefaultFolder
			}
			if f == "" {
				f = "the default folder"
			}
		}
		row("Where", "This Hyper-V host ("+comp+"), copies in "+f+".", 1)
	} else {
		addr, _, _ := w.recv.Values()
		mode := " (direct disk copy)"
		if s.recvFolderMode {
			mode = " (VHDX folder)"
		}
		where := vmTargetName(m.target) + ", target " + addr + mode
		if h := m.pairedHost(); h != nil {
			where = "Hyper-V host " + h.Name + " at " + addr
			if h.Folder != "" {
				where += ", copies in " + h.Folder
			}
			where += ". The new VMs run there"
		}
		row("Where", where+".", 1)
		if s.recvOk && !s.recvFolderMode {
			rows, _, _ := m.srvDiskPlan(s.diskTargets)
			for i, p := range rows {
				row(s.agentDisks[i].label(), "Overwrite "+p.Target, 1)
			}
		}
	}
	how := "Agent replication, " + srvEvery[s.Interval] + ", alert after " + s.RPO + " minutes"
	if s.Compress {
		how += ", compressed"
	}
	if lim, _ := strconv.Atoi(s.Limit); lim > 0 {
		how += ", bandwidth limited"
	} else if biz, _ := strconv.Atoi(s.Biz); biz > 0 {
		how += ", bandwidth limited"
	}
	if s.Shutdown {
		how += ", shuts down each source after the final copy"
	}
	row("How", how+".", 2)
	var svc []string
	for _, p := range m.srvServicePlan(picked) {
		svc = append(svc, p.Text)
	}
	st := strings.Join(svc, " / ")
	if st == "" {
		st = "None selected"
	}
	row("Services to stop", st, 2)
	row("When", "Copying starts now; each server cuts over when you choose in Status.", 3)
	row("Plan", m.srvPlanSummary(), -1)
	m.summary(sum)

	m.heading("Checks")
	checks := m.reviewChecks()
	m.reviewHeader(checks)
	list := ui.VBox(3.5)
	shown := 0
	for _, c := range checks {
		if m.issuesOnly && c.S == "ok" {
			continue
		}
		shown++
		list.Children = append(list.Children, m.checkRow(c))
	}
	if shown == 0 && m.issuesOnly {
		m.add(formHelp("No issues to show. Clear Hide passed checks to see all results."))
	} else {
		m.add(mvTopPx(5.6, list))
	}

	opts := []ui.Option{{Value: "new", Text: "Create a new replication plan"}}
	for _, p := range m.srvPlans() {
		opts = append(opts, ui.Option{Value: p.ID, Text: p.Name + m.planKindText(p.ID)})
	}
	opts = append(opts, ui.Option{Value: "", Text: "Do not add to a plan"})
	w.planPick = pageSelect(opts, s.PlanChoice)
	w.planPick.Label = "Plan"
	w.planPick.OnChange = func(v string) {
		s.PlanChoice, s.confirmed = v, false
		m.rerender()
	}
	left := ui.VBox(4, pageField("Plan", w.planPick), formHelp("Groups these servers in Jobs so you can watch, sync and cut them over together."))
	var right ui.Widget = ui.Spacer()
	if s.PlanChoice == "new" {
		right = pageField("Name of the new plan", w.planName)
	}
	m.two(left, right)
	if m.needBox() {
		w.reviewTick = ui.NewConfirmTick("I understand Start creates "+plural(len(picked), "replication job")+" and starts copying", func(on bool) {
			s.confirmed = on
			m.renderNav()
		})
		typedAs(w.reviewTick, strconv.Itoa(len(picked)), countLabel(len(picked), "replication jobs"))
		w.reviewTick.Checked = s.confirmed
		m.add(spaceOver(6, 5, w.reviewTick))
	}
	m.add(formHelp("Start creates one replication job per server and starts its first copy. Copies only read the servers; nothing is shut down until a cutover."))
	if m.reviewErr != "" && !m.rechecking {
		e := formHelp(m.reviewErr)
		e.Tone = ui.ToneBad
		m.add(e)
	}
}

// srvRecheck is nwRecheck for the servers: the server list, then the
// receiver again with the disk map kept only when nothing changed.
func (m *NewMigration) srvRecheck() {
	s := m.srv()
	if m.step != 4 || m.busy || m.rechecking || s.recvChecking {
		return
	}
	m.rechecking, m.reviewErr, m.recheckedAt, s.confirmed = true, "", "", false
	m.rerender()
	finish := func(msg string) {
		m.rechecking, m.reviewErr = false, msg
		if msg == "" {
			m.recheckedAt = clockOf(m.Now(), true)
		}
		m.rerender()
	}
	m.asLoad(func(err error) {
		if err != nil {
			finish("Could not refresh the server list. Recheck before starting.")
			return
		}
		if m.target != "here" {
			m.srvCheckReceiver(true, finish)
			return
		}
		finish("")
	})
}

// srvStartAsk is nwStartAsk for the servers (cfmAsk in prompt style).
func (m *NewMigration) srvStartAsk() {
	if m.busy || m.srvReviewWhy() != "" {
		return
	}
	if m.confirmStyle() != "prompt" || m.ctx == nil {
		m.srvStart()
		return
	}
	picked := m.srvPicked()
	cfmAskAlways(m.ctx, "Start replicating "+plural(len(picked), "server"), []string{
		"Start creates one replication job per server and starts its first copy. Copies only read the servers; nothing is shut down until a cutover.",
		nwIt(len(picked), "This changes: ", "This changes all "+strconv.Itoa(len(picked))+": ") + srvNames(picked, 0) + ".",
	}, "Start", m.srvStart)
}

// srvTemplate is nwSrvStart's job template.
func (m *NewMigration) srvTemplate(picked []JobRow) map[string]any {
	s := m.srv()
	l := m.srvLocal()
	local := m.target == "here"
	addr, thumb, code := s.w.recv.Values()
	rpo, _ := strconv.Atoi(s.RPO)
	lim, _ := strconv.Atoi(s.Limit)
	biz, _ := strconv.Atoi(s.Biz)
	level := ""
	if s.Compress {
		level = s.level
	}
	t := map[string]any{"local": local, "folder": "", "receiver": map[string]any{"address": addr, "thumbprint": thumb, "code": code},
		"intervalMinutes": s.Interval, "rpoMinutes": rpo, "compress": s.Compress, "compressLevel": level,
		"throttle":             map[string]any{"limitMbps": lim, "businessMbps": biz, "businessStart": s.BizStart, "businessEnd": s.BizEnd},
		"shutdownAfterCutover": s.Shutdown, "fullReadAtCutover": s.FullRead, "allowLive": s.Live}
	if local {
		t["receiver"] = map[string]any{"address": "", "thumbprint": "", "code": ""}
		if !l.Running {
			t["folder"] = strings.TrimSpace(s.Folder)
		}
	}
	if !local && s.hostTarget != "" {
		t["target"] = s.hostTarget
	}
	// svcJobSettings
	byAgent := map[string][]string{}
	for _, r := range picked {
		byAgent[svcSourceID(r)] = svcNames(s.serviceMap[svcSourceID(r)])
	}
	if len(picked) == 1 {
		t["stopServices"] = byAgent[svcSourceID(picked[0])]
	} else {
		t["stopServices"] = []string{}
		t["servicesByAgent"] = byAgent
	}
	none := map[string]bool{}
	for _, r := range picked {
		id := svcSourceID(r)
		if id != "" && s.noStops[id] && len(byAgent[id]) == 0 {
			none[id] = true
		}
	}
	if len(none) > 0 {
		t["noStopsByAgent"] = none
	}
	return t
}

// srvStart is nwSrvStart.
func (m *NewMigration) srvStart() {
	if m.busy || m.srvReviewWhy() != "" {
		return
	}
	s := m.srv()
	picked := m.srvPicked()
	keys := keysOf(picked)
	tmpl := m.srvTemplate(picked)
	m.busy, m.errText = true, ""
	m.renderNav()
	m.relayout()
	var path string
	var body map[string]any
	if m.target == "here" || s.recvFolderMode {
		path, body = "/api/servers", map[string]any{"action": "createjob", "keys": keys, "template": tmpl}
	} else {
		rows, err, _ := m.srvDiskPlan(s.diskTargets)
		if err != "" {
			m.busy, m.errText = false, err
			m.rerender()
			return
		}
		addr, thumb, code := s.w.recv.Values()
		var disks []map[string]any
		for _, p := range rows {
			d := map[string]any{"source": p.Source, "target": p.Target}
			if p.TargetDevice != "" {
				d["targetDevice"] = p.TargetDevice
			}
			disks = append(disks, d)
		}
		alts := s.w.recv.Alternates()
		if alts == nil {
			alts = []string{}
		}
		spec := map[string]any{"name": picked[0].Name, "disks": disks,
			"receiver":        map[string]any{"address": addr, "alternates": alts, "thumbprint": thumb, "code": code},
			"intervalMinutes": tmpl["intervalMinutes"], "rpoMinutes": tmpl["rpoMinutes"], "compress": tmpl["compress"], "compressLevel": tmpl["compressLevel"],
			"throttle": tmpl["throttle"], "stopServices": tmpl["stopServices"], "shutdownAfterCutover": s.Shutdown, "fullReadAtCutover": s.FullRead, "allowLive": s.Live,
			"space": map[string]any{"reservePercent": 10, "reserveGB": 20}}
		if ns, ok := tmpl["noStopsByAgent"].(map[string]bool); ok && ns[picked[0].Agent] {
			spec["noStopFor"] = picked[0].Agent
		}
		path, body = "/api/repl/job", map[string]any{"agent": picked[0].Agent, "action": "save", "spec": spec}
	}
	planChoice := s.PlanChoice
	pname := strings.TrimSpace(s.PlanName)
	if pname == "" {
		pname = m.srvDefaultPlanName()
	}
	existing := ""
	for _, p := range m.srvPlans() {
		if p.ID == planChoice {
			existing = p.Name
		}
	}
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var out struct {
			NotKept string `json:"notKept"`
		}
		jobErr := api.Post(ctx, path, body, &out)
		planErr, planID, planLabel := "", "", ""
		if jobErr == nil && planChoice == "new" {
			var pr json.RawMessage
			if err := api.Post(ctx, "/api/servers", map[string]any{"action": "newplan", "name": pname, "keys": keys}, &pr); err != nil {
				planErr = err.Error()
			} else {
				planID, planLabel = nwPlanIDOf(pr), pname
			}
		} else if jobErr == nil && planChoice != "" {
			if err := api.Post(ctx, "/api/servers", map[string]any{"action": "joinplan", "plan": planChoice, "keys": keys}, nil); err != nil {
				planErr = err.Error()
			} else {
				planID, planLabel = planChoice, existing
			}
		}
		m.post(func() {
			m.busy = false
			if jobErr != nil {
				m.errText = jobErr.Error()
				m.rerender()
				return
			}
			seen := map[string]bool{}
			var agents []string
			for _, id := range append(append([]string{}, s.agents...), agentsOf(picked)...) {
				if id != "" && !seen[id] {
					seen[id] = true
					agents = append(agents, id)
				}
			}
			s.agents = agents
			empty := ""
			s.w.recv.Fill(nil, nil, &empty)
			m.srvResetRecvCheck()
			if planErr != "" {
				m.errText = "Jobs started, but the plan was not saved: " + planErr
			}
			if out.NotKept != "" {
				m.statusSticky = out.NotKept
			}
			m.draftDone()
			s.PlanID, s.PlanLabel, s.confirmed = planID, planLabel, false
			s.chosen = map[string]bool{}
			m.statusKind = "servers"
			m.step, m.reached = 5, 5
			m.srvLoad()
			m.rerender()
		})
	}()
}

func agentsOf(rows []JobRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Agent)
	}
	return out
}

// srvOpenPicker is #nwSrvPick: rpOpenPicker with New migration's Servers
// field and operating system.
func (m *NewMigration) srvOpenPicker() {
	if m.ctx == nil {
		return
	}
	s := m.srv()
	var agents []RpAgentRow
	for _, r := range m.srvRows() {
		if r.Kind == "agent" {
			agents = append(agents, RpAgentRow{Name: r.Name})
		}
	}
	OpenServerPicker(m.ctx, m.api, m.post, m.relayout, ServerPickMode{
		Title: "Pick servers to replicate",
		From:  "ad",
		Platform: func() string {
			if s.Platform == "" {
				return "windows"
			}
			return s.Platform
		},
		InList: func(name string) string { return rpPickInList(agents, s.Hosts, name) },
		Add: func(names []string) {
			s.Hosts = rpPickAppend(s.Hosts, names)
			m.rerender()
		},
		Found: s.found,
	})
}
