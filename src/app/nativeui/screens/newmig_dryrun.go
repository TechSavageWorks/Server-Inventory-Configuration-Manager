package screens

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// CePhase is one phase of a cutover estimate (ceResult's phases).
type CePhase struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	Source       string  `json:"source"`
	Seconds      float64 `json:"seconds"`
	MinSeconds   float64 `json:"minSeconds"`
	MaxSeconds   float64 `json:"maxSeconds"`
	Applicable   *bool   `json:"applicable"`
	Insufficient bool    `json:"insufficient"`
	Capped       bool    `json:"capped"`
	Basis        string  `json:"basis"`
	Substeps     []struct {
		ID      string  `json:"id"`
		Title   string  `json:"title"`
		Seconds float64 `json:"seconds"`
		Source  string  `json:"source"`
		Basis   string  `json:"basis"`
	} `json:"substeps"`
	Drives []struct {
		Key          string  `json:"key"`
		TotalSeconds float64 `json:"totalSeconds"`
		Insufficient bool    `json:"insufficient"`
		Capped       bool    `json:"capped"`
	} `json:"drives"`
}

func (p CePhase) off() bool { return p.Applicable != nil && !*p.Applicable }

// CeEstimate is a cutover estimate with its phases.
type CeEstimate struct {
	TotalSeconds float64   `json:"totalSeconds"`
	MinSeconds   float64   `json:"minSeconds"`
	MaxSeconds   float64   `json:"maxSeconds"`
	Insufficient bool      `json:"insufficient"`
	Capped       bool      `json:"capped"`
	Confidence   string    `json:"confidence"`
	Phases       []CePhase `json:"phases"`
	Warnings     []string  `json:"warnings"`
	Assumptions  []string  `json:"assumptions"`
}

// ceTimeText is ceTimeText (rule 290).
func ceTimeText(insufficient, capped bool, sec float64) string {
	if insufficient {
		return "Not enough data yet"
	}
	t := MhDur(sec)
	if capped {
		t = "More than " + t
	}
	return t
}

// mhConfLabel is mhConfLabel: the words and the chip tone.
func mhConfLabel(c string) (string, ui.ChipTone) {
	switch c {
	case "high":
		return "High confidence", ui.ChipGood
	case "medium":
		return "Medium confidence", ui.ChipActive
	case "low":
		return "Early estimate", ui.ChipWarning
	}
	return "Baseline estimate", ui.ChipNeutral
}

func mhSourceLabel(src string) string {
	switch src {
	case "measured":
		return "Measured"
	case "derived":
		return "From recent data"
	case "not_applicable":
		return "Skipped"
	}
	return "Baseline"
}

// cePhaseColor is .ce-seg-p1 to p4.
func cePhaseColor(id string) ui.Color {
	switch id {
	case "final_copy_source":
		return ui.Hex("#2563eb")
	case "turn_off_source":
		return ui.Hex("#d08a14")
	case "final_copy_destination":
		return ui.Hex("#0f766e")
	}
	return ui.Hex("#1d8a52")
}

// ceBar is .ce-bar: one colored segment per phase that takes time.
type ceBar struct {
	ui.Node
	phases []CePhase
}

func (b *ceBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 8} }
func (b *ceBar) Layout(_ *ui.Ctx, r ui.Rect)              { b.Bounds = r }
func (b *ceBar) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (b *ceBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, 4, x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
	sum := 0.0
	for _, p := range b.phases {
		if !p.off() && p.Seconds > 0 {
			sum += p.Seconds
		}
	}
	if sum <= 0 {
		return
	}
	at := r.X
	for _, p := range b.phases {
		if p.off() || p.Seconds <= 0 {
			continue
		}
		w := math.Max(3, r.W*p.Seconds/sum) - 1
		c.FillRect(ui.Rect{X: at, Y: r.Y, W: w, H: r.H}, cePhaseColor(p.ID))
		at += w + 1
	}
}

// ceDot is .ce-phase-dot.
type ceDot struct {
	ui.Node
	col ui.Color
}

