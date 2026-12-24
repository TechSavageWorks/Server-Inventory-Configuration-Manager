//go:build drivetoolkit

package main

// The window's Organize page (rule 450): a folder, a task, a list of what
// would happen, and only then the button that does it.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type flScreen struct {
	do      int
	root    string
	dest    string
	some    bool // move only the files the filter names
	filter  spFilter
	by      int
	rule    flRule
	numbers bool
	keep    int
	least   int
	asked   flAsk // what the listing at hand is for
	look    *flLook
	groups  []flGroup
	missed  []flSkip // could not be compared
	there   flThere
	plan    flPlan
	planErr string
	off     map[string]bool // steps the person has not ticked
	why     bool            // the list shows what is left alone
	st      flStatus        // what runs, or how it ended
	last    string          // the journal of the newest change
	lastDo  flLine
	touched []string // folders on the drives that the running change is about
	lastN   int
	watched bool
	list    *ui.List
	fields  map[string]*ui.TextField
	bar     *mvBar
	note    *ui.Label
	total   *ui.Label
	run     *ui.Button
}

var flToolAbout = [flToolCount]string{
	"A folder, or only some files in it, also to another drive",
	"Loose files by kind, date, ending or size",
	"Replace words, add words, or number them",
	"Set aside files that are there more than once",
	"Remove folders with nothing in them",
}

var flLeast = []struct {
	Name  string
	Bytes int64
}{{"All", 1}, {"Over 1 MB", growMiB}, {"Over 100 MB", 100 * growMiB}}

// flSaved is a filter the person has given a place in the list.
type flSaved struct {
	Text string `json:"text,omitempty"`
	Kind int    `json:"kind,omitempty"`
	Age  int    `json:"age,omitempty"`
}

func (f flSaved) name() string {
	var parts []string
	if f.Kind > 0 && f.Kind <= len(spKindNames) {
		parts = append(parts, spKindNames[f.Kind-1])
	}
	if f.Text != "" {
		parts = append(parts, `"`+f.Text+`"`)
	}
	if f.Age > 0 && f.Age <= len(spAges) {
		parts = append(parts, strings.ToLower(spAges[f.Age-1].Name))
	}
	return strings.Join(parts, ", ")
}

const (
	flPrefFolders = "organizeFolders"
	flPrefFilters = "organizeFilters"
	flMostSaved   = 12
)

func (s *mvScreen) openFiles() {
	h := &s.files
	if h.fields == nil {
		h.fields, h.off = map[string]*ui.TextField{}, map[string]bool{}
	}
	h.last, h.lastDo, h.lastN = s.eng.FilesLast()
}

// organize opens the page with a folder, from another page.
func (s *mvScreen) organize(do int, root string) {
	s.tabs.Pick(mvTabFiles)
	if !s.busy() {
		s.files.do = do
		s.pickRoot(root)
	}
}

func (s *mvScreen) pickRoot(root string) {
	h := &s.files
	h.root = root
	h.st = flStatus{}
	s.lookFiles()
}

func (h *flScreen) wants() flAsk {
	return flAsk{Root: h.root, Do: h.do, Least: flLeast[h.least].Bytes, Whole: h.do == flMove && !h.some}
}

// lookFiles lists the folder when what is known does not fit anymore.
func (s *mvScreen) lookFiles() {
	h := &s.files
	h.look, h.groups, h.missed, h.plan, h.planErr, h.off, h.why = nil, nil, nil, flPlan{}, "", map[string]bool{}, false
	s.say = ""
	if h.st.Running && h.st.Looking {
		s.eng.FilesStop()
	}
	if h.root == "" || s.busy() {
		s.render()
		return
	}
	h.asked = h.wants()
	h.st = flStatus{Running: true, Looking: true, Do: h.do}
	s.tryLook(h.asked)
	s.render()
}

// tryLook starts the listing, once an earlier one has ended.
func (s *mvScreen) tryLook(ask flAsk) {
	h := &s.files
	if s.eng.FilesStatus().Running {
		go func() {
			time.Sleep(50 * time.Millisecond)
			s.Post(func() {
				if h.asked == ask && h.st.Looking {
					s.tryLook(ask)
				}
			})
		}()
		return
	}
	if err := s.eng.FilesLook(ask); err != nil {
		h.st = flStatus{Error: err.Error(), Looking: true}
		s.render()
		return
	}
	s.watchFiles()
}

