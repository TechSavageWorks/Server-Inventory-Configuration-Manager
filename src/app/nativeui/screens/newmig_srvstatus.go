package screens

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Status of the servers New migration started (renderNwSrvStatus): the
// plan or servers, counts by state, each server's state, copy and cutover,
// and the console's own actions on the selected servers. Test failover,
// End test and the cutovers open their options in a right-side drawer
// with the tick box (rule 55).

// SrvTiles are nwSrvTiles.
var SrvTiles = [][3]string{{"total", "Servers", ""}, {"seeding", "First copy", "active"}, {"insync", "In sync", "good"}, {"syncing", "Syncing", "active"},
	{"behind", "Behind", "warning"}, {"paused", "Paused", ""}, {"testing", "Testing", "warning"}, {"cuttingover", "Cutting over", "active"},
	{"cutover", "Cut over", "good"}, {"failed", "Failed", "danger"}, {"unreachable", "Not answering", "danger"}}

var srvActions = []ui.Option{{Value: "sync", Text: "Sync now"}, {Value: "test", Text: "Test failover"}, {Value: "endtest", Text: "End test"}, {Value: "cutover", Text: "Cut over now"},
	{Value: "cutoverat", Text: "Cut over at a time"}, {Value: "cancelcutover", Text: "Cancel scheduled cutover"}, {Value: "pause", Text: "Pause"}, {Value: "resume", Text: "Resume"}}

var srvActText = map[string]string{
	"test":      "Each server gets a test VM named SERVER-TEST. Production is not changed.",
	"endtest":   "Each test VM and its test disks are removed.",
	"cutover":   "Each server stops its listed services, sends a last verified round and, if set to, shuts down.",
	"cutoverat": "At the chosen time each server stops its listed services, sends a last verified round and, if set to, shuts down.",
}

// The page gives a copying server the class "active", which has no color of
// its own there: a plain chip.
var srvStateChip = map[string]ui.ChipTone{"rolledback": ui.ChipWarning, "insync": ui.ChipGood, "cutover": ui.ChipGood, "failed": ui.ChipDanger, "unreachable": ui.ChipDanger,
	"behind": ui.ChipWarning, "testing": ui.ChipWarning}

// JobsBulk is /api/servers' bulk: the last action on many servers.
type JobsBulk struct {
	Action  string           `json:"action"`
	Running bool             `json:"running"`
	Total   int              `json:"total"`
	Results []JobsBulkResult `json:"results"`
}

// JobsBulkResult is what the action did on one server.
type JobsBulkResult struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Text string `json:"text"`
	// Scheduled says that a cutover only got its time.
	Scheduled bool `json:"scheduled"`
}

func srvActLabel(a string) string {
	for _, o := range srvActions {
		if o.Value == a {
			return o.Text
		}
	}
	return a
}

// srvNeedsWindow is nwSrvNeedsWindow.
func srvNeedsWindow(a string) bool {
	return a == "test" || a == "endtest" || a == "cutover" || a == "cutoverat"
}

// srvStatusRows is nwSrvStatusRows: the jobs this flow started (and any
// agent still without one), or the created plan's members.
func (m *NewMigration) srvStatusRows() []JobRow {
	s := m.srv()
	mine := map[string]bool{}
	for _, id := range s.agents {
		mine[id] = true
	}
	all := m.srvRows()
	hasJob := map[string]bool{}
	for _, r := range all {
		if r.Kind == "job" && r.Agent != "" {
			hasJob[r.Agent] = true
		}
	}
	var out []JobRow
	for _, r := range all {
		if r.Kind == "agent" {
			aid := r.Agent
			if aid == "" && strings.HasPrefix(r.Key, "agent:") {
				aid = r.Key[6:]
			}
			if aid != "" && hasJob[aid] {
				continue
			}
		}
		if (r.Kind == "job" || r.Kind == "agent") && (mine[r.Agent] || (s.PlanID != "" && r.Group == s.PlanID)) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return strings.ToLower(out[a].Name) < strings.ToLower(out[b].Name) })
	return out
}

func (m *NewMigration) srvStatusSig() string {
	b, _ := json.Marshal(m.srvStatusRows())
	var bulk []byte
	if m.as != nil {
		bulk, _ = json.Marshal(m.as.Bulk)
	}
	return string(b) + "|" + string(bulk) + "|" + m.statusFilter
}

// srvActionRows is nwSrvActionRows.
func (m *NewMigration) srvActionRows(action string) []JobRow {
	a := action
	if a == "cutoverat" {
		a = "cutover"
	}
	s := m.srv()
	var out []JobRow
	for _, r := range m.srvStatusRows() {
		if s.chosen[r.Key] && contains(r.Actions, a) {
			out = append(out, r)
		}
	}
	return out
}