func (d *ceDot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 8, H: 8} }
func (d *ceDot) Layout(_ *ui.Ctx, r ui.Rect)      { d.Bounds = r }
func (d *ceDot) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (d *ceDot) Paint(_ *ui.Ctx, c ui.Canvas)     { c.FillRoundRect(d.Bounds, 2, d.col) }

var ceStage = regexp.MustCompile(`^(restart|app_start|app_check)$`)

// ceConfColors is .ce-conf and ceSource .ce-phase-src, which has no line.
var ceConfColors = map[ui.ChipTone]ui.ChipColors{
	ui.ChipNeutral: {Ink: ui.Hex("#334155"), Fill: ui.Hex("#ffffff"), Border: ui.Hex("#cbd5e1")},
	ui.ChipGood:    {Ink: ui.Hex("#166534"), Fill: ui.Hex("#e9f6ee"), Border: ui.Hex("#a7d8b8")},
	ui.ChipActive:  {Ink: ui.Hex("#1d4ed8"), Fill: ui.Hex("#edf3fe"), Border: ui.Hex("#b9cdf2")},
	ui.ChipWarning: {Ink: ui.Hex("#74551f"), Fill: ui.Hex("#fff9ea"), Border: ui.Hex("#f0cf8a")},
}

var ceSource = ui.ChipColors{Ink: ui.Hex("#52647c"), Fill: ui.Hex("#f1f5f9")}

// CeBreakdown is ceRenderBreakdown: the total, its range and confidence,
// the phase bar and each phase with its source, time and basis.
func CeBreakdown(est *CeEstimate, compact bool, title string) ui.Widget {
	if est == nil || len(est.Phases) == 0 {
		return nil
	}
	if title == "" {
		title = "Estimated cutover time"
	}
	head := ui.HBox(7, ui.Text(title, 12.5, ui.WeightBold, ui.ToneText), ui.Spacer())
	head.Align, head.Wrap = ui.AlignCenter, true
	tot := ui.Text(ceTimeText(est.Insufficient, est.Capped, est.TotalSeconds), 14, ui.WeightBold, ui.ToneText)
	tot.Mono = true
	head.Children = append(head.Children, tot)
	if !est.Insufficient && !est.Capped && est.MaxSeconds > est.MinSeconds {
		head.Children = append(head.Children, ui.Text("("+MhDur(est.MinSeconds)+" – "+MhDur(est.MaxSeconds)+")", 11.5, ui.WeightNormal, ui.ToneMuted))
	}
	ct, tone := mhConfLabel(est.Confidence)
	head.Children = append(head.Children, &ui.Chip{Text: ct, Colors: ceConfColors[tone], Strong: true})
	kids := []ui.Widget{head}
	for _, p := range est.Phases {
		if !p.off() && p.Seconds > 0 {
			kids = append(kids, &ceBar{phases: est.Phases})
			break
		}
	}
	rows := ui.VBox(5)
	for _, p := range est.Phases {
		off := p.off()
		t := p.Title
		if t == "" {
			t = p.ID
		}
		src := &ui.Chip{Text: mhSourceLabel(p.Source), Colors: ceSource, PadX: 7, PadY: 1}
		tt := "Skipped (0 s)"
		if !off {
			tt = ceTimeText(p.Insufficient, p.Capped, p.Seconds)
			if !p.Insufficient && !p.Capped && !compact && p.MaxSeconds > p.MinSeconds {
				tt += " (" + MhDur(p.MinSeconds) + "–" + MhDur(p.MaxSeconds) + ")"
			}
		}
		tl := ui.Text(tt, 12, ui.WeightBold, ui.ToneText)
		tl.Mono = true
		main := ui.HBox(6, &ceDot{col: cePhaseColor(p.ID)}, ui.Text(t, 12, ui.WeightSemibold, ui.ToneText), src, ui.Spacer(), tl)
		main.Align = ui.AlignCenter
		row := ui.VBox(2, main)
		if p.Basis != "" {
			row.Children = append(row.Children, formHelp(p.Basis))
		}
		if !compact && len(p.Drives) > 0 {
			var ds []string
			for _, d := range p.Drives {
				ds = append(ds, driveColon(d.Key)+" "+ceTimeText(d.Insufficient, d.Capped, d.TotalSeconds))
			}
			row.Children = append(row.Children, formHelp(strings.Join(ds, " · ")))
		}
		if !off {
			var st, basis []string
			for _, s := range p.Substeps {
				if ceStage.MatchString(s.ID) {
					m := ""
					if s.Source == "measured" {
						m = " (measured)"
					}
					st = append(st, s.Title+": "+MhDur(s.Seconds)+m)
					b := s.Basis
					if b == "" {
						b = mhSourceLabel(s.Source)
					}
					basis = append(basis, s.Title+": "+b)
				}
			}
			if len(st) > 0 {
				l := formHelp(strings.Join(st, " · "))
				l.Tooltip = strings.Join(basis, "\n")
				row.Children = append(row.Children, l)
			}
		}
		fill := ui.Hex("#ffffff")
		if off {
			fill = ui.Hex("#f6f8fc")
		}
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Themed(fill, ui.TwinFill), Border: x.Theme.Line, BorderW: 1, Radius: 7, Padding: ui.Insets{Top: 6, Right: 9, Bottom: 6, Left: 9}}
		}
		rows.Children = append(rows.Children, row)
	}
	kids = append(kids, rows)
	for _, w := range est.Warnings {
		l := formHelp(w)
		l.Tone = ui.ToneWarn
		kids = append(kids, l)
	}
	if !compact && len(est.Assumptions) > 0 {
		list := ui.VBox(2)
		for _, a := range est.Assumptions {
			li := ui.HBox(7, formHelp("•"), grow(formHelp(a)))
			li.Align = ui.AlignStart
			li.Style.Padding.Left = 6
			list.Children = append(list.Children, li)
		}
		kids = append(kids, list)
	}
	box := ui.VBox(8, kids...)
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f8fafc"), ui.TwinFill), Border: x.Theme.Line, BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}}
	}
	return box
}

