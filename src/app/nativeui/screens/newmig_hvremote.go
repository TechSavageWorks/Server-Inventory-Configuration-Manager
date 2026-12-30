package screens

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// NwHvNode is a node of the remote host's cluster.
type NwHvNode struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// NwHvInfo is what the remote Hyper-V host answered (hvRemoteInfo).
type NwHvInfo struct {
	Host          string     `json:"host"`
	Computer      string     `json:"computer"`
	Cluster       string     `json:"cluster"`
	Build         int        `json:"build"`
	SystemDrive   string     `json:"systemDrive"`
	ClusterModule bool       `json:"clusterModule"`
	VHDPath       string     `json:"vhdPath"`
	VMPath        string     `json:"vmPath"`
	Nodes         []NwHvNode `json:"nodes"`
	Volumes       []NwVolume `json:"volumes"`
	Switches      []NwSwitch `json:"switches"`
	VMs           []string   `json:"vms"`
	Warnings      []string   `json:"warnings"`
	Supported     bool       `json:"supported"`
	Support       string     `json:"support"`
}

// NwHvRemote is vmware.hvRemote: the connection to another Hyper-V host.
type NwHvRemote struct {
	Connected bool      `json:"connected"`
	Host      string    `json:"host"`
	User      string    `json:"user"`
	Info      *NwHvInfo `json:"info"`
	Message   string    `json:"message"`
	Failed    bool      `json:"failed"`
	Serial    uint64    `json:"serial"`
}

// hvr is nwHvr: the connected remote host, or nil.
func (m *NewMigration) hvr() *NwHvRemote {
	h := m.st.VMware.HvRemote
	if h != nil && h.Connected && h.Info != nil {
		return h
	}
	return nil
}

// hvrName is nwHvrName.
func (m *NewMigration) hvrName() string {
	h := m.hvr()
	switch {
	case h == nil:
		return ""
	case h.Info.Cluster != "":
		return "cluster " + h.Info.Cluster
	case h.Info.Computer != "":
		return h.Info.Computer
	}
	return h.Host
}

// hostName is nwHostName.
func (m *NewMigration) hostName() string {
	if m.remote() {
		return m.hvrName()
	}
	return "this host"
}

// switchList is nwSwitchList.
func (m *NewMigration) switchList() []NwSwitch {
	if m.remote() {
		if h := m.hvr(); h != nil {
			return h.Info.Switches
		}
		return nil
	}
	return m.switches
}

// switchesRead is nwSwitchesRead: whether the target's switch list was read.
// An empty list is then a host without switches.
func (m *NewMigration) switchesRead() bool {
	if m.remote() {
		return m.hvr() != nil
	}
	return m.switchesGot
}

// noSwitches is a host whose list was read and holds none.
func (m *NewMigration) noSwitches() bool { return m.switchesRead() && len(m.switchList()) == 0 }

// noSwitchText is nwNoSwitchText.
func (m *NewMigration) noSwitchText() string {
	host, again := "This host", "open this step again"
	if m.remote() {
		host, again = m.hvrName(), "choose Read again"
	}
	return host + " has no virtual switch yet. Create one in Hyper-V Manager or Build Hyper-V hosts, then " + again + " in Where, or choose Not connected there."
}

var nwSystemRe = regexp.MustCompile(`(?i)^[A-Za-z]:\\+(windows|program files|program files \(x86\)|programdata|users)(\\|$)`)

// nwSystemFolder says whether p is inside a folder of the host that no copy
// may go to. A new Hyper-V host's own default is one of them.
func nwSystemFolder(p string) bool { return nwSystemRe.MatchString(strings.TrimSpace(p)) }

