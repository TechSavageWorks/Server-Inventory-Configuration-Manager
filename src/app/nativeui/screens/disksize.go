package screens

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Disk size calculator (#dsDialog, AGENTS rule 228): Tools > Disk size
// calculator… and the links that open it with a VM's sizes. The sums are
// the page's (dsToType, dsWindowsShows, dsMoveSize) and the standalone
// calculator's (src/disksize/calc.go).

const (
	dsGiB     = 1073741824.0
	dsSysMiB  = 1141.0
	dsDataMiB = 129.0
)

// DsPlatform is one of dsPlatforms.
type DsPlatform struct {
	ID, Name, Unit string
	Bytes          float64
}

var dsPlatforms = []DsPlatform{
	{"scale", "Scale HyperCore", "GB (decimal)", 1e9},
	{"nutanix", "Nutanix AHV", "GiB", dsGiB},
	{"proxmox", "Proxmox VE", "GiB (G)", dsGiB},
	{"hyperv", "Hyper-V", "GB (binary)", dsGiB},
	{"vmware", "VMware vSphere", "GB (binary)", dsGiB},
}

func dsPlatform(id string) *DsPlatform {
	for i := range dsPlatforms {
		if dsPlatforms[i].ID == id {
			return &dsPlatforms[i]
		}
	}
	return nil
}

func dsOverhead(system bool) float64 {
	if system {
		return dsSysMiB * 1048576
	}
	return dsDataMiB * 1048576
}

// dsToType is the whole number to type on p so Windows shows at least winGB.
func dsToType(winGB float64, system bool, p DsPlatform) float64 {
	return math.Ceil((winGB*dsGiB+dsOverhead(system))/p.Bytes - 1e-9)
}

// dsWindowsShows is what Windows shows for a disk of n platform units.
func dsWindowsShows(n float64, system bool, p DsPlatform) float64 {
	return math.Max(0, (n*p.Bytes-dsOverhead(system))/dsGiB)
}

// dsMoveSize is the C: a running target needs for a live move (rule 198).
func dsMoveSize(used, os, ram float64) float64 {
	return math.Ceil(used*1.05 + os + math.Max(10, used*0.1) + ram + 2)
}

// dsNum rounds to one decimal and groups thousands with commas.
func dsNum(v float64) string {
	r := math.Round(v*10) / 10
	s := strconv.FormatFloat(r, 'f', -1, 64)
	whole, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		whole, frac = s[:i], s[i:]
	}
	neg := strings.HasPrefix(whole, "-")
	whole = strings.TrimPrefix(whole, "-")
	var b strings.Builder
	for i, ch := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	out := b.String() + frac
	if neg {
		out = "-" + out
	}
	return out
}

// DsAdvice is dsAdvice: one line for a flow.
func DsAdvice(winGB float64, system bool, platformID string) string {
	p := dsPlatform(platformID)
	if p == nil {
		p = &dsPlatforms[0]
	}
	unit := "GB (binary)"
	if p.ID == "scale" {
		unit = "GB"
	}
	return "Platform size required for " + dsNum(winGB) + " GB in Windows: " + dsNum(dsToType(winGB, system, *p)) + " " + unit + " on " + p.Name + "."
}

func dsUnit(p DsPlatform) string {
	if strings.HasPrefix(p.Unit, "GiB") {
		return "GiB"
	}
	return "GB"
}

var (
	dsThousands = regexp.MustCompile(`^[1-9]\d{0,2},\d{3}$`)
	dsNumeric   = regexp.MustCompile(`^(?:\d+\.?\d*|\.\d+)$`)
)

// dsNumber reads a typed size; NaN for anything that is not a plain number.
func dsNumber(s string) float64 {
	s = strings.TrimSpace(s)
	if dsThousands.MatchString(s) {
		return math.NaN()
	}
	t := strings.Replace(s, ",", ".", 1)
	if !dsNumeric.MatchString(t) {
		return math.NaN()
	}
	n, err := strconv.ParseFloat(t, 64)
	if err != nil || n > 1<<53-1 {
		return math.NaN()
	}
	return n
}

func dsSafe(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) && math.Abs(n) <= 1<<53-1 }

// DsOpts opens the calculator with a VM's sizes (dsOpen's o).
type DsOpts struct {
	Mode, System, Value, Reverse, Plat, Used, OS, RAM string
	// Extra is the least extra space the flow asks for, in GiB.
	Extra float64
}

func dsDefaults() DsOpts {
	return DsOpts{Mode: "win", System: "1", Value: "600", Plat: "scale", OS: "40", RAM: "16"}
}

