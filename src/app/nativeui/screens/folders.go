package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// ReplicateFolders is Build & Move > Replicate folders (#tabFiles, the
// page's ff* functions, rule 216): the summary tiles, New job…, the
// one-line list of jobs with each row's fix button, and the pinned details
// pane with the job's folders, its check, its failover or undo steps and
// its tasks. Every change posts /api/filejobs.
type ReplicateFolders struct {
	ui.Node
	api API
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// OpenTool switches to another tool (the Files and shares switch).
	OpenTool func(id string)
	// Places remembers the picked job (place.pick.ff).
	Places *Places
	Now    func() time.Time
	// RememberOn is whether Remember sign-ins is on (the passwords window
	// says so).
	RememberOn bool

	ctx     *ui.Ctx
	stop    chan struct{}
	state   *FfState
	loaded  bool
	loadErr string
	filter  string
	pick    string
	keys    []string
	fixAt   map[string]ui.Rect

	switcher *ViewPills
	tiles    *StatTiles
	errLine  *ui.Label
	empty    *ui.Box
	list     *ui.List
	body     *ui.Box
	tasks    *ui.TaskList
	pane     *ui.DetailsPane
	paneSig  string

	wz *ffWizard
	// wzClosed runs once when the open wizard closes, with whether it saved
	// a job (New migration's Files and folders card goes back when not).
	wzClosed func(saved bool)
}

// NewReplicateFolders builds the screen; Start reads the jobs.
func NewReplicateFolders(api API) *ReplicateFolders {
	f := &ReplicateFolders{api: api, Now: time.Now, fixAt: map[string]ui.Rect{}}
	f.switcher = fsSwitcher("files", func(id string) {
		if id != "files" && f.OpenTool != nil {
			f.OpenTool(id)
		}
	})
	f.tiles = &StatTiles{Dock: true, Tiles: FfTiles, Counts: map[string]int{}, hover: -1}
	f.tiles.OnPick = func(k string) {
		if f.filter == k || k == "all" {
			f.filter = ""
		} else {
			f.filter = k
		}
		f.refresh()
		f.relayout()
	}
	newB := ui.PrimaryButton("New job…", func() { f.OpenWizard(nil, nil) })
	refreshB := ui.SecondaryButton("Refresh", "", func() { go f.load() })
	barButtons(newB, refreshB)
	bar := ui.HBox(8, newB, refreshB, ui.Spacer())
	bar.Align = ui.AlignCenter
	f.errLine = ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	f.errLine.Wrap, f.errLine.Hidden = true, true
	f.empty = ui.VBox(10)
	f.empty.Hidden = true
	f.list = ui.NewList(f.columns(), func() []string { return f.keys })
	f.list.FitCols = true
	f.list.Whole = true
	remember(f.list, "ffTable", func() *Places { return f.Places })
	f.list.RowH, f.list.Dense = 29, true
	f.list.Tall, f.list.TallBy = func(k string) bool { j, _ := f.job(k); return j.Activity != nil }, workRowMore
	// The details follow the last row (.ff-body): the list is as tall as
	// its rows until they need the room.
	f.list.Grow, f.list.Shrink = 0, true
	f.list.OnSelect = func(k string) {
		f.pick, f.list.Selected = k, k
		if f.Places != nil {
			f.Places.SetPick("ff", k)
		}
		f.showPane()
		f.relayout()
	}
	f.body = ui.VBox(8)
	f.tasks = &ui.TaskList{Head: "Tasks"}
	f.pane = ui.NewDetailsPane(f.body, f.tasks)
	pagePane(f.pane, "ff", func() *Places { return f.Places }, f.relayout)
	rowMenus{ctx: func() *ui.Ctx { return f.ctx }, list: f.list, pane: f.pane, fix: f.rowFix, arrange: f.menuOrder}.attach()
	barBox := ui.VBox(0, bar)
	barBox.Style.Padding.Top = 8
	card := ui.NewToolCard("Replicate folders", f.openAbout, ui.NewDockTop(f.tiles, barBox), f.errLine, f.empty, f.list, ui.NewDockBar(f.pane)).AsDock(-1)
	card.Grow, card.Body().LeftFrom = 1, f.list
	top := ui.HBox(0, grow(f.switcher))
	f.Children = []ui.Widget{ui.VBox(8, top, grow(card))}
	f.Grow = 1
	f.refresh()
	return f
}

