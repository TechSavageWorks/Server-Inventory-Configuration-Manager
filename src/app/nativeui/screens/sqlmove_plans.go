package screens

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The saved plans of Move SQL databases (renderSqPlans): each plan is a
// card with its head (Pause or Resume, Open in Jobs, Delete this plan…),
// the sign-in it needs, its five counts, its databases in the one-line
// list (rule 137) with their progress track and state in the row (rule
// 152), the alias and distributed availability group rows and the server
// objects it copied. The picked or ticked databases show in the pinned
// details pane under the plans, with their actions in Tasks.

// sqTrack is sqTrack: Copy, In sync, Tested, Cut over (Fixed up does not
// apply) and the words after them.
func sqTrack(d SqDB) ([]string, string) {
	seeded := rpTime(d.Seeded) != ""
	copy := trkTodo
	switch {
	case d.Method == "backup" && d.State == "done":
		copy = trkDone
	case d.Method == "backup":
		copy = trkSkip
	case seeded:
		copy = trkDone
	case d.State == "failed":
		copy = trkFailed
	case d.State == "seeding":
		copy = trkCurrent
	}
	sync := trkTodo
	switch {
	case d.State == "done":
		sync = trkDone
	case d.Method == "backup":
		sync = trkSkip
	case seeded && d.State == "failed" && !d.copySoon():
		sync = trkFailed
	case seeded:
		sync = trkCurrent
	}
	tested := trkTodo
	if rpTime(d.TestedAt) != "" {
		tested = trkDone
	} else if d.Test != nil {
		tested = trkCurrent
	}
	cut := trkTodo
	if d.State == "done" {
		cut = trkDone
	} else if d.State == "cutting" {
		cut = trkCurrent
	}
	var next string
	switch {
	case d.State == "rolledback":
		copy, sync, cut = trkTodo, trkTodo, trkTodo
		next = "Rolled back to the old server. Copy again to move it once more"
	case d.NewOff:
		next = "Roll back again, or use the new database"
	case d.State == "done":
		next = "Check the applications, then keep it or roll back"
	case d.Test != nil:
		next = "Check the test copy, then end the test"
	case d.heldDown():
		next = "Roll back to bring the old database online"
	case d.copySoon():
		next = "Copying goes on by itself"
	case d.Gap:
		next = "Copy again"
	case d.State == "failed":
		next = "See the error"
		if d.triesAgain() {
			next = "The log copy is tried again by itself " + FmtWhen(d.NextTry, time.Now(), false)
		}
		if rpTime(d.CutoverAt) != "" {
			next += ". " + d.cutWhen()
		}
	case seeded || d.Method == "backup":
		if rpTime(d.CutoverAt) != "" {
			next = d.cutWhen()
		} else if d.missed() {
			next = "Cut over now, or clear the missed time"
		} else {
			next = "Test, then cut over"
		}
	case d.cutDue():
		next = d.cutWhen()
	default:
		next = "Waiting for the first copy"
	}
	return []string{copy, sync, tested, cut, trkSkip}, next
}

// working reports whether the row shows the step instead of a hint. The error
// of the step before is old while a held database is worked on again.
func (d SqDB) working() bool {
	return d.Step != "" && (d.Error == "" || d.SourceHeld != "") && d.Test == nil
}

// copySoon is sqCopySoon: after a roll back that moved nothing the next copy
// starts by itself: waiting, not failed (rule 533).
func (d SqDB) copySoon() bool {
	return d.State == "failed" && d.Error == "" && d.SourceHeld == "" && rpTime(d.NextTry) != ""
}

// triesAgain is sqTriesAgain: one failed log copy is tried again by itself;
// only a gap needs Copy again (rule 562).
func (d SqDB) triesAgain() bool {
	at, err := time.Parse(time.RFC3339, d.NextTry)
	return d.Error != "" && d.State == "failed" && !d.Gap && d.SourceHeld == "" && rpTime(d.Seeded) != "" && err == nil && at.After(time.Now())
}

// sqChip is sqChip.
func sqChip(d SqDB) *ui.Chip {
	if d.copySoon() {
		return ui.NewChip(sqStateText["waiting"], ui.ChipNeutral)
	}
	if d.NewOff {
		return ui.NewChip("Offline", ui.ChipDanger)
	}
	tone := ui.ChipNeutral
	switch d.State {
	case "ready", "done":
		tone = ui.ChipGood
	case "failed":
		tone = ui.ChipDanger
	case "testing", "cutting":
		tone = ui.ChipWarning
	}
	t := sqStateText[d.State]
	if t == "" {
		t = d.State
	}
	return ui.NewChip(t, tone)
}

// sqRowHint is sqRowHint: a few words for the row.
func sqRowHint(d SqDB) string {
	switch {
	case d.NewOff:
		return "Offline: nobody can use it"
	case d.triesAgain():
		return "Tries again " + FmtWhen(d.NextTry, time.Now(), false)
	case d.Error != "":
		return "Failed"
	case d.Test != nil:
		return "Test copy online"
	case d.Step != "":
		return d.Step
	case d.Note != "":
		return "See details"
	}
	return ""
}

// sqStepShort is the short step the row's work shows (dpWork's label).
func sqStepShort(step string) string {
	s := strings.TrimSuffix(step, ".")
	if strings.HasPrefix(s, "Waiting") {
		return "Waiting"
	}
	if len([]rune(s)) > 28 {
		s = strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == ',' })[0]
		if r := []rune(s); len(r) > 28 {
			s = string(r[:28])
		}
	}
	return s
}

// sqLastShipped is the Last log shipped column.
func (s *SqlMove) sqLastShipped(d SqDB) string {
	switch d.Method {
	case "backup":
		return "At cutover"
	case "dag":
		if d.Sync == "" {
			return "—"
		}
		t := strings.ToLower(d.Sync)
		if d.QueueKB > 0 {
			t += ", " + sqSize(d.QueueKB/1024) + " queued"
		}
		return t
	}
	if t := FmtWhen(d.LastRound, s.Now(), false); t != "" {
		return t
	}
	return "—"
}

