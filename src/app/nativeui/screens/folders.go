package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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
	bar := ui.HBox(8, newB, refreshB, ui.Spacer())
	bar.Align = ui.AlignCenter
	f.errLine = ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	f.errLine.Wrap, f.errLine.Hidden = true, true
	f.empty = ui.VBox(10)
	f.empty.Hidden = true
	f.list = ui.NewList(f.columns(), func() []string { return f.keys })
	f.list.RowH, f.list.Grow, f.list.Dense = 29, 1, true
	f.list.OnSelect = func(k string) {
		f.pick, f.list.Selected = k, k
		if f.Places != nil {
			f.Places.SetPick("ff", k)
		}
		f.showPane()
		f.relayout()
	}
	f.list.OnContext = func(k string, p ui.Point) { f.rowMenu(k, p) }
	f.body = ui.VBox(8)
	f.tasks = &ui.TaskList{Head: "Tasks"}
	f.pane = ui.NewDetailsPane(f.body, f.tasks)
	f.pane.SansTitle()
	card := ui.NewToolCard("Replicate folders", f.openAbout, f.tiles, bar, f.errLine, f.empty, f.list, f.pane)
	card.Grow = 1
	top := ui.HBox(0, f.switcher, ui.Spacer())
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
		if err != nil {
			f.loadErr = err.Error()
		} else {
			f.loadErr, f.state = "", &st
		}
		f.refresh()
		if f.wz != nil {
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
		t := ui.Text("No folder replication jobs yet", 14, ui.WeightBold, ui.ToneText)
		f.empty.Children = []ui.Widget{t, formHelp("Pick the folders to copy and where they go. Only changes are copied after the first pass."),
			ui.HBox(0, ui.PrimaryButton("New job…", func() { f.OpenWizard(nil, nil) }), ui.Spacer())}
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
	name := &ui.ListColumn{Key: "job", Title: "Job", Width: 300, Text: func(k string) string { return row(k).Name }}
	name.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		j := row(k)
		bf, nf := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold), x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
		n := ui.TextFits(c, bf, j.Name, cell.W*0.6)
		ui.TextCentered(c, bf, x.Theme.Ink, cell.X, cell, n)
		px := cell.X + c.MeasureText(bf, n).W
		note := " " + ffShort(j.Source) + " → " + ffShort(ffTargetName(j, f.this()))
		ui.TextCentered(c, nf, x.Theme.Ink2, px, cell, ui.TextFits(c, nf, note, cell.Right()-px))
	}
	state := &ui.ListColumn{Key: "state", Title: "State", Width: 260, Text: func(k string) string {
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
			ui.TextCentered(c, hf, x.Theme.Ink2, cell.X+w+6, cell, ui.TextFits(c, hf, h, cell.W-w-6))
		}
	}
	last := &ui.ListColumn{Key: "last", Title: "Last copy", Width: 160, Text: func(k string) string {
		if t := FmtWhen(row(k).LastSync, f.Now(), false, false); t != "" {
			return t
		}
		return "Never"
	}, Less: func(a, b string) bool { return row(a).LastSync < row(b).LastSync }}
	next := &ui.ListColumn{Key: "next", Title: "Next copy", Width: 160, Text: func(k string) string {
		j := row(k)
		if j.Paused {
			return "Paused"
		}
		if j.State == "failedover" || j.State == "undoing" || j.State == "failingover" {
			return ""
		}
		return FmtWhen(j.NextSync, f.Now(), false, false)
	}}
	folders := &ui.ListColumn{Key: "folders", Title: "Folders", Width: 130, Text: func(k string) string {
		j := row(k)
		t := fmt.Sprint(len(j.Items))
		if j.TotalBytes > 0 {
			t += " · " + formatBytesShort(j.TotalBytes)
		}
		return t
	}, Less: func(a, b string) bool { return len(row(a).Items) < len(row(b).Items) }}
	fix := &ui.ListColumn{Key: "fix", Title: "Fix", NoSort: true, Text: func(string) string { return "" }}
	fix.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		j := row(k)
		act, label := ffFixAct(j)
		if act == "" || ffBusy(j) {
			delete(f.fixAt, k)
			return
		}
		f.fixAt[k] = paintFix(x, c, label, cell.X, cell)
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
		add("resume", "Resume")
	} else if !j.Paused && !fo && j.State != "failingover" && j.State != "undoing" {
		add("pause", "Pause")
	}
	if busy && j.Activity.Kind != "failover" && j.Activity.Kind != "undo" {
		add("stop", "Stop")
	}
	if !busy && j.State != "failedover" && j.State != "undofailed" && ffSynced(j) {
		if j.State == "failoverfailed" {
			add("failover", "Fail over again…")
		} else {
			add("failover", "Fail over…")
		}
	}
	if !busy && j.Undo != nil {
		add("undo", "Undo failover…")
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
	if !busy && j.State != "failedover" && j.State != "undofailed" && j.Undo == nil {
		add("delete", "Delete…")
	}
	return out
}

