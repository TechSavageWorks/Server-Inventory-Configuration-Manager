package screens

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// RollbackView is the Roll back tool (#tabRollback, renderRollback, rule
// 62): every cutover this computer made, one line each, with the selected
// one's details pinned below; the cut-over live target moves (rule 259);
// and the steps for every other way of moving.
type RollbackView struct {
	ui.Node
	api      API
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	Places   *Places
	// Jobs gives the Log window, the consoles and the vCenter sign-in.
	Jobs *Jobs
	// OpenJobs shows a plan VM in Jobs (vaOpenServers); OpenLive opens the
	// live target move's Roll back (lmOpen).
	OpenJobs func(key string)
	OpenLive func(agent, job string)
	// SourceConsole is the original VM's console and InventoryID finds the
	// VM in the inventory read in Discovery (VmPlatforms.InventoryID).
	SourceConsole func(name string) (t ConsoleTarget, why string, ok bool)
	InventoryID   func(id, name, moved string) string
	// Know reads the inventory when nothing has read it yet.
	Know func()

	ctx   *ui.Ctx
	stop  chan struct{}
	after *AfterCutover
	live  []rbLiveRow
	err   string
	note  string
	// reads are the roll backs whose new VM is read again (rbReads).
	reads  map[string]bool
	win    *RBWindow // the last opened
	sortBy string
	guides []rbGuide
	guide  string
	byID   map[string]RBRecord
	keys   []string
	fixAt  map[string]ui.Rect
	paneID string

	card     *ui.ToolCard
	errLine  *ui.Label
	noteLine *ui.Label
	sortSel  *ui.Select
	list     *ui.List
	empty    *ui.Label
	pane     *ui.DetailsPane
	body     *ui.Box
	tasks    *ui.TaskList
	liveBox  *ui.Box
	method   *ui.Select
	guideBox *ui.Box
}

// rbGuide is rbGuide: the roll back of one way of moving.
type rbGuide struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Automatic string   `json:"automatic"`
	Covers    string   `json:"covers"`
	Steps     []string `json:"steps"`
	Warnings  []string `json:"warnings"`
}

// rbLiveRow is one cut-over live target move with no cutover record.
type rbLiveRow struct {
	Agent, Job, Name, Computer, Done string
}

var rbStateText = map[string]string{"ready": "Can be rolled back", "running": "Rolling back", "done": "Rolled back", "partial": "Partly rolled back", "failed": "Roll back failed"}
var rbMethodText = map[string]string{"move": "Moved to this Hyper-V host", "hvremote": "Moved to a remote Hyper-V host", "platform": "Moved to another platform", "copies": "Replicated (agent)"}

const rbAbout = "Bring the original server back when the migrated one does not work. The new VM is shut down and disconnected first, and only once it is confirmed off does the original start again, with its own disks, addresses and network."
const rbWhy = "A cutover only shuts the original down cleanly and, when ticked, sets its network adapters to not connect so it cannot clash with the new VM. Unless you untick it, it is renamed MIGRATED - DO NOT POWER ON with a note saying where it moved. Nothing else about it changes: it is not deleted or edited inside, and its disks stay where they were. The IP settings, VMware Tools removal and other fix-ups happen only in the new VM. Roll back gives it its own name back, puts the adapters back exactly as they were and starts it. Nothing is deleted: the new VM stays for review."
const rbEmptyText = "No cutover has been made from this computer yet. Each cutover made with Move VMs, a migration plan, New migration, a move to HyperCore, Nutanix AHV or Proxmox VE, or a production VM started from copies appears here with its Roll back button. For any other way of moving, pick it below for its steps."