func (f *ReplicateFolders) onUI(fn func()) {
	if f.Post != nil {
		f.Post(fn)
	} else {
		fn()
	}
}

func (f *ReplicateFolders) relayout() {
	if f.Relayout != nil {
		f.Relayout()
	} else if f.ctx != nil && f.ctx.UI != nil {
		f.ctx.UI.Layout()
	}
}

// Start reads the jobs now and every 3 seconds until Stop (ffOpen).
func (f *ReplicateFolders) Start() {
	if f.stop != nil {
		return
	}
	f.stop = make(chan struct{})
	stop := f.stop
	go func() {
		for {
			f.load()
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (f *ReplicateFolders) Stop() {
	if f.stop != nil {
		close(f.stop)
		f.stop = nil
	}
}

func (f *ReplicateFolders) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st FfState
	err := f.api.Get(ctx, "/api/filejobs", &st)
	f.onUI(func() {
		f.loaded = true
		was := f.this()
		if err != nil {
			f.loadErr = err.Error()
		} else {
			f.loadErr, f.state = "", &st
		}
		f.refresh()
		// The wizard is built again only when this computer's name came in:
		// a path being typed in it would be lost.
		if f.wz != nil && f.this() != was {
			f.wz.render()
		}
		f.relayout()
	})
}

func (f *ReplicateFolders) jobs() []FfJob {
	if f.state == nil {
		return nil
	}
	return f.state.Jobs
}

func (f *ReplicateFolders) job(id string) (FfJob, bool) {
	for _, j := range f.jobs() {
		if j.ID == id {
			return j, true
		}
	}
	return FfJob{}, false
}

func (f *ReplicateFolders) this() string {
	if f.state != nil && f.state.ThisComputer != "" {
		return f.state.ThisComputer
	}
	return "this computer"
}

// Pick shows the job id in the details pane, as Jobs' Open does.
func (f *ReplicateFolders) Pick(id string) {
	f.pick, f.filter = id, ""
	if f.Places != nil {
		f.Places.SetPick("ff", id)
	}
	f.paneSig = ""
	f.refresh()
	f.relayout()
}

// Bad is the number of jobs that failed or need passwords (#filesBadge).
func (f *ReplicateFolders) Bad() int {
	n := 0
	for _, j := range f.jobs() {
		switch j.State {
		case "failed", "failoverfailed", "undofailed", "needspassword":
			n++
		}
	}
	return n
}

// refresh is ffRender: the tiles, the rows and the pane.
func (f *ReplicateFolders) refresh() {
	jobs := f.jobs()
	counts := map[string]int{"all": len(jobs)}
	for _, j := range jobs {
		for k, states := range ffFilters {
			if containsStr(states, j.State) {
				counts[k]++
			}
		}
	}
	f.tiles.Counts = counts
	le := f.loadErr
	if le == "" && f.state != nil {
		le = f.state.LoadError
	}
	f.errLine.Text, f.errLine.Hidden = le, le == ""
	f.keys = f.keys[:0]
	only := ffFilters[f.filter]
	for _, j := range jobs {
		if f.filter != "" && !containsStr(only, j.State) {
			continue
		}
		f.keys = append(f.keys, j.ID)
	}
	f.empty.Children = nil
	f.empty.Hidden = len(jobs) > 0 || !f.loaded
	f.list.Hidden = len(jobs) == 0 && f.loaded
	f.pane.Hidden = len(jobs) == 0 && f.loaded
	if len(jobs) == 0 && f.loaded {
		f.empty.Children = []ui.Widget{emptyModern("No folder replication jobs yet", "Pick the folders to copy and where they go. Only changes are copied after the first pass.",
			emptyAction{Label: "New job…", Primary: true, Run: func() { f.OpenWizard(nil, nil) }})}
	}
	f.list.Empty = "Reading the folder replication jobs…"
	if f.loaded {
		f.list.Empty = "Nothing matches. Pick Jobs to see every job."
	}
	want := f.pick
	if want == "" && f.Places != nil {
		want = f.Places.Pick("ff")
	}
	if _, ok := f.job(want); !ok {
		want = ""
		for _, j := range jobs {
			if containsStr(ffFilters["warning"], j.State) {
				want = j.ID
				break
			}
		}
		if want == "" && len(jobs) > 0 {
			want = jobs[0].ID
		}
	}
	f.pick = want
	f.list.Selected = want
	f.showPane()
}

func ffChipOf(states map[string][2]string, state string) *ui.Chip {
	s, ok := states[state]
	if !ok {
		s = [2]string{state, ""}
	}
	return ui.NewChip(s[0], rpChipTone[s[1]])
}

// columns are Job, State, Last copy, Next copy, Folders and Fix.
func (f *ReplicateFolders) columns() []*ui.ListColumn {
	row := func(k string) FfJob { j, _ := f.job(k); return j }
	name := &ui.ListColumn{Key: "job", Title: "Job", Width: 400, Text: func(k string) string { return row(k).Name }}
	name.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		j := row(k)
		bf, nf := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold), x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
		n := ui.TextFits(c, bf, j.Name, cell.W*0.6)
		ui.TextCentered(c, bf, x.Theme.Ink, cell.X, cell, n)
		px := cell.X + c.MeasureText(bf, n).W
		note := " " + ffShort(j.Source) + " → " + ffShort(ffTargetName(j, f.this()))
		ui.TextCentered(c, nf, x.Theme.Ink2, px, cell, ui.TextFits(c, nf, note, cell.Right()-px))
	}
	name.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		j := row(k)
		return j.Name + ": " + j.Source + " to " + ffTargetName(j, f.this())
	}
	state := &ui.ListColumn{Key: "state", Title: "State", Width: 190, Text: func(k string) string {
		j := row(k)
		return FfStates[j.State][0]
	}}
	state.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		j := row(k)
		if short, _, pct, ok := ffWork(j); ok {
			paintWorkCell(x, c, cell, short, "", pct)
			return
		}
		w := paintChipAt(x, c, ffChipOf(FfStates, j.State), cell.X, cell)
		if h := ffHint(j, f.this()); h != "" {
			hf := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
			ui.TextCentered(c, hf, x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText), cell.X+w+6, cell, ui.TextFits(c, hf, h, cell.W-w-6))
		}
	}
	state.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		j := row(k)
		if _, long, _, ok := ffWork(j); ok {
			return long
		}
		return j.LastError
	}
	last := &ui.ListColumn{Key: "last", Title: "Last copy", Width: 230, Text: func(k string) string {
		if t := FmtWhen(row(k).LastSync, f.Now(), false); t != "" {
			return t
		}
		return "Never"
	}, Less: func(a, b string) bool { return row(a).LastSync < row(b).LastSync }}
	next := &ui.ListColumn{Key: "next", Title: "Next copy", Width: 230, Text: func(k string) string {
		j := row(k)
		if j.Paused {
			return "Paused"
		}
		if j.State == "failedover" || j.State == "undoing" || j.State == "failingover" {
			return ""
		}
		return FmtWhen(j.NextSync, f.Now(), false)
	}}
	folders := &ui.ListColumn{Key: "folders", Title: "Folders", Width: 140, Text: func(k string) string {
		j := row(k)
		t := fmt.Sprint(len(j.Items))
		if j.TotalBytes > 0 {
			t += " · " + formatBytesShort(j.TotalBytes)
		}
		return t
	}, Less: func(a, b string) bool { return len(row(a).Items) < len(row(b).Items) }}
	fix := &ui.ListColumn{Key: "fix", Title: "Fix", Width: 110, Text: func(k string) string {
		if act, label := ffFixAct(row(k)); act != "" && !ffBusy(row(k)) {
			return label
		}
		return ""
	}}
	fix.Least = func(x *ui.Ctx) float64 {
		w := 0.0
		for _, j := range f.jobs() {
			if act, label := ffFixAct(j); act != "" && !ffBusy(j) {
				w = math.Max(w, rowButtonW(x, label, false))
			}
		}
		return w
	}
	fix.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		j := row(k)
		act, label := ffFixAct(j)
		if act == "" || ffBusy(j) {
			delete(f.fixAt, k)
			return
		}
		f.fixAt[k] = paintRowButton(x, c, label, false, cell.X, cell)
	}
	fix.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		b, ok := f.fixAt[k]
		if !ok || !b.Contains(p) {
			return false
		}
		if act, _ := ffFixAct(row(k)); act != "" {
			f.act(act, k)
			return true
		}
		return false
	}
	return []*ui.ListColumn{name, state, last, next, folders, fix}
}

