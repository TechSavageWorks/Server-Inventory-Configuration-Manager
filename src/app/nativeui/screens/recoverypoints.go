package screens

import (
	"context"
	"math"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Recovery points (the page's #ptDialog, ptOpen/ptRender, vmpoints.go): each
// plan VM's copy keeps earlier points; the usable badge opens this window,
// where a test or a cutover can start from an earlier one.

// RecoveryPoint is one kept point of a plan VM (vmPoint).
type RecoveryPoint struct {
	At      string  `json:"at"`
	Bytes   float64 `json:"bytes"`
	Latest  bool    `json:"latest"`
	Pending bool    `json:"pending"`
}

// ptVM is the part of mbVMView the window reads.
type ptVM struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	State     string          `json:"state"`
	Seeded    bool            `json:"seeded"`
	Method    string          `json:"method"`
	CutoverAt string          `json:"cutoverAt"`
	Test      any             `json:"test"`
	Points    []RecoveryPoint `json:"points"`
	Leftover  *Leftover       `json:"leftover"`
	Down      *PlanDown       `json:"down"`
	// RolledBack and LastSync tell a VM migrated again and not synced since.
	RolledBack *PlanRollback `json:"rolledBack"`
	LastSync   string        `json:"lastSync"`
}

type ptPlan struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	VMs  []ptVM `json:"vms"`
}

// RecoveryPoints is the open window.
type RecoveryPoints struct {
	x      *ui.Ctx
	api    API
	post   func(func())
	planID string
	vmID   string
	// Now is the clock (tests); OnDone runs after a test or cutover starts
	// (the page's mpLoad).
	Now    func() time.Time
	OnDone func()

	plan   *ptPlan
	vm     *ptVM
	chosen string
	busy   bool
	closed bool
	err    string

	dlg   *ui.Dialog
	intro *ui.Label
	list  *ui.Box
	test  *ui.Button
	cut   *ui.Button
	why   *ui.Label
}

// OpenRecoveryPoints is ptOpen(planId, vmId): it reads GET /api/plans and
// shows the VM's points, newest first.
func OpenRecoveryPoints(x *ui.Ctx, api API, post func(func()), planID, vmID string) *RecoveryPoints {
	if x == nil {
		return nil
	}
	w := &RecoveryPoints{x: x, api: api, post: post, planID: planID, vmID: vmID, Now: time.Now}
	w.intro = formHelp("Reading the recovery points…")
	w.list = ui.VBox(4)
	w.list.Style.Padding = ui.Insets{Top: 2, Right: 2, Bottom: 2, Left: 2}
	w.test = ui.SecondaryButton("Test from this point", "", w.startTest)
	w.cut = ui.PrimaryButton("Cut over to this point…", w.startCut)
	w.test.Disabled, w.cut.Disabled = true, true
	w.why = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	w.why.Wrap = true
	scroll := ui.NewScroll(w.list)
	list := &ptListFrame{Node: ui.Node{Children: []ui.Widget{scroll}}, inner: w.list}
	body := ui.VBox(8, w.intro, list, ui.HBox(8, w.test, w.cut, ui.Spacer()), w.why)
	w.dlg = actDialog(x, "Recovery points", body)
	w.dlg.Width = 640
	w.dlg.OnClose = func() { w.closed = true }
	w.dlg.Show(x)
	w.read()
	return w
}

func (w *RecoveryPoints) onUI(fn func()) {
	if w.post != nil {
		w.post(fn)
	} else {
		fn()
	}
}

func (w *RecoveryPoints) relayout() {
	if w.x != nil && w.x.UI != nil {
		w.x.UI.Layout()
		w.x.Invalidate()
	}
}

// read loads the plans (ptOpen's request when the plan is not at hand).
func (w *RecoveryPoints) read() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Plans []ptPlan `json:"plans"`
		}
		err := w.api.Get(ctx, "/api/plans", &out)
		w.onUI(func() {
			if w.closed {
				return
			}
			if err != nil {
				w.err = "The recovery points could not be read: " + err.Error()
			} else {
				w.err = ""
				w.plan, w.vm = nil, nil
				for i := range out.Plans {
					if out.Plans[i].ID != w.planID {
						continue
					}
					w.plan = &out.Plans[i]
					for j := range w.plan.VMs {
						if w.plan.VMs[j].ID == w.vmID {
							w.vm = &w.plan.VMs[j]
						}
					}
				}
			}
			w.render()
			w.relayout()
		})
	}()
}

func (w *RecoveryPoints) when(t string) string { return FmtWhen(t, w.Now(), false) }