// NewRollback builds the screen; Start reads it.
func NewRollback(api API) *RollbackView {
	v := &RollbackView{api: api, Now: time.Now, sortBy: "new", byID: map[string]RBRecord{}, fixAt: map[string]ui.Rect{}}
	v.errLine = discError()
	v.noteLine = formHelp("")
	v.noteLine.Wrap, v.noteLine.Hidden = true, true
	v.sortSel = pageSelect([]ui.Option{{Value: "new", Text: "Newest cutover first"}, {Value: "old", Text: "Oldest cutover first"}, {Value: "name", Text: "Name"}, {Value: "state", Text: "State, problems first"}}, "new")
	v.sortSel.Label = "Sort by"
	v.sortSel.OnChange = func(s string) { v.sortBy = s; v.saveSort(); v.render() }
	sortRow := ui.HBox(4, inked(ui.Text("Sort by", 13, ui.WeightNormal, ui.ToneText), "#334156"), v.sortSel)
	sortRow.Align = ui.AlignCenter
	head := ui.HBox(8, bodyText("Cutovers you can roll back", 14, ui.WeightBold, "#1b2942"), ui.Spacer(), sortRow)
	head.Align = ui.AlignCenter
	v.list = ui.NewList(v.columns(), func() []string { return v.keys })
	v.list.FitCols = true
	v.list.Whole = true
	remember(v.list, "rbList", func() *Places { return v.Places })
	v.list.RowH, v.list.Dense = 29, true
	v.list.Tall, v.list.TallBy = func(k string) bool { return v.byID[k].State == "running" }, workRowMore
	v.list.Empty = "Loading…"
	v.list.OnSelect = func(id string) { v.pick(id, true) }
	v.empty = discHelp("Loading…")
	v.liveBox = ui.VBox(6)
	v.liveBox.Hidden = true
	v.method = pageSelect([]ui.Option{{Value: "", Text: "Loading…", Disabled: true}}, "")
	v.method.Label = "How was it moved?"
	v.method.OnChange = func(s string) { v.guide = s; v.renderGuide() }
	v.guideBox = ui.VBox(6)
	v.guideBox.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill),
			Padding: ui.Insets{Top: 10 * x.Sp(), Right: 12 * x.Sp(), Bottom: 10 * x.Sp(), Left: 12 * x.Sp()}}
	}
	pick := ui.HBox(7, ui.Text("How was it moved?", 14, ui.WeightNormal, ui.ToneText), v.method, ui.Spacer())
	pick.Align = ui.AlignCenter
	guide := ui.VBox(8, partHead("Every way of moving"),
		pick, v.guideBox)
	v.body = ui.VBox(10)
	v.tasks = &ui.TaskList{}
	v.pane = ui.NewDetailsPane(v.body, v.tasks)
	pagePane(v.pane, "rb", func() *Places { return v.Places }, v.relayout)
	rowMenus{ctx: func() *ui.Ctx { return v.ctx }, list: v.list, pane: v.pane, def: regexp.MustCompile(`^Roll back`), fix: func(k string) (string, func()) {
		text, _, run := v.rbAction(v.byID[k])
		return text, run
	}, consoles: func() *Consoles {
		if v.Jobs == nil {
			return nil
		}
		return v.Jobs.Consoles()
	}}.attach()
	v.list.Hidden, v.pane.Hidden = true, true
	why := hbFold("Why the original still works", 12.5, false, "#1f5fbf", func() { v.openFold("Why the original still works", discHelp(rbWhy)) })
	v.card = ui.NewToolCard("Roll back", v.openAbout, scrollBody(7, v.list, why, v.errLine, v.noteLine, head, v.list, v.empty, v.liveBox, guide), ui.NewDockBar(v.pane)).AsDock(10)
	v.Children = []ui.Widget{v.card}
	v.Grow = 1
	return v
}

func (v *RollbackView) onUI(fn func()) {
	if v.Post != nil {
		v.Post(fn)
	} else {
		fn()
	}
}

func (v *RollbackView) relayout() {
	if v.Relayout != nil {
		v.Relayout()
	} else if v.ctx != nil && v.ctx.UI != nil {
		v.ctx.UI.Layout()
	}
}

func (v *RollbackView) openAbout() {
	v.openFold("About Roll back", aboutBox("rollback", discHelp(rbAbout)))
}

func (v *RollbackView) openFold(title string, body ui.Widget) {
	if v.ctx == nil {
		return
	}
	closeB := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer(title, body, closeB)
	closeB.OnClick = d.Open(v.ctx)
}