// actions is the pane's task list (rule 173), as ffPaneRender adds them.
func (f *ReplicateFolders) actions(j FfJob) [][2]string {
	busy := ffBusy(j)
	fo := j.State == "failedover" || j.State == "failoverfailed" || j.State == "undofailed"
	var out [][2]string
	add := func(act, label string) { out = append(out, [2]string{act, label}) }
	if !busy && !j.Paused && !fo {
		add("sync", "Copy now")
	}
	if !busy && !fo {
		add("check", "Check")
	}
	if j.Paused && !fo {
		if !j.CopyHeld {
			add("resume", "Resume")
		}
	} else if !j.Paused && !fo && j.State != "failingover" && j.State != "undoing" {
		add("pause", "Pause")
	}
	if busy && j.Activity.Kind != "failover" && j.Activity.Kind != "undo" {
		add("stop", "Stop")
	}
	if !busy && j.State != "failedover" && j.State != "undofailed" && ffSynced(j) && !j.UndoFirst {
		if j.State == "failoverfailed" {
			add("failover", "Fail over again…")
		} else {
			add("failover", "Fail over…")
		}
	}
	if !busy && bool(j.Undo) {
		add("undo", "Undo failover…")
	}
	// The old server is really off after all: finish without its last changes.
	if !busy && j.UndoFirst && j.State == "failoverfailed" {
		add("failover", "The old server is down…")
	}
	if !busy && !fo {
		add("edit", "Change…")
	}
	if j.SourceUser != "" || (j.Target != "" && j.TargetUser != "") {
		add("passwords", "Type passwords…")
	}
	if j.SourceHeld || j.TargetHeld {
		add("forget", "Forget passwords")
	}
	if !busy && j.State != "failedover" && j.State != "undofailed" && !bool(j.Undo) {
		add("delete", "Delete…")
	}
	return out
}