// DryResult is POST /api/plans/dryrun's dryRun.
type DryResult struct {
	SeedSeconds     float64     `json:"seedSeconds"`
	SeedBytes       float64     `json:"seedBytes"`
	Concurrency     int         `json:"concurrency"`
	SyncBytesPerDay float64     `json:"syncBytesPerDay"`
	SyncMbps        float64     `json:"syncMbps"`
	LongestCutover  float64     `json:"longestCutover"`
	CopyNeed        float64     `json:"copyNeed"`
	CopyFree        float64     `json:"copyFree"`
	CopyOK          bool        `json:"copyOk"`
	Rate            float64     `json:"rate"`
	RateMeasured    bool        `json:"rateMeasured"`
	RateFrom        int         `json:"rateFrom"`
	LimitMbps       float64     `json:"limitMbps"`
	CutoverEstimate *CeEstimate `json:"cutoverEstimate"`
	Warnings        []string    `json:"warnings"`
	VMs             []struct {
		Name           string  `json:"name"`
		Method         string  `json:"method"`
		UsedBytes      float64 `json:"usedBytes"`
		SeedSeconds    float64 `json:"seedSeconds"`
		ChangePerDay   float64 `json:"changePerDay"`
		ChangeMeasured bool    `json:"changeMeasured"`
		SyncSeconds    float64 `json:"syncSeconds"`
		CutoverSeconds float64 `json:"cutoverSeconds"`
	} `json:"vms"`
	Datastores []struct {
		Name    string  `json:"name"`
		Free    float64 `json:"free"`
		Growth  float64 `json:"growth"`
		Reserve float64 `json:"reserve"`
		OK      bool    `json:"ok"`
	} `json:"datastores"`
	Assumptions []string `json:"assumptions"`
}

// DryRun is a dry run's state (nw.dry, the page's drPanel state).
type DryRun struct {
	Busy   bool
	Err    string
	Result *DryResult
	At     string
}

// DryOpts is drPanel's options.
type DryOpts struct {
	URL, Intro, Unit, UnitTitle, CutLabel, Where, DetailsTitle string
	Body                                                       func() map[string]any
}

