package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// New plan's VM choice (#mpListBox and #mpPickBox): a CSV list, or the VMs
// of the inventory read in Discovery, ticked one by one, by filter or by
// wave, as renderMpPicker draws them.

// PickFinding is one readiness finding.
type PickFinding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Detail   string `json:"detail"`
}

// PickReadiness is one target's readiness of a VM.
type PickReadiness struct {
	Target   string        `json:"target"`
	Status   string        `json:"status"`
	Findings []PickFinding `json:"findings"`
}

// PickVM is an inventory VM as the picker reads it.
type PickVM struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Template   bool            `json:"template"`
	Encrypted  bool            `json:"encrypted"`
	UsedBytes  float64         `json:"usedBytes"`
	PowerState string          `json:"powerState"`
	Source     string          `json:"source"`
	BiosUUID   string          `json:"biosUuid"`
	BiosSerial string          `json:"biosSerial"`
	Readiness  []PickReadiness `json:"readiness"`
}

// PickInventory is GET /api/vmware/inventory as the picker reads it.
type PickInventory struct {
	Inventory *struct {
		Server string `json:"server"`
		// CollectedAt is when it was read (vmMovedOnRecord).
		CollectedAt string   `json:"collectedAt"`
		VMs         []PickVM `json:"vms"`
	} `json:"inventory"`
	Plan *struct {
		Scenario string   `json:"scenario"`
		Networks []NetMap `json:"networks"`
		VMs      []struct {
			ID           string   `json:"id"`
			Acknowledged []string `json:"acknowledged"`
		} `json:"vms"`
		Rolling *struct {
			Stages []struct {
				Wave int    `json:"wave"`
				Host string `json:"host"`
			} `json:"stages"`
		} `json:"rolling"`
	} `json:"plan"`
}

// PickCreated is vmware.target.created in GET /api/state: each VMware
// VM's record of the VM made for it on Scale, Nutanix or Proxmox.
type PickCreated map[string]PickMade