// rowFix is the row's fix button.
func (f *ReplicateFolders) rowFix(k string) (string, func()) {
	j, ok := f.job(k)
	if !ok || ffBusy(j) {
		return "", nil
	}
	act, label := ffFixAct(j)
	if act == "" {
		return "", nil
	}
	return label, func() { f.act(act, k) }
}

// showPane is ffPaneRender.
func (f *ReplicateFolders) showPane() {
	j, ok := f.job(f.pick)
	if !ok {
		f.paneSig = ""
		f.pane.SetHead("Nothing selected", "")
		f.body.Children = []ui.Widget{dpEmpty("Pick a job in the list to see its folders and fail it over here.")}
		f.tasks.Primary, f.tasks.Groups, f.tasks.Danger = nil, nil, nil
		return
	}
	b, _ := json.Marshal(j)
	sig := string(b) + FmtWhen(time.Now().UTC().Format(time.RFC3339), f.Now(), false)
	if sig == f.paneSig {
		return
	}
	f.paneSig = sig
	f.pane.SetHead(j.Name, "", ffChipOf(FfStates, j.State))
	var main []ui.Widget
	if short, text, pct, ok := ffWork(j); ok {
		main = append(main, workLine(short, text, pct, "", false))
	}
	if j.CopyHeld {
		main = append(main, detailText("The failover was undone and the copies are off. "+j.CopyRisk+" Save those files elsewhere before you start copying again."))
	}
	if j.LastError != "" {
		main = append(main, f.errLine2(j.LastError))
	}
	if j.FailoverError != "" && (j.State == "failoverfailed" || j.State == "undofailed") {
		main = append(main, f.errLine2(j.FailoverError))
	}
	main = append(main, bodyText("Folders", 14, ui.WeightBold, "#1b2942"), f.itemsTable(j))
	if ck := j.Check; ck != nil {
		title := "Check"
		if t := FmtWhen(ck.At, f.Now(), false); t != "" {
			title += " (" + t + ")"
		}
		main = append(main, bodyText(title, 14, ui.WeightBold, "#1b2942"))
		if ck.Error != "" {
			main = append(main, f.errLine2(ck.Error))
		}
		for _, sh := range ck.Shares {
			chip := ui.NewChip("Problem", ui.ChipDanger)
			if sh.OK {
				chip = ui.NewChip("Ready", ui.ChipGood)
			}
			line := ui.HBox(8, chip, ui.Text(sh.Name, 12.5, ui.WeightSemibold, ui.ToneText))
			line.Align = ui.AlignCenter
			main = append(main, line)
			for _, p := range sh.Problems {
				main = append(main, detailText(p))
			}
			for _, w := range sh.Warnings {
				main = append(main, detailText(w))
			}
		}
		for _, sp := range ck.Space {
			t := "Drive " + sp.Drive + ": needs " + formatBytesShort(sp.NeededBytes) + ", " + formatBytesShort(sp.FreeBytes) + " free"
			if sp.OK {
				t += "."
			} else {
				t += ". Not enough space."
			}
			main = append(main, detailText(t))
		}
	}
	if off := ffKeepOff(j); off != "" && j.State == "failedover" {
		main = append(main, detailText(off))
	}
	if len(j.Steps) > 0 {
		title := "Failover steps"
		if j.StepsKind == "undo" {
			title = "Undo steps"
		}
		main = append(main, bodyText(title, 14, ui.WeightBold, "#1b2942"))
		for i, s := range j.Steps {
			line := ui.HBox(8, ui.Text(fmt.Sprintf("%d.", i+1), 12, ui.WeightNormal, ui.ToneMuted), ffChipOf(ffStepState, s.State), ui.Text(s.Title, 12.5, ui.WeightNormal, ui.ToneText))
			line.Align = ui.AlignCenter
			main = append(main, line)
			if s.Message != "" {
				main = append(main, ffIndent(formHelp(s.Message)))
			}
		}
	}
	f.body.Children = []ui.Widget{dpSplit(ui.VBox(8, main...), f.facts(j))}
	var lead []dpBtn
	if act, label := ffFixAct(j); act != "" && !ffBusy(j) {
		lead = append(lead, dpBtn{Label: label, Primary: true, OnClick: func() { f.act(act, j.ID) }})
	}
	for _, a := range f.actions(j) {
		a := a
		lead = append(lead, dpBtn{Label: a[1], Group: "More", OnClick: func() { f.act(a[0], j.ID) }})
	}
	dpTasks(f.tasks, lead, nil, 0)
}