func (s *mvScreen) watchFiles() {
	h := &s.files
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for rest := false; !rest; {
			time.Sleep(200 * time.Millisecond)
			answer := make(chan bool, 1)
			s.Post(func() { answer <- s.filesProgress(s.eng.FilesStatus()) })
			rest = <-answer
		}
	}()
}

func (s *mvScreen) filesProgress(st flStatus) (rest bool) {
	h := &s.files
	h.st = st
	rest = !st.Running
	h.watched = !rest
	if rest {
		if st.Looking {
			if h.look, h.groups, h.missed = st.Look, st.Groups, st.Failed; st.Done && h.asked == h.wants() {
				s.planFiles()
			}
		} else {
			for _, path := range h.touched {
				if len(path) > 0 {
					s.forget(strings.ToUpper(path[:1])) // the Space page looks at it again
				}
			}
			h.look, h.plan, h.touched = nil, flPlan{}, nil
			h.last, h.lastDo, h.lastN = s.eng.FilesLast()
		}
		s.render()
	} else if s.tab == mvTabFiles && h.bar != nil {
		s.filesNumbers()
		s.Relay()
	}
	return rest
}

func (s *mvScreen) filesNumbers() {
	h := &s.files
	h.bar.Part = 0
	switch {
	case h.st.OfBytes > 0:
		h.bar.Part = math.Min(1, float64(h.st.Bytes)/float64(h.st.OfBytes))
	case h.st.Of > 0:
		h.bar.Part = float64(h.st.Steps) / float64(h.st.Of)
	}
	switch {
	case h.st.Looking && h.st.OfBytes > 0:
		h.note.Text = fmt.Sprintf("Comparing files: %s of %s read", spSize(h.st.Bytes), spSize(h.st.OfBytes))
	case h.st.Looking:
		h.note.Text = spCount(int64(h.st.Seen), "file") + " found so far"
	default:
		h.note.Text = fmt.Sprintf("%s of %s done", hpNumber(int64(h.st.Steps)), hpNumber(int64(h.st.Of)))
		if h.st.OfBytes > 0 {
			h.note.Text += fmt.Sprintf("  ·  %.0f%%", 100*h.bar.Part)
		}
	}
}

// planFiles works the plan out again from the listing and the choices.
func (s *mvScreen) planFiles() {
	h := &s.files
	h.plan, h.planErr, h.off, h.why = flPlan{}, "", map[string]bool{}, false
	if h.look == nil {
		return
	}
	var err error
	g, now := s.eng.FilesGuard(), time.Now()
	switch h.do {
	case flMove:
		if h.dest == "" {
			return
		}
		h.there = s.eng.FilesThere(h.root, h.dest)
		var f *spFilter
		if h.some {
			f = &h.filter
		}
		h.plan, err = flPlanMove(*h.look, g, h.dest, h.there, f, now)
	case flSort:
		h.plan, err = flPlanSort(*h.look, g, h.by)
	case flRename:
		h.plan, err = flPlanRename(*h.look, g, h.rule)
	case flEmpty:
		h.plan, err = flPlanEmpty(*h.look, g)
	case flTwins:
		h.plan = flPlanTwins(h.root, h.groups, h.keep)
		h.plan.Skips = append(h.plan.Skips, h.missed...)
	}
	if err != nil {
		h.planErr = err.Error()
	}
}

func (s *mvScreen) replan() { s.planFiles(); s.render() }

func (s *mvScreen) flText(name, hint, value string, width float64, change func(string)) *ui.TextField {
	h := &s.files
	f := h.fields[name]
	if f == nil {
		f = ui.NewTextField(hint, nil)
		f.SetValue(value)
		h.fields[name] = f
	}
	f.OnChange = change
	f.MinW, f.MaxW = width, width
	f.Disabled = s.busy()
	return f
}

