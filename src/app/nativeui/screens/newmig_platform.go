package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// NwTarget is vmware.target: the connection to Scale HyperCore, Nutanix
// AHV or Proxmox VE (vmTargetStateResponse).
type NwTarget struct {
	Connected   bool        `json:"connected"`
	Platform    string      `json:"platform"`
	Server      string      `json:"server"`
	User        string      `json:"user"`
	Node        string      `json:"node"`
	Created     PickCreated `json:"created"`
	ISO         string      `json:"iso"`
	Message     string      `json:"message"`
	Failed      bool        `json:"failed"`
	Serial      uint64      `json:"serial"`
	Certificate *struct {
		Thumbprint string `json:"thumbprint"`
	} `json:"certificate"`
	Inventory *struct {
		Version  string     `json:"version"`
		Storages []NwChoice `json:"storages"`
		Networks []NwChoice `json:"networks"`
	} `json:"inventory"`
	Receivers map[string]struct {
		Link struct {
			Address string `json:"address"`
		} `json:"link"`
	} `json:"receivers"`
	Batch *NwBatch `json:"batch"`
}

// vmTargetNames is vmTargetList's names.
var vmTargetNames = map[string]string{"hyperv": "Hyper-V", "scale": "Scale HyperCore", "nutanix": "Nutanix AHV", "proxmox": "Proxmox VE", "azure": "Azure", "aws": "AWS EC2", "physical": "a physical server"}

// vmTargetName is vmTargetName.
func vmTargetName(t string) string {
	if n, ok := vmTargetNames[t]; ok {
		return n
	}
	return "Hyper-V"
}

// pfConnected is nwPfConnected.
func (m *NewMigration) pfConnected() bool {
	t := m.st.VMware.Target
	return t.Connected && t.Platform == m.target
}

// pfConnect is nwPfConnect.
func (m *NewMigration) pfConnect(thumbprint string) {
	t := m.st.VMware.Target
	sv, us, nd := strings.TrimSpace(m.pfServer), strings.TrimSpace(m.pfUser), strings.TrimSpace(m.pfNode)
	px := m.target == "proxmox"
	if sv == "" || us == "" {
		who := "user name"
		if px {
			who = "API token ID"
		}
		m.pfError = "Type the server and the " + who + "."
		m.rerender()
		return
	}
	held := t.Platform == m.target && strings.EqualFold(t.Server, sv) && t.User == us
	if m.pfSecret == "" && !held {
		what := "password"
		if px {
			what = "token secret"
		}
		m.pfError = "Type the " + what + "."
		m.rerender()
		return
	}
	body := map[string]any{"platform": m.target, "server": sv, "user": us, "password": m.pfSecret, "node": nd}
	if thumbprint != "" {
		body["thumbprint"] = thumbprint
	}
	m.pfSecret = ""
	m.pfPost("/api/vmware/target/connect", body)
}

func (m *NewMigration) pfPost(path string, body map[string]any) {
	api := m.api
	m.busy, m.pfError = true, ""
	m.renderNav()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out map[string]any
		err := api.Post(ctx, path, body, &out)
		m.post(func() {
			m.busy = false
			if err != nil {
				m.pfError = err.Error()
			}
			m.load(false)
			m.rerender()
		})
	}()
}