// Start reads the state every 2 s while the tool shows (the page reads
// /api/state every second); the guides are read once.
func (v *RollbackView) Start() {
	if v.stop != nil {
		return
	}
	v.loadSort()
	v.stop = make(chan struct{})
	stop := v.stop
	if v.Know != nil {
		v.Know()
	}
	if v.guides == nil {
		go v.loadGuides()
	}
	if v.Jobs != nil && v.Jobs.state == nil {
		go v.Jobs.load()
	}
	go func() {
		for {
			v.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (v *RollbackView) Stop() {
	if v.stop != nil {
		close(v.stop)
		v.stop = nil
	}
}

// Reload reads now (after a roll back starts).
func (v *RollbackView) Reload() { go v.load() }

func (v *RollbackView) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out struct {
		VMware struct {
			AfterCutover
		} `json:"vmware"`
		UI struct {
			ConfirmStyle string `json:"confirmStyle"`
		} `json:"ui"`
	}
	err := v.api.Get(ctx, "/api/state", &out)
	var rp struct {
		Agents []RpAgentRow `json:"agents"`
	}
	rpErr := v.api.Get(ctx, "/api/repl/state", &rp)
	v.onUI(func() {
		if err != nil {
			v.err = "The rollback records could not be read: " + err.Error()
		} else {
			a := out.VMware.AfterCutover
			a.ConfirmStyle = out.UI.ConfirmStyle
			v.after = &a
			v.win.news(&a)
			v.err = ""
			if a.Rollback.Error != "" {
				v.err = "The rollback records could not be read: " + a.Rollback.Error
			}
		}
		if rpErr == nil {
			v.live = v.liveRows(rp.Agents)
		}
		v.render()
	})
}

func (v *RollbackView) loadGuides() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out struct {
		Guides []rbGuide `json:"guides"`
	}
	err := v.api.Get(ctx, "/api/rollback/guides", &out)
	v.onUI(func() {
		if err != nil {
			v.guideBox.Children = []ui.Widget{discHelp("The steps could not be loaded: " + err.Error())}
			v.relayout()
			return
		}
		v.guides = out.Guides
		var opts []ui.Option
		for _, g := range v.guides {
			opts = append(opts, ui.Option{Value: g.ID, Text: g.Title})
		}
		v.method.Options = opts
		if v.guide == "" && len(v.guides) > 0 {
			v.guide = v.guides[0].ID
		}
		v.method.Value = v.guide
		v.renderGuide()
		v.relayout()
	})
}

// liveRows is rbLiveRender: cut-over live target jobs with no record.
func (v *RollbackView) liveRows(agents []RpAgentRow) []rbLiveRow {
	var rows []rbLiveRow
	for _, a := range agents {
		for _, j := range a.Live.Jobs {
			if j.Status.State != "cut-over" || v.after.rbFor(j.Spec.Name) != nil {
				continue
			}
			name := a.Name
			if name == "" {
				name = a.Address
			}
			rows = append(rows, rbLiveRow{Agent: a.ID, Job: j.Spec.ID, Name: j.Spec.Name, Computer: name, Done: j.Status.CutoverDone})
		}
	}
	return rows
}

func (v *RollbackView) records() []RBRecord {
	if v.after == nil {
		return nil
	}
	return v.after.Rollback.Records
}

func rbTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 2000 {
		return time.Time{}
	}
	return t
}

// RBSorted is renderRollback's order for Sort by.
func RBSorted(list []RBRecord, by string) []RBRecord {
	out := append([]RBRecord(nil), list...)
	rank := map[string]int{"failed": 0, "partial": 1, "ready": 2, "running": 3, "done": 4}
	rk := func(s string) int {
		if n, ok := rank[s]; ok {
			return n
		}
		return 9
	}
	when := func(r RBRecord) int64 { return rbTime(r.CutoverAt).UnixNano() }
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch by {
		case "old":
			return when(a) < when(b)
		case "name":
			return naturalLess(strings.ToLower(a.Name), strings.ToLower(b.Name))
		case "state":
			if rk(a.State) != rk(b.State) {
				return rk(a.State) < rk(b.State)
			}
		}
		return when(a) > when(b)
	})
	return out
}