var ffActIcon = map[string]string{"sync": "sync", "check": "check", "pause": "pause", "resume": "play", "stop": "stop", "failover": "cutover", "undo": "undo", "edit": "edit", "passwords": "key", "forget": "key", "delete": "delete"}

// rowMenu is the row's right-click menu: the same tasks as the pane.
func (f *ReplicateFolders) rowMenu(k string, p ui.Point) {
	j, ok := f.job(k)
	if !ok || f.ctx == nil {
		return
	}
	var items []ui.MenuItem
	for _, a := range f.actions(j) {
		a := a
		items = append(items, ui.MenuItem{Text: a[1], Icon: ffActIcon[a[0]], Action: func() { f.act(a[0], k) }})
	}
	ui.OpenMenuAt(f.ctx, p, items, 200)
}

// showPane is ffPaneRender.
func (f *ReplicateFolders) showPane() {
	j, ok := f.job(f.pick)
	if !ok {
		f.paneSig = ""
		f.pane.SetHead("Nothing selected", "")
		f.body.Children = []ui.Widget{formHelp("Pick a job in the list to see its folders and fail it over here.")}
		f.tasks.Primary, f.tasks.Groups, f.tasks.Danger = nil, nil, nil
		return
	}
	b, _ := json.Marshal(j)
	sig := string(b) + FmtWhen(time.Now().UTC().Format(time.RFC3339), f.Now(), false, false)
	if sig == f.paneSig {
		return
	}
	f.paneSig = sig
	f.pane.SetHead(j.Name, "", ffChipOf(FfStates, j.State))
	var main []ui.Widget
	if short, text, pct, ok := ffWork(j); ok {
		main = append(main, workLine(short, text, pct))
	}
	if j.LastError != "" {
		main = append(main, f.errLine2(j.LastError))
	}
	if j.FailoverError != "" && (j.State == "failoverfailed" || j.State == "undofailed") {
		main = append(main, f.errLine2(j.FailoverError))
	}
	main = append(main, ui.Text("Folders", 13, ui.WeightSemibold, ui.ToneText), f.itemsTable(j))
	if ck := j.Check; ck != nil {
		title := "Check"
		if t := FmtWhen(ck.At, f.Now(), false, false); t != "" {
			title += " (" + t + ")"
		}
		main = append(main, ui.Text(title, 13, ui.WeightSemibold, ui.ToneText))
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
				main = append(main, mgNote(p, "problem"))
			}
			for _, w := range sh.Warnings {
				main = append(main, mgNote(w, "warn"))
			}
		}
		for _, sp := range ck.Space {
			t := "Drive " + sp.Drive + ": needs " + formatBytesShort(sp.NeededBytes) + ", " + formatBytesShort(sp.FreeBytes) + " free"
			tone := ui.ToneText
			if sp.OK {
				t += "."
			} else {
				t += ". Not enough space."
				tone = ui.ToneBad
			}
			l := ui.Text(t, 12, ui.WeightNormal, tone)
			l.Wrap = true
			main = append(main, l)
		}
	}
	if len(j.Steps) > 0 {
		title := "Failover steps"
		if j.StepsKind == "undo" {
			title = "Undo steps"
		}
		main = append(main, ui.Text(title, 13, ui.WeightSemibold, ui.ToneText))
		for i, s := range j.Steps {
			line := ui.HBox(8, ui.Text(fmt.Sprintf("%d.", i+1), 12, ui.WeightNormal, ui.ToneMuted), ffChipOf(ffStepState, s.State), ui.Text(s.Title, 12.5, ui.WeightNormal, ui.ToneText))
			line.Align = ui.AlignCenter
			main = append(main, line)
			if s.Message != "" {
				main = append(main, ffIndent(formHelp(s.Message)))
			}
		}
	}
	split := ui.HBox(16, grow(ui.VBox(8, main...)), f.facts(j))
	split.Align = ui.AlignStart
	f.body.Children = []ui.Widget{split}
	f.tasks.Primary, f.tasks.Groups, f.tasks.Danger = nil, nil, nil
	if act, label := ffFixAct(j); act != "" && !ffBusy(j) {
		a := act
		f.tasks.Head = "Next step"
		f.tasks.Primary = &ui.Task{Text: label, OnClick: func() { f.act(a, j.ID) }}
	} else {
		f.tasks.Head = "Tasks"
	}
	var group, danger []*ui.Task
	for _, a := range f.actions(j) {
		a := a
		t := &ui.Task{Text: a[1], Icon: ffActIcon[a[0]], OnClick: func() { f.act(a[0], j.ID) }}
		if a[0] == "delete" {
			danger = append(danger, t)
		} else {
			group = append(group, t)
		}
	}
	if len(group) > 0 {
		f.tasks.Groups = []ui.TaskGroup{{Name: "Job", Tasks: group}}
	}
	f.tasks.Danger = danger
}