// planChosen is sqPlanChosen.
func (s *SqlMove) planChosen(p *SqPlan) []string {
	var out []string
	for _, d := range p.Databases {
		if s.planPick[p.ID][d.Name] {
			out = append(out, d.Name)
		}
	}
	return out
}

type sqChosen struct {
	p *SqPlan
	d SqDB
}

func (c sqChosen) key() string { return c.p.ID + "|" + c.d.Name }

// tickShow is sqTickShow: a tick change shows what is ticked.
func (s *SqlMove) tickShow() {
	s.paneOne = false
	if ch := s.allChosen(); len(ch) == 1 {
		s.paneKey = ch[0].key()
	}
}

// borrowTicks keeps the ticks while the cutover window works on one database.
func (s *SqlMove) borrowTicks() {
	if s.cutTicks != nil {
		return
	}
	s.cutTicks = map[string]map[string]bool{}
	for id, names := range s.planPick {
		s.cutTicks[id] = names
	}
}

// returnTicks gives them back; the database it was about stays shown.
func (s *SqlMove) returnTicks() {
	if s.cutTicks == nil {
		return
	}
	s.planPick, s.cutTicks, s.paneOne, s.plansSig = s.cutTicks, nil, true, ""
	s.renderPlans()
	s.relayout()
}

// ticked is sqTicked: the ticked databases the details are about.
func (s *SqlMove) ticked() []sqChosen {
	return tickedHere(s.allChosen(), sqChosen.key, s.paneKey, s.paneOne)
}

// clearChosen is the pane head's Clear.
func (s *SqlMove) clearChosen() {
	s.planPick, s.paneOne = map[string]map[string]bool{}, false
	s.renderPlans()
	s.relayout()
}

// allChosen is sqAllChosen.
func (s *SqlMove) allChosen() []sqChosen {
	var out []sqChosen
	if s.state == nil {
		return nil
	}
	for i := range s.state.Plans {
		p := &s.state.Plans[i]
		for _, d := range p.Databases {
			if s.planPick[p.ID][d.Name] {
				out = append(out, sqChosen{p, d})
			}
		}
	}
	return out
}

func (s *SqlMove) setPlanStatus(id string) func(string, bool) {
	return func(t string, bad bool) {
		s.planStatus[id], s.planBad[id], s.planSaid[id] = t, bad, time.Now()
		delete(s.planRan, id)
		s.plansSig = ""
	}
}

// renderPlans is renderSqPlans.
func (s *SqlMove) renderPlans() {
	st := s.state
	// What an action answered stays until its step has ended, a minute at the
	// longest when none runs (sqSaidNow, rule 516); an error stays until the
	// next.
	for id, at := range s.planSaid {
		busy := false
		for k := range st.Running {
			busy = busy || strings.HasPrefix(k, id+"|")
		}
		s.planRan[id] = s.planRan[id] || busy
		if !s.planBad[id] && !busy && (s.planRan[id] || time.Since(at) >= time.Minute) {
			delete(s.planStatus, id)
			delete(s.planSaid, id)
			delete(s.planRan, id)
		}
	}
	sig, _ := json.Marshal([]any{st.Plans, st.Running, st.Ready, s.planPick, ui.ConfirmStyle, s.planStatus, s.busy})
	if string(sig) == s.plansSig {
		return
	}
	s.plansSig = string(sig)
	s.plans.Children = nil
	s.cards = map[string]ui.Widget{}
	keep := map[string]*ui.List{}
	for i := range st.Plans {
		p := &st.Plans[i]
		c := s.planCard(p, keep)
		s.cards[p.ID] = c
		s.plans.Children = append(s.plans.Children, c)
	}
	s.plans.Hidden = len(st.Plans) == 0
	s.lists = keep
	s.paneRender()
}

func (s *SqlMove) planPassField(id, key string) *ui.TextField {
	m := s.planPass[id]
	if m == nil {
		m = map[string]*ui.TextField{}
		s.planPass[id] = m
	}
	f := m[key]
	if f == nil {
		f = formInput("", 260)
		f.Password = true
		m[key] = f
	}
	return f
}