// ptCanTest says why a test cannot start from a point ("" when it can).
func ptCanTest(v *ptVM, when func(string) string) string {
	if awaitsSync(v.RolledBack, v.Seeded, v.State, v.LastSync) {
		return v.Name + " can be tested after its next sync."
	}
	row := PlanVMMore{Leftover: v.Leftover, Down: v.Down}
	row.State = v.State
	if row.copiesInUse() {
		return "A new VM may run on the copies of " + v.Name + ". Settle that on its row first."
	}
	if v.Test != nil {
		return v.Name + " already has a test VM. End it first."
	}
	if when(v.CutoverAt) != "" {
		return v.Name + " is scheduled to cut over; cancel that first."
	}
	if v.State == "ready" || (v.State == "failed" && v.Seeded) {
		return ""
	}
	if v.State == "done" {
		return v.Name + " is cut over."
	}
	return v.Name + " can be tested once a copy round finishes."
}

// ptCanCut says why a cutover cannot start from a point ("" when it can).
func ptCanCut(v *ptVM) string {
	switch {
	case v.Method == "offline":
		return v.Name + " is copied at its cutover only."
	case v.Test != nil:
		return "End the test of " + v.Name + " first."
	case v.State == "done":
		return v.Name + " is cut over."
	case v.State == "cutting":
		return v.Name + " is cutting over now."
	case !v.Seeded:
		return v.Name + " has no whole copy yet."
	}
	return ""
}

// render is ptRender.
func (w *RecoveryPoints) render() {
	w.list.Children = nil
	v := w.vm
	if w.err != "" {
		w.intro.Text, w.intro.Tone = w.err, ui.ToneBad
		w.test.Disabled, w.cut.Disabled = true, true
		return
	}
	w.intro.Tone = ui.ToneMuted
	if v == nil {
		w.intro.Text = "This VM is no longer in the plan."
		w.test.Disabled, w.cut.Disabled = true, true
		w.why.Text = ""
		return
	}
	w.dlg.Title = "Recovery points of " + v.Name
	points := v.Points
	if len(points) > 0 {
		w.intro.Text = "Newest first. A test VM starts on differencing disks of the point you pick, so the copies keep syncing afterwards. A cutover to an earlier point shuts the source down and copies its last changes as usual, then starts the new VM as the copy was at that point."
	} else {
		w.intro.Text = "No recovery points are kept for " + v.Name + " yet. They appear after its next copy round, unless Help > Settings or the plan keeps none."
	}
	if w.chosen == "" && len(points) > 0 {
		w.chosen = points[0].At
	}
	for i, p := range points {
		p := p
		desc := "Earlier copy"
		switch {
		case p.Latest:
			desc = "Newest copy"
		case p.Pending:
			desc = "Last whole copy (the round after it stopped part way)"
		case i == 0:
			desc = "Newest whole copy"
		}
		size := ""
		if !p.Latest {
			size = formatBytesShort(p.Bytes) + " kept"
		}
		w.list.Children = append(w.list.Children, &ptRow{When: w.when(p.At), Desc: desc, Size: size, On: p.At == w.chosen,
			OnPick: func() {
				w.chosen = p.At
				w.render()
				w.relayout()
			}})
	}
	whyT, whyC := "No point to start from.", "No point to start from."
	if len(points) > 0 {
		whyT, whyC = ptCanTest(v, w.when), ptCanCut(v)
	}
	w.test.Disabled = whyT != "" || w.busy
	w.cut.Disabled = whyC != "" || w.busy
	switch {
	case w.busy:
	case whyT != "" && whyC != "":
		w.why.Text = whyT
	case whyT != "":
		w.why.Text = whyT
	default:
		w.why.Text = whyC
	}
}

func (w *RecoveryPoints) chosenPoint() *RecoveryPoint {
	if w.vm == nil {
		return nil
	}
	for i := range w.vm.Points {
		if w.vm.Points[i].At == w.chosen {
			return &w.vm.Points[i]
		}
	}
	return nil
}

func (w *RecoveryPoints) close() {
	if !w.closed {
		w.dlg.Close()
	}
}

// startTest is ptTest: a test VM from the chosen point.
func (w *RecoveryPoints) startTest() {
	p := w.chosenPoint()
	if w.vm == nil || p == nil || w.test.Disabled {
		return
	}
	point := p.At
	if p.Latest {
		point = ""
	}
	w.busy = true
	w.test.Disabled = true
	w.why.Text, w.why.Tone = "Making the test VM from the copy of "+w.when(p.At)+"…", ui.ToneMuted
	w.relayout()
	body := map[string]any{"action": "test", "id": w.plan.ID, "vmIds": []string{w.vm.ID}, "point": point}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := w.api.Post(ctx, "/api/plans", body, nil)
		w.onUI(func() {
			w.busy = false
			if err != nil {
				w.why.Text, w.why.Tone = err.Error(), ui.ToneBad
				w.test.Disabled = false
				w.relayout()
				return
			}
			w.close()
			if w.OnDone != nil {
				w.OnDone()
			}
			w.relayout()
		})
	}()
}