// drTile is .dr-tile: a value over its label.
func drTile(value, label string, bad bool) ui.Widget {
	v := ui.Text(value, 16, ui.WeightBold, ui.ToneText)
	l := ui.Text(label, 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	t := ui.VBox(2, v, l)
	t.Grow = 1
	t.StyleFn = func(x *ui.Ctx) ui.Style {
		fill, line := x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), x.Theme.Line
		if bad {
			fill, line = x.Theme.Themed(ui.Hex("#fdf3f2"), ui.TwinFill), ui.Hex("#e0a49d")
		}
		return ui.Style{Background: fill, Border: line, BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	}
	return t
}

// DryRunPanel is drPanel: Estimate time, bandwidth and space, and the
// estimate's tiles, speed, cutover breakdown, warnings and each VM and
// datastore in a right-side drawer (rule 330).
func DryRunPanel(api API, post func(func()), ctx func() *ui.Ctx, d *DryRun, o DryOpts, redraw func()) ui.Widget {
	bt := "Estimate time, bandwidth and space"
	switch {
	case d.Busy:
		bt = "Estimating…"
	case d.Result != nil:
		bt = "Estimate again"
	}
	var run *ui.Button
	run = ui.SecondaryButton(bt, "", func() {
		if d.Busy {
			return
		}
		d.Busy, d.Err = true, ""
		redraw()
		body := o.Body()
		url := o.URL
		if url == "" {
			url = "/api/plans/dryrun"
		}
		go func() {
			c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			var out struct {
				DryRun *DryResult `json:"dryRun"`
			}
			err := api.Post(c, url, body, &out)
			post(func() {
				d.Busy = false
				if err != nil {
					d.Err = err.Error()
				} else {
					d.Result, d.At = out.DryRun, clockOf(time.Now(), false)
				}
				redraw()
			})
		}()
	})
	run.Disabled = d.Busy
	intro := o.Intro
	if intro == "" {
		intro = "Reads the inventory, this plan's settings and earlier copies; it copies nothing."
	}
	st := formHelp(intro)
	switch {
	case d.Err != "":
		st.Text, st.Tone = d.Err, ui.ToneBad
	case d.Result != nil:
		st.Text = "Estimated " + d.At + ". Nothing was copied or changed."
	}
	head := ui.HBox(12, run, grow(st))
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head}
	r := d.Result
	if r != nil {
		unit, where, cut := o.Unit, o.Where, o.CutLabel
		if unit == "" {
			unit = "VM"
		}
		if where == "" {
			where = "the copy folder"
		}
		if cut == "" {
			cut = "Longest cutover (VM off)"
		}
		conc := r.Concurrency
		if conc < 1 {
			conc = 1
		}
		space := "Needed of " + BytesShort(r.CopyFree) + " free in " + where
		if r.CopyFree < 0 {
			space = "Needed in " + where + " (free space not known)"
		}
		tiles := ui.HBox(8,
			drTile(mpDuration(r.SeedSeconds), "First copies, "+BytesShort(r.SeedBytes)+", "+plural(conc, unit)+" at once", false),
			drTile(BytesShort(r.SyncBytesPerDay)+" a day", fmt.Sprintf("Keeping copies in sync (about %g Mbps)", math.Round(r.SyncMbps*10)/10), false),
			drTile(mpDuration(r.LongestCutover), cut, false),
			drTile(BytesShort(r.CopyNeed), space, !r.CopyOK))
		tiles.Align = ui.AlignStretch
		kids = append(kids, tiles)
		speed := "Speed " + BytesShort(math.Round(r.Rate)) + "/s per copy, "
		if r.RateMeasured {
			speed += "measured from " + plural(r.RateFrom, "earlier copy round")
		} else {
			speed += "assumed (no earlier copies to measure)"
		}
		if r.LimitMbps > 0 {
			speed += fmt.Sprintf(", limited to %g Mbps", r.LimitMbps)
		}
		kids = append(kids, formHelp(speed+"."))
		if ce := r.CutoverEstimate; ce != nil && len(ce.Phases) == 4 {
			if w := CeBreakdown(ce, true, "Estimated cutover breakdown"); w != nil {
				kids = append(kids, ui.VBox(0, mvTopPx(8, w), mvTopPx(8, ui.VBox(0))))
			}
		}
		for _, w := range r.Warnings {
			l := formHelp(w)
			l.Tone = ui.ToneWarn
			kids = append(kids, l)
		}
		dt := o.DetailsTitle
		if dt == "" {
			dt = "Each VM and datastore"
		}
		kids = append(kids, ui.HBox(0, foldText(dt, 14, false, "#1b2333", func() {
			x := ctx()
			if x == nil {
				return
			}
			dr := ui.NewDrawer(dt, drDetails(r, o))
			dr.Kind = ui.DrawerFold
			dr.Open(x)
		}), ui.Spacer()))
	}
	return ui.VBox(8, kids...)
}

