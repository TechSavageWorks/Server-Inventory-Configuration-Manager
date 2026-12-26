package screens

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Where a plan VM starts (movebatch_place.go): the box a row shows when no
// Hyper-V host had room at cutover (placeBox) with Make room (live
// migrations or Dynamic Memory), Start on another node, Start with less
// memory or with Dynamic Memory, and Choose where it starts; each with the
// page's confirmation (plRebalanceAsk, dmOpen, plStartAsk, szStartAsk,
// plOpen).

// NodeRoom is mbNodeRoom.
type NodeRoom struct {
	Name         string `json:"name"`
	State        string `json:"state"`
	AvailableMB  int64  `json:"availableMB"`
	TotalMB      int64  `json:"totalMB"`
	CPUs         int    `json:"cpus"`
	RunningVMs   int    `json:"runningVMs"`
	RunningVCPUs int    `json:"runningVCPUs"`
	Error        string `json:"error"`
	Fits         bool   `json:"fits"`
	Why          string `json:"why"`
}

// Rebalance is mbRebalance.
type Rebalance struct {
	Node  string `json:"node"`
	Moves []struct {
		VM       string `json:"vm"`
		From     string `json:"from"`
		To       string `json:"to"`
		MemoryMB int64  `json:"memoryMB"`
	} `json:"moves"`
	Nodes []struct {
		Name     string `json:"name"`
		BeforeMB int64  `json:"beforeMB"`
		AfterMB  int64  `json:"afterMB"`
	} `json:"nodes"`
	Hash string `json:"hash"`
	Why  string `json:"why"`
}

// DynChange is mbDynChange.
type DynChange struct {
	VM         string `json:"vm"`
	ID         string `json:"id"`
	OS         string `json:"os"`
	MemoryMB   int64  `json:"memoryMB"`
	StartupMB  int64  `json:"startupMB"`
	MinMB      int64  `json:"minMB"`
	MaxMB      int64  `json:"maxMB"`
	GuestMinMB int64  `json:"guestMinMB"`
	Chosen     bool   `json:"chosen"`
}

// DynPlan is mbDynPlan.
type DynPlan struct {
	Node        string      `json:"node"`
	NeedMB      int64       `json:"needMB"`
	AvailableMB int64       `json:"availableMB"`
	Changes     []DynChange `json:"changes"`
	Left        []struct {
		VM  string `json:"vm"`
		Why string `json:"why"`
	} `json:"left"`
	Hash string `json:"hash"`
	Why  string `json:"why"`
}

// Placement is mbPlacement.
type Placement struct {
	NeedMB       int64      `json:"needMB"`
	NeedCPUs     int        `json:"needCPUs"`
	Planned      string     `json:"planned"`
	Chosen       string     `json:"chosen"`
	Pinned       bool       `json:"pinned"`
	CanMove      bool       `json:"canMove"`
	CanMoveWhy   string     `json:"canMoveWhy"`
	Storage      string     `json:"storage"`
	StorageFree  uint64     `json:"storageFree"`
	Others       []string   `json:"others"`
	Nodes        []NodeRoom `json:"nodes"`
	Why          string     `json:"why"`
	Detail       string     `json:"detail"`
	FitMB        int64      `json:"fitMB"`
	FitNode      string     `json:"fitNode"`
	FitWarn      string     `json:"fitWarn"`
	FitDynamic   bool       `json:"fitDynamic"`
	FitMinMB     int64      `json:"fitMinMB"`
	FitMaxMB     int64      `json:"fitMaxMB"`
	Rebalance    *Rebalance `json:"rebalance"`
	RebalanceWhy string     `json:"rebalanceWhy"`
	Dynamic      *DynPlan   `json:"dynamic"`
	DynamicWhy   string     `json:"dynamicWhy"`
}

// RebalanceRun is mbRebalanceRun.
type RebalanceRun struct {
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Step    string `json:"step"`
	Message string `json:"message"`
	Error   string `json:"error"`
}

// plGB is plGB: megabytes as the page's short size.
func plGB(mb int64) string { return BytesShort(float64(mb) * 1048576) }