// flPlace is a row with a folder: where, Browse…, and the kept ones.
func (s *mvScreen) flPlace(name, place, title string, pick func(string)) ui.Widget {
	path := mvText(vmNonEmpty(place, "No folder chosen yet"), 13, ui.WeightNormal, ui.ToneText)
	if place == "" {
		path.Tone = ui.ToneMuted
	}
	path.Grow, path.Shrink = 1, true
	browse := ui.SecondaryButton("Browse…", "folder", func() {
		go func() {
			p, err := s.eng.PickFolder(title, place)
			s.Post(func() {
				if err != nil {
					s.tell(err.Error(), ui.ToneBad)
				} else if p != "" {
					pick(p)
				}
				s.render()
			})
		}()
	})
	browse.Disabled = s.busy()
	label := ui.Text(name, 12.5, ui.WeightSemibold, ui.ToneText)
	label.FixedW = 90
	row := ui.HBox(10, label, path)
	var kept []string
	s.shell.Prefs.get(flPrefFolders, &kept)
	at := -1
	options := []ui.Option{{Value: "", Text: "Favorites"}}
	for i, k := range kept {
		if strings.EqualFold(k, place) {
			at = i
		}
		options = append(options, ui.Option{Value: k, Text: k})
	}
	if place != "" && (at >= 0 || len(kept) < flMostSaved) {
		text := "Add to favorites"
		if at >= 0 {
			text = "Remove from favorites"
		}
		row.Children = append(row.Children, ui.NewLinkButton(text, func() {
			if at >= 0 {
				kept = append(kept[:at:at], kept[at+1:]...)
			} else {
				kept = append(kept, place)
			}
			s.keepPref(flPrefFolders, kept)
		}))
	}
	if len(kept) > 0 {
		choose := ui.NewSelect(options, "", func(v string) {
			if v != "" {
				pick(v)
				s.render()
			}
		})
		choose.FixedW, choose.PageLook, choose.Disabled = 150, true, s.busy()
		row.Children = append(row.Children, choose)
	}
	row.Children = append(row.Children, browse)
	return row
}

func (s *mvScreen) keepPref(key string, value any) {
	if err := s.shell.Prefs.set(key, value); err != nil {
		s.tell("This could not be saved: "+err.Error(), ui.ToneBad)
	}
	s.render()
}

func flSeg(names []string, at int, pick func(int)) *ui.SegSwitch {
	seg := ui.NewSegSwitch(names, pick)
	seg.Active = at
	return seg
}

func (s *mvScreen) flOption(name string, w ...ui.Widget) ui.Widget {
	label := ui.Text(name, 12.5, ui.WeightSemibold, ui.ToneText)
	label.FixedW = 90
	row := ui.HBox(10, append([]ui.Widget{label}, w...)...)
	row.Wrap = true
	return row
}

func (s *mvScreen) filesOptions() []ui.Widget {
	h := &s.files
	switch h.do {
	case flMove:
		out := []ui.Widget{
			s.flPlace("New place", h.dest, "Choose the folder to move it into", func(p string) { h.dest = p; s.planFiles() }),
			s.flOption("What", flSeg([]string{"The whole folder", "Only some files"}, map[bool]int{true: 1}[h.some], func(i int) { h.some = i == 1; s.lookFiles() })),
		}
		if h.some {
			out = append(out, s.flFilter())
		}
		return out
	case flSort:
		return []ui.Widget{s.flOption("By", flSeg(flByNames[:], h.by, func(i int) { h.by = i; s.replan() }))}
	case flRename:
		out := []ui.Widget{s.flOption("How", flSeg([]string{"Change the names", "Number them"}, map[bool]int{true: 1}[h.rule.Number], func(i int) { h.rule.Number = i == 1; s.replan() }))}
		arrow := func(t string) ui.Widget { return mvText(t, 12.5, ui.WeightNormal, ui.ToneMuted) }
		if h.rule.Number {
			out = append(out, s.flOption("New name", s.flText("name", "Holiday", h.rule.Name, 220, func(v string) { h.rule.Name = strings.TrimSpace(v); s.replan() }), arrow("then 001, 002, 003 and so on, in the order of the names now")))
		} else {
			out = append(out, s.flOption("Replace", s.flText("find", "These words", h.rule.Find, 180, func(v string) { h.rule.Find = v; s.replan() }), arrow("with"),
				s.flText("with", "Nothing", h.rule.With, 180, func(v string) { h.rule.With = v; s.replan() })))
		}
		out = append(out, s.flOption("Add", s.flText("before", "In front", h.rule.Before, 180, func(v string) { h.rule.Before = v; s.replan() }), arrow("and"),
			s.flText("after", "Behind", h.rule.After, 180, func(v string) { h.rule.After = v; s.replan() }),
			ui.NewCheckbox("Also in the folders in it", h.rule.Deep, func(on bool) { h.rule.Deep = on; s.replan() })))
		return out
	case flTwins:
		var names []string
		for _, l := range flLeast {
			names = append(names, l.Name)
		}
		return []ui.Widget{
			s.flOption("Files", flSeg(names, h.least, func(i int) { h.least = i; s.lookFiles() })),
			s.flOption("Keep", flSeg(flKeepNames[:], h.keep, func(i int) { h.keep = i; s.replan() })),
		}
	}
	return nil
}