// ffKeepOff is ffKeepOff: the old server takes its address and DNS name back
// as soon as it starts, and the shares then open under neither (rule 496).
func ffKeepOff(j FfJob) string {
	if j.Failover.Name == "" && !j.Failover.TakeAddress {
		return ""
	}
	return "Keep " + ffShort(j.Source) + " off. When it runs, it takes its old name or address back, and the shares no longer open. If you need it again, undo the failover first."
}

func ffIndent(w ui.Widget) ui.Widget {
	b := ui.VBox(0, w)
	b.StyleFn = func(*ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Left: 20}} }
	return b
}

// errLine2 is errLine in a .migrate-detail.
func (f *ReplicateFolders) errLine2(text string) ui.Widget { return detailErr(text) }

// itemsTable is the pane's Folders table.
func (f *ReplicateFolders) itemsTable(j FfJob) ui.Widget {
	items := j.Items
	var rows [][]string
	buttons, notes := map[[2]int]ui.MiniButton{}, map[[2]int]string{}
	for n, i := range items {
		folder := i.Path
		if i.Share != "" {
			note := " (share " + i.Share + ")"
			folder, notes[[2]int{n, 0}] = folder+note, note
		}
		as := i.DestName
		if as == "" {
			as = "Not shared"
		}
		st := "Not copied yet"
		switch {
		case i.Status != "":
			st = i.Status
			if i.Percent > 0 && i.Status != "done" {
				st += fmt.Sprintf(" %d%%", int(math.Round(i.Percent)))
			}
		case i.Synced:
			st = "Copied"
		}
		if b, ok := f.notCopied(i); ok {
			buttons[[2]int{n, 3}] = b
		} else if i.FailedFiles > 0 {
			st += fmt.Sprintf(" %d not copied", int(i.FailedFiles))
		}
		files, size := "", ""
		if i.Files > 0 {
			files = strconv.Itoa(int(i.Files))
		}
		if i.Bytes > 0 {
			size = formatBytesShort(i.Bytes)
		}
		rows = append(rows, []string{folder, i.DestPath, as, st, files, size, FmtWhen(i.LastSync, f.Now(), false)})
	}
	t := ui.NewMiniTable([]string{"Folder", "Goes to", "Shared as", "State", "Files", "Size", "Last copy"}, rows, nil)
	t.Buttons, t.Notes, t.Cols.Class = buttons, notes, "ff-items"
	h := ui.NewHScroll(t)
	h.Fit = true
	return h
}