// NodeText is plNodeText.
func NodeText(n NodeRoom) string {
	if n.Error != "" {
		return "Could not be read: " + n.Error
	}
	if n.State != "" && !strings.EqualFold(n.State, "up") {
		return "Not up (" + n.State + ")"
	}
	m := plGB(n.AvailableMB) + " memory free"
	if n.TotalMB > 0 {
		m += " of " + plGB(n.TotalMB)
	}
	bits := []string{m}
	if n.CPUs > 0 {
		bits = append(bits, strconv.Itoa(n.CPUs)+" logical processors")
	}
	r := strconv.Itoa(n.RunningVMs) + " VMs running"
	if n.RunningVCPUs > 0 {
		r += " (" + strconv.Itoa(n.RunningVCPUs) + " virtual processors)"
	}
	return strings.Join(append(bits, r), " · ")
}

// RunText is placeBox's line for a Make room run.
func RunText(run RebalanceRun) string {
	switch run.State {
	case "running":
		step := run.Step
		if step == "" {
			step = "starting"
		}
		w := " moved)"
		if run.Kind == "dynamic" {
			w = " switched)"
		}
		return fmt.Sprintf("Making room: %s (%d of %d%s", step, run.Done, run.Total, w)
	case "failed":
		return "Making room did not finish: " + run.Error
	}
	if run.Message != "" {
		return run.Message
	}
	return "Room was made."
}

func vmsWord(n int) string {
	if n == 1 {
		return "VM"
	}
	return "VMs"
}

// placeBox is placeBox for a Jobs row.
func (j *Jobs) placeBox(r JobRow) ui.Widget {
	p := *r.Placement
	name := r.Name
	t := "No Hyper-V host has room for " + name + " now"
	if p.Pinned {
		t = "The host you chose does not have room for " + name
	}
	title := ui.Text(t, 12.5, ui.WeightSemibold, ui.ToneText)
	title.Wrap = true
	title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
	box := ui.VBox(6, title)
	note := func(s string, tone ui.Tone) {
		l := ui.Text(s, 12, ui.WeightNormal, tone)
		l.Wrap = true
		box.Children = append(box.Children, l)
	}
	if p.Why != "" {
		note(p.Why, ui.ToneText)
	}
	if p.Detail != "" {
		detail := p.Detail
		box.Children = append(box.Children, ui.HBox(0, ui.NewLinkButton("Details", func() { openDetails(j.ctx, "Details: "+name, detail) })))
	}
	run := r.Rebalance
	busy := run != nil && run.State == "running"
	if run != nil {
		tone := ui.ToneMuted
		switch run.State {
		case "failed":
			tone = ui.ToneBad
		case "done":
			tone = ui.ToneGood
		}
		note(RunText(*run), tone)
	}
	rb, dp := p.Rebalance, p.Dynamic
	if rb == nil && p.RebalanceWhy != "" {
		box.Children = append(box.Children, errLineOf(p.RebalanceWhy, 12, ui.ToneMuted))
	}
	if dp == nil && p.DynamicWhy != "" && rb == nil {
		box.Children = append(box.Children, errLineOf(p.DynamicWhy, 12, ui.ToneMuted))
	}
	row := ui.HBox(8)
	row.Wrap, row.RowGap = true, 8
	row.Hidden = busy
	primaryUsed := false
	btn := func(text string, primary bool, tip string, fn func()) {
		var b *ui.Button
		if primary {
			b = ui.PrimaryButton(text, fn)
		} else {
			b = ui.SecondaryButton(text, "", fn)
		}
		b.Tooltip = tip
		row.Children = append(row.Children, b)
	}
	if dp != nil {
		nd := 0
		for _, c := range dp.Changes {
			if c.Chosen {
				nd++
			}
		}
		btn(fmt.Sprintf("Make room: switch %d %s to Dynamic Memory…", nd, vmsWord(nd)), rb == nil, dp.Why, func() { j.openDynMem(r, *dp) })
		primaryUsed = primaryUsed || rb == nil
	}
	if rb != nil {
		btn(fmt.Sprintf("Make room: move %d %s, then cut over", len(rb.Moves), vmsWord(len(rb.Moves))), true, rb.Why, func() { j.askRebalance(r, *rb) })
		primaryUsed = true
	}
	for i, n := range p.Others {
		n := n
		btn("Start on "+n+" instead", i == 0 && !primaryUsed, n+" has room for "+name+". Its guest is shut down now, its last changes are copied and the new VM starts on "+n+".", func() { j.askStartOn(r, n) })
	}
	where := p.FitNode
	if where == "" {
		where = "the node with the most room"
	}
	if p.FitMB > 0 {
		primary := len(p.Others) == 0 && rb == nil && dp == nil
		mb, node, warn := p.FitMB, p.FitNode, p.FitWarn
		btn("Start with less memory ("+plGB(p.FitMB)+" fits)", primary, name+" starts on "+where+" with "+plGB(p.FitMB)+" of memory instead of "+plGB(p.NeedMB)+". The VMware VM is not changed.", func() { j.askSmaller(r, mb, node, warn, nil) })
		if p.FitDynamic {
			dyn := &[2]int64{p.FitMinMB, p.FitMaxMB}
			btn("Turn on Dynamic Memory (starts with "+plGB(p.FitMB)+")", false, name+" starts on "+where+" with "+plGB(p.FitMB)+"; Hyper-V gives it up to "+plGB(p.FitMaxMB)+" when the host has room and takes it down to "+plGB(p.FitMinMB)+" when it is idle. The VMware VM is not changed.", func() { j.askSmaller(r, mb, node, warn, dyn) })
		}
	}
	btn("Choose where it starts…", false, "", func() { j.openWhere(r) })
	box.Children = append(box.Children, row)
	if p.FitMB > 0 && p.FitWarn != "" {
		note("With "+plGB(p.FitMB)+": "+p.FitWarn, ui.ToneMuted)
	}
	return &NoteBox{Node: ui.Node{Children: []ui.Widget{box}}, Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}}
}

