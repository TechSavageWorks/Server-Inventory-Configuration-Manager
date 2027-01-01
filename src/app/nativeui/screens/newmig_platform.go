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
	if t == "hvhost" {
		return NwTargetInfo[t][0]
	}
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
	box := nwSignin()
	runs := mvRunsOn("Runs on this computer, your admin computer.", "It creates each new VM on "+label+", which boots receiver media and receives the copy straight onto its own disks. The disks pass through this computer; nothing is installed in the VMware VMs.", false)
	head := "Connect to " + label
	if ok {
		head = "Connected to " + t.Server
		if t.Inventory != nil && t.Inventory.Version != "" {
			head += " (" + t.Inventory.Version + ")"
		}
	}
	box.Children = append(box.Children, runs, bodyText(head, 14, ui.WeightBold, "#1b2333"))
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
		sv := nwSignField(svPH)
		sv.SetValue(m.pfServer)
		sv.OnChange = func(s string) { m.pfServer = s }
		sv.Label = map[bool]string{true: "Prism Central", false: map[bool]string{true: "Proxmox VE host", false: "HyperCore cluster"}[px]}[nx]
		us := nwSignField(usPH)
		us.SetValue(m.pfUser)
		us.OnChange = func(s string) { m.pfUser = s }
		us.Label = map[bool]string{true: "API token ID", false: "User name"}[px]
		pw := nwSignField(pwPH)
		pw.Password = true
		pw.Label = pwPH
		pw.SetValue(m.pfSecret)
		pw.OnChange = func(s string) { m.pfSecret = s }
		row := ui.HBox(8, upTo(360, sv), upTo(360, us), upTo(360, pw))
		if m.target != "scale" {
			ndPH := "AHV cluster (only one if empty)"
			if px {
				ndPH = "Node (first if empty)"
			}
			nd := nwSignField(ndPH)
			nd.SetValue(m.pfNode)
			nd.OnChange = func(s string) { m.pfNode = s }
			nd.Label = map[bool]string{true: "Node", false: "AHV cluster name"}[px]
			row.Children = append(row.Children, upTo(360, nd))
		}
		gob := ui.PrimaryButton("Connect", func() { m.pfConnect("") })
		gob.Disabled = m.busy
		row.Children = append(row.Children, gob)
		for _, c := range row.Children[:len(row.Children)-1] {
			grow(c).Base().MinW = 160
		}
		row.Align, row.Wrap, row.RowGap = ui.AlignCenter, true, 8
		box.Children = append(box.Children, spaceOver(8, 0, row))
		if t.Certificate != nil {
			thumb := t.Certificate.Thumbprint
			warn := mvRich("", "", "Windows does not trust this server's certificate. SHA-256 thumbprint: "+thumb+". Trust it only if it matches the one shown on the server.", "#74551f",
				ui.SecondaryButton("Trust this thumbprint and connect", "", func() { m.pfConnect(thumb) }))
			box.Children = append(box.Children, spaceOver(8.4, 0, noteIn(warn, "#fff9ea", "#f0cf8a")))
		}
	} else {
		fg := ui.SecondaryButton("Forget", "", func() { m.pfPost("/api/vmware/target/forget", map[string]any{}) })
		fg.Disabled = m.busy
		box.Children = append(box.Children, spaceOver(8, 0, ui.HBox(8, fg, ui.Spacer())))
	}
	if m.pfError != "" {
		box.Children = append(box.Children, mvTopPx(5.6, nwSignStatus(m.pfError, true)))
	}
	m.add(box, formHelp("Next: choose how to move these VMs, create your plan and track them from Jobs."))
}

// nwSignin is .nw-signin: the dashed card a connection is made in.
func nwSignin() *ui.Box {
	b := ui.VBox(4.2)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#9db8e6"), ui.TwinFill), BorderW: 1, Dashed: true, Radius: 9,
			Padding: ui.Insets{Top: 10 * x.Sp(), Right: 12 * x.Sp(), Bottom: 10 * x.Sp(), Left: 12 * x.Sp()}}
	}
	return b
}

// nwSignField is an input of that card.
func nwSignField(placeholder string) *ui.TextField { return formInput(placeholder, 0) }

// nwSignStatus is the card's .migrate-inline-status.
func nwSignStatus(text string, bad bool) *ui.Label {
	ink, weight := "#52647c", ui.WeightNormal
	if bad {
		ink, weight = "#a33b3b", ui.WeightSemibold
	}
	l := bodyText(text, 12, weight, ink)
	l.Hidden = text == ""
	return l
}