// naturalLess compares with numbers by value (localeCompare numeric).
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da > 0 && db > 0 {
			na, nb := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

func (v *RollbackView) when(s string) string {
	if rbTime(s).IsZero() {
		return ""
	}
	return FmtWhen(s, v.Now(), false)
}

// rbStepInk are the colors of a step as it ended (.rb-steps li).
var rbStepInk = map[string]string{"ok": "#1d6b43", "failed": "#8c2626", "manual": "#7a5a12", "skipped": "#7a5a12"}

// rbHint is rbRowHint.
func (v *RollbackView) rbHint(r RBRecord) (string, ui.Tone) {
	switch r.State {
	case "running":
		for _, s := range r.Steps {
			if s.State == "running" {
				return s.Title, ui.ToneWarn
			}
		}
		return "Rolling back now", ui.ToneWarn
	case "failed", "partial":
		m := r.Message
		if m == "" {
			m = "The roll back did not finish. See the details below."
		}
		return acFirst(m), ui.ToneBad
	case "done":
		if rbOldBad(r.Message) != "" {
			return "The" + strings.TrimPrefix(rbOldNow(r.Message), "the"), ui.ToneBad
		}
		return "Rolled back " + v.when(r.Finished), ui.ToneGood
	}
	return "", ui.ToneMuted
}

func rbChipTone(state string) ui.ChipTone {
	switch state {
	case "done":
		return ui.ChipGood
	case "running", "partial":
		return ui.ChipWarning
	case "failed":
		return ui.ChipDanger
	}
	return ui.ChipNeutral
}

func rbStateOf(s string) string {
	if t := rbStateText[s]; t != "" {
		return t
	}
	return s
}

func (r RBRecord) how() string {
	t := rbMethodText[r.Method]
	if t == "" {
		t = r.Method
	}
	if r.Plan != "" {
		t += " (" + r.Plan + ")"
	}
	return t
}

// rbAction is rbActionButton: Stop after this step, Roll back… or none.
func (v *RollbackView) rbAction(r RBRecord) (string, bool, func()) {
	switch r.State {
	case "running":
		return "Stop after this step", false, v.stopRun
	case "done":
		return "", false, nil
	}
	id := r.ID
	return rbLabel(&r), true, func() { v.open(id) }
}

// rbRoles is rbRoles: the roles of the plan or inventory VM of the record's
// source, and a domain controller the record itself names.
func rbRoles(r RBRecord) vmRoles {
	name := r.Name
	if r.Source.Name != "" {
		name = r.Source.Name
	}
	out := vmRoles{why: roleNames.of(name).why, hits: append([]vmRoleHit(nil), roleNames.of(name).hits...)}
	if r.DC {
		out.hits = append(out.hits, vmRoleHit{"dc", ""})
		if out.why == "" {
			out.why = "Found when it was cut over."
		}
	}
	return out.once()
}

func (v *RollbackView) columns() []*ui.ListColumn {
	rec := func(k string) RBRecord { return v.byID[k] }
	name := &ui.ListColumn{Key: "name", Title: "Server", Width: 100, Weight: ui.WeightBold, NoSort: true, Text: func(k string) string { return rec(k).Name }}
	withRoles(name, func(k string) vmRoles { return rbRoles(rec(k)) })
	state := &ui.ListColumn{Key: "state", Title: "State", Width: 260, NoSort: true, Text: func(k string) string { return rbStateOf(rec(k).State) }}
	state.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		r := rec(k)
		px := cell.X
		chips := []*ui.Chip{ui.NewChip(rbStateOf(r.State), rbChipTone(r.State))}
		if r.DC {
			chips = append(chips, ui.NewChip("Domain controller", ui.ChipDanger))
		}
		for _, ch := range chips {
			w := paintChipAt(x, c, ch, px, cell)
			if w == 0 {
				break
			}
			px += w + 6
		}
		text, _, run := v.rbAction(r)
		bw := 0.0
		if run != nil {
			bw = rowButtonW(x, text, false) + 8
		}
		if r.State == "running" {
			done := 0
			for _, s := range r.Steps {
				if s.State == "ok" || s.State == "skipped" {
					done++
				}
			}
			pct := 0
			if len(r.Steps) > 0 {
				pct = int(math.Round(float64(done) * 100 / float64(len(r.Steps))))
			}
			paintWorkCell(x, c, ui.Rect{X: px, Y: cell.Y, W: math.Max(0, cell.Right()-px-bw), H: cell.H}, "Rolling back", "", pct)
		} else if hint, tone := v.rbHint(r); hint != "" {
			f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
			ink := x.Theme.Ink2
			switch tone {
			case ui.ToneBad:
				ink = x.Theme.Themed(ui.Hex("#b42318"), ui.TwinText)
			case ui.ToneGood:
				ink = x.Theme.Themed(ui.Hex("#1d6b43"), ui.TwinText)
			case ui.ToneWarn:
				ink = x.Theme.Themed(ui.Hex("#8a5a00"), ui.TwinText)
			}
			hint = ui.TextFits(c, f, hint, math.Max(0, cell.Right()-px-bw))
			ui.TextCentered(c, f, ink, px, cell, hint)
			px += c.MeasureText(f, hint).W + 6
		}
		if run != nil {
			// The button follows the words; a progress cell keeps it at its end.
			at := math.Min(px, cell.Right()-bw+8)
			if r.State == "running" {
				at = cell.Right() - bw + 8
			}
			v.fixAt[k] = paintRowButton(x, c, text, false, at, cell)
		} else {
			delete(v.fixAt, k)
		}
	}
	state.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		b, ok := v.fixAt[k]
		if !ok || !b.Contains(p) {
			return false
		}
		if _, _, run := v.rbAction(v.byID[k]); run != nil {
			run()
			return true
		}
		return false
	}
	state.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		r := rec(k)
		if at, ok := v.fixAt[k]; ok && at.Contains(p) {
			if r.State == "running" {
				return ""
			}
			return "Turn the new VM off and start the original " + r.Source.Name + " again"
		}
		hint, _ := v.rbHint(r)
		return hint
	}
	how := &ui.ListColumn{Key: "how", Title: "How it moved", Width: 250, NoSort: true, Text: func(k string) string { return rec(k).how() }}
	cut := &ui.ListColumn{Key: "cut", Title: "Cut over", NoSort: true, Text: func(k string) string { return v.when(rec(k).CutoverAt) }}
	return []*ui.ListColumn{name, state, how, cut}
}