func planNameOf(r JobRow) string {
	if r.PlanName != "" {
		return r.PlanName
	}
	return r.Plan
}

// askRebalance is plRebalanceAsk.
func (j *Jobs) askRebalance(r JobRow, rb Rebalance) {
	paras := []string{"These running VMs are live migrated, one after another, to make room on " + rb.Node + ". They keep running while they move; nothing is stopped or removed:"}
	for _, m := range rb.Moves {
		paras = append(paras, m.VM+" ("+plGB(m.MemoryMB)+") from "+m.From+" to "+m.To)
	}
	var free []string
	for _, n := range rb.Nodes {
		free = append(free, n.Name+" "+plGB(n.BeforeMB)+" now, "+plGB(n.AfterMB)+" after")
	}
	paras = append(paras, "Memory free after the moves: "+strings.Join(free, "; ")+".",
		"Then "+r.Name+"'s guest is shut down, its last changes are copied and verified, and the new VM starts on "+rb.Node+". The nodes are read again first; if anything changed, nothing moves and the new moves are shown.")
	n := len(rb.Moves)
	are := " running VMs are"
	if n == 1 {
		are = " running VM is"
	}
	j.planConfirm("Make room for "+r.Name, fmt.Sprintf("Move %d %s and cut over", n, vmsWord(n)), paras,
		fmt.Sprintf("I understand %d%s live migrated, then %s is shut down and cut over on %s", n, are, r.Name, rb.Node),
		map[string]any{"action": "rebalance", "id": r.Plan, "vmIds": []string{r.VM}, "rebalanceHash": rb.Hash, "confirm": planNameOf(r)})
}

// askStartOn is plStartAsk.
func (j *Jobs) askStartOn(r JobRow, node string) {
	name := r.Name
	j.planConfirm("Start "+name+" on "+node, "Start on "+node, []string{
		name + "'s copies are on storage every node of the cluster reaches, so " + node + " can start it. Its guest is shut down now, its last changes are copied and verified, and the Hyper-V VM is created on " + node + ".",
		"The copies stay where they are. Before anything changes, " + node + " is read again; if it no longer has room nothing is changed and this row says why."},
		"I understand "+name+" is shut down now and its new VM is created and started on "+node,
		map[string]any{"action": "startOn", "id": r.Plan, "vmIds": []string{r.VM}, "node": node, "confirm": planNameOf(r)})
}