// notCopied is ffNotCopied: a button that opens the files a folder's last
// copy left out, each with why.
func (f *ReplicateFolders) notCopied(i FfItem) (ui.MiniButton, bool) {
	list := i.NotCopied
	if len(list) == 0 {
		return ui.MiniButton{}, false
	}
	n := int(i.FailedFiles)
	if n < len(list) {
		n = len(list)
	}
	files := plural(n, "file") + " not copied"
	return ui.MiniButton{Text: "View " + files, OnClick: func() {
		lines := []string{"Each file with the reason. Files that were open or locked are usually copied by the next pass.", ""}
		for _, x := range list {
			why := x.Error
			if why == "" {
				why = fmt.Sprintf("Windows error %d", x.Code)
			}
			lines = append(lines, x.Path+": "+why)
		}
		if n > len(list) {
			lines = append(lines, "", fmt.Sprintf("The first %d are listed.", len(list)))
		}
		openDetails(f.ctx, i.Path+": "+files, strings.Join(lines, "\n"))
	}}, true
}

// facts is dpFacts for the job.
func (f *ReplicateFolders) facts(j FfJob) ui.Widget {
	tgt := ffTargetName(j, f.this())
	if j.Target == "" {
		tgt += " (this computer)"
	}
	sa := j.SourceUser
	if sa == "" {
		sa = "Current sign-in"
	}
	ta := "This computer"
	if j.Target != "" {
		ta = j.TargetUser
		if ta == "" {
			ta = "Current sign-in"
		}
	}
	copies := fmt.Sprintf("Every %d minute", j.Minutes)
	if j.Minutes != 1 {
		copies += "s"
	}
	if j.BandwidthMbps > 0 {
		copies += fmt.Sprintf(", at most %d Mbps", j.BandwidthMbps)
	}
	fo := "Share the folders on the new server"
	if t := ffFoText(j.Failover); len(t) > 0 {
		fo += ", then " + strings.Join(t, ", ")
	}
	size := "Not copied yet"
	if j.TotalBytes > 0 {
		size = formatBytesShort(j.TotalBytes) + " in " + strconv.Itoa(int(j.TotalFiles)) + " files"
	}
	pairs := [][2]string{{"Old server", j.Source}, {"New server", tgt}, {"Old server account", sa}, {"New server account", ta}, {"Copies", copies}, {"Fail over", fo}, {"Size", size},
		{"Failed over", FmtWhen(j.FailedOverAt, f.Now(), false)}, {"Created", FmtWhen(j.CreatedAt, f.Now(), false)}}
	return discFactsCopy(pairs, "Old server", "old server name")
}