// flFilter names the files that move, and keeps filters for later.
func (s *mvScreen) flFilter() ui.Widget {
	h := &s.files
	kinds, ages := []ui.Option{{Value: "0", Text: "All kinds"}}, []ui.Option{{Value: "0", Text: "Any age"}}
	for i, k := range spKindNames {
		kinds = append(kinds, ui.Option{Value: strconv.Itoa(i + 1), Text: k})
	}
	for i, a := range spAges {
		ages = append(ages, ui.Option{Value: strconv.Itoa(i + 1), Text: a.Name})
	}
	kind := ui.NewSelect(kinds, strconv.Itoa(h.filter.Kind), func(v string) { h.filter.Kind, _ = strconv.Atoi(v); s.replan() })
	age := ui.NewSelect(ages, strconv.Itoa(h.filter.Age), func(v string) { h.filter.Age, _ = strconv.Atoi(v); s.replan() })
	kind.FixedW, kind.PageLook = 150, true
	age.FixedW, age.PageLook = 170, true
	text := s.flText("filter", "Name, or *.jpg", h.filter.Text, 180, func(v string) { h.filter.Text = v; s.replan() })
	row := []ui.Widget{text, kind, age}
	var kept []flSaved
	s.shell.Prefs.get(flPrefFilters, &kept)
	now := flSaved{strings.TrimSpace(h.filter.Text), h.filter.Kind, h.filter.Age}
	at := -1
	saved := []ui.Option{{Value: "", Text: "Saved filters"}}
	for i, k := range kept {
		if k == now {
			at = i
		}
		saved = append(saved, ui.Option{Value: strconv.Itoa(i), Text: k.name()})
	}
	if len(kept) > 0 {
		pick := ui.NewSelect(saved, "", func(v string) {
			if i, err := strconv.Atoi(v); err == nil && i < len(kept) {
				h.filter = spFilter{Text: kept[i].Text, Kind: kept[i].Kind, Age: kept[i].Age}
				text.SetValue(kept[i].Text)
				s.replan()
			}
		})
		pick.FixedW, pick.PageLook = 170, true
		row = append(row, pick)
	}
	if now != (flSaved{}) && at < 0 && len(kept) < flMostSaved {
		row = append(row, ui.NewLinkButton("Save filter", func() { s.keepPref(flPrefFilters, append(kept, now)) }))
	} else if at >= 0 {
		row = append(row, ui.NewLinkButton("Remove filter", func() { s.keepPref(flPrefFilters, append(kept[:at:at], kept[at+1:]...)) }))
	}
	return s.flOption("Files", row...)
}