// askSmaller is szStartAsk; dyn is the Dynamic Memory minimum and maximum.
func (j *Jobs) askSmaller(r JobRow, mb int64, node, warn string, dyn *[2]int64) {
	name, on := r.Name, ""
	if node != "" {
		on = " on " + node
	}
	var paras []string
	size := map[string]any{"memoryMB": mb}
	title, button := "Start "+name+" with "+plGB(mb), "Start with "+plGB(mb)
	understand := "I understand " + name + " is shut down now and its new VM starts with " + plGB(mb) + " of memory"
	if dyn != nil {
		paras = []string{name + " is created on Hyper-V with Dynamic Memory" + on + ": it starts with " + plGB(mb) + ", so it fits, Hyper-V gives it up to " + plGB(dyn[1]) + " when the host has room and takes it down to " + plGB(dyn[0]) + " when it is idle. Its guest is shut down now, its last changes are copied and verified, and the Hyper-V VM is created and started.",
			"The VMware VM keeps its own size. You can change the range later in Hyper-V Manager while the new VM is off."}
		size["dynamic"], size["minMB"], size["maxMB"] = true, dyn[0], dyn[1]
		title, button = "Start "+name+" with Dynamic Memory", "Start with Dynamic Memory"
		understand += ", growing up to " + plGB(dyn[1])
	} else {
		paras = []string{name + " is created on Hyper-V with " + plGB(mb) + " of memory" + on + ", so it fits. Its guest is shut down now, its last changes are copied and verified, and the Hyper-V VM is created and started.",
			"The VMware VM keeps its own size. You can give the new VM more memory later in Hyper-V Manager while it is off, or move it to a node with more room."}
	}
	if warn != "" {
		paras = append(paras, warn)
	}
	j.planConfirm(title, button, paras, understand,
		map[string]any{"action": "startSmaller", "id": r.Plan, "vmIds": []string{r.VM}, "node": node, "size": size, "confirm": planNameOf(r)})
}

// pickRow is .pt-row: a radio, a bold title with its text and a note at
// the right; the whole row picks.
type pickRow struct {
	ui.Node
	Title, Text, Note string
	NoteTone          ui.Tone
	On, Disabled      bool
	OnPick            func()
}

func (p *pickRow) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	return x.Theme.SansFont(x.FzSize(13, 10.5), ui.WeightBold), x.Theme.SansFont(x.FzSize(13, 10.5), ui.WeightNormal)
}
func (p *pickRow) lines(x *ui.Ctx, w float64) []string {
	_, f := p.fonts(x)
	return ui.WrapText(x, f, p.Text, w)
}
func (p *pickRow) textW(x *ui.Ctx, w float64) float64 {
	_, f := p.fonts(x)
	nw := 0.0
	if p.Note != "" {
		nw = x.Measure(f, p.Note).W + 10
	}
	return math.Max(40, w-20-25-nw)
}
func (p *pickRow) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	bf, _ := p.fonts(x)
	lh := math.Ceil(ui.LineHeight(bf))
	n := 1 + len(p.lines(x, p.textW(x, avail.W)))
	return ui.Size{W: avail.W, H: lh*float64(n) + 2 + 12 + 2}
}
func (p *pickRow) Layout(_ *ui.Ctx, r ui.Rect) { p.Bounds = r }
func (p *pickRow) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, p.Bounds
	fill, line := t.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), t.Themed(ui.Hex("#dbe3ed"), ui.TwinFill)
	if p.On {
		fill, line = t.Themed(ui.Hex("#f7faff"), ui.TwinFill), t.Accent
	}
	c.FillRoundRect(r, 7, fill)
	c.StrokeRoundRect(r, 7, 1, line)
	bf, f := p.fonts(x)
	lh := math.Ceil(ui.LineHeight(bf))
	cy := r.Y + r.H/2
	dot := ui.Rect{X: r.X + 11, Y: cy - 7.5, W: 15, H: 15}
	c.FillRoundRect(dot, 7.5, t.Themed(ui.Hex("#ffffff"), ui.TwinFill))
	c.StrokeRoundRect(dot, 7.5, 1, t.Themed(ui.Hex("#8a98ad"), ui.TwinFill))
	if p.On {
		c.StrokeRoundRect(dot, 7.5, 1, t.Accent)
		c.FillRoundRect(dot.Inset(ui.Uniform(4)), 3.5, t.Accent)
	}
	ink, muted := t.Themed(ui.Hex("#101828"), ui.TwinText), t.Themed(inspInk, ui.TwinText)
	tx := r.X + 11 + 15 + 10
	y := r.Y + 7
	c.Text(bf, ink, tx, y, p.Title)
	for _, l := range p.lines(x, p.textW(x, r.W)) {
		y += lh
		c.Text(f, muted, tx, y, l)
	}
	if p.Note != "" {
		nw := c.MeasureText(f, p.Note).W
		c.Text(f, p.NoteTone.Color(t), r.X+r.W-10-nw, cy-lh/2, p.Note)
	}
	if x.FocusVisible(p) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 9, 2, t.Accent.WithAlpha(0.5))
	}
}
func (p *pickRow) Event(x *ui.Ctx, e *ui.Event) bool {
	if p.Disabled {
		return false
	}
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if p.Bounds.Contains(e.Pos) && p.OnPick != nil {
			p.OnPick()
		}
		return true
	case ui.KeyDown:
		if (e.Key == ui.KeySpace || e.Key == ui.KeyEnter) && p.OnPick != nil {
			p.OnPick()
			return true
		}
	}
	return false
}