func (s *SqlMove) planCard(p *SqPlan, keep map[string]*ui.List) ui.Widget {
	st := s.state
	title := p.Name
	if p.Paused {
		title += " (paused)"
	}
	sub := formHelp(p.Source.Server + " to " + p.Target.Server + ". Log shipped every " + strconv.Itoa(p.SyncMinutes) + " minutes.")
	pauseT, pauseA := "Pause", "pause"
	if p.Paused {
		pauseT, pauseA = "Resume", "resume"
	}
	acts := ui.HBox(8, ui.SecondaryButton(pauseT, "", func() { s.runAction(p, pauseA, s.planChosen(p), "") }))
	if s.OpenJobs != nil {
		acts.Children = append(acts.Children, ui.SecondaryButton("Open in Jobs", "", func() { s.runAction(p, "openplans", nil, "") }))
	}
	del := ui.SecondaryButton("Delete this plan…", "", func() { s.runAction(p, "delete", nil, "") })
	del.Kind = ui.BtnDanger
	acts.Children = append(acts.Children, del)
	acts.Gap = 4
	head := ui.HBox(8, grow(planTitle(title, sub)), acts)
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head}

	// The sign-in a plan needs after a restart (passwords are in memory only).
	if ready := st.Ready[p.ID]; ready != "" {
		box := ui.VBox(8, ui.Text(ready, 12.5, ui.WeightNormal, ui.ToneText))
		for _, x := range []struct {
			e   SqEndpoint
			key string
		}{{p.Source, "sourcePassword"}, {p.Target, "targetPassword"}} {
			if x.e.Auth == "current" || x.e.Auth == "" || x.e.User == "" {
				continue
			}
			box.Children = append(box.Children, cardField("Password for "+x.e.User+" on "+x.e.Server, ui.HBox(0, s.planPassField(p.ID, x.key), ui.Spacer())))
		}
		box.Children = append(box.Children, ui.HBox(0, ui.SecondaryButton("Sign in", "", func() { s.signIn(p) }), ui.Spacer()))
		nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		nb.Children = []ui.Widget{box}
		kids = append(kids, nb)
	}

	// The five counts.
	count := func(f func(SqDB) bool) int {
		n := 0
		for _, d := range p.Databases {
			if f(d) {
				n++
			}
		}
		return n
	}
	tiles := &StatTiles{Tiles: [][3]string{{"ready", "In sync", "good"}, {"copying", "Copying", ""}, {"testing", "Testing", "warning"}, {"done", "Cut over", "good"}, {"failed", "Failed", "danger"}}, Counts: map[string]int{}, hover: -1}
	tiles.Counts["ready"] = count(func(d SqDB) bool { return d.State == "ready" })
	tiles.Counts["copying"] = count(func(d SqDB) bool {
		return d.State == "seeding" || d.State == "syncing" || d.State == "waiting" || d.copySoon()
	})
	tiles.Counts["testing"] = count(func(d SqDB) bool { return d.Test != nil })
	tiles.Counts["done"] = count(func(d SqDB) bool { return d.State == "done" && !d.NewOff })
	tiles.Counts["failed"] = count(func(d SqDB) bool { return d.State == "failed" && !d.copySoon() || d.NewOff })
	kids = append(kids, tiles)

	// The databases.
	if s.planPick[p.ID] == nil {
		s.planPick[p.ID] = map[string]bool{}
	}
	l := s.lists[p.ID]
	if l == nil {
		l = ui.NewList(s.columns(p.ID), nil)
		l.FitCols, l.TickFixed = true, true
		remember(l, "sq-plan-table.dp-table||Database|How it moves|Wave|Progress|Last log shipped|State", func() *Places { return s.Places })
		l.Whole = true
		l.RowH, l.Checks, l.Dense, l.Frame = 29, true, true, 10
		l.Empty = "This plan has no databases."
		rowMenus{ctx: func() *ui.Ctx { return s.ctx }, list: l, pane: s.pane, ticked: func() int { return len(s.allChosen()) }, strong: []string{"Cut over…"}, barOnly: true}.attach()
	}
	l.Grow = 0
	l.Columns = s.columns(p.ID)
	// A running step's words, bar and Working… stand in the State cell.
	working := map[string]bool{}
	for _, d := range p.Databases {
		working[d.Name] = d.working()
	}
	l.More = func(k string) float64 {
		if _, d, _ := s.db(p.ID, k); s.ctx != nil && s.sqWraps(s.ctx, p.ID, d) {
			return 17
		}
		if working[k] {
			return 9
		}
		return 0
	}
	names := make([]string, 0, len(p.Databases))
	for _, d := range p.Databases {
		names = append(names, d.Name)
	}
	l.Rows = func() []string { return names }
	l.Checked = s.planPick[p.ID]
	id := p.ID
	l.OnChecked = func() {
		s.tickShow()
		s.plansSig = ""
		s.renderPlans()
		s.relayout()
	}
	l.OnSelect = func(k string) {
		s.paneKey, s.paneOne = id+"|"+k, true
		s.paneRender()
		s.relayout()
	}
	keep[p.ID] = l
	kids = append(kids, l)
	stl := formHelp(s.planStatus[p.ID])
	stl.Hidden = stl.Text == ""
	if s.planBad[p.ID] {
		stl.Tone = ui.ToneBad
	}
	kids = append(kids, stl)

	// The alias and distributed availability groups.
	if p.Alias.Name != "" {
		moved := p.AliasState != nil && rpTime(p.AliasState.ChangedAt) != "" && rpTime(p.AliasState.Restored) == ""
		var text, btn, act string
		if moved {
			text = "The alias " + p.Alias.Name + " points at " + p.Target.Server + " since " + FmtWhen(p.AliasState.ChangedAt, s.Now(), false) + "."
			btn, act = "Point it back", "unalias"
		} else {
			text = "The alias " + p.Alias.Name + " still points at the old server"
			if p.Alias.AtCutover {
				text += "; it moves when the last database is cut over."
			} else {
				text += "."
			}
			btn, act = "Move the alias now", "alias"
		}
		row := ui.HBox(8, hugText(formHelp(text)), ui.SecondaryButton(btn, "", func() { s.runAction(p, act, nil, "") }))
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	for _, g := range p.DAGs {
		if rpTime(g.CutAt) == "" || rpTime(g.Removed) != "" {
			continue
		}
		ag := g.SourceAG
		row := ui.HBox(8, hugText(formHelp("The distributed availability group "+g.Name+" still links the old and new availability groups, so Roll back can fail back. Remove it once the new server is kept.")),
			ui.SecondaryButton("Remove "+g.Name, "", func() { s.runAction(p, "finishdag", nil, ag) }))
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	if p.ObjectsNote != "" {
		items := p.ObjectItems
		note := p.ObjectsNote
		kids = append(kids, ui.HBox(0, foldText(note, 12, false, "#52647c", func() {
			if s.ctx == nil {
				return
			}
			body := ui.VBox(6)
			for _, it := range items {
				t := it.Kind + " " + it.Name + ": " + it.Action
				if it.Detail != "" {
					t += " (" + it.Detail + ")"
				}
				l := ui.Text("•  "+t, 12.5, ui.WeightNormal, ui.ToneText)
				l.Wrap = true
				body.Children = append(body.Children, l)
			}
			dr := ui.NewDrawer(note, body)
			dr.Kind = ui.DrawerFold
			dr.Open(s.ctx)
		}), ui.Spacer()))
	}
	if p.Note != "" {
		kids = append(kids, inkErrLine(p.Note, vmNoteInk))
	}
	return cardLook(ui.VBox(5.6, kids...))
}

// db finds a plan's database by name.
func (s *SqlMove) db(planID, name string) (*SqPlan, SqDB, bool) {
	p := s.state.plan(planID)
	if p == nil {
		return nil, SqDB{}, false
	}
	for _, d := range p.Databases {
		if d.Name == name {
			return p, d, true
		}
	}
	return p, SqDB{}, false
}

// sqWraps says whether the Progress cell's next step goes under its track:
// only where the table has no room for both beside its other columns.
func (s *SqlMove) sqWraps(x *ui.Ctx, planID string, d SqDB) bool {
	l := s.lists[planID]
	states, next := sqTrack(d)
	if next == "" || l == nil {
		return false
	}
	return trackWidth(x, states)+6+sqNextW(x, next) > l.RoomFor(x, "progress")
}

func sqNextW(x *ui.Ctx, next string) float64 {
	return x.Measure(x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal), next).W
}