// render is renderRollback.
func (v *RollbackView) render() {
	discSay(v.errLine, v.err)
	discSay(v.noteLine, v.note)
	recs := RBSorted(v.records(), v.sortBy)
	v.byID = map[string]RBRecord{}
	v.keys = v.keys[:0]
	for _, r := range recs {
		v.byID[r.ID] = r
		v.keys = append(v.keys, r.ID)
	}
	loaded := v.after != nil
	if loaded {
		v.empty.Text = rbEmptyText
	}
	v.empty.Hidden = len(recs) > 0
	v.list.Hidden = len(recs) == 0
	v.pane.Hidden = len(recs) == 0
	v.renderLive()
	// The pane keeps the picked cutover; otherwise the first that needs
	// attention, or the first (rbPaneRender).
	want := v.paneID
	if want == "" && v.Places != nil {
		want = v.Places.Pick("rb")
	}
	if _, ok := v.byID[want]; !ok {
		want = ""
		for _, r := range recs {
			if r.State == "running" || r.State == "failed" || r.State == "partial" {
				want = r.ID
				break
			}
		}
		if want == "" && len(recs) > 0 {
			want = recs[0].ID
		}
	}
	v.pick(want, false)
	v.relayout()
}

func (v *RollbackView) renderLive() {
	v.liveBox.Hidden = len(v.live) == 0
	if len(v.live) == 0 {
		v.liveBox.Children = nil
		return
	}
	kids := []ui.Widget{ui.Text("Moves into a running computer", 12.5, ui.WeightSemibold, ui.ToneText)}
	for _, l := range v.live {
		l := l
		text := l.Name + " on " + l.Computer
		if l.Done != "" {
			text += ", cut over " + v.when(l.Done)
		}
		b := ui.SecondaryButton("Roll back…", "", func() {
			if v.OpenLive != nil {
				v.OpenLive(l.Agent, l.Job)
			}
		})
		b.Kind = ui.BtnDanger
		row := ui.HBox(10, grow(formHelp(text)), b)
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	v.liveBox.Children = kids
}

// renderGuide is renderRollbackGuide.
func (v *RollbackView) renderGuide() {
	var g *rbGuide
	for i := range v.guides {
		if v.guides[i].ID == v.guide {
			g = &v.guides[i]
		}
	}
	if g == nil {
		v.guideBox.Children = nil
		v.relayout()
		return
	}
	tag, tone := map[string]string{"yes": "Built in: one click", "partly": "Partly built in", "no": "By hand: follow these steps"}[g.Automatic], ui.ChipWarning
	if g.Automatic == "yes" {
		tone = ui.ChipGood
	}
	head := ui.HBox(8, ui.NewChip(tag, tone), grow(discHelp(g.Covers)))
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head, rbSteps(g.Steps)}
	for _, w := range g.Warnings {
		kids = append(kids, warnAlert(w))
	}
	v.guideBox.Children = kids
	v.relayout()
}