// startCut is ptCut: the cutover confirmation for the chosen point.
func (w *RecoveryPoints) startCut() {
	p := w.chosenPoint()
	if w.vm == nil || p == nil || w.cut.Disabled {
		return
	}
	v, plan, when := w.vm, w.plan, w.when(p.At)
	w.close()
	o := migrateDialog{Title: "Cut over " + v.Name, Path: "/api/plans", Field: "confirm", Expected: plan.Name, Label: "Type the plan's name to confirm", Button: "Shut down and cut over",
		Understand: "I understand " + v.Name + " is shut down and moved now",
		Paras:      []string{v.Name + "'s guest is shut down now and its last changes are copied and verified. Then the Hyper-V VM is created."},
		Body:       map[string]any{"action": "cutover", "id": plan.ID, "vmIds": []string{v.ID}, "at": "now", "point": ""},
		After: func() {
			if w.OnDone != nil {
				w.OnDone()
			}
		}}
	if !p.Latest {
		o.Title += " to " + when
		o.Understand = "I understand " + v.Name + " is shut down and starts on Hyper-V as it was at " + when
		o.Alert = "Everything written on " + v.Name + " after " + when + " will not be on the new VM. The source is left off and unchanged, so Roll back can start it again."
		o.Paras = []string{v.Name + "'s guest is shut down now and its last changes are copied and verified. The copies then go back to the point of " + when + " (the newest copy is kept as a point, so this can be undone) and the Hyper-V VM is created from them."}
		o.Body["point"] = p.At
	}
	openMigrateDialog(w.x, w.api, w.onUI, w.relayout, o)
}

// ptListFrame is .pt-list: the points, scrolling past min(420px, 52vh).
type ptListFrame struct {
	ui.Node
	inner *ui.Box
}

func (f *ptListFrame) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := ui.MeasureOf(x, f.inner, ui.Size{W: avail.W, H: math.Inf(1)}).H
	max := 420.0
	if x != nil && x.UI != nil {
		if vh := x.UI.WindowSize().H; vh > 0 {
			max = math.Min(max, 0.52*vh)
		}
	}
	return ui.Size{W: avail.W, H: math.Min(h, max)}
}

func (f *ptListFrame) Layout(x *ui.Ctx, r ui.Rect) {
	f.Bounds = r
	f.Children[0].Layout(x, r)
}

func (f *ptListFrame) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &f.Node) }

func (f *ptListFrame) Event(*ui.Ctx, *ui.Event) bool { return false }

// ptRow is .pt-row: a radio, the point's time in bold, what it is and the
// space it keeps at the right; the whole row picks it.
type ptRow struct {
	ui.Node
	When, Desc, Size string
	On               bool
	OnPick           func()
}

func (r *ptRow) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	sz := x.FzSize(13, 10.5)
	return x.Theme.SansFont(sz, ui.WeightBold), x.Theme.SansFont(sz, ui.WeightNormal)
}

func (r *ptRow) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	_, f := r.fonts(x)
	return ui.Size{W: avail.W, H: math.Max(15, math.Ceil(ui.LineHeight(f))) + 12 + 2}
}

func (r *ptRow) Layout(_ *ui.Ctx, b ui.Rect) { r.Bounds = b }

func (r *ptRow) Paint(x *ui.Ctx, c ui.Canvas) {
	t, b := x.Theme, r.Bounds
	bold, f := r.fonts(x)
	fill, line := ui.Hex("#fbfcfe"), ui.Hex("#dbe3ed")
	if r.On {
		fill, line = ui.Hex("#f7faff"), ui.Hex("#2563eb")
	}
	c.FillRoundRect(b, 7, t.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(b, 7, 1, t.Themed(line, ui.TwinFill))
	cy := b.Y + b.H/2
	dot := ui.Rect{X: b.X + 11, Y: cy - 7.5, W: 15, H: 15}
	ui.PaintRadio(x, c, dot, r.On, false)
	ink := t.Themed(ui.Hex("#101828"), ui.TwinText)
	muted := t.Themed(ui.Hex("#52647c"), ui.TwinText)
	ty := cy - ui.LineHeight(f)/2
	xw := dot.Right() + 10
	c.Text(bold, ink, xw, ty, r.When)
	// strong{min-width:9.5em}
	xw += math.Max(math.Ceil(x.Measure(bold, r.When).W), 9.5*bold.Size) + 10
	sizeW := 0.0
	if r.Size != "" {
		sizeW = math.Ceil(x.Measure(f, r.Size).W)
		c.Text(f, muted, b.Right()-11-sizeW, ty, r.Size)
	}
	room := b.Right() - 11 - sizeW - 10 - xw
	c.Text(f, ink, xw, ty, ui.TextFits(c, f, r.Desc, room))
	if x.FocusVisible(r) {
		c.StrokeRoundRect(b.Inset(ui.Uniform(-2)), 9, 2, t.Accent.WithAlpha(0.5))
	}
}

func (r *ptRow) Event(_ *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if r.Bounds.Contains(e.Pos) && r.OnPick != nil {
			r.OnPick()
		}
		return true
	}
	return false
}

// KeyParts is the row.
func (r *ptRow) KeyParts() []ui.Rect {
	if r.OnPick == nil {
		return nil
	}
	return []ui.Rect{r.Bounds}
}