// nwHostFolder is the folder suggested instead, on the volume with the most
// room; the system drive only when there is no other.
func nwHostFolder(hs NwStorage, system string) string {
	if system == "" {
		system = "C:"
	}
	best, other := "", ""
	bestFree, otherFree := -1.0, -1.0
	for _, v := range hs.Volumes {
		if len(v.Path) < 2 || v.Path[1] != ':' {
			continue
		}
		if v.FreeBytes > bestFree {
			best, bestFree = v.Path, v.FreeBytes
		}
		if !strings.EqualFold(v.Path[:2], system[:minInt(2, len(system))]) && v.FreeBytes > otherFree {
			other, otherFree = v.Path, v.FreeBytes
		}
	}
	if other != "" {
		best = other
	}
	if best == "" {
		best = system
	}
	return strings.TrimRight(best, `\`) + `\Hyper-V\Migrations`
}

// nodes is nwNodes.
func (m *NewMigration) nodes() []NwHvNode {
	h := m.hvr()
	if h == nil {
		return nil
	}
	if len(h.Info.Nodes) > 0 {
		return h.Info.Nodes
	}
	return []NwHvNode{{Name: h.Info.Computer, State: "Up"}}
}

// hvSignedIn is the "as …" part of the connected line.
func (m *NewMigration) hvSignedIn(h *NwHvRemote) string {
	if h.User != "" {
		return " as " + h.User
	}
	s := " with your current sign-in"
	if m.st.SignedInAccount != "" {
		s += " (" + m.st.SignedInAccount + ")"
	}
	return s
}

// hvPost posts to /api/hvremote and shows the answer under the panel.
func (m *NewMigration) hvPost(path string, body map[string]any, done func()) {
	api := m.api
	m.hvBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out map[string]any
		err := api.Post(ctx, path, body, &out)
		m.post(func() {
			m.hvBusy = false
			if err != nil {
				m.hvMsg, m.hvMsgBad = err.Error(), true
			} else {
				m.hvMsg, m.hvMsgBad = "", false
				if done != nil {
					done()
				}
			}
			m.rerender()
		})
	}()
}

// hvConnect is nwHvConnect.
func (m *NewMigration) hvConnect(reread bool) {
	var body map[string]any
	h := m.st.VMware.HvRemote
	if reread && h != nil {
		body = map[string]any{"host": h.Host, "user": h.User, "password": ""}
		m.hvMsg, m.hvMsgBad = "Reading Hyper-V host "+h.Host+".", false
	} else {
		host := strings.TrimSpace(m.hvHost)
		user := ""
		if m.hvOther {
			user = strings.TrimSpace(m.hvUser)
		}
		if host == "" {
			m.hvMsg, m.hvMsgBad = "Type the Hyper-V host or cluster name.", true
			m.rerender()
			return
		}
		if user != "" && m.hvPass == "" {
			m.hvMsg, m.hvMsgBad = "Type the password for "+user+", or choose your current sign-in.", true
			m.rerender()
			return
		}
		body = map[string]any{"host": host, "user": user, "password": m.hvPass}
		m.hvPass = ""
		m.hvMsg, m.hvMsgBad = "Connecting to Hyper-V host "+host+".", false
	}
	msg := m.hvMsg
	m.hvPost("/api/hvremote/connect", body, func() {
		if reread && m.filled != "" {
			m.refill = m.filled
		}
		m.filled = ""
		m.hvMsg = msg
	})
}

// renderHvConnect is renderNwHvConnect: true once connected to a host
// that can take the VMs.
func (m *NewMigration) renderHvConnect() bool {
	v := m.st.VMware
	h := m.st.VMware.HvRemote
	if h == nil {
		h = &NwHvRemote{}
	}
	box := nwSignin()
	from := "It copies from vSphere"
	if m.invType() == "hyperv" {
		from = "It reads the VMs' disks on the old host over its administrative share (file sharing, TCP 445)"
	}
	runs := mvRunsOn("Runs on this computer, your admin computer.", from+" and writes the disks on the node over its administrative share, then creates each VM there with PowerShell remoting (WinRM). Nothing is installed on the host or in the VMs. Keep this application open here until the migration ends.", false)
	box.Children = append(box.Children, runs)
	msg := h.Message
	bad := h.Failed
	if m.hvMsg != "" {
		msg, bad = m.hvMsg, m.hvMsgBad
	}
	status := nwSignStatus(msg, bad)
	m.add(box)
	if v.Running && v.Action == "hvconnect" {
		t := v.Message
		if t == "" {
			t = "Connecting to the Hyper-V host."
		}
		box.Children = append(box.Children, mvTopPx(5.6, nwSignStatus(t, false)), ui.HBox(8, ui.SecondaryButton("Check now", "", func() { m.load(false) }), ui.Spacer()))
		return false
	}
	hvr := m.hvr()
	if hvr == nil {
		box.Children = append(box.Children,
			bodyText("Connect to the Hyper-V host or cluster", 14, ui.WeightBold, "#1b2333"),
			formHelp("Type the host's or the failover cluster's DNS name. Your current sign-in is used unless you choose a different account; either must be an administrator on the hosts. A different account's password stays in memory only, until Forget or you close the application (migration plans to that host keep it after Forget)."))
		if m.hvHost == "" {
			m.hvHost = h.Host
		}
		if h.User != "" && !m.hvPicked {
			m.hvOther = true
			if m.hvUser == "" {
				m.hvUser = h.User
			}
		}
		host := nwSignField("hvclu01.example.com")
		host.Label = "Hyper-V host or cluster name"
		host.SetValue(m.hvHost)
		host.OnChange = func(s string) { m.hvHost = s }
		box.Children = append(box.Children, spaceOver(8, 0, upTo(360, host)))
		cur := &radioOpt{Text: SignInState{ComputerName: m.st.ComputerName, SignedInAccount: m.st.SignedInAccount}.SignInLabel(), On: !m.hvOther, Disabled: v.Running}
		oth := &radioOpt{Text: "A different account", On: m.hvOther, Disabled: v.Running}
		if m.hvOther && m.hvUser == "" {
			m.hvUser = acctDefault("hvremote", m.st.SignedInAccount)
		}
		user := nwSignField(`EXAMPLE\admin`)
		user.Label = "Account"
		user.SetValue(m.hvUser)
		user.OnChange = func(s string) { m.hvUser = s }
		acctKeep(user, "hvremote")
		pass := nwSignField("Password")
		pass.Password = true
		pass.Label = "Password for the Hyper-V account"
		pass.SetValue(m.hvPass)
		pass.OnChange = func(s string) { m.hvPass = s }
		acct := spaceOver(8, 0, upTo(728, ui.HBox(8, grow(user), grow(pass))))
		acct.Hidden = !m.hvOther
		cur.OnPick = func() {
			m.hvOther, m.hvPicked, m.hvUser, m.hvPass = false, true, "", ""
			m.rerender()
		}
		m.hvUserBox = user
		oth.Then = func() ui.Widget { return m.hvUserBox }
		oth.OnPick = func() { m.hvOther, m.hvPicked = true, true; m.rerender() }
		choice := ui.HBox(11.2, mgLabel("Connect as"), cur, oth)
		choice.Align, choice.Wrap = ui.AlignCenter, true
		gob := ui.PrimaryButton("Connect", func() { m.hvConnect(false) })
		gob.Disabled = v.Running || m.hvBusy
		box.Children = append(box.Children, spaceOver(5.6, 0, choice), acct, spaceOver(8, 0, ui.HBox(8, gob, ui.Spacer())), mvTopPx(5.6, status))
		return false
	}
	info := hvr.Info
	// The state now says how the connection went.
	if !m.hvMsgBad && m.hvMsg != "" && !m.hvBusy {
		m.hvMsg = ""
		status.Text, status.Hidden = h.Message, h.Message == ""
	}
	line := "Connected to "
	sev := "good"
	if !info.Supported {
		line, sev = "Connected, but this host cannot receive the VMs: ", "warning"
	}
	line += info.Computer
	if info.Cluster != "" {
		line += " in failover cluster " + info.Cluster
	}
	line += m.hvSignedIn(hvr) + ". " + info.Support
	facts := []ui.Widget{vmFinding(sev, strings.TrimSpace(line), "")}
	for _, w := range info.Warnings {
		facts = append(facts, vmFinding("warning", w, ""))
	}
	box.Children = append(box.Children, vmFindings(facts...))
	again := ui.SecondaryButton("Read again", "", func() { m.hvConnect(true) })
	forget := ui.SecondaryButton("Forget", "", func() {
		m.hvPost("/api/hvremote/forget", map[string]any{}, func() { m.hvPass, m.filled = "", "" })
	})
	again.Disabled, forget.Disabled = v.Running || m.hvBusy, v.Running || m.hvBusy
	box.Children = append(box.Children, spaceOver(8, 0, ui.HBox(8, again, forget, ui.Spacer())), mvTopPx(5.6, status))
	if !info.Supported {
		return false
	}
	if nodes := m.nodes(); len(nodes) > 1 {
		var opts []ui.Option
		for _, n := range nodes {
			t := n.Name
			if n.State != "" && n.State != "Up" {
				t += " (" + n.State + ", not usable)"
			}
			opts = append(opts, ui.Option{Value: n.Name, Text: t})
		}
		sel := pageSelect(opts, m.node)
		sel.Label = "Node that runs the new VMs"
		sel.OnChange = func(s string) {
			// A node that is not Up cannot be picked (the page's disabled option).
			for _, n := range nodes {
				if n.Name == s && (n.State == "" || n.State == "Up") {
					m.node = s
				}
			}
			m.rerender()
		}
		m.add(pageField("Node that runs the new VMs", upTo(520, sel)), formHelp("Each VM is created on this node. With high availability the cluster can move it afterwards."))
	}
	return true
}

// hvSig is the remote connection's part of the Where signature.
func (m *NewMigration) hvSig() string {
	h := m.st.VMware.HvRemote
	if h == nil {
		return ""
	}
	b, _ := json.Marshal(h)
	return string(b)
}