func dsMerge(o *DsOpts) DsOpts {
	d := dsDefaults()
	if o == nil {
		return d
	}
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&d.Mode, o.Mode)
	set(&d.System, o.System)
	d.Value = o.Value
	if o.Value == "" && o.Mode == "" && o.Extra == 0 {
		d.Value = dsDefaults().Value
	}
	set(&d.Reverse, o.Reverse)
	set(&d.Plat, o.Plat)
	set(&d.Used, o.Used)
	set(&d.OS, o.OS)
	set(&d.RAM, o.RAM)
	d.Extra = o.Extra
	return d
}

// dsManual is Tools' own scratchpad, kept between openings.
var dsManual = dsDefaults()

// DiskSize is the open calculator.
type DiskSize struct {
	x      *ui.Ctx
	launch *DsOpts
	ds     *DsOpts
	dlg    *ui.Dialog

	modes, types *dsSwitch
	fields       *dsGrid
	amount, kind *ui.Box
	valueLabel   *ui.Label
	platLabel    *ui.Label
	in           map[string]*dsInput
	plat         *ui.Select
	result       *dsResult
	compareB     *dsAction
	howB         *dsAction
	feedback     *ui.Label
	closeDrawer  func()
	copyCancel   func()
	drawerBody   *ui.Box
	compareOpen  bool
	rowCopies    []*ui.Button
	// Computed by draw.
	message string
	invalid bool
	win     float64
	source  float64
}

// OpenDiskSize opens the calculator; o carries a VM's sizes, or nil for
// Tools' own scratchpad.
func OpenDiskSize(x *ui.Ctx, o *DsOpts) *DiskSize {
	if x == nil {
		return nil
	}
	d := &DiskSize{x: x, launch: o, in: map[string]*dsInput{}}
	if o != nil {
		v := dsMerge(o)
		d.ds = &v
	} else {
		d.ds = &dsManual
	}
	d.build()
	d.showFields()
	d.dlg.Show(x)
	if f := d.in[d.firstField()]; f != nil {
		x.Focus(f.f)
		f.f.SelectAll()
	}
	return d
}

func (d *DiskSize) firstField() string {
	if d.ds.Mode == "move" {
		return "used"
	}
	return "value"
}

func (d *DiskSize) build() {
	d.modes = newDsSwitch([][2]string{{"Windows → Platform", "To platform"}, {"Platform → Windows", "To Windows"}, {"Live migration", "Live move"}}, func(i int) {
		mode := []string{"win", "plat", "move"}[i]
		if mode == "plat" && d.ds.Mode != "plat" && d.ds.Reverse == "" {
			d.ds.Reverse = d.result.copyValue
		}
		d.ds.Mode = mode
		d.showFields()
	})
	d.modes.H, d.modes.Pad = 42, 4
	d.types = newDsSwitch([][2]string{{"System (C:)", ""}, {"Data", ""}}, func(i int) {
		d.ds.System = []string{"1", "0"}[i]
		d.showFields()
	})
	d.types.H, d.types.Pad, d.types.First = 40, 3, 1.35
	mk := func(key, unit, placeholder string) *dsInput {
		in := newDsInput(unit, func(v string) {
			k := key
			if d.ds.Mode == "plat" && k == "value" {
				k = "reverse"
			}
			*d.field(k) = v
			d.draw()
		})
		in.f.Placeholder = placeholder
		d.in[key] = in
		return in
	}
	label := func(s string) *ui.Label {
		l := ui.Text(s, 13, ui.WeightSemibold, ui.ToneText)
		l.FzMin = 13
		return l
	}
	d.valueLabel = label("Windows size")
	d.amount = ui.VBox(6, d.valueLabel, mk("value", "GiB", ""))
	kindLabel := label("Disk type")
	d.kind = ui.VBox(6, kindLabel, d.types)
	used := ui.VBox(6, label("Used on source"), mk("used", "GiB", "e.g. 396"))
	osB := ui.VBox(6, label("OS and apps"), mk("os", "GiB", ""))
	ram := ui.VBox(6, label("Memory"), mk("ram", "GiB", ""))
	var opts []ui.Option
	for _, p := range dsPlatforms {
		opts = append(opts, ui.Option{Value: p.ID, Text: p.Name})
	}
	d.plat = ui.NewSelect(opts, d.ds.Plat, func(v string) { d.ds.Plat = v; d.draw() })
	d.plat.Height, d.plat.Radius, d.plat.FontSize, d.plat.Weight, d.plat.Pad = 40, 9, 14, ui.WeightMedium, 13
	d.platLabel = label("Target platform")
	platB := ui.VBox(6, d.platLabel, d.plat)
	d.fields = &dsGrid{}
	d.fields.Children = []ui.Widget{d.amount, d.kind, used, osB, ram, platB}

	d.result = &dsResult{}
	d.result.copy = ui.PrimaryButton("Copy size", func() {
		if d.result.copyValue != "" {
			d.copySize(d.result.copyValue, nil)
		}
	})
	d.result.copy.Icon = "copy"
	d.result.copy.Height, d.result.copy.ExactHeight, d.result.copy.FontSize, d.result.copy.PadX = 40, true, 14, 15
	d.result.copy.Face, d.result.copy.FaceHover, d.result.copy.Radius = &dsCopyFace, ui.Hex("#174dbd"), 10
	d.result.Children = []ui.Widget{d.result.copy}
	d.feedback = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	d.feedback.Hidden = true

	// Compare platforms and How it works open as right-side drawers
	// (rule 330) instead of the page's folds.
	d.compareB = newDsAction("Compare platforms", "compare", d.openCompare)
	d.howB = newDsAction("How it works", "about", d.openHow)
	actions := ui.HBox(8, d.compareB, ui.Spacer(), d.howB)
	actions.Align = ui.AlignCenter

	body := ui.VBox(10, ui.VBox(17, d.modes, d.fields, d.result, d.feedback), &dsOutset{Box: actions, By: 6})
	reset := newDsAction("Reset", "undo", d.reset)
	reset.quiet, reset.Tooltip = true, "Reset calculator"
	d.dlg = ui.NewDialog("Disk size calculator", body)
	d.dlg.Look, d.dlg.Mark, d.dlg.Radius = dsLook, "disksize", 17
	d.dlg.Width, d.dlg.TitleSize, d.dlg.HeadH, d.dlg.PadX = 660, 17, 64, 23
	d.dlg.UsePlainClose(33, 6)
	d.dlg.SetHeadActions(reset)
	d.dlg.SetPadding(ui.Insets{Top: 17, Right: 23, Bottom: 12, Left: 23}, ui.Insets{})
	d.dlg.OnClose = func() {
		if d.closeDrawer != nil {
			d.closeDrawer()
			d.closeDrawer = nil
		}
		if d.copyCancel != nil {
			d.copyCancel()
			d.copyCancel = nil
		}
	}
}

