package screens

import (
	"context"
	"encoding/json"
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
	box := ui.VBox(8)
	nb := &NoteBox{Node: ui.Node{Children: []ui.Widget{box}}, Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	runs := ui.Text("Runs on this computer, your admin computer. It copies from vSphere and writes the disks on the node over its administrative share, then creates each VM there with PowerShell remoting (WinRM). Nothing is installed on the host or in the VMs. Keep this application open here until the migration ends.", 12.5, ui.WeightNormal, ui.ToneText)
	runs.Wrap = true
	box.Children = append(box.Children, runs)
	msg := h.Message
	bad := h.Failed
	if m.hvMsg != "" {
		msg, bad = m.hvMsg, m.hvMsgBad
	}
	status := formHelp(msg)
	status.Hidden = msg == ""
	if bad {
		status.Tone = ui.ToneBad
	}
	m.add(nb)
	if v.Running && v.Action == "hvconnect" {
		t := v.Message
		if t == "" {
			t = "Connecting to the Hyper-V host."
		}
		box.Children = append(box.Children, formHelp(t), ui.HBox(8, ui.SecondaryButton("Check now", "", func() { m.load(false) }), ui.Spacer()))
		return false
	}
	hvr := m.hvr()
	if hvr == nil {
		box.Children = append(box.Children,
			ui.Text("Connect to the Hyper-V host or cluster", 13, ui.WeightSemibold, ui.ToneText),
			formHelp("Type the host's or the failover cluster's DNS name. Your current sign-in is used unless you choose a different account; either must be an administrator on the hosts. A different account's password stays in memory only, until Forget or you close the application."))
		if m.hvHost == "" {
			m.hvHost = h.Host
		}
		if h.User != "" && !m.hvPicked {
			m.hvOther = true
			if m.hvUser == "" {
				m.hvUser = h.User
			}
		}
		host := formInput("hvclu01.example.com", 320)
		host.Label = "Hyper-V host or cluster name"
		host.SetValue(m.hvHost)
		host.OnChange = func(s string) { m.hvHost = s }
		box.Children = append(box.Children, ui.HBox(8, host, ui.Spacer()))
		cur := &radioOpt{Text: SignInState{ComputerName: m.st.ComputerName, SignedInAccount: m.st.SignedInAccount}.SignInLabel(), On: !m.hvOther, Disabled: v.Running}
		oth := &radioOpt{Text: "A different account", On: m.hvOther, Disabled: v.Running}
		if m.hvOther && m.hvUser == "" {
			m.hvUser = acctDefault("hvremote", m.st.SignedInAccount)
		}
		user := formInput(`EXAMPLE\admin`, 260)
		user.Label = "Account"
		user.SetValue(m.hvUser)
		user.OnChange = func(s string) { m.hvUser = s }
		acctKeep(user, "hvremote")
		pass := formInput("Password", 260)
		pass.Password = true
		pass.Label = "Password for the Hyper-V account"
		pass.SetValue(m.hvPass)
		pass.OnChange = func(s string) { m.hvPass = s }
		acct := ui.HBox(8, user, pass, ui.Spacer())
		acct.Hidden = !m.hvOther
		cur.OnPick = func() {
			m.hvOther, m.hvPicked, m.hvUser, m.hvPass = false, true, "", ""
			m.rerender()
		}
		oth.OnPick = func() { m.hvOther, m.hvPicked = true, true; m.rerender() }
		choice := ui.HBox(16, ui.Text("Connect as", 12.5, ui.WeightSemibold, ui.ToneText), cur, oth)
		choice.Align, choice.Wrap = ui.AlignCenter, true
		gob := ui.PrimaryButton("Connect", func() { m.hvConnect(false) })
		gob.Disabled = v.Running || m.hvBusy
		box.Children = append(box.Children, choice, acct, ui.HBox(8, gob, ui.Spacer()), status)
		return false
	}
	info := hvr.Info
	// The state now says how the connection went.
	if !m.hvMsgBad && m.hvMsg != "" && !m.hvBusy {
		m.hvMsg = ""
		status.Text, status.Hidden = h.Message, h.Message == ""
	}
	line := "Connected to "
	tone := ui.ToneGood
	if !info.Supported {
		line, tone = "Connected, but this host cannot receive the VMs: ", ui.ToneWarn
	}
	line += info.Computer
	if info.Cluster != "" {
		line += " in failover cluster " + info.Cluster
	}
	line += m.hvSignedIn(hvr) + ". " + info.Support
	fact := ui.Text(strings.TrimSpace(line), 12.5, ui.WeightNormal, tone)
	fact.Wrap = true
	box.Children = append(box.Children, fact)
	for _, w := range info.Warnings {
		l := ui.Text(w, 12.5, ui.WeightNormal, ui.ToneWarn)
		l.Wrap = true
		box.Children = append(box.Children, l)
	}
	again := ui.SecondaryButton("Read again", "", func() { m.hvConnect(true) })
	forget := ui.SecondaryButton("Forget", "", func() {
		m.hvPost("/api/hvremote/forget", map[string]any{}, func() { m.hvPass, m.filled = "", "" })
	})
	again.Disabled, forget.Disabled = v.Running || m.hvBusy, v.Running || m.hvBusy
	box.Children = append(box.Children, ui.HBox(8, again, forget, ui.Spacer()), status)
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
		sel.FixedW = 320
		sel.OnChange = func(s string) {
			// A node that is not Up cannot be picked (the page's disabled option).
			for _, n := range nodes {
				if n.Name == s && (n.State == "" || n.State == "Up") {
					m.node = s
				}
			}
			m.rerender()
		}
		m.add(pageField("Node that runs the new VMs", ui.HBox(8, sel, ui.Spacer())), formHelp("Each VM is created on this node. With high availability the cluster can move it afterwards."))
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