// columns are the plan table's columns: Database, How it moves, Wave,
// Progress, Last log shipped and State.
func (s *SqlMove) columns(planID string) []*ui.ListColumn {
	row := func(k string) SqDB { _, d, _ := s.db(planID, k); return d }
	name := &ui.ListColumn{Key: "db", Title: "Database", Width: 190, Weight: ui.WeightBold, Text: func(k string) string {
		d := row(k)
		if d.TargetName != "" {
			return d.Name + " as " + d.TargetName
		}
		return d.Name
	}}
	how := &ui.ListColumn{Key: "how", Title: "How it moves", Width: 235, Text: func(k string) string {
		d := row(k)
		if t := sqMethodText[d.Method]; t != "" {
			return t
		}
		return d.Method
	}}
	wave := &ui.ListColumn{Key: "wave", Title: "Wave", Width: 60, Text: func(k string) string { return strconv.Itoa(row(k).Wave) },
		Less: func(a, b string) bool { return row(a).Wave < row(b).Wave }}
	prog := &ui.ListColumn{Key: "progress", Title: "Progress", Width: 400, Text: func(k string) string { _, n := sqTrack(row(k)); return n }}
	prog.FitW = func(x *ui.Ctx, k string) float64 {
		states, next := sqTrack(row(k))
		w := trackWidth(x, states)
		if next == "" {
			return w
		}
		if s.sqWraps(x, planID, row(k)) {
			return math.Max(w, math.Min(4+sqNextW(x, next), s.lists[planID].RoomFor(x, "progress")))
		}
		return w + 6 + sqNextW(x, next)
	}
	steps := tipSpots{}
	prog.Tip = func(k string, p ui.Point, _ ui.Rect) string { return steps.under(k, p) }
	prog.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		delete(steps, k)
		spot := func(at ui.Rect, t string) { steps.add(k, at, t) }
		states, next := sqTrack(row(k))
		if s.sqWraps(x, planID, row(k)) {
			f := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
			top := ui.Rect{X: cell.X, Y: cell.Y + cell.H/2 - 18, W: cell.W, H: 18}
			paintTrack(x, c, states, cell.X, top, spot)
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#334156"), ui.TwinText), cell.X+4, ui.Rect{X: cell.X, Y: top.Bottom() + 1, W: cell.W, H: 16}, ui.TextFits(c, f, next, cell.W-4))
			return
		}
		at := paintTrack(x, c, states, cell.X, cell, spot)
		if next != "" && at+8 < cell.Right() {
			f := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#334156"), ui.TwinText), at+6, cell, ui.TextFits(c, f, next, cell.Right()-at-6))
		}
	}
	last := &ui.ListColumn{Key: "last", Title: "Last log shipped", Width: 160, Text: func(k string) string { return s.sqLastShipped(row(k)) }}
	fixAt := map[string]ui.Rect{}
	state := &ui.ListColumn{Key: "state", Title: "State", Width: 200, Text: func(k string) string { return sqChip(row(k)).Text }}
	state.FitW = func(x *ui.Ctx, k string) float64 {
		d := row(k)
		w := sqChip(d).Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W
		if d.working() {
			top := x.Theme.SansFont(math.Max(10.5, 11.5*x.Fz()), ui.WeightSemibold)
			return w + 6 + math.Max(stackLeast(x), x.Measure(top, sqStepShort(d.Step)).W)
		}
		if h := s.stateHint(d); h != "" {
			w += 6 + math.Min(320, x.Measure(x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal), h).W)
		}
		if d.missed() && d.canCut() {
			w += 6 + fixW(x, sqMissedFix)
		}
		return w
	}
	state.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		d := row(k)
		w := paintChipAt(x, c, sqChip(d), cell.X, cell)
		at := cell.X + w + 6
		hint, tone := s.stateHint(d), x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText)
		if d.working() {
			hint = ""
		}
		delete(fixAt, k)
		if d.missed() {
			tone = x.Theme.Themed(hintWarn, ui.TwinText)
			if d.canCut() {
				// The button follows the text, which gives way first.
				w, th := fixW(x, sqMissedFix), x.Theme
				after := at + x.Measure(th.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal), hint).W + 6
				b := paintFixAs(x, c, sqMissedFix, math.Min(after, cell.Right()-w), cell, th.Surface, th.LineStrong, th.ButtonInk)
				fixAt[k], cell.W = b, b.X-6-cell.X
			}
		}
		if d.working() {
			if room := cell.Right() - at; room > 60 {
				paintStack(x, c, NowCell{Top: sqStepShort(d.Step), Sub: "Working…", Busy: true, Hint: hint}, false, ui.Rect{X: at, Y: cell.Y, W: room, H: cell.H})
			}
			return
		}
		if hint == "" || at+8 > cell.Right() {
			return
		}
		f := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
		ui.TextCentered(c, f, tone, at, cell, ui.TextFits(c, f, hint, cell.Right()-at))
	}
	state.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		d := row(k)
		if at, ok := fixAt[k]; !(ok && at.Contains(p)) && d.missed() && (d.Step+d.Error+d.Note) == "" {
			return missedCutText(d.CutoverMissed, s.Now())
		}
		return joinNonEmpty(" ", d.Step, d.Error, d.Note)
	}
	state.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		b, ok := fixAt[k]
		if !ok || !b.Contains(p) {
			return false
		}
		s.cutOne(planID, k)
		return true
	}
	return []*ui.ListColumn{name, how, wave, prog, last, state}
}