func (s *mvScreen) filesPage() (page, foot []ui.Widget) {
	h := &s.files
	h.bar, h.run, h.total = nil, nil, nil
	if h.st.changing() {
		head := "Working on " + h.root
		if h.st.Undoing {
			head = "Undoing the last change"
		}
		h.bar, h.note = &mvBar{}, mvText("", 13, ui.WeightNormal, ui.ToneMuted)
		s.filesNumbers()
		stop := ui.SecondaryButton("Stop", "", nil)
		stop.OnClick = func() { s.eng.FilesStop(); stop.Disabled, stop.Text = true, "Stopping…"; s.Relay() }
		return []ui.Widget{mvCard(mvText(head, 16, ui.WeightBold, ui.ToneText), h.bar, h.note,
			mvText("You can stop at any moment. What is done stays done and can be undone.", 12.5, ui.WeightNormal, ui.ToneMuted))}, []ui.Widget{ui.Spacer(), stop}
	}
	page = append(page, s.filesNews()...)
	var cards []*ui.Choice
	for i := range flToolNames {
		cards = append(cards, &ui.Choice{Title: flToolNames[i], Desc: flToolAbout[i]})
	}
	tools := ui.NewChoiceGrid(cards...)
	tools.MinW, tools.Selected = 170, h.do
	tools.OnPick = func(i int) { h.do, h.st = i, flStatus{}; s.lookFiles() }
	choose := mvCard(s.flPlace("Folder", h.root, "Choose the folder to organize", s.pickRoot))
	choose.Children = append(choose.Children, s.filesOptions()...)
	page = append(page, tools, choose)
	if h.root == "" {
		return page, nil
	}
	if h.st.Running {
		h.bar, h.note = &mvBar{}, mvText("", 13, ui.WeightNormal, ui.ToneMuted)
		s.filesNumbers()
		card := mvCard(mvText("Looking at the files. Nothing is changed.", 13, ui.WeightSemibold, ui.ToneText))
		if h.st.OfBytes > 0 {
			card.Children = append(card.Children, h.bar)
		}
		card.Children = append(card.Children, h.note)
		return append(page, card), nil
	}
	switch {
	case h.st.Looking && h.st.Error != "":
		return append(page, ui.Notice("safetyWarn", h.st.Error, ui.ToneBad)), nil
	case h.planErr != "":
		return append(page, ui.Notice("safetyWarn", h.planErr+".", ui.ToneWarn)), nil
	case h.look == nil:
		again := ui.SecondaryButton("Look again", "refresh", func() { h.st = flStatus{}; s.lookFiles() })
		return append(page, ui.HBox(8, again)), nil
	case h.do == flMove && h.dest == "":
		return append(page, mvText("Choose the new place to see what would be moved.", 13, ui.WeightNormal, ui.ToneMuted)), nil
	}
	return append(page, s.filesPlan()...), s.filesFoot()
}

// filesNews tells how the last work ended and offers to undo it.
func (s *mvScreen) filesNews() []ui.Widget {
	h := &s.files
	var out []ui.Widget
	if h.st.changing() || h.st.Looking {
		return nil
	}
	left := ""
	if n := len(h.st.Failed); n > 0 {
		left = fmt.Sprintf(" %s could not be done. The first: %s. %s.", spCount(int64(n), "item"), h.st.Failed[0].Path, h.st.Failed[0].Why)
	}
	switch {
	case h.st.Error != "":
		out = append(out, ui.Notice("safetyWarn", h.st.Error, ui.ToneBad))
	case h.st.Canceled:
		out = append(out, ui.Notice("about", fmt.Sprintf("Stopped after %s of %s.%s", hpNumber(int64(h.st.Steps)), hpNumber(int64(h.st.Of)), left), ui.ToneWarn))
	case h.st.Done && left != "":
		out = append(out, ui.Notice("safetyWarn", "Finished, but not everything."+left, ui.ToneWarn))
	case h.st.Done && h.st.Undoing:
		out = append(out, ui.Notice("check", "Undone. Everything is back in its old place.", ui.ToneGood))
	case h.st.Done:
		out = append(out, ui.Notice("check", flDone(h.st, h.lastDo), ui.ToneGood))
	}
	if h.last != "" {
		what := mvText("Last change: "+flWhat(h.lastDo, h.lastN), 12.5, ui.WeightNormal, ui.ToneMuted)
		what.Grow, what.Shrink = 1, true
		undo := ui.SecondaryButton("Undo", "", s.undoFiles)
		undo.Disabled = s.busy()
		out = append(out, mvCard(ui.HBox(10, what, undo)))
	}
	return out
}

func flDone(st flStatus, head flLine) string {
	n := spCount(int64(st.Of), "file")
	switch st.Do {
	case flMove:
		if st.OfBytes > 0 {
			return "Finished. Every copy was read back and compared before the original was removed."
		}
		return "Finished. Everything is in its new place."
	case flSort:
		return "Finished. " + n + " sorted into folders."
	case flRename:
		return "Finished. " + n + " renamed."
	case flTwins:
		return fmt.Sprintf(`Finished. %s set aside in the folder "%s" in %s. Delete that folder when you do not miss anything, that frees the room.`, n, flAside, head.Root)
	}
	return "Finished. " + spCount(int64(st.Of), "folder") + " removed."
}

