package screens

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Every migration plan keeps the networks of its own VMs (rule 586): the
// Networks card and table of Plan settings (mpPlanNetworks, mpFillNetworks).

// planNetworks is mpPlanNetworks: a plan's own networks, and the shared
// map's for a network it does not hold (a plan made by 3.6.109 or earlier
// holds none) while the server it was made from is the one in Discovery.
func planNetworks(own []NetMap, server string, ids []string, inv *NwInventory) []NetMap {
	out := append([]NetMap(nil), own...)
	if inv == nil || inv.Inventory == nil || inv.Plan == nil || !strings.EqualFold(inv.Inventory.Server, server) {
		return out
	}
	in, used := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	for _, vm := range inv.Inventory.VMs {
		if in[vm.ID] {
			for _, n := range vm.NICs {
				used[nicNetwork(n.Network, n.NotConnecting)] = true
			}
		}
	}
	for _, n := range inv.Plan.Networks {
		if used[n.Source] && !hasNet(out, n.Source) {
			out = append(out, n)
		}
	}
	return out
}

func hasNet(nets []NetMap, source string) bool {
	for _, n := range nets {
		if n.Source == source {
			return true
		}
	}
	return false
}

func (p Plan) networks(inv *NwInventory) []NetMap {
	var ids []string
	for _, v := range p.VMs {
		ids = append(ids, v.ID)
	}
	return planNetworks(p.Networks, p.Server, ids, inv)
}

func (p *PlanFormPlan) networks(inv *NwInventory) []NetMap {
	var ids []string
	for _, v := range p.VMs {
		ids = append(ids, v.ID)
	}
	return planNetworks(p.Networks, p.Server, ids, inv)
}

// planNetText is mpNetText: the network a VM is on now.
func planNetText(n NetMap) string {
	t := n.Source
	if t == vmUnconnectedNet {
		t = "Not connected"
	}
	return vlanName(t, n.SourceVLAN)
}

// A VMware network that carries several VLANs: "Trunk (all)", "Trunk 10-20".
var (
	vlanTrunk = regexp.MustCompile(`(?i)^Trunk\s+(.+)$`)
	vlanAll   = regexp.MustCompile(`^(\(all\)|[01]-409[45])$`)
)

// vlanName is the page's: the name of a Hyper-V network already has its VLAN
// in it.
func vlanName(name, vlan string) string {
	t := " (VLAN " + vlan + ")"
	if tr := vlanTrunk.FindStringSubmatch(vlan); tr != nil {
		if t = " (VLANs " + tr[1] + ")"; vlanAll.MatchString(tr[1]) {
			t = " (all VLANs)"
		}
	}
	if vlan == "" || vlan == "0" || strings.EqualFold(vlan, "none") || strings.HasSuffix(name, t) {
		return name
	}
	return name + t
}

// planNetOff is mpNetOff: the plan leaves its adapters disconnected.
func planNetOff(n NetMap) bool {
	return strings.TrimSpace(n.TargetName) == "" && (n.NotConnected || n.Source == vmUnconnectedNet)
}

// planNetCard is the Networks card, nil without a network.
func planNetCard(nets []NetMap) *PlanSetting {
	var to []string
	for _, n := range nets {
		t := "stays disconnected"
		if !planNetOff(n) {
			if t = strings.TrimSpace(n.TargetName); t == "" {
				t = "chosen at the cutover"
			}
			if v := strings.TrimSpace(n.TargetVLAN); v != "" {
				t += ", VLAN " + v
			}
		}
		to = append(to, planNetText(n)+": "+t)
	}
	switch len(to) {
	case 0:
		return nil
	case 1:
		return &PlanSetting{"Networks", to[0], "Where the new VMs connect"}
	}
	return &PlanSetting{"Networks", plural(len(to), "network"), strings.Join(to, "; ")}
}

// planNetRow is one line of #mpNetRows.
type planNetRow struct {
	net  NetMap
	sw   *ui.TextField
	vlan *ui.TextField
	off  *ui.Checkbox
}

func (r *planNetRow) sync() {
	r.sw.Disabled, r.vlan.Disabled = r.off.Checked, r.off.Checked
	r.sw.Placeholder = "Chosen at the cutover"
	if r.off.Checked {
		r.sw.Placeholder = "Not connected"
	}
}

// value is the row as it is sent.
func (r *planNetRow) value() NetMap {
	n := NetMap{Source: r.net.Source, SourceVLAN: r.net.SourceVLAN, TargetVLAN: strings.TrimSpace(r.vlan.Value), NotConnected: r.off.Checked}
	if !r.off.Checked {
		n.TargetName = strings.TrimSpace(r.sw.Value)
	}
	return n
}