// stateHint is the text beside the State cell's chip: what holds the
// database up, and the time of a cutover that did not start.
func (s *SqlMove) stateHint(d SqDB) string {
	hint := sqRowHint(d)
	if !d.missed() {
		return hint
	}
	if hint != "" {
		hint += " · "
	}
	return hint + "Cutover missed " + FmtWhen(d.CutoverMissed, s.Now(), false)
}

// paneRender is sqPaneRender.
func (s *SqlMove) paneRender() {
	st := s.state
	type rowRef struct {
		key string
		p   *SqPlan
		d   SqDB
	}
	var rows []rowRef
	for i := range st.Plans {
		p := &st.Plans[i]
		for _, d := range p.Databases {
			rows = append(rows, rowRef{p.ID + "|" + d.Name, p, d})
		}
	}
	s.pane.Hidden = len(rows) == 0
	want := s.paneKey
	found := false
	for _, r := range rows {
		if r.key == want {
			found = true
		}
	}
	if !found {
		want = ""
		for _, r := range rows {
			if r.d.Error != "" || r.d.missed() {
				want = r.key
				break
			}
		}
		if want == "" && len(rows) > 0 {
			want = rows[0].key
		}
	}
	s.paneKey = want
	chosen := s.ticked()
	plans := map[string]*SqPlan{}
	for _, c := range chosen {
		plans[c.p.ID] = c.p
	}
	multi := len(plans) > 1
	var sel []dpBtn
	if len(chosen) > 0 {
		dbs := make([]SqDB, 0, len(chosen))
		for _, c := range chosen {
			dbs = append(dbs, c.d)
		}
		sel = s.dbActions(chosen[0].p, dbs, true, multi)
	}
	s.pane.SetTools()
	defer func() {
		s.pane.SetSelected(len(chosen), s.clearChosen)
	}()
	if len(chosen) >= 2 {
		for _, l := range s.lists {
			l.Selected = ""
		}
		by := map[string]int{}
		var order, names []string
		for _, c := range chosen {
			if by[c.p.Name] == 0 {
				order = append(order, c.p.Name)
			}
			by[c.p.Name]++
			names = append(names, c.d.Name)
		}
		var pl []string
		for _, n := range order {
			pl = append(pl, n+": "+strconv.Itoa(by[n]))
		}
		s.pane.SetHead(strconv.Itoa(len(chosen))+" databases selected", "")
		msg := "Choose an action in Tasks to act on the ticked databases, or click a single row to inspect it."
		if multi {
			msg = "Tick databases from one plan at a time to act on them together, or click a single row to inspect it."
		}
		s.paneBody.Children = []ui.Widget{discFacts([][2]string{{"Selected", strconv.Itoa(len(chosen)) + " databases"}, {"Plans", strings.Join(pl, " · ")}, {"Databases", strings.Join(names, ", ")}}), formHelp(msg)}
		dpTasks(s.tasks, nil, sel, len(chosen))
		return
	}
	for id, l := range s.lists {
		l.Selected = ""
		if strings.HasPrefix(want, id+"|") {
			l.Selected = strings.TrimPrefix(want, id+"|")
		}
	}
	var r *rowRef
	for i := range rows {
		if rows[i].key == want {
			r = &rows[i]
		}
	}
	if r == nil {
		s.pane.SetHead("Nothing selected", "")
		s.paneBody.Children = []ui.Widget{dpEmpty("Pick a database in a plan to see its details here.")}
		dpTasks(s.tasks, nil, sel, len(chosen))
		return
	}
	p, db := r.p, r.d
	s.pane.SetHead(db.Name, "", sqChip(db))
	main := ui.VBox(6)
	if db.Error != "" && !(db.Step != "" && db.SourceHeld != "") {
		main.Children = append(main.Children, inkErrLine(db.Error, mpErrInk))
	}
	if rpTime(db.CutoverAt) != "" && db.State != "done" && db.State != "cutting" {
		t := "The cutover is set for " + FmtWhen(db.CutoverAt, s.Now(), false) + "."
		if p.Paused {
			t += " The plan is paused."
		}
		main.Children = append(main.Children, detailText(t))
	}
	if db.missed() {
		main.Children = append(main.Children, s.missedBox(p, db))
	}
	if db.Step != "" {
		main.Children = append(main.Children, detailText(db.Step))
	}
	if db.Test != nil {
		main.Children = append(main.Children, detailText("Test copy "+db.Test.Name+" is online on "+p.Target.Server+"."))
	}
	if db.Note != "" {
		main.Children = append(main.Children, detailErr(db.Note))
	}
	if len(main.Children) == 0 {
		t := "Nothing needs doing now."
		if db.State == "done" {
			t = "Cut over. Roll back is in the plan if the new copy does not work."
		}
		main.Children = append(main.Children, formHelp(t))
	}
	to := p.Target.Server
	if db.TargetName != "" {
		to += " as " + db.TargetName
	}
	how := sqMethodText[db.Method]
	if how == "" {
		how = db.Method
	}
	facts := discFacts([][2]string{{"Plan", p.Name}, {"From", p.Source.Server}, {"To", to}, {"How it moves", how}, {"Wave", strconv.Itoa(db.Wave)}, {"Last log shipped", s.sqLastShipped(db)}})
	s.paneBody.Children = []ui.Widget{dpSplit(main, facts)}
	var lead []dpBtn
	if len(chosen) == 0 {
		lead = s.dbActions(p, []SqDB{db}, false, false)
		if n := len(s.allChosen()); n > 1 {
			lead = append(lead, backToTicked(n, "databases", func() {
				s.paneOne = false
				s.paneRender()
				s.relayout()
			}))
		}
	}
	dpTasks(s.tasks, lead, sel, len(chosen))
}