func flWhat(l flLine, steps int) string {
	if l.Do == nil || *l.Do < 0 || *l.Do >= flToolCount {
		return ""
	}
	text := flToolNames[*l.Do] + ", " + l.Root
	if *l.Do == flMove {
		text = "Moved from " + l.Root + " to " + l.Dest
	}
	if at, err := time.Parse(time.RFC3339, l.At); err == nil {
		text += "  ·  " + uiWhen(at.Local())
	}
	return text
}

func (s *mvScreen) filesPlan() []ui.Widget {
	h := &s.files
	var out []ui.Widget
	if h.do == flTwins {
		out = append(out, ui.Notice("about", `Nothing is deleted. The others go into the folder "`+flAside+`" in this folder, with their old folders, and each is compared once more, byte by byte, before it goes there.`, ui.ToneMuted))
	} else if h.do == flMove && !h.there.Together {
		out = append(out, ui.Notice("about", "This goes to another drive. Each file is copied, read back from the new drive and compared. Only then the original is removed.", ui.ToneMuted))
	}
	if h.do == flMove && len(h.plan.Skips) > 0 {
		out = append(out, ui.Notice("safetyWarn", spCount(int64(len(h.plan.Skips)), "item")+" cannot be moved. See Left alone for the reasons.", ui.ToneWarn))
	}
	names := []string{fmt.Sprintf("What happens (%s)", hpNumber(int64(len(h.plan.Steps)))), fmt.Sprintf("Left alone (%s)", hpNumber(int64(len(h.plan.Skips))))}
	if len(h.plan.Skips) > 0 {
		out = append(out, ui.HBox(12, flSeg(names, map[bool]int{true: 1}[h.why], func(i int) { h.why = i == 1; s.render() }), ui.Spacer()))
	} else {
		h.why = false
	}
	if len(h.plan.Steps) == 0 && !h.why {
		text := map[int]string{flMove: "No file fits.", flSort: "There are no loose files to sort in this folder.", flRename: "No name changes. Fill in what to change above.",
			flTwins: "No file is there more than once.", flEmpty: "There are no empty folders."}[h.do]
		return append(out, ui.Notice("check", text, ui.ToneMuted))
	}
	return append(out, s.filesList())
}