// rbSteps is .rb-steps: a numbered list.
func rbSteps(steps []string) ui.Widget {
	var kids []*ui.Label
	for _, s := range steps {
		l := ui.Text(s, 12.5, ui.WeightNormal, ui.ToneText)
		l.FzMin = 10.5
		kids = append(kids, l)
	}
	return numbered(2, kids...)
}

// Open shows a cutover's record (vaOpenRollback): picked now when read,
// else when the records are read.
func (v *RollbackView) Open(id string) {
	v.paneID = id
	if v.Places != nil {
		v.Places.SetPick("rb", id)
	}
	if _, ok := v.byID[id]; ok {
		v.pick(id, true)
		v.relayout()
	}
}

// pick is rbPaneRender for id; byHand remembers it (place.pick.rb).
func (v *RollbackView) pick(id string, byHand bool) {
	v.paneID = id
	v.list.Selected = id
	if byHand && id != "" && v.Places != nil {
		v.Places.SetPick("rb", id)
	}
	r, ok := v.byID[id]
	if !ok {
		v.pane.SetHead("Nothing selected", "")
		paneTasks(v.tasks, nil, nil)
		v.body.Children = []ui.Widget{dpEmpty("Pick a cutover in the list to see its details here.")}
		v.relayout()
		return
	}
	chips := []ui.Widget{ui.NewChip(rbStateOf(r.State), rbChipTone(r.State))}
	chips = append(chips, headRoles(rbRoles(r))...)
	v.pane.SetHead(r.Name, "", chips...)
	var tools []*ui.Button
	// Roll back is what this screen is for, so it leads the tasks
	// (data-dp-default) instead of standing with the dangerous ones.
	if text, _, run := v.rbAction(r); run != nil {
		if rbUnsure(&r) {
			text = againText
		}
		tools = append(tools, ui.SecondaryButton(text, "", run))
		if rbUnsure(&r) {
			tools = append(tools, rbCheckButton(rbReadsBoth, v.reads[r.ID], func() { v.checkNew(r.ID) }))
		}
	}
	if r.LogPath != "" {
		rid := r.ID
		tools = append(tools, ui.SecondaryButton("Open the log", "", func() { v.openKind("rollbacklog:" + rid) }))
	}
	paneTasks(v.tasks, tools, v.vmActions(r))

	var main []ui.Widget
	if r.DC {
		main = append(main, detailText("This is a domain controller. Roll back asks you to confirm separately, because starting the old copy can cause USN rollback."))
	}
	if r.State != "done" && r.Window != "" {
		main = append(main, discHelp(r.Window))
	}
	if _, _, run := v.rbAction(r); rbUnsure(&r) && run != nil {
		main = append(main, rbUnsureBox(r, v.reads[r.ID], run, func() { v.checkNew(r.ID) }))
	} else if r.Message != "" {
		main = append(main, detailText(flat(r.Message)))
		if r.State == "done" && rbOldBad(r.Message) != "" {
			main = append(main, stateRow(rbCheckButton(rbReadsOld, v.reads[r.ID], func() { v.checkNew(r.ID) })))
		}
	}
	if len(r.Steps) > 0 && r.State != "ready" {
		var kids []*ui.Label
		for _, s := range r.Steps {
			t := s.Title
			if s.Message != "" {
				t = strings.TrimSuffix(t, ".") + ": " + flat(s.Message)
			}
			l := ui.Text(t, 12.5, ui.WeightNormal, ui.ToneText)
			if ink := rbStepInk[s.State]; ink != "" {
				l.ColorFn = mvColor(ink)
			}
			l.FzMin = 10.5
			kids = append(kids, l)
		}
		main = append(main, numbered(4, kids...))
	}
	if len(r.Manual) > 0 {
		main = append(main, ui.Text("Do this by hand:", 12.5, ui.WeightSemibold, ui.ToneText), rbSteps(r.Manual))
	}
	if len(main) == 0 {
		main = append(main, discHelp("Nothing to do. Roll back is there if the new VM does not work."))
	}
	nw := r.New.Name
	if nw == "" {
		nw = r.Name
	}
	switch {
	case r.New.Kind == "platform":
		h := r.New.PlatformHost
		if h == "" {
			h = r.New.Platform
		}
		nw += " on " + h
	case r.New.Host != "":
		nw += " on " + r.New.Host
	default:
		nw += " on this Hyper-V host"
	}
	orig := r.Source.Name
	if r.Source.Server != "" {
		orig += " on " + r.Source.Server
	}
	how := rbMethodText[r.Method]
	if how == "" {
		how = r.Method
	}
	if r.Plan != "" {
		how += " by the plan " + r.Plan
	}
	rolled := ""
	if r.State == "done" {
		rolled = v.when(r.Finished)
	}
	facts := discFacts([][2]string{{"Original", orig}, {"New", nw}, {"How it moved", how}, {"Cut over", v.when(r.CutoverAt)}, {"Rolled back", rolled}})
	split := dpSplit(ui.VBox(8, main...), facts)
	v.body.Children = []ui.Widget{split}
	v.relayout()
}