// WhereWindow is #plDialog: where a plan VM starts.
type WhereWindow struct {
	j        *Jobs
	r        JobRow
	data     *Placement
	chosen   string
	busy     bool
	dlg      *ui.Dialog
	intro    *ui.Label
	list     *ui.Box
	storage  *ui.Label
	check    *ui.Button
	save     *ui.Button
	why      *ui.Label
	readOnce bool
}

// openWhere is plOpen.
func (j *Jobs) openWhere(r JobRow) *WhereWindow {
	if j.ctx == nil {
		return nil
	}
	w := &WhereWindow{j: j, r: r, data: r.Placement}
	if r.Placement != nil {
		w.chosen = r.Placement.Chosen
		if !r.Placement.Pinned {
			w.chosen = ""
		}
	}
	w.intro = formHelp("")
	w.list = ui.VBox(4)
	w.storage = formHelp("")
	w.why = formHelp("")
	w.check = ui.SecondaryButton("Read the hosts again", "", w.read)
	w.save = ui.PrimaryButton("Use this choice", w.doSave)
	body := ui.VBox(8, w.intro, w.list, w.storage, ui.HBox(8, w.check, w.save), w.why)
	name := r.Name
	if name == "" {
		name = "the VM"
	}
	w.dlg = actDialog(j.ctx, "Where "+name+" starts", body)
	w.dlg.Width = 640
	w.dlg.Show(j.ctx)
	j.whereWin = w
	w.render()
	w.read()
	return w
}

func (w *WhereWindow) render() {
	p, name := w.data, w.r.Name
	if p == nil {
		w.intro.Text = "Reading what " + name + " needs…"
	} else {
		t := name + " needs " + plGB(p.NeedMB) + " of memory"
		if p.NeedCPUs > 0 {
			t += " and " + strconv.Itoa(p.NeedCPUs) + " processors"
		}
		t += ". "
		if p.CanMove {
			t += "Its copies are on storage every node reaches, so any node with room can start it."
		} else {
			t += p.CanMoveWhy
		}
		w.intro.Text = t
	}
	auto := "At cutover, the node with the most memory free."
	if p != nil && p.Planned != "" {
		auto = "At cutover, " + p.Planned + " if it has room, otherwise the node with the most memory free."
	}
	w.list.Children = nil
	add := func(id, title, text, note string, tone ui.Tone, tip string) {
		id2 := id
		row := &pickRow{Title: title, Text: text, Note: note, NoteTone: tone, On: id == w.chosen, Disabled: w.busy}
		row.Focusable, row.Cursor, row.Label, row.Tooltip = true, ui.CursorHand, title, tip
		row.OnPick = func() { w.chosen = id2; w.render(); w.j.relayout() }
		w.list.Children = append(w.list.Children, row)
	}
	add("", "Automatic", auto, "", ui.ToneMuted, "")
	if p != nil {
		for _, n := range p.Nodes {
			if !p.CanMove && n.Name != p.Planned {
				continue
			}
			t := n.Name
			if n.Name == p.Planned {
				t += " (the plan's node)"
			}
			note, tone := "No room", ui.ToneBad
			if n.Fits {
				note, tone = "Has room", ui.ToneGood
			}
			add(n.Name, t, NodeText(n), note, tone, n.Why)
		}
	}
	w.storage.Text = ""
	if p != nil && p.Storage != "" {
		w.storage.Text = "Copies on " + p.Storage
		if p.StorageFree > 0 {
			w.storage.Text += ", " + BytesShort(float64(p.StorageFree)) + " free"
		}
		w.storage.Text += "."
	}
	w.storage.Hidden = w.storage.Text == ""
	w.save.Disabled = w.busy || p == nil
	w.check.Disabled = w.busy
}