// drDetails is the estimate's per-VM table, datastores and assumptions.
func drDetails(r *DryResult, o DryOpts) ui.Widget {
	ut := o.UnitTitle
	if ut == "" {
		ut = "VM"
	}
	var rows [][]any
	for _, v := range r.VMs {
		n := v.Name
		if v.Method == "offline" {
			n += " (copied at cutover)"
		}
		seed := "At cutover"
		if v.SeedSeconds > 0 {
			seed = mpDuration(v.SeedSeconds)
		}
		ch := BytesShort(v.ChangePerDay) + " (assumed)"
		if v.ChangeMeasured {
			ch = BytesShort(v.ChangePerDay) + " (measured)"
		}
		sy := ""
		if v.SyncSeconds > 0 {
			sy = mpDuration(v.SyncSeconds)
		}
		rows = append(rows, []any{n, BytesShort(v.UsedBytes), seed, ch, sy, mpDuration(v.CutoverSeconds)})
	}
	list := vmTable([]string{ut, "Used", "First copy", "Change a day", "Each sync", "Cutover"}, rows)
	list.Cols.Class, list.Plain, list.NoWrap = "vm-table dr-table", true, true
	kids := []ui.Widget{list}
	for _, ds := range r.Datastores {
		l := formHelp(ds.Name + ": " + BytesShort(ds.Free) + " free, copies grow it by up to " + BytesShort(ds.Growth) + " while their snapshots exist, " + BytesShort(ds.Reserve) + " kept free")
		if !ds.OK {
			l.Tone = ui.ToneBad
		}
		kids = append(kids, l)
	}
	if len(r.Assumptions) > 0 {
		list := ui.VBox(0)
		for _, a := range r.Assumptions {
			li := ui.HBox(7, bodyText("•", 14, ui.WeightNormal, "#101828"), grow(bodyText(a, 14, ui.WeightNormal, "#101828")))
			li.Align, li.Style.Padding.Left = ui.AlignStart, 28
			list.Children = append(list.Children, li)
		}
		kids = append(kids, ui.VBox(0, bodyText("Assumed", 14, ui.WeightBold, "#101828"), mvTopPx(11, list)))
	}
	return ui.VBox(8, kids...)
}

// dryBody is nwDryBody.
func (m *NewMigration) dryBody() map[string]any {
	o := m.opts
	methods := map[string]string{}
	for _, vm := range m.offlineVMs() {
		methods[vm.ID] = "offline"
	}
	var ids []string
	for _, vm := range m.pickedVMs() {
		ids = append(ids, vm.ID)
	}
	server := ""
	if m.inv != nil {
		server = m.inv.Inventory.Server
	}
	return map[string]any{"server": server, "vmIds": ids, "methods": methods, "syncMinutes": o.SyncMinutes, "concurrency": o.Concurrency,
		"throttle": map[string]any{"businessMbps": nwNum(o.BizMbps), "limitMbps": nwNum(o.OffMbps), "businessStart": o.BizStart, "businessEnd": o.BizEnd},
		"copyRoot": strings.TrimSpace(m.copyRoot), "remoteHost": m.dryRemote(), "node": m.node, "fixUp": o.FixUp && o.StartVMs}
}

// PrepareItem is one VM of a Prepare on VMware batch (prepareBatch).
type PrepareItem struct {
	ID        string   `json:"id"`
	VM        string   `json:"vm"`
	State     string   `json:"state"`
	Percent   float64  `json:"percent"`
	Step      string   `json:"step"`
	Task      string   `json:"task"`
	StartedAt string   `json:"startedAt"`
	EndedAt   string   `json:"endedAt"`
	Done      []string `json:"done"`
	Skipped   []string `json:"skipped"`
	Error     string   `json:"error"`
}