// vmActions is vaFor for the Roll back view: the new VM's console, the
// VM's Log and Open in Jobs for a plan VM.
func (v *RollbackView) vmActions(r RBRecord) []*ui.Button {
	var out []*ui.Button
	// The plan's VM id comes first, as the old VM has another name now.
	planVM := ""
	if v.Jobs != nil {
		if key := v.Jobs.planKeyOf(r.Plan, r.Name); key != "" {
			planVM = key[strings.LastIndex(key, "|")+1:]
		}
	}
	inv := ""
	if v.InventoryID != nil {
		inv = v.InventoryID(planVM, r.Name, r.Source.ID)
	}
	if v.SourceConsole != nil && inv != "" {
		if t, why, ok := v.SourceConsole(inv); ok && v.Jobs != nil {
			b := ui.SecondaryButton("Source console", "console", func() {
				if v.ctx != nil {
					v.Jobs.Consoles().Open(v.ctx, t)
				}
			})
			b.Data, b.Disabled, b.Tooltip = t, why != "", why
			out = append(out, b)
		}
	}
	if r.New.ID != "" && r.New.Kind != "platform" && v.Jobs != nil {
		t := ConsoleTarget{Platform: "hyperv", ID: r.New.ID, Name: r.New.Name, Host: r.New.Host}
		if t.Name == "" {
			t.Name = r.Name
		}
		b := ui.SecondaryButton("New VM console", "console", func() {
			if v.ctx != nil {
				v.Jobs.Consoles().Open(v.ctx, t)
			}
		})
		b.Data = t
		out = append(out, b)
	}
	if r.Name != "" && v.Jobs != nil {
		name := r.Name
		out = append(out, ui.SecondaryButton("Log", "", func() {
			v.Jobs.useCtx(v.ctx)
			v.Jobs.openVMLog(name)
		}))
	}
	if key := v.Jobs.planKeyOf(r.Plan, r.Name); key != "" && v.OpenJobs != nil {
		b := ui.SecondaryButton("Open in Jobs", "", func() { v.OpenJobs(key) })
		b.Tooltip = "Shows " + r.Name + " with every other job and server"
		out = append(out, b)
	}
	if j := v.Jobs; inv != "" && j != nil && j.ReadServer != nil && j.CanReadServer != nil && j.CanReadServer(inv) {
		b := ui.SecondaryButton("Read this server", "", func() { j.ReadServer(inv) })
		b.Tooltip = "Reads the inventory of " + r.Name + " through PowerShell remoting, as This server does, in Other servers"
		out = append(out, b)
	}
	if inv != "" && v.Jobs != nil && v.Jobs.OpenInDiscovery != nil {
		name := r.Name
		b := ui.SecondaryButton("Open in Discovery", "", func() { v.Jobs.OpenInDiscovery(inv, "") })
		b.Tooltip = "Shows " + name + " in the server read in Discovery"
		out = append(out, b)
	}
	return out
}