// srvRunWhy is nwSrvRunWhy; pre leaves out the window's own choices.
func (m *NewMigration) srvRunWhy(pre bool) string {
	s := m.srv()
	action := s.Action
	rows := m.srvActionRows(action)
	var picked []JobRow
	for _, r := range m.srvStatusRows() {
		if s.chosen[r.Key] {
			picked = append(picked, r)
		}
	}
	if len(picked) == 0 {
		return "Select the servers to act on."
	}
	if len(rows) == 0 {
		why := picked[0].Reason
		if why == "" {
			why = picked[0].StateText
		}
		return "None of the selected servers can take this now. " + picked[0].Name + ": " + why
	}
	if !pre && action == "cutoverat" {
		at, ok := parseLocal(s.CutAt, m.Now().Location())
		if !ok {
			return "Choose the cutover time."
		}
		if at.Before(m.Now().Add(time.Minute)) {
			return "Choose a cutover time in the future."
		}
	}
	if !pre && srvNeedsWindow(action) && m.needBox() && (s.w.statusTick == nil || !s.w.statusTick.Checked) {
		return `Tick "I understand" to confirm.`
	}
	if m.as != nil && m.as.Bulk != nil && m.as.Bulk.Running {
		return "Another action on many servers is running; wait for it to finish."
	}
	return ""
}

// srvSyncRun is nwSrvSyncRun: the Run button, its line and the open window.
func (m *NewMigration) srvSyncRun() {
	s := m.srv()
	w := s.w
	if w.runBtn == nil {
		return
	}
	pre := m.srvRunWhy(true)
	w.runBtn.Disabled = s.runBusy || pre != ""
	w.runBtn.Tooltip = pre
	w.runBtn.Text = "Run"
	if srvNeedsWindow(s.Action) {
		w.runBtn.Text = "Run…"
	}
	if !s.statusStickyOne {
		w.runMsg.Text, w.runMsg.Tone = pre, ui.ToneMuted
	}
	if w.statusDrawerClose != nil {
		if !srvNeedsWindow(s.Action) || pre != "" || s.Action != w.statusAction {
			w.statusDrawerClose()
		} else if w.statusRun != nil {
			why := m.srvRunWhy(false)
			w.statusRun.Disabled = s.runBusy || why != ""
			w.statusWhy.Text = why
		}
	}
	m.relayout()
}