var vmBatchStateLabels = map[string]string{"waiting": "Waiting", "running": "Running", "done": "Done", "failed": "Failed", "stopped": "Not started"}

// batchPanel is nwBatchPanel: a Prepare on VMware batch's live progress.
func (m *NewMigration) batchPanel() ui.Widget {
	v := m.st.VMware
	list := v.PrepareBatch
	if len(list) == 0 {
		return nil
	}
	done, failed := 0, 0
	whole := 0.0
	for _, i := range list {
		switch i.State {
		case "done":
			done++
		case "failed":
			failed++
		}
		switch i.State {
		case "running":
			if i.Percent > 0 {
				whole += i.Percent / 100
			}
		case "waiting":
		default:
			whole++
		}
	}
	running := v.Running && v.Action == "prepare"
	t := "Prepared on VMware: "
	if running {
		t = "Preparing on VMware: "
	}
	t += fmt.Sprintf("%d of %d done", done, len(list))
	if failed > 0 {
		t += fmt.Sprintf(", %d failed", failed)
	}
	kids := []ui.Widget{ui.Text(t, 12.5, ui.WeightBold, ui.ToneText), &progressBar{Pct: int(math.Round(whole * 100 / float64(len(list)))), Known: true}}
	now := m.Now()
	for _, it := range list {
		head := ui.HBox(8, ui.Text(it.VM, 12.5, ui.WeightSemibold, ui.ToneText), ui.Text(vmBatchStateLabels[it.State], 12, ui.WeightNormal, ui.ToneMuted))
		head.Align = ui.AlignCenter
		start, e1 := time.Parse(time.RFC3339, it.StartedAt)
		end := now
		if t2, e2 := time.Parse(time.RFC3339, it.EndedAt); e2 == nil {
			end = t2
		}
		if e1 == nil {
			sec := math.Max(1, math.Round(end.Sub(start).Seconds()))
			head.Children = append(head.Children, ui.Text(mpDuration(sec), 12, ui.WeightNormal, ui.ToneMuted))
		}
		row := ui.VBox(4, head)
		if it.State == "running" {
			step := it.Step
			if step == "" {
				step = "Starting."
			}
			row.Children = append(row.Children, formHelp(step))
			pct := -1
			text := "Waiting for vSphere to report how far it is."
			if it.Percent >= 0 {
				pct = int(it.Percent)
				task := it.Task
				if task == "" {
					task = "Working"
				}
				text = fmt.Sprintf("%s: %d%% (as vSphere reports it)", task, pct)
			}
			if pct < 0 {
				pct = 0
			}
			row.Children = append(row.Children, &progressBar{Pct: pct}, formHelp(text))
		}
		if bits := append(append([]string{}, it.Done...), it.Skipped...); len(bits) > 0 && (it.State == "done" || it.State == "failed") {
			row.Children = append(row.Children, formHelp(strings.Join(bits, " ")))
		}
		if it.Error != "" {
			l := formHelp(it.Error)
			l.Tone = ui.ToneBad
			row.Children = append(row.Children, l)
		}
		kids = append(kids, row)
	}
	if running {
		stop := ui.SecondaryButton("Stop after this VM", "", nil)
		stop.Disabled = v.CancelRequested
		stop.OnClick = func() {
			stop.Disabled = true
			api := m.api
			go func() {
				c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				err := api.Post(c, "/api/vmware/cancel", map[string]any{}, nil)
				m.post(func() {
					if err != nil {
						stop.Disabled = false
						m.errText = err.Error()
					} else {
						m.st.VMware.CancelRequested = true
					}
					m.renderNav()
					m.relayout()
				})
			}()
		}
		kids = append(kids, ui.HBox(0, stop, ui.Spacer()))
	}
	nb := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{ui.VBox(8, kids...)}
	return nb
}

// dryRemote is the connected remote host's name for nwDryBody.
func (m *NewMigration) dryRemote() string {
	if h := m.hvr(); m.remote() && h != nil {
		return h.Host
	}
	return ""
}
