package screens

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// What New migration asks before Start: whether file sharing answers on the
// VMs' Hyper-V hosts (rule 500), and whether the address an old domain
// controller is to get is free (rule 499).

type nwReachHost struct {
	Host  string `json:"host"`
	Error string `json:"error"`
}

type nwSrcHosts struct {
	Hosts  []nwReachHost `json:"hosts"`
	Target *nwReachHost  `json:"target"`
	key    string
	busy   bool
	err    string
}

// sourceHosts is nwSourceHosts, asked once per choice of VMs and by Recheck.
func (m *NewMigration) sourceHosts() *nwSrcHosts {
	if m.invType() != "hyperv" || !m.isBatchPlan() {
		return nil
	}
	var ids []string
	for _, vm := range m.pickedVMs() {
		ids = append(ids, vm.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	to := ""
	if h := m.hvr(); m.remote() && h != nil {
		if to = m.node; to == "" {
			to = h.Info.Computer
		}
	}
	key := m.invKey + "|" + strings.Join(ids, ",") + "|" + to
	if m.srcHosts != nil && m.srcHosts.key == key {
		return m.srcHosts
	}
	c := &nwSrcHosts{key: key, busy: true}
	m.srcHosts = c
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var out nwSrcHosts
		err := api.Post(ctx, "/api/plans", map[string]any{"action": "sourceHosts", "vmIds": ids, "targetHost": to}, &out)
		m.post(func() {
			if m.srcHosts != c {
				return
			}
			c.busy, c.Hosts, c.Target = false, out.Hosts, out.Target
			if err != nil {
				c.err = err.Error()
			}
			m.rerender()
		})
	}()
	return c
}

type nwSpare struct {
	ip, err string
	busy    bool
	Answers bool   `json:"answers"`
	Name    string `json:"name"`
}

// dcSpareCheck is nwDcSpareCheck, asked once per address and by Recheck.
func (m *NewMigration) dcSpareCheck(ip string) *nwSpare {
	if m.spare != nil && m.spare.ip == ip {
		return m.spare
	}
	c := &nwSpare{ip: ip, busy: true}
	m.spare = c
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var out struct {
			Spare nwSpare `json:"spare"`
		}
		err := api.Post(ctx, "/api/dc/spare", map[string]any{"settings": map[string]any{"oldNewAddress": ip}}, &out)
		m.post(func() {
			if m.spare != c {
				return
			}
			c.busy, c.Answers, c.Name = false, out.Spare.Answers, out.Spare.Name
			if err != nil {
				c.err = err.Error()
			}
			m.rerender()
		})
	}()
	return c
}

// dcSuggest is what the read suggests about the old address.
func (m *NewMigration) dcSuggest() (v struct {
	IPMode  string `json:"ipMode"`
	OldDead bool   `json:"oldDead"`
	Gateway string `json:"oldNewGateway"`
	Prefix  int    `json:"oldNewPrefix"`
}) {
	if m.dc != nil {
		_ = readJSON(m.dc.Suggest, &v)
	}
	return v
}

// dcSwaps is nwDcSwaps: a live domain controller is replaced, so somebody
// has to get its address.
func (m *NewMigration) dcSwaps() bool {
	k := m.o().DCKind
	return m.source == "dcs" && k != "add" && k != "forest" && m.dcRead() && !m.dcSuggest().OldDead
}

// dcIPMode is nwDcIpMode.
func (m *NewMigration) dcIPMode() string {
	if ip := m.o().DCIP; ip != "" {
		return ip
	}
	if ip := m.dcSuggest().IPMode; ip != "" {
		return ip
	}
	return "takeover"
}

// dcSpareOutside is nwDcSpareOutside: the old server keeps its mask and
// gateway, so its spare address has to be in the gateway's subnet.
func (m *NewMigration) dcSpareOutside(ip string) bool {
	g := m.dcSuggest()
	gw, n := fvIPv4(g.Gateway), fvIPv4(ip)
	if gw < 0 || n < 0 || g.Prefix <= 0 || g.Prefix > 32 {
		return false
	}
	size := float64(uint64(1) << (32 - g.Prefix))
	return math.Floor(gw/size) != math.Floor(n/size)
}

// renderDCSwap is How's choice of who gets the old address.
func (m *NewMigration) renderDCSwap() {
	if !m.dcSwaps() {
		return
	}
	m.heading("After the old DC is retired")
	ids := []string{"takeover", "repoint"}
	g := ui.NewChoiceGrid(
		&ui.Choice{Title: "The new DC takes over the old address", Desc: "Devices with the old DC's address typed in keep working."},
		&ui.Choice{Title: "The new DC keeps its own address", Desc: "DHCP scopes and the other DCs are pointed at it. Devices with the old address typed in need a change."})
	g.Selected = 0
	if m.dcIPMode() == "repoint" {
		g.Selected = 1
	}
	g.OnPick = func(i int) { m.o().DCIP = ids[i]; m.rerender() }
	m.add(g)
	if m.dcIPMode() == "takeover" {
		f := m.otherField("192.0.2.250", &m.o().DCSpare, true)
		f.Base().Grow, f.Base().MaxW = 1, 520
		m.add(ui.VBox(4, pageField("Free IP address for the old server", ui.HBox(0, f)),
			formHelp("It gives its own address to the new DC, so it needs another one in the same subnet.")))
	}
}

// dcSwapChecks is what Review says about the old server's new address.
func (m *NewMigration) dcSwapChecks(add func(s, t, fix string)) {
	if !m.dcSwaps() || m.dcIPMode() != "takeover" {
		return
	}
	ip := strings.TrimSpace(m.o().DCSpare)
	if fvIPv4(ip) < 0 {
		add("block", "Type a free IP address for the old server in How. It gives its own address to the new DC.", "how")
		return
	}
	c, name := m.dcSpareCheck(ip), ""
	if m.dcSpareOutside(ip) {
		add("block", ip+" is not in the subnet of the old server's gateway "+m.dcSuggest().Gateway+", so the old server could not reach the network. Type a free address in that subnet in How.", "how")
		return
	}
	if c.Name != "" {
		name = " (" + c.Name + ")"
	}
	switch {
	case c.busy:
		add("block", "Checking whether something answers on "+ip+". This takes a few seconds.", "")
	case c.Answers:
		add("block", ip+" is in use: a device"+name+" answers there. Type another address for the old server in How.", "how")
	case c.err != "":
		add("warn", "Could not check whether "+ip+" is in use. Make sure that no other device has it.", "")
	case name != "":
		add("warn", "DNS has a record for "+ip+name+", but nothing answers there now. Make sure that this device no longer needs the address.", "how")
	default:
		add("ok", "The new DC takes over the old address, and the old server gets "+ip+". Nothing answers there now.", "")
	}
}