// say shows a refusal as the window's notice, as the page does.
func (v *RollbackView) say(text string) {
	if v.ctx != nil && v.ctx.UI != nil && v.ctx.UI.Notice != nil {
		v.ctx.UI.Notice(text, true)
		return
	}
	v.note = text
}

// checkNew reads the new VM of an unfinished roll back on its host again.
func (v *RollbackView) checkNew(id string) {
	if v.reads[id] {
		return
	}
	if v.reads == nil {
		v.reads = map[string]bool{}
	}
	v.reads[id] = true
	v.render()
	go func() {
		err := rbCheckNew(v.api, id)
		v.onUI(func() {
			delete(v.reads, id)
			if err != nil {
				v.say(err.Error())
			}
			v.render()
		})
		v.load()
	}()
}

func (v *RollbackView) openKind(kind string) {
	api := v.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := api.Post(ctx, "/api/open", map[string]any{"kind": kind}, nil)
		if err != nil {
			v.onUI(func() { v.say(err.Error()); v.render() })
		}
	}()
}

func (v *RollbackView) stopRun() {
	api := v.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := api.Post(ctx, "/api/rollback/stop", map[string]any{}, nil)
		if err != nil {
			v.onUI(func() { v.say(err.Error()); v.render() })
		}
	}()
}

// open is rbOpenDialog for record id.
func (v *RollbackView) open(id string) *RBWindow {
	r, ok := v.byID[id]
	if !ok || v.ctx == nil {
		return nil
	}
	style := ""
	if v.after != nil {
		style = v.after.ConfirmStyle
	}
	h := rbHost{ctx: v.ctx, api: v.api, after: func() *AfterCutover { return v.after }, confirmStyle: style,
		onUI: v.onUI, relayout: v.relayout, reload: v.load,
		done: func(note string) {
			v.note = note
			v.render()
			time.AfterFunc(newsFor, func() {
				v.onUI(func() {
					if v.note == note {
						v.note = ""
						v.render()
					}
				})
			})
		}}
	v.win = openRBWindow(h, r)
	return v.win
}

// saveSort and loadSort keep Sort by (tsSet('own:rb')).
func (v *RollbackView) saveSort() {
	if v.Places == nil {
		return
	}
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(v.Places.Raw("sort"), &m)
	raw, _ := json.Marshal([]any{v.sortBy, 1})
	m["own:rb"] = raw
	v.Places.SetRaw("sort", m)
}

func (v *RollbackView) loadSort() {
	if v.Places == nil {
		return
	}
	m := map[string][]any{}
	_ = json.Unmarshal(v.Places.Raw("sort"), &m)
	if s, ok := m["own:rb"]; ok && len(s) > 0 {
		if by, ok := s[0].(string); ok {
			for _, o := range v.sortSel.Options {
				if o.Value == by {
					v.sortBy, v.sortSel.Value = by, by
				}
			}
		}
	}
}

func (v *RollbackView) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (v *RollbackView) Layout(x *ui.Ctx, r ui.Rect) {
	v.ctx = x
	v.Bounds = r
	// The page's tool card: 8 px from the bars, 7 px on the other sides.
	v.card.Layout(x, r.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (v *RollbackView) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &v.Node) }

func (v *RollbackView) Event(*ui.Ctx, *ui.Event) bool { return false }