// heldDown is sqHeldDown: a cutover that failed left the old database
// offline, and only Roll back goes on (one held for review has its own
// button).
func (d SqDB) heldDown() bool {
	return d.SourceHeld != "" && d.SourceHeld != "review" && d.State != "done" && d.State != "cutting"
}

// cutDue is sqCutDue: a set cutover whose time has come while a copy still
// runs starts by itself after that copy.
func (d SqDB) cutDue() bool {
	t, err := time.Parse(time.RFC3339, rpTime(d.CutoverAt))
	return err == nil && !t.After(time.Now())
}

// cutWhen is sqCutWhen.
func (d SqDB) cutWhen() string {
	if d.cutDue() {
		return "Cuts over by itself after this copy"
	}
	return "Cutover at " + FmtWhen(d.CutoverAt, time.Now(), false)
}

// dbActions is sqAppendDbActions: the actions on dbs of plan p.
func (s *SqlMove) dbActions(p *SqPlan, dbs []SqDB, forSel, multi bool) []dpBtn {
	if p == nil || len(dbs) == 0 {
		return nil
	}
	var names, back, held, off []string
	down, gap := false, false
	anyNotDone, anyTesting, allTestOrDone, anyLog, canBack := false, false, true, false, false
	for _, d := range dbs {
		names = append(names, d.Name)
		notDone := d.State != "done" && d.State != "cutting"
		if d.State == "rolledback" {
			back = append(back, d.Name)
		}
		if d.SourceHeld == "review" {
			held = append(held, d.Name)
		}
		if d.NewOff {
			off = append(off, d.Name)
		}
		anyNotDone = anyNotDone || notDone
		anyTesting = anyTesting || d.Test != nil
		allTestOrDone = allTestOrDone && (d.State == "done" || d.Test != nil)
		anyLog = anyLog || (d.Method != "backup" && notDone && d.State != "rolledback")
		down = down || d.heldDown()
		gap = gap || (d.Gap && d.State != "done" && !d.heldDown())
		canBack = canBack || d.State == "done" || d.heldDown()
	}
	multiWhy := ""
	if multi {
		multiWhy = "Tick databases from one plan at a time."
	}
	var out []dpBtn
	add := func(text, act string, primary, off bool, why string, fn func()) {
		b := dpBtn{Label: text, Primary: primary, Disabled: multi || off || s.busy}
		b.Tooltip = multiWhy
		if b.Tooltip == "" {
			b.Tooltip = why
		}
		if fn == nil {
			fn = func() { s.runAction(p, act, names, "") }
		}
		b.OnClick = fn
		out = append(out, b)
	}
	openCut := func(act string) func() {
		return func() {
			if !forSel {
				s.borrowTicks()
				s.planPick = map[string]map[string]bool{}
				s.planPick[p.ID] = map[string]bool{dbs[0].Name: true}
				s.plansSig = ""
				s.renderPlans()
			}
			s.openCut(p.ID, act)
		}
	}
	done := ""
	if !anyNotDone {
		done = "Already cut over."
	}
	canCut, cutWhy, testWhy := anyNotDone && len(back) == 0, done, "All selected databases are already cut over or testing."
	if len(back) > 0 {
		cutWhy = "Rolled back. Choose Copy again first."
		testWhy = cutWhy
	}
	if len(held) > 0 {
		canCut, cutWhy = false, "The last cutover failed and the old database may be read-only. Let users save there again first."
		what, why := held[0], ""
		if len(held) > 1 {
			what = plural(len(held), "old database")
		}
		if len(held) != len(dbs) {
			why = "Choose only databases whose cutover failed."
		}
		add("Let users save again", "release", true, why != "", why, func() {
			cfmAskAlways(s.ctx, "Let users save on "+what+" again?", []string{"The last cutover failed after the old database was set read-only. This makes it writable again on " + p.Source.Server + ".",
				"First it checks that no database with the new name exists on " + p.Target.Server + ". If one is there, nothing changes.", cfmNames(held)}, "Let users save again", func() { s.runAction(p, "release", names, "") })
		})
	}
	// A roll back that stopped half way left the database offline on both
	// servers (rule 526).
	if len(off) > 0 {
		what, why := off[0], ""
		if len(off) > 1 {
			what = plural(len(off), "database")
		}
		if len(off) != len(dbs) {
			why = "Choose only databases that nobody can use now."
		}
		add("Use the new database…", "keepnew", false, why != "", why, func() {
			cfmAskAlways(s.ctx, "Use the new database of "+what+" again?", []string{"This opens it again on " + p.Target.Server + ", with everything saved there since the cutover. The old database stays out of use.",
				"When the old server answers, the application first checks that nobody can have worked there. If " + p.Source.Server + " stays off, it cannot check: keep users away from it when it starts again.", cfmNames(off)}, "Use the new database", func() { s.runAction(p, "keepnew", names, "") })
		})
	}
	if down {
		canCut, cutWhy = false, "The last cutover failed and the old database may still be offline. Choose Roll back first."
		testWhy = cutWhy
	}
	// A part of the log is missing: only a new full copy goes on (rule 549).
	if gap && canCut {
		canCut, cutWhy = false, "A part of the log is missing. Choose Copy again first."
	}
	add("Cut over…", "cutover", len(held) == 0 && !down, !canCut, cutWhy, openCut("cutover"))
	add("Schedule cutover…", "schedule", false, !canCut, cutWhy, openCut("schedule"))
	for _, d := range dbs {
		if rpTime(d.CutoverAt) != "" && d.State != "done" && d.State != "cutting" {
			add("Cancel scheduled cutover", "unschedule", false, false, "", nil)
			break
		}
	}
	if multi || !allTestOrDone {
		add("Test", "test", false, allTestOrDone || len(back) > 0 || down, testWhy, nil)
	}
	if multi || anyTesting {
		add("End test", "endtest", false, !anyTesting, "No test copy is running.", nil)
	}
	if multi || anyLog {
		why := ""
		if down {
			why = cutWhy
		} else if !anyLog {
			why = "Only log-shipping databases ship logs before cutover."
		} else if p.Paused {
			why = "Plan is paused."
		}
		add("Ship the log now", "sync", false, !anyLog || p.Paused || down, why, nil)
	}
	if multi || anyNotDone {
		var again func()
		if len(back) > 0 {
			what := back[0]
			if len(back) > 1 {
				what = plural(len(back), "database")
			}
			again = func() {
				cfmAskAlways(s.ctx, "Copy "+what+" again?", []string{"The new copy comes from the old server as it is now. What people changed on the new server before the roll back is not in it.",
					"The earlier copy stays on the new server, turned off, under a name that ends in the date and time.", cfmNames(back)}, "Copy again", func() { s.runAction(p, "reseed", names, "") })
			}
		}
		why := done
		if why == "" && (len(held) > 0 || down) {
			why = cutWhy
		}
		// Only log shipping has a copy before the cutover (rule 557).
		for _, d := range dbs {
			if why != "" || d.Method == "logship" || d.State == "rolledback" {
				continue
			}
			why = "Nothing is copied before the cutover: " + d.Name + " is backed up and restored then."
			if d.Method == "dag" {
				why = "The availability group keeps " + d.Name + " in sync by itself."
			}
		}
		if why == "" && anyTesting {
			why = "End the test first."
		}
		// A copy that works is given up only after a question (rule 559).
		var good []string
		for _, d := range dbs {
			if d.Method == "logship" && (d.State == "ready" || d.copySoon()) && !d.Gap {
				good = append(good, d.Name)
			}
		}
		if again == nil && len(good) > 0 {
			what := good[0]
			if len(good) > 1 {
				what = plural(len(good), "database")
			}
			again = func() {
				cfmAskAlways(s.ctx, "Copy "+what+" again?", []string{"The copy on the new server works. Copy again replaces it with a new full copy, and a cutover has to wait until that is there.",
					"To bring only the latest changes over, choose Ship the log now.", cfmNames(good)}, "Copy again", func() { s.runAction(p, "reseed", names, "") })
			}
		}
		add("Copy again", "reseed", gap && len(back) == 0, why != "", why, again)
	}
	why := ""
	if !canBack {
		why = "Roll back is available after cutover."
	}
	add("Roll back…", "rollback", down, !canBack, why, openCut("rollback"))
	last := len(out) - 1
	if down {
		// The old database is out of use: Roll back is the way on (rule 561).
		return append([]dpBtn{out[last]}, out[:last]...)
	}
	out[last].Danger = true
	return out
}