// renderSrvStatus is renderNwSrvStatus with renderNwSrvStatusBody.
func (m *NewMigration) renderSrvStatus() {
	s := m.srv()
	if m.errText != "" {
		l := formHelp(m.errText)
		l.Tone = ui.ToneBad
		m.add(l)
	}
	if m.statusSticky != "" {
		m.add(m.alert(m.statusSticky))
	}
	l := m.srvLocal()
	title := s.PlanLabel
	if title != "" {
		title += " · "
	}
	title += "Replicating " + plural(len(s.agents), "server")
	to := "to this Hyper-V host"
	if m.target != "" && m.target != "here" {
		to = "to " + m.srvTargetName()
	} else if l.Running {
		to += ", copies in " + l.Folder
	}
	bar := ui.HBox(8.4, ui.Text(title, 15, ui.WeightBold, ui.ToneText), formHelp(to), ui.Spacer())
	bar.Align, bar.Wrap, bar.RowGap = ui.AlignCenter, true, 6
	if m.OpenJobs != nil {
		oj := ui.SecondaryButton("Open in Jobs", "", func() {
			switch {
			case s.PlanID != "":
				m.OpenJobs(s.PlanID, s.PlanLabel, "")
			case len(s.agents) == 1:
				m.OpenJobs("", "", "agent:"+s.agents[0])
			default:
				m.OpenJobs("", "", "")
			}
		})
		oj.Tooltip = "Monitor this plan and its servers in Jobs"
		bar.Children = append(bar.Children, oj)
	}
	tool := func(t, id string) ui.Widget {
		return ui.NewLinkButton(t, func() {
			if m.OpenTool != nil {
				m.OpenTool(id)
			}
		})
	}
	bar.Children = append(bar.Children, tool("Start VMs from copies", "failover"), tool("Job settings in Replicate servers", "replicate"))
	head := ui.VBox(0, bar)
	m.add(head)
	if m.as == nil {
		m.add(formHelp("Loading…"))
		m.add(m.srvStatusActions())
		return
	}
	rows := m.srvStatusRows()
	if b := m.as.Bulk; b != nil && b.Action != "" && (b.Running || len(b.Results) > 0) {
		name := b.Action
		for _, a := range bulkActs {
			if a.act == b.Action {
				name = a.text
			}
		}
		bad := 0
		for _, r := range b.Results {
			if !r.OK {
				bad++
			}
		}
		var t string
		if b.Running {
			t = name + ": " + strconv.Itoa(len(b.Results)) + " of " + strconv.Itoa(b.Total) + " done…"
		} else {
			t = name + ": " + strconv.Itoa(b.Total-bad) + " of " + strconv.Itoa(b.Total) + " done"
			if bad > 0 {
				t += ", " + strconv.Itoa(bad) + " not"
			}
			t += "."
		}
		kids := []ui.Widget{bodyText(t, 12, ui.WeightNormal, "#74551f")}
		var list []ui.Widget
		for _, r := range b.Results {
			if !r.OK {
				dot := bodyText("•", 12, ui.WeightNormal, "#74551f")
				dot.FixedW = 14
				row := ui.HBox(0, dot, grow(bodyText(r.Name+": "+r.Text, 12, ui.WeightNormal, "#74551f")))
				row.Align = ui.AlignStart
				list = append(list, row)
			}
		}
		if len(list) > 0 {
			ul := ui.VBox(0, list...)
			ul.Style.Padding = ui.Insets{Top: 8, Bottom: 8, Left: 26}
			kids = append(kids, ul)
		}
		nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		nb.Children = []ui.Widget{ui.VBox(0, kids...)}
		head.Children = append(head.Children, mvTopPx(8.4, nb))
	}
	counts := map[string]int{"total": len(rows)}
	for _, r := range rows {
		counts[r.State]++
	}
	var tiles [][3]string
	for _, t := range SrvTiles {
		if counts[t[0]] > 0 || t[0] == "total" || t[0] == "insync" || t[0] == "cutover" {
			tiles = append(tiles, t)
		}
	}
	st := &StatTiles{Tiles: tiles, Counts: counts, hover: -1, Tips: map[string]string{"total": "Show every server"}, Pressed: m.statusFilter, OnPick: func(k string) {
		if k == m.statusFilter || k == "total" {
			m.statusFilter = ""
		} else {
			m.statusFilter = k
		}
		m.rerender()
	}}
	for _, t := range tiles[1:] {
		st.Tips[t[0]] = "Show " + strings.ToLower(t[1]) + " servers"
	}
	head.Children = append(head.Children, mvTopPx(5.6, st))
	next := ""
	switch {
	case counts["seeding"] > 0:
		next = "The first copies are running. Each server can be tested and cut over once it shows In sync."
	case counts["insync"] > 0 || counts["behind"] > 0:
		next = "Servers In sync can be tested and cut over. After a cutover, start the new VM in Start VMs from copies."
	case len(rows) > 0 && counts["cutover"] == len(rows):
		next = "Every server is cut over. Start each new VM in Start VMs from copies, then Prepare and fix up."
	}
	if next != "" {
		head.Children = append(head.Children, mvTopPx(2.8, formHelp(next)))
	}
	if len(rows) == 0 {
		m.add(formHelp("The jobs appear here within a few seconds of Start."))
		m.add(m.srvStatusActions())
		return
	}
	var shown []JobRow
	past := &AfterCutover{}
	past.Rollback.Records = m.st.VMware.Rollback.Records
	for _, r := range rows {
		r.mayBeDown = r.State == "cutover" && past.backOpen(r.Name)
		if m.statusFilter == "" || r.State == m.statusFilter {
			shown = append(shown, r)
		}
	}
	sel := ui.HBox(8.4, ui.NewLinkButton("Select all shown", func() {
		for _, r := range shown {
			s.chosen[r.Key] = true
		}
		m.rerender()
	}), ui.NewLinkButton("Clear", func() { s.chosen = map[string]bool{}; m.rerender() }), ui.Spacer())
	var cells [][]any
	for _, r := range shown {
		r := r
		cb := ui.NewCheckbox("", s.chosen[r.Key], func(on bool) {
			if on {
				s.chosen[r.Key] = true
			} else {
				delete(s.chosen, r.Key)
			}
			m.srvSyncRun()
		})
		cb.Label = "Select " + r.Name
		n := ui.VBox(1, paneInk(r.Name, 12, ui.WeightBold, "#23334b"))
		if r.Detail != "" {
			n.Children = append(n.Children, formHelp(r.Detail))
		}
		stText := chipText(r)
		if stText == "" {
			stText = r.State
		}
		var cp ui.Widget
		switch {
		case r.Percent >= 0:
			t := strconv.Itoa(r.Percent) + "%"
			if r.SecondsLeft > 0 {
				t += " · " + mpDuration(float64(r.SecondsLeft)) + " left"
			}
			cp = cellText(t, ui.ToneText)
		case r.LagSeconds >= 0:
			cp = cellText("Newest copy "+mpDuration(float64(r.LagSeconds))+" old", ui.ToneText)
		default:
			cp = cellText("No whole copy yet", ui.ToneMuted)
		}
		var cu ui.Widget
		switch {
		case r.State == "cutover":
			cu = cellText("Cut over", ui.ToneText)
		case when(r.CutoverAt):
			cu = ui.HBox(0, ui.NewChip("At "+FmtWhen(r.CutoverAt, m.Now(), true), ui.ChipWarning), ui.Spacer())
		case contains(r.Actions, "cutover"):
			cu = cellText("Ready when you are", ui.ToneMuted)
		default:
			cu = cellText("After its first copy", ui.ToneMuted)
		}
		cells = append(cells, []any{cb, n, newChipNote(ui.NewChip(stText, rowTone(r, srvStateChip)), r.Reason), cp, cu})
	}
	// table-layout:fixed, and the page's headings give no width of their
	// own: five equal columns.
	table := vmTable([]string{"", "Server", "State", "Copy", "Cutover"}, cells)
	table.Fixed, table.MaxH, table.Cols.Class = make([]float64, 5), 360, "vm-table nw-status-table"
	head.Children = append(head.Children, mvTopPx(8, sel))
	if len(shown) > 0 {
		head.Children = append(head.Children, mvTopPx(8, table))
	}
	if len(shown) == 0 {
		r := ui.HBox(6, formHelp("No servers in this view."), ui.NewLinkButton("Show all", func() { m.statusFilter = ""; m.rerender() }), ui.Spacer())
		r.Align = ui.AlignCenter
		head.Children = append(head.Children, mvTopPx(8, r))
	}
	m.add(m.srvStatusActions())
}