// postAct is ffPost: the answer's jobs replace the list at once.
func (f *ReplicateFolders) postAct(body map[string]any, done func(error, json.RawMessage)) {
	api := f.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, "/api/filejobs", body, &raw)
		f.onUI(func() {
			if err == nil {
				var out struct {
					Jobs []FfJob `json:"jobs"`
				}
				if readJSON(raw, &out) == nil && out.Jobs != nil && f.state != nil {
					f.state.Jobs, f.paneSig = out.Jobs, ""
					f.refresh()
				}
			}
			if done != nil {
				done(err, raw)
			} else if err != nil {
				f.errLine.Text, f.errLine.Hidden = err.Error(), false
			}
			f.relayout()
		})
	}()
}

// act is ffAct.
func (f *ReplicateFolders) act(act, id string) {
	j, ok := f.job(id)
	if !ok {
		return
	}
	switch act {
	case "edit":
		f.OpenWizard(&j, nil)
		return
	case "failover":
		f.openFailover(j)
		return
	case "passwords":
		f.openPasswords(j)
		return
	case "undo":
		old, tgt := ffShort(j.Source), ffShort(ffTargetName(j, f.this()))
		openMigrateDialog(f.ctx, f.api, f.onUI, f.relayout, migrateDialog{Title: "Undo the failover of " + j.Name,
			Paras: []string{"The new server stops sharing the folders, gives back the old server's address and name and removes any DNS change, then you start " + old + " again if it was shut down. Files saved on " + tgt + " since the failover stay there, but they are not copied to " + old + ". The copies stay off until you start them again."},
			Label: "Old server", Expected: old, Button: "Undo failover", Understand: "I understand " + old + " takes the shares back now",
			Path: "/api/filejobs", Body: map[string]any{"action": "undo", "id": j.ID}, Field: "confirm",
			After: func() { go f.load() }, Failed: f.fail})
		return
	case "delete":
		openMigrateDialog(f.ctx, f.api, f.onUI, f.relayout, migrateDialog{Title: "Delete " + j.Name,
			Paras: []string{"The job and its kept passwords are removed. The folders already copied stay on the new server, and nothing changes on the old server."},
			Label: "Job", Expected: j.Name, Button: "Delete job", Danger: true, Understand: "I understand the job " + j.Name + " is removed",
			Path: "/api/filejobs", Body: map[string]any{"action": "delete", "id": j.ID}, Field: "confirm",
			After: func() { f.pick = ""; go f.load() }, Failed: f.fail})
		return
	case "forget":
		cfmAskAlways(f.ctx, "Forget the passwords of "+j.Name, []string{"The job stops copying until you type them again."}, "Forget", func() {
			f.postAct(map[string]any{"action": "forget", "id": id}, nil)
		})
		return
	}
	if j.CopyHeld && (act == "resume" || act == "sync") {
		old := ffShort(j.Source)
		cfmAskAlert(f.ctx, "Start copying "+j.Name+" again", j.CopyRisk,
			[]string{"Copying makes the folders on " + ffShort(ffTargetName(j, f.this())) + " match " + old + " again. First save every file you still need from there to a folder outside this job."}, "Start copying", func() {
				f.postAct(map[string]any{"action": act, "id": id, "confirm": old}, nil)
			})
		return
	}
	f.postAct(map[string]any{"action": act, "id": id}, nil)
}

func (f *ReplicateFolders) fail(e string) {
	f.errLine.Text, f.errLine.Hidden = e, false
	f.relayout()
}

func (f *ReplicateFolders) openAbout() {
	if f.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Replicate folders", aboutBox("files",
		formHelp("Keep chosen folders and shares of a running server copied to another server every few minutes, then fail over: the new server shares them under the same names, takes the old server's name or address, and the old one can be shut down. Undo puts everything back. Nothing is installed on either server; the new server pulls the files from the old one.")))
	dr.Kind = ui.DrawerFold
	dr.Open(f.ctx)
}

func (f *ReplicateFolders) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (f *ReplicateFolders) Layout(x *ui.Ctx, rc ui.Rect) {
	f.ctx = x
	f.Bounds = rc
	f.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (f *ReplicateFolders) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &f.Node) }

func (f *ReplicateFolders) Event(*ui.Ctx, *ui.Event) bool { return false }