// runAction is sqRunAction.
func (s *SqlMove) runAction(p *SqPlan, act string, names []string, ag string) {
	if p == nil || act == "" {
		return
	}
	if act == "openplans" {
		if s.OpenJobs != nil {
			s.OpenJobs("task:sql:" + p.ID)
		}
		return
	}
	switch act {
	case "cutover", "schedule", "rollback":
		s.openCut(p.ID, act)
		return
	case "delete", "alias", "unalias", "finishdag":
		alias, stuck, held := p.Alias.Name, []string{}, ""
		for _, d := range p.Databases {
			if d.SourceHeld == "review" {
				stuck = append(stuck, d.Name)
			}
		}
		if len(stuck) > 0 {
			held = " The old database of " + strings.Join(stuck, ", ") + " may still be read-only: choose Let users save again first."
		}
		txt := map[string]string{
			"delete":    "The plan record is removed from this computer. Nothing changes on either SQL Server." + held,
			"alias":     "The alias " + alias + " is pointed at " + p.Target.Server + ".",
			"unalias":   "The alias " + alias + " is put back as it was.",
			"finishdag": "The distributed availability group is removed. The new availability group keeps running; Roll back can no longer fail back.",
		}[act]
		title := map[string]string{"delete": "Delete " + p.Name + "?", "alias": "Move the alias?", "unalias": "Point the alias back?", "finishdag": "Remove the distributed availability group?"}[act]
		button := map[string]string{"delete": "Delete", "alias": "Move", "unalias": "Point back", "finishdag": "Remove"}[act]
		body := map[string]any{"plan": p.ID, "action": act, "names": names}
		if names == nil {
			body["names"] = []string{}
		}
		if act == "finishdag" {
			body["ag"] = ag
		}
		id := p.ID
		s.lastDialog = openMigrateDialog(s.ctx, s.api, s.onUI, s.relayout, migrateDialog{Title: title, Paras: []string{txt}, Understand: "I understand: " + txt,
			Expected: p.Name, Label: "Plan name", Button: button, Danger: act == "delete", Path: "/api/sql/action", Body: body,
			After:  func() { go s.load() },
			Failed: func(e string) { s.setPlanStatus(id)(e, true); s.render(); s.relayout() }})
		return
	}
	if names == nil {
		names = []string{}
	}
	s.post("action", map[string]any{"plan": p.ID, "action": act, "names": names}, s.setPlanStatus(p.ID), nil)
}

// signIn sends a plan's passwords (data-sq-signin).
func (s *SqlMove) signIn(p *SqPlan) {
	body := map[string]any{"plan": p.ID}
	for _, k := range []string{"sourcePassword", "targetPassword"} {
		if f := s.planPass[p.ID][k]; f != nil {
			body[k] = f.Value
			f.SetValue("")
		}
	}
	s.post("signin", body, s.setPlanStatus(p.ID), nil)
}

var sqCutTexts = map[string]string{
	"cutover":  "The ticked databases stop taking changes on the old server (users are disconnected), the last changes are copied and they come online on the new server. Roll back brings the old ones back.",
	"schedule": "The ticked databases are cut over at the time chosen, while this application is open. If it is closed or the plan is paused then, it starts by itself when it can again, up to 15 minutes late. After that it asks you first.",
	"rollback": "The new copies are taken offline (not deleted) and the old databases come back online as they were at cutover. Changes made on the new server since then are not on the old one.",
}