// read is plRead.
func (w *WhereWindow) read() {
	w.busy = true
	w.why.Text = "Reading what each Hyper-V host has free…"
	w.render()
	api, r := w.j.api, w.r
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var out struct {
			Placement *Placement `json:"placement"`
		}
		err := api.Post(ctx, "/api/plans", map[string]any{"action": "placement", "id": r.Plan, "vmIds": []string{r.VM}}, &out)
		w.j.onUI(func() {
			w.busy = false
			if err != nil {
				w.render()
				w.why.Text = "The hosts could not be read: " + err.Error()
				w.j.relayout()
				return
			}
			w.data = out.Placement
			w.render()
			w.why.Text = ""
			if w.data != nil {
				w.why.Text = w.data.Why
			}
			w.readOnce = true
			w.j.relayout()
		})
	}()
}

// doSave is plSave.
func (w *WhereWindow) doSave() {
	w.busy = true
	w.render()
	api, r, node := w.j.api, w.r, w.chosen
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		err := api.Post(ctx, "/api/plans", map[string]any{"action": "setNode", "id": r.Plan, "vmIds": []string{r.VM}, "node": node}, nil)
		w.j.onUI(func() {
			w.busy = false
			if err != nil {
				w.render()
				w.why.Text = err.Error()
				w.j.relayout()
				return
			}
			w.dlg.Close()
		})
		w.j.load()
	}()
}

// DynPick is one VM switched to Dynamic Memory (dmRead's picks).
type DynPick struct {
	ID                      string
	VM                      string
	StartupMB, MinMB, MaxMB int64
	MemoryMB, LowMB         int64
}

// DynRead is dmRead: the ticked rows with their typed values, what they
// free and the first mistake.
func DynRead(changes []DynChange, picked map[string]bool, start, min map[string]string) (picks []DynPick, gain int64, frees map[string]string, err string) {
	frees = map[string]string{}
	for _, c := range changes {
		st, e1 := strconv.ParseFloat(strings.TrimSpace(start[c.ID]), 64)
		mn, e2 := strconv.ParseFloat(strings.TrimSpace(min[c.ID]), 64)
		smb := int64(math.Round(st*1024/2) * 2)
		mmb := int64(math.Round(mn*1024/2) * 2)
		ok := e1 == nil && e2 == nil
		if ok && smb < c.MemoryMB {
			frees[c.ID] = plGB(c.MemoryMB - smb)
		}
		if !picked[c.ID] {
			continue
		}
		set := func(s string) {
			if err == "" {
				err = s
			}
		}
		switch {
		case !ok:
			set(c.VM + ": type the memory in GB.")
			continue
		case mmb < 512:
			set(c.VM + ": the minimum must be at least 0.5 GB.")
			continue
		case smb < mmb:
			set(c.VM + ": it cannot start with less than its minimum.")
			continue
		case smb >= c.MemoryMB:
			set(c.VM + ": it must start with less than the " + plGB(c.MemoryMB) + " it has now, or switching frees nothing.")
			continue
		}
		gain += c.MemoryMB - smb
		low := int64(0)
		if c.GuestMinMB > 0 && smb < c.GuestMinMB {
			low = c.GuestMinMB
		}
		picks = append(picks, DynPick{ID: c.ID, VM: c.VM, StartupMB: smb, MinMB: mmb, MaxMB: c.MaxMB, MemoryMB: c.MemoryMB, LowMB: low})
	}
	return
}

func dmGB(mb int64) string {
	return strconv.FormatFloat(math.Round(float64(mb)/1024*10)/10, 'f', -1, 64)
}

// DynWindow is #dmDialog.
type DynWindow struct {
	j      *Jobs
	r      JobRow
	dp     DynPlan
	picked map[string]bool
	start  map[string]string
	min    map[string]string
	dlg    *ui.Dialog
	rows   *ui.Box
	total  *ui.Label
	apply  *ui.Button
	frees  map[string]*ui.Label
	fields map[string][2]*ui.TextField
	checks map[string]*ui.Checkbox
}

