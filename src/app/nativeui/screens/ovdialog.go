package screens

import (
	"encoding/json"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Settings of this VM (#ovDialog, ovOpen): a plan VM's own settings. Each
// setting follows the plan unless a value is chosen for the VM; Save posts
// {action: "overrides"} to /api/plans per plan and per set of values, and
// Follow the plan for everything posts overrides null.

// ovKey is one row of ovKeys. inv means the page shows the opposite of the
// stored value (newIdentity is "keep the old identity" turned off).
type ovKey struct {
	k, t, kind string
	inv        bool
}

var ovKeys = []ovKey{
	{k: "syncMinutes", t: "Sync", kind: "sync"},
	{k: "quiesce", t: "Application-consistent copies (VMware Tools quiesces the guest)"},
	{k: "ejectMedia", t: "Eject CD/DVD and floppy images before copying"},
	{k: "keepMac", t: "Keep each adapter's MAC address"},
	{k: "newIdentity", t: "Keep the old VM's BIOS UUID and serial number", inv: true},
	{k: "keepTimeSync", t: "Domain controller: turn off Hyper-V's time sync", inv: true},
	{k: "startVms", t: "Start the new VM after its cutover"},
	{k: "cluster", t: "Make the new VM highly available"},
	{k: "fixUp", t: "Fix the new VM up once Windows starts"},
	{k: "fixUpOffline", t: "Fix up without an account when none is held"},
	{k: "disconnectSource", t: "After cutover, disconnect the old VM's adapters"},
	{k: "keepSourceName", t: "After cutover, rename the old VM MIGRATED", inv: true},
	{k: "testSwitch", t: "Network for its test VM", kind: "switch"},
}

var ovSyncChoices = []int{5, 10, 15, 30, 60, 120, 240, 720, 1440}

func ovSet(v any) bool { return v != nil }

func ovShown(d ovKey, val any) bool {
	b, _ := val.(bool)
	if d.inv {
		return !b
	}
	return b
}

func ovNum(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	}
	return 0
}

// OvValueText is ovValueText: a setting's value in words.
func OvValueText(kind string, inv bool, val any) string {
	d := ovKey{kind: kind, inv: inv}
	switch kind {
	case "sync":
		m := ovNum(val)
		if m == 0 {
			m = 60
		}
		return "every " + mpDuration(m*60)
	case "switch":
		if s, _ := val.(string); s != "" {
			return s
		}
		return "disconnected"
	}
	if ovShown(d, val) {
		return "on"
	}
	return "off"
}

// OvFactText is ovFact's words: "As the plan" or the VM's own settings.
func OvFactText(overrides map[string]any) string {
	var own []string
	for _, d := range ovKeys {
		if v, ok := overrides[d.k]; ok && ovSet(v) {
			t := d.t
			if i := strings.Index(t, " ("); i > 0 && strings.HasSuffix(t, ")") {
				t = t[:i]
			}
			own = append(own, t+": "+OvValueText(d.kind, d.inv, v))
		}
	}
	if len(own) == 0 {
		return "As the plan"
	}
	return "Its own: " + strings.Join(own, "; ") + ". The rest as the plan."
}

// OvGroup is one plan and the VMs of it the window changes.
type OvGroup struct {
	Plan jv
	VMs  []jv
}

// OvWindow is the open window (tests).
type OvWindow struct {
	D      *ui.Dialog
	Sel    map[string]*ui.Select
	Tags   map[string]*ui.Chip
	Why    *ui.Label
	Save   *ui.Button
	Reset  *ui.Button
	groups []OvGroup
	api    API
	post   func(func())
	busy   bool
	done   func()
	// Posts records what Save sent (tests).
	Posts []map[string]any
}

// OpenVMSettings reads the plans (with the host's switches) and opens
// Settings of this VM for vmIDs of planID; done runs after a save.
func OpenVMSettings(x *ui.Ctx, api API, post func(func()), planID string, vmIDs []string, done func()) {
	go func() {
		var raw json.RawMessage
		err := discGet(api, "/api/plans?switches=1", &raw)
		post(func() {
			if err != nil {
				cfmAsk(x, "Settings of this VM", []string{"The plans could not be read: " + err.Error()}, "", nil)
				return
			}
			d := jvParse(raw)
			var g OvGroup
			for _, p := range d.a("plans") {
				if p.s("id") != planID {
					continue
				}
				g.Plan = p
				for _, v := range p.a("vms") {
					for _, id := range vmIDs {
						if v.s("id") == id {
							g.VMs = append(g.VMs, v)
						}
					}
				}
			}
			if g.Plan == nil || len(g.VMs) == 0 {
				cfmAsk(x, "Settings of this VM", []string{"That VM is no longer in the plan. The list is read again."}, "", nil)
				if done != nil {
					done()
				}
				return
			}
			var sw []string
			for _, s := range d.a("switches") {
				if n := s.s("name"); n != "" {
					sw = append(sw, n)
				}
			}
			openOvWindow(x, api, post, []OvGroup{g}, sw, done)
		})
	}()
}

// lastOvWin is the window opened last (tests).
var lastOvWin *OvWindow

// openOvWindow is ovOpen.
func openOvWindow(x *ui.Ctx, api API, post func(func()), groups []OvGroup, switches []string, done func()) *OvWindow {
	w := &OvWindow{groups: groups, api: api, post: post, done: done, Sel: map[string]*ui.Select{}, Tags: map[string]*ui.Chip{}}
	var vms []jv
	for _, g := range groups {
		vms = append(vms, g.VMs...)
	}
	title := "Settings of " + vmPlural(len(vms), "VM")
	intro := "Each setting follows the plan unless you choose a value for these VMs."
	if len(vms) == 1 {
		title = "Settings of " + vms[0].s("name")
		intro = "Each setting follows the plan unless you choose a value for this VM."
	}
	intro += " The other VMs of the plan keep the plan's settings. Nothing changes on any VM until its next copy, test or cutover."
	rows := ui.VBox(6)
	for _, d := range ovKeys {
		d := d
		var plans []string
		for _, g := range groups {
			raw, _ := json.Marshal(g.Plan.o("settings")[d.k])
			plans = append(plans, string(raw))
		}
		same := true
		for _, p := range plans {
			if p != plans[0] {
				same = false
			}
		}
		var cur []string
		for _, v := range vms {
			o := v.o("overrides")
			val, ok := o[d.k]
			switch {
			case !ok || val == nil:
				cur = append(cur, "")
			case d.kind == "switch":
				if s, _ := val.(string); s == "" {
					cur = append(cur, "__off__")
				} else {
					cur = append(cur, s)
				}
			case d.kind == "sync":
				cur = append(cur, strconv.Itoa(int(ovNum(val))))
			case ovShown(d, val):
				cur = append(cur, "on")
			default:
				cur = append(cur, "off")
			}
		}
		mixed := false
		for _, c := range cur {
			if c != cur[0] {
				mixed = true
			}
		}
		var opts []ui.Option
		if mixed {
			opts = append(opts, ui.Option{Value: "*", Text: "Leave each VM as it is"})
		}
		planText := "As the plan"
		if same && len(groups) > 0 {
			planText += " (" + OvValueText(d.kind, d.inv, groups[0].Plan.o("settings")[d.k]) + ")"
		}
		opts = append(opts, ui.Option{Value: "", Text: planText})
		switch d.kind {
		case "sync":
			for _, m := range ovSyncChoices {
				opts = append(opts, ui.Option{Value: strconv.Itoa(m), Text: "Every " + mpDuration(float64(m*60))})
			}
		case "switch":
			opts = append(opts, ui.Option{Value: "__off__", Text: "Disconnected"})
			for _, s := range switches {
				opts = append(opts, ui.Option{Value: s, Text: s})
			}
			if c := cur[0]; c != "" && c != "__off__" && !contains(switches, c) {
				opts = append(opts, ui.Option{Value: c, Text: c})
			}
		default:
			opts = append(opts, ui.Option{Value: "on", Text: "On"}, ui.Option{Value: "off", Text: "Off"})
		}
		value := cur[0]
		if mixed {
			value = "*"
		}
		sel := pageSelect(opts, value)
		sel.Label = d.t
		sel.Height = 28
		if d.k == "newIdentity" {
			n, why := 0, ""
			for _, v := range vms {
				if s := v.s("identityWhy"); s != "" {
					n, why = n+1, s
				}
			}
			if n > 0 && n == len(vms) {
				it := "It gets"
				if len(vms) > 1 {
					it = "They get"
				}
				sel.Disabled = true
				sel.Tooltip = ovUpper(why) + ". " + it + " new ones whatever the plan says."
			}
		}
		tag := ui.NewChip("", ui.ChipNeutral)
		mark := func() {
			own := sel.Value != "" && sel.Value != "*"
			switch {
			case own:
				tag.Text, tag.Colors = "This VM", ui.NewChip("", ui.ChipWarning).Colors
			case sel.Value == "*":
				tag.Text, tag.Colors = "Mixed", ui.NewChip("", ui.ChipNeutral).Colors
			default:
				tag.Text, tag.Colors = "Plan", ui.NewChip("", ui.ChipNeutral).Colors
			}
		}
		sel.OnChange = func(string) { mark(); ovRelayout(x) }
		mark()
		name := ui.Text(d.t, 12.5, ui.WeightNormal, ui.ToneText)
		name.Wrap, name.Grow, name.Shrink = true, 1, true
		sel.Base().FixedW = 220
		tag.Base().FixedW = 72
		row := ui.HBox(10, name, sel, tag)
		row.Align = ui.AlignCenter
		rows.Children = append(rows.Children, row)
		w.Sel[d.k], w.Tags[d.k] = sel, tag
	}
	w.Why = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.Why.Wrap = true
	w.Reset = ui.SecondaryButton("Follow the plan for everything", "", func() { w.save(x, true) })
	w.Save = ui.PrimaryButton("Save", func() { w.save(x, false) })
	acts := ui.HBox(8, ui.Spacer(), w.Reset, w.Save)
	acts.Align = ui.AlignCenter
	body := ui.VBox(10, formHelpWrap(intro), rows, acts, w.Why)
	w.D = actDialog(x, title, body)
	w.D.Width = 720
	w.D.Show(x)
	lastOvWin = w
	return w
}

// overridesFor is ovFor: one VM's overrides from the window, nil for none.
func (w *OvWindow) overridesFor(v jv, reset bool) map[string]any {
	if reset {
		return nil
	}
	o, prev := map[string]any{}, v.o("overrides")
	for _, d := range ovKeys {
		val := w.Sel[d.k].Value
		switch {
		case val == "*":
			if p, ok := prev[d.k]; ok && p != nil {
				o[d.k] = p
			}
		case val == "":
		case d.kind == "sync":
			n, _ := strconv.Atoi(val)
			o[d.k] = n
		case d.kind == "switch":
			if val == "__off__" {
				o[d.k] = ""
			} else {
				o[d.k] = val
			}
		default:
			on := val == "on"
			if d.inv {
				on = !on
			}
			o[d.k] = on
		}
	}
	if len(o) == 0 {
		return nil
	}
	return o
}

// save is ovSave: one post per plan and per set of values, one after another.
func (w *OvWindow) save(x *ui.Ctx, reset bool) {
	if w.busy {
		return
	}
	var bodies []map[string]any
	for _, g := range w.groups {
		type set struct {
			o   map[string]any
			ids []string
		}
		var order []string
		by := map[string]*set{}
		for _, v := range g.VMs {
			o := w.overridesFor(v, reset)
			raw, _ := json.Marshal(o)
			k := string(raw)
			if by[k] == nil {
				by[k] = &set{o: o}
				order = append(order, k)
			}
			by[k].ids = append(by[k].ids, v.s("id"))
		}
		for _, k := range order {
			var ov any
			if by[k].o != nil {
				ov = by[k].o
			}
			bodies = append(bodies, map[string]any{"action": "overrides", "id": g.Plan.s("id"), "vmIds": by[k].ids, "overrides": ov})
		}
	}
	w.Posts = append(w.Posts, bodies...)
	w.busy = true
	w.Save.Disabled, w.Reset.Disabled = true, true
	w.Why.Text = "Saving…"
	ovRelayout(x)
	go func() {
		var errs []string
		for _, b := range bodies {
			var out json.RawMessage
			if err := discPost(w.api, "/api/plans", b, &out); err != nil {
				errs = append(errs, err.Error())
			}
		}
		w.post(func() {
			w.busy = false
			w.Save.Disabled, w.Reset.Disabled = false, false
			if len(errs) > 0 {
				w.Why.Text, w.Why.Tone = strings.Join(errs, " "), ui.ToneBad
				ovRelayout(x)
				return
			}
			w.D.Close()
			if w.done != nil {
				w.done()
			}
		})
	}()
}

func ovRelayout(x *ui.Ctx) {
	if x != nil && x.UI != nil {
		x.UI.Layout()
	}
}

func ovUpper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