// PickMade is one vmTargetRecord.
type PickMade struct {
	Platform string `json:"platform"`
	// CutOver is set once the VM was cut over. The record sends a time,
	// and the zero time while it is not cut over yet.
	CutOver     WhenSet `json:"cutOver"`
	PairingName string  `json:"pairingName"`
	VM          struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"vm"`
}

// WhenSet is true for a time that is set (not Go's zero time, which the
// app sends as 0001-01-01T00:00:00Z) or a plain true.
type WhenSet bool

func (w *WhenSet) UnmarshalJSON(b []byte) error {
	var on bool
	if json.Unmarshal(b, &on) == nil {
		*w = WhenSet(on)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	*w = WhenSet(err == nil && !t.IsZero() && t.Year() > 1)
	return nil
}

// TargetNames is vmTargetList's names.
var TargetNames = map[string]string{"hyperv": "Hyper-V", "scale": "Scale HyperCore", "nutanix": "Nutanix AHV", "proxmox": "Proxmox VE", "azure": "Azure", "aws": "AWS EC2", "physical": "a physical server"}

// StatusLabels is vmStatusLabels.
var StatusLabels = map[string]string{"ready": "Ready", "review": "Review first", "blocked": "Blocked", "skip": "Not moved"}

// PickStatus is mpReadiness with vmEffective: the VM's Hyper-V status, a
// review whose warnings were all acknowledged counting as ready.
func PickStatus(inv PickInventory, vm PickVM) string {
	for _, r := range vm.Readiness {
		if r.Target != "hyperv" {
			continue
		}
		if r.Status != "review" || inv.Plan == nil {
			return r.Status
		}
		var acks []string
		for _, p := range inv.Plan.VMs {
			if p.ID == vm.ID {
				acks = p.Acknowledged
			}
		}
		need := 0
		for _, f := range r.Findings {
			if f.Severity != "warning" {
				continue
			}
			need++
			ok := false
			for _, a := range acks {
				ok = ok || a == r.Target+":"+f.Code
			}
			if !ok {
				return r.Status
			}
		}
		if need == 0 {
			return r.Status
		}
		return "ready"
	}
	return "review"
}

var (
	uuidRe   = regexp.MustCompile(`^\{?[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}\}?$`)
	zeroRe   = regexp.MustCompile(`^[0{}-]+$`)
	serialRe = regexp.MustCompile(`^[\x20-\x7E]{1,64}$`)
)

// IdentityWhy is vmIdentityWhy: why a VM cannot keep its BIOS identity on
// Hyper-V, or "".
func IdentityWhy(vm PickVM) string {
	serial, uuid := strings.TrimSpace(vm.BiosSerial), strings.TrimSpace(vm.BiosUUID)
	if uuid == "" && serial == "" {
		return ""
	}
	if !uuidRe.MatchString(uuid) || zeroRe.MatchString(uuid) {
		return "the old VM's BIOS UUID is not one Hyper-V can take"
	}
	if serial != "" && !serialRe.MatchString(serial) {
		return "the old VM's BIOS serial number has characters Hyper-V does not take"
	}
	if len(serial) > 32 {
		who := "The old VM's BIOS serial number"
		if vm.Source != "hyperv" && strings.HasPrefix(serial, "VMware-") {
			who = "VMware's serial number for " + vm.Name
		}
		return fmt.Sprintf("%s has %d characters and Hyper-V takes at most 32, so its identity cannot carry over in full", who, len(serial))
	}
	return ""
}

// IdentityOffer is vmIdentityOffer's text: why the keep-identity tick is
// off (none true) or what it covers.
func IdentityOffer(vms []PickVM) (why string, none bool) {
	fit := 0
	for _, v := range vms {
		if IdentityWhy(v) == "" {
			fit++
		}
	}
	none = len(vms) > 0 && fit == 0
	switch {
	case none:
		w := IdentityWhy(vms[0])
		if len(vms) == 1 {
			why = strings.ToUpper(w[:1]) + w[1:] + ". The new VM gets its own BIOS UUID and serial number."
		} else {
			why = "None of these VMs can keep its identity: " + w + ". The new VMs get their own BIOS UUID and serial number."
		}
	case fit < len(vms):
		why = fmt.Sprintf("%d of %d VMs keep their identity; the others' identity cannot carry over to Hyper-V and they get new ones.", fit, len(vms))
	}
	return why, none
}

// ListRow is one row of a checked CSV list (plan_csv.go).
type ListRow struct {
	Line   int    `json:"line"`
	Name   string `json:"name"`
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	Wave   int    `json:"wave"`
	Method string `json:"method"`
}

// ListText is mpListShow's status line.
func ListText(rows []ListRow) (text string, taken, skipped []ListRow) {
	waves := map[int]bool{}
	offline := 0
	for _, r := range rows {
		if !r.OK {
			skipped = append(skipped, r)
			continue
		}
		taken = append(taken, r)
		if r.Wave != 0 {
			waves[r.Wave] = true
		}
		if r.Method == "offline" {
			offline++
		}
	}
	text = plural(len(taken), "VM") + " from the list ticked"
	if len(waves) > 0 {
		text += ", in " + plural(len(waves), "wave")
	}
	if offline > 0 {
		text += fmt.Sprintf(", %d copied at cutover", offline)
	}
	text += ". "
	if len(skipped) > 0 {
		text += plural(len(skipped), "row") + " skipped, with the reason below."
	} else {
		text += "No row was skipped."
	}
	return text, taken, skipped
}

// PlanVMPicker is the VM choice of a new plan.
type PlanVMPicker struct {
	ui.Node
	f       *PlanForm
	inv     *PickInventory
	created PickCreated
	records []RBRecord // cutovers on record
	loading bool
	err     string
	picks   map[string]bool
	waves   map[string]int // from the list
	methods map[string]string
	want    bool // the keep-identity tick as last chosen

	from     *ui.Label
	source   *SourcePicker
	listPath *ui.TextField
	listBtn  *ui.Button
	listNote *ui.Label
	skipBtn  *ui.Button
	skipped  []ListRow
	filter   *ui.TextField
	all      *ui.Button
	wave     *ui.Select
	waveGo   *ui.Button
	count    *ui.Label
	rows     *ui.Box
	scroll   *ui.Scroll
	names    *ui.Label
}

func newPlanVMPicker(f *PlanForm) *PlanVMPicker {
	p := &PlanVMPicker{f: f, picks: map[string]bool{}, waves: map[string]int{}, methods: map[string]string{}, loading: true}
	p.from = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	p.from.Wrap = true
	p.listPath = formInput("C:\\Lists\\wave-1.csv", 0)
	p.listPath.Grow = 1
	p.listNote = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	p.listNote.Wrap, p.listNote.Hidden = true, true
	browse := PathBrowse(f.s.api, f.s.Post, p.listPath, p.listNote, PathPick{Kind: "file", Filter: "csv", Title: "Choose the list of VMs (CSV)"})
	p.listBtn = ui.SecondaryButton("Check the list", "", p.checkList)
	p.skipBtn = ui.SecondaryButton("", "", p.showSkipped)
	p.skipBtn.Hidden = true
	listRow := ui.HBox(8, p.listPath, browse, p.listBtn)
	listRow.Align = ui.AlignCenter
	p.filter = ui.NewTextField("Filter VMs", func(string) { p.render() })
	p.filter.FixedW, p.filter.Label = 220, "Filter VMs"
	p.all = ui.SecondaryButton("Select the ready VMs shown", "", p.selectShown)
	p.wave = pageSelect(nil, "")
	p.wave.Label = "Wave or stage from Plan and runbook"
	p.waveGo = ui.SecondaryButton("Select this wave", "", p.selectWave)
	p.count = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	bar := ui.HBox(8, p.filter, p.all, p.wave, p.waveGo, p.count)
	bar.Align, bar.Wrap, bar.RowGap = ui.AlignCenter, true, 6
	p.rows = ui.VBox(0)
	p.rows.Style = ui.Style{Padding: ui.Insets{Top: 4, Right: 8, Bottom: 4, Left: 8}}
	p.scroll = ui.NewScroll(p.rows)
	p.scroll.MaxH, p.scroll.Grow = 260, 0
	frame := ui.VBox(0, p.scroll)
	frame.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Line, Background: x.Theme.Surface}
	}
	p.names = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	p.names.Wrap = true
	// Where the VMs come from, chosen here (srcPicker, rule 197).
	p.source = NewSourcePicker(f.s.api, f.s.Post, "VMs from", "", nil)
	p.source.addBelow = true
	p.source.build()
	p.source.Changed = func() { p.load() }
	p.source.Relayout = func() { f.s.relayout() }
	p.source.Live = func() bool { return !f.s.closed && f.s.form == f }
	p.Children = []ui.Widget{ui.VBox(8,
		formField("Take the VMs from a list (CSV: a Name column, and optionally Wave and Copy method)", listRow),
		p.listNote, ui.HBox(0, p.skipBtn, ui.Spacer()),
		p.source, p.from, bar, frame, p.names)}
	p.render()
	p.load()
	return p
}

func (p *PlanVMPicker) load() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var inv PickInventory
		err := p.f.s.api.Get(ctx, "/api/vmware/inventory", &inv)
		var st struct {
			VMware struct {
				Target struct {
					Created PickCreated `json:"created"`
				} `json:"target"`
				Rollback struct {
					Records []RBRecord `json:"records"`
				} `json:"rollback"`
			} `json:"vmware"`
		}
		_ = p.f.s.api.Get(ctx, "/api/state", &st)
		p.f.s.post(func() {
			p.loading = false
			if err != nil {
				p.err = err.Error()
			} else {
				p.inv = &inv
			}
			p.created, p.records = st.VMware.Target.Created, st.VMware.Rollback.Records
			p.render()
			p.f.s.relayout()
		})
	}()
}

// used is mpInPlans: VMs in another plan not yet cut over, by plan name.
func (p *PlanVMPicker) used() map[string]string {
	out := map[string]string{}
	for _, pl := range p.f.state.Plans {
		for _, v := range pl.VMs {
			if v.State != "done" {
				out[v.ID] = pl.Name
			}
		}
	}
	return out
}

// cutOverBy is vmCutOverBy.
func (p *PlanVMPicker) cutOverBy(vm PickVM) string {
	for _, pl := range p.f.state.Plans {
		for _, v := range pl.VMs {
			if v.ID == vm.ID && v.State == "done" {
				if v.RolledBack != nil && !when(v.RolledBack.Again) {
					return rolledBackIn(pl.Name, v.RolledBack.half())
				}
				return "Already cut over by the migration plan " + pl.Name + "."
			}
		}
	}
	if c, ok := p.created[vm.ID]; ok && bool(c.CutOver) {
		name := TargetNames[c.Platform]
		if name == "" {
			name = "Hyper-V"
		}
		return "Already cut over to " + name + "."
	}
	if p.inv != nil && p.inv.Inventory != nil {
		return movedOnRecord(p.records, p.inv.Inventory.Server, p.inv.Inventory.CollectedAt, vm.ID, vm.PowerState)
	}
	return ""
}

// why is the reason a VM cannot be ticked, or "".
func (p *PlanVMPicker) why(vm PickVM, used map[string]string) string {
	r := PickStatus(*p.inv, vm)
	switch {
	case used[vm.ID] != "":
		return "In the plan " + used[vm.ID]
	case p.cutOverBy(vm) != "":
		return p.cutOverBy(vm)
	case vm.Template:
		return "Template"
	case r == "skip":
		return "Not moved"
	case r == "blocked":
		return "Blocked: see Discovery"
	case vm.Encrypted:
		return "Encrypted"
	}
	return ""
}

func (p *PlanVMPicker) planWaves() map[string]int { return p.f.state.Waves }

// waveLabel is mpWaveLabel.
func (p *PlanVMPicker) waveLabel(w int) string {
	if p.inv != nil && p.inv.Plan != nil && p.inv.Plan.Scenario == "rolling" && p.inv.Plan.Rolling != nil {
		for i, st := range p.inv.Plan.Rolling.Stages {
			if st.Wave == w {
				s := fmt.Sprintf("Stage %d", i+1)
				if st.Host != "" {
					s += " (" + st.Host + ")"
				}
				return s + fmt.Sprintf(": wave %d", w)
			}
		}
	}
	return fmt.Sprintf("Wave %d", w)
}

var pickChip = map[string]ui.ChipTone{"ready": ui.ChipGood, "review": ui.ChipWarning, "blocked": ui.ChipDanger}

func powerText(s string) string {
	switch s {
	case "poweredOn":
		return "On"
	case "poweredOff":
		return "Off"
	case "suspended":
		return "Suspended"
	}
	return s
}

// render is renderMpPicker.
func (p *PlanVMPicker) render() {
	p.rows.Children = nil
	p.count.Text, p.names.Text = "", ""
	switch {
	case p.err != "":
		p.from.Text = "The inventory could not be read: " + p.err
	default:
		p.from.Text = ""
	}
	p.from.Hidden = p.from.Text == ""
	if p.inv == nil || p.inv.Inventory == nil {
		note := "Choose where the VMs are above, or connect to a host or vCenter."
		if p.loading {
			note = "Loading the inventory..."
		}
		p.rows.Children = []ui.Widget{formHelp(note)}
		p.f.keepIdentity.Disabled = false
		return
	}
	vms := p.inv.Inventory.VMs
	ids := map[string]bool{}
	for _, v := range vms {
		ids[v.ID] = true
	}
	for k := range p.picks {
		if !ids[k] {
			delete(p.picks, k)
		}
	}
	used, f := p.used(), strings.ToLower(strings.TrimSpace(p.filter.Value))
	waves := p.planWaves()
	shown, chosen, hidden := 0, 0, 0
	var names []string
	var chosenVMs []PickVM
	for _, vm := range vms {
		vm := vm
		why := p.why(vm, used)
		if why != "" && p.picks[vm.ID] {
			delete(p.picks, vm.ID)
		}
		match := f == "" || strings.Contains(strings.ToLower(vm.Name), f)
		if p.picks[vm.ID] {
			chosen++
			names = append(names, vm.Name)
			chosenVMs = append(chosenVMs, vm)
			if !match {
				hidden++
			}
		}
		if !match {
			continue
		}
		shown++
		cb := ui.NewCheckbox(vm.Name, p.picks[vm.ID] && why == "", func(on bool) {
			p.picks[vm.ID] = on
			p.render()
			p.f.s.relayout()
		})
		cb.Disabled = why != ""
		st := PickStatus(*p.inv, vm)
		label := StatusLabels[st]
		if label == "" {
			label = st
		}
		chip := ui.NewChip(label, pickChip[st])
		note := why
		if note == "" {
			if waves[vm.ID] != 0 {
				note += fmt.Sprintf("Wave %d · ", waves[vm.ID])
			}
			if vm.UsedBytes > 0 {
				note += BytesShort(vm.UsedBytes) + " used · "
			}
			note += powerText(vm.PowerState)
			note = strings.TrimSuffix(note, " · ")
		}
		nl := ui.Text(note, 11.5, ui.WeightNormal, ui.ToneMuted)
		nl.Shrink = true
		row := ui.HBox(8, cb, chip, nl)
		row.Align = ui.AlignCenter
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Top: 3, Bottom: 3}, BorderSides: ui.Sides(false, false, true, false), BorderW: 1, Border: x.Theme.Line}
		}
		p.rows.Children = append(p.rows.Children, row)
	}
	p.count.Text = fmt.Sprintf("%d chosen of %d", chosen, len(vms))
	if f != "" {
		p.count.Text += fmt.Sprintf(" (%d shown", shown)
		if hidden > 0 {
			p.count.Text += fmt.Sprintf(", %d chosen hidden by the search", hidden)
		}
		p.count.Text += ")"
	}
	if chosen > 0 {
		p.names.Text = "The plan moves " + plural(chosen, "VM") + ": " + strings.Join(names, ", ") + "."
	}
	// The keep-identity tick follows the chosen VMs (vmIdentityOffer).
	why, none := IdentityOffer(chosenVMs)
	if !p.f.keepIdentity.Disabled {
		p.want = p.f.keepIdentity.Checked
	}
	p.f.keepIdentity.Disabled = none
	p.f.keepIdentity.Checked = !none && p.want
	p.f.keepIdentity.Tooltip = why
	// Waves from Plan and runbook (mpRenderWaveChoice).
	seen := map[int]int{}
	for _, vm := range vms {
		if waves[vm.ID] > 0 {
			seen[waves[vm.ID]]++
		}
	}
	keys := make([]int, 0, len(seen))
	for w := range seen {
		keys = append(keys, w)
	}
	sort.Ints(keys)
	keep := p.wave.Value
	p.wave.Options = nil
	for _, w := range keys {
		p.wave.Options = append(p.wave.Options, ui.Option{Value: fmt.Sprint(w), Text: fmt.Sprintf("%s (%d VMs)", p.waveLabel(w), seen[w])})
	}
	p.wave.Value = ""
	for _, o := range p.wave.Options {
		if o.Value == keep {
			p.wave.Value = keep
		}
	}
	if p.wave.Value == "" && len(p.wave.Options) > 0 {
		p.wave.Value = p.wave.Options[0].Value
	}
	p.wave.Hidden, p.waveGo.Hidden = len(keys) == 0, len(keys) == 0
}

// selectShown is #mpPickAll: every ready VM the filter shows.
func (p *PlanVMPicker) selectShown() {
	if p.inv == nil || p.inv.Inventory == nil {
		return
	}
	used, f := p.used(), strings.ToLower(strings.TrimSpace(p.filter.Value))
	for _, vm := range p.inv.Inventory.VMs {
		if (f == "" || strings.Contains(strings.ToLower(vm.Name), f)) && p.why(vm, used) == "" && PickStatus(*p.inv, vm) == "ready" {
			p.picks[vm.ID] = true
		}
	}
	p.render()
	p.f.s.relayout()
}

// selectWave is mpPickWave.
func (p *PlanVMPicker) selectWave() {
	if p.inv == nil || p.inv.Inventory == nil {
		return
	}
	var w int
	fmt.Sscan(p.wave.Value, &w)
	if w == 0 {
		return
	}
	used, waves := p.used(), p.planWaves()
	for _, vm := range p.inv.Inventory.VMs {
		st := PickStatus(*p.inv, vm)
		if waves[vm.ID] == w && used[vm.ID] == "" && !vm.Template && p.cutOverBy(vm) == "" && st != "blocked" && st != "skip" {
			p.picks[vm.ID] = true
		}
	}
	p.render()
	p.f.s.relayout()
}

// checkList is #mpListCheck: POST {action:"importList", path}.
func (p *PlanVMPicker) checkList() {
	path := strings.TrimSpace(p.listPath.Value)
	if path == "" {
		p.say("Choose the list with Browse first.", true)
		return
	}
	p.listBtn.Disabled = true
	p.say("Checking every row of the list…", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			List struct {
				Rows []ListRow `json:"rows"`
			} `json:"list"`
		}
		err := p.f.s.api.Post(ctx, "/api/plans", map[string]any{"action": "importList", "path": path}, &out)
		p.f.s.post(func() {
			p.listBtn.Disabled = false
			if err != nil {
				p.say(err.Error(), true)
				return
			}
			p.showList(out.List.Rows, path)
		})
	}()
}

func (p *PlanVMPicker) say(text string, bad bool) {
	p.listNote.Text, p.listNote.Hidden, p.listNote.Tone = text, text == "", ui.ToneMuted
	if bad {
		p.listNote.Tone = ui.ToneBad
	}
	p.f.s.relayout()
}

// showList is mpListShow.
func (p *PlanVMPicker) showList(rows []ListRow, path string) {
	text, taken, skipped := ListText(rows)
	for _, r := range taken {
		p.picks[r.ID] = true
		if r.Wave != 0 {
			p.waves[r.ID] = r.Wave
		} else {
			delete(p.waves, r.ID)
		}
		if r.Method != "" {
			p.methods[r.ID] = r.Method
		} else {
			delete(p.methods, r.ID)
		}
	}
	p.skipped = skipped
	p.skipBtn.Text = "Show the " + plural(len(skipped), "row") + " skipped…"
	p.skipBtn.Hidden = len(skipped) == 0
	if strings.TrimSpace(p.f.name.Value) == "" {
		base := filepath.Base(strings.ReplaceAll(path, "\\", "/"))
		base = strings.TrimSuffix(base, filepath.Ext(base))
		if base != "" && base != "." {
			p.f.name.SetValue(base)
		}
	}
	p.render()
	p.say(text, len(taken) == 0)
}

// showSkipped is #mpListSkipped as a window, not a fold (rule 330).
func (p *PlanVMPicker) showSkipped() {
	cols := func(a, b, c string, bold bool) ui.Widget {
		w := ui.WeightNormal
		if bold {
			w = ui.WeightSemibold
		}
		g := newEqualCols(3, 12)
		g.spans = []int{1, 2, 4}
		l3 := ui.Text(c, 12, w, ui.ToneText)
		l3.Wrap = true
		g.Children = []ui.Widget{ui.Text(a, 12, w, ui.ToneText), ui.Text(b, 12, w, ui.ToneText), l3}
		return g
	}
	body := ui.VBox(6, cols("Line", "Name", "Why it was skipped", true))
	for _, r := range p.skipped {
		name := r.Name
		if name == "" {
			name = "(no name)"
		}
		body.Children = append(body.Children, cols(fmt.Sprint(r.Line), name, r.Reason, false))
	}
	d := actDialog(p.f.s.ctx, plural(len(p.skipped), "row")+" skipped", body)
	d.Show(p.f.s.ctx)
}

// Chosen is the ticked VMs' ids in inventory order.
func (p *PlanVMPicker) Chosen() []string {
	out := []string{}
	if p.inv == nil || p.inv.Inventory == nil {
		for id, on := range p.picks {
			if on {
				out = append(out, id)
			}
		}
		sort.Strings(out)
		return out
	}
	for _, vm := range p.inv.Inventory.VMs {
		if p.picks[vm.ID] {
			out = append(out, vm.ID)
		}
	}
	return out
}

// ListWavesAndMethods are the list's waves and copy methods of the chosen VMs.
func (p *PlanVMPicker) ListWavesAndMethods(ids []string) (map[string]int, map[string]string) {
	lw, lm := map[string]int{}, map[string]string{}
	for _, id := range ids {
		if w, ok := p.waves[id]; ok {
			lw[id] = w
		}
		if m := p.methods[id]; m != "" {
			lm[id] = m
		}
	}
	return lw, lm
}

func (p *PlanVMPicker) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.MeasureOf(x, p.Children[0], avail)
}
func (p *PlanVMPicker) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	p.Children[0].Layout(x, r)
}
func (p *PlanVMPicker) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &p.Node) }
func (p *PlanVMPicker) Event(*ui.Ctx, *ui.Event) bool { return false }