func flShort(p, root string) string {
	if flInside(p, root) && len(p) > len(root) {
		return strings.TrimPrefix(p[len(root):], `\`)
	}
	return p
}

func (s *mvScreen) filesList() ui.Widget {
	h := &s.files
	p := &h.plan
	n := len(p.Steps)
	if h.why {
		n = len(p.Skips)
	}
	at := func(key string) int { i, _ := strconv.Atoi(key); return i }
	var keys []string
	for i := 0; i < n && i < flMostRows; i++ {
		keys = append(keys, strconv.Itoa(i))
	}
	first := &ui.ListColumn{Key: "from", Title: "Now", Width: 360, Text: func(k string) string { return flShort(p.Steps[at(k)].From, p.Root) }}
	cols := []*ui.ListColumn{first}
	size := &ui.ListColumn{Key: "size", Title: "Size", Width: 80, Right: true, Text: func(k string) string { return spSize(p.Steps[at(k)].Bytes) },
		Less: func(a, b string) bool { return p.Steps[at(a)].Bytes < p.Steps[at(b)].Bytes }}
	switch {
	case h.why:
		first.Text = func(k string) string { return flShort(p.Skips[at(k)].Path, p.Root) }
		cols = append(cols, &ui.ListColumn{Key: "why", Title: "Why it stays", Width: 420, Text: func(k string) string { return p.Skips[at(k)].Why }})
	case h.do == flTwins:
		first.Title = "Set aside"
		cols = append(cols, size, &ui.ListColumn{Key: "same", Title: "The same as this one, which stays", Width: 420, Text: func(k string) string { return flShort(p.Steps[at(k)].Same, p.Root) }})
	case h.do == flEmpty:
		first.Title = "Empty folder"
	case h.do == flRename:
		cols = append(cols, &ui.ListColumn{Key: "to", Title: "New name", Width: 420, Text: func(k string) string { return flBase(p.Steps[at(k)].To) }})
	default:
		cols = append(cols, size, &ui.ListColumn{Key: "to", Title: "New place", Width: 420, Text: func(k string) string { return flShort(p.Steps[at(k)].To, p.Dest) }})
	}
	l := ui.NewList(cols, func() []string { return keys })
	l.RowH, l.Squeeze = 28, 0.5
	if !h.why && h.do != flMove && h.do != flRename {
		// Leaving out one step of a chain of new names could block another.
		l.Checks, l.Checked = true, map[string]bool{}
		for _, k := range keys {
			l.Checked[k] = !h.off[p.Steps[at(k)].From]
		}
		l.OnChecked = func() {
			for _, k := range keys {
				h.off[p.Steps[at(k)].From] = !l.Checked[k]
			}
			s.filesTotal()
			s.Relay()
		}
	}
	l.OnContext = func(key string, at2 ui.Point) {
		i := at(key)
		place := ""
		if h.why {
			if place = p.Skips[i].Path; !flInside(place, p.Root) {
				place = flJoin(p.Root, place)
			}
		} else {
			place = p.Steps[i].From
		}
		ui.OpenRowMenu(s.Ctx(), at2, []ui.MenuItem{
			{Text: "Show in Explorer", Icon: "external", Action: func() {
				if err := s.eng.Show(place); err != nil {
					s.tell(err.Error(), ui.ToneBad)
					s.render()
				}
			}},
			{Text: "Copy path", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), place, "Path") }}}, nil)
	}
	h.list = l
	l.Base().Grow, l.Base().Shrink = 1, true
	l.Base().FixedH = 190
	if n > flMostRows {
		more := mvText(fmt.Sprintf("The first %s of %s are shown. The others are handled the same way.", hpNumber(flMostRows), hpNumber(int64(n))), 12.5, ui.WeightNormal, ui.ToneMuted)
		box := ui.VBox(8, l, more)
		box.Grow = 1
		return box
	}
	return l
}

func (s *mvScreen) filesFoot() []ui.Widget {
	h := &s.files
	if len(h.plan.Steps) == 0 {
		return nil
	}
	h.total = mvText("", 13, ui.WeightSemibold, ui.ToneText)
	h.total.Grow, h.total.Shrink = 1, true
	h.run = ui.PrimaryButton([]string{"Move", "Sort", "Rename", "Set aside", "Remove"}[h.do], s.runFiles)
	s.filesTotal()
	return []ui.Widget{h.total, h.run}
}

func (s *mvScreen) filesTotal() {
	h := &s.files
	if h.run == nil {
		return
	}
	p := h.plan.without(h.off)
	noun := "file"
	if h.do == flEmpty || h.do == flMove && len(p.Steps) == 1 && p.Steps[0].Dir {
		noun = "folder"
	}
	h.total.Text = spCount(int64(len(p.Steps)), noun)
	if p.Bytes > 0 {
		h.total.Text += ", " + spSize(p.Bytes)
	}
	h.total.Text += ". This can be undone."
	h.run.Disabled = len(p.Steps) == 0 || s.busy()
}

func (s *mvScreen) runFiles() {
	h := &s.files
	p := h.plan.without(h.off)
	if len(p.Steps) == 0 || s.busy() {
		return
	}
	h.touched = []string{p.Root, p.Dest}
	s.startFiles(func() error { return s.eng.FilesRun(p) })
}

func (s *mvScreen) undoFiles() {
	h := &s.files
	if h.last == "" || s.busy() {
		return
	}
	if h.st.Running {
		s.eng.FilesStop() // only a look
		s.tell("Try again in a moment.", ui.ToneMuted)
		s.render()
		return
	}
	h.touched = []string{h.lastDo.Root, h.lastDo.Dest}
	s.startFiles(func() error { return s.eng.FilesUndo(h.last) })
}

func (s *mvScreen) startFiles(start func() error) {
	s.say = ""
	if err := start(); err != nil {
		s.tell(err.Error(), ui.ToneBad)
	} else {
		s.files.st = s.eng.FilesStatus()
		s.watchFiles()
	}
	s.render()
}