func ffIndent(w ui.Widget) ui.Widget {
	b := ui.VBox(0, w)
	b.StyleFn = func(*ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Left: 20}} }
	return b
}

// errLine2 is errLine: a long error shows its first sentence and Details.
func (f *ReplicateFolders) errLine2(text string) ui.Widget {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneBad)
	l.Wrap = true
	if len([]rune(text)) <= 120 {
		return l
	}
	l.Text = errHead(text)
	row := ui.HBox(6, grow(l), ui.NewLinkButton("Details", func() { openDetails(f.ctx, "Details", text) }))
	row.Align = ui.AlignCenter
	return row
}

// itemsTable is the pane's Folders table.
func (f *ReplicateFolders) itemsTable(j FfJob) ui.Widget {
	items := j.Items
	cols := []ui.Column{{Title: "Folder", Flex: 2}, {Title: "Goes to", Flex: 2}, {Title: "Shared as", Flex: 1}, {Title: "State", Flex: 1.4}, {Title: "Files", Flex: 0.7, Right: true}, {Title: "Size", Flex: 0.7, Right: true}, {Title: "Last copy", Flex: 1.4}}
	t := ui.NewTable(cols, func() int { return len(items) }, func(r, c int) string {
		i := items[r]
		switch c {
		case 0:
			if i.Share != "" {
				return i.Path + " (share " + i.Share + ")"
			}
			return i.Path
		case 1:
			return i.DestPath
		case 2:
			if i.DestName == "" {
				return "Not shared"
			}
			return i.DestName
		case 3:
			s := ""
			switch {
			case i.Status != "":
				s = i.Status
				if i.Percent > 0 && i.Status != "done" {
					s += fmt.Sprintf(" %d%%", int(math.Round(i.Percent)))
				}
			case i.Synced:
				s = "Copied"
			default:
				s = "Not copied yet"
			}
			if i.FailedFiles > 0 {
				s += fmt.Sprintf(" %d not copied", int(i.FailedFiles))
			}
			return s
		case 4:
			if i.Files > 0 {
				return formatCount(int(i.Files))
			}
		case 5:
			if i.Bytes > 0 {
				return formatBytesShort(i.Bytes)
			}
		case 6:
			return FmtWhen(i.LastSync, f.Now(), false, false)
		}
		return ""
	})
	t.RowH, t.Grow = 30, 0
	t.CellTone = func(r, c int) ui.Tone {
		if c == 3 && items[r].FailedFiles > 0 {
			return ui.ToneWarn
		}
		return ui.ToneText
	}
	return t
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
		size = formatBytesShort(j.TotalBytes) + " in " + formatCount(int(j.TotalFiles)) + " files"
	}
	pairs := [][2]string{{"Old server", j.Source}, {"New server", tgt}, {"Old server account", sa}, {"New server account", ta}, {"Copies", copies}, {"Fail over", fo}, {"Size", size},
		{"Failed over", FmtWhen(j.FailedOverAt, f.Now(), false, false)}, {"Created", FmtWhen(j.CreatedAt, f.Now(), false, false)}}
	var rows []ui.Widget
	for _, p := range pairs {
		if strings.TrimSpace(p[1]) == "" {
			continue
		}
		k, v := ui.Text(p[0], 12, ui.WeightSemibold, ui.ToneMuted), ui.Text(p[1], 12, ui.WeightNormal, ui.ToneText)
		v.Wrap = true
		k.Base().FixedW, v.Base().Grow = 130, 1
		r := ui.HBox(8, k, v)
		r.Align = ui.AlignStart
		rows = append(rows, r)
	}
	box := ui.VBox(6, rows...)
	box.FixedW = 320
	return box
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
				if json.Unmarshal(raw, &out) == nil && out.Jobs != nil && f.state != nil {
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
		old := ffShort(j.Source)
		openMigrateDialog(f.ctx, f.api, f.onUI, f.relayout, migrateDialog{Title: "Undo the failover of " + j.Name,
			Paras: []string{"The new server stops sharing the folders, gives back the old server's address and name and removes any DNS change, then the old server is started again if it was shut down. The files on the new server are kept."},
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
		cfmAsk(f.ctx, "Forget the passwords of "+j.Name, []string{"The job stops copying until you type them again."}, "Forget", func() {
			f.postAct(map[string]any{"action": "forget", "id": id}, nil)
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
	dr := ui.NewDrawer("About Replicate folders", ui.VBox(10,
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