// openDynMem is dmOpen.
func (j *Jobs) openDynMem(r JobRow, dp DynPlan) *DynWindow {
	if j.ctx == nil {
		return nil
	}
	w := &DynWindow{j: j, r: r, dp: dp}
	intro := formHelp(r.Name + " needs about " + plGB(dp.NeedMB) + " free on " + dp.Node + " to start; " + dp.Node + " has " + plGB(dp.AvailableMB) + ". Hyper-V gives a VM with fixed memory all of it while it runs, so switching other Windows VMs of " + dp.Node + " to Dynamic Memory lets them start smaller and frees the rest. Ticked VMs are the suggestion; change any value.")
	w.rows = ui.VBox(0)
	w.total = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.total.Wrap = true
	help := formHelp("Hyper-V turns on Dynamic Memory only while a VM is off. Each ticked VM is shut down from inside Windows, switched and started again, one at a time, which takes a few minutes each; people using it are disconnected meanwhile. A VM whose Windows does not answer is left running and unchanged. Each can grow back to its maximum when it needs the memory and the host has it free.")
	kids := []ui.Widget{intro, w.rows, w.total, help}
	if len(dp.Left) > 0 {
		var lines []string
		for _, l := range dp.Left {
			lines = append(lines, l.VM+": "+l.Why)
		}
		left := strings.Join(lines, "\n")
		kids = append(kids, ui.HBox(0, ui.NewLinkButton(fmt.Sprintf("Left on fixed memory (%d)", len(dp.Left)), func() { openDetails(j.ctx, "Left on fixed memory", left) })))
	}
	suggest := ui.SecondaryButton("Use the suggestion", "", func() { w.fill(); w.check(); j.relayout() })
	w.apply = ui.PrimaryButton("Switch and cut over…", w.doApply)
	kids = append(kids, ui.HBox(8, suggest, w.apply))
	w.dlg = actDialog(j.ctx, "Make room for "+r.Name+" with Dynamic Memory", ui.VBox(10, kids...))
	w.dlg.Width = 880
	w.fill()
	w.check()
	w.dlg.Show(j.ctx)
	j.dynWin = w
	return w
}

var dmCols = []float64{56, 0, 150, 90, 110, 100, 80, 70}

func dmRow(cells ...ui.Widget) *ui.Box {
	row := ui.HBox(8)
	row.Align = ui.AlignCenter
	for i, c := range cells {
		if dmCols[i] == 0 {
			row.Children = append(row.Children, grow(c))
			continue
		}
		c.Base().FixedW = dmCols[i]
		row.Children = append(row.Children, c)
	}
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 5, Right: 4, Bottom: 5, Left: 4}, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(false, false, true, false)}
	}
	return row
}

// fill is dmFill(true): the suggestion.
func (w *DynWindow) fill() {
	w.picked, w.start, w.min = map[string]bool{}, map[string]string{}, map[string]string{}
	w.frees, w.fields, w.checks = map[string]*ui.Label{}, map[string][2]*ui.TextField{}, map[string]*ui.Checkbox{}
	th := func(s string) ui.Widget { return ui.Text(s, 12, ui.WeightBold, ui.ToneMuted) }
	w.rows.Children = []ui.Widget{dmRow(th("Switch"), th("VM"), th("Windows"), th("Memory now"), th("Starts with (GB)"), th("Minimum (GB)"), th("Maximum"), th("Frees"))}
	cell := func(s string) ui.Widget { l := ui.Text(s, 12.5, ui.WeightNormal, ui.ToneText); l.Wrap = true; return l }
	for _, c := range w.dp.Changes {
		c := c
		w.picked[c.ID] = c.Chosen
		w.start[c.ID], w.min[c.ID] = dmGB(c.StartupMB), dmGB(c.MinMB)
		cb := ui.NewCheckbox("", c.Chosen, func(on bool) { w.picked[c.ID] = on; w.check(); w.j.relayout() })
		cb.Tooltip = "Switch " + c.VM
		st := ui.NewTextField("", func(v string) { w.start[c.ID] = v; w.check(); w.j.relayout() })
		st.SetValue(w.start[c.ID])
		st.Height, st.Label = 30, c.VM+" starts with (GB)"
		mn := ui.NewTextField("", func(v string) { w.min[c.ID] = v; w.check(); w.j.relayout() })
		mn.SetValue(w.min[c.ID])
		mn.Height, mn.Label = 30, c.VM+" minimum (GB)"
		fr := ui.Text("", 12.5, ui.WeightNormal, ui.ToneText)
		w.frees[c.ID], w.fields[c.ID], w.checks[c.ID] = fr, [2]*ui.TextField{st, mn}, cb
		w.rows.Children = append(w.rows.Children, dmRow(cb, cell(c.VM), cell(c.OS), cell(plGB(c.MemoryMB)), st, mn, cell(plGB(c.MaxMB)), fr))
	}
}