// sqCutText is sqCutTextOf: after a cutover that did not finish, Roll back
// does something else than after a finished one (rule 513).
func sqCutText(act string, p *SqPlan, names []string) string {
	n, unsure := 0, false
	for _, d := range p.Databases {
		for _, name := range names {
			if d.Name == name && !d.heldDown() {
				return sqCutTexts[act]
			} else if d.Name == name {
				n, unsure = n+1, unsure || d.SourceHeld == "unsure"
			}
		}
	}
	if act != "rollback" || n == 0 {
		return sqCutTexts[act]
	}
	t := "The old databases come back online for the users, and copying goes on."
	if n == 1 {
		t = "The old database comes back online for the users, and copying goes on."
	}
	if unsure {
		t += " If the cutover had already finished on the new server, the new database is kept instead and nothing is rolled back."
	}
	return t
}

// sqUnderstand is the sentence at the tick box: what this action does.
func sqUnderstand(act string, p *SqPlan, names []string) string {
	which, stop, run := "the ticked database", " stops", " runs"
	if len(names) != 1 {
		which, stop, run = "the "+strconv.Itoa(len(names))+" ticked databases", " stop", " run"
	}
	if act != "rollback" {
		return "I understand " + which + stop + " on the old server and then" + run + " on the new one"
	}
	down := 0
	for _, d := range p.Databases {
		for _, name := range names {
			if d.Name == name && d.heldDown() {
				down++
			}
		}
	}
	t := "I understand " + which + run + " on the old server again"
	if down == 0 || down < len(names) {
		t += ", without the changes made on the new one"
	}
	return t
}

// openCut is sqCutOpen: the one window for cutover, schedule and roll back
// of the ticked databases, as a right-side drawer.
func (s *SqlMove) openCut(planID, act string) {
	if s.ctx == nil {
		return
	}
	p := s.state.plan(planID)
	if p == nil {
		return
	}
	names := s.planChosen(p)
	n := len(names)
	title := map[string]string{"cutover": "Cut over the ticked databases", "schedule": "Schedule the cutover of the ticked databases", "rollback": "Roll back the ticked databases"}[act]
	who := ""
	if n > 0 {
		who = plural(n, "database") + ": " + strings.Join(names, ", ")
	}
	kids := []ui.Widget{}
	if who != "" {
		kids = append(kids, mvNote(who))
	}
	kids = append(kids, formHelp(sqCutText(act, p, names)))
	at := whenInput(0)
	if act == "schedule" {
		kids = append(kids, formField("At (this computer's time)", at))
	}
	tick := ui.NewConfirmTick(sqUnderstand(act, p, names), nil)
	typedAs(tick, strconv.Itoa(n), countLabel(n, "databases"))
	tick.Hidden = ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	why := bodyText("", 14, ui.WeightNormal, "#7a5410")
	why.MinLines = 1
	status := formHelp("")
	status.Hidden = true
	kids = append(kids, tick, why, status)
	run := ui.PrimaryButton(map[string]string{"cutover": "Cut over now", "schedule": "Schedule cutover", "rollback": "Roll back"}[act], nil)
	if act == "rollback" {
		run.Kind = ui.BtnDanger
	}
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, kids...), run, cancel).Center(520)
	s.cutTick = tick
	sync := func() {
		ok := n > 0 && cfmOk(tick)
		w := ""
		switch {
		case n == 0:
			w = "Tick databases first."
		case !ok && ui.ConfirmStyle == "tick":
			w = `Tick "I understand" first.`
		case !ok:
			w = "Type " + strconv.Itoa(n) + " to confirm."
		case act == "schedule" && strings.TrimSpace(at.Value) == "":
			w = "Choose the cutover time."
		}
		why.Text = w
		run.Disabled = w != "" || s.busy
		s.relayout()
	}
	tick.OnChange = func(bool) { sync() }
	at.OnChange = func(string) { sync() }
	sync()
	d.OnClose = s.returnTicks
	cl := d.Open(s.ctx)
	cancel.OnClick = cl
	run.OnClick = func() {
		if n == 0 || !cfmOk(tick) {
			return
		}
		body := map[string]any{"plan": planID, "action": act, "names": names, "confirm": cfmVal(tick)}
		if act == "schedule" {
			t, ok := parseLocal(at.Value, s.Now().Location())
			if !ok {
				why.Text = "Choose the date and time, typed like 12/22/2026 6:00 PM."
				s.relayout()
				return
			}
			body["at"] = t.UTC().Format(time.RFC3339)
		}
		ask := map[string]string{"cutover": "Cut over now?", "schedule": "Schedule the cutover?", "rollback": "Roll back?"}[act]
		btn := map[string]string{"cutover": "Cut over", "schedule": "Schedule", "rollback": "Roll back"}[act]
		cfmAsk(s.ctx, ask, []string{sqCutText(act, p, names), strings.Join(names, ", ")}, btn, func() {
			s.post("action", body, sqSay(status), func(err error, data json.RawMessage) {
				if err != nil {
					return
				}
				cl()
				s.setPlanStatus(planID)(s.started(planID, act, names, data), false)
			})
		})
	}
}

// started is what the plan says once a cutover, a set time or a roll back was
// accepted. A failed log copy goes first, and a roll back pressed during the
// cutover says that it waits.
func (s *SqlMove) started(planID, act string, names []string, data json.RawMessage) string {
	switch act {
	case "schedule":
		return "Cutover scheduled."
	case "rollback":
		var got struct {
			Message string `json:"message"`
		}
		if readJSON(data, &got) == nil && got.Message != "" {
			return got.Message
		}
		return "Roll back started."
	}
	if p := s.state.plan(planID); p != nil {
		for _, d := range p.Databases {
			if d.State == "failed" && d.Method == "logship" && contains(names, d.Name) {
				return "The last log copy failed. The log is copied first, then the cutover starts."
			}
		}
	}
	return "Cutover started."
}