func (d *DiskSize) field(k string) *string {
	switch k {
	case "value":
		return &d.ds.Value
	case "reverse":
		return &d.ds.Reverse
	case "used":
		return &d.ds.Used
	case "os":
		return &d.ds.OS
	case "ram":
		return &d.ds.RAM
	}
	return new(string)
}

func (d *DiskSize) reset() {
	v := dsMerge(d.launch)
	if d.launch == nil {
		dsManual = v
		d.ds = &dsManual
	} else {
		d.ds = &v
	}
	if d.closeDrawer != nil {
		d.closeDrawer()
		d.closeDrawer = nil
	}
	d.showFields()
	if f := d.in[d.firstField()]; f != nil {
		d.x.Focus(f.f)
		f.f.SelectAll()
	}
}

// showFields is dsShowFields.
func (d *DiskSize) showFields() {
	move, reverse := d.ds.Mode == "move", d.ds.Mode == "plat"
	d.fields.live = move
	d.amount.Hidden, d.kind.Hidden = move, move
	for _, c := range d.fields.Children[2:5] {
		c.Base().Hidden = !move
	}
	if reverse {
		d.valueLabel.Text, d.platLabel.Text = "Disk size", "Source platform"
	} else {
		d.valueLabel.Text, d.platLabel.Text = "Windows size", "Target platform"
	}
	d.modes.Active = map[string]int{"win": 0, "plat": 1, "move": 2}[d.ds.Mode]
	d.types.Active = 0
	if d.ds.System == "0" {
		d.types.Active = 1
	}
	for k, in := range d.in {
		key := k
		if reverse && k == "value" {
			key = "reverse"
		}
		in.f.SetValue(*d.field(key))
	}
	d.plat.Value = d.ds.Plat
	d.draw()
}