// check is dmCheck.
func (w *DynWindow) check() ([]DynPick, string) {
	picks, gain, frees, err := DynRead(w.dp.Changes, w.picked, w.start, w.min)
	for id, l := range w.frees {
		l.Text = frees[id]
	}
	short := w.dp.NeedMB - w.dp.AvailableMB - gain
	t := ""
	switch {
	case err != "":
		t = err
	case len(picks) == 0:
		t = "Tick at least one VM."
	case short > 0:
		t = "These free " + plGB(gain) + " on " + w.dp.Node + "; " + plGB(short) + " more is needed. Tick more VMs or lower their startup memory."
	default:
		t = "These free " + plGB(gain) + " on " + w.dp.Node + ", which then has about " + plGB(w.dp.AvailableMB+gain) + " free; " + w.r.Name + " needs " + plGB(w.dp.NeedMB) + "."
	}
	if err == "" {
		for _, p := range picks {
			if p.LowMB > 0 {
				t += " " + p.VM + " starts below the " + plGB(p.LowMB) + " its Windows needs to run well."
			}
		}
	}
	w.total.Text = t
	bad := err != "" || short > 0 || len(picks) == 0
	w.total.Tone = ui.ToneGood
	if bad {
		w.total.Tone = ui.ToneBad
	}
	w.apply.Disabled = bad
	return picks, err
}

// doApply is dmApply.
func (w *DynWindow) doApply() {
	picks, _ := w.check()
	if w.apply.Disabled {
		return
	}
	dp, n := w.dp, len(picks)
	s, them, are := "s", "them", "are"
	if n == 1 {
		s, them, are = "", "it", "is"
	}
	paras := []string{"Each of these running VM" + s + " on " + dp.Node + " is shut down from inside Windows, switched to Dynamic Memory and started again, one at a time. People using " + them + " are disconnected for a few minutes:"}
	var dyn []map[string]any
	for _, p := range picks {
		paras = append(paras, p.VM+": now "+plGB(p.MemoryMB)+" fixed; starts with "+plGB(p.StartupMB)+", minimum "+plGB(p.MinMB)+", maximum "+plGB(p.MaxMB))
		dyn = append(dyn, map[string]any{"id": p.ID, "startupMB": p.StartupMB, "minMB": p.MinMB})
	}
	paras = append(paras, "Then "+w.r.Name+"'s guest is shut down, its last changes are copied and verified, and the new VM starts on "+dp.Node+". The nodes are read again first; if anything changed, nothing is switched and the new list is shown. A VM whose Windows does not answer is left running and unchanged, and the rest are not switched.")
	w.dlg.Close()
	w.j.planConfirm("Make room for "+w.r.Name, fmt.Sprintf("Switch %d VM%s and cut over", n, s), paras,
		fmt.Sprintf("I understand %d VM%s %s shut down, switched to Dynamic Memory and started again, then %s is shut down and cut over on %s", n, s, are, w.r.Name, dp.Node),
		map[string]any{"action": "dynamicMemory", "id": w.r.Plan, "vmIds": []string{w.r.VM}, "dynamicHash": dp.Hash, "dynamic": dyn, "confirm": planNameOf(w.r)})
}

// placeFix is the first fix placeBox offers (dpFixButton's
// data-place-dynamicmem, -rebalance, -start, -smaller, in that order).
func (j *Jobs) placeFix(r JobRow) (string, func()) {
	p := r.Placement
	if dp := p.Dynamic; dp != nil {
		nd := 0
		for _, c := range dp.Changes {
			if c.Chosen {
				nd++
			}
		}
		return fmt.Sprintf("Make room: switch %d %s to Dynamic Memory…", nd, vmsWord(nd)), func() { j.openDynMem(r, *dp) }
	}
	if rb := p.Rebalance; rb != nil {
		return fmt.Sprintf("Make room: move %d %s, then cut over", len(rb.Moves), vmsWord(len(rb.Moves))), func() { j.askRebalance(r, *rb) }
	}
	if len(p.Others) > 0 {
		n := p.Others[0]
		return "Start on " + n + " instead", func() { j.askStartOn(r, n) }
	}
	if p.FitMB > 0 {
		return "Start with less memory (" + plGB(p.FitMB) + " fits)", func() { j.askSmaller(r, p.FitMB, p.FitNode, p.FitWarn, nil) }
	}
	return "", nil
}