// networksPart is #mpNets, filled once when the form opens, so a poll never
// takes a typed value; nil when the plan has no networks.
func (f *PlanForm) networksPart(nets []NetMap) ui.Widget {
	if len(nets) == 0 {
		return nil
	}
	choices := []ui.Option{}
	for _, s := range f.netSwitches() {
		choices = append(choices, ui.Option{Value: s, Text: s})
	}
	var rows [][]any
	for _, n := range nets {
		r := &planNetRow{net: n}
		off := planNetOff(n)
		r.sw = vmLimitField(0, 128, n.TargetName, func(string) {})
		if off {
			r.sw.SetValue("")
		}
		r.sw.Label, r.sw.Choices, r.sw.Trailing = "Switch for "+n.Source, choices, 24
		r.vlan = vmLimitField(80, 4, n.TargetVLAN, func(string) {})
		r.vlan.Label = "VLAN for " + n.Source
		r.off = ui.NewCheckbox("", off, func(bool) {
			r.sync()
			f.s.relayout()
		})
		r.off.Label = "Leave " + n.Source + " not connected"
		r.sync()
		f.nets = append(f.nets, r)
		rows = append(rows, []any{planNetText(n), r.sw, ui.HBox(0, r.vlan, ui.Spacer()), r.off})
	}
	f.netsWere = f.netsNow()
	return vmTable([]string{"Network now", "Hyper-V switch", "VLAN", "Not connected"}, rows)
}

// netSwitches are the switches to pick from: this computer's, or those of
// the plan's Hyper-V host while it is connected.
func (f *PlanForm) netSwitches() []string {
	var out []string
	if f.edit != nil && f.edit.Settings.RemoteHost != "" {
		if h := f.globals.VMware.HvRemote; h != nil && h.Info != nil && strings.EqualFold(h.Host, f.edit.Settings.RemoteHost) {
			for _, s := range h.Info.Switches {
				out = append(out, s.Name)
			}
		}
		return out
	}
	for _, s := range f.state.Switches {
		out = append(out, s.Name)
	}
	return out
}

func (f *PlanForm) netsNow() []NetMap {
	var out []NetMap
	for _, r := range f.nets {
		out = append(out, r.value())
	}
	return out
}

// netsChanged is mpNetworksChanged: what to send, nil when nothing changed.
func (f *PlanForm) netsChanged() []NetMap {
	now := f.netsNow()
	for i := range now {
		if now[i] != f.netsWere[i] {
			return now
		}
	}
	return nil
}

// focusNets shows the networks and puts the cursor in the first field that
// takes text (mpOpenNetworks).
func (f *PlanForm) focusNets() {
	if f.s.ctx == nil || len(f.nets) == 0 {
		return
	}
	// The networks go to the middle of the form, once they have a place.
	f.s.ctx.UI.Layout()
	box := f.s.formBox
	first, last := f.nets[0].sw.Bounds, f.nets[len(f.nets)-1].sw.Bounds
	top := math.Max(0, (first.Y+last.Bottom())/2-box.Bounds.Y+box.Offset-box.Bounds.H/2)
	box.ScrollTo(f.s.ctx, top, top+box.Bounds.H)
	f.s.ctx.UI.Layout()
	for _, r := range f.nets {
		if !r.sw.Disabled {
			f.s.ctx.Focus(r.sw)
			return
		}
	}
	f.s.ctx.Focus(f.nets[0].off)
}

// openPlanNetworks is mpOpenNetworks: Change settings of the plan at its
// networks, or the shared network map when the plan has none.
func (j *Jobs) openPlanNetworks(plan string) {
	s := j.openPlanSettings()
	if s == nil {
		return
	}
	s.selected, s.wantNets = plan, true
}

// openNets follows openPlanNetworks once the plans are read.
func (s *PlanSettings) openNets() {
	if s.wantNets && s.state != nil && s.plan() != nil {
		s.openForm(true)
	}
}

// keptPlansText is vmKeptPlansText: the plans that keep their own networks
// after the shared network map changed.
func keptPlansText(data map[string]any) string {
	list, _ := data["keptPlans"].([]any)
	var names []string
	for _, v := range list {
		if n, ok := v.(string); ok {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return ""
	}
	t, verb := "", " keep their"
	if len(names) == 1 {
		verb = " keeps its"
	}
	if n := len(names) - 5; n > 0 {
		names, t = names[:5], " and "+formatCount(n)+" more"
	}
	return " " + strings.Join(names, ", ") + t + verb + " own networks: change them in Plan settings."
}

// readInventory reads the inventory with the shared network map once; nil
// when there is none.
func readInventory(ctx context.Context, api API) (*NwInventory, json.RawMessage) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var raw json.RawMessage
	if api.Get(ctx, "/api/vmware/inventory", &raw) != nil {
		return nil, nil
	}
	inv := &NwInventory{}
	if json.Unmarshal(raw, inv) != nil || inv.Inventory == nil {
		return nil, nil
	}
	return inv, raw
}