// srvStatusActions is .nw-status-actions: Start another like this, the
// action, Run and its line.
func (m *NewMigration) srvStatusActions() ui.Widget {
	s := m.srv()
	w := s.w
	w.actSel = pageSelect(srvActions, s.Action)
	w.actSel.Label = "Action"
	w.actSel.OnChange = func(v string) { s.Action = v; m.srvSyncRun() }
	w.runBtn = ui.PrimaryButton("Run", m.srvRun)
	w.runMsg = formHelp("")
	if s.statusStickyOne {
		w.runMsg.Text = s.statusMsg
		if s.statusBad {
			w.runMsg.Tone = ui.ToneBad
		}
	}
	another := ui.SecondaryButton("Start another like this", "", m.srvStartAnother)
	another.Tooltip = "Start a new migration with the same target, way and options; you choose what to move"
	w.actSel.FixedW = 170
	row := ui.HBox(7, another, w.actSel, w.runBtn, grow(w.runMsg))
	row.Align = ui.AlignCenter
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 5.6}}
	}
	m.srvSyncRunLater()
	return row
}

// srvSyncRunLater syncs the button once the row is in place.
func (m *NewMigration) srvSyncRunLater() {
	s := m.srv()
	pre := m.srvRunWhy(true)
	s.w.runBtn.Disabled = s.runBusy || pre != ""
	s.w.runBtn.Tooltip = pre
	if srvNeedsWindow(s.Action) {
		s.w.runBtn.Text = "Run…"
	}
	if !s.statusStickyOne {
		s.w.runMsg.Text = pre
	}
}

// srvStartAnother is nwStartAnother for the servers: back to What with
// the same target, way and options.
func (m *NewMigration) srvStartAnother() {
	s := m.srv()
	m.step, m.reached = 0, 0
	s.Picks, s.confirmed, s.chosen = map[string]bool{}, false, map[string]bool{}
	s.serviceMap, s.noStops = map[string]string{}, map[string]bool{}
	s.PlanID, s.PlanLabel, s.PlanName = "", "", ""
	s.w.planName.SetValue("")
	m.statusKind, m.errText, m.statusSticky, m.statusFilter = "", "", "", ""
	m.draftSent = ""
	m.rerender()
	m.scroll.Offset = 0
}

// srvRun is nwSrvRun: at once, or through its window.
func (m *NewMigration) srvRun() {
	s := m.srv()
	if m.srvRunWhy(true) != "" {
		m.srvSyncRun()
		return
	}
	if s.Action == "test" && m.OpenFailover != nil {
		testElsewhere(m.api, m.srvActionRows("test"), m.post, func(target string) {
			if target != "" {
				m.OpenFailover(target)
				return
			}
			m.srvOpenAct()
		})
		return
	}
	if srvNeedsWindow(s.Action) {
		m.srvOpenAct()
		return
	}
	rows := m.srvActionRows(s.Action)
	m.srvRunNow(map[string]any{"action": s.Action, "keys": keysOf(rows), "confirm": strconv.Itoa(len(rows))}, rows)
}