// renderPlatformConnect is renderNwPlatformConnect.
func (m *NewMigration) renderPlatformConnect() {
	t := m.st.VMware.Target
	label := vmTargetName(m.target)
	ok := m.pfConnected()
	px, nx := m.target == "proxmox", m.target == "nutanix"
	box := ui.VBox(8)
	nb := &NoteBox{Node: ui.Node{Children: []ui.Widget{box}}, Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	runs := ui.Text("Runs on this computer, your admin computer. It creates each new VM on "+label+", which boots receiver media and receives the copy straight onto its own disks. The disks pass through this computer; nothing is installed in the VMware VMs.", 12.5, ui.WeightNormal, ui.ToneText)
	runs.Wrap = true
	head := "Connect to " + label
	if ok {
		head = "Connected to " + t.Server
		if t.Inventory != nil && t.Inventory.Version != "" {
			head += " (" + t.Inventory.Version + ")"
		}
	}
	box.Children = append(box.Children, runs, ui.Text(head, 13, ui.WeightSemibold, ui.ToneText))
	if !ok {
		help := "The password stays in memory until Forget or you close the application."
		if px {
			help = "Use an API token (Datacenter > Permissions > API Tokens) with VM and storage rights. The secret stays in memory until Forget or you close the application."
		}
		box.Children = append(box.Children, formHelp(help))
		if m.pfServer == "" && t.Platform == m.target {
			m.pfServer = t.Server
		}
		if m.pfUser == "" && t.Platform == m.target {
			m.pfUser = t.User
		}
		svPH, usPH, pwPH := "hypercore.example.com", "admin", "Password"
		switch {
		case nx:
			svPH = "prism-central.example.com"
		case px:
			svPH, usPH, pwPH = "pve1.example.com", "migrate@pve!move", "Token secret"
		}
		sv := formInput(svPH, 240)
		sv.SetValue(m.pfServer)
		sv.OnChange = func(s string) { m.pfServer = s }
		sv.Label = map[bool]string{true: "Prism Central", false: map[bool]string{true: "Proxmox VE host", false: "HyperCore cluster"}[px]}[nx]
		us := formInput(usPH, 180)
		us.SetValue(m.pfUser)
		us.OnChange = func(s string) { m.pfUser = s }
		us.Label = map[bool]string{true: "API token ID", false: "User name"}[px]
		pw := formInput(pwPH, 180)
		pw.Password = true
		pw.Label = pwPH
		pw.SetValue(m.pfSecret)
		pw.OnChange = func(s string) { m.pfSecret = s }
		row := ui.HBox(8, sv, us, pw)
		if m.target != "scale" {
			ndPH := "AHV cluster (only one if empty)"
			if px {
				ndPH = "Node (first if empty)"
			}
			nd := formInput(ndPH, 220)
			nd.SetValue(m.pfNode)
			nd.OnChange = func(s string) { m.pfNode = s }
			nd.Label = map[bool]string{true: "Node", false: "AHV cluster name"}[px]
			row.Children = append(row.Children, nd)
		}
		gob := ui.PrimaryButton("Connect", func() { m.pfConnect("") })
		gob.Disabled = m.busy
		row.Children = append(row.Children, gob, ui.Spacer())
		row.Align, row.Wrap = ui.AlignCenter, true
		box.Children = append(box.Children, row)
		if t.Certificate != nil {
			thumb := t.Certificate.Thumbprint
			warn := ui.Text("Windows does not trust this server's certificate. SHA-256 thumbprint: "+thumb+". Trust it only if it matches the one shown on the server.", 12.5, ui.WeightNormal, ui.ToneWarn)
			warn.Wrap = true
			cb := ui.VBox(6, warn, ui.HBox(8, ui.SecondaryButton("Trust this thumbprint and connect", "", func() { m.pfConnect(thumb) }), ui.Spacer()))
			box.Children = append(box.Children, &NoteBox{Node: ui.Node{Children: []ui.Widget{cb}}, Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}})
		}
	} else {
		fg := ui.SecondaryButton("Forget", "", func() { m.pfPost("/api/vmware/target/forget", map[string]any{}) })
		fg.Disabled = m.busy
		box.Children = append(box.Children, ui.HBox(8, fg, ui.Spacer()))
	}
	if m.pfError != "" {
		e := formHelp(m.pfError)
		e.Tone = ui.ToneBad
		box.Children = append(box.Children, e)
	}
	m.add(nb, formHelp("Next: choose how to move these VMs, create your plan and track them from Jobs."))
}