// draw is dsDraw.
func (d *DiskSize) draw() {
	ds := d.ds
	p := dsPlatform(ds.Plat)
	if p == nil {
		p = &dsPlatforms[0]
	}
	move, reverse := ds.Mode == "move", ds.Mode == "plat"
	system := move || ds.System == "1"
	value := ds.Value
	if move {
		value = ds.Used
	} else if reverse {
		value = ds.Reverse
	}
	source := dsNumber(value)
	osN, ramN := dsNumber(orZero(ds.OS)), dsNumber(orZero(ds.RAM))
	message, bad, win := "", "", 0.0
	d.clearCopy()
	if reverse {
		d.in["value"].unit = dsUnit(*p)
	} else {
		d.in["value"].unit = "GiB"
	}
	switch {
	case !(source > 0):
		bad = "value"
		if move {
			bad = "used"
		}
		switch {
		case strings.TrimSpace(value) != "":
			message = "Enter a positive number without units."
		case move:
			message = "Enter the used space on the source C: drive."
		default:
			message = "Enter a disk size to see the estimate."
		}
		if ds.Extra > 0 && ds.Mode == "win" && strings.TrimSpace(value) == "" {
			message = "Enter the final Windows size, including at least " + dsNum(ds.Extra) + " GiB of additional space."
		}
	case move && (math.IsNaN(osN) || math.IsNaN(ramN)):
		bad, message = "os", "Enter zero or more for Windows and apps."
		if !math.IsNaN(osN) {
			bad, message = "ram", "Enter zero or more for memory."
		}
	default:
		switch {
		case move:
			win = dsMoveSize(source, osN, ramN)
		case reverse:
			win = dsWindowsShows(source, system, *p)
		default:
			win = source
		}
		if !dsSafe(dsToType(win, system, dsPlatforms[0])) {
			bad, message = "value", "The size is too large. Enter a smaller number."
			if move {
				bad = "used"
			}
		} else if reverse && math.Round(win*10) == 0 {
			bad, message = "value", "This disk has less than 0.1 GiB available after reserved space. Enter a larger size."
		}
	}
	if bad != "" && strings.Contains(d.in[bad].f.Value, ",") {
		message = "Use a decimal point and leave out thousands separators."
	}
	invalid := bad != "" && strings.TrimSpace(d.in[bad].f.Value) != ""
	for k, in := range d.in {
		in.f.Invalid = invalid && k == bad
	}
	d.message, d.invalid, d.win, d.source = message, invalid, win, source
	r := d.result
	r.message, r.invalid = message, invalid
	d.compareB.Disabled = message != ""
	if message != "" {
		r.copyValue, r.number, r.label, r.note = "", "", "", nil
		r.copy.Hidden = true
		if d.closeDrawer != nil && d.compareOpen {
			d.closeDrawer()
			d.closeDrawer = nil
		}
		d.refresh()
		return
	}
	r.copy.Hidden = false
	n := dsToType(win, system, *p)
	result := n
	if reverse {
		result = math.Round(win*10) / 10
		r.label = "Estimated size in Windows"
		r.unit = "GiB"
	} else {
		r.label = "Enter on " + p.Name
		r.unit = dsUnit(*p)
	}
	r.number = dsNum(result)
	r.copyValue = strconv.FormatFloat(result, 'f', -1, 64)
	var note []dsRun
	if move {
		note = append(note, dsRun{"C: needs " + dsNum(win) + " GiB. ", false})
	}
	if reverse {
		note = append(note, dsRun{strings.TrimSpace(value) + " " + dsUnit(*p), true}, dsRun{" on " + p.Name, false})
	} else {
		note = append(note, dsRun{"Windows shows about ", false}, dsRun{dsNum(dsWindowsShows(n, system, *p)) + " GiB", true})
	}
	if !move {
		note = append(note, dsRun{" · " + dsNum(dsOverhead(system)/dsGiB) + " GiB reserved", false})
	}
	r.note = note
	d.refresh()
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

func (d *DiskSize) refresh() {
	if d.drawerBody != nil {
		d.fillDrawer()
	}
	if d.x.UI != nil {
		d.x.UI.Layout()
	}
	d.x.Invalidate()
}

func (d *DiskSize) clearCopy() {
	if d.copyCancel != nil {
		d.copyCancel()
		d.copyCancel = nil
	}
	d.feedback.Hidden = true
	d.result.copy.Text, d.result.copy.Icon, d.result.copy.Face = "Copy size", "copy", &dsCopyFace
	for _, b := range d.rowCopies {
		b.Icon = "copy"
	}
}

// copySize is dsCopySize: the number to the clipboard, Copied for 1.6 s.
func (d *DiskSize) copySize(value string, row *ui.Button) {
	d.clearCopy()
	if d.x.Host == nil || !d.x.Host.SetClipboardText(value) {
		d.feedback.Text, d.feedback.Hidden = "Could not copy. Select the number and press Ctrl+C.", false
		d.refresh()
		return
	}
	if row != nil {
		row.Icon = "verify"
	} else {
		d.result.copy.Text, d.result.copy.Icon, d.result.copy.Face = "Copied", "verify", &dsCopiedFace
	}
	d.copyCancel = d.x.Host.After(1600*time.Millisecond, func() {
		d.copyCancel = nil
		d.clearCopy()
		d.refresh()
	})
	d.refresh()
}