// srvOpenAct is #nwActForm in srv mode as a right-side drawer.
func (m *NewMigration) srvOpenAct() {
	s := m.srv()
	w := s.w
	if m.ctx == nil {
		return
	}
	action := s.Action
	rows := m.srvActionRows(action)
	label := srvActLabel(action)
	kids := []ui.Widget{actWho(srvNames(rows, 0)), formHelp(srvActText[action])}
	if action == "cutoverat" {
		if w.cutAt.Value != s.CutAt {
			w.cutAt.SetValue(s.CutAt)
		}
		kids = append(kids, pageField("At (this computer's time)", w.cutAt))
	}
	w.statusTick = typedAs(ui.NewConfirmTick("I understand this applies to "+plural(len(rows), "server"), func(bool) { m.srvSyncRun() }), strconv.Itoa(len(rows)), "Type the number of servers to confirm")
	w.statusTick.Hidden = !m.needBox()
	w.statusWhy = actWhy()
	w.statusDrawerErr = formHelp("")
	w.statusDrawerErr.Tone = ui.ToneBad
	w.statusRun = ui.PrimaryButton(label, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(label+": "+plural(len(rows), "server"), ui.VBox(8, kids...), w.statusRun, cancel).Center(520).KeepConfirm(w.statusTick, w.statusWhy, w.statusDrawerErr)
	w.statusAction = action
	var closeFn func()
	cancel.OnClick = func() { closeFn() }
	w.statusRun.OnClick = func() {
		if m.srvRunWhy(false) != "" {
			m.srvSyncRun()
			return
		}
		rows := m.srvActionRows(action)
		body := map[string]any{"action": action, "keys": keysOf(rows), "confirm": strconv.Itoa(len(rows))}
		if action == "cutoverat" {
			at, _ := parseLocal(s.CutAt, m.Now().Location())
			body["action"], body["at"] = "cutover", at.UTC().Format(time.RFC3339)
		}
		run := func() { m.srvRunNow(body, rows) }
		if ask := srvAskText[action]; ask != "" {
			cfmAsk(m.ctx, label+": "+plural(len(rows), "server"), []string{ask, cfmNames(rowNames(rows))}, label, run)
			return
		}
		run()
	}
	inner := d.Open(m.ctx)
	closeFn = func() {
		if w.statusDrawerClose != nil {
			w.statusDrawerClose = nil
			w.statusRun = nil
			inner()
		}
	}
	w.statusDrawerClose = closeFn
	m.srvSyncRun()
	if m.needBox() {
		m.ctx.Focus(w.statusTick) // the page's dialogs open on their tick box
	}
}

// srvAskText is what the page's dialog says before each of these.
var srvAskText = map[string]string{
	"test":      "Each server gets a test VM named SERVER-TEST. Production is not changed.",
	"endtest":   "Each test VM and its test disks are removed.",
	"cutover":   "Each server stops its listed services, sends a last verified round and, if set to, shuts down.",
	"cutoverat": "At the chosen time each server stops its listed services, sends a last verified round and, if set to, shuts down.",
}

// srvRunNow is nwSrvRunNow.
func (m *NewMigration) srvRunNow(body map[string]any, rows []JobRow) {
	s := m.srv()
	s.runBusy = true
	m.srvSyncRun()
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/servers", body, nil)
		m.post(func() {
			s.runBusy = false
			s.statusStickyOne, s.statusBad = true, err != nil
			if err != nil {
				s.statusMsg = err.Error()
				if s.w.statusDrawerErr != nil {
					s.w.statusDrawerErr.Text = s.statusMsg
				}
			} else {
				s.statusMsg = "Started on " + plural(len(rows), "server") + ". Each row shows its result."
				if s.w.statusDrawerClose != nil {
					s.w.statusDrawerClose()
				}
			}
			if s.w.runMsg != nil {
				s.w.runMsg.Text = s.statusMsg
				s.w.runMsg.Tone = ui.ToneMuted
				if err != nil {
					s.w.runMsg.Tone = ui.ToneBad
				}
			}
			time.AfterFunc(6*time.Second, func() { m.post(func() { s.statusStickyOne = false; m.srvSyncRun() }) })
			m.srvLoad()
			m.srvSyncRun()
		})
	}()
}
